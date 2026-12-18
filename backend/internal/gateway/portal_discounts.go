package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/mydisha/keirouter/backend/internal/connectors"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// portalDiscountModel is one row of the portal's Discount Settings table.
type portalDiscountModel struct {
	Model string `json:"model"`
	// Supported is true when the chain has a step that can offer a
	// discount (a surplus-trusted step or an estimated markup step). Other
	// models are exempt from the minimum and cannot be given one.
	Supported bool `json:"supported"`
	// OverridePct is the model's own minimum; nil follows the key default.
	OverridePct *int `json:"override_pct"`
	// EffectivePct is what requests for the model must meet.
	EffectivePct int `json:"effective_pct"`
}

// handlePortalDiscounts serves GET /portal/api/discounts: the key's default
// minimum discount and, for every chain the key may call, its override.
func (s *Server) handlePortalDiscounts(w http.ResponseWriter, r *http.Request) {
	u, ok := s.portalUserOrError(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	key, err := s.identity.Get(ctx, u.KeyID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "key no longer exists")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load key")
		return
	}
	chains, err := s.portalChains(r, key, u.PlanID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load models")
		return
	}
	overrides, err := s.identity.Keys().ModelDiscounts(ctx, key.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load discounts")
		return
	}
	key.ModelDiscounts = overrides

	models := make([]portalDiscountModel, 0, len(chains))
	for _, c := range chains {
		disc := s.chainDiscountsAt(r.Context(), c)
		row := portalDiscountModel{Model: c.Name, Supported: disc.Max() > 0}
		if !row.Supported {
			// No minimum ever applies here: the model runs at its set price.
			models = append(models, row)
			continue
		}
		row.EffectivePct = keyDiscountFloor(key, c.Name, disc)
		if pct, ok := overrides[store.NormalizeDiscountModel(c.Name)]; ok {
			row.OverridePct = &pct
		}
		models = append(models, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"default_pct": key.MinDiscountPct,
		"max_pct":     maxDiscountFloorPct,
		"models":      models,
	})
}

// handlePortalSetModelDiscount serves PUT /portal/api/discounts/models/{model}.
func (s *Server) handlePortalSetModelDiscount(w http.ResponseWriter, r *http.Request) {
	u, chain, ok := s.portalDiscountTarget(w, r)
	if !ok {
		return
	}
	model := chain.Name
	if s.chainDiscountsAt(r.Context(), chain).Max() <= 0 {
		writeError(w, http.StatusBadRequest, "model "+model+" has no discount estimate, so it takes no minimum discount")
		return
	}
	pct, ok := decodeDiscountPct(w, r)
	if !ok {
		return
	}
	if err := s.identity.Keys().SetModelDiscount(r.Context(), u.KeyID, model, pct); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save minimum discount")
		return
	}
	s.identity.InvalidateAuthCacheForKey(u.KeyID)
	writeJSON(w, http.StatusOK, map[string]any{"model": model, "override_pct": pct})
}

// handlePortalDeleteModelDiscount serves DELETE
// /portal/api/discounts/models/{model}: the model follows the default again.
func (s *Server) handlePortalDeleteModelDiscount(w http.ResponseWriter, r *http.Request) {
	u, chain, ok := s.portalDiscountTarget(w, r)
	if !ok {
		return
	}
	model := chain.Name
	if err := s.identity.Keys().DeleteModelDiscount(r.Context(), u.KeyID, model); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to reset minimum discount")
		return
	}
	s.identity.InvalidateAuthCacheForKey(u.KeyID)
	writeJSON(w, http.StatusOK, map[string]any{"model": model, "override_pct": nil})
}

// portalDiscountTarget resolves the signed-in user and the {model} path
// parameter, which must be a chain the key may call.
func (s *Server) portalDiscountTarget(w http.ResponseWriter, r *http.Request) (store.PortalUser, store.Chain, bool) {
	u, ok := s.portalUserOrError(w, r)
	if !ok {
		return store.PortalUser{}, store.Chain{}, false
	}
	model := strings.TrimSpace(chi.URLParam(r, "model"))
	key, err := s.identity.Get(r.Context(), u.KeyID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "key no longer exists")
			return store.PortalUser{}, store.Chain{}, false
		}
		writeError(w, http.StatusInternalServerError, "failed to load key")
		return store.PortalUser{}, store.Chain{}, false
	}
	chains, err := s.portalChains(r, key, u.PlanID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load models")
		return store.PortalUser{}, store.Chain{}, false
	}
	for _, c := range chains {
		if store.NormalizeDiscountModel(c.Name) == store.NormalizeDiscountModel(model) {
			return u, c, true
		}
	}
	writeError(w, http.StatusNotFound, "model not available to this key: "+model)
	return store.PortalUser{}, store.Chain{}, false
}

// portalChains is keyChains without chains under maintenance or hidden: the portal
// never shows those, even to keys that may still call a hidden one.
func (s *Server) portalChains(r *http.Request, key store.APIKey, planID string) ([]store.Chain, error) {
	chains, err := s.keyChains(r, key, planID)
	if err != nil {
		return nil, err
	}
	out := chains[:0]
	for _, c := range chains {
		if c.Listed() {
			out = append(out, c)
		}
	}
	return out, nil
}

// withoutUnlistedChains drops model entries that name a chain under
// maintenance or hidden (bare or with the chain: prefix), so the portal and
// the landing page do not show them. Wildcards and other entries are kept.
// On a lookup error the list is returned unchanged.
func (s *Server) withoutUnlistedChains(ctx context.Context, tenantID string, models []string) []string {
	if len(models) == 0 {
		return models
	}
	chains, err := s.chains.ListByTenant(ctx, tenantID)
	if err != nil {
		return models
	}
	unlisted := map[string]bool{}
	for _, c := range chains {
		if !c.Listed() {
			unlisted[strings.ToLower(c.Name)] = true
		}
	}
	if len(unlisted) == 0 {
		return models
	}
	out := make([]string, 0, len(models))
	for _, m := range models {
		name := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(m)), "chain:")
		if !unlisted[name] {
			out = append(out, m)
		}
	}
	return out
}

// keyChains lists the chains the key may call (its own or its plan's model
// access), sorted by name.
func (s *Server) keyChains(r *http.Request, key store.APIKey, planID string) ([]store.Chain, error) {
	ctx := r.Context()
	chains, err := s.chains.ListByTenant(ctx, tenantOf(key))
	if err != nil {
		return nil, err
	}
	allowed, _, err := s.identity.Keys().EffectiveAllowedModels(ctx, key.ID, planID)
	if err != nil {
		return nil, err
	}
	out := make([]store.Chain, 0, len(chains))
	for _, c := range chains {
		if len(allowed) == 0 || modelMatchesAny(c.Name, allowed) || modelMatchesAny("chain:"+c.Name, allowed) {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// chainMaxGuaranteedDiscount is the highest minimum discount (0..100) the
// chain can guarantee. It is 100 when any step routes through an
// upstream-cost slug (surplus-trusted, surplus-untrusted or surplus-any;
// Surplus refuses a request it cannot serve at the floor),
// mirroring how chains bind those slugs (per step, or
// chain-level slugs matched to a step's model). A step on the removed
// surplus-fast family still counts as 100: it used to guarantee the floor,
// and routing now drops it, so the floor keeps refusing rather than quietly
// letting a full-price step serve a key that asked for a discount.
// Otherwise it is the largest whole-percent discount among static discount
// steps, and 0 when none.
func chainMaxGuaranteedDiscount(c store.Chain) int {
	best := 0
	for _, st := range c.Steps {
		// A static step has its own price and never adopts a chain-level slug.
		// It guarantees only the discount it sets.
		if st.HasStaticPrice() {
			// A legacy discount on a cost-lookup provider is only an estimate
			// that settles at real cost, so it guarantees nothing.
			if connectors.CostLookupEnabled(st.Provider) {
				st = dispatch.ReconcileEstimate(st)
			}
			if st.DiscountPercent != nil {
				d := int(math.Floor(*st.DiscountPercent + 1e-9))
				best = max(best, min(d, 100))
			}
			continue
		}
		if market.IsUpstreamCostSlug(st.MarketSlug) || market.IsRetiredSurplusSlug(st.MarketSlug) {
			return 100
		}
		for _, slug := range c.MarketSlugs {
			if name, ok := market.CutUpstreamCostSlug(slug); ok && name == st.Model {
				return 100
			}
			if name, ok := strings.CutPrefix(slug, market.RetiredSurplusFastPrefix); ok && name == st.Model {
				return 100
			}
		}
	}
	return best
}

// portalUserOrError returns the signed-in portal user, writing the error
// response itself when there is none.
func (s *Server) portalUserOrError(w http.ResponseWriter, r *http.Request) (store.PortalUser, bool) {
	sub, ok := s.portalSubject(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "portal session required")
		return store.PortalUser{}, false
	}
	u, err := s.db.PortalUsers().GetBySub(r.Context(), portalGoogleSub(sub))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "no api key claimed")
			return store.PortalUser{}, false
		}
		writeError(w, http.StatusInternalServerError, "failed to load portal user")
		return store.PortalUser{}, false
	}
	return u, true
}

// decodeDiscountPct reads {"min_discount_pct": N} and checks N is a whole
// percent from 0 to maxDiscountFloorPct.
func decodeDiscountPct(w http.ResponseWriter, r *http.Request) (int, bool) {
	var body struct {
		MinDiscountPct json.Number `json:"min_discount_pct"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<10))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return 0, false
	}
	pct, err := strconv.Atoi(body.MinDiscountPct.String())
	if err != nil || pct < 0 || pct > maxDiscountFloorPct {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("min_discount_pct must be a whole number from 0 to %d", maxDiscountFloorPct))
		return 0, false
	}
	return pct, true
}
