package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// addCompletedCredit records a completed credit top-up for keyID.
func addCompletedCredit(t *testing.T, s *Server, keyID, id string, micros int64) {
	t.Helper()
	require.NoError(t, s.db.PaymentOrders().Create(t.Context(), store.PaymentOrder{
		ID: id, TenantID: store.DefaultTenantID, KeyID: keyID, CreditMicros: micros,
		Status: store.PaymentCompleted, IdempotencyKey: "idem-" + id,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}))
}

func testPlan(id string, limitMicros, limitTokens int64) store.Plan {
	return store.Plan{
		ID: id, TenantID: store.DefaultTenantID, Name: id,
		LimitMicros: limitMicros, LimitTokens: limitTokens, Period: "total", AlertPct: 80, HardCutoff: true,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
}

func paygBudget(t *testing.T, s *Server, paygKeyID string) store.Budget {
	t.Helper()
	b, err := s.budgets.ListByScope(t.Context(), store.ScopeAPIKey, paygKeyID)
	require.NoError(t, err)
	require.Len(t, b, 1)
	return b[0]
}

// A plan change re-bases the PAYG limit on plan + credit bought; packages
// already paid from that balance stay paid.
func TestApplyPortalPlanKeepsBalancePaidTokenPurchases(t *testing.T) {
	s, payg := balanceOrderServer(t)
	addCompletedCredit(t, s, payg, "credit-1", 2_000_000)
	res := buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))
	require.EqualValues(t, tp20mMicros, res.Order.BalanceMicros)

	plan := testPlan("rebase", 4_000_000, 0)
	require.NoError(t, s.applyPortalPlan(t.Context(), payg, &plan))
	require.EqualValues(t, 4_000_000+2_000_000-tp20mMicros, paygLimit(t, s, payg))
}

// A token-capped PAYG budget reads limit_micros 0 as "no USD cap", so the
// balance must not be spendable there.
func TestBalanceOrderRefusedOnTokenCappedBudget(t *testing.T) {
	s, payg := balanceOrderServer(t)
	_, err := s.db.SQL().ExecContext(t.Context(),
		`UPDATE budgets SET limit_tokens = 1000 WHERE scope_kind = 'api_key' AND scope_id = ?`, payg)
	require.NoError(t, err)
	s.budgetEngine.InvalidateBudgetCacheForScope(store.ScopeAPIKey, payg)

	buyErr(t, s, tokenTestSub, newBalanceInput("tp-20m"), http.StatusConflict, "balance_not_eligible")
	require.EqualValues(t, 5_000_000, paygLimit(t, s, payg))
	require.Empty(t, tokenOrdersOf(t, s, tokenTestSub))
	require.Empty(t, tokenKeysOf(t, s, tokenTestSub))
	require.Empty(t, limitAdjustmentsOf(t, s, payg))
}

// Moving a key with balance-paid packages onto a token-capped plan whose
// re-based USD limit lands on exactly 0 must not make USD spend uncapped.
func TestApplyPortalPlanNeverLeavesTokenCappedZeroAfterBalancePurchase(t *testing.T) {
	s, payg := balanceOrderServer(t)
	addCompletedCredit(t, s, payg, "credit-1", 2_000_000)
	buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))

	plan := testPlan("capped", tp20mMicros-2_000_000, 1000)
	require.NoError(t, s.applyPortalPlan(t.Context(), payg, &plan))
	b := paygBudget(t, s, payg)
	require.EqualValues(t, 1000, b.LimitTokens)
	require.EqualValues(t, -1, b.LimitMicros)

	_, err := s.budgetEngine.Reserve(t.Context(), budget.Scope{TenantID: store.DefaultTenantID, APIKeyID: payg},
		budget.Estimate{Micros: 1_000})
	require.Error(t, err, "a USD request must not pass on a token-capped budget at limit_micros <= 0")
}

// A token-only plan with no balance-paid packages keeps limit_micros 0.
func TestApplyPortalPlanTokenOnlyPlanStaysZero(t *testing.T) {
	s, payg := balanceOrderServer(t)
	plan := testPlan("tokens", 0, 1000)
	require.NoError(t, s.applyPortalPlan(t.Context(), payg, &plan))
	b := paygBudget(t, s, payg)
	require.EqualValues(t, 0, b.LimitMicros)
	require.EqualValues(t, 1000, b.LimitTokens)
}

// Packages paid from the PAYG balance were already counted when the credit
// was sold; the summary must not count them as token revenue again.
func TestPaymentSummaryKeepsBalancePaidTokensOutOfRevenue(t *testing.T) {
	s, payg := balanceOrderServer(t)
	buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))
	require.True(t, payTokenOrder(t, s, payg, "gw-1", "tp-100m"))

	rec := httptest.NewRecorder()
	s.adminPaymentSummary(rec, httptest.NewRequest(http.MethodGet, "/payments/summary", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var sum struct {
		TokenIDR       int64          `json:"token_total_idr"`
		FromBalanceIDR int64          `json:"token_from_balance_idr"`
		TokenCounts    map[string]int `json:"token_count_by_status"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sum))
	require.EqualValues(t, 259000, sum.TokenIDR)
	require.EqualValues(t, 59000, sum.FromBalanceIDR)
	require.Equal(t, map[string]int{"completed": 1}, sum.TokenCounts)
}

// Deleting a portal user's PAYG key ends the user: their token api keys,
// family balances with budgets, and management api keys go with it, the
// same way as deleting the portal user.
func TestAdminDeletePAYGKeyRemovesTokenAndManagementKeys(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	ctx := t.Context()
	a, b := twoTokenKeys(t, s, paygKey)
	_, budA := familyBalanceOfKey(t, s, a.KeyID, tokenTestFamily)
	_, budB := familyBalanceOfKey(t, s, b.KeyID, tokenTestFamily)
	seedTokenFamily(t, s, "fam-x")
	orphan := ownerlessBalance(t, s, "old-use", "fam-x", 1_000, 0, time.Now().Add(time.Hour))
	mgmtPlain, mgmtID := createManagementKey(t, s, tokenTestSub)
	_, err := s.identity.Authenticate(ctx, mgmtPlain)
	require.NoError(t, err, "warm the auth cache")

	del := httptest.NewRecorder()
	s.adminDeleteKey(del, withChiID(http.MethodDelete, "/keys/"+paygKey, paygKey))
	require.Equal(t, http.StatusNoContent, del.Code, del.Body.String())

	for _, k := range []string{paygKey, a.KeyID, b.KeyID, mgmtID} {
		_, err := s.identity.Get(ctx, k)
		require.ErrorIs(t, err, store.ErrNotFound, k)
	}
	for _, id := range []string{budA.ID, budB.ID, orphan.BudgetID} {
		_, err := s.budgets.Get(ctx, id)
		require.ErrorIs(t, err, store.ErrNotFound, id)
	}
	bals, err := s.db.TokenFamilyBalances().ListBySub(ctx, tokenTestSub)
	require.NoError(t, err)
	require.Empty(t, bals)
	_, err = s.identity.Authenticate(ctx, mgmtPlain)
	require.Error(t, err, "the management key's cached auth is dropped")
}

// Claiming a key and opening credit or hosting orders take the same
// cross-site guard as the token routes.
func TestPortalClaimAndOrderRoutesRefuseCrossSite(t *testing.T) {
	f := newPortalTokFix(t)
	evil := "https://box-123.example.net"
	for _, c := range []struct{ path, body string }{
		{"/portal/auth/claim", `{"api_key":"sk-anything"}`},
		{"/portal/api/topup/orders", `{"amount_idr":50000,"idempotency_key":"x1"}`},
		{"/portal/api/hosting/orders", `{"idempotency_key":"x2"}`},
	} {
		requireCode(t, f.raw(t, http.MethodPost, c.path, c.body, f.tok, "Content-Type", "application/json", "Origin", evil),
			http.StatusForbidden, "bad_origin")
		requireCode(t, f.raw(t, http.MethodPost, c.path, c.body, f.tok, "Content-Type", "text/plain"),
			http.StatusUnsupportedMediaType, "json_required")
	}
	// The portal's own fetch (JSON, same-origin or no Origin) still reaches
	// the handler: a wrong key is refused by the claim itself.
	rec := f.raw(t, http.MethodPost, "/portal/auth/claim", `{"api_key":"sk-wrong"}`, f.tok, "Content-Type", "application/json")
	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	rec = f.raw(t, http.MethodPost, "/portal/auth/claim", `{"api_key":"sk-wrong"}`, f.tok, "Content-Type", "application/json", "Origin", "http://example.com")
	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
}
