package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// UptimeCheck is an uptime check (M32, migration 00043).
type UptimeCheck struct {
	ID                  string
	TenantID            string
	Name                string
	Kind                string
	Target              string
	ExpectStatus        string
	ExpectBody          string
	IntervalSeconds     int
	TimeoutSeconds      int
	SlowMs              int
	TLSWarnDays         int
	SecondEnvironmentID string
	AllowInternal       bool
	Enabled             bool
	Status              string
	StatusSince         *time.Time
	LastCheckedAt       *time.Time
	LastLatencyMs       *int64
	LastError           string
	TLSExpiresAt        *time.Time
	// Probes is the last result per probe ("server" or a host ID), JSON.
	Probes    string
	CreatedBy string
	CreatedAt time.Time
	UpdatedBy string
	UpdatedAt time.Time
}

const uptimeColumns = `id, tenant_id, name, kind, target, expect_status, expect_body, interval_seconds, timeout_seconds, slow_ms,
	tls_warn_days, second_environment_id, allow_internal, enabled, status, status_since, last_checked_at, last_latency_ms,
	last_error, tls_expires_at, probes, created_by, created_at, updated_by, updated_at`

func scanUptimeCheck(row interface{ Scan(...any) error }) (UptimeCheck, error) {
	var (
		c                         UptimeCheck
		since, checked, tlsExp    sql.NullInt64
		latency                   sql.NullInt64
		created, updated          int64
		interval, timeout, slowMs int64
		warn                      int64
	)
	err := row.Scan(&c.ID, &c.TenantID, &c.Name, &c.Kind, &c.Target, &c.ExpectStatus, &c.ExpectBody, &interval, &timeout, &slowMs,
		&warn, &c.SecondEnvironmentID, &c.AllowInternal, &c.Enabled, &c.Status, &since, &checked, &latency, &c.LastError, &tlsExp,
		&c.Probes, &c.CreatedBy, &created, &c.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.IntervalSeconds, c.TimeoutSeconds, c.SlowMs, c.TLSWarnDays = int(interval), int(timeout), int(slowMs), int(warn)
	c.StatusSince, c.LastCheckedAt, c.TLSExpiresAt = fromNullMicros(since), fromNullMicros(checked), fromNullMicros(tlsExp)
	if latency.Valid {
		c.LastLatencyMs = &latency.Int64
	}
	c.CreatedAt, c.UpdatedAt = fromMicros(created), fromMicros(updated)
	return c, nil
}

// CreateUptimeCheck inserts a check into the tenant of ctx.
func (d *DB) CreateUptimeCheck(ctx context.Context, c UptimeCheck) error {
	if c.Status == "" {
		c.Status = "unknown"
	}
	if c.Probes == "" {
		c.Probes = "{}"
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO uptime_checks (`+uptimeColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		c.ID, tenantOf(ctx), c.Name, c.Kind, c.Target, c.ExpectStatus, c.ExpectBody, c.IntervalSeconds, c.TimeoutSeconds, c.SlowMs,
		c.TLSWarnDays, c.SecondEnvironmentID, c.AllowInternal, c.Enabled, c.Status, nullMicros(c.StatusSince),
		nullMicros(c.LastCheckedAt), c.LastLatencyMs, c.LastError, nullMicros(c.TLSExpiresAt), c.Probes, c.CreatedBy,
		micros(c.CreatedAt), c.UpdatedBy, micros(c.UpdatedAt))
	return err
}

// GetUptimeCheck returns one check of the tenant of ctx.
func (d *DB) GetUptimeCheck(ctx context.Context, id string) (UptimeCheck, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanUptimeCheck(d.QueryRowContext(ctx, d.q(`SELECT `+uptimeColumns+` FROM uptime_checks WHERE id = ?`+cond),
		append([]any{id}, args...)...))
}

// ListUptimeChecks returns the checks of the tenant of ctx (all when not
// scoped) ordered by name.
func (d *DB) ListUptimeChecks(ctx context.Context) ([]UptimeCheck, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+uptimeColumns+` FROM uptime_checks WHERE 1 = 1`+cond+` ORDER BY name, id`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []UptimeCheck
	for rows.Next() {
		c, err := scanUptimeCheck(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpdateUptimeCheck replaces the settings of a check.
func (d *DB) UpdateUptimeCheck(ctx context.Context, c UptimeCheck) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`UPDATE uptime_checks SET name = ?, kind = ?, target = ?, expect_status = ?, expect_body = ?,
		interval_seconds = ?, timeout_seconds = ?, slow_ms = ?, tls_warn_days = ?, second_environment_id = ?, allow_internal = ?,
		enabled = ?, updated_by = ?, updated_at = ? WHERE id = ?`+cond),
		append([]any{c.Name, c.Kind, c.Target, c.ExpectStatus, c.ExpectBody, c.IntervalSeconds, c.TimeoutSeconds, c.SlowMs,
			c.TLSWarnDays, c.SecondEnvironmentID, c.AllowInternal, c.Enabled, c.UpdatedBy, micros(c.UpdatedAt), c.ID}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// SetUptimeStatus stores the outcome of a run.
func (d *DB) SetUptimeStatus(ctx context.Context, c UptimeCheck) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE uptime_checks SET status = ?, status_since = ?, last_checked_at = ?, last_latency_ms = ?,
		last_error = ?, tls_expires_at = ?, probes = ? WHERE id = ?`),
		c.Status, nullMicros(c.StatusSince), nullMicros(c.LastCheckedAt), c.LastLatencyMs, c.LastError, nullMicros(c.TLSExpiresAt),
		c.Probes, c.ID)
	return err
}

// DeleteUptimeCheck removes a check with its results.
func (d *DB) DeleteUptimeCheck(ctx context.Context, id string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM uptime_checks WHERE id = ?`+cond), append([]any{id}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// UptimeResult is one run of a check.
type UptimeResult struct {
	At        time.Time
	OK        bool
	LatencyMs int64
}

// RecordUptimeResult stores a run and counts it in the day of the run.
func (d *DB) RecordUptimeResult(ctx context.Context, checkID string, r UptimeResult, slow bool) error {
	day := r.At.UTC().Truncate(24 * time.Hour).Unix()
	up, slowN := 0, 0
	if r.OK {
		up = 1
	}
	if slow {
		slowN = 1
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO uptime_results (check_id, at, ok, latency_ms) VALUES (?, ?, ?, ?)
			ON CONFLICT (check_id, at) DO NOTHING`), checkID, r.At.Unix(), r.OK, r.LatencyMs); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO uptime_daily (check_id, day, total, up, slow, latency_sum) VALUES (?, ?, 1, ?, ?, ?)
			ON CONFLICT (check_id, day) DO UPDATE SET total = uptime_daily.total + 1, up = uptime_daily.up + excluded.up,
			slow = uptime_daily.slow + excluded.slow, latency_sum = uptime_daily.latency_sum + excluded.latency_sum`),
			checkID, day, up, slowN, r.LatencyMs)
		return err
	})
}

// UptimeResults returns the runs of a check since from, oldest first.
func (d *DB) UptimeResults(ctx context.Context, checkID string, from time.Time) ([]UptimeResult, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT at, ok, latency_ms FROM uptime_results WHERE check_id = ? AND at >= ? ORDER BY at`),
		checkID, from.Unix())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []UptimeResult
	for rows.Next() {
		var r UptimeResult
		var at int64
		if err := rows.Scan(&at, &r.OK, &r.LatencyMs); err != nil {
			return nil, err
		}
		r.At = time.Unix(at, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// UptimeDay is the count of runs of a check on one day (UTC).
type UptimeDay struct {
	CheckID    string
	Day        time.Time
	Total      int64
	Up         int64
	Slow       int64
	LatencySum int64
}

// UptimeDays returns the days of the checks since from, oldest first.
func (d *DB) UptimeDays(ctx context.Context, checkIDs []string, from time.Time) ([]UptimeDay, error) {
	if len(checkIDs) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(checkIDs)+1)
	for _, id := range checkIDs {
		args = append(args, id)
	}
	args = append(args, from.UTC().Truncate(24*time.Hour).Unix())
	rows, err := d.QueryContext(ctx, d.q(`SELECT check_id, day, total, up, slow, latency_sum FROM uptime_daily
		WHERE check_id IN (?`+strings.Repeat(", ?", len(checkIDs)-1)+`) AND day >= ? ORDER BY check_id, day`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []UptimeDay
	for rows.Next() {
		var u UptimeDay
		var day int64
		if err := rows.Scan(&u.CheckID, &day, &u.Total, &u.Up, &u.Slow, &u.LatencySum); err != nil {
			return nil, err
		}
		u.Day = time.Unix(day, 0).UTC()
		out = append(out, u)
	}
	return out, rows.Err()
}

// DeleteUptimeBefore removes runs older than results and days older than days.
func (d *DB) DeleteUptimeBefore(ctx context.Context, results, days time.Time) error {
	if _, err := d.ExecContext(ctx, d.q(`DELETE FROM uptime_results WHERE at < ?`), results.Unix()); err != nil {
		return err
	}
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM uptime_daily WHERE day < ?`), days.Unix())
	return err
}

// Incident is a period in which a check failed or an alert fired.
type Incident struct {
	ID             string
	TenantID       string
	CheckID        string
	RuleID         string
	Subject        string
	Kind           string
	Title          string
	Detail         string
	StartedAt      time.Time
	EndedAt        *time.Time
	AcknowledgedBy string
	AcknowledgedAt *time.Time
}

const incidentColumns = `id, tenant_id, check_id, rule_id, subject, kind, title, detail, started_at, ended_at, acknowledged_by, acknowledged_at`

func scanIncident(row interface{ Scan(...any) error }) (Incident, error) {
	var (
		i          Incident
		started    int64
		ended, ack sql.NullInt64
	)
	err := row.Scan(&i.ID, &i.TenantID, &i.CheckID, &i.RuleID, &i.Subject, &i.Kind, &i.Title, &i.Detail, &started, &ended,
		&i.AcknowledgedBy, &ack)
	if errors.Is(err, sql.ErrNoRows) {
		return i, ErrNotFound
	}
	i.StartedAt, i.EndedAt, i.AcknowledgedAt = fromMicros(started), fromNullMicros(ended), fromNullMicros(ack)
	return i, err
}

// CreateIncident inserts an incident; TenantID "" takes the tenant of ctx.
func (d *DB) CreateIncident(ctx context.Context, i Incident) error {
	if i.TenantID == "" {
		i.TenantID = tenantOf(ctx)
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO monitoring_incidents (`+incidentColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		i.ID, i.TenantID, i.CheckID, i.RuleID, i.Subject, i.Kind, i.Title, i.Detail, micros(i.StartedAt), nullMicros(i.EndedAt),
		i.AcknowledgedBy, nullMicros(i.AcknowledgedAt))
	return err
}

// EndIncident marks an incident as over.
func (d *DB) EndIncident(ctx context.Context, id string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE monitoring_incidents SET ended_at = ? WHERE id = ? AND ended_at IS NULL`), micros(at), id)
	return err
}

// UpdateIncidentDetail replaces the detail text of an incident.
func (d *DB) UpdateIncidentDetail(ctx context.Context, id, detail string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE monitoring_incidents SET detail = ? WHERE id = ?`), detail, id)
	return err
}

// AcknowledgeIncident records who acknowledged an incident.
func (d *DB) AcknowledgeIncident(ctx context.Context, id, by string, at time.Time) (Incident, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`UPDATE monitoring_incidents SET acknowledged_by = ?, acknowledged_at = ? WHERE id = ?`+cond),
		append([]any{by, micros(at), id}, args...)...)
	if err != nil {
		return Incident{}, err
	}
	if err := mustAffect(res); err != nil {
		return Incident{}, err
	}
	return d.GetIncident(ctx, id)
}

// GetIncident returns one incident of the tenant of ctx.
func (d *DB) GetIncident(ctx context.Context, id string) (Incident, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanIncident(d.QueryRowContext(ctx, d.q(`SELECT `+incidentColumns+` FROM monitoring_incidents WHERE id = ?`+cond),
		append([]any{id}, args...)...))
}

// IncidentFilter narrows ListIncidents.
type IncidentFilter struct {
	OpenOnly bool
	CheckIDs []string
	RuleID   string
	Since    time.Time
	Limit    int
}

// ListIncidents returns incidents of the tenant of ctx, newest first.
func (d *DB) ListIncidents(ctx context.Context, f IncidentFilter) ([]Incident, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	q := `SELECT ` + incidentColumns + ` FROM monitoring_incidents WHERE 1 = 1` + cond
	if f.OpenOnly {
		q += ` AND ended_at IS NULL`
	}
	if len(f.CheckIDs) > 0 {
		q += ` AND check_id IN (?` + strings.Repeat(", ?", len(f.CheckIDs)-1) + `)`
		for _, id := range f.CheckIDs {
			args = append(args, id)
		}
	}
	if f.RuleID != "" {
		q += ` AND rule_id = ?`
		args = append(args, f.RuleID)
	}
	if !f.Since.IsZero() {
		q += ` AND (started_at >= ? OR ended_at IS NULL OR ended_at >= ?)`
		args = append(args, micros(f.Since), micros(f.Since))
	}
	if f.Limit <= 0 {
		f.Limit = 100
	}
	q += ` ORDER BY started_at DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := d.QueryContext(ctx, d.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Incident
	for rows.Next() {
		i, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// DeleteIncidentsBefore removes incidents that ended before before.
func (d *DB) DeleteIncidentsBefore(ctx context.Context, before time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM monitoring_incidents WHERE ended_at IS NOT NULL AND ended_at < ?`), micros(before))
	return err
}

// StatusPageEntry is one check shown on a status page.
type StatusPageEntry struct {
	CheckID     string `json:"checkId"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// StatusPage is a public status page.
type StatusPage struct {
	ID          string
	TenantID    string
	StackID     string
	Title       string
	Description string
	Slug        string
	Domain      string
	Entries     []StatusPageEntry
	Enabled     bool
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedBy   string
	UpdatedAt   time.Time
}

const statusPageColumns = `id, tenant_id, stack_id, title, description, slug, domain, entries, enabled, created_by, created_at,
	updated_by, updated_at`

func scanStatusPage(row interface{ Scan(...any) error }) (StatusPage, error) {
	var (
		p                StatusPage
		entries          string
		created, updated int64
	)
	err := row.Scan(&p.ID, &p.TenantID, &p.StackID, &p.Title, &p.Description, &p.Slug, &p.Domain, &entries, &p.Enabled,
		&p.CreatedBy, &created, &p.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	_ = json.Unmarshal([]byte(entries), &p.Entries)
	p.CreatedAt, p.UpdatedAt = fromMicros(created), fromMicros(updated)
	return p, nil
}

// CreateStatusPage inserts a status page into the tenant of ctx.
func (d *DB) CreateStatusPage(ctx context.Context, p StatusPage) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO status_pages (`+statusPageColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		p.ID, tenantOf(ctx), p.StackID, p.Title, p.Description, p.Slug, p.Domain, jsonList(p.Entries), p.Enabled, p.CreatedBy,
		micros(p.CreatedAt), p.UpdatedBy, micros(p.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetStatusPage returns a status page of the tenant of ctx.
func (d *DB) GetStatusPage(ctx context.Context, id string) (StatusPage, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanStatusPage(d.QueryRowContext(ctx, d.q(`SELECT `+statusPageColumns+` FROM status_pages WHERE id = ?`+cond),
		append([]any{id}, args...)...))
}

// GetStatusPageBySlug returns a status page by its public slug (any tenant).
func (d *DB) GetStatusPageBySlug(ctx context.Context, slug string) (StatusPage, error) {
	return scanStatusPage(d.QueryRowContext(ctx, d.q(`SELECT `+statusPageColumns+` FROM status_pages WHERE slug = ?`), slug))
}

// ListStatusPages returns the status pages of the tenant of ctx.
func (d *DB) ListStatusPages(ctx context.Context) ([]StatusPage, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+statusPageColumns+` FROM status_pages WHERE 1 = 1`+cond+` ORDER BY title, id`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []StatusPage
	for rows.Next() {
		p, err := scanStatusPage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateStatusPage replaces the settings of a status page (not the slug).
func (d *DB) UpdateStatusPage(ctx context.Context, p StatusPage) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`UPDATE status_pages SET stack_id = ?, title = ?, description = ?, domain = ?, entries = ?,
		enabled = ?, updated_by = ?, updated_at = ? WHERE id = ?`+cond),
		append([]any{p.StackID, p.Title, p.Description, p.Domain, jsonList(p.Entries), p.Enabled, p.UpdatedBy, micros(p.UpdatedAt),
			p.ID}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteStatusPage removes a status page.
func (d *DB) DeleteStatusPage(ctx context.Context, id string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM status_pages WHERE id = ?`+cond), append([]any{id}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}
