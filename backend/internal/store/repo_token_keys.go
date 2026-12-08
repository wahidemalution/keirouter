package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mydisha/keirouter/backend/internal/crypto"
)

// TokenKey is one Token Package key of a portal user: the api key KeyID,
// its sealed plaintext for reveal, its expiry and its rate limits. A user
// may hold many.
type TokenKey struct {
	KeyID     string
	GoogleSub string
	Name      string
	SealedKey crypto.Sealed
	ExpiresAt time.Time
	// RPMLimit and ConcurrencyLimit are the key limits its purchases add up
	// to (tokenpkg.Apply); nil follows the token plan.
	RPMLimit         *int64
	ConcurrencyLimit *int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// TokenKeyRepo persists token keys.
type TokenKeyRepo struct{ db *DB }

// TokenKeys returns the token key repository.
func (db *DB) TokenKeys() *TokenKeyRepo { return &TokenKeyRepo{db: db} }

const tokenKeyCols = `key_id, google_sub, name, sealed_dek, sealed_ct, expires_at, rpm_limit, concurrency_limit, created_at, updated_at`

// Get returns a token key by its api key id.
func (r *TokenKeyRepo) Get(ctx context.Context, keyID string) (TokenKey, error) {
	return r.get(ctx, r.db.sql, keyID)
}

// GetOnTx is Get within a transaction.
func (r *TokenKeyRepo) GetOnTx(ctx context.Context, tx *sql.Tx, keyID string) (TokenKey, error) {
	return r.get(ctx, tx, keyID)
}

func (r *TokenKeyRepo) get(ctx context.Context, q sqlQueryRower, keyID string) (TokenKey, error) {
	row := q.QueryRowContext(ctx, r.db.rebind(`SELECT `+tokenKeyCols+` FROM token_keys WHERE key_id = ?`), keyID)
	k, err := scanTokenKey(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenKey{}, ErrNotFound
	}
	return k, err
}

// ListBySub returns a user's token keys, oldest first.
func (r *TokenKeyRepo) ListBySub(ctx context.Context, sub string) ([]TokenKey, error) {
	return r.list(ctx, `SELECT `+tokenKeyCols+` FROM token_keys WHERE google_sub = ? ORDER BY created_at, key_id`, sub)
}

// List returns every token key, newest first.
func (r *TokenKeyRepo) List(ctx context.Context) ([]TokenKey, error) {
	return r.list(ctx, `SELECT `+tokenKeyCols+` FROM token_keys ORDER BY created_at DESC, key_id`)
}

func (r *TokenKeyRepo) list(ctx context.Context, q string, args ...any) ([]TokenKey, error) {
	rows, err := r.db.sql.QueryContext(ctx, r.db.rebind(q), args...)
	if err != nil {
		return nil, fmt.Errorf("store: list token keys: %w", err)
	}
	defer rows.Close()
	var out []TokenKey
	for rows.Next() {
		k, err := scanTokenKey(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("store: scan token key: %w", err)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// CountBySubOnTx counts a user's token keys within a transaction.
func (r *TokenKeyRepo) CountBySubOnTx(ctx context.Context, tx *sql.Tx, sub string) (int, error) {
	var n int
	q := r.db.rebind(`SELECT COUNT(*) FROM token_keys WHERE google_sub = ?`)
	if err := tx.QueryRowContext(ctx, q, sub).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count token keys: %w", err)
	}
	return n, nil
}

// CreateOnTx inserts a token key within a transaction. A second row for the
// same api key returns ErrAlreadyExists.
func (r *TokenKeyRepo) CreateOnTx(ctx context.Context, tx *sql.Tx, k TokenKey) error {
	q := r.db.rebind(`INSERT INTO token_keys (` + tokenKeyCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	_, err := tx.ExecContext(ctx, q, k.KeyID, k.GoogleSub, k.Name, k.SealedKey.WrappedDEK, k.SealedKey.Ciphertext,
		formatTime(k.ExpiresAt), nullInt64Ptr(k.RPMLimit), nullInt64Ptr(k.ConcurrencyLimit),
		formatTime(k.CreatedAt), formatTime(k.UpdatedAt))
	if err != nil {
		if isUniqueViolation(err) {
			return ErrAlreadyExists
		}
		return fmt.Errorf("store: create token key: %w", err)
	}
	return nil
}

// SetExpiresOnTx moves a token key's expiry within a transaction.
func (r *TokenKeyRepo) SetExpiresOnTx(ctx context.Context, tx *sql.Tx, keyID string, at time.Time) error {
	return r.update(ctx, tx, "expiry", `expires_at = ?`, keyID, formatTime(at))
}

// SetLimitsOnTx stores a token key's rate limits within a transaction; nil
// follows the token plan.
func (r *TokenKeyRepo) SetLimitsOnTx(ctx context.Context, tx *sql.Tx, keyID string, rpm, concurrency *int64) error {
	return r.update(ctx, tx, "limits", `rpm_limit = ?, concurrency_limit = ?`, keyID,
		nullInt64Ptr(rpm), nullInt64Ptr(concurrency))
}

// SetName renames a token key.
func (r *TokenKeyRepo) SetName(ctx context.Context, keyID, name string) error {
	return r.update(ctx, r.db.sql, "name", `name = ?`, keyID, name)
}

// SetSealedKey replaces a token key's stored encrypted plaintext, so a
// reveal after a key rotation returns the current key.
func (r *TokenKeyRepo) SetSealedKey(ctx context.Context, keyID string, sealed crypto.Sealed) error {
	return r.update(ctx, r.db.sql, "sealed key", `sealed_dek = ?, sealed_ct = ?`, keyID,
		sealed.WrappedDEK, sealed.Ciphertext)
}

// update sets the columns in set (a fixed fragment from this file, never
// caller input) and updated_at on one key.
func (r *TokenKeyRepo) update(ctx context.Context, ex sqlExec, what, set, keyID string, args ...any) error {
	q := r.db.rebind(`UPDATE token_keys SET ` + set + `, updated_at = ? WHERE key_id = ?`)
	res, err := ex.ExecContext(ctx, q, append(args, formatTime(time.Now()), keyID)...)
	if err != nil {
		return fmt.Errorf("store: set token key %s: %w", what, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// HealFromSubscriptions brings data from before token keys up to date, for
// a database restored from an older backup: it copies every token
// subscription that has no token key, and gives every balance without an
// owner key its user's subscription key. It is one transaction and running
// it again changes nothing. It returns how many keys it copied and how many
// balances it gave an owner.
func (r *TokenKeyRepo) HealFromSubscriptions(ctx context.Context) (copied, owned int, err error) {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `INSERT INTO token_keys (`+tokenKeyCols+`)
		SELECT s.key_id, s.google_sub, '', s.sealed_dek, s.sealed_ct, s.expires_at, s.rpm_limit, s.concurrency_limit, s.created_at, s.updated_at
		FROM token_subscriptions s
		WHERE NOT EXISTS (SELECT 1 FROM token_keys k WHERE k.key_id = s.key_id)`)
	if err != nil {
		return 0, 0, fmt.Errorf("store: copy token subscriptions to token keys: %w", err)
	}
	c, _ := res.RowsAffected()

	res, err = tx.ExecContext(ctx, `UPDATE token_family_balances
		SET key_id = (SELECT s.key_id FROM token_subscriptions s WHERE s.google_sub = token_family_balances.google_sub)
		WHERE key_id = '' AND EXISTS (SELECT 1 FROM token_subscriptions s WHERE s.google_sub = token_family_balances.google_sub)`)
	if err != nil {
		return 0, 0, fmt.Errorf("store: set token family balance owners: %w", err)
	}
	o, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return int(c), int(o), nil
}

func scanTokenKey(scan func(dest ...any) error) (TokenKey, error) {
	var (
		k                         TokenKey
		dek, ct                   string
		expires, created, updated string
		rpm, conc                 sql.NullInt64
	)
	if err := scan(&k.KeyID, &k.GoogleSub, &k.Name, &dek, &ct, &expires, &rpm, &conc, &created, &updated); err != nil {
		return TokenKey{}, err
	}
	k.SealedKey = crypto.Sealed{WrappedDEK: dek, Ciphertext: ct}
	k.RPMLimit, k.ConcurrencyLimit = int64PtrOf(rpm), int64PtrOf(conc)
	k.ExpiresAt = parseTime(expires)
	k.CreatedAt = parseTime(created)
	k.UpdatedAt = parseTime(updated)
	return k, nil
}
