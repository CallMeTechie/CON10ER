-- +goose Up
-- Built-in reverse proxy (M25). One managed Traefik per host; CON10ER writes
-- its routing into a volume. proxy_hosts holds the wish (enabled, ports) and
-- the last result of applying it; the global defaults live in the settings
-- table under proxy.settings.
CREATE TABLE proxy_hosts (
    environment_id TEXT PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
    enabled        BOOLEAN NOT NULL DEFAULT 1,
    http_port      INTEGER NOT NULL DEFAULT 80,
    https_port     INTEGER NOT NULL DEFAULT 443,
    state          TEXT NOT NULL DEFAULT 'pending',
    message        TEXT NOT NULL DEFAULT '',
    config_hash    TEXT NOT NULL DEFAULT '',
    applied_at     INTEGER,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);

-- Routes: a hostname (and optional path) or a TCP port on a host, forwarded
-- to a service of a project or to the CON10ER web interface. options is
-- JSON (overrides of the defaults, IP allow list); basic_auth holds the
-- htpasswd lines, encrypted with the server key.
CREATE TABLE proxy_routes (
    id             TEXT PRIMARY KEY,
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    kind           TEXT NOT NULL,
    hostname       TEXT NOT NULL,
    path_prefix    TEXT NOT NULL DEFAULT '',
    entry_port     INTEGER NOT NULL DEFAULT 0,
    target_kind    TEXT NOT NULL,
    target_project TEXT NOT NULL DEFAULT '',
    target_service TEXT NOT NULL DEFAULT '',
    target_port    INTEGER NOT NULL DEFAULT 0,
    tls_mode       TEXT NOT NULL DEFAULT 'auto',
    cert_domain    TEXT NOT NULL DEFAULT '',
    options        TEXT NOT NULL DEFAULT '{}',
    basic_auth     BLOB,
    enabled        BOOLEAN NOT NULL DEFAULT 1,
    source         TEXT NOT NULL DEFAULT 'manual',
    note           TEXT NOT NULL DEFAULT '',
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);
CREATE UNIQUE INDEX proxy_routes_unique ON proxy_routes (environment_id, kind, hostname, path_prefix, entry_port);
CREATE INDEX proxy_routes_project ON proxy_routes (environment_id, target_project);

-- Existing built-in roles get the new permissions (new installations get
-- them from auth.EnsureRoles).
INSERT INTO role_permissions (role, permission)
    SELECT name, 'proxy:read' FROM roles WHERE builtin AND name IN ('operator', 'deployer', 'viewer', 'auditor', 'assistant')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'proxy:manage' FROM roles WHERE builtin AND name IN ('operator', 'assistant')
    ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('proxy:read', 'proxy:manage');
DELETE FROM settings WHERE key LIKE 'proxy.%';
DROP TABLE proxy_routes;
DROP TABLE proxy_hosts;
