package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Job states.
const (
	JobQueued    = "queued"
	JobRunning   = "running"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
	JobCancelled = "cancelled"
)

// Job is an entry of the persistent job queue. Target and Result hold JSON.
type Job struct {
	ID              string
	Type            string
	EnvironmentID   string
	Target          string
	Status          string
	Attempts        int
	MaxAttempts     int
	RunAfter        time.Time
	LockKey         string
	Result          string
	Error           string
	ScheduleID      string
	CreatedBy       string
	ActorType       string // user, token, service, system
	CreatedAt       time.Time
	StartedAt       *time.Time
	FinishedAt      *time.Time
	CancelRequested bool
}

// JobRun is one attempt of a job.
type JobRun struct {
	JobID      string
	Attempt    int
	Status     string
	StartedAt  time.Time
	FinishedAt *time.Time
	Log        string
	Error      string
}

const jobColumns = `id, type, environment_id, target, status, attempts, max_attempts, run_after, lock_key, result, error,
	schedule_id, created_by, actor_type, created_at, started_at, finished_at, cancel_requested`

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var (
		j                 Job
		runAfter, created int64
		started, finished sql.NullInt64
		schedule          sql.NullString
	)
	err := row.Scan(&j.ID, &j.Type, &j.EnvironmentID, &j.Target, &j.Status, &j.Attempts, &j.MaxAttempts, &runAfter, &j.LockKey,
		&j.Result, &j.Error, &schedule, &j.CreatedBy, &j.ActorType, &created, &started, &finished, &j.CancelRequested)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	if err != nil {
		return j, err
	}
	j.RunAfter, j.CreatedAt = fromMicros(runAfter), fromMicros(created)
	j.StartedAt, j.FinishedAt, j.ScheduleID = fromNullMicros(started), fromNullMicros(finished), schedule.String
	return j, nil
}

// CreateJob inserts a queued job.
func (d *DB) CreateJob(ctx context.Context, j Job) error {
	if j.Status == "" {
		j.Status = JobQueued
	}
	if j.Target == "" {
		j.Target = "{}"
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO jobs (`+jobColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		j.ID, j.Type, j.EnvironmentID, j.Target, j.Status, j.Attempts, j.MaxAttempts, micros(j.RunAfter), j.LockKey, j.Result, j.Error,
		nullString(j.ScheduleID), j.CreatedBy, j.ActorType, micros(j.CreatedAt), nullMicros(j.StartedAt), nullMicros(j.FinishedAt),
		j.CancelRequested)
	if err == nil {
		// A job on a host belongs to the host's tenant, any other to the tenant of ctx.
		_, err = d.ExecContext(ctx, d.q(`UPDATE jobs SET tenant_id = COALESCE((SELECT tenant_id FROM environments WHERE id = ?), ?) WHERE id = ?`),
			j.EnvironmentID, tenantOf(ctx), j.ID)
	}
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetJob returns one job.
func (d *DB) GetJob(ctx context.Context, id string) (Job, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanJob(d.QueryRowContext(ctx, d.q(`SELECT `+jobColumns+` FROM jobs WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// JobFilter selects jobs for ListJobs. Empty fields match everything.
type JobFilter struct {
	// EnvironmentIDs limits the result to these environments; nil means
	// no limit, an empty non-nil slice matches nothing.
	EnvironmentIDs []string
	Type           string
	Status         string
	ScheduleID     string
	// Before returns jobs created before this time (paging).
	Before *time.Time
	Limit  int
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// ListJobs returns jobs, newest first.
func (d *DB) ListJobs(ctx context.Context, f JobFilter) ([]Job, error) {
	if f.EnvironmentIDs != nil && len(f.EnvironmentIDs) == 0 {
		return nil, nil
	}
	var (
		where []string
		args  []any
	)
	if f.EnvironmentIDs != nil {
		where = append(where, `environment_id IN (`+placeholders(len(f.EnvironmentIDs))+`)`)
		for _, id := range f.EnvironmentIDs {
			args = append(args, id)
		}
	}
	if id, ok := TenantFrom(ctx); ok {
		where, args = append(where, `tenant_id = ?`), append(args, id)
	}
	if f.Type != "" {
		where, args = append(where, `type = ?`), append(args, f.Type)
	}
	if f.Status != "" {
		where, args = append(where, `status = ?`), append(args, f.Status)
	}
	if f.ScheduleID != "" {
		where, args = append(where, `schedule_id = ?`), append(args, f.ScheduleID)
	}
	if f.Before != nil {
		where, args = append(where, `created_at < ?`), append(args, micros(*f.Before))
	}
	q := `SELECT ` + jobColumns + ` FROM jobs`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `)
	}
	if f.Limit <= 0 {
		f.Limit = 100
	}
	q += ` ORDER BY created_at DESC, id LIMIT ?`
	args = append(args, f.Limit)
	rows, err := d.QueryContext(ctx, d.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ClaimJob picks the oldest due queued job of one of types whose lock key is
// not in busy, marks it running, counts the attempt and opens a job run.
// ok is false when nothing is due. Callers serialise claims (one dispatcher).
func (d *DB) ClaimJob(ctx context.Context, now time.Time, types []string, busy map[string]bool) (Job, bool, error) {
	if len(types) == 0 {
		return Job{}, false, nil
	}
	args := []any{JobQueued, micros(now)}
	for _, t := range types {
		args = append(args, t)
	}
	var (
		claimed Job
		ok      bool
	)
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, d.q(`SELECT `+jobColumns+` FROM jobs WHERE status = ? AND run_after <= ?
			AND type IN (`+placeholders(len(types))+`) ORDER BY run_after, created_at LIMIT 50`), args...)
		if err != nil {
			return err
		}
		var candidates []Job
		for rows.Next() {
			j, err := scanJob(rows)
			if err != nil {
				_ = rows.Close()
				return err
			}
			candidates = append(candidates, j)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, j := range candidates {
			if j.LockKey != "" && busy[j.LockKey] {
				continue
			}
			res, err := tx.ExecContext(ctx, d.q(`UPDATE jobs SET status = ?, attempts = attempts + 1, error = '',
				started_at = COALESCE(started_at, ?) WHERE id = ? AND status = ?`), JobRunning, micros(now), j.ID, JobQueued)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			j.Status, j.Attempts, j.Error = JobRunning, j.Attempts+1, ""
			if j.StartedAt == nil {
				t := fromMicros(micros(now))
				j.StartedAt = &t
			}
			if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO job_runs (job_id, attempt, status, started_at) VALUES (?, ?, ?, ?)`),
				j.ID, j.Attempts, JobRunning, micros(now)); err != nil {
				return err
			}
			claimed, ok = j, true
			return nil
		}
		return nil
	})
	return claimed, ok, err
}

// FinishJobRun closes an attempt.
func (d *DB) FinishJobRun(ctx context.Context, jobID string, attempt int, status, log, errMsg string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE job_runs SET status = ?, log = ?, error = ?, finished_at = ? WHERE job_id = ? AND attempt = ?`),
		status, log, errMsg, micros(at), jobID, attempt)
	return err
}

// CompleteJob records the final state of a job.
func (d *DB) CompleteJob(ctx context.Context, id, status, result, errMsg string, at time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE jobs SET status = ?, result = ?, error = ?, finished_at = ? WHERE id = ?`),
		status, result, errMsg, micros(at), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// RequeueJob schedules another attempt of a running job.
func (d *DB) RequeueJob(ctx context.Context, id string, runAfter time.Time, errMsg string) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE jobs SET status = ?, run_after = ?, error = ? WHERE id = ? AND status = ?`),
		JobQueued, micros(runAfter), errMsg, id, JobRunning)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// CancelQueuedJob cancels a job that has not started (or waits for a
// retry). It reports whether the job was queued.
func (d *DB) CancelQueuedJob(ctx context.Context, id string, at time.Time) (bool, error) {
	res, err := d.ExecContext(ctx, d.q(`UPDATE jobs SET status = ?, finished_at = ?, cancel_requested = ?, error = ?
		WHERE id = ? AND status = ?`), JobCancelled, micros(at), true, "abgebrochen", id, JobQueued)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RequestJobCancel flags a running job as cancelled by a user.
func (d *DB) RequestJobCancel(ctx context.Context, id string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE jobs SET cancel_requested = ? WHERE id = ?`), true, id)
	return err
}

// FailRunningJobs marks jobs and attempts interrupted by a restart as
// failed. They are not retried: the work may have been half done.
func (d *DB) FailRunningJobs(ctx context.Context, at time.Time) (int64, error) {
	const msg = "Server wurde während des Laufs neu gestartet"
	var n int64
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`UPDATE job_runs SET status = ?, finished_at = ?, error = ?, log = log || ?
			WHERE status = ?`), JobFailed, micros(at), msg, "\n[abgebrochen: "+msg+"]\n", JobRunning); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, d.q(`UPDATE jobs SET status = ?, finished_at = ?, error = ? WHERE status = ?`),
			JobFailed, micros(at), msg, JobRunning)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	return n, err
}

// NextQueuedJobAt returns the earliest run_after of queued jobs.
func (d *DB) NextQueuedJobAt(ctx context.Context) (*time.Time, error) {
	var v sql.NullInt64
	if err := d.QueryRowContext(ctx, d.q(`SELECT MIN(run_after) FROM jobs WHERE status = ?`), JobQueued).Scan(&v); err != nil {
		return nil, err
	}
	return fromNullMicros(v), nil
}

// ActiveJobForSchedule returns the ID of a queued or running job started by
// a schedule, or "".
func (d *DB) ActiveJobForSchedule(ctx context.Context, scheduleID string) (string, error) {
	var id string
	err := d.QueryRowContext(ctx, d.q(`SELECT id FROM jobs WHERE schedule_id = ? AND status IN (?, ?) LIMIT 1`),
		scheduleID, JobQueued, JobRunning).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// ListJobRuns returns the attempts of a job, oldest first.
func (d *DB) ListJobRuns(ctx context.Context, jobID string) ([]JobRun, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT job_id, attempt, status, started_at, finished_at, log, error FROM job_runs
		WHERE job_id = ? ORDER BY attempt`), jobID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []JobRun
	for rows.Next() {
		var (
			r        JobRun
			started  int64
			finished sql.NullInt64
		)
		if err := rows.Scan(&r.JobID, &r.Attempt, &r.Status, &started, &finished, &r.Log, &r.Error); err != nil {
			return nil, err
		}
		r.StartedAt, r.FinishedAt = fromMicros(started), fromNullMicros(finished)
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteFinishedJobs removes finished jobs (and their runs) created before t.
func (d *DB) DeleteFinishedJobs(ctx context.Context, before time.Time) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM jobs WHERE status IN (?, ?, ?) AND created_at < ?`),
		JobSucceeded, JobFailed, JobCancelled, micros(before))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
