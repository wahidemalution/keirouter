package gateway

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/audit"
	"github.com/mydisha/keirouter/backend/internal/auth"
	"github.com/mydisha/keirouter/backend/internal/config"
	"github.com/mydisha/keirouter/backend/internal/payment"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// portalTokFix is mgmtFix with a portal session for famSub, the payment
// gateway on (a fake SumoPod counting payment links, minimum Rp 10000) and
// an audit recorder.
type portalTokFix struct {
	*mgmtFix
	tok   string
	links *atomic.Int32
	rec   *audit.Recorder
}

func newPortalTokFix(t *testing.T) *portalTokFix {
	t.Helper()
	m := newMgmtFix(t)
	if m.s.auth == nil {
		m.s.auth = auth.New(m.h.db.Settings(), "", config.Default().Security.SessionTTL)
		_, err := m.s.auth.EnsureDefaults(t.Context())
		require.NoError(t, err)
	}
	tok, err := m.s.auth.IssuePortalSession("portal:"+famSub, "fam@example.com")
	require.NoError(t, err)
	links := &atomic.Int32{}
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := links.Add(1)
		writeJSON(w, http.StatusOK, payment.CreateResponse{
			PaymentID: "pay-" + strconv.Itoa(int(n)), PaymentLinkURL: "https://pay.example/" + strconv.Itoa(int(n)),
			Status: "pending", ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		})
	}))
	t.Cleanup(gw.Close)
	m.s.paymentClient = payment.NewClient(gw.URL, "k")
	m.s.cfg.Payment.Enabled = true
	m.s.cfg.Payment.MinTopupIDR = 10000
	rec := audit.New(m.h.db.Audit(), nil, audit.Config{DefaultTenantID: store.DefaultTenantID})
	t.Cleanup(func() { rec.Stop(time.Second) })
	m.s.audit = rec
	return &portalTokFix{mgmtFix: m, tok: tok, links: links, rec: rec}
}

// session issues a portal session for another portal user.
func (f *portalTokFix) session(t *testing.T, sub string) string {
	t.Helper()
	tok, err := f.s.auth.IssuePortalSession("portal:"+sub, sub+"@example.com")
	require.NoError(t, err)
	return tok
}

// portal sends one request through the full router with the portal session
// tok.
func (f *portalTokFix) portal(t *testing.T, method, path, body, tok string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.AddCookie(&http.Cookie{Name: portalSessionCookie, Value: tok})
	}
	// The browser names the portal as the origin of its own requests.
	req.Header.Set("Origin", "http://"+req.Host)
	rec := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(rec, req)
	return rec
}

// raw sends one request through the full router with the given headers
// (name, value pairs) and no others but the session cookie.
func (f *portalTokFix) raw(t *testing.T, method, path, body, tok string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	req.AddCookie(&http.Cookie{Name: portalSessionCookie, Value: tok})
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(rec, req)
	return rec
}

func orderBody(fields map[string]string) string {
	if _, ok := fields["terms_version"]; !ok {
		fields["terms_version"] = tokenpkg.TermsVersion
	}
	b, _ := json.Marshal(fields)
	return string(b)
}

// buyBalance buys pkg from the balance through the portal and returns the
// answer.
func (f *portalTokFix) buyBalance(t *testing.T, tok, pkg, keyID, name, idem string) mgmtOrderResp {
	t.Helper()
	rec := f.portal(t, http.MethodPost, "/portal/api/token/orders", orderBody(map[string]string{
		"package_id": pkg, "pay_method": "balance", "key_id": keyID, "key_name": name, "idempotency_key": idem,
	}), tok)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	return decodeInto[mgmtOrderResp](t, rec)
}

// checkout opens a gateway order through the portal.
func (f *portalTokFix) checkout(t *testing.T, tok, pkg, keyID, name, idem string) *httptest.ResponseRecorder {
	t.Helper()
	return f.portal(t, http.MethodPost, "/portal/api/token/orders", orderBody(map[string]string{
		"package_id": pkg, "pay_method": "gateway", "key_id": keyID, "key_name": name, "idempotency_key": idem,
	}), tok)
}

func (f *portalTokFix) checkoutOrder(t *testing.T, tok, pkg, keyID, name, idem string, wantStatus int) store.PaymentOrder {
	t.Helper()
	rec := f.checkout(t, tok, pkg, keyID, name, idem)
	require.Equal(t, wantStatus, rec.Code, rec.Body.String())
	out := decodeInto[map[string]any](t, rec)
	o, err := f.h.db.PaymentOrders().Get(t.Context(), out["id"].(string))
	require.NoError(t, err)
	require.EqualValues(t, o.AmountIDR, out["amount_idr"])
	require.Equal(t, o.PaymentLinkURL, out["payment_link_url"])
	return o
}

// payByWebhook delivers a signed SumoPod payment.completed for o.
func (f *portalTokFix) payByWebhook(t *testing.T, o store.PaymentOrder) {
	t.Helper()
	f.s.cfg.Payment.WebhookSecret = "whsec_" + base64.StdEncoding.EncodeToString([]byte("topsecret"))
	payload := fmt.Sprintf(`{"event_type":"payment.completed","data":{"payment_id":%q,"order_id":%q,"amount":%d,"status":"completed"}}`,
		o.ProviderPaymentID, o.ID, o.AmountIDR)
	id, ts := "msg_"+o.ID, "1700000000"
	mac := hmac.New(sha256.New, []byte("topsecret"))
	mac.Write([]byte(id + "." + ts + "." + payload))
	req := httptest.NewRequest(http.MethodPost, "/webhooks/sumopod", strings.NewReader(payload))
	req.Header.Set("Svix-Id", id)
	req.Header.Set("Svix-Timestamp", ts)
	req.Header.Set("Svix-Signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	rec := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func (f *portalTokFix) auditRows(t *testing.T) []store.AuditEntry {
	t.Helper()
	return auditRows(t, f.h.db, f.rec)
}

func familyTokensTotal(t *testing.T, v tokenKeyView, familyID string) int64 {
	t.Helper()
	for _, fam := range v.Families {
		if fam.ID == familyID {
			return fam.TokensTotal
		}
	}
	return 0
}

func TestPortalTokenKeysListAndOwnership(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()

	// Unauthenticated: 401.
	require.Equal(t, http.StatusUnauthorized, f.portal(t, http.MethodGet, "/portal/api/token/keys", "", "").Code)

	list := f.portal(t, http.MethodGet, "/portal/api/token/keys", "", f.tok)
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	page := decodeInto[tokenKeyPage](t, list)
	require.Len(t, page.Keys, 1)
	require.Equal(t, f.keyID, page.Keys[0].ID)
	require.Empty(t, page.NextCursor)
	require.NotContains(t, list.Body.String(), f.tokenKey)

	st := decodeInto[map[string]int](t, f.portal(t, http.MethodGet, "/portal/api/token", "", f.tok))
	require.Equal(t, map[string]int{"token_keys": 1, "active_keys": 1}, st)

	// Another user with a key of their own.
	addMgmtPortalUser(t, f.s, "sub-b")
	tokB := f.session(t, "sub-b")
	plainB, keyB := createTokenKey(t, f.s, "sub-b", time.Now().Add(24*time.Hour))
	require.Empty(t, decodeInto[tokenKeyPage](t, f.portal(t, http.MethodGet, "/portal/api/token/keys", "", f.tok)).Keys[1:])

	// A's session on B's key, and on A's own PAYG and management keys: 404.
	for _, id := range []string{keyB, f.paygID, f.mgmtID, "nope"} {
		for _, c := range []struct{ method, path, body string }{
			{http.MethodGet, "/portal/api/token/keys/" + id, ""},
			{http.MethodPatch, "/portal/api/token/keys/" + id, `{"name":"mine"}`},
			{http.MethodPost, "/portal/api/token/keys/" + id + "/enable", ""},
			{http.MethodPost, "/portal/api/token/keys/" + id + "/disable", ""},
			{http.MethodPost, "/portal/api/token/keys/" + id + "/rotate", ""},
			{http.MethodPost, "/portal/api/token/keys/" + id + "/reveal", ""},
			{http.MethodDelete, "/portal/api/token/keys/" + id, ""},
			{http.MethodGet, "/portal/api/token/usage?key_id=" + id, ""},
		} {
			requireCode(t, f.portal(t, c.method, c.path, c.body, f.tok), http.StatusNotFound, "key_not_found")
		}
	}
	// B's key is untouched and still works.
	authed, err := f.s.identity.Authenticate(ctx, plainB)
	require.NoError(t, err)
	require.Equal(t, keyB, authed.ID)
	require.False(t, authed.Disabled)
	tkB, err := f.h.db.TokenKeys().Get(ctx, keyB)
	require.NoError(t, err)
	require.Empty(t, tkB.Name)
	require.Equal(t, keyB, decodeInto[tokenKeyPage](t, f.portal(t, http.MethodGet, "/portal/api/token/keys", "", tokB)).Keys[0].ID)

	// Own key: rename, disable, enable, rotate, usage.
	rn := f.portal(t, http.MethodPatch, "/portal/api/token/keys/"+f.keyID, `{"name":"  laptop  "}`, f.tok)
	require.Equal(t, http.StatusOK, rn.Code, rn.Body.String())
	require.Equal(t, "laptop", decodeInto[tokenKeyView](t, rn).Name)
	requireCode(t, f.portal(t, http.MethodPatch, "/portal/api/token/keys/"+f.keyID, `{"name":"bad\u0007name"}`, f.tok), http.StatusBadRequest, "invalid_name")

	require.Equal(t, http.StatusOK, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/disable", "", f.tok).Code)
	_, err = f.s.identity.Authenticate(ctx, f.tokenKey)
	require.Error(t, err, "a disabled key stops")
	st = decodeInto[map[string]int](t, f.portal(t, http.MethodGet, "/portal/api/token", "", f.tok))
	require.Equal(t, map[string]int{"token_keys": 1, "active_keys": 0}, st)
	require.Equal(t, http.StatusOK, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/enable", "", f.tok).Code)

	// An admin disable cannot be lifted by the owner.
	require.NoError(t, f.s.setTokenKeyAdminDisabled(ctx, f.keyID, true))
	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/enable", "", f.tok), http.StatusForbidden, "disabled_by_admin")
	require.NoError(t, f.s.setTokenKeyAdminDisabled(ctx, f.keyID, false))

	usage := f.portal(t, http.MethodGet, "/portal/api/token/usage?key_id="+f.keyID, "", f.tok)
	require.Equal(t, http.StatusOK, usage.Code, usage.Body.String())

	rot := f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/rotate", "", f.tok)
	require.Equal(t, http.StatusOK, rot.Code, rot.Body.String())
	rotated := decodeInto[map[string]string](t, rot)
	require.Len(t, rotated, 1)
	_, err = f.s.identity.Authenticate(ctx, f.tokenKey)
	require.Error(t, err, "the old key stops at once")
	authed, err = f.s.identity.Authenticate(ctx, rotated["key"])
	require.NoError(t, err)
	require.Equal(t, f.keyID, authed.ID)

	// Client bytes Postgres would refuse never reach a query.
	bad := url.QueryEscape("a\xffb")
	require.Empty(t, decodeInto[tokenKeyPage](t, f.portal(t, http.MethodGet, "/portal/api/token/keys?q="+bad, "", f.tok)).Keys)
	require.Empty(t, decodeInto[tokenKeyPage](t, f.portal(t, http.MethodGet, "/portal/api/token/keys?q=%00", "", f.tok)).Keys)
	badCursor := base64.RawURLEncoding.EncodeToString([]byte(`{"t":"2026-01-01T00:00:00Z","id":"a\u0000b"}`))
	requireCode(t, f.portal(t, http.MethodGet, "/portal/api/token/keys?cursor="+badCursor, "", f.tok), http.StatusBadRequest, "invalid_cursor")
	requireCode(t, f.portal(t, http.MethodGet, "/portal/api/token/orders?cursor="+badCursor, "", f.tok), http.StatusBadRequest, "invalid_cursor")
	requireCode(t, f.portal(t, http.MethodGet, "/portal/api/token/keys/a%FFb", "", f.tok), http.StatusNotFound, "key_not_found")
	requireCode(t, f.portal(t, http.MethodGet, "/portal/api/token/quote?package_id=tp%0020m", "", f.tok), http.StatusNotFound, "package_not_found")

	// Delete forfeits the key.
	require.Equal(t, http.StatusOK, f.portal(t, http.MethodDelete, "/portal/api/token/keys/"+f.keyID, "", f.tok).Code)
	requireCode(t, f.portal(t, http.MethodGet, "/portal/api/token/keys/"+f.keyID, "", f.tok), http.StatusNotFound, "key_not_found")
	st = decodeInto[map[string]int](t, f.portal(t, http.MethodGet, "/portal/api/token", "", f.tok))
	require.Equal(t, map[string]int{"token_keys": 0, "active_keys": 0}, st)

	// Mutations are audited to the portal session, never with a plaintext.
	byAction := map[string]int{}
	for _, e := range f.auditRows(t) {
		byAction[e.Action]++
		require.Equal(t, audit.ActorPortal, e.ActorType, e.Action)
		require.True(t, strings.HasPrefix(e.Actor, "session:"), e.Actor)
		require.NotContains(t, e.Actor, f.tok)
		for _, secret := range []string{f.tokenKey, rotated["key"], plainB, f.tok} {
			require.NotContains(t, e.Detail, secret, e.Action)
		}
	}
	// Each action: 4 refused ids, then the owner's own calls.
	require.Equal(t, 6, byAction["portal.token_key.rename"], "one done, one bad name: %v", byAction)
	require.Equal(t, 5, byAction["portal.token_key.rotate"], "4 refused, 1 done: %v", byAction)
	require.Positive(t, byAction["portal.token_key.delete"], "%v", byAction)
}

func TestPortalBuyFromBalance(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()

	q := f.portal(t, http.MethodGet, "/portal/api/token/quote?package_id=tp-20m", "", f.tok)
	require.Equal(t, http.StatusOK, q.Code, q.Body.String())
	quote := decodeInto[map[string]any](t, q)
	for _, k := range []string{"package_id", "normal_idr", "pay_idr", "discount_pct", "pay_micros", "rate_micros", "balance_micros", "balance_after_micros", "gateway_allowed"} {
		require.Contains(t, quote, k)
	}
	require.EqualValues(t, 59000, quote["pay_idr"])
	require.EqualValues(t, 20_000_000, quote["balance_micros"])
	require.EqualValues(t, 3_687_500, quote["pay_micros"])

	// No idempotency key: refused, nothing bought.
	rec := f.portal(t, http.MethodPost, "/portal/api/token/orders",
		orderBody(map[string]string{"package_id": "tp-20m", "pay_method": "balance"}), f.tok)
	requireCode(t, rec, http.StatusBadRequest, "idempotency_key_required")
	rec = f.portal(t, http.MethodPost, "/portal/api/token/orders",
		orderBody(map[string]string{"package_id": "tp-20m", "pay_method": "wire", "idempotency_key": "x"}), f.tok)
	requireCode(t, rec, http.StatusBadRequest, "invalid_pay_method")
	rec = f.portal(t, http.MethodPost, "/portal/api/token/orders",
		orderBody(map[string]string{"package_id": "tp-20m", "pay_method": "balance", "idempotency_key": "x\u0000"}), f.tok)
	requireCode(t, rec, http.StatusBadRequest, "invalid_idempotency_key")
	keys, err := f.h.db.TokenKeys().ListBySub(ctx, famSub)
	require.NoError(t, err)
	require.Len(t, keys, 1)

	first := f.buyBalance(t, f.tok, "tp-20m", "", "server-1", "b1")
	require.NotNil(t, first.Key)
	require.Equal(t, "balance", first.Order.PayMethod)
	require.Equal(t, "portal", first.Order.Source)
	require.EqualValues(t, 3.6875, first.Order.BalanceUSD)
	authed, err := f.s.identity.Authenticate(ctx, *first.Key)
	require.NoError(t, err)
	require.Equal(t, first.KeyID, authed.ID)
	o, err := f.h.db.PaymentOrders().Get(ctx, first.Order.ID)
	require.NoError(t, err)
	require.Equal(t, store.OrderSourcePortal, o.Source)
	require.True(t, o.TokenNewKey)

	// A double click with the same key replays: no second purchase, no key.
	replay := f.portal(t, http.MethodPost, "/portal/api/token/orders", orderBody(map[string]string{
		"package_id": "tp-20m", "pay_method": "balance", "key_name": "server-1", "idempotency_key": "b1",
	}), f.tok)
	require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
	rp := decodeInto[mgmtOrderResp](t, replay)
	require.Nil(t, rp.Key)
	require.Equal(t, first.Order.ID, rp.Order.ID)

	// Top up the new key.
	top := f.buyBalance(t, f.tok, "tp-20m", first.KeyID, "", "b2")
	require.Nil(t, top.Key)
	require.Equal(t, first.KeyID, top.KeyID)
	v, aerr := f.s.tokenKeyDetail(ctx, famSub, first.KeyID)
	require.Nil(t, aerr)
	require.EqualValues(t, 40_000_000, familyTokensTotal(t, v, famClaude))

	bal, err := f.s.budgetEngine.BalanceMicros(ctx, store.ScopeAPIKey, f.paygID)
	require.NoError(t, err)
	require.EqualValues(t, 20_000_000-2*3_687_500, bal)

	lst := f.portal(t, http.MethodGet, "/portal/api/token/orders?limit=1", "", f.tok)
	require.Equal(t, http.StatusOK, lst.Code, lst.Body.String())
	pg := decodeInto[tokenOrderPage](t, lst)
	require.Len(t, pg.Orders, 1)
	require.NotEmpty(t, pg.NextCursor)
	require.NotContains(t, lst.Body.String(), *first.Key)
	// Both purchases fall in one second; paging visits each once.
	next := decodeInto[tokenOrderPage](t, f.portal(t, http.MethodGet, "/portal/api/token/orders?limit=1&cursor="+pg.NextCursor, "", f.tok))
	require.Len(t, next.Orders, 1)
	require.ElementsMatch(t, []string{first.Order.ID, top.Order.ID}, []string{pg.Orders[0].ID, next.Orders[0].ID})

	// The audit has both purchases, without the plaintext.
	n := 0
	for _, e := range f.auditRows(t) {
		require.NotContains(t, e.Detail, *first.Key)
		if e.Action == "portal.token.order" && e.Outcome == audit.OutcomeSuccess {
			n++
		}
	}
	require.Equal(t, 2, n)
}

func TestPortalGatewayCheckoutStoresDiscountAndTarget(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	require.NoError(t, f.h.db.PortalUsers().SetTokenDiscountPct(ctx, famSub, 20))

	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/token/orders",
		orderBody(map[string]string{"package_id": "tp-20m"}), f.tok), http.StatusBadRequest, "idempotency_key_required")

	o := f.checkoutOrder(t, f.tok, "tp-20m", f.keyID, "", "g1", http.StatusCreated)
	require.EqualValues(t, 47200, o.AmountIDR)
	require.EqualValues(t, 59000, o.BaseAmountIDR)
	require.Equal(t, 20, o.DiscountPct)
	require.Equal(t, f.keyID, o.TokenKeyID)
	require.False(t, o.TokenNewKey)
	require.Equal(t, store.PayMethodGateway, o.PayMethod)
	require.Equal(t, store.OrderSourcePortal, o.Source)
	require.Equal(t, store.PaymentPending, o.Status)
	require.EqualValues(t, 1, f.links.Load())

	// The same idempotency key returns it; another click for the same
	// package, target and price reuses the open link.
	require.Equal(t, o.ID, f.checkoutOrder(t, f.tok, "tp-20m", f.keyID, "", "g1", http.StatusOK).ID)
	require.Equal(t, o.ID, f.checkoutOrder(t, f.tok, "tp-20m", f.keyID, "", "g2", http.StatusOK).ID)
	require.EqualValues(t, 1, f.links.Load())
	// The same key for another request is a conflict.
	requireCode(t, f.checkout(t, f.tok, "tp-100m", f.keyID, "", "g1"), http.StatusConflict, "idempotency_conflict")
	requireCode(t, f.checkout(t, f.tok, "tp-20m", "", "new", "g1"), http.StatusConflict, "idempotency_conflict")

	// A new key is another target: its own order, named.
	nk := f.checkoutOrder(t, f.tok, "tp-20m", "", "fresh", "g3", http.StatusCreated)
	require.NotEqual(t, o.ID, nk.ID)
	require.True(t, nk.TokenNewKey)
	require.Empty(t, nk.TokenKeyID)
	require.Equal(t, "fresh", nk.TokenKeyName)
	require.Equal(t, nk.ID, f.checkoutOrder(t, f.tok, "tp-20m", "", "fresh", "g4", http.StatusOK).ID)
	require.NotEqual(t, nk.ID, f.checkoutOrder(t, f.tok, "tp-20m", "", "other", "g5", http.StatusCreated).ID)
	require.EqualValues(t, 3, f.links.Load())

	// A disabled target, by its owner or an admin, is refused at checkout.
	require.NoError(t, f.s.identity.SetDisabled(ctx, f.keyID, true))
	requireCode(t, f.checkout(t, f.tok, "tp-100m", f.keyID, "", "g6"), http.StatusConflict, "token_key_disabled")
	require.NoError(t, f.s.identity.SetDisabled(ctx, f.keyID, false))
	require.NoError(t, f.s.setTokenKeyAdminDisabled(ctx, f.keyID, true))
	requireCode(t, f.checkout(t, f.tok, "tp-100m", f.keyID, "", "g7"), http.StatusConflict, "token_key_disabled")
	require.NoError(t, f.s.setTokenKeyAdminDisabled(ctx, f.keyID, false))

	// Another user's key, a PAYG key id and a bad name.
	addMgmtPortalUser(t, f.s, "sub-b")
	_, keyB := createTokenKey(t, f.s, "sub-b", time.Now().Add(time.Hour))
	requireCode(t, f.checkout(t, f.tok, "tp-100m", keyB, "", "g8"), http.StatusNotFound, "key_not_found")
	requireCode(t, f.checkout(t, f.tok, "tp-100m", f.paygID, "", "g9"), http.StatusNotFound, "key_not_found")
	requireCode(t, f.checkout(t, f.tok, "tp-100m", "", "tab\there", "g10"), http.StatusBadRequest, "invalid_name")

	// A new key past the user's key limit is refused before any link.
	require.NoError(t, f.h.db.PortalUsers().SetTokenKeyLimit(ctx, famSub, 1))
	requireCode(t, f.checkout(t, f.tok, "tp-100m", "", "", "g11"), http.StatusConflict, "token_key_limit")
	require.EqualValues(t, 3, f.links.Load())
}

func TestPortalGatewayBelowMinimumRefused(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	f.s.cfg.Payment.MinTopupIDR = 60000
	requireCode(t, f.checkout(t, f.tok, "tp-20m", f.keyID, "", "m1"), http.StatusBadRequest, "below_gateway_minimum")
	q := decodeInto[map[string]any](t, f.portal(t, http.MethodGet, "/portal/api/token/quote?package_id=tp-20m", "", f.tok))
	require.Equal(t, false, q["gateway_allowed"])

	// The discount decides: the normal price clears the minimum, the
	// discounted one does not.
	f.s.cfg.Payment.MinTopupIDR = 50000
	require.NoError(t, f.h.db.PortalUsers().SetTokenDiscountPct(ctx, famSub, 20))
	requireCode(t, f.checkout(t, f.tok, "tp-20m", f.keyID, "", "m2"), http.StatusBadRequest, "below_gateway_minimum")
	require.Zero(t, f.links.Load())
	orders, err := f.h.db.PaymentOrders().ListByKey(ctx, f.paygID)
	require.NoError(t, err)
	require.Empty(t, orders)

	// The balance still sells it.
	f.buyBalance(t, f.tok, "tp-20m", f.keyID, "", "m3")
}

func TestPortalGatewaySettlesIntoTargetKey(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	// A second key, created through the balance.
	second := f.buyBalance(t, f.tok, "tp-20m", "", "second", "s0")
	before, aerr := f.s.tokenKeyDetail(ctx, famSub, f.keyID)
	require.Nil(t, aerr)

	o := f.checkoutOrder(t, f.tok, "tp-100m", second.KeyID, "", "s1", http.StatusCreated)
	f.payByWebhook(t, o)
	paid, err := f.h.db.PaymentOrders().Get(ctx, o.ID)
	require.NoError(t, err)
	require.Equal(t, store.PaymentCompleted, paid.Status)
	require.Equal(t, second.KeyID, paid.TokenKeyID)

	v, aerr := f.s.tokenKeyDetail(ctx, famSub, second.KeyID)
	require.Nil(t, aerr)
	require.EqualValues(t, 120_000_000, familyTokensTotal(t, v, famClaude))
	after, aerr := f.s.tokenKeyDetail(ctx, famSub, f.keyID)
	require.Nil(t, aerr)
	require.Equal(t, familyTokensTotal(t, before, famClaude), familyTokensTotal(t, after, famClaude), "the other key is untouched")

	// A one-key user's checkout that asks for a new key gets one; it never
	// tops up the only key.
	addMgmtPortalUser(t, f.s, "sub-one")
	tokOne := f.session(t, "sub-one")
	_, onlyKey := createTokenKey(t, f.s, "sub-one", time.Now().Add(time.Hour))
	nk := f.checkoutOrder(t, tokOne, "tp-20m", "", "brand new", "s2", http.StatusCreated)
	f.payByWebhook(t, nk)
	keys, err := f.h.db.TokenKeys().ListBySub(ctx, "sub-one")
	require.NoError(t, err)
	require.Len(t, keys, 2)
	paid, err = f.h.db.PaymentOrders().Get(ctx, nk.ID)
	require.NoError(t, err)
	require.NotEqual(t, onlyKey, paid.TokenKeyID)
	created, err := f.h.db.TokenKeys().Get(ctx, paid.TokenKeyID)
	require.NoError(t, err)
	require.Equal(t, "brand new", created.Name)
	bals, err := f.h.db.TokenFamilyBalances().ListByKey(ctx, onlyKey)
	require.NoError(t, err)
	require.Empty(t, bals)
}

func TestPortalOpenOrderKeepsPriceAfterDiscountChange(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	first := f.checkoutOrder(t, f.tok, "tp-100m", f.keyID, "", "d1", http.StatusCreated)
	require.EqualValues(t, 259000, first.AmountIDR)
	require.Zero(t, first.DiscountPct)

	require.NoError(t, f.h.db.PortalUsers().SetTokenDiscountPct(ctx, famSub, 10))
	// The open order keeps its price; a retry of it still answers it.
	require.Equal(t, first.ID, f.checkoutOrder(t, f.tok, "tp-100m", f.keyID, "", "d1", http.StatusOK).ID)
	stored, err := f.h.db.PaymentOrders().Get(ctx, first.ID)
	require.NoError(t, err)
	require.EqualValues(t, 259000, stored.AmountIDR)
	require.Zero(t, stored.DiscountPct)

	// A new click pays the new price in a new order.
	second := f.checkoutOrder(t, f.tok, "tp-100m", f.keyID, "", "d2", http.StatusCreated)
	require.NotEqual(t, first.ID, second.ID)
	require.EqualValues(t, 233100, second.AmountIDR)
	require.EqualValues(t, 259000, second.BaseAmountIDR)
	require.Equal(t, 10, second.DiscountPct)

	// Paying the first order still grants the package at its own terms.
	f.payByWebhook(t, first)
	paid, err := f.h.db.PaymentOrders().Get(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, store.PaymentCompleted, paid.Status)
	require.EqualValues(t, 259000, paid.AmountIDR)
	view := decodeInto[tokenOrderPage](t, f.portal(t, http.MethodGet, "/portal/api/token/orders", "", f.tok))
	for _, o := range view.Orders {
		if o.ID == first.ID {
			require.EqualValues(t, 259000, o.AmountIDR)
			require.EqualValues(t, 259000, o.NormalIDR)
			require.Zero(t, o.DiscountPct)
		}
	}
}

func TestPortalManagementKeyAckRequiredAndShownOnce(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	// The fixture's management key goes, so this user starts with none.
	require.NoError(t, f.h.db.ManagementKeys().Delete(ctx, f.mgmtID))
	require.NoError(t, f.s.identity.Delete(ctx, f.mgmtID))

	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/management-keys", `{"name":"ci"}`, f.tok), http.StatusBadRequest, "acknowledgement_required")
	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/management-keys", `{"name":"ci","acknowledged":false}`, f.tok), http.StatusBadRequest, "acknowledgement_required")
	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/management-keys", `{"name":"","acknowledged":true}`, f.tok), http.StatusBadRequest, "invalid_name")
	mks, err := f.h.db.ManagementKeys().ListBySub(ctx, famSub)
	require.NoError(t, err)
	require.Empty(t, mks)

	rec := f.portal(t, http.MethodPost, "/portal/api/management-keys", `{"name":" ci ","acknowledged":true}`, f.tok)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	created := decodeInto[map[string]any](t, rec)
	plain := created["key"].(string)
	id := created["id"].(string)
	require.Equal(t, "ci", created["name"])
	require.NotEmpty(t, created["display"])
	require.Equal(t, false, created["disabled"])

	key, err := f.s.identity.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, store.ScopeTokenManagement, key.Scopes)
	require.Empty(t, key.PlanID)
	// It works on the management API, and only there.
	require.Equal(t, http.StatusOK, f.call(t, http.MethodGet, "/v1/balance", "", plain).Code)
	requireCode(t, f.call(t, http.MethodGet, "/v1/models", "", plain), http.StatusForbidden, "management_key_not_allowed")

	// The list never shows the plaintext; there is no reveal.
	list := f.portal(t, http.MethodGet, "/portal/api/management-keys", "", f.tok)
	require.Equal(t, http.StatusOK, list.Code)
	require.NotContains(t, list.Body.String(), plain)
	views := decodeInto[map[string][]managementKeyView](t, list)["keys"]
	require.Len(t, views, 1)
	require.Equal(t, id, views[0].ID)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rv := f.portal(t, method, "/portal/api/management-keys/"+id+"/reveal", "", f.tok)
		require.NotContains(t, rv.Body.String(), plain)
		require.NotContains(t, rv.Header().Get("Content-Type"), "application/json")
	}
	// A management key is not a token key either.
	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+id+"/reveal", "", f.tok), http.StatusNotFound, "key_not_found")

	// Rotate returns the new plaintext once; the old key stops at once.
	rot := f.portal(t, http.MethodPost, "/portal/api/management-keys/"+id+"/rotate", "", f.tok)
	require.Equal(t, http.StatusOK, rot.Code, rot.Body.String())
	newPlain := decodeInto[map[string]string](t, rot)["key"]
	require.NotEqual(t, plain, newPlain)
	require.Equal(t, http.StatusUnauthorized, f.call(t, http.MethodGet, "/v1/balance", "", plain).Code)
	require.Equal(t, http.StatusOK, f.call(t, http.MethodGet, "/v1/balance", "", newPlain).Code)

	// An admin-disabled key stays disabled through a rotate.
	require.NoError(t, f.s.setManagementKeyAdminDisabled(ctx, id, true))
	rot = f.portal(t, http.MethodPost, "/portal/api/management-keys/"+id+"/rotate", "", f.tok)
	require.Equal(t, http.StatusOK, rot.Code, rot.Body.String())
	third := decodeInto[map[string]string](t, rot)["key"]
	require.Equal(t, http.StatusUnauthorized, f.call(t, http.MethodGet, "/v1/balance", "", third).Code)
	views = decodeInto[map[string][]managementKeyView](t, f.portal(t, http.MethodGet, "/portal/api/management-keys", "", f.tok))["keys"]
	require.True(t, views[0].AdminDisabled)
	require.True(t, views[0].Disabled)
	require.NoError(t, f.s.setManagementKeyAdminDisabled(ctx, id, false))
	require.Equal(t, http.StatusOK, f.call(t, http.MethodGet, "/v1/balance", "", third).Code)

	// Another user cannot touch it.
	addMgmtPortalUser(t, f.s, "sub-b")
	tokB := f.session(t, "sub-b")
	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/management-keys/"+id+"/rotate", "", tokB), http.StatusNotFound, "key_not_found")
	requireCode(t, f.portal(t, http.MethodDelete, "/portal/api/management-keys/"+id, "", tokB), http.StatusNotFound, "key_not_found")
	require.Empty(t, decodeInto[map[string][]managementKeyView](t, f.portal(t, http.MethodGet, "/portal/api/management-keys", "", tokB))["keys"])
	require.Equal(t, http.StatusOK, f.call(t, http.MethodGet, "/v1/balance", "", third).Code)

	// Delete stops it at once.
	require.Equal(t, http.StatusOK, f.portal(t, http.MethodDelete, "/portal/api/management-keys/"+id, "", f.tok).Code)
	require.Equal(t, http.StatusUnauthorized, f.call(t, http.MethodGet, "/v1/balance", "", third).Code)
	requireCode(t, f.portal(t, http.MethodDelete, "/portal/api/management-keys/"+id, "", f.tok), http.StatusNotFound, "key_not_found")

	// Nothing stored or audited holds a plaintext.
	for _, e := range f.auditRows(t) {
		for _, secret := range []string{plain, newPlain, third} {
			require.NotContains(t, e.Detail, secret, e.Action)
			require.NotContains(t, e.Target, secret, e.Action)
		}
	}
}

func TestPortalManagementKeyLimit(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	create := func(name string) *httptest.ResponseRecorder {
		return f.portal(t, http.MethodPost, "/portal/api/management-keys", `{"name":"`+name+`","acknowledged":true}`, f.tok)
	}
	// The fixture holds one; a second is allowed, a third is not.
	second := create("two")
	require.Equal(t, http.StatusCreated, second.Code, second.Body.String())
	requireCode(t, create("three"), http.StatusConflict, "management_key_limit")

	// Concurrent creates never pass the limit.
	require.Equal(t, http.StatusOK, f.portal(t, http.MethodDelete, "/portal/api/management-keys/"+decodeInto[map[string]any](t, second)["id"].(string), "", f.tok).Code)
	var wg sync.WaitGroup
	var ok, limited atomic.Int32
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := create("race-" + strconv.Itoa(i))
			switch rec.Code {
			case http.StatusCreated:
				ok.Add(1)
			case http.StatusConflict:
				limited.Add(1)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, ok.Load())
	require.EqualValues(t, 5, limited.Load())
	mks, err := f.h.db.ManagementKeys().ListBySub(ctx, famSub)
	require.NoError(t, err)
	require.Len(t, mks, maxManagementKeys)
	var scoped int
	require.NoError(t, f.h.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE scopes = ?`, store.ScopeTokenManagement).Scan(&scoped))
	require.Equal(t, maxManagementKeys, scoped, "no orphan api key from a refused create")

	// The limit is per user.
	addMgmtPortalUser(t, f.s, "sub-b")
	rec := f.portal(t, http.MethodPost, "/portal/api/management-keys", `{"name":"b","acknowledged":true}`, f.session(t, "sub-b"))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
}

func TestPortalRevealOwnTokenKeyOnly(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	bought := f.buyBalance(t, f.tok, "tp-20m", "", "sealed", "r1")

	rv := f.portal(t, http.MethodPost, "/portal/api/token/keys/"+bought.KeyID+"/reveal", "", f.tok)
	require.Equal(t, http.StatusOK, rv.Code, rv.Body.String())
	require.Equal(t, "no-store", rv.Header().Get("Cache-Control"))
	require.Equal(t, *bought.Key, decodeInto[map[string]string](t, rv)["key"])

	// A key without a sealed copy cannot be revealed until a rotate seals
	// the new one.
	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/reveal", "", f.tok), http.StatusNotFound, "key_not_revealable")
	sealedNow := decodeInto[map[string]string](t, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/rotate", "", f.tok))["key"]
	require.Equal(t, sealedNow, decodeInto[map[string]string](t, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/reveal", "", f.tok))["key"])

	// Another user gets 404 for it, the same as for a key that does not exist.
	addMgmtPortalUser(t, f.s, "sub-b")
	tokB := f.session(t, "sub-b")
	rec := f.portal(t, http.MethodPost, "/portal/api/token/keys/"+bought.KeyID+"/reveal", "", tokB)
	requireCode(t, rec, http.StatusNotFound, "key_not_found")
	require.NotContains(t, rec.Body.String(), *bought.Key)

	// After a rotate the reveal opens the new key.
	rot := decodeInto[map[string]string](t, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+bought.KeyID+"/rotate", "", f.tok))["key"]
	require.Equal(t, rot, decodeInto[map[string]string](t, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+bought.KeyID+"/reveal", "", f.tok))["key"])

	// The old single-key reveal route is gone.
	old := f.portal(t, http.MethodPost, "/portal/api/token/key/reveal", "", f.tok)
	require.NotEqual(t, http.StatusOK, old.Code)
	require.NotContains(t, old.Body.String(), rot)

	reveals := 0
	for _, e := range f.auditRows(t) {
		require.NotContains(t, e.Detail, *bought.Key)
		require.NotContains(t, e.Detail, rot)
		if e.Action == "portal.token_key.reveal" {
			reveals++
		}
	}
	require.Equal(t, 5, reveals, "every reveal, refused or not, is audited")
	tk, err := f.h.db.TokenKeys().Get(ctx, bought.KeyID)
	require.NoError(t, err)
	require.NotContains(t, tk.SealedKey.Ciphertext, rot)
}

// Orders that name no key predate many keys per user: they count only for
// the user's oldest key.
func TestTokenKeyOrdersLegacyCountForOldestKeyOnly(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	now := time.Now()
	require.NoError(t, f.h.db.PaymentOrders().Create(ctx, store.PaymentOrder{
		ID: "legacy-1", TenantID: adminTenant, KeyID: f.paygID, GoogleSub: famSub, AmountIDR: 59000,
		Status: store.PaymentCompleted, Product: store.ProductToken, TokenPackageID: "tp-20m",
		TokenKind: string(store.TokenPackageTokens), TokenAmount: 20_000_000, TokenFamilyID: famClaude,
		CreatedAt: now, UpdatedAt: now, PaidAt: now.UTC().Format(time.RFC3339),
	}))
	// The fixture key is the oldest by its time, not by a tie on the id.
	_, err := f.h.db.SQL().ExecContext(ctx, `UPDATE token_keys SET created_at = ? WHERE key_id = ?`,
		now.Add(-time.Hour).UTC().Format(time.RFC3339), f.keyID)
	require.NoError(t, err)
	later := f.buyBalance(t, f.tok, "tp-20m", "", "later", "l1")

	oldTK, err := f.h.db.TokenKeys().Get(ctx, f.keyID)
	require.NoError(t, err)
	newTK, err := f.h.db.TokenKeys().Get(ctx, later.KeyID)
	require.NoError(t, err)
	oldOrders, err := f.s.tokenKeyOrders(ctx, oldTK)
	require.NoError(t, err)
	newOrders, err := f.s.tokenKeyOrders(ctx, newTK)
	require.NoError(t, err)
	ids := func(os []store.PaymentOrder) []string {
		var out []string
		for _, o := range os {
			out = append(out, o.ID)
		}
		return out
	}
	require.Equal(t, []string{"legacy-1"}, ids(oldOrders))
	require.Equal(t, []string{later.Order.ID}, ids(newOrders))
}

func TestTruncateStringKeepsWholeCharacters(t *testing.T) {
	require.Equal(t, "ab", truncateString("abc", 2))
	require.Equal(t, "a", truncateString("aé", 2), "never half of é")
	require.Equal(t, "aé", truncateString("aé", 3))
	require.Equal(t, "�", truncateString("\xff", 10))
	require.Equal(t, "", truncateString("é", 1))
}

// The mutating portal token routes refuse cross-site requests: a page on a
// sibling subdomain shares the site, so SameSite cookies do not stop it.
func TestPortalWritesRefuseCrossSite(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	evil := "https://box-123.example.net"
	buy := orderBody(map[string]string{"package_id": "tp-20m", "pay_method": "balance", "key_name": "x", "idempotency_key": "c1"})

	requireCode(t, f.raw(t, http.MethodPost, "/portal/api/token/orders", buy, f.tok, "Content-Type", "application/json", "Origin", evil),
		http.StatusForbidden, "bad_origin")
	requireCode(t, f.raw(t, http.MethodPost, "/portal/api/token/orders", buy, f.tok, "Content-Type", "text/plain"),
		http.StatusUnsupportedMediaType, "json_required")
	requireCode(t, f.raw(t, http.MethodPost, "/portal/api/token/orders", buy, f.tok, "Content-Type", "text/plain", "Origin", "http://example.com"),
		http.StatusUnsupportedMediaType, "json_required")
	requireCode(t, f.raw(t, http.MethodPost, "/portal/api/management-keys", `{"name":"x","acknowledged":true}`, f.tok, "Content-Type", "application/json", "Origin", evil),
		http.StatusForbidden, "bad_origin")
	// Bodyless key actions: a foreign or missing Origin is refused.
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/portal/api/token/keys/" + f.keyID + "/rotate"},
		{http.MethodPost, "/portal/api/token/keys/" + f.keyID + "/disable"},
		{http.MethodPost, "/portal/api/token/keys/" + f.keyID + "/reveal"},
		{http.MethodDelete, "/portal/api/token/keys/" + f.keyID},
		{http.MethodPost, "/portal/api/management-keys/" + f.mgmtID + "/rotate"},
		{http.MethodDelete, "/portal/api/management-keys/" + f.mgmtID},
	} {
		requireCode(t, f.raw(t, c.method, c.path, "", f.tok, "Origin", evil), http.StatusForbidden, "bad_origin")
		requireCode(t, f.raw(t, c.method, c.path, "", f.tok), http.StatusForbidden, "bad_origin")
		requireCode(t, f.raw(t, c.method, c.path, "", f.tok, "Content-Type", "text/plain"), http.StatusForbidden, "bad_origin")
	}

	// Nothing was bought, minted, rotated or deleted.
	bal, err := f.s.budgetEngine.BalanceMicros(ctx, store.ScopeAPIKey, f.paygID)
	require.NoError(t, err)
	require.EqualValues(t, 20_000_000, bal)
	keys, err := f.h.db.TokenKeys().ListBySub(ctx, famSub)
	require.NoError(t, err)
	require.Len(t, keys, 1)
	mks, err := f.h.db.ManagementKeys().ListBySub(ctx, famSub)
	require.NoError(t, err)
	require.Len(t, mks, 1)
	_, err = f.s.identity.Authenticate(ctx, f.tokenKey)
	require.NoError(t, err, "the token key still works")
	require.Equal(t, http.StatusOK, f.call(t, http.MethodGet, "/v1/balance", "", f.mgmtKey).Code)
	require.Zero(t, f.links.Load())

	// The portal's own requests pass: JSON with its Origin, JSON without an
	// Origin (a non-simple request a foreign page cannot send), and a
	// bodyless action with its Origin.
	require.Equal(t, http.StatusCreated, f.raw(t, http.MethodPost, "/portal/api/token/orders", buy, f.tok,
		"Content-Type", "application/json", "Origin", "http://example.com").Code)
	require.Equal(t, http.StatusCreated, f.raw(t, http.MethodPost, "/portal/api/token/orders",
		orderBody(map[string]string{"package_id": "tp-20m", "pay_method": "balance", "idempotency_key": "c2"}), f.tok,
		"Content-Type", "application/json; charset=utf-8").Code)
	require.Equal(t, http.StatusOK, f.raw(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/disable", "", f.tok,
		"Origin", "http://example.com").Code)
}

// Open new-key checkouts count against the key limit, so parallel tabs
// cannot each open a link for the last free key.
func TestPortalGatewayPendingNewKeysCountAgainstLimit(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	require.NoError(t, f.h.db.PortalUsers().SetTokenKeyLimit(ctx, famSub, 2))
	a := f.checkoutOrder(t, f.tok, "tp-20m", "", "a", "p1", http.StatusCreated)
	requireCode(t, f.checkout(t, f.tok, "tp-20m", "", "b", "p2"), http.StatusConflict, "token_key_limit")
	requireCode(t, f.checkout(t, f.tok, "tp-100m", "", "", "p3"), http.StatusConflict, "token_key_limit")
	// The same checkout again reuses its own link, and top-ups still sell.
	require.Equal(t, a.ID, f.checkoutOrder(t, f.tok, "tp-20m", "", "a", "p4", http.StatusOK).ID)
	f.checkoutOrder(t, f.tok, "tp-20m", f.keyID, "", "p5", http.StatusCreated)
	require.EqualValues(t, 2, f.links.Load())
}

// A pending order from before checkouts named a target never answers a new
// request: settled, it would top up the user's only key.
func TestPortalLegacyPendingOrderNeverMatches(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	now := time.Now()
	pkg, err := f.h.db.TokenPackages().Get(ctx, "tp-20m")
	require.NoError(t, err)
	legacy := store.PaymentOrder{
		ID: "legacy-open", TenantID: adminTenant, KeyID: f.paygID, GoogleSub: famSub, AmountIDR: pkg.PriceIDR,
		Status: store.PaymentPending, Provider: "sumopod", PaymentLinkURL: "https://pay.example/legacy",
		IdempotencyKey: "leg", CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour).UTC().Format(time.RFC3339),
		Product: store.ProductToken, TokenPackageID: pkg.ID, TokenKind: string(pkg.Kind), TokenAmount: pkg.Tokens,
		TokenDays: pkg.Days, TokenFamilyID: pkg.FamilyID, TokenRPMLimit: pkg.RPMLimit, TokenConcurrencyLimit: pkg.ConcurrencyLimit,
	}
	require.NoError(t, f.h.db.PaymentOrders().Create(ctx, legacy))
	requireCode(t, f.checkout(t, f.tok, "tp-20m", "", "", "leg"), http.StatusConflict, "idempotency_conflict")
	fresh := f.checkoutOrder(t, f.tok, "tp-20m", "", "", "leg-2", http.StatusCreated)
	require.NotEqual(t, legacy.ID, fresh.ID, "a legacy link is never reused")

	// An open order of another user is never reused either.
	o := fresh
	_, found := f.s.openTokenOrder([]store.PaymentOrder{o}, tokenCheckout{sub: "someone-else", pkg: pkg, payIDR: o.AmountIDR,
		target: tokenCheckoutTarget{}}, time.Now())
	require.False(t, found)
	_, found = f.s.openTokenOrder([]store.PaymentOrder{o}, tokenCheckout{sub: famSub, pkg: pkg, payIDR: o.AmountIDR,
		target: tokenCheckoutTarget{}}, time.Now())
	require.True(t, found)
}

func TestAuditTextDropsControlCharacters(t *testing.T) {
	require.Equal(t, "ab", auditText("a\x00\nb", 64))
	require.Equal(t, "a\uFFFDb", auditText("a\xffb", 64))
	require.Equal(t, "ab", auditText("a\u0007b\u0085", 2))
}
