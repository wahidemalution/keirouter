package gateway

import (
	"errors"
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
		return 0, errors.New("discount percent must be between 0 and 90")
	}
	if normal < 0 {
		return 0, errors.New("price must not be negative")
	}
	if normal > math.MaxInt64/100 {
		return 0, errors.New("price is out of range")
	}
	num := normal * int64(100-pct)
	return (num + 99) / 100, nil
}
