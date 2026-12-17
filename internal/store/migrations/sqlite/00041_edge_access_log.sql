-- +goose Up
-- Access log of CON10ER Edge (M30): one row per HTTP request or TCP
-- connection. Kept as long as the entrance settings say (default 14 days),
-- then deleted by the server. note says why Edge answered itself (auth,
-- ip_denied, rate_limited, offline, no_route).
CREATE TABLE edge_access_log (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    at          INTEGER NOT NULL,
    tenant_id   TEXT NOT NULL DEFAULT 'default',
    route_id    TEXT NOT NULL DEFAULT '',
    host        TEXT NOT NULL DEFAULT '',
    method      TEXT NOT NULL DEFAULT '',
    path        TEXT NOT NULL DEFAULT '',
    status      INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    bytes       INTEGER NOT NULL DEFAULT 0,
    client_ip   TEXT NOT NULL DEFAULT '',
    local_ip    TEXT NOT NULL DEFAULT '',
    note        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX edge_access_log_at ON edge_access_log (at);
CREATE INDEX edge_access_log_tenant ON edge_access_log (tenant_id, at);

-- +goose Down
DROP TABLE edge_access_log;
