package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// untrustedSyncBook: zai is trusted, inferhub and chutes untrusted, and
// mixed sells both kinds.
const untrustedSyncBook = `{"offers":[
 {"provider_id":"zai","price_input_per_1m":50000,"price_output_per_1m":200000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":true},
 {"provider_id":"inferhub","price_input_per_1m":100000,"price_output_per_1m":400000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"chutes","price_input_per_1m":500000,"price_output_per_1m":2000000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"mixed","price_input_per_1m":60000,"price_output_per_1m":240000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"mixed","price_input_per_1m":70000,"price_output_per_1m":280000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":true}
]}`

func syncUntrustedModels(t *testing.T, books map[string]string, chain store.Chain) map[string]market.Model {
	t.Helper()
	db := newSyncTestDB(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := books[r.URL.Path[1:]]
		if !ok {
			_, _ = w.Write([]byte(`{"models":[]}`))
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	if err := db.Chains().Create(ctx, chain); err != nil {
		t.Fatal(err)
	}
	a := newSyncTestApp(t, db)
	a.surplusURL, a.marketURL = srv.URL, srv.URL+"/inferhub"
	models, err := a.fetchMergedModels(ctx)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	bySlug := map[string]market.Model{}
	for _, m := range models {
		bySlug[m.Slug] = m
	}
	return bySlug
}

func TestSyncQuotesSurplusUntrustedBinding(t *testing.T) {
	bySlug := syncUntrustedModels(t, map[string]string{"glm-5.3": untrustedSyncBook}, store.Chain{
		ID: "c1", TenantID: store.DefaultTenantID, Name: "glm", Strategy: "priority",
		MarketSlugs: []string{"surplus-untrusted:glm-4.7"},
		Steps: []store.ChainStep{
			{ID: "s1", ChainID: "c1", Position: 0, Provider: "p", Model: "glm-5.3", MarketSlug: "surplus-untrusted:glm-5.3"},
			{ID: "s2", ChainID: "c1", Position: 1, Provider: "p", Model: "glm-5.3", MarketSlug: "surplus-trusted:glm-5.3"},
		},
	})
	u, ok := bySlug["surplus-untrusted:glm-5.3"]
	if !ok || !reflect.DeepEqual(u.Providers, []string{"chutes", "inferhub"}) || u.MinAskIn != 0.1 {
		t.Fatalf("untrusted key = %+v ok=%v, want allow-list [chutes inferhub] at 0.1", u, ok)
	}
	if u.MinDiscountPct != 48 || u.FailoverIn <= u.MinAskIn {
		t.Fatalf("untrusted ceiling %d failover %v, want 48 and a cap above the best ask", u.MinDiscountPct, u.FailoverIn)
	}
	// Regression: the trusted slug on the same book stays trusted-only.
	tr, ok := bySlug["surplus-trusted:glm-5.3"]
	if !ok || !reflect.DeepEqual(tr.Providers, []string{"mixed", "zai"}) {
		t.Fatalf("trusted key = %+v ok=%v, want allow-list [mixed zai]", tr, ok)
	}
	// A chain-level slug whose book is missing is not quoted.
	if _, ok := bySlug["surplus-untrusted:glm-4.7"]; ok {
		t.Fatal("untrusted slug without a book was quoted")
	}
}

func TestSyncDropsSurplusUntrustedWithOnlyTrustedOffers(t *testing.T) {
	book := `{"offers":[
 {"provider_id":"zai","price_input_per_1m":50000,"price_output_per_1m":200000,"available":true,"healthy":true,"trusted":true}
]}`
	bySlug := syncUntrustedModels(t, map[string]string{"glm-5.3": book}, store.Chain{
		ID: "c1", TenantID: store.DefaultTenantID, Name: "glm", Strategy: "priority",
		Steps: []store.ChainStep{
			{ID: "s1", ChainID: "c1", Position: 0, Provider: "p", Model: "glm-5.3", MarketSlug: "surplus-untrusted:glm-5.3"},
		},
	})
	if m, ok := bySlug["surplus-untrusted:glm-5.3"]; ok {
		t.Fatalf("untrusted key quoted from trusted offers only: %+v", m)
	}
}

// A provider-pinned binding never reaches the untrusted quote path; if one
// did, it is skipped rather than quoted as a plain surplus-untrusted slug.
func TestFetchSurplusUntrustedSkipsPinnedBindings(t *testing.T) {
	a := newSyncTestApp(t, newSyncTestDB(t))
	books := map[string][]byte{"glm-5.3": []byte(untrustedSyncBook)}
	bound := []trustedBinding{{name: "glm-5.3", provider: "inferhub", kind: market.PinAny}}
	if got := a.fetchSurplusTrusted(context.Background(), bound, books, market.SurplusUntrustedPrefix); len(got) != 0 {
		t.Fatalf("pinned binding quoted on the untrusted path: %+v", got)
	}
	plain := []trustedBinding{{name: "glm-5.3"}}
	if got := a.fetchSurplusTrusted(context.Background(), plain, books, market.SurplusUntrustedPrefix); len(got) != 1 || got[0].Slug != "surplus-untrusted:glm-5.3" {
		t.Fatalf("plain binding = %+v", got)
	}
}

// A surplus-any: binding is quoted from the whole book, while a trusted slug
// on the same book keeps its trusted-only allow-list.
func TestSyncQuotesUnpinnedSurplusAnyBinding(t *testing.T) {
	bySlug := syncUntrustedModels(t, map[string]string{"glm-5.3": untrustedSyncBook}, store.Chain{
		ID: "c1", TenantID: store.DefaultTenantID, Name: "glm", Strategy: "priority",
		MarketSlugs: []string{"surplus-any:glm-4.7"},
		Steps: []store.ChainStep{
			{ID: "s1", ChainID: "c1", Position: 0, Provider: "p", Model: "glm-5.3", MarketSlug: "surplus-any:glm-5.3"},
			{ID: "s2", ChainID: "c1", Position: 1, Provider: "p", Model: "glm-5.3", MarketSlug: "surplus-trusted:glm-5.3"},
		},
	})
	m, ok := bySlug["surplus-any:glm-5.3"]
	if !ok || !reflect.DeepEqual(m.Providers, []string{"chutes", "inferhub", "mixed", "zai"}) || m.MinAskIn != 0.05 {
		t.Fatalf("any key = %+v ok=%v, want allow-list [chutes inferhub mixed zai] at 0.05", m, ok)
	}
	tr, ok := bySlug["surplus-trusted:glm-5.3"]
	if !ok || !reflect.DeepEqual(tr.Providers, []string{"mixed", "zai"}) {
		t.Fatalf("trusted key = %+v ok=%v, want allow-list [mixed zai]", tr, ok)
	}
	if _, ok := bySlug["surplus-any:glm-4.7"]; ok {
		t.Fatal("any slug without a book was quoted")
	}
}

func TestFetchSurplusAnySkipsPinnedBindings(t *testing.T) {
	a := newSyncTestApp(t, newSyncTestDB(t))
	books := map[string][]byte{"glm-5.3": []byte(untrustedSyncBook)}
	bound := []trustedBinding{{name: "glm-5.3", provider: "inferhub", kind: market.PinAny}}
	if got := a.fetchSurplusTrusted(context.Background(), bound, books, market.SurplusAnyPrefix); len(got) != 0 {
		t.Fatalf("pinned binding quoted on the any path: %+v", got)
	}
}
