-- +goose Up
-- OAuth 2.1 for the MCP server (0.4.1). Clients identify themselves with a
-- Client ID Metadata Document (an https URL); oauth_clients keeps what was
-- shown on the consent page. oauth_requests are authorization requests
-- waiting for sign-in and consent (browser_hash binds them to the browser
-- that started them), oauth_codes the issued authorization codes (only
-- hashes). A grant is the consent of a person for one client: it works
-- through api_tokens row api_token_id of the chosen service account, so
-- the client has exactly the rights, tenant and approval duties of an API
-- token of that account; deleting the token or the account ends the grant.
-- expires_at of a grant slides with every refresh. oauth_tokens holds the
-- hashes of access and refresh tokens; used_at marks rotated refresh tokens
-- (presenting one again revokes the grant).
CREATE TABLE oauth_clients (
    client_id     TEXT PRIMARY KEY,
    name          TEXT NOT NULL DEFAULT '',
    client_uri    TEXT NOT NULL DEFAULT '',
    logo          TEXT NOT NULL DEFAULT '',
    redirect_uris TEXT NOT NULL DEFAULT '',
    fetched_at    INTEGER NOT NULL
);

CREATE TABLE oauth_requests (
    id             TEXT PRIMARY KEY,
    browser_hash   TEXT NOT NULL,
    client_id      TEXT NOT NULL,
    redirect_uri   TEXT NOT NULL,
    state          TEXT NOT NULL DEFAULT '',
    code_challenge TEXT NOT NULL,
    scope          TEXT NOT NULL DEFAULT '',
    resource       TEXT NOT NULL,
    created_at     INTEGER NOT NULL,
    expires_at     INTEGER NOT NULL
);

CREATE TABLE oauth_codes (
    code_hash      TEXT PRIMARY KEY,
    client_id      TEXT NOT NULL,
    redirect_uri   TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    scope          TEXT NOT NULL DEFAULT '',
    resource       TEXT NOT NULL,
    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tenant_id      TEXT NOT NULL DEFAULT 'default',
    approved_by    TEXT NOT NULL DEFAULT '',
    grant_id       TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    expires_at     INTEGER NOT NULL,
    used_at        INTEGER
);

CREATE TABLE oauth_grants (
    id           TEXT PRIMARY KEY,
    tenant_id    TEXT NOT NULL DEFAULT 'default',
    api_token_id TEXT NOT NULL REFERENCES api_tokens(id) ON DELETE CASCADE,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id    TEXT NOT NULL,
    client_name  TEXT NOT NULL DEFAULT '',
    redirect_uri TEXT NOT NULL,
    scope        TEXT NOT NULL DEFAULT '',
    resource     TEXT NOT NULL,
    approved_by  TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER,
    last_used_ip TEXT NOT NULL DEFAULT '',
    expires_at   INTEGER NOT NULL
);
CREATE INDEX oauth_grants_tenant ON oauth_grants (tenant_id);
CREATE INDEX oauth_grants_token ON oauth_grants (api_token_id);

CREATE TABLE oauth_tokens (
    token_hash TEXT PRIMARY KEY,
    grant_id   TEXT NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at    INTEGER
);
CREATE INDEX oauth_tokens_grant ON oauth_tokens (grant_id);

-- Accounts CON10ER created on its own for the assistant (0.4.1): one per
-- OAuth client (client_key = client ID) and one per kind of program
-- (client_key = claude-code, codex, cursor, other). They are reused when the
-- same client connects again and removed after 30 days without a valid
-- token. reminded_at notes the last expiry reminder of a program token.
CREATE TABLE assistant_accounts (
    user_id     TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    tenant_id   TEXT NOT NULL DEFAULT 'default',
    kind        TEXT NOT NULL,
    client_key  TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    reminded_at INTEGER
);
CREATE INDEX assistant_accounts_client ON assistant_accounts (tenant_id, kind, client_key);

-- +goose Down
DROP TABLE assistant_accounts;
DROP TABLE oauth_tokens;
DROP TABLE oauth_grants;
DROP TABLE oauth_codes;
DROP TABLE oauth_requests;
DROP TABLE oauth_clients;
