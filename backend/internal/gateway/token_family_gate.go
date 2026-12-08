package gateway

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// familyRoute is what a token request on one chain draws on: the key's
// balance in the chain's family and the family's step lock for the chain.
type familyRoute struct {
	familyID, familyName, balanceID string
	expiresAt                       time.Time
	lock                            store.TokenFamilyChain
	enabled                         bool
}

// loadFamilyRoutes maps every chain of a family the token key keyID holds a
// balance in to its route. Chains of families without a balance are left
// out, so they read as not permitted. A disabled family still serves its
// holders.
func (s *Server) loadFamilyRoutes(ctx context.Context, keyID string) (map[string]familyRoute, error) {
	if keyID == "" {
		return nil, nil
	}
	bals, err := s.db.TokenFamilyBalances().ListByKey(ctx, keyID)
	if err != nil || len(bals) == 0 {
		return nil, err
	}
	byFamily := make(map[string]store.TokenFamilyBalance, len(bals))
	for _, b := range bals {
		byFamily[b.FamilyID] = b
	}
	families, err := s.db.TokenFamilies().List(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]familyRoute{}
	for _, f := range families {
		b, ok := byFamily[f.ID]
		if !ok || b.ID == "" {
			continue
		}
		for _, c := range f.Chains {
			out[c.ChainID] = familyRoute{
				familyID: f.ID, familyName: f.Name, balanceID: b.ID,
				expiresAt: b.ExpiresAt, lock: c, enabled: f.Enabled,
			}
		}
	}
	return out, nil
}

// lockTargets drops the targets a family's step lock does not allow. A step
// is matched on provider, model, account and stored market slug exactly,
// never on its id, which changes on every chain save. The chain fallback is
// kept only as the pinned tail, only when the lock allows the fallback, and
// only when its provider and model are the approved ones, so swapping the
// chain's fallback does not carry the approval over. When no chain step is
// left the result is empty: the fallback alone is not a route. An empty lock
// allows everything and returns the input unchanged. The order from resolve
// is kept.
func lockTargets(lock store.TokenFamilyChain, targets []dispatch.Target, pinnedTail int) ([]dispatch.Target, int) {
	if len(lock.AllowedSteps) == 0 {
		return targets, pinnedTail
	}
	if pinnedTail < 0 || pinnedTail > len(targets) {
		pinnedTail = 0
	}
	firstTail := len(targets) - pinnedTail
	out := make([]dispatch.Target, 0, len(targets))
	newTail := 0
	for i, t := range targets {
		if i >= firstTail || t.ChainFallback {
			if i >= firstTail && t.ChainFallback && lock.AllowFallback && fallbackAllowed(lock.AllowedSteps, t) {
				out = append(out, t)
				newTail = 1
			}
			continue
		}
		if stepAllowed(lock.AllowedSteps, t) {
			out = append(out, t)
		}
	}
	if !hasChainStep(out) {
		return nil, 0
	}
	return out, newTail
}

func stepAllowed(steps []store.StepRef, t dispatch.Target) bool {
	for _, st := range steps {
		if !st.Fallback && st.Provider == t.Provider && st.Model == t.Model && st.AccountID == t.AccountID &&
			canonicalSlug(st.MarketSlug) == canonicalSlug(t.StepMarketSlug) {
			return true
		}
	}
	return false
}

func fallbackAllowed(steps []store.StepRef, t dispatch.Target) bool {
	for _, st := range steps {
		if st.Fallback && st.Provider == t.Provider && st.Model == t.Model {
			return true
		}
	}
	return false
}

func hasChainStep(targets []dispatch.Target) bool {
	for _, t := range targets {
		if !t.ChainFallback {
			return true
		}
	}
	return false
}

// tokenFamilyGate admits a token key's request on chainID only through a
// balance the key holds in the chain's family, and narrows the targets to
// the family's step lock. It returns the targets to dispatch, their pinned
// tail and the balance id to stamp on the request; status is non-zero, with
// msg, when the request must be refused. Any other key passes unchanged.
func (s *Server) tokenFamilyGate(ctx context.Context, key store.APIKey, chainID, model string, targets []dispatch.Target, pinnedTail int) (out []dispatch.Target, newTail int, balanceID string, status int, msg string) {
	st, err := s.tokenKeyState(ctx, key)
	if err != nil {
		return nil, 0, "", http.StatusInternalServerError, "model access check failed"
	}
	if !st.isToken {
		return targets, pinnedTail, "", 0, ""
	}
	route, ok := st.families[chainID]
	if chainID == "" || !ok || route.balanceID == "" {
		return nil, 0, "", http.StatusForbidden, "access denied: this API key is not permitted to use model " + model
	}
	if !time.Now().Before(route.expiresAt) {
		return nil, 0, "", http.StatusForbidden,
			fmt.Sprintf("token package for family %q is not active; buy a package for it", route.familyName)
	}
	if len(route.lock.AllowedSteps) > 0 && route.lock.AllowFallback {
		targets, pinnedTail = s.withChainFallback(ctx, tenantOf(key), chainID, targets, pinnedTail)
	}
	out, newTail = lockTargets(route.lock, targets, pinnedTail)
	if !hasChainStep(out) {
		return nil, 0, "", http.StatusForbidden, "no allowed provider step is available for this model in your token package"
	}
	return out, newTail, route.balanceID, 0, ""
}

// withChainFallback appends the chain's priced fallback when resolve left it
// out. Token keys never turn the fallback on themselves (the auth middleware
// drops their setting), so a family lock that allows it is what adds it.
func (s *Server) withChainFallback(ctx context.Context, tenantID, chainID string, targets []dispatch.Target, pinnedTail int) ([]dispatch.Target, int) {
	if n := len(targets); n > 0 && targets[n-1].ChainFallback {
		return targets, pinnedTail
	}
	list, err := s.chains.ListByTenant(ctx, tenantID)
	if err != nil {
		return targets, pinnedTail
	}
	for _, c := range list {
		if c.ID != chainID {
			continue
		}
		if c.FallbackProvider == "" || c.FallbackModel == "" {
			return targets, pinnedTail
		}
		// The same stamping and pricing resolve gives an included fallback.
		priced, ok := s.priceChainFallback(stampCostLookup([]dispatch.Target{chainFallbackTarget(c, false)})[0])
		if !ok {
			return targets, pinnedTail
		}
		out := make([]dispatch.Target, 0, len(targets)+1)
		out = append(out, targets...)
		return append(out, priced), 1
	}
	return targets, pinnedTail
}

// invalidateAllTokenSubs drops every cached token key state, so a change to
// families or step locks applies on the next request.
func (s *Server) invalidateAllTokenSubs() {
	c := &s.tokenSubs
	c.mu.Lock()
	c.m = nil
	c.gen++
	c.mu.Unlock()
}
