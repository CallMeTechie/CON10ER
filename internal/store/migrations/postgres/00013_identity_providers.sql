-- +goose Up
-- Enterprise login (M10): external identity providers (OIDC, LDAP/AD).
-- config holds the non-secret configuration as JSON; secrets the sealed
-- JSON object of the secret fields (client secret, bind password) with the
-- associated data "idp/<id>".
CREATE TABLE identity_providers (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    kind             TEXT NOT NULL,
    enabled          BOOLEAN NOT NULL DEFAULT TRUE,
    config           TEXT NOT NULL DEFAULT '{}',
    secrets          BYTEA,
    secret_fields    TEXT NOT NULL DEFAULT '[]',
    jit_provisioning BOOLEAN NOT NULL DEFAULT FALSE,
    default_role     TEXT,
    sort_order       INTEGER NOT NULL DEFAULT 0,
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       BIGINT NOT NULL,
    updated_by       TEXT NOT NULL DEFAULT '',
    updated_at       BIGINT NOT NULL
);
CREATE UNIQUE INDEX identity_providers_name ON identity_providers (lower(name));

-- Links between local users and external accounts. external_id is
-- "<issuer>|<subject>" for OIDC and the DN for LDAP; accounts are only ever
-- linked by (provider_id, external_id).
CREATE TABLE user_identities (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider_id   TEXT NOT NULL REFERENCES identity_providers(id) ON DELETE CASCADE,
    external_id   TEXT NOT NULL,
    username      TEXT NOT NULL DEFAULT '',
    email         TEXT NOT NULL DEFAULT '',
    created_at    BIGINT NOT NULL,
    last_login_at BIGINT
);
CREATE UNIQUE INDEX user_identities_external ON user_identities (provider_id, external_id);
CREATE INDEX user_identities_user ON user_identities (user_id);

-- Maps external groups (exact name or glob) to a role binding (global or
-- for one environment) and/or a local group.
CREATE TABLE group_mappings (
    id             TEXT PRIMARY KEY,
    provider_id    TEXT NOT NULL REFERENCES identity_providers(id) ON DELETE CASCADE,
    external_group TEXT NOT NULL,
    ignore_case    BOOLEAN NOT NULL DEFAULT FALSE,
    role           TEXT NOT NULL DEFAULT '',
    environment_id TEXT NOT NULL DEFAULT '',
    local_group    TEXT NOT NULL DEFAULT '',
    created_at     BIGINT NOT NULL
);
CREATE INDEX group_mappings_provider ON group_mappings (provider_id);

-- Source of bindings and memberships: 'local' (administrator) or
-- 'external:<provider id>' (group sync). Sync only touches its own items.
ALTER TABLE role_bindings ADD COLUMN source TEXT NOT NULL DEFAULT 'local';
ALTER TABLE user_group_members ADD COLUMN source TEXT NOT NULL DEFAULT 'local';

-- 'local' for accounts created by administrators or setup, 'external' for
-- accounts created on first sign-in through a provider (no password).
ALTER TABLE users ADD COLUMN auth_source TEXT NOT NULL DEFAULT 'local';

-- +goose Down
ALTER TABLE users DROP COLUMN auth_source;
ALTER TABLE user_group_members DROP COLUMN source;
ALTER TABLE role_bindings DROP COLUMN source;
DROP TABLE group_mappings;
DROP TABLE user_identities;
DROP TABLE identity_providers;
