package budget

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/store"
)

const usd1 = 1_000_000

// lowerLimit returns an apply func that lowers the budget limit by micros in
// one transaction, as a balance purchase does.
func lowerLimit(t *testing.T, db *store.DB, micros int64) func(context.Context, store.Budget) error {
	return func(ctx context.Context, b store.Budget) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, _, err := db.Budgets().IncrementLimitOnTx(ctx, tx, b.ID, -micros); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	}
}

func TestDebitLimitRefusesBeyondRemaining(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()
	keyBudget(t, db, "k-debit", 5*usd1)
	recordSpend(t, db, "k-debit", 2*usd1)

	bal, err := eng.BalanceMicros(ctx, store.ScopeAPIKey, "k-debit")
	require.NoError(t, err)
	require.Equal(t, int64(3*usd1), bal)

	called := false
	err = eng.DebitLimit(ctx, store.ScopeAPIKey, "k-debit", 3*usd1+1, func(context.Context, store.Budget) error {
		called = true
		return nil
	})
	require.ErrorIs(t, err, ErrInsufficientBalance)
	require.False(t, called)

	// Spending to exactly zero is allowed: no minimum-balance gate here.
	var got store.Budget
	err = eng.DebitLimit(ctx, store.ScopeAPIKey, "k-debit", 3*usd1, func(ctx context.Context, b store.Budget) error {
		got = b
		return lowerLimit(t, db, 3*usd1)(ctx, b)
	})
	require.NoError(t, err)
	require.Equal(t, "b-k-debit", got.ID)
	require.Equal(t, int64(5*usd1), got.LimitMicros)

	bal, err = eng.BalanceMicros(ctx, store.ScopeAPIKey, "k-debit")
	require.NoError(t, err)
	require.Zero(t, bal)
}

func TestDebitLimitNoBudget(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()
	_, err := eng.BalanceMicros(ctx, store.ScopeAPIKey, "k-none")
	require.ErrorIs(t, err, store.ErrNotFound)
	err = eng.DebitLimit(ctx, store.ScopeAPIKey, "k-none", 1, func(context.Context, store.Budget) error { return nil })
	require.ErrorIs(t, err, store.ErrNotFound)

	// A soft (non hard-cutoff) total budget is not a balance.
	createBudget(t, db, store.Budget{ID: "b-soft", ScopeKind: store.ScopeAPIKey, ScopeID: "k-soft", LimitMicros: usd1})
	_, err = eng.BalanceMicros(ctx, store.ScopeAPIKey, "k-soft")
	require.ErrorIs(t, err, store.ErrNotFound)
	// Neither is a monthly cap.
	createBudget(t, db, store.Budget{ID: "b-month", ScopeKind: store.ScopeAPIKey, ScopeID: "k-month",
		LimitMicros: usd1, Period: "monthly", HardCutoff: true})
	_, err = eng.BalanceMicros(ctx, store.ScopeAPIKey, "k-month")
	require.ErrorIs(t, err, store.ErrNotFound)
}

func TestDebitLimitCountsInFlightReservations(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()
	scope := keyBudget(t, db, "k-res", 5*usd1)

	_, err := reserveMicros(eng, ctx, scope, 3*usd1)
	require.NoError(t, err)

	bal, err := eng.BalanceMicros(ctx, store.ScopeAPIKey, "k-res")
	require.NoError(t, err)
	require.Equal(t, int64(2*usd1), bal)

	err = eng.DebitLimit(ctx, store.ScopeAPIKey, "k-res", 3*usd1, lowerLimit(t, db, 3*usd1))
	require.ErrorIs(t, err, ErrInsufficientBalance)
	require.NoError(t, eng.DebitLimit(ctx, store.ScopeAPIKey, "k-res", 2*usd1, lowerLimit(t, db, 2*usd1)))
}

func TestDebitLimitCountsPendingSpend(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()
	keyBudget(t, db, "k-pend", 5*usd1)
	recordSpend(t, db, "k-pend", 1*usd1)
	eng.UsagePending(pendingRow("k-pend", 2*usd1)) // metered, not yet written

	bal, err := eng.BalanceMicros(ctx, store.ScopeAPIKey, "k-pend")
	require.NoError(t, err)
	require.Equal(t, int64(2*usd1), bal)

	err = eng.DebitLimit(ctx, store.ScopeAPIKey, "k-pend", 2*usd1+1, lowerLimit(t, db, 2*usd1+1))
	require.ErrorIs(t, err, ErrInsufficientBalance)
	require.NoError(t, eng.DebitLimit(ctx, store.ScopeAPIKey, "k-pend", 2*usd1, lowerLimit(t, db, 2*usd1)))
}

func TestBalanceMicrosReadsFreshBudget(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()
	scope := keyBudget(t, db, "k-fresh", 5*usd1)
	// Warm the 10s budget cache with the 5 USD limit.
	_, err := eng.Check(ctx, scope)
	require.NoError(t, err)

	// Lower the limit behind the engine's back (another replica, say).
	require.NoError(t, lowerLimit(t, db, 4*usd1)(ctx, store.Budget{ID: "b-k-fresh"}))

	bal, err := eng.BalanceMicros(ctx, store.ScopeAPIKey, "k-fresh")
	require.NoError(t, err)
	require.Equal(t, int64(usd1), bal)
	err = eng.DebitLimit(ctx, store.ScopeAPIKey, "k-fresh", 2*usd1, lowerLimit(t, db, 2*usd1))
	require.ErrorIs(t, err, ErrInsufficientBalance)
}

func TestReserveAfterDebitSeesLowerLimit(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()
	scope := keyBudget(t, db, "k-after", 5*usd1)
	// Warm the cache so a missed invalidation would show.
	_, err := eng.Check(ctx, scope)
	require.NoError(t, err)

	require.NoError(t, eng.DebitLimit(ctx, store.ScopeAPIKey, "k-after", 4*usd1, lowerLimit(t, db, 4*usd1)))

	_, err = reserveMicros(eng, ctx, scope, 2*usd1)
	requireBudgetBlocked(t, err, "insufficient balance")
	_, err = reserveMicros(eng, ctx, scope, usd1/2)
	require.NoError(t, err)
}

func TestDebitLimitConcurrent(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()
	keyBudget(t, db, "k-conc", 5*usd1)

	var ok, refused atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := eng.DebitLimit(ctx, store.ScopeAPIKey, "k-conc", usd1, lowerLimit(t, db, usd1))
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrInsufficientBalance):
				refused.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 5, ok.Load())
	require.EqualValues(t, 15, refused.Load())

	b, err := db.Budgets().Get(ctx, "b-k-conc")
	require.NoError(t, err)
	require.Zero(t, b.LimitMicros)
}

func TestDebitLimitApplyErrorLeavesNothing(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()
	scope := keyBudget(t, db, "k-fail", 5*usd1)
	_, err := reserveMicros(eng, ctx, scope, usd1)
	require.NoError(t, err)

	boom := errors.New("boom")
	err = eng.DebitLimit(ctx, store.ScopeAPIKey, "k-fail", 2*usd1, func(context.Context, store.Budget) error { return boom })
	require.Same(t, boom, err)

	bal, err := eng.BalanceMicros(ctx, store.ScopeAPIKey, "k-fail")
	require.NoError(t, err)
	require.Equal(t, int64(4*usd1), bal)
	eng.mu.RLock()
	require.Equal(t, int64(usd1), eng.reserved[reservationKey(store.ScopeAPIKey, "k-fail")])
	require.Len(t, eng.entries, 1)
	eng.mu.RUnlock()
	b, err := db.Budgets().Get(ctx, "b-k-fail")
	require.NoError(t, err)
	require.Equal(t, int64(5*usd1), b.LimitMicros)
}

// gatedStores pauses the first ListByScope or spend read after it fetched,
// so a test can run a debit while a Reserve sits between its read and its lock.
type gatedStores struct {
	*fakeStores
	gateList, gateSpend bool
	fired               atomic.Bool
	paused, resume      chan struct{}
}

func (g *gatedStores) pause() {
	if g.fired.CompareAndSwap(false, true) {
		close(g.paused)
		<-g.resume
	}
}

func (g *gatedStores) ListByScope(ctx context.Context, kind store.BudgetScope, id string) ([]store.Budget, error) {
	out, err := g.fakeStores.ListByScope(ctx, kind, id)
	if g.gateList {
		g.pause()
	}
	return out, err
}

func (g *gatedStores) SpendAndTokensBatch(ctx context.Context, scopes []store.SpendScope) ([]store.SpendResult, error) {
	out, err := g.fakeStores.SpendAndTokensBatch(ctx, scopes)
	if g.gateSpend {
		g.pause()
	}
	return out, err
}

func totalBudget(limit int64) store.Budget {
	return store.Budget{ID: "b1", TenantID: "t1", ScopeKind: store.ScopeAPIKey, ScopeID: "k1",
		LimitMicros: limit, Period: "total", HardCutoff: true}
}

// A Reserve whose Check read the limit before a debit landed must not hold
// against that old limit once it gets the lock.
func TestReserveRacingDebitUsesNewLimit(t *testing.T) {
	for _, tc := range []struct {
		name                string
		gateList, gateSpend bool
	}{
		{"stale spend read", false, true},
		{"stale budget read cached", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := &fakeStores{budgets: []store.Budget{totalBudget(5 * usd1)}}
			g := &gatedStores{fakeStores: fs, gateList: tc.gateList, gateSpend: tc.gateSpend,
				paused: make(chan struct{}), resume: make(chan struct{})}
			eng := &Engine{budgets: g, usage: g, budgetCache: map[string]*budgetCacheEntry{}}
			ctx := context.Background()

			done := make(chan error, 1)
			go func() {
				_, err := eng.Reserve(ctx, keyScope, Estimate{Micros: 3 * usd1})
				done <- err
			}()
			<-g.paused

			err := eng.DebitLimit(ctx, store.ScopeAPIKey, "k1", 4*usd1, func(context.Context, store.Budget) error {
				fs.mu.Lock()
				fs.budgets[0].LimitMicros -= 4 * usd1
				fs.mu.Unlock()
				return nil
			})
			require.NoError(t, err)
			close(g.resume)

			requireBudgetBlocked(t, <-done, "insufficient balance")
			eng.mu.RLock()
			require.Empty(t, eng.entries)
			eng.mu.RUnlock()
		})
	}
}

// With shared counters the balance reads the same spend source as Check.
func TestBalanceMicrosUsesSharedCounter(t *testing.T) {
	mr := miniredis.RunT(t)
	fs := &fakeStores{budgets: []store.Budget{totalBudget(5 * usd1)}, spent: usd1}
	eng := sharedEngine(t, mr, fs)
	ctx := context.Background()

	dec, err := eng.Check(ctx, keyScope)
	require.NoError(t, err)
	require.Equal(t, int64(usd1), dec.BudgetUsage[0].CostMicros)
	calls := fs.spendCalls.Load()

	bal, err := eng.BalanceMicros(ctx, store.ScopeAPIKey, "k1")
	require.NoError(t, err)
	require.Equal(t, int64(4*usd1), bal)
	require.Equal(t, calls, fs.spendCalls.Load(), "seeded counter answers, not the usage table")
}

// A debit whose apply hangs past the deadline gives the lock back, takes
// nothing, and leaves no cached budget behind.
func TestDebitLimitSlowApplyTimesOut(t *testing.T) {
	old := debitTimeout
	debitTimeout = 200 * time.Millisecond
	t.Cleanup(func() { debitTimeout = old })

	eng, db := newTestEngine(t)
	ctx := context.Background()
	scope := keyBudget(t, db, "k-slow", 5*usd1)

	start := time.Now()
	err := eng.DebitLimit(ctx, store.ScopeAPIKey, "k-slow", usd1, func(ctx context.Context, b store.Budget) error {
		<-ctx.Done() // a row-lock wait that never ends
		return ctx.Err()
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(start), 2*time.Second)

	eng.budgetMu.RLock()
	_, cached := eng.budgetCache[reservationKey(store.ScopeAPIKey, "k-slow")]
	eng.budgetMu.RUnlock()
	require.False(t, cached)

	// The lock is free: a request reserves against the untouched limit.
	_, err = reserveMicros(eng, ctx, scope, 4*usd1)
	require.NoError(t, err)
	b, err := db.Budgets().Get(ctx, "b-k-slow")
	require.NoError(t, err)
	require.Equal(t, int64(5*usd1), b.LimitMicros)
}

// A caller deadline shorter than debitTimeout still applies.
func TestDebitLimitHonoursCallerDeadline(t *testing.T) {
	eng, db := newTestEngine(t)
	keyBudget(t, db, "k-ctx", 5*usd1)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := eng.DebitLimit(ctx, store.ScopeAPIKey, "k-ctx", usd1, func(ctx context.Context, b store.Budget) error {
		<-ctx.Done()
		return ctx.Err()
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// genBumpStores simulates a debit landing during every spend read.
type genBumpStores struct {
	*fakeStores
	eng *Engine
}

func (g *genBumpStores) SpendAndTokensBatch(ctx context.Context, scopes []store.SpendScope) ([]store.SpendResult, error) {
	g.eng.limitGen.Add(1)
	return g.fakeStores.SpendAndTokensBatch(ctx, scopes)
}

func TestReserveGivesUpAfterRetryCap(t *testing.T) {
	fs := &fakeStores{budgets: []store.Budget{totalBudget(5 * usd1)}}
	g := &genBumpStores{fakeStores: fs}
	eng := &Engine{budgets: g, usage: g, budgetCache: map[string]*budgetCacheEntry{}}
	g.eng = eng

	_, err := eng.Reserve(context.Background(), keyScope, Estimate{Micros: usd1})
	requireBudgetBlocked(t, err, "balance is changing")
	require.EqualValues(t, 1+maxReserveRetries, fs.spendCalls.Load())
	eng.mu.RLock()
	require.Empty(t, eng.entries)
	require.Empty(t, eng.reserved)
	eng.mu.RUnlock()
}

// BalanceMicros does its repo reads without the reservation lock: a Reserve
// completes while a balance read is stuck in I/O.
func TestBalanceMicrosDoesNotBlockReserve(t *testing.T) {
	fs := &fakeStores{budgets: []store.Budget{totalBudget(5 * usd1)}}
	g := &gatedStores{fakeStores: fs, gateSpend: true, paused: make(chan struct{}), resume: make(chan struct{})}
	eng := &Engine{budgets: g, usage: g, budgetCache: map[string]*budgetCacheEntry{}}
	ctx := context.Background()

	done := make(chan int64, 1)
	go func() {
		bal, _ := eng.BalanceMicros(ctx, store.ScopeAPIKey, "k1")
		done <- bal
	}()
	<-g.paused

	reserved := make(chan error, 1)
	go func() {
		_, err := eng.Reserve(ctx, keyScope, Estimate{Micros: usd1})
		reserved <- err
	}()
	select {
	case err := <-reserved:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Reserve blocked behind BalanceMicros")
	}
	close(g.resume)
	require.Equal(t, int64(4*usd1), <-done)
}
