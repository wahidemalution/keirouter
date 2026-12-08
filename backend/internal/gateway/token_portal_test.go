package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/currency"
	"github.com/mydisha/keirouter/backend/internal/payment"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// tokenPortalServer is a payment portal server selling token packages with
// tp-20m, tp-100m and tp-days-15 enabled. The returned counter counts
// SumoPod CreatePayment calls.
func tokenPortalServer(t *testing.T) (*Server, string, *atomic.Int32) {
	t.Helper()
	s, tok := paymentPortalTestServer(t)
	ctx := t.Context()
	calls := &atomic.Int32{}
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		writeJSON(w, http.StatusOK, payment.CreateResponse{
			PaymentID: "pay-" + strconv.Itoa(int(n)), PaymentLinkURL: "https://pay.example/" + strconv.Itoa(int(n)),
			Status: "pending", ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		})
	}))
	t.Cleanup(gw.Close)
	s.paymentClient = payment.NewClient(gw.URL, "k")
	seedTokenFamily(t, s, tokenTestFamily)
	require.NoError(t, tokenpkg.Save(ctx, s.db.Settings(), tokenpkg.Settings{
		Enabled: true, PlanID: tokenpkg.DefaultPlanID, DefaultFamilyID: tokenTestFamily,
	}))
	for _, id := range []string{"tp-20m", "tp-100m", "tp-days-15"} {
		p, err := s.db.TokenPackages().Get(ctx, id)
		require.NoError(t, err)
		p.Enabled = true
		p.FamilyID = tokenTestFamily
		require.NoError(t, s.db.TokenPackages().Update(ctx, p))
	}
	return s, tok, calls
}

func portalReq(method, path, body, tok string) *http.Request {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	if tok != "" {
		req.AddCookie(&http.Cookie{Name: portalSessionCookie, Value: tok})
	}
	return req
}

func createTokenOrder(t *testing.T, s *Server, tok, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handlePortalCreateTokenOrder(rec, portalReq(http.MethodPost, "/portal/api/token/orders", body, tok))
	return rec
}

// tokenStatus is the token summary of the session user's oldest key, in the
// shape the portal status had before keys were many: whether it exists, is
// active or disabled, its expiry, display, family balances and the models of
// its active families. Tests of the family figures read it.
func tokenStatus(t *testing.T, s *Server, tok string) map[string]any {
	t.Helper()
	ctx := t.Context()
	sessionSub, ok := s.auth.SessionSubject(tok)
	require.True(t, ok)
	out := map[string]any{
		"active": false, "exists": false, "disabled": false, "expires_at": "",
		"families": []any{}, "key_display": "", "models": []any{},
	}
	tk, err := s.oldestTokenKey(ctx, portalGoogleSub(sessionSub))
	if errors.Is(err, store.ErrNotFound) {
		return out
	}
	require.NoError(t, err)
	key, err := s.identity.Get(ctx, tk.KeyID)
	require.NoError(t, err)
	now := time.Now()
	views, err := s.tokenFamilyViews(ctx, tenantOf(key), tk, now)
	require.NoError(t, err)
	raw, err := json.Marshal(map[string]any{
		"exists": true, "active": now.Before(tk.ExpiresAt), "disabled": key.Disabled,
		"expires_at": tk.ExpiresAt.UTC().Format(time.RFC3339), "key_display": key.Display,
		"families": familyOuts(views), "models": activeFamilyModels(views),
	})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func TestPortalTokenPackagesHidesDisabled(t *testing.T) {
	s, _, _ := tokenPortalServer(t)

	get := func() map[string]any {
		rec := httptest.NewRecorder()
		s.handlePortalTokenPackages(rec, httptest.NewRequest(http.MethodGet, "/portal/token/packages", nil))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var out map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return out
	}

	out := get()
	require.Equal(t, true, out["on_sale"])
	pkgs := out["packages"].([]any)
	var ids []string
	for _, p := range pkgs {
		ids = append(ids, p.(map[string]any)["id"].(string))
	}
	require.Equal(t, []string{"tp-20m", "tp-100m", "tp-days-15"}, ids)
	first := pkgs[1].(map[string]any)
	require.Equal(t, "100M Token", first["name"])
	require.Equal(t, "tokens", first["kind"])
	require.EqualValues(t, 100_000_000, first["tokens"])
	require.EqualValues(t, 15, first["days"])
	require.EqualValues(t, 259000, first["price_idr"])
	require.Equal(t, true, first["featured"])

	require.NoError(t, tokenpkg.Save(t.Context(), s.db.Settings(), tokenpkg.Settings{
		Enabled: false,
	}))
	require.Equal(t, false, get()["on_sale"])

	require.NoError(t, tokenpkg.Save(t.Context(), s.db.Settings(), tokenpkg.Settings{
		Enabled: true,
	}))
	s.paymentClient = nil
	require.Equal(t, false, get()["on_sale"])
}

func TestPortalTokenOrderRejectsDaysWithoutActive(t *testing.T) {
	s, tok, calls := tokenPortalServer(t)
	rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-days-15","idempotency_key":"d1"}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	var out struct {
		Error struct{ Code string } `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.Equal(t, "no_active_package", out.Error.Code)
	require.Zero(t, calls.Load())

	// Expired subscription is not active either.
	u, err := s.db.PortalUsers().GetBySub(t.Context(), "gsub")
	require.NoError(t, err)
	paid := store.PaymentOrder{
		ID: "paid-1", TenantID: adminTenant, KeyID: u.KeyID, GoogleSub: "gsub", AmountIDR: 59000,
		Status: store.PaymentPending, Provider: "sumopod", CreatedAt: time.Now(), UpdatedAt: time.Now(),
		Product: store.ProductToken, TokenPackageID: "tp-20m",
	}
	require.NoError(t, s.db.PaymentOrders().Create(t.Context(), paid))
	applied, err := s.markTokenOrderPaid(t.Context(), paid, store.PaymentCompleted, "test", "")
	require.NoError(t, err)
	require.True(t, applied)
	// Days top up an existing key, which the checkout must name.
	held, err := tokenKeyBySub(t.Context(), s.db, "gsub")
	require.NoError(t, err)
	rec = createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-days-15","idempotency_key":"d2","key_id":"`+held.KeyID+`"}`)
	require.Equal(t, http.StatusCreated, rec.Code, "allowed while active: %s", rec.Body.String())
	require.EqualValues(t, 1, calls.Load())

	setTokenExpiryFor(t, s, "gsub", time.Now().Add(-time.Minute))
	rec = createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-days-15","idempotency_key":"d3","key_id":"`+held.KeyID+`"}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.EqualValues(t, 1, calls.Load())
}

func TestPortalTokenOrderRejectsDisabledPackage(t *testing.T) {
	s, tok, calls := tokenPortalServer(t)
	for _, id := range []string{"tp-50m", "nope"} {
		rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"`+id+`","idempotency_key":"x-`+id+`"}`)
		require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	}
	require.Zero(t, calls.Load())

	// Not on sale at all.
	require.NoError(t, tokenpkg.Save(t.Context(), s.db.Settings(), tokenpkg.Settings{
		Enabled: false,
	}))
	rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-20m","idempotency_key":"x"}`)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	require.Zero(t, calls.Load())
}

func TestPortalTokenOrderCreatesPayment(t *testing.T) {
	s, tok, calls := tokenPortalServer(t)
	ctx := t.Context()
	u, err := s.db.PortalUsers().GetBySub(ctx, "gsub")
	require.NoError(t, err)

	rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-100m","idempotency_key":"k1"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var out map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	id := out["id"].(string)
	require.Equal(t, "pending", out["status"])
	require.Equal(t, "https://pay.example/1", out["payment_link_url"])
	require.EqualValues(t, 259000, out["amount_idr"])

	o, err := s.db.PaymentOrders().Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, store.ProductToken, o.Product)
	require.Equal(t, "tp-100m", o.TokenPackageID)
	require.EqualValues(t, 259000, o.AmountIDR)
	require.Zero(t, o.CreditMicros)
	require.Equal(t, "gsub", o.GoogleSub)
	require.Equal(t, u.KeyID, o.KeyID)
	require.NotEmpty(t, o.ExpiresAt)

	// Same idempotency key: same order, no new payment.
	rec = createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-100m","idempotency_key":"k1"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.Equal(t, id, out["id"])
	require.EqualValues(t, 1, calls.Load())

	// Another click for the same package reuses the open order.
	rec = createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-100m","idempotency_key":"k2"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.Equal(t, id, out["id"])
	require.EqualValues(t, 1, calls.Load())

	// A different package gets its own order.
	rec = createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-20m","idempotency_key":"k3"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.NotEqual(t, id, out["id"])
	require.EqualValues(t, 59000, out["amount_idr"])
	require.EqualValues(t, 2, calls.Load())

	// A credit order's idempotency key cannot be replayed as a token order.
	require.NoError(t, s.db.PaymentOrders().Create(ctx, store.PaymentOrder{
		ID: "credit-1", TenantID: adminTenant, KeyID: u.KeyID, GoogleSub: "gsub", AmountIDR: 50000,
		Status: store.PaymentPending, Provider: "sumopod", IdempotencyKey: "credit-idem",
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}))
	rec = createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-20m","idempotency_key":"credit-idem"}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())

	// Order history lists token orders only, with the package name.
	list := httptest.NewRecorder()
	s.handlePortalListTokenOrders(list, portalReq(http.MethodGet, "/portal/api/token/orders", "", tok))
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	var page struct {
		Orders     []map[string]any `json:"orders"`
		NextCursor string           `json:"next_cursor"`
	}
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &page))
	require.Empty(t, page.NextCursor)
	orders := page.Orders
	require.Len(t, orders, 2)
	names := map[string]bool{}
	for _, o := range orders {
		names[o["package_name"].(string)] = true
		require.Equal(t, "pending", o["status"])
		require.Contains(t, o, "created_at")
		require.Contains(t, o, "paid_at")
	}
	require.Equal(t, map[string]bool{"100M Token": true, "20M Token": true}, names)
}

func TestPortalTokenStatus(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	ctx := t.Context()

	st := tokenStatus(t, s, tok)
	require.Equal(t, false, st["exists"])
	require.Equal(t, false, st["active"])
	require.Equal(t, "", st["expires_at"])
	require.Empty(t, st["families"])
	require.Equal(t, "", st["key_display"])

	rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-100m","idempotency_key":"s1"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	o, err := s.db.PaymentOrders().Get(ctx, created["id"].(string))
	require.NoError(t, err)
	applied, err := s.markTokenOrderPaid(ctx, o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	require.True(t, applied)

	sub, err := tokenKeyBySub(ctx, s.db, "gsub")
	require.NoError(t, err)
	recordTokens(t, s, "u1", sub.KeyID, 0, 1234)
	key, err := s.identity.Get(ctx, sub.KeyID)
	require.NoError(t, err)

	st = tokenStatus(t, s, tok)
	require.Equal(t, true, st["exists"])
	require.Equal(t, true, st["active"])
	fam := statusFamily(t, st)
	require.EqualValues(t, 100_000_000-1234, fam["tokens_remaining"])
	require.EqualValues(t, 1234, fam["tokens_used"])
	require.Equal(t, key.Display, st["key_display"])
	exp, err := time.Parse(time.RFC3339, st["expires_at"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, sub.ExpiresAt, exp, time.Second)
	// models follow the active families, not the token plan.
	require.Equal(t, fam["models"], st["models"])

	reveal := httptest.NewRecorder()
	s.router = s.routes()
	revealReq := portalReq(http.MethodPost, "/portal/api/token/keys/"+sub.KeyID+"/reveal", "", tok)
	revealReq.Header.Set("Origin", "http://"+revealReq.Host)
	s.Handler().ServeHTTP(reveal, revealReq)
	require.Equal(t, http.StatusOK, reveal.Code, reveal.Body.String())
	var rv map[string]string
	require.NoError(t, json.Unmarshal(reveal.Body.Bytes(), &rv))
	authed, err := s.identity.Authenticate(ctx, rv["key"])
	require.NoError(t, err)
	require.Equal(t, sub.KeyID, authed.ID)

	setTokenExpiryFor(t, s, "gsub", time.Now().Add(-time.Minute))
	st = tokenStatus(t, s, tok)
	require.Equal(t, true, st["exists"])
	require.Equal(t, false, st["active"])
}

func setTokenExpiryFor(t *testing.T, s *Server, sub string, at time.Time) {
	t.Helper()
	tx, err := s.db.SQL().BeginTx(t.Context(), nil)
	require.NoError(t, err)
	tk, err := tokenKeyBySub(t.Context(), s.db, sub)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenKeys().SetExpiresOnTx(t.Context(), tx, tk.KeyID, at))
	bals, err := s.db.TokenFamilyBalances().ListByKeyOnTx(t.Context(), tx, tk.KeyID)
	require.NoError(t, err)
	for _, b := range bals {
		require.NoError(t, s.db.TokenFamilyBalances().SetExpiresOnTx(t.Context(), tx, b.ID, at))
	}
	require.NoError(t, tx.Commit())
}

func TestCreditTopupRefusesTokenKey(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	ctx := t.Context()
	require.NoError(t, s.currencySvc.Save(ctx, currency.Settings{
		OverrideEnabled: true, OverrideRate: 16000, RefreshIntervalH: 24, SourceURL: currency.DefaultSourceURL,
	}))
	s.cfg.Payment.MinTopupIDR = 10000
	s.cfg.Payment.MaxTopupIDR = 10_000_000
	u, err := s.db.PortalUsers().GetBySub(ctx, "gsub")
	require.NoError(t, err)

	rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-20m","idempotency_key":"t1"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	o, err := s.db.PaymentOrders().Get(ctx, created["id"].(string))
	require.NoError(t, err)
	_, err = s.markTokenOrderPaid(ctx, o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	sub, err := tokenKeyBySub(ctx, s.db, "gsub")
	require.NoError(t, err)

	topup := func(idem string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handlePortalCreateOrder(rec, portalReq(http.MethodPost, "/portal/api/topup/orders",
			`{"amount_idr":50000,"idempotency_key":"`+idem+`"}`, tok))
		return rec
	}

	// The credit order lands on portal_users.key_id, never the token key.
	rec = topup("c1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	credit, err := s.db.PaymentOrders().Get(ctx, created["order_id"].(string))
	require.NoError(t, err)
	require.Equal(t, u.KeyID, credit.KeyID)
	require.NotEqual(t, sub.KeyID, credit.KeyID)

	// Even if the portal binding pointed at the token key, credit is refused.
	u.KeyID = sub.KeyID
	require.NoError(t, s.db.PortalUsers().Upsert(ctx, u))
	rec = topup("c2")
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	orders, err := s.db.PaymentOrders().ListByKey(ctx, sub.KeyID)
	require.NoError(t, err)
	require.Empty(t, orders)
}

func getTokenPackages(t *testing.T, s *Server) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handlePortalTokenPackages(rec, httptest.NewRequest(http.MethodGet, "/portal/token/packages", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out
}

func TestPortalTokenPackagesListedWhenPaymentOff(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	s.paymentClient = nil

	out := getTokenPackages(t, s)
	require.Equal(t, false, out["on_sale"])
	require.Len(t, out["packages"], 3, "the catalog shows while sales are open but payment is off")
	require.ElementsMatch(t, []any{"gpt-6-sol", "gpt-6-terra", "gpt-6-luna"}, out["models"])
	require.Equal(t, tokenpkg.TermsVersion, out["terms_version"])

	rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-20m","idempotency_key":"p1"}`)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, "checkout stays closed: %s", rec.Body.String())

	require.NoError(t, tokenpkg.Save(t.Context(), s.db.Settings(), tokenpkg.Settings{Enabled: false}))
	out = getTokenPackages(t, s)
	require.Equal(t, false, out["on_sale"])
	require.Empty(t, out["packages"], "sales closed hides the catalog")
	require.NotNil(t, out["models"])
	require.Empty(t, out["models"], "sales closed hides the models")
}

func TestPortalTokenOrderRequiresTerms(t *testing.T) {
	s, tok, calls := tokenPortalServer(t)
	for i, body := range []string{
		`{"package_id":"tp-20m","idempotency_key":"n1"}`,
		`{"terms_version":"2020-01-01","package_id":"tp-20m","idempotency_key":"n2"}`,
	} {
		rec := createTokenOrder(t, s, tok, body)
		require.Equal(t, http.StatusBadRequest, rec.Code, "case %d: %s", i, rec.Body.String())
		var out struct {
			Error struct {
				Code         string `json:"code"`
				TermsVersion string `json:"terms_version"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		require.Equal(t, "terms_not_accepted", out.Error.Code)
		require.Equal(t, tokenpkg.TermsVersion, out.Error.TermsVersion)
	}
	require.Zero(t, calls.Load())

	rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-20m","idempotency_key":"n3"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	o, err := s.db.PaymentOrders().Get(t.Context(), created["id"].(string))
	require.NoError(t, err)
	require.Equal(t, tokenpkg.TermsVersion, o.TermsVersion)
	at, err := time.Parse(time.RFC3339, o.TermsAcceptedAt)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now(), at, time.Minute)
}

func TestPortalTokenOrderReuseNeedsMatchingSnapshot(t *testing.T) {
	s, tok, calls := tokenPortalServer(t)
	ctx := t.Context()
	buy := func(idem string) map[string]any {
		t.Helper()
		rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-100m","idempotency_key":"`+idem+`"}`)
		require.Less(t, rec.Code, 300, rec.Body.String())
		var out map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return out
	}
	first := buy("r1")
	o, err := s.db.PaymentOrders().Get(ctx, first["id"].(string))
	require.NoError(t, err)
	require.Equal(t, string(store.TokenPackageTokens), o.TokenKind)
	require.EqualValues(t, 100_000_000, o.TokenAmount)
	require.Equal(t, 15, o.TokenDays)

	p, err := s.db.TokenPackages().Get(ctx, "tp-100m")
	require.NoError(t, err)
	p.PriceIDR = 249000
	require.NoError(t, s.db.TokenPackages().Update(ctx, p))
	second := buy("r2")
	require.NotEqual(t, first["id"], second["id"], "a price change needs a new order")
	require.EqualValues(t, 249000, second["amount_idr"])
	require.EqualValues(t, 2, calls.Load())

	require.Equal(t, second["id"], buy("r3")["id"], "an unchanged package reuses the open order")
	require.EqualValues(t, 2, calls.Load())

	p.Tokens = 90_000_000
	require.NoError(t, s.db.TokenPackages().Update(ctx, p))
	third := buy("r4")
	require.NotEqual(t, second["id"], third["id"], "a token change needs a new order")
	p.Days = 30
	require.NoError(t, s.db.TokenPackages().Update(ctx, p))
	require.NotEqual(t, third["id"], buy("r5")["id"], "a days change needs a new order")
	require.EqualValues(t, 4, calls.Load())
}

func usageRecentIDs(t *testing.T, rec *httptest.ResponseRecorder) (string, []string) {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out struct {
		KeyID  string `json:"key_id"`
		Recent []struct {
			ID string `json:"id"`
		} `json:"recent"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	ids := make([]string, 0, len(out.Recent))
	for _, r := range out.Recent {
		ids = append(ids, r.ID)
	}
	return out.KeyID, ids
}

func TestPortalTokenUsageScopedToTokenKey(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	ctx := t.Context()

	rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-100m","idempotency_key":"u1"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	o, err := s.db.PaymentOrders().Get(ctx, created["id"].(string))
	require.NoError(t, err)
	applied, err := s.markTokenOrderPaid(ctx, o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	require.True(t, applied)

	sub, err := tokenKeyBySub(ctx, s.db, "gsub")
	require.NoError(t, err)
	u, err := s.db.PortalUsers().GetBySub(ctx, "gsub")
	require.NoError(t, err)
	require.NotEqual(t, u.KeyID, sub.KeyID)

	recordTokens(t, s, "payg-req", u.KeyID, 10, 100)
	recordTokens(t, s, "token-req", sub.KeyID, 0, 200)

	tokenRec := httptest.NewRecorder()
	s.handlePortalTokenUsage(tokenRec, portalReq(http.MethodGet, "/portal/api/token/usage?days=7", "", tok))
	keyID, ids := usageRecentIDs(t, tokenRec)
	require.Equal(t, sub.KeyID, keyID)
	require.Equal(t, []string{"token-req"}, ids)

	paygRec := httptest.NewRecorder()
	s.handlePortalUsage(paygRec, portalReq(http.MethodGet, "/portal/api/usage?days=7", "", tok))
	keyID, ids = usageRecentIDs(t, paygRec)
	require.Equal(t, u.KeyID, keyID)
	require.Equal(t, []string{"payg-req"}, ids)
}

func TestPortalTokenUsageNoKey(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)

	rec := httptest.NewRecorder()
	s.handlePortalTokenUsage(rec, portalReq(http.MethodGet, "/portal/api/token/usage", "", tok))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())

	rec = httptest.NewRecorder()
	s.handlePortalTokenUsage(rec, portalReq(http.MethodGet, "/portal/api/token/usage", "", ""))
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

// The public package list carries the token plan's rate limits, as set on
// the admin Token Packages page.
func TestPortalTokenPackagesShowsPlanLimits(t *testing.T) {
	s, _, _ := tokenPortalServer(t)
	plan, err := s.db.Plans().Get(t.Context(), tokenpkg.DefaultPlanID)
	require.NoError(t, err)
	plan.RPMLimit, plan.ConcurrencyLimit = 60, 4
	require.NoError(t, s.db.Plans().Update(t.Context(), plan))

	out := getTokenPackages(t, s)
	require.EqualValues(t, 60, out["rpm_limit"])
	require.EqualValues(t, 4, out["concurrency_limit"])

	require.NoError(t, tokenpkg.Save(t.Context(), s.db.Settings(), tokenpkg.Settings{Enabled: false}))
	out = getTokenPackages(t, s)
	require.Nil(t, out["rpm_limit"], "no plan, no limits")
	require.Nil(t, out["concurrency_limit"])
}
