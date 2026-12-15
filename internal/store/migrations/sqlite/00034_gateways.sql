-- +goose Up
-- Gateways (M29): one GateControl container gateway per host, connected in
-- mode tunnel (WireGuard from the gateway), direct (GateControl → mTLS on
-- endpoint_host:endpoint_port) or local (same machine, network con10er-gc).
-- gc_gateway_id is its ID in GateControl (0 until created). env_secret is
-- the gateway.env of the pairing, encrypted with the server key; CON10ER
-- writes it into the gateway's volume. state is pending, pairing, running,
-- offline, error or unsupported; version, last_seen and config_hash are
-- what GateControl reported last. The GateControl connection itself
-- (URL, encrypted token, installation ID) is kept in the settings table
-- under gatecontrol.*.
CREATE TABLE gateway_hosts (
    environment_id TEXT PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
    mode           TEXT NOT NULL,
    gc_gateway_id  INTEGER NOT NULL DEFAULT 0,
    endpoint_host  TEXT NOT NULL DEFAULT '',
    endpoint_port  INTEGER NOT NULL DEFAULT 0,
    env_secret     BLOB,
    state          TEXT NOT NULL DEFAULT 'pending',
    message        TEXT NOT NULL DEFAULT '',
    version        TEXT NOT NULL DEFAULT '',
    last_seen      INTEGER,
    config_hash    TEXT NOT NULL DEFAULT '',
    applied_at     INTEGER,
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);

-- +goose Down
DELETE FROM settings WHERE key LIKE 'gatecontrol.%';
DROP TABLE gateway_hosts;
