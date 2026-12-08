package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrChainInOtherFamily is returned when a chain already belongs to another
// token family.
var ErrChainInOtherFamily = errors.New("store: chain belongs to another token family")

// ErrTokenFamilyInUse is returned when a family still has an active balance.
var ErrTokenFamilyInUse = errors.New("store: token family has an active balance")

// StepRef names one chain step by its provider, model, account and market
// slug as stored on the step. With Fallback set it names the chain's final
// fallback instead, by provider and model only.
type StepRef struct {
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	AccountID  string `json:"account_id"`
	MarketSlug string `json:"market_slug,omitempty"`
	Fallback   bool   `json:"fallback,omitempty"`
}

// TokenFamilyChain puts a chain in a family. An empty AllowedSteps means all
// steps, with the fallback following the key.
type TokenFamilyChain struct {
	FamilyID      string
	ChainID       string
	AllowedSteps  []StepRef
	AllowFallback bool
}

// TokenFamily is a group of chains sold as one token balance.
type TokenFamily struct {
	ID        string
	TenantID  string
	Name      string
	Enabled   bool
	Sort      int
	Chains    []TokenFamilyChain
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TokenFamilyRepo persists token families and their chains.
type TokenFamilyRepo struct{ db *DB }

// TokenFamilies returns the token family repository.
func (db *DB) TokenFamilies() *TokenFamilyRepo { return &TokenFamilyRepo{db: db} }

const tokenFamilyCols = `id, tenant_id, name, enabled, sort, created_at, updated_at`

// List returns every family with its chains, ordered for display.
func (r *TokenFamilyRepo) List(ctx context.Context) ([]TokenFamily, error) {
	rows, err := r.db.sql.QueryContext(ctx, `SELECT `+tokenFamilyCols+` FROM token_families ORDER BY sort, name, id`)
	if err != nil {
		return nil, fmt.Errorf("store: list token families: %w", err)
	}
	defer rows.Close()
	var out []TokenFamily
	for rows.Next() {
		f, err := scanTokenFamily(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("store: scan token family: %w", err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()

	byFamily, err := r.chainsByFamily(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Chains = byFamily[out[i].ID]
	}
	return out, nil
}

// Get returns one family with its chains.
func (r *TokenFamilyRepo) Get(ctx context.Context, id string) (TokenFamily, error) {
	row := r.db.sql.QueryRowContext(ctx, r.db.rebind(`SELECT `+tokenFamilyCols+` FROM token_families WHERE id = ?`), id)
	f, err := scanTokenFamily(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenFamily{}, ErrNotFound
	}
	if err != nil {
		return TokenFamily{}, fmt.Errorf("store: get token family: %w", err)
	}
	byFamily, err := r.chainsByFamily(ctx)
	if err != nil {
		return TokenFamily{}, err
	}
	f.Chains = byFamily[id]
	return f, nil
}

// ExistsOnTx reports whether a family exists, read within a transaction. On
// Postgres it holds a share lock on the row until the transaction ends, so a
// concurrent Delete waits for the caller to commit and then sees what it
// wrote; SQLite already serializes writers.
func (r *TokenFamilyRepo) ExistsOnTx(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	q := `SELECT id FROM token_families WHERE id = ?`
	if r.db.Dialect() == DialectPostgres {
		q += " FOR SHARE"
	}
	var got string
	err := tx.QueryRowContext(ctx, r.db.rebind(q), id).Scan(&got)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: check token family: %w", err)
	}
	return true, nil
}

func (r *TokenFamilyRepo) chainsByFamily(ctx context.Context) (map[string][]TokenFamilyChain, error) {
	rows, err := r.db.sql.QueryContext(ctx,
		`SELECT family_id, chain_id, allowed_steps, allow_fallback FROM token_family_chains ORDER BY family_id, chain_id`)
	if err != nil {
		return nil, fmt.Errorf("store: list token family chains: %w", err)
	}
	defer rows.Close()
	out := map[string][]TokenFamilyChain{}
	for rows.Next() {
		var (
			c        TokenFamilyChain
			steps    string
			fallback int
		)
		if err := rows.Scan(&c.FamilyID, &c.ChainID, &steps, &fallback); err != nil {
			return nil, fmt.Errorf("store: scan token family chain: %w", err)
		}
		if steps != "" {
			if err := json.Unmarshal([]byte(steps), &c.AllowedSteps); err != nil {
				return nil, fmt.Errorf("store: decode allowed steps of chain %s: %w", c.ChainID, err)
			}
		}
		if len(c.AllowedSteps) == 0 {
			c.AllowedSteps = nil
		}
		c.AllowFallback = fallback == 1
		out[c.FamilyID] = append(out[c.FamilyID], c)
	}
	return out, rows.Err()
}

// Create inserts a family and its chains atomically.
func (r *TokenFamilyRepo) Create(ctx context.Context, f TokenFamily) error {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: create token family: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := r.CreateOnTx(ctx, tx, f); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateOnTx inserts a family and its chains within a transaction.
func (r *TokenFamilyRepo) CreateOnTx(ctx context.Context, tx *sql.Tx, f TokenFamily) error {
	if f.TenantID == "" {
		f.TenantID = DefaultTenantID
	}
	q := r.db.rebind(`INSERT INTO token_families (` + tokenFamilyCols + `) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if _, err := tx.ExecContext(ctx, q, f.ID, f.TenantID, f.Name, boolToInt(f.Enabled), f.Sort,
		formatTime(f.CreatedAt), formatTime(f.UpdatedAt)); err != nil {
		if isUniqueViolation(err) {
			return ErrAlreadyExists
		}
		return fmt.Errorf("store: create token family: %w", err)
	}
	return r.insertChains(ctx, tx, f)
}

// Update rewrites a family's fields and replaces its chains.
func (r *TokenFamilyRepo) Update(ctx context.Context, f TokenFamily) error {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: update token family: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := r.db.rebind(`UPDATE token_families SET name = ?, enabled = ?, sort = ?, updated_at = ? WHERE id = ?`)
	res, err := tx.ExecContext(ctx, q, f.Name, boolToInt(f.Enabled), f.Sort, formatTime(f.UpdatedAt), f.ID)
	if err != nil {
		return fmt.Errorf("store: update token family: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, r.db.rebind(`DELETE FROM token_family_chains WHERE family_id = ?`), f.ID); err != nil {
		return fmt.Errorf("store: clear token family chains: %w", err)
	}
	if err := r.insertChains(ctx, tx, f); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *TokenFamilyRepo) insertChains(ctx context.Context, tx *sql.Tx, f TokenFamily) error {
	q := r.db.rebind(`INSERT INTO token_family_chains (family_id, chain_id, allowed_steps, allow_fallback) VALUES (?, ?, ?, ?)`)
	for _, c := range f.Chains {
		steps := c.AllowedSteps
		if steps == nil {
			steps = []StepRef{}
		}
		raw, err := json.Marshal(steps)
		if err != nil {
			return fmt.Errorf("store: encode allowed steps: %w", err)
		}
		if _, err := tx.ExecContext(ctx, q, f.ID, c.ChainID, string(raw), boolToInt(c.AllowFallback)); err != nil {
			if isUniqueViolation(err) {
				return ErrChainInOtherFamily
			}
			return fmt.Errorf("store: insert token family chain: %w", err)
		}
	}
	return nil
}

// Delete removes a family and its chains.
func (r *TokenFamilyRepo) Delete(ctx context.Context, id string) error {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: delete token family: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Lock the row before counting balances: a fulfilment holding its share
	// lock commits first, and its new balance is then counted here.
	lock := `SELECT id FROM token_families WHERE id = ?`
	if r.db.Dialect() == DialectPostgres {
		lock += " FOR UPDATE"
	}
	var got string
	if err := tx.QueryRowContext(ctx, r.db.rebind(lock), id).Scan(&got); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return fmt.Errorf("store: lock token family: %w", err)
	}
	var active int
	q := r.db.rebind(`SELECT COUNT(*) FROM token_family_balances WHERE family_id = ? AND expires_at > ?`)
	if err := tx.QueryRowContext(ctx, q, id, formatTime(time.Now())).Scan(&active); err != nil {
		return fmt.Errorf("store: count token family balances: %w", err)
	}
	if active > 0 {
		return ErrTokenFamilyInUse
	}
	if _, err := tx.ExecContext(ctx, r.db.rebind(`DELETE FROM token_family_chains WHERE family_id = ?`), id); err != nil {
		return fmt.Errorf("store: delete token family chains: %w", err)
	}
	res, err := tx.ExecContext(ctx, r.db.rebind(`DELETE FROM token_families WHERE id = ?`), id)
	if err != nil {
		return fmt.Errorf("store: delete token family: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func scanTokenFamily(scan func(dest ...any) error) (TokenFamily, error) {
	var (
		f                TokenFamily
		enabled          int
		created, updated string
	)
	if err := scan(&f.ID, &f.TenantID, &f.Name, &enabled, &f.Sort, &created, &updated); err != nil {
		return TokenFamily{}, err
	}
	f.Enabled = enabled == 1
	f.CreatedAt = parseTime(created)
	f.UpdatedAt = parseTime(updated)
	return f, nil
}

// TokenFamilyBalance is one token key's balance in one family. KeyID is the
// owning token key (empty only on a balance whose user had no token key when
// it was migrated), GoogleSub its portal user. The token budget BudgetID
// enforces it, and usage rows reference ID.
type TokenFamilyBalance struct {
	ID        string
	GoogleSub string
	KeyID     string
	FamilyID  string
	BudgetID  string
	ExpiresAt time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TokenFamilyBalanceRepo persists family balances.
type TokenFamilyBalanceRepo struct{ db *DB }

// TokenFamilyBalances returns the family balance repository.
func (db *DB) TokenFamilyBalances() *TokenFamilyBalanceRepo { return &TokenFamilyBalanceRepo{db: db} }

const tokenFamilyBalanceCols = `id, google_sub, key_id, family_id, budget_id, expires_at, created_at, updated_at`

type sqlQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// ListBySub returns a user's balances, one per family.
func (r *TokenFamilyBalanceRepo) ListBySub(ctx context.Context, sub string) ([]TokenFamilyBalance, error) {
	return r.listBySub(ctx, r.db.sql, sub)
}

// ListBySubOnTx is ListBySub within a transaction.
func (r *TokenFamilyBalanceRepo) ListBySubOnTx(ctx context.Context, tx *sql.Tx, sub string) ([]TokenFamilyBalance, error) {
	return r.listBySub(ctx, tx, sub)
}

func (r *TokenFamilyBalanceRepo) listBySub(ctx context.Context, q sqlQueryer, sub string) ([]TokenFamilyBalance, error) {
	return r.list(ctx, q, `google_sub`, sub)
}

// ListByKey returns a token key's balances, one per family.
func (r *TokenFamilyBalanceRepo) ListByKey(ctx context.Context, keyID string) ([]TokenFamilyBalance, error) {
	return r.list(ctx, r.db.sql, `key_id`, keyID)
}

// ListByKeyOnTx is ListByKey within a transaction.
func (r *TokenFamilyBalanceRepo) ListByKeyOnTx(ctx context.Context, tx *sql.Tx, keyID string) ([]TokenFamilyBalance, error) {
	return r.list(ctx, tx, `key_id`, keyID)
}

// list returns the balances whose col equals arg. col is a fixed column
// name from this file, never caller input. An empty key id matches nothing,
// so owner-less balances never answer a key lookup.
func (r *TokenFamilyBalanceRepo) list(ctx context.Context, q sqlQueryer, col, arg string) ([]TokenFamilyBalance, error) {
	if col == `key_id` && arg == "" {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, r.db.rebind(`SELECT `+tokenFamilyBalanceCols+
		` FROM token_family_balances WHERE `+col+` = ? ORDER BY created_at, id`), arg)
	if err != nil {
		return nil, fmt.Errorf("store: list token family balances: %w", err)
	}
	defer rows.Close()
	var out []TokenFamilyBalance
	for rows.Next() {
		b, err := scanTokenFamilyBalance(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("store: scan token family balance: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetOnTx returns a user's balance in one family within a transaction.
func (r *TokenFamilyBalanceRepo) GetOnTx(ctx context.Context, tx *sql.Tx, sub, familyID string) (TokenFamilyBalance, error) {
	row := tx.QueryRowContext(ctx, r.db.rebind(`SELECT `+tokenFamilyBalanceCols+
		` FROM token_family_balances WHERE google_sub = ? AND family_id = ? ORDER BY created_at, id`), sub, familyID)
	b, err := scanTokenFamilyBalance(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenFamilyBalance{}, ErrNotFound
	}
	return b, err
}

// GetByKeyOnTx returns a token key's balance in one family within a
// transaction.
func (r *TokenFamilyBalanceRepo) GetByKeyOnTx(ctx context.Context, tx *sql.Tx, keyID, familyID string) (TokenFamilyBalance, error) {
	if keyID == "" {
		return TokenFamilyBalance{}, ErrNotFound
	}
	row := tx.QueryRowContext(ctx, r.db.rebind(`SELECT `+tokenFamilyBalanceCols+
		` FROM token_family_balances WHERE key_id = ? AND family_id = ?`), keyID, familyID)
	b, err := scanTokenFamilyBalance(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenFamilyBalance{}, ErrNotFound
	}
	return b, err
}

// GetOwnerlessOnTx returns a user's oldest balance in one family that has
// no owner key, within a transaction. Such a balance is left from a user who
// had no token key when balances moved to keys; a purchase adopts it.
func (r *TokenFamilyBalanceRepo) GetOwnerlessOnTx(ctx context.Context, tx *sql.Tx, sub, familyID string) (TokenFamilyBalance, error) {
	row := tx.QueryRowContext(ctx, r.db.rebind(`SELECT `+tokenFamilyBalanceCols+
		` FROM token_family_balances WHERE key_id = '' AND google_sub = ? AND family_id = ? ORDER BY created_at, id`), sub, familyID)
	b, err := scanTokenFamilyBalance(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenFamilyBalance{}, ErrNotFound
	}
	return b, err
}

// AdoptOnTx gives the owner-less balance id the owner key keyID within a
// transaction. A balance that already has an owner is left alone and
// returns ErrNotFound; a key that already holds a balance in the family
// returns ErrAlreadyExists.
func (r *TokenFamilyBalanceRepo) AdoptOnTx(ctx context.Context, tx *sql.Tx, id, keyID string) error {
	if keyID == "" {
		return errors.New("store: adopt token family balance: empty key id")
	}
	q := r.db.rebind(`UPDATE token_family_balances SET key_id = ?, updated_at = ? WHERE id = ? AND key_id = ''`)
	res, err := tx.ExecContext(ctx, q, keyID, formatTime(time.Now()), id)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrAlreadyExists
		}
		return fmt.Errorf("store: adopt token family balance: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteByKeyOnTx deletes a token key's balances within a transaction and
// returns the deleted rows, so the caller can remove their budgets.
func (r *TokenFamilyBalanceRepo) DeleteByKeyOnTx(ctx context.Context, tx *sql.Tx, keyID string) ([]TokenFamilyBalance, error) {
	bals, err := r.ListByKeyOnTx(ctx, tx, keyID)
	if err != nil || len(bals) == 0 {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, r.db.rebind(`DELETE FROM token_family_balances WHERE key_id = ?`), keyID); err != nil {
		return nil, fmt.Errorf("store: delete token family balances: %w", err)
	}
	return bals, nil
}

// DeleteOwnerlessBySubOnTx deletes a user's balances that have no owner key
// within a transaction and returns the deleted rows, so the caller can
// remove their budgets.
func (r *TokenFamilyBalanceRepo) DeleteOwnerlessBySubOnTx(ctx context.Context, tx *sql.Tx, sub string) ([]TokenFamilyBalance, error) {
	all, err := r.listBySub(ctx, tx, sub)
	if err != nil {
		return nil, err
	}
	var out []TokenFamilyBalance
	for _, b := range all {
		if b.KeyID == "" {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	if _, err := tx.ExecContext(ctx, r.db.rebind(`DELETE FROM token_family_balances WHERE google_sub = ? AND key_id = ''`), sub); err != nil {
		return nil, fmt.Errorf("store: delete owner-less token family balances: %w", err)
	}
	return out, nil
}

// CreateOnTx inserts a balance within a transaction. A second balance for the
// same token key and family returns ErrAlreadyExists.
func (r *TokenFamilyBalanceRepo) CreateOnTx(ctx context.Context, tx *sql.Tx, b TokenFamilyBalance) error {
	q := r.db.rebind(`INSERT INTO token_family_balances (` + tokenFamilyBalanceCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	_, err := tx.ExecContext(ctx, q, b.ID, b.GoogleSub, b.KeyID, b.FamilyID, b.BudgetID,
		formatTime(b.ExpiresAt), formatTime(b.CreatedAt), formatTime(b.UpdatedAt))
	if err != nil {
		if isUniqueViolation(err) {
			return ErrAlreadyExists
		}
		return fmt.Errorf("store: create token family balance: %w", err)
	}
	return nil
}

// SetExpiresOnTx moves a balance's expiry within a transaction.
func (r *TokenFamilyBalanceRepo) SetExpiresOnTx(ctx context.Context, tx *sql.Tx, id string, at time.Time) error {
	q := r.db.rebind(`UPDATE token_family_balances SET expires_at = ?, updated_at = ? WHERE id = ?`)
	res, err := tx.ExecContext(ctx, q, formatTime(at), formatTime(time.Now()), id)
	if err != nil {
		return fmt.Errorf("store: set token family balance expiry: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CountActiveByFamily counts a family's balances that have not expired at now.
func (r *TokenFamilyBalanceRepo) CountActiveByFamily(ctx context.Context, familyID string, now time.Time) (int, error) {
	var n int
	q := r.db.rebind(`SELECT COUNT(*) FROM token_family_balances WHERE family_id = ? AND expires_at > ?`)
	if err := r.db.sql.QueryRowContext(ctx, q, familyID, formatTime(now)).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count active token family balances: %w", err)
	}
	return n, nil
}

func scanTokenFamilyBalance(scan func(dest ...any) error) (TokenFamilyBalance, error) {
	var (
		b                         TokenFamilyBalance
		expires, created, updated string
	)
	if err := scan(&b.ID, &b.GoogleSub, &b.KeyID, &b.FamilyID, &b.BudgetID, &expires, &created, &updated); err != nil {
		return TokenFamilyBalance{}, err
	}
	b.ExpiresAt = parseTime(expires)
	b.CreatedAt = parseTime(created)
	b.UpdatedAt = parseTime(updated)
	return b, nil
}
