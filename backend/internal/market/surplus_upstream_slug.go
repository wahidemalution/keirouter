package market

import "strings"

// RetiredSurplusFastPrefix is the removed surplus-fast:<model> slug family.
// A chain saved before the removal may still carry it; ValidateStepSlug
// rejects it and routing drops any step that uses it, so such a step can
// never reach Surplus without a provider allow-list.
const RetiredSurplusFastPrefix = "surplus-fast:"

// retiredSurplusFastProviderPrefix was never accepted; it stays rejected.
const retiredSurplusFastProviderPrefix = "surplus-fast@"

// IsRetiredSurplusSlug reports whether slug belongs to the removed
// surplus-fast family, in either form.
func IsRetiredSurplusSlug(slug string) bool {
	return strings.HasPrefix(slug, RetiredSurplusFastPrefix) || strings.HasPrefix(slug, retiredSurplusFastProviderPrefix)
}

// CutUpstreamCostSlug returns the Surplus model name of a slug billed from the
// upstream's reported cost (surplus-trusted:, surplus-trusted@<provider>:,
// surplus-any:, surplus-any@<provider>: or surplus-untrusted:).
func CutUpstreamCostSlug(slug string) (string, bool) {
	if _, name, ok := ParseProviderSlug(slug); ok {
		return name, true
	}
	for _, prefix := range []string{SurplusTrustedPrefix, SurplusUntrustedPrefix, SurplusAnyPrefix} {
		if name, ok := strings.CutPrefix(slug, prefix); ok && name != "" {
			return name, true
		}
	}
	return "", false
}

// IsUpstreamCostSlug reports whether slug is a surplus-trusted:,
// surplus-trusted@<provider>:, surplus-any:, surplus-any@<provider>: or
// surplus-untrusted: slug.
func IsUpstreamCostSlug(slug string) bool {
	_, ok := CutUpstreamCostSlug(slug)
	return ok
}
