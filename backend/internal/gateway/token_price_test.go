package gateway

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDiscountedIDRRoundsUp(t *testing.T) {
	cases := []struct {
		normal int64
		pct    int
		want   int64
	}{
		{15000, 90, 1500},
		{259000, 10, 233100},
		{99, 10, 90}, // 89.1 rounds up to 90
		{100, 0, 100},
		{1, 90, 1}, // 0.1 rounds up to 1
		{0, 50, 0},
	}
	for _, c := range cases {
		got, err := discountedIDR(c.normal, c.pct)
		require.NoError(t, err, "%d at %d", c.normal, c.pct)
		require.Equal(t, c.want, got, "%d at %d", c.normal, c.pct)
	}
}

func TestDiscountedIDRRejectsOutOfRange(t *testing.T) {
	for _, pct := range []int{91, -1, 100} {
		_, err := discountedIDR(15000, pct)
		require.Error(t, err, "pct %d", pct)
	}
}

func TestDiscountedIDRRejectsBadAmount(t *testing.T) {
	_, err := discountedIDR(-1, 10)
	require.Error(t, err)
	// normal*(100-pct) would overflow int64 without a guard.
	_, err = discountedIDR(math.MaxInt64, 10)
	require.Error(t, err)
	_, err = discountedIDR(math.MaxInt64/50, 0)
	require.Error(t, err)
}

func TestDiscountedIDRAtOverflowBoundary(t *testing.T) {
	// normal*100 fits int64 here; adding 99 before dividing would not.
	got, err := discountedIDR(math.MaxInt64/100, 0)
	require.NoError(t, err)
	require.Equal(t, int64(math.MaxInt64/100), got)
	got, err = discountedIDR(math.MaxInt64/100, 1)
	require.NoError(t, err)
	require.Equal(t, int64(math.MaxInt64/100)*99/100+1, got)
}
