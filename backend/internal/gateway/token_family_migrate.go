package gateway

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// gptFamilyID is the id of the family that takes over the token plan's
// models. It is fixed so two instances booting together cannot both create
// one.
const gptFamilyID = "token-family-gpt"

// MigrateTokenFamilies runs the one-time move of token users into family GPT
// at startup. A failure is logged and the server keeps serving; the move is
// retried on the next start.
func (s *Server) MigrateTokenFamilies(ctx context.Context) {
	if err := s.migrateTokenFamilies(ctx); err != nil {
		s.log.Error("token families: migration failed and rolled back; retrying on next start", "err", err)
	}
}

type legacyTokenBalance struct {
	sub       store.TokenSubscription
	budgetIDs []string
	remaining int64
}

// migrateTokenFamilies moves the token users of the single-plan era into
// family GPT: the family holds the plan's chains, existing packages credit
// it, and every token key gets a GPT balance with the same expiry and the
// tokens it had left. Old usage rows carry no balance id, so the balance's
// limit is the remaining tokens, not the old limit.
//
// It is one transaction. On failure nothing is written and
// DefaultFamilyID stays unset, so the next start tries again.
func (s *Server) migrateTokenFamilies(ctx context.Context) error {
	settings, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		return err
	}
	// A set id means the move is done. It must never run again, even when
	// the family was deleted later: the old budgets are gone by then, so a
	// second run would read every balance as empty.
	if settings.DefaultFamilyID != "" {
		return nil
	}
	plan, err := s.db.Plans().Get(ctx, settings.PlanID)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("token families: token plan %q not found", settings.PlanID)
	}
	if err != nil {
		return err
	}

	now := time.Now()
	family, err := s.gptFamily(ctx, plan, now)
	if err != nil {
		return err
	}
	legacy, err := s.legacyTokenBalances(ctx, now)
	if err != nil {
		return err
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.db.TokenFamilies().CreateOnTx(ctx, tx, family); errors.Is(err, store.ErrAlreadyExists) {
		// Another instance won the race and saved the settings with it.
		s.log.Info("token families: family GPT already created by another instance")
		return nil
	} else if err != nil {
		return fmt.Errorf("token families: create family GPT: %w", err)
	}
	if _, err := s.db.TokenPackages().SetFamilyWhereEmptyOnTx(ctx, tx, family.ID); err != nil {
		return err
	}
	for _, l := range legacy {
		// A balance that exists already holds real purchases and usage.
		if _, err := s.db.TokenFamilyBalances().GetOnTx(ctx, tx, l.sub.GoogleSub, family.ID); err == nil {
			s.log.Info("token families: balance already exists; left as is", "sub", l.sub.GoogleSub)
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		bal, bud, err := s.ensureFamilyBalanceOnTx(ctx, tx, l.sub.GoogleSub, l.sub.KeyID, family.ID, now)
		if err != nil {
			return err
		}
		// A zero token limit reads as unlimited, so an empty balance keeps
		// the smallest limit; any request needs more than that and is refused.
		limit := max(l.remaining, 1)
		if err := s.budgets.SetTokenLimitOnTx(ctx, tx, bud.ID, limit); err != nil {
			return err
		}
		if err := s.db.TokenFamilyBalances().SetExpiresOnTx(ctx, tx, bal.ID, l.sub.ExpiresAt); err != nil {
			return err
		}
		for _, id := range l.budgetIDs {
			if err := s.budgets.DeleteOnTx(ctx, tx, id); err != nil {
				return err
			}
		}
	}
	settings.DefaultFamilyID = family.ID
	if err := tokenpkg.SaveOnTx(ctx, tx, s.db.Settings(), settings); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, l := range legacy {
		if s.budgetEngine != nil {
			s.budgetEngine.InvalidateBudgetCacheForScope(store.ScopeAPIKey, l.sub.KeyID)
		}
		s.invalidateTokenSub(l.sub.KeyID)
	}
	s.log.Info("token families: moved existing token users into family GPT",
		"family", family.ID, "chains", len(family.Chains), "users", len(legacy))
	return nil
}

// gptFamily builds family GPT from the chains of the default tenant named in
// the plan's allowed models. A model without a chain is logged and skipped.
func (s *Server) gptFamily(ctx context.Context, plan store.Plan, now time.Time) (store.TokenFamily, error) {
	chains, err := s.db.Chains().ListByTenant(ctx, store.DefaultTenantID)
	if err != nil {
		return store.TokenFamily{}, err
	}
	byName := make(map[string]string, len(chains))
	for _, c := range chains {
		byName[strings.ToLower(strings.TrimSpace(c.Name))] = c.ID
	}
	f := store.TokenFamily{
		ID: gptFamilyID, TenantID: store.DefaultTenantID, Name: "GPT", Enabled: true,
		CreatedAt: now, UpdatedAt: now,
	}
	seen := map[string]bool{}
	for _, m := range store.GetPlanAllowedModels(plan) {
		id, ok := byName[strings.ToLower(m)]
		if !ok {
			s.log.Error("token families: plan model has no chain; left out of family GPT", "plan", plan.ID, "model", m)
			continue
		}
		if !seen[id] {
			seen[id] = true
			f.Chains = append(f.Chains, store.TokenFamilyChain{ChainID: id})
		}
	}
	return f, nil
}

// legacyTokenBalances reads what each token key has left under its old
// api_key budget. A key without a token limit (none, or 0, which reads as
// unlimited) gets nothing, as fulfilment does.
func (s *Server) legacyTokenBalances(ctx context.Context, now time.Time) ([]legacyTokenBalance, error) {
	subs, err := s.db.TokenSubscriptions().List(ctx)
	if err != nil {
		return nil, err
	}
	var out []legacyTokenBalance
	for _, sub := range subs {
		l := legacyTokenBalance{sub: sub}
		buds, err := s.budgets.ListByScope(ctx, store.ScopeAPIKey, sub.KeyID)
		if err != nil {
			return nil, err
		}
		var limit int64
		for _, b := range buds {
			if b.LimitTokens > 0 {
				// The old engine enforced every budget, so the tightest rules.
				if limit == 0 || b.LimitTokens < limit {
					limit = b.LimitTokens
				}
				l.budgetIDs = append(l.budgetIDs, b.ID)
			}
		}
		if limit <= 0 {
			s.log.Error("token families: token key has no token limit; its family balance starts empty",
				"key", sub.KeyID, "sub", sub.GoogleSub)
			out = append(out, l)
			continue
		}
		_, used, err := s.db.Usage().SpendAndTokens(ctx, store.ScopeAPIKey, sub.KeyID, budget.PeriodStart("total", now))
		if err != nil {
			return nil, err
		}
		l.remaining = max(limit-used, 0)
		out = append(out, l)
	}
	return out, nil
}
