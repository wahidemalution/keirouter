package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ScopeTokenManagement is the api_keys.scopes value of a management key.
// The model routes refuse such a key and only the token management routes
// accept it.
const ScopeTokenManagement = "token_management"

// ManagementKey is an api key (scopes ScopeTokenManagement) through which a
// portal user manages their token keys over the API.
type ManagementKey struct {
	KeyID     string
	GoogleSub string
	Name      string
	CreatedAt time.Time
	// AdminDisabled is an admin's disable; the owner cannot lift it.
	AdminDisabled bool
}

// ManagementKeyRepo persists management keys.
type ManagementKeyRepo struct{ db *DB }

// ManagementKeys returns the management key repository.
func (db *DB) ManagementKeys() *ManagementKeyRepo { return &ManagementKeyRepo{db: db} }

const managementKeyCols = `key_id, google_sub, name, created_at`

// managementKeySelectCols are the columns scanManagementKey reads.
const managementKeySelectCols = managementKeyCols + `, admin_disabled`

// Get returns a management key by its api key id.
func (r *ManagementKeyRepo) Get(ctx context.Context, keyID string) (ManagementKey, error) {
	row := r.db.sql.QueryRowContext(ctx, r.db.rebind(`SELECT `+managementKeySelectCols+` FROM management_keys WHERE key_id = ?`), keyID)
	k, err := scanManagementKey(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return ManagementKey{}, ErrNotFound
	}
	return k, err
}

// ListBySub returns a user's management keys, oldest first.
func (r *ManagementKeyRepo) ListBySub(ctx context.Context, sub string) ([]ManagementKey, error) {
	rows, err := r.db.sql.QueryContext(ctx, r.db.rebind(`SELECT `+managementKeySelectCols+
		` FROM management_keys WHERE google_sub = ? ORDER BY created_at, key_id`), sub)
	if err != nil {
		return nil, fmt.Errorf("store: list management keys: %w", err)
	}
	defer rows.Close()
	var out []ManagementKey
	for rows.Next() {
		k, err := scanManagementKey(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("store: scan management key: %w", err)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// CountBySubOnTx counts a user's management keys within a transaction.
func (r *ManagementKeyRepo) CountBySubOnTx(ctx context.Context, tx *sql.Tx, sub string) (int, error) {
	var n int
	q := r.db.rebind(`SELECT COUNT(*) FROM management_keys WHERE google_sub = ?`)
	if err := tx.QueryRowContext(ctx, q, sub).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count management keys: %w", err)
	}
	return n, nil
}

// CreateOnTx inserts a management key within a transaction. A second row for
// the same api key returns ErrAlreadyExists.
func (r *ManagementKeyRepo) CreateOnTx(ctx context.Context, tx *sql.Tx, k ManagementKey) error {
	q := r.db.rebind(`INSERT INTO management_keys (` + managementKeyCols + `) VALUES (?, ?, ?, ?)`)
	if _, err := tx.ExecContext(ctx, q, k.KeyID, k.GoogleSub, k.Name, formatTime(k.CreatedAt)); err != nil {
		if isUniqueViolation(err) {
			return ErrAlreadyExists
		}
		return fmt.Errorf("store: create management key: %w", err)
	}
	return nil
}

// Delete removes a management key's row. The api key itself is removed by
// the caller (deleting it also removes this row).
func (r *ManagementKeyRepo) Delete(ctx context.Context, keyID string) error {
	res, err := r.db.sql.ExecContext(ctx, r.db.rebind(`DELETE FROM management_keys WHERE key_id = ?`), keyID)
	if err != nil {
		return fmt.Errorf("store: delete management key: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteOnTx removes a management key's row within a transaction.
func (r *ManagementKeyRepo) DeleteOnTx(ctx context.Context, tx *sql.Tx, keyID string) error {
	res, err := tx.ExecContext(ctx, r.db.rebind(`DELETE FROM management_keys WHERE key_id = ?`), keyID)
	if err != nil {
		return fmt.Errorf("store: delete management key: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAdminDisabled sets an admin's disable of a management key and, in the
// same transaction, the api key's disabled flag. The caller drops the auth
// cache.
func (r *ManagementKeyRepo) SetAdminDisabled(ctx context.Context, keyID string, disabled bool) error {
	return setAdminDisabled(ctx, r.db, "management_keys", keyID, disabled)
}

func scanManagementKey(scan func(dest ...any) error) (ManagementKey, error) {
	var (
		k       ManagementKey
		created string
		admin   int
	)
	if err := scan(&k.KeyID, &k.GoogleSub, &k.Name, &created, &admin); err != nil {
		return ManagementKey{}, err
	}
	k.AdminDisabled = admin != 0
	k.CreatedAt = parseTime(created)
	return k, nil
}
