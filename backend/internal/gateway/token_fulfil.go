package gateway

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// markTokenOrderPaid settles a token package order exactly once: the guarded
// transition out of a settleable status must win, then the order's token key
// gains the package (fulfilTokenOrderOnTx). It never adds PAYG credit. A
// payment that cannot be applied (an order without the checkout copy whose
// package was deleted, a deleted portal user, a deleted family, a days
// package with no active package, or a named key the user does not own)
// moves the order to manual with reason refund_required, grants nothing and
// reports applied=false.
func (s *Server) markTokenOrderPaid(ctx context.Context, order store.PaymentOrder, to store.PaymentOrderStatus, actor, reason string) (bool, error) {
	// A balance order was paid and granted when it was created.
	if order.PayMethod == store.PayMethodBalance {
		return false, fmt.Errorf("token: order %s was paid from the balance and cannot be settled again", order.ID)
	}
	if !order.Status.Settleable() {
		return false, nil
	}
	if order.Product != store.ProductToken {
		return false, fmt.Errorf("token: order %s is a %s order", order.ID, productOrCredit(order.Product))
	}
	if order.TokenPackageID == "" {
		return false, errors.New("token: order has no package")
	}
	reason = latePaymentReason(order.Status, reason)

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize fulfilments per user so two paid orders cannot both read the
	// same limit, or both create a token key.
	if err := s.budgets.LockKeyTopup(ctx, tx, "token_sub:"+order.GoogleSub); err != nil {
		return false, err
	}
	now := time.Now()
	applied, err := s.db.PaymentOrders().TransitionFromOnTx(ctx, tx, order.ID, store.PaymentSettleable, to, actor, reason, now.UTC().Format(time.RFC3339))
	if err != nil || !applied {
		return false, err
	}
	keyID, _, err := s.fulfilTokenOrderOnTx(ctx, tx, order, now)
	var refund *tokenRefundError
	if errors.As(err, &refund) {
		_ = tx.Rollback()
		return s.markTokenOrderManual(ctx, order, actor, refund.why, reason)
	}
	if err != nil {
		return false, err
	}
	if order.CouponID != "" {
		counted, err := s.db.HostingCoupons().ConsumeOnTx(ctx, tx, order.ID, now)
		if err != nil {
			return false, err
		}
		if !counted {
			s.log.Warn("token: paid coupon order could not be counted against the coupon",
				"order", order.ID, "coupon", order.CouponCode)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	s.invalidateTokenKey(ctx, keyID)
	return true, nil
}

// tokenRefundError is a paid token order that cannot be applied; the order
// goes to manual with reason refund_required and why.
type tokenRefundError struct{ why string }

func (e *tokenRefundError) Error() string { return "token: payment cannot be applied: " + e.why }

func refundToken(why string) error { return &tokenRefundError{why: why} }

// fulfilTokenOrderOnTx grants a paid token order within tx, which already
// moved the order to paid under the per-user lock. The target key is the
// order's TokenKeyID when set (it must belong to the order's user); else,
// for a portal order of a user with exactly one token key, that key; else a
// new token key named TokenKeyName. The key's balance in the order's family
// gains the package; a user's owner-less balance in that family is adopted
// instead of opening a second one. The key's expiry follows its longest
// balance and its rate limits follow tokenpkg.Apply. The order records the
// key it went to. plaintext is set only when a key was created. A
// *tokenRefundError means nothing may be granted; the caller rolls tx back.
func (s *Server) fulfilTokenOrderOnTx(ctx context.Context, tx *sql.Tx, order store.PaymentOrder, now time.Time) (keyID, plaintext string, err error) {
	pkg, ok, err := s.tokenOrderPackageOnTx(ctx, tx, order)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", refundToken("package deleted")
	}
	// The user can be deleted between checkout and payment; without it there
	// is no key to grant to, so the payment goes to manual instead of failing
	// on every retry.
	user, err := s.db.PortalUsers().GetBySub(ctx, order.GoogleSub)
	if errors.Is(err, store.ErrNotFound) {
		return "", "", refundToken("portal user deleted")
	}
	if err != nil {
		return "", "", fmt.Errorf("token: load portal user: %w", err)
	}

	settings, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		return "", "", err
	}
	// An order made before families existed has none and settles into the
	// default family. Without one, or with a family that is gone, the
	// payment is refunded instead of landing somewhere else.
	familyID := order.TokenFamilyID
	if familyID == "" {
		familyID = settings.DefaultFamilyID
	}
	if familyID == "" {
		return "", "", refundToken("order has no family and no default family is set")
	}
	// Read inside the transaction, so a family deleted while the order is
	// being settled is seen here and never gets an orphan balance.
	if ok, err := s.db.TokenFamilies().ExistsOnTx(ctx, tx, familyID); err != nil {
		return "", "", err
	} else if !ok {
		return "", "", refundToken("token family deleted")
	}

	key, hasKey, err := s.tokenOrderKeyOnTx(ctx, tx, order)
	if err != nil {
		return "", "", err
	}
	var balances []store.TokenFamilyBalance
	var own *store.TokenFamilyBalance
	if hasKey {
		if balances, err = s.db.TokenFamilyBalances().ListByKeyOnTx(ctx, tx, key.KeyID); err != nil {
			return "", "", err
		}
		for i := range balances {
			if balances[i].FamilyID == familyID {
				own = &balances[i]
			}
		}
	}
	adopt := false
	if own == nil {
		// A balance left without an owner key (its user had none when
		// balances moved to keys) holds paid tokens: the key takes it over.
		orphan, err := s.db.TokenFamilyBalances().GetOwnerlessOnTx(ctx, tx, order.GoogleSub, familyID)
		switch {
		case err == nil:
			own, adopt = &orphan, true
			balances = append(balances, orphan)
		case !errors.Is(err, store.ErrNotFound):
			return "", "", err
		}
	}
	anyActive := false
	for _, b := range balances {
		if now.Before(b.ExpiresAt) {
			anyActive = true
		}
	}

	var state tokenpkg.State
	if hasKey {
		state.Limits = tokenpkg.Limits{RPM: key.RPMLimit, Concurrency: key.ConcurrencyLimit}
	}
	if own != nil {
		bud, err := s.budgets.GetOnTx(ctx, tx, own.BudgetID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return "", "", err
		}
		_, used, err := s.db.Usage().SpendAndTokens(ctx, store.ScopeTokenFamily, own.ID, budget.PeriodStart("total", now))
		if err != nil {
			return "", "", err
		}
		limit := bud.LimitTokens
		if limit <= 0 {
			// The budget was removed or zeroed, and 0 reads as unlimited.
			// Fail closed: whatever was left before is gone.
			s.log.Error("token: family budget has no token limit; resetting to used tokens",
				"balance", own.ID, "order", order.ID, "used", used)
			limit = used
		}
		state.Exists, state.ExpiresAt, state.UsedTokens, state.LimitTokens = true, own.ExpiresAt, used, limit
	}

	planLimits, err := s.tokenPlanLimits(ctx, settings.PlanID)
	if err != nil {
		return "", "", err
	}
	res, err := tokenpkg.Apply(state, pkg, planLimits, anyActive, now)
	if errors.Is(err, tokenpkg.ErrNoActivePackage) {
		return "", "", refundToken("no active package")
	}
	if err != nil {
		return "", "", err
	}
	if res.LimitTokens <= 0 {
		// Only a days package on an unused family whose budget was lost lands
		// here; the smallest non-zero limit keeps it from being unlimited.
		res.LimitTokens = 1
	}

	if !hasKey {
		if key, plaintext, err = s.createTokenKeyOnTx(ctx, tx, order.GoogleSub, user.Email, order.TokenKeyName, settings); err != nil {
			return "", "", err
		}
	}
	if adopt {
		if err := s.db.TokenFamilyBalances().AdoptOnTx(ctx, tx, own.ID, key.KeyID); err != nil {
			return "", "", fmt.Errorf("token: adopt owner-less balance: %w", err)
		}
		s.log.Info("token: key adopted an owner-less balance", "key", key.KeyID, "balance", own.ID, "order", order.ID)
	}
	bal, bud, err := s.ensureFamilyBalanceOnTx(ctx, tx, order.GoogleSub, key.KeyID, familyID, now)
	if err != nil {
		return "", "", err
	}
	if err := s.budgets.SetTokenLimitOnTx(ctx, tx, bud.ID, res.LimitTokens); err != nil {
		return "", "", err
	}
	if err := s.db.TokenFamilyBalances().SetExpiresOnTx(ctx, tx, bal.ID, res.ExpiresAt); err != nil {
		return "", "", err
	}
	// The key lives as long as its longest balance.
	keyExpires := res.ExpiresAt
	for _, b := range balances {
		if b.ID != bal.ID && b.ExpiresAt.After(keyExpires) {
			keyExpires = b.ExpiresAt
		}
	}
	if err := s.db.TokenKeys().SetExpiresOnTx(ctx, tx, key.KeyID, keyExpires); err != nil {
		return "", "", err
	}
	if err := s.db.TokenKeys().SetLimitsOnTx(ctx, tx, key.KeyID, res.Limits.RPM, res.Limits.Concurrency); err != nil {
		return "", "", err
	}
	if err := s.db.PaymentOrders().SetTokenKeyIDOnTx(ctx, tx, order.ID, key.KeyID); err != nil {
		return "", "", err
	}
	return key.KeyID, plaintext, nil
}

// tokenOrderKeyOnTx returns the existing token key an order tops up, or
// ok=false when the order makes a new key. A named key the order's user
// does not own is a refund. A gateway order naming no key whose Source is
// portal or empty (orders made before Source existed, or an in-memory order
// the store has not defaulted yet) tops up the user's key when there is
// exactly one, unless it asked for a new key.
func (s *Server) tokenOrderKeyOnTx(ctx context.Context, tx *sql.Tx, order store.PaymentOrder) (store.TokenKey, bool, error) {
	if order.TokenKeyID != "" {
		k, err := s.db.TokenKeys().GetOnTx(ctx, tx, order.TokenKeyID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && k.GoogleSub != order.GoogleSub) {
			return store.TokenKey{}, false, refundToken("token key not found")
		}
		return k, err == nil, err
	}
	// An order from the portal gateway checkout (Source portal, or empty on
	// an order built in memory before the store defaults it) that knows one
	// key per user tops up that key, as before keys were many. A balance
	// order naming no key, and a checkout that asked for a new key, always
	// make a new one.
	if (order.Source == store.OrderSourcePortal || order.Source == "") && order.PayMethod != store.PayMethodBalance && !order.TokenNewKey {
		keys, err := s.db.TokenKeys().ListBySubOnTx(ctx, tx, order.GoogleSub)
		if err != nil {
			return store.TokenKey{}, false, err
		}
		if len(keys) == 1 {
			return keys[0], true, nil
		}
	}
	return store.TokenKey{}, false, nil
}

// tokenPlanLimits returns the token plan's key rate limits, the value a nil
// subscription or package limit stands for. A missing plan reads as
// unlimited, so a purchase still settles and its limits follow the plan
// (requests fail on the missing plan until an admin restores it).
func (s *Server) tokenPlanLimits(ctx context.Context, planID string) (tokenpkg.PlanLimits, error) {
	plan, err := s.db.Plans().Get(ctx, planID)
	if errors.Is(err, store.ErrNotFound) {
		s.log.Error("token: token plan missing while applying a purchase", "plan", planID)
		return tokenpkg.PlanLimits{}, nil
	}
	if err != nil {
		return tokenpkg.PlanLimits{}, err
	}
	return tokenpkg.PlanLimits{RPM: plan.RPMLimit, Concurrency: plan.ConcurrencyLimit}, nil
}

// tokenOrderPackageOnTx returns what the order bought: the package copied at
// checkout, or the live package for orders made before checkout copied it.
// ok is false when such an old order's package was deleted.
func (s *Server) tokenOrderPackageOnTx(ctx context.Context, tx *sql.Tx, order store.PaymentOrder) (store.TokenPackage, bool, error) {
	if order.TokenKind != "" {
		return store.TokenPackage{
			ID: order.TokenPackageID, Kind: store.TokenPackageKind(order.TokenKind),
			Tokens: order.TokenAmount, Days: order.TokenDays, PriceIDR: order.AmountIDR,
			RPMLimit: order.TokenRPMLimit, ConcurrencyLimit: order.TokenConcurrencyLimit,
			FamilyID: order.TokenFamilyID,
		}, true, nil
	}
	pkg, err := s.db.TokenPackages().GetOnTx(ctx, tx, order.TokenPackageID)
	if errors.Is(err, store.ErrNotFound) {
		return store.TokenPackage{}, false, nil
	}
	return pkg, err == nil, err
}

// markTokenOrderManual records a payment that cannot be applied in a
// transaction of its own, under the per-user lock.
func (s *Server) markTokenOrderManual(ctx context.Context, order store.PaymentOrder, actor, why, reason string) (bool, error) {
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.budgets.LockKeyTopup(ctx, tx, "token_sub:"+order.GoogleSub); err != nil {
		return false, err
	}
	return s.markTokenOrderManualOnTx(ctx, tx, order, actor, why, reason)
}

// markTokenOrderManualOnTx records a payment that cannot be applied, so an
// admin refunds it. It commits tx and always reports applied=false.
func (s *Server) markTokenOrderManualOnTx(ctx context.Context, tx *sql.Tx, order store.PaymentOrder, actor, why, reason string) (bool, error) {
	if reason = strings.TrimSpace(reason); reason != "" {
		why += ". " + reason
	}
	reason = "refund_required: " + why
	moved, err := s.db.PaymentOrders().TransitionFromOnTx(ctx, tx, order.ID, store.PaymentSettleable, store.PaymentManual, actor, reason, time.Now().UTC().Format(time.RFC3339))
	if err != nil || !moved {
		return false, err
	}
	if order.CouponID != "" {
		// The payment is refunded, so the coupon use goes back too.
		if _, err := s.db.HostingCoupons().ReleaseOnTx(ctx, tx, order.ID, time.Now()); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	s.log.Error("token: payment cannot be applied; refund it", "order", order.ID, "package", order.TokenPackageID, "reason", reason)
	return false, nil
}

// ensureFamilyBalanceOnTx returns a token key's balance in a family and its
// token budget, creating both on the key's first purchase in the family. A
// balance whose budget was removed gets it back under the same id, so the
// purchase still lands on a token-only budget. googleSub is the key's owner.
func (s *Server) ensureFamilyBalanceOnTx(ctx context.Context, tx *sql.Tx, googleSub, keyID, familyID string, now time.Time) (store.TokenFamilyBalance, store.Budget, error) {
	if keyID == "" {
		return store.TokenFamilyBalance{}, store.Budget{}, errors.New("token: family balance needs a token key")
	}
	bal, err := s.db.TokenFamilyBalances().GetByKeyOnTx(ctx, tx, keyID, familyID)
	switch {
	case err == nil:
		bud, err := s.budgets.GetOnTx(ctx, tx, bal.BudgetID)
		if err == nil {
			return bal, bud, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return store.TokenFamilyBalance{}, store.Budget{}, err
		}
		bud = newFamilyBudget(bal.ID, now)
		bud.ID = bal.BudgetID
		return bal, bud, s.budgets.CreateOnTx(ctx, tx, bud)
	case !errors.Is(err, store.ErrNotFound):
		return store.TokenFamilyBalance{}, store.Budget{}, err
	}
	bal = store.TokenFamilyBalance{
		ID: uuid.NewString(), GoogleSub: googleSub, KeyID: keyID, FamilyID: familyID,
		ExpiresAt: now, CreatedAt: now, UpdatedAt: now,
	}
	bud := newFamilyBudget(bal.ID, now)
	bal.BudgetID = bud.ID
	if err := s.budgets.CreateOnTx(ctx, tx, bud); err != nil {
		return store.TokenFamilyBalance{}, store.Budget{}, err
	}
	if err := s.db.TokenFamilyBalances().CreateOnTx(ctx, tx, bal); err != nil {
		return store.TokenFamilyBalance{}, store.Budget{}, err
	}
	return bal, bud, nil
}

func newFamilyBudget(balanceID string, now time.Time) store.Budget {
	return store.Budget{
		ID: uuid.NewString(), TenantID: store.DefaultTenantID, ScopeKind: store.ScopeTokenFamily, ScopeID: balanceID,
		LimitMicros: 0, LimitTokens: 0, Period: "total", AlertPct: 80, HardCutoff: true,
		CreatedAt: now, UpdatedAt: now,
	}
}
