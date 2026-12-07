package market

import (
	"sync"
	"time"
)

// SnapshotCache holds the latest market snapshot in memory. Replace swaps the
// whole map atomically so readers never observe a partially built snapshot.
type SnapshotCache struct {
	mu      sync.RWMutex
	bySlug  map[string]Model
	fetched time.Time
	fast    *FastHealth
	skips   *SlugSkips
	// labels maps a Surplus provider id to its display label.
	labels map[string]string
	// refresh is the configured market refresh interval; zero means the
	// default from DefaultSettings.
	refresh time.Duration
	// dataAt is when the fetch behind the current snapshot started.
	dataAt time.Time
}

func NewSnapshotCache() *SnapshotCache {
	return &SnapshotCache{bySlug: map[string]Model{}, fast: NewFastHealth(), skips: &SlugSkips{}}
}

// FastHealth returns the live surplus-fast provider tracker, or nil.
func (c *SnapshotCache) FastHealth() *FastHealth {
	if c == nil {
		return nil
	}
	return c.fast
}

// Skips returns the out-of-stock slug list, or nil. Replace clears it.
func (c *SnapshotCache) Skips() *SlugSkips {
	if c == nil {
		return nil
	}
	return c.skips
}

// Replace installs a new snapshot and clears the out-of-stock slug list. Its
// data counts as fetched now; a sync passes its start time to ReplaceAt.
func (c *SnapshotCache) Replace(models []Model) {
	c.ReplaceAt(models, time.Now())
}

// ReplaceAt is Replace for a snapshot whose fetch started at at.
// UntrustedStale measures from at, so a slow sync's data does not look
// fresher than it is.
func (c *SnapshotCache) ReplaceAt(models []Model, at time.Time) {
	next := make(map[string]Model, len(models))
	for _, m := range models {
		next[m.Slug] = m
	}
	c.mu.Lock()
	c.bySlug = next
	c.fetched = time.Now()
	c.dataAt = at
	c.mu.Unlock()
	c.skips.Reset()
}

// Rate returns the raw market ask for slug. ok is false when the slug is absent
// or its asks are not strictly positive finite values.
func (c *SnapshotCache) Rate(slug string) (Rate, bool) {
	c.mu.RLock()
	m, ok := c.bySlug[slug]
	c.mu.RUnlock()
	if !ok || m.MinAskIn <= 0 || m.MinAskOut <= 0 {
		return Rate{}, false
	}
	if !validRate(m.MinAskIn) || !validRate(m.MinAskOut) {
		return Rate{}, false
	}
	reasoning := m.Reasoning
	if !validRate(reasoning) {
		reasoning = 0
	}
	return Rate{InputPerM: m.MinAskIn, OutputPerM: m.MinAskOut, ReasoningPerM: reasoning}, true
}

// Age reports time since the last successful Replace. A never-populated cache
// returns a very large duration so callers can treat it as stale.
func (c *SnapshotCache) Age() time.Duration {
	c.mu.RLock()
	f := c.fetched
	c.mu.RUnlock()
	if f.IsZero() {
		return time.Duration(1<<62 - 1)
	}
	return time.Since(f)
}

// SetRefreshInterval records the configured market refresh interval, which
// UntrustedStale measures the snapshot's age against.
func (c *SnapshotCache) SetRefreshInterval(d time.Duration) {
	c.mu.Lock()
	c.refresh = d
	c.mu.Unlock()
}

// UntrustedStale reports whether the snapshot is too old to route a
// surplus-untrusted step: its fetch started more than StaleThreshold ago, or
// it was never filled. A seller can turn trusted between refreshes, and an
// old untrusted allow-list would then still name it.
func (c *SnapshotCache) UntrustedStale() bool {
	if c == nil {
		return true
	}
	c.mu.RLock()
	refresh, at := c.refresh, c.dataAt
	c.mu.RUnlock()
	if at.IsZero() {
		return true
	}
	if refresh <= 0 {
		refresh = time.Duration(DefaultSettings().RefreshIntervalSeconds) * time.Second
	}
	return time.Since(at) > StaleThreshold(refresh)
}

const (
	// MaxSurplusBooksPerSync bounds the distinct order books one sync fetches.
	MaxSurplusBooksPerSync = 50
	// SurplusBookFetchConcurrency is how many order books a sync fetches at once.
	SurplusBookFetchConcurrency = 8
	// syncAllowance is the longest the order-book phase of a sync can take:
	// every wave of fetches hitting its timeout.
	syncAllowance = (MaxSurplusBooksPerSync + SurplusBookFetchConcurrency - 1) / SurplusBookFetchConcurrency * detailFetchTimeout
	// staleIntervalFloor keeps a short refresh interval from shrinking the
	// threshold below two slow syncs back to back.
	staleIntervalFloor = 30 * time.Second
)

// StaleThreshold is the snapshot age, counted from the start of its fetch,
// past which UntrustedStale reports true: twice the refresh interval (at
// least staleIntervalFloor) plus syncAllowance. Syncs run back to back, so
// just before a new snapshot lands its predecessor's data is one interval (or
// one sync, if longer) plus one sync old; with syncs bounded by syncAllowance
// this stays under the threshold, while a run of failed syncs still trips it.
func StaleThreshold(refresh time.Duration) time.Duration {
	return 2*max(refresh, staleIntervalFloor) + syncAllowance
}

// Lookup returns the full snapshot model for slug, including source-specific
// fields (failover cap, discount ceiling) that Rate does not expose.
func (c *SnapshotCache) Lookup(slug string) (Model, bool) {
	c.mu.RLock()
	m, ok := c.bySlug[slug]
	c.mu.RUnlock()
	return m, ok
}

// FetchedAt is when the current snapshot was installed; zero before the first.
func (c *SnapshotCache) FetchedAt() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.fetched
}

// Models returns the snapshot entries for slugs, skipping absent ones.
func (c *SnapshotCache) Models(slugs []string) []Model {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Model, 0, len(slugs))
	for _, slug := range slugs {
		if m, ok := c.bySlug[slug]; ok {
			out = append(out, m)
		}
	}
	return out
}
