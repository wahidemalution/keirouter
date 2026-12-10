package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/mydisha/keirouter/backend/internal/connectors"
	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// applyCapabilityOverrides forces the operator-configured vision/reasoning/tools
// flags onto a resolved capability payload. Only keys present in the JSON are
// applied; an empty or unparseable blob leaves the heuristic result untouched.
func applyCapabilityOverrides(caps *modelCapabilities, raw string) {
	if strings.TrimSpace(raw) == "" {
		return
	}
	var m map[string]bool
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return
	}
	if v, ok := m["vision"]; ok {
		caps.Vision = v
	}
	if v, ok := m["reasoning"]; ok {
		caps.Reasoning = v
	}
	if v, ok := m["tools"]; ok {
		caps.Tools = v
	}
}

// publicOverview serves GET /v1/public/overview. Aggregate-only all-time totals
// plus the number of published routing chains. No caller input, no identifiers,
// no model dispatch.
func (s *Server) publicOverview(w http.ResponseWriter, r *http.Request) {
	if s.cacheHit(w, "public-overview") {
		return
	}
	ctx := r.Context()
	// The landing headline cards are all-time, not a rolling 24h window.
	summary, err := s.usage.SummarizeAccurate(ctx, adminTenant, time.Time{})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "usage unavailable")
		return
	}
	rows, err := s.publicModelRows(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "usage unavailable")
		return
	}
	writeJSONCached(w, s.insightsCache, "public-overview", map[string]any{
		"total_requests": summary.TotalRequests,
		"total_tokens":   summary.PromptTokens + summary.CompletionTokens,
		"success":        summary.SuccessCount,
		"failed":         summary.FailureCount,
		"model_count":    len(rows),
	})
}

// publicModelRow is one published routing chain, joined with its all-time
// aggregate usage. It carries no caller or account identifier.
type publicModelRow struct {
	Name        string
	ModelID     string
	Provider    string
	ProviderID  string
	CapProvider string
	CapModel    string
	// CapOverrides is the operator JSON forcing public capability badges for
	// this chain (empty = heuristic only).
	CapOverrides string
	InputPerM    float64
	OutputPerM   float64
	CachedPerM   float64
	CacheWrite   float64
	SoldOut      bool
	// Official is the list price the discount is measured against; nil when
	// no reference is known. DiscountPct is 0 when there is nothing to show.
	Official    *officialPrice
	DiscountPct int
	// PriceBasis says what the prices are: live (today's best market quote;
	// a request may cost up to MaxInputPerM/MaxOutputPerM) or fixed (a chain
	// price that does not follow a market). For live, DiscountPct is the
	// 7-day billed average and is 0 until AvgTokens reaches the minimum.
	PriceBasis    string
	MaxInputPerM  float64
	MaxOutputPerM float64
	AvgInputPerM  float64
	AvgOutputPerM float64
	AvgTokens     int64
	// UpToDiscountPct is the live quote's discount off the official price:
	// the best case, which only some requests get. 0 when none.
	UpToDiscountPct int
	// Context is the model's context window in tokens from models.dev (0 = unknown).
	Context int
	// HasDetail is true when GET /v1/public/model-detail can price this
	// chain: live, market-led and bound to a surplus-trusted,
	// surplus-untrusted or surplus-any: slug.
	HasDetail bool
	Requests  int64
	Tokens    int64
	Users     int
}

// chainSoldOut reports whether a market-bound chain has no live quote for any
// of its slugs (chain-level or per-step), so it cannot be priced or routed.
// Chains with no market slug are never sold out on market grounds. A chain the
// operator disabled is always sold out.
func (s *Server) chainSoldOut(c store.Chain) bool {
	if c.Disabled {
		return true
	}
	slugs := append([]string(nil), c.MarketSlugs...)
	for _, st := range c.Steps {
		if st.MarketSlug != "" {
			slugs = append(slugs, st.MarketSlug)
		}
	}
	return len(slugs) > 0 && !s.anyMarketSlugResolves(slugs)
}

// anyMarketSlugResolves reports whether at least one of the chain's bound
// market slugs currently resolves in the live snapshot. A nil cache (tests
// that do not wire one) resolves nothing.
func (s *Server) anyMarketSlugResolves(slugs []string) bool {
	if s.marketCache == nil {
		return false
	}
	for _, slug := range slugs {
		if _, ok := s.marketCache.Rate(slug); ok {
			return true
		}
	}
	return false
}

// nonSurplusPrice is a step's customer price per 1M tokens, markup included.
type nonSurplusPrice struct {
	in, out, cacheRead, cacheWrite float64
}

// cheapestNonSurplusStep is the cheapest of the chain's steps that sell
// outside Surplus (static price, inferhub slug), priced the way the model
// popup prices them (detailExtraRoutes). found is false when it has none.
func (s *Server) cheapestNonSurplusStep(c store.Chain, settings market.Settings) (best nonSurplusPrice, found bool) {
	markup := market.EffectiveMarkup(c.MarkupPercent, settings.MarkupPercent)
	for _, t := range dispatch.TargetsFromChain(c) {
		if strings.HasPrefix(strings.ToLower(t.MarketSlug), "surplus") {
			continue
		}
		q := s.stepCustomerQuote(c, t, markup)
		if !q.available || q.in == nil || q.out == nil || *q.in+*q.out <= 0 {
			continue
		}
		if found && !cheaper(*q.in, *q.out, best.in, best.out) {
			continue
		}
		best, found = nonSurplusPrice{in: *q.in, out: *q.out, cacheRead: q.cacheRead, cacheWrite: q.cacheWrite}, true
		if best.cacheRead <= 0 && best.cacheWrite <= 0 {
			best.cacheRead, best.cacheWrite = *price(best.in * market.CacheReadMult), *price(best.in * market.CacheWriteMult)
		}
	}
	return best, found
}

// staticChannelRange is the cheapest and the highest customer price among
// the chain's steps. ok is true only for a chain of priced channels (one
// Wegoo group per step, say) that a customer can pick between: no Surplus
// step, at least two priced steps, and prices that differ. A chain whose
// static lead is backed by Surplus keeps its fixed price: there the later
// steps are emergency backups.
func (s *Server) staticChannelRange(c store.Chain, settings market.Settings) (lo, hi nonSurplusPrice, ok bool) {
	markup := market.EffectiveMarkup(c.MarkupPercent, settings.MarkupPercent)
	n := 0
	for _, t := range dispatch.TargetsFromChain(c) {
		if strings.HasPrefix(strings.ToLower(t.MarketSlug), "surplus") {
			return lo, hi, false
		}
		q := s.stepCustomerQuote(c, t, markup)
		if !q.available || q.in == nil || q.out == nil || *q.in+*q.out <= 0 {
			continue
		}
		p := nonSurplusPrice{in: *q.in, out: *q.out, cacheRead: q.cacheRead, cacheWrite: q.cacheWrite}
		if n == 0 || cheaper(p.in, p.out, lo.in, lo.out) {
			lo = p
		}
		hi.in, hi.out = max(hi.in, p.in), max(hi.out, p.out)
		n++
	}
	if lo.cacheRead <= 0 && lo.cacheWrite <= 0 {
		lo.cacheRead, lo.cacheWrite = lo.in*market.CacheReadMult, lo.in*market.CacheWriteMult
	}
	return lo, hi, n >= 2 && (hi.in > lo.in || hi.out > lo.out)
}

// publicModelRows lists one entry per routing chain, with all-time usage
// attributed by chain_id. Chains without steps are skipped (nothing routable to
// advertise). Rows sort by request volume, then name. Purely aggregate; safe to
// publish.
func (s *Server) publicModelRows(ctx context.Context) ([]publicModelRow, error) {
	chains, err := s.chains.ListByTenant(ctx, adminTenant)
	if err != nil {
		return nil, err
	}
	usage, err := s.usage.ChainUsageAccurate(ctx, adminTenant, time.Time{})
	if err != nil {
		return nil, err
	}
	// Operator-chosen display providers carry a human label distinct from the
	// slug id; map id -> label so the catalog shows "Google", not "google".
	cats, err := s.db.ProviderCategories().List(ctx, adminTenant)
	if err != nil {
		return nil, err
	}
	labels := make(map[string]string, len(cats))
	for _, c := range cats {
		labels[c.ID] = c.Label
	}
	billed, err := s.chainBilled(ctx)
	if err != nil {
		return nil, err
	}
	live, err := s.surplusPrices(ctx)
	if err != nil {
		return nil, err
	}
	settings := market.DefaultSettings()
	if s.settings != nil {
		settings = market.LoadSettings(ctx, s.settings.Get)
	}
	rows := make([]publicModelRow, 0, len(chains))
	for _, c := range chains {
		if len(c.Steps) == 0 || !c.Listed() || imageOnlyChain(c) {
			continue
		}
		first := c.Steps[0]
		// Chain-configured rates take precedence; all-zero means unset.
		inputPerM, outputPerM, cachedPerM, cacheWritePerM := c.InputPerM, c.OutputPerM, c.CacheReadPerM, c.CacheWritePerM
		soldOut := false
		lead, leadStatic := s.leadStaticTarget(ctx, c)
		if leadStatic {
			// A fixed-price first step sets the price; the market steps
			// behind it are backups and do not decide availability.
			inputPerM, outputPerM = lead.MarketRateIn, lead.MarketRateOut
			cachedPerM, cacheWritePerM = lead.MarketCacheReadRate, lead.MarketCacheWriteRate
			soldOut = c.Disabled
		} else if s.chainSoldOut(c) {
			// Every bound market slug is missing: the model is sold out.
			// Do not surface a catalog price the market cannot honour.
			soldOut = true
			inputPerM, outputPerM, cachedPerM, cacheWritePerM = 0, 0, 0, 0
		} else if inputPerM <= 0 && outputPerM <= 0 && cachedPerM <= 0 && cacheWritePerM <= 0 {
			price, _ := connectors.ModelPriceByProviderModel(first.Provider, first.Model)
			inputPerM, outputPerM, cachedPerM, cacheWritePerM = price.InputPerM, price.OutputPerM, price.CachedInputPerM, price.CacheWritePerM
		} else if chainMarketPriced(c) && cachedPerM <= 0 && cacheWritePerM <= 0 {
			// Step-level market chains never get cache rates stored on the
			// chain row. Billing prices cache from the input rate with the
			// market multipliers, so show the same rates instead of $0.
			cachedPerM, cacheWritePerM = *price(inputPerM * market.CacheReadMult), *price(inputPerM * market.CacheWriteMult)
		}
		provider, providerID := "combo", "combo"
		if c.DisplayProvider != "" {
			provider, providerID = c.DisplayProvider, c.DisplayProvider
			if label, ok := labels[c.DisplayProvider]; ok && label != "" {
				provider = label
			}
		}
		var official *officialPrice
		discount := 0
		basis := ""
		var maxIn, maxOut, avgIn, avgOut float64
		var avgTokens int64
		upTo := 0
		channels := false
		if !soldOut {
			if ref, ok := s.chainOfficialPrice(c); ok {
				official = &ref
			}
			if !leadStatic && chainMarketPriced(c) {
				// Show the live quote with its upper bound. Its discount is
				// not what most requests get, so only the billed average may
				// carry one.
				basis = "live"
				p, ok := live.byName[strings.ToLower(c.Name)]
				if ok && p.Available && p.InputPerM != nil && p.OutputPerM != nil {
					// The cheapest live offer across the chain's Surplus
					// providers, markup and safety margin included: the same
					// price the popup's best offer shows. The rate stored on
					// the chain row is an operator figure, not a market price.
					inputPerM, outputPerM = *p.InputPerM, *p.OutputPerM
					if p.CachedPerM != nil && p.CacheWritePerM != nil {
						cachedPerM, cacheWritePerM = *p.CachedPerM, *p.CacheWritePerM
					}
				}
				// Steps that sell outside Surplus are routed too, and the
				// popup's best offer counts them, so a cheaper one sets
				// the card's best case.
				liveOK := ok && p.Available && p.InputPerM != nil && p.OutputPerM != nil
				if x, found := s.cheapestNonSurplusStep(c, settings); found && (!liveOK || cheaper(x.in, x.out, inputPerM, outputPerM)) {
					inputPerM, outputPerM, cachedPerM, cacheWritePerM = x.in, x.out, x.cacheRead, x.cacheWrite
				}
				if ok && p.MaxInputPerM != nil && p.MaxOutputPerM != nil {
					maxIn, maxOut = atLeast(*p.MaxInputPerM, inputPerM), atLeast(*p.MaxOutputPerM, outputPerM)
				}
				if official != nil {
					upTo = discountPercent(inputPerM, outputPerM, *official)
				}
				if rp, ok := realizedFrom(billed[c.ID], official); ok {
					avgIn, avgOut, avgTokens, discount = rp.InputPerM, rp.OutputPerM, rp.Tokens, rp.DiscountPct
				}
			} else if lo, hi, ranged := s.staticChannelRange(c, settings); leadStatic && ranged {
				// Channels at different prices: show the cheapest with its
				// upper bound, like a market price, since the channel that
				// serves a request (or the one the customer keeps on) sets
				// what it costs.
				basis = "live"
				channels = true
				inputPerM, outputPerM, cachedPerM, cacheWritePerM = lo.in, lo.out, lo.cacheRead, lo.cacheWrite
				maxIn, maxOut = hi.in, hi.out
				if official != nil {
					upTo = discountPercent(inputPerM, outputPerM, *official)
				}
				if rp, ok := realizedFrom(billed[c.ID], official); ok {
					avgIn, avgOut, avgTokens, discount = rp.InputPerM, rp.OutputPerM, rp.Tokens, rp.DiscountPct
				}
			} else {
				basis = "fixed"
				if official != nil {
					discount = discountPercent(inputPerM, outputPerM, *official)
				}
			}
		}
		_, detailPrefix, _, detailOK := detailSurplusModel(c)
		hasDetail := !soldOut && (channels || (!leadStatic && detailOK && (detailPrefix == market.SurplusTrustedPrefix || detailPrefix == market.SurplusUntrustedPrefix || detailPrefix == market.SurplusAnyPrefix)))
		u := usage[c.ID]
		rows = append(rows, publicModelRow{
			Name:         c.Name,
			ModelID:      c.Name,
			Provider:     provider,
			ProviderID:   providerID,
			CapProvider:  first.Provider,
			CapModel:     first.Model,
			CapOverrides: c.CapabilityOverrides,
			InputPerM:    inputPerM,
			OutputPerM:   outputPerM,
			CachedPerM:   cachedPerM,
			CacheWrite:   cacheWritePerM,
			SoldOut:      soldOut,
			Official:     official,
			DiscountPct:  discount,
			PriceBasis:   basis,
			MaxInputPerM: maxIn, MaxOutputPerM: maxOut,
			AvgInputPerM: avgIn, AvgOutputPerM: avgOut,
			AvgTokens: avgTokens, UpToDiscountPct: upTo,
			Context:   s.chainContextTokens(c),
			HasDetail: hasDetail,
			Requests:  u.TotalRequests,
			Tokens:    u.PromptTokens + u.CompletionTokens,
			Users:     u.DistinctKeys,
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Requests != rows[j].Requests {
			return rows[i].Requests > rows[j].Requests
		}
		return rows[i].Name < rows[j].Name
	})
	return rows, nil
}

// publicModels serves GET /v1/public/models: one entry per routing chain, with
// per-1M prices, capabilities, and all-time usage aggregated by chain_id.
// Prices are the chain's configured rates (or the first step's catalog
// price); market chains add their upper bound and, with enough traffic, the
// 7-day billed average and its discount. Aggregate only.
func (s *Server) publicModels(w http.ResponseWriter, r *http.Request) {
	if s.cacheHit(w, "public-models") {
		return
	}
	rows, err := s.publicModelRows(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "usage unavailable")
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, m := range rows {
		caps, _ := capabilityPayload(m.CapProvider, m.CapModel, core.ServiceLLM)
		applyCapabilityOverrides(&caps, m.CapOverrides)
		var officialIn, officialOut, discount any
		if m.Official != nil {
			officialIn, officialOut = m.Official.InputPerM, m.Official.OutputPerM
		}
		if m.DiscountPct > 0 {
			discount = m.DiscountPct
		}
		var contextTokens any
		if m.Context > 0 {
			contextTokens = m.Context
		}
		var maxIn, maxOut, basis, avgIn, avgOut, windowDays, sampleTokens any
		if m.MaxInputPerM > 0 && m.MaxOutputPerM > 0 {
			maxIn, maxOut = m.MaxInputPerM, m.MaxOutputPerM
		}
		if m.PriceBasis != "" {
			basis = m.PriceBasis
		}
		var upTo any
		if m.UpToDiscountPct > 0 {
			upTo = m.UpToDiscountPct
		}
		if m.AvgTokens > 0 {
			avgIn, avgOut = m.AvgInputPerM, m.AvgOutputPerM
			windowDays, sampleTokens = realizedWindowDays, m.AvgTokens
		}
		out = append(out, map[string]any{
			"name":              m.Name,
			"model_id":          m.ModelID,
			"provider":          m.Provider,
			"provider_id":       m.ProviderID,
			"input_per_m":       m.InputPerM,
			"output_per_m":      m.OutputPerM,
			"cached_per_m":      m.CachedPerM,
			"cache_write_per_m": m.CacheWrite,
			"sold_out":          m.SoldOut,
			// has_detail: GET /v1/public/model-detail has market data for it.
			"has_detail": m.HasDetail,
			// Official list price and the whole-percent discount from it;
			// null when no official reference is known.
			"official_input_per_m":  officialIn,
			"official_output_per_m": officialOut,
			"discount_pct":          discount,
			// price_basis: live | fixed (null when sold out). For live,
			// max_*_per_m bound what a request can cost now, and
			// discount_pct is the 7-day billed average (null until the
			// chain has enough traffic), with avg_*_per_m behind it.
			"price_basis": basis,
			// discount_up_to_pct: the live quote's discount, the best case
			// only some requests get; null when none.
			"discount_up_to_pct": upTo,
			"avg_input_per_m":    avgIn,
			"avg_output_per_m":   avgOut,
			"avg_window_days":    windowDays,
			"avg_sample_tokens":  sampleTokens,
			"max_input_per_m":    maxIn,
			"max_output_per_m":   maxOut,
			"context_tokens":     contextTokens,
			"capabilities":       caps,
			"usage": map[string]any{
				"users":    m.Users,
				"requests": m.Requests,
				"tokens":   m.Tokens,
			},
		})
	}
	writeJSONCached(w, s.insightsCache, "public-models", map[string]any{"models": out})
}
