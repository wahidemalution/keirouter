package gateway

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/hosting"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// apiErr is a refusal with an HTTP status and a stable error.code.
type apiErr struct {
	Status  int
	Code    string
	Message string
	// Extra holds top-level fields written beside "error", such as the
	// fresh quote of a price_changed refusal.
	Extra map[string]any
}

func (e *apiErr) Error() string { return e.Code + ": " + e.Message }

func newAPIErr(status int, code, message string) *apiErr {
	return &apiErr{Status: status, Code: code, Message: message}
}

// writeAPIErr writes e in the error envelope the token routes use.
func writeAPIErr(w http.ResponseWriter, e *apiErr) {
	body := map[string]any{"error": map[string]any{
		"message": e.Message, "type": errorType(e.Status), "code": e.Code,
	}}
	for k, v := range e.Extra {
		if k != "error" {
			body[k] = v
		}
	}
	writeJSON(w, e.Status, body)
}

// errPriceChanged refuses a purchase whose expected price is not the price
// computed under the purchase lock. The body carries the fresh quote, and
// nothing was written, debited or linked.
func errPriceChanged(q tokenQuote) *apiErr {
	e := newAPIErr(http.StatusConflict, "price_changed", "the price changed since it was shown; check the new price and send the purchase again")
	e.Extra = map[string]any{"quote": q.json()}
	return e
}

// internalAPIErr logs err and returns a 500 that does not reveal it.
func (s *Server) internalAPIErr(err error) *apiErr {
	return newAPIErr(http.StatusInternalServerError, "internal_error", sanitizeError(s.log, err, "internal server error"))
}

// tokenQuote is what a package costs a user right now, and what their PAYG
// balance would be after paying it from there. BalanceAfterMicros is
// negative when the balance is short.
type tokenQuote struct {
	PackageID          string
	NormalIDR, PayIDR  int64
	DiscountPct        int
	PayMicros          int64
	RateMicros         int64
	BalanceMicros      int64
	BalanceAfterMicros int64
	GatewayAllowed     bool
	// CouponCode and CouponIDR are set when a coupon took CouponIDR off the
	// price that was left after the user's own discount.
	CouponCode string
	CouponIDR  int64
}

// quoteTokenPackage prices pkg for user with the user's discount, then the
// coupon (nil for none), at the current rate. The IDR price and its conversion both round up. The balance
// counts in-flight requests and is advisory: the purchase recomputes it under
// the budget lock.
func (s *Server) quoteTokenPackage(ctx context.Context, user store.PortalUser, pkg store.TokenPackage, coupon *store.HostingCoupon) (tokenQuote, error) {
	if pkg.PriceIDR <= 0 {
		return tokenQuote{}, newAPIErr(http.StatusNotFound, "package_not_found", "package not found")
	}
	payIDR, couponIDR, err := s.tokenPriceIDR(pkg, user, coupon)
	if err != nil {
		return tokenQuote{}, err
	}
	rateErr := newAPIErr(http.StatusServiceUnavailable, "rate_unavailable", "currency rate unavailable")
	if s.currencySvc == nil {
		return tokenQuote{}, rateErr
	}
	rate, _, ok := s.currencySvc.Current(ctx)
	if !ok {
		return tokenQuote{}, rateErr
	}
	payMicros, rateMicros, err := idrToMicrosUp(payIDR, rate)
	if err != nil {
		return tokenQuote{}, rateErr
	}
	if s.budgetEngine == nil {
		return tokenQuote{}, errors.New("token: no budget engine")
	}
	var balance int64
	if user.KeyID != "" {
		balance, err = s.budgetEngine.BalanceMicros(ctx, store.ScopeAPIKey, user.KeyID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return tokenQuote{}, err
		}
	}
	code := ""
	if coupon != nil {
		code = coupon.Code
	}
	return tokenQuote{
		CouponCode: code, CouponIDR: couponIDR,
		PackageID: pkg.ID, NormalIDR: pkg.PriceIDR, PayIDR: payIDR, DiscountPct: user.TokenDiscountPct,
		PayMicros: payMicros, RateMicros: rateMicros,
		BalanceMicros: balance, BalanceAfterMicros: balance - payMicros,
		GatewayAllowed: payIDR >= s.cfg.Payment.MinTopupIDR,
	}, nil
}

// balanceOrderInput is a purchase paid from the PAYG balance. TargetKeyID
// tops up that token key; empty makes a new key named NewKeyName.
type balanceOrderInput struct {
	PackageID, TargetKeyID, NewKeyName, TermsVersion, IdempotencyKey, Source string
	// ExpectedPayMicros, when set, is the USD the buyer was shown. Another
	// price at purchase time refuses with price_changed. A replay ignores it.
	ExpectedPayMicros *int64
	// CouponCode is normalized; empty for none.
	CouponCode string
}

// balanceOrderResult is the completed order and the token key it went to.
// Plaintext is set only by the request that created the key, never on a
// replay.
type balanceOrderResult struct {
	Order     store.PaymentOrder
	KeyID     string
	Plaintext string
	Replayed  bool
}

// maxTokenKeyNameLen caps a new token key's name, in characters.
const maxTokenKeyNameLen = 80

// balanceOrderReason is the human-readable reason on a balance-paid order.
const balanceOrderReason = "paid from the PAYG balance"

// errBalanceChanged is a PAYG limit lowered between the balance check and
// the purchase transaction; the client retries with the same key.
var errBalanceChanged = newAPIErr(http.StatusConflict, "balance_changed", "the PAYG balance changed during the purchase; retry with the same idempotency key")

var errBalanceNotEligible = newAPIErr(http.StatusConflict, "balance_not_eligible", "this PAYG plan has a token limit; its balance cannot buy token packages")

var errIdempotencyKeyRequired = newAPIErr(http.StatusBadRequest, "idempotency_key_required", "an idempotency key is required")

// checkIdempotencyKey refuses a client idempotency key that is too long or
// is not clean text.
func checkIdempotencyKey(key string) *apiErr {
	if len(key) > maxIdempotencyKeyLen || !cleanClientText(key) {
		return newAPIErr(http.StatusBadRequest, "invalid_idempotency_key", "the idempotency key is too long or holds characters it may not")
	}
	return nil
}

// balanceOrderRecoverTimeout bounds the reads that settle an unknown outcome
// after the caller's context may be gone.
const balanceOrderRecoverTimeout = 2 * time.Second

// tokenBalanceOnSale reports whether token packages can be bought from the
// balance: only the product needs to be on; the payment gateway does not.
func tokenBalanceOnSale(st tokenpkg.Settings) bool {
	return st.Enabled && st.PlanID != ""
}

// buyTokenPackageFromBalance buys a token package with the user's PAYG
// balance. The limit decrement, its key_limit_adjustments row, the order
// (created completed) and the grant commit in one transaction run under the
// budget engine's lock, so in-flight requests and other purchases can never
// take the balance below zero. The order carries the idempotency value
// "tok:<sub>:<key>", and it is looked up before any other check and before
// any debit, so a retry after an unknown outcome replays instead of paying
// twice, even after sales closed or the terms changed.
func (s *Server) buyTokenPackageFromBalance(ctx context.Context, user store.PortalUser, in balanceOrderInput) (balanceOrderResult, *apiErr) {
	if in.Source != store.OrderSourcePortal && in.Source != store.OrderSourceAPI {
		return balanceOrderResult{}, newAPIErr(http.StatusBadRequest, "invalid_source", "unknown order source")
	}
	in.PackageID = strings.TrimSpace(in.PackageID)
	in.TargetKeyID = strings.TrimSpace(in.TargetKeyID)
	in.NewKeyName = strings.TrimSpace(in.NewKeyName)
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if in.TargetKeyID != "" {
		// A name only applies to a new key.
		in.NewKeyName = ""
	}
	if utf8.RuneCountInString(in.NewKeyName) > maxTokenKeyNameLen || !cleanClientText(in.NewKeyName) {
		return balanceOrderResult{}, newAPIErr(http.StatusBadRequest, "invalid_name", fmt.Sprintf("a key name has at most %d characters, without control characters", maxTokenKeyNameLen))
	}
	if !validClientID(in.PackageID) {
		return balanceOrderResult{}, errPackageNotFound
	}
	if in.TargetKeyID != "" && !validClientID(in.TargetKeyID) {
		return balanceOrderResult{}, errKeyNotFound
	}
	// Both sources must send a key: a key made up here would turn a double
	// click into two purchases.
	if in.IdempotencyKey == "" {
		return balanceOrderResult{}, errIdempotencyKeyRequired
	}
	if aerr := checkIdempotencyKey(in.IdempotencyKey); aerr != nil {
		return balanceOrderResult{}, aerr
	}
	idem := "tok:" + user.GoogleSub + ":" + in.IdempotencyKey

	if res, found, aerr := s.balanceOrderReplay(ctx, user.GoogleSub, idem, in); found || aerr != nil {
		return res, aerr
	}
	settings, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		return balanceOrderResult{}, s.internalAPIErr(err)
	}
	if !tokenBalanceOnSale(settings) {
		return balanceOrderResult{}, newAPIErr(http.StatusServiceUnavailable, "not_on_sale", "token packages are not available")
	}
	if in.TermsVersion != tokenpkg.TermsVersion {
		return balanceOrderResult{}, newAPIErr(http.StatusBadRequest, "terms_not_accepted", "accept the current token package terms first")
	}

	unlock := s.lockTokenOrders(user.GoogleSub)
	defer unlock()
	// A request with the same key may have finished while this one waited.
	if res, found, aerr := s.balanceOrderReplay(ctx, user.GoogleSub, idem, in); found || aerr != nil {
		return res, aerr
	}

	// The caller's copy may predate an admin change to the discount or the
	// key limit.
	fresh, err := s.db.PortalUsers().GetBySub(ctx, user.GoogleSub)
	if err != nil {
		return balanceOrderResult{}, s.internalAPIErr(err)
	}
	pkg, err := s.db.TokenPackages().Get(ctx, in.PackageID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (!pkg.Enabled || pkg.PriceIDR <= 0)) {
		return balanceOrderResult{}, newAPIErr(http.StatusNotFound, "package_not_found", "package not found")
	}
	if err != nil {
		return balanceOrderResult{}, s.internalAPIErr(err)
	}

	targetName := in.NewKeyName
	if in.TargetKeyID != "" {
		tk, aerr := s.ownTokenKey(ctx, fresh.GoogleSub, in.TargetKeyID)
		if aerr != nil {
			return balanceOrderResult{}, aerr
		}
		targetName = tk.Name
	} else if aerr := s.checkTokenKeyRoom(ctx, nil, fresh); aerr != nil {
		return balanceOrderResult{}, aerr
	}

	now := time.Now()
	balances, err := s.keyPurchaseBalances(ctx, fresh.GoogleSub, in.TargetKeyID)
	if err != nil {
		return balanceOrderResult{}, s.internalAPIErr(err)
	}
	if _, aerr, err := s.familyRuleErr(ctx, pkg, balances, now); err != nil {
		return balanceOrderResult{}, s.internalAPIErr(err)
	} else if aerr != nil {
		return balanceOrderResult{}, aerr
	}

	paygDisabled := newAPIErr(http.StatusConflict, "payg_key_disabled", "the PAYG key is disabled or missing")
	if fresh.KeyID == "" {
		return balanceOrderResult{}, paygDisabled
	}
	payg, err := s.identity.Get(ctx, fresh.KeyID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && payg.Disabled) {
		return balanceOrderResult{}, paygDisabled
	}
	if err != nil {
		return balanceOrderResult{}, s.internalAPIErr(err)
	}

	var coupon *store.HostingCoupon
	if in.CouponCode != "" {
		c, held, aerr := s.tokenCouponFor(ctx, fresh, pkg, in.CouponCode, now)
		if aerr != nil {
			return balanceOrderResult{}, aerr
		}
		if held {
			return balanceOrderResult{}, errTokenCoupon(hosting.CouponPending)
		}
		coupon = &c
	}
	quote, err := s.quoteTokenPackage(ctx, fresh, pkg, coupon)
	var qerr *apiErr
	if errors.As(err, &qerr) {
		return balanceOrderResult{}, qerr
	}
	if err != nil {
		return balanceOrderResult{}, s.internalAPIErr(err)
	}
	if in.ExpectedPayMicros != nil && *in.ExpectedPayMicros != quote.PayMicros {
		return balanceOrderResult{}, errPriceChanged(quote)
	}

	actor := "token-api"
	if in.Source == store.OrderSourcePortal {
		actor = "portal"
	}
	stamp := now.UTC().Format(time.RFC3339)
	order := store.PaymentOrder{
		ID: uuid.NewString(), TenantID: adminTenant, KeyID: payg.ID, GoogleSub: fresh.GoogleSub,
		AmountIDR: quote.PayIDR, FxRateMicros: quote.RateMicros, Status: store.PaymentCompleted,
		IdempotencyKey: idem, Actor: actor, Reason: balanceOrderReason, CreatedAt: now, UpdatedAt: now, PaidAt: stamp,
		Product: store.ProductToken, TermsVersion: tokenpkg.TermsVersion, TermsAcceptedAt: stamp,
		BaseAmountIDR: quote.NormalIDR, TokenPackageID: pkg.ID,
		TokenKind: string(pkg.Kind), TokenAmount: pkg.Tokens, TokenDays: pkg.Days,
		TokenRPMLimit: pkg.RPMLimit, TokenConcurrencyLimit: pkg.ConcurrencyLimit, TokenFamilyID: pkg.FamilyID,
		Source: in.Source, PayMethod: store.PayMethodBalance, DiscountPct: quote.DiscountPct,
		BalanceMicros: quote.PayMicros, TokenKeyID: in.TargetKeyID, TokenKeyName: targetName,
		TokenNewKey: in.TargetKeyID == "",
	}
	if coupon != nil {
		order.CouponID, order.CouponCode = coupon.ID, coupon.Code
	}

	if s.budgetEngine == nil {
		return balanceOrderResult{}, s.internalAPIErr(errors.New("token: no budget engine"))
	}
	var keyID, plaintext string
	applied := false
	err = s.budgetEngine.DebitLimit(ctx, store.ScopeAPIKey, payg.ID, quote.PayMicros, func(ctx context.Context, b store.Budget) error {
		applied = true
		var err error
		keyID, plaintext, err = s.applyBalanceOrder(ctx, fresh, payg, b, order, now)
		return err
	})
	// The caller's context may be what ended; the reads that settle the
	// outcome and the cache drops must still run.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), balanceOrderRecoverTimeout)
	defer cancel()
	if applied && keyID != "" {
		// Harmless if the transaction rolled back. DebitLimit already
		// dropped the PAYG budget cache. It gets a timeout of its own: the
		// recovery reads below may have used up rctx.
		defer func() {
			ictx, icancel := context.WithTimeout(context.WithoutCancel(ctx), balanceOrderRecoverTimeout)
			defer icancel()
			s.invalidateTokenKey(ictx, keyID)
		}()
	}
	switch {
	case err == nil:
	case !applied && (errors.Is(err, budget.ErrInsufficientBalance) || errors.Is(err, store.ErrNotFound)):
		// No PAYG budget reads as an empty balance.
		return balanceOrderResult{}, newAPIErr(http.StatusPaymentRequired, "insufficient_balance", "the PAYG balance is too low for this package")
	default:
		var aerr *apiErr
		if errors.As(err, &aerr) {
			return balanceOrderResult{}, aerr
		}
		var refund *tokenRefundError
		if errors.As(err, &refund) {
			code := "order_not_applicable"
			if refund.why == "no active package" {
				code = "no_active_package"
			}
			return balanceOrderResult{}, newAPIErr(http.StatusConflict, code, "the package cannot be applied: "+refund.why)
		}
		// The commit may have landed before the error (a deadline during
		// commit). The order row tells.
		existing, gerr := s.db.PaymentOrders().GetByIdempotencyKey(rctx, idem)
		switch {
		case gerr == nil && existing.ID == order.ID:
			s.log.Warn("token: balance purchase committed despite an error", "order", order.ID, "err", err)
		case gerr == nil:
			// Another instance won the same idempotency value.
			return s.balanceOrderReplayOf(existing, fresh.GoogleSub, in)
		default:
			return balanceOrderResult{}, s.internalAPIErr(err)
		}
	}

	saved, err := s.db.PaymentOrders().Get(rctx, order.ID)
	if err != nil {
		// Committed: answer from what was written rather than fail.
		s.log.Warn("token: read back balance order", "order", order.ID, "err", err)
		saved = order
		saved.TokenKeyID = keyID
	}
	return balanceOrderResult{Order: saved, KeyID: keyID, Plaintext: plaintext}, nil
}

// applyBalanceOrder is the purchase transaction, run by DebitLimit under the
// budget lock with its deadline ctx: lower the PAYG limit by the price,
// record the adjustment, insert the completed order and grant the package.
// It must not call the budget engine.
func (s *Server) applyBalanceOrder(ctx context.Context, user store.PortalUser, payg store.APIKey, b store.Budget, order store.PaymentOrder, now time.Time) (keyID, plaintext string, err error) {
	if s.balanceOrderBeforeApply != nil {
		s.balanceOrderBeforeApply()
	}
	// A token-capped budget reads limit_micros 0 as "no USD cap"; a debit
	// that lands there would leave USD spend uncapped.
	if b.LimitTokens > 0 {
		return "", "", errBalanceNotEligible
	}
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = tx.Rollback() }()
	// Admin top-ups and adjustments take the first lock, token grants and
	// key deletes the second; both are no-ops on SQLite.
	if err := s.budgets.LockKeyTopup(ctx, tx, payg.ID); err != nil {
		return "", "", err
	}
	if err := s.budgets.LockKeyTopup(ctx, tx, "token_sub:"+user.GoogleSub); err != nil {
		return "", "", err
	}
	if order.TokenKeyID == "" {
		// Re-checked under the lock for purchases on other instances.
		if aerr := s.checkTokenKeyRoom(ctx, tx, user); aerr != nil {
			return "", "", aerr
		}
	}
	before, after, err := s.budgets.IncrementLimitOnTx(ctx, tx, b.ID, -order.BalanceMicros)
	if err != nil {
		return "", "", err
	}
	// DebitLimit checked the balance against b.LimitMicros. An admin change
	// or another instance may have lowered the limit since; a raised limit
	// only adds room.
	if before < b.LimitMicros {
		return "", "", errBalanceChanged
	}
	ref := "token_order:" + order.ID
	if err := s.db.LimitAdjustments().CreateOnTx(ctx, tx, store.KeyLimitAdjustment{
		ID: uuid.NewString(), TenantID: payg.TenantID, KeyID: payg.ID, BudgetID: b.ID,
		DeltaMicros: -order.BalanceMicros, Reason: ref, LimitBeforeMicros: before, LimitAfterMicros: after,
		IdempotencyKey: ref, Actor: order.Actor, CreatedAt: now,
	}); err != nil {
		return "", "", err
	}
	if err := s.db.PaymentOrders().CreateOnTx(ctx, tx, order); err != nil {
		return "", "", err
	}
	keyID, plaintext, err = s.fulfilTokenOrderOnTx(ctx, tx, order, now)
	if err != nil {
		return "", "", err
	}
	if order.CouponID != "" {
		if err := s.takeTokenCouponOnTx(ctx, tx, order, now); err != nil {
			return "", "", err
		}
	}
	if s.balanceOrderBeforeCommit != nil {
		if err := s.balanceOrderBeforeCommit(); err != nil {
			return "", "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return keyID, plaintext, err
	}
	if s.balanceOrderAfterCommit != nil {
		if err := s.balanceOrderAfterCommit(); err != nil {
			return keyID, plaintext, err
		}
	}
	return keyID, plaintext, nil
}

// balanceOrderReplay looks up the order already made with idem. found is
// false when there is none.
func (s *Server) balanceOrderReplay(ctx context.Context, sub, idem string, in balanceOrderInput) (balanceOrderResult, bool, *apiErr) {
	existing, err := s.db.PaymentOrders().GetByIdempotencyKey(ctx, idem)
	if errors.Is(err, store.ErrNotFound) {
		return balanceOrderResult{}, false, nil
	}
	if err != nil {
		return balanceOrderResult{}, false, s.internalAPIErr(err)
	}
	res, aerr := s.balanceOrderReplayOf(existing, sub, in)
	return res, true, aerr
}

// balanceOrderReplayOf returns existing as the answer to a retried request,
// or idempotency_conflict when the request asks for something else. The key
// plaintext is never sent again.
func (s *Server) balanceOrderReplayOf(existing store.PaymentOrder, sub string, in balanceOrderInput) (balanceOrderResult, *apiErr) {
	same := existing.GoogleSub == sub && existing.Product == store.ProductToken &&
		existing.PayMethod == store.PayMethodBalance && existing.TokenPackageID == in.PackageID &&
		existing.CouponCode == in.CouponCode
	if same && in.TargetKeyID != "" {
		same = !existing.TokenNewKey && existing.TokenKeyID == in.TargetKeyID
	} else if same {
		same = existing.TokenNewKey && existing.TokenKeyName == in.NewKeyName
	}
	if !same {
		return balanceOrderResult{}, newAPIErr(http.StatusConflict, "idempotency_conflict", "this idempotency key was used for a different request")
	}
	return balanceOrderResult{Order: existing, KeyID: existing.TokenKeyID, Replayed: true}, nil
}

// ownTokenKey returns the user's token key keyID for a top-up: 404
// key_not_found when it is not theirs (ownedTokenKey), 409
// token_key_disabled when it is disabled.
func (s *Server) ownTokenKey(ctx context.Context, sub, keyID string) (store.TokenKey, *apiErr) {
	tk, key, aerr := s.ownedTokenKey(ctx, sub, keyID)
	if aerr != nil {
		return store.TokenKey{}, aerr
	}
	if key.Disabled {
		return store.TokenKey{}, newAPIErr(http.StatusConflict, "token_key_disabled", "the token key is disabled")
	}
	return tk, nil
}

// checkTokenKeyRoom refuses with token_key_limit when user already holds as
// many token keys as their limit allows. A nil tx counts in a transaction
// of its own.
func (s *Server) checkTokenKeyRoom(ctx context.Context, tx *sql.Tx, user store.PortalUser) *apiErr {
	return s.checkTokenKeyRoomPlus(ctx, tx, user, 0)
}

// checkTokenKeyRoomPlus is checkTokenKeyRoom counting pending keys more
// that may still be created (open new-key payment links).
func (s *Server) checkTokenKeyRoomPlus(ctx context.Context, tx *sql.Tx, user store.PortalUser, pending int) *apiErr {
	if tx == nil {
		own, err := s.db.SQL().BeginTx(ctx, nil)
		if err != nil {
			return s.internalAPIErr(err)
		}
		defer func() { _ = own.Rollback() }()
		tx = own
	}
	n, err := s.db.TokenKeys().CountBySubOnTx(ctx, tx, user.GoogleSub)
	if err != nil {
		return s.internalAPIErr(err)
	}
	if limit := user.EffectiveTokenKeyLimit(); n+pending >= limit {
		msg := fmt.Sprintf("you already have %d token keys, the most allowed", limit)
		if pending > 0 {
			msg = fmt.Sprintf("you reached your limit of %d token keys, counting unpaid checkouts for new keys", limit)
		}
		return newAPIErr(http.StatusConflict, "token_key_limit", msg)
	}
	return nil
}
