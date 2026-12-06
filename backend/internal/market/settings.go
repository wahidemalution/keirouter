package market

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
)

const SettingsKey = "market_pricing_settings"

type Settings struct {
	AutoRefresh            bool    `json:"auto_refresh"`
	RefreshIntervalSeconds int     `json:"refresh_interval_seconds"`
	MarkupPercent          float64 `json:"markup_percent"`
	// SafetyMarginEnabled floors the derived rate at the next-best (failover)
	// market price × (1 + SafetyMarginPercent/100), so a cheaper offer going
	// dark cannot make a chain sell below its fallback cost.
	SafetyMarginEnabled bool    `json:"safety_margin_enabled"`
	SafetyMarginPercent float64 `json:"safety_margin_percent"`
	// SurplusFallbackDepth is how many distinct price levels Surplus may fail
	// over across for surplus-trusted and surplus-untrusted slugs (sent as
	// X-Min-Discount). Zero disables the ceiling: Surplus may then fail over to
	// any offer on the slug's allow-list.
	SurplusFallbackDepth int `json:"surplus_fallback_depth"`
	// SurplusFastTolerancePct is how far above the cheapest available offer a
	// surplus-fast offer may ask and still be routed to (0 = cheapest only).
	SurplusFastTolerancePct float64 `json:"surplus_fast_tolerance_pct"`
	// SurplusBlockedProviders are Surplus provider ids (order-book
	// provider_id) left out of surplus-trusted, surplus-untrusted and
	// surplus-fast quotes. Block
	// them on the Surplus account too: this only keeps them out of the shown
	// price, the allow-list and the ceiling.
	SurplusBlockedProviders []string `json:"surplus_blocked_providers"`
	LastFetchedAt           string   `json:"last_fetched_at"`
	LastFetchError          string   `json:"last_fetch_error,omitempty"`
	LastSyncedCount         int      `json:"last_synced_count"`
}

func DefaultSettings() Settings {
	return Settings{AutoRefresh: false, RefreshIntervalSeconds: 30, MarkupPercent: 10, SafetyMarginEnabled: false, SafetyMarginPercent: 10, SurplusFallbackDepth: DefaultSurplusFallbackDepth, SurplusFastTolerancePct: DefaultSurplusFastTolerancePct, SurplusBlockedProviders: []string{}}
}

func LoadSettings(ctx context.Context, get func(context.Context, string) (string, error)) Settings {
	def := DefaultSettings()
	raw, err := get(ctx, SettingsKey)
	if err != nil || raw == "" {
		return def
	}
	s := def
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return def
	}
	if s.RefreshIntervalSeconds <= 0 {
		s.RefreshIntervalSeconds = def.RefreshIntervalSeconds
	}
	if s.MarkupPercent < 0 {
		s.MarkupPercent = def.MarkupPercent
	}
	if s.SurplusFallbackDepth < 0 {
		s.SurplusFallbackDepth = def.SurplusFallbackDepth
	}
	if s.SurplusFastTolerancePct < 0 || math.IsNaN(s.SurplusFastTolerancePct) || math.IsInf(s.SurplusFastTolerancePct, 0) {
		s.SurplusFastTolerancePct = def.SurplusFastTolerancePct
	}
	if s.SafetyMarginPercent < 0 {
		s.SafetyMarginPercent = def.SafetyMarginPercent
	}
	s.SurplusBlockedProviders = NormalizeProviderIDs(s.SurplusBlockedProviders)
	return s
}

func SaveSettings(ctx context.Context, set func(context.Context, string, string) error, s Settings) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return set(ctx, SettingsKey, string(raw))
}

// EffectiveMarkup returns a chain's markup: its own override when set and
// valid, otherwise the global setting.
func EffectiveMarkup(override *float64, global float64) float64 {
	if override == nil || *override < 0 || math.IsNaN(*override) || math.IsInf(*override, 0) {
		return global
	}
	return *override
}

// NormalizeProviderIDs trims, lowercases and dedupes provider ids, dropping
// empty ones. The result is sorted and never nil.
func NormalizeProviderIDs(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if id = strings.ToLower(strings.TrimSpace(id)); id != "" {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// providerSet indexes provider ids for blocked-provider lookups.
func providerSet(ids []string) map[string]bool {
	set := map[string]bool{}
	for _, id := range NormalizeProviderIDs(ids) {
		set[id] = true
	}
	return set
}
