-- +goose Up
-- Alert rules (M32): a metric of hosts or containers, or the result of
-- uptime checks, compared with a threshold for a duration. environments,
-- stacks and checks narrow what a rule watches (JSON lists, empty = all of
-- the tenant). quiet holds the quiet hours (JSON, '' = none) and steps the
-- escalation [{afterMinutes, channelId}]; quiet hours and more than one
-- step are Pro functions (licence value monitoring_alerts). Deliveries use
-- the notification channels of the tenant.
CREATE TABLE alert_rules (
    id               TEXT PRIMARY KEY,
    tenant_id        TEXT NOT NULL DEFAULT 'default',
    name             TEXT NOT NULL,
    metric           TEXT NOT NULL,
    operator         TEXT NOT NULL DEFAULT 'gt',
    threshold        DOUBLE PRECISION NOT NULL,
    duration_seconds BIGINT NOT NULL DEFAULT 300,
    environments     TEXT NOT NULL DEFAULT '[]',
    stacks           TEXT NOT NULL DEFAULT '[]',
    checks           TEXT NOT NULL DEFAULT '[]',
    quiet            TEXT NOT NULL DEFAULT '',
    steps            TEXT NOT NULL DEFAULT '[]',
    enabled          BOOLEAN NOT NULL DEFAULT TRUE,
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       BIGINT NOT NULL,
    updated_by       TEXT NOT NULL DEFAULT '',
    updated_at       BIGINT NOT NULL
);
CREATE INDEX alert_rules_tenant ON alert_rules (tenant_id);

-- The state of a rule per subject (a host, a container or a check):
-- pending while the threshold is exceeded for less than the duration,
-- firing after that. level is the escalation step reached, notified the
-- highest step that was sent (0 while quiet hours hold it back).
CREATE TABLE alert_states (
    rule_id       TEXT NOT NULL REFERENCES alert_rules(id) ON DELETE CASCADE,
    subject       TEXT NOT NULL,
    phase         TEXT NOT NULL,
    pending_since BIGINT,
    firing_since  BIGINT,
    level         BIGINT NOT NULL DEFAULT 0,
    notified      BIGINT NOT NULL DEFAULT 0,
    acknowledged  BOOLEAN NOT NULL DEFAULT FALSE,
    value         DOUBLE PRECISION NOT NULL DEFAULT 0,
    incident_id   TEXT NOT NULL DEFAULT '',
    updated_at    BIGINT NOT NULL,
    PRIMARY KEY (rule_id, subject)
);

-- New permissions monitoring:read and monitoring:manage for the built-in
-- roles (the administrator role gets every permission on start).
INSERT INTO role_permissions (role, permission)
SELECT name, 'monitoring:read' FROM roles
WHERE builtin AND name IN ('operator', 'deployer', 'viewer', 'auditor', 'assistant')
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role = roles.name AND rp.permission = 'monitoring:read');
INSERT INTO role_permissions (role, permission)
SELECT name, 'monitoring:manage' FROM roles
WHERE builtin AND name IN ('operator', 'assistant')
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role = roles.name AND rp.permission = 'monitoring:manage');

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('monitoring:read', 'monitoring:manage');
DROP TABLE alert_states;
DROP INDEX alert_rules_tenant;
DROP TABLE alert_rules;
