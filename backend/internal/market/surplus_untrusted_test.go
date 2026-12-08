package market

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// mixedTrustBook: list $1/M in, $4/M out on every offer.
//   - zai: trusted only, the cheapest offer in the book.
//   - inferhub: untrusted only, 90% off.
//   - chutes: untrusted only, 50% off.
//   - mixed: an untrusted offer and a trusted one, so allow-listing it would
//     let Surplus serve the trusted offer.
//   - sick: untrusted but unhealthy.
const mixedTrustBook = `{"offers":[
 {"provider_id":"zai","price_input_per_1m":50000,"price_output_per_1m":200000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":true},
 {"provider_id":"inferhub","price_input_per_1m":100000,"price_output_per_1m":400000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"chutes","price_input_per_1m":500000,"price_output_per_1m":2000000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"mixed","price_input_per_1m":60000,"price_output_per_1m":240000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"mixed","price_input_per_1m":700000,"price_output_per_1m":2800000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":false,"healthy":true,"trusted":true},
 {"provider_id":"sick","price_input_per_1m":10000,"price_output_per_1m":40000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":false,"trusted":false}
]}`

func TestUntrustedQuoteExcludesTrustedProviders(t *testing.T) {
	q, err := ParseSurplusTrustedBookFor(strings.NewReader(mixedTrustBook), 3, 0, nil, "", UntrustedOnly)
	if err != nil || !q.Found {
		t.Fatalf("quote %+v err %v", q, err)
	}
	if want := []string{"chutes", "inferhub"}; !reflect.DeepEqual(q.Providers, want) {
		t.Fatalf("allow-list %v, want %v (no trusted offer's provider, no unhealthy one)", q.Providers, want)
	}
	if !approx(q.BestIn, 0.1) || !approx(q.BestOut, 0.4) || q.Eligible != 2 {
		t.Fatalf("best (%v,%v) eligible %d, want the inferhub ask and 2 offers", q.BestIn, q.BestOut, q.Eligible)
	}
	// Two levels (90% and 50% off): the ceiling admits the dearer one.
	if q.MinDiscountPct != 48 || !approx(q.CapIn, 0.52) || !approx(q.CapOut, 2.08) {
		t.Fatalf("ceiling %d cap (%v,%v), want 48 and the 52%% of list cap", q.MinDiscountPct, q.CapIn, q.CapOut)
	}
	if m := q.UntrustedModel("glm-5.3"); m.Slug != "surplus-untrusted:glm-5.3" || !reflect.DeepEqual(m.Providers, q.Providers) {
		t.Fatalf("model %+v", m)
	}
}

func TestUntrustedQuoteNotFoundWithOnlyTrustedOffers(t *testing.T) {
	book := `{"offers":[
 {"provider_id":"zai","price_input_per_1m":50000,"price_output_per_1m":200000,"available":true,"healthy":true,"trusted":true},
 {"provider_id":"bedrock","price_input_per_1m":60000,"price_output_per_1m":200000,"available":true,"healthy":true,"trusted":true}
]}`
	q, err := ParseSurplusTrustedBookFor(strings.NewReader(book), 3, 0, nil, "", UntrustedOnly)
	if err != nil || q.Found || len(q.Providers) != 0 {
		t.Fatalf("quote %+v err %v, want none", q, err)
	}
}

func TestUntrustedQuoteHonoursFloorAndBlocked(t *testing.T) {
	// min60: chutes (50% off) cannot clear the floor.
	q, _ := ParseSurplusTrustedBookFor(strings.NewReader(mixedTrustBook), 3, 60, nil, "", UntrustedOnly)
	if !reflect.DeepEqual(q.Providers, []string{"inferhub"}) || q.FloorCapIn <= 0 {
		t.Fatalf("floor: allow-list %v floor cap %v", q.Providers, q.FloorCapIn)
	}
	q, _ = ParseSurplusTrustedBookFor(strings.NewReader(mixedTrustBook), 3, 0, []string{"InferHub"}, "", UntrustedOnly)
	if !reflect.DeepEqual(q.Providers, []string{"chutes"}) {
		t.Fatalf("blocked: allow-list %v, want [chutes]", q.Providers)
	}
	q, _ = ParseSurplusTrustedBookFor(strings.NewReader(mixedTrustBook), 3, 0, []string{"inferhub", "chutes"}, "", UntrustedOnly)
	if q.Found {
		t.Fatalf("all untrusted blocked, got %+v", q)
	}
}

// Regression: the trusted-only and any modes read the same book as before.
func TestTrustModesUnchangedOnMixedBook(t *testing.T) {
	q, _ := ParseSurplusTrustedBookFor(strings.NewReader(mixedTrustBook), 3, 0, nil, "", TrustedOnly)
	if !reflect.DeepEqual(q.Providers, []string{"zai"}) {
		t.Fatalf("trusted-only allow-list %v, want [zai]", q.Providers)
	}
	q, _ = ParseSurplusTrustedBookFor(strings.NewReader(mixedTrustBook), 3, 0, nil, "mixed", AnyTrust)
	if !reflect.DeepEqual(q.Providers, []string{"mixed"}) || q.Eligible != 1 {
		t.Fatalf("any pinned to mixed: %v eligible %d", q.Providers, q.Eligible)
	}
	q, _ = ParseSurplusTrustedBookFor(strings.NewReader(mixedTrustBook), 3, 0, nil, "mixed", TrustedOnly)
	if q.Found {
		t.Fatalf("trusted pinned to mixed: its trusted offer is unavailable, got %+v", q)
	}
	if PinTrusted.Trust() != TrustedOnly || PinAny.Trust() != AnyTrust {
		t.Fatal("pin kinds map to the wrong trust modes")
	}
}

func TestUntrustedSlugIsUpstreamCost(t *testing.T) {
	if n, ok := CutUpstreamCostSlug("surplus-untrusted:glm-5.3"); !ok || n != "glm-5.3" {
		t.Fatalf("cut = %q %v", n, ok)
	}
	for _, bad := range []string{"surplus-untrusted:", "surplus-untrusted@x:m", "surplus-untrustedx:m"} {
		if IsUpstreamCostSlug(bad) {
			t.Errorf("%q counted as an upstream cost slug", bad)
		}
	}
	if _, _, _, ok := ParsePinnedSlug("surplus-untrusted@x:m"); ok {
		t.Error("surplus-untrusted@ parsed as a pinned slug")
	}
	// Regression: the other families keep their meaning.
	for slug, want := range map[string]bool{
		"surplus-trusted:m": true, "surplus-trusted@x:m": true, "surplus-any@x:m": true,
		"surplus-fast:m": false, "surplus:m": false,
	} {
		if IsUpstreamCostSlug(slug) != want {
			t.Errorf("IsUpstreamCostSlug(%q) != %v", slug, want)
		}
	}
}

func TestValidateStepSlugUntrusted(t *testing.T) {
	for _, chainLevel := range []bool{true, false} {
		if err := ValidateStepSlug("surplus-untrusted:glm-5.3", chainLevel); err != nil {
			t.Errorf("chainLevel=%v rejected: %v", chainLevel, err)
		}
		err := ValidateStepSlug("surplus-untrusted@inferhub:glm-5.3", chainLevel)
		if err == nil || !strings.Contains(err.Error(), "surplus-any@<provider>:<model>") {
			t.Errorf("chainLevel=%v pinned untrusted: err %v, want a pointer to surplus-any@", chainLevel, err)
		}
	}
}

func TestBindUntrustedSurplus(t *testing.T) {
	p := SurplusUntrustedPrefix
	chains := []ChainRoute{{
		MarketSlugs: []string{p + "m2", SurplusTrustedPrefix + "m3"},
		Steps: []StepRoute{
			{MarketSlug: p + "m1", Model: "m1", Provider: "p30"},
			{Model: "m2", Provider: "p10"},
			{MarketSlug: "surplus-any@inferhub:m1", Model: "m1", Provider: "p10"},
			{MarketSlug: SurplusTrustedPrefix + "m4", Model: "m4", Provider: "p10"},
		},
	}}
	floors := map[string]int{"p10": 10, "p30": 30}
	got := BindTrustedSurplus(chains, p, floors)
	want := []TrustedBinding{{Name: "m1", FloorPct: 30}, {Name: "m2", FloorPct: 10}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("untrusted bindings %+v, want %+v", got, want)
	}
	// The trusted prefix never binds an untrusted slug.
	for _, b := range BindTrustedSurplus(chains, SurplusTrustedPrefix, floors) {
		if strings.HasPrefix(b.Name, "surplus-untrusted") || (b.Provider == "" && (b.Name == "m1" || b.Name == "m2")) {
			t.Fatalf("trusted binding %+v came from an untrusted slug", b)
		}
	}
}

func TestSnapshotUntrustedStale(t *testing.T) {
	c := NewSnapshotCache()
	if !c.UntrustedStale() {
		t.Fatal("a never-filled snapshot must count as stale")
	}
	c.Replace(nil)
	if c.UntrustedStale() {
		t.Fatal("a fresh snapshot under the default interval is stale")
	}
	c.SetRefreshInterval(time.Millisecond)
	c.ReplaceAt(nil, time.Now().Add(-StaleThreshold(time.Millisecond)-time.Second))
	if !c.UntrustedStale() {
		t.Fatal("snapshot older than StaleThreshold must be stale")
	}
	c.SetRefreshInterval(time.Hour)
	if c.UntrustedStale() {
		t.Fatal("snapshot younger than StaleThreshold(1h) is stale")
	}
}

func TestValidateChainSlugsRejectsTwoCostFamiliesForOneModel(t *testing.T) {
	err := ValidateChainSlugs([]string{"surplus-trusted:glm", "surplus:glm", "surplus-untrusted:glm"})
	if err == nil || !strings.Contains(err.Error(), "surplus-trusted:glm") || !strings.Contains(err.Error(), "surplus-untrusted:glm") {
		t.Fatalf("err = %v, want both slugs named", err)
	}
	if err := ValidateChainSlugs([]string{"surplus-fast:glm", "surplus-trusted:glm"}); err == nil {
		t.Fatal("removed surplus-fast slug accepted at chain level")
	}
	for _, ok := range [][]string{
		{"surplus-trusted:glm", "surplus-untrusted:kimi", "surplus:glm", "cbcn/glm"},
		{"surplus-untrusted:glm", "surplus-untrusted:glm"},
		nil,
	} {
		if err := ValidateChainSlugs(ok); err != nil {
			t.Errorf("%v rejected: %v", ok, err)
		}
	}
	if err := ValidateChainSlugs([]string{"surplus-trusted@x:m"}); err == nil {
		t.Error("per-slug rules no longer applied")
	}
}

// unknownTrustBook builds a book where ghost sells one offer whose trust flag
// is trustField (a missing key or null) and one explicit untrusted offer;
// chutes sells only an explicit untrusted offer.
func unknownTrustBook(trustField string) string {
	return `{"offers":[
 {"provider_id":"ghost","price_input_per_1m":50000,"price_output_per_1m":200000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true` + trustField + `},
 {"provider_id":"ghost","price_input_per_1m":100000,"price_output_per_1m":400000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"chutes","price_input_per_1m":500000,"price_output_per_1m":2000000,"direct_input_per_1m":1000000,"direct_output_per_1m":4000000,"available":true,"healthy":true,"trusted":false}
]}`
}

// Regression (I-1): an offer whose trust flag is missing or null may be a
// trusted seller, so the untrusted mode must neither quote it nor allow-list
// its provider. Trusted-only still needs an explicit true; any-trust keeps
// such an offer eligible, as it accepts both values.
func TestUnknownTrustFlag(t *testing.T) {
	for name, field := range map[string]string{"missing": "", "null": `,"trusted":null`} {
		t.Run(name, func(t *testing.T) {
			book := unknownTrustBook(field)
			q, err := ParseSurplusTrustedBookFor(strings.NewReader(book), 3, 0, nil, "", UntrustedOnly)
			if err != nil || !reflect.DeepEqual(q.Providers, []string{"chutes"}) || q.Eligible != 1 {
				t.Fatalf("untrusted: allow-list %v eligible %d err %v, want [chutes] and 1 offer", q.Providers, q.Eligible, err)
			}
			if !approx(q.BestIn, 0.5) {
				t.Fatalf("untrusted: best in %v, want the chutes ask 0.5", q.BestIn)
			}
			q, err = ParseSurplusTrustedBookFor(strings.NewReader(book), 3, 0, nil, "ghost", UntrustedOnly)
			if err != nil || q.Found {
				t.Fatalf("untrusted pinned ghost: %+v err %v, want none", q, err)
			}
			q, err = ParseSurplusTrustedBookFor(strings.NewReader(book), 3, 0, nil, "", TrustedOnly)
			if err != nil || q.Found {
				t.Fatalf("trusted-only: %+v err %v, want none", q, err)
			}
			q, err = ParseSurplusTrustedBookFor(strings.NewReader(book), 3, 0, nil, "ghost", AnyTrust)
			if err != nil || !reflect.DeepEqual(q.Providers, []string{"ghost"}) || q.Eligible != 2 || !approx(q.BestIn, 0.05) {
				t.Fatalf("any-trust ghost: %+v err %v, want both ghost offers, best 0.05", q, err)
			}
		})
	}
}

// A sync that outlasts twice a short refresh interval must not mark the
// snapshot stale: the allowance covers the slowest sync the timeouts permit.
func TestUntrustedStaleAllowsSlowSync(t *testing.T) {
	c := NewSnapshotCache()
	c.SetRefreshInterval(time.Second)
	c.Replace(nil)
	time.Sleep(2100 * time.Millisecond)
	if c.UntrustedStale() {
		t.Fatal("a 2s-old snapshot under a 1s interval is stale; the sync allowance must cover it")
	}
}

// Provider ids are trimmed before they are compared, so a trusted offer with
// a padded id still rules its provider out of the untrusted allow-list.
func TestUntrustedAllowListTrimsProviderIDs(t *testing.T) {
	book := `{"offers":[
 {"provider_id":"Mixed ","price_input_per_1m":700000,"price_output_per_1m":2800000,"available":false,"healthy":true,"trusted":true},
 {"provider_id":"mixed","price_input_per_1m":60000,"price_output_per_1m":240000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":" chutes ","price_input_per_1m":500000,"price_output_per_1m":2000000,"available":true,"healthy":true,"trusted":false},
 {"provider_id":"  ","price_input_per_1m":10000,"price_output_per_1m":40000,"available":true,"healthy":true,"trusted":false}
]}`
	q, err := ParseSurplusTrustedBookFor(strings.NewReader(book), 3, 0, nil, "", UntrustedOnly)
	if err != nil || !reflect.DeepEqual(q.Providers, []string{"chutes"}) || q.Eligible != 1 {
		t.Fatalf("allow-list %v eligible %d err %v, want [chutes] and 1 offer", q.Providers, q.Eligible, err)
	}
	q, _ = ParseSurplusTrustedBookFor(strings.NewReader(book), 3, 0, []string{"chutes"}, "", UntrustedOnly)
	if q.Found {
		t.Fatalf("blocked padded id still quoted: %+v", q)
	}
}

// Staleness runs from the start of the sync that built the snapshot: a slow
// sync installed just now is fresh, a sync that began long ago is not.
func TestUntrustedStaleFromSyncStart(t *testing.T) {
	c := NewSnapshotCache()
	c.SetRefreshInterval(time.Second)
	c.ReplaceAt(nil, time.Now().Add(-50*time.Second))
	if c.UntrustedStale() {
		t.Fatal("a sync that took 50s must not leave a stale snapshot")
	}
	c.ReplaceAt(nil, time.Now().Add(-StaleThreshold(time.Second)+time.Second))
	if c.UntrustedStale() {
		t.Fatal("a snapshot just under StaleThreshold must stay fresh under a 1s interval")
	}
	c.ReplaceAt(nil, time.Now().Add(-StaleThreshold(time.Second)-time.Second))
	if !c.UntrustedStale() {
		t.Fatal("a snapshot past StaleThreshold must be stale under a 1s interval")
	}
	c.SetRefreshInterval(time.Hour)
	if c.UntrustedStale() {
		t.Fatal("StaleThreshold(1s) is within StaleThreshold(1h)")
	}
	c.SetRefreshInterval(30 * time.Second)
	c.ReplaceAt(nil, time.Now().Add(-90*time.Second))
	if c.UntrustedStale() {
		t.Fatal("90s is within StaleThreshold(30s)")
	}
	c.ReplaceAt(nil, time.Now().Add(-StaleThreshold(30*time.Second)-time.Second))
	if !c.UntrustedStale() {
		t.Fatal("a snapshot past StaleThreshold(30s) must be stale")
	}
}
