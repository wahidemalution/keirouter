package market

import (
	"reflect"
	"strings"
	"testing"
)

// The unpinned any quote keeps every available, healthy offer in
// mixedTrustBook: zai (trusted), inferhub and chutes (untrusted) and mixed's
// untrusted offer. mixed's trusted offer is unavailable and sick is unhealthy.
func TestAnyQuoteKeepsEveryHealthyOffer(t *testing.T) {
	q, err := ParseSurplusTrustedBookFor(strings.NewReader(mixedTrustBook), 3, 0, nil, "", AnyTrust)
	if err != nil || !q.Found {
		t.Fatalf("quote %+v err %v", q, err)
	}
	if want := []string{"chutes", "inferhub", "mixed", "zai"}; !reflect.DeepEqual(q.Providers, want) {
		t.Fatalf("allow-list %v, want %v (trusted and untrusted, no unhealthy one)", q.Providers, want)
	}
	if !approx(q.BestIn, 0.05) || !approx(q.BestOut, 0.2) || q.Eligible != 4 {
		t.Fatalf("best (%v,%v) eligible %d, want the zai ask and 4 offers", q.BestIn, q.BestOut, q.Eligible)
	}
	// Levels at 95%, 94% and 90% off: depth 3 admits the 90% one, less the
	// 2-point margin, so the ceiling is 88 and the cap 12% of list.
	if q.MinDiscountPct != 88 || !approx(q.CapIn, 0.12) || !approx(q.CapOut, 0.48) {
		t.Fatalf("ceiling %d cap (%v,%v), want 88 and the 12%% of list cap", q.MinDiscountPct, q.CapIn, q.CapOut)
	}
	if q.BestDiscountPct != 95 {
		t.Fatalf("best discount %d, want 95", q.BestDiscountPct)
	}
	if m := q.AnyModel("glm-5.3"); m.Slug != "surplus-any:glm-5.3" || !reflect.DeepEqual(m.Providers, q.Providers) {
		t.Fatalf("model %+v", m)
	}
}

func TestAnyQuoteHonoursFloorAndBlocked(t *testing.T) {
	q, _ := ParseSurplusTrustedBookFor(strings.NewReader(mixedTrustBook), 3, 0, []string{"ZAI", "inferhub"}, "", AnyTrust)
	if want := []string{"chutes", "mixed"}; !reflect.DeepEqual(q.Providers, want) {
		t.Fatalf("blocked: allow-list %v, want %v", q.Providers, want)
	}
	// min60: chutes (50% off) cannot clear the floor.
	q, _ = ParseSurplusTrustedBookFor(strings.NewReader(mixedTrustBook), 3, 60, nil, "", AnyTrust)
	if want := []string{"inferhub", "mixed", "zai"}; !reflect.DeepEqual(q.Providers, want) || q.FloorCapIn <= 0 {
		t.Fatalf("floor: allow-list %v floor cap %v, want %v and a floor cap", q.Providers, q.FloorCapIn, want)
	}
}

func TestAnySlugIsUpstreamCost(t *testing.T) {
	if n, ok := CutUpstreamCostSlug("surplus-any:glm-5.3"); !ok || n != "glm-5.3" {
		t.Fatalf("cut = %q %v", n, ok)
	}
	for _, bad := range []string{"surplus-any:", "surplus-anyx:m"} {
		if IsUpstreamCostSlug(bad) {
			t.Errorf("%q counted as an upstream cost slug", bad)
		}
	}
	// The plain form is not a pinned slug, and the pinned form keeps its meaning.
	if _, _, _, ok := ParsePinnedSlug("surplus-any:glm-5.3"); ok {
		t.Error("surplus-any: parsed as a pinned slug")
	}
	if kind, p, m, ok := ParsePinnedSlug("surplus-any@zai:glm-5.3"); !ok || kind != PinAny || p != "zai" || m != "glm-5.3" {
		t.Errorf("pinned form = %v %q %q %v", kind, p, m, ok)
	}
}

func TestValidateSlugsAny(t *testing.T) {
	for _, chainLevel := range []bool{true, false} {
		if err := ValidateStepSlug("surplus-any:glm-5.3", chainLevel); err != nil {
			t.Errorf("chainLevel=%v rejected: %v", chainLevel, err)
		}
	}
	// A step without its own slug adopts the chain slug for its model, so two
	// families on one model at chain level stay ambiguous.
	if err := ValidateChainSlugs([]string{"surplus-any:m", "surplus-trusted:m"}); err == nil {
		t.Error("surplus-any: and surplus-trusted: on one model both accepted at chain level")
	}
}

func TestBindAnySurplus(t *testing.T) {
	p := SurplusAnyPrefix
	chains := []ChainRoute{{
		MarketSlugs: []string{p + "m2", SurplusTrustedPrefix + "m3"},
		Steps: []StepRoute{
			{MarketSlug: p + "m1", Model: "m1", Provider: "p30"},
			{Model: "m2", Provider: "p10"},
			{MarketSlug: "surplus-any@inferhub:m1", Model: "m1", Provider: "p10"},
			{MarketSlug: SurplusUntrustedPrefix + "m4", Model: "m4", Provider: "p10"},
		},
	}}
	floors := map[string]int{"p10": 10, "p30": 30}
	got := BindTrustedSurplus(chains, p, floors)
	want := []TrustedBinding{{Name: "m1", FloorPct: 30}, {Name: "m2", FloorPct: 10}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("any bindings %+v, want %+v", got, want)
	}
	// No other family binds a surplus-any: slug.
	for _, other := range []string{SurplusTrustedPrefix, SurplusUntrustedPrefix} {
		for _, b := range BindTrustedSurplus(chains, other, floors) {
			if b.Provider == "" && (b.Name == "m1" || b.Name == "m2") {
				t.Fatalf("%s binding %+v came from a surplus-any: slug", other, b)
			}
		}
	}
}
