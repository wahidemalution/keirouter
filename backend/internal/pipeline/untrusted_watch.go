package pipeline

import (
	"context"
	"net/http"
	"strings"

	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/market"
)

// watchUntrustedAttempt checks the Surplus provider that served a
// surplus-untrusted attempt against the step's allow-list and warns (and
// counts) when Surplus routed outside it. Detection only: the response is
// already on its way. Other attempts get ctx back unchanged. surplus-fast
// attempts install their own header observer; the two slugs never meet on one
// attempt, so neither observer replaces the other.
func (p *Pipeline) watchUntrustedAttempt(ctx context.Context, t dispatch.Target, requestID string) context.Context {
	model, ok := strings.CutPrefix(t.MarketSlug, market.SurplusUntrustedPrefix)
	if !ok || model == "" || t.UpstreamProviders == "" {
		return ctx
	}
	allowed := map[string]bool{}
	for _, id := range strings.Split(t.UpstreamProviders, ",") {
		allowed[strings.ToLower(strings.TrimSpace(id))] = true
	}
	return core.WithResponseHeaderObserver(ctx, func(h http.Header) {
		served := strings.ToLower(strings.TrimSpace(h.Get(surplusProviderHeader)))
		if served == "" || served == "unknown" || allowed[served] {
			return
		}
		p.log.Warn("surplus-untrusted served outside its allow-list", "request_id", requestID, "model", model,
			"surplus_provider", served, "allow_list", t.UpstreamProviders)
		if p.metrics != nil {
			p.metrics.RecordSurplusAllowListMiss(model, served)
		}
	})
}
