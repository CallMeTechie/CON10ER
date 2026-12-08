-- +goose Up
-- kind is 'user' (person, signs in) or 'service' (service account, API tokens only).
ALTER TABLE users ADD COLUMN kind TEXT NOT NULL DEFAULT 'user';

-- Roles: built-in roles are created by the server at start (auth.EnsureRoles);
-- users.role keeps the global role of a user and references roles.name.
CREATE TABLE roles (
    name        TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT '',
    builtin     BOOLEAN NOT NULL DEFAULT FALSE,
    require_mfa BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  BIGINT NOT NULL,
    updated_at  BIGINT NOT NULL
);

CREATE TABLE role_permissions (
    role       TEXT NOT NULL REFERENCES roles(name) ON DELETE CASCADE,
    permission TEXT NOT NULL,
    PRIMARY KEY (role, permission)
);

CREATE TABLE user_groups (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  BIGINT NOT NULL,
    updated_at  BIGINT NOT NULL
);
CREATE UNIQUE INDEX user_groups_name ON user_groups (lower(name));

CREATE TABLE user_group_members (
    group_id TEXT NOT NULL REFERENCES user_groups(id) ON DELETE CASCADE,
    user_id  TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    added_at BIGINT NOT NULL,
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX user_group_members_user ON user_group_members (user_id);

-- subject_type is 'user' or 'group'; environment_id '' means global scope.
CREATE TABLE role_bindings (
    id             TEXT PRIMARY KEY,
    subject_type   TEXT NOT NULL,
    subject_id     TEXT NOT NULL,
    role           TEXT NOT NULL REFERENCES roles(name),
    environment_id TEXT NOT NULL DEFAULT '',
    created_at     BIGINT NOT NULL,
    created_by     TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX role_bindings_unique ON role_bindings (subject_type, subject_id, role, environment_id);
CREATE INDEX role_bindings_subject ON role_bindings (subject_type, subject_id);

-- +goose Down
DROP TABLE role_bindings;
DROP TABLE user_group_members;
DROP TABLE user_groups;
DROP TABLE role_permissions;
DROP TABLE roles;
ALTER TABLE users DROP COLUMN kind;
