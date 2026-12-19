package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Sources of the assistant's provider connection.
const (
	UsageSourceOperator = "operator" // the operator's key, shared with the tenant
	UsageSourceTenant   = "tenant"   // the tenant's own key
)

// ProviderUsage is the use of the model provider by one tenant in one month
// (0.8.0): tokens from the provider's answers and the estimated cost in
// micro-euros (operator's prices at the time of each request).
type ProviderUsage struct {
	TenantID     string
	Month        string // YYYY-MM (UTC)
	Source       string
	Requests     int64
	InputTokens  int64
	OutputTokens int64
	CostMicros   int64
	// Notified is the highest notification sent to the operator (0, 80, 100).
	Notified  int
	UpdatedAt time.Time
}

const providerUsageColumns = `tenant_id, month, source, requests, input_tokens, output_tokens, cost_micros, notified, updated_at`

func scanProviderUsage(row interface{ Scan(...any) error }) (ProviderUsage, error) {
	var (
		u  ProviderUsage
		at int64
	)
	err := row.Scan(&u.TenantID, &u.Month, &u.Source, &u.Requests, &u.InputTokens, &u.OutputTokens, &u.CostMicros, &u.Notified, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.UpdatedAt = fromMicros(at)
	return u, err
}

// AddProviderUsage counts one request and returns the new totals of the month.
func (d *DB) AddProviderUsage(ctx context.Context, tenant, month, source string, in, out, costMicros int64, at time.Time) (ProviderUsage, error) {
	var u ProviderUsage
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO assistant_provider_usage (`+providerUsageColumns+`)
			VALUES (?, ?, ?, 1, ?, ?, ?, 0, ?)
			ON CONFLICT (tenant_id, month, source) DO UPDATE SET requests = assistant_provider_usage.requests + 1,
			input_tokens = assistant_provider_usage.input_tokens + excluded.input_tokens,
			output_tokens = assistant_provider_usage.output_tokens + excluded.output_tokens,
			cost_micros = assistant_provider_usage.cost_micros + excluded.cost_micros, updated_at = excluded.updated_at`),
			tenant, month, source, in, out, costMicros, micros(at)); err != nil {
			return err
		}
		var err error
		u, err = scanProviderUsage(tx.QueryRowContext(ctx, d.q(`SELECT `+providerUsageColumns+` FROM assistant_provider_usage
			WHERE tenant_id = ? AND month = ? AND source = ?`), tenant, month, source))
		return err
	})
	return u, err
}

// GetProviderUsage returns the usage of a tenant in a month (zero when none).
func (d *DB) GetProviderUsage(ctx context.Context, tenant, month, source string) (ProviderUsage, error) {
	u, err := scanProviderUsage(d.QueryRowContext(ctx, d.q(`SELECT `+providerUsageColumns+` FROM assistant_provider_usage
		WHERE tenant_id = ? AND month = ? AND source = ?`), tenant, month, source))
	if errors.Is(err, ErrNotFound) {
		return ProviderUsage{TenantID: tenant, Month: month, Source: source}, nil
	}
	return u, err
}

// ListProviderUsage returns the usage of every tenant in a month.
func (d *DB) ListProviderUsage(ctx context.Context, month string) ([]ProviderUsage, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+providerUsageColumns+` FROM assistant_provider_usage WHERE month = ?
		ORDER BY tenant_id, source`), month)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ProviderUsage
	for rows.Next() {
		u, err := scanProviderUsage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// MarkProviderUsageNotified records that the notification of level (80 or
// 100) was sent; false when it was sent before.
func (d *DB) MarkProviderUsageNotified(ctx context.Context, tenant, month, source string, level int) (bool, error) {
	res, err := d.ExecContext(ctx, d.q(`UPDATE assistant_provider_usage SET notified = ?
		WHERE tenant_id = ? AND month = ? AND source = ? AND notified < ?`), level, tenant, month, source, level)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
