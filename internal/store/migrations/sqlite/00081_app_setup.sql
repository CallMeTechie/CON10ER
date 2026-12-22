-- +goose Up
-- setup_state of an app whose first visitor could take it over: 'pending'
-- keeps its address behind the route login, 'kept' and 'open' are what the
-- owner decided, '' means the app does not need it (and every app installed
-- before). setup_at is when the state last changed.
ALTER TABLE app_installs ADD COLUMN setup_state TEXT NOT NULL DEFAULT '';
ALTER TABLE app_installs ADD COLUMN setup_at INTEGER NOT NULL DEFAULT 0;

-- A deleted customer leaves dates and technical IDs, not a name.
UPDATE cloud_tenants SET name = 'deleted-' || substr(tenant_id, 1, 8), slug = 'deleted-' || substr(tenant_id, 1, 8) WHERE state = 'deleted';

-- +goose Down
ALTER TABLE app_installs DROP COLUMN setup_at;
ALTER TABLE app_installs DROP COLUMN setup_state;
