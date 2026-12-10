-- +goose Up
-- Self-update of server and agents (M19). Settings (channel, automatic
-- check, notification) and the result of the last check live in the
-- settings table under update.settings and update.check.

-- One row per update of the server or of one agent. Agent updates started
-- together share a batch_id. status: queued, running, succeeded, failed,
-- rolled_back.
CREATE TABLE update_runs (
    id             TEXT PRIMARY KEY,
    kind           TEXT NOT NULL,
    batch_id       TEXT NOT NULL DEFAULT '',
    environment_id TEXT NOT NULL DEFAULT '',
    from_version   TEXT NOT NULL DEFAULT '',
    to_version     TEXT NOT NULL,
    status         TEXT NOT NULL,
    step           INTEGER NOT NULL DEFAULT 0,
    steps          INTEGER NOT NULL DEFAULT 0,
    message        TEXT NOT NULL DEFAULT '',
    actor          TEXT NOT NULL DEFAULT '',
    started_at     INTEGER NOT NULL,
    finished_at    INTEGER
);
CREATE INDEX update_runs_started ON update_runs (started_at);
CREATE INDEX update_runs_env ON update_runs (environment_id);

-- +goose Down
DROP TABLE update_runs;
DELETE FROM settings WHERE key LIKE 'update.%';
DELETE FROM role_permissions WHERE permission = 'system:update';
