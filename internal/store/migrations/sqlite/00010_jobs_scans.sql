-- +goose Up
-- Jobs, schedules, vulnerability scans, image update checks and
-- notifications (M6).

-- Per-environment scan settings: scanner "" means the server default
-- (CON10ER_SCANNER).
ALTER TABLE environments ADD COLUMN scanner TEXT NOT NULL DEFAULT '';
ALTER TABLE environments ADD COLUMN scan_after_deploy BOOLEAN NOT NULL DEFAULT 0;

-- A schedule enqueues a job of job_type with target (JSON) whenever its
-- cron expression is due. next_run_at includes the jitter.
CREATE TABLE schedules (
    id             TEXT PRIMARY KEY,
    name           TEXT NOT NULL,
    job_type       TEXT NOT NULL,
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    target         TEXT NOT NULL DEFAULT '{}',
    cron           TEXT NOT NULL,
    timezone       TEXT NOT NULL DEFAULT 'UTC',
    jitter_seconds INTEGER NOT NULL DEFAULT 0,
    enabled        BOOLEAN NOT NULL DEFAULT 1,
    last_run_at    INTEGER,
    last_job_id    TEXT NOT NULL DEFAULT '',
    next_run_at    INTEGER,
    created_by     TEXT NOT NULL,
    created_at     INTEGER NOT NULL,
    updated_by     TEXT NOT NULL DEFAULT '',
    updated_at     INTEGER NOT NULL
);
CREATE INDEX schedules_due ON schedules (enabled, next_run_at);
CREATE INDEX schedules_env ON schedules (environment_id);

-- The job queue. A job is attempted up to max_attempts times; every
-- attempt is a row in job_runs with its own log. lock_key serialises jobs
-- that work on the same resource.
CREATE TABLE jobs (
    id               TEXT PRIMARY KEY,
    type             TEXT NOT NULL,
    environment_id   TEXT NOT NULL DEFAULT '',
    target           TEXT NOT NULL DEFAULT '{}',
    status           TEXT NOT NULL,
    attempts         INTEGER NOT NULL DEFAULT 0,
    max_attempts     INTEGER NOT NULL DEFAULT 1,
    run_after        INTEGER NOT NULL,
    lock_key         TEXT NOT NULL DEFAULT '',
    result           TEXT NOT NULL DEFAULT '',
    error            TEXT NOT NULL DEFAULT '',
    schedule_id      TEXT REFERENCES schedules(id) ON DELETE SET NULL,
    created_by       TEXT NOT NULL,
    actor_type       TEXT NOT NULL,
    created_at       INTEGER NOT NULL,
    started_at       INTEGER,
    finished_at      INTEGER,
    cancel_requested BOOLEAN NOT NULL DEFAULT 0
);
CREATE INDEX jobs_queue ON jobs (status, run_after);
CREATE INDEX jobs_env ON jobs (environment_id, created_at);
CREATE INDEX jobs_schedule ON jobs (schedule_id);
CREATE INDEX jobs_created ON jobs (created_at);

CREATE TABLE job_runs (
    job_id      TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    attempt     INTEGER NOT NULL,
    status      TEXT NOT NULL,
    started_at  INTEGER NOT NULL,
    finished_at INTEGER,
    log         TEXT NOT NULL DEFAULT '',
    error       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (job_id, attempt)
);

-- Vulnerability scans; summary is the JSON of scan.Summary.
CREATE TABLE scan_runs (
    id              TEXT PRIMARY KEY,
    environment_id  TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    image_ref       TEXT NOT NULL,
    image_id        TEXT NOT NULL DEFAULT '',
    image_digest    TEXT NOT NULL DEFAULT '',
    scanner         TEXT NOT NULL,
    scanner_image   TEXT NOT NULL DEFAULT '',
    scanner_version TEXT NOT NULL DEFAULT '',
    db_version      TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL,
    job_id          TEXT NOT NULL DEFAULT '',
    started_at      INTEGER NOT NULL,
    finished_at     INTEGER,
    total           INTEGER NOT NULL DEFAULT 0,
    critical        INTEGER NOT NULL DEFAULT 0,
    high            INTEGER NOT NULL DEFAULT 0,
    fixable         INTEGER NOT NULL DEFAULT 0,
    summary         TEXT NOT NULL DEFAULT '{}',
    error           TEXT NOT NULL DEFAULT '',
    created_by      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX scan_runs_image ON scan_runs (environment_id, image_ref, started_at);
CREATE INDEX scan_runs_started ON scan_runs (started_at);

CREATE TABLE vulnerabilities (
    scan_run_id       TEXT NOT NULL REFERENCES scan_runs(id) ON DELETE CASCADE,
    vuln_id           TEXT NOT NULL,
    pkg_name          TEXT NOT NULL,
    pkg_type          TEXT NOT NULL DEFAULT '',
    installed_version TEXT NOT NULL DEFAULT '',
    fixed_version     TEXT NOT NULL DEFAULT '',
    severity          TEXT NOT NULL,
    severity_rank     INTEGER NOT NULL,
    title             TEXT NOT NULL DEFAULT '',
    url               TEXT NOT NULL DEFAULT ''
);
CREATE INDEX vulnerabilities_run ON vulnerabilities (scan_run_id, severity_rank);

-- Latest registry check per image reference and environment.
CREATE TABLE image_update_checks (
    environment_id  TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    image_ref       TEXT NOT NULL,
    image_id        TEXT NOT NULL DEFAULT '',
    local_digests   TEXT NOT NULL DEFAULT '[]',
    remote_digest   TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL,
    error           TEXT NOT NULL DEFAULT '',
    checked_at      INTEGER NOT NULL,
    notified_digest TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (environment_id, image_ref)
);

-- Notification channels; secrets holds the encrypted JSON of the secret
-- fields, secret_fields their names (so the API can tell which are set).
CREATE TABLE notification_channels (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL UNIQUE,
    kind             TEXT NOT NULL,
    config           TEXT NOT NULL DEFAULT '{}',
    secrets          BLOB,
    secret_fields    TEXT NOT NULL DEFAULT '[]',
    enabled          BOOLEAN NOT NULL DEFAULT 1,
    last_delivery_at INTEGER,
    last_error       TEXT NOT NULL DEFAULT '',
    created_by       TEXT NOT NULL,
    created_at       INTEGER NOT NULL,
    updated_by       TEXT NOT NULL DEFAULT '',
    updated_at       INTEGER NOT NULL
);

CREATE TABLE notification_rules (
    id           TEXT PRIMARY KEY,
    channel_id   TEXT NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
    events       TEXT NOT NULL DEFAULT '[]',
    environments TEXT NOT NULL DEFAULT '[]',
    min_severity TEXT NOT NULL DEFAULT '',
    enabled      BOOLEAN NOT NULL DEFAULT 1,
    created_by   TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);
CREATE INDEX notification_rules_channel ON notification_rules (channel_id);

-- Existing built-in roles get the new permissions (new installations get
-- them from auth.EnsureRoles).
INSERT INTO role_permissions (role, permission)
    SELECT name, 'job:read' FROM roles WHERE builtin AND name IN ('operator', 'deployer', 'viewer', 'auditor', 'assistant')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'scan:read' FROM roles WHERE builtin AND name IN ('operator', 'deployer', 'viewer', 'auditor', 'assistant')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'job:manage' FROM roles WHERE builtin AND name IN ('operator')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'scan:run' FROM roles WHERE builtin AND name IN ('operator', 'assistant')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'notification:read' FROM roles WHERE builtin AND name IN ('operator')
    ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('job:read', 'job:manage', 'scan:read', 'scan:run', 'notification:read', 'notification:manage');
DROP TABLE notification_rules;
DROP TABLE notification_channels;
DROP TABLE image_update_checks;
DROP TABLE vulnerabilities;
DROP TABLE scan_runs;
DROP TABLE job_runs;
DROP TABLE jobs;
DROP TABLE schedules;
ALTER TABLE environments DROP COLUMN scan_after_deploy;
ALTER TABLE environments DROP COLUMN scanner;
