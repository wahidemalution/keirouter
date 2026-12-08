package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// A restored pre-0076 backup has token_subscriptions rows but no token_keys
// rows, and balances with no owner key. The startup migration heals both and
// changes nothing on a second run.
func TestMigrateTokenKeysHealsRestoredBackup(t *testing.T) {
	s, _ := newTokenTestServer(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	exp := now.Add(72 * time.Hour)

	keyID := createSubscriptionOnlyKey(t, s, tokenTestSub, exp)
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenFamilyBalances().CreateOnTx(ctx, tx, store.TokenFamilyBalance{
		ID: "bal-restored", GoogleSub: tokenTestSub, FamilyID: tokenTestFamily, BudgetID: "bud-restored",
		ExpiresAt: exp, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, tx.Commit())
	_, err = s.db.TokenKeys().Get(ctx, keyID)
	require.ErrorIs(t, err, store.ErrNotFound)

	for i := 0; i < 2; i++ {
		require.NoError(t, s.MigrateTokenKeys(ctx))

		k, err := s.db.TokenKeys().Get(ctx, keyID)
		require.NoError(t, err)
		require.Equal(t, tokenTestSub, k.GoogleSub)
		require.True(t, exp.Equal(k.ExpiresAt))
		all, err := s.db.TokenKeys().List(ctx)
		require.NoError(t, err)
		require.Len(t, all, 1)

		bals, err := s.db.TokenFamilyBalances().ListByKey(ctx, keyID)
		require.NoError(t, err)
		require.Len(t, bals, 1)
		require.Equal(t, "bal-restored", bals[0].ID)
		require.Equal(t, "bud-restored", bals[0].BudgetID)
		require.True(t, exp.Equal(bals[0].ExpiresAt))
	}
}

// createSubscriptionOnlyKey issues a token-plan key for sub the way builds
// before token keys stored it: a token_subscriptions row and no token_keys
// row.
func createSubscriptionOnlyKey(t *testing.T, s *Server, sub string, expires time.Time) string {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	issued, err := s.identity.Generate(store.DefaultTenantID, "", "token:"+sub)
	require.NoError(t, err)
	issued.Record.PlanID = tokenpkg.DefaultPlanID
	require.NoError(t, s.identity.Keys().Create(ctx, issued.Record))
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenSubscriptions().CreateOnTx(ctx, tx, store.TokenSubscription{
		GoogleSub: sub, KeyID: issued.Record.ID, ExpiresAt: expires, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, tx.Commit())
	return issued.Record.ID
}

// A purchase records the token key that owns the new balance.
func TestTokenOrderBalanceOwnedByKey(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	require.True(t, payTokenOrder(t, s, paygKey, "t1", "tp-100m"))
	sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)
	bal, _ := familyBalanceOf(t, s, tokenTestSub, tokenTestFamily)
	require.Equal(t, sub.KeyID, bal.KeyID)
}

// A failing token key heal skips the family move for this start: it must
// not run on keys that are not healed. The next start runs both.
func TestMigrateTokenDataSkipsFamiliesWhenKeysFail(t *testing.T) {
	f := newMigFix(t)
	ctx := context.Background()
	seedPortalUser(t, f.s, "sub-heal")
	keyID := createSubscriptionOnlyKey(t, f.s, "sub-heal", time.Now().Add(48*time.Hour))
	_, err := f.s.db.SQL().ExecContext(ctx, `CREATE TRIGGER fail_token_keys BEFORE INSERT ON token_keys
		BEGIN SELECT RAISE(ABORT, 'forced'); END`)
	require.NoError(t, err)

	f.s.MigrateTokenData(ctx) // logs, does not panic
	fams, err := f.s.db.TokenFamilies().List(ctx)
	require.NoError(t, err)
	require.Empty(t, fams, "the family move is skipped")
	st, err := tokenpkg.Load(ctx, f.s.db.Settings())
	require.NoError(t, err)
	require.Empty(t, st.DefaultFamilyID)

	_, err = f.s.db.SQL().ExecContext(ctx, `DROP TRIGGER fail_token_keys`)
	require.NoError(t, err)
	f.s.MigrateTokenData(ctx)
	_, err = f.s.db.TokenKeys().Get(ctx, keyID)
	require.NoError(t, err, "the heal ran")
	st, err = tokenpkg.Load(ctx, f.s.db.Settings())
	require.NoError(t, err)
	require.Equal(t, gptFamilyID, st.DefaultFamilyID, "the family move ran")
	bals, err := f.s.db.TokenFamilyBalances().ListByKey(ctx, keyID)
	require.NoError(t, err)
	require.Len(t, bals, 1, "the healed key got its family balance")
}
