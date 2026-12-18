package dispatch

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/connectors"
	"github.com/mydisha/keirouter/backend/internal/store"
)

func fp(v float64) *float64 { return &v }

func legacyStep(provider string, in, out float64, mult *float64) store.ChainStep {
	return store.ChainStep{
		Provider: provider, Model: "m",
		StaticInputPerM: in, StaticOutputPerM: out,
		StaticCacheReadPerM: fp(1),
		DiscountPercent:     fp(80), CostMultiplier: mult,
	}
}

func TestReconcileEstimateWithMultiplier(t *testing.T) {
	got := ReconcileEstimate(legacyStep("p", 10, 40, fp(0.1)))
	require.InDelta(t, 1, got.StaticInputPerM, 1e-9)
	require.InDelta(t, 4, got.StaticOutputPerM, 1e-9)
	require.NotNil(t, got.StaticCacheReadPerM)
	require.InDelta(t, 0.1, *got.StaticCacheReadPerM, 1e-9)
	require.Nil(t, got.StaticCacheWritePerM)
	require.Nil(t, got.DiscountPercent)
	require.Nil(t, got.CostMultiplier)
}

func TestReconcileEstimateWithoutMultiplier(t *testing.T) {
	got := ReconcileEstimate(legacyStep("p", 10, 40, nil))
	require.InDelta(t, 2, got.StaticInputPerM, 1e-9)
	require.InDelta(t, 8, got.StaticOutputPerM, 1e-9)
	require.InDelta(t, 0.2, *got.StaticCacheReadPerM, 1e-9)
	require.Nil(t, got.DiscountPercent)
	require.Nil(t, got.CostMultiplier)
}

func TestReconcileEstimatePlainStepUnchanged(t *testing.T) {
	s := store.ChainStep{Provider: "p", Model: "m", StaticInputPerM: 10, StaticOutputPerM: 40, StaticCacheReadPerM: fp(1)}
	require.Equal(t, s, ReconcileEstimate(s))
}

func TestReconcileEstimateDoesNotMutateInput(t *testing.T) {
	s := legacyStep("p", 10, 40, nil)
	_ = ReconcileEstimate(s)
	require.InDelta(t, 1, *s.StaticCacheReadPerM, 1e-9)
}

func TestTargetsFromChainConvertsCostLookupDiscountStep(t *testing.T) {
	connectors.RegisterDynamicProvider(connectors.DynamicProvider{ID: "reconcile-cl", CostLookup: true})
	t.Cleanup(func() { connectors.UnregisterDynamicProvider("reconcile-cl") })
	ts := TargetsFromChain(store.Chain{Steps: []store.ChainStep{legacyStep("reconcile-cl", 10, 40, fp(0.1))}})
	require.Len(t, ts, 1)
	require.False(t, ts[0].DiscountSet)
	require.False(t, ts[0].CostMultiplierSet)
	require.InDelta(t, 1, ts[0].StaticInputPerM, 1e-9)
	require.InDelta(t, 0.1, ts[0].StaticCacheReadPerM, 1e-9)
}

func TestTargetsFromChainKeepsFixedProviderDiscount(t *testing.T) {
	connectors.RegisterDynamicProvider(connectors.DynamicProvider{ID: "reconcile-fixed"})
	t.Cleanup(func() { connectors.UnregisterDynamicProvider("reconcile-fixed") })
	ts := TargetsFromChain(store.Chain{Steps: []store.ChainStep{legacyStep("reconcile-fixed", 10, 40, fp(0.1))}})
	require.Len(t, ts, 1)
	require.True(t, ts[0].DiscountSet)
	require.InDelta(t, 10, ts[0].StaticInputPerM, 1e-9)
}

func TestTargetsFromChainCNYCostLookupDiscount(t *testing.T) {
	connectors.RegisterDynamicProvider(connectors.DynamicProvider{ID: "reconcile-cny", CostLookup: true, BalanceCNY: true, CNYRate: 7})
	t.Cleanup(func() { connectors.UnregisterDynamicProvider("reconcile-cny") })
	ts := TargetsFromChain(store.Chain{Steps: []store.ChainStep{legacyStep("reconcile-cny", 70, 280, fp(0.1))}})
	require.Len(t, ts, 1)
	require.False(t, ts[0].DiscountSet)
	require.InDelta(t, 1, ts[0].StaticInputPerM, 1e-9)
	require.InDelta(t, 4, ts[0].StaticOutputPerM, 1e-9)
}
