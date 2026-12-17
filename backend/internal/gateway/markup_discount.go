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
// rates against the official ones, taking the worse side so any token mix
// meets it at the set price. 0 for any other step or a side official leaves
// at 0.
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

// chainMaxDiscount is the larger of chainMaxGuaranteedDiscount and the best
// estimated discount of the chain's static markup steps against its official
// price at markup (the chain-effective markup; a step markup still wins).
// TargetsFromChain turns legacy discount steps on cost-lookup providers into
// markup steps first, so they count here as estimates.
func (s *Server) chainMaxDiscount(c store.Chain, markup float64) int {
	best := chainMaxGuaranteedDiscount(c)
	if best >= 100 {
		return best
	}
	official, ok := s.chainOfficialPrice(c)
	if !ok {
		return best
	}
	_, steps := stampMarkupDiscounts(priceStaticSteps(dispatch.TargetsFromChain(c), markup), official)
	return max(best, steps)
}

// chainMaxDiscountAt is chainMaxDiscount at the chain's effective markup
// under the current global settings.
func (s *Server) chainMaxDiscountAt(ctx context.Context, c store.Chain) int {
	var global float64
	if s.settings != nil {
		global = market.LoadSettings(ctx, s.settings.Get).MarkupPercent
	}
	return s.chainMaxDiscount(c, market.EffectiveMarkup(c.MarkupPercent, global))
}
