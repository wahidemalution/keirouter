package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

func (s *Server) mountTokenPackages(r chi.Router) {
	s.mountTokenFamilies(r)
	r.Get("/token-packages/settings", s.adminGetTokenSettings)
	r.Put("/token-packages/settings", s.adminPutTokenSettings)
	r.Get("/token-packages/overview", s.adminTokenOverview)
	r.Get("/token-packages/subscriptions", s.adminListTokenSubscriptions)
	r.Post("/token-packages/subscriptions/{sub}/key/toggle", s.adminToggleTokenKey)
	r.Post("/token-packages/subscriptions/{sub}/tokens", s.adminAdjustTokenKey)
	r.Get("/token-packages/subscriptions/{sub}/token-adjustments", s.adminListTokenAdjustments)
	r.Get("/token-packages/subscriptions/{sub}/orders", s.adminListTokenSubscriberOrders)
	r.Get("/token-packages", s.adminListTokenPackages)
	r.Post("/token-packages", s.adminCreateTokenPackage)
	r.Put("/token-packages/{id}", s.adminUpdateTokenPackage)
	r.Delete("/token-packages/{id}", s.adminDeleteTokenPackage)
}

// isTokenPlan reports whether planID is the plan reserved for token package
// keys. Such a key carries a token budget and an expiry, so putting a PAYG
// key on that plan would leave it without either.
func (s *Server) isTokenPlan(ctx context.Context, planID string) (bool, error) {
	if planID == "" {
		return false, nil
	}
	st, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		return false, err
	}
	return planID == st.PlanID, nil
}

const tokenPlanReservedMsg = "this plan is reserved for token packages"

// tokenPlanInvalid explains why plan cannot serve as the token plan, or
// returns "". An empty model list or a zero limit means unrestricted.
func tokenPlanInvalid(plan store.Plan) string {
	models := 0
	for _, m := range store.GetPlanAllowedModels(plan) {
		if strings.TrimSpace(m) != "" {
			models++
		}
	}
	switch {
	case models == 0:
		return "allowed_models must not be empty for the token package plan"
	case plan.RPMLimit < 1:
		return "rpm_limit must be at least 1 for the token package plan"
	case plan.ConcurrencyLimit < 1:
		return "concurrency_limit must be at least 1 for the token package plan"
	}
	return ""
}

// refuseTokenKeyCredit writes 409 and reports true when keyID is a token
// package key: those keys carry a token budget and never PAYG credit.
func (s *Server) refuseTokenKeyCredit(ctx context.Context, w http.ResponseWriter, keyID string) bool {
	return s.refuseTokenKey(ctx, w, keyID, "credit cannot be added to a token package key")
}

// refuseTokenKey writes 409 with msg and reports true when keyID is a token
// package key.
func (s *Server) refuseTokenKey(ctx context.Context, w http.ResponseWriter, keyID, msg string) bool {
	isToken, err := s.isTokenKey(ctx, keyID)
	switch {
	case err != nil:
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return true
	case isToken:
		writeError(w, http.StatusConflict, msg)
		return true
	}
	return false
}

func tokenPackageView(p store.TokenPackage) map[string]any {
	return map[string]any{
		"id": p.ID, "name": p.Name, "kind": string(p.Kind), "tokens": p.Tokens, "days": p.Days,
		"price_idr": p.PriceIDR, "enabled": p.Enabled, "featured": p.Featured, "sort": p.Sort,
		"rpm_limit": p.RPMLimit, "concurrency_limit": p.ConcurrencyLimit,
		"family_id": p.FamilyID,
	}
}

// optionalLimit is a package limit field in a request: absent keeps the
// stored value, null clears it (the package follows the token plan), and a
// number sets it.
type optionalLimit struct {
	set   bool
	value *int64
}

func (o *optionalLimit) UnmarshalJSON(b []byte) error {
	o.set = true
	if string(b) == "null" {
		o.value = nil
		return nil
	}
	var n int64
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	o.value = &n
	return nil
}

type tokenPackageRequest struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Tokens   int64  `json:"tokens"`
	Days     int    `json:"days"`
	PriceIDR int64  `json:"price_idr"`
	Enabled  *bool  `json:"enabled"`
	Featured *bool  `json:"featured"`
	Sort     int    `json:"sort"`
	// RPMLimit and ConcurrencyLimit are the package's own key limits.
	RPMLimit         optionalLimit `json:"rpm_limit"`
	ConcurrencyLimit optionalLimit `json:"concurrency_limit"`
	// FamilyID is the family the package credits. Absent keeps the stored
	// one; an empty string clears it.
	FamilyID *string `json:"family_id"`
}

// applyFamily sets p's family from body and checks it. A package without a
// family cannot be on sale: checkout answers it with family_not_on_sale, so
// the admin is refused the same way up front. It writes the error response
// itself and reports whether the package may be saved.
func (s *Server) applyPackageFamily(ctx context.Context, w http.ResponseWriter, body tokenPackageRequest, p *store.TokenPackage) bool {
	if body.FamilyID != nil {
		id := strings.TrimSpace(*body.FamilyID)
		if id != "" {
			if _, err := s.db.TokenFamilies().Get(ctx, id); errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusBadRequest, "family not found")
				return false
			} else if err != nil {
				writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
				return false
			}
		}
		p.FamilyID = id
	}
	if p.Enabled && p.FamilyID == "" {
		writeCodedError(w, http.StatusConflict, "family_not_on_sale", "a package needs a family before it can be on sale")
		return false
	}
	return true
}

// apply validates body and writes it onto p. A days package carries no
// tokens, so tokens is zeroed for it.
func (body tokenPackageRequest) apply(p *store.TokenPackage) error {
	name := strings.TrimSpace(body.Name)
	if name == "" {
		return errors.New("name is required")
	}
	if body.Days < 1 {
		return errors.New("days must be at least 1")
	}
	if body.PriceIDR <= 0 {
		return errors.New("price_idr must be positive")
	}
	for _, l := range []struct {
		field string
		v     optionalLimit
	}{{"rpm_limit", body.RPMLimit}, {"concurrency_limit", body.ConcurrencyLimit}} {
		if l.v.value != nil && *l.v.value < 1 {
			return fmt.Errorf("%s must be at least 1, or null to follow the token plan", l.field)
		}
	}
	kind := store.TokenPackageKind(body.Kind)
	switch kind {
	case store.TokenPackageTokens:
		if body.Tokens <= 0 {
			return errors.New("tokens must be positive for a tokens package")
		}
		p.Tokens = body.Tokens
		if body.RPMLimit.set {
			p.RPMLimit = body.RPMLimit.value
		}
		if body.ConcurrencyLimit.set {
			p.ConcurrencyLimit = body.ConcurrencyLimit.value
		}
	case store.TokenPackageDays:
		// A days package only extends time, so it carries no limits.
		p.Tokens = 0
		p.RPMLimit, p.ConcurrencyLimit = nil, nil
	default:
		return errors.New("kind must be tokens or days")
	}
	p.Name, p.Kind, p.Days, p.PriceIDR, p.Sort = name, kind, body.Days, body.PriceIDR, body.Sort
	if body.Enabled != nil {
		p.Enabled = *body.Enabled
	}
	if body.Featured != nil {
		p.Featured = *body.Featured
	}
	return nil
}

func (s *Server) adminListTokenPackages(w http.ResponseWriter, r *http.Request) {
	pkgs, err := s.db.TokenPackages().List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	out := make([]map[string]any, 0, len(pkgs))
	for _, p := range pkgs {
		out = append(out, tokenPackageView(p))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) adminCreateTokenPackage(w http.ResponseWriter, r *http.Request) {
	var body tokenPackageRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	now := time.Now()
	p := store.TokenPackage{ID: uuid.NewString(), TenantID: store.DefaultTenantID, CreatedAt: now, UpdatedAt: now}
	if err := body.apply(&p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.applyPackageFamily(r.Context(), w, body, &p) {
		return
	}
	if err := s.db.TokenPackages().Create(r.Context(), p); err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	writeJSON(w, http.StatusCreated, tokenPackageView(p))
}

func (s *Server) adminUpdateTokenPackage(w http.ResponseWriter, r *http.Request) {
	var body tokenPackageRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	repo := s.db.TokenPackages()
	p, err := repo.Get(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "package not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if err := body.apply(&p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.applyPackageFamily(r.Context(), w, body, &p) {
		return
	}
	p.UpdatedAt = time.Now()
	if err := repo.Update(r.Context(), p); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "package not found")
			return
		}
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	writeJSON(w, http.StatusOK, tokenPackageView(p))
}

func (s *Server) adminDeleteTokenPackage(w http.ResponseWriter, r *http.Request) {
	err := s.db.TokenPackages().Delete(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "package not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// tokenPlanModels returns the token plan's allowed models, never nil.
func tokenPlanModels(plan store.Plan) []string {
	if m := store.GetPlanAllowedModels(plan); m != nil {
		return m
	}
	return []string{}
}

func tokenSettingsView(st tokenpkg.Settings, plan store.Plan) map[string]any {
	return map[string]any{
		"enabled": st.Enabled, "default_family_id": st.DefaultFamilyID, "allowed_models": tokenPlanModels(plan),
		"rpm_limit": plan.RPMLimit, "concurrency_limit": plan.ConcurrencyLimit,
	}
}

func (s *Server) adminGetTokenSettings(w http.ResponseWriter, r *http.Request) {
	st, err := tokenpkg.Load(r.Context(), s.db.Settings())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	plan, err := s.db.Plans().Get(r.Context(), st.PlanID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	writeJSON(w, http.StatusOK, tokenSettingsView(st, plan))
}

// adminPutTokenSettings updates the sale switch and the token plan's rate
// limits. The models a family serves come from its chains, so the plan's
// model list is not edited here. Fields left out keep their value. The plan itself
// cannot be changed here.
func (s *Server) adminPutTokenSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
		// AllowedModels is still accepted from older dashboards and ignored.
		AllowedModels    json.RawMessage `json:"allowed_models"`
		RPMLimit         *int64          `json:"rpm_limit"`
		ConcurrencyLimit *int64          `json:"concurrency_limit"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	st, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	plan, err := s.db.Plans().Get(ctx, st.PlanID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "token plan not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if body.Enabled != nil {
		st.Enabled = *body.Enabled
	}
	if body.RPMLimit != nil {
		plan.RPMLimit = *body.RPMLimit
	}
	if body.ConcurrencyLimit != nil {
		plan.ConcurrencyLimit = *body.ConcurrencyLimit
	}
	if body.RPMLimit != nil || body.ConcurrencyLimit != nil {
		if msg := tokenPlanInvalid(plan); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		plan.UpdatedAt = time.Now()
		if err := s.db.Plans().Update(ctx, plan); err != nil {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
			return
		}
	}
	if err := tokenpkg.Save(ctx, s.db.Settings(), st); err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	writeJSON(w, http.StatusOK, tokenSettingsView(st, plan))
}

// tokenSubscriberRow is one subscriber with their key state and token usage.
// sub is the user's oldest token key: the subscriber views know one key per
// user.
type tokenSubscriberRow struct {
	sub         store.TokenKey
	email       string
	keyDisplay  string
	disabled    bool
	used, limit int64
	active      bool
}

// remaining is the tokens the subscriber can still spend, never negative.
func (r tokenSubscriberRow) remaining() int64 { return max(0, r.limit-r.used) }

func (s *Server) tokenSubscriberRows(ctx context.Context, now time.Time) ([]tokenSubscriberRow, error) {
	all, err := s.db.TokenKeys().List(ctx)
	if err != nil {
		return nil, err
	}
	oldest := make(map[string]store.TokenKey, len(all))
	for _, k := range all {
		o, seen := oldest[k.GoogleSub]
		if !seen || k.CreatedAt.Before(o.CreatedAt) || (k.CreatedAt.Equal(o.CreatedAt) && k.KeyID < o.KeyID) {
			oldest[k.GoogleSub] = k
		}
	}
	subs := make([]store.TokenKey, 0, len(oldest))
	for _, k := range all {
		if oldest[k.GoogleSub].KeyID == k.KeyID {
			subs = append(subs, k)
		}
	}
	users, err := s.db.PortalUsers().List(ctx)
	if err != nil {
		return nil, err
	}
	emails := make(map[string]string, len(users))
	for _, u := range users {
		emails[u.GoogleSub] = u.Email
	}
	out := make([]tokenSubscriberRow, 0, len(subs))
	for _, sub := range subs {
		key, err := s.identity.Get(ctx, sub.KeyID)
		if err != nil {
			return nil, err
		}
		used, limit, err := s.tokenUsage(ctx, sub.KeyID, now)
		if err != nil {
			return nil, err
		}
		out = append(out, tokenSubscriberRow{
			sub: sub, email: emails[sub.GoogleSub], keyDisplay: key.Display, disabled: key.Disabled,
			used: used, limit: limit, active: now.Before(sub.ExpiresAt),
		})
	}
	return out, nil
}

func (s *Server) adminListTokenSubscriptions(w http.ResponseWriter, r *http.Request) {
	rows, err := s.tokenSubscriberRows(r.Context(), time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	fams, err := s.db.TokenFamilies().List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	names := make(map[string]string, len(fams))
	for _, f := range fams {
		names[f.ID] = f.Name
	}
	now := time.Now()
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		balances, err := s.adminSubscriberBalances(r.Context(), row.sub.KeyID, names, now)
		if err != nil {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
			return
		}
		out = append(out, map[string]any{
			"balances":   balances,
			"google_sub": row.sub.GoogleSub, "email": row.email, "key_id": row.sub.KeyID,
			"key_display": row.keyDisplay, "used_tokens": row.used, "limit_tokens": row.limit,
			"expires_at": row.sub.ExpiresAt.UTC().Format(time.RFC3339), "active": row.active,
			"disabled": row.disabled,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// tokenOverviewDays is how many UTC days the overview usage chart covers,
// today included.
const tokenOverviewDays = 30

// adminTokenOverview returns the token package totals for the Overview tab:
// subscriber counts, unspent tokens and daily usage of every token key.
// Unspent tokens only count active subscriptions: an expired one forfeits
// its rest when the next package restarts the period.
func (s *Server) adminTokenOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now()
	rows, err := s.tokenSubscriberRows(ctx, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	var active, disabled, unused, used int64
	for _, row := range rows {
		used += row.used
		if row.disabled {
			disabled++
		}
		if row.active {
			active++
			unused += row.remaining()
		}
	}
	first := now.UTC().AddDate(0, 0, -(tokenOverviewDays - 1))
	days, err := s.db.TokenKeys().DailyTokens(ctx, first.Format("2006-01-02"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	byDay := make(map[string]int64, len(days))
	for _, d := range days {
		byDay[d.Day] = d.Tokens
	}
	series := make([]map[string]any, 0, tokenOverviewDays)
	var rangeTokens int64
	for i := range tokenOverviewDays {
		day := first.AddDate(0, 0, i).Format("2006-01-02")
		rangeTokens += byDay[day]
		series = append(series, map[string]any{"day": day, "tokens": byDay[day]})
	}
	upstream, err := s.tokenUpstreamCostView(ctx, first)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"upstream_cost":        upstream,
		"subscribers_total":    len(rows),
		"subscribers_active":   active,
		"subscribers_disabled": disabled,
		"unused_tokens":        unused,
		"used_tokens_total":    used,
		"used_tokens_range":    rangeTokens,
		"range_days":           tokenOverviewDays,
		"daily":                series,
	})
}

// adminToggleTokenKey flips the disabled flag of a subscriber's token key
// (their oldest, while this route is keyed by user).
func (s *Server) adminToggleTokenKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sub, err := s.oldestTokenKey(ctx, chi.URLParam(r, "sub"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "token subscription not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	key, err := s.identity.Get(ctx, sub.KeyID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	disabled := !key.Disabled
	if err := s.identity.SetDisabled(ctx, sub.KeyID, disabled); err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"disabled": disabled})
}

// tokenUpstreamCostView is what token package usage cost at the upstream
// providers before markup: all-time, since rangeStart, and per provider.
func (s *Server) tokenUpstreamCostView(ctx context.Context, rangeStart time.Time) (map[string]any, error) {
	costs, err := s.db.TokenKeys().UpstreamCost(ctx, rangeStart)
	if err != nil {
		return nil, err
	}
	var total, inRange, pending, unpriced int64
	providers := make([]map[string]any, 0, len(costs))
	for _, c := range costs {
		total += c.TotalNanos
		inRange += c.RangeNanos
		pending += c.Pending
		unpriced += c.Unpriced
		providers = append(providers, map[string]any{
			"provider": c.Provider, "total_usd": nanosToUSD(c.TotalNanos), "range_usd": nanosToUSD(c.RangeNanos),
			"pending_requests": c.Pending, "unpriced_requests": c.Unpriced,
		})
	}
	return map[string]any{
		"total_usd": nanosToUSD(total), "range_usd": nanosToUSD(inRange),
		"pending_requests": pending, "unpriced_requests": unpriced, "providers": providers,
	}, nil
}

// adminListTokenSubscriberOrders returns one portal user's token package
// orders, newest first, with what each order bought, for auditing a balance.
func (s *Server) adminListTokenSubscriberOrders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	googleSub := chi.URLParam(r, "sub")
	if _, err := s.oldestTokenKey(ctx, googleSub); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "token subscription not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	orders, err := s.db.PaymentOrders().ListTokenOrdersBySub(ctx, googleSub)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	pkgs, err := s.db.TokenPackages().List(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	byID := make(map[string]store.TokenPackage, len(pkgs))
	for _, p := range pkgs {
		byID[p.ID] = p
	}
	out := make([]map[string]any, 0, len(orders))
	for _, o := range orders {
		live, found := byID[o.TokenPackageID]
		kind, tokens, days := o.TokenKind, o.TokenAmount, o.TokenDays
		if kind == "" && found {
			// Orders made before checkout copied the package.
			kind, tokens, days = string(live.Kind), live.Tokens, live.Days
		}
		out = append(out, map[string]any{
			"order_id": o.ID, "status": string(o.Status), "amount_idr": o.AmountIDR,
			"package_id": o.TokenPackageID, "package_name": live.Name,
			"token_kind": kind, "tokens": tokens, "days": days,
			"provider_payment_id": o.ProviderPaymentID, "actor": o.Actor,
			"created_at": o.CreatedAt, "paid_at": o.PaidAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": out})
}
