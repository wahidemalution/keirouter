package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// anyCache quotes untrustedBook the way the market sync does for a
// surplus-any: binding, next to the trusted-only and untrusted-only entries.
func anyCache(t *testing.T) *market.SnapshotCache {
	t.Helper()
	all, err := market.ParseSurplusTrustedBookFor(strings.NewReader(untrustedBook), 3, 0, nil, "", market.AnyTrust)
	require.NoError(t, err)
	cache := untrustedCache(t)
	models := cache.Models([]string{"surplus-untrusted:glm", "surplus-trusted:glm", "surplus:glm"})
	cache.Replace(append(models, all.AnyModel("glm")))
	return cache
}

func TestResolveSurplusAnyStepCarriesEverySeller(t *testing.T) {
	chains := &fakeChains{chains: []store.Chain{{ID: "a", Name: "glm-any",
		Steps: []store.ChainStep{{Provider: "p", Model: "glm", MarketSlug: "surplus-any:glm"}}}}}
	res, err := chainResultWith(context.Background(), chains, nil, anyCache(t), 10, store.DefaultTenantID, "glm-any")
	require.NoError(t, err)
	require.Len(t, res.Targets, 1)
	s := res.Targets[0]
	require.Equal(t, "surplus-any:glm", s.MarketSlug)
	require.Equal(t, "chutes,inferhub,mixed,zai", s.UpstreamProviders, "trusted and untrusted sellers together")
	// Billing identical to surplus-trusted: upstream cost × markup, with the
	// X-Min-Discount ceiling price as the unreported-cost fallback. Levels at
	// 95, 94 and 93% off; depth 3 less the 2-point margin gives 91.
	require.True(t, s.BillUpstreamCost)
	require.InDelta(t, 1.1, s.UpstreamCostMult, 1e-9)
	require.Equal(t, 91, s.MinDiscountPct)
	require.Equal(t, 95, s.BestDiscountPct)
	require.InDelta(t, 0.09, s.UpstreamRateIn, 1e-9)
	require.InDelta(t, 0.36, s.UpstreamRateOut, 1e-9)
	require.InDelta(t, 0.09*1.1, s.MarketRateIn, 1e-9)
	require.Zero(t, s.MinChargeMicro)
}

func TestStampSurplusAnyAdoptsChainSlugByModel(t *testing.T) {
	steps := []dispatch.Target{{Provider: "p", Model: "glm"}}
	out := stampSurplusTrusted(steps, []string{"surplus-any:glm"}, anyCache(t), 0)
	require.Len(t, out, 1)
	require.Equal(t, "surplus-any:glm", out[0].MarketSlug)
	require.True(t, out[0].BillUpstreamCost)
	require.Equal(t, "chutes,inferhub,mixed,zai", out[0].UpstreamProviders)
}

// Without a live quote the step is dropped: with no allow-list Surplus could
// route the request to a blocked seller.
func TestSurplusAnyStepSkippedWithoutQuote(t *testing.T) {
	steps := []dispatch.Target{
		{Provider: "p", Model: "glm", MarketSlug: "surplus-any:glm"},
		{Provider: "openai", Model: "gpt-4o"},
	}
	out := stampSurplusTrusted(steps, nil, untrustedCache(t), 10)
	require.Len(t, out, 1)
	require.Equal(t, "gpt-4o", out[0].Model)

	chains := &fakeChains{chains: []store.Chain{{ID: "a", Name: "only-any",
		Steps: []store.ChainStep{{Provider: "p", Model: "glm", MarketSlug: "surplus-any:glm"}}}}}
	_, err := chainResultWith(context.Background(), chains, nil, untrustedCache(t), 10, store.DefaultTenantID, "only-any")
	var bad badModelError
	require.True(t, errors.As(err, &bad))
	require.Equal(t, http.StatusServiceUnavailable, bad.HTTPStatus())
}

// The untrusted staleness guard exists because a seller can turn trusted;
// a surplus-any: list admits both kinds, so the guard leaves it alone.
func TestSurplusAnyStepKeptOnStaleSnapshot(t *testing.T) {
	cache := anyCache(t)
	cache.SetRefreshInterval(time.Second)
	cache.ReplaceAt(cache.Models([]string{"surplus-untrusted:glm", "surplus-any:glm"}), time.Now().Add(-2*market.StaleThreshold(time.Second)))
	require.True(t, cache.UntrustedStale())
	out := stampSurplusTrusted([]dispatch.Target{
		{Provider: "p", Model: "glm", MarketSlug: "surplus-any:glm"},
		{Provider: "p", Model: "glm", MarketSlug: "surplus-untrusted:glm"},
	}, nil, cache, 0)
	require.Len(t, out, 1)
	require.Equal(t, "surplus-any:glm", out[0].MarketSlug)
}

func TestDiscountFloorKeepsSurplusAnyStep(t *testing.T) {
	steps := stampSurplusTrusted([]dispatch.Target{{Provider: "p", Model: "glm", MarketSlug: "surplus-any:glm"}}, nil, anyCache(t), 0)
	require.Len(t, steps, 1)
	out, err := applyDiscountFloor(steps, 93, "glm")
	require.NoError(t, err)
	require.Equal(t, 93, out[0].MinDiscountPct, "the customer floor raises X-Min-Discount")
	// Deeper than any offer (best 95%): Surplus would refuse it.
	_, err = applyDiscountFloor(steps, 96, "glm")
	require.Error(t, err)
	require.Equal(t, 100, chainMaxGuaranteedDiscount(store.Chain{Steps: []store.ChainStep{{Model: "glm", MarketSlug: "surplus-any:glm"}}}))
}

func TestAdminChainAcceptsSurplusAnySlug(t *testing.T) {
	s, db, cookie := newMarketPricingTestServer(t)
	s.chains = db.Chains()
	post := func(name, step, chainSlugs string) (int, string) {
		body := `{"name":"` + name + `","steps":[{"provider":"openai","model":"gpt-4o","market_slug":"` + step + `"}],"market_slugs":` + chainSlugs + `}`
		rec := marketRequest(t, s, cookie, http.MethodPost, "/api/chains", body)
		return rec.Code, rec.Body.String()
	}
	code, body := post("chain-level", "", `["surplus-any:glm"]`)
	require.Equal(t, http.StatusCreated, code, body)
	code, body = post("step-level", "surplus-any:glm", "[]")
	require.Equal(t, http.StatusCreated, code, body)
	code, body = post("two-families", "", `["surplus-any:glm","surplus-trusted:glm"]`)
	require.Equal(t, http.StatusBadRequest, code, body)

	var list struct {
		Chains []map[string]any `json:"chains"`
	}
	require.NoError(t, json.Unmarshal(marketRequest(t, s, cookie, http.MethodGet, "/api/chains", "").Body.Bytes(), &list))
	require.Equal(t, []any{"surplus-any:glm"}, chainEntryByName(t, list.Chains, "chain-level")["market_slugs"])
	steps := chainEntryByName(t, list.Chains, "step-level")["steps"].([]any)
	require.Equal(t, "surplus-any:glm", steps[0].(map[string]any)["market_slug"])
}

func TestModelDetailSurplusAnyShowsOneRow(t *testing.T) {
	db, gw, f := detailFixture(t)
	f.book.Store(untrustedBook)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, c := range []struct{ id, name, slug, display string }{
		{"tr", "trusted-model", "surplus-trusted:glm", ""},
		{"an", "any-model", "surplus-any:glm", "Zeus LLM"},
		{"sp", "named-surplus", "surplus-any:glm", "Surplus Zeus"},
	} {
		require.NoError(t, db.Chains().Create(ctx, store.Chain{
			ID: c.id, TenantID: store.DefaultTenantID, Name: c.name, Strategy: "priority",
			Steps:     []store.ChainStep{{ID: c.id + "1", Provider: "custom-openai-surplus", Model: "glm", MarketSlug: c.slug, DisplayName: c.display}},
			CreatedAt: now, UpdatedAt: now,
		}))
	}
	gw.marketCache.Replace(anyCache(t).Models([]string{"surplus-trusted:glm", "surplus-any:glm"}))

	// Trusted first, so a shared slot would hand the any chain trusted offers.
	_, trusted := getDetail(t, gw.routes(), "?model=trusted-model")
	require.EqualValues(t, 2, trusted["offer_count"])
	require.NotContains(t, trusted, "offer_trust", "trusted popup payload unchanged")
	require.Len(t, trusted["performance"].(map[string]any)["routes"], 2, "trusted popup still lists each seller")

	_, all := getDetail(t, gw.routes(), "?model=any-model")
	require.EqualValues(t, 5, all["offer_count"], "priced from every healthy offer, trusted or not")
	require.Equal(t, "any", all["offer_trust"])
	best := all["best"].(map[string]any)
	routes := all["performance"].(map[string]any)["routes"].([]any)
	require.Len(t, routes, 1, "one row for every Surplus seller")
	row := routes[0].(map[string]any)
	require.Equal(t, "Zeus LLM", row["name"])
	require.Equal(t, best["input_per_m"], row["input_per_m"], "the row shows the best offer")
	require.Equal(t, best["output_per_m"], row["output_per_m"])
	require.True(t, publicRowsByName(t, gw)["any-model"].HasDetail)

	_, named := getDetail(t, gw.routes(), "?model=named-surplus")
	nrow := named["performance"].(map[string]any)["routes"].([]any)[0].(map[string]any)
	require.Equal(t, "Zeus", nrow["name"], "the marketplace name never shows")

	// surplus-any: routes to every offer surplus-trusted: would, so it leads.
	name, prefix, slug, ok := detailSurplusModel(store.Chain{MarketSlugs: []string{"surplus-trusted:glm", "surplus-any:glm"}})
	require.True(t, ok)
	require.Equal(t, []string{"glm", market.SurplusAnyPrefix, "surplus-any:glm"}, []string{name, prefix, slug})
}

// Without a priced offer the popup has no Surplus row to show.
func TestBuildModelDetailAnyWithoutOffers(t *testing.T) {
	d := buildModelDetail(detailInputs{Chain: store.Chain{Name: "m"}, EveryOffer: true, AnyRoute: detailRoute{Name: "Zeus LLM"}})
	require.Nil(t, d.Best)
	require.Nil(t, d.Performance)
	require.Equal(t, "any", d.OfferTrust)
}
