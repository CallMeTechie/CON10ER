package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// GetStackLayout returns the stored node positions of the graphical stack
// view (JSON; "" when none were saved).
func (d *DB) GetStackLayout(ctx context.Context, stackID string) (string, error) {
	var layout string
	err := d.QueryRowContext(ctx, d.q(`SELECT graph_layout FROM stacks WHERE id = ?`), stackID).Scan(&layout)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return layout, err
}

// SetStackLayout stores the node positions of the graphical stack view.
func (d *DB) SetStackLayout(ctx context.Context, stackID, layout string) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE stacks SET graph_layout = ? WHERE id = ?`), layout, stackID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// Git request states.
const (
	GitRequestOpen   = "open"
	GitRequestMerged = "merged"
	GitRequestClosed = "closed"
)

// GitRequest is a branch with pull/merge request written from the stack
// editor into the stack's repository.
type GitRequest struct {
	ID               string
	StackID          string
	Provider         string
	Branch           string
	TargetBranch     string
	Commit           string
	Number           int
	URL              string
	Draft            bool
	DeployAfterMerge bool
	ComposeHash      string
	EnvHash          string
	State            string
	MergedCommit     string
	CreatedAt        time.Time
	CreatedBy        string
	ClosedAt         *time.Time
}

const gitRequestColumns = `id, stack_id, provider, branch, target_branch, commit_sha, number, url, draft, deploy_after_merge,
	compose_hash, env_hash, state, merged_commit, created_at, created_by, closed_at`

func scanGitRequest(row interface{ Scan(...any) error }) (GitRequest, error) {
	var (
		r       GitRequest
		created int64
		closed  sql.NullInt64
	)
	err := row.Scan(&r.ID, &r.StackID, &r.Provider, &r.Branch, &r.TargetBranch, &r.Commit, &r.Number, &r.URL, &r.Draft,
		&r.DeployAfterMerge, &r.ComposeHash, &r.EnvHash, &r.State, &r.MergedCommit, &created, &r.CreatedBy, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.CreatedAt, r.ClosedAt = fromMicros(created), fromNullMicros(closed)
	return r, err
}

// CreateGitRequest records a pushed branch and its pull/merge request.
func (d *DB) CreateGitRequest(ctx context.Context, r GitRequest) error {
	if r.State == "" {
		r.State = GitRequestOpen
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO stack_git_requests (id, stack_id, provider, branch, target_branch, commit_sha, number,
		url, draft, deploy_after_merge, compose_hash, env_hash, state, merged_commit, created_at, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.StackID, r.Provider, r.Branch, r.TargetBranch, r.Commit, r.Number, r.URL, r.Draft, r.DeployAfterMerge,
		r.ComposeHash, r.EnvHash, r.State, r.MergedCommit, micros(r.CreatedAt), r.CreatedBy)
	return err
}

// ListGitRequests returns the requests of a stack, newest first; with
// openOnly only those not merged or closed yet.
func (d *DB) ListGitRequests(ctx context.Context, stackID string, openOnly bool) ([]GitRequest, error) {
	q := `SELECT ` + gitRequestColumns + ` FROM stack_git_requests WHERE stack_id = ?`
	args := []any{stackID}
	if openOnly {
		q += ` AND state = ?`
		args = append(args, GitRequestOpen)
	}
	rows, err := d.QueryContext(ctx, d.q(q+` ORDER BY created_at DESC LIMIT 50`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []GitRequest
	for rows.Next() {
		r, err := scanGitRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CloseGitRequest sets the final state of an open request (merged with the
// commit that brought its content, or closed). It reports whether the
// request was still open.
func (d *DB) CloseGitRequest(ctx context.Context, id, state, mergedCommit string, at time.Time) (bool, error) {
	res, err := d.ExecContext(ctx, d.q(`UPDATE stack_git_requests SET state = ?, merged_commit = ?, closed_at = ?
		WHERE id = ? AND state = ?`), state, mergedCommit, micros(at), id, GitRequestOpen)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
