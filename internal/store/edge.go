package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// RouteUser is an account of a tenant that only opens routes of CON10ER
// Edge with the route login "users" (M30).
type RouteUser struct {
	ID           string
	TenantID     string
	Username     string
	Note         string
	PasswordHash string
	RouteIDs     []string
	ValidUntil   *time.Time
	Disabled     bool
	LastUsedAt   *time.Time
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Active reports whether the user may sign in at now.
func (u RouteUser) Active(now time.Time) bool {
	return !u.Disabled && (u.ValidUntil == nil || now.Before(*u.ValidUntil))
}

const routeUserColumns = `id, tenant_id, username, note, password_hash, route_ids, valid_until, disabled, last_used_at, created_by,
	created_at, updated_at`

func scanRouteUser(row interface{ Scan(...any) error }) (RouteUser, error) {
	var (
		u                RouteUser
		ids              string
		until, last      sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&u.ID, &u.TenantID, &u.Username, &u.Note, &u.PasswordHash, &ids, &until, &u.Disabled, &last, &u.CreatedBy,
		&created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	if err != nil {
		return u, err
	}
	_ = json.Unmarshal([]byte(ids), &u.RouteIDs)
	u.ValidUntil, u.LastUsedAt, u.CreatedAt, u.UpdatedAt = fromNullMicros(until), fromNullMicros(last), fromMicros(created), fromMicros(updated)
	return u, nil
}

// ListRouteUsers returns the route users of the tenant of ctx (all with an
// unscoped context), ordered by name.
func (d *DB) ListRouteUsers(ctx context.Context) ([]RouteUser, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+routeUserColumns+` FROM route_users WHERE 1 = 1`+cond+` ORDER BY username`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []RouteUser
	for rows.Next() {
		u, err := scanRouteUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// GetRouteUser returns one route user (in the tenant of ctx).
func (d *DB) GetRouteUser(ctx context.Context, id string) (RouteUser, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanRouteUser(d.QueryRowContext(ctx, d.q(`SELECT `+routeUserColumns+` FROM route_users WHERE id = ?`+cond), append([]any{id}, args...)...))
}

// FindRouteUser returns a route user by tenant and name.
func (d *DB) FindRouteUser(ctx context.Context, tenantID, username string) (RouteUser, error) {
	return scanRouteUser(d.QueryRowContext(ctx, d.q(`SELECT `+routeUserColumns+` FROM route_users WHERE tenant_id = ? AND username = ?`),
		tenantID, username))
}

// CreateRouteUser inserts a route user; ErrConflict when the name is taken in the tenant.
func (d *DB) CreateRouteUser(ctx context.Context, u RouteUser) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO route_users (`+routeUserColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		u.ID, u.TenantID, u.Username, u.Note, u.PasswordHash, jsonList(u.RouteIDs), nullMicros(u.ValidUntil), u.Disabled,
		nullMicros(u.LastUsedAt), u.CreatedBy, micros(u.CreatedAt), micros(u.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateRouteUser writes note, password hash, routes, validity and the
// disabled flag.
func (d *DB) UpdateRouteUser(ctx context.Context, u RouteUser) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE route_users SET note = ?, password_hash = ?, route_ids = ?, valid_until = ?, disabled = ?,
		updated_at = ? WHERE id = ?`), u.Note, u.PasswordHash, jsonList(u.RouteIDs), nullMicros(u.ValidUntil), u.Disabled,
		micros(u.UpdatedAt), u.ID)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// TouchRouteUser records a successful sign-in.
func (d *DB) TouchRouteUser(ctx context.Context, id string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE route_users SET last_used_at = ? WHERE id = ?`), micros(at), id)
	return err
}

// DeleteRouteUser removes a route user.
func (d *DB) DeleteRouteUser(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM route_users WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// EdgeAccess is one entry of the access log of CON10ER Edge.
type EdgeAccess struct {
	ID         int64
	At         time.Time
	TenantID   string
	RouteID    string
	Host       string
	Method     string
	Path       string
	Status     int
	DurationMS int
	Bytes      int64
	ClientIP   string
	LocalIP    string
	Note       string
}

// AddEdgeAccess stores entries of the access log in one transaction.
func (d *DB) AddEdgeAccess(ctx context.Context, list []EdgeAccess) error {
	if len(list) == 0 {
		return nil
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, d.q(`INSERT INTO edge_access_log (at, tenant_id, route_id, host, method, path, status,
		duration_ms, bytes, client_ip, local_ip, note) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`))
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, e := range list {
		if e.TenantID == "" {
			e.TenantID = DefaultTenantID
		}
		if _, err := stmt.ExecContext(ctx, micros(e.At), e.TenantID, e.RouteID, e.Host, e.Method, e.Path, e.Status, e.DurationMS,
			e.Bytes, e.ClientIP, e.LocalIP, e.Note); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// EdgeAccessFilter limits ListEdgeAccess.
type EdgeAccessFilter struct {
	Since   time.Time
	RouteID string
	Host    string
	Limit   int
}

// ListEdgeAccess returns entries of the tenant of ctx, newest first.
func (d *DB) ListEdgeAccess(ctx context.Context, f EdgeAccessFilter) ([]EdgeAccess, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	q := `SELECT id, at, tenant_id, route_id, host, method, path, status, duration_ms, bytes, client_ip, local_ip, note
		FROM edge_access_log WHERE at >= ?` + cond
	args = append([]any{micros(f.Since)}, args...)
	if f.RouteID != "" {
		q += ` AND route_id = ?`
		args = append(args, f.RouteID)
	}
	if f.Host != "" {
		q += ` AND host = ?`
		args = append(args, f.Host)
	}
	if f.Limit <= 0 || f.Limit > 5000 {
		f.Limit = 200
	}
	q += ` ORDER BY at DESC, id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := d.QueryContext(ctx, d.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []EdgeAccess
	for rows.Next() {
		var (
			e  EdgeAccess
			at int64
		)
		if err := rows.Scan(&e.ID, &at, &e.TenantID, &e.RouteID, &e.Host, &e.Method, &e.Path, &e.Status, &e.DurationMS, &e.Bytes,
			&e.ClientIP, &e.LocalIP, &e.Note); err != nil {
			return nil, err
		}
		e.At = fromMicros(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// PruneEdgeAccess deletes entries older than before.
func (d *DB) PruneEdgeAccess(ctx context.Context, before time.Time) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM edge_access_log WHERE at < ?`), micros(before))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ZoneTenant returns the tenant a DNS zone belongs to ("" when unknown).
func (d *DB) ZoneTenant(ctx context.Context, zoneID string) string {
	var t string
	if err := d.QueryRowContext(ctx, d.q(`SELECT tenant_id FROM dns_zones WHERE id = ?`), zoneID).Scan(&t); err != nil {
		return ""
	}
	return t
}
