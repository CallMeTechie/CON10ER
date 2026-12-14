-- +goose Up
-- Tunnel (M29): reachability of hosts without a public IPv4 (DS-Lite,
-- CGNAT). One managed cloudflared container per host connects outward to
-- Cloudflare and forwards to the host's proxy. mode is token (tunnel token
-- from the Cloudflare dashboard) or api (CON10ER creates the tunnel and its
-- DNS records with a Cloudflare API token). Both secrets are encrypted with
-- the server key. dns_records is JSON: the CNAMEs CON10ER created (zone,
-- record ID, hostname), so that it removes only its own records.
CREATE TABLE proxy_tunnels (
    environment_id TEXT PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
    enabled        BOOLEAN NOT NULL DEFAULT TRUE,
    provider       TEXT NOT NULL DEFAULT 'cloudflare',
    mode           TEXT NOT NULL DEFAULT 'token',
    token          BYTEA,
    api_token      BYTEA,
    account_id     TEXT NOT NULL DEFAULT '',
    tunnel_id      TEXT NOT NULL DEFAULT '',
    tunnel_name    TEXT NOT NULL DEFAULT '',
    dns_records    TEXT NOT NULL DEFAULT '[]',
    state          TEXT NOT NULL DEFAULT 'pending',
    message        TEXT NOT NULL DEFAULT '',
    config_hash    TEXT NOT NULL DEFAULT '',
    applied_at     BIGINT,
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     BIGINT NOT NULL,
    updated_at     BIGINT NOT NULL
);

-- +goose Down
DROP TABLE proxy_tunnels;
