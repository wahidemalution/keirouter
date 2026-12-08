package gateway

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/payment"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// tokenOnSale reports whether token packages can be bought right now.
func (s *Server) tokenOnSale(st tokenpkg.Settings) bool {
	return st.Enabled && s.cfg.Payment.Enabled && s.paymentClient != nil
}

// handlePortalTokenPackages lists the enabled token packages, the models
// token keys may call and the terms version checkout needs. Packages and
// models are empty while the product is off. It needs no
// session so the public page can show them before sign-in. The catalog shows
// whenever the product is enabled, even while payment is off; on_sale tells
// whether checkout is open. A disabled family's packages are listed only for
// a portal session that holds an active balance in it, the same rule
// checkoutFamily applies.
func (s *Server) handlePortalTokenPackages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	var pkgs []store.TokenPackage
	models := []string{}
	// The token plan's per-key limits, as set on the admin page; null when
	// unknown or unlimited.
	var rpm, concurrency any
	if st.Enabled {
		plan, err := s.db.Plans().Get(ctx, st.PlanID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
			return
		}
		models = tokenPlanModels(plan)
		if plan.RPMLimit > 0 {
			rpm = plan.RPMLimit
		}
		if plan.ConcurrencyLimit > 0 {
			concurrency = plan.ConcurrencyLimit
		}
		if pkgs, err = s.db.TokenPackages().List(ctx); err != nil {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
			return
		}
	}
	famInfo := map[string]map[string]any{}
	if len(pkgs) > 0 {
		held, err := s.activeHeldFamilies(r, time.Now())
		if err != nil {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
			return
		}
		if len(held) > 0 {
			// The list now depends on who asks.
			w.Header().Set("Cache-Control", "private, no-store")
		}
		if famInfo, err = s.sellableFamilyInfo(ctx, held); err != nil {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
			return
		}
	}
	out := make([]map[string]any, 0, len(pkgs))
	for _, p := range pkgs {
		fam, listed := famInfo[p.FamilyID]
		if !p.Enabled || !listed {
			continue
		}
		item := map[string]any{
			"id": p.ID, "name": p.Name, "kind": string(p.Kind), "tokens": p.Tokens,
			"days": p.Days, "price_idr": p.PriceIDR, "featured": p.Featured,
			"rpm_limit": nil, "concurrency_limit": nil, "family": fam,
		}
		if p.Kind == store.TokenPackageTokens {
			// The key limits a buyer gets from this package: its own, else
			// the plan's; null when unlimited.
			item["rpm_limit"] = packageLimit(p.RPMLimit, rpm)
			item["concurrency_limit"] = packageLimit(p.ConcurrencyLimit, concurrency)
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"on_sale": s.tokenOnSale(st), "packages": out, "models": models,
		"terms_version":     tokenpkg.TermsVersion,
		"rpm_limit":         rpm,
		"concurrency_limit": concurrency,
	})
}

// activeHeldFamilies returns the ids of the families in which the portal
// session of r holds a balance that has not expired; empty without a session.
func (s *Server) activeHeldFamilies(r *http.Request, now time.Time) (map[string]bool, error) {
	sessionSub, ok := s.portalSubject(r)
	if !ok {
		return nil, nil
	}
	bals, err := s.portalCheckoutBalances(r.Context(), portalGoogleSub(sessionSub))
	if err != nil {
		return nil, err
	}
	held := map[string]bool{}
	for _, b := range bals {
		if now.Before(b.ExpiresAt) {
			held[b.FamilyID] = true
		}
	}
	return held, nil
}

// sellableFamilyInfo maps the id of every family a buyer may buy (enabled,
// or disabled but in held) to the {id, name, models} block packages carry.
// models are the family's listed chain names.
func (s *Server) sellableFamilyInfo(ctx context.Context, held map[string]bool) (map[string]map[string]any, error) {
	families, err := s.db.TokenFamilies().List(ctx)
	if err != nil {
		return nil, err
	}
	chains, err := s.chains.ListByTenant(ctx, store.DefaultTenantID)
	if err != nil {
		return nil, err
	}
	chainByID := make(map[string]store.Chain, len(chains))
	for _, c := range chains {
		chainByID[c.ID] = c
	}
	out := map[string]map[string]any{}
	for _, f := range families {
		if !f.Enabled && !held[f.ID] {
			continue
		}
		models := []string{}
		for _, fc := range f.Chains {
			if c, ok := chainByID[fc.ChainID]; ok && c.Listed() {
				models = append(models, c.Name)
			}
		}
		sort.Strings(models)
		out[f.ID] = map[string]any{"id": f.ID, "name": f.Name, "models": models}
	}
	return out, nil
}

// handlePortalTokenStatus returns the caller's token package: whether it is
// active or disabled, its latest expiry, one entry per family balance and the
// models of its active families.
func (s *Server) handlePortalTokenStatus(w http.ResponseWriter, r *http.Request) {
	sessionSub, ok := s.portalSubject(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "portal session required")
		return
	}
	ctx := r.Context()
	out := map[string]any{
		"active": false, "exists": false, "disabled": false, "expires_at": "",
		"families": []tokenFamilyOut{}, "key_display": "", "models": []string{},
	}
	sub, err := s.oldestTokenKey(ctx, portalGoogleSub(sessionSub))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	now := time.Now()
	key, err := s.identity.Get(ctx, sub.KeyID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	views, err := s.tokenFamilyViews(ctx, tenantOf(key), sub, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	out["models"] = activeFamilyModels(views)
	out["exists"] = true
	out["disabled"] = key.Disabled
	out["active"] = now.Before(sub.ExpiresAt)
	out["expires_at"] = sub.ExpiresAt.UTC().Format(time.RFC3339)
	out["families"] = familyOuts(views)
	out["key_display"] = key.Display
	writeJSON(w, http.StatusOK, out)
}

// tokenUsage returns the tokens a token key has used over its whole history
// and its current token limit, each summed over all of the key's family
// balances, expired ones included (0 when it has none). It serves the admin
// subscriber list; customer APIs use tokenFamilyViews.
func (s *Server) tokenUsage(ctx context.Context, keyID string, now time.Time) (used, limit int64, err error) {
	bals, err := s.db.TokenFamilyBalances().ListByKey(ctx, keyID)
	if err != nil {
		return 0, 0, err
	}
	for _, bal := range bals {
		_, u, err := s.db.Usage().SpendAndTokens(ctx, store.ScopeTokenFamily, bal.ID, budget.PeriodStart("total", now))
		if err != nil {
			return 0, 0, err
		}
		used += u
		bud, err := s.budgets.Get(ctx, bal.BudgetID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, 0, err
		}
		limit += bud.LimitTokens
	}
	return used, limit, nil
}

// handlePortalTokenUsage returns usage for the caller's token key, in the same
// shape as handlePortalUsage returns for the credit key.
func (s *Server) handlePortalTokenUsage(w http.ResponseWriter, r *http.Request) {
	sessionSub, ok := s.portalSubject(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "portal session required")
		return
	}
	sub, err := s.oldestTokenKey(r.Context(), portalGoogleSub(sessionSub))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusConflict, "no token key")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load token package")
		return
	}
	familyID := strings.TrimSpace(r.URL.Query().Get("family_id"))
	if familyID != "" {
		bals, err := s.db.TokenFamilyBalances().ListByKey(r.Context(), sub.KeyID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to load token package")
			return
		}
		if !slices.ContainsFunc(bals, func(b store.TokenFamilyBalance) bool { return b.FamilyID == familyID }) {
			writeError(w, http.StatusNotFound, "no balance in this family")
			return
		}
	}
	s.writePortalKeyUsageFamily(w, r, sub.KeyID, true, familyID)
}

// handlePortalTokenKeyReveal returns the plaintext of the caller's token key.
func (s *Server) handlePortalTokenKeyReveal(w http.ResponseWriter, r *http.Request) {
	sessionSub, ok := s.portalSubject(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "portal session required")
		return
	}
	sub, err := s.oldestTokenKey(r.Context(), portalGoogleSub(sessionSub))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no token package")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if sub.SealedKey.WrappedDEK == "" || sub.SealedKey.Ciphertext == "" {
		writeError(w, http.StatusNotFound, "this key cannot be revealed")
		return
	}
	if s.vault == nil {
		writeError(w, http.StatusInternalServerError, "vault not configured")
		return
	}
	plaintext, err := s.vault.Sealer().OpenString(sub.SealedKey)
	if err != nil {
		s.log.Error("portal token key reveal: open failed", "err", err)
		writeError(w, http.StatusInternalServerError, "failed to reveal key")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"key": plaintext})
}

type createTokenOrderRequest struct {
	PackageID      string `json:"package_id"`
	TermsVersion   string `json:"terms_version"`
	IdempotencyKey string `json:"idempotency_key"`
	TurnstileToken string `json:"turnstile_token"`
}

// handlePortalCreateTokenOrder creates a SumoPod payment for a token package.
// The order carries the caller's PAYG key id only for ownership; fulfilment
// goes by GoogleSub to the user's token key (fulfilTokenOrderOnTx).
func (s *Server) handlePortalCreateTokenOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	settings, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if !s.tokenOnSale(settings) {
		writeError(w, http.StatusServiceUnavailable, "token packages are not available")
		return
	}
	var body createTokenOrderRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.TermsVersion != tokenpkg.TermsVersion {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
			"message": "accept the current token package terms first", "type": "invalid_request_error",
			"code": "terms_not_accepted", "terms_version": tokenpkg.TermsVersion,
		}})
		return
	}
	if !s.turnstileVerify(w, r, body.TurnstileToken) {
		return
	}
	u, keyID, ok := s.portalKeyID(w, r)
	if !ok {
		return
	}
	key, err := s.identity.Get(ctx, keyID)
	if err != nil || key.Disabled {
		writeError(w, http.StatusConflict, "api key is not usable")
		return
	}
	idem := strings.TrimSpace(body.IdempotencyKey)
	if idem == "" {
		idem = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if len(idem) > maxIdempotencyKeyLen {
		writeError(w, http.StatusBadRequest, "idempotency key is too long")
		return
	}

	unlock := s.lockTokenOrders(u.GoogleSub)
	defer unlock()

	tsub, serr := s.oldestTokenKey(ctx, u.GoogleSub)
	hasSub := serr == nil
	if serr != nil && !errors.Is(serr, store.ErrNotFound) {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, serr, "internal server error"))
		return
	}
	if hasSub {
		tkey, err := s.identity.Get(ctx, tsub.KeyID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
			return
		}
		// A disabled key cannot use what it buys; an admin enables it first.
		if tkey.Disabled {
			writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{
				"message": "the token key is disabled", "type": "invalid_request_error",
				"code": "token_key_disabled",
			}})
			return
		}
	}

	if idem != "" {
		existing, gerr := s.db.PaymentOrders().GetByIdempotencyKey(ctx, idem)
		if gerr == nil {
			if existing.KeyID != keyID || existing.Product != store.ProductToken {
				writeError(w, http.StatusConflict, "idempotency key already used")
				return
			}
			writeJSON(w, http.StatusOK, tokenOrderResponse(existing))
			return
		}
		if !errors.Is(gerr, store.ErrNotFound) {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, gerr, "internal server error"))
			return
		}
	}

	pkg, err := s.db.TokenPackages().Get(ctx, strings.TrimSpace(body.PackageID))
	if errors.Is(err, store.ErrNotFound) || (err == nil && !pkg.Enabled) {
		writeError(w, http.StatusNotFound, "package not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	now := time.Now()
	if _, ok := s.checkoutFamily(w, ctx, u.GoogleSub, pkg, now); !ok {
		return
	}

	orders, err := s.db.PaymentOrders().ListByKey(ctx, keyID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if open, found := s.openTokenOrder(orders, pkg, now); found {
		writeJSON(w, http.StatusOK, tokenOrderResponse(open))
		return
	}

	p := s.cfg.Payment
	orderID := uuid.NewString()
	base := s.publicBaseURL(r)
	created, err := s.paymentClient.CreatePayment(ctx, payment.CreateRequest{
		OrderID: orderID, AmountIDR: pkg.PriceIDR, Currency: "IDR",
		ExpiresInHours:        p.ExpiresInHours,
		SuccessReturnURL:      base + "/portal/token?status=success",
		CancelReturnURL:       base + "/portal/token?status=cancel",
		PaymentMethodTypeCode: p.PaymentMethodTypeCode,
	})
	if err != nil {
		s.log.Error("token: create payment failed", "err", err)
		writeError(w, http.StatusBadGateway, "failed to create payment")
		return
	}

	now = time.Now()
	expires := created.ExpiresAt
	if _, perr := time.Parse(time.RFC3339, expires); perr != nil {
		expires = now.Add(time.Duration(paymentLinkHours(p.ExpiresInHours)) * time.Hour).UTC().Format(time.RFC3339)
	}
	o := store.PaymentOrder{
		ID: orderID, TenantID: adminTenant, KeyID: keyID, GoogleSub: u.GoogleSub,
		AmountIDR: pkg.PriceIDR, Status: store.PaymentPending, Provider: p.Provider,
		ProviderPaymentID: created.PaymentID, PaymentLinkURL: created.PaymentLinkURL,
		IdempotencyKey: idem, Actor: "portal", CreatedAt: now, UpdatedAt: now,
		ExpiresAt: expires, Product: store.ProductToken, TokenPackageID: pkg.ID,
		TokenKind: string(pkg.Kind), TokenAmount: pkg.Tokens, TokenDays: pkg.Days,
		TokenRPMLimit: pkg.RPMLimit, TokenConcurrencyLimit: pkg.ConcurrencyLimit, TokenFamilyID: pkg.FamilyID,
		TermsVersion: tokenpkg.TermsVersion, TermsAcceptedAt: now.UTC().Format(time.RFC3339),
	}
	if err := s.db.PaymentOrders().Create(ctx, o); err != nil {
		// Another user's order may hold this idempotency key.
		if idem != "" {
			if existing, gerr := s.db.PaymentOrders().GetByIdempotencyKey(ctx, idem); gerr == nil && existing.ID != orderID {
				writeError(w, http.StatusConflict, "idempotency key already used")
				return
			}
		}
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	writeJSON(w, http.StatusCreated, tokenOrderResponse(o))
}

// checkoutFamily applies the family rules (familyRuleErr) to a gateway
// checkout of the user's oldest key. It writes the error response itself.
func (s *Server) checkoutFamily(w http.ResponseWriter, ctx context.Context, sub string, pkg store.TokenPackage, now time.Time) (store.TokenFamily, bool) {
	balances, err := s.portalCheckoutBalances(ctx, sub)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return store.TokenFamily{}, false
	}
	fam, aerr, err := s.familyRuleErr(ctx, pkg, balances, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return store.TokenFamily{}, false
	}
	if aerr != nil {
		writeAPIErr(w, aerr)
		return store.TokenFamily{}, false
	}
	return fam, true
}

// familyRuleErr applies the family rules to buying pkg into the key that
// holds balances: the package needs a family, a disabled family sells only
// to a key whose balance in it is still active, and a days package needs
// that balance to be active. A refusal comes back as aerr.
func (s *Server) familyRuleErr(ctx context.Context, pkg store.TokenPackage, balances []store.TokenFamilyBalance, now time.Time) (store.TokenFamily, *apiErr, error) {
	notOnSale := newAPIErr(http.StatusConflict, "family_not_on_sale", "this token family is not on sale")
	if pkg.FamilyID == "" {
		return store.TokenFamily{}, notOnSale, nil
	}
	fam, err := s.db.TokenFamilies().Get(ctx, pkg.FamilyID)
	if errors.Is(err, store.ErrNotFound) {
		return store.TokenFamily{}, notOnSale, nil
	}
	if err != nil {
		return store.TokenFamily{}, nil, err
	}
	var held *store.TokenFamilyBalance
	for i := range balances {
		if balances[i].FamilyID == pkg.FamilyID {
			held = &balances[i]
		}
	}
	if !fam.Enabled && (held == nil || !now.Before(held.ExpiresAt)) {
		return store.TokenFamily{}, notOnSale, nil
	}
	if pkg.Kind == store.TokenPackageDays && (held == nil || !now.Before(held.ExpiresAt)) {
		return store.TokenFamily{}, newAPIErr(http.StatusConflict, "no_active_package", "a days package needs an active token package in its family"), nil
	}
	return fam, nil, nil
}

// portalCheckoutBalances returns the balances a portal gateway checkout of
// the user sub buys into: those of the user's oldest token key (see
// keyPurchaseBalances).
func (s *Server) portalCheckoutBalances(ctx context.Context, sub string) ([]store.TokenFamilyBalance, error) {
	keyID := ""
	tk, err := s.oldestTokenKey(ctx, sub)
	switch {
	case err == nil:
		keyID = tk.KeyID
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	return s.keyPurchaseBalances(ctx, sub, keyID)
}

// keyPurchaseBalances returns the balances a purchase into the token key
// keyID of the user sub lands on: the key's own, plus, in a family the key
// has no balance in, the user's owner-less balance, which the purchase
// adopts (fulfilTokenOrderOnTx). An empty keyID stands for a new key.
func (s *Server) keyPurchaseBalances(ctx context.Context, sub, keyID string) ([]store.TokenFamilyBalance, error) {
	var out []store.TokenFamilyBalance
	if keyID != "" {
		var err error
		if out, err = s.db.TokenFamilyBalances().ListByKey(ctx, keyID); err != nil {
			return nil, err
		}
	}
	all, err := s.db.TokenFamilyBalances().ListBySub(ctx, sub)
	if err != nil {
		return nil, err
	}
	for _, b := range all {
		if b.KeyID == "" && !slices.ContainsFunc(out, func(o store.TokenFamilyBalance) bool { return o.FamilyID == b.FamilyID }) {
			out = append(out, b)
		}
	}
	return out, nil
}

func tokenOrderResponse(o store.PaymentOrder) map[string]any {
	return map[string]any{
		"id": o.ID, "status": string(o.Status), "payment_link_url": o.PaymentLinkURL, "amount_idr": o.AmountIDR,
	}
}

// lockTokenOrders serializes token checkouts per portal user. It shares the
// credit lock map; the "token:" prefix keeps the keys apart from key ids.
func (s *Server) lockTokenOrders(googleSub string) func() {
	return s.lockCreditOrders("token:" + googleSub)
}

// openTokenOrder returns the newest token order for pkg whose payment link
// can still be paid. An order whose price or snapshot no longer matches the
// package is left alone, so a checkout after an admin edit pays the new terms.
func (s *Server) openTokenOrder(orders []store.PaymentOrder, pkg store.TokenPackage, now time.Time) (store.PaymentOrder, bool) {
	var best store.PaymentOrder
	found := false
	for _, o := range orders {
		if o.Product != store.ProductToken || o.TokenPackageID != pkg.ID || o.TokenFamilyID != pkg.FamilyID || !s.paymentLinkOpen(o, now) {
			continue
		}
		if o.AmountIDR != pkg.PriceIDR || o.TokenKind != string(pkg.Kind) ||
			o.TokenAmount != pkg.Tokens || o.TokenDays != pkg.Days ||
			!sameLimit(o.TokenRPMLimit, pkg.RPMLimit) || !sameLimit(o.TokenConcurrencyLimit, pkg.ConcurrencyLimit) {
			continue
		}
		if !found || o.CreatedAt.After(best.CreatedAt) {
			best, found = o, true
		}
	}
	return best, found
}

// handlePortalListTokenOrders lists the caller's token package orders.
func (s *Server) handlePortalListTokenOrders(w http.ResponseWriter, r *http.Request) {
	_, keyID, ok := s.portalKeyID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	orders, err := s.db.PaymentOrders().ListByKey(ctx, keyID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	pkgs, err := s.db.TokenPackages().List(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	names := make(map[string]string, len(pkgs))
	for _, p := range pkgs {
		names[p.ID] = p.Name
	}
	out := make([]map[string]any, 0, len(orders))
	for _, o := range orders {
		if o.Product != store.ProductToken {
			continue
		}
		out = append(out, map[string]any{
			"id": o.ID, "package_name": names[o.TokenPackageID], "amount_idr": o.AmountIDR,
			"status": string(o.Status), "created_at": o.CreatedAt, "paid_at": o.PaidAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// packageLimit returns a package's own limit, or the plan's (nil when the
// plan is unlimited) when it has none.
func packageLimit(own *int64, plan any) any {
	if own != nil {
		return *own
	}
	return plan
}

// sameLimit reports whether two optional limits are equal (both nil, or both
// set to the same value).
func sameLimit(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
