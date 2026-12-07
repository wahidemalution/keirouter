package gateway

import (
	"context"
	"math"
	"net/http"
	"sort"
	"strings"

	"github.com/mydisha/keirouter/backend/internal/connectors"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// Chain ordering strategy tokens (persisted on store.Chain.Strategy). "priority"
// is the implicit default (declared order); "round_robin" is handled via the
// dispatcher's rotation. "cost" and "latency" reorder the steps here.
const (
	chainStrategyCost    = "cost"
	chainStrategyLatency = "latency"
)

// resolveResult carries both the targets and the strategy metadata needed
// by the pipeline to apply round-robin or other rotation strategies.
type resolveResult struct {
	Targets  []dispatch.Target
	PlanOpts dispatch.PlanOptions
	// MaxDiscountPct is the highest minimum discount the chain can guarantee
	// (see chainMaxGuaranteedDiscount): 100 with a surplus-trusted step, else
	// the best static discount. It comes from the chain definition, not the
	// live market, so a trusted chain whose quote is momentarily missing still
	// enforces the customer's minimum instead of routing without it.
	MaxDiscountPct int
}

// ChainSource resolves a named chain for a tenant.
type ChainSource interface {
	ListByTenant(ctx context.Context, tenantID string) ([]store.Chain, error)
}

// AliasSource resolves a model alias to a provider/model target.
type AliasSource interface {
	Get(ctx context.Context, alias string) (store.ModelAlias, error)
}

// LatencyReader reports the average observed latency (ms) for the given
// provider/model targets within a tenant, keyed by "provider/model". Pairs with
// no measurement are omitted. The latency chain strategy uses it to order steps
// fastest-first; a nil reader (or an unmeasured pair) leaves the declared order.
type LatencyReader interface {
	AvgLatencyMS(ctx context.Context, tenantID string, targets []dispatch.Target) map[string]int
}

// resolveTargets turns an inbound model string into an ordered fallback chain.
//
// Four forms are supported, in priority order:
//   - "provider/model"  -> a single explicit target (e.g. "openai/gpt-4o").
//     Slashes beyond the first are kept in the model id so vendor-namespaced
//     ids like "anthropic/claude-3.5" via openrouter still work.
//   - "chain:name"       -> the named routing chain's steps.
//   - bare "name"        -> resolved as a chain named "name" if one exists,
//     then as a model alias. A bare name is never assumed to be a provider
//     model; routing stays explicit and predictable.
//
// When a chain is resolved, the returned resolveResult carries the chain ID
// and strategy so the dispatcher can apply round-robin rotation.
func resolveTargets(ctx context.Context, chains ChainSource, aliases AliasSource, latency LatencyReader, tenantID, model string) (resolveResult, error) {
	return resolveTargetsWith(ctx, chains, aliases, latency, nil, 0, tenantID, model)
}

// resolveTargets is the Server-bound entry point. It supplies the live market
// snapshot cache and the configured markup so chains with ReorderByMarket set
// are ordered by their bound slugs' current rates.
func (s *Server) resolveTargets(ctx context.Context, tenantID, model string) (resolveResult, error) {
	var markup float64
	if s.settings != nil {
		markup = market.LoadSettings(ctx, s.settings.Get).MarkupPercent
	}
	res, err := resolveTargetsWith(withCatalogPriced(ctx, s.unpricedGuard(ctx)), s.chains, s.aliases, s.latencyReader(), s.marketCache, markup, tenantID, model)
	if err != nil {
		return res, err
	}
	if res, err = s.priceResolvedFallback(res, model); err != nil {
		return res, err
	}
	// The customer's minimum discount (per model, else the key default)
	// narrows the route to steps that can guarantee it. Models that cannot
	// guarantee any discount are exempt: they run at their set price, so a
	// minimum never blocks them.
	if key, ok := authedKey(ctx); ok {
		if pct := keyDiscountFloor(key, model, res.MaxDiscountPct); pct > 0 {
			if res.Targets, err = applyDiscountFloor(res.Targets, pct, model); err != nil {
				return resolveResult{}, err
			}
			// The floor may have removed the fallback; then nothing is pinned,
			// or round-robin would hold the last step out of rotation.
			if n := len(res.Targets); n == 0 || !res.Targets[n-1].ChainFallback {
				res.PlanOpts.PinnedTail = 0
			}
		}
	}
	return res, nil
}

func resolveTargetsWith(ctx context.Context, chains ChainSource, aliases AliasSource, latency LatencyReader, cache *market.SnapshotCache, markupPercent float64, tenantID, model string) (resolveResult, error) {
	res, err := resolveTargetsUnstamped(ctx, chains, aliases, latency, cache, markupPercent, tenantID, model)
	res.Targets = stampCostLookup(res.Targets)
	return res, err
}

func resolveTargetsUnstamped(ctx context.Context, chains ChainSource, aliases AliasSource, latency LatencyReader, cache *market.SnapshotCache, markupPercent float64, tenantID, model string) (resolveResult, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return resolveResult{}, errBadModel("model is required")
	}

	// chain:<name>
	if name, ok := strings.CutPrefix(model, "chain:"); ok {
		return chainResultWith(ctx, chains, latency, cache, markupPercent, tenantID, name)
	}

	// provider/model — resolve provider alias (e.g. "mmtp" -> "xiaomi-tokenplan").
	if provider, rest, ok := strings.Cut(model, "/"); ok && provider != "" && rest != "" {
		if spec, ok := connectors.SpecByAlias(provider); ok {
			provider = spec.ID
		}
		return resolveResult{Targets: []dispatch.Target{directMarketTarget(provider, rest, cache, markupPercent)}}, nil
	}

	// bare name -> try a chain first
	res, err := chainResultWith(ctx, chains, latency, cache, markupPercent, tenantID, model)
	if err == nil {
		return res, nil
	}
	// The chain exists but cannot route (sold out, or no provider this key
	// may use): say so rather than falling through to "unknown model".
	if bad, ok := err.(badModelError); ok && (bad.status == http.StatusServiceUnavailable || bad.status == http.StatusUnprocessableEntity) {
		return resolveResult{}, err
	}

	// bare name -> try an alias
	if aliases != nil {
		alias, aerr := aliases.Get(ctx, model)
		if aerr == nil && alias.Target != "" {
			if provider, rest, ok := strings.Cut(alias.Target, "/"); ok && provider != "" && rest != "" {
				return resolveResult{Targets: []dispatch.Target{{Provider: provider, Model: rest}}}, nil
			}
		}
	}

	return resolveResult{}, errUnknownModel(model)
}

// chainResult resolves a chain by name and extracts its strategy metadata.
func chainResult(ctx context.Context, chains ChainSource, latency LatencyReader, tenantID, name string) (resolveResult, error) {
	return chainResultWith(ctx, chains, latency, nil, 0, tenantID, name)
}

func chainResultWith(ctx context.Context, chains ChainSource, latency LatencyReader, cache *market.SnapshotCache, markupPercent float64, tenantID, name string) (resolveResult, error) {
	list, err := chains.ListByTenant(ctx, tenantID)
	if err != nil {
		return resolveResult{}, err
	}
	for _, c := range list {
		if c.Name == name {
			if c.Maintenance {
				return resolveResult{}, errChainMaintenance(name)
			}
			if c.Disabled {
				return resolveResult{}, errChainDisabled(name)
			}
			steps := dispatch.TargetsFromChain(c)
			if len(steps) == 0 {
				return resolveResult{}, errBadModel("chain has no steps: " + name)
			}
			hasFallback := c.FallbackProvider != "" && c.FallbackModel != ""
			// Without an authenticated key (probes, admin playground) the
			// chain routes as configured, fallback included.
			fallbackOn, fallbackExempt := true, false
			if key, ok := authedKey(ctx); ok {
				fallbackOn = key.FinalFallbackOn(name)
				fallbackExempt = key.FinalFallbackExempt(name)
				var byAdmin bool
				steps, byAdmin = filterStepsForKey(steps, key, name)
				if len(steps) == 0 && !(hasFallback && fallbackOn) {
					return resolveResult{}, errNoEnabledProvider(name, byAdmin)
				}
			}
			useFallback := hasFallback && fallbackOn

			opts := dispatch.PlanOptions{ChainID: c.ID}
			markupPercent := market.EffectiveMarkup(c.MarkupPercent, markupPercent)
			// A chain marked ReorderByMarket is ordered cheapest-first by
			// customer price: static steps by their own price, market steps by
			// the live rate of their slug (a slugless step may use the chain's
			// surplus slug for its model). Unpriced steps sink last. Runs before the declared strategy switch so it
			// composes with the fallback/round-robin handling below.
			if c.ReorderByMarket {
				steps = orderStepsByMarket(steps, c.MarketSlugs, cache, markupPercent)
			}
			// Every slugged step is billed for itself, whatever the ordering; a
			// step whose slug has no live quote is dropped.
			steps = priceMarketSteps(steps, cache, markupPercent)
			steps = priceStaticSteps(steps, markupPercent)
			steps = priceImageSteps(steps, markupPercent)
			steps = stampSurplusTrusted(steps, c.MarketSlugs, cache, markupPercent)
			steps = dropUnpricedChainSteps(steps, c, cache, catalogPricedFrom(ctx))
			if len(steps) == 0 && !useFallback {
				if hasFallback {
					return resolveResult{}, errSoldOutFallbackOff(name)
				}
				return resolveResult{}, errSoldOut(name)
			}
			// Ordering strategies reorder the chain steps before the optional
			// fallback model is appended, so the explicit last-resort target
			// always stays last. round-robin rotates at dispatch time; the
			// other strategies produce a fixed order tried in sequence.
			switch normalizeStrategyToken(c.Strategy) {
			case string(dispatch.StrategyRoundRobin), "round_robin", "roundrobin":
				opts.Strategy = dispatch.StrategyRoundRobin
			case chainStrategyCost:
				steps = pinStaticSteps(steps, orderStepsByCost)
				opts.Strategy = dispatch.StrategyFallback
				opts.FixedOrder = true
			case chainStrategyLatency:
				steps = orderStepsByLatency(ctx, latency, tenantID, steps)
				opts.Strategy = dispatch.StrategyFallback
				opts.FixedOrder = true
			default:
				opts.Strategy = dispatch.StrategyFallback
			}

			targets := steps
			// Append fallback model as last-resort target when configured and
			// turned on for this key. Left out, nothing is pinned, so
			// round-robin rotates every step.
			if useFallback {
				targets = append(targets, chainFallbackTarget(c, fallbackExempt))
				opts.PinnedTail = 1
			}
			return resolveResult{Targets: targets, PlanOpts: opts, MaxDiscountPct: chainMaxGuaranteedDiscount(c)}, nil
		}
	}
	return resolveResult{}, errBadModel("no chain named " + name)
}

// orderStepsByCost returns the steps ordered cheapest-first by the sum of a
// model's input and output per-million-token rates. The sort is stable, so
// steps with equal (or unknown) cost keep their declared order; models with no
// price entry sink to the end as a last resort.
func orderStepsByCost(steps []dispatch.Target) []dispatch.Target {
	key := func(t dispatch.Target) float64 {
		if mp, ok := connectors.ModelPriceByProviderModel(t.Provider, t.Model); ok {
			return mp.InputPerM + mp.OutputPerM
		}
		return math.MaxFloat64
	}
	out := append([]dispatch.Target(nil), steps...)
	sort.SliceStable(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	return out
}

// orderStepsByLatency returns the steps ordered fastest-first by average
// observed probe latency. Steps with no measurement (or when no reader is
// available) keep their declared order and sink behind measured steps, so a
// chain still routes predictably before any health data has been collected.
func orderStepsByLatency(ctx context.Context, latency LatencyReader, tenantID string, steps []dispatch.Target) []dispatch.Target {
	if latency == nil {
		return steps
	}
	measured := latency.AvgLatencyMS(ctx, tenantID, steps)
	if len(measured) == 0 {
		return steps
	}
	key := func(t dispatch.Target) int {
		if ms, ok := measured[t.Provider+"/"+t.Model]; ok {
			return ms
		}
		return math.MaxInt
	}
	out := append([]dispatch.Target(nil), steps...)
	sort.SliceStable(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	return out
}

// orderStepsByMarket orders steps cheapest-first by the customer price of each
// step: a static step by its own static price, any other by the live market
// rate of its bound slug times the markup. A slugless step adopts the chain
// slug for its model, for the sort key only. Slugged steps get the billable
// (post-markup) rates stamped. Market steps are ranked on their best
// (cheapest-offer) price × markup; the actual bill may be higher, up to the
// step's cap. Steps with no price keep their relative order and sink behind
// priced steps. When no step is priced the input order is returned
// unchanged. With a nil cache only static steps are priced.
func orderStepsByMarket(steps []dispatch.Target, chainSlugs []string, cache *market.SnapshotCache, markupPercent float64) []dispatch.Target {
	out := append([]dispatch.Target(nil), steps...)
	mult := 1 + markupPercent/100
	byModel := map[string]string{}
	for _, slug := range chainSlugs {
		if name, ok := market.CutUpstreamCostSlug(slug); ok {
			byModel[name] = slug
		}
	}
	type key struct {
		sum float64
		ok  bool
	}
	keyFor := func(t dispatch.Target) key {
		if isStaticStep(t) {
			return key{sum: (t.StaticInputPerM + t.StaticOutputPerM) * staticBillMult(t, markupPercent), ok: true}
		}
		slug := t.MarketSlug
		if slug == "" {
			slug = byModel[t.Model]
		}
		if slug == "" || cache == nil {
			return key{}
		}
		r, ok := cache.Rate(canonicalSlug(slug))
		if !ok {
			return key{}
		}
		return key{sum: (r.InputPerM + r.OutputPerM) * mult, ok: true}
	}
	for i := range out {
		if out[i].MarketSlug == "" || isStaticStep(out[i]) || cache == nil {
			continue
		}
		out[i].MarketSlug = canonicalSlug(out[i].MarketSlug)
		if r, ok := cache.Rate(out[i].MarketSlug); ok {
			stampMarketRate(&out[i], r, mult)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ki, kj := keyFor(out[i]), keyFor(out[j])
		if ki.ok != kj.ok {
			return ki.ok // priced before unpriced
		}
		if !ki.ok {
			return false // both unpriced: preserve order
		}
		return ki.sum < kj.sum
	})
	return out
}

// priceMarketSteps prices each slugged step for itself, so the meter bills the
// step that actually served the request rather than the chain's cheapest
// aggregate. A step whose slug has no live quote is dropped: it cannot be
// priced, and billing it at the chain aggregate could undercut what the
// upstream charges. Slugless steps keep the chain price. Steps on an upstream
// cost slug (market.IsUpstreamCostSlug) are left to stampSurplusTrusted. A nil cache means no market data is wired,
// and the steps are returned unchanged.
//
// An inferhub slug's minAsk is only the cheapest posted ask; those sellers are
// often busy, and inferhub then fills from a dearer one (plus a per-request
// minimum charge). Such steps are therefore billed from inferhub's reported
// usage.cost × markup, and bid up to the slug's maxAsk so inferhub picks any
// available seller instead of refusing. The rate stamps carry that cap as the
// fallback for a response that reports no cost.
func priceMarketSteps(steps []dispatch.Target, cache *market.SnapshotCache, markupPercent float64) []dispatch.Target {
	if cache == nil {
		return steps
	}
	mult := 1 + markupPercent/100
	out := make([]dispatch.Target, 0, len(steps))
	for _, t := range steps {
		if t.MarketSlug == "" || market.IsUpstreamCostSlug(t.MarketSlug) {
			out = append(out, t)
			continue
		}
		r, ok := cache.Rate(t.MarketSlug)
		if !ok {
			continue
		}
		if !strings.HasPrefix(t.MarketSlug, market.SurplusPrefix) {
			t.BillUpstreamCost = true
			t.UpstreamCostMult = mult
			t.MinChargeMicro = market.InferhubMinChargeMicro
			if m, ok := cache.Lookup(t.MarketSlug); ok && validBidCap(m.MaxAskIn, r.InputPerM) && validBidCap(m.MaxAskOut, r.OutputPerM) {
				t.BidCapIn, t.BidCapOut = m.MaxAskIn, m.MaxAskOut
				r = market.Rate{InputPerM: m.MaxAskIn, OutputPerM: m.MaxAskOut}
			}
		}
		stampMarketRate(&t, r, mult)
		out = append(out, t)
	}
	return out
}

// directMarketTarget builds the target for a direct provider/model call. When
// the model is a live inferhub market slug, it is priced exactly like a chain
// step bound to that slug (reported cost × markup, bid cap), so a direct call
// cannot bypass the markup or the cost accounting a chain applies. Anything
// else, including a slug without a live quote, routes unpriced as before.
func directMarketTarget(provider, model string, cache *market.SnapshotCache, markupPercent float64) dispatch.Target {
	t := dispatch.Target{Provider: provider, Model: model}
	if cache == nil || strings.HasPrefix(model, market.SurplusPrefix) || market.IsUpstreamCostSlug(model) {
		return t
	}
	if _, ok := cache.Lookup(model); !ok {
		return t
	}
	slugged := t
	slugged.MarketSlug = model
	if priced := priceMarketSteps([]dispatch.Target{slugged}, cache, markupPercent); len(priced) == 1 {
		return priced[0]
	}
	return t
}

// validBidCap reports whether a slug's maxAsk can serve as its bid cap: finite
// and no lower than its minAsk.
func validBidCap(maxAsk, minAsk float64) bool {
	return maxAsk >= minAsk && !math.IsInf(maxAsk, 0) && !math.IsNaN(maxAsk)
}

// stampMarketRate writes a slug's raw market rate onto t as the upstream cost
// basis and, with markup applied, as the billable rate.
func stampMarketRate(t *dispatch.Target, r market.Rate, mult float64) {
	t.MarketRateIn = r.InputPerM * mult
	t.MarketRateOut = r.OutputPerM * mult
	t.MarketCacheReadRate = t.MarketRateIn * market.CacheReadMult
	t.MarketCacheWriteRate = t.MarketRateIn * market.CacheWriteMult
	t.UpstreamRateIn = r.InputPerM
	t.UpstreamRateOut = r.OutputPerM
	t.UpstreamCacheReadRate = r.InputPerM * market.CacheReadMult
	t.UpstreamCacheWriteRate = r.InputPerM * market.CacheWriteMult
	t.MarketReasoningRate = r.ReasoningPerM * mult
	t.UpstreamReasoningRate = r.ReasoningPerM
}

// stampSurplusTrusted marks every surplus-trusted, surplus-untrusted,
// surplus-any and surplus-fast step for
// upstream-cost billing. A step without its own slug adopts a chain-level
// slug of either kind naming the same model. The Market*/Upstream* rates carry the X-Min-Discount
// ceiling price (the most Surplus can charge), used only when a response
// reports no cost, so the fallback bill can never undercut a Surplus failover.
// Each step also carries its quote's provider allow-list (trusted sellers for
// surplus-trusted, untrusted ones for surplus-untrusted); a step with no live
// quote is dropped, since without that list Surplus could route the request
// to any seller. surplus-fast steps also carry the provider
// order, fastest first, minus providers FastHealth has set aside (a step
// left with none is dropped), and a short first-output timeout so a stuck
// seller hands over to the next step quickly.
// A step whose slug Surplus reported out of stock (the cache's skip list) is
// dropped until the next refresh. Each kept step carries its quote's best
// discount for the customer's minimum-discount check.
// It runs after any market reordering so the ceiling overrides cheapest-ask stamps.
func stampSurplusTrusted(steps []dispatch.Target, chainSlugs []string, cache *market.SnapshotCache, markupPercent float64) []dispatch.Target {
	return stampSurplusTrustedWith(steps, chainSlugs, cache, markupPercent, liveFastProviders)
}

// stampSurplusTrustedWith is stampSurplusTrusted with the surplus-fast
// provider filter supplied. Routing passes liveFastProviders, which advances
// the recovery-trial cadence; read-only callers pass a peeking filter.
func stampSurplusTrustedWith(steps []dispatch.Target, chainSlugs []string, cache *market.SnapshotCache, markupPercent float64, fastFilter func(h *market.FastHealth, model string, providers, order []string) ([]string, []string)) []dispatch.Target {
	byModel := map[string]string{}
	for _, slug := range chainSlugs {
		if name, ok := market.CutUpstreamCostSlug(slug); ok {
			byModel[name] = slug
		}
	}
	mult := 1 + markupPercent/100
	var out []dispatch.Target
	copied := false
	for i := range steps {
		slug := steps[i].MarketSlug
		// A static step has its own price; it never adopts a chain-level slug.
		if slug == "" && !steps[i].StaticPrice {
			slug = byModel[steps[i].Model]
		}
		slug = canonicalSlug(slug)
		if !market.IsUpstreamCostSlug(slug) {
			if copied {
				out = append(out, steps[i])
			}
			continue
		}
		if !copied {
			out = append(make([]dispatch.Target, 0, len(steps)), steps[:i]...)
			copied = true
		}
		// Surplus reported this slug out of stock: skip it until the next
		// refresh rather than spend a request finding out again.
		if cache.Skips().Has(slug) {
			continue
		}
		// An old untrusted allow-list may name a seller that has since turned
		// trusted; skip the step until the market sync catches up.
		if strings.HasPrefix(slug, market.SurplusUntrustedPrefix) && cache.UntrustedStale() {
			continue
		}
		var m market.Model
		ok := false
		if cache != nil {
			m, ok = cache.Lookup(slug)
		}
		if !ok || len(m.Providers) == 0 {
			continue
		}
		providers, order := m.Providers, m.ProviderOrder
		fast := strings.HasPrefix(slug, market.SurplusFastPrefix)
		if fast {
			name, _ := market.CutUpstreamCostSlug(slug)
			if providers, order = fastFilter(cache.FastHealth(), name, providers, order); len(providers) == 0 {
				continue
			}
		}
		t := steps[i]
		t.MarketSlug = slug
		t.BillUpstreamCost = true
		t.UpstreamCostMult = mult
		t.MinDiscountPct = m.MinDiscountPct
		t.BestDiscountPct = m.BestDiscountPct
		t.UpstreamProviders = strings.Join(providers, ",")
		t.UpstreamProviderOrder = strings.Join(order, ",")
		if fast {
			t.FirstOutputTimeout = market.SurplusFastFirstOutputTimeout
		}
		capIn, capOut := m.FailoverIn, m.FailoverOut
		if capIn <= 0 || capOut <= 0 {
			capIn, capOut = m.MinAskIn, m.MinAskOut
		}
		t.UpstreamRateIn, t.UpstreamRateOut = capIn, capOut
		t.UpstreamCacheReadRate = capIn * market.CacheReadMult
		t.UpstreamCacheWriteRate = capIn * market.CacheWriteMult
		t.MarketRateIn, t.MarketRateOut = capIn*mult, capOut*mult
		t.MarketCacheReadRate = t.MarketRateIn * market.CacheReadMult
		t.MarketCacheWriteRate = t.MarketRateIn * market.CacheWriteMult
		out = append(out, t)
	}
	if !copied {
		return steps
	}
	return out
}

// catalogPricedKey carries, on a resolution context, the check that the
// meter's catalog can price a provider/model (see Server.unpricedGuard).
type catalogPricedKey struct{}

// withCatalogPriced returns ctx carrying fn for dropUnpricedChainSteps; a nil
// fn leaves ctx unchanged, so nothing is dropped.
func withCatalogPriced(ctx context.Context, fn func(provider, model string) bool) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, catalogPricedKey{}, fn)
}

func catalogPricedFrom(ctx context.Context) func(provider, model string) bool {
	fn, _ := ctx.Value(catalogPricedKey{}).(func(provider, model string) bool)
	return fn
}

// unpricedGuard returns the catalog check routing applies to the request in
// ctx, or nil to drop nothing. Token-package keys debit token usage rather
// than the chain price, so a missing price never makes their route
// unbillable; if their state cannot be read the guard stays on.
func (s *Server) unpricedGuard(ctx context.Context) func(provider, model string) bool {
	if s.catalogPriced == nil {
		return nil
	}
	if key, ok := authedKey(ctx); ok && s.db != nil {
		if st, err := s.tokenKeyState(ctx, key); err == nil && st.isToken {
			return nil
		}
	}
	return s.catalogPriced
}

// dropUnpricedChainSteps drops the steps of a market-priced chain that would
// bill nothing: slugless, non-static, non-image steps of a chain whose row
// the market sync never priced (0/0, e.g. its first sync failed), for a
// model the meter's catalog cannot price either (catalogPriced false). The
// meter would bill such a step from the catalog and, with no entry, charge
// nothing. A nil catalogPriced, a nil cache (no market wired) or a chain
// without market slugs leaves the steps unchanged.
func dropUnpricedChainSteps(steps []dispatch.Target, c store.Chain, cache *market.SnapshotCache, catalogPriced func(provider, model string) bool) []dispatch.Target {
	if catalogPriced == nil || cache == nil || len(c.MarketSlugs) == 0 || c.InputPerM > 0 || c.OutputPerM > 0 {
		return steps
	}
	out := steps[:0:0]
	for _, t := range steps {
		if t.MarketSlug == "" && !isStaticStep(t) && !isImageStep(t) && !catalogPriced(t.Provider, t.Model) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// canonicalSlug returns a surplus-trusted@ or surplus-any@<provider>:<model>
// slug with its provider lowercased and its kind kept, the form the snapshot cache keys quotes by, so a step
// stored with a mixed-case provider still finds its quote. Other slugs pass
// through unchanged.
func canonicalSlug(slug string) string {
	if kind, provider, model, ok := market.ParsePinnedSlug(slug); ok {
		return market.PinnedSlug(kind, provider, model)
	}
	return slug
}

// liveFastProviders drops the providers h has set aside for model from the
// allow-list and the attempt order alike.
func liveFastProviders(h *market.FastHealth, model string, providers, order []string) ([]string, []string) {
	return narrowFastProviders(h.Filter(model, providers), providers, order)
}

// peekFastProviders is liveFastProviders without side effects, for displays.
func peekFastProviders(h *market.FastHealth, model string, providers, order []string) ([]string, []string) {
	return narrowFastProviders(h.Peek(model, providers), providers, order)
}

func narrowFastProviders(kept, providers, order []string) ([]string, []string) {
	if len(kept) == len(providers) {
		return providers, order
	}
	keep := make(map[string]bool, len(kept))
	for _, p := range kept {
		keep[p] = true
	}
	var liveOrder []string
	for _, p := range order {
		if keep[p] {
			liveOrder = append(liveOrder, p)
		}
	}
	return kept, liveOrder
}

// badModelError signals a model string that cannot be routed. status is the
// HTTP status to answer with; zero means 400 (an unknown model is a client
// error).
type badModelError struct {
	msg    string
	status int
	// noProvider marks the 422 for a model with no provider this key may
	// use, so the console does not blame the discount floor.
	noProvider bool
	// fallbackUnpriced marks the 503 for a route left with only a fallback
	// that has no price, so the console names the missing price.
	fallbackUnpriced bool
}

func (e badModelError) Error() string { return e.msg }

// HTTPStatus is the response status for this error.
func (e badModelError) HTTPStatus() int {
	if e.status == 0 {
		return http.StatusBadRequest
	}
	return e.status
}

func errBadModel(msg string) error { return badModelError{msg: msg} }

// errUnknownModel is the answer for a model string nothing can route.
func errUnknownModel(model string) error {
	return errBadModel("model must be 'provider/model', a chain name, or an alias: " + model)
}

// errSoldOut reports a chain whose every market-bound step has no live quote
// (e.g. no trusted Surplus offer clears the price floor). It is temporary, so
// it answers 503 rather than blaming the client.
func errSoldOut(name string) error {
	return badModelError{
		msg:    "model " + name + " is sold out: no offer currently meets its price floor, try again later",
		status: http.StatusServiceUnavailable,
	}
}

// errChainDisabled reports a chain the operator took off sale. Callers see
// the same sold-out answer as a market sell-out.
func errChainDisabled(name string) error {
	return badModelError{
		msg:    "model " + name + " is sold out, try again later",
		status: http.StatusServiceUnavailable,
	}
}

func errChainMaintenance(name string) error {
	return badModelError{
		msg:    "model " + name + " is temporarily disabled for maintenance, try again later",
		status: http.StatusServiceUnavailable,
	}
}

// healthLatencyReader adapts the account-health store into a LatencyReader by
// averaging background probe latency across a tenant's accounts for each
// provider/model pair. It reads the health rows once per call, so ordering a
// chain costs a single query regardless of step count.
type healthLatencyReader struct{ health *store.HealthRepo }

func (h healthLatencyReader) AvgLatencyMS(ctx context.Context, tenantID string, targets []dispatch.Target) map[string]int {
	out := make(map[string]int)
	if h.health == nil || len(targets) == 0 {
		return out
	}
	rows, err := h.health.List(ctx, tenantID)
	if err != nil {
		return out
	}
	want := make(map[string]bool, len(targets))
	for _, t := range targets {
		want[t.Provider+"/"+t.Model] = true
	}
	type agg struct{ sum, n int }
	sums := make(map[string]*agg)
	for _, row := range rows {
		k := row.Provider + "/" + row.Model
		if !want[k] || row.LatencyMS <= 0 {
			continue
		}
		a := sums[k]
		if a == nil {
			a = &agg{}
			sums[k] = a
		}
		a.sum += row.LatencyMS
		a.n++
	}
	for k, a := range sums {
		if a.n > 0 {
			out[k] = a.sum / a.n
		}
	}
	return out
}

// latencyReader returns the LatencyReader used by the latency chain strategy.
func (s *Server) latencyReader() LatencyReader { return healthLatencyReader{health: s.health} }
