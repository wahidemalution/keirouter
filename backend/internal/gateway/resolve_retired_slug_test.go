package gateway

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// A chain saved before surplus-fast was removed may still carry its slug.
// Routing must drop such a step: without a quote it has no provider
// allow-list, so Surplus could serve it from any seller at an unbilled rate.

func TestStampSurplusTrustedDropsRetiredFastStepSlug(t *testing.T) {
	cache := market.NewSnapshotCache()
	// Even a snapshot entry under the old key must not revive the step.
	q := market.TrustedQuote{Found: true, BestIn: 1, BestOut: 2, CapIn: 1, CapOut: 2, Providers: []string{"x"}}
	stale := q.Model("m")
	stale.Slug = "surplus-fast:m"
	cache.Replace([]market.Model{stale, q.Model("m")})

	steps := []dispatch.Target{
		{Provider: "pA", Model: "m", MarketSlug: "surplus-fast:m"},
		{Provider: "pB", Model: "m", MarketSlug: "surplus-trusted:m"},
	}
	out := stampSurplusTrusted(steps, nil, cache, 10)
	require.Len(t, out, 1)
	require.Equal(t, "pB", out[0].Provider)
	require.Equal(t, "x", out[0].UpstreamProviders)
}

func TestStampSurplusTrustedDropsStepAdoptingRetiredChainSlug(t *testing.T) {
	cache := market.NewSnapshotCache()
	steps := []dispatch.Target{
		{Provider: "pA", Model: "m"},
		{Provider: "pB", Model: "other"},
		{Provider: "pC", Model: "m", StaticPrice: true},
	}
	out := stampSurplusTrusted(steps, []string{"surplus-fast:m"}, cache, 10)
	// The slugless step on m would have adopted surplus-fast:m: dropped. The
	// step on another model and the static step (which never adopts a chain
	// slug) are left alone.
	require.Equal(t, []string{"pB", "pC"}, providersOf(out))
	require.False(t, out[0].BillUpstreamCost)
}

func TestStampSurplusTrustedPrefersLiveChainSlugOverRetired(t *testing.T) {
	cache := market.NewSnapshotCache()
	q := market.TrustedQuote{Found: true, BestIn: 1, BestOut: 2, CapIn: 1, CapOut: 2, Providers: []string{"x"}}
	cache.Replace([]market.Model{q.Model("m")})
	steps := []dispatch.Target{{Provider: "pA", Model: "m"}}
	out := stampSurplusTrusted(steps, []string{"surplus-fast:m", "surplus-trusted:m"}, cache, 10)
	require.Len(t, out, 1)
	require.Equal(t, "surplus-trusted:m", out[0].MarketSlug)
	require.True(t, out[0].BillUpstreamCost)
}

func TestResolveRoutingSkipsRetiredFastSteps(t *testing.T) {
	cache := market.NewSnapshotCache()
	c := store.Chain{ID: "c", Name: "m", Steps: []store.ChainStep{
		{Position: 0, Provider: "pA", Model: "m", MarketSlug: "surplus-fast:m"},
		{Position: 1, Provider: "pC", Model: "m", StaticInputPerM: 1, StaticOutputPerM: 2},
	}}
	res, err := resolveRouting(context.Background(), c, cache)
	require.NoError(t, err)
	require.Equal(t, []string{"pC"}, providersOf(res.Targets))
}
