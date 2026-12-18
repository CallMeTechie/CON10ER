-- +goose Up
-- Fernsupport (0.6.0): an administrator grants the vendor's support access
-- for a limited time. The installation dials out to the relay; nothing here
-- is reachable from outside. A grant names the tenants and the mode; the
-- support person who connects first is bound to it.
CREATE TABLE support_grants (
    id                 TEXT PRIMARY KEY,
    code               TEXT NOT NULL DEFAULT '',
    tenant_ids         TEXT NOT NULL DEFAULT '[]',
    mode               TEXT NOT NULL,
    minutes            INTEGER NOT NULL,
    created_by         TEXT NOT NULL,
    created_by_name    TEXT NOT NULL DEFAULT '',
    created_at         INTEGER NOT NULL,
    expires_at         INTEGER NOT NULL,
    ended_at           INTEGER,
    end_reason         TEXT NOT NULL DEFAULT '',
    ended_by           TEXT NOT NULL DEFAULT '',
    vendor_email       TEXT NOT NULL DEFAULT '',
    vendor_name        TEXT NOT NULL DEFAULT '',
    first_connected_at INTEGER,
    connected_seconds  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX support_grants_open ON support_grants (ended_at, expires_at);

-- What the support did, for the live log on the customer's page (the
-- audit log has the same events).
CREATE TABLE support_events (
    id       TEXT PRIMARY KEY,
    grant_id TEXT NOT NULL,
    at       INTEGER NOT NULL,
    kind     TEXT NOT NULL,
    data     TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX support_events_grant ON support_events (grant_id, at);

-- IDs of vendor tokens already used (a token works once).
CREATE TABLE support_token_uses (
    jti        TEXT PRIMARY KEY,
    expires_at INTEGER NOT NULL
);

-- +goose Down
DROP TABLE support_token_uses;
DROP TABLE support_events;
DROP TABLE support_grants;
