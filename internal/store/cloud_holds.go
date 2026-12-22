package store

import (
	"context"
	"time"
)

// CloudHold is a container in CON10ER Cloud that CON10ER stopped.
type CloudHold struct {
	EnvID       string // the slot
	ContainerID string
	Project     string // name of the stack
	// Running containers start again; the others only get their restart
	// policy back.
	Running bool
	// RestartPolicy is the policy the container had, "" for none.
	RestartPolicy  string
	RestartRetries int
	Attempts       int // failed starts
	HeldAt         time.Time
}

// HoldCloudContainer records a container before it is stopped. What an
// earlier record says stays: by now the container may be stopped and without
// its policy.
func (d *DB) HoldCloudContainer(ctx context.Context, h CloudHold) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO cloud_holds (env_id, container_id, project, running, restart_policy, restart_retries, attempts, held_at)
		VALUES (?, ?, ?, ?, ?, ?, 0, ?)
		ON CONFLICT (env_id, container_id) DO UPDATE SET running = cloud_holds.running OR excluded.running,
			restart_retries = CASE WHEN excluded.restart_policy = '' THEN cloud_holds.restart_retries ELSE excluded.restart_retries END,
			restart_policy = CASE WHEN excluded.restart_policy = '' THEN cloud_holds.restart_policy ELSE excluded.restart_policy END,
			attempts = 0`),
		h.EnvID, h.ContainerID, h.Project, h.Running, h.RestartPolicy, h.RestartRetries, micros(h.HeldAt))
	return err
}

// ListCloudHolds returns the records of a slot, or all with envID "".
func (d *DB) ListCloudHolds(ctx context.Context, envID string) ([]CloudHold, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT env_id, container_id, project, running, restart_policy, restart_retries, attempts, held_at
		FROM cloud_holds WHERE ? = '' OR env_id = ? ORDER BY env_id, held_at, container_id`), envID, envID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudHold
	for rows.Next() {
		var h CloudHold
		var at int64
		if err := rows.Scan(&h.EnvID, &h.ContainerID, &h.Project, &h.Running, &h.RestartPolicy, &h.RestartRetries, &h.Attempts, &at); err != nil {
			return nil, err
		}
		h.HeldAt = fromMicros(at)
		out = append(out, h)
	}
	return out, rows.Err()
}

// FailCloudHold counts a failed start.
func (d *DB) FailCloudHold(ctx context.Context, envID, containerID string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE cloud_holds SET attempts = attempts + 1 WHERE env_id = ? AND container_id = ?`), envID, containerID)
	return err
}

// DeleteCloudHold forgets a container: it runs again or is gone.
func (d *DB) DeleteCloudHold(ctx context.Context, envID, containerID string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_holds WHERE env_id = ? AND container_id = ?`), envID, containerID)
	return err
}
