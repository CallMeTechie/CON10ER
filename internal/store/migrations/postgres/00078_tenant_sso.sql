-- +goose Up
-- Sign-in providers of CON10ER Cloud tenants: tenant_id '' is a provider of
-- the whole server (as before), otherwise the provider belongs to that
-- tenant and only signs in its people. Names are unique per area.
ALTER TABLE identity_providers ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';
DROP INDEX identity_providers_name;
CREATE UNIQUE INDEX identity_providers_name ON identity_providers (tenant_id, lower(name));

-- +goose Down
DELETE FROM identity_providers WHERE tenant_id <> '';
DROP INDEX identity_providers_name;
CREATE UNIQUE INDEX identity_providers_name ON identity_providers (lower(name));
ALTER TABLE identity_providers DROP COLUMN tenant_id;
