package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Terminal session kinds.
const (
	TerminalContainer = "container"
	TerminalHost      = "host"
)

// TerminalSession records one interactive session in a container or on a host.
type TerminalSession struct {
	ID            string
	Kind          string // TerminalContainer or TerminalHost
	UserID        string
	Username      string
	EnvironmentID string
	ContainerID   string
	ContainerName string
	Command       string
	StartedAt     time.Time
	EndedAt       *time.Time
	ExitCode      *int
	Recording     string
}

// CreateTerminalSession inserts a started session.
func (d *DB) CreateTerminalSession(ctx context.Context, t TerminalSession) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO terminal_sessions
		(id, kind, user_id, username, environment_id, container_id, container_name, command, started_at, recording)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		t.ID, t.kind(), t.UserID, t.Username, t.EnvironmentID, t.ContainerID, t.ContainerName, t.Command, micros(t.StartedAt), t.Recording)
	return err
}

func (t TerminalSession) kind() string {
	if t.Kind == "" {
		return TerminalContainer
	}
	return t.Kind
}

// EndTerminalSession stores end time and exit code. It tries again while
// SQLite is busy, until ctx is done.
func (d *DB) EndTerminalSession(ctx context.Context, id string, at time.Time, exitCode *int) error {
	var code sql.NullInt64
	if exitCode != nil {
		code = sql.NullInt64{Int64: int64(*exitCode), Valid: true}
	}
	return retryBusy(ctx, func() error {
		_, err := d.ExecContext(ctx, d.q(`UPDATE terminal_sessions SET ended_at = ?, exit_code = ? WHERE id = ?`), micros(at), code, id)
		return err
	})
}

// ListTerminalSessions returns the newest sessions first.
func (d *DB) ListTerminalSessions(ctx context.Context, limit int) ([]TerminalSession, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT id, kind, user_id, username, environment_id, container_id, container_name,
		command, started_at, ended_at, exit_code, recording FROM terminal_sessions ORDER BY started_at DESC LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []TerminalSession
	for rows.Next() {
		var (
			t       TerminalSession
			started int64
			ended   sql.NullInt64
			code    sql.NullInt64
		)
		if err := rows.Scan(&t.ID, &t.Kind, &t.UserID, &t.Username, &t.EnvironmentID, &t.ContainerID, &t.ContainerName,
			&t.Command, &started, &ended, &code, &t.Recording); err != nil {
			return nil, err
		}
		t.StartedAt, t.EndedAt = fromMicros(started), fromNullMicros(ended)
		if code.Valid {
			c := int(code.Int64)
			t.ExitCode = &c
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTerminalSession returns one session.
func (d *DB) GetTerminalSession(ctx context.Context, id string) (TerminalSession, error) {
	var (
		t       TerminalSession
		started int64
		ended   sql.NullInt64
		code    sql.NullInt64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT id, user_id, username, environment_id, container_id, container_name,
		command, started_at, ended_at, exit_code, recording FROM terminal_sessions WHERE id = ?`), id).
		Scan(&t.ID, &t.UserID, &t.Username, &t.EnvironmentID, &t.ContainerID, &t.ContainerName, &t.Command, &started, &ended, &code, &t.Recording)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	t.StartedAt, t.EndedAt = fromMicros(started), fromNullMicros(ended)
	if code.Valid {
		c := int(code.Int64)
		t.ExitCode = &c
	}
	return t, nil
}
