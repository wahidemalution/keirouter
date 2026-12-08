package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

func (s *Server) mountTokenFamilies(r chi.Router) {
	r.Get("/token-packages/families", s.adminListTokenFamilies)
	r.Post("/token-packages/families", s.adminCreateTokenFamily)
	r.Put("/token-packages/families/{id}", s.adminUpdateTokenFamily)
	r.Delete("/token-packages/families/{id}", s.adminDeleteTokenFamily)
}

// writeCodedError writes the same error shape checkout uses for its coded
// refusals, so the dashboard reads one format.
func writeCodedError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{
		"message": msg, "type": errorType(status), "code": code,
	}})
}

type tokenFamilyChainRequest struct {
	ChainID       string          `json:"chain_id"`
	AllowedSteps  []store.StepRef `json:"allowed_steps"`
	AllowFallback bool            `json:"allow_fallback"`
}

type tokenFamilyRequest struct {
	Name    string                    `json:"name"`
	Enabled *bool                     `json:"enabled"`
	Sort    int                       `json:"sort"`
	Chains  []tokenFamilyChainRequest `json:"chains"`
}

// stepRefMatches reports whether ref names the chain step, by the same fields
// the gate matches on.
func stepRefMatches(ref store.StepRef, st store.ChainStep) bool {
	return !ref.Fallback && ref.Provider == st.Provider && ref.Model == st.Model &&
		ref.AccountID == st.AccountID && canonicalSlug(ref.MarketSlug) == canonicalSlug(st.MarketSlug)
}

// buildFamilyChains validates the requested chains against the live chains
// and turns them into stored rows. The fallback approval is written here and
// nowhere else: allow_fallback becomes AllowFallback together with a
// StepRef{Fallback:true} naming the chain's current fallback, and turning it
// off drops both. The returned message is non-empty on a bad request.
func buildFamilyChains(req []tokenFamilyChainRequest, chains map[string]store.Chain) ([]store.TokenFamilyChain, string) {
	out := make([]store.TokenFamilyChain, 0, len(req))
	seen := map[string]tokenFamilyChainRequest{}
	for _, rc := range req {
		id := strings.TrimSpace(rc.ChainID)
		if id == "" {
			return nil, "chain_id is required"
		}
		rc.ChainID = id
		if prev, dup := seen[id]; dup {
			if !reflect.DeepEqual(prev, rc) {
				return nil, fmt.Sprintf("chain %s is listed twice with different settings", id)
			}
			continue
		}
		seen[id] = rc
		chain, ok := chains[id]
		if !ok {
			return nil, fmt.Sprintf("chain %s not found", id)
		}
		row := store.TokenFamilyChain{ChainID: id, AllowFallback: rc.AllowFallback}
		have := map[store.StepRef]bool{}
		for _, ref := range rc.AllowedSteps {
			if ref.Fallback {
				return nil, "the fallback is allowed with allow_fallback, not as a step"
			}
			var found *store.ChainStep
			for i := range chain.Steps {
				if stepRefMatches(ref, chain.Steps[i]) {
					found = &chain.Steps[i]
					break
				}
			}
			if found == nil {
				return nil, fmt.Sprintf("step %s/%s is not a step of chain %s", ref.Provider, ref.Model, chain.Name)
			}
			norm := store.StepRef{Provider: found.Provider, Model: found.Model, AccountID: found.AccountID, MarketSlug: found.MarketSlug}
			if !have[norm] {
				have[norm] = true
				row.AllowedSteps = append(row.AllowedSteps, norm)
			}
		}
		if rc.AllowFallback {
			if len(row.AllowedSteps) == 0 {
				return nil, fmt.Sprintf("choose at least one step of chain %s to allow its fallback; an empty step list already allows all steps", chain.Name)
			}
			if chain.FallbackProvider == "" || chain.FallbackModel == "" {
				return nil, fmt.Sprintf("chain %s has no fallback", chain.Name)
			}
			row.AllowedSteps = append(row.AllowedSteps, store.StepRef{
				Provider: chain.FallbackProvider, Model: chain.FallbackModel, Fallback: true,
			})
		}
		out = append(out, row)
	}
	return out, ""
}

func (s *Server) tokenFamilyChainMap(ctx context.Context) (map[string]store.Chain, error) {
	list, err := s.chains.ListByTenant(ctx, store.DefaultTenantID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]store.Chain, len(list))
	for _, c := range list {
		m[c.ID] = c
	}
	return m, nil
}

func tokenFamilyChainView(fc store.TokenFamilyChain, chain store.Chain, found bool) map[string]any {
	allowed := make([]map[string]any, 0, len(fc.AllowedSteps))
	var fallbackRef *store.StepRef
	for i, ref := range fc.AllowedSteps {
		if ref.Fallback {
			fallbackRef = &fc.AllowedSteps[i]
			continue
		}
		missing := true
		for _, st := range chain.Steps {
			if found && stepRefMatches(ref, st) {
				missing = false
				break
			}
		}
		allowed = append(allowed, map[string]any{
			"provider": ref.Provider, "model": ref.Model, "account_id": ref.AccountID,
			"market_slug": ref.MarketSlug, "missing": missing,
		})
	}
	steps := make([]map[string]any, 0, len(chain.Steps))
	for _, st := range chain.Steps {
		steps = append(steps, map[string]any{
			"provider": st.Provider, "model": st.Model, "account_id": st.AccountID,
			"market_slug": st.MarketSlug, "display_name": st.DisplayName,
			"price_in": st.StaticInputPerM, "price_out": st.StaticOutputPerM,
		})
	}
	// The approval holds only while the chain's fallback is still the one
	// that was approved.
	fallbackMissing := fc.AllowFallback && (!found || fallbackRef == nil ||
		fallbackRef.Provider != chain.FallbackProvider || fallbackRef.Model != chain.FallbackModel)
	return map[string]any{
		"chain_id": fc.ChainID, "chain_name": chain.Name, "allowed_steps": allowed,
		"allow_fallback": fc.AllowFallback, "fallback_missing": fallbackMissing, "steps": steps,
		"fallback_provider": chain.FallbackProvider, "fallback_model": chain.FallbackModel,
	}
}

func (s *Server) tokenFamilyView(ctx context.Context, f store.TokenFamily, chains map[string]store.Chain, now time.Time) (map[string]any, error) {
	holders, err := s.db.TokenFamilyBalances().CountActiveByFamily(ctx, f.ID, now)
	if err != nil {
		return nil, err
	}
	views := make([]map[string]any, 0, len(f.Chains))
	for _, fc := range f.Chains {
		chain, ok := chains[fc.ChainID]
		views = append(views, tokenFamilyChainView(fc, chain, ok))
	}
	return map[string]any{
		"id": f.ID, "name": f.Name, "enabled": f.Enabled, "sort": f.Sort,
		"chains": views, "active_holders": holders,
	}, nil
}

func (s *Server) adminListTokenFamilies(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fams, err := s.db.TokenFamilies().List(ctx)
	if err == nil {
		var chains map[string]store.Chain
		if chains, err = s.tokenFamilyChainMap(ctx); err == nil {
			out := make([]map[string]any, 0, len(fams))
			now := time.Now()
			for _, f := range fams {
				var v map[string]any
				if v, err = s.tokenFamilyView(ctx, f, chains, now); err != nil {
					break
				}
				out = append(out, v)
			}
			if err == nil {
				writeJSON(w, http.StatusOK, out)
				return
			}
		}
	}
	writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
}

// chainOwnerConflict returns the name of another family that holds one of
// the chains, or "".
func (s *Server) chainOwnerConflict(ctx context.Context, familyID string, rows []store.TokenFamilyChain) (string, error) {
	fams, err := s.db.TokenFamilies().List(ctx)
	if err != nil {
		return "", err
	}
	for _, f := range fams {
		if f.ID == familyID {
			continue
		}
		for _, have := range f.Chains {
			for _, want := range rows {
				if have.ChainID == want.ChainID {
					return f.Name, nil
				}
			}
		}
	}
	return "", nil
}

func (s *Server) adminCreateTokenFamily(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	s.saveTokenFamily(w, r, store.TokenFamily{
		ID: uuid.NewString(), TenantID: store.DefaultTenantID, Enabled: true, CreatedAt: now,
	}, true)
}

func (s *Server) adminUpdateTokenFamily(w http.ResponseWriter, r *http.Request) {
	existing, err := s.db.TokenFamilies().Get(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "token family not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	s.saveTokenFamily(w, r, existing, false)
}

// saveTokenFamily applies the request to f and stores it. Every save drops
// the cached token key states: a family, chain or lock change must reach the
// next request, not the next cache expiry.
func (s *Server) saveTokenFamily(w http.ResponseWriter, r *http.Request, f store.TokenFamily, create bool) {
	ctx := r.Context()
	var body tokenFamilyRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	chains, err := s.tokenFamilyChainMap(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	rows, msg := buildFamilyChains(body.Chains, chains)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	other, err := s.chainOwnerConflict(ctx, f.ID, rows)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if other != "" {
		writeCodedError(w, http.StatusConflict, "chain_in_other_family", fmt.Sprintf("a chain is already in family %q", other))
		return
	}
	f.Name, f.Sort, f.Chains, f.UpdatedAt = name, body.Sort, rows, time.Now()
	if body.Enabled != nil {
		f.Enabled = *body.Enabled
	}
	if create {
		err = s.db.TokenFamilies().Create(ctx, f)
	} else {
		err = s.db.TokenFamilies().Update(ctx, f)
	}
	switch {
	case errors.Is(err, store.ErrChainInOtherFamily):
		writeCodedError(w, http.StatusConflict, "chain_in_other_family", "a chain is already in another family")
		return
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "token family not found")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	s.invalidateAllTokenSubs()
	v, err := s.tokenFamilyView(ctx, f, chains, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	status := http.StatusOK
	if create {
		status = http.StatusCreated
	}
	writeJSON(w, status, v)
}

func (s *Server) adminDeleteTokenFamily(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	if _, err := s.db.TokenFamilies().Get(ctx, id); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "token family not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	inUse, err := s.tokenFamilyInUse(ctx, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if inUse != "" {
		writeCodedError(w, http.StatusConflict, "family_in_use", "this family cannot be deleted: "+inUse)
		return
	}
	err = s.db.TokenFamilies().Delete(ctx, id)
	if errors.Is(err, store.ErrTokenFamilyInUse) {
		writeCodedError(w, http.StatusConflict, "family_in_use", "this family cannot be deleted: users hold an active balance in it")
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "token family not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	s.invalidateAllTokenSubs()
	w.WriteHeader(http.StatusNoContent)
}

// tokenFamilyInUse says why a family cannot be deleted, or returns "".
func (s *Server) tokenFamilyInUse(ctx context.Context, id string) (string, error) {
	n, err := s.db.TokenFamilyBalances().CountActiveByFamily(ctx, id, time.Now())
	if err != nil {
		return "", err
	}
	if n > 0 {
		return fmt.Sprintf("%d users hold an active balance in it", n), nil
	}
	pkgs, err := s.db.TokenPackages().List(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range pkgs {
		if p.FamilyID == id {
			return fmt.Sprintf("package %q belongs to it", p.Name), nil
		}
	}
	st, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		return "", err
	}
	if st.DefaultFamilyID == id {
		return "it is the default family of orders made before families existed", nil
	}
	return "", nil
}

// adminSubscriberBalances lists a token key's balances per family.
func (s *Server) adminSubscriberBalances(ctx context.Context, keyID string, names map[string]string, now time.Time) ([]map[string]any, error) {
	bals, err := s.db.TokenFamilyBalances().ListByKey(ctx, keyID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(bals))
	for _, b := range bals {
		var limit int64
		bud, err := s.budgets.Get(ctx, b.BudgetID)
		switch {
		case err == nil:
			limit = bud.LimitTokens
		case !errors.Is(err, store.ErrNotFound):
			return nil, err
		}
		_, used, err := s.db.Usage().SpendAndTokens(ctx, store.ScopeTokenFamily, b.ID, budget.PeriodStart("total", now))
		if err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"family_id": b.FamilyID, "family_name": names[b.FamilyID],
			"expires_at": b.ExpiresAt.UTC().Format(time.RFC3339), "active": now.Before(b.ExpiresAt),
			"used_tokens": used, "limit_tokens": limit, "tokens_left": displayRemaining(limit, used),
		})
	}
	return out, nil
}
