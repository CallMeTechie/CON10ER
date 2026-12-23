package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Scan run states.
const (
	ScanRunning   = "running"
	ScanSucceeded = "succeeded"
	ScanFailed    = "failed"
)

// ScanRun is one vulnerability scan of an image. Summary is JSON.
type ScanRun struct {
	ID             string
	EnvironmentID  string
	ImageRef       string
	ImageID        string
	ImageDigest    string
	Scanner        string
	ScannerImage   string
	ScannerVersion string
	DBVersion      string
	Status         string
	JobID          string
	StartedAt      time.Time
	FinishedAt     *time.Time
	Total          int
	Critical       int
	High           int
	Fixable        int
	Summary        string
	Error          string
	CreatedBy      string
}

// Vulnerability is one normalized finding of a scan.
type Vulnerability struct {
	VulnID           string
	PkgName          string
	PkgType          string
	InstalledVersion string
	FixedVersion     string
	Severity         string
	SeverityRank     int
	Title            string
	URL              string
	// Location is where the package sits in the image (file paths, comma-separated),
	// if the scanner reports it.
	Location string
}

const scanRunColumns = `id, environment_id, image_ref, image_id, image_digest, scanner, scanner_image, scanner_version, db_version,
	status, job_id, started_at, finished_at, total, critical, high, fixable, summary, error, created_by`

func scanScanRun(row interface{ Scan(...any) error }) (ScanRun, error) {
	var (
		r        ScanRun
		started  int64
		finished sql.NullInt64
	)
	err := row.Scan(&r.ID, &r.EnvironmentID, &r.ImageRef, &r.ImageID, &r.ImageDigest, &r.Scanner, &r.ScannerImage, &r.ScannerVersion,
		&r.DBVersion, &r.Status, &r.JobID, &started, &finished, &r.Total, &r.Critical, &r.High, &r.Fixable, &r.Summary, &r.Error, &r.CreatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.StartedAt, r.FinishedAt = fromMicros(started), fromNullMicros(finished)
	return r, nil
}

// CreateScanRun inserts a scan run.
func (d *DB) CreateScanRun(ctx context.Context, r ScanRun) error {
	if r.Summary == "" {
		r.Summary = "{}"
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO scan_runs (`+scanRunColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.EnvironmentID, r.ImageRef, r.ImageID, r.ImageDigest, r.Scanner, r.ScannerImage, r.ScannerVersion, r.DBVersion, r.Status,
		r.JobID, micros(r.StartedAt), nullMicros(r.FinishedAt), r.Total, r.Critical, r.High, r.Fixable, r.Summary, r.Error, r.CreatedBy)
	return err
}

// FinishScanRun stores the outcome of a scan together with its findings.
func (d *DB) FinishScanRun(ctx context.Context, r ScanRun, findings []Vulnerability) error {
	if r.Summary == "" {
		r.Summary = "{}"
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, d.q(`UPDATE scan_runs SET image_id = ?, image_digest = ?, scanner_image = ?, scanner_version = ?,
			db_version = ?, status = ?, finished_at = ?, total = ?, critical = ?, high = ?, fixable = ?, summary = ?, error = ? WHERE id = ?`),
			r.ImageID, r.ImageDigest, r.ScannerImage, r.ScannerVersion, r.DBVersion, r.Status, nullMicros(r.FinishedAt), r.Total, r.Critical,
			r.High, r.Fixable, r.Summary, r.Error, r.ID)
		if err != nil {
			return err
		}
		if err := mustAffect(res); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM vulnerabilities WHERE scan_run_id = ?`), r.ID); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, d.q(`INSERT INTO vulnerabilities (scan_run_id, vuln_id, pkg_name, pkg_type, installed_version,
			fixed_version, severity, severity_rank, title, url, location) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`))
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		for _, v := range findings {
			if _, err := stmt.ExecContext(ctx, r.ID, v.VulnID, v.PkgName, v.PkgType, v.InstalledVersion, v.FixedVersion, v.Severity,
				v.SeverityRank, v.Title, v.URL, v.Location); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetScanRun returns one scan run.
func (d *DB) GetScanRun(ctx context.Context, id string) (ScanRun, error) {
	return scanScanRun(d.QueryRowContext(ctx, d.q(`SELECT `+scanRunColumns+` FROM scan_runs WHERE id = ?`), id))
}

// ScanFilter selects scan runs.
type ScanFilter struct {
	EnvironmentIDs []string // nil: all; empty: none
	ImageRef       string
	Status         string
	Limit, Offset  int
}

// ListScanRuns returns scan runs, newest first, and the total count.
func (d *DB) ListScanRuns(ctx context.Context, f ScanFilter) ([]ScanRun, int, error) {
	if f.EnvironmentIDs != nil && len(f.EnvironmentIDs) == 0 {
		return nil, 0, nil
	}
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
	if f.ImageRef != "" {
		where, args = append(where, `image_ref = ?`), append(args, f.ImageRef)
	}
	if f.Status != "" {
		where, args = append(where, `status = ?`), append(args, f.Status)
	}
	cond := ""
	if len(where) > 0 {
		cond = ` WHERE ` + strings.Join(where, ` AND `)
	}
	var total int
	if err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM scan_runs`+cond), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+scanRunColumns+` FROM scan_runs`+cond+` ORDER BY started_at DESC, id LIMIT ? OFFSET ?`),
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	var out []ScanRun
	for rows.Next() {
		r, err := scanScanRun(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// LatestScans returns the newest successful scan per image of an environment.
func (d *DB) LatestScans(ctx context.Context, envID string) ([]ScanRun, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+scanRunColumns+` FROM scan_runs s WHERE environment_id = ? AND status = ?
		AND started_at = (SELECT MAX(started_at) FROM scan_runs l WHERE l.environment_id = s.environment_id
			AND l.image_ref = s.image_ref AND l.status = s.status)
		ORDER BY image_ref`), envID, ScanSucceeded)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ScanRun
	for rows.Next() {
		r, err := scanScanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FindingFilter selects findings of a scan run.
type FindingFilter struct {
	MinSeverityRank int    // 0: all
	FixableOnly     bool   // only findings with a fixed version
	Search          string // substring of ID, package or title (case-insensitive)
	Limit, Offset   int
}

// ListVulnerabilities returns findings of a run, most severe first, and the
// number of matching findings.
func (d *DB) ListVulnerabilities(ctx context.Context, runID string, f FindingFilter) ([]Vulnerability, int, error) {
	where := []string{`scan_run_id = ?`}
	args := []any{runID}
	if f.MinSeverityRank > 0 {
		where, args = append(where, `severity_rank >= ?`), append(args, f.MinSeverityRank)
	}
	if f.FixableOnly {
		where = append(where, `fixed_version <> ''`)
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(s)) + "%"
		where = append(where, `(LOWER(vuln_id) LIKE ? ESCAPE '\' OR LOWER(pkg_name) LIKE ? ESCAPE '\' OR LOWER(title) LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like)
	}
	cond := ` WHERE ` + strings.Join(where, ` AND `)
	var total int
	if err := d.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM vulnerabilities`+cond), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 100
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT vuln_id, pkg_name, pkg_type, installed_version, fixed_version, severity, severity_rank,
		title, url, location FROM vulnerabilities`+cond+` ORDER BY severity_rank DESC, vuln_id, pkg_name LIMIT ? OFFSET ?`),
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	var out []Vulnerability
	for rows.Next() {
		var v Vulnerability
		if err := rows.Scan(&v.VulnID, &v.PkgName, &v.PkgType, &v.InstalledVersion, &v.FixedVersion, &v.Severity, &v.SeverityRank,
			&v.Title, &v.URL, &v.Location); err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	return out, total, rows.Err()
}

// VulnerabilitiesByID returns the findings of a run with one of the given IDs,
// in any letter case.
func (d *DB) VulnerabilitiesByID(ctx context.Context, runID string, ids []string) ([]Vulnerability, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := []any{runID}
	for _, id := range ids {
		args = append(args, strings.ToLower(id))
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT vuln_id, pkg_name, installed_version, fixed_version, severity FROM vulnerabilities
		WHERE scan_run_id = ? AND LOWER(vuln_id) IN (`+placeholders(len(ids))+`)`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Vulnerability
	for rows.Next() {
		var v Vulnerability
		if err := rows.Scan(&v.VulnID, &v.PkgName, &v.InstalledVersion, &v.FixedVersion, &v.Severity); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DeleteScanRun removes a scan run and its findings.
func (d *DB) DeleteScanRun(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM scan_runs WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteOldScanRuns removes finished scans started before t, except the
// newest successful scan of every image (the images page shows it).
func (d *DB) DeleteOldScanRuns(ctx context.Context, before time.Time) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM scan_runs WHERE started_at < ? AND status <> ?
		AND NOT (status = ? AND started_at = (SELECT MAX(l.started_at) FROM scan_runs l WHERE l.environment_id = scan_runs.environment_id
			AND l.image_ref = scan_runs.image_ref AND l.status = ?))`), micros(before), ScanRunning, ScanSucceeded, ScanSucceeded)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// FailRunningScans marks scans interrupted by a restart.
func (d *DB) FailRunningScans(ctx context.Context, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE scan_runs SET status = ?, finished_at = ?, error = ? WHERE status = ?`),
		ScanFailed, micros(at), "Server wurde während des Scans neu gestartet", ScanRunning)
	return err
}
