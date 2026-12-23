package store

import (
	"context"
	"database/sql"
	"errors"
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
	LimitStacks      int // -1 = unlimited
	LimitUsers       int // -1 = unlimited
	LimitsOverridden bool
	State            string
	StateSince       time.Time
	TrialEndsAt      *time.Time
	ReadOnlyUntil    *time.Time
	DeleteAt         *time.Time
	AdminUserID      string
	AdminEmail       string
	Reminded7dAt     *time.Time
	Reminded1dAt     *time.Time
	TrialNoticedAt   *time.Time
	// ContactEmail is the contract partner ("" = unknown): mailed before a
	// deletion like the admins. ContactLang is de or en.
	ContactEmail string
	ContactLang  string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

const cloudColumns = `tenant_id, slug, name, external_ref, plan, limit_stacks, limit_users, limits_overridden, state, state_since,
	trial_ends_at, read_only_until, delete_at, admin_user_id, admin_email, reminded_7d_at, reminded_1d_at, trial_noticed_at,
	created_at, updated_at, contact_email, contact_lang`

func scanCloud(row interface{ Scan(...any) error }) (CloudTenant, error) {
	var (
		c                               CloudTenant
		trial, ro, del, r7, r1, noticed sql.NullInt64
		since, created, updated         int64
	)
	err := row.Scan(&c.TenantID, &c.Slug, &c.Name, &c.ExternalRef, &c.Plan, &c.LimitStacks, &c.LimitUsers, &c.LimitsOverridden, &c.State, &since,
		&trial, &ro, &del, &c.AdminUserID, &c.AdminEmail, &r7, &r1, &noticed, &created, &updated,
		&c.ContactEmail, &c.ContactLang)
	if errors.Is(err, sql.ErrNoRows) {
		return CloudTenant{}, ErrNotFound
	}
	if err != nil {
		return CloudTenant{}, err
	}
	c.TrialEndsAt, c.ReadOnlyUntil, c.DeleteAt = fromNullMicros(trial), fromNullMicros(ro), fromNullMicros(del)
	c.Reminded7dAt, c.Reminded1dAt, c.TrialNoticedAt = fromNullMicros(r7), fromNullMicros(r1), fromNullMicros(noticed)
	c.StateSince, c.CreatedAt, c.UpdatedAt = fromMicros(since), fromMicros(created), fromMicros(updated)
	return c, nil
}

// CreateCloudTenant inserts the cloud row of a tenant. ErrConflict when the
// external reference is taken.
func (d *DB) CreateCloudTenant(ctx context.Context, c CloudTenant) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO cloud_tenants (`+cloudColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		c.TenantID, c.Slug, c.Name, c.ExternalRef, c.Plan, c.LimitStacks, c.LimitUsers, c.LimitsOverridden, c.State, micros(c.StateSince),
		nullMicros(c.TrialEndsAt), nullMicros(c.ReadOnlyUntil), nullMicros(c.DeleteAt), c.AdminUserID, c.AdminEmail,
		nullMicros(c.Reminded7dAt), nullMicros(c.Reminded1dAt), nullMicros(c.TrialNoticedAt), micros(c.CreatedAt), micros(c.UpdatedAt),
		c.ContactEmail, c.ContactLang)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateCloudTenant writes every field of c except the IDs and the creation time.
func (d *DB) UpdateCloudTenant(ctx context.Context, c CloudTenant) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE cloud_tenants SET slug = ?, name = ?, external_ref = ?, plan = ?, limit_stacks = ?, limit_users = ?,
		limits_overridden = ?, state = ?, state_since = ?, trial_ends_at = ?, read_only_until = ?, delete_at = ?, admin_user_id = ?, admin_email = ?,
		reminded_7d_at = ?, reminded_1d_at = ?, trial_noticed_at = ?, updated_at = ?,
		contact_email = ?, contact_lang = ? WHERE tenant_id = ?`),
		c.Slug, c.Name, c.ExternalRef, c.Plan, c.LimitStacks, c.LimitUsers, c.LimitsOverridden, c.State, micros(c.StateSince), nullMicros(c.TrialEndsAt),
		nullMicros(c.ReadOnlyUntil), nullMicros(c.DeleteAt), c.AdminUserID, c.AdminEmail, nullMicros(c.Reminded7dAt),
		nullMicros(c.Reminded1dAt), nullMicros(c.TrialNoticedAt), micros(c.UpdatedAt),
		c.ContactEmail, c.ContactLang, c.TenantID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// CloudDeleteMail is a mail before the deletion of a tenant that the mail
// server accepted.
type CloudDeleteMail struct {
	// Person is a user ID or "contact:" and the address of the contract partner.
	Person string
	Stage  string // 7d or 1d
	// DeleteAt is the date the mail names.
	DeleteAt time.Time
	SentAt   time.Time
}

// PutCloudDeleteMail notes a mail; it replaces an older one of the same stage.
func (d *DB) PutCloudDeleteMail(ctx context.Context, tenantID string, m CloudDeleteMail) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO cloud_delete_mails (tenant_id, person, stage, delete_at, sent_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (tenant_id, person, stage) DO UPDATE SET delete_at = excluded.delete_at, sent_at = excluded.sent_at`),
		tenantID, m.Person, m.Stage, micros(m.DeleteAt), micros(m.SentAt))
	return err
}

// ListCloudDeleteMails returns the mails noted for a tenant.
func (d *DB) ListCloudDeleteMails(ctx context.Context, tenantID string) ([]CloudDeleteMail, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT person, stage, delete_at, sent_at FROM cloud_delete_mails WHERE tenant_id = ?`), tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CloudDeleteMail
	for rows.Next() {
		var (
			m         CloudDeleteMail
			del, sent int64
		)
		if err := rows.Scan(&m.Person, &m.Stage, &del, &sent); err != nil {
			return nil, err
		}
		m.DeleteAt, m.SentAt = fromMicros(del), fromMicros(sent)
		out = append(out, m)
	}
	return out, rows.Err()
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

// GetCloudTenantBySlug returns the cloud tenant that uses a short name now;
// deleted ones (tombstones) do not count.
func (d *DB) GetCloudTenantBySlug(ctx context.Context, slug string) (CloudTenant, error) {
	return scanCloud(d.QueryRowContext(ctx, d.q(`SELECT `+cloudColumns+` FROM cloud_tenants WHERE slug = ? AND state <> ?
		ORDER BY created_at DESC LIMIT 1`), slug, CloudDeleted))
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
	// Stacks are all stacks of the tenant, CloudStacks those in CON10ER Cloud.
	Stacks, CloudStacks int
	// Hosts are connected own hosts: agent hosts once enrolled, other hosts
	// always; slots in CON10ER Cloud are no hosts.
	Hosts int
	// PendingHosts are agent hosts still waiting for their agent.
	PendingHosts int
	// Users are people (no service accounts) of the tenant.
	Users int
}

// CloudUsageOf counts the stacks, hosts and people of a tenant.
func (d *DB) CloudUsageOf(ctx context.Context, tenantID string) (CloudUsage, error) {
	var u CloudUsage
	err := d.QueryRowContext(ctx, d.q(`SELECT
		(SELECT COUNT(*) FROM environments WHERE tenant_id = ? AND kind <> ? AND (kind <> ? OR COALESCE(agent_cert_serial, '') <> '')),
		(SELECT COUNT(*) FROM environments WHERE tenant_id = ? AND kind = ? AND COALESCE(agent_cert_serial, '') = ''),
		(SELECT COUNT(*) FROM users WHERE tenant_id = ? AND kind = ?),
		(SELECT COUNT(*) FROM stacks WHERE tenant_id = ?),
		(SELECT COUNT(*) FROM stacks WHERE tenant_id = ? AND environment_id IN (SELECT env_id FROM cloud_slots))`),
		tenantID, EnvironmentCloud, EnvironmentAgent, tenantID, EnvironmentAgent, tenantID, UserKindUser, tenantID, tenantID).
		Scan(&u.Hosts, &u.PendingHosts, &u.Users, &u.Stacks, &u.CloudStacks)
	return u, err
}

// TenantRecordings returns the files of terminal recordings on the hosts of
// a tenant.
func (d *DB) TenantRecordings(ctx context.Context, tenantID string) ([]string, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT recording FROM terminal_sessions WHERE recording <> ''
		AND environment_id IN (SELECT id FROM environments WHERE tenant_id = ?)`), tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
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
