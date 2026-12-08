package market

import "testing"

func TestRetiredSurplusFastSlug(t *testing.T) {
	for slug, want := range map[string]bool{
		"surplus-fast:m": true, "surplus-fast:": true, "surplus-fast@p:m": true,
		"surplus-trusted:m": false, "surplus-untrusted:m": false, "surplus:m": false, "surplus-fastx:m": false, "": false,
	} {
		if got := IsRetiredSurplusSlug(slug); got != want {
			t.Errorf("IsRetiredSurplusSlug(%q) = %v, want %v", slug, got, want)
		}
	}
	// A retired slug is no longer billed from upstream cost, so routing must
	// drop it rather than price it.
	if IsUpstreamCostSlug("surplus-fast:m") {
		t.Error("surplus-fast:m still counts as an upstream cost slug")
	}
	if _, ok := CutUpstreamCostSlug("surplus-fast:m"); ok {
		t.Error("CutUpstreamCostSlug accepted surplus-fast:m")
	}
}

func TestCutUpstreamCostSlug(t *testing.T) {
	for slug, want := range map[string]string{
		"surplus-trusted:a": "a", "surplus-untrusted:b": "b", "surplus:c": "", "surplus-trusted:": "", "d": "",
	} {
		got, ok := CutUpstreamCostSlug(slug)
		if got != want || ok != (want != "") {
			t.Errorf("CutUpstreamCostSlug(%q) = %q,%v", slug, got, ok)
		}
	}
}
