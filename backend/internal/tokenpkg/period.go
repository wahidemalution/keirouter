package tokenpkg

import (
	"slices"
	"time"

	"github.com/mydisha/keirouter/backend/internal/store"
)

// Purchase is a package as it was applied to a subscription.
type Purchase struct {
	At     time.Time
	Kind   store.TokenPackageKind
	Tokens int64
	Days   int
}

// Adjustment is an admin's change to a subscription's token limit.
type Adjustment struct {
	At     time.Time
	Tokens int64
}

// expiryDrift allows for purchase times being stored in whole seconds.
const expiryDrift = 2 * time.Second

// PeriodTokens returns the tokens granted in the subscription's current
// period. The limit cannot tell: a new period puts it on top of everything
// the key used before (see Apply). It repeats Apply's period rules over all
// of the subscription's purchases and adjustments, for display only.
//
// It returns 0 when that does not lead to the stored expiry, limit and usage,
// so a gap in the history never shows as a wrong number.
func PeriodTokens(purchases []Purchase, adjustments []Adjustment, expiresAt time.Time, limit, used int64) int64 {
	if limit <= 0 {
		return 0
	}
	sorted := slices.Clone(purchases)
	slices.SortStableFunc(sorted, func(a, b Purchase) int { return a.At.Compare(b.At) })

	var (
		start, expires time.Time
		periods        int
		total          int64
	)
	for _, p := range sorted {
		active := p.At.Before(expires)
		extend := time.Duration(p.Days) * 24 * time.Hour
		switch {
		case p.Kind == store.TokenPackageTokens && active:
			total += p.Tokens
		case p.Kind == store.TokenPackageTokens:
			start, expires, total = p.At, p.At.Add(extend), p.Tokens
			periods++
		case p.Kind == store.TokenPackageDays && active:
			expires = expires.Add(extend)
		default:
			return 0
		}
	}
	if periods == 0 || expires.Sub(expiresAt).Abs() > expiryDrift {
		return 0
	}
	for _, a := range adjustments {
		if !a.At.Before(start) {
			total += a.Tokens
		}
	}

	// What the key had used when the period started.
	usedBefore := limit - total
	if total <= 0 || usedBefore < 0 || usedBefore > used || (periods == 1 && usedBefore != 0) {
		return 0
	}
	return total
}
