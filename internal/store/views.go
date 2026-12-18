package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Kinds of a borrowed view ("Ansicht übernehmen", 0.6.0).
const (
	ViewAsUser     = "user"     // a certain user of a tenant
	ViewAsTenant   = "tenant"   // the administrators of a tenant, without a certain person
	ViewAsProvider = "provider" // the administrators of a provider with its sub-tenants
)

// Modes of a borrowed view.
const (
	ViewModeRead  = "read"  // nur ansehen: every change is refused
	ViewModeWrite = "write" // ändern erlaubt, with the target's permissions
)

// ViewSession is a borrowed view: the operator sees the installation as
// someone else for a limited time. It is bound to the operator's session.
type ViewSession struct {
	ID                string
	OperatorID        string
	OperatorName      string
	OperatorSessionID string
	Kind              string
	// TenantID is the tenant whose view was taken over (the provider for kind provider).
	TenantID string
	// ActiveTenantID is the tenant a provider view currently works in ("" = TenantID).
	ActiveTenantID string
	TargetUserID   string
	TargetName     string
	Mode           string
	Reason         string
	NotifyUser     bool
	NotifyAdmins   bool
	StartedAt      time.Time
	ExpiresAt      time.Time
	ConfirmedAt    *time.Time
	EndedAt        *time.Time
	EndReason      string
	EndedBy        string
}

// Active reports whether the view is neither ended nor expired at now.
func (v ViewSession) Active(now time.Time) bool { return v.EndedAt == nil && now.Before(v.ExpiresAt) }

// WorkTenant is the tenant the view works in.
func (v ViewSession) WorkTenant() string {
	if v.ActiveTenantID != "" {
		return v.ActiveTenantID
	}
	return v.TenantID
}

const viewColumns = `id, operator_id, operator_name, operator_session_id, kind, tenant_id, active_tenant_id, target_user_id,
	target_name, mode, reason, notify_user, notify_admins, started_at, expires_at, confirmed_at, ended_at, end_reason, ended_by`

func scanView(row interface{ Scan(...any) error }) (ViewSession, error) {
	var (
		v                  ViewSession
		started, expires   int64
		confirmed, endedAt sql.NullInt64
	)
	err := row.Scan(&v.ID, &v.OperatorID, &v.OperatorName, &v.OperatorSessionID, &v.Kind, &v.TenantID, &v.ActiveTenantID,
		&v.TargetUserID, &v.TargetName, &v.Mode, &v.Reason, &v.NotifyUser, &v.NotifyAdmins, &started, &expires, &confirmed,
		&endedAt, &v.EndReason, &v.EndedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return ViewSession{}, ErrNotFound
	}
	if err != nil {
		return ViewSession{}, err
	}
	v.StartedAt, v.ExpiresAt = fromMicros(started), fromMicros(expires)
	v.ConfirmedAt, v.EndedAt = fromNullMicros(confirmed), fromNullMicros(endedAt)
	return v, nil
}

func (d *DB) listViews(ctx context.Context, query string, args ...any) ([]ViewSession, error) {
	rows, err := d.QueryContext(ctx, d.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ViewSession
	for rows.Next() {
		v, err := scanView(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// CreateViewSession stores a new view. It fails with ErrConflict while the
// operator's session already has an open view.
func (d *DB) CreateViewSession(ctx context.Context, v ViewSession) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM view_sessions WHERE operator_session_id = ? AND ended_at IS NULL
			AND expires_at > ?`), v.OperatorSessionID, micros(v.StartedAt)).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrConflict
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO view_sessions (`+viewColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			v.ID, v.OperatorID, v.OperatorName, v.OperatorSessionID, v.Kind, v.TenantID, v.ActiveTenantID, v.TargetUserID,
			v.TargetName, v.Mode, v.Reason, v.NotifyUser, v.NotifyAdmins, micros(v.StartedAt), micros(v.ExpiresAt),
			nullMicros(v.ConfirmedAt), nullMicros(v.EndedAt), v.EndReason, v.EndedBy)
		return err
	})
}

// GetViewSession returns one view.
func (d *DB) GetViewSession(ctx context.Context, id string) (ViewSession, error) {
	return scanView(d.QueryRowContext(ctx, d.q(`SELECT `+viewColumns+` FROM view_sessions WHERE id = ?`), id))
}

// OpenViewForSession returns the view of a session that is not ended yet
// (it may have expired; the caller ends it then). ErrNotFound when there is none.
func (d *DB) OpenViewForSession(ctx context.Context, sessionID string) (ViewSession, error) {
	return scanView(d.QueryRowContext(ctx, d.q(`SELECT `+viewColumns+` FROM view_sessions WHERE operator_session_id = ?
		AND ended_at IS NULL ORDER BY started_at DESC LIMIT 1`), sessionID))
}

// OpenViewSessions returns every view that is not ended yet, newest first,
// expired ones and those whose session is gone included.
func (d *DB) OpenViewSessions(ctx context.Context) ([]ViewSession, error) {
	return d.listViews(ctx, `SELECT `+viewColumns+` FROM view_sessions WHERE ended_at IS NULL ORDER BY started_at DESC`)
}

// OrphanedViewSessions returns open views whose operator session no longer exists.
func (d *DB) OrphanedViewSessions(ctx context.Context) ([]ViewSession, error) {
	// Vendor views (Fernsupport) are bound to their grant and connection, not to a sign-in session.
	return d.listViews(ctx, `SELECT `+viewColumns+` FROM view_sessions v WHERE ended_at IS NULL AND kind <> 'vendor'
		AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.id = v.operator_session_id)`)
}

// EndViewSession marks a view as ended. It reports false when the view was
// already ended (someone else ended it first).
func (d *DB) EndViewSession(ctx context.Context, id string, at time.Time, reason, by string) (bool, error) {
	res, err := d.ExecContext(ctx, d.q(`UPDATE view_sessions SET ended_at = ?, end_reason = ?, ended_by = ?
		WHERE id = ? AND ended_at IS NULL`), micros(at), reason, by, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ExtendViewSession moves the end of an open view.
func (d *DB) ExtendViewSession(ctx context.Context, id string, expires time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE view_sessions SET expires_at = ? WHERE id = ? AND ended_at IS NULL`), micros(expires), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// SetViewActiveTenant changes the tenant a provider view works in.
func (d *DB) SetViewActiveTenant(ctx context.Context, id, tenantID string) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE view_sessions SET active_tenant_id = ? WHERE id = ? AND ended_at IS NULL`), tenantID, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// UserNotice is a notice for one person in the Eingang (0.6.0).
type UserNotice struct {
	ID        string
	UserID    string
	TenantID  string
	Kind      string
	RefID     string
	Data      string // JSON
	CreatedAt time.Time
	ReadAt    *time.Time
}

// Kinds of user notices.
const (
	NoticeViewAs = "viewas" // the operator took over the view of the person or their tenant
)

const noticeColumns = `id, user_id, tenant_id, kind, ref_id, data, created_at, read_at`

// CreateUserNotice stores a notice.
func (d *DB) CreateUserNotice(ctx context.Context, n UserNotice) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO user_notices (`+noticeColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		n.ID, n.UserID, n.TenantID, n.Kind, n.RefID, n.Data, micros(n.CreatedAt), nullMicros(n.ReadAt))
	return err
}

// UpdateNoticeData replaces the data of every notice about ref (e.g. when a view ends).
func (d *DB) UpdateNoticeData(ctx context.Context, ref, data string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE user_notices SET data = ? WHERE ref_id = ?`), data, ref)
	return err
}

// NoticesForRef returns the notices about ref.
func (d *DB) NoticesForRef(ctx context.Context, ref string) ([]UserNotice, error) {
	return d.listNotices(ctx, `SELECT `+noticeColumns+` FROM user_notices WHERE ref_id = ? ORDER BY created_at`, ref)
}

// ListUserNotices returns the newest notices of a user.
func (d *DB) ListUserNotices(ctx context.Context, userID string, limit int) ([]UserNotice, error) {
	return d.listNotices(ctx, `SELECT `+noticeColumns+` FROM user_notices WHERE user_id = ? ORDER BY created_at DESC LIMIT ?`, userID, limit)
}

// MarkUserNoticesRead marks every notice of a user as read.
func (d *DB) MarkUserNoticesRead(ctx context.Context, userID string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE user_notices SET read_at = ? WHERE user_id = ? AND read_at IS NULL`), micros(at), userID)
	return err
}

func (d *DB) listNotices(ctx context.Context, query string, args ...any) ([]UserNotice, error) {
	rows, err := d.QueryContext(ctx, d.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []UserNotice
	for rows.Next() {
		var (
			n       UserNotice
			created int64
			read    sql.NullInt64
		)
		if err := rows.Scan(&n.ID, &n.UserID, &n.TenantID, &n.Kind, &n.RefID, &n.Data, &created, &read); err != nil {
			return nil, err
		}
		n.CreatedAt, n.ReadAt = fromMicros(created), fromNullMicros(read)
		out = append(out, n)
	}
	return out, rows.Err()
}

// LookupTenantSetting returns a setting of one tenant; ok is false when it is not set.
func (d *DB) LookupTenantSetting(ctx context.Context, tenant, key string) (string, bool, error) {
	var v string
	err := d.QueryRowContext(ctx, d.q(`SELECT value FROM tenant_settings WHERE tenant_id = ? AND key = ?`), tenant, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// SetTenantSetting stores a setting of one tenant.
func (d *DB) SetTenantSetting(ctx context.Context, tenant, key, value string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM tenant_settings WHERE tenant_id = ? AND key = ?`), tenant, key); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO tenant_settings (tenant_id, key, value) VALUES (?, ?, ?)`), tenant, key, value)
		return err
	})
}
