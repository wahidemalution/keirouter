package gateway

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/config"
	"github.com/mydisha/keirouter/backend/internal/crypto"
	"github.com/mydisha/keirouter/backend/internal/currency"
	"github.com/mydisha/keirouter/backend/internal/identity"
	"github.com/mydisha/keirouter/backend/internal/payment"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
	"github.com/mydisha/keirouter/backend/internal/vault"
)

// tokenPostgresInstances returns two Servers on one fresh Postgres schema,
// each with its own pool, budget engine and in-process locks, as two
// replicas would have. Token sales are open at 16000 IDR per USD with the
// seeded packages enabled.
func tokenPostgresInstances(t *testing.T) (*Server, *Server) {
	t.Helper()
	dsn := os.Getenv("KEIROUTER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("KEIROUTER_TEST_POSTGRES_DSN not set; skipping multi-instance test")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("tok_%d", time.Now().UnixNano())
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	schemaDSN := dsn + sep + "search_path=" + schema

	mk, err := crypto.GenerateMasterKey()
	require.NoError(t, err)
	sealer, err := crypto.NewSealer(mk)
	require.NoError(t, err)
	open := func() *Server {
		db, err := store.Open(ctx, config.DatabaseConfig{Driver: "postgres", DSN: schemaDSN, MaxOpenConns: 8, MaxIdleConns: 4}, t.TempDir())
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		require.NoError(t, db.Migrate(ctx))
		require.NoError(t, db.Tenants().EnsureDefault(ctx))
		s := &Server{
			db: db, identity: identity.New(db.APIKeys()), budgets: db.Budgets(),
			usage: db.Usage(), log: slog.Default(),
		}
		s.vault = vault.New(sealer)
		s.budgetEngine = budget.New(db.Budgets(), db.Usage())
		s.cfg.Payment.Enabled = true
		s.cfg.Payment.MinTopupIDR = 10000
		s.paymentClient = payment.NewClient("http://gw.invalid", "k")
		s.currencySvc = currency.New(db.Settings())
		return s
	}
	a := open()
	seedTokenFamily(t, a, tokenTestFamily)
	_, err = a.currencySvc.Update(ctx, func(c *currency.Settings) { c.OverrideEnabled, c.OverrideRate = true, 16000 })
	require.NoError(t, err)
	for _, id := range []string{"tp-20m", "tp-100m", "tp-days-15"} {
		p, err := a.db.TokenPackages().Get(ctx, id)
		require.NoError(t, err)
		p.Enabled = true
		p.FamilyID = tokenTestFamily
		require.NoError(t, a.db.TokenPackages().Update(ctx, p))
	}
	require.NoError(t, tokenpkg.Save(ctx, a.db.Settings(), tokenpkg.Settings{
		Enabled: true, PlanID: tokenpkg.DefaultPlanID, DefaultFamilyID: tokenTestFamily,
	}))
	return a, open()
}

// Two replicas buying for one user whose PAYG balance is exactly one
// package's price: one purchase lands, the other is refused, and the
// balance never goes below zero.
func TestPostgresBalanceOrderPairAtExactBalance(t *testing.T) {
	a, b := tokenPostgresInstances(t)
	ctx := context.Background()
	for round := 0; round < 5; round++ {
		sub := fmt.Sprintf("pg-buy-%d", round)
		payg := addBalanceUser(t, a, sub, tp20mMicros)
		user := portalUser(t, a, sub)

		var wg sync.WaitGroup
		var mu sync.Mutex
		ok := 0
		start := make(chan struct{})
		for _, s := range []*Server{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, aerr := s.buyTokenPackageFromBalance(ctx, user, newBalanceInput("tp-20m"))
				mu.Lock()
				defer mu.Unlock()
				switch {
				case aerr == nil:
					ok++
				case aerr.Code == "insufficient_balance" || aerr.Code == "balance_changed":
				default:
					t.Errorf("round %d: unexpected error: %+v", round, aerr)
				}
			}()
		}
		close(start)
		wg.Wait()

		require.Equal(t, 1, ok, "round %d", round)
		require.Equal(t, int64(0), paygLimit(t, a, payg), "round %d", round)
		for _, s := range []*Server{a, b} {
			bal, err := s.budgetEngine.BalanceMicros(ctx, store.ScopeAPIKey, payg)
			require.NoError(t, err)
			require.GreaterOrEqual(t, bal, int64(0), "round %d", round)
		}
		require.Len(t, tokenOrdersOf(t, a, sub), 1, "round %d", round)
		require.Len(t, tokenKeysOf(t, a, sub), 1, "round %d", round)
		require.Len(t, limitAdjustmentsOf(t, a, payg), 1, "round %d", round)
		buyErr(t, b, sub, newBalanceInput("tp-20m"), http.StatusPaymentRequired, "insufficient_balance")
	}
}

// Management key creates on two replicas take the "mgmt:<sub>" advisory
// lock, so a user never ends with more than maxManagementKeys.
func TestPostgresManagementKeyCreateLimitAcrossInstances(t *testing.T) {
	a, b := tokenPostgresInstances(t)
	ctx := context.Background()
	race := func(t *testing.T, sub string, servers []*Server) (ok, refused int) {
		t.Helper()
		user := portalUser(t, a, sub)
		var wg sync.WaitGroup
		var mu sync.Mutex
		start := make(chan struct{})
		for _, s := range servers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, aerr := s.createManagementKey(ctx, user, "replica")
				mu.Lock()
				defer mu.Unlock()
				switch {
				case aerr == nil:
					ok++
				case aerr.Code == "management_key_limit":
					refused++
				default:
					t.Errorf("unexpected error: %+v", aerr)
				}
			}()
		}
		close(start)
		wg.Wait()
		return ok, refused
	}
	count := func(sub string) int {
		keys, err := a.db.ManagementKeys().ListBySub(ctx, sub)
		require.NoError(t, err)
		return len(keys)
	}

	for round := 0; round < 4; round++ {
		// One key already: of two racing creates, one fits.
		sub := fmt.Sprintf("pg-mgmt-one-%d", round)
		addBalanceUser(t, a, sub, 0)
		createManagementKey(t, a, sub)
		ok, refused := race(t, sub, []*Server{a, b})
		require.Equal(t, 1, ok, "round %d", round)
		require.Equal(t, 1, refused, "round %d", round)
		require.Equal(t, maxManagementKeys, count(sub), "round %d", round)

		// No key yet: of three racing creates on two replicas, two fit.
		sub = fmt.Sprintf("pg-mgmt-none-%d", round)
		addBalanceUser(t, a, sub, 0)
		ok, refused = race(t, sub, []*Server{a, b, b})
		require.Equal(t, 2, ok, "round %d", round)
		require.Equal(t, 1, refused, "round %d", round)
		require.Equal(t, maxManagementKeys, count(sub), "round %d", round)
	}
}
