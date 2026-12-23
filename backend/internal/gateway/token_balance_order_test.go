package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/currency"
	"github.com/mydisha/keirouter/backend/internal/payment"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// Package prices at the test rate of 16000 IDR per USD.
const (
	tp20mMicros    = 3_687_500 // 59000 IDR
	tpDays15Micros = 937_500   // 15000 IDR
	testRateMicros = 16_000_000_000
)

// balanceOrderServer is newTokenTestServer with token sales open, a fixed
// rate of 16000 IDR per USD and the seeded packages enabled in the default
// family. The test user's PAYG key holds 5 USD.
func balanceOrderServer(t *testing.T) (*Server, string) {
	t.Helper()
	s, payg := newTokenTestServer(t)
	ctx := t.Context()
	s.cfg.Payment.Enabled = true
	s.cfg.Payment.MinTopupIDR = 10000
	s.paymentClient = payment.NewClient("http://gw.invalid", "k")
	s.currencySvc = currency.New(s.db.Settings())
	_, err := s.currencySvc.Update(ctx, func(c *currency.Settings) { c.OverrideEnabled, c.OverrideRate = true, 16000 })
	require.NoError(t, err)
	for _, id := range []string{"tp-20m", "tp-100m", "tp-days-15"} {
		p, err := s.db.TokenPackages().Get(ctx, id)
		require.NoError(t, err)
		p.Enabled = true
		p.FamilyID = tokenTestFamily
		require.NoError(t, s.db.TokenPackages().Update(ctx, p))
	}
	return s, payg
}

func setPaygLimit(t *testing.T, s *Server, paygKeyID string, micros int64) {
	t.Helper()
	_, err := s.db.SQL().ExecContext(t.Context(),
		`UPDATE budgets SET limit_micros = ? WHERE scope_kind = 'api_key' AND scope_id = ?`, micros, paygKeyID)
	require.NoError(t, err)
	s.budgetEngine.InvalidateBudgetCacheForScope(store.ScopeAPIKey, paygKeyID)
}

func paygLimit(t *testing.T, s *Server, paygKeyID string) int64 {
	t.Helper()
	b, err := s.budgets.ListByScope(t.Context(), store.ScopeAPIKey, paygKeyID)
	require.NoError(t, err)
	require.Len(t, b, 1)
	return b[0].LimitMicros
}

func portalUser(t *testing.T, s *Server, sub string) store.PortalUser {
	t.Helper()
	u, err := s.db.PortalUsers().GetBySub(t.Context(), sub)
	require.NoError(t, err)
	return u
}

// addBalanceUser adds a portal user with a PAYG key holding micros.
func addBalanceUser(t *testing.T, s *Server, sub string, micros int64) string {
	t.Helper()
	ctx := t.Context()
	payg, err := s.identity.Create(ctx, store.DefaultTenantID, "", "portal:"+sub)
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, s.budgets.Create(ctx, store.Budget{
		ID: "b-" + sub, TenantID: store.DefaultTenantID, ScopeKind: store.ScopeAPIKey, ScopeID: payg.Record.ID,
		LimitMicros: micros, Period: "total", AlertPct: 80, HardCutoff: true, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, s.db.PortalUsers().Upsert(ctx, store.PortalUser{
		GoogleSub: sub, Email: sub + "@example.com", KeyID: payg.Record.ID, CreatedAt: now, UpdatedAt: now,
	}))
	return payg.Record.ID
}

func newBalanceInput(pkgID string) balanceOrderInput {
	return balanceOrderInput{
		PackageID: pkgID, TermsVersion: tokenpkg.TermsVersion,
		IdempotencyKey: uuid.NewString(), Source: store.OrderSourceAPI,
	}
}

func buyOK(t *testing.T, s *Server, sub string, in balanceOrderInput) balanceOrderResult {
	t.Helper()
	res, aerr := s.buyTokenPackageFromBalance(t.Context(), portalUser(t, s, sub), in)
	require.Nil(t, aerr, "%+v", aerr)
	return res
}

func buyErr(t *testing.T, s *Server, sub string, in balanceOrderInput, status int, code string) {
	t.Helper()
	_, aerr := s.buyTokenPackageFromBalance(t.Context(), portalUser(t, s, sub), in)
	require.NotNil(t, aerr)
	require.Equal(t, status, aerr.Status, "%+v", aerr)
	require.Equal(t, code, aerr.Code, "%+v", aerr)
}

func tokenOrdersOf(t *testing.T, s *Server, sub string) []store.PaymentOrder {
	t.Helper()
	orders, err := s.db.PaymentOrders().ListTokenOrdersBySub(t.Context(), sub)
	require.NoError(t, err)
	return orders
}

func tokenKeysOf(t *testing.T, s *Server, sub string) []store.TokenKey {
	t.Helper()
	keys, err := s.db.TokenKeys().ListBySub(t.Context(), sub)
	require.NoError(t, err)
	return keys
}

func limitAdjustmentsOf(t *testing.T, s *Server, keyID string) []store.KeyLimitAdjustment {
	t.Helper()
	adj, err := s.db.LimitAdjustments().ListByKey(t.Context(), keyID)
	require.NoError(t, err)
	return adj
}

func TestBalanceOrderNewKeyDebitsAndCreatesKey(t *testing.T) {
	s, payg := balanceOrderServer(t)
	ctx := t.Context()
	in := newBalanceInput("tp-20m")
	in.NewKeyName = "laptop"
	res := buyOK(t, s, tokenTestSub, in)

	require.False(t, res.Replayed)
	require.NotEmpty(t, res.Plaintext)
	require.NotEmpty(t, res.KeyID)
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
	bal, err := s.budgetEngine.BalanceMicros(ctx, store.ScopeAPIKey, payg)
	require.NoError(t, err)
	require.Equal(t, int64(5_000_000-tp20mMicros), bal)

	o, err := s.db.PaymentOrders().Get(ctx, res.Order.ID)
	require.NoError(t, err)
	require.Equal(t, store.PaymentCompleted, o.Status)
	require.Equal(t, store.PayMethodBalance, o.PayMethod)
	require.Equal(t, store.OrderSourceAPI, o.Source)
	require.Equal(t, store.ProductToken, o.Product)
	require.Equal(t, payg, o.KeyID)
	require.Equal(t, tokenTestSub, o.GoogleSub)
	require.Equal(t, int64(59000), o.BaseAmountIDR)
	require.Equal(t, int64(59000), o.AmountIDR)
	require.Equal(t, 0, o.DiscountPct)
	require.Equal(t, int64(tp20mMicros), o.BalanceMicros)
	require.Equal(t, int64(testRateMicros), o.FxRateMicros)
	require.Equal(t, int64(0), o.CreditMicros)
	require.Equal(t, res.KeyID, o.TokenKeyID)
	require.Equal(t, "laptop", o.TokenKeyName)
	require.Equal(t, "tok:"+tokenTestSub+":"+in.IdempotencyKey, o.IdempotencyKey)
	require.Equal(t, "tp-20m", o.TokenPackageID)
	require.Equal(t, string(store.TokenPackageTokens), o.TokenKind)
	require.Equal(t, int64(20_000_000), o.TokenAmount)
	require.Equal(t, tokenTestFamily, o.TokenFamilyID)
	require.Equal(t, tokenpkg.TermsVersion, o.TermsVersion)
	require.NotEmpty(t, o.TermsAcceptedAt)
	require.NotEmpty(t, o.PaidAt)
	require.Equal(t, "token-api", o.Actor)
	require.True(t, o.TokenNewKey)
	require.Equal(t, balanceOrderReason, o.Reason)
	require.Equal(t, o, res.Order)

	adj := limitAdjustmentsOf(t, s, payg)
	require.Len(t, adj, 1)
	require.Equal(t, int64(-tp20mMicros), adj[0].DeltaMicros)
	require.Equal(t, "token_order:"+o.ID, adj[0].Reason)
	require.Equal(t, "token_order:"+o.ID, adj[0].IdempotencyKey)
	require.Equal(t, "token-api", adj[0].Actor)
	require.Equal(t, int64(5_000_000), adj[0].LimitBeforeMicros)
	require.Equal(t, int64(5_000_000-tp20mMicros), adj[0].LimitAfterMicros)
	require.Equal(t, "b-payg", adj[0].BudgetID)

	k, err := s.db.TokenKeys().Get(ctx, res.KeyID)
	require.NoError(t, err)
	require.Equal(t, tokenTestSub, k.GoogleSub)
	require.Equal(t, "laptop", k.Name)
	authed, err := s.identity.Authenticate(ctx, res.Plaintext)
	require.NoError(t, err)
	require.Equal(t, res.KeyID, authed.ID)
	fb, fbud := familyBalanceOfKey(t, s, res.KeyID, tokenTestFamily)
	require.Equal(t, int64(20_000_000), fbud.LimitTokens)
	require.True(t, fb.ExpiresAt.After(time.Now()))
	state, err := s.tokenKeyState(ctx, authed)
	require.NoError(t, err)
	require.True(t, state.isToken)
	require.False(t, state.expired())
}

func TestBalanceOrderTopsUpOwnKey(t *testing.T) {
	s, payg := balanceOrderServer(t)
	setPaygLimit(t, s, payg, 12_000_000)
	first := buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))

	in := newBalanceInput("tp-20m")
	in.TargetKeyID = first.KeyID
	in.Source = store.OrderSourcePortal
	res := buyOK(t, s, tokenTestSub, in)
	require.Equal(t, first.KeyID, res.KeyID)
	require.Empty(t, res.Plaintext)
	require.Equal(t, first.KeyID, res.Order.TokenKeyID)
	require.Equal(t, "portal", res.Order.Actor)
	require.Equal(t, store.OrderSourcePortal, res.Order.Source)
	require.False(t, res.Order.TokenNewKey)
	require.Len(t, tokenKeysOf(t, s, tokenTestSub), 1)
	_, fbud := familyBalanceOfKey(t, s, first.KeyID, tokenTestFamily)
	require.Equal(t, int64(40_000_000), fbud.LimitTokens)
	require.Equal(t, int64(12_000_000-2*tp20mMicros), paygLimit(t, s, payg))
}

func TestBalanceOrderPortalNewKeyBesideExistingKey(t *testing.T) {
	// A portal purchase that names no key makes a new key even when the user
	// holds exactly one: the legacy one-key rule is for gateway checkouts.
	s, payg := balanceOrderServer(t)
	setPaygLimit(t, s, payg, 12_000_000)
	first := buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))
	in := newBalanceInput("tp-20m")
	in.Source = store.OrderSourcePortal
	res := buyOK(t, s, tokenTestSub, in)
	require.NotEqual(t, first.KeyID, res.KeyID)
	require.NotEmpty(t, res.Plaintext)
	require.Len(t, tokenKeysOf(t, s, tokenTestSub), 2)
}

func TestBalanceOrderOtherUsersKeyIs404(t *testing.T) {
	s, payg := balanceOrderServer(t)
	addBalanceUser(t, s, "sub-b", 5_000_000)
	other := buyOK(t, s, "sub-b", newBalanceInput("tp-20m"))

	in := newBalanceInput("tp-20m")
	in.TargetKeyID = other.KeyID
	buyErr(t, s, tokenTestSub, in, http.StatusNotFound, "key_not_found")
	in = newBalanceInput("tp-20m")
	in.TargetKeyID = "no-such-key"
	buyErr(t, s, tokenTestSub, in, http.StatusNotFound, "key_not_found")
	// The PAYG key is not a token key either.
	in = newBalanceInput("tp-20m")
	in.TargetKeyID = payg
	buyErr(t, s, tokenTestSub, in, http.StatusNotFound, "key_not_found")

	require.Equal(t, int64(5_000_000), paygLimit(t, s, payg))
	require.Empty(t, tokenOrdersOf(t, s, tokenTestSub))
	require.Empty(t, limitAdjustmentsOf(t, s, payg))
}

func TestBalanceOrderInsufficientIs402NoSideEffects(t *testing.T) {
	s, payg := balanceOrderServer(t)
	setPaygLimit(t, s, payg, 1_000_000)
	buyErr(t, s, tokenTestSub, newBalanceInput("tp-20m"), http.StatusPaymentRequired, "insufficient_balance")

	require.Equal(t, int64(1_000_000), paygLimit(t, s, payg))
	require.Empty(t, tokenOrdersOf(t, s, tokenTestSub))
	require.Empty(t, tokenKeysOf(t, s, tokenTestSub))
	require.Empty(t, limitAdjustmentsOf(t, s, payg))
}

func TestBalanceOrderIdempotentReplay(t *testing.T) {
	s, payg := balanceOrderServer(t)
	in := newBalanceInput("tp-20m")
	in.NewKeyName = "ci"
	first := buyOK(t, s, tokenTestSub, in)
	again := buyOK(t, s, tokenTestSub, in)

	require.True(t, again.Replayed)
	require.Empty(t, again.Plaintext)
	require.Equal(t, first.Order.ID, again.Order.ID)
	require.Equal(t, first.KeyID, again.KeyID)
	require.Len(t, tokenOrdersOf(t, s, tokenTestSub), 1)
	require.Len(t, limitAdjustmentsOf(t, s, payg), 1)
	require.Len(t, tokenKeysOf(t, s, tokenTestSub), 1)
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))

	// A top-up replays the same way.
	setPaygLimit(t, s, payg, 10_000_000)
	top := newBalanceInput("tp-days-15")
	top.TargetKeyID = first.KeyID
	a := buyOK(t, s, tokenTestSub, top)
	b := buyOK(t, s, tokenTestSub, top)
	require.False(t, a.Replayed)
	require.True(t, b.Replayed)
	require.Equal(t, a.Order.ID, b.Order.ID)
	require.Equal(t, int64(10_000_000-tpDays15Micros), paygLimit(t, s, payg))
}

func TestBalanceOrderIdempotencyConflict(t *testing.T) {
	s, payg := balanceOrderServer(t)
	setPaygLimit(t, s, payg, 20_000_000)
	in := newBalanceInput("tp-20m")
	first := buyOK(t, s, tokenTestSub, in)

	other := in
	other.PackageID = "tp-days-15"
	buyErr(t, s, tokenTestSub, other, http.StatusConflict, "idempotency_conflict")
	other = in
	other.TargetKeyID = first.KeyID
	buyErr(t, s, tokenTestSub, other, http.StatusConflict, "idempotency_conflict")
	other = in
	other.NewKeyName = "renamed"
	buyErr(t, s, tokenTestSub, other, http.StatusConflict, "idempotency_conflict")

	// A key first used for a top-up conflicts with a new-key request.
	top := newBalanceInput("tp-days-15")
	top.TargetKeyID = first.KeyID
	buyOK(t, s, tokenTestSub, top)
	asNew := top
	asNew.TargetKeyID = ""
	buyErr(t, s, tokenTestSub, asNew, http.StatusConflict, "idempotency_conflict")

	require.Len(t, tokenOrdersOf(t, s, tokenTestSub), 2)
	require.Equal(t, int64(20_000_000-tp20mMicros-tpDays15Micros), paygLimit(t, s, payg))
}

func TestBalanceOrderIdempotencyScopedPerUser(t *testing.T) {
	s, payg := balanceOrderServer(t)
	paygB := addBalanceUser(t, s, "sub-b", 5_000_000)
	in := newBalanceInput("tp-20m")
	a := buyOK(t, s, tokenTestSub, in)
	b := buyOK(t, s, "sub-b", in)
	require.False(t, b.Replayed)
	require.NotEqual(t, a.Order.ID, b.Order.ID)
	require.NotEmpty(t, b.Plaintext)
	require.Equal(t, "sub-b", b.Order.GoogleSub)
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, paygB))
}

func TestBalanceOrderRequiresIdempotencyKeyFromAPI(t *testing.T) {
	s, payg := balanceOrderServer(t)
	in := newBalanceInput("tp-20m")
	in.IdempotencyKey = ""
	buyErr(t, s, tokenTestSub, in, http.StatusBadRequest, "idempotency_key_required")

	// The portal must send one too: a key made up per request would let a
	// double click buy twice.
	in.Source = store.OrderSourcePortal
	buyErr(t, s, tokenTestSub, in, http.StatusBadRequest, "idempotency_key_required")
	require.Equal(t, int64(5_000_000), paygLimit(t, s, payg))

	in.Source = "mobile"
	in.IdempotencyKey = uuid.NewString()
	_, aerr := s.buyTokenPackageFromBalance(t.Context(), portalUser(t, s, tokenTestSub), in)
	require.NotNil(t, aerr)
	require.Equal(t, http.StatusBadRequest, aerr.Status)
}

func TestBalanceOrderRefusals(t *testing.T) {
	s, payg := balanceOrderServer(t)
	in := newBalanceInput("tp-20m")
	in.TermsVersion = "old"
	buyErr(t, s, tokenTestSub, in, http.StatusBadRequest, "terms_not_accepted")

	buyErr(t, s, tokenTestSub, newBalanceInput("no-such-pkg"), http.StatusNotFound, "package_not_found")

	p, err := s.db.TokenPackages().Get(t.Context(), "tp-20m")
	require.NoError(t, err)
	p.PriceIDR = 0
	require.NoError(t, s.db.TokenPackages().Update(t.Context(), p))
	buyErr(t, s, tokenTestSub, newBalanceInput("tp-20m"), http.StatusNotFound, "package_not_found")

	// A days package needs an active package in its family.
	buyErr(t, s, tokenTestSub, newBalanceInput("tp-days-15"), http.StatusConflict, "no_active_package")

	require.NoError(t, tokenpkg.Save(t.Context(), s.db.Settings(), tokenpkg.Settings{
		Enabled: false, PlanID: tokenpkg.DefaultPlanID, DefaultFamilyID: tokenTestFamily,
	}))
	buyErr(t, s, tokenTestSub, newBalanceInput("tp-100m"), http.StatusServiceUnavailable, "not_on_sale")
	require.Equal(t, int64(5_000_000), paygLimit(t, s, payg))
	require.Empty(t, tokenOrdersOf(t, s, tokenTestSub))
}

func TestBalanceOrderConcurrentNeverOverspends(t *testing.T) {
	s, payg := balanceOrderServer(t)
	setPaygLimit(t, s, payg, 3*tp20mMicros+1_000_000)
	paygB := addBalanceUser(t, s, "sub-b", 3*tp20mMicros+1_000_000)
	user := portalUser(t, s, tokenTestSub)
	userB := portalUser(t, s, "sub-b")

	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, refused := map[string]int{}, map[string]int{}
	for i := 0; i < 20; i++ {
		u := user
		if i%2 == 1 {
			u = userB
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, aerr := s.buyTokenPackageFromBalance(context.Background(), u, newBalanceInput("tp-20m"))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case aerr == nil:
				ok[u.GoogleSub]++
			case aerr.Code == "insufficient_balance":
				refused[u.GoogleSub]++
			default:
				t.Errorf("unexpected error: %+v", aerr)
			}
		}()
	}
	wg.Wait()
	for sub, key := range map[string]string{tokenTestSub: payg, "sub-b": paygB} {
		require.Equal(t, 3, ok[sub], sub)
		require.Equal(t, 7, refused[sub], sub)
		require.Len(t, tokenOrdersOf(t, s, sub), 3)
		require.Equal(t, int64(1_000_000), paygLimit(t, s, key))
		bal, err := s.budgetEngine.BalanceMicros(t.Context(), store.ScopeAPIKey, key)
		require.NoError(t, err)
		require.Equal(t, int64(1_000_000), bal)
	}
}

func TestBalanceOrderRacingRequestsNeverOverspends(t *testing.T) {
	s, payg := balanceOrderServer(t)
	ctx := t.Context()
	scope := budget.Scope{TenantID: store.DefaultTenantID, APIKeyID: payg}

	// 2 USD held by in-flight requests leaves 3 USD: not enough.
	held, err := s.budgetEngine.Reserve(ctx, scope, budget.Estimate{Micros: 2_000_000})
	require.NoError(t, err)
	buyErr(t, s, tokenTestSub, newBalanceInput("tp-20m"), http.StatusPaymentRequired, "insufficient_balance")
	require.Equal(t, int64(5_000_000), paygLimit(t, s, payg))
	s.budgetEngine.Release(budget.Scope{TenantID: store.DefaultTenantID, APIKeyID: payg, Reservation: held.ID})

	// Requests and a purchase racing: what is held plus what is bought never
	// exceeds the 5 USD.
	var wg sync.WaitGroup
	var mu sync.Mutex
	var reservedOK int64
	bought := false
	start := make(chan struct{})
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := s.budgetEngine.Reserve(context.Background(), scope, budget.Estimate{Micros: 1_000_000}); err == nil {
				mu.Lock()
				reservedOK += 1_000_000
				mu.Unlock()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		_, aerr := s.buyTokenPackageFromBalance(context.Background(), portalUser(t, s, tokenTestSub), newBalanceInput("tp-20m"))
		if aerr == nil {
			mu.Lock()
			bought = true
			mu.Unlock()
		} else if aerr.Code != "insufficient_balance" {
			t.Errorf("unexpected error: %+v", aerr)
		}
	}()
	close(start)
	wg.Wait()
	spent := reservedOK
	if bought {
		spent += tp20mMicros
		require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
	} else {
		require.Equal(t, int64(5_000_000), paygLimit(t, s, payg))
	}
	require.LessOrEqual(t, spent, int64(5_000_000))
	bal, err := s.budgetEngine.BalanceMicros(ctx, store.ScopeAPIKey, payg)
	require.NoError(t, err)
	require.GreaterOrEqual(t, bal, int64(0))
}

// insertTokenKeys gives sub n token keys without the argon2 cost of real
// key generation.
func insertTokenKeys(t *testing.T, s *Server, sub string, n int) {
	t.Helper()
	ctx := t.Context()
	now := time.Now()
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("tk-%s-%d", sub, i)
		require.NoError(t, s.identity.Keys().Create(ctx, store.APIKey{
			ID: id, TenantID: store.DefaultTenantID, PlanID: tokenpkg.DefaultPlanID, Name: "token:" + sub,
			KeyHash: "x", LookupHash: "lookup-" + id, Display: "kr-..." + id, CreatedAt: now,
		}))
		tx, err := s.db.SQL().BeginTx(ctx, nil)
		require.NoError(t, err)
		require.NoError(t, s.db.TokenKeys().CreateOnTx(ctx, tx, store.TokenKey{
			KeyID: id, GoogleSub: sub, ExpiresAt: now, CreatedAt: now, UpdatedAt: now,
		}))
		require.NoError(t, tx.Commit())
	}
}

func TestBalanceOrderTokenKeyLimit(t *testing.T) {
	t.Run("default 100", func(t *testing.T) {
		s, payg := balanceOrderServer(t)
		insertTokenKeys(t, s, tokenTestSub, store.DefaultTokenKeyLimit)
		buyErr(t, s, tokenTestSub, newBalanceInput("tp-20m"), http.StatusConflict, "token_key_limit")
		require.Equal(t, int64(5_000_000), paygLimit(t, s, payg))
		// Topping up a key the user already has is still allowed.
		in := newBalanceInput("tp-20m")
		in.TargetKeyID = fmt.Sprintf("tk-%s-0", tokenTestSub)
		buyOK(t, s, tokenTestSub, in)
	})
	t.Run("admin limit", func(t *testing.T) {
		s, payg := balanceOrderServer(t)
		setPaygLimit(t, s, payg, 100_000_000)
		stale := portalUser(t, s, tokenTestSub)
		require.NoError(t, s.db.PortalUsers().SetTokenKeyLimit(t.Context(), tokenTestSub, 3))
		buy := func() *apiErr {
			_, aerr := s.buyTokenPackageFromBalance(t.Context(), stale, newBalanceInput("tp-20m"))
			return aerr
		}
		for i := 0; i < 3; i++ {
			require.Nil(t, buy())
		}
		aerr := buy()
		require.NotNil(t, aerr)
		require.Equal(t, "token_key_limit", aerr.Code)
		require.Equal(t, http.StatusConflict, aerr.Status)
		require.Len(t, tokenKeysOf(t, s, tokenTestSub), 3)
		require.Equal(t, int64(100_000_000-3*tp20mMicros), paygLimit(t, s, payg))

		// The caller's copy of the user is stale; the limit is read fresh.
		require.NoError(t, s.db.PortalUsers().SetTokenKeyLimit(t.Context(), tokenTestSub, 5))
		require.Nil(t, buy())
		require.Len(t, tokenKeysOf(t, s, tokenTestSub), 4)
	})
}

func TestBalanceOrderDisabledTargetKey(t *testing.T) {
	s, payg := balanceOrderServer(t)
	setPaygLimit(t, s, payg, 10_000_000)
	first := buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))
	require.NoError(t, s.identity.SetDisabled(t.Context(), first.KeyID, true))
	in := newBalanceInput("tp-20m")
	in.TargetKeyID = first.KeyID
	buyErr(t, s, tokenTestSub, in, http.StatusConflict, "token_key_disabled")
	require.Equal(t, int64(10_000_000-tp20mMicros), paygLimit(t, s, payg))
	require.Len(t, tokenOrdersOf(t, s, tokenTestSub), 1)
}

func TestBalanceOrderDisabledPaygKey(t *testing.T) {
	s, payg := balanceOrderServer(t)
	require.NoError(t, s.identity.SetDisabled(t.Context(), payg, true))
	buyErr(t, s, tokenTestSub, newBalanceInput("tp-20m"), http.StatusConflict, "payg_key_disabled")
	require.Equal(t, int64(5_000_000), paygLimit(t, s, payg))
	require.Empty(t, tokenOrdersOf(t, s, tokenTestSub))
	require.Empty(t, tokenKeysOf(t, s, tokenTestSub))
}

func TestBalanceOrderAppliesDiscountAtPurchaseTime(t *testing.T) {
	s, payg := balanceOrderServer(t)
	setPaygLimit(t, s, payg, 10_000_000)
	stale := portalUser(t, s, tokenTestSub)
	first, aerr := s.buyTokenPackageFromBalance(t.Context(), stale, newBalanceInput("tp-20m"))
	require.Nil(t, aerr)
	require.Equal(t, int64(59000), first.Order.AmountIDR)

	require.NoError(t, s.db.PortalUsers().SetTokenDiscountPct(t.Context(), tokenTestSub, 10))
	second, aerr := s.buyTokenPackageFromBalance(t.Context(), stale, newBalanceInput("tp-20m"))
	require.Nil(t, aerr)
	require.Equal(t, int64(53100), second.Order.AmountIDR)
	require.Equal(t, int64(59000), second.Order.BaseAmountIDR)
	require.Equal(t, 10, second.Order.DiscountPct)
	require.Equal(t, int64(3_318_750), second.Order.BalanceMicros)
	require.Equal(t, int64(10_000_000-tp20mMicros-3_318_750), paygLimit(t, s, payg))

	again, err := s.db.PaymentOrders().Get(t.Context(), first.Order.ID)
	require.NoError(t, err)
	require.Equal(t, int64(59000), again.AmountIDR)
	require.Equal(t, 0, again.DiscountPct)
	require.Equal(t, int64(tp20mMicros), again.BalanceMicros)
}

func TestQuoteUsesDiscountAndGatewayMinimum(t *testing.T) {
	s, payg := balanceOrderServer(t)
	ctx := t.Context()
	require.NoError(t, s.db.PortalUsers().SetTokenDiscountPct(ctx, tokenTestSub, 10))
	user := portalUser(t, s, tokenTestSub)
	pkg, err := s.db.TokenPackages().Get(ctx, "tp-20m")
	require.NoError(t, err)

	q, err := s.quoteTokenPackage(ctx, user, pkg, nil)
	require.NoError(t, err)
	require.Equal(t, tokenQuote{
		PackageID: "tp-20m", NormalIDR: 59000, PayIDR: 53100, DiscountPct: 10,
		PayMicros: 3_318_750, RateMicros: testRateMicros,
		BalanceMicros: 5_000_000, BalanceAfterMicros: 5_000_000 - 3_318_750, GatewayAllowed: true,
	}, q)

	// In-flight holds count against the balance.
	_, err = s.budgetEngine.Reserve(ctx, budget.Scope{TenantID: store.DefaultTenantID, APIKeyID: payg}, budget.Estimate{Micros: 1_000_000})
	require.NoError(t, err)
	q, err = s.quoteTokenPackage(ctx, user, pkg, nil)
	require.NoError(t, err)
	require.Equal(t, int64(4_000_000), q.BalanceMicros)

	require.NoError(t, s.db.PortalUsers().SetTokenDiscountPct(ctx, tokenTestSub, 90))
	days, err := s.db.TokenPackages().Get(ctx, "tp-days-15")
	require.NoError(t, err)
	q, err = s.quoteTokenPackage(ctx, portalUser(t, s, tokenTestSub), days, nil)
	require.NoError(t, err)
	require.Equal(t, int64(1500), q.PayIDR)
	require.False(t, q.GatewayAllowed, "1500 IDR is under the 10000 IDR gateway minimum")

	s.currencySvc = nil
	_, err = s.quoteTokenPackage(ctx, user, pkg, nil)
	var aerr *apiErr
	require.True(t, errors.As(err, &aerr))
	require.Equal(t, "rate_unavailable", aerr.Code)
	require.Equal(t, http.StatusServiceUnavailable, aerr.Status)
}

func TestFinanceSeparatesBalancePaidTokenOrders(t *testing.T) {
	s, payg := balanceOrderServer(t)
	ctx := t.Context()
	before, err := s.db.Usage().OutstandingPortalCredit(ctx, store.DefaultTenantID)
	require.NoError(t, err)
	require.Equal(t, int64(5_000_000), before)

	res := buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))
	require.True(t, payTokenOrder(t, s, payg, "gw-1", "tp-100m"))

	after, err := s.db.Usage().OutstandingPortalCredit(ctx, store.DefaultTenantID)
	require.NoError(t, err)
	require.Equal(t, before-res.Order.BalanceMicros, after)

	rep, err := s.financeLoader().Report(ctx, "all")
	require.NoError(t, err)
	require.Equal(t, int64(0), rep.Overview.CreditInIDR, "a balance purchase is not a credit top-up")
	require.Equal(t, int64(0), rep.Overview.PaidOrders)
	require.Equal(t, int64(259000), rep.Overview.TokenInIDR)
	require.Equal(t, int64(1), rep.Overview.TokenOrders)
	require.Equal(t, int64(59000), rep.Overview.TokenFromBalanceIDR)
	require.Equal(t, int64(1), rep.Overview.TokenFromBalanceOrders)
	view := overviewView(rep.Overview)
	require.Equal(t, int64(59000), view["token_from_balance_idr"])
	require.Equal(t, int64(1), view["token_from_balance_orders"])
	require.Equal(t, int64(259000), view["token_in_idr"])
	require.Equal(t, int64(0), view["credit_in_idr"])
	require.Equal(t, int64(0), view["paid_orders"])
}

func TestBalanceOrderIsNeverSettledAgain(t *testing.T) {
	s, payg := balanceOrderServer(t)
	ctx := t.Context()
	res := buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))

	// Even a balance order that reads as settleable (a stale copy, or a
	// status edited by hand) is refused by the webhook and admin paths.
	_, err := s.db.SQL().ExecContext(ctx, `UPDATE payment_orders SET status = 'pending' WHERE id = ?`, res.Order.ID)
	require.NoError(t, err)
	o, err := s.db.PaymentOrders().Get(ctx, res.Order.ID)
	require.NoError(t, err)
	for _, to := range []store.PaymentOrderStatus{store.PaymentCompleted, store.PaymentManual} {
		applied, err := s.markTokenOrderPaid(ctx, o, to, "webhook", "")
		require.Error(t, err)
		require.False(t, applied)
	}
	for _, h := range []http.HandlerFunc{s.adminApprovePaymentOrder, s.adminCancelPaymentOrder} {
		req := httptest.NewRequest(http.MethodPost, "/payments/orders/x", strings.NewReader(`{"reason":"r"}`))
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", o.ID)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		rec := httptest.NewRecorder()
		h(rec, req)
		require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	}
	_, fbud := familyBalanceOfKey(t, s, res.KeyID, tokenTestFamily)
	require.Equal(t, int64(20_000_000), fbud.LimitTokens)
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
	again, err := s.db.PaymentOrders().Get(ctx, res.Order.ID)
	require.NoError(t, err)
	require.Equal(t, store.PaymentPending, again.Status)
}

func TestBalanceOrderAmbiguousCommitReplaysWithoutSecondDebit(t *testing.T) {
	t.Run("committed then error", func(t *testing.T) {
		s, payg := balanceOrderServer(t)
		calls := 0
		s.balanceOrderAfterCommit = func() error {
			calls++
			return context.DeadlineExceeded
		}
		in := newBalanceInput("tp-20m")
		first, aerr := s.buyTokenPackageFromBalance(t.Context(), portalUser(t, s, tokenTestSub), in)
		require.Nil(t, aerr, "%+v", aerr)
		require.Equal(t, 1, calls)
		require.NotEmpty(t, first.Order.ID)
		// The commit did land: this request created the key.
		require.False(t, first.Replayed)
		require.NotEmpty(t, first.Plaintext)

		again := buyOK(t, s, tokenTestSub, in)
		require.True(t, again.Replayed)
		require.Empty(t, again.Plaintext)
		require.Equal(t, first.Order.ID, again.Order.ID)
		require.Equal(t, 1, calls, "a replay never reaches the debit")
		require.Len(t, tokenOrdersOf(t, s, tokenTestSub), 1)
		require.Len(t, limitAdjustmentsOf(t, s, payg), 1)
		require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
	})
	t.Run("error before commit", func(t *testing.T) {
		s, payg := balanceOrderServer(t)
		s.balanceOrderBeforeCommit = func() error { return context.DeadlineExceeded }
		in := newBalanceInput("tp-20m")
		_, aerr := s.buyTokenPackageFromBalance(t.Context(), portalUser(t, s, tokenTestSub), in)
		require.NotNil(t, aerr)
		require.Empty(t, tokenOrdersOf(t, s, tokenTestSub))
		require.Empty(t, tokenKeysOf(t, s, tokenTestSub))
		require.Equal(t, int64(5_000_000), paygLimit(t, s, payg))

		s.balanceOrderBeforeCommit = nil
		res := buyOK(t, s, tokenTestSub, in)
		require.False(t, res.Replayed)
		require.Len(t, limitAdjustmentsOf(t, s, payg), 1)
		require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
	})
}

func TestBalanceOrderWorksWithGatewayOff(t *testing.T) {
	s, payg := balanceOrderServer(t)
	s.cfg.Payment.Enabled = false
	s.paymentClient = nil
	res := buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))
	require.NotEmpty(t, res.Plaintext)
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
}

func TestBalanceOrderKeyName(t *testing.T) {
	s, payg := balanceOrderServer(t)
	setPaygLimit(t, s, payg, 20_000_000)
	in := newBalanceInput("tp-20m")
	in.NewKeyName = strings.Repeat("a", 81)
	buyErr(t, s, tokenTestSub, in, http.StatusBadRequest, "invalid_name")
	// Spaces around the name do not count; characters, not bytes, do.
	in.NewKeyName = "  " + strings.Repeat("é", 80) + "  "
	res := buyOK(t, s, tokenTestSub, in)
	require.Equal(t, strings.Repeat("é", 80), res.Order.TokenKeyName)
	in = newBalanceInput("tp-20m")
	res = buyOK(t, s, tokenTestSub, in)
	require.Empty(t, res.Order.TokenKeyName)
	require.Len(t, tokenKeysOf(t, s, tokenTestSub), 2)
}

func TestBalanceOrderReplayAfterSalesCloseOrTermsChange(t *testing.T) {
	s, _ := balanceOrderServer(t)
	in := newBalanceInput("tp-20m")
	first := buyOK(t, s, tokenTestSub, in)
	require.NoError(t, tokenpkg.Save(t.Context(), s.db.Settings(), tokenpkg.Settings{
		Enabled: false, PlanID: tokenpkg.DefaultPlanID, DefaultFamilyID: tokenTestFamily,
	}))
	again := in
	again.TermsVersion = "older"
	res := buyOK(t, s, tokenTestSub, again)
	require.True(t, res.Replayed)
	require.Equal(t, first.Order.ID, res.Order.ID)
	// A new key while sales are closed is refused.
	buyErr(t, s, tokenTestSub, newBalanceInput("tp-20m"), http.StatusServiceUnavailable, "not_on_sale")
}

func TestBalanceOrderLimitLoweredBeforeApply(t *testing.T) {
	t.Run("lowered", func(t *testing.T) {
		s, payg := balanceOrderServer(t)
		once := false
		// An admin lowers the limit after the engine checked it.
		s.balanceOrderBeforeApply = func() {
			if once {
				return
			}
			once = true
			_, err := s.db.SQL().ExecContext(context.Background(),
				`UPDATE budgets SET limit_micros = 4000000 WHERE id = 'b-payg'`)
			require.NoError(t, err)
		}
		in := newBalanceInput("tp-20m")
		buyErr(t, s, tokenTestSub, in, http.StatusConflict, "balance_changed")
		require.Equal(t, int64(4_000_000), paygLimit(t, s, payg))
		require.Empty(t, tokenOrdersOf(t, s, tokenTestSub))
		require.Empty(t, tokenKeysOf(t, s, tokenTestSub))
		require.Empty(t, limitAdjustmentsOf(t, s, payg))

		// The retry checks the new limit and still fits.
		res := buyOK(t, s, tokenTestSub, in)
		require.False(t, res.Replayed)
		require.Equal(t, int64(4_000_000-tp20mMicros), paygLimit(t, s, payg))
	})
	t.Run("lowered below the price", func(t *testing.T) {
		s, payg := balanceOrderServer(t)
		once := false
		s.balanceOrderBeforeApply = func() {
			if once {
				return
			}
			once = true
			_, err := s.db.SQL().ExecContext(context.Background(),
				`UPDATE budgets SET limit_micros = 1000000 WHERE id = 'b-payg'`)
			require.NoError(t, err)
		}
		in := newBalanceInput("tp-20m")
		buyErr(t, s, tokenTestSub, in, http.StatusConflict, "balance_changed")
		buyErr(t, s, tokenTestSub, in, http.StatusPaymentRequired, "insufficient_balance")
		require.Equal(t, int64(1_000_000), paygLimit(t, s, payg))
	})
	t.Run("raised", func(t *testing.T) {
		s, payg := balanceOrderServer(t)
		s.balanceOrderBeforeApply = func() {
			_, err := s.db.SQL().ExecContext(context.Background(),
				`UPDATE budgets SET limit_micros = 6000000 WHERE id = 'b-payg'`)
			require.NoError(t, err)
		}
		buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))
		require.Equal(t, int64(6_000_000-tp20mMicros), paygLimit(t, s, payg))
	})
}

func TestBalanceOrderCallerGoneAfterCommit(t *testing.T) {
	s, payg := balanceOrderServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	s.balanceOrderAfterCommit = func() error {
		cancel()
		return context.Canceled
	}
	in := newBalanceInput("tp-20m")
	res, aerr := s.buyTokenPackageFromBalance(ctx, portalUser(t, s, tokenTestSub), in)
	require.Nil(t, aerr, "%+v", aerr)
	require.False(t, res.Replayed)
	require.NotEmpty(t, res.Plaintext)
	require.Equal(t, res.KeyID, res.Order.TokenKeyID)
	stored, err := s.db.PaymentOrders().Get(t.Context(), res.Order.ID)
	require.NoError(t, err)
	require.Equal(t, stored, res.Order)

	s.balanceOrderAfterCommit = nil
	again := buyOK(t, s, tokenTestSub, in)
	require.True(t, again.Replayed)
	require.Len(t, limitAdjustmentsOf(t, s, payg), 1)
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
}

// A committed purchase whose order cannot be read back is answered from
// what was written, with the key it went to.
func TestBalanceOrderReadBackFailureAnswersFromWrittenOrder(t *testing.T) {
	s, payg := balanceOrderServer(t)
	ctx := t.Context()
	s.balanceOrderAfterCommit = func() error {
		_, err := s.db.SQL().ExecContext(ctx, `ALTER TABLE payment_orders RENAME TO payment_orders_hidden`)
		return err
	}
	res, aerr := s.buyTokenPackageFromBalance(ctx, portalUser(t, s, tokenTestSub), newBalanceInput("tp-20m"))
	s.balanceOrderAfterCommit = nil
	_, err := s.db.SQL().ExecContext(ctx, `ALTER TABLE payment_orders_hidden RENAME TO payment_orders`)
	require.NoError(t, err)
	require.Nil(t, aerr, "%+v", aerr)
	require.False(t, res.Replayed)
	require.NotEmpty(t, res.Plaintext)
	require.NotEmpty(t, res.KeyID)
	require.Equal(t, res.KeyID, res.Order.TokenKeyID, "the fallback names the key")
	require.Equal(t, store.PaymentCompleted, res.Order.Status)

	stored, err := s.db.PaymentOrders().Get(ctx, res.Order.ID)
	require.NoError(t, err)
	require.Equal(t, stored.TokenKeyID, res.Order.TokenKeyID)
	require.Equal(t, stored.BalanceMicros, res.Order.BalanceMicros)
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
}

func TestBalanceOrderSameKeyConcurrently(t *testing.T) {
	s, payg := balanceOrderServer(t)
	user := portalUser(t, s, tokenTestSub)
	in := newBalanceInput("tp-20m")
	var wg sync.WaitGroup
	results := make([]balanceOrderResult, 2)
	errs := make([]*apiErr, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = s.buyTokenPackageFromBalance(context.Background(), user, in)
		}()
	}
	wg.Wait()
	require.Nil(t, errs[0])
	require.Nil(t, errs[1])
	require.Equal(t, results[0].Order.ID, results[1].Order.ID)
	require.NotEqual(t, results[0].Replayed, results[1].Replayed)
	require.Len(t, tokenOrdersOf(t, s, tokenTestSub), 1)
	require.Len(t, limitAdjustmentsOf(t, s, payg), 1)
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
}

func TestBalanceOrderConcurrentNewKeysAtLimit(t *testing.T) {
	s, payg := balanceOrderServer(t)
	setPaygLimit(t, s, payg, 100_000_000)
	require.NoError(t, s.db.PortalUsers().SetTokenKeyLimit(t.Context(), tokenTestSub, 3))
	insertTokenKeys(t, s, tokenTestSub, 2)
	user := portalUser(t, s, tokenTestSub)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, limited := 0, 0
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, aerr := s.buyTokenPackageFromBalance(context.Background(), user, newBalanceInput("tp-20m"))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case aerr == nil:
				ok++
			case aerr.Code == "token_key_limit":
				limited++
			default:
				t.Errorf("unexpected error: %+v", aerr)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, 1, ok)
	require.Equal(t, 5, limited)
	require.Len(t, tokenKeysOf(t, s, tokenTestSub), 3)
	require.Equal(t, int64(100_000_000-tp20mMicros), paygLimit(t, s, payg))
}

func TestBalanceOrderWebhookChangesNothing(t *testing.T) {
	s, payg := balanceOrderServer(t)
	ctx := t.Context()
	s.cfg.Payment.WebhookToken = "whtok"
	res := buyOK(t, s, tokenTestSub, newBalanceInput("tp-20m"))
	// Forge a provider id and a settleable status so an event could match.
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE payment_orders SET provider = 'sumopod', provider_payment_id = 'pay-bal', status = 'pending' WHERE id = ?`, res.Order.ID)
	require.NoError(t, err)
	for _, ev := range []string{"payment.completed", "payment.failed", "payment.expired"} {
		sendWebhook(t, s, ev, "pay-bal", "")
	}
	o, err := s.db.PaymentOrders().Get(ctx, res.Order.ID)
	require.NoError(t, err)
	require.Equal(t, store.PaymentPending, o.Status)
	_, fbud := familyBalanceOfKey(t, s, res.KeyID, tokenTestFamily)
	require.Equal(t, int64(20_000_000), fbud.LimitTokens)
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))
	require.Len(t, tokenKeysOf(t, s, tokenTestSub), 1)
}
