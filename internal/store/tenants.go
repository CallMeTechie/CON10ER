package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// DefaultTenantID is the tenant every installation has ("Standard"); data
// from before 0.4.0 belongs to it.
const DefaultTenantID = "default"

// Tenant statuses.
const (
	TenantActive    = "active"
	TenantSuspended = "suspended"
)

type tenantCtxKey struct{}

type tenantScope struct {
	id string
}

// WithTenant scopes ctx to one tenant: the store then only reads rows of
// that tenant from tenant-owned tables and writes new rows into it. The
// server sets it for every request from the active tenant of the principal.
func WithTenant(ctx context.Context, tenantID string) context.Context {
	if tenantID == "" {
		return Unscoped(ctx)
	}
	return context.WithValue(ctx, tenantCtxKey{}, tenantScope{id: tenantID})
}

// Unscoped removes the tenant scope (platform view, background work and
// lookups that must see every tenant, e.g. computing permissions).
func Unscoped(ctx context.Context) context.Context {
	if _, ok := ctx.Value(tenantCtxKey{}).(tenantScope); !ok {
		return ctx
	}
	return context.WithValue(ctx, tenantCtxKey{}, tenantScope{})
}

// TenantFrom returns the tenant ctx is scoped to ("" and false when it is
// not scoped).
func TenantFrom(ctx context.Context) (string, bool) {
	s, ok := ctx.Value(tenantCtxKey{}).(tenantScope)
	if !ok || s.id == "" {
		return "", false
	}
	return s.id, true
}

// tenantOf is the tenant new rows get: the scope of ctx, else the default tenant.
func tenantOf(ctx context.Context) string {
	if id, ok := TenantFrom(ctx); ok {
		return id
	}
	return DefaultTenantID
}

// tenantCond returns " AND <col> = ?" with its argument when ctx is scoped
// to a tenant, else nothing.
func tenantCond(ctx context.Context, col string) (string, []any) {
	if id, ok := TenantFrom(ctx); ok {
		return " AND " + col + " = ?", []any{id}
	}
	return "", nil
}

// Tenant is an organisation on this instance (M35).
type Tenant struct {
	ID           string
	Name         string
	Slug         string
	QuotaHosts   int
	QuotaStacks  int
	QuotaStorage int64
	Status       string
	ContactEmail string
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedBy    string
	UpdatedAt    time.Time
	// Provider marks a tenant that owns sub-tenants (0.6.0).
	Provider bool
	// ParentID is the provider a sub-tenant belongs to ("" for none).
	ParentID string
	// QuotaTenants is the number of sub-tenants a provider may have (0 = unlimited).
	QuotaTenants int
	// Kind is TenantKindStandard or TenantKindCloud (CON10ER Cloud, 0.11.0).
	Kind string
}

// Tenant kinds.
const (
	TenantKindStandard = "standard"
	// TenantKindCloud is a tenant the shop created for a CON10ER Cloud
	// subscription (cloud_tenants holds its plan and state).
	TenantKindCloud = "cloud"
)

const tenantColumns = `id, name, slug, quota_hosts, quota_stacks, quota_storage_bytes, status, contact_email,
	created_by, created_at, updated_by, updated_at, provider, parent_id, quota_tenants, kind`

func scanTenant(row interface{ Scan(...any) error }) (Tenant, error) {
	var (
		t                Tenant
		created, updated int64
	)
	err := row.Scan(&t.ID, &t.Name, &t.Slug, &t.QuotaHosts, &t.QuotaStacks, &t.QuotaStorage, &t.Status, &t.ContactEmail,
		&t.CreatedBy, &created, &t.UpdatedBy, &updated, &t.Provider, &t.ParentID, &t.QuotaTenants, &t.Kind)
	if errors.Is(err, sql.ErrNoRows) {
		return Tenant{}, ErrNotFound
	}
	if err != nil {
		return Tenant{}, err
	}
	t.CreatedAt, t.UpdatedAt = fromMicros(created), fromMicros(updated)
	return t, nil
}

// ListTenants returns every tenant in the order they were created, the default tenant last.
func (d *DB) ListTenants(ctx context.Context) ([]Tenant, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+tenantColumns+` FROM tenants ORDER BY id = 'default', created_at, lower(name)`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Tenant
	for rows.Next() {
		t, err := scanTenant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTenant returns one tenant by ID.
func (d *DB) GetTenant(ctx context.Context, id string) (Tenant, error) {
	return scanTenant(d.QueryRowContext(ctx, d.q(`SELECT `+tenantColumns+` FROM tenants WHERE id = ?`), id))
}

// CreateTenant inserts a tenant. ErrConflict when the slug is taken.
func (d *DB) CreateTenant(ctx context.Context, t Tenant) error {
	if t.Status == "" {
		t.Status = TenantActive
	}
	if t.Kind == "" {
		t.Kind = TenantKindStandard
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO tenants (`+tenantColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		t.ID, t.Name, t.Slug, t.QuotaHosts, t.QuotaStacks, t.QuotaStorage, t.Status, t.ContactEmail,
		t.CreatedBy, micros(t.CreatedAt), t.UpdatedBy, micros(t.UpdatedAt), t.Provider, t.ParentID, t.QuotaTenants, t.Kind)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateTenant writes name, quotas, status and contact of t.
func (d *DB) UpdateTenant(ctx context.Context, t Tenant) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE tenants SET name = ?, quota_hosts = ?, quota_stacks = ?, quota_storage_bytes = ?,
		status = ?, contact_email = ?, updated_by = ?, updated_at = ?, provider = ?, quota_tenants = ? WHERE id = ?`),
		t.Name, t.QuotaHosts, t.QuotaStacks, t.QuotaStorage, t.Status, t.ContactEmail, t.UpdatedBy, micros(t.UpdatedAt),
		t.Provider, t.QuotaTenants, t.ID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// ErrTenantNotEmpty is returned when a tenant that still owns hosts or
// users is deleted.
var ErrTenantNotEmpty = errors.New("tenant still has hosts or users")

// DeleteTenant removes an empty tenant (no hosts, no users) together with
// its remaining configuration.
func (d *DB) DeleteTenant(ctx context.Context, id string) error {
	if id == DefaultTenantID {
		return ErrConflict
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT (SELECT COUNT(*) FROM environments WHERE tenant_id = ?) +
			(SELECT COUNT(*) FROM users WHERE tenant_id = ?)`), id, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrTenantNotEmpty
		}
		// A provider keeps its sub-tenants: they must go first.
		if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM tenants WHERE parent_id = ?`), id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrTenantNotEmpty
		}
		for _, q := range []string{
			`DELETE FROM identity_providers WHERE tenant_id = ?`,
			`DELETE FROM role_bindings WHERE tenant_id = ?`,
			`DELETE FROM user_groups WHERE tenant_id = ?`,
			`DELETE FROM vault_entries WHERE tenant_id = ?`,
			`DELETE FROM notification_rules WHERE tenant_id = ?`,
			`DELETE FROM notification_channels WHERE tenant_id = ?`,
			`DELETE FROM approval_grants WHERE tenant_id = ?`,
			`DELETE FROM app_catalog_sources WHERE tenant_id = ?`,
			`DELETE FROM tenant_settings WHERE tenant_id = ?`,
			`DELETE FROM maintenance_windows WHERE tenant_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, d.q(q), id); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, d.q(`DELETE FROM tenants WHERE id = ?`), id)
		if err != nil {
			return err
		}
		return mustAffect(res)
	})
}

// TenantUsage counts what a tenant uses.
type TenantUsage struct {
	Hosts, Stacks, Users, Addresses int
	// StorageBytes is the backup storage the tenant's repositories report (restic statistics).
	StorageBytes int64
}

// TenantUsages returns the usage of every tenant.
func (d *DB) TenantUsages(ctx context.Context) (map[string]TenantUsage, error) {
	out := map[string]TenantUsage{}
	for _, c := range []struct {
		query string
		set   func(*TenantUsage, int64)
	}{
		{`SELECT tenant_id, COUNT(*) FROM environments WHERE kind <> '` + EnvironmentCloud + `' GROUP BY tenant_id`, func(u *TenantUsage, n int64) { u.Hosts = int(n) }},
		{`SELECT tenant_id, COUNT(*) FROM stacks GROUP BY tenant_id`, func(u *TenantUsage, n int64) { u.Stacks = int(n) }},
		{`SELECT tenant_id, COUNT(*) FROM users GROUP BY tenant_id`, func(u *TenantUsage, n int64) { u.Users = int(n) }},
		{`SELECT tenant_id, COUNT(*) FROM tenant_addresses GROUP BY tenant_id`, func(u *TenantUsage, n int64) { u.Addresses = int(n) }},
		{`SELECT tenant_id, COALESCE(SUM(usage_repo_size), 0) FROM backup_repositories GROUP BY tenant_id`, func(u *TenantUsage, n int64) { u.StorageBytes = n }},
	} {
		rows, err := d.QueryContext(ctx, c.query)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				id string
				n  int64
			)
			if err := rows.Scan(&id, &n); err != nil {
				_ = rows.Close()
				return nil, err
			}
			u := out[id]
			c.set(&u, n)
			out[id] = u
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// EnvironmentTenants maps every environment to its tenant.
func (d *DB) EnvironmentTenants(ctx context.Context) (map[string]string, error) {
	rows, err := d.QueryContext(ctx, `SELECT id, tenant_id FROM environments`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var id, t string
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// ErrForeignReferences is returned when a host cannot move to another
// tenant because its stacks or backups use objects of its current tenant.
var ErrForeignReferences = errors.New("host uses objects of its current tenant")

// AssignEnvironment moves a host to a tenant. Rows on the host (stacks,
// schedules, backup policies, routes, gateways) follow by trigger; role
// bindings scoped to the host are removed because they belong to people of
// the old tenant. It refuses (ErrForeignReferences) while stacks of the
// host use Git credentials or backup policies use backup targets of
// another tenant than the new one.
func (d *DB) AssignEnvironment(ctx context.Context, envID, tenantID string, at time.Time) (removedBindings int, err error) {
	err = d.InTx(ctx, func(tx *sql.Tx) error {
		var cur string
		if err := tx.QueryRowContext(ctx, d.q(`SELECT tenant_id FROM environments WHERE id = ?`), envID).Scan(&cur); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if cur == tenantID {
			return nil
		}
		var refs int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT
			(SELECT COUNT(*) FROM stack_git g JOIN stacks s ON s.id = g.stack_id JOIN vault_entries c ON c.id = g.credential_id
			 WHERE s.environment_id = ? AND c.tenant_id <> ?) +
			(SELECT COUNT(*) FROM stack_secrets x JOIN stacks s ON s.id = x.stack_id JOIN vault_entries c ON c.id = x.vault_entry_id
			 WHERE s.environment_id = ? AND c.tenant_id <> ?) +
			(SELECT COUNT(*) FROM backup_policies p JOIN backup_repositories r ON r.id = p.repository_id
			 WHERE p.environment_id = ? AND r.tenant_id <> ?)`), envID, tenantID, envID, tenantID, envID, tenantID).Scan(&refs); err != nil {
			return err
		}
		if refs > 0 {
			return ErrForeignReferences
		}
		res, err := tx.ExecContext(ctx, d.q(`DELETE FROM role_bindings WHERE environment_id = ?`), envID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		removedBindings = int(n)
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM group_mappings WHERE environment_id = ?`), envID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`UPDATE backup_repositories SET environment_id = NULL WHERE environment_id = ? AND tenant_id <> ?`),
			envID, tenantID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, d.q(`UPDATE environments SET tenant_id = ?, assigned_at = ? WHERE id = ?`), tenantID, micros(at), envID); err != nil {
			return err
		}
		// The stacks that came along must fit the plan of a cloud tenant.
		return d.CheckTenantStacks(ctx, tx, tenantID, 0)
	})
	return removedBindings, err
}

// TenantAddress is a public IP address of a tenant.
type TenantAddress struct {
	ID          string
	TenantID    string
	IP          string
	Family      string // ipv4 or ipv6
	Interface   string
	VerifiedAt  *time.Time
	CheckStatus string // ok, missing, unchecked
	CheckedAt   *time.Time
	CreatedBy   string
	CreatedAt   time.Time
}

// Address check results.
const (
	AddressOK        = "ok"
	AddressMissing   = "missing"
	AddressUnchecked = "unchecked"
)

const addressColumns = `id, tenant_id, ip, family, interface, verified_at, check_status, checked_at, created_by, created_at`

func scanAddress(row interface{ Scan(...any) error }) (TenantAddress, error) {
	var (
		a                 TenantAddress
		verified, checked sql.NullInt64
		created           int64
	)
	err := row.Scan(&a.ID, &a.TenantID, &a.IP, &a.Family, &a.Interface, &verified, &a.CheckStatus, &checked, &a.CreatedBy, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return TenantAddress{}, ErrNotFound
	}
	if err != nil {
		return TenantAddress{}, err
	}
	a.VerifiedAt, a.CheckedAt, a.CreatedAt = fromNullMicros(verified), fromNullMicros(checked), fromMicros(created)
	return a, nil
}

// ListTenantAddresses returns the addresses of a tenant ("" for all) ordered by family and IP.
func (d *DB) ListTenantAddresses(ctx context.Context, tenantID string) ([]TenantAddress, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+addressColumns+` FROM tenant_addresses WHERE tenant_id = ? OR ? = ''
		ORDER BY family, ip`), tenantID, tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []TenantAddress
	for rows.Next() {
		a, err := scanAddress(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetTenantAddress returns one address.
func (d *DB) GetTenantAddress(ctx context.Context, id string) (TenantAddress, error) {
	return scanAddress(d.QueryRowContext(ctx, d.q(`SELECT `+addressColumns+` FROM tenant_addresses WHERE id = ?`), id))
}

// CreateTenantAddress inserts an address. ErrConflict when the IP is taken.
func (d *DB) CreateTenantAddress(ctx context.Context, a TenantAddress) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO tenant_addresses (`+addressColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		a.ID, a.TenantID, a.IP, a.Family, a.Interface, nullMicros(a.VerifiedAt), a.CheckStatus, nullMicros(a.CheckedAt),
		a.CreatedBy, micros(a.CreatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateTenantAddress changes the tenant of an address.
func (d *DB) UpdateTenantAddress(ctx context.Context, id, tenantID string) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE tenant_addresses SET tenant_id = ? WHERE id = ?`), tenantID, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// SetTenantAddressCheck records the result of a check.
func (d *DB) SetTenantAddressCheck(ctx context.Context, id, status, iface string, at time.Time) error {
	var verified any
	if status == AddressOK {
		verified = micros(at)
	}
	_, err := d.ExecContext(ctx, d.q(`UPDATE tenant_addresses SET check_status = ?, interface = ?, checked_at = ?,
		verified_at = COALESCE(?, verified_at) WHERE id = ?`), status, iface, micros(at), verified, id)
	return err
}

// DeleteTenantAddress removes an address.
func (d *DB) DeleteTenantAddress(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM tenant_addresses WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}
