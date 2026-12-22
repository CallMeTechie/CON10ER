-- +goose Up
-- Sign-in providers of CON10ER Cloud tenants: tenant_id '' is a provider of
-- the whole server (as before), otherwise the provider belongs to that
-- tenant and only signs in its people. Names are unique per area.
--
-- SQLite cannot drop the UNIQUE of the name column, so the table is built
-- again. Dropping it would delete the rows that point at it (ON DELETE
-- CASCADE), therefore account links and group mappings are kept aside and
-- put back.
CREATE TABLE user_identities_kept AS SELECT * FROM user_identities;
CREATE TABLE group_mappings_kept AS SELECT * FROM group_mappings;
CREATE TABLE identity_providers_rebuilt (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL COLLATE NOCASE,
    kind             TEXT NOT NULL,
    enabled          BOOLEAN NOT NULL DEFAULT 1,
    config           TEXT NOT NULL DEFAULT '{}',
    secrets          BLOB,
    secret_fields    TEXT NOT NULL DEFAULT '[]',
    jit_provisioning BOOLEAN NOT NULL DEFAULT 0,
    default_role     TEXT,
    sort_order       INTEGER NOT NULL DEFAULT 0,
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    updated_by       TEXT NOT NULL DEFAULT '',
    updated_at       INTEGER NOT NULL,
    tenant_id        TEXT NOT NULL DEFAULT ''
);
INSERT INTO identity_providers_rebuilt (id, name, kind, enabled, config, secrets,
    secret_fields, jit_provisioning, default_role, sort_order,
    created_by, created_at, updated_by, updated_at)
    SELECT id, name, kind, enabled, config, secrets,
        secret_fields, jit_provisioning, default_role, sort_order,
        created_by, created_at, updated_by, updated_at
    FROM identity_providers;
DROP TABLE group_mappings;
DROP TABLE user_identities;
DROP TABLE identity_providers;
ALTER TABLE identity_providers_rebuilt RENAME TO identity_providers;

CREATE TABLE user_identities (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider_id   TEXT NOT NULL REFERENCES identity_providers(id) ON DELETE CASCADE,
    external_id   TEXT NOT NULL,
    username      TEXT NOT NULL DEFAULT '',
    email         TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    last_login_at INTEGER
);
INSERT INTO user_identities (id, user_id, provider_id, external_id, username, email, created_at, last_login_at)
    SELECT id, user_id, provider_id, external_id, username, email, created_at, last_login_at FROM user_identities_kept;
DROP TABLE user_identities_kept;
CREATE UNIQUE INDEX user_identities_external ON user_identities (provider_id, external_id);
CREATE INDEX user_identities_user ON user_identities (user_id);

CREATE TABLE group_mappings (
    id             TEXT PRIMARY KEY,
    provider_id    TEXT NOT NULL REFERENCES identity_providers(id) ON DELETE CASCADE,
    external_group TEXT NOT NULL,
    ignore_case    BOOLEAN NOT NULL DEFAULT 0,
    role           TEXT NOT NULL DEFAULT '',
    environment_id TEXT NOT NULL DEFAULT '',
    local_group    TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL
);
INSERT INTO group_mappings (id, provider_id, external_group, ignore_case, role, environment_id, local_group, created_at)
    SELECT id, provider_id, external_group, ignore_case, role, environment_id, local_group, created_at FROM group_mappings_kept;
DROP TABLE group_mappings_kept;
CREATE INDEX group_mappings_provider ON group_mappings (provider_id);
CREATE UNIQUE INDEX identity_providers_name ON identity_providers (tenant_id, name);

-- +goose Down
DELETE FROM identity_providers WHERE tenant_id <> '';
CREATE TABLE user_identities_kept AS SELECT * FROM user_identities;
CREATE TABLE group_mappings_kept AS SELECT * FROM group_mappings;
CREATE TABLE identity_providers_rebuilt (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL UNIQUE COLLATE NOCASE,
    kind             TEXT NOT NULL,
    enabled          BOOLEAN NOT NULL DEFAULT 1,
    config           TEXT NOT NULL DEFAULT '{}',
    secrets          BLOB,
    secret_fields    TEXT NOT NULL DEFAULT '[]',
    jit_provisioning BOOLEAN NOT NULL DEFAULT 0,
    default_role     TEXT,
    sort_order       INTEGER NOT NULL DEFAULT 0,
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    updated_by       TEXT NOT NULL DEFAULT '',
    updated_at       INTEGER NOT NULL
);
INSERT INTO identity_providers_rebuilt (id, name, kind, enabled, config, secrets,
    secret_fields, jit_provisioning, default_role, sort_order,
    created_by, created_at, updated_by, updated_at)
    SELECT id, name, kind, enabled, config, secrets,
        secret_fields, jit_provisioning, default_role, sort_order,
        created_by, created_at, updated_by, updated_at
    FROM identity_providers;
DROP TABLE group_mappings;
DROP TABLE user_identities;
DROP TABLE identity_providers;
ALTER TABLE identity_providers_rebuilt RENAME TO identity_providers;

CREATE TABLE user_identities (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider_id   TEXT NOT NULL REFERENCES identity_providers(id) ON DELETE CASCADE,
    external_id   TEXT NOT NULL,
    username      TEXT NOT NULL DEFAULT '',
    email         TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    last_login_at INTEGER
);
INSERT INTO user_identities (id, user_id, provider_id, external_id, username, email, created_at, last_login_at)
    SELECT id, user_id, provider_id, external_id, username, email, created_at, last_login_at FROM user_identities_kept;
DROP TABLE user_identities_kept;
CREATE UNIQUE INDEX user_identities_external ON user_identities (provider_id, external_id);
CREATE INDEX user_identities_user ON user_identities (user_id);

CREATE TABLE group_mappings (
    id             TEXT PRIMARY KEY,
    provider_id    TEXT NOT NULL REFERENCES identity_providers(id) ON DELETE CASCADE,
    external_group TEXT NOT NULL,
    ignore_case    BOOLEAN NOT NULL DEFAULT 0,
    role           TEXT NOT NULL DEFAULT '',
    environment_id TEXT NOT NULL DEFAULT '',
    local_group    TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL
);
INSERT INTO group_mappings (id, provider_id, external_group, ignore_case, role, environment_id, local_group, created_at)
    SELECT id, provider_id, external_group, ignore_case, role, environment_id, local_group, created_at FROM group_mappings_kept;
DROP TABLE group_mappings_kept;
CREATE INDEX group_mappings_provider ON group_mappings (provider_id);
