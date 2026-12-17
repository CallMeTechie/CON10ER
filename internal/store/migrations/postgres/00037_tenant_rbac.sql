-- +goose Up
-- Mandanten (M35): scopes of role bindings and the tenant of roles.
--
-- A binding is global (tenant_id '' and environment_id ''; platform scope,
-- applies in every tenant), tenant-scoped (tenant_id set, environment_id
-- '') or environment-scoped (environment_id set; tenant_id is the host's
-- tenant). users.role is the role of a user in their home tenant.
--
-- Until now every binding without environment was global. They become
-- bindings of the tenant "default", so they keep working there and do not
-- reach into new tenants. People with the role administrator get a global
-- binding: they are the platform administrators of the installation.
ALTER TABLE role_bindings ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';
UPDATE role_bindings SET tenant_id = 'default';
DROP INDEX role_bindings_unique;
CREATE UNIQUE INDEX role_bindings_unique ON role_bindings (subject_type, subject_id, role, tenant_id, environment_id);
CREATE INDEX role_bindings_tenant ON role_bindings (tenant_id);
INSERT INTO roles (name, description, builtin, require_mfa, created_at, updated_at)
SELECT 'administrator', 'Alles inklusive Benutzer, Rollen und Einstellungen (ohne Host-Terminal)', TRUE, FALSE, 0, 0
WHERE NOT EXISTS (SELECT 1 FROM roles WHERE name = 'administrator')
  AND EXISTS (SELECT 1 FROM users WHERE role = 'administrator' AND kind = 'user');
INSERT INTO role_bindings (id, subject_type, subject_id, role, environment_id, tenant_id, created_at, created_by)
SELECT 'platform-' || id, 'user', id, 'administrator', '', '', created_at, 'migration'
FROM users WHERE role = 'administrator' AND kind = 'user';

-- Built-in roles have no tenant (tenant_id ''); custom roles belong to the
-- tenant that created them. Role names stay unique on the instance.
ALTER TABLE roles ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';
UPDATE roles SET tenant_id = 'default' WHERE builtin = FALSE;

-- +goose Down
ALTER TABLE roles DROP COLUMN tenant_id;
DELETE FROM role_bindings WHERE created_by = 'migration' AND id LIKE 'platform-%';
DROP INDEX role_bindings_tenant;
DROP INDEX role_bindings_unique;
CREATE UNIQUE INDEX role_bindings_unique ON role_bindings (subject_type, subject_id, role, environment_id);
ALTER TABLE role_bindings DROP COLUMN tenant_id;
