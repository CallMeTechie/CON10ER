-- +goose Up
-- Tresor (0.5.0): a stack secret is either its own value (as before) or a
-- reference to a vault entry. vault_field picks the part of the entry:
-- value, username or password. value is empty for references.
-- value_hash is a keyed hash of an own value, written when it is set, to
-- find the same value in several stacks ('' for older secrets).
ALTER TABLE stack_secrets ADD COLUMN vault_entry_id TEXT REFERENCES vault_entries(id);
ALTER TABLE stack_secrets ADD COLUMN vault_field TEXT NOT NULL DEFAULT '';
ALTER TABLE stack_secrets ADD COLUMN value_hash TEXT NOT NULL DEFAULT '';
CREATE INDEX stack_secrets_vault ON stack_secrets (vault_entry_id);

-- Whoever could see or manage Git credentials (or manage registries) may
-- see or manage the vault, so nobody loses access. The assistant role
-- only reads (changes to the vault are not delegated to AI accounts).
INSERT INTO role_permissions (role, permission)
    SELECT DISTINCT role, 'vault:read' FROM role_permissions WHERE permission IN ('git:read', 'git:manage', 'registry:manage')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT DISTINCT role, 'vault:manage' FROM role_permissions
    WHERE permission IN ('git:manage', 'registry:manage') AND role <> 'assistant'
    ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('vault:read', 'vault:manage');
DROP INDEX stack_secrets_vault;
DELETE FROM stack_secrets WHERE vault_entry_id IS NOT NULL;
ALTER TABLE stack_secrets DROP COLUMN value_hash;
ALTER TABLE stack_secrets DROP COLUMN vault_field;
ALTER TABLE stack_secrets DROP COLUMN vault_entry_id;
