package app

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

const deadlineBook = `{"offers":[
 {"provider_id":"zai","price_input_per_1m":900000,"price_output_per_1m":1800000,"available":true,"healthy":true,"trusted":true}
]}`

// deadlineSyncApp binds glm through a surplus-trusted chain and a
// surplus-fast chain, against a Surplus whose speed lookup takes perfDelay.
func deadlineSyncApp(t *testing.T, perfDelay time.Duration) *App {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/markets":
			_, _ = w.Write([]byte(`{"markets":[]}`))
		case r.URL.Path == "/markets/glm":
			_, _ = w.Write([]byte(deadlineBook))
		case strings.HasPrefix(r.URL.Path, "/analytics/performance/"):
			select {
			case <-time.After(perfDelay):
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	db := newSyncTestDB(t)
	ctx := context.Background()
	for _, slug := range []string{"surplus-trusted:glm", "surplus-fast:glm"} {
		id := strings.ReplaceAll(strings.ReplaceAll(slug, ":", "-"), "surplus-", "")
		c := store.Chain{
			ID: id, TenantID: store.DefaultTenantID, Name: id, Strategy: "priority",
			MarketSlugs: []string{slug},
			Steps:       []store.ChainStep{{ID: id + "-s", ChainID: id, Provider: "custom-openai-surplus", Model: "glm", MarketSlug: slug}},
		}
		if err := db.Chains().Create(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	a := newSyncTestApp(t, db)
	a.surplusURL = srv.URL + "/markets"
	return a
}

func withSyncDeadline(t *testing.T, d time.Duration) {
	t.Helper()
	old := marketSyncDeadline
	marketSyncDeadline = d
	t.Cleanup(func() { marketSyncDeadline = old })
}

// A slow speed lookup that still finishes within the deadline installs the
// snapshot, stamped with the sync's start.
func TestMarketSyncSlowSpeedLookupWithinDeadline(t *testing.T) {
	withSyncDeadline(t, 5*time.Second)
	a := deadlineSyncApp(t, 300*time.Millisecond)
	before := time.Now()
	if _, err := a.syncChainMarketPrices(context.Background()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if _, ok := a.MarketCache().Lookup("surplus-trusted:glm"); !ok {
		t.Fatal("trusted slug missing after a sync within its deadline")
	}
	if a.MarketCache().Stale() {
		t.Fatal("a snapshot from a sync within its deadline must not be stale")
	}
	if time.Since(before) < 300*time.Millisecond {
		t.Fatal("speed lookup did not run")
	}
}

// A sync that overruns its deadline fails and keeps the previous snapshot,
// which then ages out on its own.
func TestMarketSyncOverrunKeepsOldSnapshot(t *testing.T) {
	withSyncDeadline(t, 200*time.Millisecond)
	a := deadlineSyncApp(t, 2*time.Second)
	old := market.TrustedQuote{Found: true, BestIn: 5, BestOut: 6, Providers: []string{"old"}}.Model("glm")
	oldAt := time.Now().Add(-time.Minute)
	a.MarketCache().ReplaceAt([]market.Model{old}, oldAt)
	if _, err := a.syncChainMarketPrices(context.Background()); err == nil {
		t.Fatal("an overrun sync must fail")
	}
	m, ok := a.MarketCache().Lookup("surplus-trusted:glm")
	if !ok || m.MinAskIn != 5 || len(m.Providers) != 1 || m.Providers[0] != "old" {
		t.Fatalf("snapshot = %+v (found %v), want the old one kept", m, ok)
	}
}

// marginSyncApp prices chain "m" from surplus:glm with the safety margin on.
// The best-ask list answers at once; the order book the margin needs takes
// bookDelay. The chain row starts at 9/9.
func marginSyncApp(t *testing.T, bookDelay time.Duration) (*App, *store.DB) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/markets":
			_, _ = w.Write([]byte(`{"markets":[{"model":"glm","best_input_per_1m":1000000,"best_output_per_1m":2000000}]}`))
		case "/markets/glm":
			select {
			case <-time.After(bookDelay):
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte(`{"offers":[
 {"price_input_per_1m":1000000,"price_output_per_1m":2000000,"available":true},
 {"price_input_per_1m":2000000,"price_output_per_1m":4000000,"available":true}
]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	db := newSyncTestDB(t)
	ctx := context.Background()
	c := store.Chain{
		ID: "m", TenantID: store.DefaultTenantID, Name: "m", Strategy: "priority",
		MarketSlugs: []string{"surplus:glm"}, InputPerM: 9, OutputPerM: 9,
		Steps: []store.ChainStep{{ID: "m-s", ChainID: "m", Provider: "custom-openai-surplus", Model: "glm"}},
	}
	if err := db.Chains().Create(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := market.SaveSettings(ctx, db.Settings().Set, market.Settings{
		RefreshIntervalSeconds: 2, MarkupPercent: 10, SafetyMarginEnabled: true, SafetyMarginPercent: 10,
	}); err != nil {
		t.Fatal(err)
	}
	a := newSyncTestApp(t, db)
	a.surplusURL = srv.URL + "/markets"
	return a, db
}

// With time to fetch the book, the price is floored at the failover ask
// plus the safety margin: max(1×1.1, 2×1.1) in, max(2×1.1, 4×1.1) out.
func TestMarketSyncAppliesSafetyMargin(t *testing.T) {
	withSyncDeadline(t, 5*time.Second)
	a, db := marginSyncApp(t, 0)
	if _, err := a.syncChainMarketPrices(context.Background()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	got, err := db.Chains().Get(context.Background(), "m")
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(got.InputPerM-2.2) > 1e-9 || math.Abs(got.OutputPerM-4.4) > 1e-9 {
		t.Fatalf("price = (%v,%v), want the margined (2.2,4.4)", got.InputPerM, got.OutputPerM)
	}
}

// When the sync deadline cuts the margin's book fetch, the chain keeps its
// stored price rather than take one without the margin, and the sync
// reports it.
func TestMarketSyncKeepsPriceWhenMarginCutByDeadline(t *testing.T) {
	withSyncDeadline(t, 300*time.Millisecond)
	a, db := marginSyncApp(t, 2*time.Second)
	_, err := a.syncChainMarketPrices(context.Background())
	if err == nil {
		t.Fatal("a sync that could not apply the margin must report it")
	}
	got, gerr := db.Chains().Get(context.Background(), "m")
	if gerr != nil {
		t.Fatal(gerr)
	}
	if got.InputPerM != 9 || got.OutputPerM != 9 {
		t.Fatalf("price = (%v,%v), want the stored (9,9) kept", got.InputPerM, got.OutputPerM)
	}
	if _, ok := a.MarketCache().Rate("surplus:glm"); !ok {
		t.Fatal("the snapshot itself was fetched in time and must be installed")
	}
}
