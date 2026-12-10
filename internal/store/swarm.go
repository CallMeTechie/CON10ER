package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SwarmStack is a stack CON10ER deployed to a swarm with docker stack deploy.
type SwarmStack struct {
	EnvironmentID string
	Name          string
	Compose       string
	Env           string
	Revision      int64
	DeployedAt    time.Time
	DeployedBy    string
}

// SaveSwarmStackDeploy records a deploy: a new stack starts at revision 1,
// an existing one counts up. It returns the new revision.
func (d *DB) SaveSwarmStackDeploy(ctx context.Context, s SwarmStack) (int64, error) {
	var rev int64
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		var cur sql.NullInt64
		err := tx.QueryRowContext(ctx, d.q(`SELECT revision FROM swarm_stacks WHERE environment_id = ? AND name = ?`),
			s.EnvironmentID, s.Name).Scan(&cur)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		rev = cur.Int64 + 1
		if cur.Valid {
			_, err = tx.ExecContext(ctx, d.q(`UPDATE swarm_stacks SET compose = ?, env = ?, revision = ?, deployed_at = ?, deployed_by = ?
				WHERE environment_id = ? AND name = ?`), s.Compose, s.Env, rev, micros(s.DeployedAt), s.DeployedBy, s.EnvironmentID, s.Name)
			return err
		}
		_, err = tx.ExecContext(ctx, d.q(`INSERT INTO swarm_stacks (environment_id, name, compose, env, revision, deployed_at, deployed_by)
			VALUES (?, ?, ?, ?, ?, ?, ?)`), s.EnvironmentID, s.Name, s.Compose, s.Env, rev, micros(s.DeployedAt), s.DeployedBy)
		return err
	})
	return rev, err
}

// ListSwarmStacks returns the recorded stacks of an environment by name.
func (d *DB) ListSwarmStacks(ctx context.Context, envID string) ([]SwarmStack, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT environment_id, name, compose, env, revision, deployed_at, deployed_by
		FROM swarm_stacks WHERE environment_id = ? ORDER BY name`), envID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SwarmStack
	for rows.Next() {
		var (
			s  SwarmStack
			at int64
		)
		if err := rows.Scan(&s.EnvironmentID, &s.Name, &s.Compose, &s.Env, &s.Revision, &at, &s.DeployedBy); err != nil {
			return nil, err
		}
		s.DeployedAt = fromMicros(at)
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetSwarmStack returns one recorded stack.
func (d *DB) GetSwarmStack(ctx context.Context, envID, name string) (SwarmStack, error) {
	var (
		s  SwarmStack
		at int64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT environment_id, name, compose, env, revision, deployed_at, deployed_by
		FROM swarm_stacks WHERE environment_id = ? AND name = ?`), envID, name).
		Scan(&s.EnvironmentID, &s.Name, &s.Compose, &s.Env, &s.Revision, &at, &s.DeployedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	s.DeployedAt = fromMicros(at)
	return s, err
}

// DeleteSwarmStack forgets a stack after it was removed from the swarm.
func (d *DB) DeleteSwarmStack(ctx context.Context, envID, name string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM swarm_stacks WHERE environment_id = ? AND name = ?`), envID, name)
	return err
}
