package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/crypto"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
	"github.com/mydisha/keirouter/backend/internal/vault"
)

const (
	tokenTestSub = "sub-token"
	// tokenTestFamily is the default family: the seeded packages credit it
	// and orders made without a family settle into it.
	tokenTestFamily = "fam-default"
)

// seedTokenFamily creates an enabled family named after its id.
func seedTokenFamily(t *testing.T, s *Server, id string) {
	t.Helper()
	now := time.Now()
	require.NoError(t, s.db.TokenFamilies().Create(t.Context(), store.TokenFamily{
		ID: id, TenantID: store.DefaultTenantID, Name: id, Enabled: true, CreatedAt: now, UpdatedAt: now,
	}))
}

// newTokenTestServer returns a payment test server with a vault, a budget
// engine and a portal user owning a PAYG key with 5 USD of credit.
func newTokenTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	s := newPaymentTestServer(t)
	mk, err := crypto.GenerateMasterKey()
	require.NoError(t, err)
	sealer, err := crypto.NewSealer(mk)
	require.NoError(t, err)
	s.vault = vault.New(sealer)
	s.budgetEngine = budget.New(s.db.Budgets(), s.db.Usage())

	ctx := t.Context()
	payg, err := s.identity.Create(ctx, store.DefaultTenantID, "", "portal:u@example.com")
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, s.budgets.Create(ctx, store.Budget{
		ID: "b-payg", TenantID: store.DefaultTenantID, ScopeKind: store.ScopeAPIKey, ScopeID: payg.Record.ID,
		LimitMicros: 5_000_000, Period: "total", AlertPct: 80, HardCutoff: true, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, s.db.PortalUsers().Upsert(ctx, store.PortalUser{
		GoogleSub: tokenTestSub, Email: "u@example.com", KeyID: payg.Record.ID, CreatedAt: now, UpdatedAt: now,
	}))
	seedTokenFamily(t, s, tokenTestFamily)
	_, err = s.db.SQL().ExecContext(ctx, `UPDATE token_packages SET family_id = ?`, tokenTestFamily)
	require.NoError(t, err)
	require.NoError(t, tokenpkg.Save(ctx, s.db.Settings(), tokenpkg.Settings{
		Enabled: true, PlanID: tokenpkg.DefaultPlanID, DefaultFamilyID: tokenTestFamily,
	}))
	return s, payg.Record.ID
}

func makeTokenOrder(t *testing.T, s *Server, paygKeyID, id, pkgID string) store.PaymentOrder {
	t.Helper()
	o := store.PaymentOrder{
		ID: id, TenantID: store.DefaultTenantID, KeyID: paygKeyID, GoogleSub: tokenTestSub,
		AmountIDR: 259000, Status: store.PaymentPending, Provider: "sumopod", ProviderPaymentID: "pay-" + id,
		PaymentLinkURL: "https://pay/" + id, CreatedAt: time.Now(), UpdatedAt: time.Now(),
		Product: store.ProductToken, TokenPackageID: pkgID,
	}
	require.NoError(t, s.db.PaymentOrders().Create(t.Context(), o))
	return o
}

func payTokenOrder(t *testing.T, s *Server, paygKeyID, id, pkgID string) bool {
	t.Helper()
	o := makeTokenOrder(t, s, paygKeyID, id, pkgID)
	applied, err := s.markTokenOrderPaid(t.Context(), o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	return applied
}

// familyBalance returns the test user's balance in a family and its budget.
func familyBalance(t *testing.T, s *Server, familyID string) (store.TokenFamilyBalance, store.Budget) {
	t.Helper()
	return familyBalanceOf(t, s, tokenTestSub, familyID)
}

// familyBalanceOf returns the balance of a user's oldest token key in a
// family and its budget.
func familyBalanceOf(t *testing.T, s *Server, googleSub, familyID string) (store.TokenFamilyBalance, store.Budget) {
	t.Helper()
	tk, err := tokenKeyBySub(t.Context(), s.db, googleSub)
	require.NoError(t, err)
	return familyBalanceOfKey(t, s, tk.KeyID, familyID)
}

// tokenKeyBySub returns a portal user's oldest token key, or
// store.ErrNotFound when the user has none.
func tokenKeyBySub(ctx context.Context, db *store.DB, sub string) (store.TokenKey, error) {
	keys, err := db.TokenKeys().ListBySub(ctx, sub)
	if err != nil {
		return store.TokenKey{}, err
	}
	if len(keys) == 0 {
		return store.TokenKey{}, store.ErrNotFound
	}
	return keys[0], nil
}

// familyBalanceOfKey returns a token key's balance in a family and its
// budget.
func familyBalanceOfKey(t *testing.T, s *Server, keyID, familyID string) (store.TokenFamilyBalance, store.Budget) {
	t.Helper()
	bals, err := s.db.TokenFamilyBalances().ListByKey(t.Context(), keyID)
	require.NoError(t, err)
	for _, b := range bals {
		if b.FamilyID != familyID {
			continue
		}
		bud, err := s.budgets.Get(t.Context(), b.BudgetID)
		require.NoError(t, err)
		require.Equal(t, store.ScopeTokenFamily, bud.ScopeKind)
		require.Equal(t, b.ID, bud.ScopeID)
		return b, bud
	}
	require.FailNow(t, "no balance in family "+familyID)
	return store.TokenFamilyBalance{}, store.Budget{}
}

// tokenBudget returns a key's own budget (the PAYG credit), or for a token
// key, which has none, the default family's token budget.
func tokenBudget(t *testing.T, s *Server, keyID string) store.Budget {
	t.Helper()
	own, err := s.budgets.ListByScope(t.Context(), store.ScopeAPIKey, keyID)
	require.NoError(t, err)
	if len(own) > 0 {
		return own[0]
	}
	_, err = s.db.TokenKeys().Get(t.Context(), keyID)
	require.NoError(t, err)
	_, bud := familyBalanceOfKey(t, s, keyID, tokenTestFamily)
	return bud
}

// setTokenExpiry moves the default family balance's expiry and the key's,
// the way an elapsed period would.
func setTokenExpiry(t *testing.T, s *Server, at time.Time) {
	t.Helper()
	bal, _ := familyBalance(t, s, tokenTestFamily)
	tx, err := s.db.SQL().BeginTx(t.Context(), nil)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenFamilyBalances().SetExpiresOnTx(t.Context(), tx, bal.ID, at))
	require.NoError(t, s.db.TokenKeys().SetExpiresOnTx(t.Context(), tx, bal.KeyID, at))
	require.NoError(t, tx.Commit())
}

func recordTokens(t *testing.T, s *Server, id, keyID string, costMicros int64, tokens int) {
	t.Helper()
	recordFamilyTokens(t, s, id, keyID, tokenTestFamily, costMicros, tokens)
}

// recordFamilyTokens records usage drawn from the token key's balance in a
// family; a family without a balance records none.
func recordFamilyTokens(t *testing.T, s *Server, id, keyID, familyID string, costMicros int64, tokens int) {
	t.Helper()
	balanceID := ""
	if _, err := s.db.TokenKeys().Get(t.Context(), keyID); err == nil {
		bals, err := s.db.TokenFamilyBalances().ListByKey(t.Context(), keyID)
		require.NoError(t, err)
		for _, b := range bals {
			if b.FamilyID == familyID {
				balanceID = b.ID
			}
		}
	}
	require.NoError(t, s.usage.Record(t.Context(), store.UsageRecord{
		ID: id, TenantID: store.DefaultTenantID, APIKeyID: keyID, Provider: "p", Model: "gpt-6-luna",
		Status: "success", PromptTokens: tokens, CostMicros: costMicros, CreatedAt: time.Now().UTC(),
		TokenBalanceID: balanceID,
	}))
}

func TestTokenOrderFirstPurchaseCreatesKey(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	ctx := t.Context()
	require.True(t, payTokenOrder(t, s, paygKey, "t1", "tp-100m"))

	sub, err := tokenKeyBySub(ctx, s.db, tokenTestSub)
	require.NoError(t, err)
	require.NotEqual(t, paygKey, sub.KeyID)
	require.NotEmpty(t, sub.SealedKey.Ciphertext)
	require.WithinDuration(t, time.Now().Add(15*24*time.Hour), sub.ExpiresAt, time.Minute)

	key, err := s.identity.Get(ctx, sub.KeyID)
	require.NoError(t, err)
	require.Equal(t, "token:u@example.com", key.Name)

	own, err := s.budgets.ListByScope(ctx, store.ScopeAPIKey, sub.KeyID)
	require.NoError(t, err)
	require.Empty(t, own, "a token key has no api_key budget")
	b := tokenBudget(t, s, sub.KeyID)
	require.EqualValues(t, 100_000_000, b.LimitTokens)
	require.Zero(t, b.LimitMicros)
	require.Equal(t, "total", b.Period)
	require.True(t, b.HardCutoff)

	models, source, err := s.identity.Keys().EffectiveAllowedModels(ctx, sub.KeyID, key.PlanID)
	require.NoError(t, err)
	require.Equal(t, "plan", source)
	require.ElementsMatch(t, tokenpkg.DefaultModels, models)

	order, err := s.db.PaymentOrders().Get(ctx, "t1")
	require.NoError(t, err)
	require.Equal(t, store.PaymentCompleted, order.Status)
	require.EqualValues(t, 5_000_000, tokenBudget(t, s, paygKey).LimitMicros, "PAYG credit untouched")
}

func TestTokenOrderStacksWhileActive(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	require.True(t, payTokenOrder(t, s, paygKey, "t1", "tp-100m"))
	sub1, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)

	require.True(t, payTokenOrder(t, s, paygKey, "t2", "tp-50m"))
	sub2, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)
	require.Equal(t, sub1.KeyID, sub2.KeyID)
	require.True(t, sub1.ExpiresAt.Equal(sub2.ExpiresAt))
	require.EqualValues(t, 150_000_000, tokenBudget(t, s, sub2.KeyID).LimitTokens)
}

func TestTokenOrderAfterExpiryDropsRemainder(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	require.True(t, payTokenOrder(t, s, paygKey, "t1", "tp-100m"))
	sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)
	setTokenExpiry(t, s, time.Now().Add(-time.Hour))
	recordTokens(t, s, "u1", sub.KeyID, 0, 10_000_000)

	require.True(t, payTokenOrder(t, s, paygKey, "t2", "tp-20m"))
	got, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(15*24*time.Hour), got.ExpiresAt, time.Minute)
	require.EqualValues(t, 30_000_000, tokenBudget(t, s, sub.KeyID).LimitTokens)
}

func TestTokenDaysOrderAfterExpiryIsManual(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	require.True(t, payTokenOrder(t, s, paygKey, "t1", "tp-100m"))
	past := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	setTokenExpiry(t, s, past)

	require.False(t, payTokenOrder(t, s, paygKey, "t2", "tp-days-15"))
	order, err := s.db.PaymentOrders().Get(t.Context(), "t2")
	require.NoError(t, err)
	require.Equal(t, store.PaymentManual, order.Status)
	require.Contains(t, order.Reason, "no active package")
	require.True(t, strings.HasPrefix(order.Reason, "refund_required: "))

	sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)
	require.True(t, past.Equal(sub.ExpiresAt), "expiry unchanged")
	require.EqualValues(t, 100_000_000, tokenBudget(t, s, sub.KeyID).LimitTokens)
}

func TestTokenOrderDeletedPackageIsManual(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	o := makeTokenOrder(t, s, paygKey, "t1", "tp-50m")
	require.NoError(t, s.db.TokenPackages().Delete(t.Context(), "tp-50m"))

	applied, err := s.markTokenOrderPaid(t.Context(), o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	require.False(t, applied)
	order, err := s.db.PaymentOrders().Get(t.Context(), "t1")
	require.NoError(t, err)
	require.Equal(t, store.PaymentManual, order.Status)
	require.Contains(t, order.Reason, "refund_required: package deleted")

	_, err = tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.ErrorIs(t, err, store.ErrNotFound, "no key is created for a deleted package")
}

func TestTokenWebhookAppliesOnce(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	s.cfg.Payment.WebhookSecret = "whsec_" + base64.StdEncoding.EncodeToString([]byte("topsecret"))
	_ = makeTokenOrder(t, s, paygKey, "tw1", "tp-100m")

	payload := `{"event_type":"payment.completed","data":{"payment_id":"pay-tw1","order_id":"tw1","amount":259000,"status":"completed"}}`
	id, ts := "msg_t1", "1700000000"
	mac := hmac.New(sha256.New, []byte("topsecret"))
	mac.Write([]byte(id + "." + ts + "." + payload))
	sig := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	deliver := func() int {
		req := httptest.NewRequest(http.MethodPost, "/webhooks/sumopod", strings.NewReader(payload))
		req.Header.Set("Svix-Id", id)
		req.Header.Set("Svix-Timestamp", ts)
		req.Header.Set("Svix-Signature", sig)
		rec := httptest.NewRecorder()
		s.handleSumopodWebhook(rec, req)
		return rec.Code
	}
	require.Equal(t, http.StatusOK, deliver())
	require.Equal(t, http.StatusOK, deliver())

	sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)
	require.EqualValues(t, 100_000_000, tokenBudget(t, s, sub.KeyID).LimitTokens)
	require.EqualValues(t, 5_000_000, tokenBudget(t, s, paygKey).LimitMicros, "a token order never adds credit")
	topups, err := s.db.Topups().ListByKey(t.Context(), paygKey)
	require.NoError(t, err)
	require.Empty(t, topups)
}

func TestTokenAndCreditIsolation(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	require.True(t, payTokenOrder(t, s, paygKey, "t1", "tp-100m"))
	sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)

	recordTokens(t, s, "u-payg", paygKey, 1_000_000, 5_000_000)
	recordTokens(t, s, "u-token", sub.KeyID, 2_000_000, 7_000_000)

	bal, _ := familyBalance(t, s, tokenTestFamily)
	dec, err := s.budgetEngine.Check(t.Context(), budget.Scope{APIKeyID: sub.KeyID, TokenBalanceID: bal.ID})
	require.NoError(t, err)
	require.True(t, dec.Allowed)
	require.Len(t, dec.BudgetUsage, 1)
	require.EqualValues(t, 7_000_000, dec.BudgetUsage[0].TokenCount)

	dec, err = s.budgetEngine.Check(t.Context(), budget.Scope{APIKeyID: paygKey})
	require.NoError(t, err)
	require.True(t, dec.Allowed)
	require.Len(t, dec.BudgetUsage, 1)
	require.EqualValues(t, 1_000_000, dec.BudgetUsage[0].CostMicros)
}

func TestAdminApproveTokenOrder(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	_ = makeTokenOrder(t, s, paygKey, "ta1", "tp-100m")

	approve := func() int {
		req := httptest.NewRequest(http.MethodPost, "/payments/orders/ta1/approve", strings.NewReader(`{"reason":"bank transfer"}`))
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", "ta1")
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		rec := httptest.NewRecorder()
		s.adminApprovePaymentOrder(rec, req)
		return rec.Code
	}
	require.Equal(t, http.StatusOK, approve())
	require.Equal(t, http.StatusConflict, approve())

	sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)
	require.EqualValues(t, 100_000_000, tokenBudget(t, s, sub.KeyID).LimitTokens)
	require.EqualValues(t, 5_000_000, tokenBudget(t, s, paygKey).LimitMicros)
	order, err := s.db.PaymentOrders().Get(t.Context(), "ta1")
	require.NoError(t, err)
	require.Equal(t, store.PaymentManual, order.Status)
}

func TestCreditPaymentOrderRejectsTokenOrder(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	o := makeTokenOrder(t, s, paygKey, "tc1", "tp-100m")
	o.CreditMicros = 1_000_000
	_, _, applied, err := s.creditPaymentOrder(t.Context(), o, store.PaymentCompleted, "webhook", "")
	require.Error(t, err)
	require.False(t, applied)
	require.EqualValues(t, 5_000_000, tokenBudget(t, s, paygKey).LimitMicros)
}

func TestAdminCancelAndSummaryRecogniseTokenOrders(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	_ = makeTokenOrder(t, s, paygKey, "tx1", "tp-100m")
	require.True(t, payTokenOrder(t, s, paygKey, "tx2", "tp-50m"))

	req := httptest.NewRequest(http.MethodPost, "/payments/orders/tx1/cancel", strings.NewReader(`{"reason":"new link"}`))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", "tx1")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()
	s.adminCancelPaymentOrder(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = httptest.NewRecorder()
	s.adminPaymentSummary(rec, httptest.NewRequest(http.MethodGet, "/payments/summary", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var sum struct {
		TotalIDR    int64          `json:"total_idr"`
		TokenIDR    int64          `json:"token_total_idr"`
		TokenCounts map[string]int `json:"token_count_by_status"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sum))
	require.Zero(t, sum.TotalIDR, "token sales are not credit revenue")
	require.EqualValues(t, 259000, sum.TokenIDR)
	require.Equal(t, map[string]int{"cancelled": 1, "completed": 1}, sum.TokenCounts)
}

// A token key's budget must never be left at LimitTokens=0, which the budget
// engine reads as unlimited.
func TestTokenDaysOrderNeverLeavesUnlimitedBudget(t *testing.T) {
	t.Run("zeroed limit", func(t *testing.T) {
		s, paygKey := newTokenTestServer(t)
		require.True(t, payTokenOrder(t, s, paygKey, "t1", "tp-100m"))
		sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
		require.NoError(t, err)
		recordTokens(t, s, "u1", sub.KeyID, 0, 500)
		tx, err := s.db.SQL().BeginTx(t.Context(), nil)
		require.NoError(t, err)
		require.NoError(t, s.budgets.SetTokenLimitOnTx(t.Context(), tx, tokenBudget(t, s, sub.KeyID).ID, 0))
		require.NoError(t, tx.Commit())

		require.True(t, payTokenOrder(t, s, paygKey, "t2", "tp-days-15"))
		require.EqualValues(t, 500, tokenBudget(t, s, sub.KeyID).LimitTokens, "nothing remaining, not unlimited")
	})
	t.Run("deleted budget", func(t *testing.T) {
		s, paygKey := newTokenTestServer(t)
		require.True(t, payTokenOrder(t, s, paygKey, "t1", "tp-100m"))
		sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
		require.NoError(t, err)
		recordTokens(t, s, "u1", sub.KeyID, 0, 700)
		require.NoError(t, s.budgets.Delete(t.Context(), tokenBudget(t, s, sub.KeyID).ID))

		require.True(t, payTokenOrder(t, s, paygKey, "t2", "tp-days-15"))
		require.EqualValues(t, 700, tokenBudget(t, s, sub.KeyID).LimitTokens)

		require.True(t, payTokenOrder(t, s, paygKey, "t3", "tp-20m"))
		require.EqualValues(t, 20_000_700, tokenBudget(t, s, sub.KeyID).LimitTokens)
	})
	t.Run("deleted budget, nothing used", func(t *testing.T) {
		s, paygKey := newTokenTestServer(t)
		require.True(t, payTokenOrder(t, s, paygKey, "t1", "tp-100m"))
		sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
		require.NoError(t, err)
		require.NoError(t, s.budgets.Delete(t.Context(), tokenBudget(t, s, sub.KeyID).ID))

		require.True(t, payTokenOrder(t, s, paygKey, "t2", "tp-days-15"))
		require.Positive(t, tokenBudget(t, s, sub.KeyID).LimitTokens)
	})
}

func TestTokenOrderDeletedPortalUserIsManual(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	o := makeTokenOrder(t, s, paygKey, "t1", "tp-100m")
	require.NoError(t, s.db.PortalUsers().Delete(t.Context(), tokenTestSub))

	applied, err := s.markTokenOrderPaid(t.Context(), o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	require.False(t, applied)
	order, err := s.db.PaymentOrders().Get(t.Context(), "t1")
	require.NoError(t, err)
	require.Equal(t, store.PaymentManual, order.Status)
	require.Contains(t, order.Reason, "refund_required: portal user deleted")
	_, err = tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.ErrorIs(t, err, store.ErrNotFound)
}

// checkoutTokenOrder creates a tp-100m order through the portal checkout so
// it carries the package snapshot.
func checkoutTokenOrder(t *testing.T, s *Server, tok string) store.PaymentOrder {
	t.Helper()
	rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-100m","idempotency_key":"snap-1"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	o, err := s.db.PaymentOrders().Get(t.Context(), created["id"].(string))
	require.NoError(t, err)
	return o
}

func TestTokenOrderFulfilsSnapshotAfterPackageEdit(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	ctx := t.Context()
	o := checkoutTokenOrder(t, s, tok)

	p, err := s.db.TokenPackages().Get(ctx, "tp-100m")
	require.NoError(t, err)
	p.Tokens, p.Days, p.Kind = 10_000_000, 60, store.TokenPackageTokens
	require.NoError(t, s.db.TokenPackages().Update(ctx, p))

	applied, err := s.markTokenOrderPaid(ctx, o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	require.True(t, applied)
	sub, err := tokenKeyBySub(ctx, s.db, "gsub")
	require.NoError(t, err)
	require.EqualValues(t, 100_000_000, tokenBudget(t, s, sub.KeyID).LimitTokens, "tokens as bought")
	require.WithinDuration(t, time.Now().Add(15*24*time.Hour), sub.ExpiresAt, time.Minute, "days as bought")
}

func TestTokenOrderSnapshotWhenPackageDeleted(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	ctx := t.Context()
	o := checkoutTokenOrder(t, s, tok)
	require.NoError(t, s.db.TokenPackages().Delete(ctx, "tp-100m"))

	applied, err := s.markTokenOrderPaid(ctx, o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	require.True(t, applied)
	got, err := s.db.PaymentOrders().Get(ctx, o.ID)
	require.NoError(t, err)
	require.Equal(t, store.PaymentCompleted, got.Status)
	sub, err := tokenKeyBySub(ctx, s.db, "gsub")
	require.NoError(t, err)
	require.EqualValues(t, 100_000_000, tokenBudget(t, s, sub.KeyID).LimitTokens)
}
