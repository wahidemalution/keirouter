package tokenpkg

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/store"
)

func TestPeriodTokens(t *testing.T) {
	const m = int64(1_000_000)
	day := func(n float64) time.Time {
		return time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(n * 24 * float64(time.Hour)))
	}
	tokens := func(at float64, n int64) Purchase {
		return Purchase{At: day(at), Kind: store.TokenPackageTokens, Tokens: n * m, Days: 15}
	}
	days := func(at float64) Purchase {
		return Purchase{At: day(at), Kind: store.TokenPackageDays, Days: 15}
	}
	adjust := func(at float64, delta int64) Adjustment { return Adjustment{At: day(at), Tokens: delta * m} }

	cases := []struct {
		name        string
		purchases   []Purchase
		adjustments []Adjustment
		expires     time.Time
		limit, used int64
		want        int64
	}{
		{"first purchase", []Purchase{tokens(0, 20)}, nil, day(15), 20, 5, 20},
		{"purchases add up while active", []Purchase{tokens(0, 20), tokens(3, 50)}, nil, day(15), 70, 30, 70},
		{"order of purchases does not matter", []Purchase{tokens(3, 50), tokens(0, 20)}, nil, day(15), 70, 30, 70},
		{"days package moves only the expiry", []Purchase{tokens(0, 20), days(3), tokens(20, 10)}, nil, day(30), 30, 1, 30},
		// 80M of 100M was used, the rest was forfeited, then 20M was bought.
		{"a new period leaves the old one out", []Purchase{tokens(0, 100), tokens(20, 20)}, nil, day(35), 100, 80, 20},
		{"bought at the moment it expires", []Purchase{tokens(0, 100), tokens(15, 20)}, nil, day(30), 100, 80, 20},
		{"adjustments count in their own period", []Purchase{tokens(0, 100), tokens(20, 20)},
			[]Adjustment{adjust(2, 7), adjust(17, 5), adjust(21, 10), adjust(22, -4)}, day(35), 106, 85, 26},
		{"everything used, a little over", []Purchase{tokens(0, 20)}, nil, day(15), 20, 21, 20},
		{"stored times are cut to the second", []Purchase{tokens(0, 20)}, nil, day(15).Add(999 * time.Millisecond), 20, 5, 20},

		{"no purchases", nil, nil, day(15), 20, 5, 0},
		{"no token limit", []Purchase{tokens(0, 20)}, nil, day(15), 0, 0, 0},
		{"expiry does not match", []Purchase{tokens(0, 20)}, nil, day(16), 20, 5, 0},
		{"first period does not match its limit", []Purchase{tokens(0, 20)}, nil, day(15), 50, 35, 0},
		{"more is left than the period has", []Purchase{tokens(0, 100), tokens(20, 20)}, nil, day(35), 100, 60, 0},
		{"period has more than the limit", []Purchase{tokens(0, 100), tokens(20, 20)}, nil, day(35), 15, 10, 0},
		{"days package without an active period", []Purchase{days(0), tokens(1, 20)}, nil, day(16), 20, 5, 0},
		{"order from before its package was copied", []Purchase{{At: day(0), Days: 15}, tokens(20, 20)}, nil, day(35), 100, 80, 0},
		{"all tokens taken back", []Purchase{tokens(0, 100), tokens(20, 20)}, []Adjustment{adjust(21, -20)}, day(35), 80, 80, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := PeriodTokens(tc.purchases, tc.adjustments, tc.expires, tc.limit*m, tc.used*m)
			require.Equal(t, tc.want*m, got)
		})
	}
}
