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
	ApprovalApproved  = "approved" // approved, execution running
	ApprovalRejected  = "rejected"
	ApprovalExpired   = "expired"
	ApprovalExecuted  = "executed"
	ApprovalFailed    = "failed"
	ApprovalCancelled = "cancelled"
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
	plan, environments, level, required, status, created_at, expires_at, decided_at, executed_at, error`

func scanApproval(row interface{ Scan(...any) error }) (ApprovalRequest, error) {
	var (
		a                 ApprovalRequest
		created, expires  int64
		decided, executed sql.NullInt64
	)
	err := row.Scan(&a.ID, &a.RequestedByID, &a.RequestedBy, &a.ActorKind, &a.Connection, &a.TokenID, &a.ConversationID,
		&a.Title, &a.Reason, &a.Plan, &a.Environments, &a.Level, &a.Required, &a.Status, &created, &expires, &decided,
		&executed, &a.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	a.CreatedAt, a.ExpiresAt = fromMicros(created), fromMicros(expires)
	a.DecidedAt, a.ExecutedAt = fromNullMicros(decided), fromNullMicros(executed)
	return a, nil
}

// CreateApproval stores a new request.
func (d *DB) CreateApproval(ctx context.Context, a ApprovalRequest) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO approval_requests (`+approvalColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		a.ID, a.RequestedByID, a.RequestedBy, a.ActorKind, a.Connection, a.TokenID, a.ConversationID, a.Title, a.Reason,
		a.Plan, a.Environments, a.Level, a.Required, a.Status, micros(a.CreatedAt), micros(a.ExpiresAt),
		nullMicros(a.DecidedAt), nullMicros(a.ExecutedAt), a.Error)
	return err
}

// GetApproval returns a request.
func (d *DB) GetApproval(ctx context.Context, id string) (ApprovalRequest, error) {
	return scanApproval(d.QueryRowContext(ctx, d.q(`SELECT `+approvalColumns+` FROM approval_requests WHERE id = ?`), id))
}

// ApprovalFilter selects requests; empty fields match everything.
type ApprovalFilter struct {
	Statuses      []string
	RequestedByID string
	ActorKind     string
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
	if f.RequestedByID != "" {
		where = append(where, "requested_by_id = ?")
		args = append(args, f.RequestedByID)
	}
	if f.ActorKind != "" {
		where = append(where, "actor_kind = ?")
		args = append(args, f.ActorKind)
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
	if to == ApprovalExecuted || to == ApprovalFailed {
		col = "executed_at"
	}
	res, err := d.ExecContext(ctx, d.q(`UPDATE approval_requests SET status = ?, `+col+` = ?, error = ?
		WHERE id = ? AND status = ?`), to, micros(at), errMsg, id, from)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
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
