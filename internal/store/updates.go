package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Update run kinds and states.
const (
	UpdateKindServer = "server"
	UpdateKindAgent  = "agent"

	UpdateQueued     = "queued"
	UpdateRunning    = "running"
	UpdateSucceeded  = "succeeded"
	UpdateFailed     = "failed"
	UpdateRolledBack = "rolled_back"
)

// UpdateRun is one update of the server or of one agent.
type UpdateRun struct {
	ID            string
	Kind          string
	BatchID       string
	EnvironmentID string
	FromVersion   string
	ToVersion     string
	Status        string
	Step          int
	Steps         int
	Message       string
	Actor         string
	StartedAt     time.Time
	FinishedAt    *time.Time
}

const updateColumns = `id, kind, batch_id, environment_id, from_version, to_version, status, step, steps, message, actor, started_at, finished_at`

func scanUpdateRun(row interface{ Scan(...any) error }) (UpdateRun, error) {
	var (
		r        UpdateRun
		started  int64
		finished sql.NullInt64
	)
	err := row.Scan(&r.ID, &r.Kind, &r.BatchID, &r.EnvironmentID, &r.FromVersion, &r.ToVersion, &r.Status, &r.Step, &r.Steps,
		&r.Message, &r.Actor, &started, &finished)
	r.StartedAt = fromMicros(started)
	r.FinishedAt = fromNullMicros(finished)
	return r, err
}

// CreateUpdateRun stores a new run.
func (d *DB) CreateUpdateRun(ctx context.Context, r UpdateRun) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO update_runs (`+updateColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.Kind, r.BatchID, r.EnvironmentID, r.FromVersion, r.ToVersion, r.Status, r.Step, r.Steps, r.Message, r.Actor,
		micros(r.StartedAt), nullMicros(r.FinishedAt))
	return err
}

// UpdateUpdateRun stores status, progress and message of a run.
func (d *DB) UpdateUpdateRun(ctx context.Context, r UpdateRun) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE update_runs SET status = ?, step = ?, steps = ?, message = ?, from_version = ?,
		finished_at = ? WHERE id = ?`), r.Status, r.Step, r.Steps, r.Message, r.FromVersion, nullMicros(r.FinishedAt), r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetUpdateRun returns one run or ErrNotFound.
func (d *DB) GetUpdateRun(ctx context.Context, id string) (UpdateRun, error) {
	r, err := scanUpdateRun(d.QueryRowContext(ctx, d.q(`SELECT `+updateColumns+` FROM update_runs WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// ListUpdateRuns returns the newest runs first.
func (d *DB) ListUpdateRuns(ctx context.Context, limit int) ([]UpdateRun, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+updateColumns+` FROM update_runs ORDER BY started_at DESC LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []UpdateRun
	for rows.Next() {
		r, err := scanUpdateRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// OpenUpdateRuns returns the queued and running runs, oldest first.
func (d *DB) OpenUpdateRuns(ctx context.Context) ([]UpdateRun, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+updateColumns+` FROM update_runs WHERE status IN (?, ?) ORDER BY started_at`),
		UpdateQueued, UpdateRunning)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []UpdateRun
	for rows.Next() {
		r, err := scanUpdateRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
