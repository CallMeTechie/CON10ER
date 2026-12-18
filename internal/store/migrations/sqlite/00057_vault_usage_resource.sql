-- +goose Up
-- The chat lists the Tresor entries the assistant used in a conversation
-- (vault_usage.resource_type = 'conversation').
CREATE INDEX vault_usage_resource ON vault_usage (resource_type, resource_id);

-- +goose Down
DROP INDEX vault_usage_resource;
