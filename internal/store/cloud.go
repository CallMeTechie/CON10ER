package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// CON10ER Cloud (0.11.0): tenants the shop creates for cloud subscriptions.

// Cloud tenant states.
const (
	CloudTrial     = "trial"
	CloudActive    = "active"
	CloudPastDue   = "past_due"
	CloudSuspended = "suspended"
	CloudReadOnly  = "read_only"
	CloudDeleted   = "deleted"
)

// CloudTenant is the subscription side of a cloud tenant.
type CloudTenant struct {
	TenantID         string
	Slug             string
	Name             string
	ExternalRef      string
	Plan             string
	LimitHosts       int // -1 = unlimited
	LimitUsers       int // -1 = unlimited
	LimitsOverridden bool
	State            string
	TrialEndsAt      *time.Time
	ReadOnlyUntil    *time.Time
	DeleteAt         *time.Time
	AdminUserID      string
	AdminEmail       string
	Reminded7dAt     *time.Time
	Reminded1dAt     *time.Time
	TrialNoticedAt   *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

const cloudColumns = `tenant_id, slug, name, external_ref, plan, limit_hosts, limit_users, limits_overridden, state,
	trial_ends_at, read_only_until, delete_at, admin_user_id, admin_email, reminded_7d_at, reminded_1d_at, trial_noticed_at,
	created_at, updated_at`

func scanCloud(row interface{ Scan(...any) error }) (CloudTenant, error) {
	var (
		c                               CloudTenant
		trial, ro, del, r7, r1, noticed sql.NullInt64
		created, updated                int64
	)
	err := row.Scan(&c.TenantID, &c.Slug, &c.Name, &c.ExternalRef, &c.Plan, &c.LimitHosts, &c.LimitUsers, &c.LimitsOverridden, &c.State,
		&trial, &ro, &del, &c.AdminUserID, &c.AdminEmail, &r7, &r1, &noticed, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return CloudTenant{}, ErrNotFound
	}
	if err != nil {
		return CloudTenant{}, err
	}
	c.TrialEndsAt, c.ReadOnlyUntil, c.DeleteAt = fromNullMicros(trial), fromNullMicros(ro), fromNullMicros(del)
	c.Reminded7dAt, c.Reminded1dAt, c.TrialNoticedAt = fromNullMicros(r7), fromNullMicros(r1), fromNullMicros(noticed)
	c.CreatedAt, c.UpdatedAt = fromMicros(created), fromMicros(updated)
	return c, nil
}

// CreateCloudTenant inserts the cloud row of a tenant. ErrConflict when the
// external reference is taken.
func (d *DB) CreateCloudTenant(ctx context.Context, c CloudTenant) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO cloud_tenants (`+cloudColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		c.TenantID, c.Slug, c.Name, c.ExternalRef, c.Plan, c.LimitHosts, c.LimitUsers, c.LimitsOverridden, c.State,
		nullMicros(c.TrialEndsAt), nullMicros(c.ReadOnlyUntil), nullMicros(c.DeleteAt), c.AdminUserID, c.AdminEmail,
		nullMicros(c.Reminded7dAt), nullMicros(c.Reminded1dAt), nullMicros(c.TrialNoticedAt), micros(c.CreatedAt), micros(c.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateCloudTenant writes every field of c except the IDs and the creation time.
func (d *DB) UpdateCloudTenant(ctx context.Context, c CloudTenant) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE cloud_tenants SET slug = ?, name = ?, plan = ?, limit_hosts = ?, limit_users = ?,
		limits_overridden = ?, state = ?, trial_ends_at = ?, read_only_until = ?, delete_at = ?, admin_user_id = ?, admin_email = ?,
		reminded_7d_at = ?, reminded_1d_at = ?, trial_noticed_at = ?, updated_at = ? WHERE tenant_id = ?`),
		c.Slug, c.Name, c.Plan, c.LimitHosts, c.LimitUsers, c.LimitsOverridden, c.State, nullMicros(c.TrialEndsAt),
		nullMicros(c.ReadOnlyUntil), nullMicros(c.DeleteAt), c.AdminUserID, c.AdminEmail, nullMicros(c.Reminded7dAt),
		nullMicros(c.Reminded1dAt), nullMicros(c.TrialNoticedAt), micros(c.UpdatedAt), c.TenantID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteCloudTenant removes the cloud row of a tenant (a failed creation).
func (d *DB) DeleteCloudTenant(ctx context.Context, tenantID string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_tenants WHERE tenant_id = ?`), tenantID)
	return err
}

// GetCloudTenant returns the cloud row of a tenant (also of a deleted one).
func (d *DB) GetCloudTenant(ctx context.Context, tenantID string) (CloudTenant, error) {
	return scanCloud(d.QueryRowContext(ctx, d.q(`SELECT `+cloudColumns+` FROM cloud_tenants WHERE tenant_id = ?`), tenantID))
}

// GetCloudTenantByRef returns the cloud tenant of an external reference.
func (d *DB) GetCloudTenantByRef(ctx context.Context, ref string) (CloudTenant, error) {
	return scanCloud(d.QueryRowContext(ctx, d.q(`SELECT `+cloudColumns+` FROM cloud_tenants WHERE external_ref = ?`), ref))
}

// CloudTenantFilter narrows ListCloudTenants ("" = any).
type CloudTenantFilter struct {
	ExternalRef string
	State       string
}

// ListCloudTenants returns cloud tenants, the newest first.
func (d *DB) ListCloudTenants(ctx context.Context, f CloudTenantFilter) ([]CloudTenant, error) {
	q, args := `SELECT `+cloudColumns+` FROM cloud_tenants WHERE 1 = 1`, []any{}
	if f.ExternalRef != "" {
		q += ` AND external_ref = ?`
		args = append(args, f.ExternalRef)
	}
	if f.State != "" {
		q += ` AND state = ?`
		args = append(args, f.State)
	}
	rows, err := d.QueryContext(ctx, d.q(q+` ORDER BY created_at DESC, slug`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudTenant
	for rows.Next() {
		c, err := scanCloud(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CloudState returns the state of a cloud tenant ("" for other tenants).
func (d *DB) CloudState(ctx context.Context, tenantID string) (string, error) {
	var st string
	err := d.QueryRowContext(ctx, d.q(`SELECT state FROM cloud_tenants WHERE tenant_id = ?`), tenantID).Scan(&st)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return st, err
}

// CloudUsage is what a cloud tenant counts against its limits.
type CloudUsage struct {
	// Hosts are connected hosts: agent hosts once enrolled, other hosts always.
	Hosts int
	// PendingHosts are agent hosts still waiting for their agent.
	PendingHosts int
	// Users are people (no service accounts) of the tenant.
	Users int
}

// CloudUsageOf counts the hosts and people of a tenant.
func (d *DB) CloudUsageOf(ctx context.Context, tenantID string) (CloudUsage, error) {
	var u CloudUsage
	err := d.QueryRowContext(ctx, d.q(`SELECT
		(SELECT COUNT(*) FROM environments WHERE tenant_id = ? AND (kind <> ? OR COALESCE(agent_cert_serial, '') <> '')),
		(SELECT COUNT(*) FROM environments WHERE tenant_id = ? AND kind = ? AND COALESCE(agent_cert_serial, '') = ''),
		(SELECT COUNT(*) FROM users WHERE tenant_id = ? AND kind = ?)`),
		tenantID, EnvironmentAgent, tenantID, EnvironmentAgent, tenantID, UserKindUser).Scan(&u.Hosts, &u.PendingHosts, &u.Users)
	return u, err
}

// SlugTaken reports whether a tenant uses slug.
func (d *DB) SlugTaken(ctx context.Context, slug string) (bool, error) {
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM tenants WHERE slug = ?`), slug).Scan(&n)
	return n > 0, err
}

// IdempotentAnswer is a stored answer to a request with an Idempotency-Key.
type IdempotentAnswer struct {
	Key      string
	BodyHash string
	Status   int
	Response string
	At       time.Time
}

// GetIdempotentAnswer returns the answer stored for key.
func (d *DB) GetIdempotentAnswer(ctx context.Context, key string) (IdempotentAnswer, error) {
	var (
		a  IdempotentAnswer
		at int64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT key, body_hash, status, response, created_at FROM cloud_idempotency WHERE key = ?`), key).
		Scan(&a.Key, &a.BodyHash, &a.Status, &a.Response, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.At = fromMicros(at)
	return a, err
}

// PutIdempotentAnswer stores an answer; a key stored meanwhile is kept.
func (d *DB) PutIdempotentAnswer(ctx context.Context, a IdempotentAnswer) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO cloud_idempotency (key, body_hash, status, response, created_at) VALUES (?, ?, ?, ?, ?)`),
		a.Key, a.BodyHash, a.Status, a.Response, micros(a.At))
	if isUniqueViolation(err) {
		return nil
	}
	return err
}

// PruneIdempotentAnswers deletes answers stored before t.
func (d *DB) PruneIdempotentAnswers(ctx context.Context, t time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_idempotency WHERE created_at < ?`), micros(t))
	return err
}

// tablesWithColumn lists the tables that have a column named col.
func (d *DB) tablesWithColumn(ctx context.Context, col string) ([]string, error) {
	q := `SELECT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) p WHERE m.type = 'table' AND p.name = ?`
	if d.Driver == "postgres" {
		q = `SELECT table_name FROM information_schema.columns WHERE table_schema = current_schema() AND column_name = $1`
	}
	rows, err := d.QueryContext(ctx, q, col)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(n, "sqlite_") && !strings.HasPrefix(n, "goose_") {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, rows.Err()
}

// purgeKept are tables PurgeTenant leaves alone: the audit log (its hash
// chain must stay whole), the tombstone of the cloud tenant and the tenant
// row itself (deleted last).
var purgeKept = []string{"audit_events", "cloud_tenants", "cloud_idempotency", "tenants"}

// PurgeTenant deletes a tenant with everything it owns: hosts with their
// rows, users with theirs, every row with its tenant_id and finally the
// tenant. The audit log stays. Rows are deleted in several passes, so the
// order of foreign keys does not matter.
func (d *DB) PurgeTenant(ctx context.Context, tenantID string) error {
	if tenantID == DefaultTenantID || tenantID == "" {
		return ErrConflict
	}
	ctx = Unscoped(ctx)
	type sel struct{ col, sub string }
	sels := []sel{
		{"environment_id", `SELECT id FROM environments WHERE tenant_id = ?`},
		{"env_id", `SELECT id FROM environments WHERE tenant_id = ?`},
		{"user_id", `SELECT id FROM users WHERE tenant_id = ?`},
		{"subject_id", `SELECT id FROM users WHERE tenant_id = ?`},
		{"tenant_id", ``},
	}
	type stmt struct{ table, query string }
	var stmts []stmt
	for _, s := range sels {
		tables, err := d.tablesWithColumn(ctx, s.col)
		if err != nil {
			return err
		}
		for _, t := range tables {
			if slices.Contains(purgeKept, t) || (t == "environments" && s.col != "tenant_id") || (t == "users" && s.col != "tenant_id") {
				continue
			}
			q := `DELETE FROM ` + t + ` WHERE ` + s.col + ` = ?`
			if s.sub != "" {
				q = `DELETE FROM ` + t + ` WHERE ` + s.col + ` IN (` + s.sub + `)`
			}
			stmts = append(stmts, stmt{t, q})
		}
	}
	// Hosts and users go after the rows that point at them.
	stmts = append(stmts, stmt{"environments", `DELETE FROM environments WHERE tenant_id = ?`},
		stmt{"users", `DELETE FROM users WHERE tenant_id = ?`})
	var last error
	for pass := 0; pass < 6; pass++ {
		last = nil
		for _, s := range stmts {
			if _, err := d.ExecContext(ctx, d.q(s.query), tenantID); err != nil {
				last = err
			}
		}
		if last == nil {
			break
		}
	}
	if last != nil {
		return last
	}
	if _, err := d.ExecContext(ctx, d.q(`DELETE FROM fullbackup_keys WHERE scope = ?`), FullBackupTenantScope(tenantID)); err != nil {
		return err
	}
	if _, err := d.ExecContext(ctx, d.q(`DELETE FROM fullbackup_schedules WHERE scope = ?`), FullBackupTenantScope(tenantID)); err != nil {
		return err
	}
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM tenants WHERE id = ?`), tenantID)
	return err
}
