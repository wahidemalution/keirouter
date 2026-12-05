package gateway

import (
	"bytes"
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

type famStepJSON struct {
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	AccountID  string `json:"account_id"`
	MarketSlug string `json:"market_slug"`
	Missing    bool   `json:"missing"`
}

type famChainJSON struct {
	ChainID         string        `json:"chain_id"`
	ChainName       string        `json:"chain_name"`
	AllowedSteps    []famStepJSON `json:"allowed_steps"`
	AllowFallback   bool          `json:"allow_fallback"`
	FallbackMissing bool          `json:"fallback_missing"`
	Steps           []struct {
		Provider  string `json:"provider"`
		Model     string `json:"model"`
		AccountID string `json:"account_id"`
	} `json:"steps"`
}

type famAdminJSON struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Enabled       bool           `json:"enabled"`
	Chains        []famChainJSON `json:"chains"`
	ActiveHolders int            `json:"active_holders"`
}

func famCall(t *testing.T, s *Server, method, id, body string) (int, *httptest.ResponseRecorder) {
	t.Helper()
	params := map[string]string{}
	if id != "" {
		params["id"] = id
	}
	h := map[string]http.HandlerFunc{
		http.MethodGet: s.adminListTokenFamilies, http.MethodPost: s.adminCreateTokenFamily,
		http.MethodPut: s.adminUpdateTokenFamily, http.MethodDelete: s.adminDeleteTokenFamily,
	}[method]
	rec := adminTokenCall(s, method, "/token-packages/families", body, params, h)
	return rec.Code, rec
}

func famErrCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out.Error.Code
}

func famList(t *testing.T, s *Server) []famAdminJSON {
	t.Helper()
	code, rec := famCall(t, s, http.MethodGet, "", "")
	require.Equal(t, http.StatusOK, code, rec.Body.String())
	var out []famAdminJSON
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out
}

func famByID(t *testing.T, s *Server, id string) famAdminJSON {
	t.Helper()
	for _, f := range famList(t, s) {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("family %s not listed", id)
	return famAdminJSON{}
}

const opusAcc1 = `{"provider":"openai","model":"opus-5.5","account_id":"acc1"}`

func TestFamilyAdminCRUDRoundTrip(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway

	code, rec := famCall(t, s, http.MethodPost, "", `{"name":"Extra","enabled":true,"sort":5,"chains":[]}`)
	require.Equal(t, http.StatusCreated, code, rec.Body.String())
	var created famAdminJSON
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	require.NotEmpty(t, created.ID)

	code, rec = famCall(t, s, http.MethodPut, created.ID,
		`{"name":"Extra 2","enabled":false,"sort":6,"chains":[{"chain_id":"`+chainDeepSeekV4+`"}]}`)
	require.Equal(t, http.StatusConflict, code, "deepseek-v4 belongs to the DeepSeek family")
	require.Equal(t, "chain_in_other_family", famErrCode(t, rec))

	code, rec = famCall(t, s, http.MethodPut, created.ID, `{"name":"Extra 2","enabled":false,"sort":6,"chains":[]}`)
	require.Equal(t, http.StatusOK, code, rec.Body.String())
	got := famByID(t, s, created.ID)
	require.Equal(t, "Extra 2", got.Name)
	require.False(t, got.Enabled)

	cl := famByID(t, s, famClaude)
	require.Equal(t, 1, cl.ActiveHolders)
	require.Len(t, cl.Chains, 2)
	var opus famChainJSON
	for _, c := range cl.Chains {
		if c.ChainID == chainOpus {
			opus = c
		}
	}
	require.Equal(t, "claude-opus", opus.ChainName)
	require.Len(t, opus.Steps, 2)

	code, _ = famCall(t, s, http.MethodDelete, created.ID, "")
	require.Equal(t, http.StatusNoContent, code)
	code, _ = famCall(t, s, http.MethodDelete, created.ID, "")
	require.Equal(t, http.StatusNotFound, code)
	code, _ = famCall(t, s, http.MethodPut, "nope", `{"name":"x","chains":[]}`)
	require.Equal(t, http.StatusNotFound, code)
}

func TestFamilyAdminChainInOtherFamily(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	code, rec := famCall(t, s, http.MethodPut, famClaude,
		`{"name":"Claude","enabled":true,"chains":[{"chain_id":"`+chainOpus+`"},{"chain_id":"`+chainDeepSeekV4+`"}]}`)
	require.Equal(t, http.StatusConflict, code, rec.Body.String())
	require.Equal(t, "chain_in_other_family", famErrCode(t, rec))
	require.Len(t, famByID(t, s, famClaude).Chains, 2, "a refused save changes nothing")

	code, rec = famCall(t, s, http.MethodPost, "", `{"name":"Dup","enabled":true,"chains":[{"chain_id":"`+chainOpus+`"}]}`)
	require.Equal(t, http.StatusConflict, code, rec.Body.String())
	require.Equal(t, "chain_in_other_family", famErrCode(t, rec))
	for _, fam := range famList(t, s) {
		require.NotEqual(t, "Dup", fam.Name, "a refused create leaves no family behind")
	}

	code, _ = famCall(t, s, http.MethodPut, famClaude, `{"name":"Claude","chains":[{"chain_id":"no-such-chain"}]}`)
	require.Equal(t, http.StatusBadRequest, code)
}

func TestFamilyAdminDedupesChains(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	code, rec := famCall(t, s, http.MethodPut, famClaude,
		`{"name":"Claude","enabled":true,"chains":[{"chain_id":"`+chainOpus+`"},{"chain_id":"`+chainOpus+`"},{"chain_id":"`+chainSonnet+`"}]}`)
	require.Equal(t, http.StatusOK, code, rec.Body.String())
	require.Len(t, famByID(t, s, famClaude).Chains, 2)

	code, rec = famCall(t, s, http.MethodPut, famClaude,
		`{"name":"Claude","enabled":true,"chains":[{"chain_id":"`+chainOpus+`","allowed_steps":[`+opusAcc1+`]},{"chain_id":"`+chainOpus+`"}]}`)
	require.Equal(t, http.StatusBadRequest, code, "conflicting duplicates are ambiguous: "+rec.Body.String())
}

func TestFamilyAdminMissingAfterStepRemoved(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	code, rec := famCall(t, s, http.MethodPut, famClaude,
		`{"name":"Claude","enabled":true,"chains":[{"chain_id":"`+chainOpus+`","allowed_steps":[`+opusAcc1+`]},{"chain_id":"`+chainSonnet+`"}]}`)
	require.Equal(t, http.StatusOK, code, rec.Body.String())

	opus := func() famChainJSON {
		for _, c := range famByID(t, s, famClaude).Chains {
			if c.ChainID == chainOpus {
				return c
			}
		}
		t.Fatal("opus not in family")
		return famChainJSON{}
	}
	require.Len(t, opus().AllowedSteps, 1)
	require.False(t, opus().AllowedSteps[0].Missing)

	adminPatchChain(t, s, chainOpus, `{"steps":[{"provider":"deepseek","model":"opus-5.5"}]}`)
	got := opus()
	require.Len(t, got.AllowedSteps, 1)
	require.True(t, got.AllowedSteps[0].Missing, "the locked step is gone from the chain")
	require.Equal(t, "acc1", got.AllowedSteps[0].AccountID)

	// A step that is not in the chain cannot be locked in the first place.
	code, _ = famCall(t, s, http.MethodPut, famClaude,
		`{"name":"Claude","enabled":true,"chains":[{"chain_id":"`+chainOpus+`","allowed_steps":[{"provider":"groq","model":"x","account_id":""}]}]}`)
	require.Equal(t, http.StatusBadRequest, code)
}

func TestFamilyAdminFallbackSingleSource(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	save := func(chain string) (int, *httptest.ResponseRecorder) {
		return famCall(t, s, http.MethodPut, famClaude, `{"name":"Claude","enabled":true,"chains":[`+chain+`]}`)
	}
	stored := func() store.TokenFamilyChain {
		fam, err := s.db.TokenFamilies().Get(context.Background(), famClaude)
		require.NoError(t, err)
		for _, c := range fam.Chains {
			if c.ChainID == chainOpus {
				return c
			}
		}
		t.Fatal("opus missing")
		return store.TokenFamilyChain{}
	}

	code, rec := save(`{"chain_id":"` + chainOpus + `","allowed_steps":[` + opusAcc1 + `],"allow_fallback":true}`)
	require.Equal(t, http.StatusOK, code, rec.Body.String())
	c := stored()
	require.True(t, c.AllowFallback)
	require.Contains(t, c.AllowedSteps, store.StepRef{Provider: "groq", Model: "fb-1", Fallback: true})
	for _, ref := range famByID(t, s, famClaude).Chains {
		if ref.ChainID == chainOpus {
			require.True(t, ref.AllowFallback)
			require.Len(t, ref.AllowedSteps, 1, "the fallback marker is not listed as a step")
		}
	}

	code, _ = save(`{"chain_id":"` + chainOpus + `","allowed_steps":[` + opusAcc1 + `],"allow_fallback":false}`)
	require.Equal(t, http.StatusOK, code)
	c = stored()
	require.False(t, c.AllowFallback)
	require.Equal(t, []store.StepRef{{Provider: "openai", Model: "opus-5.5", AccountID: "acc1"}}, c.AllowedSteps)

	// Fallback with no step chosen would lock every chain step out.
	code, _ = save(`{"chain_id":"` + chainOpus + `","allow_fallback":true}`)
	require.Equal(t, http.StatusBadRequest, code)
	// A chain without a fallback has nothing to allow.
	code, _ = save(`{"chain_id":"` + chainOpus + `"},{"chain_id":"` + chainSonnet + `","allowed_steps":[{"provider":"openai","model":"sonnet-5","account_id":"acc1"}],"allow_fallback":true}`)
	require.Equal(t, http.StatusBadRequest, code)
	// The client cannot smuggle a fallback ref in as a step.
	code, _ = save(`{"chain_id":"` + chainOpus + `","allowed_steps":[{"provider":"groq","model":"fb-1","fallback":true}]}`)
	require.Equal(t, http.StatusBadRequest, code)
}

func TestFamilyAdminFallbackMissingWhenSwapped(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	code, rec := famCall(t, s, http.MethodPut, famClaude,
		`{"name":"Claude","enabled":true,"chains":[{"chain_id":"`+chainOpus+`","allowed_steps":[`+opusAcc1+`],"allow_fallback":true}]}`)
	require.Equal(t, http.StatusOK, code, rec.Body.String())
	adminPatchChain(t, s, chainOpus, `{"fallback_provider":"openai","fallback_model":"other"}`)
	got := famByID(t, s, famClaude).Chains[0]
	require.True(t, got.FallbackMissing, "the approved fallback is no longer the chain's")
}

func TestFamilyAdminDeleteRefusedWhileInUse(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	ctx := context.Background()

	code, rec := famCall(t, s, http.MethodDelete, famClaude, "")
	require.Equal(t, http.StatusConflict, code, rec.Body.String())
	require.Equal(t, "family_in_use", famErrCode(t, rec), "active balance")

	// Expire the balance: only a package keeps it.
	_, err := s.db.SQL().ExecContext(ctx, `UPDATE token_family_balances SET expires_at = ? WHERE family_id = ?`,
		time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano), famClaude)
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, s.db.TokenPackages().Create(ctx, store.TokenPackage{
		ID: "pk1", TenantID: store.DefaultTenantID, Name: "p", Kind: store.TokenPackageTokens, Tokens: 1, Days: 1,
		PriceIDR: 1, FamilyID: famClaude, CreatedAt: now, UpdatedAt: now,
	}))
	code, rec = famCall(t, s, http.MethodDelete, famClaude, "")
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, "family_in_use", famErrCode(t, rec), "package")

	require.NoError(t, s.db.TokenPackages().Delete(ctx, "pk1"))
	code, _ = famCall(t, s, http.MethodDelete, famClaude, "")
	require.Equal(t, http.StatusNoContent, code, "only an expired balance is left")

	// The default family of old orders cannot be deleted either.
	require.NoError(t, tokenpkg.Save(ctx, s.db.Settings(), tokenpkg.Settings{Enabled: true, PlanID: tokenpkg.DefaultPlanID, DefaultFamilyID: famDeepSeek}))
	_, err = s.db.SQL().ExecContext(ctx, `UPDATE token_family_balances SET expires_at = ? WHERE family_id = ?`,
		time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano), famDeepSeek)
	require.NoError(t, err)
	code, rec = famCall(t, s, http.MethodDelete, famDeepSeek, "")
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, "family_in_use", famErrCode(t, rec))
}

func TestFamilyAdminChainRemovalAppliesImmediately(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	status, body := f.chat(t, "claude-sonnet")
	require.Equal(t, http.StatusOK, status, body)

	code, rec := famCall(t, s, http.MethodPut, famClaude, `{"name":"Claude","enabled":true,"chains":[{"chain_id":"`+chainOpus+`"}]}`)
	require.Equal(t, http.StatusOK, code, rec.Body.String())
	status, body = f.chat(t, "claude-sonnet")
	require.Equal(t, http.StatusForbidden, status, "the chain left the family, the cached route must not serve it: "+body)
}

func TestFamilyAdminLockChangeAppliesNextRequest(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	save := func(chain string) {
		code, rec := famCall(t, s, http.MethodPut, famClaude, `{"name":"Claude","enabled":true,"chains":[`+chain+`,{"chain_id":"`+chainSonnet+`"}]}`)
		require.Equal(t, http.StatusOK, code, rec.Body.String())
	}
	save(`{"chain_id":"` + chainOpus + `"}`)
	f.up.setFail("acc1", true)
	status, body := f.chat(t, "claude-opus")
	require.Equal(t, http.StatusOK, status, "unlocked: the deepseek step takes over: "+body)
	require.Positive(t, f.up.count("acc2", ""))
	acc2 := f.up.count("acc2", "")

	save(`{"chain_id":"` + chainOpus + `","allowed_steps":[` + opusAcc1 + `]}`)
	status, body = f.chat(t, "claude-opus")
	require.GreaterOrEqual(t, status, 400, "locked to the failing step, no restart needed: "+body)
	require.Equal(t, acc2, f.up.count("acc2", ""), "the unlocked step is no longer tried")
}

func TestFamilyAdminRoutesRequireAdmin(t *testing.T) {
	h := newE2E(t, func(w http.ResponseWriter, _ *http.Request) {})
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/token-packages/families"},
		{http.MethodPost, "/api/token-packages/families"},
		{http.MethodPut, "/api/token-packages/families/x"},
		{http.MethodDelete, "/api/token-packages/families/x"},
	} {
		req := httptest.NewRequest(c.method, c.path, bytes.NewReader([]byte("{}")))
		req.RemoteAddr = "127.0.0.1:1234"
		rec := httptest.NewRecorder()
		h.gateway.Handler().ServeHTTP(rec, req)
		require.Equal(t, http.StatusUnauthorized, rec.Code, "%s %s", c.method, c.path)
	}
}

func TestAdminSettingsSavePreservesDefaultFamily(t *testing.T) {
	s, _ := newTokenTestServer(t)
	ctx := context.Background()
	require.NoError(t, tokenpkg.Save(ctx, s.db.Settings(), tokenpkg.Settings{Enabled: true, PlanID: tokenpkg.DefaultPlanID, DefaultFamilyID: tokenTestFamily}))
	for _, body := range []string{`{}`, `{"enabled":false}`, `{"rpm_limit":50}`, `{"allowed_models":["a"]}`} {
		rec := adminTokenCall(s, http.MethodPut, "/token-packages/settings", body, nil, s.adminPutTokenSettings)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		st, err := tokenpkg.Load(ctx, s.db.Settings())
		require.NoError(t, err)
		require.Equal(t, tokenTestFamily, st.DefaultFamilyID, body)
	}
}

func TestAdminPackageFamily(t *testing.T) {
	s, _ := newTokenTestServer(t)
	post := func(body string) (int, map[string]any, *httptest.ResponseRecorder) {
		rec := adminTokenCall(s, http.MethodPost, "/token-packages", body, nil, s.adminCreateTokenPackage)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec
	}
	base := `"name":"P","kind":"tokens","tokens":5,"days":5,"price_idr":1000`

	code, _, rec := post(`{` + base + `,"enabled":true}`)
	require.Equal(t, http.StatusConflict, code, "no family cannot be on sale: "+rec.Body.String())
	require.Equal(t, "family_not_on_sale", famErrCode(t, rec))

	code, _, rec = post(`{` + base + `,"enabled":true,"family_id":"ghost"}`)
	require.Equal(t, http.StatusBadRequest, code, rec.Body.String())

	code, out, rec := post(`{` + base + `}`)
	require.Equal(t, http.StatusCreated, code, rec.Body.String())
	require.Equal(t, false, out["enabled"])
	require.Equal(t, "", out["family_id"])
	id := out["id"].(string)
	put := func(body string) *httptest.ResponseRecorder {
		return adminTokenCall(s, http.MethodPut, "/token-packages/"+id, body, map[string]string{"id": id}, s.adminUpdateTokenPackage)
	}
	rec = put(`{` + base + `,"enabled":true}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())

	rec = put(`{` + base + `,"enabled":true,"family_id":"` + tokenTestFamily + `"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	got, err := s.db.TokenPackages().Get(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, tokenTestFamily, got.FamilyID)
	require.True(t, got.Enabled)

	rec = put(`{` + base + `}`)
	require.Equal(t, http.StatusOK, rec.Code, "omitted family keeps it")
	got, _ = s.db.TokenPackages().Get(t.Context(), id)
	require.Equal(t, tokenTestFamily, got.FamilyID)

	rec = put(`{` + base + `,"family_id":""}`)
	require.Equal(t, http.StatusConflict, rec.Code, "clearing the family of an on-sale package is refused: "+rec.Body.String())
	rec = put(`{` + base + `,"enabled":false,"family_id":""}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestAdjustFamilyTouchesOnlyNamedFamily(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	s.budgets, s.usage = s.db.Budgets(), s.db.Usage()
	adjust := func(body string) (int, map[string]any) { return adjustTokens(s, famSub, body) }

	code, out := adjust(`{"tokens_left":5000,"reason":"fix","family_id":"` + famClaude + `"}`)
	require.Equal(t, http.StatusCreated, code, out)
	require.EqualValues(t, 5000, tokenBudgetByID(t, s, f.claudeBal.BudgetID).LimitTokens)
	require.EqualValues(t, 1_000_000, tokenBudgetByID(t, s, f.dsBal.BudgetID).LimitTokens)

	code, out = adjust(`{"tokens_left":5000,"reason":"fix"}`)
	require.Equal(t, http.StatusBadRequest, code, "two balances: the family is required: %v", out)

	code, out = adjust(`{"tokens_left":5000,"reason":"fix","family_id":"nope"}`)
	require.Equal(t, http.StatusNotFound, code, out)
	n := 0
	require.NoError(t, s.db.SQL().QueryRow(`SELECT COUNT(*) FROM token_family_balances WHERE family_id = 'nope'`).Scan(&n))
	require.Zero(t, n, "no balance is created silently")
	adjs, err := s.db.TokenAdjustments().ListByKey(context.Background(), f.keyID)
	require.NoError(t, err)
	require.Len(t, adjs, 1)
	require.Equal(t, famClaude, adjs[0].FamilyID)
}

func TestAdjustFamilyIdempotencyIsPerFamily(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	s.budgets, s.usage = s.db.Budgets(), s.db.Usage()
	body := func(fam string) string {
		return `{"tokens_left":7000,"reason":"fix","idempotency_key":"same","family_id":"` + fam + `"}`
	}
	code, out := adjustTokens(s, famSub, body(famClaude))
	require.Equal(t, http.StatusCreated, code, out)
	code, out = adjustTokens(s, famSub, body(famClaude))
	require.Equal(t, http.StatusOK, code, "same family replays: %v", out)
	code, out = adjustTokens(s, famSub, body(famDeepSeek))
	require.Equal(t, http.StatusCreated, code, "the same key on another family is a new adjustment: %v", out)
	require.EqualValues(t, 7000, tokenBudgetByID(t, s, f.claudeBal.BudgetID).LimitTokens)
	require.EqualValues(t, 7000, tokenBudgetByID(t, s, f.dsBal.BudgetID).LimitTokens)
}

func TestAdminSubscribersListBalancesPerFamily(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	s.budgets, s.usage = s.db.Budgets(), s.db.Usage()
	rec := adminTokenCall(s, http.MethodGet, "/x", "", nil, s.adminListTokenSubscriptions)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var rows []struct {
		Balances []struct {
			FamilyID string `json:"family_id"`
			Active   bool   `json:"active"`
		} `json:"balances"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rows))
	require.Len(t, rows, 1)
	require.Len(t, rows[0].Balances, 2)
}

func tokenBudgetByID(t *testing.T, s *Server, id string) store.Budget {
	t.Helper()
	b, err := s.budgets.Get(context.Background(), id)
	require.NoError(t, err)
	return b
}

func adminDeleteChainCall(t *testing.T, s *Server, id string) {
	t.Helper()
	rec := adminTokenCall(s, http.MethodDelete, "/chains/"+id, "", map[string]string{"id": id}, s.adminDeleteChain)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

func TestFamilyAdminChainDeleteLeavesFamily(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	ctx := context.Background()
	code, rec := famCall(t, s, http.MethodPut, famClaude,
		`{"name":"Claude","enabled":true,"chains":[{"chain_id":"`+chainOpus+`","allowed_steps":[`+opusAcc1+`]},{"chain_id":"`+chainSonnet+`"}]}`)
	require.Equal(t, http.StatusOK, code, rec.Body.String())

	adminDeleteChainCall(t, s, chainOpus)
	got := famByID(t, s, famClaude)
	require.Len(t, got.Chains, 1, "the deleted chain is no longer listed")
	require.Equal(t, chainSonnet, got.Chains[0].ChainID)

	// The admin form posts back what it read.
	code, rec = famCall(t, s, http.MethodPut, famClaude, `{"name":"Claude","enabled":true,"chains":[{"chain_id":"`+chainSonnet+`"}]}`)
	require.Equal(t, http.StatusOK, code, rec.Body.String())

	// A chain re-created under the same id (foreign import) starts in no family.
	now := time.Now()
	require.NoError(t, s.chains.Create(ctx, store.Chain{
		ID: chainOpus, TenantID: store.DefaultTenantID, Name: "claude-opus", Strategy: "fallback", CreatedAt: now, UpdatedAt: now,
		Steps: []store.ChainStep{{ID: "opus-n1", Position: 0, Provider: "deepseek", Model: "opus-5.5"}},
	}))
	var n int
	require.NoError(t, s.db.SQL().QueryRow(`SELECT COUNT(*) FROM token_family_chains WHERE chain_id = ?`, chainOpus).Scan(&n))
	require.Zero(t, n)
	status, body := f.chat(t, "claude-opus")
	require.Equal(t, http.StatusForbidden, status, body)
}

func TestFulfilOrderOfDeletedFamilyGoesManual(t *testing.T) {
	s, paygKey := familyTokenServer(t)
	ctx := context.Background()
	o := familyOrder(t, s, paygKey, "o-gone", "pkg-10m-"+famClaude)
	require.NoError(t, s.db.TokenFamilies().Delete(ctx, famClaude))
	applied, err := s.markTokenOrderPaid(ctx, o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	require.False(t, applied)
	bals, err := s.db.TokenFamilyBalances().ListBySub(ctx, tokenTestSub)
	require.NoError(t, err)
	require.Empty(t, bals, "no orphan balance")
}
