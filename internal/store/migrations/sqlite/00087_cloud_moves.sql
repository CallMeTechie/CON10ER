-- +goose Up
-- Moving the stacks of CON10ER Cloud to another cloud host. A move is one
-- task of the operator: one stack ('stack'), all stacks of a host ('host') or
-- those of a host that is gone, from their backups ('lost').
CREATE TABLE cloud_moves (
    id            TEXT PRIMARY KEY,
    kind          TEXT NOT NULL,
    host_env_id   TEXT NOT NULL,
    host_name     TEXT NOT NULL,
    target_env_id TEXT NOT NULL DEFAULT '',
    no_backup     BOOLEAN NOT NULL DEFAULT 0,
    status        TEXT NOT NULL,
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    finished_at   INTEGER
);

-- What moves together: stacks of one customer that share volumes or networks.
-- phase is the journal: whatever it says after a restart of the server tells
-- how to put things right. detail (JSON) holds what that needs, stacks the
-- IDs and names. places counts against the target while the move runs.
CREATE TABLE cloud_move_items (
    id             TEXT PRIMARY KEY,
    move_id        TEXT NOT NULL REFERENCES cloud_moves (id) ON DELETE CASCADE,
    position       INTEGER NOT NULL,
    tenant_id      TEXT NOT NULL,
    label          TEXT NOT NULL,
    stacks         TEXT NOT NULL DEFAULT '[]',
    places         INTEGER NOT NULL DEFAULT 0,
    source_env_id  TEXT NOT NULL,
    target_host_id TEXT NOT NULL DEFAULT '',
    phase          TEXT NOT NULL,
    attempts       INTEGER NOT NULL DEFAULT 0,
    detail         TEXT NOT NULL DEFAULT '{}',
    code           TEXT NOT NULL DEFAULT '',
    message        TEXT NOT NULL DEFAULT '',
    backup_at      INTEGER,
    started_at     INTEGER,
    finished_at    INTEGER
);
CREATE INDEX cloud_move_items_move ON cloud_move_items (move_id, position);
CREATE INDEX cloud_move_items_target ON cloud_move_items (target_host_id, phase);

-- What exactly a removal takes when the project alone does not say it (JSON).
ALTER TABLE cloud_cleanups ADD COLUMN detail TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE cloud_cleanups DROP COLUMN detail;
DROP TABLE cloud_move_items;
DROP TABLE cloud_moves;
