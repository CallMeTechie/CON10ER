package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// MaintenanceWindow is a recurring period in which approved plans of the
// assistant may run.
type MaintenanceWindow struct {
	ID          string
	Name        string
	StartMinute int
	EndMinute   int
	Weekdays    int
	WeekOfMonth int
	// Labels are "key=value" pairs an environment must all carry; empty
	// means every environment.
	Labels    []string
	Enabled   bool
	CreatedBy string
	CreatedAt time.Time
	UpdatedBy string
	UpdatedAt time.Time
}

const windowColumns = `id, name, start_minute, end_minute, weekdays, week_of_month, labels, enabled, created_by, created_at,
	updated_by, updated_at`

func scanWindow(row interface{ Scan(...any) error }) (MaintenanceWindow, error) {
	var (
		w       MaintenanceWindow
		labels  string
		cr, upd int64
	)
	err := row.Scan(&w.ID, &w.Name, &w.StartMinute, &w.EndMinute, &w.Weekdays, &w.WeekOfMonth, &labels, &w.Enabled,
		&w.CreatedBy, &cr, &w.UpdatedBy, &upd)
	if errors.Is(err, sql.ErrNoRows) {
		return w, ErrNotFound
	}
	if err != nil {
		return w, err
	}
	_ = json.Unmarshal([]byte(labels), &w.Labels)
	if w.Labels == nil {
		w.Labels = []string{}
	}
	w.CreatedAt, w.UpdatedAt = fromMicros(cr), fromMicros(upd)
	return w, nil
}

func labelsJSON(l []string) string {
	if l == nil {
		l = []string{}
	}
	b, _ := json.Marshal(l)
	return string(b)
}

// ListMaintenanceWindows returns the windows of the tenant of ctx (0.6.0:
// windows belong to a tenant; unscoped: every tenant) ordered by start and name.
func (d *DB) ListMaintenanceWindows(ctx context.Context) ([]MaintenanceWindow, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+windowColumns+` FROM maintenance_windows WHERE 1 = 1`+cond+
		` ORDER BY start_minute, name`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []MaintenanceWindow{}
	for rows.Next() {
		w, err := scanWindow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetMaintenanceWindow returns one window.
func (d *DB) GetMaintenanceWindow(ctx context.Context, id string) (MaintenanceWindow, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanWindow(d.QueryRowContext(ctx, d.q(`SELECT `+windowColumns+` FROM maintenance_windows WHERE id = ?`+cond),
		append([]any{id}, args...)...))
}

// CreateMaintenanceWindow stores a new window; a duplicate name returns
// ErrConflict.
func (d *DB) CreateMaintenanceWindow(ctx context.Context, w MaintenanceWindow) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO maintenance_windows (`+windowColumns+`, tenant_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`), w.ID, w.Name, w.StartMinute, w.EndMinute, w.Weekdays, w.WeekOfMonth,
		labelsJSON(w.Labels), w.Enabled, w.CreatedBy, micros(w.CreatedAt), w.UpdatedBy, micros(w.UpdatedAt), tenantOf(ctx))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateMaintenanceWindow replaces the fields of a window.
func (d *DB) UpdateMaintenanceWindow(ctx context.Context, w MaintenanceWindow) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE maintenance_windows SET name = ?, start_minute = ?, end_minute = ?, weekdays = ?,
		week_of_month = ?, labels = ?, enabled = ?, updated_by = ?, updated_at = ? WHERE id = ?`+windowCond(ctx)), append([]any{w.Name,
		w.StartMinute, w.EndMinute, w.Weekdays, w.WeekOfMonth, labelsJSON(w.Labels), w.Enabled, w.UpdatedBy, micros(w.UpdatedAt), w.ID},
		windowArgs(ctx)...)...)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteMaintenanceWindow removes a window.
func (d *DB) DeleteMaintenanceWindow(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM maintenance_windows WHERE id = ?`+windowCond(ctx)), append([]any{id}, windowArgs(ctx)...)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AssistantUsage returns the actions counted for a day.
func (d *DB) AssistantUsage(ctx context.Context, day string) (int, error) {
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT actions FROM assistant_usage WHERE day = ?`), day).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// AddAssistantUsage adds n actions to a day and returns the new total.
func (d *DB) AddAssistantUsage(ctx context.Context, day string, n int) (int, error) {
	var total int
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO assistant_usage (day, actions) VALUES (?, 0) ON CONFLICT (day) DO NOTHING`),
			day); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`UPDATE assistant_usage SET actions = actions + ? WHERE day = ?`), n, day); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, d.q(`SELECT actions FROM assistant_usage WHERE day = ?`), day).Scan(&total)
	})
	return total, err
}

// DeleteAssistantUsageBefore removes the counters of days before day.
func (d *DB) DeleteAssistantUsageBefore(ctx context.Context, day string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM assistant_usage WHERE day < ?`), day)
	return err
}

func windowCond(ctx context.Context) string {
	c, _ := tenantCond(ctx, "tenant_id")
	return c
}

func windowArgs(ctx context.Context) []any {
	_, a := tenantCond(ctx, "tenant_id")
	return a
}
