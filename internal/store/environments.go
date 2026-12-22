package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Environment is a Docker host known to the server.
type Environment struct {
	ID              string
	Name            string
	Kind            string
	DockerHost      string
	CreatedAt       time.Time
	AgentCertSerial string
	AgentCertExpiry *time.Time
	EnrollPending   bool
	EnrollExpiresAt *time.Time
	LastSeenAt      *time.Time
	AgentVersion    string
	Hostname        string
	// HostShellEnabled allows the host terminal (agent environments only).
	HostShellEnabled bool
	// Scanner is the vulnerability scanner of the environment ("" = server default).
	Scanner string
	// ScanAfterDeploy scans the images of a stack after each successful deploy.
	ScanAfterDeploy bool
	// Labels are the host labels (environment_labels); not a column, filled in by callers that need them.
	Labels []string
	// Runtime is the container runtime (runtimes.Runtime: docker, podman, …),
	// detected from the engine's version information when it is reachable.
	Runtime string
	// Connection is how the server reaches the environment (runtimes.Connection).
	Connection string
	// RuntimeVersion is the engine version seen last.
	RuntimeVersion string
	// TLS is the sealed TLS bundle of a direct TCP connection (nil otherwise).
	TLS []byte
	// TenantID is the tenant the host belongs to; AssignedAt when it was assigned last.
	TenantID   string
	AssignedAt *time.Time
}

// Environment kinds.
const (
	// EnvironmentLocal is the built-in environment of this server: the
	// engine configured by CON10ER_DOCKER_HOST ("dieser Server").
	EnvironmentLocal = "local"
	// EnvironmentSocket is a further Unix socket on the server's machine that
	// an administrator added (e.g. the Podman socket next to Docker).
	EnvironmentSocket = "socket"
	// EnvironmentAgent is reached through the agent tunnel.
	EnvironmentAgent = "agent"
	// EnvironmentTCP is a direct Docker API connection over TCP with TLS.
	EnvironmentTCP = "tcp"
)

const envColumns = `id, name, kind, docker_host, created_at, agent_cert_serial, agent_cert_expires_at,
	enroll_token_hash IS NOT NULL, enroll_expires_at, last_seen_at, agent_version, hostname, host_shell_enabled,
	scanner, scan_after_deploy, runtime, connection, runtime_version, tls, tenant_id, assigned_at`

func scanEnvironment(row interface{ Scan(...any) error }) (Environment, error) {
	var (
		e                        Environment
		created                  int64
		certExp, enrollExp, seen sql.NullInt64
		assigned                 sql.NullInt64
	)
	err := row.Scan(&e.ID, &e.Name, &e.Kind, &e.DockerHost, &created, &e.AgentCertSerial, &certExp,
		&e.EnrollPending, &enrollExp, &seen, &e.AgentVersion, &e.Hostname, &e.HostShellEnabled, &e.Scanner, &e.ScanAfterDeploy,
		&e.Runtime, &e.Connection, &e.RuntimeVersion, &e.TLS, &e.TenantID, &assigned)
	if errors.Is(err, sql.ErrNoRows) {
		return Environment{}, ErrNotFound
	}
	if err != nil {
		return Environment{}, err
	}
	if e.Kind == EnvironmentCloud {
		e.Name = CloudSlotName
	}
	e.CreatedAt = fromMicros(created)
	e.AgentCertExpiry, e.EnrollExpiresAt, e.LastSeenAt = fromNullMicros(certExp), fromNullMicros(enrollExp), fromNullMicros(seen)
	e.AssignedAt = fromNullMicros(assigned)
	return e, nil
}

// ListEnvironments returns all environments (in a tenant scope those of the tenant) ordered by name.
func (d *DB) ListEnvironments(ctx context.Context) ([]Environment, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+envColumns+` FROM environments WHERE 1 = 1`+cond+` ORDER BY name`), args...)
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

// ListHosts is ListEnvironments without the slots of CON10ER Cloud: hosts
// somebody manages. For everything that counts hosts or works on the host
// itself (licence, load, helper containers).
func (d *DB) ListHosts(ctx context.Context) ([]Environment, error) {
	list, err := d.ListEnvironments(ctx)
	out := list[:0]
	for _, e := range list {
		if e.Kind != EnvironmentCloud {
			out = append(out, e)
		}
	}
	return out, err
}

// GetEnvironment returns one environment.
func (d *DB) GetEnvironment(ctx context.Context, id string) (Environment, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanEnvironment(d.QueryRowContext(ctx, d.q(`SELECT `+envColumns+` FROM environments WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// GetLocalEnvironment returns the environment of kind "local", if any.
func (d *DB) GetLocalEnvironment(ctx context.Context) (Environment, error) {
	return scanEnvironment(d.QueryRowContext(ctx, d.q(`SELECT `+envColumns+`
		FROM environments WHERE kind = ? ORDER BY created_at LIMIT 1`), EnvironmentLocal))
}

// CreateEnvironment inserts an environment.
func (d *DB) CreateEnvironment(ctx context.Context, e Environment) error {
	if e.Runtime == "" {
		e.Runtime = "docker"
	}
	if e.Connection == "" {
		e.Connection = map[string]string{EnvironmentLocal: "socket", EnvironmentSocket: "socket", EnvironmentAgent: "agent", EnvironmentTCP: "tcp-tls"}[e.Kind]
	}
	if e.TenantID == "" {
		e.TenantID = tenantOf(ctx)
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO environments (id, name, kind, docker_host, created_at, runtime, connection, runtime_version, tls,
		tenant_id, assigned_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		e.ID, e.Name, e.Kind, e.DockerHost, micros(e.CreatedAt), e.Runtime, e.Connection, e.RuntimeVersion, e.TLS, e.TenantID, micros(e.CreatedAt))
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

// RenameEnvironment changes the display name.
func (d *DB) RenameEnvironment(ctx context.Context, id, name string) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE environments SET name = ? WHERE id = ?`), name, id)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteEnvironment removes an environment and the role bindings scoped to it.
func (d *DB) DeleteEnvironment(ctx context.Context, id string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM group_mappings WHERE environment_id = ?`), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM role_bindings WHERE environment_id = ?`), id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, d.q(`DELETE FROM environments WHERE id = ?`), id)
		if err != nil {
			return err
		}
		return mustAffect(res)
	})
}

// SetEnrollToken stores a hashed one-time enrollment token.
func (d *DB) SetEnrollToken(ctx context.Context, id, tokenHash string, expires time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE environments SET enroll_token_hash = ?, enroll_expires_at = ? WHERE id = ?`),
		tokenHash, micros(expires), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// ConsumeEnrollToken finds the environment of a valid token and clears it,
// so a token works once. ErrNotFound for unknown or expired tokens.
func (d *DB) ConsumeEnrollToken(ctx context.Context, tokenHash string, now time.Time) (Environment, error) {
	var env Environment
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		e, err := scanEnvironment(tx.QueryRowContext(ctx, d.q(`SELECT `+envColumns+` FROM environments
			WHERE enroll_token_hash = ? AND enroll_expires_at > ?`), tokenHash, micros(now)))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`UPDATE environments SET enroll_token_hash = NULL, enroll_expires_at = NULL WHERE id = ?`), e.ID); err != nil {
			return err
		}
		env = e
		return nil
	})
	return env, err
}

// SetAgentCertificate records the current agent certificate; older ones stop working.
func (d *DB) SetAgentCertificate(ctx context.Context, id, serial string, expires time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE environments SET agent_cert_serial = ?, agent_cert_expires_at = ? WHERE id = ?`),
		serial, micros(expires), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// TouchAgent records that an agent connected.
func (d *DB) TouchAgent(ctx context.Context, id string, at time.Time, version, hostname string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE environments SET last_seen_at = ?, agent_version = ?, hostname = ? WHERE id = ?`),
		micros(at), version, hostname, id)
	return err
}

// SetHostShellEnabled switches the host terminal of an environment.
func (d *DB) SetHostShellEnabled(ctx context.Context, id string, on bool) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE environments SET host_shell_enabled = ? WHERE id = ?`), on, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// SetScanSettings changes the scan settings of an environment.
func (d *DB) SetScanSettings(ctx context.Context, id, scanner string, afterDeploy bool) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE environments SET scanner = ?, scan_after_deploy = ? WHERE id = ?`), scanner, afterDeploy, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// SetEnvironmentRuntime records the detected runtime and engine version.
func (d *DB) SetEnvironmentRuntime(ctx context.Context, id, runtime, version string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE environments SET runtime = ?, runtime_version = ? WHERE id = ?`), runtime, version, id)
	return err
}

// UpdateEnvironmentConnection replaces the address and the sealed TLS bundle
// of a direct connection.
func (d *DB) UpdateEnvironmentConnection(ctx context.Context, id, dockerHost string, tls []byte) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE environments SET docker_host = ?, tls = ? WHERE id = ?`), dockerHost, tls, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}
