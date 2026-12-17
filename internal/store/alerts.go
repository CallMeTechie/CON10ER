package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// AlertStep is one level of the escalation of an alert rule.
type AlertStep struct {
	AfterMinutes int    `json:"afterMinutes"`
	ChannelID    string `json:"channelId"`
}

// AlertRule is an alert rule (M32, migration 00044). Quiet is the JSON of
// the quiet hours ("" for none).
type AlertRule struct {
	ID              string
	TenantID        string
	Name            string
	Metric          string
	Operator        string
	Threshold       float64
	DurationSeconds int
	Environments    []string
	Stacks          []string
	Checks          []string
	Quiet           string
	Steps           []AlertStep
	Enabled         bool
	CreatedBy       string
	CreatedAt       time.Time
	UpdatedBy       string
	UpdatedAt       time.Time
}

const alertRuleColumns = `id, tenant_id, name, metric, operator, threshold, duration_seconds, environments, stacks, checks, quiet, steps,
	enabled, created_by, created_at, updated_by, updated_at`

func scanAlertRule(row interface{ Scan(...any) error }) (AlertRule, error) {
	var (
		r                       AlertRule
		dur                     int64
		envs, stacks, checks, s string
		created, updated        int64
	)
	err := row.Scan(&r.ID, &r.TenantID, &r.Name, &r.Metric, &r.Operator, &r.Threshold, &dur, &envs, &stacks, &checks, &r.Quiet, &s,
		&r.Enabled, &r.CreatedBy, &created, &r.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.DurationSeconds = int(dur)
	_ = json.Unmarshal([]byte(envs), &r.Environments)
	_ = json.Unmarshal([]byte(stacks), &r.Stacks)
	_ = json.Unmarshal([]byte(checks), &r.Checks)
	_ = json.Unmarshal([]byte(s), &r.Steps)
	r.CreatedAt, r.UpdatedAt = fromMicros(created), fromMicros(updated)
	return r, nil
}

// CreateAlertRule inserts a rule into the tenant of ctx.
func (d *DB) CreateAlertRule(ctx context.Context, r AlertRule) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO alert_rules (`+alertRuleColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, tenantOf(ctx), r.Name, r.Metric, r.Operator, r.Threshold, r.DurationSeconds, jsonList(r.Environments), jsonList(r.Stacks),
		jsonList(r.Checks), r.Quiet, jsonList(r.Steps), r.Enabled, r.CreatedBy, micros(r.CreatedAt), r.UpdatedBy, micros(r.UpdatedAt))
	return err
}

// GetAlertRule returns a rule of the tenant of ctx.
func (d *DB) GetAlertRule(ctx context.Context, id string) (AlertRule, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanAlertRule(d.QueryRowContext(ctx, d.q(`SELECT `+alertRuleColumns+` FROM alert_rules WHERE id = ?`+cond),
		append([]any{id}, args...)...))
}

// ListAlertRules returns the rules of the tenant of ctx (all unscoped).
func (d *DB) ListAlertRules(ctx context.Context) ([]AlertRule, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+alertRuleColumns+` FROM alert_rules WHERE 1 = 1`+cond+` ORDER BY created_at, id`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AlertRule
	for rows.Next() {
		r, err := scanAlertRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateAlertRule replaces a rule.
func (d *DB) UpdateAlertRule(ctx context.Context, r AlertRule) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`UPDATE alert_rules SET name = ?, metric = ?, operator = ?, threshold = ?, duration_seconds = ?,
		environments = ?, stacks = ?, checks = ?, quiet = ?, steps = ?, enabled = ?, updated_by = ?, updated_at = ? WHERE id = ?`+cond),
		append([]any{r.Name, r.Metric, r.Operator, r.Threshold, r.DurationSeconds, jsonList(r.Environments), jsonList(r.Stacks),
			jsonList(r.Checks), r.Quiet, jsonList(r.Steps), r.Enabled, r.UpdatedBy, micros(r.UpdatedAt), r.ID}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteAlertRule removes a rule with its states.
func (d *DB) DeleteAlertRule(ctx context.Context, id string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM alert_rules WHERE id = ?`+cond), append([]any{id}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// AlertState is the state of a rule for one subject.
type AlertState struct {
	RuleID       string
	Subject      string
	Phase        string
	PendingSince *time.Time
	FiringSince  *time.Time
	Level        int
	Notified     int
	Acknowledged bool
	Value        float64
	IncidentID   string
	UpdatedAt    time.Time
}

// ListAlertStates returns the states of the rules (all rules for none).
func (d *DB) ListAlertStates(ctx context.Context, ruleID string) ([]AlertState, error) {
	q := `SELECT rule_id, subject, phase, pending_since, firing_since, level, notified, acknowledged, value, incident_id, updated_at
		FROM alert_states`
	var args []any
	if ruleID != "" {
		q += ` WHERE rule_id = ?`
		args = append(args, ruleID)
	}
	rows, err := d.QueryContext(ctx, d.q(q+` ORDER BY rule_id, subject`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AlertState
	for rows.Next() {
		var (
			s               AlertState
			pending, firing sql.NullInt64
			level, notified int64
			updated         int64
		)
		if err := rows.Scan(&s.RuleID, &s.Subject, &s.Phase, &pending, &firing, &level, &notified, &s.Acknowledged, &s.Value,
			&s.IncidentID, &updated); err != nil {
			return nil, err
		}
		s.PendingSince, s.FiringSince, s.UpdatedAt = fromNullMicros(pending), fromNullMicros(firing), fromMicros(updated)
		s.Level, s.Notified = int(level), int(notified)
		out = append(out, s)
	}
	return out, rows.Err()
}

// PutAlertState stores the state of a rule for a subject; phase ok
// without incident removes it.
func (d *DB) PutAlertState(ctx context.Context, s AlertState) error {
	if s.Phase == "ok" && s.IncidentID == "" {
		_, err := d.ExecContext(ctx, d.q(`DELETE FROM alert_states WHERE rule_id = ? AND subject = ?`), s.RuleID, s.Subject)
		return err
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO alert_states (rule_id, subject, phase, pending_since, firing_since, level, notified,
		acknowledged, value, incident_id, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (rule_id, subject) DO UPDATE SET phase = excluded.phase, pending_since = excluded.pending_since,
		firing_since = excluded.firing_since, level = excluded.level, notified = excluded.notified,
		acknowledged = excluded.acknowledged, value = excluded.value, incident_id = excluded.incident_id,
		updated_at = excluded.updated_at`),
		s.RuleID, s.Subject, s.Phase, nullMicros(s.PendingSince), nullMicros(s.FiringSince), s.Level, s.Notified, s.Acknowledged,
		s.Value, s.IncidentID, micros(s.UpdatedAt))
	if err != nil && isFKViolation(err) {
		return nil // the rule was deleted meanwhile
	}
	return err
}

// AcknowledgeAlertStates marks the states that belong to an incident as
// acknowledged (escalation stops).
func (d *DB) AcknowledgeAlertStates(ctx context.Context, incidentID string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE alert_states SET acknowledged = ? WHERE incident_id = ?`), true, incidentID)
	return err
}

// DeleteAlertState removes the state of a subject.
func (d *DB) DeleteAlertState(ctx context.Context, ruleID, subject string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM alert_states WHERE rule_id = ? AND subject = ?`), ruleID, subject)
	return err
}

// isFKViolation reports whether err is a foreign key error of either dialect.
func isFKViolation(err error) bool {
	s := err.Error()
	return strings.Contains(s, "FOREIGN KEY constraint failed") || strings.Contains(s, "SQLSTATE 23503")
}
