package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PaymentOrderRepo persists payment-gateway orders.
type PaymentOrderRepo struct{ db *DB }

// PaymentOrders returns the payment order repository.
func (db *DB) PaymentOrders() *PaymentOrderRepo { return &PaymentOrderRepo{db: db} }

const paymentOrderCols = `id, tenant_id, key_id, google_sub, amount_idr, credit_micros,
	fx_rate_micros, status, provider, provider_payment_id, payment_link_url,
	idempotency_key, actor, reason, created_at, updated_at, paid_at, expires_at,
	product, hosting_instance_id, terms_version, terms_accepted_at,
	coupon_id, coupon_code, base_amount_idr, bonus_days, token_package_id,
	token_kind, token_amount, token_days, token_rpm_limit, token_concurrency_limit, token_family_id,
	source, pay_method, discount_pct, balance_micros, token_key_id, token_key_name, token_new_key`

// Create inserts a payment order.
func (r *PaymentOrderRepo) Create(ctx context.Context, o PaymentOrder) error {
	return r.insert(ctx, r.db.sql, o)
}

// CreateOnTx inserts a payment order within a transaction.
func (r *PaymentOrderRepo) CreateOnTx(ctx context.Context, tx *sql.Tx, o PaymentOrder) error {
	return r.insert(ctx, tx, o)
}

func (r *PaymentOrderRepo) insert(ctx context.Context, ex sqlExec, o PaymentOrder) error {
	product := o.Product
	if product == "" {
		product = ProductCredit
	}
	source := o.Source
	if source == "" {
		source = OrderSourcePortal
	}
	payMethod := o.PayMethod
	if payMethod == "" {
		payMethod = PayMethodGateway
	}
	if source != OrderSourcePortal && source != OrderSourceAPI {
		return fmt.Errorf("store: payment order source %q is not portal or api", source)
	}
	if payMethod != PayMethodGateway && payMethod != PayMethodBalance {
		return fmt.Errorf("store: payment order pay method %q is not gateway or balance", payMethod)
	}
	q := r.db.rebind(`INSERT INTO payment_orders (` + paymentOrderCols + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?)`)
	_, err := ex.ExecContext(ctx, q,
		o.ID, o.TenantID, o.KeyID, o.GoogleSub, o.AmountIDR, o.CreditMicros,
		o.FxRateMicros, string(o.Status), o.Provider, o.ProviderPaymentID,
		o.PaymentLinkURL, o.IdempotencyKey, o.Actor, o.Reason,
		formatTime(o.CreatedAt), formatTime(o.UpdatedAt), o.PaidAt, o.ExpiresAt,
		product, o.HostingInstanceID, o.TermsVersion, o.TermsAcceptedAt,
		o.CouponID, o.CouponCode, o.BaseAmountIDR, o.BonusDays, o.TokenPackageID,
		o.TokenKind, o.TokenAmount, o.TokenDays, nullInt64Ptr(o.TokenRPMLimit), nullInt64Ptr(o.TokenConcurrencyLimit), nullString(o.TokenFamilyID),
		source, payMethod, o.DiscountPct, o.BalanceMicros, o.TokenKeyID, o.TokenKeyName, boolToInt(o.TokenNewKey))
	if err != nil {
		return fmt.Errorf("store: create payment order: %w", err)
	}
	return nil
}

// Get returns one order by id.
func (r *PaymentOrderRepo) Get(ctx context.Context, id string) (PaymentOrder, error) {
	q := r.db.rebind(`SELECT ` + paymentOrderCols + ` FROM payment_orders WHERE id = ?`)
	o, err := scanPaymentOrder(r.db.sql.QueryRowContext(ctx, q, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return PaymentOrder{}, ErrNotFound
	}
	return o, err
}

// GetByProviderPaymentID returns the order matching a gateway payment id.
func (r *PaymentOrderRepo) GetByProviderPaymentID(ctx context.Context, provider, id string) (PaymentOrder, error) {
	q := r.db.rebind(`SELECT ` + paymentOrderCols + ` FROM payment_orders WHERE provider = ? AND provider_payment_id = ?`)
	o, err := scanPaymentOrder(r.db.sql.QueryRowContext(ctx, q, provider, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return PaymentOrder{}, ErrNotFound
	}
	return o, err
}

// GetByIdempotencyKey returns the order matching a client idempotency key.
func (r *PaymentOrderRepo) GetByIdempotencyKey(ctx context.Context, idem string) (PaymentOrder, error) {
	q := r.db.rebind(`SELECT ` + paymentOrderCols + ` FROM payment_orders WHERE idempotency_key = ?`)
	o, err := scanPaymentOrder(r.db.sql.QueryRowContext(ctx, q, idem).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return PaymentOrder{}, ErrNotFound
	}
	return o, err
}

// ListByKey returns a key's orders, newest first.
func (r *PaymentOrderRepo) ListByKey(ctx context.Context, keyID string) ([]PaymentOrder, error) {
	q := r.db.rebind(`SELECT ` + paymentOrderCols + ` FROM payment_orders WHERE key_id = ? ORDER BY created_at DESC, id DESC`)
	return r.queryList(ctx, q, keyID)
}

// ListAll returns every order, newest first.
func (r *PaymentOrderRepo) ListAll(ctx context.Context) ([]PaymentOrder, error) {
	q := r.db.rebind(`SELECT ` + paymentOrderCols + ` FROM payment_orders ORDER BY created_at DESC, id DESC`)
	return r.queryList(ctx, q)
}

// ListByProduct returns every order of one product, newest first.
func (r *PaymentOrderRepo) ListByProduct(ctx context.Context, product string) ([]PaymentOrder, error) {
	q := r.db.rebind(`SELECT ` + paymentOrderCols + ` FROM payment_orders WHERE product = ? ORDER BY created_at DESC, id DESC`)
	return r.queryList(ctx, q, product)
}

// ListByStatus returns orders in a given status, newest first.
func (r *PaymentOrderRepo) ListByStatus(ctx context.Context, status PaymentOrderStatus) ([]PaymentOrder, error) {
	q := r.db.rebind(`SELECT ` + paymentOrderCols + ` FROM payment_orders WHERE status = ? ORDER BY created_at DESC, id DESC`)
	return r.queryList(ctx, q, string(status))
}

// TransitionOnTx conditionally moves an order from one status to another and
// returns whether the transition applied (RowsAffected == 1). Callers use the
// false return to detect an already-handled order and avoid double-crediting.
func (r *PaymentOrderRepo) TransitionOnTx(ctx context.Context, tx *sql.Tx, id string, from, to PaymentOrderStatus, actor, reason, paidAt string) (bool, error) {
	return r.TransitionFromOnTx(ctx, tx, id, []PaymentOrderStatus{from}, to, actor, reason, paidAt)
}

// TransitionFromOnTx is TransitionOnTx accepting any of several current
// statuses.
func (r *PaymentOrderRepo) TransitionFromOnTx(ctx context.Context, tx *sql.Tx, id string, from []PaymentOrderStatus, to PaymentOrderStatus, actor, reason, paidAt string) (bool, error) {
	if len(from) == 0 {
		return false, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(from)), ", ")
	q := r.db.rebind(`UPDATE payment_orders SET status = ?, actor = ?, reason = ?, paid_at = ?, updated_at = ?
		WHERE id = ? AND status IN (` + marks + `)`)
	args := []any{string(to), actor, reason, paidAt, formatTime(time.Now()), id}
	for _, f := range from {
		args = append(args, string(f))
	}
	res, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return false, fmt.Errorf("store: transition payment order: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: transition payment order rows affected: %w", err)
	}
	return n == 1, nil
}

// SetTokenKeyIDOnTx records the token key a token order was applied to,
// within a transaction. An order that already names a key keeps it.
func (r *PaymentOrderRepo) SetTokenKeyIDOnTx(ctx context.Context, tx *sql.Tx, id, keyID string) error {
	q := r.db.rebind(`UPDATE payment_orders SET token_key_id = ?, updated_at = ? WHERE id = ? AND token_key_id = ''`)
	if _, err := tx.ExecContext(ctx, q, keyID, formatTime(time.Now()), id); err != nil {
		return fmt.Errorf("store: set payment order token key: %w", err)
	}
	return nil
}

// ExpireHostingCheckouts marks pending hosting orders created before cutoff
// as expired, so the portal stops offering their payment links. A payment
// that still arrives later settles them as a late payment. It returns the
// expired order ids.
func (r *PaymentOrderRepo) ExpireHostingCheckouts(ctx context.Context, cutoff time.Time) ([]string, error) {
	q := r.db.rebind(`SELECT id FROM payment_orders WHERE product = ? AND status = ? AND created_at < ?`)
	rows, err := r.db.sql.QueryContext(ctx, q, ProductHosting, string(PaymentPending), formatTime(cutoff))
	if err != nil {
		return nil, fmt.Errorf("store: list stale hosting checkouts: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ids))
	upd := r.db.rebind(`UPDATE payment_orders SET status = ?, actor = ?, reason = ?, updated_at = ?
		WHERE id = ? AND status = ?`)
	for _, id := range ids {
		res, err := r.db.sql.ExecContext(ctx, upd, string(PaymentExpired), "system", "checkout window ended",
			formatTime(time.Now()), id, string(PaymentPending))
		if err != nil {
			return out, fmt.Errorf("store: expire hosting checkout: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 1 {
			out = append(out, id)
		}
	}
	return out, nil
}

// SumCompletedCreditByKey sums credit_micros across completed/manual orders for
// a key. Used when re-basing a portal plan so paid balance is preserved.
func (r *PaymentOrderRepo) SumCompletedCreditByKey(ctx context.Context, keyID string) (int64, error) {
	q := r.db.rebind(`SELECT COALESCE(SUM(credit_micros), 0) FROM payment_orders
		WHERE key_id = ? AND product = ? AND status IN (?, ?)`)
	var sum int64
	if err := r.db.sql.QueryRowContext(ctx, q, keyID, ProductCredit, string(PaymentCompleted), string(PaymentManual)).Scan(&sum); err != nil {
		return 0, fmt.Errorf("store: sum payment credit: %w", err)
	}
	return sum, nil
}

// SumBalancePaidByKey sums balance_micros across completed token orders paid
// from the key's PAYG balance. Each such purchase lowered the key's limit, so
// a plan re-base must take it off again.
func (r *PaymentOrderRepo) SumBalancePaidByKey(ctx context.Context, keyID string) (int64, error) {
	q := r.db.rebind(`SELECT COALESCE(SUM(balance_micros), 0) FROM payment_orders
		WHERE key_id = ? AND product = ? AND pay_method = ? AND status = ?`)
	var sum int64
	if err := r.db.sql.QueryRowContext(ctx, q, keyID, ProductToken, PayMethodBalance, string(PaymentCompleted)).Scan(&sum); err != nil {
		return 0, fmt.Errorf("store: sum balance-paid token orders: %w", err)
	}
	return sum, nil
}

func (r *PaymentOrderRepo) queryList(ctx context.Context, q string, args ...any) ([]PaymentOrder, error) {
	rows, err := r.db.sql.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list payment orders: %w", err)
	}
	defer rows.Close()
	var out []PaymentOrder
	for rows.Next() {
		o, err := scanPaymentOrder(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func scanPaymentOrder(scan func(dest ...any) error) (PaymentOrder, error) {
	var (
		o                PaymentOrder
		status           string
		created, updated string
		tokenRPM         sql.NullInt64
		tokenConc        sql.NullInt64
		tokenFamily      sql.NullString
		newKey           int64
	)
	err := scan(&o.ID, &o.TenantID, &o.KeyID, &o.GoogleSub, &o.AmountIDR, &o.CreditMicros,
		&o.FxRateMicros, &status, &o.Provider, &o.ProviderPaymentID, &o.PaymentLinkURL,
		&o.IdempotencyKey, &o.Actor, &o.Reason, &created, &updated, &o.PaidAt, &o.ExpiresAt,
		&o.Product, &o.HostingInstanceID, &o.TermsVersion, &o.TermsAcceptedAt,
		&o.CouponID, &o.CouponCode, &o.BaseAmountIDR, &o.BonusDays, &o.TokenPackageID,
		&o.TokenKind, &o.TokenAmount, &o.TokenDays, &tokenRPM, &tokenConc, &tokenFamily,
		&o.Source, &o.PayMethod, &o.DiscountPct, &o.BalanceMicros, &o.TokenKeyID, &o.TokenKeyName, &newKey)
	if err != nil {
		return PaymentOrder{}, err
	}
	o.TokenRPMLimit, o.TokenConcurrencyLimit = int64PtrOf(tokenRPM), int64PtrOf(tokenConc)
	o.TokenFamilyID = tokenFamily.String
	o.TokenNewKey = newKey != 0
	o.Status = PaymentOrderStatus(status)
	o.CreatedAt = parseTime(created)
	o.UpdatedAt = parseTime(updated)
	return o, nil
}

// PaidOrderTotals aggregates settled orders.
type PaidOrderTotals struct{ Count, AmountIDR, CreditMicros int64 }

// PaidTotalsSince totals completed and manual credit top-ups paid at or after
// since. Hosting orders are left out: they buy a service, not credit. Orders
// with an empty paid_at fall back to created_at.
func (r *PaymentOrderRepo) PaidTotalsSince(ctx context.Context, since time.Time) (PaidOrderTotals, error) {
	return r.PaidTotalsBetween(ctx, since, time.Time{})
}

// PaidTotalsBetween is PaidTotalsSince limited to orders paid before until.
// A zero until means no upper bound.
func (r *PaymentOrderRepo) PaidTotalsBetween(ctx context.Context, since, until time.Time) (PaidOrderTotals, error) {
	return r.paidTotals(ctx, ProductCredit, "", since, until)
}

// PaidTokenTotalsBetween is PaidTotalsBetween for token package orders paid
// through the payment gateway; orders paid from a balance are left out.
// CreditMicros is always zero for them.
func (r *PaymentOrderRepo) PaidTokenTotalsBetween(ctx context.Context, since, until time.Time) (PaidOrderTotals, error) {
	return r.paidTotals(ctx, ProductToken, " AND pay_method <> '"+PayMethodBalance+"'", since, until)
}

// BalanceTokenTotalsBetween totals token package orders paid from a PAYG
// balance in [since, until). That money came in earlier as credit top-ups,
// so it is reported apart from token cash.
func (r *PaymentOrderRepo) BalanceTokenTotalsBetween(ctx context.Context, since, until time.Time) (PaidOrderTotals, error) {
	return r.paidTotals(ctx, ProductToken, " AND pay_method = '"+PayMethodBalance+"'", since, until)
}

func (r *PaymentOrderRepo) paidTotals(ctx context.Context, product, where string, since, until time.Time) (PaidOrderTotals, error) {
	args := []any{product, string(PaymentCompleted), string(PaymentManual), formatTime(since)}
	if !until.IsZero() {
		where += " AND COALESCE(NULLIF(paid_at, ''), created_at) < ?"
		args = append(args, formatTime(until))
	}
	q := r.db.rebind(`SELECT COUNT(*), COALESCE(SUM(amount_idr), 0), COALESCE(SUM(credit_micros), 0)
		FROM payment_orders
		WHERE product = ? AND status IN (?, ?) AND COALESCE(NULLIF(paid_at, ''), created_at) >= ?` + where)
	var t PaidOrderTotals
	if err := r.db.sql.QueryRowContext(ctx, q, args...).
		Scan(&t.Count, &t.AmountIDR, &t.CreditMicros); err != nil {
		return PaidOrderTotals{}, fmt.Errorf("store: paid totals: %w", err)
	}
	return t, nil
}

// KeyPaidTotals is one API key's settled top-ups.
type KeyPaidTotals struct {
	KeyID string
	PaidOrderTotals
}

// PaidTotalsByKeySince is PaidTotalsSince grouped by the credited key.
func (r *PaymentOrderRepo) PaidTotalsByKeySince(ctx context.Context, since time.Time) ([]KeyPaidTotals, error) {
	q := r.db.rebind(`SELECT key_id, COUNT(*), COALESCE(SUM(amount_idr), 0), COALESCE(SUM(credit_micros), 0)
		FROM payment_orders
		WHERE product = ? AND status IN (?, ?) AND COALESCE(NULLIF(paid_at, ''), created_at) >= ?
		GROUP BY key_id`)
	rows, err := r.db.sql.QueryContext(ctx, q, ProductCredit, string(PaymentCompleted), string(PaymentManual), formatTime(since))
	if err != nil {
		return nil, fmt.Errorf("store: paid totals by key: %w", err)
	}
	defer rows.Close()
	var out []KeyPaidTotals
	for rows.Next() {
		var k KeyPaidTotals
		if err := rows.Scan(&k.KeyID, &k.Count, &k.AmountIDR, &k.CreditMicros); err != nil {
			return nil, fmt.Errorf("store: paid totals by key scan: %w", err)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// ListTokenOrdersBySub returns a portal user's token package orders, newest
// first.
func (r *PaymentOrderRepo) ListTokenOrdersBySub(ctx context.Context, googleSub string) ([]PaymentOrder, error) {
	q := r.db.rebind(`SELECT ` + paymentOrderCols + ` FROM payment_orders WHERE product = ? AND google_sub = ? ORDER BY created_at DESC, id DESC`)
	return r.queryList(ctx, q, ProductToken, googleSub)
}

// PageCursor is a position in a newest-first list: the stored created_at
// and the id of the last row of the previous page. The zero value starts at
// the newest row.
type PageCursor struct {
	CreatedAt string
	ID        string
}

// PageTokenOrdersBySub returns up to limit of a portal user's token package
// orders, newest first, starting after the position after. next is the
// position of the last order returned when more follow, else nil.
func (r *PaymentOrderRepo) PageTokenOrdersBySub(ctx context.Context, googleSub string, after PageCursor, limit int) (orders []PaymentOrder, next *PageCursor, err error) {
	where := `product = ? AND google_sub = ?`
	args := []any{ProductToken, googleSub}
	if after.ID != "" {
		where += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, after.CreatedAt, after.CreatedAt, after.ID)
	}
	q := r.db.rebind(`SELECT ` + paymentOrderCols + `, created_at FROM payment_orders WHERE ` + where +
		` ORDER BY created_at DESC, id DESC LIMIT ?`)
	rows, err := r.db.sql.QueryContext(ctx, q, append(args, limit+1)...)
	if err != nil {
		return nil, nil, fmt.Errorf("store: page token orders: %w", err)
	}
	defer rows.Close()
	var raw []string
	for rows.Next() {
		var createdRaw string
		o, err := scanPaymentOrder(func(dest ...any) error { return rows.Scan(append(dest, &createdRaw)...) })
		if err != nil {
			return nil, nil, err
		}
		orders = append(orders, o)
		raw = append(raw, createdRaw)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(orders) > limit {
		orders = orders[:limit]
		next = &PageCursor{CreatedAt: raw[limit-1], ID: orders[limit-1].ID}
	}
	return orders, next, nil
}
