-- +goose Up
-- Wildcard certificates of CON10ER Edge (M36): one certificate for
-- *.<domain> and <domain>, obtained with ACME DNS-01. method says where the
-- challenge record is written: con10er_dns (the domain lies in a zone of
-- the built-in DNS server, zone_id), rfc2136 (a DNS server of the customer,
-- dynamic update signed with TSIG; rfc_secret is encrypted) or cname
-- (_acme-challenge.<domain> is a CNAME at the provider into the zone
-- zone_id of the built-in DNS server). enabled is false while the way is
-- being set up; the state of the certificate itself is kept in
-- proxy_certificates under the name *.<domain>. last_check holds the last
-- live check (JSON).
CREATE TABLE edge_wildcards (
    id            TEXT PRIMARY KEY,
    tenant_id     TEXT NOT NULL DEFAULT 'default',
    domain        TEXT NOT NULL UNIQUE,
    method        TEXT NOT NULL,
    zone_id       TEXT NOT NULL DEFAULT '',
    rfc_server    TEXT NOT NULL DEFAULT '',
    rfc_zone      TEXT NOT NULL DEFAULT '',
    rfc_key_name  TEXT NOT NULL DEFAULT '',
    rfc_algorithm TEXT NOT NULL DEFAULT '',
    rfc_secret    BLOB,
    enabled       BOOLEAN NOT NULL DEFAULT FALSE,
    last_check    TEXT NOT NULL DEFAULT '',
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_by    TEXT NOT NULL DEFAULT '',
    updated_at    INTEGER NOT NULL
);
CREATE INDEX edge_wildcards_tenant ON edge_wildcards (tenant_id);

-- +goose Down
DROP TABLE edge_wildcards;
