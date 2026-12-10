package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	// SurplusTrustedPrefix keys Surplus models priced only from offers that are
	// trusted, available and healthy in the per-model order book. Requests
	// routed through such a slug are billed from the upstream's actual cost
	// (usage.buyer_cost_micro), not from the displayed rate.
	SurplusTrustedPrefix = "surplus-trusted:"
	// SurplusUntrustedPrefix keys Surplus models priced and routed only from
	// untrusted, available and healthy offers. Billing works as for
	// SurplusTrustedPrefix.
	SurplusUntrustedPrefix = "surplus-untrusted:"
	// SurplusAnyPrefix keys Surplus models priced and routed from every
	// available and healthy offer of the book, trusted or not, from any
	// provider. Billing works as for SurplusTrustedPrefix.
	SurplusAnyPrefix = "surplus-any:"
	// DefaultSurplusFallbackDepth is how many distinct price levels Surplus may
	// fail over across before the X-Min-Discount ceiling refuses the request.
	DefaultSurplusFallbackDepth = 3
	// ceilingMarginPct is how many points the X-Min-Discount ceiling sits
	// below the deepest allowed level's own discount. Surplus gates on an
	// estimated cost (rounded to whole microdollars, plus buffers), which reads
	// lower than the book discount on small requests; a ceiling set exactly at
	// the book discount would refuse offers it is meant to admit.
	ceilingMarginPct = 2
)

// TrustMode selects the offers a quote may use by their trusted flag.
type TrustMode int

const (
	// TrustedOnly keeps trusted offers (surplus-trusted).
	TrustedOnly TrustMode = iota
	// AnyTrust keeps trusted and untrusted offers (surplus-any: and
	// surplus-any@).
	AnyTrust
	// UntrustedOnly keeps untrusted offers of providers that sell no trusted
	// offer anywhere in the book (surplus-untrusted). The allow-list names
	// providers, not offers, so a provider selling both could be served on
	// its trusted offer.
	UntrustedOnly
)

// TrustedQuote is the trusted-only view of one Surplus order book, in USD/M.
type TrustedQuote struct {
	Found bool
	// BestIn/BestOut is the cheapest trusted+available+healthy ask: the rate
	// shown to users.
	BestIn, BestOut float64
	// MinDiscountPct is the X-Min-Discount ceiling covering the first `depth`
	// distinct price levels. Zero means no list price was published, so no
	// ceiling can be proven and the header is not sent.
	MinDiscountPct int
	// CapIn/CapOut is the most Surplus can charge under MinDiscountPct (or the
	// deepest allowed level's own price when no list price is known). It is the
	// fallback bill when a response carries no buyer_cost_micro.
	CapIn, CapOut float64
	// FloorCapIn/FloorCapOut is the most a /min{N} provider floor alone lets
	// Surplus charge (list × (1-N/100)); zero when no floor applies. It bounds
	// the fallback bill when no X-Min-Discount ceiling is sent.
	FloorCapIn, FloorCapOut float64
	// Providers is the sorted allow-list of provider ids behind the eligible
	// offers. It is sent upstream as the body field `provider`, so Surplus
	// cannot route the request outside the offers the quote was built from.
	Providers []string
	Eligible  int
	// BestDiscountPct is the deepest discount below list of any eligible
	// offer, each taken on its better-discounted rate and floored to whole
	// percent (0..100). Offers without a list price count for nothing; zero
	// when none has one.
	BestDiscountPct int
	// Offers is every eligible ask, cheapest first, for display only.
	Offers []OfferPrice
}

// OfferPrice is one raw order-book ask in USD/M, before markup.
type OfferPrice struct {
	In, Out float64
}

// Model converts the quote into a snapshot model keyed surplus-trusted:<name>.
func (q TrustedQuote) Model(name string) Model {
	return q.model(SurplusTrustedPrefix + name)
}

// UntrustedModel converts the quote into a snapshot model keyed
// surplus-untrusted:<name>.
func (q TrustedQuote) UntrustedModel(name string) Model {
	return q.model(SurplusUntrustedPrefix + name)
}

// AnyModel converts the quote into a snapshot model keyed surplus-any:<name>.
func (q TrustedQuote) AnyModel(name string) Model {
	return q.model(SurplusAnyPrefix + name)
}

// ProviderModel converts the quote into a snapshot model keyed
// surplus-trusted@<provider>:<name>, with the provider lowercased so the key
// matches the canonical slug.
func (q TrustedQuote) ProviderModel(provider, name string) Model {
	return q.PinnedModel(PinTrusted, provider, name)
}

// PinnedModel converts the quote into a snapshot model keyed by PinnedSlug,
// with the provider lowercased so the key matches the canonical slug.
func (q TrustedQuote) PinnedModel(kind PinKind, provider, name string) Model {
	return q.model(PinnedSlug(kind, strings.ToLower(provider), name))
}

func (q TrustedQuote) model(slug string) Model {
	return Model{
		Slug:            slug,
		MinAskIn:        q.BestIn,
		MinAskOut:       q.BestOut,
		FailoverIn:      q.CapIn,
		FailoverOut:     q.CapOut,
		MinDiscountPct:  q.MinDiscountPct,
		Providers:       q.Providers,
		BestDiscountPct: q.BestDiscountPct,
		Offers:          q.Offers,
	}
}

type trustedBookEnvelope struct {
	Offers []struct {
		ProviderID string `json:"provider_id"`
		// Provider is a display label only; raw so a malformed one cannot fail
		// the whole book that billing decodes.
		Provider json.RawMessage `json:"provider"`
		// Trusted is nil when the book omits the flag or sends null: unknown
		// trust, which only AnyTrust accepts.
		Trusted           *bool    `json:"trusted"`
		Available         bool     `json:"available"`
		Healthy           bool     `json:"healthy"`
		PriceInputPer1M   *float64 `json:"price_input_per_1m"`
		PriceOutputPer1M  *float64 `json:"price_output_per_1m"`
		DirectInputPer1M  *float64 `json:"direct_input_per_1m"`
		DirectOutputPer1M *float64 `json:"direct_output_per_1m"`
	} `json:"offers"`
}

// TrustedOffer is one order-book offer that routing may use, in USD/M.
// DirectIn/DirectOut are zero when the book publishes no list price.
type TrustedOffer struct {
	ProviderID, Provider         string
	In, Out, DirectIn, DirectOut float64
}

// EligibleTrustedOffers decodes GET /api/markets/:model and returns, in book
// order, the offers with trusted, available and healthy all true, a valid
// price and a non-blocked provider. floorPct > 0 is the provider's /min{N}
// floor: offers that cannot prove at least that discount below list on both
// rates are dropped, as Surplus would skip them.
func EligibleTrustedOffers(r io.Reader, floorPct int, blocked []string) ([]TrustedOffer, error) {
	return eligibleTrustedOffers(r, floorPct, blocked, "", TrustedOnly)
}

// eligibleTrustedOffers is EligibleTrustedOffers narrowed to one provider id
// (case-insensitive) when provider is non-empty, keeping the offers mode
// admits.
func eligibleTrustedOffers(r io.Reader, floorPct int, blocked []string, provider string, mode TrustMode) ([]TrustedOffer, error) {
	var body trustedBookEnvelope
	if err := json.NewDecoder(r).Decode(&body); err != nil {
		return nil, err
	}
	var offers []TrustedOffer
	skip := providerSet(blocked)
	if mode == UntrustedOnly {
		// Any trusted offer, even one unavailable now, rules its provider out.
		// So does an offer of unknown trust, which may be a trusted seller.
		for _, o := range body.Offers {
			if id := strings.TrimSpace(o.ProviderID); (o.Trusted == nil || *o.Trusted) && id != "" {
				skip[strings.ToLower(id)] = true
			}
		}
	}
	for _, o := range body.Offers {
		// Trimmed so a padded id matches its trusted offers and blocked entry.
		o.ProviderID = strings.TrimSpace(o.ProviderID)
		if !mode.admits(o.Trusted) || !o.Available || !o.Healthy || o.ProviderID == "" || skip[strings.ToLower(o.ProviderID)] {
			continue
		}
		if provider != "" && !strings.EqualFold(o.ProviderID, strings.TrimSpace(provider)) {
			continue
		}
		if o.PriceInputPer1M == nil || o.PriceOutputPer1M == nil {
			continue
		}
		var label string
		if json.Unmarshal(o.Provider, &label) != nil {
			label = ""
		}
		a := TrustedOffer{ProviderID: o.ProviderID, Provider: label, In: *o.PriceInputPer1M / surplusUnitScale, Out: *o.PriceOutputPer1M / surplusUnitScale}
		if !validRate(a.In) || !validRate(a.Out) || a.Out <= 0 {
			continue
		}
		if o.DirectInputPer1M != nil && o.DirectOutputPer1M != nil {
			a.DirectIn = *o.DirectInputPer1M / surplusUnitScale
			a.DirectOut = *o.DirectOutputPer1M / surplusUnitScale
		}
		if floorPct > 0 && !meetsFloor(a.In, a.Out, a.DirectIn, a.DirectOut, floorPct) {
			continue
		}
		offers = append(offers, a)
	}
	return offers, nil
}

func (m TrustMode) admits(trusted *bool) bool {
	switch m {
	case AnyTrust:
		return true
	case UntrustedOnly:
		return trusted != nil && !*trusted
	default:
		return trusted != nil && *trusted
	}
}

// ParseSurplusTrustedBook reads GET /api/markets/:model and quotes only the
// offers EligibleTrustedOffers keeps. depth (>=1) is how many distinct price
// levels the ceiling admits; fewer levels use the deepest. floorPct and
// blocked are passed through to the filter.
func ParseSurplusTrustedBook(r io.Reader, depth, floorPct int, blocked []string) (TrustedQuote, error) {
	return ParseSurplusTrustedBookFor(r, depth, floorPct, blocked, "", TrustedOnly)
}

// ParseSurplusTrustedBookFor is ParseSurplusTrustedBook restricted to one
// Surplus provider (case-insensitive). The ceiling, caps and allow-list are
// computed from that provider's offers alone, so a pinned request is never
// billed against another provider's cheaper rate. An empty provider quotes the
// whole book. mode picks the offers by trust: TrustedOnly for surplus-trusted,
// AnyTrust for surplus-any, UntrustedOnly for surplus-untrusted.
func ParseSurplusTrustedBookFor(r io.Reader, depth, floorPct int, blocked []string, provider string, mode TrustMode) (TrustedQuote, error) {
	offers, err := eligibleTrustedOffers(r, floorPct, blocked, provider, mode)
	if err != nil {
		return TrustedQuote{}, err
	}
	if depth < 1 {
		depth = 1
	}
	type ask struct{ in, out, directIn, directOut float64 }
	var asks []ask
	providers := map[string]bool{}
	for _, o := range offers {
		asks = append(asks, ask{in: o.In, out: o.Out, directIn: o.DirectIn, directOut: o.DirectOut})
		providers[o.ProviderID] = true
	}
	if len(asks) == 0 {
		return TrustedQuote{}, nil
	}
	sort.Slice(asks, func(i, j int) bool {
		si, sj := asks[i].in+asks[i].out, asks[j].in+asks[j].out
		if si != sj {
			return si < sj
		}
		return asks[i].out < asks[j].out
	})
	// Walk distinct price levels; the level-th one bounds the ceiling.
	level := asks[0]
	levels := 1
	for _, a := range asks[1:] {
		if levels >= depth {
			break
		}
		if a.in != level.in || a.out != level.out {
			level = a
			levels++
		}
	}
	q := TrustedQuote{Found: true, BestIn: asks[0].in, BestOut: asks[0].out, Eligible: len(asks), CapIn: level.in, CapOut: level.out}
	q.Offers = make([]OfferPrice, len(asks))
	for i, a := range asks {
		q.Offers[i] = OfferPrice{In: a.in, Out: a.out}
	}
	for p := range providers {
		q.Providers = append(q.Providers, p)
	}
	sort.Strings(q.Providers)
	// List prices differ per offer, so a dearer offer can sit deeper below its
	// own list than the cheapest one. The deepest discount of any eligible
	// offer bounds what Surplus could serve under X-Min-Discount, so routing
	// never drops a step one of these offers would have taken.
	for _, a := range asks {
		if a.directIn <= 0 || a.directOut <= 0 {
			continue
		}
		disc := math.Max(1-a.in/a.directIn, 1-a.out/a.directOut) * 100
		q.BestDiscountPct = max(q.BestDiscountPct, min(max(int(math.Floor(disc+1e-9)), 0), 100))
	}
	if floorPct > 0 {
		// Every eligible offer passed the floor, so list × (1-N) bounds them all;
		// the max with the deepest offer only guards float rounding.
		keep := 1 - float64(floorPct)/100
		deepest := asks[len(asks)-1]
		q.FloorCapIn = math.Max(deepest.in, deepest.directIn*keep)
		q.FloorCapOut = math.Max(deepest.out, deepest.directOut*keep)
	}
	if level.directIn > 0 && level.directOut > 0 {
		// The ceiling must admit this level on both rates, so take the smaller
		// discount and floor it. The epsilon absorbs float noise on exact
		// percentages (1-0.06)*100 = 93.999...
		disc := math.Min(1-level.in/level.directIn, 1-level.out/level.directOut) * 100
		n := int(math.Floor(disc+1e-9)) - ceilingMarginPct
		// The provider's /min{N} floor applies regardless (Surplus takes the
		// stricter of URL and header), so the ceiling never needs to go lower.
		n = max(n, floorPct)
		if n > 0 && n <= 100 {
			q.MinDiscountPct = n
			keep := 1 - float64(n)/100
			q.CapIn = math.Max(level.in, level.directIn*keep)
			q.CapOut = math.Max(level.out, level.directOut*keep)
		}
	}
	return q, nil
}

// meetsFloor reports whether an offer is at least floorPct below its list
// price on both rates. Surplus estimates the discount on the blended request
// cost, so checking each rate is stricter: an offer kept here always qualifies
// upstream. Unknown list prices cannot prove a discount and fail.
func meetsFloor(in, out, directIn, directOut float64, floorPct int) bool {
	if directIn <= 0 || directOut <= 0 {
		return false
	}
	keep := 1 - float64(floorPct)/100
	const eps = 1e-12
	return in <= directIn*keep+eps && out <= directOut*keep+eps
}

// MinDiscountFloor parses the /min{N} path segment of a Surplus base URL
// (e.g. https://api.surplusintelligence.ai/min30/v1 → 30). It follows
// Surplus's grammar: min0..min100, no leading zeros, signs or decimals.
// Zero means no floor (min0 never tightens a trusted quote).
func MinDiscountFloor(baseURL string) int {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return 0
	}
	for _, seg := range strings.Split(u.Path, "/") {
		digits, ok := strings.CutPrefix(seg, "min")
		if !ok || digits == "" || len(digits) > 3 {
			continue
		}
		if len(digits) > 1 && digits[0] == '0' {
			continue
		}
		n := 0
		valid := true
		for _, c := range digits {
			if c < '0' || c > '9' {
				valid = false
				break
			}
			n = n*10 + int(c-'0')
		}
		if valid && n <= 100 {
			return n
		}
	}
	return 0
}

// SurplusBookURL returns the per-model order-book URL under marketsURL
// (defaulting to the public feed).
func SurplusBookURL(marketsURL, model string) string {
	if marketsURL == "" {
		marketsURL = SurplusAPIURL
	}
	return strings.TrimSuffix(marketsURL, "/") + "/" + url.PathEscape(model)
}

// FetchSurplusTrustedBook downloads one model's order book and quotes its
// trusted-only offers.
func FetchSurplusTrustedBook(ctx context.Context, marketsURL, model string, depth, floorPct int, blocked []string) (TrustedQuote, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, SurplusBookURL(marketsURL, model), nil)
	if err != nil {
		return TrustedQuote{}, err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return TrustedQuote{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return TrustedQuote{}, fmt.Errorf("surplus book status %d", resp.StatusCode)
	}
	return ParseSurplusTrustedBook(resp.Body, depth, floorPct, blocked)
}
