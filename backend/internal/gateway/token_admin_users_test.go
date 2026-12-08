package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/store"
)

// admin sends one request to the dashboard API through the full router with
// a dashboard session, from loopback.
func (f *portalTokFix) admin(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	tok, err := f.s.auth.IssueSession()
	require.NoError(t, err)
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/api"+path, rd)
	req.RemoteAddr = "127.0.0.1:1234"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
	rec := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(rec, req)
	return rec
}

func (f *portalTokFix) displayOf(t *testing.T, keyID string) string {
	t.Helper()
	k, err := f.s.identity.Get(t.Context(), keyID)
	require.NoError(t, err)
	return k.Display
}

// addTokenOrder stores a token order of sub straight in the database.
func addTokenOrder(t *testing.T, s *Server, id, sub, payMethod string, status store.PaymentOrderStatus, amount int64, paid time.Time, product string) {
	t.Helper()
	paidAt := ""
	if !paid.IsZero() {
		paidAt = paid.UTC().Format(time.RFC3339)
	}
	require.NoError(t, s.db.PaymentOrders().Create(t.Context(), store.PaymentOrder{
		ID: id, TenantID: store.DefaultTenantID, KeyID: "k-" + sub, GoogleSub: sub, AmountIDR: amount,
		Status: status, Provider: "sumopod", IdempotencyKey: "idem-" + id, Product: product,
		PayMethod: payMethod, Source: store.OrderSourcePortal, CreatedAt: paid.Add(-time.Minute), UpdatedAt: paid, PaidAt: paidAt,
	}))
}

type adminTokenUser struct {
	GoogleSub      string `json:"google_sub"`
	Email          string `json:"email"`
	TokenKeys      int    `json:"token_keys"`
	TokenKeyLimit  int    `json:"token_key_limit"`
	ActiveKeys     int    `json:"active_keys"`
	ManagementKeys int    `json:"management_keys"`
	Spend30dIDR    int64  `json:"spend_30d_idr"`
	DiscountPct    int    `json:"discount_pct"`
}

type adminTokenUsersPage struct {
	Users []adminTokenUser `json:"users"`
	Total int              `json:"total"`
}

func TestAdminTokenUsersListAndSearch(t *testing.T) {
	f := newPortalTokFix(t)
	s, ctx, now := f.s, t.Context(), time.Now()

	// sub-b: two token keys, one with a running balance and one disabled.
	addMgmtPortalUser(t, s, "sub-b")
	_, b1 := createTokenKey(t, s, "sub-b", now.Add(24*time.Hour))
	_, b2 := createTokenKey(t, s, "sub-b", now.Add(24*time.Hour))
	grantFamilyBalance(t, s.db, "sub-b", b1, famClaude, 1000, now.Add(24*time.Hour))
	grantFamilyBalance(t, s.db, "sub-b", b2, famDeepSeek, 1000, now.Add(24*time.Hour))
	require.NoError(t, s.identity.SetDisabled(ctx, b2, true))
	// sub-c: a portal user without keys is not listed.
	addMgmtPortalUser(t, s, "sub-c")
	// sub-d: only a management key.
	addMgmtPortalUser(t, s, "sub-d")
	createManagementKey(t, s, "sub-d")

	require.NoError(t, s.db.PortalUsers().SetTokenDiscountPct(ctx, famSub, 15))
	require.NoError(t, s.db.PortalUsers().SetTokenKeyLimit(ctx, famSub, 5))
	addTokenOrder(t, s, "o-gw", famSub, store.PayMethodGateway, store.PaymentCompleted, 100000, now, store.ProductToken)
	addTokenOrder(t, s, "o-bal", famSub, store.PayMethodBalance, store.PaymentCompleted, 50000, now.Add(-48*time.Hour), store.ProductToken)
	addTokenOrder(t, s, "o-old", famSub, store.PayMethodGateway, store.PaymentCompleted, 999, now.Add(-40*24*time.Hour), store.ProductToken)
	addTokenOrder(t, s, "o-pend", famSub, store.PayMethodGateway, store.PaymentPending, 777, now, store.ProductToken)
	addTokenOrder(t, s, "o-credit", famSub, store.PayMethodGateway, store.PaymentCompleted, 5555, now, store.ProductCredit)
	addTokenOrder(t, s, "o-other", "sub-b", store.PayMethodGateway, store.PaymentCompleted, 3000, now, store.ProductToken)

	list := func(query string) adminTokenUsersPage {
		t.Helper()
		rec := f.admin(t, http.MethodGet, "/token-packages/users"+query, "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return decodeInto[adminTokenUsersPage](t, rec)
	}

	all := list("")
	require.Equal(t, 3, all.Total)
	require.Len(t, all.Users, 3)
	require.Equal(t, []string{famSub, "sub-b", "sub-d"}, []string{all.Users[0].GoogleSub, all.Users[1].GoogleSub, all.Users[2].GoogleSub}, "by email")
	require.Equal(t, adminTokenUser{
		GoogleSub: famSub, Email: "fam@example.com", TokenKeys: 1, TokenKeyLimit: 5, ActiveKeys: 1,
		ManagementKeys: 1, Spend30dIDR: 150000, DiscountPct: 15,
	}, all.Users[0])
	require.Equal(t, adminTokenUser{
		GoogleSub: "sub-b", Email: "sub-b@example.com", TokenKeys: 2, ActiveKeys: 1, Spend30dIDR: 3000,
	}, all.Users[1])
	require.Equal(t, adminTokenUser{GoogleSub: "sub-d", Email: "sub-d@example.com", ManagementKeys: 1}, all.Users[2])

	p1, p2 := list("?limit=2&page=1"), list("?limit=2&page=2")
	require.Equal(t, 3, p1.Total)
	require.Len(t, p1.Users, 2)
	require.Len(t, p2.Users, 1)
	require.Equal(t, "sub-d", p2.Users[0].GoogleSub)
	require.Empty(t, list("?limit=2&page=3").Users)
	require.Len(t, list("?limit=1000").Users, 3, "a large limit is capped, not refused")

	byEmail := list("?q=" + url.QueryEscape("FAM@Example"))
	require.Equal(t, 1, byEmail.Total)
	require.Equal(t, famSub, byEmail.Users[0].GoogleSub)
	byDisplay := list("?q=" + url.QueryEscape(f.displayOf(t, b2)))
	require.Equal(t, 1, byDisplay.Total)
	require.Equal(t, "sub-b", byDisplay.Users[0].GoogleSub)
	byMgmtDisplay := list("?q=" + url.QueryEscape(f.displayOf(t, f.mgmtID)))
	require.Equal(t, famSub, byMgmtDisplay.Users[0].GoogleSub)
	require.Equal(t, 0, list("?q="+url.QueryEscape("%")).Total, "LIKE wildcards match literally")
	require.Equal(t, "sub-d", list("?q=sub-d").Users[0].GoogleSub, "an exact google sub matches")

	// A search also finds portal users without keys, so an admin can set a
	// discount or key limit before their first purchase.
	keyless := list("?q=" + url.QueryEscape("sub-c@"))
	require.Equal(t, 1, keyless.Total)
	require.Equal(t, adminTokenUser{GoogleSub: "sub-c", Email: "sub-c@example.com"}, keyless.Users[0])
	require.Equal(t, "sub-c", list("?q=sub-c").Users[0].GoogleSub, "an exact google sub of a keyless user matches")
	require.Equal(t, 4, list("?q="+url.QueryEscape("@example.com")).Total, "holders and the keyless user")

	for _, bad := range []string{"?q=" + url.QueryEscape("a\x01b"), "?q=" + url.QueryEscape(strings.Repeat("x", 201)),
		"?limit=abc", "?limit=0", "?page=0", "?page=x", "?page=1000001"} {
		rec := f.admin(t, http.MethodGet, "/token-packages/users"+bad, "")
		require.Equal(t, http.StatusBadRequest, rec.Code, bad+": "+rec.Body.String())
	}
}

type adminTokenUserDetail struct {
	User           adminTokenUser      `json:"user"`
	TokenKeys      []tokenKeyView      `json:"token_keys"`
	ManagementKeys []managementKeyView `json:"management_keys"`
	Orders         []tokenOrderView    `json:"orders"`
}

func TestAdminTokenUserDetail(t *testing.T) {
	f := newPortalTokFix(t)
	bought := f.buyBalance(t, f.tok, "tp-20m", "", "second", "detail-1")
	require.NotNil(t, bought.Key)

	rec := f.admin(t, http.MethodGet, "/token-packages/users/"+famSub, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body := rec.Body.String()
	for _, secret := range []string{f.tokenKey, f.mgmtKey, *bought.Key} {
		require.NotContains(t, body, secret, "no plaintext in the detail")
	}
	d := decodeInto[adminTokenUserDetail](t, rec)
	require.Equal(t, famSub, d.User.GoogleSub)
	require.Equal(t, "fam@example.com", d.User.Email)
	require.Equal(t, 2, d.User.TokenKeys)
	require.Equal(t, 1, d.User.ManagementKeys)
	require.EqualValues(t, bought.Order.AmountIDR, d.User.Spend30dIDR)

	require.Len(t, d.TokenKeys, 2)
	ids := map[string]tokenKeyView{}
	for _, k := range d.TokenKeys {
		ids[k.ID] = k
	}
	require.Len(t, ids[f.keyID].Families, 2)
	require.Equal(t, f.displayOf(t, f.keyID), ids[f.keyID].Display)
	require.Equal(t, "second", ids[bought.KeyID].Name)

	require.Len(t, d.ManagementKeys, 1)
	require.Equal(t, f.mgmtID, d.ManagementKeys[0].ID)
	require.Equal(t, f.displayOf(t, f.mgmtID), d.ManagementKeys[0].Display)
	require.False(t, d.ManagementKeys[0].Disabled)

	require.Len(t, d.Orders, 1)
	o := d.Orders[0]
	require.Equal(t, bought.Order.ID, o.ID)
	require.Equal(t, store.PayMethodBalance, o.PayMethod)
	require.Equal(t, store.OrderSourcePortal, o.Source)
	require.Equal(t, bought.KeyID, o.TokenKeyID)
	require.Equal(t, "completed", o.Status)

	// A portal user without keys still opens, with empty lists.
	addMgmtPortalUser(t, f.s, "sub-empty")
	rec = f.admin(t, http.MethodGet, "/token-packages/users/sub-empty", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `[]`, mustJSONField(t, rec, "token_keys"))
	require.JSONEq(t, `[]`, mustJSONField(t, rec, "orders"))

	for _, sub := range []string{"nobody", url.PathEscape("a\x01b"), strings.Repeat("s", 300)} {
		rec := f.admin(t, http.MethodGet, "/token-packages/users/"+sub, "")
		require.Equal(t, http.StatusNotFound, rec.Code, sub+": "+rec.Body.String())
	}
}

func mustJSONField(t *testing.T, rec *httptest.ResponseRecorder, field string) string {
	t.Helper()
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &m))
	return string(m[field])
}

func TestAdminToggleTokenAndManagementKey(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	require.Equal(t, http.StatusOK, f.chatWith(t, f.tokenKey))

	rec := f.admin(t, http.MethodPost, "/token-packages/keys/"+f.keyID+"/toggle", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"disabled":true}`, rec.Body.String())
	require.Equal(t, http.StatusUnauthorized, f.chatWith(t, f.tokenKey), "the key stops at once")
	tk, err := f.s.db.TokenKeys().Get(ctx, f.keyID)
	require.NoError(t, err)
	require.True(t, tk.AdminDisabled)

	// The owner cannot lift it, from the portal or the management API.
	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/enable", "", f.tok), http.StatusForbidden, "disabled_by_admin")
	requireCode(t, f.call(t, http.MethodPost, "/v1/token-keys/"+f.keyID+"/enable", "", f.mgmtKey), http.StatusForbidden, "disabled_by_admin")
	require.Equal(t, http.StatusUnauthorized, f.chatWith(t, f.tokenKey))

	rec = f.admin(t, http.MethodPost, "/token-packages/keys/"+f.keyID+"/toggle", "")
	require.JSONEq(t, `{"disabled":false}`, rec.Body.String())
	require.Equal(t, http.StatusOK, f.chatWith(t, f.tokenKey))

	// An owner disable is lifted by an admin toggle.
	require.Equal(t, http.StatusOK, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/disable", "", f.tok).Code)
	rec = f.admin(t, http.MethodPost, "/token-packages/keys/"+f.keyID+"/toggle", "")
	require.JSONEq(t, `{"disabled":false}`, rec.Body.String())
	require.Equal(t, http.StatusOK, f.chatWith(t, f.tokenKey))

	// A disabled management key is refused on the management API.
	require.Equal(t, http.StatusOK, f.call(t, http.MethodGet, "/v1/balance", "", f.mgmtKey).Code)
	rec = f.admin(t, http.MethodPost, "/token-packages/management-keys/"+f.mgmtID+"/toggle", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"disabled":true}`, rec.Body.String())
	require.Equal(t, http.StatusUnauthorized, f.call(t, http.MethodGet, "/v1/balance", "", f.mgmtKey).Code)
	mk, err := f.s.db.ManagementKeys().Get(ctx, f.mgmtID)
	require.NoError(t, err)
	require.True(t, mk.AdminDisabled)
	rec = f.admin(t, http.MethodPost, "/token-packages/management-keys/"+f.mgmtID+"/toggle", "")
	require.JSONEq(t, `{"disabled":false}`, rec.Body.String())
	require.Equal(t, http.StatusOK, f.call(t, http.MethodGet, "/v1/balance", "", f.mgmtKey).Code)

	// Each route takes only its own kind of key.
	for _, c := range []struct{ path, id string }{
		{"/token-packages/keys/%s/toggle", f.mgmtID},
		{"/token-packages/keys/%s/toggle", f.paygID},
		{"/token-packages/keys/%s/toggle", "nope"},
		{"/token-packages/management-keys/%s/toggle", f.keyID},
		{"/token-packages/management-keys/%s/toggle", f.paygID},
		{"/token-packages/management-keys/%s/toggle", strings.Repeat("x", 65)},
	} {
		rec := f.admin(t, http.MethodPost, strings.Replace(c.path, "%s", c.id, 1), "")
		require.Equal(t, http.StatusNotFound, rec.Code, c.path+" "+c.id)
	}
	payg, err := f.s.identity.Get(ctx, f.paygID)
	require.NoError(t, err)
	require.False(t, payg.Disabled)

	var toggles int
	for _, e := range f.auditRows(t) {
		if e.Action == "token-packages.keys.toggle" && e.Target == f.keyID && e.Outcome == "success" {
			toggles++
		}
	}
	require.Equal(t, 3, toggles)
}

// The dashboard's generic key update is an admin disable for token and
// management keys: their owner cannot undo it.
func TestAdminGenericKeyUpdateIsAdminDisable(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()

	rec := f.admin(t, http.MethodPatch, "/keys/"+f.keyID, `{"disabled":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	tk, err := f.s.db.TokenKeys().Get(ctx, f.keyID)
	require.NoError(t, err)
	require.True(t, tk.AdminDisabled)
	require.Equal(t, http.StatusUnauthorized, f.chatWith(t, f.tokenKey))
	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/enable", "", f.tok), http.StatusForbidden, "disabled_by_admin")
	requireCode(t, f.call(t, http.MethodPost, "/v1/token-keys/"+f.keyID+"/enable", "", f.mgmtKey), http.StatusForbidden, "disabled_by_admin")
	require.Equal(t, http.StatusUnauthorized, f.chatWith(t, f.tokenKey))

	rec = f.admin(t, http.MethodPatch, "/keys/"+f.keyID, `{"disabled":false}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	tk, err = f.s.db.TokenKeys().Get(ctx, f.keyID)
	require.NoError(t, err)
	require.False(t, tk.AdminDisabled)
	require.Equal(t, http.StatusOK, f.chatWith(t, f.tokenKey))

	rec = f.admin(t, http.MethodPatch, "/keys/"+f.mgmtID, `{"disabled":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	mk, err := f.s.db.ManagementKeys().Get(ctx, f.mgmtID)
	require.NoError(t, err)
	require.True(t, mk.AdminDisabled)
	require.Equal(t, http.StatusUnauthorized, f.call(t, http.MethodGet, "/v1/balance", "", f.mgmtKey).Code)
	// Re-enabling only the api key does not lift the admin disable.
	require.NoError(t, f.s.identity.SetDisabled(ctx, f.mgmtID, false))
	requireCode(t, f.call(t, http.MethodGet, "/v1/balance", "", f.mgmtKey), http.StatusForbidden, "disabled_by_admin")
	rec = f.admin(t, http.MethodPatch, "/keys/"+f.mgmtID, `{"disabled":false}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, http.StatusOK, f.call(t, http.MethodGet, "/v1/balance", "", f.mgmtKey).Code)

	// A PAYG key keeps the plain flag.
	rec = f.admin(t, http.MethodPatch, "/keys/"+f.paygID, `{"disabled":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payg, err := f.s.identity.Get(ctx, f.paygID)
	require.NoError(t, err)
	require.True(t, payg.Disabled)
}

// An admin disable that lands between the owner's check and the owner's
// enable is never undone by that enable.
func TestOwnerEnableCannotUndoConcurrentAdminDisable(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	require.Equal(t, http.StatusOK, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/disable", "", f.tok).Code)

	f.s.ownerEnableHook = func(keyID string) {
		require.Equal(t, f.keyID, keyID)
		require.NoError(t, f.s.setTokenKeyAdminDisabled(ctx, keyID, true))
	}
	requireCode(t, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/enable", "", f.tok), http.StatusForbidden, "disabled_by_admin")
	key, err := f.s.identity.Get(ctx, f.keyID)
	require.NoError(t, err)
	require.True(t, key.Disabled, "the admin disable stands")
	require.Equal(t, http.StatusUnauthorized, f.chatWith(t, f.tokenKey))

	// The same through the management API.
	f.s.ownerEnableHook = nil
	require.NoError(t, f.s.setTokenKeyAdminDisabled(ctx, f.keyID, false))
	require.Equal(t, http.StatusOK, f.call(t, http.MethodPost, "/v1/token-keys/"+f.keyID+"/disable", "", f.mgmtKey).Code)
	f.s.ownerEnableHook = func(keyID string) {
		require.NoError(t, f.s.setTokenKeyAdminDisabled(ctx, keyID, true))
	}
	requireCode(t, f.call(t, http.MethodPost, "/v1/token-keys/"+f.keyID+"/enable", "", f.mgmtKey), http.StatusForbidden, "disabled_by_admin")
	require.Equal(t, http.StatusUnauthorized, f.chatWith(t, f.tokenKey))

	// Without a concurrent disable the owner enable works.
	f.s.ownerEnableHook = nil
	require.NoError(t, f.s.setTokenKeyAdminDisabled(ctx, f.keyID, false))
	require.Equal(t, http.StatusOK, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/disable", "", f.tok).Code)
	require.Equal(t, http.StatusOK, f.portal(t, http.MethodPost, "/portal/api/token/keys/"+f.keyID+"/enable", "", f.tok).Code)
	require.Equal(t, http.StatusOK, f.chatWith(t, f.tokenKey))
}

func TestAdminAdjustTokensPerKey(t *testing.T) {
	f := newPortalTokFix(t)
	ctx, now := t.Context(), time.Now()
	addMgmtPortalUser(t, f.s, "sub-b")
	_, b1 := createTokenKey(t, f.s, "sub-b", now.Add(24*time.Hour))
	bBal := grantFamilyBalance(t, f.s.db, "sub-b", b1, famClaude, 1000, now.Add(24*time.Hour))

	adjust := func(keyID, body string) *httptest.ResponseRecorder {
		return f.admin(t, http.MethodPost, "/token-packages/keys/"+keyID+"/tokens", body)
	}
	rec := adjust(f.keyID, `{"tokens_left":5000,"reason":"support ticket 42","idempotency_key":"a1","family_id":"`+famClaude+`"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var out struct {
		Adjustment struct {
			KeyID           string `json:"key_id"`
			FamilyID        string `json:"family_id"`
			TokensLeftAfter int64  `json:"tokens_left_after"`
		} `json:"adjustment"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.Equal(t, f.keyID, out.Adjustment.KeyID)
	require.Equal(t, famClaude, out.Adjustment.FamilyID)
	require.EqualValues(t, 5000, out.Adjustment.TokensLeftAfter)
	require.EqualValues(t, 5000, tokenBudgetByID(t, f.s, f.claudeBal.BudgetID).LimitTokens)
	require.EqualValues(t, 1_000_000, tokenBudgetByID(t, f.s, f.dsBal.BudgetID).LimitTokens, "the other family is untouched")
	require.EqualValues(t, 1000, tokenBudgetByID(t, f.s, bBal.BudgetID).LimitTokens, "another user's key is untouched")

	rec = adjust(f.keyID, `{"tokens_left":5000,"reason":"support ticket 42","idempotency_key":"a1","family_id":"`+famClaude+`"}`)
	require.Equal(t, http.StatusOK, rec.Code, "a replay answers the first adjustment: "+rec.Body.String())

	rec = adjust(f.keyID, `{"delta_tokens":10,"reason":"x"}`)
	require.Equal(t, http.StatusBadRequest, rec.Code, "family_id is required when the key holds two families")
	require.Contains(t, rec.Body.String(), "family_id")

	rec = adjust(b1, `{"delta_tokens":500,"reason":"bonus"}`)
	require.Equal(t, http.StatusCreated, rec.Code, "a key with one family needs no family_id: "+rec.Body.String())
	require.EqualValues(t, 1500, tokenBudgetByID(t, f.s, bBal.BudgetID).LimitTokens)

	for _, id := range []string{f.paygID, f.mgmtID, "nope", strings.Repeat("x", 65)} {
		rec := adjust(id, `{"delta_tokens":1,"reason":"x","family_id":"`+famClaude+`"}`)
		require.Equal(t, http.StatusNotFound, rec.Code, id+": "+rec.Body.String())
	}

	rec = f.admin(t, http.MethodGet, "/token-packages/keys/"+f.keyID+"/token-adjustments", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "support ticket 42")

	var audited []store.AuditEntry
	for _, e := range f.auditRows(t) {
		if e.Action == "token-packages.keys.tokens" {
			audited = append(audited, e)
		}
	}
	require.NotEmpty(t, audited)
	for _, e := range audited {
		require.NotContains(t, e.Detail, "support ticket", "the audit keeps field names only")
	}
	_ = ctx
}

func auditDetails(t *testing.T, e store.AuditEntry) map[string]string {
	t.Helper()
	var d map[string]string
	require.NoError(t, json.Unmarshal([]byte(e.Detail), &d), e.Detail)
	return d
}

func auditByAction(t *testing.T, f *portalTokFix, action string) []store.AuditEntry {
	t.Helper()
	var out []store.AuditEntry
	for _, e := range f.auditRows(t) {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

func TestAdminDiscountValidatesAndAudits(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	put := func(sub, body string) *httptest.ResponseRecorder {
		return f.admin(t, http.MethodPut, "/token-packages/users/"+sub+"/discount", body)
	}
	for _, body := range []string{
		`{"discount_pct":91,"reason":"x"}`, `{"discount_pct":-1,"reason":"x"}`, `{"reason":"x"}`,
		`{"discount_pct":"10","reason":"x"}`, `{"discount_pct":10}`, `{"discount_pct":10,"reason":"  "}`,
		`{"discount_pct":10,"reason":"\u0007\u0001"}`,
		`{"discount_pct":10,"reason":"` + strings.Repeat("r", 501) + `"}`, `{"discount_pct":10.5,"reason":"x"}`,
		`{"discount_pct":10,"reason":"x","extra":1}`,
	} {
		rec := put(famSub, body)
		require.Equal(t, http.StatusBadRequest, rec.Code, body+": "+rec.Body.String())
	}
	require.Equal(t, http.StatusNotFound, put("nobody", `{"discount_pct":10,"reason":"x"}`).Code)
	require.Empty(t, auditByAction(t, f, tokenUserDiscountAction), "refusals change nothing")
	u, err := f.s.db.PortalUsers().GetBySub(ctx, famSub)
	require.NoError(t, err)
	require.Equal(t, 0, u.TokenDiscountPct)

	rec := put(famSub, `{"discount_pct":20,"reason":"loyal\u0007 customer\n"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	u, err = f.s.db.PortalUsers().GetBySub(ctx, famSub)
	require.NoError(t, err)
	require.Equal(t, 20, u.TokenDiscountPct)
	bal := f.call(t, http.MethodGet, "/v1/balance", "", f.mgmtKey)
	require.Contains(t, bal.Body.String(), `"discount_pct":20`)

	rec = put(famSub, `{"discount_pct":90,"reason":"`+strings.Repeat("r", 500)+`"}`)
	require.Equal(t, http.StatusOK, rec.Code, "90 and a 500 character reason are allowed: "+rec.Body.String())

	rows := auditByAction(t, f, tokenUserDiscountAction)
	require.Len(t, rows, 2)
	byAfter := map[string]map[string]string{}
	for _, e := range rows {
		require.Equal(t, famSub, e.Target)
		require.Equal(t, "dashboard", e.ActorType)
		require.True(t, strings.HasPrefix(e.Actor, "session:"), e.Actor)
		d := auditDetails(t, e)
		byAfter[d["discount_after"]] = d
	}
	require.Equal(t, "0", byAfter["20"]["discount_before"])
	require.Equal(t, "loyal customer", byAfter["20"]["reason"], "control characters are stripped")
	require.Equal(t, "20", byAfter["90"]["discount_before"])
	require.Len(t, byAfter["90"]["reason"], 500)
}

// A user who has never bought has no keys, yet the admin finds them by
// search and sets both values ahead of the first order.
func TestAdminSetsDiscountAndKeyLimitBeforeFirstPurchase(t *testing.T) {
	f := newPortalTokFix(t)
	addMgmtPortalUser(t, f.s, "sub-new")

	rec := f.admin(t, http.MethodPut, "/token-packages/users/sub-new/discount", `{"discount_pct":25,"reason":"new client deal"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = f.admin(t, http.MethodPut, "/token-packages/users/sub-new/key-limit", `{"token_key_limit":7,"reason":"new client deal"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = f.admin(t, http.MethodGet, "/token-packages/users?q="+url.QueryEscape("sub-new@"), "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	page := decodeInto[adminTokenUsersPage](t, rec)
	require.Equal(t, 1, page.Total)
	require.Equal(t, adminTokenUser{GoogleSub: "sub-new", Email: "sub-new@example.com", TokenKeyLimit: 7, DiscountPct: 25}, page.Users[0])

	rec = f.admin(t, http.MethodGet, "/token-packages/users", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	for _, u := range decodeInto[adminTokenUsersPage](t, rec).Users {
		require.NotEqual(t, "sub-new", u.GoogleSub, "the unfiltered list keeps holders only")
	}
}

func TestAdminKeyLimitValidatesAndAudits(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()
	put := func(body string) *httptest.ResponseRecorder {
		return f.admin(t, http.MethodPut, "/token-packages/users/"+famSub+"/key-limit", body)
	}
	for _, body := range []string{
		`{"token_key_limit":10001,"reason":"x"}`, `{"token_key_limit":-1,"reason":"x"}`, `{"reason":"x"}`,
		`{"token_key_limit":5}`, `{"token_key_limit":5,"reason":""}`,
		`{"token_key_limit":5,"reason":"` + strings.Repeat("r", 501) + `"}`,
	} {
		rec := put(body)
		require.Equal(t, http.StatusBadRequest, rec.Code, body+": "+rec.Body.String())
	}
	require.Equal(t, http.StatusNotFound, f.admin(t, http.MethodPut, "/token-packages/users/nobody/key-limit", `{"token_key_limit":5,"reason":"x"}`).Code)

	// Lowering to the current count blocks new keys only.
	rec := put(`{"token_key_limit":1,"reason":"abuse review"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, http.StatusOK, f.chatWith(t, f.tokenKey), "the existing key keeps working")
	rec = f.portal(t, http.MethodPost, "/portal/api/token/orders", orderBody(map[string]string{
		"package_id": "tp-20m", "pay_method": "balance", "key_name": "more", "idempotency_key": "lim-1",
	}), f.tok)
	requireCode(t, rec, http.StatusConflict, "token_key_limit")
	f.buyBalance(t, f.tok, "tp-20m", f.keyID, "", "lim-topup")

	rec = put(`{"token_key_limit":0,"reason":"back to default"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	u, err := f.s.db.PortalUsers().GetBySub(ctx, famSub)
	require.NoError(t, err)
	require.Equal(t, 0, u.TokenKeyLimit)
	require.Equal(t, store.DefaultTokenKeyLimit, u.EffectiveTokenKeyLimit())
	f.buyBalance(t, f.tok, "tp-20m", "", "more", "lim-2")

	rec = put(`{"token_key_limit":10000,"reason":"max"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rows := auditByAction(t, f, tokenUserKeyLimitAction)
	require.Len(t, rows, 3)
	got := map[string]map[string]string{}
	for _, e := range rows {
		require.Equal(t, famSub, e.Target)
		d := auditDetails(t, e)
		got[d["limit_after"]] = d
	}
	require.Equal(t, "0", got["1"]["limit_before"])
	require.Equal(t, "abuse review", got["1"]["reason"])
	require.Equal(t, "1", got["0"]["limit_before"])
	require.Equal(t, "0", got["10000"]["limit_before"])
}

func TestAdminTokenOverviewCountsUsersByKeys(t *testing.T) {
	f := newPortalTokFix(t)
	ctx, now := t.Context(), time.Now()
	addMgmtPortalUser(t, f.s, "sub-b")
	_, b1 := createTokenKey(t, f.s, "sub-b", now.Add(24*time.Hour))
	_, b2 := createTokenKey(t, f.s, "sub-b", now.Add(24*time.Hour))
	grantFamilyBalance(t, f.s.db, "sub-b", b1, famClaude, 1000, now.Add(24*time.Hour))
	require.NoError(t, f.s.identity.SetDisabled(ctx, b1, true))
	require.NoError(t, f.s.identity.SetDisabled(ctx, b2, true))
	addMgmtPortalUser(t, f.s, "sub-d")
	createManagementKey(t, f.s, "sub-d")

	rec := f.admin(t, http.MethodGet, "/token-packages/overview", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var o struct {
		Total     int   `json:"subscribers_total"`
		Active    int   `json:"subscribers_active"`
		Disabled  int   `json:"subscribers_disabled"`
		Keys      int   `json:"token_keys_total"`
		Unused    int64 `json:"unused_tokens"`
		UsedTotal int64 `json:"used_tokens_total"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &o))
	require.Equal(t, 2, o.Total, "users holding a token key")
	require.Equal(t, 1, o.Active)
	require.Equal(t, 1, o.Disabled, "sub-b has every key disabled")
	require.Equal(t, 3, o.Keys)
	require.EqualValues(t, 2_000_000+1000, o.Unused, "running balances of every key")
}

// The removed per-subscription routes are gone.
func TestAdminOldSubscriptionRoutesRemoved(t *testing.T) {
	f := newPortalTokFix(t)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/token-packages/subscriptions"},
		{http.MethodPost, "/token-packages/subscriptions/" + famSub + "/key/toggle"},
		{http.MethodPost, "/token-packages/subscriptions/" + famSub + "/tokens"},
		{http.MethodGet, "/token-packages/subscriptions/" + famSub + "/orders"},
		{http.MethodGet, "/token-packages/subscriptions/" + famSub + "/token-adjustments"},
	} {
		rec := f.admin(t, c.method, c.path, "")
		require.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, rec.Code, c.path)
	}
}
