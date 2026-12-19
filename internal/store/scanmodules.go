package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Module run states (besides ScanRunning, ScanSucceeded, ScanFailed).
const (
	// ModuleRunUnchecked marks a deploy that went on without a check because
	// the quota of the licence was used up.
	ModuleRunUnchecked = "unchecked"
)

// ModuleRun is one run of a scanner module against a stack, an image or a host.
type ModuleRun struct {
	ID            string
	TenantID      string
	EnvironmentID string
	Module        string
	TargetKind    string // stack, image, host
	TargetID      string // stack ID, image reference or environment ID
	TargetName    string
	Status        string
	Source        string // manual, deploy, schedule, assistant
	JobID         string
	Tool          string
	ToolVersion   string
	StartedAt     time.Time
	FinishedAt    *time.Time
	Total         int
	Critical      int
	High          int
	Medium        int
	Low           int
	Summary       string // JSON
	Error         string
	CreatedBy     string
}

// ModuleFinding is one finding of a module run.
type ModuleFinding struct {
	RunID        string
	Seq          int
	RuleID       string
	Severity     string
	SeverityRank int
	Result       string // host check: pass, warn, fail, info, na
	Title        string
	Section      string
	Service      string
	Location     string
	Line         int
	Fingerprint  string
	Detail       string // JSON
}

// SbomPackage is a package of an SBOM run.
type SbomPackage struct {
	RunID        string
	Seq          int
	Name         string
	Version      string
	PkgType      string
	PURL         string
	Licenses     string // SPDX expressions or names, joined with " / "
	LicenseClass string // ok, review, none
	Family       string
	Image        string
}

const moduleRunColumns = `id, tenant_id, environment_id, module, target_kind, target_id, target_name, status, source, job_id, tool,
	tool_version, started_at, finished_at, total, critical, high, medium, low, summary, error, created_by`

func scanModuleRun(row interface{ Scan(...any) error }) (ModuleRun, error) {
	var (
		r        ModuleRun
		started  int64
		finished sql.NullInt64
	)
	err := row.Scan(&r.ID, &r.TenantID, &r.EnvironmentID, &r.Module, &r.TargetKind, &r.TargetID, &r.TargetName, &r.Status, &r.Source,
		&r.JobID, &r.Tool, &r.ToolVersion, &started, &finished, &r.Total, &r.Critical, &r.High, &r.Medium, &r.Low, &r.Summary, &r.Error,
		&r.CreatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.StartedAt, r.FinishedAt = fromMicros(started), fromNullMicros(finished)
	return r, nil
}

// CreateModuleRun inserts a module run.
func (d *DB) CreateModuleRun(ctx context.Context, r ModuleRun) error {
	if r.Summary == "" {
		r.Summary = "{}"
	}
	if r.TenantID == "" {
		r.TenantID = DefaultTenantID
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO module_scan_runs (`+moduleRunColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.TenantID, r.EnvironmentID, r.Module, r.TargetKind, r.TargetID, r.TargetName, r.Status, r.Source, r.JobID, r.Tool,
		r.ToolVersion, micros(r.StartedAt), nullMicros(r.FinishedAt), r.Total, r.Critical, r.High, r.Medium, r.Low, r.Summary, r.Error,
		r.CreatedBy)
	return err
}

// FinishModuleRun stores the outcome of a run with its findings and packages.
func (d *DB) FinishModuleRun(ctx context.Context, r ModuleRun, findings []ModuleFinding, packages []SbomPackage) error {
	if r.Summary == "" {
		r.Summary = "{}"
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, d.q(`UPDATE module_scan_runs SET status = ?, tool = ?, tool_version = ?, finished_at = ?, total = ?,
			critical = ?, high = ?, medium = ?, low = ?, summary = ?, error = ?, target_name = ? WHERE id = ?`),
			r.Status, r.Tool, r.ToolVersion, nullMicros(r.FinishedAt), r.Total, r.Critical, r.High, r.Medium, r.Low, r.Summary, r.Error,
			r.TargetName, r.ID)
		if err != nil {
			return err
		}
		if err := mustAffect(res); err != nil {
			return err
		}
		for _, q := range []string{`DELETE FROM module_findings WHERE run_id = ?`, `DELETE FROM sbom_packages WHERE run_id = ?`} {
			if _, err := tx.ExecContext(ctx, d.q(q), r.ID); err != nil {
				return err
			}
		}
		if len(findings) > 0 {
			stmt, err := tx.PrepareContext(ctx, d.q(`INSERT INTO module_findings (run_id, seq, rule_id, severity, severity_rank, result, title,
				section, service, location, line, fingerprint, detail) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`))
			if err != nil {
				return err
			}
			defer func() { _ = stmt.Close() }()
			for i, f := range findings {
				if f.Detail == "" {
					f.Detail = "{}"
				}
				if _, err := stmt.ExecContext(ctx, r.ID, i+1, f.RuleID, f.Severity, f.SeverityRank, f.Result, f.Title, f.Section, f.Service,
					f.Location, f.Line, f.Fingerprint, f.Detail); err != nil {
					return err
				}
			}
		}
		if len(packages) > 0 {
			stmt, err := tx.PrepareContext(ctx, d.q(`INSERT INTO sbom_packages (run_id, seq, name, version, pkg_type, purl, licenses,
				license_class, family, image) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`))
			if err != nil {
				return err
			}
			defer func() { _ = stmt.Close() }()
			for i, p := range packages {
				if _, err := stmt.ExecContext(ctx, r.ID, i+1, p.Name, p.Version, p.PkgType, p.PURL, p.Licenses, p.LicenseClass, p.Family,
					p.Image); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// GetModuleRun returns one module run.
func (d *DB) GetModuleRun(ctx context.Context, id string) (ModuleRun, error) {
	return scanModuleRun(d.QueryRowContext(ctx, d.q(`SELECT `+moduleRunColumns+` FROM module_scan_runs WHERE id = ?`), id))
}

// DeleteModuleRun removes a run with its findings.
func (d *DB) DeleteModuleRun(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM module_scan_runs WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// ModuleRunFilter selects module runs.
type ModuleRunFilter struct {
	EnvironmentIDs []string // nil: all, empty: none
	Module         string
	TargetID       string
	Status         string
	Limit, Offset  int
}

func (f ModuleRunFilter) where() (string, []any) {
	var (
		where []string
		args  []any
	)
	if f.EnvironmentIDs != nil {
		where = append(where, `environment_id IN (`+placeholders(len(f.EnvironmentIDs))+`)`)
		for _, id := range f.EnvironmentIDs {
			args = append(args, id)
		}
	}
	if f.Module != "" {
		where, args = append(where, `module = ?`), append(args, f.Module)
	}
	if f.TargetID != "" {
		where, args = append(where, `target_id = ?`), append(args, f.TargetID)
	}
	if f.Status != "" {
		where, args = append(where, `status = ?`), append(args, f.Status)
	}
	if len(where) == 0 {
		return "", nil
	}
	return ` WHERE ` + strings.Join(where, ` AND `), args
}

// ListModuleRuns returns module runs, newest first, and the total count.
func (d *DB) ListModuleRuns(ctx context.Context, f ModuleRunFilter) ([]ModuleRun, int, error) {
	if f.EnvironmentIDs != nil && len(f.EnvironmentIDs) == 0 {
		return nil, 0, nil
	}
	cond, args := f.where()
	var total int
	if err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM module_scan_runs`+cond), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+moduleRunColumns+` FROM module_scan_runs`+cond+
		` ORDER BY started_at DESC, id LIMIT ? OFFSET ?`), append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	var out []ModuleRun
	for rows.Next() {
		r, err := scanModuleRun(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// LatestModuleRuns returns the newest finished run (succeeded) per target of
// a module on the given hosts (nil: all hosts).
func (d *DB) LatestModuleRuns(ctx context.Context, envIDs []string, module string) ([]ModuleRun, error) {
	if envIDs != nil && len(envIDs) == 0 {
		return nil, nil
	}
	cond := ``
	args := []any{module, ScanSucceeded}
	if envIDs != nil {
		cond = ` AND environment_id IN (` + placeholders(len(envIDs)) + `)`
		for _, id := range envIDs {
			args = append(args, id)
		}
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+moduleRunColumns+` FROM module_scan_runs s WHERE module = ? AND status = ?`+cond+`
		AND started_at = (SELECT MAX(started_at) FROM module_scan_runs l WHERE l.environment_id = s.environment_id
			AND l.module = s.module AND l.target_id = s.target_id AND l.status = s.status)
		ORDER BY environment_id, target_name`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ModuleRun
	for rows.Next() {
		r, err := scanModuleRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ModuleFindingFilter selects findings of module runs.
type ModuleFindingFilter struct {
	MinSeverityRank int
	Result          string // host check result
	Search          string
	Limit, Offset   int
}

const moduleFindingColumns = `run_id, seq, rule_id, severity, severity_rank, result, title, section, service, location, line, fingerprint, detail`

// ListModuleFindings returns the findings of runs, most severe first, and the total.
func (d *DB) ListModuleFindings(ctx context.Context, runIDs []string, f ModuleFindingFilter) ([]ModuleFinding, int, error) {
	if len(runIDs) == 0 {
		return nil, 0, nil
	}
	where := []string{`run_id IN (` + placeholders(len(runIDs)) + `)`}
	var args []any
	for _, id := range runIDs {
		args = append(args, id)
	}
	if f.MinSeverityRank > 0 {
		where, args = append(where, `severity_rank >= ?`), append(args, f.MinSeverityRank)
	}
	if f.Result != "" {
		where, args = append(where, `result = ?`), append(args, f.Result)
	}
	if s := strings.ToLower(strings.TrimSpace(f.Search)); s != "" {
		like := "%" + s + "%"
		where = append(where, `(lower(rule_id) LIKE ? OR lower(title) LIKE ? OR lower(service) LIKE ? OR lower(location) LIKE ?)`)
		args = append(args, like, like, like, like)
	}
	cond := ` WHERE ` + strings.Join(where, ` AND `)
	var total int
	if err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM module_findings`+cond), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 1000
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+moduleFindingColumns+` FROM module_findings`+cond+
		` ORDER BY severity_rank DESC, section, rule_id, run_id, seq LIMIT ? OFFSET ?`), append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	var out []ModuleFinding
	for rows.Next() {
		var m ModuleFinding
		if err := rows.Scan(&m.RunID, &m.Seq, &m.RuleID, &m.Severity, &m.SeverityRank, &m.Result, &m.Title, &m.Section, &m.Service,
			&m.Location, &m.Line, &m.Fingerprint, &m.Detail); err != nil {
			return nil, 0, err
		}
		out = append(out, m)
	}
	return out, total, rows.Err()
}

// SbomFilter selects packages of SBOM runs.
type SbomFilter struct {
	Image         string
	Search        string
	LicenseClass  string
	Limit, Offset int
}

// ListSbomPackages returns packages of runs ordered by name, and the total.
func (d *DB) ListSbomPackages(ctx context.Context, runIDs []string, f SbomFilter) ([]SbomPackage, int, error) {
	if len(runIDs) == 0 {
		return nil, 0, nil
	}
	where := []string{`run_id IN (` + placeholders(len(runIDs)) + `)`}
	var args []any
	for _, id := range runIDs {
		args = append(args, id)
	}
	if f.Image != "" {
		where, args = append(where, `image = ?`), append(args, f.Image)
	}
	if f.LicenseClass != "" {
		where, args = append(where, `license_class = ?`), append(args, f.LicenseClass)
	}
	if s := strings.ToLower(strings.TrimSpace(f.Search)); s != "" {
		like := "%" + s + "%"
		where = append(where, `(lower(name) LIKE ? OR lower(licenses) LIKE ?)`)
		args = append(args, like, like)
	}
	cond := ` WHERE ` + strings.Join(where, ` AND `)
	var total int
	if err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM sbom_packages`+cond), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 100000
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT run_id, seq, name, version, pkg_type, purl, licenses, license_class, family, image
		FROM sbom_packages`+cond+` ORDER BY CASE license_class WHEN 'review' THEN 0 ELSE 1 END, lower(name), version, image
		LIMIT ? OFFSET ?`), append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	var out []SbomPackage
	for rows.Next() {
		var p SbomPackage
		if err := rows.Scan(&p.RunID, &p.Seq, &p.Name, &p.Version, &p.PkgType, &p.PURL, &p.Licenses, &p.LicenseClass, &p.Family,
			&p.Image); err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

// ModuleUsage is one counted scan of a module.
type ModuleUsage struct {
	ID            string
	TenantID      string
	Module        string
	EnvironmentID string
	TargetID      string
	TargetName    string
	Source        string
	RunID         string
	Billable      bool
	Overdraft     bool
	FreeReason    string
	PriceCents    int
	CreatedAt     time.Time
	CreatedBy     string
}

const moduleUsageColumns = `id, tenant_id, module, environment_id, target_id, target_name, source, run_id, billable, overdraft,
	free_reason, price_cents, created_at, created_by`

// AddModuleUsage records a counted scan.
func (d *DB) AddModuleUsage(ctx context.Context, u ModuleUsage) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO scan_module_usage (`+moduleUsageColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		u.ID, u.TenantID, u.Module, u.EnvironmentID, u.TargetID, u.TargetName, u.Source, u.RunID, u.Billable, u.Overdraft, u.FreeReason,
		u.PriceCents, micros(u.CreatedAt), u.CreatedBy)
	return err
}

// SetModuleUsageRun links a usage record to the run it paid for.
func (d *DB) SetModuleUsageRun(ctx context.Context, id, runID string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE scan_module_usage SET run_id = ? WHERE id = ?`), runID, id)
	return err
}

// ModuleUsageFilter selects usage records.
type ModuleUsageFilter struct {
	TenantID string // "": every tenant
	Module   string // "": every module
	TargetID string
	Source   string
	Since    time.Time
	Until    time.Time // zero: open
	// CountedOnly leaves out free records (they count against nothing).
	CountedOnly bool
	// OverdraftOnly counts only scans after the quota was used up.
	OverdraftOnly bool
}

func (f ModuleUsageFilter) where() (string, []any) {
	where := []string{`created_at >= ?`}
	args := []any{micros(f.Since)}
	if !f.Until.IsZero() {
		where, args = append(where, `created_at < ?`), append(args, micros(f.Until))
	}
	if f.TenantID != "" {
		where, args = append(where, `tenant_id = ?`), append(args, f.TenantID)
	}
	if f.Module != "" {
		where, args = append(where, `module = ?`), append(args, f.Module)
	}
	if f.TargetID != "" {
		where, args = append(where, `target_id = ?`), append(args, f.TargetID)
	}
	if f.Source != "" {
		where, args = append(where, `source = ?`), append(args, f.Source)
	}
	if f.CountedOnly {
		where = append(where, `free_reason = ''`)
	}
	if f.OverdraftOnly {
		where, args = append(where, `overdraft = ?`), append(args, true)
	}
	return ` WHERE ` + strings.Join(where, ` AND `), args
}

// CountModuleUsage counts usage records.
func (d *DB) CountModuleUsage(ctx context.Context, f ModuleUsageFilter) (int, error) {
	cond, args := f.where()
	var n int
	err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM scan_module_usage`+cond), args...).Scan(&n)
	return n, err
}

// ListModuleUsage returns usage records, oldest first.
func (d *DB) ListModuleUsage(ctx context.Context, f ModuleUsageFilter) ([]ModuleUsage, error) {
	cond, args := f.where()
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+moduleUsageColumns+` FROM scan_module_usage`+cond+` ORDER BY created_at, id`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ModuleUsage
	for rows.Next() {
		var (
			u       ModuleUsage
			created int64
		)
		if err := rows.Scan(&u.ID, &u.TenantID, &u.Module, &u.EnvironmentID, &u.TargetID, &u.TargetName, &u.Source, &u.RunID, &u.Billable,
			&u.Overdraft, &u.FreeReason, &u.PriceCents, &created, &u.CreatedBy); err != nil {
			return nil, err
		}
		u.CreatedAt = fromMicros(created)
		out = append(out, u)
	}
	return out, rows.Err()
}

// Module offer modes.
const (
	ModuleModeNone    = "none"
	ModuleModeFree    = "free"
	ModuleModeFlat    = "flat"
	ModuleModePerScan = "per_scan"
)

// ModuleOffer is what the operator offers a tenant for one module.
type ModuleOffer struct {
	TenantID        string
	Module          string
	Mode            string
	PriceCents      int
	Booked          bool
	BookedAt        *time.Time
	BookedBy        string
	CancelAt        *time.Time
	MonthlyCapCents int
	UpdatedBy       string
	UpdatedAt       time.Time
}

const moduleOfferColumns = `tenant_id, module, mode, price_cents, booked, booked_at, booked_by, cancel_at, monthly_cap_cents, updated_by, updated_at`

func scanModuleOffer(row interface{ Scan(...any) error }) (ModuleOffer, error) {
	var (
		o              ModuleOffer
		booked, cancel sql.NullInt64
		updated        int64
	)
	err := row.Scan(&o.TenantID, &o.Module, &o.Mode, &o.PriceCents, &o.Booked, &booked, &o.BookedBy, &cancel, &o.MonthlyCapCents,
		&o.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return o, ErrNotFound
	}
	if err != nil {
		return o, err
	}
	o.BookedAt, o.CancelAt, o.UpdatedAt = fromNullMicros(booked), fromNullMicros(cancel), fromMicros(updated)
	return o, nil
}

// ListModuleOffers returns the offers of a tenant ("" every tenant).
func (d *DB) ListModuleOffers(ctx context.Context, tenantID string) ([]ModuleOffer, error) {
	q, args := `SELECT `+moduleOfferColumns+` FROM scan_module_offers`, []any{}
	if tenantID != "" {
		q, args = q+` WHERE tenant_id = ?`, append(args, tenantID)
	}
	rows, err := d.QueryContext(ctx, d.q(q+` ORDER BY tenant_id, module`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ModuleOffer
	for rows.Next() {
		o, err := scanModuleOffer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// GetModuleOffer returns the offer of a module for a tenant.
func (d *DB) GetModuleOffer(ctx context.Context, tenantID, module string) (ModuleOffer, error) {
	return scanModuleOffer(d.QueryRowContext(ctx, d.q(`SELECT `+moduleOfferColumns+` FROM scan_module_offers WHERE tenant_id = ? AND module = ?`),
		tenantID, module))
}

// SaveModuleOffer inserts or replaces the offer of a module for a tenant.
func (d *DB) SaveModuleOffer(ctx context.Context, o ModuleOffer) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM scan_module_offers WHERE tenant_id = ? AND module = ?`), o.TenantID, o.Module); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO scan_module_offers (`+moduleOfferColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			o.TenantID, o.Module, o.Mode, o.PriceCents, o.Booked, nullMicros(o.BookedAt), o.BookedBy, nullMicros(o.CancelAt), o.MonthlyCapCents,
			o.UpdatedBy, micros(o.UpdatedAt))
		return err
	})
}
