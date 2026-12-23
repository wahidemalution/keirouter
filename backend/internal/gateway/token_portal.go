package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/hosting"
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
// a portal session that holds an active balance in it; a purchase applies
// the same rule to the key it buys into (familyRuleErr).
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
// session of r holds a balance that has not expired, on any of its keys or
// owner-less; empty without a session.
func (s *Server) activeHeldFamilies(r *http.Request, now time.Time) (map[string]bool, error) {
	sessionSub, ok := s.portalSubject(r)
	if !ok {
		return nil, nil
	}
	bals, err := s.db.TokenFamilyBalances().ListBySub(r.Context(), portalGoogleSub(sessionSub))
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

// createTokenOrderRequest is a portal purchase. PayMethod is gateway (the
// default, a payment link) or balance (paid at once from the PAYG balance).
// KeyID tops up that token key; without it the purchase makes a new key
// named KeyName.
type createTokenOrderRequest struct {
	PackageID      string `json:"package_id"`
	TermsVersion   string `json:"terms_version"`
	IdempotencyKey string `json:"idempotency_key"`
	TurnstileToken string `json:"turnstile_token"`
	PayMethod      string `json:"pay_method"`
	KeyID          string `json:"key_id"`
	KeyName        string `json:"key_name"`
	// ExpectedPayMicros (balance) and ExpectedPayIDR (gateway) are the price
	// the buyer was shown; another price refuses with price_changed.
	ExpectedPayMicros *int64 `json:"expected_pay_micros"`
	ExpectedPayIDR    *int64 `json:"expected_pay_idr"`
	CouponCode        string `json:"coupon_code"`
}

var errTermsNotAccepted = newAPIErr(http.StatusBadRequest, "terms_not_accepted", "accept the current token package terms first")

// handlePortalCreateTokenOrder buys a token package for the portal user.
// Every purchase needs an idempotency key, so a double click or a retry
// never buys twice.
func (s *Server) handlePortalCreateTokenOrder(w http.ResponseWriter, r *http.Request) {
	u, ok := s.portalSessionUser(w, r)
	if !ok {
		return
	}
	var body createTokenOrderRequest
	if !decodeMgmtJSON(w, r, &body) {
		return
	}
	idem := strings.TrimSpace(body.IdempotencyKey)
	if idem == "" {
		idem = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	payMethod := strings.TrimSpace(body.PayMethod)
	if payMethod == "" {
		payMethod = store.PayMethodGateway
	}
	fail := func(aerr *apiErr) {
		// Only ids that could name something reach the log.
		keyID, pkgID := strings.TrimSpace(body.KeyID), strings.TrimSpace(body.PackageID)
		if !validClientID(keyID) {
			keyID = ""
		}
		if !validClientID(pkgID) {
			pkgID = ""
		}
		s.portalAudit(r, u.GoogleSub, "portal.token.order", "token_orders", keyID, aerr.Status,
			map[string]string{"package_id": pkgID, "pay_method": payMethod, "code": aerr.Code})
		writePortalOrderErr(w, aerr)
	}
	if payMethod != store.PayMethodGateway && payMethod != store.PayMethodBalance {
		fail(newAPIErr(http.StatusBadRequest, "invalid_pay_method", "pay_method is gateway or balance"))
		return
	}
	if idem == "" {
		fail(errIdempotencyKeyRequired)
		return
	}
	if aerr := checkIdempotencyKey(idem); aerr != nil {
		fail(aerr)
		return
	}
	body.CouponCode = hosting.NormalizeCouponCode(body.CouponCode)
	if body.CouponCode != "" && !s.allowTokenCoupon(u.GoogleSub) {
		w.Header().Set("Retry-After", "60")
		fail(errTokenCouponRate)
		return
	}
	if !s.turnstileVerify(w, r, body.TurnstileToken) {
		return
	}

	if payMethod == store.PayMethodBalance {
		res, aerr := s.buyTokenPackageFromBalance(r.Context(), u, balanceOrderInput{
			PackageID: body.PackageID, TargetKeyID: body.KeyID, NewKeyName: body.KeyName,
			TermsVersion: body.TermsVersion, IdempotencyKey: idem, Source: store.OrderSourcePortal,
			ExpectedPayMicros: body.ExpectedPayMicros, CouponCode: body.CouponCode,
		})
		if aerr != nil {
			fail(aerr)
			return
		}
		status := http.StatusCreated
		if res.Replayed {
			status = http.StatusOK
		} else {
			s.portalAudit(r, u.GoogleSub, "portal.token.order", "token_orders", res.Order.ID, status, tokenOrderAuditDetails(res.Order, res.KeyID))
		}
		if res.Plaintext != "" && !res.Replayed {
			w.Header().Set("Cache-Control", "no-store")
		}
		writeJSON(w, status, s.balanceOrderResponseOf(r.Context(), res))
		return
	}

	o, created, aerr := s.checkoutTokenOrder(r, u, body, idem)
	if aerr != nil {
		fail(aerr)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		s.portalAudit(r, u.GoogleSub, "portal.token.order", "token_orders", o.ID, status, tokenOrderAuditDetails(o, o.TokenKeyID))
	}
	writeJSON(w, status, tokenOrderResponse(o))
}

// tokenOrderAuditDetails are the audit details of a new token order.
func tokenOrderAuditDetails(o store.PaymentOrder, keyID string) map[string]string {
	return map[string]string{
		"package_id": o.TokenPackageID, "pay_method": o.PayMethod, "token_key_id": keyID,
		"new_key":        strconv.FormatBool(o.TokenNewKey),
		"amount_idr":     strconv.FormatInt(o.AmountIDR, 10),
		"discount_pct":   strconv.Itoa(o.DiscountPct),
		"balance_micros": strconv.FormatInt(o.BalanceMicros, 10),
		"coupon_code":    o.CouponCode,
	}
}

// writePortalOrderErr writes a purchase refusal; terms_not_accepted also
// names the terms version to accept.
func writePortalOrderErr(w http.ResponseWriter, aerr *apiErr) {
	if aerr.Code == errTermsNotAccepted.Code {
		writeJSON(w, aerr.Status, map[string]any{"error": map[string]any{
			"message": aerr.Message, "type": errorType(aerr.Status), "code": aerr.Code,
			"terms_version": tokenpkg.TermsVersion,
		}})
		return
	}
	writeAPIErr(w, aerr)
}

// checkoutTokenOrder opens a payment link for a token package. The order
// stores what the buyer pays (the user's discount applied), the normal
// price, the discount and the target key, so a later change of the discount
// or the package never changes this checkout. created is false when an
// existing order answers: the same idempotency key, or a still payable link
// for the same package, target and price.
func (s *Server) checkoutTokenOrder(r *http.Request, u store.PortalUser, body createTokenOrderRequest, idem string) (o store.PaymentOrder, created bool, aerr *apiErr) {
	ctx := r.Context()
	settings, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		return o, false, s.internalAPIErr(err)
	}
	if !s.tokenOnSale(settings) {
		return o, false, newAPIErr(http.StatusServiceUnavailable, "not_on_sale", "token packages are not available")
	}
	if body.TermsVersion != tokenpkg.TermsVersion {
		return o, false, errTermsNotAccepted
	}
	pkgID := strings.TrimSpace(body.PackageID)
	if !validClientID(pkgID) {
		return o, false, errPackageNotFound
	}
	target := tokenCheckoutTarget{keyID: strings.TrimSpace(body.KeyID)}
	if target.keyID != "" {
		if !validClientID(target.keyID) {
			return o, false, errKeyNotFound
		}
	} else {
		target.name = strings.TrimSpace(body.KeyName)
		if utf8.RuneCountInString(target.name) > maxTokenKeyNameLen || !cleanClientText(target.name) {
			return o, false, newAPIErr(http.StatusBadRequest, "invalid_name", "a key name has at most 80 characters, without control characters")
		}
	}
	paygDisabled := newAPIErr(http.StatusConflict, "payg_key_disabled", "the PAYG key is disabled or missing")
	if u.KeyID == "" {
		return o, false, paygDisabled
	}
	payg, err := s.identity.Get(ctx, u.KeyID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && payg.Disabled) {
		return o, false, paygDisabled
	}
	if err != nil {
		return o, false, s.internalAPIErr(err)
	}

	unlock := s.lockTokenOrders(u.GoogleSub)
	defer unlock()

	existing, err := s.db.PaymentOrders().GetByIdempotencyKey(ctx, idem)
	if err == nil {
		if existing.KeyID != payg.ID || existing.GoogleSub != u.GoogleSub || existing.Product != store.ProductToken || existing.PayMethod == store.PayMethodBalance ||
			existing.TokenPackageID != pkgID || existing.CouponCode != body.CouponCode || !target.matches(existing) {
			return o, false, errIdempotencyConflict
		}
		return existing, false, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return o, false, s.internalAPIErr(err)
	}

	// Read again under the lock: the discount and the key limit may have
	// changed since the request began.
	fresh, err := s.db.PortalUsers().GetBySub(ctx, u.GoogleSub)
	if err != nil {
		return o, false, s.internalAPIErr(err)
	}
	pkg, err := s.db.TokenPackages().Get(ctx, pkgID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (!pkg.Enabled || pkg.PriceIDR <= 0)) {
		return o, false, errPackageNotFound
	}
	if err != nil {
		return o, false, s.internalAPIErr(err)
	}
	targetName := target.name
	if target.keyID != "" {
		// A disabled key, by its owner or an admin, cannot use what it buys.
		tk, aerr := s.ownTokenKey(ctx, fresh.GoogleSub, target.keyID)
		if aerr != nil {
			return o, false, aerr
		}
		targetName = tk.Name
	}
	now := time.Now()
	balances, err := s.keyPurchaseBalances(ctx, fresh.GoogleSub, target.keyID)
	if err != nil {
		return o, false, s.internalAPIErr(err)
	}
	if _, aerr, err := s.familyRuleErr(ctx, pkg, balances, now); err != nil {
		return o, false, s.internalAPIErr(err)
	} else if aerr != nil {
		return o, false, aerr
	}
	var coupon *store.HostingCoupon
	couponID, couponHeld := "", false
	if body.CouponCode != "" {
		c, held, aerr := s.tokenCouponFor(ctx, fresh, pkg, body.CouponCode, now)
		if aerr != nil {
			return o, false, aerr
		}
		coupon, couponID, couponHeld = &c, c.ID, held
	}
	pay, _, err := s.tokenPriceIDR(pkg, fresh, coupon)
	if err != nil {
		return o, false, s.internalAPIErr(err)
	}
	if body.ExpectedPayIDR != nil && *body.ExpectedPayIDR != pay {
		return o, false, s.gatewayPriceChanged(ctx, fresh, pkg, coupon, pay)
	}
	if pay < s.cfg.Payment.MinTopupIDR {
		return o, false, newAPIErr(http.StatusBadRequest, "below_gateway_minimum",
			fmt.Sprintf("the payment gateway takes at least Rp %d; pay this package from your balance", s.cfg.Payment.MinTopupIDR))
	}

	orders, err := s.db.PaymentOrders().ListByKey(ctx, payg.ID)
	if err != nil {
		return o, false, s.internalAPIErr(err)
	}
	checkout := tokenCheckout{sub: fresh.GoogleSub, pkg: pkg, payIDR: pay, discountPct: fresh.TokenDiscountPct, couponID: couponID, target: target}
	if open, found := s.openTokenOrder(orders, checkout, now); found {
		return open, false, nil
	}
	if couponHeld {
		// The hold belongs to another open link of this user: a second link
		// with the same coupon could be paid as well.
		return o, false, errTokenCoupon(hosting.CouponPending)
	}
	if target.keyID == "" {
		// Each payable new-key link may still become a key, so it counts
		// against the limit; parallel checkouts cannot pass it.
		pending := 0
		for _, po := range orders {
			if po.GoogleSub == fresh.GoogleSub && po.Product == store.ProductToken && po.PayMethod != store.PayMethodBalance &&
				po.TokenNewKey && s.paymentLinkOpen(po, now) {
				pending++
			}
		}
		if aerr := s.checkTokenKeyRoomPlus(ctx, nil, fresh, pending); aerr != nil {
			return o, false, aerr
		}
	}

	p := s.cfg.Payment
	orderID := uuid.NewString()
	base := s.publicBaseURL(r)
	linkHours := p.ExpiresInHours
	if coupon != nil {
		// The link holds one use of the coupon until it expires, so it gets
		// the gateway's shortest lifetime.
		linkHours = 1
	}
	link, err := s.paymentClient.CreatePayment(ctx, payment.CreateRequest{
		OrderID: orderID, AmountIDR: pay, Currency: "IDR",
		ExpiresInHours:        linkHours,
		SuccessReturnURL:      base + "/portal/token?status=success",
		CancelReturnURL:       base + "/portal/token?status=cancel",
		PaymentMethodTypeCode: p.PaymentMethodTypeCode,
	})
	if err != nil {
		s.log.Error("token: create payment failed", "err", err)
		return o, false, newAPIErr(http.StatusBadGateway, "payment_unavailable", "failed to create payment")
	}
	now = time.Now()
	expires := link.ExpiresAt
	if _, perr := time.Parse(time.RFC3339, expires); perr != nil {
		expires = now.Add(time.Duration(paymentLinkHours(linkHours)) * time.Hour).UTC().Format(time.RFC3339)
	}
	o = store.PaymentOrder{
		ID: orderID, TenantID: adminTenant, KeyID: payg.ID, GoogleSub: fresh.GoogleSub,
		AmountIDR: pay, BaseAmountIDR: pkg.PriceIDR, DiscountPct: fresh.TokenDiscountPct,
		Status: store.PaymentPending, Provider: p.Provider,
		ProviderPaymentID: link.PaymentID, PaymentLinkURL: link.PaymentLinkURL,
		IdempotencyKey: idem, Actor: "portal", CreatedAt: now, UpdatedAt: now,
		ExpiresAt: expires, Product: store.ProductToken, TokenPackageID: pkg.ID,
		TokenKind: string(pkg.Kind), TokenAmount: pkg.Tokens, TokenDays: pkg.Days,
		TokenRPMLimit: pkg.RPMLimit, TokenConcurrencyLimit: pkg.ConcurrencyLimit, TokenFamilyID: pkg.FamilyID,
		TermsVersion: tokenpkg.TermsVersion, TermsAcceptedAt: now.UTC().Format(time.RFC3339),
		Source: store.OrderSourcePortal, PayMethod: store.PayMethodGateway,
		TokenKeyID: target.keyID, TokenKeyName: targetName, TokenNewKey: target.keyID == "",
	}
	if coupon != nil {
		o.CouponID, o.CouponCode = coupon.ID, coupon.Code
	}
	if err := s.createTokenOrder(ctx, o, now); err != nil {
		if reject := couponReserveRejection(err); reject != "" {
			return store.PaymentOrder{}, false, errTokenCoupon(reject)
		}
		// Another user's order may hold this idempotency key.
		if existing, gerr := s.db.PaymentOrders().GetByIdempotencyKey(ctx, idem); gerr == nil && existing.ID != orderID {
			return store.PaymentOrder{}, false, errIdempotencyConflict
		}
		return store.PaymentOrder{}, false, s.internalAPIErr(err)
	}
	return o, true, nil
}

// gatewayPriceChanged is the price_changed refusal of a gateway checkout.
// Without a rate the quote still names the rupiah price; its USD fields are 0.
func (s *Server) gatewayPriceChanged(ctx context.Context, u store.PortalUser, pkg store.TokenPackage, coupon *store.HostingCoupon, pay int64) *apiErr {
	q, err := s.quoteTokenPackage(ctx, u, pkg, coupon)
	if err != nil {
		q = tokenQuote{
			PackageID: pkg.ID, NormalIDR: pkg.PriceIDR, PayIDR: pay, DiscountPct: u.TokenDiscountPct,
			GatewayAllowed: pay >= s.cfg.Payment.MinTopupIDR,
		}
		if coupon != nil {
			q.CouponCode = coupon.Code
		}
	}
	return errPriceChanged(q)
}

var errIdempotencyConflict = newAPIErr(http.StatusConflict, "idempotency_conflict", "this idempotency key was used for a different request")

// tokenCheckoutTarget is the key a checkout buys into: keyID tops up that
// key; an empty keyID makes a new key named name.
type tokenCheckoutTarget struct {
	keyID, name string
}

// matches reports whether order o buys into this target. An order made
// before checkouts named a target matches nothing: settled, it would top up
// the user's only key, which no new request asks for implicitly.
func (t tokenCheckoutTarget) matches(o store.PaymentOrder) bool {
	if t.keyID != "" {
		return !o.TokenNewKey && o.TokenKeyID == t.keyID
	}
	return o.TokenNewKey && o.TokenKeyName == t.name
}

// tokenCheckout is what a gateway checkout asks for: a package, at a price,
// into a target.
type tokenCheckout struct {
	sub         string
	pkg         store.TokenPackage
	payIDR      int64
	discountPct int
	couponID    string
	target      tokenCheckoutTarget
}

// openTokenOrder returns the newest gateway order of c's package whose
// payment link can still be paid and that matches c in full: the package
// terms copied at checkout, the price, the discount, the coupon and the target. An order
// that differs in any of them is left alone, so a checkout after an admin
// edit or a discount change pays the new terms.
func (s *Server) openTokenOrder(orders []store.PaymentOrder, c tokenCheckout, now time.Time) (store.PaymentOrder, bool) {
	var best store.PaymentOrder
	found := false
	pkg := c.pkg
	for _, o := range orders {
		if o.GoogleSub != c.sub || o.Product != store.ProductToken || o.PayMethod == store.PayMethodBalance ||
			o.TokenPackageID != pkg.ID || o.TokenFamilyID != pkg.FamilyID || !s.paymentLinkOpen(o, now) {
			continue
		}
		if o.AmountIDR != c.payIDR || o.BaseAmountIDR != pkg.PriceIDR || o.DiscountPct != c.discountPct || o.CouponID != c.couponID ||
			o.TokenKind != string(pkg.Kind) || o.TokenAmount != pkg.Tokens || o.TokenDays != pkg.Days ||
			!sameLimit(o.TokenRPMLimit, pkg.RPMLimit) || !sameLimit(o.TokenConcurrencyLimit, pkg.ConcurrencyLimit) {
			continue
		}
		if !c.target.matches(o) {
			continue
		}
		if !found || o.CreatedAt.After(best.CreatedAt) {
			best, found = o, true
		}
	}
	return best, found
}
