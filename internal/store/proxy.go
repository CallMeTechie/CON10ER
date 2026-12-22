package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// ProxyRoute is a route (M25/M26), applied as a managed route in GateControl.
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
	// Options is JSON (routes.Options).
	Options string
	// RouteLogin switches on the route login of GateControl.
	RouteLogin bool
	// StripPrefix removes the path prefix of a path route before forwarding.
	StripPrefix bool
	// LoginMethod, LoginGroups and LoginMFA configure the route login of
	// CON10ER Edge (M30): "" or con10er (sign-in through CON10ER), users
	// (route users of the tenant).
	LoginMethod string
	LoginGroups []string
	LoginMFA    bool
	// RateLimit is requests per minute and client address with Edge
	// (0: the default, -1: none).
	RateLimit int
	// TenantID is the tenant of the host (read only).
	TenantID  string
	Enabled   bool
	Source    string
	Note      string
	CreatedBy string
	CreatedAt time.Time
	UpdatedAt time.Time
	// Sync is the result of the last sync with GateControl (not written
	// by Create and Update).
	Sync RouteSync
}

// RouteSync is the result of the last sync of a route with GateControl.
type RouteSync struct {
	// Status is pending, applied, unchanged, conflict, error or skipped.
	Status  string
	Code    string
	Message string
	// GCRouteID and UIURL point to the route in GateControl.
	GCRouteID int
	UIURL     string
	// Protection is JSON of what GateControl protects the route with.
	Protection string
	SyncedAt   *time.Time
}

const proxyRouteColumns = `id, environment_id, kind, hostname, path_prefix, entry_port, target_kind, target_project, target_service,
	target_port, tls_mode, options, route_login, strip_prefix, enabled, source, note, created_by, created_at, updated_at,
	login_method, login_groups, login_mfa, rate_limit`

const proxyRouteSyncColumns = `tenant_id, sync_status, sync_code, sync_message, gc_route_id, gc_ui_url, protection, synced_at`

func scanProxyRoute(row interface{ Scan(...any) error }) (ProxyRoute, error) {
	var (
		r                ProxyRoute
		created, updated int64
		synced           sql.NullInt64
		groups           string
	)
	err := row.Scan(&r.ID, &r.EnvironmentID, &r.Kind, &r.Hostname, &r.PathPrefix, &r.EntryPort, &r.TargetKind, &r.TargetProject,
		&r.TargetService, &r.TargetPort, &r.TLSMode, &r.Options, &r.RouteLogin, &r.StripPrefix, &r.Enabled, &r.Source, &r.Note,
		&r.CreatedBy, &created, &updated, &r.LoginMethod, &groups, &r.LoginMFA, &r.RateLimit, &r.TenantID, &r.Sync.Status, &r.Sync.Code, &r.Sync.Message, &r.Sync.GCRouteID, &r.Sync.UIURL,
		&r.Sync.Protection, &synced)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.CreatedAt, r.UpdatedAt, r.Sync.SyncedAt = fromMicros(created), fromMicros(updated), fromNullMicros(synced)
	_ = json.Unmarshal([]byte(groups), &r.LoginGroups)
	return r, nil
}

// ListProxyRoutes returns the routes of an environment ("" for all),
// ordered by hostname.
func (d *DB) ListProxyRoutes(ctx context.Context, envID string) ([]ProxyRoute, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	q := `SELECT ` + proxyRouteColumns + `, ` + proxyRouteSyncColumns + ` FROM proxy_routes WHERE 1 = 1` + cond
	if envID != "" {
		q += ` AND environment_id = ?`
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
	cond, args := tenantCond(ctx, "tenant_id")
	return scanProxyRoute(d.QueryRowContext(ctx, d.q(`SELECT `+proxyRouteColumns+`, `+proxyRouteSyncColumns+` FROM proxy_routes WHERE id = ?`+cond),
		append([]any{id}, args...)...))
}

// CreateProxyRoute inserts a route; ErrConflict when the hostname and path
// (HTTP), an alias or the entry port (TCP) are taken on any host.
func (d *DB) CreateProxyRoute(ctx context.Context, r ProxyRoute) error {
	if r.Options == "" {
		r.Options = "{}"
	}
	err := d.writeRoute(ctx, r, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO proxy_routes (`+proxyRouteColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			r.ID, r.EnvironmentID, r.Kind, r.Hostname, r.PathPrefix, r.EntryPort, r.TargetKind, r.TargetProject, r.TargetService,
			r.TargetPort, r.TLSMode, r.Options, r.RouteLogin, r.StripPrefix, r.Enabled, r.Source, r.Note, r.CreatedBy,
			micros(r.CreatedAt), micros(r.UpdatedAt), r.LoginMethod, jsonList(r.LoginGroups), r.LoginMFA, r.RateLimit)
		return err
	})
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateProxyRoute writes all fields of a route except ID, creator,
// creation time and the sync result; the sync status becomes pending.
func (d *DB) UpdateProxyRoute(ctx context.Context, r ProxyRoute) error {
	if r.Options == "" {
		r.Options = "{}"
	}
	err := d.writeRoute(ctx, r, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, d.q(`UPDATE proxy_routes SET environment_id = ?, kind = ?, hostname = ?, path_prefix = ?, entry_port = ?,
		target_kind = ?, target_project = ?, target_service = ?, target_port = ?, tls_mode = ?, options = ?,
		route_login = ?, strip_prefix = ?, enabled = ?, source = ?, note = ?, updated_at = ?, login_method = ?, login_groups = ?,
		login_mfa = ?, rate_limit = ?, sync_status = 'pending' WHERE id = ?`),
			r.EnvironmentID, r.Kind, r.Hostname, r.PathPrefix, r.EntryPort, r.TargetKind, r.TargetProject, r.TargetService, r.TargetPort,
			r.TLSMode, r.Options, r.RouteLogin, r.StripPrefix, r.Enabled, r.Source, r.Note, micros(r.UpdatedAt), r.LoginMethod,
			jsonList(r.LoginGroups), r.LoginMFA, r.RateLimit, r.ID)
		if err != nil {
			return err
		}
		return expectOne(res)
	})
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// SetProxyRouteSync stores the result of a sync with GateControl.
func (d *DB) SetProxyRouteSync(ctx context.Context, id string, s RouteSync) error {
	if s.Protection == "" {
		s.Protection = "{}"
	}
	res, err := d.ExecContext(ctx, d.q(`UPDATE proxy_routes SET sync_status = ?, sync_code = ?, sync_message = ?, gc_route_id = ?,
		gc_ui_url = ?, protection = ?, synced_at = ? WHERE id = ?`),
		s.Status, s.Code, s.Message, s.GCRouteID, s.UIURL, s.Protection, nullMicros(s.SyncedAt), id)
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

// ProxyCertificate is the last known state of a certificate in GateControl.
type ProxyCertificate struct {
	// Name is the hostname.
	Name string
	// Status is pending, valid, error or paused (as GateControl reports it).
	Status      string
	Issuer      string
	NotAfter    *time.Time
	LastError   string
	LastAttempt *time.Time
	// Notified remembers which warning was sent (e.g. "expiring:2027-01-05",
	// "failed:<time>") so that it is sent once.
	Notified  string
	UpdatedAt time.Time
}

// ListProxyCertificates returns the cached certificates ordered by name.
func (d *DB) ListProxyCertificates(ctx context.Context) ([]ProxyCertificate, error) {
	rows, err := d.QueryContext(ctx, `SELECT name, status, issuer, not_after, last_error, last_attempt, notified, updated_at
		FROM proxy_certificates ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ProxyCertificate
	for rows.Next() {
		var (
			c           ProxyCertificate
			na, attempt sql.NullInt64
			updated     int64
		)
		if err := rows.Scan(&c.Name, &c.Status, &c.Issuer, &na, &c.LastError, &attempt, &c.Notified, &updated); err != nil {
			return nil, err
		}
		c.NotAfter, c.LastAttempt, c.UpdatedAt = fromNullMicros(na), fromNullMicros(attempt), fromMicros(updated)
		out = append(out, c)
	}
	return out, rows.Err()
}

// PutProxyCertificate creates or replaces the state of a certificate.
func (d *DB) PutProxyCertificate(ctx context.Context, c ProxyCertificate) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO proxy_certificates (name, status, issuer, not_after, last_error, last_attempt, notified,
			updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (name) DO UPDATE SET status = excluded.status, issuer = excluded.issuer, not_after = excluded.not_after,
			last_error = excluded.last_error, last_attempt = excluded.last_attempt, notified = excluded.notified,
			updated_at = excluded.updated_at`),
		c.Name, c.Status, c.Issuer, nullMicros(c.NotAfter), c.LastError, nullMicros(c.LastAttempt), c.Notified, micros(time.Now()))
	return err
}

// DeleteProxyCertificate forgets the state of a certificate.
func (d *DB) DeleteProxyCertificate(ctx context.Context, name string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM proxy_certificates WHERE name = ?`), name)
	return err
}

// expectOne turns "no row changed" into ErrNotFound.
func expectOne(res sql.Result) error {
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}
