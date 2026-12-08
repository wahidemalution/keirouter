package gateway

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mydisha/keirouter/backend/internal/crypto"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// oldestTokenKey returns a portal user's first token key (by created_at,
// then key id), or store.ErrNotFound when the user has none. The portal and
// admin endpoints that know one key per user act on it.
func (s *Server) oldestTokenKey(ctx context.Context, sub string) (store.TokenKey, error) {
	keys, err := s.db.TokenKeys().ListBySub(ctx, sub)
	if err != nil {
		return store.TokenKey{}, err
	}
	if len(keys) == 0 {
		return store.TokenKey{}, store.ErrNotFound
	}
	return keys[0], nil
}

// createTokenKeyOnTx creates a token key for the portal user sub: the api
// key on the token plan and its token_keys row holding the sealed plaintext.
// Balances live per family, so the key has no budget of its own, and it has
// no model override. It starts expired; the caller sets the real expiry. It
// returns the plaintext once.
func (s *Server) createTokenKeyOnTx(ctx context.Context, tx *sql.Tx, sub, email, name string, settings tokenpkg.Settings) (store.TokenKey, string, error) {
	issued, err := s.identity.Generate(store.DefaultTenantID, "", "token:"+email)
	if err != nil {
		return store.TokenKey{}, "", err
	}
	issued.Record.PlanID = settings.PlanID
	if err := s.identity.Keys().CreateOnTx(ctx, tx, issued.Record); err != nil {
		return store.TokenKey{}, "", err
	}
	now := time.Now()
	sealed := crypto.Sealed{}
	if s.vault != nil {
		if sealed, err = s.vault.Sealer().SealString(issued.Plaintext); err != nil {
			return store.TokenKey{}, "", err
		}
	}
	k := store.TokenKey{
		KeyID: issued.Record.ID, GoogleSub: sub, Name: name, SealedKey: sealed,
		ExpiresAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.db.TokenKeys().CreateOnTx(ctx, tx, k); err != nil {
		return store.TokenKey{}, "", err
	}
	return k, issued.Plaintext, nil
}

// deleteTokenKeys deletes token keys of the portal user sub with their
// family balances and the balances' budgets, in one transaction under the
// lock purchases take, so a purchase cannot land on a key being deleted.
// withOwnerless also deletes the user's owner-less balances and their
// budgets, for a user who is being deleted.
func (s *Server) deleteTokenKeys(ctx context.Context, sub string, keyIDs []string, withOwnerless bool) error {
	if len(keyIDs) == 0 && !withOwnerless {
		return nil
	}
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.budgets.LockKeyTopup(ctx, tx, "token_sub:"+sub); err != nil {
		return err
	}
	var balanceIDs []string
	for _, keyID := range keyIDs {
		bals, err := s.db.TokenFamilyBalances().DeleteByKeyOnTx(ctx, tx, keyID)
		if err != nil {
			return err
		}
		for _, b := range bals {
			if err := s.budgets.DeleteOnTx(ctx, tx, b.BudgetID); err != nil {
				return err
			}
			balanceIDs = append(balanceIDs, b.ID)
		}
		// The token_keys row goes with the api key.
		if err := s.identity.Keys().DeleteOnTx(ctx, tx, keyID); err != nil {
			return err
		}
	}
	if withOwnerless {
		bals, err := s.db.TokenFamilyBalances().DeleteOwnerlessBySubOnTx(ctx, tx, sub)
		if err != nil {
			return err
		}
		for _, b := range bals {
			if err := s.budgets.DeleteOnTx(ctx, tx, b.BudgetID); err != nil {
				return err
			}
			balanceIDs = append(balanceIDs, b.ID)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, keyID := range keyIDs {
		s.identity.InvalidateAuthCacheForKey(keyID)
		s.invalidateTokenSub(keyID)
	}
	if s.budgetEngine != nil {
		for _, id := range balanceIDs {
			s.budgetEngine.InvalidateBudgetCacheForScope(store.ScopeTokenFamily, id)
		}
	}
	return nil
}

// deletePortalUserKeys deletes everything a portal user holds besides the
// PAYG key: token keys with their family balances and budgets, owner-less
// balances, and management keys. Their rows would cascade away with the
// portal user and leave the api keys behind. Call it before deleting the
// user or the PAYG key.
func (s *Server) deletePortalUserKeys(ctx context.Context, sub string) error {
	tkeys, err := s.db.TokenKeys().ListBySub(ctx, sub)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(tkeys))
	for _, k := range tkeys {
		ids = append(ids, k.KeyID)
	}
	if err := s.deleteTokenKeys(ctx, sub, ids, true); err != nil {
		return err
	}
	mkeys, err := s.db.ManagementKeys().ListBySub(ctx, sub)
	if err != nil || len(mkeys) == 0 {
		return err
	}
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, k := range mkeys {
		if err := s.db.ManagementKeys().DeleteOnTx(ctx, tx, k.KeyID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := s.identity.Keys().DeleteOnTx(ctx, tx, k.KeyID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, k := range mkeys {
		s.identity.InvalidateAuthCacheForKey(k.KeyID)
	}
	return nil
}

// invalidateTokenKey drops the cached state of a token key and the cached
// budgets of its balances, so a change takes effect immediately on this
// instance. Call it after the change commits.
func (s *Server) invalidateTokenKey(ctx context.Context, keyID string) {
	if s.budgetEngine != nil {
		bals, err := s.db.TokenFamilyBalances().ListByKey(ctx, keyID)
		if err != nil {
			s.log.Error("token: list balances to drop cached budgets", "key", keyID, "err", err)
		}
		for _, b := range bals {
			s.budgetEngine.InvalidateBudgetCacheForScope(store.ScopeTokenFamily, b.ID)
		}
	}
	s.invalidateTokenSub(keyID)
}

// isTokenKey reports whether keyID is a token package key.
func (s *Server) isTokenKey(ctx context.Context, keyID string) (bool, error) {
	_, err := s.db.TokenKeys().Get(ctx, keyID)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, store.ErrNotFound):
		return false, nil
	}
	return false, err
}
