package gateway

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIDRToMicros(t *testing.T) {
	// 1 USD = 16000 IDR. Rp 16000 -> 1 USD -> 1_000_000 micros.
	credit, rateMicros, err := idrToMicros(16000, 16000)
	require.NoError(t, err)
	require.EqualValues(t, 1_000_000, credit)
	require.EqualValues(t, 16_000_000_000, rateMicros)

	// Rp 50000 -> 3.125 USD -> 3_125_000 micros exactly.
	credit, _, err = idrToMicros(50000, 16000)
	require.NoError(t, err)
	require.EqualValues(t, 3_125_000, credit)

	// half-up: 1 IDR at rate 3 IDR/USD = 0.333333 USD = 333333.33 micros -> 333333.
	credit, _, err = idrToMicros(1, 3)
	require.NoError(t, err)
	require.EqualValues(t, 333_333, credit)
}

func TestIDRToMicrosRejectsBadRate(t *testing.T) {
	for _, r := range []float64{0, -1, math.NaN(), math.Inf(1), 0.0000004} {
		_, _, err := idrToMicros(10000, r)
		require.Error(t, err, "rate %v", r)
	}
}
func TestIDRToMicrosUpNeverUnderCollects(t *testing.T) {
	cases := []struct {
		idr        int64
		rate       float64
		want       int64
		wantRateMi int64
	}{
		{16000, 16000, 1_000_000, 16_000_000_000},        // exact
		{50000, 16000, 3_125_000, 16_000_000_000},        // exact
		{1, 16000, 63, 16_000_000_000},                   // 62.5 -> 63 (half-up also 63)
		{1, 3, 333_334, 3_000_000},                       // 333333.33 -> 333334 (half-up 333333)
		{233100, 16234.5678, 14_358_252, 16_234_567_800}, // 14358251.04 -> 14358252
	}
	for _, c := range cases {
		got, rateMicros, err := idrToMicrosUp(c.idr, c.rate)
		require.NoError(t, err, "%d at %v", c.idr, c.rate)
		require.Equal(t, c.want, got, "%d at %v", c.idr, c.rate)
		require.Equal(t, c.wantRateMi, rateMicros, "%d at %v", c.idr, c.rate)
		// Same rate quantization as the credit path, and never below it.
		half, halfRate, err := idrToMicros(c.idr, c.rate)
		require.NoError(t, err)
		require.Equal(t, halfRate, rateMicros)
		require.GreaterOrEqual(t, got, half)
		require.LessOrEqual(t, got-half, int64(1))
	}
}

func TestIDRToMicrosUpRejectsBadInput(t *testing.T) {
	for _, r := range []float64{0, -1, math.NaN(), math.Inf(1), 0.0000004} {
		_, _, err := idrToMicrosUp(10000, r)
		require.Error(t, err, "rate %v", r)
	}
	_, _, err := idrToMicrosUp(0, 16000)
	require.Error(t, err)
	_, _, err = idrToMicrosUp(-5, 16000)
	require.Error(t, err)
}
