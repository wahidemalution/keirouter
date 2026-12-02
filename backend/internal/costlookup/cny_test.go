package costlookup

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUpstreamNanosUSDProvider(t *testing.T) {
	require.Equal(t, int64(1_000_000_000), UpstreamNanos(500000, 0))
}

func TestUpstreamNanosCNYProvider(t *testing.T) {
	// ¥1 of Wegoo balance at 6.6646 with a 5% buffer: ceil(1e9 / 6.33137).
	require.Equal(t, int64(157_943_700), UpstreamNanos(500000, 6.6646*0.95))
	// Rounding is up, never down: the operator never under-bills.
	require.Equal(t, int64(316), UpstreamNanos(1, 6.3314))
}

func TestSettleCNYUsesConvertedCost(t *testing.T) {
	s, ok := Settle(provisional(150000, 100000), 1000, 6.3314)
	require.True(t, ok)
	require.Equal(t, UpstreamNanos(1000, 6.3314), s.UpstreamCostNanos)
	// Markup 1.5x from the provisional row, rounded up.
	require.Equal(t, int64(473_829), s.CostNanos)
}
