package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// Scan policy scopes.
const (
	ScanScopeStack   = "stack"
	ScanScopeLabel   = "label"
	ScanScopeDefault = "default"
)

// Scan policy actions, ordered by strength.
const (
	ScanActionShow  = "show"
	ScanActionWarn  = "warn"
	ScanActionBlock = "block"
)

// DefaultScanPolicyID is the ID of the default policy created by the migration.
const DefaultScanPolicyID = "default"

// ScanPolicy decides how findings affect a deploy.
type ScanPolicy struct {
	ID              string
	Scope           string
	StackID         string   // scope stack
	Label           []string // scope label: selector terms
	Enabled         bool
	CriticalFixed   string
	CriticalUnfixed string
	HighFixed       string
	HighThreshold   int
	RescanHours     int
	AdminOverride   bool
	// ConfigActions maps rules of the configuration check to show, warn or
	// block (rules without an entry use their default).
	ConfigActions map[string]string
	// SecretsAction applies to secrets found in compose and .env files.
	SecretsAction string
	// RequireCheck blocks deploys that could not be checked (quota empty).
	RequireCheck bool
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedBy    string
	UpdatedAt    time.Time
}

const scanPolicyColumns = `id, scope, stack_id, label, enabled, critical_fixed, critical_unfixed, high_fixed, high_threshold,
	rescan_hours, admin_override, created_by, created_at, updated_by, updated_at, config_actions, secrets_action, require_check`

func scanScanPolicy(row interface{ Scan(...any) error }) (ScanPolicy, error) {
	var (
		p                ScanPolicy
		stack            sql.NullString
		label, actions   string
		created, updated int64
	)
	err := row.Scan(&p.ID, &p.Scope, &stack, &label, &p.Enabled, &p.CriticalFixed, &p.CriticalUnfixed, &p.HighFixed, &p.HighThreshold,
		&p.RescanHours, &p.AdminOverride, &p.CreatedBy, &created, &p.UpdatedBy, &updated, &actions, &p.SecretsAction, &p.RequireCheck)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.StackID = stack.String
	_ = json.Unmarshal([]byte(label), &p.Label)
	_ = json.Unmarshal([]byte(actions), &p.ConfigActions)
	if p.ConfigActions == nil {
		p.ConfigActions = map[string]string{}
	}
	p.CreatedAt, p.UpdatedAt = fromMicros(created), fromMicros(updated)
	return p, nil
}

func actionsJSON(m map[string]string) string {
	if m == nil {
		m = map[string]string{}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func secretsAction(a string) string {
	if a == "" {
		return ScanActionWarn
	}
	return a
}

func labelJSON(l []string) string {
	if l == nil {
		l = []string{}
	}
	b, _ := json.Marshal(l)
	return string(b)
}

// ListScanPolicies returns all policies.
func (d *DB) ListScanPolicies(ctx context.Context) ([]ScanPolicy, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+scanPolicyColumns+` FROM scan_policies ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ScanPolicy
	for rows.Next() {
		p, err := scanScanPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetScanPolicy returns one policy.
func (d *DB) GetScanPolicy(ctx context.Context, id string) (ScanPolicy, error) {
	return scanScanPolicy(d.QueryRowContext(ctx, d.q(`SELECT `+scanPolicyColumns+` FROM scan_policies WHERE id = ?`), id))
}

// CreateScanPolicy inserts a policy; ErrConflict if its scope is taken.
func (d *DB) CreateScanPolicy(ctx context.Context, p ScanPolicy) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO scan_policies (`+scanPolicyColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		p.ID, p.Scope, nullString(p.StackID), labelJSON(p.Label), p.Enabled, p.CriticalFixed, p.CriticalUnfixed, p.HighFixed,
		p.HighThreshold, p.RescanHours, p.AdminOverride, p.CreatedBy, micros(p.CreatedAt), p.UpdatedBy, micros(p.UpdatedAt),
		actionsJSON(p.ConfigActions), secretsAction(p.SecretsAction), p.RequireCheck)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateScanPolicy changes the settings of a policy (not its scope).
func (d *DB) UpdateScanPolicy(ctx context.Context, p ScanPolicy) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE scan_policies SET label = ?, enabled = ?, critical_fixed = ?, critical_unfixed = ?,
		high_fixed = ?, high_threshold = ?, rescan_hours = ?, admin_override = ?, updated_by = ?, updated_at = ?, config_actions = ?,
		secrets_action = ?, require_check = ? WHERE id = ?`),
		labelJSON(p.Label), p.Enabled, p.CriticalFixed, p.CriticalUnfixed, p.HighFixed, p.HighThreshold, p.RescanHours, p.AdminOverride,
		p.UpdatedBy, micros(p.UpdatedAt), actionsJSON(p.ConfigActions), secretsAction(p.SecretsAction), p.RequireCheck, p.ID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteScanPolicy removes a policy. The default policy cannot be removed.
func (d *DB) DeleteScanPolicy(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM scan_policies WHERE id = ? AND scope <> ?`), id, ScanScopeDefault)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// ScanException removes a finding from the evaluation until it expires.
type ScanException struct {
	ID        string
	VulnID    string
	Image     string
	Package   string
	Severity  string
	Reason    string
	ExpiresAt time.Time
	CreatedBy string
	CreatedAt time.Time
	UpdatedBy string
	UpdatedAt time.Time
	// Module is images (CVE in an image), config (rule in a stack: Image is
	// the stack, Package the service), secrets (VulnID is the fingerprint)
	// or host (check ID, Image is the host).
	Module string
	// FalsePositive marks a secret as false alarm.
	FalsePositive bool
}

// Exception modules.
const (
	ExceptionImages  = "images"
	ExceptionConfig  = "config"
	ExceptionSecrets = "secrets"
	ExceptionHost    = "host"
	// ExceptionKubernetes: rule (vuln_id) of the Kubernetes check on a
	// cluster (image = environment ID), package = object ("Deployment shop/api").
	ExceptionKubernetes = "kubernetes"
)

const scanExceptionColumns = `id, vuln_id, image, package, severity, reason, expires_at, created_by, created_at, updated_by, updated_at,
	module, false_positive`

func scanScanException(row interface{ Scan(...any) error }) (ScanException, error) {
	var (
		x                         ScanException
		expires, created, updated int64
	)
	err := row.Scan(&x.ID, &x.VulnID, &x.Image, &x.Package, &x.Severity, &x.Reason, &expires, &x.CreatedBy, &created, &x.UpdatedBy, &updated,
		&x.Module, &x.FalsePositive)
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	if err != nil {
		return x, err
	}
	x.ExpiresAt, x.CreatedAt, x.UpdatedAt = fromMicros(expires), fromMicros(created), fromMicros(updated)
	return x, nil
}

// ListScanExceptions returns all exceptions, the ones expiring last first.
func (d *DB) ListScanExceptions(ctx context.Context) ([]ScanException, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+scanExceptionColumns+` FROM scan_exceptions ORDER BY expires_at DESC, vuln_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ScanException
	for rows.Next() {
		x, err := scanScanException(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// GetScanException returns one exception.
func (d *DB) GetScanException(ctx context.Context, id string) (ScanException, error) {
	return scanScanException(d.QueryRowContext(ctx, d.q(`SELECT `+scanExceptionColumns+` FROM scan_exceptions WHERE id = ?`), id))
}

// CreateScanException inserts an exception.
func (d *DB) CreateScanException(ctx context.Context, x ScanException) error {
	if x.Module == "" {
		x.Module = ExceptionImages
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO scan_exceptions (`+scanExceptionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		x.ID, x.VulnID, x.Image, x.Package, x.Severity, x.Reason, micros(x.ExpiresAt), x.CreatedBy, micros(x.CreatedAt), x.UpdatedBy,
		micros(x.UpdatedAt), x.Module, x.FalsePositive)
	return err
}

// UpdateScanException changes reason, package and expiry.
func (d *DB) UpdateScanException(ctx context.Context, x ScanException) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE scan_exceptions SET package = ?, reason = ?, expires_at = ?, updated_by = ?, updated_at = ?
		WHERE id = ?`), x.Package, x.Reason, micros(x.ExpiresAt), x.UpdatedBy, micros(x.UpdatedAt), x.ID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteScanException removes an exception.
func (d *DB) DeleteScanException(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM scan_exceptions WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// RegistryCredential authenticates image pulls and scanners at a registry.
// Since 0.5.0 it is a view of a vault entry of kind registry; Secret is
// sealed with AAD.
type RegistryCredential struct {
	ID              string
	TenantID        string
	Name            string
	Host            string
	Username        string
	Secret          []byte // encrypted
	AAD             string
	Description     string
	UsePulls        bool
	UseScans        bool
	Label           []string
	CACert          string
	CAName          string
	LastTestAt      *time.Time
	LastTestOK      bool
	LastTestMessage string
	CreatedBy       string
	CreatedAt       time.Time
	UpdatedBy       string
	UpdatedAt       time.Time
}

func registryCredentialOf(e VaultEntry) RegistryCredential {
	return RegistryCredential{ID: e.ID, TenantID: e.TenantID, Name: e.Name, Host: e.Host, Username: e.Username, Secret: e.Secret,
		AAD: e.AAD(), Description: e.Description, UsePulls: e.UsePulls, UseScans: e.UseScans, Label: e.HostLabel, CACert: e.CACert,
		CAName: e.CAName, LastTestAt: e.LastTestAt, LastTestOK: e.LastTestOK, LastTestMessage: e.LastTestMessage,
		CreatedBy: e.CreatedBy, CreatedAt: e.CreatedAt, UpdatedBy: e.UpdatedBy, UpdatedAt: e.UpdatedAt}
}

func registryList(list []VaultEntry) []RegistryCredential {
	out := make([]RegistryCredential, 0, len(list))
	for _, e := range list {
		out = append(out, registryCredentialOf(e))
	}
	slices.SortFunc(out, func(a, b RegistryCredential) int { return strings.Compare(a.Host, b.Host) })
	return out
}

// ListRegistryCredentials returns the registry entries visible in ctx ordered by host.
func (d *DB) ListRegistryCredentials(ctx context.Context) ([]RegistryCredential, error) {
	list, err := d.ListVaultEntries(ctx, VaultRegistry)
	if err != nil {
		return nil, err
	}
	return registryList(list), nil
}

// ListRegistryCredentialsForEnvironment returns the registry entries of the
// tenant a host belongs to (image pulls, scans).
func (d *DB) ListRegistryCredentialsForEnvironment(ctx context.Context, envID string) ([]RegistryCredential, error) {
	list, err := d.ListVaultEntriesForEnvironment(ctx, envID, VaultRegistry)
	if err != nil {
		return nil, err
	}
	return registryList(list), nil
}

// GetRegistryCredential returns one credential.
func (d *DB) GetRegistryCredential(ctx context.Context, id string) (RegistryCredential, error) {
	e, err := d.GetVaultEntry(ctx, id)
	if err != nil {
		return RegistryCredential{}, err
	}
	if e.Kind != VaultRegistry {
		return RegistryCredential{}, ErrNotFound
	}
	return registryCredentialOf(e), nil
}

// CreateRegistryCredential inserts a credential; ErrConflict for a known host.
// The secret must be sealed with VaultAAD(c.ID).
func (d *DB) CreateRegistryCredential(ctx context.Context, c RegistryCredential) error {
	name := c.Name
	if name == "" {
		name = c.Host
	}
	target, _, _ := strings.Cut(c.Host, "/")
	return d.CreateVaultEntry(ctx, VaultEntry{ID: c.ID, TenantID: c.TenantID, Name: name, Kind: VaultRegistry, Username: c.Username,
		Secret: c.Secret, Host: c.Host, Description: c.Description, Targets: []string{target}, AIAccess: VaultAIOff,
		WriteNeedsApproval: true, AIForBuiltin: true, AIForMCP: true, UsePulls: c.UsePulls, UseScans: c.UseScans, HostLabel: c.Label,
		CACert: c.CACert, CAName: c.CAName, ValueChangedAt: c.CreatedAt, ValueChangedBy: c.CreatedBy, CreatedBy: c.CreatedBy,
		CreatedAt: c.CreatedAt, UpdatedBy: c.UpdatedBy, UpdatedAt: c.UpdatedAt})
}

// UpdateRegistryCredential stores all editable fields of a credential. A
// changed secret must be sealed with VaultAAD(c.ID) and c.AAD set to that.
func (d *DB) UpdateRegistryCredential(ctx context.Context, c RegistryCredential) error {
	e, err := d.GetVaultEntry(ctx, c.ID)
	if err != nil {
		return err
	}
	if e.Kind != VaultRegistry {
		return ErrNotFound
	}
	if c.AAD != e.AAD() || string(c.Secret) != string(e.Secret) {
		e.ValueChangedAt, e.ValueChangedBy, e.ValueHash, e.SealAAD = c.UpdatedAt, c.UpdatedBy, "", ""
		if c.AAD != VaultAAD(c.ID) {
			e.SealAAD = c.AAD
		}
	}
	if e.Name == e.Host {
		e.Name = c.Host
	}
	e.Host, e.Username, e.Secret, e.Description, e.UsePulls, e.UseScans = c.Host, c.Username, c.Secret, c.Description, c.UsePulls, c.UseScans
	e.HostLabel, e.CACert, e.CAName, e.UpdatedBy, e.UpdatedAt = c.Label, c.CACert, c.CAName, c.UpdatedBy, c.UpdatedAt
	return d.UpdateVaultEntry(ctx, e)
}

// SetRegistryTestResult records the outcome of a login test.
func (d *DB) SetRegistryTestResult(ctx context.Context, id string, at time.Time, ok bool, msg string) error {
	return d.SetVaultTestResult(ctx, id, at, ok, msg)
}

// DeleteRegistryCredential removes a credential.
func (d *DB) DeleteRegistryCredential(ctx context.Context, id string) error {
	if _, err := d.GetRegistryCredential(ctx, id); err != nil {
		return err
	}
	return d.DeleteVaultEntry(ctx, id)
}
