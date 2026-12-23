package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Approval request states.
const (
	ApprovalPending   = "pending"
	ApprovalApproved  = "approved"  // approved, execution running
	ApprovalScheduled = "scheduled" // approved, waiting for its time
	ApprovalRejected  = "rejected"
	ApprovalExpired   = "expired"
	ApprovalExecuted  = "executed"
	ApprovalFailed    = "failed"
	ApprovalCancelled = "cancelled"
	ApprovalWaiting   = "waiting" // paused at a step for a person
)

// ApprovalRequest is a plan of tool calls waiting for, or past, a decision.
// Plan and Environments hold JSON.
type ApprovalRequest struct {
	ID             string
	RequestedByID  string
	RequestedBy    string
	ActorKind      string // user, service or assistant
	Connection     string // api, mcp or chat
	TokenID        string
	ConversationID string
	Title          string
	Reason         string
	Plan           string
	Environments   string
	Level          string
	Required       int
	Status         string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	DecidedAt      *time.Time
	ExecutedAt     *time.Time
	Error          string
	// ScheduleMode is immediate, window or at; empty until the first
	// approval chose it.
	ScheduleMode string
	ScheduledAt  *time.Time
	RunUntil     *time.Time
	WindowID     string
	// Selection is the JSON list of approved step indices while further
	// approvals are missing ('' = no partial selection yet).
	Selection string
	ParentID  string
	JobID     string
	// TenantID is the tenant the request belongs to (set from ctx when empty).
	TenantID string
	// FourEyes marks requests that only people with the four-eyes flag
	// decide (never the requester); Rule names the rule that asked for it.
	FourEyes bool
	Rule     string
	// ViewSessionID is the vendor view whose support person's assistant
	// proposed the plan (remote support, 0.8.0): only that view sees and
	// decides it, and it runs with the rights of the grant.
	ViewSessionID string
	// Autonomous marks a plan of the built-in assistant that ran without
	// asking: every step is on the list of harmless tools (0.12.0).
	Autonomous bool
}

// ApprovalDecision is one person's approval or rejection.
type ApprovalDecision struct {
	RequestID string
	UserID    string
	Username  string
	Decision  string // approve or reject
	Comment   string
	At        time.Time
}

const approvalColumns = `id, requested_by_id, requested_by, actor_kind, connection, token_id, conversation_id, title, reason,
	plan, environments, level, required, status, created_at, expires_at, decided_at, executed_at, error,
	schedule_mode, scheduled_at, run_until, window_id, selection, parent_id, job_id, tenant_id, four_eyes, rule,
	view_session_id, autonomous`

func scanApproval(row interface{ Scan(...any) error }) (ApprovalRequest, error) {
	var (
		a                 ApprovalRequest
		created, expires  int64
		decided, executed sql.NullInt64
		scheduled, until  sql.NullInt64
	)
	err := row.Scan(&a.ID, &a.RequestedByID, &a.RequestedBy, &a.ActorKind, &a.Connection, &a.TokenID, &a.ConversationID,
		&a.Title, &a.Reason, &a.Plan, &a.Environments, &a.Level, &a.Required, &a.Status, &created, &expires, &decided,
		&executed, &a.Error, &a.ScheduleMode, &scheduled, &until, &a.WindowID, &a.Selection, &a.ParentID, &a.JobID,
		&a.TenantID, &a.FourEyes, &a.Rule, &a.ViewSessionID, &a.Autonomous)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	a.CreatedAt, a.ExpiresAt = fromMicros(created), fromMicros(expires)
	a.DecidedAt, a.ExecutedAt = fromNullMicros(decided), fromNullMicros(executed)
	a.ScheduledAt, a.RunUntil = fromNullMicros(scheduled), fromNullMicros(until)
	return a, nil
}

// CreateApproval stores a new request.
func (d *DB) CreateApproval(ctx context.Context, a ApprovalRequest) error {
	if a.TenantID == "" {
		a.TenantID = tenantOf(ctx)
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO approval_requests (`+approvalColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		a.ID, a.RequestedByID, a.RequestedBy, a.ActorKind, a.Connection, a.TokenID, a.ConversationID, a.Title, a.Reason,
		a.Plan, a.Environments, a.Level, a.Required, a.Status, micros(a.CreatedAt), micros(a.ExpiresAt),
		nullMicros(a.DecidedAt), nullMicros(a.ExecutedAt), a.Error, a.ScheduleMode, nullMicros(a.ScheduledAt),
		nullMicros(a.RunUntil), a.WindowID, a.Selection, a.ParentID, a.JobID, a.TenantID, a.FourEyes, a.Rule, a.ViewSessionID, a.Autonomous)
	return err
}

// GetApproval returns a request.
func (d *DB) GetApproval(ctx context.Context, id string) (ApprovalRequest, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanApproval(d.QueryRowContext(ctx, d.q(`SELECT `+approvalColumns+` FROM approval_requests WHERE id = ?`+cond),
		append([]any{id}, args...)...))
}

// ApprovalFilter selects requests; empty fields match everything.
type ApprovalFilter struct {
	Statuses      []string
	RequestedByID string
	ActorKind     string
	ParentID      string
	Limit         int
}

// ListApprovals returns requests, newest first.
func (d *DB) ListApprovals(ctx context.Context, f ApprovalFilter) ([]ApprovalRequest, error) {
	var (
		where []string
		args  []any
	)
	if len(f.Statuses) > 0 {
		where = append(where, "status IN (?"+strings.Repeat(", ?", len(f.Statuses)-1)+")")
		for _, s := range f.Statuses {
			args = append(args, s)
		}
	}
	if id, ok := TenantFrom(ctx); ok {
		where = append(where, "tenant_id = ?")
		args = append(args, id)
	}
	if f.RequestedByID != "" {
		where = append(where, "requested_by_id = ?")
		args = append(args, f.RequestedByID)
	}
	if f.ActorKind != "" {
		where = append(where, "actor_kind = ?")
		args = append(args, f.ActorKind)
	}
	if f.ParentID != "" {
		where = append(where, "parent_id = ?")
		args = append(args, f.ParentID)
	}
	q := `SELECT ` + approvalColumns + ` FROM approval_requests`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY created_at DESC"
	if f.Limit > 0 {
		q += " LIMIT ?"
		args = append(args, f.Limit)
	}
	rows, err := d.QueryContext(ctx, d.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ApprovalRequest
	for rows.Next() {
		a, err := scanApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// TransitionApproval changes the status of a request only if it currently
// has status from. It reports whether the row changed, so that two
// concurrent decisions cannot both win.
func (d *DB) TransitionApproval(ctx context.Context, id, from, to string, at time.Time, errMsg string) (bool, error) {
	col := "decided_at"
	switch {
	case to == ApprovalExecuted || to == ApprovalFailed:
		col = "executed_at"
	case from == ApprovalScheduled || from == ApprovalWaiting || to == ApprovalWaiting:
		// Keep the time of the decision when a scheduled plan starts, is
		// moved back, cancelled or expires, and while a plan waits for a
		// person.
		res, err := d.ExecContext(ctx, d.q(`UPDATE approval_requests SET status = ?, error = ? WHERE id = ? AND status = ?`),
			to, errMsg, id, from)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		return n == 1, err
	}
	res, err := d.ExecContext(ctx, d.q(`UPDATE approval_requests SET status = ?, `+col+` = ?, error = ?
		WHERE id = ? AND status = ?`), to, micros(at), errMsg, id, from)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ApprovalSchedule is what the first approver chose: steps and time.
type ApprovalSchedule struct {
	Mode        string
	ScheduledAt *time.Time
	RunUntil    *time.Time
	WindowID    string
	Selection   string
	Required    int
	Level       string
}

// SetApprovalSchedule stores the choice of the first approver of a pending
// request.
func (d *DB) SetApprovalSchedule(ctx context.Context, id string, s ApprovalSchedule) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE approval_requests SET schedule_mode = ?, scheduled_at = ?, run_until = ?, window_id = ?,
		selection = ?, required = ?, level = ? WHERE id = ?`), s.Mode, nullMicros(s.ScheduledAt), nullMicros(s.RunUntil), s.WindowID,
		s.Selection, s.Required, s.Level, id)
	return err
}

// SetApprovalJob records the job that runs a scheduled request and its time.
func (d *DB) SetApprovalJob(ctx context.Context, id, jobID string, scheduledAt, runUntil *time.Time, windowID, mode string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE approval_requests SET job_id = ?, scheduled_at = ?, run_until = ?, window_id = ?,
		schedule_mode = ? WHERE id = ?`), jobID, nullMicros(scheduledAt), nullMicros(runUntil), windowID, mode, id)
	return err
}

// SplitApproval keeps the approved steps (plan) in request id and stores
// the rest as a new pending request, in one transaction.
func (d *DB) SplitApproval(ctx context.Context, id, plan, environments, level string, rest *ApprovalRequest) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`UPDATE approval_requests SET plan = ?, environments = ?, level = ? WHERE id = ?`),
			plan, environments, level, id); err != nil {
			return err
		}
		if rest == nil {
			return nil
		}
		a := *rest
		if a.TenantID == "" {
			a.TenantID = tenantOf(ctx)
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO approval_requests (`+approvalColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			a.ID, a.RequestedByID, a.RequestedBy, a.ActorKind, a.Connection, a.TokenID, a.ConversationID, a.Title, a.Reason,
			a.Plan, a.Environments, a.Level, a.Required, a.Status, micros(a.CreatedAt), micros(a.ExpiresAt),
			nullMicros(a.DecidedAt), nullMicros(a.ExecutedAt), a.Error, a.ScheduleMode, nullMicros(a.ScheduledAt),
			nullMicros(a.RunUntil), a.WindowID, a.Selection, a.ParentID, a.JobID, a.TenantID, a.FourEyes, a.Rule, a.ViewSessionID, a.Autonomous)
		return err
	})
}

// SetApprovalPlan stores the plan (step results) of a request.
func (d *DB) SetApprovalPlan(ctx context.Context, id, plan string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE approval_requests SET plan = ? WHERE id = ?`), plan, id)
	return err
}

// AddApprovalDecision records a decision. A second decision of the same
// person returns ErrConflict.
func (d *DB) AddApprovalDecision(ctx context.Context, dec ApprovalDecision) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO approval_decisions (request_id, user_id, username, decision, comment, at)
		VALUES (?, ?, ?, ?, ?, ?)`), dec.RequestID, dec.UserID, dec.Username, dec.Decision, dec.Comment, micros(dec.At))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// ListApprovalDecisions returns the decisions on a request in order.
func (d *DB) ListApprovalDecisions(ctx context.Context, requestID string) ([]ApprovalDecision, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT request_id, user_id, username, decision, comment, at
		FROM approval_decisions WHERE request_id = ? ORDER BY at, user_id`), requestID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ApprovalDecision
	for rows.Next() {
		var (
			dec ApprovalDecision
			at  int64
		)
		if err := rows.Scan(&dec.RequestID, &dec.UserID, &dec.Username, &dec.Decision, &dec.Comment, &at); err != nil {
			return nil, err
		}
		dec.At = fromMicros(at)
		out = append(out, dec)
	}
	return out, rows.Err()
}

// ListOverdueScheduledApprovals returns scheduled requests whose latest
// start has passed (e.g. the server was down during the window).
func (d *DB) ListOverdueScheduledApprovals(ctx context.Context, now time.Time) ([]ApprovalRequest, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+approvalColumns+` FROM approval_requests
		WHERE status = ? AND run_until IS NOT NULL AND run_until <= ? ORDER BY created_at`), ApprovalScheduled, micros(now))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ApprovalRequest
	for rows.Next() {
		a, err := scanApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListExpiredApprovals returns pending requests whose expiry has passed.
func (d *DB) ListExpiredApprovals(ctx context.Context, now time.Time) ([]ApprovalRequest, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+approvalColumns+` FROM approval_requests
		WHERE status = ? AND expires_at <= ? ORDER BY created_at`), ApprovalPending, micros(now))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ApprovalRequest
	for rows.Next() {
		a, err := scanApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// FailApprovingApprovals marks requests left in "approved" (execution
// interrupted by a restart) as failed; like jobs they are not re-run.
func (d *DB) FailApprovingApprovals(ctx context.Context, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE approval_requests SET status = ?, executed_at = ?, error = ? WHERE status = ?`),
		ApprovalFailed, micros(at), "Ausführung durch Neustart des Servers unterbrochen", ApprovalApproved)
	return err
}

// UserDecision is a decision of one person with the request it was about.
type UserDecision struct {
	ApprovalID  string
	Title       string
	RequestedBy string
	ActorKind   string
	Decision    string
	At          time.Time
}

// ListDecisionsByUser returns the latest decisions of a person, newest first
// (in a tenant scope only those on requests of that tenant).
func (d *DB) ListDecisionsByUser(ctx context.Context, userID string, limit int) ([]UserDecision, error) {
	cond, args := tenantCond(ctx, "r.tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT r.id, r.title, r.requested_by, r.actor_kind, dc.decision, dc.at
		FROM approval_decisions dc JOIN approval_requests r ON r.id = dc.request_id
		WHERE dc.user_id = ?`+cond+` ORDER BY dc.at DESC LIMIT ?`), append(append([]any{userID}, args...), limit)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []UserDecision
	for rows.Next() {
		var (
			u  UserDecision
			at int64
		)
		if err := rows.Scan(&u.ApprovalID, &u.Title, &u.RequestedBy, &u.ActorKind, &u.Decision, &at); err != nil {
			return nil, err
		}
		u.At = fromMicros(at)
		out = append(out, u)
	}
	return out, rows.Err()
}
