-- +goose Up
CREATE TABLE stacks (
    id                TEXT PRIMARY KEY,
    environment_id    TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    name              TEXT NOT NULL,
    created_at        INTEGER NOT NULL,
    created_by        TEXT NOT NULL,
    draft_compose     TEXT NOT NULL,
    draft_env         TEXT NOT NULL DEFAULT '',
    draft_version     INTEGER NOT NULL DEFAULT 1,
    draft_updated_at  INTEGER NOT NULL,
    draft_updated_by  TEXT NOT NULL,
    active_revision   INTEGER,
    deployed_at       INTEGER,
    UNIQUE (environment_id, name)
);

CREATE TABLE stack_revisions (
    stack_id   TEXT NOT NULL REFERENCES stacks(id) ON DELETE CASCADE,
    revision   INTEGER NOT NULL,
    compose    TEXT NOT NULL,
    env        TEXT NOT NULL DEFAULT '',
    comment    TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    created_by TEXT NOT NULL,
    PRIMARY KEY (stack_id, revision)
);

CREATE TABLE stack_secrets (
    stack_id   TEXT NOT NULL REFERENCES stacks(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    value      BLOB NOT NULL,
    updated_at INTEGER NOT NULL,
    updated_by TEXT NOT NULL,
    PRIMARY KEY (stack_id, name)
);

CREATE TABLE stack_operations (
    id          TEXT PRIMARY KEY,
    stack_id    TEXT NOT NULL REFERENCES stacks(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    status      TEXT NOT NULL,
    revision    INTEGER,
    started_at  INTEGER NOT NULL,
    finished_at INTEGER,
    started_by  TEXT NOT NULL,
    log         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX stack_operations_stack ON stack_operations (stack_id, started_at);

-- +goose Down
DROP TABLE stack_operations;
DROP TABLE stack_secrets;
DROP TABLE stack_revisions;
DROP TABLE stacks;
