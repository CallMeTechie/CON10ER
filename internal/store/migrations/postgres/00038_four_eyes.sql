-- +goose Up
-- Vier-Augen-Freigaben (0.4.0): off by default everywhere. Rules per
-- tenant say where a second person has to approve: host_terminal,
-- deploy (optionally only on some hosts or host tags), assistant_critical
-- (critical plans of the assistant) and backup_restore. hosts and tags
-- are JSON lists; empty lists mean every host. expiry_minutes is how long
-- a request stays open.
CREATE TABLE approval_rules (
    tenant_id      TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    rule           TEXT NOT NULL,
    enabled        BOOLEAN NOT NULL DEFAULT FALSE,
    hosts          TEXT NOT NULL DEFAULT '[]',
    tags           TEXT NOT NULL DEFAULT '[]',
    expiry_minutes BIGINT NOT NULL DEFAULT 1440,
    updated_by     TEXT NOT NULL DEFAULT '',
    updated_at     BIGINT NOT NULL,
    PRIMARY KEY (tenant_id, rule)
);

-- Who may approve requests that need four eyes (set by an administrator
-- in the user profile). Nobody approves their own request.
ALTER TABLE users ADD COLUMN can_approve BOOLEAN NOT NULL DEFAULT FALSE;

-- four_eyes marks requests that only people with can_approve decide;
-- rule names the rule that asked for it.
ALTER TABLE approval_requests ADD COLUMN four_eyes BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE approval_requests ADD COLUMN rule TEXT NOT NULL DEFAULT '';

-- A host terminal approved by four eyes: the requester may open the
-- terminal of this host until expires_at.
CREATE TABLE approval_grants (
    id             TEXT PRIMARY KEY,
    tenant_id      TEXT NOT NULL DEFAULT 'default',
    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    area           TEXT NOT NULL,
    environment_id TEXT NOT NULL DEFAULT '',
    approval_id    TEXT NOT NULL DEFAULT '',
    created_at     BIGINT NOT NULL,
    expires_at     BIGINT NOT NULL
);
CREATE INDEX approval_grants_user ON approval_grants (user_id, area, environment_id);

-- Existing installations: until 0.3.0 critical plans of the assistant
-- needed two people unless an administrator had lowered the level. Where
-- that was in force, the rule assistant_critical starts switched on and
-- everybody who could approve plans until now (a role with
-- approval:decide, directly or by binding) may grant four eyes, so no
-- request gets stuck. Fresh installations (no users yet) start with every
-- rule off.
INSERT INTO approval_rules (tenant_id, rule, enabled, updated_by, updated_at)
SELECT 'default', 'assistant_critical', TRUE, 'migration', 0
WHERE EXISTS (SELECT 1 FROM users)
  AND NOT EXISTS (SELECT 1 FROM settings WHERE key = 'assistant.config' AND value NOT LIKE '%"critical":"four_eyes"%');
UPDATE users SET can_approve = TRUE
WHERE kind = 'user' AND disabled = FALSE
  AND EXISTS (SELECT 1 FROM approval_rules WHERE tenant_id = 'default' AND rule = 'assistant_critical' AND enabled)
  AND (EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role = users.role AND rp.permission = 'approval:decide')
    OR EXISTS (SELECT 1 FROM role_bindings b JOIN role_permissions rp ON rp.role = b.role
               WHERE b.subject_type = 'user' AND b.subject_id = users.id AND rp.permission = 'approval:decide')
    OR EXISTS (SELECT 1 FROM user_group_members m JOIN role_bindings b ON b.subject_type = 'group' AND b.subject_id = m.group_id
               JOIN role_permissions rp ON rp.role = b.role
               WHERE m.user_id = users.id AND rp.permission = 'approval:decide'));

-- +goose Down
DROP INDEX approval_grants_user;
DROP TABLE approval_grants;
ALTER TABLE approval_requests DROP COLUMN rule;
ALTER TABLE approval_requests DROP COLUMN four_eyes;
ALTER TABLE users DROP COLUMN can_approve;
DROP TABLE approval_rules;
