package gateway

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/store"
)

// buyTokens settles an order for the "gsub" portal user that carries its own
// copy of a 15-day package, as checkout makes them.
func buyTokens(t *testing.T, s *Server, id string, tokens int64, to store.PaymentOrderStatus) {
	t.Helper()
	ctx := t.Context()
	u, err := s.db.PortalUsers().GetBySub(ctx, "gsub")
	require.NoError(t, err)
	o := store.PaymentOrder{
		ID: id, TenantID: adminTenant, KeyID: u.KeyID, GoogleSub: "gsub", AmountIDR: 15000,
		Status: store.PaymentPending, Provider: "sumopod", ProviderPaymentID: "pay-" + id,
		CreatedAt: time.Now(), UpdatedAt: time.Now(), Product: store.ProductToken, TokenPackageID: "tp-20m",
		TokenKind: string(store.TokenPackageTokens), TokenAmount: tokens, TokenDays: 15,
	}
	require.NoError(t, s.db.PaymentOrders().Create(ctx, o))
	applied, err := s.markTokenOrderPaid(ctx, o, to, "test", "")
	require.NoError(t, err)
	require.True(t, applied)
}

// moveTokenPurchase backdates a settled order and the expiry it led to.
func moveTokenPurchase(t *testing.T, s *Server, id string, paidAt time.Time) {
	t.Helper()
	paidAt = paidAt.UTC().Truncate(time.Second)
	_, err := s.db.SQL().ExecContext(t.Context(), `UPDATE payment_orders SET paid_at = ? WHERE id = ?`, paidAt.Format(time.RFC3339), id)
	require.NoError(t, err)
	setTokenExpiryFor(t, s, "gsub", paidAt.Add(15*24*time.Hour))
}

func TestPortalTokenStatusPeriodTokens(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	ctx := t.Context()
	require.Empty(t, tokenStatus(t, s, tok)["families"], "no package")

	buyTokens(t, s, "o1", 100_000_000, store.PaymentCompleted)
	require.EqualValues(t, 100_000_000, statusFamily(t, tokenStatus(t, s, tok))["period_tokens"])

	// The first package expires with 20M left; the next one starts afresh.
	sub, err := s.db.TokenSubscriptions().GetBySub(ctx, "gsub")
	require.NoError(t, err)
	recordTokens(t, s, "u1", sub.KeyID, 0, 80_000_000)
	moveTokenPurchase(t, s, "o1", time.Now().Add(-40*24*time.Hour))
	require.EqualValues(t, 0, statusFamily(t, tokenStatus(t, s, tok))["period_tokens"], "expired")

	// An admin settling a payment by hand grants its package too.
	buyTokens(t, s, "o2", 20_000_000, store.PaymentManual)
	fam := statusFamily(t, tokenStatus(t, s, tok))
	require.EqualValues(t, 80_000_000, fam["tokens_used"])
	require.EqualValues(t, 20_000_000, fam["tokens_remaining"])
	require.EqualValues(t, 20_000_000, fam["period_tokens"])

	code, out := adjustTokens(s, "gsub", `{"delta_tokens":5000000,"reason":"goodwill","idempotency_key":"k1"}`)
	require.Equal(t, http.StatusCreated, code, out)
	require.EqualValues(t, 25_000_000, statusFamily(t, tokenStatus(t, s, tok))["period_tokens"])
}

func TestPortalTokenStatusPeriodTokensSkipsUnappliedOrders(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	ctx := t.Context()
	buyTokens(t, s, "o1", 20_000_000, store.PaymentCompleted)
	u, err := s.db.PortalUsers().GetBySub(ctx, "gsub")
	require.NoError(t, err)
	paidAt := time.Now().UTC().Format(time.RFC3339)
	for id, o := range map[string]store.PaymentOrder{
		"unpaid": {Status: store.PaymentPending},
		"late":   {Status: store.PaymentExpired},
		"refund": {Status: store.PaymentManual, PaidAt: paidAt, Reason: "refund_required: package deleted"},
	} {
		o.ID, o.ProviderPaymentID = id, "pay-"+id
		o.TenantID, o.KeyID, o.GoogleSub, o.AmountIDR, o.Provider = adminTenant, u.KeyID, "gsub", 15000, "sumopod"
		o.CreatedAt, o.UpdatedAt = time.Now(), time.Now()
		o.Product, o.TokenPackageID = store.ProductToken, "tp-100m"
		o.TokenKind, o.TokenAmount, o.TokenDays = string(store.TokenPackageTokens), 100_000_000, 15
		require.NoError(t, s.db.PaymentOrders().Create(ctx, o))
	}
	require.EqualValues(t, 20_000_000, statusFamily(t, tokenStatus(t, s, tok))["period_tokens"])
}

func TestPortalTokenStatusPeriodTokensUnknownForOldOrders(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	u, err := s.db.PortalUsers().GetBySub(t.Context(), "gsub")
	require.NoError(t, err)
	o := store.PaymentOrder{
		ID: "old", TenantID: adminTenant, KeyID: u.KeyID, GoogleSub: "gsub", AmountIDR: 15000,
		Status: store.PaymentPending, Provider: "sumopod", ProviderPaymentID: "pay-old",
		CreatedAt: time.Now(), UpdatedAt: time.Now(), Product: store.ProductToken, TokenPackageID: "tp-20m",
	}
	require.NoError(t, s.db.PaymentOrders().Create(t.Context(), o))
	applied, err := s.markTokenOrderPaid(t.Context(), o, store.PaymentCompleted, "test", "")
	require.NoError(t, err)
	require.True(t, applied)

	fam := statusFamily(t, tokenStatus(t, s, tok))
	require.EqualValues(t, 20_000_000, fam["tokens_remaining"])
	require.EqualValues(t, 0, fam["period_tokens"])
}

// statusFamily returns the only family entry of a portal token status.
func statusFamily(t *testing.T, st map[string]any) map[string]any {
	t.Helper()
	fams, ok := st["families"].([]any)
	require.True(t, ok && len(fams) > 0, "no families: %v", st)
	return fams[0].(map[string]any)
}
