-- +goose Up
-- DNS zones and records (M28).

-- A zone is either "provider" (the DNS provider keeps the zone, CON10ER
-- checks a wildcard record and may set it via the provider's API) or
-- "authoritative" (the zone, e.g. apps.example.de, is delegated to the DNS
-- server built into CON10ER). state is "setup" while the wizard runs and
-- "active" afterwards. token, tsig_secret and update_secret are encrypted
-- with the server's secret key. secondary_ips is a JSON array of addresses
-- that may transfer the zone (AXFR) and get NOTIFY messages. serial follows
-- YYYYMMDDnn and is raised when content_hash (the zone data) changes.
CREATE TABLE dns_zones (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL UNIQUE,
    mode             TEXT NOT NULL,
    state            TEXT NOT NULL DEFAULT 'setup',
    provider         TEXT NOT NULL DEFAULT '',
    token            BLOB,
    token_ok         BOOLEAN NOT NULL DEFAULT 0,
    token_info       TEXT NOT NULL DEFAULT '',
    token_checked_at INTEGER,
    wildcard_names   TEXT NOT NULL DEFAULT '["*"]',
    target_ipv4      TEXT NOT NULL DEFAULT '',
    target_ipv6      TEXT NOT NULL DEFAULT '',
    acme_dns01       BOOLEAN NOT NULL DEFAULT 0,
    dyndns           BOOLEAN NOT NULL DEFAULT 0,
    dyndns_state     TEXT NOT NULL DEFAULT '',
    ttl              INTEGER NOT NULL DEFAULT 300,
    serial           INTEGER NOT NULL DEFAULT 0,
    content_hash     TEXT NOT NULL DEFAULT '',
    secondary_name   TEXT NOT NULL DEFAULT '',
    secondary_ips    TEXT NOT NULL DEFAULT '[]',
    transfer_tsig    BOOLEAN NOT NULL DEFAULT 1,
    notify           BOOLEAN NOT NULL DEFAULT 1,
    tsig_secret      BLOB,
    update_secret    BLOB,
    last_transfer    TEXT NOT NULL DEFAULT '',
    last_check       TEXT NOT NULL DEFAULT '',
    created_by       TEXT NOT NULL,
    created_at       INTEGER NOT NULL,
    updated_by       TEXT NOT NULL DEFAULT '',
    updated_at       INTEGER NOT NULL
);

-- Records of authoritative zones that do not come from projects: "manual"
-- ones and "acme" ones (_acme-challenge TXT for DNS-01, removed after
-- expires_at). name is relative to the zone ("@" = the zone itself).
CREATE TABLE dns_records (
    id         TEXT PRIMARY KEY,
    zone_id    TEXT NOT NULL REFERENCES dns_zones(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    type       TEXT NOT NULL,
    value      TEXT NOT NULL,
    ttl        INTEGER NOT NULL DEFAULT 0,
    source     TEXT NOT NULL DEFAULT 'manual',
    note       TEXT NOT NULL DEFAULT '',
    expires_at INTEGER,
    created_by TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX dns_records_zone ON dns_records (zone_id);

-- +goose Down
DROP TABLE dns_records;
DROP TABLE dns_zones;
