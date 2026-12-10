package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	CreatedBy       string
	CreatedAt       time.Time
	UpdatedBy       string
	UpdatedAt       time.Time
}

const scanPolicyColumns = `id, scope, stack_id, label, enabled, critical_fixed, critical_unfixed, high_fixed, high_threshold,
	rescan_hours, admin_override, created_by, created_at, updated_by, updated_at`

func scanScanPolicy(row interface{ Scan(...any) error }) (ScanPolicy, error) {
	var (
		p                ScanPolicy
		stack            sql.NullString
		label            string
		created, updated int64
	)
	err := row.Scan(&p.ID, &p.Scope, &stack, &label, &p.Enabled, &p.CriticalFixed, &p.CriticalUnfixed, &p.HighFixed, &p.HighThreshold,
		&p.RescanHours, &p.AdminOverride, &p.CreatedBy, &created, &p.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.StackID = stack.String
	_ = json.Unmarshal([]byte(label), &p.Label)
	p.CreatedAt, p.UpdatedAt = fromMicros(created), fromMicros(updated)
	return p, nil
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
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		p.ID, p.Scope, nullString(p.StackID), labelJSON(p.Label), p.Enabled, p.CriticalFixed, p.CriticalUnfixed, p.HighFixed,
		p.HighThreshold, p.RescanHours, p.AdminOverride, p.CreatedBy, micros(p.CreatedAt), p.UpdatedBy, micros(p.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateScanPolicy changes the settings of a policy (not its scope).
func (d *DB) UpdateScanPolicy(ctx context.Context, p ScanPolicy) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE scan_policies SET label = ?, enabled = ?, critical_fixed = ?, critical_unfixed = ?,
		high_fixed = ?, high_threshold = ?, rescan_hours = ?, admin_override = ?, updated_by = ?, updated_at = ? WHERE id = ?`),
		labelJSON(p.Label), p.Enabled, p.CriticalFixed, p.CriticalUnfixed, p.HighFixed, p.HighThreshold, p.RescanHours, p.AdminOverride,
		p.UpdatedBy, micros(p.UpdatedAt), p.ID)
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
}

const scanExceptionColumns = `id, vuln_id, image, package, severity, reason, expires_at, created_by, created_at, updated_by, updated_at`

func scanScanException(row interface{ Scan(...any) error }) (ScanException, error) {
	var (
		x                         ScanException
		expires, created, updated int64
	)
	err := row.Scan(&x.ID, &x.VulnID, &x.Image, &x.Package, &x.Severity, &x.Reason, &expires, &x.CreatedBy, &created, &x.UpdatedBy, &updated)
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
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO scan_exceptions (`+scanExceptionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		x.ID, x.VulnID, x.Image, x.Package, x.Severity, x.Reason, micros(x.ExpiresAt), x.CreatedBy, micros(x.CreatedAt), x.UpdatedBy,
		micros(x.UpdatedAt))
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
type RegistryCredential struct {
	ID              string
	Host            string
	Username        string
	Secret          []byte // encrypted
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

//nolint:gosec // G101: column list, not a credential
const registryCredentialColumns = `id, host, username, secret, description, use_pulls, use_scans, label, ca_cert, ca_name, last_test_at, last_test_ok,
	last_test_message, created_by, created_at, updated_by, updated_at`

func scanRegistryCredential(row interface{ Scan(...any) error }) (RegistryCredential, error) {
	var (
		c                RegistryCredential
		label            string
		tested           sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&c.ID, &c.Host, &c.Username, &c.Secret, &c.Description, &c.UsePulls, &c.UseScans, &label, &c.CACert, &c.CAName, &tested,
		&c.LastTestOK, &c.LastTestMessage, &c.CreatedBy, &created, &c.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	_ = json.Unmarshal([]byte(label), &c.Label)
	c.LastTestAt, c.CreatedAt, c.UpdatedAt = fromNullMicros(tested), fromMicros(created), fromMicros(updated)
	return c, nil
}

// ListRegistryCredentials returns all registry credentials ordered by host.
func (d *DB) ListRegistryCredentials(ctx context.Context) ([]RegistryCredential, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+registryCredentialColumns+` FROM registry_credentials ORDER BY host`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []RegistryCredential
	for rows.Next() {
		c, err := scanRegistryCredential(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetRegistryCredential returns one credential.
func (d *DB) GetRegistryCredential(ctx context.Context, id string) (RegistryCredential, error) {
	return scanRegistryCredential(d.QueryRowContext(ctx, d.q(`SELECT `+registryCredentialColumns+` FROM registry_credentials WHERE id = ?`), id))
}

// CreateRegistryCredential inserts a credential; ErrConflict for a known host.
func (d *DB) CreateRegistryCredential(ctx context.Context, c RegistryCredential) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO registry_credentials (`+registryCredentialColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		c.ID, c.Host, c.Username, c.Secret, c.Description, c.UsePulls, c.UseScans, labelJSON(c.Label), c.CACert, c.CAName,
		nullMicros(c.LastTestAt), c.LastTestOK, c.LastTestMessage, c.CreatedBy, micros(c.CreatedAt), c.UpdatedBy, micros(c.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateRegistryCredential stores all editable fields of a credential.
func (d *DB) UpdateRegistryCredential(ctx context.Context, c RegistryCredential) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE registry_credentials SET host = ?, username = ?, secret = ?, description = ?, use_pulls = ?,
		use_scans = ?, label = ?, ca_cert = ?, ca_name = ?, updated_by = ?, updated_at = ? WHERE id = ?`),
		c.Host, c.Username, c.Secret, c.Description, c.UsePulls, c.UseScans, labelJSON(c.Label), c.CACert, c.CAName, c.UpdatedBy,
		micros(c.UpdatedAt), c.ID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// SetRegistryTestResult records the outcome of a login test.
func (d *DB) SetRegistryTestResult(ctx context.Context, id string, at time.Time, ok bool, msg string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE registry_credentials SET last_test_at = ?, last_test_ok = ?, last_test_message = ? WHERE id = ?`),
		micros(at), ok, msg, id)
	return err
}

// DeleteRegistryCredential removes a credential.
func (d *DB) DeleteRegistryCredential(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM registry_credentials WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}
