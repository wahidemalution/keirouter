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
	"github.com/mydisha/keirouter/backend/internal/crypto"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// markTokenOrderPaid settles a token package order exactly once: the guarded
// transition out of a settleable status must win, then the user's token key
// gains the package (created on the first purchase). It never adds PAYG
// credit. It grants the package as copied at checkout. A payment that
// cannot be applied (an order without that copy whose package was deleted,
// a deleted portal user, or a days package with no active package) moves the
// order to manual with reason refund_required, grants nothing and reports
// applied=false.
func (s *Server) markTokenOrderPaid(ctx context.Context, order store.PaymentOrder, to store.PaymentOrderStatus, actor, reason string) (bool, error) {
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
	// same limit, or both create the token key.
	if err := s.budgets.LockKeyTopup(ctx, tx, "token_sub:"+order.GoogleSub); err != nil {
		return false, err
	}

	pkg, ok, err := s.tokenOrderPackageOnTx(ctx, tx, order)
	if err != nil {
		return false, err
	}
	if !ok {
		return s.markTokenOrderManualOnTx(ctx, tx, order, actor, "package deleted", reason)
	}
	// The user can be deleted between checkout and payment; without it there
	// is no key to grant to, so the payment goes to manual instead of failing
	// on every retry.
	user, err := s.db.PortalUsers().GetBySub(ctx, order.GoogleSub)
	if errors.Is(err, store.ErrNotFound) {
		return s.markTokenOrderManualOnTx(ctx, tx, order, actor, "portal user deleted", reason)
	}
	if err != nil {
		return false, fmt.Errorf("token: load portal user: %w", err)
	}

	settings, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		return false, err
	}
	// An order made before families existed has none and settles into the
	// default family. Without one, or with a family that is gone, the
	// payment is refunded instead of landing somewhere else.
	familyID := order.TokenFamilyID
	if familyID == "" {
		familyID = settings.DefaultFamilyID
	}
	if familyID == "" {
		return s.markTokenOrderManualOnTx(ctx, tx, order, actor, "order has no family and no default family is set", reason)
	}
	// Read inside the transaction, so a family deleted while the order is
	// being settled is seen here and never gets an orphan balance.
	if ok, err := s.db.TokenFamilies().ExistsOnTx(ctx, tx, familyID); err != nil {
		return false, err
	} else if !ok {
		return s.markTokenOrderManualOnTx(ctx, tx, order, actor, "token family deleted", reason)
	}

	now := time.Now()
	sub, err := s.db.TokenSubscriptions().GetBySubOnTx(ctx, tx, order.GoogleSub)
	hasSub := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	balances, err := s.db.TokenFamilyBalances().ListBySubOnTx(ctx, tx, order.GoogleSub)
	if err != nil {
		return false, err
	}
	anyActive := false
	var own *store.TokenFamilyBalance
	for i := range balances {
		if now.Before(balances[i].ExpiresAt) {
			anyActive = true
		}
		if balances[i].FamilyID == familyID {
			own = &balances[i]
		}
	}

	var state tokenpkg.State
	if hasSub {
		state.Limits = tokenpkg.Limits{RPM: sub.RPMLimit, Concurrency: sub.ConcurrencyLimit}
	}
	if own != nil {
		bud, err := s.budgets.GetOnTx(ctx, tx, own.BudgetID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return false, err
		}
		_, used, err := s.db.Usage().SpendAndTokens(ctx, store.ScopeTokenFamily, own.ID, budget.PeriodStart("total", now))
		if err != nil {
			return false, err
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
		return false, err
	}
	res, err := tokenpkg.Apply(state, pkg, planLimits, anyActive, now)
	if errors.Is(err, tokenpkg.ErrNoActivePackage) {
		return s.markTokenOrderManualOnTx(ctx, tx, order, actor, "no active package", reason)
	}
	if err != nil {
		return false, err
	}

	if res.LimitTokens <= 0 {
		// Only a days package on an unused family whose budget was lost lands
		// here; the smallest non-zero limit keeps it from being unlimited.
		res.LimitTokens = 1
	}

	applied, err := s.db.PaymentOrders().TransitionFromOnTx(ctx, tx, order.ID, store.PaymentSettleable, to, actor, reason, now.UTC().Format(time.RFC3339))
	if err != nil || !applied {
		return false, err
	}
	if !hasSub {
		if sub, err = s.ensureTokenKeyOnTx(ctx, tx, order.GoogleSub, user.Email, settings); err != nil {
			return false, err
		}
	}
	bal, bud, err := s.ensureFamilyBalanceOnTx(ctx, tx, order.GoogleSub, sub.KeyID, familyID, now)
	if err != nil {
		return false, err
	}
	if err := s.budgets.SetTokenLimitOnTx(ctx, tx, bud.ID, res.LimitTokens); err != nil {
		return false, err
	}
	if err := s.db.TokenFamilyBalances().SetExpiresOnTx(ctx, tx, bal.ID, res.ExpiresAt); err != nil {
		return false, err
	}
	// The key lives as long as its longest balance.
	subExpires := res.ExpiresAt
	for _, b := range balances {
		if b.ID != bal.ID && b.ExpiresAt.After(subExpires) {
			subExpires = b.ExpiresAt
		}
	}
	if err := s.db.TokenSubscriptions().SetExpiresOnTx(ctx, tx, order.GoogleSub, subExpires); err != nil {
		return false, err
	}
	if err := s.db.TokenSubscriptions().SetLimitsOnTx(ctx, tx, order.GoogleSub, res.Limits.RPM, res.Limits.Concurrency); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if s.budgetEngine != nil {
		s.budgetEngine.InvalidateBudgetCacheForScope(store.ScopeTokenFamily, bal.ID)
	}
	s.invalidateTokenSub(sub.KeyID)
	return true, nil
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
	if err := tx.Commit(); err != nil {
		return false, err
	}
	s.log.Error("token: payment cannot be applied; refund it", "order", order.ID, "package", order.TokenPackageID, "reason", reason)
	return false, nil
}

// ensureFamilyBalanceOnTx returns a user's balance in a family and its token
// budget, creating both on the first purchase. A balance whose budget was
// removed gets it back under the same id, so the purchase still lands on a
// token-only budget.
func (s *Server) ensureFamilyBalanceOnTx(ctx context.Context, tx *sql.Tx, googleSub, keyID, familyID string, now time.Time) (store.TokenFamilyBalance, store.Budget, error) {
	bal, err := s.db.TokenFamilyBalances().GetOnTx(ctx, tx, googleSub, familyID)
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

// ensureTokenKeyOnTx creates a user's token key: the key and the
// subscription holding the sealed key. Balances live per family, so the key
// has no budget of its own. The key has no model
// override, so it follows the token plan's allowed models. The subscription
// starts expired; the caller sets the real expiry.
func (s *Server) ensureTokenKeyOnTx(ctx context.Context, tx *sql.Tx, sub, email string, settings tokenpkg.Settings) (store.TokenSubscription, error) {
	issued, err := s.identity.Generate(store.DefaultTenantID, "", "token:"+email)
	if err != nil {
		return store.TokenSubscription{}, err
	}
	issued.Record.PlanID = settings.PlanID
	if err := s.identity.Keys().CreateOnTx(ctx, tx, issued.Record); err != nil {
		return store.TokenSubscription{}, err
	}
	now := time.Now()
	sealed := crypto.Sealed{}
	if s.vault != nil {
		if sealed, err = s.vault.Sealer().SealString(issued.Plaintext); err != nil {
			return store.TokenSubscription{}, err
		}
	}
	ts := store.TokenSubscription{
		GoogleSub: sub, KeyID: issued.Record.ID, SealedKey: sealed,
		ExpiresAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.db.TokenSubscriptions().CreateOnTx(ctx, tx, ts); err != nil {
		return store.TokenSubscription{}, err
	}
	return ts, nil
}
