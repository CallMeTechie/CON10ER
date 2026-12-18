-- +goose Up
-- Provider (0.6.0): a tenant can be a provider that owns sub-tenants. The
-- operator sets the provider's quota (sub-tenants, hosts, storage); the
-- provider distributes it among its sub-tenants.
ALTER TABLE tenants ADD COLUMN provider BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE tenants ADD COLUMN parent_id TEXT NOT NULL DEFAULT '';
ALTER TABLE tenants ADD COLUMN quota_tenants BIGINT NOT NULL DEFAULT 0;
CREATE INDEX tenants_parent ON tenants (parent_id);

-- +goose Down
DROP INDEX tenants_parent;
ALTER TABLE tenants DROP COLUMN quota_tenants;
ALTER TABLE tenants DROP COLUMN parent_id;
ALTER TABLE tenants DROP COLUMN provider;
