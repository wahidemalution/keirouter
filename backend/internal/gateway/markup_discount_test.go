package gateway

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/connectors"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// pricedStatic is a static step with no discount priced at the given markup.
func pricedStatic(in, out, markup float64) dispatch.Target {
	steps := priceStaticSteps([]dispatch.Target{{Provider: "a6api", Model: "m", StaticInputPerM: in, StaticOutputPerM: out}}, markup)
	return steps[0]
}

func TestMarkupStepDiscountUsesTheWorseSide(t *testing.T) {
	official := officialPrice{InputPerM: 1, OutputPerM: 4}
	// Customer pays 0.15 in (85% off) and 0.75 out (81.25% off): 81 estimated.
	require.Equal(t, 81, markupStepDiscount(pricedStatic(0.1, 0.5, 50), official))
	// Dearer than official: no discount, never negative.
	require.Equal(t, 0, markupStepDiscount(pricedStatic(1, 4, 50), official))
	// A side the official price leaves at 0 cannot be compared.
	require.Equal(t, 0, markupStepDiscount(pricedStatic(0.1, 0.5, 50), officialPrice{InputPerM: 1}))
}

func TestMarkupStepDiscountSkipsOtherSteps(t *testing.T) {
	official := officialPrice{InputPerM: 1, OutputPerM: 4}
	disc := pricedStatic(0.1, 0.5, 50)
	disc.DiscountSet = true
	require.Equal(t, 0, markupStepDiscount(disc, official), "a discount step carries its own discount")
	fb := pricedStatic(0.1, 0.5, 50)
	fb.ChainFallback = true
	require.Equal(t, 0, markupStepDiscount(fb, official), "the fallback is never discount-guaranteed")
	require.Equal(t, 0, markupStepDiscount(dispatch.Target{Provider: "x", Model: "m"}, official), "not static")
}

func TestApplyDiscountFloorKeepsMarkupStepAtItsEstimate(t *testing.T) {
	s := pricedStatic(0.1, 0.5, 50)
	s.EstimatedDiscountPct = 81
	kept, err := applyDiscountFloor([]dispatch.Target{s}, 80, "m")
	require.NoError(t, err)
	require.Len(t, kept, 1)
	require.Zero(t, kept[0].MinDiscountPct)
	kept, err = applyDiscountFloor([]dispatch.Target{s}, 81, "m")
	require.NoError(t, err)
	require.Len(t, kept, 1, "exactly at the estimate is kept")
	_, err = applyDiscountFloor([]dispatch.Target{s}, 82, "m")
	require.Error(t, err)
}

func TestApplyDiscountFloorDropsMarkupStepWithoutEstimate(t *testing.T) {
	_, err := applyDiscountFloor([]dispatch.Target{pricedStatic(0.1, 0.5, 50)}, 10, "m")
	require.Error(t, err)
}

func TestChainMaxDiscountCountsMarkupSteps(t *testing.T) {
	in, out := 1.0, 4.0
	c := store.Chain{OfficialInputPerM: &in, OfficialOutputPerM: &out, Steps: []store.ChainStep{
		{Provider: "a6api", Model: "m", StaticInputPerM: 0.1, StaticOutputPerM: 0.5},
	}}
	s := &Server{}
	require.Equal(t, 81, s.chainMaxDiscount(c, 50))
	require.Equal(t, 0, s.chainMaxDiscount(c, 1000), "a markup past official estimates no discount")
	c.OfficialInputPerM, c.OfficialOutputPerM = nil, nil
	c.Steps[0].Model = "no-such-model-on-models-dev"
	require.Equal(t, 0, (&Server{references: nil}).chainMaxDiscount(c, 50), "no official price, no estimate")
}

// A chain with only a markup step offers the floor it estimates: a key at
// /min80 routes through it, /min90 is refused, and the portal lists the
// model as discount-capable.
func TestMarkupStepServesKeyFloorEndToEnd(t *testing.T) {
	in, out, markup := 1.0, 4.0, 50.0
	f := newModelSettingsFixture(t, store.Chain{
		ID: "mk1", Name: "a6-model", Strategy: "priority", MarkupPercent: &markup,
		OfficialInputPerM: &in, OfficialOutputPerM: &out,
		Steps: []store.ChainStep{{ID: "mk1a", Provider: "a6api", Model: "m", StaticInputPerM: 0.1, StaticOutputPerM: 0.5}},
	})
	ctx := context.Background()

	_, _, rows := f.list(t)
	require.Len(t, rows, 1)
	require.True(t, rows[0].Supported)

	resolve := func(floor int) (resolveResult, error) {
		key := store.APIKey{ID: f.keyID, MinDiscountPct: floor}
		return f.srv.resolveTargets(context.WithValue(ctx, apiKeyCtxKey, key), store.DefaultTenantID, "a6-model")
	}
	res, err := resolve(80)
	require.NoError(t, err)
	require.Len(t, res.Targets, 1)
	require.Equal(t, 81, res.Targets[0].EstimatedDiscountPct)
	require.Equal(t, 81, res.MaxDiscountPct)
	_, err = resolve(90)
	require.Error(t, err)
}

// A legacy discount step on a cost-lookup provider loses its discount at
// resolve (dispatch.ReconcileEstimate), so only the markup-step estimate can
// let it meet a customer's minimum. Official 10/40, discount 80 with
// multiplier 0.1 becomes 1/4, at chain markup 15 the customer pays 1.15/4.6:
// 88% off. A floor of 85 keeps the step, 90 drops it.
func TestFloorKeepsMigratedCostLookupStep(t *testing.T) {
	const provider = "cl-markup-estimate"
	connectors.RegisterDynamicProvider(connectors.DynamicProvider{ID: provider, CostLookup: true})
	in, out, markup := 10.0, 40.0, 15.0
	disc, mult := 80.0, 0.1
	f := newModelSettingsFixture(t, store.Chain{
		ID: "mig1", Name: "migrated-model", Strategy: "priority", MarkupPercent: &markup,
		OfficialInputPerM: &in, OfficialOutputPerM: &out,
		Steps: []store.ChainStep{{ID: "mig1a", Provider: provider, Model: "m",
			StaticInputPerM: 10, StaticOutputPerM: 40, DiscountPercent: &disc, CostMultiplier: &mult}},
	})
	ctx := context.Background()
	resolve := func(floor int) (resolveResult, error) {
		key := store.APIKey{ID: f.keyID, MinDiscountPct: floor}
		return f.srv.resolveTargets(context.WithValue(ctx, apiKeyCtxKey, key), store.DefaultTenantID, "migrated-model")
	}

	res, err := resolve(85)
	require.NoError(t, err)
	require.Len(t, res.Targets, 1)
	require.False(t, res.Targets[0].DiscountSet, "the legacy discount is gone at resolve")
	require.Equal(t, 88, res.Targets[0].EstimatedDiscountPct)
	require.Equal(t, 88, res.MaxDiscountPct)

	_, err = resolve(90)
	require.Error(t, err)
}
