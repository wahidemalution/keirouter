// Package cnyrate keeps the CNY per USD rate of custom providers whose
// balance is in CNY (new-api sites such as Wegoo) in step with the rate the
// provider credits top-ups at, read from its public /api/status.
package cnyrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mydisha/keirouter/backend/internal/connectors"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// RefreshInterval matches how often Wegoo updates its own rate.
const RefreshInterval = 6 * time.Hour

// moveThreshold is the relative change a fetched rate needs before it
// replaces the stored one, so public prices do not shift on every refresh.
const moveThreshold = 0.02

// Fetch reads data.official_price_usd_cny_rate from baseURL + /api/status.
func Fetch(ctx context.Context, hc *http.Client, baseURL string) (float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/status", nil)
	if err != nil {
		return 0, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("cny rate: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("cny rate: status %d", resp.StatusCode)
	}
	var body struct {
		Data struct {
			Rate float64 `json:"official_price_usd_cny_rate"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return 0, fmt.Errorf("cny rate: decode status: %w", err)
	}
	if body.Data.Rate <= 0 || math.IsNaN(body.Data.Rate) || math.IsInf(body.Data.Rate, 0) {
		return 0, errors.New("cny rate: official_price_usd_cny_rate missing from /api/status")
	}
	return body.Data.Rate, nil
}

// Next is the rate to store after fetching fetched while stored is in use:
// the stored rate unless it is unset or fetched moved more than 2% from it.
func Next(stored, fetched float64) float64 {
	if stored <= 0 || math.Abs(fetched-stored)/stored > moveThreshold {
		return fetched
	}
	return stored
}

// StatusBaseURL is the site the rate is read from: the cost-lookup base URL
// when set (the dashboard host), else the scheme and host of the API base URL.
func StatusBaseURL(p store.CustomProvider) string {
	if b := strings.TrimRight(strings.TrimSpace(p.CostLookupBaseURL), "/"); b != "" {
		return b
	}
	u, err := url.Parse(p.BaseURL)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// Refresher fetches the rate of every CNY provider on RefreshInterval.
type Refresher struct {
	Repo *store.CustomProviderRepo
	HTTP *http.Client
	Log  *slog.Logger
	Now  func() time.Time
}

// RefreshOne fetches p's rate, stores it under the 2% rule and updates the
// live registry. It returns p with the stored rate filled in.
func (r *Refresher) RefreshOne(ctx context.Context, p store.CustomProvider) (store.CustomProvider, error) {
	base := StatusBaseURL(p)
	if base == "" {
		return p, errors.New("cny rate: provider has no base URL to read /api/status from")
	}
	fetched, err := Fetch(ctx, r.HTTP, base)
	if err != nil {
		return p, err
	}
	now := r.Now()
	p.CNYRate = Next(p.CNYRate, fetched)
	p.CNYRateFetchedAt = &now
	if err := r.Repo.UpdateCNYRate(ctx, p.ID, p.CNYRate, now); err != nil {
		return p, err
	}
	connectors.SetCNYRate(p.ID, p.EffectiveCNYRate())
	return p, nil
}

// Start refreshes once now, then every RefreshInterval until ctx ends.
func (r *Refresher) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(RefreshInterval)
		defer ticker.Stop()
		for {
			r.refreshAll(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (r *Refresher) refreshAll(ctx context.Context) {
	providers, err := r.Repo.ListProviders(ctx, store.DefaultTenantID)
	if err != nil {
		r.Log.Warn("cny rate: list providers failed", "err", err)
		return
	}
	for _, p := range providers {
		if p.BalanceCurrency != store.BalanceCNY {
			continue
		}
		fctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if _, err := r.RefreshOne(fctx, p); err != nil {
			r.Log.Warn("cny rate: refresh failed; keeping the stored rate", "provider", p.ID, "err", err)
		}
		cancel()
	}
}
