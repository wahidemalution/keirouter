package market

import (
	"fmt"
	"regexp"
	"strings"
)

// SurplusTrustedProviderPrefix keys a surplus-trusted model pinned to one
// Surplus provider: surplus-trusted@<provider>:<model>.
const SurplusTrustedProviderPrefix = "surplus-trusted@"

// surplusFastProviderPrefix is reserved: surplus-fast has no per-provider form.
const surplusFastProviderPrefix = "surplus-fast@"

// surplusUntrustedProviderPrefix is reserved: surplus-untrusted has no
// per-provider form, surplus-any@ already pins one provider's untrusted offers.
const surplusUntrustedProviderPrefix = "surplus-untrusted@"

var surplusProviderID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// SurplusAnyProviderPrefix keys a model pinned to one Surplus provider that
// also accepts the provider's untrusted offers: surplus-any@<provider>:<model>.
const SurplusAnyProviderPrefix = "surplus-any@"

// PinKind tells whether a provider-pinned slug requires trusted offers.
type PinKind int

const (
	PinTrusted PinKind = iota
	PinAny
)

// Trust is the trust mode a pinned slug of this kind quotes with.
func (k PinKind) Trust() TrustMode {
	if k == PinAny {
		return AnyTrust
	}
	return TrustedOnly
}

func (k PinKind) prefix() string {
	if k == PinAny {
		return SurplusAnyProviderPrefix
	}
	return SurplusTrustedProviderPrefix
}

// ParsePinnedSlug splits surplus-trusted@<provider>:<model> or
// surplus-any@<provider>:<model>. ok is true only for a valid provider id and
// a non-empty model; provider comes back lowercased.
func ParsePinnedSlug(slug string) (kind PinKind, provider, model string, ok bool) {
	rest, found := strings.CutPrefix(slug, SurplusTrustedProviderPrefix)
	kind = PinTrusted
	if !found {
		rest, found = strings.CutPrefix(slug, SurplusAnyProviderPrefix)
		kind = PinAny
	}
	if !found {
		return 0, "", "", false
	}
	provider, model, found = strings.Cut(rest, ":")
	if !found || model == "" {
		return 0, "", "", false
	}
	provider = strings.ToLower(provider)
	if !surplusProviderID.MatchString(provider) {
		return 0, "", "", false
	}
	return kind, provider, model, true
}

// ParseProviderSlug is ParsePinnedSlug for callers that need only the
// provider and model of either kind.
func ParseProviderSlug(slug string) (provider, model string, ok bool) {
	_, provider, model, ok = ParsePinnedSlug(slug)
	return provider, model, ok
}

// PinnedSlug builds surplus-trusted@<provider>:<model> or
// surplus-any@<provider>:<model>.
func PinnedSlug(kind PinKind, provider, model string) string {
	return kind.prefix() + provider + ":" + model
}

// ProviderSlug builds surplus-trusted@<provider>:<model>.
func ProviderSlug(provider, model string) string {
	return PinnedSlug(PinTrusted, provider, model)
}

// SlugProvider returns the Surplus provider id pinned by slug, or "" for any
// other form.
func SlugProvider(slug string) string {
	provider, _, _ := ParseProviderSlug(slug)
	return provider
}

// ValidateStepSlug rejects the Surplus slug forms a chain step may not use:
// surplus-fast@ and surplus-untrusted@ anywhere, surplus-trusted@ and surplus-any@ at chain level (a provider is
// pinned per key, not per chain), and surplus-trusted@ with a malformed
// provider id or model. Empty slugs and slugs outside the Surplus families
// pass.
func ValidateStepSlug(slug string, chainLevel bool) error {
	if strings.HasPrefix(slug, surplusFastProviderPrefix) {
		return fmt.Errorf("slug %q: surplus-fast has no per-provider form, use surplus-fast:<model>", slug)
	}
	if strings.HasPrefix(slug, surplusUntrustedProviderPrefix) {
		return fmt.Errorf("slug %q: surplus-untrusted has no per-provider form; use surplus-untrusted:<model>, or surplus-any@<provider>:<model> on a step to pin a provider", slug)
	}
	var family string
	switch {
	case strings.HasPrefix(slug, SurplusTrustedProviderPrefix):
		family = "surplus-trusted"
	case strings.HasPrefix(slug, SurplusAnyProviderPrefix):
		family = "surplus-any"
	default:
		return nil
	}
	if chainLevel {
		if family == "surplus-any" {
			return fmt.Errorf("slug %q: a chain cannot pin a Surplus provider; set surplus-any@<provider>:<model> on a step", slug)
		}
		return fmt.Errorf("slug %q: a chain cannot pin a Surplus provider, use surplus-trusted:<model> and pick the provider per key", slug)
	}
	if _, _, ok := ParseProviderSlug(slug); !ok {
		return fmt.Errorf("slug %q: expected %s@<provider>:<model> with a provider id of lowercase letters, digits, '.', '_' or '-' and a non-empty model", slug, family)
	}
	return nil
}

// ValidateChainSlugs checks a chain's chain-level slugs: each must pass
// ValidateStepSlug at chain level, and no two upstream-cost families
// (surplus-trusted:, surplus-untrusted:, surplus-fast:) may name the same
// model, since a step without its own slug adopts the chain slug for its
// model and could not tell which one is meant.
func ValidateChainSlugs(slugs []string) error {
	byModel := map[string]string{}
	for _, slug := range slugs {
		if err := ValidateStepSlug(slug, true); err != nil {
			return err
		}
		name, ok := CutUpstreamCostSlug(slug)
		if !ok {
			continue
		}
		if prev, seen := byModel[name]; seen && prev != slug {
			return fmt.Errorf("chain slugs %q and %q both price model %q; keep one at chain level and set the other on a step", prev, slug, name)
		}
		byModel[name] = slug
	}
	return nil
}
