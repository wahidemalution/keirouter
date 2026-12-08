package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTokenFamilyChainUniqueAcrossFamilies(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now()
	a := TokenFamily{ID: "fam-a", Name: "A", Enabled: true, CreatedAt: now, UpdatedAt: now,
		Chains: []TokenFamilyChain{{ChainID: "c1"}}}
	require.NoError(t, db.TokenFamilies().Create(ctx, a))
	b := TokenFamily{ID: "fam-b", Name: "B", Enabled: true, CreatedAt: now, UpdatedAt: now,
		Chains: []TokenFamilyChain{{ChainID: "c1"}}}
	err := db.TokenFamilies().Create(ctx, b)
	require.True(t, errors.Is(err, ErrChainInOtherFamily), "got %v", err)
	_, err = db.TokenFamilies().Get(ctx, "fam-b")
	require.ErrorIs(t, err, ErrNotFound)

	b.Chains = []TokenFamilyChain{{ChainID: "c2"}}
	require.NoError(t, db.TokenFamilies().Create(ctx, b))
	b.Chains = []TokenFamilyChain{{ChainID: "c1"}}
	require.True(t, errors.Is(db.TokenFamilies().Update(ctx, b), ErrChainInOtherFamily))
	got, err := db.TokenFamilies().Get(ctx, "fam-b")
	require.NoError(t, err)
	require.Equal(t, "c2", got.Chains[0].ChainID, "a failed update keeps the old chains")
}

func TestTokenFamilyStepLockRoundTrip(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now()
	steps := []StepRef{
		{Provider: "wegoo", Model: "opus-5.5", AccountID: "acc1"},
		{Provider: "wegoo", Model: "glm", AccountID: "acc1", MarketSlug: "surplus-trusted@zai:glm"},
		{Provider: "groq", Model: "fb-1", Fallback: true},
	}
	require.NoError(t, db.TokenFamilies().Create(ctx, TokenFamily{ID: "f", Name: "F", Enabled: true, Sort: 3,
		CreatedAt: now, UpdatedAt: now,
		Chains: []TokenFamilyChain{{ChainID: "c1", AllowedSteps: steps, AllowFallback: true}, {ChainID: "c2"}}}))
	got, err := db.TokenFamilies().Get(ctx, "f")
	require.NoError(t, err)
	require.Equal(t, DefaultTenantID, got.TenantID)
	require.Equal(t, 3, got.Sort)
	require.Len(t, got.Chains, 2)
	require.Equal(t, steps, got.Chains[0].AllowedSteps)
	require.True(t, got.Chains[0].AllowFallback)
	require.Empty(t, got.Chains[1].AllowedSteps)
	require.False(t, got.Chains[1].AllowFallback)

	list, err := db.TokenFamilies().List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, steps, list[0].Chains[0].AllowedSteps)

	var raw string
	require.NoError(t, db.SQL().QueryRowContext(ctx,
		`SELECT allowed_steps FROM token_family_chains WHERE chain_id = 'c1'`).Scan(&raw))
	require.JSONEq(t, `[{"provider":"wegoo","model":"opus-5.5","account_id":"acc1"},
		{"provider":"wegoo","model":"glm","account_id":"acc1","market_slug":"surplus-trusted@zai:glm"},
		{"provider":"groq","model":"fb-1","account_id":"","fallback":true}]`, raw)

	require.NoError(t, db.TokenFamilies().Delete(ctx, "f"))
	_, err = db.TokenFamilies().Get(ctx, "f")
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorIs(t, db.TokenFamilies().Delete(ctx, "f"), ErrNotFound)
}

func TestTokenFamilyBalances(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	bal := TokenFamilyBalance{ID: "b1", GoogleSub: "sub1", KeyID: "k1", FamilyID: "f", BudgetID: "bud1",
		ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}
	tx := mustTx(t, db)
	require.NoError(t, db.TokenFamilyBalances().CreateOnTx(ctx, tx, bal))
	dup := bal
	dup.ID = "b2"
	require.ErrorIs(t, db.TokenFamilyBalances().CreateOnTx(ctx, tx, dup), ErrAlreadyExists)
	require.NoError(t, tx.Rollback())

	tx = mustTx(t, db)
	require.NoError(t, db.TokenFamilyBalances().CreateOnTx(ctx, tx, bal))
	got, err := db.TokenFamilyBalances().GetOnTx(ctx, tx, "sub1", "f")
	require.NoError(t, err)
	require.Equal(t, "bud1", got.BudgetID)
	_, err = db.TokenFamilyBalances().GetOnTx(ctx, tx, "sub1", "other")
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, db.TokenFamilyBalances().SetExpiresOnTx(ctx, tx, "b1", now.Add(2*time.Hour)))
	require.ErrorIs(t, db.TokenFamilyBalances().SetExpiresOnTx(ctx, tx, "nope", now), ErrNotFound)
	list, err := db.TokenFamilyBalances().ListBySubOnTx(ctx, tx, "sub1")
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.True(t, list[0].ExpiresAt.Equal(now.Add(2*time.Hour)))
	require.NoError(t, tx.Commit())

	list, err = db.TokenFamilyBalances().ListBySub(ctx, "sub1")
	require.NoError(t, err)
	require.Len(t, list, 1)
	n, err := db.TokenFamilyBalances().CountActiveByFamily(ctx, "f", now)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	n, err = db.TokenFamilyBalances().CountActiveByFamily(ctx, "f", now.Add(3*time.Hour))
	require.NoError(t, err)
	require.Zero(t, n)
}

func insertFamilyUsage(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	recs := []UsageRecord{
		{ID: "u1", TenantID: DefaultTenantID, APIKeyID: "k1", Provider: "p", Model: "m", Status: "success", PromptTokens: 100, CompletionTokens: 50, TokenBalanceID: "bA", CreatedAt: at},
		{ID: "u2", TenantID: DefaultTenantID, APIKeyID: "k1", Provider: "p", Model: "m", Status: "success", PromptTokens: 20, CompletionTokens: 10, TokenBalanceID: "bB", CreatedAt: at},
		{ID: "u3", TenantID: DefaultTenantID, APIKeyID: "k1", Provider: "p", Model: "m", Status: "success", PromptTokens: 5, CompletionTokens: 2, CreatedAt: at},
	}
	require.NoError(t, db.Usage().RecordBatch(ctx, recs))
}

func TestSpendByTokenFamilyScope(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	require.Equal(t, "token_balance_id", scopeColumn(ScopeTokenFamily))
	db.spendRollup.Store(false)
	insertFamilyUsage(t, db)

	check := func() {
		_, tokens, err := db.Usage().SpendAndTokens(ctx, ScopeTokenFamily, "bA", time.Time{})
		require.NoError(t, err)
		require.EqualValues(t, 150, tokens)
		_, tokens, err = db.Usage().SpendAndTokens(ctx, ScopeTokenFamily, "bB", time.Time{})
		require.NoError(t, err)
		require.EqualValues(t, 30, tokens)
		res, err := db.Usage().SpendAndTokensBatch(ctx, []SpendScope{
			{Kind: ScopeTokenFamily, ScopeID: "bA"}, {Kind: ScopeAPIKey, ScopeID: "k1"}})
		require.NoError(t, err)
		require.EqualValues(t, 150, res[0].Tokens)
		require.EqualValues(t, 187, res[1].Tokens)
	}
	check()
	_, err := db.EnsureSpendRollup(ctx, true)
	require.NoError(t, err)
	require.True(t, db.SpendRollupEnabled())
	check()
}

func TestSpendRollupVerifiesTokenFamilyScope(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	insertFamilyUsage(t, db)
	bad, err := db.CheckSpendRollup(ctx)
	require.NoError(t, err)
	require.Zero(t, bad)

	// Reassigning a row to another balance moves its tokens between groups.
	_, err = db.SQL().ExecContext(ctx, db.rebind(`UPDATE usage_records SET token_balance_id = ? WHERE id = ?`), "bB", "u1")
	require.NoError(t, err)
	bad, err = db.CheckSpendRollup(ctx)
	require.NoError(t, err)
	require.Zero(t, bad)
	_, tokens, err := db.Usage().SpendAndTokens(ctx, ScopeTokenFamily, "bB", time.Time{})
	require.NoError(t, err)
	require.EqualValues(t, 180, tokens)
}

// The delete re-checks active balances inside its own transaction, after the
// family row lock, so a balance granted by a fulfilment that settled first is
// never orphaned.
func TestTokenFamilyDeleteRefusesActiveBalance(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	require.NoError(t, db.TokenFamilies().Create(ctx, TokenFamily{ID: "f", Name: "F", Enabled: true, CreatedAt: now, UpdatedAt: now}))

	tx := mustTx(t, db)
	ok, err := db.TokenFamilies().ExistsOnTx(ctx, tx, "f")
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = db.TokenFamilies().ExistsOnTx(ctx, tx, "missing")
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, db.TokenFamilyBalances().CreateOnTx(ctx, tx, TokenFamilyBalance{
		ID: "b1", GoogleSub: "s", FamilyID: "f", BudgetID: "bud", ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, tx.Commit())

	require.ErrorIs(t, db.TokenFamilies().Delete(ctx, "f"), ErrTokenFamilyInUse)
	_, err = db.TokenFamilies().Get(ctx, "f")
	require.NoError(t, err, "the family survives")

	tx = mustTx(t, db)
	require.NoError(t, db.TokenFamilyBalances().SetExpiresOnTx(ctx, tx, "b1", now.Add(-time.Minute)))
	require.NoError(t, tx.Commit())
	require.NoError(t, db.TokenFamilies().Delete(ctx, "f"), "an expired balance does not hold the family")
}
