package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/identity"
	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// catalogKnows prices gpt-4o and nothing else, standing in for the meter.
func catalogKnows(_, model string) bool { return model == "gpt-4o" }

func unpricedChains() *fakeChains {
	return &fakeChains{chains: []store.Chain{
		{ID: "m", Name: "mkt", Strategy: "priority", MarketSlugs: []string{"surplus-trusted:glm"},
			Steps: []store.ChainStep{
				{Position: 0, Provider: "custom-openai-surplus", Model: "glm"},
				{Position: 1, Provider: "openai", Model: "gpt-4o"},
			}},
		{ID: "g", Name: "mkt-glm", Strategy: "priority", MarketSlugs: []string{"surplus:glm"},
			Steps: []store.ChainStep{{Position: 0, Provider: "custom-openai-surplus", Model: "glm"}}},
		{ID: "s", Name: "mkt-static", Strategy: "priority", MarketSlugs: []string{"surplus:glm"},
			Steps: []store.ChainStep{
				{Position: 0, Provider: "custom-openai-surplus", Model: "glm"},
				{Position: 1, Provider: "openrouter", Model: "glm", StaticInputPerM: 1, StaticOutputPerM: 2},
			}},
		{ID: "p", Name: "manual", Strategy: "priority",
			Steps: []store.ChainStep{{Position: 0, Provider: "custom-openai-surplus", Model: "glm"}}},
	}}
}

func targetModels(ts []dispatch.Target) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.Provider+"/"+t.Model)
	}
	return out
}

// A market-priced chain whose row was never priced (0/0) drops a slugless
// step only when it would really bill nothing: no chain price and no
// catalog price. A catalog-priced step, a static step and a chain without
// market slugs keep routing; without a catalog check nothing is dropped.
func TestResolveDropsOnlyUnbillableStepsOfUnpricedMarketChain(t *testing.T) {
	cache := market.NewSnapshotCache()
	cache.Replace(nil)
	chains := unpricedChains()
	ctx := withCatalogPriced(context.Background(), catalogKnows)
	resolve := func(ctx context.Context, model string) ([]string, error) {
		res, err := resolveTargetsWith(ctx, chains, &fakeAliases{}, nil, cache, 0, "t1", model)
		return targetModels(res.Targets), err
	}

	got, err := resolve(ctx, "chain:mkt")
	require.NoError(t, err)
	require.Equal(t, []string{"openai/gpt-4o"}, got, "catalog-priced step kept, unbillable glm dropped")

	_, err = resolve(ctx, "chain:mkt-glm")
	require.Error(t, err, "a chain left with only unbillable steps is sold out")

	got, err = resolve(ctx, "chain:mkt-static")
	require.NoError(t, err)
	require.Equal(t, []string{"openrouter/glm"}, got)

	got, err = resolve(ctx, "chain:manual")
	require.NoError(t, err)
	require.Equal(t, []string{"custom-openai-surplus/glm"}, got, "chain without market slugs unchanged")

	got, err = resolve(context.Background(), "chain:mkt-glm")
	require.NoError(t, err)
	require.Equal(t, []string{"custom-openai-surplus/glm"}, got, "no catalog check: nothing dropped")
}

// Token-package keys debit token usage, not the chain price, so their
// routes are never dropped for a missing price; other keys get the guard.
func TestUnpricedGuardSkipsTokenKeys(t *testing.T) {
	db, gw := newPublicTestGatewayWithDB(t)
	gw.catalogPriced = catalogKnows
	ctx := context.Background()
	now := time.Now()
	ids := identity.New(db.APIKeys())
	payg, err := ids.Generate(store.DefaultTenantID, "", "payg")
	require.NoError(t, err)
	require.NoError(t, db.APIKeys().Create(ctx, payg.Record))
	token, err := ids.Generate(store.DefaultTenantID, "", "token:u@example.com")
	require.NoError(t, err)
	require.NoError(t, db.APIKeys().Create(ctx, token.Record))
	require.NoError(t, db.PortalUsers().Upsert(ctx, store.PortalUser{
		GoogleSub: "sub-unpriced", Email: "u@example.com", KeyID: payg.Record.ID, CreatedAt: now, UpdatedAt: now,
	}))
	tx, err := db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, db.TokenSubscriptions().CreateOnTx(ctx, tx, store.TokenSubscription{
		GoogleSub: "sub-unpriced", KeyID: token.Record.ID, ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, tx.Commit())

	tokenCtx := context.WithValue(ctx, apiKeyCtxKey, token.Record)
	require.Nil(t, gw.unpricedGuard(tokenCtx), "token key: no drop")
	paygCtx := context.WithValue(ctx, apiKeyCtxKey, payg.Record)
	require.NotNil(t, gw.unpricedGuard(paygCtx), "pay-as-you-go key: guarded")
	require.NotNil(t, gw.unpricedGuard(ctx), "no key (public, portal): guarded")
}

// The public price list prices each step through stampRoute; a step routing
// refuses must not be listed as a route.
func TestStampRouteHidesUnbillableStep(t *testing.T) {
	gw := newPublicTestGateway(t)
	gw.catalogPriced = catalogKnows
	cache := market.NewSnapshotCache()
	cache.Replace(nil)
	gw.marketCache = cache
	c := store.Chain{ID: "r", Name: "mkt-route", MarketSlugs: []string{"surplus:glm"},
		Steps: []store.ChainStep{
			{Position: 0, Provider: "custom-openai-surplus", Model: "glm"},
			{Position: 1, Provider: "openai", Model: "gpt-4o"},
		}}
	steps := dispatch.TargetsFromChain(c)
	_, ok := gw.stampRoute(c, steps[0], 0)
	require.False(t, ok, "unbillable glm step hidden")
	_, ok = gw.stampRoute(c, steps[1], 0)
	require.True(t, ok, "catalog-priced gpt-4o step listed")
}
