-- +goose Up
-- Uptime checks (M32): HTTP (status, optionally content), TCP and the
-- expiry of TLS certificates, run by the server and optionally a second
-- time by the agent of another host (second_environment_id). Targets in
-- private, loopback or metadata networks are refused unless a platform
-- administrator allowed them for this one check (allow_internal).
-- status: unknown, ok, slow, partial (only one probe fails), down,
-- expiring (certificate). probes holds the last result per probe (JSON).
-- Times are Unix microseconds like elsewhere.
CREATE TABLE uptime_checks (
    id                    TEXT PRIMARY KEY,
    tenant_id             TEXT NOT NULL DEFAULT 'default',
    name                  TEXT NOT NULL,
    kind                  TEXT NOT NULL,
    target                TEXT NOT NULL,
    expect_status         TEXT NOT NULL DEFAULT '',
    expect_body           TEXT NOT NULL DEFAULT '',
    interval_seconds      INTEGER NOT NULL DEFAULT 60,
    timeout_seconds       INTEGER NOT NULL DEFAULT 10,
    slow_ms               INTEGER NOT NULL DEFAULT 1000,
    tls_warn_days         INTEGER NOT NULL DEFAULT 14,
    second_environment_id TEXT NOT NULL DEFAULT '',
    allow_internal        BOOLEAN NOT NULL DEFAULT FALSE,
    enabled               BOOLEAN NOT NULL DEFAULT TRUE,
    status                TEXT NOT NULL DEFAULT 'unknown',
    status_since          INTEGER,
    last_checked_at       INTEGER,
    last_latency_ms       INTEGER,
    last_error            TEXT NOT NULL DEFAULT '',
    tls_expires_at        INTEGER,
    probes                TEXT NOT NULL DEFAULT '{}',
    created_by            TEXT NOT NULL DEFAULT '',
    created_at            INTEGER NOT NULL,
    updated_by            TEXT NOT NULL DEFAULT '',
    updated_at            INTEGER NOT NULL
);
CREATE INDEX uptime_checks_tenant ON uptime_checks (tenant_id);

-- Every run of a check (overall result), kept 48 hours; at is Unix seconds.
CREATE TABLE uptime_results (
    check_id   TEXT NOT NULL REFERENCES uptime_checks(id) ON DELETE CASCADE,
    at         INTEGER NOT NULL,
    ok         BOOLEAN NOT NULL,
    latency_ms INTEGER NOT NULL,
    PRIMARY KEY (check_id, at)
) WITHOUT ROWID;

-- Runs per check and day (UTC), kept one year: availability and mean
-- response time for 30 days and the 90 day bars of status pages.
CREATE TABLE uptime_daily (
    check_id    TEXT NOT NULL REFERENCES uptime_checks(id) ON DELETE CASCADE,
    day         INTEGER NOT NULL,
    total       INTEGER NOT NULL,
    up          INTEGER NOT NULL,
    slow        INTEGER NOT NULL,
    latency_sum INTEGER NOT NULL,
    PRIMARY KEY (check_id, day)
) WITHOUT ROWID;

-- Incidents: a check that is down, slow or partly failing, a certificate
-- about to expire, or an alert rule that fires. ended_at is NULL while it
-- lasts. Acknowledging stops the escalation of the alert.
CREATE TABLE monitoring_incidents (
    id              TEXT PRIMARY KEY,
    tenant_id       TEXT NOT NULL DEFAULT 'default',
    check_id        TEXT NOT NULL DEFAULT '',
    rule_id         TEXT NOT NULL DEFAULT '',
    subject         TEXT NOT NULL DEFAULT '',
    kind            TEXT NOT NULL,
    title           TEXT NOT NULL,
    detail          TEXT NOT NULL DEFAULT '',
    started_at      INTEGER NOT NULL,
    ended_at        INTEGER,
    acknowledged_by TEXT NOT NULL DEFAULT '',
    acknowledged_at INTEGER
);
CREATE INDEX monitoring_incidents_tenant ON monitoring_incidents (tenant_id, started_at);
CREATE INDEX monitoring_incidents_check ON monitoring_incidents (check_id, started_at);

-- Public status pages: read only, without login, at /status/<slug>. The
-- slug ends in a random part nobody can guess. entries are the checks
-- shown, each with a public label and description (JSON list); nothing
-- else of the check (target, errors) is published.
CREATE TABLE status_pages (
    id          TEXT PRIMARY KEY,
    tenant_id   TEXT NOT NULL DEFAULT 'default',
    stack_id    TEXT NOT NULL DEFAULT '',
    title       TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    slug        TEXT NOT NULL UNIQUE,
    domain      TEXT NOT NULL DEFAULT '',
    entries     TEXT NOT NULL DEFAULT '[]',
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_by  TEXT NOT NULL DEFAULT '',
    updated_at  INTEGER NOT NULL
);
CREATE INDEX status_pages_tenant ON status_pages (tenant_id);

-- +goose Down
DROP INDEX status_pages_tenant;
DROP TABLE status_pages;
DROP INDEX monitoring_incidents_check;
DROP INDEX monitoring_incidents_tenant;
DROP TABLE monitoring_incidents;
DROP TABLE uptime_daily;
DROP TABLE uptime_results;
DROP INDEX uptime_checks_tenant;
DROP TABLE uptime_checks;
