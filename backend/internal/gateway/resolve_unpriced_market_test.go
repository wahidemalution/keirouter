package gateway

import (
	"context"
	"testing"

	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// A market-priced chain whose row was never priced (0/0, e.g. its first
// sync was cut) must not route a slugless step: it bills from the chain row
// and would fall back to the catalog, which may price it at nothing. A
// static step and a chain without market slugs are unaffected.
func TestResolveDropsSluglessStepOfUnpricedMarketChain(t *testing.T) {
	cache := market.NewSnapshotCache()
	cache.Replace(nil)
	chains := &fakeChains{chains: []store.Chain{
		{ID: "m", Name: "mkt", Strategy: "priority", MarketSlugs: []string{"surplus:glm"},
			Steps: []store.ChainStep{{Position: 0, Provider: "custom-openai-surplus", Model: "glm"}}},
		{ID: "s", Name: "mkt-static", Strategy: "priority", MarketSlugs: []string{"surplus:glm"},
			Steps: []store.ChainStep{
				{Position: 0, Provider: "custom-openai-surplus", Model: "glm"},
				{Position: 1, Provider: "openai", Model: "gpt-4o", StaticInputPerM: 1, StaticOutputPerM: 2},
			}},
		{ID: "p", Name: "manual", Strategy: "priority",
			Steps: []store.ChainStep{{Position: 0, Provider: "openai", Model: "gpt-4o"}}},
	}}
	ctx := context.Background()
	if res, err := resolveTargetsWith(ctx, chains, &fakeAliases{}, nil, cache, 0, "t1", "chain:mkt"); err == nil {
		t.Fatalf("unpriced market chain routed: %+v", res.Targets)
	}
	res, err := resolveTargetsWith(ctx, chains, &fakeAliases{}, nil, cache, 0, "t1", "chain:mkt-static")
	if err != nil || len(res.Targets) != 1 || res.Targets[0].Provider != "openai" {
		t.Fatalf("static step: %+v %v, want only the static step", res.Targets, err)
	}
	res, err = resolveTargetsWith(ctx, chains, &fakeAliases{}, nil, cache, 0, "t1", "chain:manual")
	if err != nil || len(res.Targets) != 1 {
		t.Fatalf("manual chain: %+v %v, want unchanged", res.Targets, err)
	}
}
