-- +goose Up
-- Backups with restic (M7). Backup runs are jobs (jobs, job_runs); the
-- tables below hold targets, policies and a cache of the snapshots.

-- A restic repository. config is the JSON of the non-secret fields of
-- restic.Repository; secrets the encrypted JSON of its secret fields
-- except the repository password, which is encrypted on its own
-- (password). secret_fields names the secret fields that are set.
-- environment_id optionally binds the repository to one host (required in
-- practice for kind "local", whose path lives on one host).
CREATE TABLE backup_repositories (
    id                     TEXT PRIMARY KEY,
    name                   TEXT NOT NULL UNIQUE,
    kind                   TEXT NOT NULL,
    config                 TEXT NOT NULL DEFAULT '{}',
    secrets                BLOB,
    password               BLOB,
    secret_fields          TEXT NOT NULL DEFAULT '[]',
    environment_id         TEXT REFERENCES environments(id) ON DELETE SET NULL,
    restic_id              TEXT NOT NULL DEFAULT '',
    initialized_at         INTEGER,
    last_check_at          INTEGER,
    last_check_status      TEXT NOT NULL DEFAULT '',
    last_check_error       TEXT NOT NULL DEFAULT '',
    snapshots_refreshed_at INTEGER,
    created_by             TEXT NOT NULL,
    created_at             INTEGER NOT NULL,
    updated_by             TEXT NOT NULL DEFAULT '',
    updated_at             INTEGER NOT NULL
);

-- What is backed up where on one host: sources (JSON list of {type, name}
-- or {type, stackId}), extra tags and excludes, hooks (JSON of
-- restic.Hook), retention (JSON of restic.Policy, '' for none). Schedules
-- refer to a policy through their job target {"policyId": …}.
CREATE TABLE backup_policies (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL UNIQUE,
    environment_id   TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    repository_id    TEXT NOT NULL REFERENCES backup_repositories(id),
    sources          TEXT NOT NULL DEFAULT '[]',
    tags             TEXT NOT NULL DEFAULT '[]',
    excludes         TEXT NOT NULL DEFAULT '[]',
    hooks            TEXT NOT NULL DEFAULT '[]',
    retention        TEXT NOT NULL DEFAULT '',
    prune            BOOLEAN NOT NULL DEFAULT 0,
    last_run_at      INTEGER,
    last_status      TEXT NOT NULL DEFAULT '',
    last_error       TEXT NOT NULL DEFAULT '',
    last_job_id      TEXT NOT NULL DEFAULT '',
    last_snapshot_id TEXT NOT NULL DEFAULT '',
    created_by       TEXT NOT NULL,
    created_at       INTEGER NOT NULL,
    updated_by       TEXT NOT NULL DEFAULT '',
    updated_at       INTEGER NOT NULL
);
CREATE INDEX backup_policies_env ON backup_policies (environment_id);
CREATE INDEX backup_policies_repo ON backup_policies (repository_id);

-- Cache of the snapshots of a repository, replaced after every backup,
-- prune and on demand. policy_id and environment_id come from the tags.
CREATE TABLE backup_snapshots (
    repository_id  TEXT NOT NULL REFERENCES backup_repositories(id) ON DELETE CASCADE,
    id             TEXT NOT NULL,
    short_id       TEXT NOT NULL,
    time           INTEGER NOT NULL,
    hostname       TEXT NOT NULL DEFAULT '',
    paths          TEXT NOT NULL DEFAULT '[]',
    tags           TEXT NOT NULL DEFAULT '[]',
    policy_id      TEXT NOT NULL DEFAULT '',
    environment_id TEXT NOT NULL DEFAULT '',
    summary        TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (repository_id, id)
);
CREATE INDEX backup_snapshots_time ON backup_snapshots (repository_id, time);

-- Existing built-in roles get the new permissions (new installations get
-- them from auth.EnsureRoles).
INSERT INTO role_permissions (role, permission)
    SELECT name, 'backup:read' FROM roles WHERE builtin AND name IN ('operator', 'deployer', 'viewer', 'auditor', 'assistant')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'backup:run' FROM roles WHERE builtin AND name IN ('operator', 'assistant')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'backup:manage' FROM roles WHERE builtin AND name IN ('operator')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'backup:restore' FROM roles WHERE builtin AND name IN ('operator')
    ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('backup:read', 'backup:run', 'backup:manage', 'backup:restore');
DROP TABLE backup_snapshots;
DROP TABLE backup_policies;
DROP TABLE backup_repositories;
