package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mydisha/keirouter/backend/internal/audit"
	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

func (s *Server) mountTokenPackages(r chi.Router) {
	s.mountTokenFamilies(r)
	s.mountTokenCoupons(r)
	r.Get("/token-packages/settings", s.adminGetTokenSettings)
	r.Put("/token-packages/settings", s.adminPutTokenSettings)
	r.Get("/token-packages/overview", s.adminTokenOverview)
	r.Get("/token-packages/users", s.adminListTokenUsers)
	r.Get("/token-packages/users/{sub}", s.adminGetTokenUser)
	r.Put("/token-packages/users/{sub}/discount", s.adminSetTokenUserDiscount)
	r.Put("/token-packages/users/{sub}/key-limit", s.adminSetTokenUserKeyLimit)
	r.Post("/token-packages/keys/{keyID}/toggle", s.adminToggleTokenKey)
	r.Post("/token-packages/keys/{keyID}/tokens", s.adminAdjustTokenKey)
	r.Get("/token-packages/keys/{keyID}/token-adjustments", s.adminListTokenAdjustments)
	r.Post("/token-packages/management-keys/{keyID}/toggle", s.adminToggleManagementKey)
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

// tokenOverviewDays is how many UTC days the overview usage chart covers,
// today included.
const tokenOverviewDays = 30

// adminTokenOverview returns the token package totals for the Overview tab:
// user and key counts, unspent tokens and daily usage of every token key.
// The subscriber counts are users holding at least one token key, those
// with an active key, and those whose keys are all disabled. Unspent tokens
// only count running family balances: an expired one forfeits its rest when
// the next package restarts the period.
func (s *Server) adminTokenOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now()
	users, active, disabled, keys, err := s.db.TokenKeys().TokenHolderCounts(ctx, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	used, unused, err := s.tokenBalanceTotals(ctx, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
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
		"subscribers_total":    users,
		"subscribers_active":   active,
		"subscribers_disabled": disabled,
		"token_keys_total":     keys,
		"unused_tokens":        unused,
		"used_tokens_total":    used,
		"used_tokens_range":    rangeTokens,
		"range_days":           tokenOverviewDays,
		"daily":                series,
	})
}

// tokenBalanceTotals sums the tokens used by every token key's family
// balances, and the tokens still left on the balances running at now.
func (s *Server) tokenBalanceTotals(ctx context.Context, now time.Time) (used, unused int64, err error) {
	all, err := s.db.TokenKeys().List(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, k := range all {
		bals, err := s.db.TokenFamilyBalances().ListByKey(ctx, k.KeyID)
		if err != nil {
			return 0, 0, err
		}
		for _, b := range bals {
			_, u, err := s.db.Usage().SpendAndTokens(ctx, store.ScopeTokenFamily, b.ID, budget.PeriodStart("total", now))
			if err != nil {
				return 0, 0, err
			}
			used += u
			if !now.Before(b.ExpiresAt) {
				continue
			}
			bud, err := s.budgets.Get(ctx, b.BudgetID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return 0, 0, err
			}
			unused += max(0, bud.LimitTokens-u)
		}
	}
	return used, unused, nil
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

// Audit actions of the per-user token settings an admin edits. They are
// recorded with the values, apart from the auditAdmin row that only names
// the body fields.
const (
	tokenUserDiscountAction = "token_user.discount"
	tokenUserKeyLimitAction = "token_user.key_limit"
)

const (
	tokenUsersDefaultLimit = 20
	tokenUsersMaxPage      = 1_000_000
	maxTokenUserQueryLen   = 200
	maxGoogleSubLen        = 255
	maxAdminReasonLen      = 500
	// adminUserOrdersLimit is how many of a user's newest orders the admin
	// user detail shows.
	adminUserOrdersLimit = 100
	tokenUserSpendWindow = 30 * 24 * time.Hour
)

var (
	errTokenUserNotFound = newAPIErr(http.StatusNotFound, "user_not_found", "token package user not found")
	errInvalidQuery      = newAPIErr(http.StatusBadRequest, "invalid_query", "the search has up to 200 characters, without control characters")
	errInvalidPage       = newAPIErr(http.StatusBadRequest, "invalid_page", "page must be a whole number from 1")
	errInvalidListLimit  = newAPIErr(http.StatusBadRequest, "invalid_limit", "limit must be a whole number from 1")
	errInvalidDiscount   = newAPIErr(http.StatusBadRequest, "invalid_discount", "discount_pct must be a whole number from 0 to 90")
	errInvalidKeyLimit   = newAPIErr(http.StatusBadRequest, "invalid_key_limit", "token_key_limit must be 0 (the default, 100) or a whole number from 1 to 10000")
	errReasonRequired    = newAPIErr(http.StatusBadRequest, "reason_required", "a reason is required")
	errReasonTooLong     = newAPIErr(http.StatusBadRequest, "reason_too_long", "the reason must be 500 characters or fewer")
)

// tokenUserJSON is one user in the admin token users list.
type tokenUserJSON struct {
	GoogleSub      string `json:"google_sub"`
	Email          string `json:"email"`
	TokenKeys      int    `json:"token_keys"`
	TokenKeyLimit  int    `json:"token_key_limit"`
	ActiveKeys     int    `json:"active_keys"`
	ManagementKeys int    `json:"management_keys"`
	Spend30dIDR    int64  `json:"spend_30d_idr"`
	DiscountPct    int    `json:"discount_pct"`
}

func tokenUserJSONOf(u store.TokenUserSummary) tokenUserJSON {
	return tokenUserJSON{
		GoogleSub: u.GoogleSub, Email: u.Email, TokenKeys: u.TokenKeys, TokenKeyLimit: u.TokenKeyLimit,
		ActiveKeys: u.ActiveKeys, ManagementKeys: u.ManagementKeys, Spend30dIDR: u.Spend30dIDR, DiscountPct: u.DiscountPct,
	}
}

// validGoogleSub reports whether sub, taken from a URL, can name a user.
func validGoogleSub(sub string) bool {
	return sub != "" && len(sub) <= maxGoogleSubLen && cleanClientText(sub)
}

// positiveQueryInt reads the whole number query parameter name, def when it
// is absent, and false when it is not a number from 1 to max.
func positiveQueryInt(r *http.Request, name string, def, max int) (int, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > max {
		return 0, false
	}
	return n, true
}

// adminListTokenUsers returns a page of the users holding token or
// management keys, by email. q searches emails and key displays and names,
// and also finds portal users without keys.
// A limit above the cap is cut to it.
func (s *Server) adminListTokenUsers(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > maxTokenUserQueryLen || !cleanClientText(q) {
		writeAPIErr(w, errInvalidQuery)
		return
	}
	limit, ok := positiveQueryInt(r, "limit", tokenUsersDefaultLimit, int(^uint(0)>>1))
	if !ok {
		writeAPIErr(w, errInvalidListLimit)
		return
	}
	limit = min(limit, tokenListMaxLimit)
	page, ok := positiveQueryInt(r, "page", 1, tokenUsersMaxPage)
	if !ok {
		writeAPIErr(w, errInvalidPage)
		return
	}
	now := time.Now()
	users, total, err := s.db.TokenKeys().PageTokenUsers(r.Context(), q, (page-1)*limit, limit, now, now.Add(-tokenUserSpendWindow))
	if err != nil {
		writeAPIErr(w, s.internalAPIErr(err))
		return
	}
	out := make([]tokenUserJSON, 0, len(users))
	for _, u := range users {
		out = append(out, tokenUserJSONOf(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out, "total": total})
}

// adminGetTokenUser returns one user with all their token keys, their
// management keys and their newest token orders.
func (s *Server) adminGetTokenUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sub := chi.URLParam(r, "sub")
	if !validGoogleSub(sub) {
		writeAPIErr(w, errTokenUserNotFound)
		return
	}
	now := time.Now()
	u, err := s.db.TokenKeys().TokenUser(ctx, sub, now, now.Add(-tokenUserSpendWindow))
	if errors.Is(err, store.ErrNotFound) {
		writeAPIErr(w, errTokenUserNotFound)
		return
	}
	if err != nil {
		writeAPIErr(w, s.internalAPIErr(err))
		return
	}
	listed, _, err := s.db.TokenKeys().PageBySub(ctx, sub, "", store.PageCursor{}, store.MaxTokenKeyLimit)
	if err != nil {
		writeAPIErr(w, s.internalAPIErr(err))
		return
	}
	keys := make([]tokenKeyView, 0, len(listed))
	for _, k := range listed {
		v, err := s.tokenKeyViewOf(ctx, k.TokenKey, k.Display, k.Disabled, now)
		if err != nil {
			writeAPIErr(w, s.internalAPIErr(err))
			return
		}
		keys = append(keys, v)
	}
	mgmt, aerr := s.listManagementKeys(ctx, sub)
	if aerr != nil {
		writeAPIErr(w, aerr)
		return
	}
	orders, _, err := s.db.PaymentOrders().PageTokenOrdersBySub(ctx, sub, store.PageCursor{}, adminUserOrdersLimit)
	if err != nil {
		writeAPIErr(w, s.internalAPIErr(err))
		return
	}
	names, err := s.tokenPackageNames(ctx)
	if err != nil {
		writeAPIErr(w, s.internalAPIErr(err))
		return
	}
	views := make([]tokenOrderView, 0, len(orders))
	for _, o := range orders {
		views = append(views, tokenOrderViewOf(o, names))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": tokenUserJSONOf(u), "token_keys": keys, "management_keys": mgmt, "orders": views,
	})
}

// adminToggleTokenKey disables a token key as an admin, or enables it when
// it is disabled by anyone. The owner cannot lift an admin disable.
func (s *Server) adminToggleTokenKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	keyID := chi.URLParam(r, "keyID")
	if !validClientID(keyID) {
		writeAPIErr(w, errKeyNotFound)
		return
	}
	tk, err := s.db.TokenKeys().Get(ctx, keyID)
	if err == nil {
		var key store.APIKey
		if key, err = s.identity.Get(ctx, keyID); err == nil {
			disabled := !(key.Disabled || tk.AdminDisabled)
			if err = s.setTokenKeyAdminDisabled(ctx, keyID, disabled); err == nil {
				writeJSON(w, http.StatusOK, map[string]any{"disabled": disabled})
				return
			}
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		writeAPIErr(w, errKeyNotFound)
		return
	}
	writeAPIErr(w, s.internalAPIErr(err))
}

// adminToggleManagementKey is adminToggleTokenKey for a management key.
func (s *Server) adminToggleManagementKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	keyID := chi.URLParam(r, "keyID")
	if !validClientID(keyID) {
		writeAPIErr(w, errKeyNotFound)
		return
	}
	mk, err := s.db.ManagementKeys().Get(ctx, keyID)
	if err == nil {
		var key store.APIKey
		if key, err = s.identity.Get(ctx, keyID); err == nil {
			disabled := !(key.Disabled || mk.AdminDisabled)
			if err = s.setManagementKeyAdminDisabled(ctx, keyID, disabled); err == nil {
				writeJSON(w, http.StatusOK, map[string]any{"disabled": disabled})
				return
			}
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		writeAPIErr(w, errKeyNotFound)
		return
	}
	writeAPIErr(w, s.internalAPIErr(err))
}

// adminSetKeyDisabled is the dashboard's disable or enable of any api key.
// For a token key or a management key it is an admin disable, which the
// owner cannot lift.
func (s *Server) adminSetKeyDisabled(ctx context.Context, keyID string, disabled bool) error {
	if _, err := s.db.TokenKeys().Get(ctx, keyID); err == nil {
		return s.setTokenKeyAdminDisabled(ctx, keyID, disabled)
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if _, err := s.db.ManagementKeys().Get(ctx, keyID); err == nil {
		return s.setManagementKeyAdminDisabled(ctx, keyID, disabled)
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return s.identity.SetDisabled(ctx, keyID, disabled)
}

// adminReason cleans the reason of an admin edit: control characters and
// invalid bytes are dropped and the ends trimmed. It must then hold 1 to
// 500 characters.
func adminReason(raw string) (string, *apiErr) {
	reason := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(raw, "")))
	if reason == "" {
		return "", errReasonRequired
	}
	if utf8.RuneCountInString(reason) > maxAdminReasonLen {
		return "", errReasonTooLong
	}
	return reason, nil
}

// auditTokenUserEdit records an admin's change of a user's token setting
// with its values. Only successful changes reach it; refusals are in the
// auditAdmin row of the request.
func (s *Server) auditTokenUserEdit(r *http.Request, action, sub string, details map[string]string) {
	if s.audit == nil {
		return
	}
	ev := s.auditEvent(r)
	ev.Action, ev.ResourceType, ev.ResourceID = action, "token-packages", sub
	ev.StatusCode, ev.Outcome = http.StatusOK, audit.OutcomeSuccess
	for k, v := range details {
		ev.Details[k] = v
	}
	s.audit.Record(ev)
}

// adminSetTokenUserDiscount sets the percent taken off a user's token
// package prices. Past orders and open checkouts keep the price they have.
func (s *Server) adminSetTokenUserDiscount(w http.ResponseWriter, r *http.Request) {
	sub := chi.URLParam(r, "sub")
	if !validGoogleSub(sub) {
		writeAPIErr(w, errTokenUserNotFound)
		return
	}
	var body struct {
		DiscountPct *int   `json:"discount_pct"`
		Reason      string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.DiscountPct == nil || *body.DiscountPct < 0 || *body.DiscountPct > store.MaxTokenDiscountPct {
		writeAPIErr(w, errInvalidDiscount)
		return
	}
	reason, aerr := adminReason(body.Reason)
	if aerr != nil {
		writeAPIErr(w, aerr)
		return
	}
	before, err := s.db.PortalUsers().SwapTokenDiscountPct(r.Context(), sub, *body.DiscountPct)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeAPIErr(w, errTokenUserNotFound)
		return
	case errors.Is(err, store.ErrInvalidDiscount):
		writeAPIErr(w, errInvalidDiscount)
		return
	case err != nil:
		writeAPIErr(w, s.internalAPIErr(err))
		return
	}
	s.auditTokenUserEdit(r, tokenUserDiscountAction, sub, map[string]string{
		"discount_before": strconv.Itoa(before), "discount_after": strconv.Itoa(*body.DiscountPct), "reason": reason,
	})
	writeJSON(w, http.StatusOK, map[string]any{"google_sub": sub, "discount_pct": *body.DiscountPct})
}

// adminSetTokenUserKeyLimit sets how many token keys a user may hold (0 is
// the default). A limit below the user's count only refuses new keys.
func (s *Server) adminSetTokenUserKeyLimit(w http.ResponseWriter, r *http.Request) {
	sub := chi.URLParam(r, "sub")
	if !validGoogleSub(sub) {
		writeAPIErr(w, errTokenUserNotFound)
		return
	}
	var body struct {
		TokenKeyLimit *int   `json:"token_key_limit"`
		Reason        string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.TokenKeyLimit == nil || *body.TokenKeyLimit < 0 || *body.TokenKeyLimit > store.MaxTokenKeyLimit {
		writeAPIErr(w, errInvalidKeyLimit)
		return
	}
	reason, aerr := adminReason(body.Reason)
	if aerr != nil {
		writeAPIErr(w, aerr)
		return
	}
	before, err := s.db.PortalUsers().SwapTokenKeyLimit(r.Context(), sub, *body.TokenKeyLimit)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeAPIErr(w, errTokenUserNotFound)
		return
	case errors.Is(err, store.ErrInvalidKeyLimit):
		writeAPIErr(w, errInvalidKeyLimit)
		return
	case err != nil:
		writeAPIErr(w, s.internalAPIErr(err))
		return
	}
	s.auditTokenUserEdit(r, tokenUserKeyLimitAction, sub, map[string]string{
		"limit_before": strconv.Itoa(before), "limit_after": strconv.Itoa(*body.TokenKeyLimit), "reason": reason,
	})
	writeJSON(w, http.StatusOK, map[string]any{"google_sub": sub, "token_key_limit": *body.TokenKeyLimit})
}
