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

// ReplaceAt is Replace for a snapshot whose fetch started at at. Stale
// measures from at, so a slow sync's data does not look fresher than it is.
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
// Stale measures the snapshot's age against.
func (c *SnapshotCache) SetRefreshInterval(d time.Duration) {
	c.mu.Lock()
	c.refresh = d
	c.mu.Unlock()
}

// Stale reports whether the snapshot is too old to route a surplus-trusted
// step: its fetch started more than StaleThreshold ago, or it was never
// filled. A trusted seller can start selling untrusted offers between
// refreshes, and an old allow-list would still name it.
func (c *SnapshotCache) Stale() bool {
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

// UntrustedStale reports whether the snapshot is too old to route a
// surplus-untrusted step. It is Stale: a seller can turn trusted between
// refreshes, so both trust modes share one guard and one threshold.
func (c *SnapshotCache) UntrustedStale() bool {
	return c.Stale()
}

const (
	// MaxSurplusBooksPerSync bounds the distinct order books one sync fetches.
	MaxSurplusBooksPerSync = 50
	// SurplusBookFetchConcurrency is how many order books, surplus-fast speed
	// lookups or safety-margin books a sync fetches at once.
	SurplusBookFetchConcurrency = 8
	// SurplusPerformanceTimeout is the client timeout of one speed lookup.
	SurplusPerformanceTimeout = 15 * time.Second
	// syncWaves is how many rounds of fetches each phase takes at most: the
	// books, the speed lookups (fast bindings are deduplicated per model, so
	// one per book) and the safety-margin books (also capped at
	// MaxSurplusBooksPerSync).
	syncWaves = (MaxSurplusBooksPerSync + SurplusBookFetchConcurrency - 1) / SurplusBookFetchConcurrency
	// syncSlack covers the database reads and parsing around the fetches.
	syncSlack = 15 * time.Second
	// SyncDeadline bounds every network fetch of one market sync, from its
	// first fetch through the safety-margin enrichment (local chain-price
	// writes after it are not cut). It is at least the worst successful sync:
	// every wave of books, then of speed lookups, then of safety-margin books
	// hitting its timeout (the feeds run alongside, under 15 s). A sync whose
	// fetch phase overruns it fails and the previous snapshot stays until it
	// goes stale; a chain whose margin it cut keeps its stored price.
	SyncDeadline = 2*syncWaves*detailFetchTimeout + syncWaves*SurplusPerformanceTimeout + syncSlack
	// staleIntervalFloor keeps a short refresh interval from shrinking the
	// threshold below the scheduler's own jitter.
	staleIntervalFloor = 30 * time.Second
)

// StaleThreshold is the snapshot age, counted from the start of its fetch,
// past which Stale reports true:
// max(interval, SyncDeadline) + SyncDeadline + max(interval, 30 s).
// Syncs run back to back, each within SyncDeadline, so the next one starts at
// most max(interval, SyncDeadline) plus a 1 s tick after this one did, and
// lands at most SyncDeadline later; the last term covers the tick with room
// to spare. A sync that finishes within its deadline therefore never lets a
// snapshot go stale, while one that fails leaves it to age out.
func StaleThreshold(refresh time.Duration) time.Duration {
	return max(refresh, SyncDeadline) + SyncDeadline + max(refresh, staleIntervalFloor)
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
