package gateway

import (
	"context"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

const (
	detailBookTTL     = 30 * time.Second
	detailPerfTTL     = 5 * time.Minute
	detailRequestsTTL = 30 * time.Second
	// detailRetryAfter holds off a refetch after an upstream failure so an
	// outage cannot turn popups into a retry storm against Surplus.
	detailRetryAfter        = 15 * time.Second
	detailRequestsTimeout   = 5 * time.Second
	detailMaxModelLen       = 200
	detailRequestsPerMinute = 60
)

// modelDetail is the public popup payload for one market-priced chain. Every
// price in it already includes the chain's markup and safety margin.
type modelDetail struct {
	Model              string      `json:"model"`
	AsOf               *string     `json:"as_of"`
	OfficialInputPerM  *float64    `json:"official_input_per_m"`
	OfficialOutputPerM *float64    `json:"official_output_per_m"`
	Best               *detailBest `json:"best"`
	MedianDiscountPct  *int        `json:"median_discount_pct"`
	OfferCount         *int        `json:"offer_count"`
	Requests24h        int64       `json:"requests_24h"`
	Performance        *detailPerf `json:"performance"`
	// OfferTrust is "untrusted" when the offers come from a surplus-untrusted
	// slug, "any" when they come from a surplus-any: slug (trusted and
	// untrusted together); empty (omitted) for the trusted book.
	OfferTrust string `json:"offer_trust,omitempty"`
}

type detailBest struct {
	InputPerM   float64 `json:"input_per_m"`
	OutputPerM  float64 `json:"output_per_m"`
	DiscountPct *int    `json:"discount_pct"`
}

type detailPerf struct {
	AsOf   string        `json:"as_of"`
	Routes []detailRoute `json:"routes"`
}

// detailRoute is one provider row: its cheapest priced offer (markup and
// safety margin included) and its last-24h performance. Either half is nil
// when that source has nothing for the provider.
type detailRoute struct {
	Name         string   `json:"name"`
	InputPerM    *float64 `json:"input_per_m"`
	OutputPerM   *float64 `json:"output_per_m"`
	DiscountPct  *int     `json:"discount_pct"`
	P50LatencyMS *float64 `json:"p50_latency_ms"`
	P95LatencyMS *float64 `json:"p95_latency_ms"`
	TokensPerSec *float64 `json:"tokens_per_sec"`
	SuccessPct   *float64 `json:"success_pct"`
	SharePct     int      `json:"share_pct"`
}

// detailInputs is everything buildModelDetail needs, gathered by the handler.
// OffersOK/RoutesOK are false when that source has no data at all.
type detailInputs struct {
	Chain    store.Chain
	Offers   []market.TrustedOffer
	OffersOK bool
	BookAt   time.Time
	// Snapshot is the chain's trusted model from the routing snapshot; its
	// failover rates feed the safety floor the same way billing does.
	Snapshot market.Model
	Settings market.Settings
	Official *officialPrice
	Requests int64
	Routes   []market.RoutePerf
	RoutesOK bool
	PerfAt   time.Time
	// Names maps a Surplus provider id (lowercase) to the display name the
	// chain's step pinning it sets.
	Names map[string]string
	// Pinned, when non-nil, limits the Surplus rows to the providers the
	// chain's steps pin: a chain with no plain trusted slug cannot route to
	// any other seller.
	Pinned map[string]bool
	// Labels are the Surplus labels of the pinned providers, the name of a
	// pinned provider with no eligible offer right now.
	Labels map[string]string
	// PinnedPrices is each pinned provider's price from the routing snapshot,
	// the price Model Settings shows; a pinned provider absent from the order
	// book (its offers come and go within seconds) shows it instead.
	PinnedPrices map[string]detailBest
	// Extra holds the chain's non-Surplus steps (static price, inferhub),
	// already priced, one row per provider.
	Extra []detailRoute
	// Untrusted marks a popup priced from a surplus-untrusted book.
	Untrusted bool
	// EveryOffer marks a popup priced from a surplus-any: book. Its Surplus
	// sellers collapse into one row, AnyRoute, priced at the best offer:
	// Surplus picks the seller, so customers see one route, not each seller.
	EveryOffer bool
	// AnyRoute is that row's name and keirouter's own measured performance
	// for the surplus-any: step; its price cells are filled from Best.
	AnyRoute detailRoute
}

// buildModelDetail prices each eligible offer with the same rate function the
// market sync uses, then shapes the public payload.
func buildModelDetail(in detailInputs) modelDetail {
	d := modelDetail{Model: in.Chain.Name, Requests24h: in.Requests}
	switch {
	case in.Untrusted:
		d.OfferTrust = "untrusted"
	case in.EveryOffer:
		d.OfferTrust = "any"
	}
	if in.Official != nil {
		d.OfficialInputPerM, d.OfficialOutputPerM = price(in.Official.InputPerM), price(in.Official.OutputPerM)
	}
	var byProvider map[string]detailBest
	if in.OffersOK {
		asOf := in.BookAt.UTC().Format(time.RFC3339)
		d.AsOf = &asOf
		d.Best, d.MedianDiscountPct, d.OfferCount, byProvider = priceOffers(in)
	}
	if in.EveryOffer {
		return withAnyRoute(d, in)
	}
	if !in.OffersOK && !in.RoutesOK && len(in.Extra) == 0 {
		return d
	}

	// Display names for eligible providers, in book order.
	keep := make(map[string]string, len(in.Offers))
	var order []string
	for _, o := range in.Offers {
		if _, seen := keep[o.ProviderID]; seen {
			continue
		}
		id := strings.ToLower(o.ProviderID)
		if in.Pinned != nil && !in.Pinned[id] {
			continue
		}
		if custom := in.Names[id]; custom != "" {
			keep[o.ProviderID] = custom
			order = append(order, o.ProviderID)
			continue
		}
		name := o.Provider
		if name == "" {
			name = o.ProviderID
		}
		keep[o.ProviderID] = detailLabel(name)
		order = append(order, o.ProviderID)
	}
	// A provider the chain pins stays listed while it has no eligible offer:
	// its price cells stay empty, its performance still shows.
	unpriced := map[string]bool{}
	if in.Pinned != nil {
		listed := map[string]bool{}
		for id := range keep {
			listed[strings.ToLower(id)] = true
		}
		var missing []string
		for id := range in.Pinned {
			if !listed[id] {
				missing = append(missing, id)
			}
		}
		slices.Sort(missing)
		for _, id := range missing {
			name := in.Names[id]
			if name == "" {
				name = detailLabel(in.Labels[id])
			}
			if name == "" {
				name = id
			}
			keep[id] = name
			order = append(order, id)
			unpriced[id] = true
		}
	}

	routes := []detailRoute{}
	shown := map[string]bool{}
	if in.RoutesOK {
		for _, r := range market.ShareRoutes(in.Routes, keep) {
			row := detailRoute{
				Name: r.Name, P50LatencyMS: r.P50LatencyMS, P95LatencyMS: r.P95LatencyMS,
				TokensPerSec: r.TokensPerSec, SuccessPct: r.UptimePct, SharePct: r.SharePct,
			}
			withPrice(&row, byProvider, r.Provider)
			if unpriced[r.Provider] {
				withPrice(&row, in.PinnedPrices, r.Provider)
			}
			routes = append(routes, row)
			shown[r.Provider] = true
		}
	}
	// Providers selling the model without traffic in the last 24h still show
	// their price; their performance cells stay empty.
	for _, id := range order {
		if shown[id] {
			continue
		}
		if _, priced := byProvider[id]; !priced && !unpriced[id] {
			continue
		}
		row := detailRoute{Name: keep[id]}
		withPrice(&row, byProvider, id)
		if unpriced[id] {
			withPrice(&row, in.PinnedPrices, id)
		}
		routes = append(routes, row)
	}
	for _, row := range in.Extra {
		routes = append(routes, row)
		if row.InputPerM == nil || row.OutputPerM == nil {
			continue
		}
		if d.Best == nil || cheaper(*row.InputPerM, *row.OutputPerM, d.Best.InputPerM, d.Best.OutputPerM) {
			d.Best = &detailBest{InputPerM: *row.InputPerM, OutputPerM: *row.OutputPerM, DiscountPct: row.DiscountPct}
		}
	}
	sortRoutesByPrice(routes)

	perfAt := in.PerfAt
	if !in.RoutesOK {
		perfAt = in.BookAt
	}
	if perfAt.IsZero() {
		perfAt = time.Now()
	}
	d.Performance = &detailPerf{AsOf: perfAt.UTC().Format(time.RFC3339), Routes: routes}
	return d
}

// withAnyRoute finishes the popup of a surplus-any: chain: one row for every
// Surplus seller, at the best offer, then the chain's non-Surplus rows,
// cheapest first. The row is left out while the book has no priced offer.
func withAnyRoute(d modelDetail, in detailInputs) modelDetail {
	routes := []detailRoute{}
	if d.Best != nil {
		row := in.AnyRoute
		row.InputPerM, row.OutputPerM, row.DiscountPct = &d.Best.InputPerM, &d.Best.OutputPerM, d.Best.DiscountPct
		routes = append(routes, row)
	}
	for _, row := range in.Extra {
		routes = append(routes, row)
		if row.InputPerM == nil || row.OutputPerM == nil {
			continue
		}
		if d.Best == nil || cheaper(*row.InputPerM, *row.OutputPerM, d.Best.InputPerM, d.Best.OutputPerM) {
			d.Best = &detailBest{InputPerM: *row.InputPerM, OutputPerM: *row.OutputPerM, DiscountPct: row.DiscountPct}
		}
	}
	if len(routes) == 0 {
		return d
	}
	sortRoutesByPrice(routes)
	at := in.BookAt
	if at.IsZero() {
		at = time.Now()
	}
	d.Performance = &detailPerf{AsOf: at.UTC().Format(time.RFC3339), Routes: routes}
	return d
}

// sortRoutesByPrice orders rows cheapest first, rows without a price last.
// The stable sort keeps the busier route first among equal prices.
func sortRoutesByPrice(routes []detailRoute) {
	slices.SortStableFunc(routes, func(a, b detailRoute) int {
		switch {
		case a.InputPerM == nil && b.InputPerM == nil:
			return 0
		case a.InputPerM == nil:
			return 1
		case b.InputPerM == nil:
			return -1
		case cheaper(*a.InputPerM, *a.OutputPerM, *b.InputPerM, *b.OutputPerM):
			return -1
		case cheaper(*b.InputPerM, *b.OutputPerM, *a.InputPerM, *a.OutputPerM):
			return 1
		}
		return 0
	})
}

// withPrice copies provider id's cheapest priced offer onto row.
func withPrice(row *detailRoute, byProvider map[string]detailBest, id string) {
	p, ok := byProvider[id]
	if !ok {
		return
	}
	row.InputPerM, row.OutputPerM, row.DiscountPct = &p.InputPerM, &p.OutputPerM, p.DiscountPct
}

// priceOffers returns the cheapest marked-up offer, the median discount, the
// number of offers that priced, and each provider's cheapest priced offer.
// Offers the rate function rejects are skipped.
func priceOffers(in detailInputs) (*detailBest, *int, *int, map[string]detailBest) {
	markup := market.EffectiveMarkup(in.Chain.MarkupPercent, in.Settings.MarkupPercent)
	var best *detailBest
	var discounts []int
	byProvider := map[string]detailBest{}
	count := 0
	for _, o := range in.Offers {
		m := market.Model{Slug: "o", MinAskIn: o.In, MinAskOut: o.Out, FailoverIn: in.Snapshot.FailoverIn, FailoverOut: in.Snapshot.FailoverOut}
		rate, ok := market.ComputeChainRateWithSafety([]string{"o"}, []market.Model{m}, markup,
			market.CacheReadMult, market.CacheWriteMult, in.Settings.SafetyMarginEnabled, in.Settings.SafetyMarginPercent)
		if !ok {
			continue
		}
		count++
		// Rounded like the card's price so the discounts agree.
		pin, pout := *price(rate.InputPerM), *price(rate.OutputPerM)
		offer := detailBest{InputPerM: pin, OutputPerM: pout}
		if in.Official != nil {
			pct := discountPercent(pin, pout, *in.Official)
			discounts = append(discounts, pct)
			offer.DiscountPct = &pct
		}
		if best == nil || cheaper(pin, pout, best.InputPerM, best.OutputPerM) {
			best = &detailBest{InputPerM: pin, OutputPerM: pout, DiscountPct: offer.DiscountPct}
		}
		if cur, seen := byProvider[o.ProviderID]; !seen || cheaper(pin, pout, cur.InputPerM, cur.OutputPerM) {
			byProvider[o.ProviderID] = offer
		}
	}
	var median *int
	if v, ok := market.MedianPercent(discounts); ok {
		median = &v
	}
	return best, median, &count, byProvider
}

// cheaper orders by blend, then output, then input.
func cheaper(in, out, bestIn, bestOut float64) bool {
	if in+out != bestIn+bestOut {
		return in+out < bestIn+bestOut
	}
	if out != bestOut {
		return out < bestOut
	}
	return in < bestIn
}

type cachedBook struct {
	key    string // model|floor|blocked the offers were filtered under
	offers []market.TrustedOffer
	at     time.Time
}

type cachedPerf struct {
	routes []market.RoutePerf
	asOf   time.Time
	at     time.Time
}

// detailCache holds the popup's Surplus reads and request counts. It is
// separate from marketCache and s.pricing and never writes to them. Entries
// are keyed by Surplus model names (and floors) taken from chains, never from
// the query, so the maps cannot grow past the number of market chains.
type detailCache struct {
	mu    sync.Mutex
	books map[string]cachedBook // by Surplus model name|floor
	perf  map[string]cachedPerf // by Surplus model name
	reqAt time.Time
	req   map[string]int64 // chain id to requests in the last 24h
	sf    singleflight.Group
	// failed is when each fetch (singleflight key) last failed.
	failed map[string]time.Time
	now    func() time.Time // tests override it
}

// coolingDown reports whether fetch sfKey failed less than detailRetryAfter
// ago. Callers hold c.mu.
func (c *detailCache) coolingDown(sfKey string) bool {
	at, ok := c.failed[sfKey]
	return ok && c.clock().Sub(at) < detailRetryAfter
}

// noteResult records a failed fetch or clears an earlier failure. Callers
// hold c.mu.
func (c *detailCache) noteResult(sfKey string, err error) {
	if err == nil {
		delete(c.failed, sfKey)
		return
	}
	if c.failed == nil {
		c.failed = map[string]time.Time{}
	}
	c.failed[sfKey] = c.clock()
}

func (c *detailCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// book returns the cached offers for slot filtered under key, fetching when
// missing or older than detailBookTTL. On a fetch error the old entry (same
// key) is kept and returned with its old timestamp, along with the error, and
// no refetch happens for detailRetryAfter.
func (c *detailCache) book(slot, key string, fetch func() ([]market.TrustedOffer, error)) (cachedBook, bool, error) {
	sfKey := "book|" + key
	c.mu.Lock()
	e, ok := c.books[slot]
	ok = ok && e.key == key
	cooling := c.coolingDown(sfKey)
	c.mu.Unlock()
	if ok && (cooling || c.clock().Sub(e.at) < detailBookTTL) {
		return e, true, nil
	}
	if cooling {
		return cachedBook{}, false, nil
	}
	v, err, _ := c.sf.Do(sfKey, func() (any, error) {
		offers, err := fetch()
		c.mu.Lock()
		defer c.mu.Unlock()
		c.noteResult(sfKey, err)
		if err == nil {
			if c.books == nil {
				c.books = map[string]cachedBook{}
			}
			c.books[slot] = cachedBook{key: key, offers: offers, at: c.clock()}
		}
		if e, ok := c.books[slot]; ok && e.key == key {
			return e, err
		}
		return nil, err
	})
	e, ok = v.(cachedBook)
	return e, ok, err
}

// performance is book for the route performance feed, cached detailPerfTTL.
func (c *detailCache) performance(name string, fetch func() ([]market.RoutePerf, time.Time, error)) (cachedPerf, bool, error) {
	sfKey := "perf|" + name
	c.mu.Lock()
	e, ok := c.perf[name]
	cooling := c.coolingDown(sfKey)
	c.mu.Unlock()
	if ok && (cooling || c.clock().Sub(e.at) < detailPerfTTL) {
		return e, true, nil
	}
	if cooling {
		return cachedPerf{}, false, nil
	}
	v, err, _ := c.sf.Do(sfKey, func() (any, error) {
		routes, asOf, err := fetch()
		c.mu.Lock()
		defer c.mu.Unlock()
		c.noteResult(sfKey, err)
		if err == nil {
			if c.perf == nil {
				c.perf = map[string]cachedPerf{}
			}
			at := c.clock()
			if asOf.IsZero() {
				asOf = at
			}
			c.perf[name] = cachedPerf{routes: routes, asOf: asOf, at: at}
		}
		if e, ok := c.perf[name]; ok {
			return e, err
		}
		return nil, err
	})
	e, ok = v.(cachedPerf)
	return e, ok, err
}

// requests returns every chain's request count over the last 24h, refreshed
// at most every detailRequestsTTL. On a query error the old map is kept; with
// no old map the error is returned.
func (c *detailCache) requests(fetch func(since time.Time) (map[string]int64, error)) (map[string]int64, error) {
	c.mu.Lock()
	req, at := c.req, c.reqAt
	c.mu.Unlock()
	if req != nil && c.clock().Sub(at) < detailRequestsTTL {
		return req, nil
	}
	v, err, _ := c.sf.Do("req", func() (any, error) {
		now := c.clock()
		fresh, err := fetch(now.Add(-24 * time.Hour))
		c.mu.Lock()
		defer c.mu.Unlock()
		if err == nil {
			c.req, c.reqAt = fresh, now
		}
		return c.req, err
	})
	req, _ = v.(map[string]int64)
	if req != nil {
		return req, nil
	}
	return nil, err
}

// publicModelDetail serves GET /v1/public/model-detail?model=<chain name>:
// the popup data for one market-priced chain, margin included. It only reads
// chains, settings, usage and the routing snapshot; the Surplus model name in
// upstream URLs comes from the chain's own slug, never from the query.
func (s *Server) publicModelDetail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if model == "" || len(model) > detailMaxModelLen {
		writeError(w, http.StatusNotFound, "model not found")
		return
	}
	ctx := r.Context()
	chains, err := s.chains.ListByTenant(ctx, adminTenant)
	if err != nil {
		s.log.Warn("model detail: list chains failed", "err", err)
		writeError(w, http.StatusInternalServerError, "detail unavailable")
		return
	}
	idx := slices.IndexFunc(chains, func(c store.Chain) bool { return strings.EqualFold(c.Name, model) })
	if idx < 0 || chains[idx].Disabled || !chains[idx].Listed() || len(chains[idx].Steps) == 0 {
		writeError(w, http.StatusNotFound, "model not found")
		return
	}
	c := chains[idx]
	settings := market.DefaultSettings()
	if s.settings != nil {
		settings = market.LoadSettings(ctx, s.settings.Get)
	}
	_, leadStatic := s.leadStaticTarget(ctx, c)
	if _, _, ranged := s.staticChannelRange(c, settings); leadStatic && ranged {
		s.writeChannelDetail(ctx, w, c, settings)
		return
	}
	name, prefix, slug, ok := detailSurplusModel(c)
	if !ok || leadStatic {
		writeError(w, http.StatusNotFound, "no market detail")
		return
	}

	floors, err := s.detailProviderFloors(ctx)
	if err != nil {
		s.log.Warn("model detail: list custom providers failed", "err", err)
		writeError(w, http.StatusInternalServerError, "detail unavailable")
		return
	}
	// A plain trusted slug uses its own binding's floor. A chain whose
	// trusted steps all pin a provider takes the lowest floor among them, so
	// the popup lists every offer at least one step can use.
	pinned := slug != prefix+name
	floor, found := 0, false
	for _, b := range market.BindTrustedSurplus([]market.ChainRoute{detailChainRoute(c)}, prefix, floors) {
		if b.Name != name || (b.Provider != "") != pinned {
			continue
		}
		if !found || b.FloorPct < floor {
			floor, found = b.FloorPct, true
		}
	}
	// Shared fetches outlive one caller's disconnect, with their own timeout.
	fetchCtx := context.WithoutCancel(ctx)
	reqs, err := s.detail.requests(func(since time.Time) (map[string]int64, error) {
		qctx, cancel := context.WithTimeout(fetchCtx, detailRequestsTimeout)
		defer cancel()
		return s.detailRequestCounts(qctx, since)
	})
	if err != nil {
		s.log.Warn("model detail: usage query failed", "err", err)
		writeError(w, http.StatusInternalServerError, "detail unavailable")
		return
	}

	in := detailInputs{Chain: c, Settings: settings, Requests: reqs[c.ID], Untrusted: prefix == market.SurplusUntrustedPrefix, EveryOffer: prefix == market.SurplusAnyPrefix}
	if ref, ok := s.chainOfficialPrice(c); ok {
		in.Official = &ref
	}
	// Trusted offers are shown, plus every offer of a provider a step pins
	// with surplus-any@. A surplus-untrusted chain shows the untrusted offers
	// it routes to instead, and a surplus-any: chain every offer. A chain
	// without one of these slugs does not route through the book and gets no
	// price.
	trusted := prefix == market.SurplusTrustedPrefix
	untrusted := prefix == market.SurplusUntrustedPrefix
	everyOffer := prefix == market.SurplusAnyPrefix
	anyProviders := detailAnyProviders(c, name)
	if snap, ok := s.detailSnapshot(c, slug); (trusted || untrusted || everyOffer) && ok {
		blocked := slices.Clone(settings.SurplusBlockedProviders)
		slices.Sort(blocked)
		// Chains sharing a Surplus model with different floors get their own
		// slot; the blocked list only invalidates it.
		// The any-pinned providers shape the book, so they are part of the slot.
		slot := name + "|" + strconv.Itoa(floor)
		switch {
		case untrusted:
			slot += "|untrusted"
		case everyOffer:
			slot += "|all"
		case len(anyProviders) > 0:
			slot += "|any:" + strings.Join(anyProviders, ",")
		}
		key := slot + "|" + strings.Join(blocked, ",")
		book, ok, err := s.detail.book(slot, key, func() ([]market.TrustedOffer, error) {
			if untrusted {
				return market.FetchSurplusDetailUntrusted(fetchCtx, s.surplusURL, name, floor, blocked)
			}
			if everyOffer {
				return market.FetchSurplusDetailAll(fetchCtx, s.surplusURL, name, floor, blocked)
			}
			return market.FetchSurplusDetailAny(fetchCtx, s.surplusURL, name, floor, blocked, anyProviders)
		})
		if err != nil {
			s.log.Warn("model detail: order book fetch failed", "model", name, "err", err)
		}
		if ok {
			in.Offers, in.OffersOK, in.BookAt, in.Snapshot = book.offers, true, book.at, snap
		}
	}
	// A surplus-any: popup shows no per-seller rows, so it needs no Surplus
	// performance; its one row carries keirouter's own measurements.
	if everyOffer {
		in.AnyRoute = s.detailAnyRoute(ctx, c, slug)
	} else {
		perf, ok, err := s.detail.performance(name, func() ([]market.RoutePerf, time.Time, error) {
			return market.FetchSurplusPerformanceRoutes(fetchCtx, s.surplusURL, name)
		})
		if err != nil {
			s.log.Warn("model detail: performance fetch failed", "model", name, "err", err)
		}
		if ok {
			in.Routes, in.RoutesOK, in.PerfAt = perf.routes, true, perf.asOf
		}
	}

	in.Names, in.Pinned = detailStepNames(c)
	in.Labels = map[string]string{}
	for id := range in.Pinned {
		in.Labels[id] = s.marketCache.ProviderLabel(id)
	}
	in.PinnedPrices = s.detailPinnedPrices(c, market.EffectiveMarkup(c.MarkupPercent, settings.MarkupPercent), in.Official)
	in.Extra = s.detailExtraRoutes(ctx, c, market.EffectiveMarkup(c.MarkupPercent, settings.MarkupPercent), in.Official)

	w.Header().Set("Cache-Control", "public, max-age=30")
	writeJSON(w, http.StatusOK, buildModelDetail(in))
}

// writeChannelDetail answers the popup for a chain of priced channels: one
// row per channel with its customer price and discount, no market data.
func (s *Server) writeChannelDetail(ctx context.Context, w http.ResponseWriter, c store.Chain, settings market.Settings) {
	in := detailInputs{Chain: c, Settings: settings}
	if ref, ok := s.chainOfficialPrice(c); ok {
		in.Official = &ref
	}
	in.Extra = s.detailExtraRoutes(ctx, c, market.EffectiveMarkup(c.MarkupPercent, settings.MarkupPercent), in.Official)
	w.Header().Set("Cache-Control", "public, max-age=30")
	writeJSON(w, http.StatusOK, buildModelDetail(in))
}

// detailSurplusModel picks the Surplus model the popup reads: the chain's
// first surplus-any: slug, which routes to every offer a surplus-trusted:
// slug would, else its first surplus-trusted: slug, else its first
// surplus-trusted@<p>:<m> slug, else its first surplus-untrusted: slug, else
// its first surplus: slug. Both pinned forms report the surplus-trusted:
// prefix. slug is the snapshot key the popup prices from:
// the canonical per-provider slug for the @ form, prefix+name otherwise.
func detailSurplusModel(c store.Chain) (name, prefix, slug string, ok bool) {
	slugs := surplusSlugs(c)
	for _, s := range slugs {
		if n, found := strings.CutPrefix(s, market.SurplusAnyPrefix); found && n != "" {
			return n, market.SurplusAnyPrefix, s, true
		}
	}
	for _, s := range slugs {
		if n, found := strings.CutPrefix(s, market.SurplusTrustedPrefix); found && n != "" {
			return n, market.SurplusTrustedPrefix, s, true
		}
	}
	for _, s := range slugs {
		if kind, provider, n, found := market.ParsePinnedSlug(s); found {
			return n, market.SurplusTrustedPrefix, market.PinnedSlug(kind, provider, n), true
		}
	}
	for _, s := range slugs {
		if n, found := strings.CutPrefix(s, market.SurplusUntrustedPrefix); found && n != "" {
			return n, market.SurplusUntrustedPrefix, s, true
		}
	}
	for _, s := range slugs {
		if n, found := strings.CutPrefix(s, market.SurplusPrefix); found && n != "" {
			return n, market.SurplusPrefix, s, true
		}
	}
	return "", "", "", false
}

// detailAnyProviders is the sorted lowercase ids of the providers the chain
// pins with surplus-any for model, whose untrusted offers the popup lists too.
// An any step for another model routes none of this model's offers.
func detailAnyProviders(c store.Chain, model string) []string {
	set := map[string]bool{}
	for _, slug := range surplusSlugs(c) {
		if kind, provider, m, ok := market.ParsePinnedSlug(slug); ok && kind == market.PinAny && m == model {
			set[provider] = true
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// detailSnapshot returns the routing snapshot entry for slug with its
// failover rates set to the lowest positive ones across the chain's market
// slugs, as ComputeChainRateWithSafety does, so the popup floor is the billed
// floor. ok is false when slug has no live quote.
func (s *Server) detailSnapshot(c store.Chain, slug string) (market.Model, bool) {
	if s.marketCache == nil {
		return market.Model{}, false
	}
	snap, ok := s.marketCache.Lookup(slug)
	if !ok || snap.MinAskIn <= 0 || snap.MinAskOut <= 0 {
		return market.Model{}, false
	}
	failIn, failOut := math.Inf(1), math.Inf(1)
	for _, m := range s.marketCache.Models(surplusSlugs(c)) {
		if m.MinAskIn <= 0 || m.MinAskOut <= 0 {
			continue
		}
		if m.FailoverIn > 0 {
			failIn = math.Min(failIn, m.FailoverIn)
		}
		if m.FailoverOut > 0 {
			failOut = math.Min(failOut, m.FailoverOut)
		}
	}
	snap.FailoverIn, snap.FailoverOut = 0, 0
	if !math.IsInf(failIn, 1) {
		snap.FailoverIn = failIn
	}
	if !math.IsInf(failOut, 1) {
		snap.FailoverOut = failOut
	}
	return snap, true
}

// detailProviderFloors maps custom provider id to its /min{N} floor, the same
// source the market sync binds with.
func (s *Server) detailProviderFloors(ctx context.Context) (map[string]int, error) {
	floors := map[string]int{}
	if s.db == nil {
		return floors, nil
	}
	providers, err := s.db.CustomProviders().ListProviders(ctx, adminTenant)
	if err != nil {
		return nil, err
	}
	for _, p := range providers {
		floors[p.ID] = market.MinDiscountFloor(p.BaseURL)
	}
	return floors, nil
}

// detailChainRoute mirrors app.chainRoutes (internal/app/market_sync.go) for
// one chain; keep the two in step.
func detailChainRoute(c store.Chain) market.ChainRoute {
	steps := make([]market.StepRoute, len(c.Steps))
	for i, st := range c.Steps {
		steps[i] = market.StepRoute{MarketSlug: st.MarketSlug, Model: st.Model, Provider: st.Provider}
	}
	return market.ChainRoute{MarketSlugs: c.MarketSlugs, Steps: steps}
}

func (s *Server) detailRequestCounts(ctx context.Context, since time.Time) (map[string]int64, error) {
	out := map[string]int64{}
	if s.usage == nil {
		return out, nil
	}
	usage, err := s.usage.ChainUsageAccurate(ctx, adminTenant, since)
	if err != nil {
		return nil, err
	}
	for id, u := range usage {
		out[id] = u.TotalRequests
	}
	return out, nil
}

// publicModelDetailRateLimiter caps GET /v1/public/model-detail per client IP
// with its own budget, built like publicPricingRateLimiter.
func (s *Server) publicModelDetailRateLimiter(next http.Handler) http.Handler {
	limiter := newIPLimiter(detailRequestsPerMinute, time.Minute)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := s.clientIP(r)
		if !limiter.Allow(ip) {
			_, wait := limiter.Exceeded(ip)
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
			w.Header().Set("Cache-Control", "no-store")
			writeError(w, http.StatusTooManyRequests, "rate limit exceeded: at most 60 detail requests per minute")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// detailLabel shows a Surplus label the way the UI writes regions: Surplus
// separates them with an em dash, the UI with a middle dot.
func detailLabel(name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(name, " \u2014 ", " \u00b7 "), "\u2014", "\u00b7")
}

// detailStepNames returns the display names the chain's per-provider Surplus
// steps set, by lowercase provider id, and the set of pinned providers when
// every Surplus slug of the chain pins one (nil otherwise).
func detailStepNames(c store.Chain) (map[string]string, map[string]bool) {
	names := map[string]string{}
	pinned := map[string]bool{}
	plain := false
	for _, slug := range surplusSlugs(c) {
		if provider, _, ok := market.ParseProviderSlug(slug); ok {
			pinned[provider] = true
		} else {
			plain = true
		}
	}
	for _, st := range c.Steps {
		provider, _, ok := market.ParseProviderSlug(st.MarketSlug)
		if !ok || st.DisplayName == "" || names[provider] != "" {
			continue
		}
		names[provider] = portalProviderName(st.DisplayName, st.Provider)
	}
	if plain || len(pinned) == 0 {
		return names, nil
	}
	return names, pinned
}

// detailExtraRoutes prices the chain's steps that sell outside Surplus
// (static price, inferhub slug), one row per provider, the way Model Settings
// does: customer price with markup, discount against the official price, and
// the latency and speed keirouter measured over the last 24h.
func (s *Server) detailExtraRoutes(ctx context.Context, c store.Chain, markup float64, official *officialPrice) []detailRoute {
	names := s.providerNames(ctx)
	seen := map[string]bool{}
	var out []detailRoute
	for _, t := range dispatch.TargetsFromChain(c) {
		if strings.HasPrefix(strings.ToLower(t.MarketSlug), "surplus") || seen[t.RouteKey()] {
			continue
		}
		q := s.stepCustomerQuote(c, t, markup)
		if !q.available || q.in == nil || q.out == nil {
			continue
		}
		seen[t.RouteKey()] = true
		perf := s.measuredPerformance(ctx, t.Provider, t.Model)
		row := detailRoute{
			Name:         portalProviderName(s.chainStepProviderName(c, names, t), t.Provider),
			InputPerM:    q.in,
			OutputPerM:   q.out,
			P50LatencyMS: perf.P50,
			P95LatencyMS: perf.P95,
			TokensPerSec: perf.TokensPerSec,
		}
		if official != nil {
			pct := discountPercent(*q.in, *q.out, *official)
			row.DiscountPct = &pct
		}
		out = append(out, row)
	}
	return out
}

// detailAnyRoute names the one row of a surplus-any: popup after the first
// step routing through slug, its own or the chain-level slug it adopts: that
// step's portal name, else the provider's name. A name mentioning Surplus is
// cleaned as everywhere public. The row carries keirouter's measured
// performance for that step.
func (s *Server) detailAnyRoute(ctx context.Context, c store.Chain, slug string) detailRoute {
	model := strings.TrimPrefix(slug, market.SurplusAnyPrefix)
	chainLevel := slices.Contains(c.MarketSlugs, slug)
	for _, t := range dispatch.TargetsFromChain(c) {
		own := t.MarketSlug == slug
		adopted := t.MarketSlug == "" && !t.StaticPrice && chainLevel && t.Model == model
		if !own && !adopted {
			continue
		}
		name := ""
		for _, st := range c.Steps {
			if st.Provider == t.Provider && st.Model == t.Model && st.MarketSlug == t.MarketSlug && st.DisplayName != "" {
				name = st.DisplayName
				break
			}
		}
		if name == "" {
			name = s.chainStepProviderName(c, s.providerNames(ctx), t)
		}
		perf := s.measuredPerformance(ctx, t.Provider, t.Model)
		return detailRoute{
			Name:         portalProviderName(name, t.Provider),
			P50LatencyMS: perf.P50,
			P95LatencyMS: perf.P95,
			TokensPerSec: perf.TokensPerSec,
		}
	}
	return detailRoute{Name: portalProviderName("", "")}
}

// detailPinnedPrices prices each per-provider Surplus step from the routing
// snapshot exactly as Model Settings does, by lowercase provider id.
func (s *Server) detailPinnedPrices(c store.Chain, markup float64, official *officialPrice) map[string]detailBest {
	out := map[string]detailBest{}
	for _, t := range dispatch.TargetsFromChain(c) {
		provider, _, ok := market.ParseProviderSlug(t.MarketSlug)
		if !ok {
			continue
		}
		if _, seen := out[provider]; seen {
			continue
		}
		q := s.stepCustomerQuote(c, t, markup)
		if !q.available || q.in == nil || q.out == nil {
			continue
		}
		p := detailBest{InputPerM: *q.in, OutputPerM: *q.out}
		if official != nil {
			pct := discountPercent(p.InputPerM, p.OutputPerM, *official)
			p.DiscountPct = &pct
		}
		out[provider] = p
	}
	return out
}
