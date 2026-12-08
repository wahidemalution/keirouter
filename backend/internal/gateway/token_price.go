package gateway

import (
	"errors"
	"fmt"
	"math"
)

// maxTokenDiscountPct caps a per-user Token Package discount.
const maxTokenDiscountPct = 90

// discountedIDR returns the price after a pct discount, rounded up to the
// rupiah so a discount never takes more than pct off:
//
//	ceil(normal * (100 - pct) / 100)
//
// normal is limited to MaxInt64/100 so the product cannot overflow.
func discountedIDR(normal int64, pct int) (int64, error) {
	if pct < 0 || pct > maxTokenDiscountPct {
		return 0, fmt.Errorf("discount percent must be between 0 and %d", maxTokenDiscountPct)
	}
	if normal < 0 {
		return 0, errors.New("price must not be negative")
	}
	if normal > math.MaxInt64/100 {
		return 0, errors.New("price is out of range")
	}
	num := normal * int64(100-pct)
	// Not (num+99)/100: at normal == MaxInt64/100 the +99 overflows.
	q := num / 100
	if num%100 != 0 {
		q++
	}
	return q, nil
}
