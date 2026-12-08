package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// requireAuditPG skips unless KEIROUTER_AUDIT_PG_DSN is set, so newTestDB
// gives each test its own Postgres schema.
func requireAuditPG(t *testing.T) {
	t.Helper()
	if os.Getenv("KEIROUTER_AUDIT_PG_DSN") == "" {
		t.Skip("KEIROUTER_AUDIT_PG_DSN is not set")
	}
}

// Keyset paging walks every key exactly once, newest first, across keys
// that share a created_at, and the search filter pages the same way.
func TestPostgresTokenKeysPageBySub(t *testing.T) {
	requireAuditPG(t)
	db := newTestDB(t)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second)
	ids := []string{"pk-0", "pk-1", "pk-2", "pk-3", "pk-4", "pk-5", "pk-6"}
	seedKeyAndUser(t, db, "sub-p", "payg-p", ids...)
	seedKeyAndUser(t, db, "sub-q", "payg-q", "pk-other")
	for i, id := range ids {
		// pk-2, pk-3 and pk-4 share a timestamp: the id breaks the tie.
		at := base.Add(time.Duration(i) * time.Minute)
		if i >= 2 && i <= 4 {
			at = base.Add(2 * time.Minute)
		}
		name := "plain"
		if i%2 == 0 {
			name = "Prod-" + id
		}
		createTokenKey(t, db, TokenKey{KeyID: id, GoogleSub: "sub-p", Name: name, ExpiresAt: at, CreatedAt: at, UpdatedAt: at})
	}
	createTokenKey(t, db, TokenKey{KeyID: "pk-other", GoogleSub: "sub-q", Name: "Prod", ExpiresAt: base, CreatedAt: base, UpdatedAt: base})

	walk := func(q string) []string {
		var got []string
		var after PageCursor
		for pages := 0; pages < 10; pages++ {
			keys, next, err := db.TokenKeys().PageBySub(ctx, "sub-p", q, after, 2)
			require.NoError(t, err)
			require.LessOrEqual(t, len(keys), 2)
			for _, k := range keys {
				got = append(got, k.KeyID)
			}
			if next == nil {
				return got
			}
			after = *next
		}
		t.Fatal("paging did not end")
		return nil
	}
	require.Equal(t, []string{"pk-6", "pk-5", "pk-4", "pk-3", "pk-2", "pk-1", "pk-0"}, walk(""))
	require.Equal(t, []string{"pk-6", "pk-4", "pk-2", "pk-0"}, walk("prod"))
	require.Equal(t, []string{"pk-3"}, walk("pk-3"))
	require.Empty(t, walk("100%_"))
}

// Token orders page newest first with ties broken by id, and only the
// user's token orders are listed.
func TestPostgresPageTokenOrdersBySub(t *testing.T) {
	requireAuditPG(t)
	db := newTestDB(t)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second)
	var want []string
	for i := 0; i < 5; i++ {
		o := sampleOrder(fmt.Sprintf("to-%d", i))
		o.Product = ProductToken
		o.TokenPackageID = "tp-20m"
		o.CreatedAt = base.Add(time.Duration(i/2) * time.Minute) // pairs share a timestamp
		o.UpdatedAt = o.CreatedAt
		require.NoError(t, db.PaymentOrders().Create(ctx, o))
		want = append([]string{o.ID}, want...)
	}
	credit := sampleOrder("credit-0")
	credit.CreatedAt = base.Add(time.Hour)
	require.NoError(t, db.PaymentOrders().Create(ctx, credit))
	other := sampleOrder("to-other")
	other.Product, other.GoogleSub, other.TokenPackageID = ProductToken, "sub-other", "tp-20m"
	require.NoError(t, db.PaymentOrders().Create(ctx, other))

	var got []string
	var after PageCursor
	for pages := 0; ; pages++ {
		require.Less(t, pages, 10)
		orders, next, err := db.PaymentOrders().PageTokenOrdersBySub(ctx, "sub1", after, 2)
		require.NoError(t, err)
		for _, o := range orders {
			got = append(got, o.ID)
		}
		if next == nil {
			break
		}
		after = *next
	}
	require.Equal(t, want, got)
}

// CountsBySub counts every key and, as active, the enabled ones with an
// unexpired balance.
func TestPostgresTokenKeysCountsBySub(t *testing.T) {
	requireAuditPG(t)
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	seedKeyAndUser(t, db, "sub-c", "payg-c", "ck-live", "ck-expired", "ck-none", "ck-disabled")
	for _, id := range []string{"ck-live", "ck-expired", "ck-none", "ck-disabled"} {
		createTokenKey(t, db, TokenKey{KeyID: id, GoogleSub: "sub-c", ExpiresAt: now, CreatedAt: now, UpdatedAt: now})
	}
	for id, exp := range map[string]time.Time{
		"ck-live": now.Add(time.Hour), "ck-expired": now.Add(-time.Hour), "ck-disabled": now.Add(time.Hour),
	} {
		require.NoError(t, createBalance(t, db, TokenFamilyBalance{ID: "bal-" + id, GoogleSub: "sub-c", KeyID: id,
			FamilyID: "fam", BudgetID: "bud-" + id, ExpiresAt: exp, CreatedAt: now, UpdatedAt: now}))
	}
	require.NoError(t, db.TokenKeys().SetOwnerDisabled(ctx, "ck-disabled", true))

	total, active, err := db.TokenKeys().CountsBySub(ctx, "sub-c", now)
	require.NoError(t, err)
	require.Equal(t, 4, total)
	require.Equal(t, 1, active)
	total, active, err = db.TokenKeys().CountsBySub(ctx, "sub-none", now)
	require.NoError(t, err)
	require.Zero(t, total)
	require.Zero(t, active)
}

func keyFlags(t *testing.T, db *DB, keyID string) (adminDisabled, disabled bool) {
	t.Helper()
	var a, d int
	require.NoError(t, db.sql.QueryRowContext(context.Background(), db.rebind(
		`SELECT t.admin_disabled, k.disabled FROM token_keys t JOIN api_keys k ON k.id = t.key_id WHERE t.key_id = ?`), keyID).Scan(&a, &d))
	return a != 0, d != 0
}

// An owner enable cannot lift an admin disable, sequentially or when the two
// race: whenever admin_disabled ends set, the api key ends disabled.
func TestPostgresSetOwnerDisabledVsAdmin(t *testing.T) {
	requireAuditPG(t)
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	seedKeyAndUser(t, db, "sub-d", "payg-d", "dk-1")
	createTokenKey(t, db, TokenKey{KeyID: "dk-1", GoogleSub: "sub-d", ExpiresAt: now, CreatedAt: now, UpdatedAt: now})
	keys := db.TokenKeys()

	require.NoError(t, keys.SetOwnerDisabled(ctx, "dk-1", true))
	require.NoError(t, keys.SetOwnerDisabled(ctx, "dk-1", false))
	require.NoError(t, keys.SetAdminDisabled(ctx, "dk-1", true))
	require.ErrorIs(t, keys.SetOwnerDisabled(ctx, "dk-1", false), ErrAdminDisabled)
	require.NoError(t, keys.SetOwnerDisabled(ctx, "dk-1", true))
	a, d := keyFlags(t, db, "dk-1")
	require.True(t, a)
	require.True(t, d)
	require.NoError(t, keys.SetAdminDisabled(ctx, "dk-1", false))
	require.NoError(t, keys.SetOwnerDisabled(ctx, "dk-1", false))
	a, d = keyFlags(t, db, "dk-1")
	require.False(t, a)
	require.False(t, d)
	require.ErrorIs(t, keys.SetOwnerDisabled(ctx, "nope", false), ErrNotFound)
	require.ErrorIs(t, keys.SetAdminDisabled(ctx, "nope", true), ErrNotFound)

	for i := 0; i < 40; i++ {
		require.NoError(t, keys.SetAdminDisabled(ctx, "dk-1", false))
		require.NoError(t, keys.SetOwnerDisabled(ctx, "dk-1", true))
		var wg sync.WaitGroup
		var ownerErr, adminErr error
		start := make(chan struct{})
		wg.Add(2)
		go func() { defer wg.Done(); <-start; ownerErr = keys.SetOwnerDisabled(ctx, "dk-1", false) }()
		go func() { defer wg.Done(); <-start; adminErr = keys.SetAdminDisabled(ctx, "dk-1", true) }()
		close(start)
		wg.Wait()
		require.NoError(t, adminErr)
		if ownerErr != nil && !errors.Is(ownerErr, ErrAdminDisabled) {
			t.Fatalf("owner enable: %v", ownerErr)
		}
		a, d := keyFlags(t, db, "dk-1")
		require.True(t, a, "iteration %d", i)
		require.True(t, d, "iteration %d: admin-disabled key left enabled", i)
	}
}
