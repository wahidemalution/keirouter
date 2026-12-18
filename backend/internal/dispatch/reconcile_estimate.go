package dispatch

import "github.com/mydisha/keirouter/backend/internal/store"

// ReconcileEstimate turns a legacy discount step into a plain static step.
// On a cost-lookup provider the bill is the logged real cost times markup, so
// a step only carries an estimate; the old discount and cost multiplier must
// not be applied a second time on top of it. Static rates are scaled by the
// multiplier when set, else by (100 - discount)/100, then both fields are
// cleared. Cache overrides are scaled only when set. A step without a
// discount is returned as is. The input is never mutated.
func ReconcileEstimate(s store.ChainStep) store.ChainStep {
	if s.DiscountPercent == nil {
		return s
	}
	factor := (100 - *s.DiscountPercent) / 100
	if s.CostMultiplier != nil {
		factor = *s.CostMultiplier
	}
	scale := func(p *float64) *float64 {
		if p == nil {
			return nil
		}
		v := *p * factor
		return &v
	}
	s.StaticInputPerM *= factor
	s.StaticOutputPerM *= factor
	s.StaticCacheReadPerM = scale(s.StaticCacheReadPerM)
	s.StaticCacheWritePerM = scale(s.StaticCacheWritePerM)
	s.DiscountPercent = nil
	s.CostMultiplier = nil
	return s
}
