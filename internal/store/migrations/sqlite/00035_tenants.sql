-- +goose Up
-- Mandanten (M35): organisations on one instance. Every installation has
-- the tenant "default" (Standard); existing data moves there. quota_*
-- 0 means unlimited; quota_storage_bytes is the planned storage of the
-- tenant (shown against the backup storage it uses). status is active or
-- suspended (signing in to a suspended tenant is refused, data stays).
CREATE TABLE tenants (
    id                  TEXT PRIMARY KEY,
    name                TEXT NOT NULL,
    slug                TEXT NOT NULL UNIQUE,
    quota_hosts         INTEGER NOT NULL DEFAULT 0,
    quota_stacks        INTEGER NOT NULL DEFAULT 0,
    quota_storage_bytes INTEGER NOT NULL DEFAULT 0,
    status              TEXT NOT NULL DEFAULT 'active',
    contact_email       TEXT NOT NULL DEFAULT '',
    created_by          TEXT NOT NULL DEFAULT '',
    created_at          INTEGER NOT NULL,
    updated_by          TEXT NOT NULL DEFAULT '',
    updated_at          INTEGER NOT NULL
);
INSERT INTO tenants (id, name, slug, created_by, created_at, updated_at)
VALUES ('default', 'Standard', 'standard', 'system', 0, 0);

-- Public addresses of a tenant (M35, used by CON10ER Edge in M30). The
-- operator sets them up on the operating system; check_status is what the
-- last check found: ok (on an interface of the server), missing or
-- unchecked. An address belongs to at most one tenant.
CREATE TABLE tenant_addresses (
    id           TEXT PRIMARY KEY,
    tenant_id    TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    ip           TEXT NOT NULL UNIQUE,
    family       TEXT NOT NULL,
    interface    TEXT NOT NULL DEFAULT '',
    verified_at  INTEGER,
    check_status TEXT NOT NULL DEFAULT 'unchecked',
    checked_at   INTEGER,
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL
);
CREATE INDEX tenant_addresses_tenant ON tenant_addresses (tenant_id);

-- Home tenant of a user; the active tenant of a session (only platform
-- administrators switch; '' is the platform view "Alle Mandanten"); the
-- tenant an API token is bound to.
ALTER TABLE users ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
CREATE INDEX users_tenant ON users (tenant_id);
ALTER TABLE sessions ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE api_tokens ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';

-- +goose Down
ALTER TABLE api_tokens DROP COLUMN tenant_id;
ALTER TABLE sessions DROP COLUMN tenant_id;
DROP INDEX users_tenant;
ALTER TABLE users DROP COLUMN tenant_id;
DROP TABLE tenant_addresses;
DROP TABLE tenants;
