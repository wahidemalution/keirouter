package store

import (
	"context"
	"testing"
	"time"

	"github.com/mydisha/keirouter/backend/internal/crypto"
	"github.com/stretchr/testify/require"
)

// migrateThrough applies the embedded migrations up to and including the one
// whose version starts with last (e.g. "0075"), leaving the later ones for a
// following db.Migrate.
func migrateThrough(t *testing.T, db *DB, last string) {
	t.Helper()
	ctx := context.Background()
	_, err := db.sql.ExecContext(ctx, migrationsTable)
	require.NoError(t, err)
	files, err := migrationFiles()
	require.NoError(t, err)
	for _, f := range files {
		if !db.migrationApplies(f) {
			continue
		}
		version := migrationVersion(f)
		if version[:len(last)] > last {
			break
		}
		body, err := migrationsFS.ReadFile("migrations/" + f)
		require.NoError(t, err)
		require.NoError(t, db.runMigration(ctx, version, string(body)), f)
	}
}

func seedKeyAndUser(t *testing.T, db *DB, sub, paygKey string, tokenKeys ...string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	for _, id := range append([]string{paygKey}, tokenKeys...) {
		require.NoError(t, db.APIKeys().Create(ctx, APIKey{
			ID: id, TenantID: DefaultTenantID, Name: id, KeyHash: "h" + id, LookupHash: "l" + id, Display: "d", CreatedAt: now,
		}))
	}
	require.NoError(t, db.PortalUsers().Upsert(ctx, PortalUser{
		GoogleSub: sub, Email: sub + "@example.com", KeyID: paygKey, CreatedAt: now, UpdatedAt: now,
	}))
}

// A database at schema 0075 (one token key per user in token_subscriptions,
// balances owned by google_sub) keeps every row through 0076: each
// subscription becomes a token key with the same key, sealed plaintext,
// expiry and limits, and each balance keeps its id, budget and expiry and is
// owned by its user's token key.
func TestTokenKeysMigrationCopiesSubscriptions(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	migrateThrough(t, db, "0075")
	require.NoError(t, db.Tenants().EnsureDefault(ctx))

	exec := func(q string, args ...any) {
		t.Helper()
		_, err := db.sql.ExecContext(ctx, db.rebind(q), args...)
		require.NoError(t, err)
	}
	// Raw inserts: the repos read columns 0076 adds.
	for _, id := range []string{"payg-a", "tok-a", "payg-b", "tok-b", "payg-c", "payg-d"} {
		exec(`INSERT INTO api_keys (id, tenant_id, name, key_hash, lookup_hash, display, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, DefaultTenantID, id, "h"+id, "l"+id, "d", "2026-11-01T00:00:00Z")
	}
	for _, u := range []string{"a", "b", "c", "d"} {
		exec(`INSERT INTO portal_users (google_sub, email, key_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			"sub-"+u, u+"@example.com", "payg-"+u, "2026-11-01T00:00:00Z", "2026-11-01T00:00:00Z")
	}
	exec(`INSERT INTO payment_orders (id, tenant_id, key_id, google_sub, amount_idr, credit_micros, fx_rate_micros, status, created_at, updated_at, product, token_package_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"old-order", DefaultTenantID, "payg-a", "sub-a", 259000, 0, 0, "completed", "2026-11-01T00:00:00Z", "2026-11-01T00:00:00Z", ProductToken, "tp-100m")
	subCols := `INSERT INTO token_subscriptions (google_sub, key_id, sealed_dek, sealed_ct, expires_at, created_at, updated_at, rpm_limit, concurrency_limit) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	exec(subCols, "sub-a", "tok-a", "dek-a", "ct-a", "2027-01-10T00:00:00Z", "2026-11-01T00:00:00Z", "2026-11-02T00:00:00Z", 30, nil)
	exec(subCols, "sub-b", "tok-b", "", "", "2026-12-20T00:00:00Z", "2026-11-03T00:00:00Z", "2026-11-04T00:00:00Z", nil, 4)

	balCols := `INSERT INTO token_family_balances (id, google_sub, family_id, budget_id, expires_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`
	exec(balCols, "bal-a-x", "sub-a", "fam-x", "bud-a-x", "2027-01-10T00:00:00Z", "2026-11-01T00:00:00Z", "2026-11-05T00:00:00Z")
	exec(balCols, "bal-a-y", "sub-a", "fam-y", "bud-a-y", "2026-12-25T00:00:00Z", "2026-11-01T00:00:00Z", "2026-11-06T00:00:00Z")
	exec(balCols, "bal-b-x", "sub-b", "fam-x", "bud-b-x", "2026-12-20T00:00:00Z", "2026-11-03T00:00:00Z", "2026-11-07T00:00:00Z")
	// Two balances without a subscription in the same family: they keep an
	// empty owner and must not collide on the per-key unique index.
	exec(balCols, "bal-c-x", "sub-c", "fam-x", "bud-c-x", "2026-12-21T00:00:00Z", "2026-11-03T00:00:00Z", "2026-11-07T00:00:00Z")
	exec(balCols, "bal-d-x", "sub-d", "fam-x", "bud-d-x", "2026-12-22T00:00:00Z", "2026-11-03T00:00:00Z", "2026-11-07T00:00:00Z")

	require.NoError(t, db.Migrate(ctx))

	order, err := db.PaymentOrders().Get(ctx, "old-order")
	require.NoError(t, err)
	require.Equal(t, int64(259000), order.AmountIDR)
	require.Equal(t, PaymentCompleted, order.Status)
	require.Equal(t, OrderSourcePortal, order.Source)
	require.Equal(t, PayMethodGateway, order.PayMethod)
	require.Zero(t, order.DiscountPct)
	require.Zero(t, order.BalanceMicros)
	require.Empty(t, order.TokenKeyID)
	user, err := db.PortalUsers().GetBySub(ctx, "sub-a")
	require.NoError(t, err)
	require.Equal(t, "payg-a", user.KeyID)
	require.Zero(t, user.TokenDiscountPct)
	require.Equal(t, DefaultTokenKeyLimit, user.EffectiveTokenKeyLimit())

	a, err := db.TokenKeys().Get(ctx, "tok-a")
	require.NoError(t, err)
	require.Equal(t, "sub-a", a.GoogleSub)
	require.Equal(t, "", a.Name)
	require.Equal(t, crypto.Sealed{WrappedDEK: "dek-a", Ciphertext: "ct-a"}, a.SealedKey)
	require.Equal(t, "2027-01-10T00:00:00Z", a.ExpiresAt.UTC().Format(time.RFC3339))
	require.Equal(t, int64p(30), a.RPMLimit)
	require.Nil(t, a.ConcurrencyLimit)
	require.Equal(t, "2026-11-01T00:00:00Z", a.CreatedAt.UTC().Format(time.RFC3339))
	require.Equal(t, "2026-11-02T00:00:00Z", a.UpdatedAt.UTC().Format(time.RFC3339))

	b, err := db.TokenKeys().Get(ctx, "tok-b")
	require.NoError(t, err)
	require.Equal(t, "sub-b", b.GoogleSub)
	require.Nil(t, b.RPMLimit)
	require.Equal(t, int64p(4), b.ConcurrencyLimit)

	all, err := db.TokenKeys().List(ctx)
	require.NoError(t, err)
	require.Len(t, all, 2)

	rows, err := db.sql.QueryContext(ctx, `SELECT id, google_sub, key_id, family_id, budget_id, expires_at, created_at, updated_at FROM token_family_balances ORDER BY id`)
	require.NoError(t, err)
	defer rows.Close()
	var got [][8]string
	for rows.Next() {
		var r [8]string
		require.NoError(t, rows.Scan(&r[0], &r[1], &r[2], &r[3], &r[4], &r[5], &r[6], &r[7]))
		got = append(got, r)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, [][8]string{
		{"bal-a-x", "sub-a", "tok-a", "fam-x", "bud-a-x", "2027-01-10T00:00:00Z", "2026-11-01T00:00:00Z", "2026-11-05T00:00:00Z"},
		{"bal-a-y", "sub-a", "tok-a", "fam-y", "bud-a-y", "2026-12-25T00:00:00Z", "2026-11-01T00:00:00Z", "2026-11-06T00:00:00Z"},
		{"bal-b-x", "sub-b", "tok-b", "fam-x", "bud-b-x", "2026-12-20T00:00:00Z", "2026-11-03T00:00:00Z", "2026-11-07T00:00:00Z"},
		{"bal-c-x", "sub-c", "", "fam-x", "bud-c-x", "2026-12-21T00:00:00Z", "2026-11-03T00:00:00Z", "2026-11-07T00:00:00Z"},
		{"bal-d-x", "sub-d", "", "fam-x", "bud-d-x", "2026-12-22T00:00:00Z", "2026-11-03T00:00:00Z", "2026-11-07T00:00:00Z"},
	}, got)

	byKey, err := db.TokenFamilyBalances().ListByKey(ctx, "tok-a")
	require.NoError(t, err)
	require.Len(t, byKey, 2)
	require.Equal(t, "tok-a", byKey[0].KeyID)

	// The sub-keyed readers Task 2 has not moved yet still answer.
	bySub, err := db.TokenFamilyBalances().ListBySub(ctx, "sub-b")
	require.NoError(t, err)
	require.Len(t, bySub, 1)
	require.Equal(t, "tok-b", bySub[0].KeyID)
}

func createTokenKey(t *testing.T, db *DB, k TokenKey) {
	t.Helper()
	tx := mustTx(t, db)
	require.NoError(t, db.TokenKeys().CreateOnTx(context.Background(), tx, k))
	require.NoError(t, tx.Commit())
}

func createBalance(t *testing.T, db *DB, b TokenFamilyBalance) error {
	t.Helper()
	tx := mustTx(t, db)
	err := db.TokenFamilyBalances().CreateOnTx(context.Background(), tx, b)
	if err != nil {
		require.NoError(t, tx.Rollback())
		return err
	}
	require.NoError(t, tx.Commit())
	return nil
}

func TestTokenKeysManyPerUser(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	seedKeyAndUser(t, db, "sub-m", "payg-m", "tok-1", "tok-2")
	seedKeyAndUser(t, db, "sub-o", "payg-o", "tok-o")

	createTokenKey(t, db, TokenKey{KeyID: "tok-1", GoogleSub: "sub-m", Name: "first",
		SealedKey: crypto.Sealed{WrappedDEK: "d1", Ciphertext: "c1"},
		ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now})
	createTokenKey(t, db, TokenKey{KeyID: "tok-2", GoogleSub: "sub-m", Name: "second",
		ExpiresAt: now, CreatedAt: now.Add(time.Second), UpdatedAt: now})
	createTokenKey(t, db, TokenKey{KeyID: "tok-o", GoogleSub: "sub-o", ExpiresAt: now, CreatedAt: now, UpdatedAt: now})

	tx := mustTx(t, db)
	require.ErrorIs(t, db.TokenKeys().CreateOnTx(ctx, tx, TokenKey{KeyID: "tok-1", GoogleSub: "sub-m", ExpiresAt: now, CreatedAt: now, UpdatedAt: now}), ErrAlreadyExists)
	require.NoError(t, tx.Rollback())

	list, err := db.TokenKeys().ListBySub(ctx, "sub-m")
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, "tok-1", list[0].KeyID)
	require.Equal(t, "first", list[0].Name)
	require.Equal(t, crypto.Sealed{WrappedDEK: "d1", Ciphertext: "c1"}, list[0].SealedKey)
	require.Equal(t, "tok-2", list[1].KeyID)

	tx = mustTx(t, db)
	n, err := db.TokenKeys().CountBySubOnTx(ctx, tx, "sub-m")
	require.NoError(t, err)
	require.Equal(t, 2, n)
	exp := now.Add(48 * time.Hour)
	require.NoError(t, db.TokenKeys().SetExpiresOnTx(ctx, tx, "tok-2", exp))
	require.NoError(t, db.TokenKeys().SetLimitsOnTx(ctx, tx, "tok-2", int64p(60), int64p(3)))
	require.ErrorIs(t, db.TokenKeys().SetExpiresOnTx(ctx, tx, "nope", exp), ErrNotFound)
	require.ErrorIs(t, db.TokenKeys().SetLimitsOnTx(ctx, tx, "nope", nil, nil), ErrNotFound)
	got, err := db.TokenKeys().GetOnTx(ctx, tx, "tok-2")
	require.NoError(t, err)
	require.True(t, got.ExpiresAt.Equal(exp))
	require.Equal(t, int64p(60), got.RPMLimit)
	require.Equal(t, int64p(3), got.ConcurrencyLimit)
	require.NoError(t, tx.Commit())

	require.NoError(t, db.TokenKeys().SetName(ctx, "tok-2", "renamed"))
	require.NoError(t, db.TokenKeys().SetSealedKey(ctx, "tok-2", crypto.Sealed{WrappedDEK: "d2", Ciphertext: "c2"}))
	require.ErrorIs(t, db.TokenKeys().SetName(ctx, "nope", "x"), ErrNotFound)
	require.ErrorIs(t, db.TokenKeys().SetSealedKey(ctx, "nope", crypto.Sealed{}), ErrNotFound)
	got, err = db.TokenKeys().Get(ctx, "tok-2")
	require.NoError(t, err)
	require.Equal(t, "renamed", got.Name)
	require.Equal(t, crypto.Sealed{WrappedDEK: "d2", Ciphertext: "c2"}, got.SealedKey)
	_, err = db.TokenKeys().Get(ctx, "nope")
	require.ErrorIs(t, err, ErrNotFound)

	all, err := db.TokenKeys().List(ctx)
	require.NoError(t, err)
	require.Len(t, all, 3)

	// Both keys of one user hold their own balance in the same family.
	for _, k := range []string{"tok-1", "tok-2"} {
		require.NoError(t, createBalance(t, db, TokenFamilyBalance{ID: "bal-" + k, GoogleSub: "sub-m", KeyID: k,
			FamilyID: "fam", BudgetID: "bud-" + k, ExpiresAt: now, CreatedAt: now, UpdatedAt: now}))
	}
	for _, k := range []string{"tok-1", "tok-2"} {
		bals, err := db.TokenFamilyBalances().ListByKey(ctx, k)
		require.NoError(t, err)
		require.Len(t, bals, 1)
		require.Equal(t, "bal-"+k, bals[0].ID)
		require.Equal(t, k, bals[0].KeyID)
		tx := mustTx(t, db)
		one, err := db.TokenFamilyBalances().GetByKeyOnTx(ctx, tx, k, "fam")
		require.NoError(t, err)
		require.Equal(t, "bal-"+k, one.ID)
		_, err = db.TokenFamilyBalances().GetByKeyOnTx(ctx, tx, k, "other")
		require.ErrorIs(t, err, ErrNotFound)
		onTx, err := db.TokenFamilyBalances().ListByKeyOnTx(ctx, tx, k)
		require.NoError(t, err)
		require.Len(t, onTx, 1)
		require.NoError(t, tx.Commit())
	}

	// Deleting one key's balances leaves the other key's untouched.
	tx = mustTx(t, db)
	deleted, err := db.TokenFamilyBalances().DeleteByKeyOnTx(ctx, tx, "tok-1")
	require.NoError(t, err)
	require.Len(t, deleted, 1)
	require.Equal(t, "bal-tok-1", deleted[0].ID)
	require.Equal(t, "bud-tok-1", deleted[0].BudgetID)
	require.NoError(t, tx.Commit())
	left, err := db.TokenFamilyBalances().ListBySub(ctx, "sub-m")
	require.NoError(t, err)
	require.Len(t, left, 1)
	require.Equal(t, "bal-tok-2", left[0].ID)

	// Deleting the api key removes its token key.
	require.NoError(t, db.APIKeys().Delete(ctx, "tok-o"))
	_, err = db.TokenKeys().Get(ctx, "tok-o")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestTokenFamilyBalanceUniquePerKey(t *testing.T) {
	db := newTestDB(t)
	now := time.Now()
	b := TokenFamilyBalance{ID: "b1", GoogleSub: "s", KeyID: "k1", FamilyID: "f", BudgetID: "bud1",
		ExpiresAt: now, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, createBalance(t, db, b))
	b.ID, b.BudgetID = "b2", "bud2"
	require.ErrorIs(t, createBalance(t, db, b), ErrAlreadyExists)
	b.ID, b.BudgetID, b.FamilyID = "b3", "bud3", "g"
	require.NoError(t, createBalance(t, db, b))
}

func TestPaymentOrderNewColumnsRoundTrip(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	o := sampleOrder("api-1")
	o.Product = ProductToken
	o.Source, o.PayMethod = "api", "balance"
	o.DiscountPct = 15
	o.BaseAmountIDR, o.AmountIDR = 100000, 85000
	o.BalanceMicros = 5_312_501
	o.TokenKeyID, o.TokenKeyName = "tok-1", "agent box"
	require.NoError(t, db.PaymentOrders().Create(ctx, o))
	got, err := db.PaymentOrders().Get(ctx, "api-1")
	require.NoError(t, err)
	require.Equal(t, "api", got.Source)
	require.Equal(t, "balance", got.PayMethod)
	require.Equal(t, 15, got.DiscountPct)
	require.Equal(t, int64(100000), got.BaseAmountIDR)
	require.Equal(t, int64(85000), got.AmountIDR)
	require.Equal(t, int64(5_312_501), got.BalanceMicros)
	require.Equal(t, "tok-1", got.TokenKeyID)
	require.Equal(t, "agent box", got.TokenKeyName)

	// An order that sets none of them reads as a portal gateway order.
	require.NoError(t, db.PaymentOrders().Create(ctx, sampleOrder("plain")))
	got, err = db.PaymentOrders().Get(ctx, "plain")
	require.NoError(t, err)
	require.Equal(t, "portal", got.Source)
	require.Equal(t, "gateway", got.PayMethod)
	require.Zero(t, got.DiscountPct)
	require.Zero(t, got.BalanceMicros)
	require.Empty(t, got.TokenKeyID)
}

func TestSetTokenDiscountPctRange(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	seedKeyAndUser(t, db, "sub-x", "payg-x")

	u, err := db.PortalUsers().GetBySub(ctx, "sub-x")
	require.NoError(t, err)
	require.Zero(t, u.TokenDiscountPct)

	require.ErrorIs(t, db.PortalUsers().SetTokenDiscountPct(ctx, "sub-x", 91), ErrInvalidDiscount)
	require.ErrorIs(t, db.PortalUsers().SetTokenDiscountPct(ctx, "sub-x", -1), ErrInvalidDiscount)
	require.ErrorIs(t, db.PortalUsers().SetTokenDiscountPct(ctx, "nope", 10), ErrNotFound)
	require.NoError(t, db.PortalUsers().SetTokenDiscountPct(ctx, "sub-x", 90))
	u, err = db.PortalUsers().GetBySub(ctx, "sub-x")
	require.NoError(t, err)
	require.Equal(t, 90, u.TokenDiscountPct)
	require.NoError(t, db.PortalUsers().SetTokenDiscountPct(ctx, "sub-x", 0))
	u, err = db.PortalUsers().GetBySub(ctx, "sub-x")
	require.NoError(t, err)
	require.Zero(t, u.TokenDiscountPct)
}

func TestSetTokenKeyLimitRangeAndDefault(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	seedKeyAndUser(t, db, "sub-l", "payg-l")

	u, err := db.PortalUsers().GetBySub(ctx, "sub-l")
	require.NoError(t, err)
	require.Zero(t, u.TokenKeyLimit)
	require.Equal(t, 100, u.EffectiveTokenKeyLimit())

	require.ErrorIs(t, db.PortalUsers().SetTokenKeyLimit(ctx, "sub-l", 10001), ErrInvalidKeyLimit)
	require.ErrorIs(t, db.PortalUsers().SetTokenKeyLimit(ctx, "sub-l", -1), ErrInvalidKeyLimit)
	require.ErrorIs(t, db.PortalUsers().SetTokenKeyLimit(ctx, "nope", 5), ErrNotFound)

	require.NoError(t, db.PortalUsers().SetTokenKeyLimit(ctx, "sub-l", 1))
	u, err = db.PortalUsers().GetBySub(ctx, "sub-l")
	require.NoError(t, err)
	require.Equal(t, 1, u.TokenKeyLimit)
	require.Equal(t, 1, u.EffectiveTokenKeyLimit())

	require.NoError(t, db.PortalUsers().SetTokenKeyLimit(ctx, "sub-l", 10000))
	u, err = db.PortalUsers().GetByKey(ctx, "payg-l")
	require.NoError(t, err)
	require.Equal(t, 10000, u.EffectiveTokenKeyLimit())

	require.NoError(t, db.PortalUsers().SetTokenKeyLimit(ctx, "sub-l", 0))
	list, err := db.PortalUsers().List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Zero(t, list[0].TokenKeyLimit)
	require.Equal(t, 100, list[0].EffectiveTokenKeyLimit())
}

// HealTokenKeys copies subscriptions that have no token key and gives
// owner-less balances their user's key, once.
func TestTokenKeysHealFromSubscriptions(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	seedKeyAndUser(t, db, "sub-h", "payg-h", "tok-h")
	seedKeyAndUser(t, db, "sub-n", "payg-n")
	now := time.Now().UTC().Truncate(time.Second)

	tx := mustTx(t, db)
	require.NoError(t, db.TokenSubscriptions().CreateOnTx(ctx, tx, TokenSubscription{GoogleSub: "sub-h", KeyID: "tok-h",
		SealedKey: crypto.Sealed{WrappedDEK: "d", Ciphertext: "c"}, ExpiresAt: now.Add(time.Hour),
		RPMLimit: int64p(7), CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, tx.Commit())
	require.NoError(t, createBalance(t, db, TokenFamilyBalance{ID: "bh", GoogleSub: "sub-h", FamilyID: "f", BudgetID: "bud-h",
		ExpiresAt: now, CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, createBalance(t, db, TokenFamilyBalance{ID: "bn", GoogleSub: "sub-n", FamilyID: "f", BudgetID: "bud-n",
		ExpiresAt: now, CreatedAt: now, UpdatedAt: now}))

	copied, synced, owned, err := db.TokenKeys().HealFromSubscriptions(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, copied)
	require.Zero(t, synced)
	require.Equal(t, 1, owned)

	k, err := db.TokenKeys().Get(ctx, "tok-h")
	require.NoError(t, err)
	require.Equal(t, "sub-h", k.GoogleSub)
	require.Equal(t, int64p(7), k.RPMLimit)
	require.True(t, k.ExpiresAt.Equal(now.Add(time.Hour)))
	bals, err := db.TokenFamilyBalances().ListByKey(ctx, "tok-h")
	require.NoError(t, err)
	require.Len(t, bals, 1)
	require.Equal(t, "bh", bals[0].ID)
	orphan, err := db.TokenFamilyBalances().ListBySub(ctx, "sub-n")
	require.NoError(t, err)
	require.Equal(t, "", orphan[0].KeyID)

	copied, synced, owned, err = db.TokenKeys().HealFromSubscriptions(ctx)
	require.NoError(t, err)
	require.Zero(t, copied)
	require.Zero(t, synced)
	require.Zero(t, owned)
}

// A backup taken at schema 0075 has no token_keys table and no balance owner
// column. It restores (two users' balances in one family do not collide on
// the per-key index) and the heal then gives each balance its user's key.
func TestRestorePre0076BackupHealsTokenKeys(t *testing.T) {
	ctx := context.Background()
	src := newTestDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	for _, u := range []string{"a", "b"} {
		seedKeyAndUser(t, src, "sub-"+u, "payg-"+u, "tok-"+u)
		tx := mustTx(t, src)
		require.NoError(t, src.TokenSubscriptions().CreateOnTx(ctx, tx, TokenSubscription{GoogleSub: "sub-" + u, KeyID: "tok-" + u,
			ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}))
		require.NoError(t, tx.Commit())
		require.NoError(t, createBalance(t, src, TokenFamilyBalance{ID: "bal-" + u, GoogleSub: "sub-" + u, FamilyID: "fam",
			BudgetID: "bud-" + u, ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}))
	}

	b, err := src.ExportBackup(ctx)
	require.NoError(t, err)
	b.SchemaVersion = "0075_token_families"
	drop := map[string][]string{
		"token_family_balances": {"key_id"},
		"payment_orders":        {"source", "pay_method", "discount_pct", "balance_micros", "token_key_id", "token_key_name"},
		"portal_users":          {"token_discount_pct", "token_key_limit"},
	}
	kept := b.Tables[:0]
	for _, tb := range b.Tables {
		if tb.Name == "token_keys" || tb.Name == "management_keys" {
			continue
		}
		for _, col := range drop[tb.Name] {
			for i, c := range tb.Columns {
				if c != col {
					continue
				}
				tb.Columns = append(tb.Columns[:i:i], tb.Columns[i+1:]...)
				for r := range tb.Rows {
					tb.Rows[r] = append(tb.Rows[r][:i:i], tb.Rows[r][i+1:]...)
				}
				break
			}
		}
		kept = append(kept, tb)
	}
	b.Tables = kept
	b = roundTripJSON(t, b)

	dst := newTestDB(t)
	_, err = dst.RestoreBackup(ctx, b)
	require.NoError(t, err)
	keys, err := dst.TokenKeys().List(ctx)
	require.NoError(t, err)
	require.Empty(t, keys)

	copied, synced, owned, err := dst.TokenKeys().HealFromSubscriptions(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, copied)
	require.Zero(t, synced)
	require.Equal(t, 2, owned)
	for _, u := range []string{"a", "b"} {
		bals, err := dst.TokenFamilyBalances().ListByKey(ctx, "tok-"+u)
		require.NoError(t, err)
		require.Len(t, bals, 1)
		require.Equal(t, "bal-"+u, bals[0].ID)
		require.Equal(t, "bud-"+u, bals[0].BudgetID)
		require.True(t, bals[0].ExpiresAt.Equal(now.Add(time.Hour)))
	}
}

// An owner-less balance in a family where the user's key already holds a
// balance stays owner-less; the rest of the heal still commits, every start.
func TestTokenKeysHealSkipsBalanceCollision(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	seedKeyAndUser(t, db, "sub-c", "payg-c", "tok-c")
	seedKeyAndUser(t, db, "sub-d", "payg-d", "tok-d")
	now := time.Now().UTC().Truncate(time.Second)

	tx := mustTx(t, db)
	for _, u := range []string{"c", "d"} {
		require.NoError(t, db.TokenSubscriptions().CreateOnTx(ctx, tx, TokenSubscription{GoogleSub: "sub-" + u, KeyID: "tok-" + u,
			ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}))
	}
	require.NoError(t, tx.Commit())
	// sub-c's key already holds a balance in f; an owner-less one in f and
	// one in g are left from before.
	require.NoError(t, createBalance(t, db, TokenFamilyBalance{ID: "owned", GoogleSub: "sub-c", KeyID: "tok-c", FamilyID: "f",
		BudgetID: "bud-1", ExpiresAt: now, CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, createBalance(t, db, TokenFamilyBalance{ID: "clash", GoogleSub: "sub-c", FamilyID: "f",
		BudgetID: "bud-2", ExpiresAt: now, CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, createBalance(t, db, TokenFamilyBalance{ID: "free", GoogleSub: "sub-c", FamilyID: "g",
		BudgetID: "bud-3", ExpiresAt: now, CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, createBalance(t, db, TokenFamilyBalance{ID: "other", GoogleSub: "sub-d", FamilyID: "f",
		BudgetID: "bud-4", ExpiresAt: now, CreatedAt: now, UpdatedAt: now}))

	for run := range 2 {
		copied, synced, owned, err := db.TokenKeys().HealFromSubscriptions(ctx)
		require.NoError(t, err, "run %d", run)
		require.Zero(t, synced)
		if run == 0 {
			require.Equal(t, 2, copied)
			require.Equal(t, 2, owned)
		} else {
			require.Zero(t, copied)
			require.Zero(t, owned)
		}
	}

	byKey := func(keyID string) []string {
		bals, err := db.TokenFamilyBalances().ListByKey(ctx, keyID)
		require.NoError(t, err)
		var ids []string
		for _, b := range bals {
			ids = append(ids, b.ID)
		}
		return ids
	}
	require.ElementsMatch(t, []string{"owned", "free"}, byKey("tok-c"))
	require.Equal(t, []string{"other"}, byKey("tok-d"))
	all, err := db.TokenFamilyBalances().ListBySub(ctx, "sub-c")
	require.NoError(t, err)
	for _, b := range all {
		if b.ID == "clash" {
			require.Equal(t, "", b.KeyID, "the colliding balance stays owner-less")
		}
	}
}

// A subscription written after its token key (by a build that still wrote
// token_subscriptions) re-syncs the key's expiry and limits once, never its
// sealed key; a key written after its subscription keeps its own values.
func TestTokenKeysHealSyncsNewerSubscription(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	seedKeyAndUser(t, db, "sub-s", "payg-s", "tok-s")
	seedKeyAndUser(t, db, "sub-k", "payg-k", "tok-k")
	old := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	later := old.Add(30 * time.Minute)

	tx := mustTx(t, db)
	// Both keys start equal to their subscriptions.
	for _, u := range []string{"s", "k"} {
		sub := TokenSubscription{GoogleSub: "sub-" + u, KeyID: "tok-" + u,
			SealedKey: crypto.Sealed{WrappedDEK: "d0", Ciphertext: "c0"}, ExpiresAt: old.Add(time.Hour),
			RPMLimit: int64p(5), ConcurrencyLimit: int64p(2), CreatedAt: old, UpdatedAt: old}
		require.NoError(t, db.TokenSubscriptions().CreateOnTx(ctx, tx, sub))
	}
	require.NoError(t, tx.Commit())
	copied, synced, _, err := db.TokenKeys().HealFromSubscriptions(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, copied)
	require.Zero(t, synced)

	// sub-s: the old build renewed the subscription after the copy.
	_, err = db.SQL().ExecContext(ctx, db.rebind(`UPDATE token_subscriptions SET expires_at = ?, rpm_limit = ?, concurrency_limit = NULL,
		sealed_dek = 'd1', sealed_ct = 'c1', updated_at = ? WHERE google_sub = ?`),
		formatTime(old.Add(48*time.Hour)), 9, formatTime(later), "sub-s")
	require.NoError(t, err)
	// sub-k: the key moved on after the copy; its stale subscription changed
	// earlier than that.
	_, err = db.SQL().ExecContext(ctx, db.rebind(`UPDATE token_keys SET expires_at = ?, rpm_limit = ?, updated_at = ? WHERE key_id = ?`),
		formatTime(old.Add(72*time.Hour)), 11, formatTime(later.Add(time.Minute)), "tok-k")
	require.NoError(t, err)
	_, err = db.SQL().ExecContext(ctx, db.rebind(`UPDATE token_subscriptions SET expires_at = ?, rpm_limit = ?, updated_at = ? WHERE google_sub = ?`),
		formatTime(old.Add(24*time.Hour)), 3, formatTime(later), "sub-k")
	require.NoError(t, err)

	copied, synced, _, err = db.TokenKeys().HealFromSubscriptions(ctx)
	require.NoError(t, err)
	require.Zero(t, copied)
	require.Equal(t, 1, synced)

	s, err := db.TokenKeys().Get(ctx, "tok-s")
	require.NoError(t, err)
	require.True(t, s.ExpiresAt.Equal(old.Add(48*time.Hour)))
	require.Equal(t, int64p(9), s.RPMLimit)
	require.Nil(t, s.ConcurrencyLimit)
	require.Equal(t, crypto.Sealed{WrappedDEK: "d0", Ciphertext: "c0"}, s.SealedKey, "a newer subscription never overwrites the sealed copy")
	require.True(t, s.UpdatedAt.Equal(later))

	k, err := db.TokenKeys().Get(ctx, "tok-k")
	require.NoError(t, err)
	require.True(t, k.ExpiresAt.Equal(old.Add(72*time.Hour)), "a newer key keeps its expiry")
	require.Equal(t, int64p(11), k.RPMLimit)
	require.Equal(t, int64p(2), k.ConcurrencyLimit)
	require.Equal(t, crypto.Sealed{WrappedDEK: "d0", Ciphertext: "c0"}, k.SealedKey)

	_, synced, _, err = db.TokenKeys().HealFromSubscriptions(ctx)
	require.NoError(t, err)
	require.Zero(t, synced, "a second run changes nothing")
}
