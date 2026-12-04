package gateway

import (
	"context"
	"errors"
	"net/http"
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
// whether checkout is open.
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
	out := make([]map[string]any, 0, len(pkgs))
	for _, p := range pkgs {
		if !p.Enabled {
			continue
		}
		item := map[string]any{
			"id": p.ID, "name": p.Name, "kind": string(p.Kind), "tokens": p.Tokens,
			"days": p.Days, "price_idr": p.PriceIDR, "featured": p.Featured,
			"rpm_limit": nil, "concurrency_limit": nil,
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

// handlePortalTokenStatus returns the caller's token package: whether it is
// active or disabled, its expiry, token usage against the limit and the
// key's models.
// used_tokens counts the key's whole history; a new period raises the limit
// past the old usage, so limit - used is what is left. period_tokens is what
// the current period was granted, or 0 when expired or unknown.
func (s *Server) handlePortalTokenStatus(w http.ResponseWriter, r *http.Request) {
	sessionSub, ok := s.portalSubject(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "portal session required")
		return
	}
	ctx := r.Context()
	settings, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	plan, err := s.db.Plans().Get(ctx, settings.PlanID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	out := map[string]any{
		"active": false, "exists": false, "disabled": false, "expires_at": "", "used_tokens": int64(0),
		"limit_tokens": int64(0), "period_tokens": int64(0), "key_display": "", "models": tokenPlanModels(plan),
	}
	sub, err := s.db.TokenSubscriptions().GetBySub(ctx, portalGoogleSub(sessionSub))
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
	used, limit, err := s.tokenUsage(ctx, sub.KeyID, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	models, _, err := s.identity.Keys().EffectiveAllowedModels(ctx, sub.KeyID, key.PlanID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if len(models) > 0 {
		out["models"] = models
	}
	out["exists"] = true
	out["disabled"] = key.Disabled
	out["active"] = now.Before(sub.ExpiresAt)
	out["expires_at"] = sub.ExpiresAt.UTC().Format(time.RFC3339)
	out["used_tokens"] = used
	out["limit_tokens"] = limit
	out["key_display"] = key.Display
	if now.Before(sub.ExpiresAt) {
		period, err := s.tokenPeriodTokens(ctx, sub, limit, used)
		if err != nil {
			// Only a progress bar needs it; the balance above still stands.
			s.log.Error("token: period tokens failed", "key", sub.KeyID, "err", err)
		}
		out["period_tokens"] = period
	}
	writeJSON(w, http.StatusOK, out)
}

// tokenPeriodTokens returns the tokens granted in the subscription's current
// period, or 0 when its orders and adjustments do not add up.
func (s *Server) tokenPeriodTokens(ctx context.Context, sub store.TokenSubscription, limit, used int64) (int64, error) {
	orders, err := s.db.PaymentOrders().ListTokenOrdersBySub(ctx, sub.GoogleSub)
	if err != nil {
		return 0, err
	}
	var purchases []tokenpkg.Purchase
	for _, o := range orders {
		// markTokenOrderPaid grants nothing for an order it leaves to refund.
		granted := o.Status == store.PaymentCompleted || o.Status == store.PaymentManual
		if !granted || strings.HasPrefix(o.Reason, "refund_required") {
			continue
		}
		at, err := time.Parse(time.RFC3339, o.PaidAt)
		if err != nil {
			return 0, err
		}
		purchases = append(purchases, tokenpkg.Purchase{
			At: at, Kind: store.TokenPackageKind(o.TokenKind), Tokens: o.TokenAmount, Days: o.TokenDays,
		})
	}
	records, err := s.db.TokenAdjustments().ListByKey(ctx, sub.KeyID)
	if err != nil {
		return 0, err
	}
	adjustments := make([]tokenpkg.Adjustment, 0, len(records))
	for _, a := range records {
		adjustments = append(adjustments, tokenpkg.Adjustment{At: a.CreatedAt, Tokens: a.DeltaTokens})
	}
	return tokenpkg.PeriodTokens(purchases, adjustments, sub.ExpiresAt, limit, used), nil
}

// tokenUsage returns the tokens a token key has used over its whole history
// and its current token limit, each summed over the key's family balances
// (0 when it has none).
func (s *Server) tokenUsage(ctx context.Context, keyID string, now time.Time) (used, limit int64, err error) {
	sub, err := s.db.TokenSubscriptions().GetByKey(ctx, keyID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	bals, err := s.db.TokenFamilyBalances().ListBySub(ctx, sub.GoogleSub)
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
	sub, err := s.db.TokenSubscriptions().GetBySub(r.Context(), portalGoogleSub(sessionSub))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusConflict, "no token key")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load token package")
		return
	}
	s.writePortalKeyUsage(w, r, sub.KeyID, true)
}

// handlePortalTokenKeyReveal returns the plaintext of the caller's token key.
func (s *Server) handlePortalTokenKeyReveal(w http.ResponseWriter, r *http.Request) {
	sessionSub, ok := s.portalSubject(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "portal session required")
		return
	}
	sub, err := s.db.TokenSubscriptions().GetBySub(r.Context(), portalGoogleSub(sessionSub))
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
// goes by GoogleSub to the separate token key.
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

	tsub, serr := s.db.TokenSubscriptions().GetBySub(ctx, u.GoogleSub)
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

// checkoutFamily applies the family rules to a checkout: the package needs a
// family, a disabled family sells only to users who already hold a balance
// in it, and a days package needs that balance to be active. It writes the
// error response itself.
func (s *Server) checkoutFamily(w http.ResponseWriter, ctx context.Context, sub string, pkg store.TokenPackage, now time.Time) (store.TokenFamily, bool) {
	notOnSale := func() (store.TokenFamily, bool) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{
			"message": "this token family is not on sale", "type": "invalid_request_error",
			"code": "family_not_on_sale",
		}})
		return store.TokenFamily{}, false
	}
	if pkg.FamilyID == "" {
		return notOnSale()
	}
	fam, err := s.db.TokenFamilies().Get(ctx, pkg.FamilyID)
	if errors.Is(err, store.ErrNotFound) {
		return notOnSale()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return store.TokenFamily{}, false
	}
	balances, err := s.db.TokenFamilyBalances().ListBySub(ctx, sub)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return store.TokenFamily{}, false
	}
	var held *store.TokenFamilyBalance
	for i := range balances {
		if balances[i].FamilyID == pkg.FamilyID {
			held = &balances[i]
		}
	}
	if !fam.Enabled && held == nil {
		return notOnSale()
	}
	if pkg.Kind == store.TokenPackageDays && (held == nil || !now.Before(held.ExpiresAt)) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{
			"message": "a days package needs an active token package in its family", "type": "invalid_request_error",
			"code": "no_active_package",
		}})
		return store.TokenFamily{}, false
	}
	return fam, true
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
