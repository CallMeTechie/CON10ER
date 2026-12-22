package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// APIToken is a bearer token of a user or service account.
type APIToken struct {
	ID          string
	UserID      string
	Name        string
	Prefix      string
	TokenHash   string
	Permissions []string // empty: all permissions of the owner
	ExpiresAt   *time.Time
	CreatedAt   time.Time
	CreatedBy   string
	LastUsedAt  *time.Time
	LastUsedIP  string
	// TenantID is the tenant the token works in ("" when created: the
	// tenant of ctx, else the owner's home tenant).
	TenantID string

	// Filled by queries that join the owner.
	OwnerName string
	OwnerKind string
}

// tokenColumns lists the selected columns (not a credential).
//
//nolint:gosec // G101: column names only
const tokenColumns = `t.id, t.user_id, t.name, t.prefix, t.token_hash, t.permissions, t.expires_at, t.created_at,
	t.created_by, t.last_used_at, t.last_used_ip, u.username, u.kind, t.tenant_id`

func scanToken(row interface{ Scan(...any) error }) (APIToken, error) {
	var (
		t             APIToken
		perms         string
		expires, used sql.NullInt64
		created       int64
	)
	err := row.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.TokenHash, &perms, &expires, &created,
		&t.CreatedBy, &used, &t.LastUsedIP, &t.OwnerName, &t.OwnerKind, &t.TenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return APIToken{}, ErrNotFound
	}
	if err != nil {
		return APIToken{}, err
	}
	t.Permissions = strings.Fields(perms)
	t.ExpiresAt, t.LastUsedAt, t.CreatedAt = fromNullMicros(expires), fromNullMicros(used), fromMicros(created)
	return t, nil
}

// CreateAPIToken stores a token.
func (d *DB) CreateAPIToken(ctx context.Context, t APIToken) error {
	tenant := t.TenantID
	if tenant == "" {
		tenant, _ = TenantFrom(ctx)
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO api_tokens (id, user_id, name, prefix, token_hash, permissions, expires_at,
		created_at, created_by, tenant_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?,
		COALESCE(NULLIF(?, ''), (SELECT tenant_id FROM users WHERE id = ?), 'default'))`),
		t.ID, t.UserID, t.Name, t.Prefix, t.TokenHash, strings.Join(t.Permissions, " "), nullMicros(t.ExpiresAt),
		micros(t.CreatedAt), t.CreatedBy, tenant, t.UserID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetAPITokenByHash returns the token with the given hash.
func (d *DB) GetAPITokenByHash(ctx context.Context, hash string) (APIToken, error) {
	return scanToken(d.QueryRowContext(ctx, d.q(`SELECT `+tokenColumns+` FROM api_tokens t JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = ?`), hash))
}

// ListAPITokens returns the tokens of a user ("" for all), newest first.
func (d *DB) ListAPITokens(ctx context.Context, userID string) ([]APIToken, error) {
	cond, args := tenantCond(ctx, "t.tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+tokenColumns+` FROM api_tokens t JOIN users u ON u.id = t.user_id
		WHERE (t.user_id = ? OR ? = '')`+cond+` ORDER BY t.created_at DESC, t.id`), append([]any{userID, userID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []APIToken{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetAPIToken returns one token.
func (d *DB) GetAPIToken(ctx context.Context, id string) (APIToken, error) {
	cond, args := tenantCond(ctx, "t.tenant_id")
	return scanToken(d.QueryRowContext(ctx, d.q(`SELECT `+tokenColumns+` FROM api_tokens t JOIN users u ON u.id = t.user_id
		WHERE t.id = ?`+cond), append([]any{id}, args...)...))
}

// DeleteAPIToken removes a token.
func (d *DB) DeleteAPIToken(ctx context.Context, id string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM api_tokens WHERE id = ?`+cond), append([]any{id}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// ExpireAPIToken sets when a token stops working.
func (d *DB) ExpireAPIToken(ctx context.Context, id string, at time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE api_tokens SET expires_at = ? WHERE id = ?`), micros(at), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// TouchAPIToken records the last use of a token.
func (d *DB) TouchAPIToken(ctx context.Context, id string, at time.Time, ip string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE api_tokens SET last_used_at = ?, last_used_ip = ? WHERE id = ?`), micros(at), ip, id)
	return err
}
