package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// OAuth token kinds in oauth_tokens.
const (
	OAuthAccess  = "access"
	OAuthRefresh = "refresh"
)

// ErrOAuthReuse is returned when a rotated refresh token or a redeemed
// authorization code is presented again. The grant has been revoked.
var ErrOAuthReuse = errors.New("oauth token reused")

// OAuthClient is the remembered metadata of a client (for display).
type OAuthClient struct {
	ClientID     string
	Name         string
	URI          string
	Logo         string // data URL or ""
	RedirectURIs []string
	FetchedAt    time.Time
}

// OAuthRequest is an authorization request waiting for consent.
type OAuthRequest struct {
	ID            string
	BrowserHash   string
	ClientID      string
	RedirectURI   string
	State         string
	CodeChallenge string
	Scope         string
	Resource      string
	CreatedAt     time.Time
	ExpiresAt     time.Time
}

// OAuthCode is an issued authorization code (stored as hash).
type OAuthCode struct {
	CodeHash      string
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	Scope         string
	Resource      string
	UserID        string // service account
	TenantID      string
	ApprovedBy    string
	GrantID       string
	CreatedAt     time.Time
	ExpiresAt     time.Time
	UsedAt        *time.Time
}

// OAuthGrant is the consent for one client, bound to an API token of a
// service account.
type OAuthGrant struct {
	ID          string
	TenantID    string
	APITokenID  string
	UserID      string
	ClientID    string
	ClientName  string
	RedirectURI string
	Scope       string
	Resource    string
	ApprovedBy  string
	CreatedAt   time.Time
	LastUsedAt  *time.Time
	LastUsedIP  string
	ExpiresAt   time.Time

	// Filled by queries that join the account and the client.
	UserName   string
	ClientURI  string
	ClientLogo string
}

// OAuthToken is an access or refresh token (stored as hash).
type OAuthToken struct {
	TokenHash string
	GrantID   string
	Kind      string
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    *time.Time
}

// UpsertOAuthClient remembers the metadata of a client.
func (d *DB) UpsertOAuthClient(ctx context.Context, c OAuthClient) error {
	uris, _ := json.Marshal(c.RedirectURIs)
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO oauth_clients (client_id, name, client_uri, logo, redirect_uris, fetched_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (client_id) DO UPDATE SET name = excluded.name, client_uri = excluded.client_uri,
		logo = excluded.logo, redirect_uris = excluded.redirect_uris, fetched_at = excluded.fetched_at`),
		c.ClientID, c.Name, c.URI, c.Logo, string(uris), micros(c.FetchedAt))
	return err
}

// CreateOAuthRequest stores a pending authorization request.
func (d *DB) CreateOAuthRequest(ctx context.Context, r OAuthRequest) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO oauth_requests (id, browser_hash, client_id, redirect_uri, state, code_challenge,
		scope, resource, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.BrowserHash, r.ClientID, r.RedirectURI, r.State, r.CodeChallenge, r.Scope, r.Resource, micros(r.CreatedAt), micros(r.ExpiresAt))
	return err
}

const oauthRequestColumns = `id, browser_hash, client_id, redirect_uri, state, code_challenge, scope, resource, created_at, expires_at`

func scanOAuthRequest(row interface{ Scan(...any) error }) (OAuthRequest, error) {
	var r OAuthRequest
	var created, expires int64
	err := row.Scan(&r.ID, &r.BrowserHash, &r.ClientID, &r.RedirectURI, &r.State, &r.CodeChallenge, &r.Scope, &r.Resource, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthRequest{}, ErrNotFound
	}
	r.CreatedAt, r.ExpiresAt = fromMicros(created), fromMicros(expires)
	return r, err
}

// GetOAuthRequest returns a pending authorization request.
func (d *DB) GetOAuthRequest(ctx context.Context, id string) (OAuthRequest, error) {
	return scanOAuthRequest(d.QueryRowContext(ctx, d.q(`SELECT `+oauthRequestColumns+` FROM oauth_requests WHERE id = ?`), id))
}

// TakeOAuthRequest returns and deletes a pending request (single use).
func (d *DB) TakeOAuthRequest(ctx context.Context, id string) (OAuthRequest, error) {
	var r OAuthRequest
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		r, err = scanOAuthRequest(tx.QueryRowContext(ctx, d.q(`SELECT `+oauthRequestColumns+` FROM oauth_requests WHERE id = ?`), id))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, d.q(`DELETE FROM oauth_requests WHERE id = ?`), id)
		return err
	})
	return r, err
}

// CreateOAuthCode stores an authorization code.
func (d *DB) CreateOAuthCode(ctx context.Context, c OAuthCode) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO oauth_codes (code_hash, client_id, redirect_uri, code_challenge, scope, resource,
		user_id, tenant_id, approved_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		c.CodeHash, c.ClientID, c.RedirectURI, c.CodeChallenge, c.Scope, c.Resource, c.UserID, c.TenantID, c.ApprovedBy,
		micros(c.CreatedAt), micros(c.ExpiresAt))
	return err
}

// RedeemOAuthCode marks a code as used and returns it. A code that was
// already used revokes the grant it produced and returns ErrOAuthReuse
// (OAuth 2.1 4.1.3).
func (d *DB) RedeemOAuthCode(ctx context.Context, hash string, now time.Time) (OAuthCode, error) {
	var c OAuthCode
	var reused bool
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		var created, expires int64
		var used sql.NullInt64
		err := tx.QueryRowContext(ctx, d.q(`SELECT code_hash, client_id, redirect_uri, code_challenge, scope, resource, user_id,
			tenant_id, approved_by, grant_id, created_at, expires_at, used_at FROM oauth_codes WHERE code_hash = ?`), hash).
			Scan(&c.CodeHash, &c.ClientID, &c.RedirectURI, &c.CodeChallenge, &c.Scope, &c.Resource, &c.UserID, &c.TenantID,
				&c.ApprovedBy, &c.GrantID, &created, &expires, &used)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		c.CreatedAt, c.ExpiresAt, c.UsedAt = fromMicros(created), fromMicros(expires), fromNullMicros(used)
		if c.UsedAt != nil {
			reused = true
			if c.GrantID != "" {
				return deleteGrantTx(ctx, d, tx, c.GrantID)
			}
			return nil
		}
		res, err := tx.ExecContext(ctx, d.q(`UPDATE oauth_codes SET used_at = ? WHERE code_hash = ? AND used_at IS NULL`), micros(now), hash)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			reused = true
			return err
		}
		return nil
	})
	if err == nil && reused {
		return c, ErrOAuthReuse
	}
	return c, err
}

// deleteGrantTx removes a grant together with its API token.
func deleteGrantTx(ctx context.Context, d *DB, tx *sql.Tx, grantID string) error {
	_, err := tx.ExecContext(ctx, d.q(`DELETE FROM api_tokens WHERE id IN (SELECT api_token_id FROM oauth_grants WHERE id = ?)`), grantID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, d.q(`DELETE FROM oauth_grants WHERE id = ?`), grantID)
	return err
}

func insertOAuthTokens(ctx context.Context, d *DB, tx *sql.Tx, toks []OAuthToken) error {
	for _, t := range toks {
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO oauth_tokens (token_hash, grant_id, kind, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?)`), t.TokenHash, t.GrantID, t.Kind, micros(t.CreatedAt), micros(t.ExpiresAt)); err != nil {
			return err
		}
	}
	return nil
}

// CreateOAuthGrant stores the API token of a grant, the grant and its
// first tokens in one transaction and links the code to the grant.
func (d *DB) CreateOAuthGrant(ctx context.Context, tok APIToken, g OAuthGrant, codeHash string, toks []OAuthToken) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO api_tokens (id, user_id, name, prefix, token_hash, permissions, expires_at,
			created_at, created_by, tenant_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			tok.ID, tok.UserID, tok.Name, tok.Prefix, tok.TokenHash, strings.Join(tok.Permissions, " "), nullMicros(tok.ExpiresAt),
			micros(tok.CreatedAt), tok.CreatedBy, tok.TenantID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO oauth_grants (id, tenant_id, api_token_id, user_id, client_id, client_name,
			redirect_uri, scope, resource, approved_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			g.ID, g.TenantID, g.APITokenID, g.UserID, g.ClientID, g.ClientName, g.RedirectURI, g.Scope, g.Resource, g.ApprovedBy,
			micros(g.CreatedAt), micros(g.ExpiresAt)); err != nil {
			return err
		}
		if codeHash != "" {
			if _, err := tx.ExecContext(ctx, d.q(`UPDATE oauth_codes SET grant_id = ? WHERE code_hash = ?`), g.ID, codeHash); err != nil {
				return err
			}
		}
		return insertOAuthTokens(ctx, d, tx, toks)
	})
}

const oauthGrantColumns = `g.id, g.tenant_id, g.api_token_id, g.user_id, g.client_id, g.client_name, g.redirect_uri, g.scope,
	g.resource, g.approved_by, g.created_at, g.last_used_at, g.last_used_ip, g.expires_at, u.username,
	COALESCE(c.client_uri, ''), COALESCE(c.logo, '')`

const oauthGrantFrom = ` FROM oauth_grants g JOIN users u ON u.id = g.user_id LEFT JOIN oauth_clients c ON c.client_id = g.client_id`

func scanOAuthGrant(row interface{ Scan(...any) error }) (OAuthGrant, error) {
	var g OAuthGrant
	var created, expires int64
	var used sql.NullInt64
	err := row.Scan(&g.ID, &g.TenantID, &g.APITokenID, &g.UserID, &g.ClientID, &g.ClientName, &g.RedirectURI, &g.Scope,
		&g.Resource, &g.ApprovedBy, &created, &used, &g.LastUsedIP, &expires, &g.UserName, &g.ClientURI, &g.ClientLogo)
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthGrant{}, ErrNotFound
	}
	g.CreatedAt, g.LastUsedAt, g.ExpiresAt = fromMicros(created), fromNullMicros(used), fromMicros(expires)
	return g, err
}

// ListOAuthGrants returns the grants of the tenant of ctx, newest first.
func (d *DB) ListOAuthGrants(ctx context.Context) ([]OAuthGrant, error) {
	cond, args := tenantCond(ctx, "g.tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+oauthGrantColumns+oauthGrantFrom+` WHERE 1 = 1`+cond+
		` ORDER BY g.created_at DESC, g.id`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []OAuthGrant{}
	for rows.Next() {
		g, err := scanOAuthGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GetOAuthGrant returns one grant (tenant-scoped).
func (d *DB) GetOAuthGrant(ctx context.Context, id string) (OAuthGrant, error) {
	cond, args := tenantCond(ctx, "g.tenant_id")
	return scanOAuthGrant(d.QueryRowContext(ctx, d.q(`SELECT `+oauthGrantColumns+oauthGrantFrom+` WHERE g.id = ?`+cond),
		append([]any{id}, args...)...))
}

// DeleteOAuthGrant revokes a grant with its API token and tokens.
func (d *DB) DeleteOAuthGrant(ctx context.Context, id string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	return d.InTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM oauth_grants WHERE id = ?`+cond), append([]any{id}, args...)...).
			Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return deleteGrantTx(ctx, d, tx, id)
	})
}

// LookupOAuthToken returns a token and its grant by hash (unscoped).
func (d *DB) LookupOAuthToken(ctx context.Context, hash string) (OAuthToken, OAuthGrant, error) {
	var t OAuthToken
	var created, expires int64
	var used sql.NullInt64
	row := d.QueryRowContext(ctx, d.q(`SELECT t.token_hash, t.grant_id, t.kind, t.created_at, t.expires_at, t.used_at, `+
		oauthGrantColumns+` FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id JOIN users u ON u.id = g.user_id
		LEFT JOIN oauth_clients c ON c.client_id = g.client_id WHERE t.token_hash = ?`), hash)
	var g OAuthGrant
	var gCreated, gExpires int64
	var gUsed sql.NullInt64
	err := row.Scan(&t.TokenHash, &t.GrantID, &t.Kind, &created, &expires, &used,
		&g.ID, &g.TenantID, &g.APITokenID, &g.UserID, &g.ClientID, &g.ClientName, &g.RedirectURI, &g.Scope,
		&g.Resource, &g.ApprovedBy, &gCreated, &gUsed, &g.LastUsedIP, &gExpires, &g.UserName, &g.ClientURI, &g.ClientLogo)
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthToken{}, OAuthGrant{}, ErrNotFound
	}
	if err != nil {
		return OAuthToken{}, OAuthGrant{}, err
	}
	t.CreatedAt, t.ExpiresAt, t.UsedAt = fromMicros(created), fromMicros(expires), fromNullMicros(used)
	g.CreatedAt, g.LastUsedAt, g.ExpiresAt = fromMicros(gCreated), fromNullMicros(gUsed), fromMicros(gExpires)
	return t, g, nil
}

// RotateOAuthRefresh marks the refresh token oldHash as used and stores
// the new tokens; the grant (and its API token) live until expires. A
// refresh token that was already rotated revokes the whole grant and
// returns ErrOAuthReuse.
func (d *DB) RotateOAuthRefresh(ctx context.Context, oldHash string, now, expires time.Time, toks []OAuthToken) error {
	var reuse bool
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		var grantID string
		var used sql.NullInt64
		err := tx.QueryRowContext(ctx, d.q(`SELECT grant_id, used_at FROM oauth_tokens WHERE token_hash = ? AND kind = ?`),
			oldHash, OAuthRefresh).Scan(&grantID, &used)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// The conditional update makes concurrent refreshes with the same
		// token race safely (PostgreSQL row lock): only one wins.
		rotated := false
		if !used.Valid {
			res, err := tx.ExecContext(ctx, d.q(`UPDATE oauth_tokens SET used_at = ? WHERE token_hash = ? AND used_at IS NULL`),
				micros(now), oldHash)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			rotated = n == 1
		}
		if !rotated {
			reuse = true
			return deleteGrantTx(ctx, d, tx, grantID)
		}
		// Access tokens of the previous round stay valid until they expire.
		if _, err := tx.ExecContext(ctx, d.q(`UPDATE oauth_grants SET expires_at = ? WHERE id = ?`), micros(expires), grantID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`UPDATE api_tokens SET expires_at = ? WHERE id IN
			(SELECT api_token_id FROM oauth_grants WHERE id = ?)`), micros(expires), grantID); err != nil {
			return err
		}
		for i := range toks {
			toks[i].GrantID = grantID
		}
		return insertOAuthTokens(ctx, d, tx, toks)
	})
	if err == nil && reuse {
		return ErrOAuthReuse
	}
	return err
}

// DeleteOAuthToken removes one access token (revocation, RFC 7009).
func (d *DB) DeleteOAuthToken(ctx context.Context, hash string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM oauth_tokens WHERE token_hash = ?`), hash)
	return err
}

// RevokeOAuthGrant removes a grant regardless of tenant (token revocation
// by the client, reuse detection).
func (d *DB) RevokeOAuthGrant(ctx context.Context, grantID string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error { return deleteGrantTx(ctx, d, tx, grantID) })
}

// TouchOAuthGrant records the last use of a grant.
func (d *DB) TouchOAuthGrant(ctx context.Context, id string, at time.Time, ip string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE oauth_grants SET last_used_at = ?, last_used_ip = ? WHERE id = ?`), micros(at), ip, id)
	return err
}

// CleanupOAuth deletes expired requests, codes and tokens, and grants whose
// refresh horizon has passed (with their API tokens).
func (d *DB) CleanupOAuth(ctx context.Context, now time.Time) error {
	n := micros(now)
	return d.InTx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM oauth_requests WHERE expires_at < ?`,
			// Codes are kept an hour longer to recognise a replay.
			`DELETE FROM oauth_codes WHERE expires_at < ?`,
			`DELETE FROM oauth_tokens WHERE expires_at < ?`,
			`DELETE FROM api_tokens WHERE id IN (SELECT api_token_id FROM oauth_grants WHERE expires_at < ?)`,
			`DELETE FROM oauth_grants WHERE expires_at < ?`,
		} {
			arg := n
			if strings.Contains(q, "oauth_codes") {
				arg = micros(now.Add(-time.Hour))
			}
			if _, err := tx.ExecContext(ctx, d.q(q), arg); err != nil {
				return err
			}
		}
		return nil
	})
}

// Kinds of accounts CON10ER creates for the assistant.
const (
	AssistantAccountOAuth   = "oauth"
	AssistantAccountProgram = "program"
)

// AssistantAccount is a service account CON10ER created on its own.
type AssistantAccount struct {
	UserID     string
	TenantID   string
	Kind       string
	ClientKey  string
	CreatedAt  time.Time
	RemindedAt *time.Time

	// Filled by ListAssistantAccounts.
	UserName string
	Disabled bool
}

// CreateAssistantAccount records an automatically created account.
func (d *DB) CreateAssistantAccount(ctx context.Context, a AssistantAccount) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO assistant_accounts (user_id, tenant_id, kind, client_key, created_at)
		VALUES (?, ?, ?, ?, ?)`), a.UserID, a.TenantID, a.Kind, a.ClientKey, micros(a.CreatedAt))
	return err
}

const assistantAccountColumns = `a.user_id, a.tenant_id, a.kind, a.client_key, a.created_at, a.reminded_at, u.username, u.disabled`

func scanAssistantAccount(row interface{ Scan(...any) error }) (AssistantAccount, error) {
	var a AssistantAccount
	var created int64
	var reminded sql.NullInt64
	err := row.Scan(&a.UserID, &a.TenantID, &a.Kind, &a.ClientKey, &created, &reminded, &a.UserName, &a.Disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return AssistantAccount{}, ErrNotFound
	}
	a.CreatedAt, a.RemindedAt = fromMicros(created), fromNullMicros(reminded)
	return a, err
}

// FindAssistantAccount returns the automatic account of a client.
func (d *DB) FindAssistantAccount(ctx context.Context, tenantID, kind, clientKey string) (AssistantAccount, error) {
	return scanAssistantAccount(d.QueryRowContext(ctx, d.q(`SELECT `+assistantAccountColumns+` FROM assistant_accounts a
		JOIN users u ON u.id = a.user_id WHERE a.tenant_id = ? AND a.kind = ? AND a.client_key = ? ORDER BY a.created_at LIMIT 1`),
		tenantID, kind, clientKey))
}

// ListAssistantAccounts returns the automatic accounts (tenant-scoped).
func (d *DB) ListAssistantAccounts(ctx context.Context) ([]AssistantAccount, error) {
	cond, args := tenantCond(ctx, "a.tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+assistantAccountColumns+` FROM assistant_accounts a JOIN users u ON u.id = a.user_id
		WHERE 1 = 1`+cond+` ORDER BY a.created_at, a.user_id`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []AssistantAccount{}
	for rows.Next() {
		a, err := scanAssistantAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAssistantReminded records that an expiry reminder was sent.
func (d *DB) SetAssistantReminded(ctx context.Context, userID string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE assistant_accounts SET reminded_at = ? WHERE user_id = ?`), micros(at), userID)
	return err
}

// StaleAssistantAccounts returns automatic accounts created before cutoff
// that have no API token valid after cutoff (grants work through tokens,
// so accounts with a connected client are never stale).
func (d *DB) StaleAssistantAccounts(ctx context.Context, cutoff time.Time) ([]AssistantAccount, error) {
	c := micros(cutoff)
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+assistantAccountColumns+` FROM assistant_accounts a JOIN users u ON u.id = a.user_id
		WHERE a.created_at < ? AND NOT EXISTS (SELECT 1 FROM api_tokens t WHERE t.user_id = a.user_id
		AND (t.expires_at IS NULL OR t.expires_at > ? OR COALESCE(t.last_used_at, 0) > ?))`), c, c, c)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []AssistantAccount{}
	for rows.Next() {
		a, err := scanAssistantAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
