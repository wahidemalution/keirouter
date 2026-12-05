package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// expireBalance moves a balance's expiry and drops the cached key state.
func expireBalance(t *testing.T, s *Server, bal store.TokenFamilyBalance, at time.Time) {
	t.Helper()
	tx, err := s.db.SQL().BeginTx(t.Context(), nil)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenFamilyBalances().SetExpiresOnTx(t.Context(), tx, bal.ID, at))
	require.NoError(t, tx.Commit())
	s.invalidateAllTokenSubs()
}

func famUsageFor(t *testing.T, f *famFix) map[string]any {
	t.Helper()
	f.h.gateway.budgets, f.h.gateway.usage = f.h.db.Budgets(), f.h.db.Usage()
	resp := f.h.get(t, "/v1/keys/me/usage", f.tokenKey)
	body := readAllString(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	return decodeJSONBody(t, []byte(body))
}

func TestKeyUsageListsFamilies(t *testing.T) {
	f := newFamFix(t)
	gw := f.h.gateway
	gw.budgets, gw.usage = f.h.db.Budgets(), f.h.db.Usage()
	recordFamilyTokens(t, gw, "u-claude", f.keyID, famClaude, 0, 100)
	recordFamilyTokens(t, gw, "u-ds", f.keyID, famDeepSeek, 0, 300)
	expireBalance(t, gw, f.claudeBal, time.Now().Add(-time.Hour))
	// A hidden chain stays out of the family's models.
	hidden, err := gw.chains.Get(t.Context(), chainSonnet)
	require.NoError(t, err)
	hidden.Hidden = true
	require.NoError(t, gw.chains.Update(t.Context(), hidden))
	// One granted order for the DeepSeek period.
	require.NoError(t, f.h.db.PaymentOrders().Create(t.Context(), store.PaymentOrder{
		ID: "o-ds", TenantID: store.DefaultTenantID, KeyID: "k", GoogleSub: famSub, AmountIDR: 1, Status: store.PaymentCompleted,
		Provider: "sumopod", ProviderPaymentID: "p-ds", Product: store.ProductToken, TokenKind: string(store.TokenPackageTokens),
		TokenAmount: 1_000_000, TokenDays: 15, TokenFamilyID: famDeepSeek,
		PaidAt: time.Now().UTC().Format(time.RFC3339), CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}))

	body := famUsageFor(t, f)
	require.Empty(t, costKeyPaths(body, ""))

	fams := body["token_families"].([]any)
	require.Len(t, fams, 2)
	claude, ds := fams[0].(map[string]any), fams[1].(map[string]any)
	require.Equal(t, famClaude, claude["id"])
	require.Equal(t, "Claude", claude["name"])
	require.Equal(t, false, claude["active"])
	require.EqualValues(t, 100, claude["tokens_used"])
	require.EqualValues(t, 1_000_000-100, claude["tokens_remaining"])
	require.EqualValues(t, 0, claude["period_tokens"])
	require.Equal(t, []any{"claude-opus"}, claude["models"])

	require.Equal(t, famDeepSeek, ds["id"])
	require.Equal(t, true, ds["active"])
	require.EqualValues(t, 300, ds["tokens_used"])
	require.EqualValues(t, 1_000_000-300, ds["tokens_remaining"])
	require.EqualValues(t, 1_000_000, ds["period_tokens"])
	require.Equal(t, []any{"deepseek-v4"}, ds["models"])
	_, err = time.Parse(time.RFC3339, ds["expires_at"].(string))
	require.NoError(t, err)

	budgets := body["budgets"].([]any)
	require.Len(t, budgets, 1)
	b := budgets[0].(map[string]any)
	require.EqualValues(t, 1_000_000, b["limit_tokens"])
	require.EqualValues(t, 300, b["tokens_used"])
	require.EqualValues(t, 1_000_000-300, b["tokens_remaining"])
	require.InDelta(t, 0.03, b["tokens_pct_used"], 1e-9)
	require.Equal(t, []any{"deepseek-v4"}, body["allowed_models"])
	require.Equal(t, 1_000_000-300, int(balanceOf(t, body)["tokens_remaining"].(float64)))
}

func TestKeyUsageReachableWhenAllExpired(t *testing.T) {
	f := newFamFix(t)
	gw := f.h.gateway
	expireBalance(t, gw, f.claudeBal, time.Now().Add(-time.Hour))
	expireBalance(t, gw, f.dsBal, time.Now().Add(-time.Hour))
	// The subscription expiry follows the latest balance.
	setTokenExpiryFor(t, gw, famSub, time.Now().Add(-time.Hour))
	gw.invalidateAllTokenSubs()

	body := famUsageFor(t, f)
	for _, raw := range body["token_families"].([]any) {
		require.Equal(t, false, raw.(map[string]any)["active"])
	}
	require.Len(t, body["token_families"], 2)
	budgets := body["budgets"].([]any)
	require.Len(t, budgets, 1)
	require.EqualValues(t, 0, budgets[0].(map[string]any)["limit_tokens"])
	require.EqualValues(t, 0, budgets[0].(map[string]any)["tokens_remaining"])
	require.Empty(t, body["allowed_models"])
	require.Equal(t, false, balanceOf(t, body)["active"])
}

func TestKeyUsageClampsExhaustedMigratedBalance(t *testing.T) {
	require.EqualValues(t, 0, displayRemaining(1, 0))
	require.EqualValues(t, 0, displayRemaining(1, 1))
	require.EqualValues(t, 0, displayRemaining(100, 150))
	require.EqualValues(t, 40, displayRemaining(100, 60))
}

func TestModelsListOnlyActiveFamilies(t *testing.T) {
	f := newFamFix(t)
	expireBalance(t, f.h.gateway, f.claudeBal, time.Now().Add(-time.Hour))

	resp := f.h.get(t, "/v1/models", f.tokenKey)
	body := readAllString(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	require.Len(t, out.Data, 1, body)
	require.Equal(t, "deepseek-v4", out.Data[0].ID)
}

func TestPaygUsageUnchangedByFamilies(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	rec := httptest.NewRecorder()
	s.handlePortalUsage(rec, portalReq(http.MethodGet, "/portal/api/usage?days=7", "", tok))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body := decodeJSONBody(t, rec.Body.Bytes())
	require.NotContains(t, body, "token_families")
	require.Contains(t, body, "budgets")
	require.NotEqual(t, "token_families", body["models_source"])
}

// portalTwoFamilies buys tp-100m in the default family, then gives the same
// user a second family balance. It returns the token key id.
func portalTwoFamilies(t *testing.T, s *Server, tok string) (keyID string, second store.TokenFamilyBalance) {
	t.Helper()
	ctx := t.Context()
	rec := createTokenOrder(t, s, tok, `{"terms_version":"`+tokenpkg.TermsVersion+`","package_id":"tp-100m","idempotency_key":"fa1"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	o, err := s.db.PaymentOrders().Get(ctx, created["id"].(string))
	require.NoError(t, err)
	applied, err := s.markTokenOrderPaid(ctx, o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	require.True(t, applied)
	sub, err := s.db.TokenSubscriptions().GetBySub(ctx, "gsub")
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, s.db.TokenFamilies().Create(ctx, store.TokenFamily{
		ID: "fam-two", TenantID: store.DefaultTenantID, Name: "Two", Enabled: true, Sort: 9, CreatedAt: now, UpdatedAt: now,
	}))
	second = grantFamilyBalance(t, s.db, "gsub", "fam-two", 5_000_000, now.Add(48*time.Hour))
	s.invalidateTokenSub(sub.KeyID)
	return sub.KeyID, second
}

func TestPortalUsageFamilyFilter(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	keyID, _ := portalTwoFamilies(t, s, tok)
	recordFamilyTokens(t, s, "r-default", keyID, tokenTestFamily, 0, 11)
	recordFamilyTokens(t, s, "r-two", keyID, "fam-two", 0, 22)

	get := func(q string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handlePortalTokenUsage(rec, portalReq(http.MethodGet, "/portal/api/token/usage?days=7"+q, "", tok))
		return rec
	}
	_, ids := usageRecentIDs(t, get(""))
	require.ElementsMatch(t, []string{"r-default", "r-two"}, ids)

	rec := get("&family_id=fam-two")
	_, ids = usageRecentIDs(t, rec)
	require.Equal(t, []string{"r-two"}, ids)
	body := decodeJSONBody(t, rec.Body.Bytes())
	require.Equal(t, "Two", body["recent"].([]any)[0].(map[string]any)["family"])
	require.Len(t, body["token_families"], 2)
	require.Len(t, body["budgets"], 1)

	_, ids = usageRecentIDs(t, get("&family_id="+tokenTestFamily))
	require.Equal(t, []string{"r-default"}, ids)

	require.Equal(t, http.StatusNotFound, get("&family_id=nope").Code)
}

func TestPortalTokenStatusFamilies(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	keyID, _ := portalTwoFamilies(t, s, tok)
	recordFamilyTokens(t, s, "r1", keyID, tokenTestFamily, 0, 50)

	st := tokenStatus(t, s, tok)
	require.NotContains(t, st, "limit_tokens")
	require.NotContains(t, st, "used_tokens")
	fams := st["families"].([]any)
	require.Len(t, fams, 2)
	first := fams[0].(map[string]any)
	require.Equal(t, tokenTestFamily, first["id"])
	require.EqualValues(t, 50, first["tokens_used"])
	require.EqualValues(t, 100_000_000-50, first["tokens_remaining"])
	require.EqualValues(t, 100_000_000, first["period_tokens"])
	require.Equal(t, "fam-two", fams[1].(map[string]any)["id"])
	require.EqualValues(t, 5_000_000, fams[1].(map[string]any)["tokens_remaining"])
}

func TestPortalTokenPackagesCarryFamily(t *testing.T) {
	s, _, _ := tokenPortalServer(t)
	ctx := context.Background()
	now := time.Now()
	require.NoError(t, s.chains.Create(ctx, store.Chain{
		ID: "c-1", TenantID: store.DefaultTenantID, Name: "zeta", Strategy: "fallback",
		Steps: []store.ChainStep{{ID: "s1", Position: 0, Provider: "openai", Model: "m"}}, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, s.chains.Create(ctx, store.Chain{
		ID: "c-2", TenantID: store.DefaultTenantID, Name: "alpha", Strategy: "fallback",
		Steps: []store.ChainStep{{ID: "s2", Position: 0, Provider: "openai", Model: "m"}}, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, s.db.TokenFamilies().Update(ctx, store.TokenFamily{
		ID: tokenTestFamily, Name: tokenTestFamily, Enabled: true, UpdatedAt: now,
		Chains: []store.TokenFamilyChain{{ChainID: "c-1"}, {ChainID: "c-2"}},
	}))
	out := getTokenPackages(t, s)
	for _, raw := range out["packages"].([]any) {
		fam := raw.(map[string]any)["family"].(map[string]any)
		require.Equal(t, tokenTestFamily, fam["id"])
		require.Equal(t, []any{"alpha", "zeta"}, fam["models"])
	}

	require.NoError(t, s.db.TokenFamilies().Update(ctx, store.TokenFamily{
		ID: tokenTestFamily, Name: tokenTestFamily, Enabled: false, UpdatedAt: now,
	}))
	require.Empty(t, getTokenPackages(t, s)["packages"], "a disabled family lists no packages")
}
