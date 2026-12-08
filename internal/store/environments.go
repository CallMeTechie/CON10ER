package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Environment is a Docker host known to the server.
type Environment struct {
	ID         string
	Name       string
	Kind       string
	DockerHost string
	CreatedAt  time.Time
}

// Environment kinds.
const (
	EnvironmentLocal = "local"
)

func scanEnvironment(row interface{ Scan(...any) error }) (Environment, error) {
	var (
		e       Environment
		created int64
	)
	err := row.Scan(&e.ID, &e.Name, &e.Kind, &e.DockerHost, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Environment{}, ErrNotFound
	}
	if err != nil {
		return Environment{}, err
	}
	e.CreatedAt = fromMicros(created)
	return e, nil
}

// ListEnvironments returns all environments ordered by name.
func (d *DB) ListEnvironments(ctx context.Context) ([]Environment, error) {
	rows, err := d.QueryContext(ctx, `SELECT id, name, kind, docker_host, created_at FROM environments ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Environment
	for rows.Next() {
		e, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetLocalEnvironment returns the environment of kind "local", if any.
func (d *DB) GetLocalEnvironment(ctx context.Context) (Environment, error) {
	return scanEnvironment(d.QueryRowContext(ctx, d.q(`SELECT id, name, kind, docker_host, created_at
		FROM environments WHERE kind = ? ORDER BY created_at LIMIT 1`), EnvironmentLocal))
}

// CreateEnvironment inserts an environment.
func (d *DB) CreateEnvironment(ctx context.Context, e Environment) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO environments (id, name, kind, docker_host, created_at) VALUES (?, ?, ?, ?, ?)`),
		e.ID, e.Name, e.Kind, e.DockerHost, micros(e.CreatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateEnvironmentHost changes the Docker host address of an environment.
func (d *DB) UpdateEnvironmentHost(ctx context.Context, id, host string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE environments SET docker_host = ? WHERE id = ?`), host, id)
	return err
}
