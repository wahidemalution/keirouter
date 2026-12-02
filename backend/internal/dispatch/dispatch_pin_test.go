package dispatch

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/connectors"
	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/store"
)

func TestTargetsFromChainPinsAccount(t *testing.T) {
	c := store.Chain{Steps: []store.ChainStep{
		{Provider: "openai", Model: "gpt-4o", AccountID: "acc-2"},
		{Provider: "openai", Model: "gpt-4o"},
	}}
	got := TargetsFromChain(c)
	require.Equal(t, "acc-2", got[0].AccountID)
	require.Equal(t, "openai@acc-2", got[0].RouteKey())
	require.Equal(t, "", got[1].AccountID)
	require.Equal(t, "openai", got[1].RouteKey())
}

func registerCNY(t *testing.T, id string, rate float64) {
	t.Helper()
	connectors.RegisterDynamicProvider(connectors.DynamicProvider{ID: id, BalanceCNY: true, CNYRate: rate})
	t.Cleanup(func() { connectors.UnregisterDynamicProvider(id) })
}

func TestTargetsFromChainConvertsCNY(t *testing.T) {
	const rate = 6.3314
	registerCNY(t, "custom-openai-wegoo-pin", rate)
	cr, cw, img2k := 0.2, 1.25, 0.8
	c := store.Chain{Steps: []store.ChainStep{{
		Provider: "custom-openai-wegoo-pin", Model: "m", AccountID: "acc-lite",
		StaticInputPerM: 1, StaticOutputPerM: 4, StaticCacheReadPerM: &cr, StaticCacheWritePerM: &cw,
		StaticPerImage: 0.5, StaticPerImage2K: &img2k,
	}}}
	got := TargetsFromChain(c)
	require.Len(t, got, 1)
	require.InDelta(t, 1/rate, got[0].StaticInputPerM, 1e-12)
	require.InDelta(t, 4/rate, got[0].StaticOutputPerM, 1e-12)
	require.InDelta(t, 0.2/rate, got[0].StaticCacheReadPerM, 1e-12)
	require.InDelta(t, 1.25/rate, got[0].StaticCacheWritePerM, 1e-12)
	require.InDelta(t, 0.5/rate, got[0].ImagePrice, 1e-12)
	require.InDelta(t, 0.8/rate, got[0].ImagePrice2K, 1e-12)
	// The stored chain keeps its CNY prices.
	require.Equal(t, 1.0, c.Steps[0].StaticInputPerM)
}

func TestTargetsFromChainDropsCNYWithoutRate(t *testing.T) {
	registerCNY(t, "custom-openai-wegoo-norate", 0)
	c := store.Chain{Steps: []store.ChainStep{
		{Provider: "custom-openai-wegoo-norate", Model: "m", StaticInputPerM: 1, StaticOutputPerM: 4},
		{Provider: "openai", Model: "gpt-4o"},
	}}
	got := TargetsFromChain(c)
	require.Len(t, got, 1)
	require.Equal(t, "openai", got[0].Provider)
}

func TestPlanPinnedTargetUsesOnlyItsAccount(t *testing.T) {
	ctx := context.Background()
	d, _ := newDispatchTest(t, testAccount("acc-1", 10), testAccount("acc-2", 20))

	attempts, err := d.PlanWith(ctx, store.DefaultTenantID,
		[]Target{{Provider: "openai", Model: "gpt-4o", AccountID: "acc-2"}},
		core.NewCapabilitySet(), PlanOptions{})
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	require.Equal(t, "acc-2", attempts[0].Account.ID)
}

func TestPlanPinnedTargetOnCooldownFallsToNextStep(t *testing.T) {
	ctx := context.Background()
	d, _ := newDispatchTest(t, testAccount("acc-1", 10), testAccount("acc-2", 20))
	d.NoteFailure(ctx, "acc-2", &core.ProviderError{
		Kind: core.ErrRateLimit, Provider: "openai", Model: "gpt-4o", RetryAfter: time.Minute,
	})

	attempts, err := d.PlanWith(ctx, store.DefaultTenantID, []Target{
		{Provider: "openai", Model: "gpt-4o", AccountID: "acc-2"},
		{Provider: "openai", Model: "gpt-4o-mini", AccountID: "acc-1"},
	}, core.NewCapabilitySet(), PlanOptions{})
	require.NoError(t, err)
	require.Len(t, attempts, 1, "the cooling pinned step never borrows acc-1")
	require.Equal(t, "acc-1", attempts[0].Account.ID)
	require.Equal(t, "gpt-4o-mini", attempts[0].Target.Model)
}

func TestPinnedCircuitIsPerAccount(t *testing.T) {
	ctx := context.Background()
	d, _ := newDispatchTest(t, testAccount("acc-1", 10), testAccount("acc-2", 20))
	for range ProviderCircuitFailureThreshold {
		d.NoteFailure(ctx, "acc-1", &core.ProviderError{
			Kind: core.ErrUpstream, Scope: core.FailureScopeProvider, Provider: "openai",
		})
	}

	attempts, err := d.PlanWith(ctx, store.DefaultTenantID, []Target{
		{Provider: "openai", Model: "gpt-4o", AccountID: "acc-1"},
		{Provider: "openai", Model: "gpt-4o", AccountID: "acc-2"},
	}, core.NewCapabilitySet(), PlanOptions{})
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	require.Equal(t, "acc-2", attempts[0].Account.ID)

	// An unpinned step may land on the failing key, so the provider circuit
	// still blocks it as before.
	attempts, err = d.PlanWith(ctx, store.DefaultTenantID,
		[]Target{{Provider: "openai", Model: "gpt-4o"}}, core.NewCapabilitySet(), PlanOptions{})
	require.Error(t, err)
	require.Empty(t, attempts)

	d.NoteSuccess(ctx, "openai", "acc-1", "gpt-4o")
	require.Zero(t, d.providerCircuitRemaining("openai@acc-1", time.Now()))
}
