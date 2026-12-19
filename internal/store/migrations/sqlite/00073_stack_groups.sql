-- +goose Up
-- Stack groups (0.8.1): a stack or an unmanaged Compose project belongs to
-- at most one group of its tenant, e.g. "CON10ER-Plattform". Grouping is
-- only visual: stacks stay separate projects. Members are stored by host and
-- Compose project name, so unmanaged projects (CON10ER itself) can be
-- grouped too and a project keeps its group when it is adopted as a stack.
-- A group may hold projects of several hosts of its tenant.
CREATE TABLE stack_groups (
    id         TEXT PRIMARY KEY,
    tenant_id  TEXT NOT NULL DEFAULT 'default',
    name       TEXT NOT NULL,
    name_key   TEXT NOT NULL,
    created_by TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    UNIQUE (tenant_id, name_key)
);

CREATE TABLE stack_group_members (
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    project        TEXT NOT NULL,
    group_id       TEXT NOT NULL REFERENCES stack_groups(id) ON DELETE CASCADE,
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    PRIMARY KEY (environment_id, project)
);
CREATE INDEX stack_group_members_group ON stack_group_members (group_id);

-- +goose Down
DROP TABLE stack_group_members;
DROP TABLE stack_groups;
