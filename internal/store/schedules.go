package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Schedule enqueues a job whenever its cron expression is due.
type Schedule struct {
	ID            string
	Name          string
	JobType       string
	EnvironmentID string
	Target        string // JSON
	Cron          string
	Timezone      string
	JitterSeconds int
	Enabled       bool
	LastRunAt     *time.Time
	LastJobID     string
	NextRunAt     *time.Time
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedBy     string
	UpdatedAt     time.Time
}

const scheduleColumns = `id, name, job_type, environment_id, target, cron, timezone, jitter_seconds, enabled, last_run_at, last_job_id,
	next_run_at, created_by, created_at, updated_by, updated_at`

func scanSchedule(row interface{ Scan(...any) error }) (Schedule, error) {
	var (
		s                Schedule
		last, next       sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&s.ID, &s.Name, &s.JobType, &s.EnvironmentID, &s.Target, &s.Cron, &s.Timezone, &s.JitterSeconds, &s.Enabled,
		&last, &s.LastJobID, &next, &s.CreatedBy, &created, &s.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	s.LastRunAt, s.NextRunAt = fromNullMicros(last), fromNullMicros(next)
	s.CreatedAt, s.UpdatedAt = fromMicros(created), fromMicros(updated)
	return s, nil
}

// CreateSchedule inserts a schedule.
func (d *DB) CreateSchedule(ctx context.Context, s Schedule) error {
	if s.Target == "" {
		s.Target = "{}"
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO schedules (`+scheduleColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		s.ID, s.Name, s.JobType, s.EnvironmentID, s.Target, s.Cron, s.Timezone, s.JitterSeconds, s.Enabled, nullMicros(s.LastRunAt),
		s.LastJobID, nullMicros(s.NextRunAt), s.CreatedBy, micros(s.CreatedAt), s.UpdatedBy, micros(s.UpdatedAt))
	return err
}

// GetSchedule returns one schedule.
func (d *DB) GetSchedule(ctx context.Context, id string) (Schedule, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanSchedule(d.QueryRowContext(ctx, d.q(`SELECT `+scheduleColumns+` FROM schedules WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// ListSchedules returns all schedules ordered by name.
func (d *DB) ListSchedules(ctx context.Context) ([]Schedule, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return d.listSchedules(ctx, d.q(`SELECT `+scheduleColumns+` FROM schedules WHERE 1 = 1`+cond+` ORDER BY name, id`), args...)
}

// ListDueSchedules returns enabled schedules whose next run is at or before now.
func (d *DB) ListDueSchedules(ctx context.Context, now time.Time) ([]Schedule, error) {
	return d.listSchedules(ctx, d.q(`SELECT `+scheduleColumns+` FROM schedules WHERE enabled = ? AND next_run_at IS NOT NULL
		AND next_run_at <= ? ORDER BY next_run_at`), true, micros(now))
}

// NextScheduleAt returns the earliest next run of enabled schedules.
func (d *DB) NextScheduleAt(ctx context.Context) (*time.Time, error) {
	var v sql.NullInt64
	if err := d.QueryRowContext(ctx, d.q(`SELECT MIN(next_run_at) FROM schedules WHERE enabled = ?`), true).Scan(&v); err != nil {
		return nil, err
	}
	return fromNullMicros(v), nil
}

func (d *DB) listSchedules(ctx context.Context, q string, args ...any) ([]Schedule, error) {
	rows, err := d.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Schedule
	for rows.Next() {
		s, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpdateSchedule replaces the editable fields and the next run time.
func (d *DB) UpdateSchedule(ctx context.Context, s Schedule) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE schedules SET name = ?, target = ?, cron = ?, timezone = ?, jitter_seconds = ?, enabled = ?,
		next_run_at = ?, updated_by = ?, updated_at = ? WHERE id = ?`), s.Name, s.Target, s.Cron, s.Timezone, s.JitterSeconds, s.Enabled,
		nullMicros(s.NextRunAt), s.UpdatedBy, micros(s.UpdatedAt), s.ID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// MarkScheduleRun records that a schedule fired (jobID may be empty when
// the run was skipped) and stores the next run.
func (d *DB) MarkScheduleRun(ctx context.Context, id string, at time.Time, jobID string, next *time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE schedules SET last_run_at = ?, last_job_id = CASE WHEN ? = '' THEN last_job_id ELSE ? END,
		next_run_at = ? WHERE id = ?`), micros(at), jobID, jobID, nullMicros(next), id)
	return err
}

// SetScheduleNext stores the next run of a schedule.
func (d *DB) SetScheduleNext(ctx context.Context, id string, next *time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE schedules SET next_run_at = ? WHERE id = ?`), nullMicros(next), id)
	return err
}

// DeleteSchedule removes a schedule; its jobs stay without reference.
func (d *DB) DeleteSchedule(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM schedules WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}
