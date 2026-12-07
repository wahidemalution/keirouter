package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// untrustedBook: zai is trusted, inferhub and chutes untrusted, and mixed
// sells a trusted and an untrusted offer.
const untrustedBook = `{"offers":[
 {"provider_id":"zai","provider":"Z.ai","price_input_per_1m":50000,"price_output_per_1m":200000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":true},
 {"provider_id":"inferhub","provider":"InferHub","price_input_per_1m":100000,"price_output_per_1m":400000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"chutes","provider":"Chutes","price_input_per_1m":500000,"price_output_per_1m":2000000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"mixed","provider":"Mixed","price_input_per_1m":60000,"price_output_per_1m":240000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"mixed","provider":"Mixed","price_input_per_1m":70000,"price_output_per_1m":280000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":true}
]}`

// untrustedCache quotes the book the way the market sync does: one
// untrusted-only and one trusted-only snapshot entry for glm.
func untrustedCache(t *testing.T) *market.SnapshotCache {
	t.Helper()
	u, err := market.ParseSurplusTrustedBookFor(strings.NewReader(untrustedBook), 3, 0, nil, "", market.UntrustedOnly)
	require.NoError(t, err)
	tr, err := market.ParseSurplusTrustedBookFor(strings.NewReader(untrustedBook), 3, 0, nil, "", market.TrustedOnly)
	require.NoError(t, err)
	cache := market.NewSnapshotCache()
	cache.Replace(untrustedCacheModels(u, tr))
	return cache
}

func untrustedCacheModels(u, tr market.TrustedQuote) []market.Model {
	return []market.Model{u.UntrustedModel("glm"), tr.Model("glm"), {Slug: "surplus:glm", MinAskIn: 0.05, MinAskOut: 0.2}}
}

func TestResolveSurplusUntrustedStepCarriesUntrustedAllowList(t *testing.T) {
	chains := &fakeChains{chains: []store.Chain{{ID: "a", Name: "glm-untrusted",
		Steps: []store.ChainStep{{Provider: "p", Model: "glm", MarketSlug: "surplus-untrusted:glm"}}}}}
	res, err := chainResultWith(context.Background(), chains, nil, untrustedCache(t), 10, store.DefaultTenantID, "glm-untrusted")
	require.NoError(t, err)
	require.Len(t, res.Targets, 1)
	s := res.Targets[0]
	require.Equal(t, "surplus-untrusted:glm", s.MarketSlug)
	require.Equal(t, "chutes,inferhub", s.UpstreamProviders, "allow-list must hold untrusted-only sellers")
	for _, p := range strings.Split(s.UpstreamProviders, ",") {
		require.NotContains(t, []string{"zai", "mixed"}, p, "trusted seller leaked into the untrusted allow-list")
	}
	// Billing identical to surplus-trusted: upstream cost × markup, with the
	// X-Min-Discount ceiling price as the unreported-cost fallback.
	require.True(t, s.BillUpstreamCost)
	require.InDelta(t, 1.1, s.UpstreamCostMult, 1e-9)
	require.Equal(t, 48, s.MinDiscountPct)
	require.Equal(t, 90, s.BestDiscountPct)
	require.InDelta(t, 0.52, s.UpstreamRateIn, 1e-9)
	require.InDelta(t, 2.08, s.UpstreamRateOut, 1e-9)
	require.InDelta(t, 0.52*1.1, s.MarketRateIn, 1e-9)
	require.Zero(t, s.MinChargeMicro, "no inferhub minimum charge on a Surplus step")
	require.Zero(t, s.FirstOutputTimeout)
}

func TestStampSurplusUntrustedAdoptsChainSlugByModel(t *testing.T) {
	steps := []dispatch.Target{{Provider: "p", Model: "glm"}}
	out := stampSurplusTrusted(steps, []string{"surplus-untrusted:glm"}, untrustedCache(t), 0)
	require.Len(t, out, 1)
	require.Equal(t, "surplus-untrusted:glm", out[0].MarketSlug)
	require.True(t, out[0].BillUpstreamCost)
	require.Equal(t, "chutes,inferhub", out[0].UpstreamProviders)
}

func TestSurplusUntrustedStepSkippedWithoutQuote(t *testing.T) {
	// Only trusted offers on the book: the sync stores no untrusted quote.
	book := `{"offers":[{"provider_id":"zai","price_input_per_1m":50000,"price_output_per_1m":200000,"available":true,"healthy":true,"trusted":true}]}`
	q, err := market.ParseSurplusTrustedBookFor(strings.NewReader(book), 3, 0, nil, "", market.UntrustedOnly)
	require.NoError(t, err)
	require.False(t, q.Found)
	tr, _ := market.ParseSurplusTrustedBookFor(strings.NewReader(book), 3, 0, nil, "", market.TrustedOnly)
	cache := market.NewSnapshotCache()
	cache.Replace([]market.Model{tr.Model("glm")})

	steps := []dispatch.Target{
		{Provider: "p", Model: "glm", MarketSlug: "surplus-untrusted:glm"},
		{Provider: "openai", Model: "gpt-4o"},
	}
	out := stampSurplusTrusted(steps, nil, cache, 10)
	require.Len(t, out, 1)
	require.Equal(t, "gpt-4o", out[0].Model, "untrusted step without a quote is skipped")

	chains := &fakeChains{chains: []store.Chain{{ID: "a", Name: "only-untrusted",
		Steps: []store.ChainStep{{Provider: "p", Model: "glm", MarketSlug: "surplus-untrusted:glm"}}}}}
	_, err = chainResultWith(context.Background(), chains, nil, cache, 10, store.DefaultTenantID, "only-untrusted")
	var bad badModelError
	require.True(t, errors.As(err, &bad))
	require.Equal(t, http.StatusServiceUnavailable, bad.HTTPStatus())
}

// Regression: on the same book, the trusted, any and plain slugs keep their
// own allow-lists (or none), next to an untrusted step.
func TestSurplusUntrustedLeavesOtherSlugsUnchanged(t *testing.T) {
	cache := untrustedCache(t)
	anyQ, err := market.ParseSurplusTrustedBookFor(strings.NewReader(untrustedBook), 3, 0, nil, "mixed", market.AnyTrust)
	require.NoError(t, err)
	models := cache.Models([]string{"surplus-untrusted:glm", "surplus-trusted:glm", "surplus:glm"})
	models = append(models, anyQ.PinnedModel(market.PinAny, "mixed", "glm"))
	cache.Replace(models)

	chains := &fakeChains{chains: []store.Chain{{ID: "a", Name: "all", Steps: []store.ChainStep{
		{Provider: "p", Model: "glm", MarketSlug: "surplus-trusted:glm"},
		{Provider: "p", Model: "glm", MarketSlug: "surplus-untrusted:glm"},
		{Provider: "p", Model: "glm", MarketSlug: "surplus-any@mixed:glm"},
		{Provider: "p", Model: "glm", MarketSlug: "surplus:glm"},
	}}}}
	res, err := chainResultWith(context.Background(), chains, nil, cache, 0, store.DefaultTenantID, "all")
	require.NoError(t, err)
	got := map[string]dispatch.Target{}
	for _, tg := range res.Targets {
		got[tg.MarketSlug] = tg
	}
	require.Equal(t, "mixed,zai", got["surplus-trusted:glm"].UpstreamProviders)
	require.Equal(t, "chutes,inferhub", got["surplus-untrusted:glm"].UpstreamProviders)
	require.Equal(t, "mixed", got["surplus-any@mixed:glm"].UpstreamProviders)
	plain := got["surplus:glm"]
	require.Empty(t, plain.UpstreamProviders)
	require.False(t, plain.BillUpstreamCost)
	require.Zero(t, plain.MinDiscountPct)
}

func TestDiscountFloorKeepsSurplusUntrustedStep(t *testing.T) {
	steps := stampSurplusTrusted([]dispatch.Target{{Provider: "p", Model: "glm", MarketSlug: "surplus-untrusted:glm"}}, nil, untrustedCache(t), 0)
	require.Len(t, steps, 1)
	out, err := applyDiscountFloor(steps, 60, "glm")
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, 60, out[0].MinDiscountPct, "the customer floor raises X-Min-Discount")
	require.True(t, out[0].BillUpstreamCost)
	// Deeper than any untrusted offer (best 90%): Surplus would refuse it.
	_, err = applyDiscountFloor(steps, 95, "glm")
	require.Error(t, err)
	require.Equal(t, 100, chainMaxGuaranteedDiscount(store.Chain{Steps: []store.ChainStep{{Model: "glm", MarketSlug: "surplus-untrusted:glm"}}}))
}

func TestAdminChainAcceptsSurplusUntrustedSlug(t *testing.T) {
	s, db, cookie := newMarketPricingTestServer(t)
	s.chains = db.Chains()
	post := func(name, step, chainSlugs string) (int, string) {
		body := `{"name":"` + name + `","steps":[{"provider":"openai","model":"gpt-4o","market_slug":"` + step + `"}],"market_slugs":` + chainSlugs + `}`
		rec := marketRequest(t, s, cookie, http.MethodPost, "/api/chains", body)
		return rec.Code, rec.Body.String()
	}
	code, body := post("chain-level", "", `["surplus-untrusted:glm"]`)
	require.Equal(t, http.StatusCreated, code, body)
	code, body = post("step-level", "surplus-untrusted:glm", "[]")
	require.Equal(t, http.StatusCreated, code, body)
	code, body = post("pinned-step", "surplus-untrusted@inferhub:glm", "[]")
	require.Equal(t, http.StatusBadRequest, code, body)
	require.Contains(t, body, "surplus-any@<provider>:<model>")
	code, body = post("pinned-chain", "", `["surplus-untrusted@inferhub:glm"]`)
	require.Equal(t, http.StatusBadRequest, code, body)
	require.Contains(t, body, "surplus-any@<provider>:<model>")

	var list struct {
		Chains []map[string]any `json:"chains"`
	}
	require.NoError(t, json.Unmarshal(marketRequest(t, s, cookie, http.MethodGet, "/api/chains", "").Body.Bytes(), &list))
	require.Equal(t, []any{"surplus-untrusted:glm"}, chainEntryByName(t, list.Chains, "chain-level")["market_slugs"])
	steps := chainEntryByName(t, list.Chains, "step-level")["steps"].([]any)
	require.Equal(t, "surplus-untrusted:glm", steps[0].(map[string]any)["market_slug"])
}

// The popup of an untrusted chain lists the untrusted offers only, from its
// own cached book slot.
func TestModelDetailSurplusUntrustedListsUntrustedOffers(t *testing.T) {
	db, gw, f := detailFixture(t)
	f.book.Store(untrustedBook)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, c := range []struct{ id, name, slug string }{
		{"tr", "trusted-model", "surplus-trusted:glm"},
		{"un", "untrusted-model", "surplus-untrusted:glm"},
	} {
		require.NoError(t, db.Chains().Create(ctx, store.Chain{
			ID: c.id, TenantID: store.DefaultTenantID, Name: c.name, Strategy: "priority",
			Steps:     []store.ChainStep{{ID: c.id + "1", Provider: "custom-openai-surplus", Model: "glm", MarketSlug: c.slug}},
			CreatedAt: now, UpdatedAt: now,
		}))
	}
	gw.marketCache.Replace(untrustedCache(t).Models([]string{"surplus-trusted:glm", "surplus-untrusted:glm"}))

	// Trusted first, so a shared slot would hand the untrusted chain trusted offers.
	_, trusted := getDetail(t, gw.routes(), "?model=trusted-model")
	require.EqualValues(t, 2, trusted["offer_count"])
	_, untrusted := getDetail(t, gw.routes(), "?model=untrusted-model")
	require.EqualValues(t, 2, untrusted["offer_count"], "inferhub and chutes only")
	require.Equal(t, "untrusted", untrusted["offer_trust"])
	require.NotContains(t, trusted, "offer_trust", "trusted popup payload unchanged")
	require.NotNil(t, untrusted["best"])
	require.True(t, publicRowsByName(t, gw)["untrusted-model"].HasDetail)

	name, prefix, slug, ok := detailSurplusModel(store.Chain{MarketSlugs: []string{"surplus:glm", "surplus-untrusted:glm"}})
	require.True(t, ok)
	require.Equal(t, []string{"glm", market.SurplusUntrustedPrefix, "surplus-untrusted:glm"}, []string{name, prefix, slug})
	_, prefix, _, _ = detailSurplusModel(store.Chain{MarketSlugs: []string{"surplus-untrusted:glm", "surplus-trusted:glm"}})
	require.Equal(t, market.SurplusTrustedPrefix, prefix, "a trusted slug still leads the popup")
	require.True(t, slices.Contains(surplusSlugs(store.Chain{MarketSlugs: []string{"surplus-untrusted:glm"}}), "surplus-untrusted:glm"))
}

// A snapshot older than twice the refresh interval may name sellers that have
// since turned trusted, so only surplus-untrusted steps are dropped.
func TestSurplusUntrustedStepDroppedOnStaleSnapshot(t *testing.T) {
	cache := untrustedCache(t)
	steps := []dispatch.Target{
		{Provider: "p", Model: "glm", MarketSlug: "surplus-untrusted:glm"},
		{Provider: "p", Model: "glm", MarketSlug: "surplus-trusted:glm"},
	}
	cache.SetRefreshInterval(time.Hour)
	fresh := stampSurplusTrusted(steps, nil, cache, 0)
	require.Len(t, fresh, 2)

	cache.SetRefreshInterval(time.Second)
	cache.ReplaceAt(cache.Models([]string{"surplus-untrusted:glm", "surplus-trusted:glm", "surplus:glm"}), time.Now().Add(-50*time.Second))
	slow := stampSurplusTrusted(steps, nil, cache, 0)
	require.Len(t, slow, 2, "a slow sync under a 1s interval must not drop the untrusted step")

	cache.ReplaceAt(cache.Models([]string{"surplus-untrusted:glm", "surplus-trusted:glm", "surplus:glm"}), time.Now().Add(-2*market.StaleThreshold(time.Second)))
	stale := stampSurplusTrusted(steps, nil, cache, 0)
	require.Len(t, stale, 1)
	require.Equal(t, "surplus-trusted:glm", stale[0].MarketSlug, "trusted step keeps its old behaviour")
	require.Equal(t, "mixed,zai", stale[0].UpstreamProviders)
}

func TestAdminChainRejectsTwoCostFamiliesForOneModel(t *testing.T) {
	s, db, cookie := newMarketPricingTestServer(t)
	s.chains = db.Chains()
	rec := marketRequest(t, s, cookie, http.MethodPost, "/api/chains",
		`{"name":"dup","steps":[{"provider":"openai","model":"glm"}],"market_slugs":["surplus-trusted:glm","surplus-untrusted:glm"]}`)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "surplus-untrusted:glm")
	rec = marketRequest(t, s, cookie, http.MethodPost, "/api/chains",
		`{"name":"ok","steps":[{"provider":"openai","model":"glm"}],"market_slugs":["surplus-untrusted:glm"]}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	rec = marketRequest(t, s, cookie, http.MethodPatch, "/api/chains/"+created.ID,
		`{"market_slugs":["surplus-untrusted:glm","surplus-fast:glm"]}`)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
}
