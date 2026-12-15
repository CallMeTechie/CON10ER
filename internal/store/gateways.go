package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// GatewayHost is the GateControl gateway of one environment (M29).
type GatewayHost struct {
	EnvironmentID string
	// Mode is tunnel, direct or local.
	Mode string
	// GCGatewayID is the ID in GateControl (0 until created).
	GCGatewayID  int
	EndpointHost string
	EndpointPort int
	// EnvSecret is the sealed gateway.env of the pairing (nil: not paired).
	EnvSecret []byte
	// State is pending, pairing, running, offline, error or unsupported.
	State      string
	Message    string
	Version    string
	LastSeen   *time.Time
	ConfigHash string
	AppliedAt  *time.Time
	CreatedBy  string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

const gatewayHostColumns = `environment_id, mode, gc_gateway_id, endpoint_host, endpoint_port, env_secret, state, message, version,
	last_seen, config_hash, applied_at, created_by, created_at, updated_at`

func scanGatewayHost(row interface{ Scan(...any) error }) (GatewayHost, error) {
	var (
		g                GatewayHost
		seen, applied    sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&g.EnvironmentID, &g.Mode, &g.GCGatewayID, &g.EndpointHost, &g.EndpointPort, &g.EnvSecret, &g.State, &g.Message,
		&g.Version, &seen, &g.ConfigHash, &applied, &g.CreatedBy, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	if err != nil {
		return g, err
	}
	g.LastSeen, g.AppliedAt = fromNullMicros(seen), fromNullMicros(applied)
	g.CreatedAt, g.UpdatedAt = fromMicros(created), fromMicros(updated)
	return g, nil
}

// ListGatewayHosts returns the gateways of all environments.
func (d *DB) ListGatewayHosts(ctx context.Context) ([]GatewayHost, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+gatewayHostColumns+` FROM gateway_hosts ORDER BY environment_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []GatewayHost
	for rows.Next() {
		g, err := scanGatewayHost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GetGatewayHost returns the gateway of an environment.
func (d *DB) GetGatewayHost(ctx context.Context, envID string) (GatewayHost, error) {
	return scanGatewayHost(d.QueryRowContext(ctx, d.q(`SELECT `+gatewayHostColumns+` FROM gateway_hosts WHERE environment_id = ?`), envID))
}

// PutGatewayHost creates the gateway of an environment or changes its
// wish (mode, endpoint); the state becomes pending. Pairing data stay.
func (d *DB) PutGatewayHost(ctx context.Context, g GatewayHost) error {
	now := micros(time.Now())
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO gateway_hosts (environment_id, mode, endpoint_host, endpoint_port, state, message,
			created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'pending', '', ?, ?, ?)
		ON CONFLICT (environment_id) DO UPDATE SET mode = excluded.mode, endpoint_host = excluded.endpoint_host,
			endpoint_port = excluded.endpoint_port, state = 'pending', message = '', updated_at = excluded.updated_at`),
		g.EnvironmentID, g.Mode, g.EndpointHost, g.EndpointPort, g.CreatedBy, now, now)
	return err
}

// SetGatewayPairing stores the GateControl ID and the sealed gateway.env
// (nil forgets the pairing).
func (d *DB) SetGatewayPairing(ctx context.Context, envID string, gcID int, sealed []byte) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE gateway_hosts SET gc_gateway_id = ?, env_secret = ?, updated_at = ? WHERE environment_id = ?`),
		gcID, sealed, micros(time.Now()), envID)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// SetGatewayState records the result of applying a gateway.
func (d *DB) SetGatewayState(ctx context.Context, envID, state, message string) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE gateway_hosts SET state = ?, message = ?, applied_at = ? WHERE environment_id = ?`),
		state, message, micros(time.Now()), envID)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// SetGatewayReport stores what GateControl reports about a gateway.
func (d *DB) SetGatewayReport(ctx context.Context, envID, version, configHash string, lastSeen *time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE gateway_hosts SET version = ?, config_hash = ?, last_seen = ? WHERE environment_id = ?`),
		version, configHash, nullMicros(lastSeen), envID)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// DeleteGatewayHost removes the gateway record of an environment.
func (d *DB) DeleteGatewayHost(ctx context.Context, envID string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM gateway_hosts WHERE environment_id = ?`), envID)
	if err != nil {
		return err
	}
	return expectOne(res)
}
