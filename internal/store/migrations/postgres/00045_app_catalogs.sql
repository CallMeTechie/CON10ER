-- +goose Up
-- App-Vorlagen (M33): catalogs from Git per tenant (Pro: app_catalog_git).
-- The official catalog is embedded in the server and has no row. files is
-- the JSON of the last fetched catalog files (path -> content), commit_id
-- the commit they came from; signature is signed, unsigned or invalid
-- (key_id names the key), last_error the problem of the last refresh.
-- public_key is an optional ed25519 key ("ed25519:<base64>") the catalog
-- must be signed with.
CREATE TABLE app_catalog_sources (
    id            TEXT PRIMARY KEY,
    tenant_id     TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          TEXT NOT NULL,
    url           TEXT NOT NULL,
    ref           TEXT NOT NULL DEFAULT '',
    path          TEXT NOT NULL DEFAULT '',
    credential_id TEXT REFERENCES git_credentials(id) ON DELETE SET NULL,
    public_key    TEXT NOT NULL DEFAULT '',
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    files         TEXT NOT NULL DEFAULT '',
    commit_id     TEXT NOT NULL DEFAULT '',
    fetched_at    BIGINT,
    signature     TEXT NOT NULL DEFAULT '',
    key_id        TEXT NOT NULL DEFAULT '',
    last_error    TEXT NOT NULL DEFAULT '',
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    BIGINT NOT NULL,
    updated_by    TEXT NOT NULL DEFAULT '',
    updated_at    BIGINT NOT NULL,
    UNIQUE (tenant_id, name)
);

-- +goose Down
DROP TABLE app_catalog_sources;
