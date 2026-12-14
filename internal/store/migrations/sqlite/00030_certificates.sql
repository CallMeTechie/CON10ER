-- +goose Up
-- Certificates (M27). The proxies obtain them from Let's Encrypt (HTTP-01 or
-- DNS-01); CON10ER reads them back from acme.json and keeps the last known
-- state per host and name here, for the overview, renewal warnings and
-- notifications. The ACME settings live in the settings table (proxy.acme).
CREATE TABLE proxy_certificates (
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    resolver       TEXT NOT NULL DEFAULT '',
    sans           TEXT NOT NULL DEFAULT '[]',
    issuer         TEXT NOT NULL DEFAULT '',
    not_before     INTEGER,
    not_after      INTEGER,
    last_error     TEXT NOT NULL DEFAULT '',
    error_at       INTEGER,
    notified       TEXT NOT NULL DEFAULT '',
    updated_at     INTEGER NOT NULL,
    PRIMARY KEY (environment_id, name)
);

-- DNS providers for DNS-01 (and wildcard certificates): a lego provider with
-- its credentials (encrypted) for a zone. The DNS module (M28) adds its own
-- zones through the same table or a resolver source in the server.
CREATE TABLE acme_dns_providers (
    id          TEXT PRIMARY KEY,
    zone        TEXT NOT NULL UNIQUE,
    provider    TEXT NOT NULL,
    credentials BLOB NOT NULL,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

-- +goose Down
DROP TABLE acme_dns_providers;
DROP TABLE proxy_certificates;
