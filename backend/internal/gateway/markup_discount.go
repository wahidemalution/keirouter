package gateway

import (
	"context"
	"math"

	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// markupStepDiscount is the estimated discount off official of a priced
// static step with no discount of its own: its customer input and output
// rates against the official ones, taking the worse side so any mix of
// uncached input and output tokens meets it at the set price. Cached tokens
// are left out: a cost-lookup step bills cache reads at the full input rate,
// so a cache-heavy request can land below the estimate. 0 for any other step
// or a side official leaves at 0.
//
// It reads the step's set price. A cost-lookup step settles at the logged
// cost × markup with no cap at this figure, so a log above the set price
// (over_ceiling) bills the customer more and gives a smaller discount.
func markupStepDiscount(t dispatch.Target, official officialPrice) int {
	if !t.StaticPrice || t.DiscountSet || t.ChainFallback {
		return 0
	}
	if official.InputPerM <= 0 || official.OutputPerM <= 0 {
		return 0
	}
	keep := max(t.MarketRateIn/official.InputPerM, t.MarketRateOut/official.OutputPerM)
	if keep >= 1 {
		return 0
	}
	// The epsilon keeps float noise from flooring an exact 85% to 84%.
	return int(math.Floor((1-keep)*100 + 1e-9))
}

// stampMarkupDiscounts sets EstimatedDiscountPct on every target
// markupStepDiscount covers and returns the best one.
func stampMarkupDiscounts(targets []dispatch.Target, official officialPrice) ([]dispatch.Target, int) {
	best := 0
	for i := range targets {
		if d := markupStepDiscount(targets[i], official); d > 0 {
			targets[i].EstimatedDiscountPct = d
			best = max(best, d)
		}
	}
	return targets, best
}

// chainDiscounts is what chain c offers toward a minimum discount:
// chainMaxGuaranteedDiscount, and the best estimated discount of its static
// markup steps against its official price at markup (the chain-effective
// markup; a step markup still wins). TargetsFromChain turns legacy discount
// steps on cost-lookup providers into markup steps first, so they count here
// as estimates.
func (s *Server) chainDiscounts(c store.Chain, markup float64) chainDiscount {
	d := chainDiscount{Guaranteed: chainMaxGuaranteedDiscount(c)}
	if d.Guaranteed >= 100 {
		return d
	}
	official, ok := s.chainOfficialPrice(c)
	if !ok {
		return d
	}
	_, d.Estimate = stampMarkupDiscounts(priceStaticSteps(dispatch.TargetsFromChain(c), markup), official)
	return d
}

// chainMaxDiscount is the larger of the two in chainDiscounts.
func (s *Server) chainMaxDiscount(c store.Chain, markup float64) int {
	return s.chainDiscounts(c, markup).Max()
}

// chainDiscountsAt is chainDiscounts at the chain's effective markup under
// the current global settings.
func (s *Server) chainDiscountsAt(ctx context.Context, c store.Chain) chainDiscount {
	var global float64
	if s.settings != nil {
		global = market.LoadSettings(ctx, s.settings.Get).MarkupPercent
	}
	return s.chainDiscounts(c, market.EffectiveMarkup(c.MarkupPercent, global))
}
