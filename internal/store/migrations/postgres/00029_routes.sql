-- +goose Up
-- Routes (M25/M26): a hostname (and optional path) or a TCP port, forwarded
-- to a service of a project or to the CON10ER web interface. CON10ER owns
-- them and applies them as managed routes in GateControl over the gateway
-- of their host (00034). options is JSON (overrides of the defaults, IP
-- allow list); route_login switches on the route login of GateControl;
-- strip_prefix removes the path of a path route before forwarding.
-- HTTP hostnames (with path) and TCP entry ports are unique over all
-- hosts: GateControl is the one public entrance.
-- sync_* hold the result of the last sync with GateControl (applied,
-- unchanged, conflict, error, pending, skipped) and protection the
-- protection GateControl reports (read only, JSON).
CREATE TABLE proxy_routes (
    id             TEXT PRIMARY KEY,
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    kind           TEXT NOT NULL,
    hostname       TEXT NOT NULL,
    path_prefix    TEXT NOT NULL DEFAULT '',
    entry_port     BIGINT NOT NULL DEFAULT 0,
    target_kind    TEXT NOT NULL,
    target_project TEXT NOT NULL DEFAULT '',
    target_service TEXT NOT NULL DEFAULT '',
    target_port    BIGINT NOT NULL DEFAULT 0,
    tls_mode       TEXT NOT NULL DEFAULT 'auto',
    options        TEXT NOT NULL DEFAULT '{}',
    route_login    BOOLEAN NOT NULL DEFAULT FALSE,
    strip_prefix   BOOLEAN NOT NULL DEFAULT FALSE,
    enabled        BOOLEAN NOT NULL DEFAULT TRUE,
    source         TEXT NOT NULL DEFAULT 'manual',
    note           TEXT NOT NULL DEFAULT '',
    sync_status    TEXT NOT NULL DEFAULT 'pending',
    sync_code      TEXT NOT NULL DEFAULT '',
    sync_message   TEXT NOT NULL DEFAULT '',
    gc_route_id    BIGINT NOT NULL DEFAULT 0,
    gc_ui_url      TEXT NOT NULL DEFAULT '',
    protection     TEXT NOT NULL DEFAULT '{}',
    synced_at      BIGINT,
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     BIGINT NOT NULL,
    updated_at     BIGINT NOT NULL
);
CREATE UNIQUE INDEX proxy_routes_http ON proxy_routes (hostname, path_prefix) WHERE kind = 'http';
CREATE UNIQUE INDEX proxy_routes_tcp ON proxy_routes (entry_port) WHERE kind = 'tcp';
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
