package store

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

// Runs on SQLite by default and on Postgres when KEIROUTER_AUDIT_PG_DSN is set
// (openTestDB picks the engine).
func TestMigrationReconcileStepEstimate(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	migrateThrough(t, db, "0078")
	require.NoError(t, db.Tenants().EnsureDefault(ctx))

	exec := func(q string, args ...any) {
		t.Helper()
		_, err := db.sql.ExecContext(ctx, db.rebind(q), args...)
		require.NoError(t, err)
	}
	const ts = "2026-12-01T00:00:00Z"
	for _, p := range []struct{ id, lookup string }{{"cp-lookup", "subrouter"}, {"cp-fixed", ""}} {
		exec(`INSERT INTO custom_providers (id, tenant_id, display_name, dialect, cost_lookup, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			p.id, DefaultTenantID, p.id, "openai", p.lookup, ts, ts)
	}
	exec(`INSERT INTO chains (id, tenant_id, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, "ch", DefaultTenantID, "ch", ts, ts)
	step := func(id, provider string, pos int, cacheRead any, discount, mult any) {
		exec(`INSERT INTO chain_steps (id, chain_id, position, provider, model, static_input_per_m, static_output_per_m,
			static_cache_read_per_m, discount_percent, cost_multiplier, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, "ch", pos, provider, "m", 10.0, 40.0, cacheRead, discount, mult, ts)
	}
	step("mult", "cp-lookup", 0, 1.0, 80.0, 0.1)
	step("disc", "cp-lookup", 1, nil, 80.0, nil)
	step("plain", "cp-lookup", 2, 1.0, nil, nil)
	step("fixed", "cp-fixed", 3, 1.0, 80.0, 0.1)

	require.NoError(t, db.Migrate(ctx))

	type row struct {
		in, out            float64
		cacheRead, disc, m sql.NullFloat64
	}
	get := func(id string) row {
		var r row
		require.NoError(t, db.sql.QueryRowContext(ctx, db.rebind(`SELECT static_input_per_m, static_output_per_m,
			static_cache_read_per_m, discount_percent, cost_multiplier FROM chain_steps WHERE id = ?`), id).
			Scan(&r.in, &r.out, &r.cacheRead, &r.disc, &r.m))
		return r
	}
	r := get("mult")
	require.InDelta(t, 1, r.in, 1e-9)
	require.InDelta(t, 4, r.out, 1e-9)
	require.True(t, r.cacheRead.Valid)
	require.InDelta(t, 0.1, r.cacheRead.Float64, 1e-9)
	require.False(t, r.disc.Valid)
	require.False(t, r.m.Valid)

	r = get("disc")
	require.InDelta(t, 2, r.in, 1e-9)
	require.InDelta(t, 8, r.out, 1e-9)
	require.False(t, r.cacheRead.Valid, "a missing cache override stays missing")
	require.False(t, r.disc.Valid)
	require.False(t, r.m.Valid)

	r = get("plain")
	require.InDelta(t, 10, r.in, 1e-9)
	require.InDelta(t, 40, r.out, 1e-9)
	require.InDelta(t, 1, r.cacheRead.Float64, 1e-9)

	r = get("fixed")
	require.InDelta(t, 10, r.in, 1e-9)
	require.InDelta(t, 40, r.out, 1e-9)
	require.InDelta(t, 1, r.cacheRead.Float64, 1e-9)
	require.InDelta(t, 80, r.disc.Float64, 1e-9)
	require.InDelta(t, 0.1, r.m.Float64, 1e-9)
}
