package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// encodeMarketSlugs serializes a chain's bound market slugs to the JSON stored
// in chains.market_slugs. A nil/empty slice stores "[]".
func encodeMarketSlugs(slugs []string) (string, error) {
	if len(slugs) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(slugs)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// decodeMarketSlugs parses chains.market_slugs, returning nil when empty.
func decodeMarketSlugs(raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

// BudgetRepo persists spend limits and chains.
type BudgetRepo struct{ db *DB }

// Budgets returns the budget repository.
func (db *DB) Budgets() *BudgetRepo { return &BudgetRepo{db: db} }

// Create inserts a budget.
func (r *BudgetRepo) Create(ctx context.Context, b Budget) error {
	return r.insert(ctx, r.db.sql, b)
}

// CreateOnTx inserts a budget within an existing transaction.
func (r *BudgetRepo) CreateOnTx(ctx context.Context, tx *sql.Tx, b Budget) error {
	return r.insert(ctx, tx, b)
}

func (r *BudgetRepo) insert(ctx context.Context, ex sqlExec, b Budget) error {
	q := r.db.rebind(`INSERT INTO budgets
		(id, tenant_id, scope_kind, scope_id, limit_micros, limit_tokens, period, alert_pct, hard_cutoff, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	_, err := ex.ExecContext(ctx, q,
		b.ID, b.TenantID, string(b.ScopeKind), b.ScopeID, b.LimitMicros, b.LimitTokens, b.Period,
		b.AlertPct, boolToInt(b.HardCutoff), formatTime(b.CreatedAt), formatTime(b.UpdatedAt))
	if err != nil {
		return fmt.Errorf("store: create budget: %w", err)
	}
	return nil
}

const budgetSelectCols = `id, tenant_id, scope_kind, scope_id, limit_micros, limit_tokens, period, alert_pct, hard_cutoff, created_at, updated_at`

// ListByScope returns budgets attached to a specific scope (kind + id),
// newest first. The ordering matches ListByTenant so callers that take the
// first row (e.g. the key top-up handler) agree with what the UI displays
// when a scope accidentally has more than one budget.
func (r *BudgetRepo) ListByScope(ctx context.Context, kind BudgetScope, scopeID string) ([]Budget, error) {
	q := r.db.rebind(`SELECT ` + budgetSelectCols + ` FROM budgets WHERE scope_kind = ? AND scope_id = ? ORDER BY created_at DESC, id DESC`)
	return r.queryList(ctx, q, string(kind), scopeID)
}

// ListByTenant returns all budgets for a tenant.
func (r *BudgetRepo) ListByTenant(ctx context.Context, tenantID string) ([]Budget, error) {
	q := r.db.rebind(`SELECT ` + budgetSelectCols + ` FROM budgets WHERE tenant_id = ? ORDER BY created_at DESC`)
	return r.queryList(ctx, q, tenantID)
}

// Get returns one budget by id.
func (r *BudgetRepo) Get(ctx context.Context, id string) (Budget, error) {
	q := r.db.rebind(`SELECT ` + budgetSelectCols + ` FROM budgets WHERE id = ?`)
	b, err := scanBudget(r.db.sql.QueryRowContext(ctx, q, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Budget{}, ErrNotFound
	}
	return b, err
}

// GetOnTx returns one budget by id inside an existing transaction, locking the
// row on Postgres so the caller can compute a new limit from a current value.
func (r *BudgetRepo) GetOnTx(ctx context.Context, tx *sql.Tx, id string) (Budget, error) {
	q := `SELECT ` + budgetSelectCols + ` FROM budgets WHERE id = ?`
	if r.db.Dialect() == DialectPostgres {
		q += " FOR UPDATE"
	}
	b, err := scanBudget(tx.QueryRowContext(ctx, r.db.rebind(q), id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Budget{}, ErrNotFound
	}
	return b, err
}

// Update modifies an existing budget's mutable fields.
func (r *BudgetRepo) Update(ctx context.Context, b Budget) error {
	q := r.db.rebind(`UPDATE budgets SET limit_micros = ?, limit_tokens = ?, period = ?, alert_pct = ?, hard_cutoff = ?, updated_at = ? WHERE id = ?`)
	res, err := r.db.sql.ExecContext(ctx, q, b.LimitMicros, b.LimitTokens, b.Period, b.AlertPct, boolToInt(b.HardCutoff), formatTime(b.UpdatedAt), b.ID)
	if err != nil {
		return fmt.Errorf("store: update budget: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// IncrementLimitOnTx atomically adds deltaMicros to a budget's spend limit
// inside an existing transaction and returns the limit before and after.
//
// On Postgres the row is read with FOR UPDATE so concurrent top-ups serialize
// and the returned "before" snapshot cannot go stale. On SQLite the write lock
// already serializes the transaction. The persisted value is computed by the
// database (`limit_micros + ?`), never by a Go read-modify-write, so a stale
// snapshot can never clobber a concurrent increment. All arithmetic is int64
// micro-USD.
//
// Overflow is checked against the value read under the lock and reported as
// ErrLimitOverflow before any write, so a wrap can never be persisted.
func (r *BudgetRepo) IncrementLimitOnTx(ctx context.Context, tx *sql.Tx, id string, deltaMicros int64) (int64, int64, error) {
	sel := r.db.rebind(`SELECT limit_micros FROM budgets WHERE id = ?`)
	if r.db.Dialect() == DialectPostgres {
		sel += " FOR UPDATE"
	}
	var before int64
	if err := tx.QueryRowContext(ctx, sel, id).Scan(&before); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, ErrNotFound
		}
		return 0, 0, fmt.Errorf("store: read budget limit: %w", err)
	}
	if deltaMicros > 0 && before > math.MaxInt64-deltaMicros {
		return before, before, ErrLimitOverflow
	}
	if deltaMicros < 0 && before < math.MinInt64-deltaMicros {
		return before, before, ErrLimitOverflow
	}
	after := before + deltaMicros
	up := r.db.rebind(`UPDATE budgets SET limit_micros = limit_micros + ?, updated_at = ? WHERE id = ?`)
	res, err := tx.ExecContext(ctx, up, deltaMicros, formatTime(time.Now()), id)
	if err != nil {
		return 0, 0, fmt.Errorf("store: increment budget limit: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, 0, ErrNotFound
	}
	return before, after, nil
}

// SetLimitOnTx sets a budget's spend limit to an absolute value inside an
// existing transaction and returns the limit before and after. It powers the
// "adjust limit" correction path, where an operator may reduce a limit after a
// mistaken top-up.
//
// The row is read with FOR UPDATE on Postgres (the enclosing transaction also
// takes LockKeyTopup), so the returned "before" cannot go stale. like
// IncrementLimitOnTx, the write is a single UPDATE and its RowsAffected is
// checked. A negative target is rejected with ErrInvalidLimit before any write,
// so a bad correction fails closed. All values are int64 micro-USD.
func (r *BudgetRepo) SetLimitOnTx(ctx context.Context, tx *sql.Tx, id string, newLimitMicros int64) (int64, int64, error) {
	if newLimitMicros < 0 {
		return 0, 0, ErrInvalidLimit
	}
	sel := r.db.rebind(`SELECT limit_micros FROM budgets WHERE id = ?`)
	if r.db.Dialect() == DialectPostgres {
		sel += " FOR UPDATE"
	}
	var before int64
	if err := tx.QueryRowContext(ctx, sel, id).Scan(&before); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, ErrNotFound
		}
		return 0, 0, fmt.Errorf("store: read budget limit: %w", err)
	}
	up := r.db.rebind(`UPDATE budgets SET limit_micros = ?, updated_at = ? WHERE id = ?`)
	res, err := tx.ExecContext(ctx, up, newLimitMicros, formatTime(time.Now()), id)
	if err != nil {
		return 0, 0, fmt.Errorf("store: set budget limit: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, 0, ErrNotFound
	}
	return before, newLimitMicros, nil
}

// SetTokenLimitOnTx sets a budget's token limit inside an existing transaction,
// leaving limit_micros untouched. A negative limit is rejected with
// ErrInvalidLimit before any write.
func (r *BudgetRepo) SetTokenLimitOnTx(ctx context.Context, tx *sql.Tx, id string, limitTokens int64) error {
	if limitTokens < 0 {
		return ErrInvalidLimit
	}
	q := r.db.rebind(`UPDATE budgets SET limit_tokens = ?, updated_at = ? WHERE id = ?`)
	res, err := tx.ExecContext(ctx, q, limitTokens, formatTime(time.Now()), id)
	if err != nil {
		return fmt.Errorf("store: set budget token limit: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetPeriodOnTx sets a budget's reset period inside an existing transaction.
// Payment crediting uses it to convert a key's existing periodic budget to a
// non-resetting "total" budget before purchased credit is added, so the credit
// is not re-granted on every period reset. The enclosing transaction already
// holds LockKeyTopup, so the row is serialized.
func (r *BudgetRepo) SetPeriodOnTx(ctx context.Context, tx *sql.Tx, id, period string) error {
	q := r.db.rebind(`UPDATE budgets SET period = ?, updated_at = ? WHERE id = ?`)
	res, err := tx.ExecContext(ctx, q, period, formatTime(time.Now()), id)
	if err != nil {
		return fmt.Errorf("store: set budget period: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: set budget period: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// LockKeyTopup serializes concurrent top-ups for one API key. On Postgres it
// takes a transaction-scoped advisory lock keyed by the key id, so two requests
// cannot both create the key's budget or lose an increment. On SQLite, whose
// single writer already serializes transactions, it is a no-op.
func (r *BudgetRepo) LockKeyTopup(ctx context.Context, tx *sql.Tx, keyID string) error {
	if r.db.Dialect() != DialectPostgres {
		return nil
	}
	sum := sha256.Sum256([]byte("key_topup:" + keyID))
	lockID := int64(binary.BigEndian.Uint64(sum[:8]))
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", lockID); err != nil {
		return fmt.Errorf("store: lock key topup: %w", err)
	}
	return nil
}

// Delete removes a budget.
func (r *BudgetRepo) Delete(ctx context.Context, id string) error {
	q := r.db.rebind(`DELETE FROM budgets WHERE id = ?`)
	_, err := r.db.sql.ExecContext(ctx, q, id)
	return err
}

// DeleteOnTx removes a budget within an existing transaction.
func (r *BudgetRepo) DeleteOnTx(ctx context.Context, tx *sql.Tx, id string) error {
	q := r.db.rebind(`DELETE FROM budgets WHERE id = ?`)
	_, err := tx.ExecContext(ctx, q, id)
	return err
}

func (r *BudgetRepo) queryList(ctx context.Context, q string, args ...any) ([]Budget, error) {
	rows, err := r.db.sql.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list budgets: %w", err)
	}
	defer rows.Close()

	var out []Budget
	for rows.Next() {
		b, err := scanBudget(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func scanBudget(scan func(dest ...any) error) (Budget, error) {
	var (
		b          Budget
		scopeKind  string
		hardCutoff int
		created    string
		updated    string
	)
	err := scan(&b.ID, &b.TenantID, &scopeKind, &b.ScopeID, &b.LimitMicros, &b.LimitTokens, &b.Period,
		&b.AlertPct, &hardCutoff, &created, &updated)
	if err != nil {
		return Budget{}, err
	}
	b.ScopeKind = BudgetScope(scopeKind)
	b.HardCutoff = hardCutoff != 0
	b.CreatedAt = parseTime(created)
	b.UpdatedAt = parseTime(updated)
	return b, nil
}

// ChainRepo persists routing chains and their steps.
type ChainRepo struct{ db *DB }

// Chains returns the chain repository.
func (db *DB) Chains() *ChainRepo { return &ChainRepo{db: db} }

// Create inserts a chain and its steps in a transaction.
func (r *ChainRepo) Create(ctx context.Context, c Chain) error {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	slugs, err := encodeMarketSlugs(c.MarketSlugs)
	if err != nil {
		return fmt.Errorf("store: create chain: %w", err)
	}
	cq := r.db.rebind(`INSERT INTO chains (id, tenant_id, name, strategy, fallback_provider, fallback_model,
		display_provider, capability_overrides, input_per_m, output_per_m, cache_write_per_m, cache_read_per_m, market_slugs, reorder_by_market, markup_percent, official_input_per_m, official_output_per_m, fallback_input_per_m, fallback_output_per_m, fallback_cache_read_per_m, fallback_cache_write_per_m, fallback_markup_percent, disabled, hidden, maintenance, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := tx.ExecContext(ctx, cq, c.ID, c.TenantID, c.Name, c.Strategy, c.FallbackProvider, c.FallbackModel,
		c.DisplayProvider, c.CapabilityOverrides, c.InputPerM, c.OutputPerM, c.CacheWritePerM, c.CacheReadPerM, slugs, boolToInt(c.ReorderByMarket), nullableFloat(c.MarkupPercent), nullableFloat(c.OfficialInputPerM), nullableFloat(c.OfficialOutputPerM), c.FallbackInputPerM, c.FallbackOutputPerM, nullableFloat(c.FallbackCacheReadPerM), nullableFloat(c.FallbackCacheWritePerM), nullableFloat(c.FallbackMarkupPercent), boolToInt(c.Disabled), boolToInt(c.Hidden), boolToInt(c.Maintenance), formatTime(c.CreatedAt), formatTime(c.UpdatedAt)); err != nil {
		return fmt.Errorf("store: create chain: %w", err)
	}

	sq := r.db.rebind(insertChainStepSQL)
	for _, s := range c.Steps {
		if _, err := tx.ExecContext(ctx, sq, chainStepArgs(c.ID, s, s.CreatedAt)...); err != nil {
			return fmt.Errorf("store: create chain step: %w", err)
		}
	}
	return tx.Commit()
}

const insertChainStepSQL = `INSERT INTO chain_steps (id, chain_id, position, provider, model, market_slug,
	static_input_per_m, static_output_per_m, static_cache_read_per_m, static_cache_write_per_m, markup_percent,
	discount_percent, cost_multiplier, display_name, static_per_image, static_per_image_2k, account_id, created_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

func chainStepArgs(chainID string, s ChainStep, created time.Time) []any {
	return []any{s.ID, chainID, s.Position, s.Provider, s.Model, s.MarketSlug,
		s.StaticInputPerM, s.StaticOutputPerM, nullableFloat(s.StaticCacheReadPerM), nullableFloat(s.StaticCacheWritePerM),
		nullableFloat(s.MarkupPercent), nullableFloat(s.DiscountPercent), nullableFloat(s.CostMultiplier),
		strings.TrimSpace(s.DisplayName), s.StaticPerImage, nullableFloat(s.StaticPerImage2K), s.AccountID, formatTime(created)}
}

// Get returns a chain with its ordered steps.
func (r *ChainRepo) Get(ctx context.Context, id string) (Chain, error) {
	cq := r.db.rebind(`SELECT id, tenant_id, name, strategy, fallback_provider, fallback_model, display_provider, capability_overrides, input_per_m, output_per_m, cache_write_per_m, cache_read_per_m, market_slugs, reorder_by_market, markup_percent, official_input_per_m, official_output_per_m, fallback_input_per_m, fallback_output_per_m, fallback_cache_read_per_m, fallback_cache_write_per_m, fallback_markup_percent, disabled, hidden, maintenance, created_at, updated_at FROM chains WHERE id = ?`)
	var (
		c               Chain
		slugs           string
		reorderByMarket int
		markup          sql.NullFloat64
		officialIn      sql.NullFloat64
		officialOut     sql.NullFloat64
		fbCacheRead     sql.NullFloat64
		fbCacheWrite    sql.NullFloat64
		fbMarkup        sql.NullFloat64
		disabled        int
		hidden          int
		maintenance     int
		created         string
		updated         string
	)
	err := r.db.sql.QueryRowContext(ctx, cq, id).Scan(&c.ID, &c.TenantID, &c.Name, &c.Strategy, &c.FallbackProvider, &c.FallbackModel, &c.DisplayProvider, &c.CapabilityOverrides, &c.InputPerM, &c.OutputPerM, &c.CacheWritePerM, &c.CacheReadPerM, &slugs, &reorderByMarket, &markup, &officialIn, &officialOut, &c.FallbackInputPerM, &c.FallbackOutputPerM, &fbCacheRead, &fbCacheWrite, &fbMarkup, &disabled, &hidden, &maintenance, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Chain{}, ErrNotFound
	}
	if err != nil {
		return Chain{}, fmt.Errorf("store: get chain: %w", err)
	}
	c.MarketSlugs = decodeMarketSlugs(slugs)
	c.ReorderByMarket = reorderByMarket != 0
	c.MarkupPercent = floatPtr(markup)
	c.OfficialInputPerM = floatPtr(officialIn)
	c.OfficialOutputPerM = floatPtr(officialOut)
	c.FallbackCacheReadPerM = floatPtr(fbCacheRead)
	c.FallbackCacheWritePerM = floatPtr(fbCacheWrite)
	c.FallbackMarkupPercent = floatPtr(fbMarkup)
	c.Disabled = disabled != 0
	c.Hidden = hidden != 0
	c.Maintenance = maintenance != 0
	c.CreatedAt = parseTime(created)
	c.UpdatedAt = parseTime(updated)

	steps, err := r.steps(ctx, id)
	if err != nil {
		return Chain{}, err
	}
	c.Steps = steps
	return c, nil
}

// ListByTenant returns all chains (with steps) for a tenant.
func (r *ChainRepo) ListByTenant(ctx context.Context, tenantID string) ([]Chain, error) {
	cq := r.db.rebind(`SELECT id, tenant_id, name, strategy, fallback_provider, fallback_model, display_provider, capability_overrides, input_per_m, output_per_m, cache_write_per_m, cache_read_per_m, market_slugs, reorder_by_market, markup_percent, official_input_per_m, official_output_per_m, fallback_input_per_m, fallback_output_per_m, fallback_cache_read_per_m, fallback_cache_write_per_m, fallback_markup_percent, disabled, hidden, maintenance, created_at, updated_at FROM chains WHERE tenant_id = ? ORDER BY created_at DESC`)
	rows, err := r.db.sql.QueryContext(ctx, cq, tenantID)
	if err != nil {
		return nil, fmt.Errorf("store: list chains: %w", err)
	}
	defer rows.Close()

	var out []Chain
	for rows.Next() {
		var (
			c               Chain
			slugs           string
			reorderByMarket int
			markup          sql.NullFloat64
			officialIn      sql.NullFloat64
			officialOut     sql.NullFloat64
			fbCacheRead     sql.NullFloat64
			fbCacheWrite    sql.NullFloat64
			fbMarkup        sql.NullFloat64
			disabled        int
			hidden          int
			maintenance     int
			created         string
			updated         string
		)
		if err := rows.Scan(&c.ID, &c.TenantID, &c.Name, &c.Strategy, &c.FallbackProvider, &c.FallbackModel, &c.DisplayProvider, &c.CapabilityOverrides, &c.InputPerM, &c.OutputPerM, &c.CacheWritePerM, &c.CacheReadPerM, &slugs, &reorderByMarket, &markup, &officialIn, &officialOut, &c.FallbackInputPerM, &c.FallbackOutputPerM, &fbCacheRead, &fbCacheWrite, &fbMarkup, &disabled, &hidden, &maintenance, &created, &updated); err != nil {
			return nil, err
		}
		c.MarketSlugs = decodeMarketSlugs(slugs)
		c.ReorderByMarket = reorderByMarket != 0
		c.MarkupPercent = floatPtr(markup)
		c.OfficialInputPerM = floatPtr(officialIn)
		c.OfficialOutputPerM = floatPtr(officialOut)
		c.FallbackCacheReadPerM = floatPtr(fbCacheRead)
		c.FallbackCacheWritePerM = floatPtr(fbCacheWrite)
		c.FallbackMarkupPercent = floatPtr(fbMarkup)
		c.Disabled = disabled != 0
		c.Hidden = hidden != 0
		c.Maintenance = maintenance != 0
		c.CreatedAt = parseTime(created)
		c.UpdatedAt = parseTime(updated)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Attach steps (separate pass to avoid holding two queries open at once,
	// which SQLite's single connection disallows).
	for i := range out {
		steps, err := r.steps(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Steps = steps
	}
	return out, nil
}

// Delete removes a chain (steps cascade via FK) and its place in a token
// family, in one transaction. A chain re-created under the same id, as a
// foreign import does, must not rejoin the family with its old step lock.
func (r *ChainRepo) Delete(ctx context.Context, id string) error {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, r.db.rebind(`DELETE FROM token_family_chains WHERE chain_id = ?`), id); err != nil {
		return fmt.Errorf("store: delete chain family rows: %w", err)
	}
	if _, err := tx.ExecContext(ctx, r.db.rebind(`DELETE FROM chains WHERE id = ?`), id); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateRates writes only the four chain price columns, leaving name,
// strategy, fallback, slugs, and steps untouched.
func (r *ChainRepo) UpdateRates(ctx context.Context, id string, input, output, cacheWrite, cacheRead float64) error {
	q := r.db.rebind(`UPDATE chains SET input_per_m = ?, output_per_m = ?, cache_write_per_m = ?, cache_read_per_m = ?, updated_at = ? WHERE id = ?`)
	if _, err := r.db.sql.ExecContext(ctx, q, input, output, cacheWrite, cacheRead, formatTime(time.Now()), id); err != nil {
		return fmt.Errorf("store: update chain rates: %w", err)
	}
	return nil
}

// Update replaces a chain's name, strategy, and steps in a transaction.
func (r *ChainRepo) Update(ctx context.Context, c Chain) error {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	slugs, err := encodeMarketSlugs(c.MarketSlugs)
	if err != nil {
		return fmt.Errorf("store: update chain: %w", err)
	}
	uq := r.db.rebind(`UPDATE chains SET name = ?, strategy = ?, fallback_provider = ?, fallback_model = ?, display_provider = ?, capability_overrides = ?,
		input_per_m = ?, output_per_m = ?, cache_write_per_m = ?, cache_read_per_m = ?, market_slugs = ?, reorder_by_market = ?, markup_percent = ?, official_input_per_m = ?, official_output_per_m = ?, fallback_input_per_m = ?, fallback_output_per_m = ?, fallback_cache_read_per_m = ?, fallback_cache_write_per_m = ?, fallback_markup_percent = ?, disabled = ?, hidden = ?, maintenance = ?, updated_at = ? WHERE id = ?`)
	if _, err := tx.ExecContext(ctx, uq, c.Name, c.Strategy, c.FallbackProvider, c.FallbackModel, c.DisplayProvider, c.CapabilityOverrides,
		c.InputPerM, c.OutputPerM, c.CacheWritePerM, c.CacheReadPerM, slugs, boolToInt(c.ReorderByMarket), nullableFloat(c.MarkupPercent), nullableFloat(c.OfficialInputPerM), nullableFloat(c.OfficialOutputPerM), c.FallbackInputPerM, c.FallbackOutputPerM, nullableFloat(c.FallbackCacheReadPerM), nullableFloat(c.FallbackCacheWritePerM), nullableFloat(c.FallbackMarkupPercent), boolToInt(c.Disabled), boolToInt(c.Hidden), boolToInt(c.Maintenance), formatTime(time.Now()), c.ID); err != nil {
		return fmt.Errorf("store: update chain: %w", err)
	}

	// Replace steps: delete old, insert new.
	dq := r.db.rebind(`DELETE FROM chain_steps WHERE chain_id = ?`)
	if _, err := tx.ExecContext(ctx, dq, c.ID); err != nil {
		return fmt.Errorf("store: delete chain steps: %w", err)
	}

	sq := r.db.rebind(insertChainStepSQL)
	for _, s := range c.Steps {
		if _, err := tx.ExecContext(ctx, sq, chainStepArgs(c.ID, s, time.Now())...); err != nil {
			return fmt.Errorf("store: create chain step: %w", err)
		}
	}
	return tx.Commit()
}

func (r *ChainRepo) steps(ctx context.Context, chainID string) ([]ChainStep, error) {
	q := r.db.rebind(`SELECT id, chain_id, position, provider, model, market_slug,
		static_input_per_m, static_output_per_m, static_cache_read_per_m, static_cache_write_per_m, markup_percent,
		discount_percent, cost_multiplier, display_name, static_per_image, static_per_image_2k, account_id, created_at
		FROM chain_steps WHERE chain_id = ? ORDER BY position ASC`)
	rows, err := r.db.sql.QueryContext(ctx, q, chainID)
	if err != nil {
		return nil, fmt.Errorf("store: list chain steps: %w", err)
	}
	defer rows.Close()

	var out []ChainStep
	for rows.Next() {
		var (
			s                         ChainStep
			created                   string
			cacheRead, cacheWrite, mk sql.NullFloat64
			discount, costMult        sql.NullFloat64
			image2K                   sql.NullFloat64
		)
		if err := rows.Scan(&s.ID, &s.ChainID, &s.Position, &s.Provider, &s.Model, &s.MarketSlug,
			&s.StaticInputPerM, &s.StaticOutputPerM, &cacheRead, &cacheWrite, &mk, &discount, &costMult, &s.DisplayName, &s.StaticPerImage, &image2K, &s.AccountID, &created); err != nil {
			return nil, err
		}
		s.StaticCacheReadPerM = floatPtr(cacheRead)
		s.StaticCacheWritePerM = floatPtr(cacheWrite)
		s.MarkupPercent = floatPtr(mk)
		s.DiscountPercent = floatPtr(discount)
		s.CostMultiplier = floatPtr(costMult)
		s.StaticPerImage2K = floatPtr(image2K)
		s.CreatedAt = parseTime(created)
		out = append(out, s)
	}
	return out, rows.Err()
}

// nullableFloat maps an optional float to a SQL NULL when unset.
func nullableFloat(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func floatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}
