package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// listedPackageIDs returns the package ids /portal/token/packages lists for
// the session tok ("" = anonymous).
func listedPackageIDs(t *testing.T, s *Server, tok string) []string {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handlePortalTokenPackages(rec, portalReq(http.MethodGet, "/portal/token/packages", "", tok))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out struct {
		Packages []struct {
			ID string `json:"id"`
		} `json:"packages"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	ids := make([]string, 0, len(out.Packages))
	for _, p := range out.Packages {
		ids = append(ids, p.ID)
	}
	return ids
}

// A disabled family is sold only to users whose balance in it is still
// active: they see its packages and can check out; anonymous visitors,
// users without a balance and users whose balance expired cannot.
func TestDisabledFamilySoldOnlyToActiveHolders(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	ctx := t.Context()
	seedTokenFamily(t, s, famClaude)
	pkg, err := s.db.TokenPackages().Get(ctx, "tp-100m")
	require.NoError(t, err)
	pkg.FamilyID = famClaude
	require.NoError(t, s.db.TokenPackages().Update(ctx, pkg))
	fam, err := s.db.TokenFamilies().Get(ctx, famClaude)
	require.NoError(t, err)
	fam.Enabled = false
	require.NoError(t, s.db.TokenFamilies().Update(ctx, fam))

	n := 0
	checkout := func() *httptest.ResponseRecorder {
		n++
		w := httptest.NewRecorder()
		s.handlePortalCreateTokenOrder(w, portalReq(http.MethodPost, "/portal/api/token/orders",
			`{"package_id":"tp-100m","terms_version":"`+tokenpkg.TermsVersion+`","idempotency_key":"hold-`+strconv.Itoa(n)+`"}`, tok))
		return w
	}

	require.NotContains(t, listedPackageIDs(t, s, ""), "tp-100m", "anonymous")
	require.NotContains(t, listedPackageIDs(t, s, tok), "tp-100m", "no balance")

	now := time.Now()
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenFamilyBalances().CreateOnTx(ctx, tx, store.TokenFamilyBalance{
		ID: "bal-held", GoogleSub: "gsub", FamilyID: famClaude, BudgetID: "bud-held",
		ExpiresAt: now.Add(-time.Hour), CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, tx.Commit())

	require.NotContains(t, listedPackageIDs(t, s, tok), "tp-100m", "expired holder")
	w := checkout()
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "family_not_on_sale")

	tx, err = s.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenFamilyBalances().SetExpiresOnTx(ctx, tx, "bal-held", now.Add(time.Hour)))
	require.NoError(t, tx.Commit())

	require.Contains(t, listedPackageIDs(t, s, tok), "tp-100m", "active holder")
	require.NotContains(t, listedPackageIDs(t, s, ""), "tp-100m", "anonymous still")
	w = checkout()
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
}

// /portal/api/token lists the models of the active families, not the token
// plan's.
func TestPortalTokenStatusModelsFromActiveFamilies(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	_, second := portalTwoFamilies(t, s, tok)
	ctx := t.Context()
	now := time.Now()
	for _, c := range []struct{ id, name string }{{"c-a", "alpha-chain"}, {"c-b", "beta-chain"}} {
		require.NoError(t, s.chains.Create(ctx, store.Chain{
			ID: c.id, TenantID: store.DefaultTenantID, Name: c.name, Strategy: "fallback",
			Steps: []store.ChainStep{{ID: c.id + "-s", Position: 0, Provider: "openai", Model: "m"}}, CreatedAt: now, UpdatedAt: now,
		}))
	}
	require.NoError(t, s.db.TokenFamilies().Update(ctx, store.TokenFamily{
		ID: tokenTestFamily, Name: tokenTestFamily, Enabled: true, UpdatedAt: now, Chains: []store.TokenFamilyChain{{ChainID: "c-a"}},
	}))
	require.NoError(t, s.db.TokenFamilies().Update(ctx, store.TokenFamily{
		ID: "fam-two", Name: "Two", Enabled: true, Sort: 9, UpdatedAt: now, Chains: []store.TokenFamilyChain{{ChainID: "c-b"}},
	}))

	require.Equal(t, []any{"alpha-chain", "beta-chain"}, tokenStatus(t, s, tok)["models"])
	expireBalance(t, s, second, now.Add(-time.Hour))
	require.Equal(t, []any{"alpha-chain"}, tokenStatus(t, s, tok)["models"])
}
