package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Session is a server-side login session. Only the hash of the token is stored.
type Session struct {
	ID         string
	TokenHash  string
	UserID     string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	IP         string
	UserAgent  string
	// MFAAt is the time of the last second-factor verification (nil: never).
	MFAAt *time.Time
	// TenantID is the active tenant of the session ("" is the platform view).
	TenantID string
}

const sessionColumns = `id, token_hash, user_id, created_at, last_seen_at, expires_at, ip, user_agent, mfa_at, tenant_id`

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	var (
		s                      Session
		created, seen, expires int64
		mfa                    sql.NullInt64
	)
	err := row.Scan(&s.ID, &s.TokenHash, &s.UserID, &created, &seen, &expires, &s.IP, &s.UserAgent, &mfa, &s.TenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	s.CreatedAt, s.LastSeenAt, s.ExpiresAt = fromMicros(created), fromMicros(seen), fromMicros(expires)
	s.MFAAt = fromNullMicros(mfa)
	return s, nil
}

// CreateSession stores a new session.
func (d *DB) CreateSession(ctx context.Context, s Session) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO sessions (`+sessionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?,
		COALESCE(NULLIF(?, ''), (SELECT tenant_id FROM users WHERE id = ?), 'default'))`),
		s.ID, s.TokenHash, s.UserID, micros(s.CreatedAt), micros(s.LastSeenAt), micros(s.ExpiresAt), s.IP, s.UserAgent, nullMicros(s.MFAAt),
		s.TenantID, s.UserID)
	return err
}

// SetSessionMFA records a second-factor verification for a session.
func (d *DB) SetSessionMFA(ctx context.Context, id string, at time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE sessions SET mfa_at = ? WHERE id = ?`), micros(at), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// GetSessionByTokenHash returns the session for a token hash.
func (d *DB) GetSessionByTokenHash(ctx context.Context, hash string) (Session, error) {
	return scanSession(d.QueryRowContext(ctx, d.q(`SELECT `+sessionColumns+` FROM sessions WHERE token_hash = ?`), hash))
}

// SetSessionTenant switches the active tenant of a session ("" is the
// platform view of platform administrators).
func (d *DB) SetSessionTenant(ctx context.Context, id, tenantID string) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE sessions SET tenant_id = ? WHERE id = ?`), tenantID, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// TouchSession updates the last-seen time.
func (d *DB) TouchSession(ctx context.Context, id string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE sessions SET last_seen_at = ? WHERE id = ?`), micros(at), id)
	return err
}

// ListUserSessions returns the sessions of a user, newest first.
func (d *DB) ListUserSessions(ctx context.Context, userID string) ([]Session, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+sessionColumns+` FROM sessions WHERE user_id = ? ORDER BY last_seen_at DESC`), userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Session
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteSession removes one session of a user.
func (d *DB) DeleteSession(ctx context.Context, userID, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM sessions WHERE id = ? AND user_id = ?`), id, userID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteUserSessions removes all sessions of a user except keepID (may be empty).
func (d *DB) DeleteUserSessions(ctx context.Context, userID, keepID string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM sessions WHERE user_id = ? AND id <> ?`), userID, keepID)
	return err
}

// DeleteExpiredSessions removes sessions that expired or were idle too long.
func (d *DB) DeleteExpiredSessions(ctx context.Context, now time.Time, idle time.Duration) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM sessions WHERE expires_at < ? OR last_seen_at < ?`),
		micros(now), micros(now.Add(-idle)))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
