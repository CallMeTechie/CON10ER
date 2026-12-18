-- +goose Up
-- Komplettsicherung (0.7.0): a whole tenant, a part of it or the whole
-- server in one encrypted .c10backup file.
--
-- fullbackup_keys holds the backup key of each tenant ('tenant:<id>') and
-- of the server ('server'): the X25519 public key and the private key
-- wrapped by the passphrase and by the recovery code (JSON slots). The
-- server encrypts nightly files for the public key; only the passphrase
-- or the recovery code open them.
CREATE TABLE fullbackup_keys (
    scope             TEXT PRIMARY KEY,
    public_key        BYTEA NOT NULL,
    fingerprint       TEXT NOT NULL,
    slots             TEXT NOT NULL,
    passphrase_set_at BIGINT NOT NULL,
    passphrase_set_by TEXT NOT NULL DEFAULT '',
    recovery_set_at   BIGINT NOT NULL,
    recovery_mask     TEXT NOT NULL DEFAULT '',
    created_at        BIGINT NOT NULL
);

-- fullbackup_files lists the files written: on a backup target (as a
-- restic snapshot), for download in the data directory, or both.
CREATE TABLE fullbackup_files (
    id               TEXT PRIMARY KEY,
    scope            TEXT NOT NULL,
    tenant_id        TEXT NOT NULL DEFAULT '',
    kind             TEXT NOT NULL,
    origin           TEXT NOT NULL,
    name             TEXT NOT NULL,
    summary          TEXT NOT NULL DEFAULT '{}',
    with_data        BOOLEAN NOT NULL DEFAULT FALSE,
    size             BIGINT NOT NULL DEFAULT 0,
    sha256           TEXT NOT NULL DEFAULT '',
    key_id           TEXT NOT NULL DEFAULT '',
    wrap_mode        TEXT NOT NULL DEFAULT '',
    repository_id    TEXT NOT NULL DEFAULT '',
    location         TEXT NOT NULL DEFAULT '',
    snapshot_id      TEXT NOT NULL DEFAULT '',
    local_path       TEXT NOT NULL DEFAULT '',
    local_expires_at BIGINT,
    status           TEXT NOT NULL,
    error            TEXT NOT NULL DEFAULT '',
    check_status     TEXT NOT NULL DEFAULT '',
    check_at         BIGINT,
    check_detail     TEXT NOT NULL DEFAULT '',
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       BIGINT NOT NULL,
    finished_at      BIGINT,
    duration_ms      BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX fullbackup_files_scope ON fullbackup_files (scope, created_at);

-- fullbackup_runs are imports (with preview, checkpoint and undo), test
-- restores and the restore of a fresh server.
CREATE TABLE fullbackup_runs (
    id             TEXT PRIMARY KEY,
    scope          TEXT NOT NULL,
    tenant_id      TEXT NOT NULL DEFAULT '',
    kind           TEXT NOT NULL,
    status         TEXT NOT NULL,
    file_name      TEXT NOT NULL DEFAULT '',
    file_sha256    TEXT NOT NULL DEFAULT '',
    mode           TEXT NOT NULL DEFAULT '',
    checkpoint_id  TEXT NOT NULL DEFAULT '',
    undo_until     BIGINT,
    undone_at      BIGINT,
    steps          TEXT NOT NULL DEFAULT '[]',
    log            TEXT NOT NULL DEFAULT '',
    report         TEXT NOT NULL DEFAULT '{}',
    error          TEXT NOT NULL DEFAULT '',
    created_by     TEXT NOT NULL DEFAULT '',
    created_by_id  TEXT NOT NULL DEFAULT '',
    created_at     BIGINT NOT NULL,
    finished_at    BIGINT
);
CREATE INDEX fullbackup_runs_scope ON fullbackup_runs (scope, created_at);

-- fullbackup_schedules: the nightly automatic full backup per tenant and
-- of the server, with retention and the weekly check.
CREATE TABLE fullbackup_schedules (
    scope              TEXT PRIMARY KEY,
    tenant_id          TEXT NOT NULL DEFAULT '',
    enabled            BOOLEAN NOT NULL DEFAULT FALSE,
    frequency          TEXT NOT NULL DEFAULT 'daily',
    minute_of_day      BIGINT NOT NULL DEFAULT 180,
    weekday            BIGINT NOT NULL DEFAULT 0,
    timezone           TEXT NOT NULL DEFAULT 'UTC',
    skip_window_id     TEXT NOT NULL DEFAULT '',
    keep_last          BIGINT NOT NULL DEFAULT 14,
    keep_monthly       BIGINT NOT NULL DEFAULT 6,
    repository_id      TEXT NOT NULL DEFAULT '',
    second_repository_id TEXT NOT NULL DEFAULT '',
    folder             TEXT NOT NULL DEFAULT '',
    with_data          BOOLEAN NOT NULL DEFAULT FALSE,
    run_policies_first BOOLEAN NOT NULL DEFAULT TRUE,
    include_audit      BOOLEAN NOT NULL DEFAULT FALSE,
    include_subtenants BOOLEAN NOT NULL DEFAULT FALSE,
    check_weekday      BIGINT NOT NULL DEFAULT 0,
    notify_channel_id  TEXT NOT NULL DEFAULT '',
    last_run_at        BIGINT,
    next_run_at        BIGINT,
    last_check_at      BIGINT,
    updated_by         TEXT NOT NULL DEFAULT '',
    updated_at         BIGINT NOT NULL
);

-- +goose Down
DROP TABLE fullbackup_schedules;
DROP TABLE fullbackup_runs;
DROP TABLE fullbackup_files;
DROP TABLE fullbackup_keys;
