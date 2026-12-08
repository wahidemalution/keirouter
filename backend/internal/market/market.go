package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const APIURL = "https://inferhub.dev/api/market"

// InferhubMinChargeMicro is inferhub's minimum charge per billed request
// ($0.00001), in USD micros.
const InferhubMinChargeMicro = 10.0

type Model struct {
	Slug      string  `json:"slug"`
	Family    string  `json:"family"`
	MinAskIn  float64 `json:"minAskIn"`
	MinAskOut float64 `json:"minAskOut"`
	MaxAskIn  float64 `json:"maxAskIn"`
	MaxAskOut float64 `json:"maxAskOut"`
	LastRate  float64 `json:"lastRate"`
	// CacheRead/CacheWrite are published cache rates when a source provides
	// them (Surplus). Zero means "not published": callers derive from input.
	CacheRead  float64 `json:"-"`
	CacheWrite float64 `json:"-"`
	// Reasoning is the published reasoning-output rate when a source prices
	// reasoning tokens separately (Surplus). Zero means "not published":
	// reasoning tokens bill at the output rate.
	Reasoning float64 `json:"-"`
	// FailoverIn/FailoverOut are the next-best available ask for a source whose
	// cheapest offer may go dark (Surplus). Zero means "not known": the safety
	// margin then cannot floor against them.
	FailoverIn  float64 `json:"-"`
	FailoverOut float64 `json:"-"`
	// MinDiscountPct is the X-Min-Discount ceiling for upstream-cost slugs
	// (zero = no ceiling).
	MinDiscountPct int `json:"-"`
	// Providers is the provider allow-list sent upstream so routing cannot
	// leave the offers this rate was quoted from (trusted ones for
	// surplus-trusted, untrusted ones for surplus-untrusted).
	Providers []string `json:"-"`
	// ProviderOrder is the surplus-fast preferred attempt order (fastest
	// first), sent upstream as `provider_order`.
	ProviderOrder []string `json:"-"`
	// BestDiscountPct is the deepest discount below list of any eligible offer
	// (0..100, zero = no list price). It feeds the per-key minimum-discount
	// check.
	BestDiscountPct int `json:"-"`
	// Offers is every eligible ask of a surplus-trusted quote, cheapest
	// first. Display only: routing and billing never read it.
	Offers []OfferPrice `json:"-"`
}

func ParseSnapshot(r io.Reader) ([]Model, error) {
	var body struct {
		Models []Model `json:"models"`
	}
	if err := json.NewDecoder(r).Decode(&body); err != nil {
		return nil, err
	}
	return body.Models, nil
}

// Fetch downloads the market snapshot in one request.
func Fetch(ctx context.Context, url string) ([]Model, error) {
	if url == "" {
		url = APIURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("market API status %d", resp.StatusCode)
	}
	return ParseSnapshot(resp.Body)
}
