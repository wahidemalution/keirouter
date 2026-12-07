package app

import (
	"context"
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
