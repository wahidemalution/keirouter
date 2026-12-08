package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/audit"
	"github.com/mydisha/keirouter/backend/internal/currency"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// mgmtFix is famFix with token sales open from the balance at 16000 IDR per
// USD, famSub's PAYG key holding 20 USD and a management key for famSub.
// The seeded packages credit the Claude family.
type mgmtFix struct {
	*famFix
	s               *Server
	paygID          string
	mgmtKey, mgmtID string
}

func newMgmtFix(t *testing.T) *mgmtFix {
	t.Helper()
	f := newFamFix(t)
	s := f.h.gateway
	ctx := t.Context()
	s.budgets, s.usage, s.budgetEngine, s.vault = f.h.db.Budgets(), f.h.db.Usage(), f.h.budget, f.h.vault
	s.currencySvc = currency.New(f.h.db.Settings())
	_, err := s.currencySvc.Update(ctx, func(c *currency.Settings) { c.OverrideEnabled, c.OverrideRate = true, 16000 })
	require.NoError(t, err)
	require.NoError(t, tokenpkg.Save(ctx, f.h.db.Settings(), tokenpkg.Settings{
		Enabled: true, PlanID: tokenpkg.DefaultPlanID, DefaultFamilyID: famClaude,
	}))
	for _, id := range []string{"tp-20m", "tp-100m", "tp-days-15"} {
		p, err := f.h.db.TokenPackages().Get(ctx, id)
		require.NoError(t, err)
		p.Enabled, p.FamilyID = true, famClaude
		require.NoError(t, f.h.db.TokenPackages().Update(ctx, p))
	}
	u, err := f.h.db.PortalUsers().GetBySub(ctx, famSub)
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, f.h.db.Budgets().Create(ctx, store.Budget{
		ID: "b-payg-fam", TenantID: store.DefaultTenantID, ScopeKind: store.ScopeAPIKey, ScopeID: u.KeyID,
		LimitMicros: 20_000_000, Period: "total", AlertPct: 80, HardCutoff: true, CreatedAt: now, UpdatedAt: now,
	}))
	m := &mgmtFix{famFix: f, s: s, paygID: u.KeyID}
	m.mgmtKey, m.mgmtID = createManagementKey(t, s, famSub)
	return m
}

// createManagementKey issues a management key for the portal user sub.
func createManagementKey(t *testing.T, s *Server, sub string) (string, string) {
	t.Helper()
	ctx := t.Context()
	issued, err := s.identity.Generate(store.DefaultTenantID, "", "mgmt:"+sub)
	require.NoError(t, err)
	issued.Record.Scopes = store.ScopeTokenManagement
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, s.identity.Keys().CreateOnTx(ctx, tx, issued.Record))
	require.NoError(t, s.db.ManagementKeys().CreateOnTx(ctx, tx, store.ManagementKey{
		KeyID: issued.Record.ID, GoogleSub: sub, Name: "server", CreatedAt: time.Now(),
	}))
	require.NoError(t, tx.Commit())
	return issued.Plaintext, issued.Record.ID
}

// addMgmtPortalUser adds a portal user with a PAYG key and returns the key id.
func addMgmtPortalUser(t *testing.T, s *Server, sub string) string {
	t.Helper()
	ctx := t.Context()
	payg, err := s.identity.Create(ctx, store.DefaultTenantID, "", "portal:"+sub)
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, s.db.PortalUsers().Upsert(ctx, store.PortalUser{
		GoogleSub: sub, Email: sub + "@example.com", KeyID: payg.Record.ID, CreatedAt: now, UpdatedAt: now,
	}))
	return payg.Record.ID
}

// call sends one request through the full router. headers are name, value
// pairs.
func (m *mgmtFix) call(t *testing.T, method, path, body, key string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	m.s.Handler().ServeHTTP(rec, req)
	return rec
}

func apiErrCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	return out.Error.Code
}

func requireCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	require.Equal(t, status, rec.Code, rec.Body.String())
	require.Equal(t, code, apiErrCode(t, rec), rec.Body.String())
}

type mgmtOrderResp struct {
	Order struct {
		ID          string  `json:"id"`
		PackageID   string  `json:"package_id"`
		PackageName string  `json:"package_name"`
		Source      string  `json:"source"`
		PayMethod   string  `json:"pay_method"`
		NormalIDR   int64   `json:"normal_idr"`
		DiscountPct int     `json:"discount_pct"`
		AmountIDR   int64   `json:"amount_idr"`
		BalanceUSD  float64 `json:"balance_usd"`
		Status      string  `json:"status"`
		TokenKeyID  string  `json:"token_key_id"`
		CreatedAt   string  `json:"created_at"`
		PaidAt      *string `json:"paid_at"`
	} `json:"order"`
	KeyID string  `json:"key_id"`
	Key   *string `json:"key"`
}

type mgmtKeyView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Display   string `json:"display"`
	Disabled  bool   `json:"disabled"`
	CreatedAt string `json:"created_at"`
	ExpiresAt string `json:"expires_at"`
	Active    bool   `json:"active"`
	Families  []struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		TokensLeft  int64    `json:"tokens_left"`
		TokensTotal int64    `json:"tokens_total"`
		ExpiresAt   string   `json:"expires_at"`
		Active      bool     `json:"active"`
		Models      []string `json:"models"`
	} `json:"families"`
	RPMLimit         *int64 `json:"rpm_limit"`
	ConcurrencyLimit *int64 `json:"concurrency_limit"`
}

func decodeInto[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v), rec.Body.String())
	return v
}

func buyBody(pkg, keyID, name string) string {
	b, _ := json.Marshal(map[string]string{"package_id": pkg, "key_id": keyID, "name": name, "terms_version": tokenpkg.TermsVersion})
	return string(b)
}

// buyKey buys pkg for a new key named name through the API.
func (m *mgmtFix) buyKey(t *testing.T, pkg, name string) mgmtOrderResp {
	t.Helper()
	rec := m.call(t, http.MethodPost, "/v1/token-orders", buyBody(pkg, "", name), m.mgmtKey, "Idempotency-Key", "buy-"+name)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	return decodeInto[mgmtOrderResp](t, rec)
}

func (m *mgmtFix) chatWith(t *testing.T, key string) int {
	t.Helper()
	resp := m.h.post(t, "/v1/chat/completions", famChatBody("claude-opus", false), key)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func TestManagementKeyRefusedOnModelRoutes(t *testing.T) {
	m := newMgmtFix(t)
	routes := []struct{ method, path, body string }{
		{http.MethodPost, "/v1/chat/completions", famChatBody("claude-opus", false)},
		{http.MethodPost, "/v1/messages", `{"model":"claude-opus","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`},
		{http.MethodPost, "/v1/messages/count_tokens", `{"model":"claude-opus","messages":[{"role":"user","content":"hi"}]}`},
		{http.MethodPost, "/v1/responses", `{"model":"claude-opus","input":"hi"}`},
		{http.MethodPost, "/v1beta/models/claude-opus:generateContent", `{"contents":[{"parts":[{"text":"hi"}]}]}`},
		{http.MethodPost, "/v1/embeddings", `{"model":"e","input":"hi"}`},
		{http.MethodPost, "/v1/images/generations", `{"model":"i","prompt":"a cat"}`},
		{http.MethodGet, "/v1/models", ""},
		{http.MethodGet, "/v1/models/info", ""},
		{http.MethodGet, "/v1/models/chat", ""},
		{http.MethodGet, "/v1/keys/me/usage", ""},
		{http.MethodGet, "/v1/pricing", ""},
	}
	for _, rt := range routes {
		rec := m.call(t, rt.method, rt.path, rt.body, m.mgmtKey)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s: %s", rt.method, rt.path, rec.Body.String())
		require.Equal(t, "management_key_not_allowed", apiErrCode(t, rec), "%s %s", rt.method, rt.path)
	}
	require.Zero(t, m.up.total(), "no upstream call was made")

	// The PAYG and token keys still work on the model routes.
	require.Equal(t, http.StatusOK, m.chatWith(t, m.tokenKey))
	require.Equal(t, http.StatusOK, m.call(t, http.MethodGet, "/v1/models", "", m.h.apiKey).Code)
}

func TestPaygAndTokenKeysRefusedOnManagementRoutes(t *testing.T) {
	m := newMgmtFix(t)
	routes := []struct{ method, path, body string }{
		{http.MethodGet, "/v1/balance", ""},
		{http.MethodGet, "/v1/token-keys", ""},
		{http.MethodGet, "/v1/token-keys/" + m.keyID, ""},
		{http.MethodPatch, "/v1/token-keys/" + m.keyID, `{"name":"x"}`},
		{http.MethodPost, "/v1/token-keys/" + m.keyID + "/disable", ""},
		{http.MethodPost, "/v1/token-keys/" + m.keyID + "/rotate", ""},
		{http.MethodDelete, "/v1/token-keys/" + m.keyID, ""},
		{http.MethodGet, "/v1/token-orders", ""},
		{http.MethodGet, "/v1/token-orders/quote?package_id=tp-20m", ""},
		{http.MethodPost, "/v1/token-orders", buyBody("tp-20m", "", "x")},
	}
	for name, key := range map[string]string{"payg": m.h.apiKey, "token": m.tokenKey} {
		for _, rt := range routes {
			rec := m.call(t, rt.method, rt.path, rt.body, key, "Idempotency-Key", "k1")
			require.Equal(t, http.StatusForbidden, rec.Code, "%s %s %s: %s", name, rt.method, rt.path, rec.Body.String())
			require.Equal(t, "management_key_required", apiErrCode(t, rec), "%s %s %s", name, rt.method, rt.path)
		}
	}
	require.Empty(t, tokenOrdersOf(t, m.s, famSub))
	require.Len(t, tokenKeysOf(t, m.s, famSub), 1)

	// No key and a bad key keep the usual 401, with a code on these routes.
	requireCode(t, m.call(t, http.MethodGet, "/v1/balance", "", ""), http.StatusUnauthorized, "unauthorized")
	requireCode(t, m.call(t, http.MethodGet, "/v1/balance", "", "sk-not-a-key"), http.StatusUnauthorized, "unauthorized")
	// The model routes' 401 shape is unchanged.
	modelRec := m.call(t, http.MethodGet, "/v1/models", "", "sk-not-a-key")
	require.Equal(t, http.StatusUnauthorized, modelRec.Code)
	require.Equal(t, "", apiErrCode(t, modelRec))

	// A key with the scope but no management_keys row is refused.
	ctx := t.Context()
	issued, err := m.s.identity.Generate(store.DefaultTenantID, "", "stray")
	require.NoError(t, err)
	issued.Record.Scopes = store.ScopeTokenManagement
	require.NoError(t, m.s.identity.Keys().Create(ctx, issued.Record))
	requireCode(t, m.call(t, http.MethodGet, "/v1/balance", "", issued.Plaintext), http.StatusForbidden, "management_key_required")

	// A disabled management key is refused like any disabled key.
	require.NoError(t, m.s.identity.SetDisabled(ctx, m.mgmtID, true))
	require.Equal(t, http.StatusUnauthorized, m.call(t, http.MethodGet, "/v1/balance", "", m.mgmtKey).Code)
	require.NoError(t, m.s.identity.SetDisabled(ctx, m.mgmtID, false))
	require.Equal(t, http.StatusOK, m.call(t, http.MethodGet, "/v1/balance", "", m.mgmtKey).Code)

	// A management key whose owner is gone is refused.
	addMgmtPortalUser(t, m.s, "sub-ghost-owner")
	ghostKey, _ := createManagementKey(t, m.s, "sub-ghost-owner")
	require.Equal(t, http.StatusOK, m.call(t, http.MethodGet, "/v1/balance", "", ghostKey).Code)
	_, err = m.s.db.SQL().ExecContext(ctx, `DELETE FROM portal_users WHERE google_sub = ?`, "sub-ghost-owner")
	require.NoError(t, err)
	requireCode(t, m.call(t, http.MethodGet, "/v1/balance", "", ghostKey), http.StatusForbidden, "management_key_required")
}

func TestManagementAuthFailuresAreThrottled(t *testing.T) {
	m := newMgmtFix(t)
	m.s.authFailures.SetLimit(3)
	for i := range 3 {
		rec := m.call(t, http.MethodGet, "/v1/token-keys", "", fmt.Sprintf("sk-bad-%d", i))
		require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	}
	rec := m.call(t, http.MethodGet, "/v1/token-keys", "", "sk-bad-again")
	require.Equal(t, http.StatusTooManyRequests, rec.Code, rec.Body.String())
	// A valid management key from the same IP still gets through.
	require.Equal(t, http.StatusOK, m.call(t, http.MethodGet, "/v1/token-keys", "", m.mgmtKey).Code)
}

func TestManagementAPIOwnership(t *testing.T) {
	m := newMgmtFix(t)
	ctx := t.Context()
	addMgmtPortalUser(t, m.s, "sub-b")
	bKey, _ := createManagementKey(t, m.s, "sub-b")
	before, err := m.s.db.TokenKeys().Get(ctx, m.keyID)
	require.NoError(t, err)

	path := "/v1/token-keys/" + m.keyID
	for _, rt := range []struct{ method, path, body string }{
		{http.MethodGet, path, ""},
		{http.MethodPatch, path, `{"name":"stolen"}`},
		{http.MethodPost, path + "/enable", ""},
		{http.MethodPost, path + "/disable", ""},
		{http.MethodPost, path + "/rotate", ""},
		{http.MethodDelete, path, ""},
	} {
		requireCode(t, m.call(t, rt.method, rt.path, rt.body, bKey), http.StatusNotFound, "key_not_found")
	}
	// Buying onto A's key is refused the same way.
	rec := m.call(t, http.MethodPost, "/v1/token-orders", buyBody("tp-20m", m.keyID, ""), bKey, "Idempotency-Key", "b-1")
	requireCode(t, rec, http.StatusNotFound, "key_not_found")

	after, err := m.s.db.TokenKeys().Get(ctx, m.keyID)
	require.NoError(t, err)
	require.Equal(t, before.Name, after.Name)
	k, err := m.s.identity.Get(ctx, m.keyID)
	require.NoError(t, err)
	require.False(t, k.Disabled)
	require.Equal(t, http.StatusOK, m.chatWith(t, m.tokenKey), "A's key still works with its old plaintext")

	// B's list does not show A's key.
	list := decodeInto[struct {
		Keys []mgmtKeyView `json:"keys"`
	}](t, m.call(t, http.MethodGet, "/v1/token-keys", "", bKey))
	require.Empty(t, list.Keys)

	// A's own PAYG and management key ids are not token keys.
	for _, id := range []string{m.paygID, m.mgmtID} {
		requireCode(t, m.call(t, http.MethodGet, "/v1/token-keys/"+id, "", m.mgmtKey), http.StatusNotFound, "key_not_found")
		requireCode(t, m.call(t, http.MethodPost, "/v1/token-keys/"+id+"/rotate", "", m.mgmtKey), http.StatusNotFound, "key_not_found")
		requireCode(t, m.call(t, http.MethodDelete, "/v1/token-keys/"+id, "", m.mgmtKey), http.StatusNotFound, "key_not_found")
	}
	_, err = m.s.identity.Get(ctx, m.paygID)
	require.NoError(t, err)
}

func TestManagementAPIBuyNewKeyReturnsPlaintextOnce(t *testing.T) {
	m := newMgmtFix(t)

	quote := decodeInto[map[string]any](t, m.call(t, http.MethodGet, "/v1/token-orders/quote?package_id=tp-20m", "", m.mgmtKey))
	require.EqualValues(t, 59000, quote["pay_idr"])
	require.EqualValues(t, tp20mMicros, quote["pay_micros"])
	require.EqualValues(t, 20_000_000, quote["balance_micros"])
	require.EqualValues(t, 20_000_000-tp20mMicros, quote["balance_after_micros"])
	for _, f := range []string{"package_id", "normal_idr", "discount_pct", "rate_micros", "gateway_allowed"} {
		require.Contains(t, quote, f)
	}
	requireCode(t, m.call(t, http.MethodGet, "/v1/token-orders/quote?package_id=nope", "", m.mgmtKey), http.StatusNotFound, "package_not_found")

	rec := m.call(t, http.MethodPost, "/v1/token-orders", buyBody("tp-20m", "", "agent-1"), m.mgmtKey, "Idempotency-Key", "order-1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	out := decodeInto[mgmtOrderResp](t, rec)
	require.NotNil(t, out.Key)
	plaintext := *out.Key
	require.NotEmpty(t, plaintext)
	require.NotEmpty(t, out.KeyID)
	require.Equal(t, out.KeyID, out.Order.TokenKeyID)
	require.Equal(t, "api", out.Order.Source)
	require.Equal(t, "balance", out.Order.PayMethod)
	require.Equal(t, "completed", out.Order.Status)
	require.Equal(t, "tp-20m", out.Order.PackageID)
	require.NotEmpty(t, out.Order.PackageName)
	require.EqualValues(t, 59000, out.Order.NormalIDR)
	require.EqualValues(t, 59000, out.Order.AmountIDR)
	require.InDelta(t, 3.6875, out.Order.BalanceUSD, 1e-9)
	require.NotNil(t, out.Order.PaidAt)

	// The new key calls a model.
	require.Equal(t, http.StatusOK, m.chatWith(t, plaintext))

	// No read shows the plaintext again.
	detail := m.call(t, http.MethodGet, "/v1/token-keys/"+out.KeyID, "", m.mgmtKey)
	require.Equal(t, http.StatusOK, detail.Code, detail.Body.String())
	view := decodeInto[mgmtKeyView](t, detail)
	require.Equal(t, "agent-1", view.Name)
	require.True(t, view.Active)
	require.Len(t, view.Families, 1)
	require.Equal(t, famClaude, view.Families[0].ID)
	require.Equal(t, int64(20_000_000), view.Families[0].TokensTotal)
	require.Contains(t, view.Families[0].Models, "claude-opus")
	require.NotEmpty(t, view.ExpiresAt)
	for _, path := range []string{"/v1/token-keys/" + out.KeyID, "/v1/token-keys", "/v1/token-orders"} {
		body := m.call(t, http.MethodGet, path, "", m.mgmtKey).Body.String()
		require.NotContains(t, body, plaintext, path)
	}

	// A replay returns the same order without the key.
	rec = m.call(t, http.MethodPost, "/v1/token-orders", buyBody("tp-20m", "", "agent-1"), m.mgmtKey, "Idempotency-Key", "order-1")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	replay := decodeInto[mgmtOrderResp](t, rec)
	require.Nil(t, replay.Key)
	require.NotContains(t, rec.Body.String(), plaintext)
	require.Equal(t, out.Order.ID, replay.Order.ID)
	require.Len(t, tokenOrdersOf(t, m.s, famSub), 1)

	// The order list and the balance.
	orders := decodeInto[struct {
		Orders     []map[string]any `json:"orders"`
		NextCursor string           `json:"next_cursor"`
	}](t, m.call(t, http.MethodGet, "/v1/token-orders", "", m.mgmtKey))
	require.Len(t, orders.Orders, 1)
	require.Empty(t, orders.NextCursor)
	require.Equal(t, out.Order.ID, orders.Orders[0]["id"])
	bal := decodeInto[map[string]any](t, m.call(t, http.MethodGet, "/v1/balance", "", m.mgmtKey))
	require.EqualValues(t, 20_000_000-tp20mMicros, bal["balance_micros"])
	require.InDelta(t, float64(20_000_000-tp20mMicros)/1e6, bal["balance_usd"], 1e-9)

	// Top up the same key.
	rec = m.call(t, http.MethodPost, "/v1/token-orders", buyBody("tp-20m", out.KeyID, ""), m.mgmtKey, "Idempotency-Key", "order-2")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	top := decodeInto[mgmtOrderResp](t, rec)
	require.Nil(t, top.Key)
	require.Equal(t, out.KeyID, top.KeyID)
	view = decodeInto[mgmtKeyView](t, m.call(t, http.MethodGet, "/v1/token-keys/"+out.KeyID, "", m.mgmtKey))
	require.Equal(t, int64(40_000_000), view.Families[0].TokensTotal)

	// An overlong name is refused before anything is bought.
	rec = m.call(t, http.MethodPost, "/v1/token-orders", buyBody("tp-20m", "", strings.Repeat("n", 81)), m.mgmtKey, "Idempotency-Key", "order-3")
	requireCode(t, rec, http.StatusBadRequest, "invalid_name")
	rec = m.call(t, http.MethodPost, "/v1/token-orders", `{"package_id":"tp-20m"`, m.mgmtKey, "Idempotency-Key", "order-4")
	requireCode(t, rec, http.StatusBadRequest, "invalid_json")
}

func TestManagementAPIRequiresIdempotencyKey(t *testing.T) {
	m := newMgmtFix(t)
	rec := m.call(t, http.MethodPost, "/v1/token-orders", buyBody("tp-20m", "", "x"), m.mgmtKey)
	requireCode(t, rec, http.StatusBadRequest, "idempotency_key_required")
	rec = m.call(t, http.MethodPost, "/v1/token-orders", buyBody("tp-20m", "", "x"), m.mgmtKey, "Idempotency-Key", "   ")
	requireCode(t, rec, http.StatusBadRequest, "idempotency_key_required")
	require.Empty(t, tokenOrdersOf(t, m.s, famSub))
	require.Equal(t, int64(20_000_000), paygLimit(t, m.s, m.paygID))
}

func TestManagementAPIRotateStopsOldKey(t *testing.T) {
	m := newMgmtFix(t)
	require.Equal(t, http.StatusOK, m.chatWith(t, m.tokenKey))

	rec := m.call(t, http.MethodPost, "/v1/token-keys/"+m.keyID+"/rotate", "", m.mgmtKey)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	out := decodeInto[map[string]string](t, rec)
	require.Len(t, out, 1)
	fresh := out["key"]
	require.NotEmpty(t, fresh)
	require.NotEqual(t, m.tokenKey, fresh)

	require.Equal(t, http.StatusUnauthorized, m.chatWith(t, m.tokenKey))
	require.Equal(t, http.StatusOK, m.chatWith(t, fresh))

	// The sealed copy was resealed, so a reveal opens the new key.
	tk, err := m.s.db.TokenKeys().Get(t.Context(), m.keyID)
	require.NoError(t, err)
	if tk.SealedKey.WrappedDEK != "" {
		opened, err := m.s.vault.Sealer().OpenString(tk.SealedKey)
		require.NoError(t, err)
		require.Equal(t, fresh, opened)
	}
}

func TestManagementAPIDeleteForfeits(t *testing.T) {
	m := newMgmtFix(t)
	ctx := t.Context()
	require.Equal(t, http.StatusOK, m.chatWith(t, m.tokenKey))

	rec := m.call(t, http.MethodDelete, "/v1/token-keys/"+m.keyID, "", m.mgmtKey)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	require.Equal(t, http.StatusUnauthorized, m.chatWith(t, m.tokenKey))
	requireCode(t, m.call(t, http.MethodGet, "/v1/token-keys/"+m.keyID, "", m.mgmtKey), http.StatusNotFound, "key_not_found")
	bals, err := m.s.db.TokenFamilyBalances().ListByKey(ctx, m.keyID)
	require.NoError(t, err)
	require.Empty(t, bals)
	for _, b := range []store.TokenFamilyBalance{m.claudeBal, m.dsBal} {
		_, err := m.s.db.Budgets().Get(ctx, b.BudgetID)
		require.ErrorIs(t, err, store.ErrNotFound)
	}
	_, err = m.s.identity.Get(ctx, m.keyID)
	require.ErrorIs(t, err, store.ErrNotFound)
	// The PAYG balance is untouched: nothing is refunded.
	require.Equal(t, int64(20_000_000), paygLimit(t, m.s, m.paygID))
	// A second delete is a 404.
	requireCode(t, m.call(t, http.MethodDelete, "/v1/token-keys/"+m.keyID, "", m.mgmtKey), http.StatusNotFound, "key_not_found")
}

func TestManagementAPIRenameEnableDisable(t *testing.T) {
	m := newMgmtFix(t)
	path := "/v1/token-keys/" + m.keyID

	rec := m.call(t, http.MethodPatch, path, `{"name":"  build bot  "}`, m.mgmtKey)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "build bot", decodeInto[mgmtKeyView](t, rec).Name)
	requireCode(t, m.call(t, http.MethodPatch, path, `{"name":`, m.mgmtKey), http.StatusBadRequest, "invalid_json")
	for _, bad := range []string{`{"name":""}`, `{"name":"   "}`, `{"name":"` + strings.Repeat("é", 81) + `"}`} {
		requireCode(t, m.call(t, http.MethodPatch, path, bad, m.mgmtKey), http.StatusBadRequest, "invalid_name")
	}
	require.Equal(t, http.StatusOK, m.call(t, http.MethodPatch, path, `{"name":"`+strings.Repeat("é", 80)+`"}`, m.mgmtKey).Code)

	rec = m.call(t, http.MethodPost, path+"/disable", "", m.mgmtKey)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.True(t, decodeInto[mgmtKeyView](t, rec).Disabled)
	require.Equal(t, http.StatusUnauthorized, m.chatWith(t, m.tokenKey))
	// A disabled key cannot be topped up.
	rec = m.call(t, http.MethodPost, "/v1/token-orders", buyBody("tp-20m", m.keyID, ""), m.mgmtKey, "Idempotency-Key", "dis-1")
	requireCode(t, rec, http.StatusConflict, "token_key_disabled")

	rec = m.call(t, http.MethodPost, path+"/enable", "", m.mgmtKey)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.False(t, decodeInto[mgmtKeyView](t, rec).Disabled)
	require.Equal(t, http.StatusOK, m.chatWith(t, m.tokenKey))
}

func TestManagementAPIListPagingAndSearch(t *testing.T) {
	m := newMgmtFix(t)
	for _, n := range []string{"alpha", "beta", "gamma"} {
		m.buyKey(t, "tp-20m", n)
	}
	type page struct {
		Keys       []mgmtKeyView `json:"keys"`
		NextCursor string        `json:"next_cursor"`
	}
	var names []string
	cursor := ""
	for range 10 {
		p := decodeInto[page](t, m.call(t, http.MethodGet, "/v1/token-keys?limit=2&cursor="+cursor, "", m.mgmtKey))
		require.LessOrEqual(t, len(p.Keys), 2)
		for _, k := range p.Keys {
			names = append(names, k.Name)
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	require.Len(t, names, 4, "every key once: %v", names)
	require.ElementsMatch(t, []string{"", "alpha", "beta", "gamma"}, names)

	p := decodeInto[page](t, m.call(t, http.MethodGet, "/v1/token-keys?q=AMM", "", m.mgmtKey))
	require.Len(t, p.Keys, 1)
	require.Equal(t, "gamma", p.Keys[0].Name)

	requireCode(t, m.call(t, http.MethodGet, "/v1/token-keys?cursor=%25%25bad", "", m.mgmtKey), http.StatusBadRequest, "invalid_cursor")
	require.Equal(t, http.StatusBadRequest, m.call(t, http.MethodGet, "/v1/token-keys?limit=abc", "", m.mgmtKey).Code)
	big := decodeInto[page](t, m.call(t, http.MethodGet, "/v1/token-keys?limit=1000", "", m.mgmtKey))
	require.Len(t, big.Keys, 4, "limit is capped, not refused")

	op := decodeInto[struct {
		Orders     []map[string]any `json:"orders"`
		NextCursor string           `json:"next_cursor"`
	}](t, m.call(t, http.MethodGet, "/v1/token-orders?limit=2", "", m.mgmtKey))
	require.Len(t, op.Orders, 2)
	require.NotEmpty(t, op.NextCursor)
	op2 := decodeInto[struct {
		Orders     []map[string]any `json:"orders"`
		NextCursor string           `json:"next_cursor"`
	}](t, m.call(t, http.MethodGet, "/v1/token-orders?limit=2&cursor="+op.NextCursor, "", m.mgmtKey))
	require.Len(t, op2.Orders, 1)
	require.Empty(t, op2.NextCursor)
}

func TestManagementAPIRateLimit(t *testing.T) {
	m := newMgmtFix(t)
	for i := range 60 {
		rec := m.call(t, http.MethodGet, "/v1/balance", "", m.mgmtKey)
		require.Equal(t, http.StatusOK, rec.Code, "request %d: %s", i+1, rec.Body.String())
	}
	rec := m.call(t, http.MethodGet, "/v1/balance", "", m.mgmtKey)
	require.Equal(t, http.StatusTooManyRequests, rec.Code, rec.Body.String())
	require.NotEmpty(t, rec.Header().Get("Retry-After"))

	// The limit is per key: another management key from the same IP is not
	// affected, and neither are the public routes.
	addMgmtPortalUser(t, m.s, "sub-c")
	cKey, _ := createManagementKey(t, m.s, "sub-c")
	require.Equal(t, http.StatusOK, m.call(t, http.MethodGet, "/v1/balance", "", cKey).Code)
	require.Equal(t, http.StatusOK, m.call(t, http.MethodGet, "/v1/token-packages", "", "").Code)
}

func TestManagementAPIAudits(t *testing.T) {
	m := newMgmtFix(t)
	rec := audit.New(m.h.db.Audit(), nil, audit.Config{DefaultTenantID: store.DefaultTenantID})
	t.Cleanup(func() { rec.Stop(time.Second) })
	m.s.audit = rec

	require.Equal(t, http.StatusOK, m.call(t, http.MethodPatch, "/v1/token-keys/"+m.keyID, `{"name":"renamed"}`, m.mgmtKey).Code)
	require.Equal(t, http.StatusOK, m.call(t, http.MethodPost, "/v1/token-keys/"+m.keyID+"/disable", "", m.mgmtKey).Code)
	require.Equal(t, http.StatusOK, m.call(t, http.MethodPost, "/v1/token-keys/"+m.keyID+"/enable", "", m.mgmtKey).Code)
	rot := m.call(t, http.MethodPost, "/v1/token-keys/"+m.keyID+"/rotate", "", m.mgmtKey)
	require.Equal(t, http.StatusOK, rot.Code)
	rotated := decodeInto[map[string]string](t, rot)["key"]
	order := m.buyKey(t, "tp-20m", "audited")
	require.NotNil(t, order.Key)
	require.Equal(t, http.StatusOK, m.call(t, http.MethodDelete, "/v1/token-keys/"+order.KeyID, "", m.mgmtKey).Code)
	// Reads are not audited.
	require.Equal(t, http.StatusOK, m.call(t, http.MethodGet, "/v1/token-keys", "", m.mgmtKey).Code)

	rows := auditRows(t, m.h.db, rec)
	byAction := map[string]store.AuditEntry{}
	for _, e := range rows {
		byAction[e.Action] = e
		require.Equal(t, audit.ActorAPIKey, e.ActorType, e.Action)
		require.Equal(t, m.mgmtID, e.Actor, e.Action)
		for _, secret := range []string{m.mgmtKey, m.tokenKey, rotated, *order.Key, "Bearer"} {
			require.NotContains(t, e.Detail, secret, e.Action)
		}
	}
	require.Len(t, rows, 6, "%v", byAction)
	for action, target := range map[string]string{
		"token_api.key.rename": m.keyID, "token_api.key.disable": m.keyID, "token_api.key.enable": m.keyID,
		"token_api.key.rotate": m.keyID, "token_api.order": order.Order.ID, "token_api.key.delete": order.KeyID,
	} {
		e, ok := byAction[action]
		require.True(t, ok, "missing %s in %v", action, byAction)
		require.Equal(t, target, e.Target, action)
		require.Equal(t, audit.OutcomeSuccess, e.Outcome, action)
	}
}

// A management key is not a PAYG key: the portal will not bind it.
func TestPortalClaimRefusesManagementKey(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	s.router = s.routes()
	addMgmtPortalUser(t, s, "sub-mgmt-owner")
	plain, _ := createManagementKey(t, s, "sub-mgmt-owner")
	rec := httptest.NewRecorder()
	req := portalReq(http.MethodPost, "/portal/auth/claim", `{"api_key":"`+plain+`"}`, tok)
	req.Header.Set("Content-Type", "application/json")
	s.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "management key cannot be claimed")
}

func TestManagementAPIRefusesOverlongIDs(t *testing.T) {
	m := newMgmtFix(t)
	rec := audit.New(m.h.db.Audit(), nil, audit.Config{DefaultTenantID: store.DefaultTenantID})
	t.Cleanup(func() { rec.Stop(time.Second) })
	m.s.audit = rec

	long := strings.Repeat("a", 65)
	path := "/v1/token-keys/" + long
	for _, rt := range []struct{ method, path, body string }{
		{http.MethodGet, path, ""},
		{http.MethodPatch, path, `{"name":"x"}`},
		{http.MethodPost, path + "/enable", ""},
		{http.MethodPost, path + "/disable", ""},
		{http.MethodPost, path + "/rotate", ""},
		{http.MethodDelete, path, ""},
	} {
		requireCode(t, m.call(t, rt.method, rt.path, rt.body, m.mgmtKey), http.StatusNotFound, "key_not_found")
	}
	requireCode(t, m.call(t, http.MethodPost, "/v1/token-orders", buyBody("tp-20m", long, ""), m.mgmtKey, "Idempotency-Key", "l-1"),
		http.StatusNotFound, "key_not_found")
	requireCode(t, m.call(t, http.MethodPost, "/v1/token-orders", buyBody(strings.Repeat("p", 5000), "", ""), m.mgmtKey, "Idempotency-Key", "l-2"),
		http.StatusNotFound, "package_not_found")
	requireCode(t, m.call(t, http.MethodGet, "/v1/token-orders/quote?package_id="+long, "", m.mgmtKey), http.StatusNotFound, "package_not_found")
	require.Empty(t, auditRows(t, m.h.db, rec), "nothing reached the audit log")
	require.Empty(t, tokenOrdersOf(t, m.s, famSub))

	// Defence in depth: whatever a caller passes, the audit row is bounded.
	req := httptest.NewRequest(http.MethodPost, "/v1/token-keys/"+strings.Repeat("r", 300), nil)
	req.Header.Set("User-Agent", strings.Repeat("u", 1000))
	m.s.mgmtAudit(req, mgmtCaller{KeyID: m.mgmtID, User: store.PortalUser{GoogleSub: famSub}}, "token_api.key.rename",
		strings.Repeat("x", 1000), http.StatusNotFound, map[string]string{"package_id": strings.Repeat("y", 1000)})
	rows := auditRows(t, m.h.db, rec)
	require.Len(t, rows, 1)
	require.LessOrEqual(t, len(rows[0].Target), 64)
	require.LessOrEqual(t, len(rows[0].HTTPRoute), 256)
	require.LessOrEqual(t, len(rows[0].UserAgent), 256)
	require.NotContains(t, rows[0].Detail, strings.Repeat("y", 65))
}

// insertTokenOrder stores a gateway token order for sub created at at.
func insertTokenOrder(t *testing.T, s *Server, sub, id string, at time.Time) {
	t.Helper()
	require.NoError(t, s.db.PaymentOrders().Create(t.Context(), store.PaymentOrder{
		ID: id, TenantID: store.DefaultTenantID, KeyID: "k-" + sub, GoogleSub: sub, AmountIDR: 15000,
		Status: store.PaymentPending, Provider: "sumopod", ProviderPaymentID: "pay-" + id,
		CreatedAt: at, UpdatedAt: at, Product: store.ProductToken, TokenPackageID: "tp-days-15",
	}))
}

func TestManagementAPIPagingIsScopedPerUser(t *testing.T) {
	m := newMgmtFix(t)
	now := time.Now().Truncate(time.Second)
	// A: 5 orders, two of them in the same second; B: 2 orders, 2 keys.
	for i, d := range []time.Duration{0, -time.Minute, -time.Minute, -2 * time.Minute, -3 * time.Minute} {
		insertTokenOrder(t, m.s, famSub, fmt.Sprintf("ord-a-%d", i), now.Add(d))
	}
	addMgmtPortalUser(t, m.s, "sub-b")
	bKey, _ := createManagementKey(t, m.s, "sub-b")
	insertTokenOrder(t, m.s, "sub-b", "ord-b-0", now.Add(-30*time.Second))
	insertTokenOrder(t, m.s, "sub-b", "ord-b-1", now.Add(-90*time.Minute))
	_, bk1 := createTokenKey(t, m.s, "sub-b", now.Add(time.Hour))
	_, bk2 := createTokenKey(t, m.s, "sub-b", now.Add(time.Hour))

	type orderPage struct {
		Orders []struct {
			ID string `json:"id"`
		} `json:"orders"`
		NextCursor string `json:"next_cursor"`
	}
	var seen []string
	cursor, aCursor := "", ""
	for range 10 {
		p := decodeInto[orderPage](t, m.call(t, http.MethodGet, "/v1/token-orders?limit=2&cursor="+cursor, "", m.mgmtKey))
		for _, o := range p.Orders {
			seen = append(seen, o.ID)
		}
		if aCursor == "" {
			aCursor = p.NextCursor
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	require.Equal(t, []string{"ord-a-0", "ord-a-2", "ord-a-1", "ord-a-3", "ord-a-4"}, seen, "newest first, ties by id, each once")

	// A's cursor in B's hands pages only B's rows.
	p := decodeInto[orderPage](t, m.call(t, http.MethodGet, "/v1/token-orders?cursor="+aCursor, "", bKey))
	for _, o := range p.Orders {
		require.True(t, strings.HasPrefix(o.ID, "ord-b-"), o.ID)
	}
	require.Len(t, p.Orders, 1, "B's orders older than A's cursor position")

	type keyPage struct {
		Keys []struct {
			ID string `json:"id"`
		} `json:"keys"`
		NextCursor string `json:"next_cursor"`
	}
	ak := decodeInto[keyPage](t, m.call(t, http.MethodGet, "/v1/token-keys?limit=1", "", m.mgmtKey))
	require.Len(t, ak.Keys, 1)
	require.Equal(t, m.keyID, ak.Keys[0].ID)
	require.Empty(t, ak.NextCursor)
	// A forged cursor at the far future pages B's keys only.
	forged := encodeListCursor(&store.PageCursor{CreatedAt: "2999-01-01T00:00:00Z", ID: "zzz"})
	bk := decodeInto[keyPage](t, m.call(t, http.MethodGet, "/v1/token-keys?cursor="+forged, "", bKey))
	var ids []string
	for _, k := range bk.Keys {
		ids = append(ids, k.ID)
	}
	require.ElementsMatch(t, []string{bk1, bk2}, ids)
	// LIKE wildcards in q are literal.
	empty := decodeInto[keyPage](t, m.call(t, http.MethodGet, "/v1/token-keys?q=%25", "", bKey))
	require.Empty(t, empty.Keys)
	// A cursor with a bad timestamp is refused.
	bad := encodeListCursor(&store.PageCursor{CreatedAt: "yesterday", ID: "x"})
	requireCode(t, m.call(t, http.MethodGet, "/v1/token-keys?cursor="+bad, "", m.mgmtKey), http.StatusBadRequest, "invalid_cursor")
}

func TestTokenKeyAdminDisableIsAuthoritative(t *testing.T) {
	m := newMgmtFix(t)
	ctx := t.Context()
	path := "/v1/token-keys/" + m.keyID
	require.NoError(t, m.s.setTokenKeyAdminDisabled(ctx, m.keyID, true))
	require.Equal(t, http.StatusUnauthorized, m.chatWith(t, m.tokenKey))

	view := decodeInto[mgmtKeyView](t, m.call(t, http.MethodGet, path, "", m.mgmtKey))
	require.True(t, view.Disabled)
	require.Contains(t, m.call(t, http.MethodGet, path, "", m.mgmtKey).Body.String(), `"admin_disabled":true`)

	requireCode(t, m.call(t, http.MethodPost, path+"/enable", "", m.mgmtKey), http.StatusForbidden, "disabled_by_admin")
	require.Equal(t, http.StatusUnauthorized, m.chatWith(t, m.tokenKey), "enable changed nothing")
	// Disabling again is allowed and changes nothing either.
	require.Equal(t, http.StatusOK, m.call(t, http.MethodPost, path+"/disable", "", m.mgmtKey).Code)

	// Rotate hands out a new key that stays disabled.
	rot := m.call(t, http.MethodPost, path+"/rotate", "", m.mgmtKey)
	require.Equal(t, http.StatusOK, rot.Code, rot.Body.String())
	fresh := decodeInto[map[string]string](t, rot)["key"]
	require.Equal(t, http.StatusUnauthorized, m.chatWith(t, fresh))
	k, err := m.s.identity.Get(ctx, m.keyID)
	require.NoError(t, err)
	require.True(t, k.Disabled)

	// The admin lifts it; the owner can then disable and enable as usual.
	require.NoError(t, m.s.setTokenKeyAdminDisabled(ctx, m.keyID, false))
	require.Equal(t, http.StatusOK, m.chatWith(t, fresh))
	require.Equal(t, http.StatusOK, m.call(t, http.MethodPost, path+"/disable", "", m.mgmtKey).Code)
	require.Equal(t, http.StatusOK, m.call(t, http.MethodPost, path+"/enable", "", m.mgmtKey).Code)
	require.Equal(t, http.StatusOK, m.chatWith(t, fresh))
	require.ErrorIs(t, m.s.setTokenKeyAdminDisabled(ctx, "no-such-key", true), store.ErrNotFound)
}

func TestManagementKeyAdminDisableIsAuthoritative(t *testing.T) {
	m := newMgmtFix(t)
	ctx := t.Context()
	require.NoError(t, m.s.setManagementKeyAdminDisabled(ctx, m.mgmtID, true))
	requireCode(t, m.call(t, http.MethodGet, "/v1/balance", "", m.mgmtKey), http.StatusUnauthorized, "unauthorized")
	// Even with the api key re-enabled by another path, the admin disable holds.
	require.NoError(t, m.s.identity.SetDisabled(ctx, m.mgmtID, false))
	requireCode(t, m.call(t, http.MethodGet, "/v1/balance", "", m.mgmtKey), http.StatusForbidden, "disabled_by_admin")
	require.NoError(t, m.s.setManagementKeyAdminDisabled(ctx, m.mgmtID, false))
	require.Equal(t, http.StatusOK, m.call(t, http.MethodGet, "/v1/balance", "", m.mgmtKey).Code)
}
