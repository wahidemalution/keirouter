package budget

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/store"
)

func familyBudget(id string, limit int64) store.Budget {
	return store.Budget{ID: id, ScopeKind: store.ScopeTokenFamily, ScopeID: id, LimitTokens: limit, HardCutoff: true}
}

func TestFamilyBudgetBlocksOnlyItsScope(t *testing.T) {
	ctx := context.Background()
	eng, db := newTestEngine(t)
	createBudget(t, db, familyBudget("bA", 100))
	createBudget(t, db, familyBudget("bB", 100))
	require.NoError(t, db.Usage().Record(ctx, store.UsageRecord{
		ID: "u1", TenantID: store.DefaultTenantID, APIKeyID: "k", TokenBalanceID: "bA",
		PromptTokens: 60, CompletionTokens: 40, Status: "success",
	}))

	dec, err := eng.Check(ctx, Scope{APIKeyID: "k", TokenBalanceID: "bA"})
	require.NoError(t, err)
	require.False(t, dec.Allowed)

	dec, err = eng.Check(ctx, Scope{APIKeyID: "k", TokenBalanceID: "bB"})
	require.NoError(t, err)
	require.True(t, dec.Allowed)

	err = eng.CheckOrError(ctx, Scope{APIKeyID: "k", TokenBalanceID: "bA"})
	require.Equal(t, "token balance for this model family is used up", core.AsProviderError(err).Message)
}

func TestFamilyReservationHoldsTokens(t *testing.T) {
	ctx := context.Background()
	eng, db := newTestEngine(t)
	createBudget(t, db, familyBudget("bA", 100))
	createBudget(t, db, familyBudget("bB", 100))

	_, err := eng.Reserve(ctx, Scope{APIKeyID: "k", TokenBalanceID: "bA"}, tokenEstimate(60, 10))
	require.NoError(t, err)
	_, err = eng.Reserve(ctx, Scope{APIKeyID: "k", TokenBalanceID: "bA"}, tokenEstimate(60, 10))
	require.Error(t, err)
	require.Equal(t, "token balance for this model family is used up", core.AsProviderError(err).Message)
	_, err = eng.Reserve(ctx, Scope{APIKeyID: "k", TokenBalanceID: "bB"}, tokenEstimate(60, 10))
	require.NoError(t, err)
}

func TestPendingUsageCountsAgainstFamily(t *testing.T) {
	ctx := context.Background()
	eng, db := newTestEngine(t)
	createBudget(t, db, familyBudget("bA", 100))

	eng.UsagePending(store.UsageRecord{TenantID: store.DefaultTenantID, TokenBalanceID: "bA", PromptTokens: 50, CompletionTokens: 40})
	_, err := eng.Reserve(ctx, Scope{TokenBalanceID: "bA"}, tokenEstimate(20, 5))
	require.Error(t, err)
	pe := core.AsProviderError(err)
	require.NotNil(t, pe)
	require.Equal(t, CodeInsufficientTokens, pe.Code)
	require.Equal(t, "token balance for this model family is used up", pe.Message)
}

func TestFamilyReleaseFreesHeldTokens(t *testing.T) {
	ctx := context.Background()
	eng, db := newTestEngine(t)
	createBudget(t, db, familyBudget("bA", 100))
	scope := Scope{APIKeyID: "k", TokenBalanceID: "bA"}

	res, err := eng.Reserve(ctx, scope, tokenEstimate(60, 10))
	require.NoError(t, err)
	_, err = eng.Reserve(ctx, scope, tokenEstimate(60, 10))
	require.Error(t, err, "the first hold leaves too little")

	scope.Reservation = res.ID
	eng.Release(scope)
	scope.Reservation = 0
	_, err = eng.Reserve(ctx, scope, tokenEstimate(60, 10))
	require.NoError(t, err, "a released hold no longer counts against the family")
}
