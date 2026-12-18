-- +goose Up
-- Notices for one person in the Eingang (0.6.0), e.g. that the operator
-- took over their view. The tenant cannot switch them off.
CREATE TABLE user_notices (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL,
    tenant_id  TEXT NOT NULL DEFAULT '',
    kind       TEXT NOT NULL,
    ref_id     TEXT NOT NULL DEFAULT '',
    data       TEXT NOT NULL DEFAULT '{}',
    created_at BIGINT NOT NULL,
    read_at    BIGINT
);
CREATE INDEX user_notices_user ON user_notices (user_id, created_at);
CREATE INDEX user_notices_ref ON user_notices (ref_id);

-- What the assistant may do and its execution rules belong to each tenant
-- (0.6.0): the server-wide values become every existing tenant's values,
-- so nothing changes. The connection to the model provider stays a
-- server setting.
CREATE TABLE tenant_settings (
    tenant_id TEXT NOT NULL,
    key       TEXT NOT NULL,
    value     TEXT NOT NULL,
    PRIMARY KEY (tenant_id, key)
);
INSERT INTO tenant_settings (tenant_id, key, value)
SELECT t.id, s.key, s.value FROM tenants t, settings s
WHERE s.key IN ('assistant.enabled', 'assistant.enabled_by', 'assistant.config', 'assistant.rules');

-- Maintenance windows per tenant; the existing ones are copied to every tenant.
ALTER TABLE maintenance_windows ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE maintenance_windows DROP CONSTRAINT maintenance_windows_name_key;
ALTER TABLE maintenance_windows ADD CONSTRAINT maintenance_windows_tenant_name UNIQUE (tenant_id, name);
INSERT INTO maintenance_windows (id, tenant_id, name, start_minute, end_minute, weekdays, week_of_month, labels, enabled,
    created_by, created_at, updated_by, updated_at)
SELECT w.id || ':' || t.id, t.id, w.name, w.start_minute, w.end_minute, w.weekdays, w.week_of_month, w.labels, w.enabled,
    w.created_by, w.created_at, w.updated_by, w.updated_at
FROM maintenance_windows w, tenants t WHERE w.tenant_id = 'default' AND t.id <> 'default';

-- +goose Down
DELETE FROM maintenance_windows WHERE tenant_id <> 'default';
ALTER TABLE maintenance_windows DROP CONSTRAINT maintenance_windows_tenant_name;
ALTER TABLE maintenance_windows ADD CONSTRAINT maintenance_windows_name_key UNIQUE (name);
ALTER TABLE maintenance_windows DROP COLUMN tenant_id;
DROP TABLE tenant_settings;
DROP TABLE user_notices;
