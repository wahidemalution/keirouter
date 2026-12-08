package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// payKeyOrder pays an order that names its target: keyID tops up that key,
// an empty keyID with a name makes a new key (an API order).
func payKeyOrder(t *testing.T, s *Server, paygKeyID, id, pkgID, keyID, name string) bool {
	t.Helper()
	o := store.PaymentOrder{
		ID: id, TenantID: store.DefaultTenantID, KeyID: paygKeyID, GoogleSub: tokenTestSub,
		AmountIDR: 259000, Status: store.PaymentPending, Provider: "sumopod", ProviderPaymentID: "pay-" + id,
		PaymentLinkURL: "https://pay/" + id, CreatedAt: time.Now(), UpdatedAt: time.Now(),
		Product: store.ProductToken, TokenPackageID: pkgID,
		Source: store.OrderSourceAPI, TokenKeyID: keyID, TokenKeyName: name,
	}
	require.NoError(t, s.db.PaymentOrders().Create(t.Context(), o))
	applied, err := s.markTokenOrderPaid(t.Context(), o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	return applied
}

// twoTokenKeys gives the test user key A (a portal purchase) and key B (an
// API purchase naming a new key), both holding tp-100m in the default family.
func twoTokenKeys(t *testing.T, s *Server, paygKey string) (a, b store.TokenKey) {
	t.Helper()
	require.True(t, payTokenOrder(t, s, paygKey, "buy-a", "tp-100m"))
	require.True(t, payKeyOrder(t, s, paygKey, "buy-b", "tp-100m", "", "second"))
	keys, err := s.db.TokenKeys().ListBySub(t.Context(), tokenTestSub)
	require.NoError(t, err)
	require.Len(t, keys, 2, "an order without a key makes a second key")
	// Both are created within the same second, so pick them by name.
	if keys[0].Name == "second" {
		keys[0], keys[1] = keys[1], keys[0]
	}
	return keys[0], keys[1]
}

// expireTokenKey moves a token key's expiry and its balances' to at, the way
// an elapsed period would.
func expireTokenKey(t *testing.T, s *Server, keyID string, at time.Time) {
	t.Helper()
	tx, err := s.db.SQL().BeginTx(t.Context(), nil)
	require.NoError(t, err)
	bals, err := s.db.TokenFamilyBalances().ListByKeyOnTx(t.Context(), tx, keyID)
	require.NoError(t, err)
	for _, b := range bals {
		require.NoError(t, s.db.TokenFamilyBalances().SetExpiresOnTx(t.Context(), tx, b.ID, at))
	}
	require.NoError(t, s.db.TokenKeys().SetExpiresOnTx(t.Context(), tx, keyID, at))
	require.NoError(t, tx.Commit())
	s.invalidateTokenSub(keyID)
}

func TestTwoTokenKeysSameFamilyAreIndependent(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	s.chains = s.db.Chains()
	ctx := t.Context()
	a, b := twoTokenKeys(t, s, paygKey)
	require.NotEqual(t, a.KeyID, b.KeyID)
	require.Equal(t, "", a.Name)
	require.Equal(t, "second", b.Name)

	balA, budA := familyBalanceOfKey(t, s, a.KeyID, tokenTestFamily)
	balB, budB := familyBalanceOfKey(t, s, b.KeyID, tokenTestFamily)
	require.NotEqual(t, balA.ID, balB.ID)
	require.NotEqual(t, budA.ID, budB.ID)
	require.EqualValues(t, 100_000_000, budA.LimitTokens)
	require.EqualValues(t, 100_000_000, budB.LimitTokens, "key B's purchase does not stack on key A")

	for id, key := range map[string]string{"buy-a": a.KeyID, "buy-b": b.KeyID} {
		o, err := s.db.PaymentOrders().Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, key, o.TokenKeyID, "order %s records its key", id)
	}

	// Key A spends its whole balance.
	recordFamilyTokens(t, s, "spend-a", a.KeyID, tokenTestFamily, 0, int(budA.LimitTokens))
	dec, err := s.budgetEngine.Check(ctx, budget.Scope{APIKeyID: a.KeyID, TokenBalanceID: balA.ID})
	require.NoError(t, err)
	require.False(t, dec.Allowed, "key A is spent")

	dec, err = s.budgetEngine.Check(ctx, budget.Scope{APIKeyID: b.KeyID, TokenBalanceID: balB.ID})
	require.NoError(t, err)
	require.True(t, dec.Allowed, "key B still serves")
	require.Len(t, dec.BudgetUsage, 1)
	require.Zero(t, dec.BudgetUsage[0].TokenCount)

	// Each key routes to its own balance and shows its own figures.
	for _, c := range []struct {
		key       store.TokenKey
		balanceID string
		remaining int64
	}{{a, balA.ID, 0}, {b, balB.ID, 100_000_000}} {
		apiKey, err := s.identity.Get(ctx, c.key.KeyID)
		require.NoError(t, err)
		views, isToken, err := s.keyUsageTokenState(ctx, apiKey, time.Now())
		require.NoError(t, err)
		require.True(t, isToken)
		require.Len(t, views, 1)
		require.Equal(t, c.balanceID, views[0].balanceID)
		require.Equal(t, c.remaining, views[0].TokensRemaining)
	}
}

func TestTokenKeyExpiryIsPerKey(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	ctx := t.Context()
	a, b := twoTokenKeys(t, s, paygKey)
	plainA, err := s.vault.Sealer().OpenString(a.SealedKey)
	require.NoError(t, err)
	plainB, err := s.vault.Sealer().OpenString(b.SealedKey)
	require.NoError(t, err)

	// Key A's period runs out.
	expireTokenKey(t, s, a.KeyID, time.Now().Add(-time.Minute))

	rec, called := callAuth(s, plainA)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "token_package_expired")
	require.False(t, called)
	rec, called = callAuth(s, plainB)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.True(t, called, "key B keeps its own expiry")

	gotB, err := s.db.TokenKeys().Get(ctx, b.KeyID)
	require.NoError(t, err)
	require.True(t, gotB.ExpiresAt.Equal(b.ExpiresAt))

	// Renewing key A by id restarts only key A.
	require.True(t, payKeyOrder(t, s, paygKey, "renew-a", "tp-100m", a.KeyID, ""))
	gotA, err := s.db.TokenKeys().Get(ctx, a.KeyID)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(15*24*time.Hour), gotA.ExpiresAt, time.Minute)
	gotB, err = s.db.TokenKeys().Get(ctx, b.KeyID)
	require.NoError(t, err)
	require.True(t, gotB.ExpiresAt.Equal(b.ExpiresAt), "key B is untouched by key A's renewal")
	rec, _ = callAuth(s, plainA)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestDeleteTokenKeyDeletesBalancesAndBudgets(t *testing.T) {
	t.Run("admin key delete", func(t *testing.T) {
		s, paygKey := newTokenTestServer(t)
		ctx := t.Context()
		a, b := twoTokenKeys(t, s, paygKey)
		balA, budA := familyBalanceOfKey(t, s, a.KeyID, tokenTestFamily)
		balB, budB := familyBalanceOfKey(t, s, b.KeyID, tokenTestFamily)

		rec := adminTokenCall(s, http.MethodDelete, "/keys/"+a.KeyID, "", map[string]string{"id": a.KeyID}, s.adminDeleteKey)
		require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

		_, err := s.identity.Get(ctx, a.KeyID)
		require.ErrorIs(t, err, store.ErrNotFound)
		_, err = s.db.TokenKeys().Get(ctx, a.KeyID)
		require.ErrorIs(t, err, store.ErrNotFound)
		_, err = s.budgets.Get(ctx, budA.ID)
		require.ErrorIs(t, err, store.ErrNotFound)
		all, err := s.db.TokenFamilyBalances().ListBySub(ctx, tokenTestSub)
		require.NoError(t, err)
		require.Len(t, all, 1, "only key A's balance is gone")
		require.Equal(t, balB.ID, all[0].ID)
		require.NotEqual(t, balA.ID, all[0].ID)
		_, err = s.budgets.Get(ctx, budB.ID)
		require.NoError(t, err, "key B keeps its budget")
		_, err = s.db.TokenKeys().Get(ctx, b.KeyID)
		require.NoError(t, err)
	})
	t.Run("portal user delete", func(t *testing.T) {
		s, paygKey := newTokenTestServer(t)
		ctx := t.Context()
		a, b := twoTokenKeys(t, s, paygKey)
		_, budA := familyBalanceOfKey(t, s, a.KeyID, tokenTestFamily)
		_, budB := familyBalanceOfKey(t, s, b.KeyID, tokenTestFamily)
		// An owner-less balance of the user goes too; another user's stays.
		seedTokenFamily(t, s, "fam-x")
		orphan := ownerlessBalance(t, s, "old-use", "fam-x", 1_000, 0, time.Now().Add(time.Hour))
		other, err := s.identity.Create(ctx, store.DefaultTenantID, "", "other")
		require.NoError(t, err)
		require.NoError(t, s.db.PortalUsers().Upsert(ctx, store.PortalUser{
			GoogleSub: "sub-other", Email: "o@example.com", KeyID: other.Record.ID, CreatedAt: time.Now(), UpdatedAt: time.Now(),
		}))
		kept := grantFamilyBalance(t, s.db, "sub-other", "", "fam-x", 1_000, time.Now().Add(time.Hour))

		del := httptest.NewRecorder()
		s.adminDeletePortalUser(del, withChiParam(httptest.NewRequest(http.MethodDelete, "/api/portal-users/"+tokenTestSub, nil), tokenTestSub))
		require.Equal(t, http.StatusNoContent, del.Code, del.Body.String())

		for _, k := range []string{a.KeyID, b.KeyID} {
			_, err := s.identity.Get(ctx, k)
			require.ErrorIs(t, err, store.ErrNotFound)
		}
		for _, id := range []string{budA.ID, budB.ID, orphan.BudgetID} {
			_, err := s.budgets.Get(ctx, id)
			require.ErrorIs(t, err, store.ErrNotFound)
		}
		_, err = s.budgets.Get(ctx, kept.BudgetID)
		require.NoError(t, err, "another user's owner-less budget stays")
		otherBals, err := s.db.TokenFamilyBalances().ListBySub(ctx, "sub-other")
		require.NoError(t, err)
		require.Len(t, otherBals, 1)
		require.Equal(t, kept.ID, otherBals[0].ID)
		all, err := s.db.TokenFamilyBalances().ListBySub(ctx, tokenTestSub)
		require.NoError(t, err)
		require.Empty(t, all)
	})
}

// ownerlessBalance stores a balance of the test user with no owner key, as
// migration 0076 left one for a user without a token key, with limit tokens
// of which used are spent.
func ownerlessBalance(t *testing.T, s *Server, id, familyID string, limit int64, used int, expires time.Time) store.TokenFamilyBalance {
	t.Helper()
	bal := grantFamilyBalance(t, s.db, tokenTestSub, "", familyID, limit, expires)
	require.Equal(t, "", bal.KeyID)
	if used > 0 {
		require.NoError(t, s.usage.Record(t.Context(), store.UsageRecord{
			ID: id, TenantID: store.DefaultTenantID, APIKeyID: "gone", Provider: "p", Model: "m",
			Status: "success", PromptTokens: used, CreatedAt: time.Now().UTC(), TokenBalanceID: bal.ID,
		}))
	}
	return bal
}

// A purchase adopts the user's owner-less balance in its family instead of
// opening a second one, so tokens paid before are never stranded: on a key
// it creates, and on a key that has no balance in that family.
func TestTokenOrderAdoptsOwnerlessBalance(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	ctx := t.Context()
	expires := time.Now().Add(5 * 24 * time.Hour).UTC().Truncate(time.Second)
	orphan := ownerlessBalance(t, s, "old-use", tokenTestFamily, 1_000, 400, expires)

	require.True(t, payTokenOrder(t, s, paygKey, "o1", "tp-100m"))
	key, err := tokenKeyBySub(ctx, s.db, tokenTestSub)
	require.NoError(t, err)
	all, err := s.db.TokenFamilyBalances().ListBySub(ctx, tokenTestSub)
	require.NoError(t, err)
	require.Len(t, all, 1, "no second balance in the family")
	bal, bud := familyBalanceOfKey(t, s, key.KeyID, tokenTestFamily)
	require.Equal(t, orphan.ID, bal.ID)
	require.Equal(t, orphan.BudgetID, bud.ID)
	require.EqualValues(t, 1_000+100_000_000, bud.LimitTokens, "an active balance stacks")
	require.True(t, expires.Equal(bal.ExpiresAt), "an active balance keeps its expiry")
	require.True(t, expires.Equal(key.ExpiresAt), "the key lives as long as its balance")

	// The key now holds a balance; a second family's owner-less balance is
	// adopted by a purchase in that family.
	seedTokenFamily(t, s, "fam-x")
	orphanX := ownerlessBalance(t, s, "old-use-x", "fam-x", 500, 0, expires)
	o := store.PaymentOrder{
		ID: "o2", TenantID: store.DefaultTenantID, KeyID: paygKey, GoogleSub: tokenTestSub,
		AmountIDR: 1000, Status: store.PaymentPending, Provider: "sumopod", ProviderPaymentID: "pay-o2",
		CreatedAt: time.Now(), UpdatedAt: time.Now(), Product: store.ProductToken, TokenPackageID: "tp-x",
		TokenKind: string(store.TokenPackageTokens), TokenAmount: 2_000, TokenDays: 15, TokenFamilyID: "fam-x",
	}
	require.NoError(t, s.db.PaymentOrders().Create(ctx, o))
	applied, err := s.markTokenOrderPaid(ctx, o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	require.True(t, applied)
	balX, budX := familyBalanceOfKey(t, s, key.KeyID, "fam-x")
	require.Equal(t, orphanX.ID, balX.ID)
	require.EqualValues(t, 2_500, budX.LimitTokens)
	keys, err := s.db.TokenKeys().ListBySub(ctx, tokenTestSub)
	require.NoError(t, err)
	require.Len(t, keys, 1)
}

// An order naming another user's key grants nothing and goes to refund.
func TestTokenOrderForeignKeyIsRefunded(t *testing.T) {
	s, paygKey := newTokenTestServer(t)
	ctx := t.Context()
	other, err := s.identity.Create(ctx, store.DefaultTenantID, "", "other")
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, s.db.PortalUsers().Upsert(ctx, store.PortalUser{
		GoogleSub: "sub-other", Email: "o@example.com", KeyID: other.Record.ID, CreatedAt: now, UpdatedAt: now,
	}))
	_, foreign := createTokenKey(t, s, "sub-other", now.Add(time.Hour))

	require.False(t, payKeyOrder(t, s, paygKey, "o1", "tp-100m", foreign, ""))
	o, err := s.db.PaymentOrders().Get(ctx, "o1")
	require.NoError(t, err)
	require.Equal(t, store.PaymentManual, o.Status)
	require.True(t, strings.HasPrefix(o.Reason, "refund_required: token key not found"), o.Reason)
	bals, err := s.db.TokenFamilyBalances().ListByKey(ctx, foreign)
	require.NoError(t, err)
	require.Empty(t, bals)
	keys, err := s.db.TokenKeys().ListBySub(ctx, tokenTestSub)
	require.NoError(t, err)
	require.Empty(t, keys)

	require.False(t, payKeyOrder(t, s, paygKey, "o2", "tp-100m", "no-such-key", ""))
	o, err = s.db.PaymentOrders().Get(ctx, "o2")
	require.NoError(t, err)
	require.Equal(t, store.PaymentManual, o.Status)
}
