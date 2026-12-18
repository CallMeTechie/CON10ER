package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// ViewAsVendor is the kind of a view the vendor's remote support works in
// (Fernsupport, 0.6.0). It is not bound to a sign-in session of this
// installation but to a support grant and its relay connection.
const ViewAsVendor = "vendor"

// VendorSessionPrefix starts the OperatorSessionID of vendor views
// ("support:<grant id>").
const VendorSessionPrefix = "support:"

// NoticeRemoteSupport is the kind of notices about remote support.
const NoticeRemoteSupport = "remote_support"

// SupportGrant is a release of remote support by an administrator.
type SupportGrant struct {
	ID               string
	Code             string
	TenantIDs        []string
	Mode             string
	Minutes          int
	CreatedBy        string
	CreatedByName    string
	CreatedAt        time.Time
	ExpiresAt        time.Time
	EndedAt          *time.Time
	EndReason        string
	EndedBy          string
	VendorEmail      string
	VendorName       string
	FirstConnectedAt *time.Time
	ConnectedSeconds int
}

// Open reports whether the grant is neither ended nor expired at now.
func (g SupportGrant) Open(now time.Time) bool { return g.EndedAt == nil && now.Before(g.ExpiresAt) }

const grantColumns = `id, code, tenant_ids, mode, minutes, created_by, created_by_name, created_at, expires_at, ended_at,
	end_reason, ended_by, vendor_email, vendor_name, first_connected_at, connected_seconds`

func scanGrant(row interface{ Scan(...any) error }) (SupportGrant, error) {
	var (
		g                SupportGrant
		tenants          string
		created, expires int64
		ended, first     sql.NullInt64
	)
	err := row.Scan(&g.ID, &g.Code, &tenants, &g.Mode, &g.Minutes, &g.CreatedBy, &g.CreatedByName, &created, &expires, &ended,
		&g.EndReason, &g.EndedBy, &g.VendorEmail, &g.VendorName, &first, &g.ConnectedSeconds)
	if errors.Is(err, sql.ErrNoRows) {
		return SupportGrant{}, ErrNotFound
	}
	if err != nil {
		return SupportGrant{}, err
	}
	_ = json.Unmarshal([]byte(tenants), &g.TenantIDs)
	g.CreatedAt, g.ExpiresAt = fromMicros(created), fromMicros(expires)
	g.EndedAt, g.FirstConnectedAt = fromNullMicros(ended), fromNullMicros(first)
	return g, nil
}

func (d *DB) listGrants(ctx context.Context, query string, args ...any) ([]SupportGrant, error) {
	rows, err := d.QueryContext(ctx, d.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SupportGrant
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// CreateSupportGrant stores a new grant.
func (d *DB) CreateSupportGrant(ctx context.Context, g SupportGrant) error {
	tenants, err := json.Marshal(g.TenantIDs)
	if err != nil {
		return err
	}
	_, err = d.ExecContext(ctx, d.q(`INSERT INTO support_grants (`+grantColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		g.ID, g.Code, string(tenants), g.Mode, g.Minutes, g.CreatedBy, g.CreatedByName, micros(g.CreatedAt), micros(g.ExpiresAt),
		nullMicros(g.EndedAt), g.EndReason, g.EndedBy, g.VendorEmail, g.VendorName, nullMicros(g.FirstConnectedAt), g.ConnectedSeconds)
	return err
}

// GetSupportGrant returns one grant.
func (d *DB) GetSupportGrant(ctx context.Context, id string) (SupportGrant, error) {
	return scanGrant(d.QueryRowContext(ctx, d.q(`SELECT `+grantColumns+` FROM support_grants WHERE id = ?`), id))
}

// OpenSupportGrants returns the grants not ended yet (expired ones included), newest first.
func (d *DB) OpenSupportGrants(ctx context.Context) ([]SupportGrant, error) {
	return d.listGrants(ctx, `SELECT `+grantColumns+` FROM support_grants WHERE ended_at IS NULL ORDER BY created_at DESC`)
}

// ListSupportGrants returns the newest grants.
func (d *DB) ListSupportGrants(ctx context.Context, limit int) ([]SupportGrant, error) {
	return d.listGrants(ctx, `SELECT `+grantColumns+` FROM support_grants ORDER BY created_at DESC LIMIT ?`, limit)
}

// SetSupportGrantCode records the code the relay handed out.
func (d *DB) SetSupportGrantCode(ctx context.Context, id, code string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE support_grants SET code = ? WHERE id = ?`), code, id)
	return err
}

// EndSupportGrant ends a grant; false when it was already ended.
func (d *DB) EndSupportGrant(ctx context.Context, id string, at time.Time, reason, by string) (bool, error) {
	res, err := d.ExecContext(ctx, d.q(`UPDATE support_grants SET ended_at = ?, end_reason = ?, ended_by = ?
		WHERE id = ? AND ended_at IS NULL`), micros(at), reason, by, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// BindSupportVendor binds the first support person to an open grant. It
// fails with ErrConflict when another person is bound already.
func (d *DB) BindSupportVendor(ctx context.Context, id, email, name string, at time.Time) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		var bound string
		var ended sql.NullInt64
		err := tx.QueryRowContext(ctx, d.q(`SELECT vendor_email, ended_at FROM support_grants WHERE id = ?`), id).Scan(&bound, &ended)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if ended.Valid {
			return ErrNotFound
		}
		if bound != "" && bound != email {
			return ErrConflict
		}
		_, err = tx.ExecContext(ctx, d.q(`UPDATE support_grants SET vendor_email = ?, vendor_name = ?,
			first_connected_at = COALESCE(first_connected_at, ?) WHERE id = ?`), email, name, micros(at), id)
		return err
	})
}

// AddSupportConnected adds the length of a finished connection.
func (d *DB) AddSupportConnected(ctx context.Context, id string, seconds int) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE support_grants SET connected_seconds = connected_seconds + ? WHERE id = ?`), seconds, id)
	return err
}

// SupportEvent is one entry of the live log of a grant.
type SupportEvent struct {
	ID      string
	GrantID string
	At      time.Time
	Kind    string
	Data    string // JSON
}

// AddSupportEvent stores an event.
func (d *DB) AddSupportEvent(ctx context.Context, e SupportEvent) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO support_events (id, grant_id, at, kind, data) VALUES (?, ?, ?, ?, ?)`),
		e.ID, e.GrantID, micros(e.At), e.Kind, e.Data)
	return err
}

// ListSupportEvents returns the newest events of a grant, oldest first.
func (d *DB) ListSupportEvents(ctx context.Context, grantID string, limit int) ([]SupportEvent, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT id, grant_id, at, kind, data FROM support_events WHERE grant_id = ?
		ORDER BY at DESC LIMIT ?`), grantID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SupportEvent
	for rows.Next() {
		var (
			e  SupportEvent
			at int64
		)
		if err := rows.Scan(&e.ID, &e.GrantID, &at, &e.Kind, &e.Data); err != nil {
			return nil, err
		}
		e.At = fromMicros(at)
		out = append([]SupportEvent{e}, out...)
	}
	return out, rows.Err()
}

// UseSupportToken records the ID of a vendor token. It fails with
// ErrConflict when the token was used before. Expired IDs are removed.
func (d *DB) UseSupportToken(ctx context.Context, jti string, expires, now time.Time) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM support_token_uses WHERE expires_at < ?`), micros(now.Add(-time.Hour))); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM support_token_uses WHERE jti = ?`), jti).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrConflict
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO support_token_uses (jti, expires_at) VALUES (?, ?)`), jti, micros(expires))
		if isUniqueViolation(err) {
			return ErrConflict
		}
		return err
	})
}

// VendorViews returns the views of a grant (support:<id>), newest first.
func (d *DB) VendorViews(ctx context.Context, grantID string) ([]ViewSession, error) {
	return d.listViews(ctx, `SELECT `+viewColumns+` FROM view_sessions WHERE operator_session_id = ? ORDER BY started_at DESC`,
		VendorSessionPrefix+grantID)
}
