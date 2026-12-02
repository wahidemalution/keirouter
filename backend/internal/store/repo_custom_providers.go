package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// CustomProviderRepo persists user-defined provider instances and the custom
// models attached to any provider (custom or built-in).
type CustomProviderRepo struct{ db *DB }

// CustomProviders returns the custom provider repository.
func (db *DB) CustomProviders() *CustomProviderRepo { return &CustomProviderRepo{db: db} }

// CustomProvider is a user-defined provider instance built on an OpenAI- or
// Anthropic-compatible dialect. Each instance has a unique id so multiple
// endpoints of the same base type stay isolated.
type CustomProvider struct {
	ID          string
	TenantID    string
	DisplayName string
	Alias       string
	Dialect     string
	BaseURL     string
	// Cost lookup: reconcile bills from the provider's own usage log.
	// CostLookup is "" (off) or "subrouter". CostLookupToken holds the
	// system access token sealed with the vault sealer. CostLookupStatus is
	// the sweeper's last outcome, shown in the editor.
	CostLookup          string
	CostLookupBaseURL   string
	CostLookupUserID    string
	CostLookupToken     string
	CostLookupTokenName string
	CostLookupStatus    string
	// BalanceCurrency is the currency the provider's balance and usage log
	// are kept in: "USD" (default) or "CNY". On a CNY provider, chain step
	// static prices are entered in CNY and converted with EffectiveCNYRate.
	BalanceCurrency string
	// CNYRate is the stored CNY per USD rate fetched from the provider;
	// 0 = never fetched. CNYRateOverride, when set, replaces it.
	CNYRate              float64
	CNYRateFetchedAt     *time.Time
	CNYRateBufferPercent float64
	CNYRateOverride      *float64
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// CostLookupSubrouter is the only supported CustomProvider.CostLookup kind.
const CostLookupSubrouter = "subrouter"

// BalanceCNY marks a custom provider whose balance is kept in CNY.
const BalanceCNY = "CNY"

// EffectiveCNYRate is the CNY per USD rate prices and costs are converted
// with: the override, else the fetched rate, lowered by the buffer so a
// weaker yuan still leaves the operator covered. 0 when the provider is not
// a CNY provider or has no rate yet.
func (p CustomProvider) EffectiveCNYRate() float64 {
	if p.BalanceCurrency != BalanceCNY {
		return 0
	}
	rate := p.CNYRate
	if p.CNYRateOverride != nil && *p.CNYRateOverride > 0 {
		rate = *p.CNYRateOverride
	}
	if rate <= 0 {
		return 0
	}
	return rate * (1 - p.CNYRateBufferPercent/100)
}

// CustomModel is a user-registered model on a provider (custom or built-in).
type CustomModel struct {
	ID            string
	TenantID      string
	ProviderID    string
	ModelID       string
	DisplayName   string
	Kind          string
	ContextWindow int
	InputPerM     float64
	OutputPerM    float64
	Source        string // "manual" (user-entered) | "imported" (from /models)
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

const customProviderColumns = `id, tenant_id, display_name, alias, dialect, base_url,
	cost_lookup, cost_lookup_base_url, cost_lookup_user_id, cost_lookup_token, cost_lookup_token_name, cost_lookup_status,
	balance_currency, cny_rate, cny_rate_fetched_at, cny_rate_buffer_percent, cny_rate_override,
	created_at, updated_at`

// ListProviders returns all custom provider instances for a tenant.
func (r *CustomProviderRepo) ListProviders(ctx context.Context, tenantID string) ([]CustomProvider, error) {
	q := r.db.rebind(`SELECT ` + customProviderColumns + ` FROM custom_providers WHERE tenant_id = ? ORDER BY display_name`)
	rows, err := r.db.sql.QueryContext(ctx, q, tenantID)
	if err != nil {
		return nil, fmt.Errorf("store: list custom providers: %w", err)
	}
	defer rows.Close()

	var out []CustomProvider
	for rows.Next() {
		p, err := scanCustomProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetProvider returns one custom provider by id.
func (r *CustomProviderRepo) GetProvider(ctx context.Context, id string) (CustomProvider, error) {
	q := r.db.rebind(`SELECT ` + customProviderColumns + ` FROM custom_providers WHERE id = ?`)
	p, err := scanCustomProvider(r.db.sql.QueryRowContext(ctx, q, id))
	if errors.Is(err, sql.ErrNoRows) {
		return CustomProvider{}, ErrNotFound
	}
	if err != nil {
		return CustomProvider{}, fmt.Errorf("store: get custom provider: %w", err)
	}
	return p, nil
}

// CreateProvider inserts a new custom provider instance.
func (r *CustomProviderRepo) CreateProvider(ctx context.Context, p CustomProvider) error {
	now := formatTime(time.Now())
	q := r.db.rebind(`INSERT INTO custom_providers (` + customProviderColumns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	_, err := r.db.sql.ExecContext(ctx, q,
		p.ID, p.TenantID, p.DisplayName, p.Alias, p.Dialect, p.BaseURL,
		p.CostLookup, p.CostLookupBaseURL, p.CostLookupUserID, p.CostLookupToken, p.CostLookupTokenName, p.CostLookupStatus,
		balanceCurrency(p.BalanceCurrency), p.CNYRate, nullableTimeText(p.CNYRateFetchedAt), p.CNYRateBufferPercent, nullableFloat(p.CNYRateOverride),
		now, now)
	if err != nil {
		return fmt.Errorf("store: create custom provider: %w", err)
	}
	return nil
}

// UpdateProvider updates the mutable fields of a custom provider.
func (r *CustomProviderRepo) UpdateProvider(ctx context.Context, p CustomProvider) error {
	q := r.db.rebind(`UPDATE custom_providers
		SET display_name = ?, alias = ?, base_url = ?,
		cost_lookup = ?, cost_lookup_base_url = ?, cost_lookup_user_id = ?, cost_lookup_token = ?,
		cost_lookup_token_name = ?, cost_lookup_status = ?,
		balance_currency = ?, cny_rate_buffer_percent = ?, cny_rate_override = ?, updated_at = ?
		WHERE id = ?`)
	res, err := r.db.sql.ExecContext(ctx, q,
		p.DisplayName, p.Alias, p.BaseURL,
		p.CostLookup, p.CostLookupBaseURL, p.CostLookupUserID, p.CostLookupToken,
		p.CostLookupTokenName, p.CostLookupStatus,
		balanceCurrency(p.BalanceCurrency), p.CNYRateBufferPercent, nullableFloat(p.CNYRateOverride), formatTime(time.Now()), p.ID)
	if err != nil {
		return fmt.Errorf("store: update custom provider: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateCNYRate stores a freshly fetched CNY rate without touching
// updated_at, which marks operator edits to the settings.
func (r *CustomProviderRepo) UpdateCNYRate(ctx context.Context, id string, rate float64, fetchedAt time.Time) error {
	q := r.db.rebind(`UPDATE custom_providers SET cny_rate = ?, cny_rate_fetched_at = ? WHERE id = ?`)
	if _, err := r.db.sql.ExecContext(ctx, q, rate, formatTime(fetchedAt), id); err != nil {
		return fmt.Errorf("store: update cny rate: %w", err)
	}
	return nil
}

func balanceCurrency(c string) string {
	if c == BalanceCNY {
		return BalanceCNY
	}
	return "USD"
}

func nullableTimeText(t *time.Time) any {
	if t == nil {
		return nil
	}
	return formatTime(*t)
}

// UpdateCostLookupStatus records the sweeper's last outcome without touching
// updated_at, which marks operator edits to the settings.
func (r *CustomProviderRepo) UpdateCostLookupStatus(ctx context.Context, id, status string) error {
	q := r.db.rebind(`UPDATE custom_providers SET cost_lookup_status = ? WHERE id = ?`)
	if _, err := r.db.sql.ExecContext(ctx, q, status, id); err != nil {
		return fmt.Errorf("store: update cost lookup status: %w", err)
	}
	return nil
}

// DeleteProvider removes a custom provider and all of its custom models.
func (r *CustomProviderRepo) DeleteProvider(ctx context.Context, id string) error {
	tx, err := r.db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, r.db.rebind(`DELETE FROM custom_models WHERE provider_id = ?`), id); err != nil {
		return fmt.Errorf("store: delete custom provider models: %w", err)
	}
	res, err := tx.ExecContext(ctx, r.db.rebind(`DELETE FROM custom_providers WHERE id = ?`), id)
	if err != nil {
		return fmt.Errorf("store: delete custom provider: %w", err)
	}
	// Explicit not-found signal so callers can map it to a404 without a
	// separate existence probe (which would race with concurrent deletes).
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

const customModelColumns = `id, tenant_id, provider_id, model_id, display_name, kind, context_window, input_per_m, output_per_m, source, created_at, updated_at`

// ListModels returns all custom models for a tenant.
func (r *CustomProviderRepo) ListModels(ctx context.Context, tenantID string) ([]CustomModel, error) {
	q := r.db.rebind(`SELECT ` + customModelColumns + ` FROM custom_models WHERE tenant_id = ? ORDER BY provider_id, model_id`)
	rows, err := r.db.sql.QueryContext(ctx, q, tenantID)
	if err != nil {
		return nil, fmt.Errorf("store: list custom models: %w", err)
	}
	defer rows.Close()

	var out []CustomModel
	for rows.Next() {
		m, err := scanCustomModel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListModelsByProvider returns custom models attached to a provider id.
func (r *CustomProviderRepo) ListModelsByProvider(ctx context.Context, providerID string) ([]CustomModel, error) {
	q := r.db.rebind(`SELECT ` + customModelColumns + ` FROM custom_models WHERE provider_id = ? ORDER BY model_id`)
	rows, err := r.db.sql.QueryContext(ctx, q, providerID)
	if err != nil {
		return nil, fmt.Errorf("store: list custom models by provider: %w", err)
	}
	defer rows.Close()

	var out []CustomModel
	for rows.Next() {
		m, err := scanCustomModel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListManualModelsByProvider returns only user-entered custom models (source =
// "manual") for a provider. Imported models from /models are excluded — they
// surface in the Available Models catalog, not the editable Custom Models list.
func (r *CustomProviderRepo) ListManualModelsByProvider(ctx context.Context, providerID string) ([]CustomModel, error) {
	q := r.db.rebind(`SELECT ` + customModelColumns + ` FROM custom_models
		WHERE provider_id = ? AND (source = 'manual' OR source = '')
		ORDER BY model_id`)
	rows, err := r.db.sql.QueryContext(ctx, q, providerID)
	if err != nil {
		return nil, fmt.Errorf("store: list manual custom models by provider: %w", err)
	}
	defer rows.Close()

	var out []CustomModel
	for rows.Next() {
		m, err := scanCustomModel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreateModel inserts a custom model.
func (r *CustomProviderRepo) CreateModel(ctx context.Context, m CustomModel) error {
	now := formatTime(time.Now())
	source := m.Source
	if source == "" {
		source = "manual"
	}
	q := r.db.rebind(`INSERT INTO custom_models (` + customModelColumns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	_, err := r.db.sql.ExecContext(ctx, q,
		m.ID, m.TenantID, m.ProviderID, m.ModelID, m.DisplayName, m.Kind,
		m.ContextWindow, m.InputPerM, m.OutputPerM, source, now, now)
	if err != nil {
		return fmt.Errorf("store: create custom model: %w", err)
	}
	return nil
}

// UpdateModel updates a custom model's mutable fields.
func (r *CustomProviderRepo) UpdateModel(ctx context.Context, m CustomModel) error {
	q := r.db.rebind(`UPDATE custom_models
		SET model_id = ?, display_name = ?, kind = ?, context_window = ?, input_per_m = ?, output_per_m = ?, updated_at = ?
		WHERE id = ?`)
	res, err := r.db.sql.ExecContext(ctx, q,
		m.ModelID, m.DisplayName, m.Kind, m.ContextWindow, m.InputPerM, m.OutputPerM,
		formatTime(time.Now()), m.ID)
	if err != nil {
		return fmt.Errorf("store: update custom model: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetModel returns one custom model by id.
func (r *CustomProviderRepo) GetModel(ctx context.Context, id string) (CustomModel, error) {
	q := r.db.rebind(`SELECT ` + customModelColumns + ` FROM custom_models WHERE id = ?`)
	m, err := scanCustomModel(r.db.sql.QueryRowContext(ctx, q, id))
	if errors.Is(err, sql.ErrNoRows) {
		return CustomModel{}, ErrNotFound
	}
	if err != nil {
		return CustomModel{}, fmt.Errorf("store: get custom model: %w", err)
	}
	return m, nil
}

// DeleteModel removes a custom model by id.
func (r *CustomProviderRepo) DeleteModel(ctx context.Context, id string) error {
	q := r.db.rebind(`DELETE FROM custom_models WHERE id = ?`)
	res, err := r.db.sql.ExecContext(ctx, q, id)
	if err != nil {
		return fmt.Errorf("store: delete custom model: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// scanner abstracts *sql.Row and *sql.Rows for shared scan helpers.
type scanner interface {
	Scan(dest ...any) error
}

func scanCustomProvider(s scanner) (CustomProvider, error) {
	var p CustomProvider
	var created, updated string
	var fetchedAt sql.NullString
	var override sql.NullFloat64
	if err := s.Scan(&p.ID, &p.TenantID, &p.DisplayName, &p.Alias, &p.Dialect, &p.BaseURL,
		&p.CostLookup, &p.CostLookupBaseURL, &p.CostLookupUserID, &p.CostLookupToken, &p.CostLookupTokenName, &p.CostLookupStatus,
		&p.BalanceCurrency, &p.CNYRate, &fetchedAt, &p.CNYRateBufferPercent, &override,
		&created, &updated); err != nil {
		return CustomProvider{}, err
	}
	if fetchedAt.Valid && fetchedAt.String != "" {
		ts := parseTime(fetchedAt.String)
		p.CNYRateFetchedAt = &ts
	}
	p.CNYRateOverride = floatPtr(override)
	p.CreatedAt = parseTime(created)
	p.UpdatedAt = parseTime(updated)
	return p, nil
}

func scanCustomModel(s scanner) (CustomModel, error) {
	var m CustomModel
	var created, updated string
	if err := s.Scan(&m.ID, &m.TenantID, &m.ProviderID, &m.ModelID, &m.DisplayName, &m.Kind,
		&m.ContextWindow, &m.InputPerM, &m.OutputPerM, &m.Source, &created, &updated); err != nil {
		return CustomModel{}, err
	}
	m.CreatedAt = parseTime(created)
	m.UpdatedAt = parseTime(updated)
	return m, nil
}
