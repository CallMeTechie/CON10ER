package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Kinds of vault entries (0.5.0).
const (
	VaultToken    = "token"
	VaultUserPass = "userpass"
	VaultSSH      = "ssh"
	VaultRegistry = "registry"
	VaultGit      = "git"
	VaultSecret   = "secret"
)

// AI access levels of a vault entry.
const (
	VaultAIOff   = "off"
	VaultAIRead  = "read"
	VaultAIWrite = "write"
)

// VaultEntry is one credential of a tenant. Secret holds the sealed value;
// no API returns it.
type VaultEntry struct {
	ID                 string
	TenantID           string
	Name               string
	Kind               string
	AuthMode           string // git: https or ssh
	Username           string
	Secret             []byte
	SealAAD            string // "" = "vault/<id>"
	ValueHash          string
	PublicKey          string
	KnownHosts         string
	Host               string // registry host
	Description        string
	Targets            []string
	AIAccess           string
	WriteNeedsApproval bool
	AIForBuiltin       bool
	AIForMCP           bool
	ExpiresAt          *time.Time
	RemindDays         int
	ExpiryNotifiedAt   *time.Time
	UsePulls           bool
	UseScans           bool
	HostLabel          []string
	CACert             string
	CAName             string
	LastTestAt         *time.Time
	LastTestOK         bool
	LastTestMessage    string
	Origin             string
	ValueChangedAt     time.Time
	ValueChangedBy     string
	LastUsedAt         *time.Time
	CreatedBy          string
	CreatedAt          time.Time
	UpdatedBy          string
	UpdatedAt          time.Time
}

// VaultAAD returns the additional data new values of entry id are sealed with.
func VaultAAD(id string) string { return "vault/" + id }

// AAD returns the additional data the value of e was sealed with.
func (e VaultEntry) AAD() string {
	if e.SealAAD != "" {
		return e.SealAAD
	}
	return VaultAAD(e.ID)
}

//nolint:gosec // G101: column list, not a credential
const vaultColumns = `id, tenant_id, name, kind, auth_mode, username, secret, seal_aad, value_hash, public_key, known_hosts, host,
	description, targets, ai_access, write_needs_approval, ai_for_builtin, ai_for_mcp, expires_at, remind_days, expiry_notified_at,
	use_pulls, use_scans, host_label, ca_cert, ca_name, last_test_at, last_test_ok, last_test_message, origin, value_changed_at,
	value_changed_by, last_used_at, created_by, created_at, updated_by, updated_at`

func scanVaultEntry(row interface{ Scan(...any) error }) (VaultEntry, error) {
	var (
		e                               VaultEntry
		targets, label                  string
		expires, notified, tested, used sql.NullInt64
		changed, created, updated       int64
	)
	err := row.Scan(&e.ID, &e.TenantID, &e.Name, &e.Kind, &e.AuthMode, &e.Username, &e.Secret, &e.SealAAD, &e.ValueHash, &e.PublicKey,
		&e.KnownHosts, &e.Host, &e.Description, &targets, &e.AIAccess, &e.WriteNeedsApproval, &e.AIForBuiltin, &e.AIForMCP, &expires,
		&e.RemindDays, &notified, &e.UsePulls, &e.UseScans, &label, &e.CACert, &e.CAName, &tested, &e.LastTestOK, &e.LastTestMessage,
		&e.Origin, &changed, &e.ValueChangedBy, &used, &e.CreatedBy, &created, &e.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	if err != nil {
		return e, err
	}
	_ = json.Unmarshal([]byte(targets), &e.Targets)
	_ = json.Unmarshal([]byte(label), &e.HostLabel)
	e.ExpiresAt, e.ExpiryNotifiedAt, e.LastTestAt, e.LastUsedAt = fromNullMicros(expires), fromNullMicros(notified),
		fromNullMicros(tested), fromNullMicros(used)
	e.ValueChangedAt, e.CreatedAt, e.UpdatedAt = fromMicros(changed), fromMicros(created), fromMicros(updated)
	return e, nil
}

func (d *DB) queryVaultEntries(ctx context.Context, query string, args ...any) ([]VaultEntry, error) {
	rows, err := d.QueryContext(ctx, d.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []VaultEntry
	for rows.Next() {
		e, err := scanVaultEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CreateVaultEntry inserts an entry into its tenant (e.TenantID, else the
// tenant of ctx). ErrConflict for a name (or registry host) already taken.
func (d *DB) CreateVaultEntry(ctx context.Context, e VaultEntry) error {
	if e.TenantID == "" {
		e.TenantID = tenantOf(ctx)
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO vault_entries (`+vaultColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
		?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		e.ID, e.TenantID, e.Name, e.Kind, e.AuthMode, e.Username, e.Secret, e.SealAAD, e.ValueHash, e.PublicKey, e.KnownHosts, e.Host,
		e.Description, jsonList(e.Targets), e.AIAccess, e.WriteNeedsApproval, e.AIForBuiltin, e.AIForMCP, nullMicros(e.ExpiresAt),
		e.RemindDays, nullMicros(e.ExpiryNotifiedAt), e.UsePulls, e.UseScans, jsonList(e.HostLabel), e.CACert, e.CAName,
		nullMicros(e.LastTestAt), e.LastTestOK, e.LastTestMessage, e.Origin, micros(e.ValueChangedAt), e.ValueChangedBy,
		nullMicros(e.LastUsedAt), e.CreatedBy, micros(e.CreatedAt), e.UpdatedBy, micros(e.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetVaultEntry returns one entry of the tenant of ctx.
func (d *DB) GetVaultEntry(ctx context.Context, id string) (VaultEntry, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanVaultEntry(d.QueryRowContext(ctx, d.q(`SELECT `+vaultColumns+` FROM vault_entries WHERE id = ?`+cond),
		append([]any{id}, args...)...))
}

// ListVaultEntries returns the entries of the tenant of ctx ordered by
// name; kinds limits them (none = all).
func (d *DB) ListVaultEntries(ctx context.Context, kinds ...string) ([]VaultEntry, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	if len(kinds) > 0 {
		cond += " AND kind IN (?" + strings.Repeat(", ?", len(kinds)-1) + ")"
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	return d.queryVaultEntries(ctx, `SELECT `+vaultColumns+` FROM vault_entries WHERE 1 = 1`+cond+` ORDER BY lower(name), name`, args...)
}

// ListVaultEntriesForEnvironment returns the entries of a kind that belong
// to the tenant of a host, whatever the scope of ctx (image pulls).
func (d *DB) ListVaultEntriesForEnvironment(ctx context.Context, envID, kind string) ([]VaultEntry, error) {
	return d.queryVaultEntries(ctx, `SELECT `+vaultColumns+` FROM vault_entries WHERE kind = ?
		AND tenant_id = COALESCE((SELECT tenant_id FROM environments WHERE id = ?), 'default') ORDER BY name`, kind, envID)
}

// UpdateVaultEntry stores every editable field of an entry, its value included.
func (d *DB) UpdateVaultEntry(ctx context.Context, e VaultEntry) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`UPDATE vault_entries SET name = ?, kind = ?, auth_mode = ?, username = ?, secret = ?, seal_aad = ?,
		value_hash = ?, public_key = ?, known_hosts = ?, host = ?, description = ?, targets = ?, ai_access = ?, write_needs_approval = ?,
		ai_for_builtin = ?, ai_for_mcp = ?, expires_at = ?, remind_days = ?, expiry_notified_at = ?, use_pulls = ?, use_scans = ?,
		host_label = ?, ca_cert = ?, ca_name = ?, value_changed_at = ?, value_changed_by = ?, updated_by = ?, updated_at = ?
		WHERE id = ?`+cond),
		append([]any{e.Name, e.Kind, e.AuthMode, e.Username, e.Secret, e.SealAAD, e.ValueHash, e.PublicKey, e.KnownHosts, e.Host,
			e.Description, jsonList(e.Targets), e.AIAccess, e.WriteNeedsApproval, e.AIForBuiltin, e.AIForMCP, nullMicros(e.ExpiresAt),
			e.RemindDays, nullMicros(e.ExpiryNotifiedAt), e.UsePulls, e.UseScans, jsonList(e.HostLabel), e.CACert, e.CAName,
			micros(e.ValueChangedAt), e.ValueChangedBy, e.UpdatedBy, micros(e.UpdatedAt), e.ID}, args...)...)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteVaultEntry removes an entry (with its usage log). Git sources and
// app catalogs using it lose the reference; stack secrets block the delete.
func (d *DB) DeleteVaultEntry(ctx context.Context, id string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM vault_entries WHERE id = ?`+cond), append([]any{id}, args...)...)
	if err != nil {
		if isForeignKeyViolation(err) {
			return ErrConflict
		}
		return err
	}
	return mustAffect(res)
}

func isForeignKeyViolation(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "foreign key") || strings.Contains(s, "23503")
}

// SetVaultTestResult records the outcome of a registry login test.
func (d *DB) SetVaultTestResult(ctx context.Context, id string, at time.Time, ok bool, msg string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE vault_entries SET last_test_at = ?, last_test_ok = ?, last_test_message = ? WHERE id = ?`),
		micros(at), ok, msg, id)
	return err
}

// MarkVaultExpiryNotified records that the expiry reminder of an entry went out.
func (d *DB) MarkVaultExpiryNotified(ctx context.Context, id string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE vault_entries SET expiry_notified_at = ? WHERE id = ?`), micros(at), id)
	return err
}

// VaultUsage is one line of the usage log of an entry.
type VaultUsage struct {
	ID           int64
	TenantID     string
	EntryID      string
	At           time.Time
	ActorKind    string // user, assistant, mcp, stack, system
	ActorName    string
	ActorDetail  string
	Action       string
	Mode         string // read, write, manage
	Target       string
	Outcome      string // ok, blocked, failed
	Reason       string
	ResourceType string
	ResourceID   string
	ResourceName string
}

// Usage outcomes.
const (
	VaultOutcomeOK      = "ok"
	VaultOutcomeBlocked = "blocked"
	VaultOutcomeFailed  = "failed"
)

// AddVaultUsage appends a line to the usage log of an entry; a successful
// use (not a management action) also updates the entry's last use. With dedupe, a successful line
// is left out when the same actor did the same within that time (polling).
func (d *DB) AddVaultUsage(ctx context.Context, u VaultUsage, dedupe time.Duration) error {
	if u.At.IsZero() {
		u.At = time.Now()
	}
	if u.TenantID == "" {
		if err := d.QueryRowContext(ctx, d.q(`SELECT tenant_id FROM vault_entries WHERE id = ?`), u.EntryID).Scan(&u.TenantID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
	}
	if u.Outcome == VaultOutcomeOK && u.Mode != "manage" {
		if _, err := d.ExecContext(ctx, d.q(`UPDATE vault_entries SET last_used_at = ? WHERE id = ?`), micros(u.At), u.EntryID); err != nil {
			return err
		}
		if dedupe > 0 {
			var n int
			err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM vault_usage WHERE entry_id = ? AND actor_kind = ? AND actor_name = ?
				AND action = ? AND outcome = ? AND at >= ?`), u.EntryID, u.ActorKind, u.ActorName, u.Action, u.Outcome,
				micros(u.At.Add(-dedupe))).Scan(&n)
			if err != nil {
				return err
			}
			if n > 0 {
				return nil
			}
		}
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO vault_usage (tenant_id, entry_id, at, actor_kind, actor_name, actor_detail, action, mode,
		target, outcome, reason, resource_type, resource_id, resource_name) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		u.TenantID, u.EntryID, micros(u.At), u.ActorKind, u.ActorName, u.ActorDetail, u.Action, u.Mode, u.Target, u.Outcome, u.Reason,
		u.ResourceType, u.ResourceID, u.ResourceName)
	return err
}

// ListVaultUsage returns the newest lines of the usage log of an entry.
func (d *DB) ListVaultUsage(ctx context.Context, entryID string, limit int) ([]VaultUsage, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT id, tenant_id, entry_id, at, actor_kind, actor_name, actor_detail, action, mode, target,
		outcome, reason, resource_type, resource_id, resource_name FROM vault_usage WHERE entry_id = ?`+cond+` ORDER BY at DESC, id DESC LIMIT ?`),
		append(append([]any{entryID}, args...), limit)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []VaultUsage
	for rows.Next() {
		var (
			u  VaultUsage
			at int64
		)
		if err := rows.Scan(&u.ID, &u.TenantID, &u.EntryID, &at, &u.ActorKind, &u.ActorName, &u.ActorDetail, &u.Action, &u.Mode,
			&u.Target, &u.Outcome, &u.Reason, &u.ResourceType, &u.ResourceID, &u.ResourceName); err != nil {
			return nil, err
		}
		u.At = fromMicros(at)
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountVaultUsageSince counts the uses (not management lines) of the tenant of ctx since t.
func (d *DB) CountVaultUsageSince(ctx context.Context, t time.Time) (int, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM vault_usage WHERE mode <> 'manage' AND at >= ?`+cond), append([]any{micros(t)}, args...)...).Scan(&n)
	return n, err
}

// PruneVaultUsage removes usage lines older than t.
func (d *DB) PruneVaultUsage(ctx context.Context, t time.Time) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM vault_usage WHERE at < ?`), micros(t))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// VaultSecretRef is a stack secret that refers to a vault entry.
type VaultSecretRef struct {
	EntryID       string
	StackID       string
	StackName     string
	EnvironmentID string
	SecretName    string
	Field         string
	UpdatedAt     time.Time
}

// VaultGitRef is a Git source (stack or app catalog) using a vault entry.
type VaultGitRef struct {
	EntryID       string
	Kind          string // stack or catalog
	ID            string
	Name          string
	Ref           string
	AutoDeploy    bool
	PollSeconds   int
	EnvironmentID string
}

// VaultSecretRefs returns the stack secrets referring to an entry ("" =
// to any entry of the tenant of ctx).
func (d *DB) VaultSecretRefs(ctx context.Context, entryID string) ([]VaultSecretRef, error) {
	cond, args := tenantCond(ctx, "s.tenant_id")
	q := `SELECT x.vault_entry_id, x.stack_id, s.name, s.environment_id, x.name, x.vault_field, x.updated_at
		FROM stack_secrets x JOIN stacks s ON s.id = x.stack_id WHERE x.vault_entry_id IS NOT NULL` + cond
	if entryID != "" {
		q += ` AND x.vault_entry_id = ?`
		args = append(args, entryID)
	}
	rows, err := d.QueryContext(ctx, d.q(q+` ORDER BY s.name, x.name`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []VaultSecretRef
	for rows.Next() {
		var (
			r  VaultSecretRef
			at int64
		)
		if err := rows.Scan(&r.EntryID, &r.StackID, &r.StackName, &r.EnvironmentID, &r.SecretName, &r.Field, &at); err != nil {
			return nil, err
		}
		r.UpdatedAt = fromMicros(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// VaultGitRefs returns the stacks and app catalogs whose Git source uses an
// entry ("" = any entry visible in ctx).
func (d *DB) VaultGitRefs(ctx context.Context, entryID string) ([]VaultGitRef, error) {
	scond, sargs := tenantCond(ctx, "s.tenant_id")
	ccond, cargs := tenantCond(ctx, "c.tenant_id")
	q := `SELECT g.credential_id, 'stack', s.id, s.name, g.ref, g.auto_deploy, g.poll_interval_seconds, s.environment_id
		FROM stack_git g JOIN stacks s ON s.id = g.stack_id WHERE g.credential_id IS NOT NULL` + scond
	args := sargs
	if entryID != "" {
		q += ` AND g.credential_id = ?`
		args = append(args, entryID)
	}
	q += ` UNION ALL SELECT c.credential_id, 'catalog', c.id, c.name, c.ref, FALSE, 0, '' FROM app_catalog_sources c
		WHERE c.credential_id IS NOT NULL` + ccond
	args = append(args, cargs...)
	if entryID != "" {
		q += ` AND c.credential_id = ?`
		args = append(args, entryID)
	}
	rows, err := d.QueryContext(ctx, d.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []VaultGitRef
	for rows.Next() {
		var r VaultGitRef
		if err := rows.Scan(&r.EntryID, &r.Kind, &r.ID, &r.Name, &r.Ref, &r.AutoDeploy, &r.PollSeconds, &r.EnvironmentID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// StackSecretsWithHash returns own-value stack secrets of the tenant of ctx
// whose keyed value hash is h (to find the same value in other stacks).
func (d *DB) StackSecretsWithHash(ctx context.Context, h string) ([]VaultSecretRef, error) {
	if h == "" {
		return nil, nil
	}
	cond, args := tenantCond(ctx, "s.tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT x.stack_id, s.name, s.environment_id, x.name, x.updated_at FROM stack_secrets x
		JOIN stacks s ON s.id = x.stack_id WHERE x.vault_entry_id IS NULL AND x.value_hash = ?`+cond+` ORDER BY s.name, x.name`),
		append([]any{h}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []VaultSecretRef
	for rows.Next() {
		var (
			r  VaultSecretRef
			at int64
		)
		if err := rows.Scan(&r.StackID, &r.StackName, &r.EnvironmentID, &r.SecretName, &at); err != nil {
			return nil, err
		}
		r.UpdatedAt = fromMicros(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// StackAppliedAt returns when the containers of a stack last took their
// configuration: the last deploy or successful recreate (nil = never).
func (d *DB) StackAppliedAt(ctx context.Context, stackID string) (*time.Time, error) {
	var deployed, recreated sql.NullInt64
	err := d.QueryRowContext(ctx, d.q(`SELECT s.deployed_at, (SELECT MAX(o.finished_at) FROM stack_operations o
		WHERE o.stack_id = s.id AND o.kind = 'recreate' AND o.status = 'succeeded') FROM stacks s WHERE s.id = ?`), stackID).
		Scan(&deployed, &recreated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if recreated.Valid && (!deployed.Valid || recreated.Int64 > deployed.Int64) {
		return fromNullMicros(recreated), nil
	}
	return fromNullMicros(deployed), nil
}

// InsertVaultUsage appends a line to the usage log and returns its id (no
// dedupe). A successful use also updates the entry's last use.
func (d *DB) InsertVaultUsage(ctx context.Context, u VaultUsage) (int64, error) {
	if u.At.IsZero() {
		u.At = time.Now()
	}
	if u.TenantID == "" {
		if err := d.QueryRowContext(ctx, d.q(`SELECT tenant_id FROM vault_entries WHERE id = ?`), u.EntryID).Scan(&u.TenantID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return 0, ErrNotFound
			}
			return 0, err
		}
	}
	if u.Outcome == VaultOutcomeOK && u.Mode != "manage" {
		if _, err := d.ExecContext(ctx, d.q(`UPDATE vault_entries SET last_used_at = ? WHERE id = ?`), micros(u.At), u.EntryID); err != nil {
			return 0, err
		}
	}
	var id int64
	err := d.QueryRowContext(ctx, d.q(`INSERT INTO vault_usage (tenant_id, entry_id, at, actor_kind, actor_name, actor_detail, action, mode,
		target, outcome, reason, resource_type, resource_id, resource_name) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`),
		u.TenantID, u.EntryID, micros(u.At), u.ActorKind, u.ActorName, u.ActorDetail, u.Action, u.Mode, u.Target, u.Outcome, u.Reason,
		u.ResourceType, u.ResourceID, u.ResourceName).Scan(&id)
	return id, err
}

// FinishVaultUsage records how a use ended: the action as done (e.g. with
// the number of the pull request), the outcome and a note.
func (d *DB) FinishVaultUsage(ctx context.Context, id int64, action, outcome, reason string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE vault_usage SET action = ?, outcome = ?, reason = COALESCE(NULLIF(?, ''), reason) WHERE id = ?`), action, outcome, reason, id)
	return err
}

// VaultUseCount counts the successful uses of an entry since t and how many of them wrote.
func (d *DB) VaultUseCount(ctx context.Context, entryID string, t time.Time) (total, writes int, err error) {
	err = d.QueryRowContext(ctx, d.q(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN mode = 'write' THEN 1 ELSE 0 END), 0) FROM vault_usage
		WHERE entry_id = ? AND outcome = 'ok' AND mode <> 'manage' AND at >= ?`), entryID, micros(t)).Scan(&total, &writes)
	return total, writes, err
}

// VaultResourceUse sums up the uses of one entry for one resource (e.g. a conversation).
type VaultResourceUse struct {
	EntryID string
	Uses    int
	Writes  int
	Blocked int
	LastAt  time.Time
}

// VaultUsesOfResource returns per entry how often it was used for a resource
// (resource type and id), in the tenant of ctx, most recent first.
func (d *DB) VaultUsesOfResource(ctx context.Context, resourceType, resourceID string) ([]VaultResourceUse, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT entry_id,
		COALESCE(SUM(CASE WHEN outcome = 'ok' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN outcome = 'ok' AND mode = 'write' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN outcome = 'blocked' THEN 1 ELSE 0 END), 0), MAX(at)
		FROM vault_usage WHERE resource_type = ? AND resource_id = ?`+cond+` GROUP BY entry_id ORDER BY MAX(at) DESC`),
		append([]any{resourceType, resourceID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []VaultResourceUse
	for rows.Next() {
		var (
			u  VaultResourceUse
			at int64
		)
		if err := rows.Scan(&u.EntryID, &u.Uses, &u.Writes, &u.Blocked, &at); err != nil {
			return nil, err
		}
		u.LastAt = fromMicros(at)
		out = append(out, u)
	}
	return out, rows.Err()
}
