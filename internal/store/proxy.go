package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// ProxyHost is the managed proxy of one environment (M25).
type ProxyHost struct {
	EnvironmentID string
	Enabled       bool
	HTTPPort      int
	HTTPSPort     int
	// State is pending, running, error or stopped.
	State      string
	Message    string
	ConfigHash string
	AppliedAt  *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

const proxyHostColumns = `environment_id, enabled, http_port, https_port, state, message, config_hash, applied_at, created_at, updated_at`

func scanProxyHost(row interface{ Scan(...any) error }) (ProxyHost, error) {
	var (
		h                ProxyHost
		applied          sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&h.EnvironmentID, &h.Enabled, &h.HTTPPort, &h.HTTPSPort, &h.State, &h.Message, &h.ConfigHash, &applied, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return h, ErrNotFound
	}
	if err != nil {
		return h, err
	}
	h.AppliedAt, h.CreatedAt, h.UpdatedAt = fromNullMicros(applied), fromMicros(created), fromMicros(updated)
	return h, nil
}

// ListProxyHosts returns the proxies of all environments.
func (d *DB) ListProxyHosts(ctx context.Context) ([]ProxyHost, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+proxyHostColumns+` FROM proxy_hosts ORDER BY environment_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ProxyHost
	for rows.Next() {
		h, err := scanProxyHost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// GetProxyHost returns the proxy of an environment.
func (d *DB) GetProxyHost(ctx context.Context, envID string) (ProxyHost, error) {
	return scanProxyHost(d.QueryRowContext(ctx, d.q(`SELECT `+proxyHostColumns+` FROM proxy_hosts WHERE environment_id = ?`), envID))
}

// PutProxyHost creates or replaces the wish for a proxy (enabled, ports);
// the state is reset to pending.
func (d *DB) PutProxyHost(ctx context.Context, h ProxyHost) error {
	now := micros(time.Now())
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO proxy_hosts (environment_id, enabled, http_port, https_port, state, message, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'pending', '', ?, ?)
		ON CONFLICT (environment_id) DO UPDATE SET enabled = excluded.enabled, http_port = excluded.http_port,
			https_port = excluded.https_port, state = 'pending', message = '', updated_at = excluded.updated_at`),
		h.EnvironmentID, h.Enabled, h.HTTPPort, h.HTTPSPort, now, now)
	return err
}

// SetProxyHostState records the result of applying a proxy.
func (d *DB) SetProxyHostState(ctx context.Context, envID, state, message, hash string) error {
	now := micros(time.Now())
	res, err := d.ExecContext(ctx, d.q(`UPDATE proxy_hosts SET state = ?, message = ?, config_hash = ?, applied_at = ? WHERE environment_id = ?`),
		state, message, hash, now, envID)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// DeleteProxyHost removes the proxy record of an environment.
func (d *DB) DeleteProxyHost(ctx context.Context, envID string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM proxy_hosts WHERE environment_id = ?`), envID)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// ProxyRoute is a route of a proxy.
type ProxyRoute struct {
	ID            string
	EnvironmentID string
	Kind          string
	Hostname      string
	PathPrefix    string
	EntryPort     int
	TargetKind    string
	TargetProject string
	TargetService string
	TargetPort    int
	TLSMode       string
	CertDomain    string
	// Options is JSON (proxy.RouteOptions).
	Options string
	// BasicAuth is the sealed htpasswd content (nil: none).
	BasicAuth []byte
	Enabled   bool
	Source    string
	Note      string
	CreatedBy string
	CreatedAt time.Time
	UpdatedAt time.Time
}

const proxyRouteColumns = `id, environment_id, kind, hostname, path_prefix, entry_port, target_kind, target_project, target_service,
	target_port, tls_mode, cert_domain, options, basic_auth, enabled, source, note, created_by, created_at, updated_at`

func scanProxyRoute(row interface{ Scan(...any) error }) (ProxyRoute, error) {
	var (
		r                ProxyRoute
		created, updated int64
	)
	err := row.Scan(&r.ID, &r.EnvironmentID, &r.Kind, &r.Hostname, &r.PathPrefix, &r.EntryPort, &r.TargetKind, &r.TargetProject,
		&r.TargetService, &r.TargetPort, &r.TLSMode, &r.CertDomain, &r.Options, &r.BasicAuth, &r.Enabled, &r.Source, &r.Note,
		&r.CreatedBy, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.CreatedAt, r.UpdatedAt = fromMicros(created), fromMicros(updated)
	return r, nil
}

// ListProxyRoutes returns the routes of an environment ("" for all),
// ordered by hostname.
func (d *DB) ListProxyRoutes(ctx context.Context, envID string) ([]ProxyRoute, error) {
	q := `SELECT ` + proxyRouteColumns + ` FROM proxy_routes`
	var args []any
	if envID != "" {
		q += ` WHERE environment_id = ?`
		args = append(args, envID)
	}
	rows, err := d.QueryContext(ctx, d.q(q+` ORDER BY hostname, path_prefix, entry_port`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ProxyRoute
	for rows.Next() {
		r, err := scanProxyRoute(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetProxyRoute returns one route.
func (d *DB) GetProxyRoute(ctx context.Context, id string) (ProxyRoute, error) {
	return scanProxyRoute(d.QueryRowContext(ctx, d.q(`SELECT `+proxyRouteColumns+` FROM proxy_routes WHERE id = ?`), id))
}

// CreateProxyRoute inserts a route; ErrConflict when the hostname, path and
// port are taken on the host.
func (d *DB) CreateProxyRoute(ctx context.Context, r ProxyRoute) error {
	if r.Options == "" {
		r.Options = "{}"
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO proxy_routes (`+proxyRouteColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.EnvironmentID, r.Kind, r.Hostname, r.PathPrefix, r.EntryPort, r.TargetKind, r.TargetProject, r.TargetService,
		r.TargetPort, r.TLSMode, r.CertDomain, r.Options, r.BasicAuth, r.Enabled, r.Source, r.Note, r.CreatedBy,
		micros(r.CreatedAt), micros(r.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateProxyRoute writes all fields of a route except ID, creator and creation time.
func (d *DB) UpdateProxyRoute(ctx context.Context, r ProxyRoute) error {
	if r.Options == "" {
		r.Options = "{}"
	}
	res, err := d.ExecContext(ctx, d.q(`UPDATE proxy_routes SET environment_id = ?, kind = ?, hostname = ?, path_prefix = ?, entry_port = ?,
		target_kind = ?, target_project = ?, target_service = ?, target_port = ?, tls_mode = ?, cert_domain = ?, options = ?,
		basic_auth = ?, enabled = ?, source = ?, note = ?, updated_at = ? WHERE id = ?`),
		r.EnvironmentID, r.Kind, r.Hostname, r.PathPrefix, r.EntryPort, r.TargetKind, r.TargetProject, r.TargetService, r.TargetPort,
		r.TLSMode, r.CertDomain, r.Options, r.BasicAuth, r.Enabled, r.Source, r.Note, micros(r.UpdatedAt), r.ID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return expectOne(res)
}

// DeleteProxyRoute removes a route.
func (d *DB) DeleteProxyRoute(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM proxy_routes WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// ProxyCertificate is the last known state of a certificate on a host.
type ProxyCertificate struct {
	EnvironmentID string
	Name          string
	Resolver      string
	SANs          []string
	Issuer        string
	NotBefore     *time.Time
	NotAfter      *time.Time
	LastError     string
	ErrorAt       *time.Time
	// Notified remembers which warning was sent (e.g. "expiring:2027-01-05",
	// "failed:<hash>") so that it is sent once.
	Notified  string
	UpdatedAt time.Time
}

// ListProxyCertificates returns the certificates of an environment ("" for all).
func (d *DB) ListProxyCertificates(ctx context.Context, envID string) ([]ProxyCertificate, error) {
	q := `SELECT environment_id, name, resolver, sans, issuer, not_before, not_after, last_error, error_at, notified, updated_at
		FROM proxy_certificates`
	var args []any
	if envID != "" {
		q += ` WHERE environment_id = ?`
		args = append(args, envID)
	}
	rows, err := d.QueryContext(ctx, d.q(q+` ORDER BY name`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ProxyCertificate
	for rows.Next() {
		var (
			c             ProxyCertificate
			sans          string
			nb, na, errAt sql.NullInt64
			updated       int64
		)
		if err := rows.Scan(&c.EnvironmentID, &c.Name, &c.Resolver, &sans, &c.Issuer, &nb, &na, &c.LastError, &errAt, &c.Notified,
			&updated); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(sans), &c.SANs)
		c.NotBefore, c.NotAfter, c.ErrorAt, c.UpdatedAt = fromNullMicros(nb), fromNullMicros(na), fromNullMicros(errAt), fromMicros(updated)
		out = append(out, c)
	}
	return out, rows.Err()
}

// PutProxyCertificate creates or replaces the state of a certificate.
func (d *DB) PutProxyCertificate(ctx context.Context, c ProxyCertificate) error {
	if c.SANs == nil {
		c.SANs = []string{}
	}
	sans, _ := json.Marshal(c.SANs)
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO proxy_certificates (environment_id, name, resolver, sans, issuer, not_before, not_after,
			last_error, error_at, notified, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (environment_id, name) DO UPDATE SET resolver = excluded.resolver, sans = excluded.sans, issuer = excluded.issuer,
			not_before = excluded.not_before, not_after = excluded.not_after, last_error = excluded.last_error,
			error_at = excluded.error_at, notified = excluded.notified, updated_at = excluded.updated_at`),
		c.EnvironmentID, c.Name, c.Resolver, string(sans), c.Issuer, nullMicros(c.NotBefore), nullMicros(c.NotAfter), c.LastError,
		nullMicros(c.ErrorAt), c.Notified, micros(time.Now()))
	return err
}

// DeleteProxyCertificate forgets the state of a certificate.
func (d *DB) DeleteProxyCertificate(ctx context.Context, envID, name string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM proxy_certificates WHERE environment_id = ? AND name = ?`), envID, name)
	return err
}

// ACMEDNSProvider is a DNS provider for DNS-01 challenges.
type ACMEDNSProvider struct {
	ID       string
	Zone     string
	Provider string
	// Credentials are sealed (JSON map of lego variables).
	Credentials []byte
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ListACMEDNSProviders returns the DNS providers ordered by zone.
func (d *DB) ListACMEDNSProviders(ctx context.Context) ([]ACMEDNSProvider, error) {
	rows, err := d.QueryContext(ctx, `SELECT id, zone, provider, credentials, created_by, created_at, updated_at
		FROM acme_dns_providers ORDER BY zone`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ACMEDNSProvider
	for rows.Next() {
		var (
			p                ACMEDNSProvider
			created, updated int64
		)
		if err := rows.Scan(&p.ID, &p.Zone, &p.Provider, &p.Credentials, &p.CreatedBy, &created, &updated); err != nil {
			return nil, err
		}
		p.CreatedAt, p.UpdatedAt = fromMicros(created), fromMicros(updated)
		out = append(out, p)
	}
	return out, rows.Err()
}

// PutACMEDNSProvider creates or replaces the provider of a zone.
func (d *DB) PutACMEDNSProvider(ctx context.Context, p ACMEDNSProvider) error {
	now := micros(time.Now())
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO acme_dns_providers (id, zone, provider, credentials, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (zone) DO UPDATE SET provider = excluded.provider, credentials = excluded.credentials, updated_at = excluded.updated_at`),
		p.ID, p.Zone, p.Provider, p.Credentials, p.CreatedBy, now, now)
	return err
}

// DeleteACMEDNSProvider removes a DNS provider.
func (d *DB) DeleteACMEDNSProvider(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM acme_dns_providers WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// expectOne turns "no row changed" into ErrNotFound.
func expectOne(res sql.Result) error {
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}
