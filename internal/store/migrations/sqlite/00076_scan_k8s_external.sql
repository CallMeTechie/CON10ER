-- +goose Up
-- Kubernetes check and external scan (scanner modules "kubernetes" and
-- "external"). Runs of the Kubernetes check are module_scan_runs of the
-- cluster (target_kind cluster); the external scan checks domains, which
-- belong to a tenant and not to a host, so it has tables of its own.

-- Domains of a tenant for the external scan. Domains that CON10ER manages
-- (proxy routes, stack domains) need no row; a row keeps the settings of
-- a domain (weekly check) and the DNS proof of other domains: verified_at
-- is set once the TXT record _con10er-verify.<domain> (or of a parent
-- domain, verified_name) carried the token of the installation.
CREATE TABLE external_domains (
    tenant_id     TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    domain        TEXT NOT NULL,
    verified_at   INTEGER,
    verified_name TEXT NOT NULL DEFAULT '',
    weekly        BOOLEAN NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    created_by    TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id, domain)
);

-- One check of a domain. status: running, succeeded, failed. mode: remote
-- (scanning service on the internet) or local (from the CON10ER server).
-- report is the JSON of the check (package extscan, without secrets);
-- days_left is the remaining validity of the certificate (expiry warnings).
CREATE TABLE external_scan_runs (
    id          TEXT PRIMARY KEY,
    tenant_id   TEXT NOT NULL,
    domain      TEXT NOT NULL,
    status      TEXT NOT NULL,
    mode        TEXT NOT NULL DEFAULT 'remote',
    location    TEXT NOT NULL DEFAULT '',
    source      TEXT NOT NULL DEFAULT 'manual',
    grade       TEXT NOT NULL DEFAULT '',
    total       INTEGER NOT NULL DEFAULT 0,
    critical    INTEGER NOT NULL DEFAULT 0,
    high        INTEGER NOT NULL DEFAULT 0,
    medium      INTEGER NOT NULL DEFAULT 0,
    low         INTEGER NOT NULL DEFAULT 0,
    days_left   INTEGER,
    report      TEXT NOT NULL DEFAULT '{}',
    error       TEXT NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL,
    finished_at INTEGER,
    created_by  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX external_scan_runs_domain ON external_scan_runs (tenant_id, domain, started_at);

-- +goose Down
DROP TABLE external_scan_runs;
DROP TABLE external_domains;
