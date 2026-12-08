package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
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
	// AdminDisabled is an admin's disable; the owner cannot lift it.
	AdminDisabled bool
}

// TokenKeyRepo persists token keys.
type TokenKeyRepo struct{ db *DB }

// TokenKeys returns the token key repository.
func (db *DB) TokenKeys() *TokenKeyRepo { return &TokenKeyRepo{db: db} }

const tokenKeyCols = `key_id, google_sub, name, sealed_dek, sealed_ct, expires_at, rpm_limit, concurrency_limit, created_at, updated_at`

// tokenKeySelectCols are the columns scanTokenKey reads. Inserts leave
// admin_disabled to its default.
const tokenKeySelectCols = tokenKeyCols + `, admin_disabled`

// Get returns a token key by its api key id.
func (r *TokenKeyRepo) Get(ctx context.Context, keyID string) (TokenKey, error) {
	return r.get(ctx, r.db.sql, keyID)
}

// GetOnTx is Get within a transaction.
func (r *TokenKeyRepo) GetOnTx(ctx context.Context, tx *sql.Tx, keyID string) (TokenKey, error) {
	return r.get(ctx, tx, keyID)
}

func (r *TokenKeyRepo) get(ctx context.Context, q sqlQueryRower, keyID string) (TokenKey, error) {
	row := q.QueryRowContext(ctx, r.db.rebind(`SELECT `+tokenKeySelectCols+` FROM token_keys WHERE key_id = ?`), keyID)
	k, err := scanTokenKey(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenKey{}, ErrNotFound
	}
	return k, err
}

const tokenKeysBySubQuery = `SELECT ` + tokenKeySelectCols + ` FROM token_keys WHERE google_sub = ? ORDER BY created_at, key_id`

// ListBySub returns a user's token keys, oldest first.
func (r *TokenKeyRepo) ListBySub(ctx context.Context, sub string) ([]TokenKey, error) {
	return r.list(ctx, r.db.sql, tokenKeysBySubQuery, sub)
}

// ListBySubOnTx is ListBySub within a transaction.
func (r *TokenKeyRepo) ListBySubOnTx(ctx context.Context, tx *sql.Tx, sub string) ([]TokenKey, error) {
	return r.list(ctx, tx, tokenKeysBySubQuery, sub)
}

// List returns every token key, newest first.
func (r *TokenKeyRepo) List(ctx context.Context) ([]TokenKey, error) {
	return r.list(ctx, r.db.sql, `SELECT `+tokenKeySelectCols+` FROM token_keys ORDER BY created_at DESC, key_id`)
}

func (r *TokenKeyRepo) list(ctx context.Context, qr sqlQueryer, q string, args ...any) ([]TokenKey, error) {
	rows, err := qr.QueryContext(ctx, r.db.rebind(q), args...)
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

// TokenKeyListing is a token key with the api key fields a key list shows.
type TokenKeyListing struct {
	TokenKey
	Display  string
	Disabled bool
}

// PageBySub returns up to limit of a user's token keys with their api key's
// display and disabled flag, newest first, starting after the position
// after (the zero cursor starts at the newest). q, when set, keeps keys
// whose name or display contains it (any case) or whose id is q. next is the
// position of the last key returned when more follow, else nil.
func (r *TokenKeyRepo) PageBySub(ctx context.Context, sub, q string, after PageCursor, limit int) (keys []TokenKeyListing, next *PageCursor, err error) {
	where := []string{`t.google_sub = ?`}
	args := []any{sub}
	if q != "" {
		like := "%" + escapeLike(strings.ToLower(q)) + "%"
		where = append(where, `(LOWER(t.name) LIKE ? ESCAPE '\' OR LOWER(a.display) LIKE ? ESCAPE '\' OR t.key_id = ?)`)
		args = append(args, like, like, q)
	}
	if after.ID != "" {
		where = append(where, `(t.created_at < ? OR (t.created_at = ? AND t.key_id < ?))`)
		args = append(args, after.CreatedAt, after.CreatedAt, after.ID)
	}
	query := r.db.rebind(`SELECT t.key_id, t.google_sub, t.name, t.sealed_dek, t.sealed_ct, t.expires_at, t.rpm_limit,
		t.concurrency_limit, t.created_at, t.updated_at, t.admin_disabled, a.display, a.disabled, t.created_at
		FROM token_keys t JOIN api_keys a ON a.id = t.key_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY t.created_at DESC, t.key_id DESC LIMIT ?`)
	rows, err := r.db.sql.QueryContext(ctx, query, append(args, limit+1)...)
	if err != nil {
		return nil, nil, fmt.Errorf("store: page token keys: %w", err)
	}
	defer rows.Close()
	var raw []string
	for rows.Next() {
		var (
			l          TokenKeyListing
			disabled   int
			createdRaw string
		)
		l.TokenKey, err = scanTokenKey(func(dest ...any) error {
			return rows.Scan(append(dest, &l.Display, &disabled, &createdRaw)...)
		})
		if err != nil {
			return nil, nil, fmt.Errorf("store: scan token key: %w", err)
		}
		l.Disabled = disabled != 0
		keys = append(keys, l)
		raw = append(raw, createdRaw)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(keys) > limit {
		keys = keys[:limit]
		next = &PageCursor{CreatedAt: raw[limit-1], ID: keys[limit-1].KeyID}
	}
	return keys, next, nil
}

// CountsBySub counts a user's token keys, and among them the active ones:
// enabled, with at least one family balance that expires after now.
func (r *TokenKeyRepo) CountsBySub(ctx context.Context, sub string, now time.Time) (total, active int, err error) {
	q := r.db.rebind(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN a.disabled = 0 AND EXISTS (
			SELECT 1 FROM token_family_balances b WHERE b.key_id = t.key_id AND b.expires_at > ?
		) THEN 1 ELSE 0 END), 0)
		FROM token_keys t JOIN api_keys a ON a.id = t.key_id
		WHERE t.google_sub = ?`)
	var tot, act int64
	if err := r.db.sql.QueryRowContext(ctx, q, formatTime(now), sub).Scan(&tot, &act); err != nil {
		return 0, 0, fmt.Errorf("store: count token keys: %w", err)
	}
	return int(tot), int(act), nil
}

// SetAdminDisabled sets an admin's disable of a token key and, in the same
// transaction, the api key's disabled flag. The caller drops the auth cache.
func (r *TokenKeyRepo) SetAdminDisabled(ctx context.Context, keyID string, disabled bool) error {
	return setAdminDisabled(ctx, r.db, "token_keys", keyID, disabled)
}

// setAdminDisabled writes admin_disabled on table (a fixed name from this
// package) and api_keys.disabled for keyID in one transaction.
func setAdminDisabled(ctx context.Context, db *DB, table, keyID string, disabled bool) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, db.rebind(`UPDATE `+table+` SET admin_disabled = ? WHERE key_id = ?`), boolToInt(disabled), keyID)
	if err != nil {
		return fmt.Errorf("store: set %s admin disabled: %w", table, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, db.rebind(`UPDATE api_keys SET disabled = ? WHERE id = ?`), boolToInt(disabled), keyID); err != nil {
		return fmt.Errorf("store: set api key disabled: %w", err)
	}
	return tx.Commit()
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
// a database restored from an older backup or written by a build that still
// kept token_subscriptions: it copies every token subscription that has no
// token key, re-syncs the expiry and rate limits (never the sealed key: a
// stale row must not overwrite a rotated key's copy) of a token key
// whose subscription was changed after it (token_subscriptions is no longer
// written, so a subscription is newer only when an older build wrote it),
// and gives every balance without an owner key its user's subscription key,
// unless that key already holds a balance in the family. It is one
// transaction and running it again changes nothing. It returns how many
// keys it copied, how many it re-synced and how many balances it gave an
// owner.
func (r *TokenKeyRepo) HealFromSubscriptions(ctx context.Context) (copied, synced, owned int, err error) {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `INSERT INTO token_keys (`+tokenKeyCols+`)
		SELECT s.key_id, s.google_sub, '', s.sealed_dek, s.sealed_ct, s.expires_at, s.rpm_limit, s.concurrency_limit, s.created_at, s.updated_at
		FROM token_subscriptions s
		WHERE NOT EXISTS (SELECT 1 FROM token_keys k WHERE k.key_id = s.key_id)`)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("store: copy token subscriptions to token keys: %w", err)
	}
	c, _ := res.RowsAffected()

	// The key takes the subscription's updated_at, so a second run finds
	// them equal and leaves the key alone.
	const fromSub = `(SELECT s.%s FROM token_subscriptions s WHERE s.key_id = token_keys.key_id)`
	res, err = tx.ExecContext(ctx, `UPDATE token_keys SET
		expires_at = `+fmt.Sprintf(fromSub, "expires_at")+`,
		rpm_limit = `+fmt.Sprintf(fromSub, "rpm_limit")+`,
		concurrency_limit = `+fmt.Sprintf(fromSub, "concurrency_limit")+`,
		updated_at = `+fmt.Sprintf(fromSub, "updated_at")+`
		WHERE EXISTS (SELECT 1 FROM token_subscriptions s
			WHERE s.key_id = token_keys.key_id AND s.updated_at > token_keys.updated_at)`)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("store: re-sync token keys from token subscriptions: %w", err)
	}
	sy, _ := res.RowsAffected()

	// A balance whose key already holds one in the family stays owner-less:
	// taking it would break the per-key unique index and roll the whole heal
	// back on every start. Of two owner-less balances of one user and family
	// only the first is taken, for the same reason.
	res, err = tx.ExecContext(ctx, `UPDATE token_family_balances
		SET key_id = (SELECT s.key_id FROM token_subscriptions s WHERE s.google_sub = token_family_balances.google_sub)
		WHERE key_id = ''
		AND EXISTS (SELECT 1 FROM token_subscriptions s WHERE s.google_sub = token_family_balances.google_sub
			AND NOT EXISTS (SELECT 1 FROM token_family_balances o
				WHERE o.key_id = s.key_id AND o.family_id = token_family_balances.family_id))
		AND id = (SELECT MIN(f.id) FROM token_family_balances f
			WHERE f.key_id = '' AND f.google_sub = token_family_balances.google_sub
			AND f.family_id = token_family_balances.family_id)`)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("store: set token family balance owners: %w", err)
	}
	o, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, err
	}
	return int(c), int(sy), int(o), nil
}

// DayTokens is the token count of one UTC day.
type DayTokens struct {
	Day    string // YYYY-MM-DD
	Tokens int64
}

// DailyTokens sums prompt plus completion tokens of every token package key
// per UTC day, for days on or after sinceDay (YYYY-MM-DD). Days without usage
// are left out. It counts tokens the same way the token budget does.
func (r *TokenKeyRepo) DailyTokens(ctx context.Context, sinceDay string) ([]DayTokens, error) {
	q := `SELECT substr(u.created_at, 1, 10) AS day, CAST(SUM(u.prompt_tokens + u.completion_tokens) AS BIGINT)
		FROM usage_records u JOIN token_keys s ON s.key_id = u.api_key_id
		WHERE u.created_at >= ? GROUP BY substr(u.created_at, 1, 10) ORDER BY day`
	if r.db.spendRollup.Load() {
		q = `SELECT d.day, CAST(SUM(d.tokens) AS BIGINT)
			FROM usage_spend_daily d JOIN token_keys s ON s.key_id = d.scope_id
			WHERE d.scope_kind = 'api_key' AND d.day >= ? GROUP BY d.day ORDER BY d.day`
	}
	rows, err := r.db.sql.QueryContext(ctx, r.db.rebind(q), sinceDay)
	if err != nil {
		return nil, fmt.Errorf("store: token daily usage: %w", err)
	}
	defer rows.Close()
	var out []DayTokens
	for rows.Next() {
		var d DayTokens
		if err := rows.Scan(&d.Day, &d.Tokens); err != nil {
			return nil, fmt.Errorf("store: scan token daily usage: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ProviderUpstreamCost is what token package keys cost at one upstream
// provider before markup.
type ProviderUpstreamCost struct {
	Provider string
	// TotalNanos and RangeNanos sum upstream_cost_nanos all-time and since
	// the range start.
	TotalNanos int64
	RangeNanos int64
	// Pending counts requests whose upstream cost is still the provisional
	// ceiling, waiting for the provider's usage log.
	Pending int64
	// Unpriced counts requests that used tokens but recorded no upstream
	// cost, so the totals leave them out.
	Unpriced int64
}

// UpstreamCost sums the pre-markup upstream cost of every token package
// key's usage per provider, all-time and since since.
func (r *TokenKeyRepo) UpstreamCost(ctx context.Context, since time.Time) ([]ProviderUpstreamCost, error) {
	q := r.db.rebind(`SELECT u.provider,
		CAST(COALESCE(SUM(u.upstream_cost_nanos), 0) AS BIGINT),
		CAST(COALESCE(SUM(CASE WHEN u.created_at >= ? THEN u.upstream_cost_nanos ELSE 0 END), 0) AS BIGINT),
		CAST(COALESCE(SUM(CASE WHEN u.reconcile_status = 'pending' THEN 1 ELSE 0 END), 0) AS BIGINT),
		CAST(COALESCE(SUM(CASE WHEN u.upstream_cost_nanos = 0 AND u.prompt_tokens + u.completion_tokens > 0 THEN 1 ELSE 0 END), 0) AS BIGINT)
		FROM usage_records u JOIN token_keys s ON s.key_id = u.api_key_id
		WHERE u.provider <> ''
		GROUP BY u.provider ORDER BY u.provider`)
	rows, err := r.db.sql.QueryContext(ctx, q, formatTime(since))
	if err != nil {
		return nil, fmt.Errorf("store: token upstream cost: %w", err)
	}
	defer rows.Close()
	var out []ProviderUpstreamCost
	for rows.Next() {
		var c ProviderUpstreamCost
		if err := rows.Scan(&c.Provider, &c.TotalNanos, &c.RangeNanos, &c.Pending, &c.Unpriced); err != nil {
			return nil, fmt.Errorf("store: scan token upstream cost: %w", err)
		}
		if c.TotalNanos == 0 && c.Pending == 0 && c.Unpriced == 0 {
			continue
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanTokenKey(scan func(dest ...any) error) (TokenKey, error) {
	var (
		k                         TokenKey
		dek, ct                   string
		expires, created, updated string
		rpm, conc                 sql.NullInt64
		adminDisabled             int
	)
	if err := scan(&k.KeyID, &k.GoogleSub, &k.Name, &dek, &ct, &expires, &rpm, &conc, &created, &updated, &adminDisabled); err != nil {
		return TokenKey{}, err
	}
	k.AdminDisabled = adminDisabled != 0
	k.SealedKey = crypto.Sealed{WrappedDEK: dek, Ciphertext: ct}
	k.RPMLimit, k.ConcurrencyLimit = int64PtrOf(rpm), int64PtrOf(conc)
	k.ExpiresAt = parseTime(expires)
	k.CreatedAt = parseTime(created)
	k.UpdatedAt = parseTime(updated)
	return k, nil
}
