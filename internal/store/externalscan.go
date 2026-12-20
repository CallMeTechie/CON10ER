package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ExternalDomain keeps the settings and the DNS proof of a domain of the
// external scan.
type ExternalDomain struct {
	TenantID     string
	Domain       string
	VerifiedAt   *time.Time
	VerifiedName string
	Weekly       bool
	CreatedAt    time.Time
	CreatedBy    string
}

const externalDomainColumns = `tenant_id, domain, verified_at, verified_name, weekly, created_at, created_by`

func scanExternalDomain(row interface{ Scan(...any) error }) (ExternalDomain, error) {
	var (
		x        ExternalDomain
		verified sql.NullInt64
		created  int64
	)
	err := row.Scan(&x.TenantID, &x.Domain, &verified, &x.VerifiedName, &x.Weekly, &created, &x.CreatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	x.VerifiedAt, x.CreatedAt = fromNullMicros(verified), fromMicros(created)
	return x, err
}

// ListExternalDomains returns the domains of a tenant ("" every tenant), by name.
func (d *DB) ListExternalDomains(ctx context.Context, tenantID string) ([]ExternalDomain, error) {
	q, args := `SELECT `+externalDomainColumns+` FROM external_domains`, []any{}
	if tenantID != "" {
		q, args = q+` WHERE tenant_id = ?`, append(args, tenantID)
	}
	rows, err := d.QueryContext(ctx, d.q(q+` ORDER BY tenant_id, domain`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ExternalDomain
	for rows.Next() {
		x, err := scanExternalDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// GetExternalDomain returns one domain of a tenant.
func (d *DB) GetExternalDomain(ctx context.Context, tenantID, domain string) (ExternalDomain, error) {
	return scanExternalDomain(d.QueryRowContext(ctx, d.q(`SELECT `+externalDomainColumns+` FROM external_domains WHERE tenant_id = ? AND domain = ?`),
		tenantID, domain))
}

// SaveExternalDomain inserts or updates a domain.
func (d *DB) SaveExternalDomain(ctx context.Context, x ExternalDomain) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE external_domains SET verified_at = ?, verified_name = ?, weekly = ? WHERE tenant_id = ? AND domain = ?`),
		nullMicros(x.VerifiedAt), x.VerifiedName, x.Weekly, x.TenantID, x.Domain)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = d.ExecContext(ctx, d.q(`INSERT INTO external_domains (`+externalDomainColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		x.TenantID, x.Domain, nullMicros(x.VerifiedAt), x.VerifiedName, x.Weekly, micros(x.CreatedAt), x.CreatedBy)
	return err
}

// DeleteExternalDomain removes a domain and its runs.
func (d *DB) DeleteExternalDomain(ctx context.Context, tenantID, domain string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, d.q(`DELETE FROM external_domains WHERE tenant_id = ? AND domain = ?`), tenantID, domain)
		if err != nil {
			return err
		}
		if err := mustAffect(res); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, d.q(`DELETE FROM external_scan_runs WHERE tenant_id = ? AND domain = ?`), tenantID, domain)
		return err
	})
}

// ExternalRun is one check of a domain.
type ExternalRun struct {
	ID         string
	TenantID   string
	Domain     string
	Status     string // running, succeeded, failed
	Mode       string // remote, local
	Location   string
	Source     string
	Grade      string
	Total      int
	Critical   int
	High       int
	Medium     int
	Low        int
	DaysLeft   *int
	Report     string // JSON
	Error      string
	StartedAt  time.Time
	FinishedAt *time.Time
	CreatedBy  string
}

const externalRunColumns = `id, tenant_id, domain, status, mode, location, source, grade, total, critical, high, medium, low, days_left, report,
	error, started_at, finished_at, created_by`

func scanExternalRun(row interface{ Scan(...any) error }) (ExternalRun, error) {
	var (
		r              ExternalRun
		days, finished sql.NullInt64
		started        int64
	)
	err := row.Scan(&r.ID, &r.TenantID, &r.Domain, &r.Status, &r.Mode, &r.Location, &r.Source, &r.Grade, &r.Total, &r.Critical, &r.High,
		&r.Medium, &r.Low, &days, &r.Report, &r.Error, &started, &finished, &r.CreatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if days.Valid {
		n := int(days.Int64)
		r.DaysLeft = &n
	}
	r.StartedAt, r.FinishedAt = fromMicros(started), fromNullMicros(finished)
	return r, nil
}

func nullIntPtr(p *int) sql.NullInt64 {
	if p == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*p), Valid: true}
}

// CreateExternalRun inserts a run.
func (d *DB) CreateExternalRun(ctx context.Context, r ExternalRun) error {
	if r.Report == "" {
		r.Report = "{}"
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO external_scan_runs (`+externalRunColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.TenantID, r.Domain, r.Status, r.Mode, r.Location, r.Source, r.Grade, r.Total, r.Critical, r.High, r.Medium, r.Low,
		nullIntPtr(r.DaysLeft), r.Report, r.Error, micros(r.StartedAt), nullMicros(r.FinishedAt), r.CreatedBy)
	return err
}

// FinishExternalRun stores the outcome of a run.
func (d *DB) FinishExternalRun(ctx context.Context, r ExternalRun) error {
	if r.Report == "" {
		r.Report = "{}"
	}
	res, err := d.ExecContext(ctx, d.q(`UPDATE external_scan_runs SET status = ?, mode = ?, location = ?, grade = ?, total = ?, critical = ?,
		high = ?, medium = ?, low = ?, days_left = ?, report = ?, error = ?, finished_at = ? WHERE id = ?`),
		r.Status, r.Mode, r.Location, r.Grade, r.Total, r.Critical, r.High, r.Medium, r.Low, nullIntPtr(r.DaysLeft), r.Report, r.Error,
		nullMicros(r.FinishedAt), r.ID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// GetExternalRun returns a run.
func (d *DB) GetExternalRun(ctx context.Context, id string) (ExternalRun, error) {
	return scanExternalRun(d.QueryRowContext(ctx, d.q(`SELECT `+externalRunColumns+` FROM external_scan_runs WHERE id = ?`), id))
}

// ExternalRunFilter selects runs.
type ExternalRunFilter struct {
	TenantID string
	Domain   string
	Status   string
	Limit    int
}

// ListExternalRuns returns runs, newest first.
func (d *DB) ListExternalRuns(ctx context.Context, f ExternalRunFilter) ([]ExternalRun, error) {
	where, args := []string{"1 = 1"}, []any{}
	if f.TenantID != "" {
		where, args = append(where, `tenant_id = ?`), append(args, f.TenantID)
	}
	if f.Domain != "" {
		where, args = append(where, `domain = ?`), append(args, f.Domain)
	}
	if f.Status != "" {
		where, args = append(where, `status = ?`), append(args, f.Status)
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 100
	}
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+externalRunColumns+` FROM external_scan_runs WHERE `+strings.Join(where, " AND ")+
		` ORDER BY started_at DESC, id LIMIT ?`), append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ExternalRun
	for rows.Next() {
		r, err := scanExternalRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LatestExternalRuns returns the newest finished run per domain of a tenant.
func (d *DB) LatestExternalRuns(ctx context.Context, tenantID string) (map[string]ExternalRun, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+externalRunColumns+` FROM external_scan_runs r WHERE tenant_id = ? AND status <> 'running'
		AND started_at = (SELECT MAX(started_at) FROM external_scan_runs x WHERE x.tenant_id = r.tenant_id AND x.domain = r.domain
		AND x.status <> 'running')`), tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]ExternalRun{}
	for rows.Next() {
		r, err := scanExternalRun(rows)
		if err != nil {
			return nil, err
		}
		out[r.Domain] = r
	}
	return out, rows.Err()
}

// FailRunningExternalRuns marks runs that were running when the server
// stopped as failed.
func (d *DB) FailRunningExternalRuns(ctx context.Context, msg string, now time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE external_scan_runs SET status = 'failed', error = ?, finished_at = ? WHERE status = 'running'`),
		msg, micros(now))
	return err
}
