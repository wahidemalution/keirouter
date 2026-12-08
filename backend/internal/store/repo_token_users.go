package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrAdminDisabled is returned when an owner tries to enable a key an admin
// disabled.
var ErrAdminDisabled = errors.New("store: key disabled by an admin")

// SetOwnerDisabled is the owner's disable or enable of a token key. An
// enable is refused with ErrAdminDisabled while admin_disabled is set. The
// enable first takes the token_keys row with a conditional update, the row
// an admin disable writes first, so a concurrent admin disable either sees
// this enable committed and overrides it, or commits first and makes the
// condition fail. The caller drops the auth cache.
func (r *TokenKeyRepo) SetOwnerDisabled(ctx context.Context, keyID string, disabled bool) error {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	cond := ``
	if !disabled {
		cond = ` AND admin_disabled = 0`
	}
	res, err := tx.ExecContext(ctx, r.db.rebind(`UPDATE token_keys SET admin_disabled = admin_disabled WHERE key_id = ?`+cond), keyID)
	if err != nil {
		return fmt.Errorf("store: lock token key: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := r.get(ctx, tx, keyID); err != nil {
			return err
		}
		return ErrAdminDisabled
	}
	res, err = tx.ExecContext(ctx, r.db.rebind(`UPDATE api_keys SET disabled = ? WHERE id = ?`), boolToInt(disabled), keyID)
	if err != nil {
		return fmt.Errorf("store: set api key disabled: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// SwapTokenDiscountPct is SetTokenDiscountPct that also returns the percent
// it replaced, read in the same transaction as the write.
func (r *PortalUserRepo) SwapTokenDiscountPct(ctx context.Context, sub string, pct int) (before int, err error) {
	if pct < 0 || pct > MaxTokenDiscountPct {
		return 0, ErrInvalidDiscount
	}
	return r.swapInt(ctx, "token_discount_pct", sub, pct)
}

// SwapTokenKeyLimit is SetTokenKeyLimit that also returns the limit it
// replaced (0 meaning the default).
func (r *PortalUserRepo) SwapTokenKeyLimit(ctx context.Context, sub string, limit int) (before int, err error) {
	if limit < 0 || limit > MaxTokenKeyLimit {
		return 0, ErrInvalidKeyLimit
	}
	return r.swapInt(ctx, "token_key_limit", sub, limit)
}

// swapInt writes one integer column of a binding and returns its old value.
// The first update takes the row lock, so two concurrent swaps each read the
// value the other left. col is a fixed column name from this package.
func (r *PortalUserRepo) swapInt(ctx context.Context, col, sub string, v int) (int, error) {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, r.db.rebind(`UPDATE portal_users SET updated_at = ? WHERE google_sub = ?`), formatTime(time.Now()), sub)
	if err != nil {
		return 0, fmt.Errorf("store: lock portal user: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	var before int
	if err := tx.QueryRowContext(ctx, r.db.rebind(`SELECT `+col+` FROM portal_users WHERE google_sub = ?`), sub).Scan(&before); err != nil {
		return 0, fmt.Errorf("store: read portal user %s: %w", col, err)
	}
	if _, err := tx.ExecContext(ctx, r.db.rebind(`UPDATE portal_users SET `+col+` = ? WHERE google_sub = ?`), v, sub); err != nil {
		return 0, fmt.Errorf("store: set portal user %s: %w", col, err)
	}
	return before, tx.Commit()
}

// TokenUserSummary is one user who holds token or management keys, as the
// admin users list shows them. Email, TokenKeyLimit and DiscountPct are
// empty or zero when the user has no portal_users row.
type TokenUserSummary struct {
	GoogleSub      string
	Email          string
	TokenKeys      int
	TokenKeyLimit  int
	ActiveKeys     int
	ManagementKeys int
	Spend30dIDR    int64
	DiscountPct    int
}

// tokenUserCols reads a TokenUserSummary for the holder h. Its placeholders
// are, in order: now (active keys), the product, the completed status and
// the spend window start.
const tokenUserCols = `h.google_sub, COALESCE(p.email, ''), COALESCE(p.token_key_limit, 0), COALESCE(p.token_discount_pct, 0),
	(SELECT COUNT(*) FROM token_keys t WHERE t.google_sub = h.google_sub),
	(SELECT COUNT(*) FROM token_keys t JOIN api_keys a ON a.id = t.key_id
		WHERE t.google_sub = h.google_sub AND a.disabled = 0
		AND EXISTS (SELECT 1 FROM token_family_balances b WHERE b.key_id = t.key_id AND b.expires_at > ?)),
	(SELECT COUNT(*) FROM management_keys m WHERE m.google_sub = h.google_sub),
	(SELECT COALESCE(SUM(o.amount_idr), 0) FROM payment_orders o
		WHERE o.google_sub = h.google_sub AND o.product = ? AND o.status = ?
		AND COALESCE(NULLIF(o.paid_at, ''), o.created_at) >= ?)`

const tokenHolders = `(SELECT google_sub FROM token_keys UNION SELECT google_sub FROM management_keys) h
	LEFT JOIN portal_users p ON p.google_sub = h.google_sub`

// tokenSearchable is tokenHolders plus every portal user, so a search finds
// a user who has never bought and the admin can set their discount or key
// limit ahead of the first order.
const tokenSearchable = `(SELECT google_sub FROM token_keys UNION SELECT google_sub FROM management_keys
		UNION SELECT google_sub FROM portal_users) h
	LEFT JOIN portal_users p ON p.google_sub = h.google_sub`

func tokenUserColArgs(now, spendSince time.Time) []any {
	return []any{formatTime(now), ProductToken, string(PaymentCompleted), formatTime(spendSince)}
}

func scanTokenUser(scan func(dest ...any) error) (TokenUserSummary, error) {
	var (
		u                   TokenUserSummary
		keys, active, mgmts int64
	)
	err := scan(&u.GoogleSub, &u.Email, &u.TokenKeyLimit, &u.DiscountPct, &keys, &active, &mgmts, &u.Spend30dIDR)
	u.TokenKeys, u.ActiveKeys, u.ManagementKeys = int(keys), int(active), int(mgmts)
	return u, err
}

// PageTokenUsers returns up to limit users holding at least one token key or
// management key, by email then google sub, skipping offset, with the total
// that match. q, when set, searches every portal user too, keys or not, and
// keeps users whose email, or the display or name
// of one of whose keys, contains it (any case), or whose google sub or key
// id is q. Spend30dIDR sums the user's completed token orders, gateway and
// balance paid, paid at or after spendSince. ActiveKeys counts enabled keys
// with a family balance that expires after now.
func (r *TokenKeyRepo) PageTokenUsers(ctx context.Context, q string, offset, limit int, now, spendSince time.Time) ([]TokenUserSummary, int, error) {
	from, where, whereArgs := tokenHolders, "", []any{}
	if q != "" {
		from = tokenSearchable
		like := "%" + escapeLike(strings.ToLower(q)) + "%"
		where = ` WHERE (LOWER(COALESCE(p.email, '')) LIKE ? ESCAPE '\' OR h.google_sub = ?
			OR EXISTS (SELECT 1 FROM token_keys t JOIN api_keys a ON a.id = t.key_id WHERE t.google_sub = h.google_sub
				AND (LOWER(a.display) LIKE ? ESCAPE '\' OR LOWER(t.name) LIKE ? ESCAPE '\' OR t.key_id = ?))
			OR EXISTS (SELECT 1 FROM management_keys m JOIN api_keys a ON a.id = m.key_id WHERE m.google_sub = h.google_sub
				AND (LOWER(a.display) LIKE ? ESCAPE '\' OR LOWER(m.name) LIKE ? ESCAPE '\' OR m.key_id = ?)))`
		whereArgs = []any{like, q, like, like, q, like, like, q}
	}
	var total int64
	if err := r.db.sql.QueryRowContext(ctx, r.db.rebind(`SELECT COUNT(*) FROM `+from+where), whereArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: count token users: %w", err)
	}
	args := append(tokenUserColArgs(now, spendSince), whereArgs...)
	args = append(args, limit, offset)
	rows, err := r.db.sql.QueryContext(ctx, r.db.rebind(`SELECT `+tokenUserCols+` FROM `+from+where+`
		ORDER BY LOWER(COALESCE(p.email, '')), h.google_sub LIMIT ? OFFSET ?`), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("store: page token users: %w", err)
	}
	defer rows.Close()
	out := []TokenUserSummary{}
	for rows.Next() {
		u, err := scanTokenUser(rows.Scan)
		if err != nil {
			return nil, 0, fmt.Errorf("store: scan token user: %w", err)
		}
		out = append(out, u)
	}
	return out, int(total), rows.Err()
}

// TokenUser returns the summary of one user, holder of keys or not, or
// ErrNotFound when sub has no portal_users row and no token or management
// key.
func (r *TokenKeyRepo) TokenUser(ctx context.Context, sub string, now, spendSince time.Time) (TokenUserSummary, error) {
	from := `(SELECT google_sub FROM token_keys WHERE google_sub = ?
		UNION SELECT google_sub FROM management_keys WHERE google_sub = ?
		UNION SELECT google_sub FROM portal_users WHERE google_sub = ?) h
		LEFT JOIN portal_users p ON p.google_sub = h.google_sub`
	args := append(tokenUserColArgs(now, spendSince), sub, sub, sub)
	row := r.db.sql.QueryRowContext(ctx, r.db.rebind(`SELECT `+tokenUserCols+` FROM `+from), args...)
	u, err := scanTokenUser(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenUserSummary{}, ErrNotFound
	}
	if err != nil {
		return TokenUserSummary{}, fmt.Errorf("store: get token user: %w", err)
	}
	return u, nil
}

// TokenHolderCounts counts the users holding at least one token key, those
// among them with at least one active key (enabled, with a family balance
// that expires after now), those whose keys are all disabled, and the token
// keys.
func (r *TokenKeyRepo) TokenHolderCounts(ctx context.Context, now time.Time) (users, active, disabled, keys int, err error) {
	q := r.db.rebind(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN x.active > 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN x.enabled = 0 THEN 1 ELSE 0 END), 0), COALESCE(SUM(x.keys), 0)
		FROM (SELECT t.google_sub, COUNT(*) AS keys,
				SUM(CASE WHEN a.disabled = 0 THEN 1 ELSE 0 END) AS enabled,
				SUM(CASE WHEN a.disabled = 0 AND EXISTS (
					SELECT 1 FROM token_family_balances b WHERE b.key_id = t.key_id AND b.expires_at > ?
				) THEN 1 ELSE 0 END) AS active
			FROM token_keys t JOIN api_keys a ON a.id = t.key_id
			GROUP BY t.google_sub) x`)
	var u, ac, d, k int64
	if err := r.db.sql.QueryRowContext(ctx, q, formatTime(now)).Scan(&u, &ac, &d, &k); err != nil {
		return 0, 0, 0, 0, fmt.Errorf("store: count token holders: %w", err)
	}
	return int(u), int(ac), int(d), int(k), nil
}
