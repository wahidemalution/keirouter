package gateway

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// seedLegacyTokenUser creates a token key as it was before families: an
// api_key budget of limit tokens and used tokens of usage without a balance.
func seedLegacyTokenUser(t *testing.T, s *Server, sub string, limit, used int64, expires time.Time) (string, string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	seedPortalUser(t, s, sub)
	plain, keyID := createTokenKey(t, s, sub, expires)
	require.NoError(t, s.budgets.Create(ctx, store.Budget{
		ID: "legacy-" + keyID, TenantID: store.DefaultTenantID, ScopeKind: store.ScopeAPIKey, ScopeID: keyID,
		LimitTokens: limit, Period: "total", AlertPct: 80, HardCutoff: true, CreatedAt: now, UpdatedAt: now,
	}))
	if used > 0 {
		require.NoError(t, s.usage.Record(ctx, store.UsageRecord{
			ID: uuid.NewString(), TenantID: store.DefaultTenantID, APIKeyID: keyID, Provider: "openai", Model: "gpt-6-sol",
			Status: "success", PromptTokens: int(used), CreatedAt: now.UTC(),
		}))
	}
	return plain, keyID
}

func seedPortalUser(t *testing.T, s *Server, sub string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	payg, err := s.identity.Create(ctx, store.DefaultTenantID, "", "portal:"+sub)
	require.NoError(t, err)
	require.NoError(t, s.db.PortalUsers().Upsert(ctx, store.PortalUser{
		GoogleSub: sub, Email: sub + "@example.com", KeyID: payg.Record.ID, CreatedAt: now, UpdatedAt: now,
	}))
}

func seedGPTChains(t *testing.T, s *Server) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	for _, c := range []store.Chain{
		{ID: "chain-sol", Name: "gpt-6-sol", Steps: []store.ChainStep{{ID: "sol-1", Provider: "openai", Model: "gpt-6-sol", AccountID: "acc1"}}},
		{ID: "chain-terra", Name: "gpt-6-terra", Steps: []store.ChainStep{{ID: "terra-1", Provider: "openai", Model: "gpt-6-terra", AccountID: "acc1"}}},
		{ID: "chain-other", Name: "unrelated", Steps: []store.ChainStep{{ID: "oth-1", Provider: "openai", Model: "x", AccountID: "acc1"}}},
	} {
		c.TenantID, c.Strategy, c.CreatedAt, c.UpdatedAt = store.DefaultTenantID, "fallback", now, now
		require.NoError(t, s.chains.Create(ctx, c))
	}
	// Case, padding and an unknown model are all part of the plan's list.
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE plans SET allowed_models = ' Gpt-6-SOL ,gpt-6-terra,gpt-6-ghost' WHERE id = 'plan-token-packages'`)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenPackages().Create(ctx, store.TokenPackage{
		ID: "pkg-legacy", TenantID: store.DefaultTenantID, Name: "legacy", Kind: store.TokenPackageTokens,
		Tokens: 1000, Days: 15, PriceIDR: 1000, Enabled: true, CreatedAt: now, UpdatedAt: now,
	}))
}

type migFix struct {
	s                            *Server
	h                            *e2eHarness
	up                           *famUpstream
	active, expired, unused      string
	activeKey, activeKeyID       string
	expiresA, expiresE, expiresU time.Time
}

func newMigFix(t *testing.T) *migFix {
	t.Helper()
	up := newFamUpstream()
	h := newE2E(t, up.handler())
	addFamAccount(t, h, "acc1", "openai")
	// The harness leaves out the repos production wires from Deps.
	h.gateway.budgets, h.gateway.usage = h.db.Budgets(), h.db.Usage()
	f := &migFix{s: h.gateway, h: h, up: up, active: "sub-active", expired: "sub-expired", unused: "sub-unused"}
	seedGPTChains(t, f.s)
	now := time.Now().Truncate(time.Second)
	f.expiresA, f.expiresE, f.expiresU = now.Add(48*time.Hour), now.Add(-24*time.Hour), now.Add(72*time.Hour)
	f.activeKey, f.activeKeyID = seedLegacyTokenUser(t, f.s, f.active, 100_000, 30_000, f.expiresA)
	seedLegacyTokenUser(t, f.s, f.expired, 100_000, 100_000, f.expiresE)
	seedLegacyTokenUser(t, f.s, f.unused, 50_000, 0, f.expiresU)
	return f
}

// remaining is the tokens a user can still spend in family GPT.
func (f *migFix) remaining(t *testing.T, sub string) (int64, store.TokenFamilyBalance) {
	t.Helper()
	bal, bud := familyBalanceOf(t, f.s, sub, gptFamilyID)
	_, used, err := f.s.db.Usage().SpendAndTokens(context.Background(), store.ScopeTokenFamily, bal.ID, budget.PeriodStart("total", time.Now()))
	require.NoError(t, err)
	return bud.LimitTokens - used, bal
}

func TestMigratePreservesRemainingAndExpiry(t *testing.T) {
	f := newMigFix(t)
	ctx := context.Background()
	require.NoError(t, f.s.migrateTokenFamilies(ctx))

	rem, bal := f.remaining(t, f.active)
	require.EqualValues(t, 70_000, rem)
	require.True(t, f.expiresA.Equal(bal.ExpiresAt), "active expiry kept")
	rem, bal = f.remaining(t, f.unused)
	require.EqualValues(t, 50_000, rem)
	require.True(t, f.expiresU.Equal(bal.ExpiresAt))
	// An empty balance keeps the smallest limit, since 0 would be unlimited.
	rem, bal = f.remaining(t, f.expired)
	require.EqualValues(t, 1, rem)
	require.True(t, f.expiresE.Equal(bal.ExpiresAt))

	subs, err := f.s.db.TokenSubscriptions().List(ctx)
	require.NoError(t, err)
	require.Len(t, subs, 3)
	for _, sub := range subs {
		own, err := f.s.budgets.ListByScope(ctx, store.ScopeAPIKey, sub.KeyID)
		require.NoError(t, err)
		require.Empty(t, own, "no api_key budget left on %s", sub.GoogleSub)
	}

	fam, err := f.s.db.TokenFamilies().Get(ctx, gptFamilyID)
	require.NoError(t, err)
	require.Equal(t, "GPT", fam.Name)
	var ids []string
	for _, c := range fam.Chains {
		require.Empty(t, c.AllowedSteps, "all steps allowed")
		ids = append(ids, c.ChainID)
	}
	require.ElementsMatch(t, []string{"chain-sol", "chain-terra"}, ids)
	pkg, err := f.s.db.TokenPackages().Get(ctx, "pkg-legacy")
	require.NoError(t, err)
	require.Equal(t, gptFamilyID, pkg.FamilyID)
	settings, err := tokenpkg.Load(ctx, f.s.db.Settings())
	require.NoError(t, err)
	require.Equal(t, gptFamilyID, settings.DefaultFamilyID)
}

func TestMigrateThenRequestStillWorks(t *testing.T) {
	f := newMigFix(t)
	require.NoError(t, f.s.migrateTokenFamilies(context.Background()))
	bal, _ := familyBalanceOf(t, f.s, f.active, gptFamilyID)

	resp := f.h.post(t, "/v1/chat/completions", famChatBody("gpt-6-sol", false), f.activeKey)
	body := readAllString(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	require.Eventually(t, func() bool {
		return len(usageRowsFor(t, f.h.db, f.activeKeyID)) >= 2
	}, 5*time.Second, 20*time.Millisecond)
	var charged string
	for _, r := range usageRowsFor(t, f.h.db, f.activeKeyID) {
		if r.BalanceID != "" {
			charged = r.BalanceID
		}
	}
	require.Equal(t, bal.ID, charged, "the request charges the GPT balance")
	rem, _ := f.remaining(t, f.active)
	require.Less(t, rem, int64(70_000))
}

func TestMigrateExhaustedActiveUserGainsNothing(t *testing.T) {
	f := newMigFix(t)
	plain, _ := seedLegacyTokenUser(t, f.s, "sub-spent", 100_000, 100_000, time.Now().Add(48*time.Hour))
	require.NoError(t, f.s.migrateTokenFamilies(context.Background()))

	resp := f.h.post(t, "/v1/chat/completions", famChatBody("gpt-6-sol", false), plain)
	body := readAllString(t, resp)
	require.NotEqual(t, http.StatusOK, resp.StatusCode, body)
	require.Zero(t, f.up.total(), "a spent key never reaches a provider")
}

func TestMigrateKeyWithoutTokenLimitStartsEmpty(t *testing.T) {
	f := newMigFix(t)
	ctx := context.Background()
	seedPortalUser(t, f.s, "sub-nobudget")
	createTokenKey(t, f.s, "sub-nobudget", time.Now().Add(48*time.Hour))
	require.NoError(t, f.s.migrateTokenFamilies(ctx))
	_, bud := familyBalanceOf(t, f.s, "sub-nobudget", gptFamilyID)
	require.EqualValues(t, 1, bud.LimitTokens, "never unlimited")
}

func TestMigrateIdempotent(t *testing.T) {
	f := newMigFix(t)
	ctx := context.Background()
	require.NoError(t, f.s.migrateTokenFamilies(ctx))
	snap := func() (int, int64, int) {
		var n, limit int64
		require.NoError(t, f.s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(limit_tokens), 0) FROM budgets`).Scan(&n, &limit))
		var fams int
		require.NoError(t, f.s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM token_family_balances`).Scan(&fams))
		return int(n), limit, fams
	}
	n1, l1, b1 := snap()
	require.NoError(t, f.s.migrateTokenFamilies(ctx))
	n2, l2, b2 := snap()
	require.Equal(t, n1, n2)
	require.Equal(t, l1, l2)
	require.Equal(t, b1, b2)
	fams, err := f.s.db.TokenFamilies().List(ctx)
	require.NoError(t, err)
	require.Len(t, fams, 1)
}

func TestMigrateFailsWithoutPlan(t *testing.T) {
	f := newMigFix(t)
	ctx := context.Background()
	require.NoError(t, tokenpkg.Save(ctx, f.s.db.Settings(), tokenpkg.Settings{Enabled: true, PlanID: "plan-gone"}))

	err := f.s.migrateTokenFamilies(ctx)
	require.ErrorContains(t, err, "plan-gone")
	fams, err := f.s.db.TokenFamilies().List(ctx)
	require.NoError(t, err)
	require.Empty(t, fams)
	var balances int
	require.NoError(t, f.s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM token_family_balances`).Scan(&balances))
	require.Zero(t, balances)
}

func TestMigratePAYGBudgetsUntouched(t *testing.T) {
	f := newMigFix(t)
	ctx := context.Background()
	payg, err := f.s.identity.Authenticate(ctx, f.h.apiKey)
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, f.s.budgets.Create(ctx, store.Budget{
		ID: "b-payg-usd", TenantID: store.DefaultTenantID, ScopeKind: store.ScopeAPIKey, ScopeID: payg.ID,
		LimitMicros: 5_000_000, Period: "total", AlertPct: 80, HardCutoff: true, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, f.s.migrateTokenFamilies(ctx))
	got, err := f.s.budgets.Get(ctx, "b-payg-usd")
	require.NoError(t, err)
	require.EqualValues(t, 5_000_000, got.LimitMicros)
	require.Equal(t, store.ScopeAPIKey, got.ScopeKind)
}

// A failure after the balances are written must undo all of it, leave
// DefaultFamilyID unset and not stop the server; the next start retries.
func TestMigrateFailureRollsBackAndRetries(t *testing.T) {
	f := newMigFix(t)
	ctx := context.Background()
	_, err := f.s.db.SQL().ExecContext(ctx, `CREATE TRIGGER fail_settings BEFORE INSERT ON settings
		WHEN NEW.key = 'token_packages_settings' BEGIN SELECT RAISE(ABORT, 'forced'); END`)
	require.NoError(t, err)
	_, err = f.s.db.SQL().ExecContext(ctx, `CREATE TRIGGER fail_settings_upd BEFORE UPDATE ON settings
		WHEN NEW.key = 'token_packages_settings' BEGIN SELECT RAISE(ABORT, 'forced'); END`)
	require.NoError(t, err)

	f.s.MigrateTokenFamilies(ctx) // logs, does not panic or return

	fams, err := f.s.db.TokenFamilies().List(ctx)
	require.NoError(t, err)
	require.Empty(t, fams)
	var balances int
	require.NoError(t, f.s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM token_family_balances`).Scan(&balances))
	require.Zero(t, balances)
	subs, err := f.s.db.TokenSubscriptions().List(ctx)
	require.NoError(t, err)
	for _, sub := range subs {
		own, err := f.s.budgets.ListByScope(ctx, store.ScopeAPIKey, sub.KeyID)
		require.NoError(t, err)
		require.Len(t, own, 1, "old budget of %s survives", sub.GoogleSub)
	}
	pkg, err := f.s.db.TokenPackages().Get(ctx, "pkg-legacy")
	require.NoError(t, err)
	require.Empty(t, pkg.FamilyID)
	settings, err := tokenpkg.Load(ctx, f.s.db.Settings())
	require.NoError(t, err)
	require.Empty(t, settings.DefaultFamilyID)

	_, err = f.s.db.SQL().ExecContext(ctx, `DROP TRIGGER fail_settings`)
	require.NoError(t, err)
	_, err = f.s.db.SQL().ExecContext(ctx, `DROP TRIGGER fail_settings_upd`)
	require.NoError(t, err)
	require.NoError(t, f.s.migrateTokenFamilies(ctx))
	rem, _ := f.remaining(t, f.active)
	require.EqualValues(t, 70_000, rem)
}

// The same move on Postgres, with no HTTP.
func TestMigratePostgres(t *testing.T) {
	s := newPaymentPostgresServer(t)
	ctx := context.Background()
	for _, q := range []string{
		`DELETE FROM token_family_balances`, `DELETE FROM budgets WHERE scope_kind = 'token_family'`,
		`DELETE FROM token_family_chains`, `DELETE FROM token_families`,
		`DELETE FROM token_subscriptions`, `DELETE FROM settings WHERE key = 'token_packages_settings'`,
	} {
		_, err := s.db.SQL().ExecContext(ctx, q)
		require.NoError(t, err)
	}
	for _, q := range []string{
		`DELETE FROM token_packages WHERE id = 'pkg-legacy'`,
		`DELETE FROM chains WHERE id IN ('chain-sol', 'chain-terra', 'chain-other')`,
	} {
		_, err := s.db.SQL().ExecContext(ctx, q)
		require.NoError(t, err)
	}
	s.chains = s.db.Chains()
	seedGPTChains(t, s)
	exp := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	suffix := uuid.NewString()
	_, keyID := seedLegacyTokenUser(t, s, "pg-active-"+suffix, 100_000, 30_000, exp)

	require.NoError(t, s.migrateTokenFamilies(ctx))
	bal, bud := familyBalanceOf(t, s, "pg-active-"+suffix, gptFamilyID)
	require.EqualValues(t, 70_000, bud.LimitTokens)
	require.True(t, exp.Equal(bal.ExpiresAt))
	own, err := s.budgets.ListByScope(ctx, store.ScopeAPIKey, keyID)
	require.NoError(t, err)
	require.Empty(t, own)
	require.NoError(t, s.migrateTokenFamilies(ctx))
}

// balanceSnapshot maps every balance id to its budget limit and expiry.
func balanceSnapshot(t *testing.T, s *Server) map[string]string {
	t.Helper()
	rows, err := s.db.SQL().QueryContext(context.Background(),
		`SELECT b.id, bu.limit_tokens, b.expires_at FROM token_family_balances b JOIN budgets bu ON bu.id = b.budget_id`)
	require.NoError(t, err)
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, exp string
		var limit int64
		require.NoError(t, rows.Scan(&id, &limit, &exp))
		out[id] = exp + "|" + strconv.FormatInt(limit, 10)
	}
	require.NoError(t, rows.Err())
	return out
}

func TestMigrateRerunAfterFamilyDeletedKeepsBalances(t *testing.T) {
	f := newMigFix(t)
	ctx := context.Background()
	require.NoError(t, f.s.migrateTokenFamilies(ctx))
	before := balanceSnapshot(t, f.s)
	require.Len(t, before, 3)

	// The family is deleted (allowed with no active balances or packages).
	_, err := f.s.db.SQL().ExecContext(ctx, `DELETE FROM token_family_chains WHERE family_id = 'token-family-gpt'`)
	require.NoError(t, err)
	_, err = f.s.db.SQL().ExecContext(ctx, `DELETE FROM token_families WHERE id = 'token-family-gpt'`)
	require.NoError(t, err)
	require.NoError(t, f.s.migrateTokenFamilies(ctx))
	require.Equal(t, before, balanceSnapshot(t, f.s), "a done migration never re-runs")

	// Even with the done marker lost, an existing balance is never rewritten.
	require.NoError(t, tokenpkg.Save(ctx, f.s.db.Settings(), tokenpkg.Settings{Enabled: true, PlanID: tokenpkg.DefaultPlanID}))
	require.NoError(t, f.s.migrateTokenFamilies(ctx))
	require.Equal(t, before, balanceSnapshot(t, f.s), "existing balances keep limit and expiry")
}

func TestMigrateUsesTightestTokenBudget(t *testing.T) {
	f := newMigFix(t)
	ctx := context.Background()
	_, keyID := seedLegacyTokenUser(t, f.s, "sub-two", 100_000, 10_000, time.Now().Add(48*time.Hour))
	now := time.Now()
	require.NoError(t, f.s.budgets.Create(ctx, store.Budget{
		ID: "legacy-tight-" + keyID, TenantID: store.DefaultTenantID, ScopeKind: store.ScopeAPIKey, ScopeID: keyID,
		LimitTokens: 40_000, Period: "total", AlertPct: 80, HardCutoff: true, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, f.s.migrateTokenFamilies(ctx))
	rem, _ := f.remaining(t, "sub-two")
	require.EqualValues(t, 30_000, rem, "min(100000, 40000) - 10000")
	own, err := f.s.budgets.ListByScope(ctx, store.ScopeAPIKey, keyID)
	require.NoError(t, err)
	require.Empty(t, own)
}

func TestMigrateLosingTheCreateRaceIsNotAnError(t *testing.T) {
	f := newMigFix(t)
	ctx := context.Background()
	now := time.Now()
	require.NoError(t, f.s.db.TokenFamilies().Create(ctx, store.TokenFamily{
		ID: gptFamilyID, TenantID: store.DefaultTenantID, Name: "GPT", Enabled: true, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, f.s.migrateTokenFamilies(ctx))
}
