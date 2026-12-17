-- +goose Up
-- Mandanten (M35): tenant_id in the core tables. Existing rows belong to
-- the tenant "default". Hosts belong to exactly one tenant; rows that hang
-- on a host (stacks, schedules, backup policies, routes, gateways) take
-- the tenant of their host, kept in step by triggers, also when a
-- platform administrator moves the host to another tenant. The other
-- tables get the tenant from the server (the active tenant of the
-- request). Roles and role bindings get their tenant in 00037.
ALTER TABLE environments ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
CREATE INDEX environments_tenant ON environments (tenant_id);
ALTER TABLE environments ADD COLUMN assigned_at BIGINT;

ALTER TABLE stacks ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
CREATE INDEX stacks_tenant ON stacks (tenant_id);
ALTER TABLE schedules ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE jobs ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
CREATE INDEX jobs_tenant ON jobs (tenant_id, created_at);
ALTER TABLE backup_policies ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE backup_repositories ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE proxy_routes ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE gateway_hosts ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE user_groups ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE git_credentials ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE notification_channels ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE notification_rules ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE dns_zones ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE audit_events ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
CREATE INDEX audit_events_tenant ON audit_events (tenant_id, seq);
ALTER TABLE assistant_conversations ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE approval_requests ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default';
CREATE INDEX approval_requests_tenant ON approval_requests (tenant_id, status);

-- +goose StatementBegin
CREATE FUNCTION con10er_env_tenant() RETURNS trigger AS $$
BEGIN
    NEW.tenant_id := COALESCE((SELECT tenant_id FROM environments WHERE id = NEW.environment_id), 'default');
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd
CREATE TRIGGER stacks_tenant BEFORE INSERT ON stacks FOR EACH ROW EXECUTE FUNCTION con10er_env_tenant();
CREATE TRIGGER schedules_tenant BEFORE INSERT ON schedules FOR EACH ROW EXECUTE FUNCTION con10er_env_tenant();
CREATE TRIGGER backup_policies_tenant BEFORE INSERT ON backup_policies FOR EACH ROW EXECUTE FUNCTION con10er_env_tenant();
CREATE TRIGGER proxy_routes_tenant BEFORE INSERT ON proxy_routes FOR EACH ROW EXECUTE FUNCTION con10er_env_tenant();
CREATE TRIGGER gateway_hosts_tenant BEFORE INSERT ON gateway_hosts FOR EACH ROW EXECUTE FUNCTION con10er_env_tenant();
-- +goose StatementBegin
CREATE FUNCTION con10er_env_tenant_move() RETURNS trigger AS $$
BEGIN
    IF NEW.tenant_id <> OLD.tenant_id THEN
        UPDATE stacks SET tenant_id = NEW.tenant_id WHERE environment_id = NEW.id;
        UPDATE schedules SET tenant_id = NEW.tenant_id WHERE environment_id = NEW.id;
        UPDATE backup_policies SET tenant_id = NEW.tenant_id WHERE environment_id = NEW.id;
        UPDATE proxy_routes SET tenant_id = NEW.tenant_id WHERE environment_id = NEW.id;
        UPDATE gateway_hosts SET tenant_id = NEW.tenant_id WHERE environment_id = NEW.id;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd
CREATE TRIGGER environments_tenant_move AFTER UPDATE OF tenant_id ON environments FOR EACH ROW EXECUTE FUNCTION con10er_env_tenant_move();

-- +goose Down
DROP TRIGGER environments_tenant_move ON environments;
DROP FUNCTION con10er_env_tenant_move();
DROP TRIGGER gateway_hosts_tenant ON gateway_hosts;
DROP TRIGGER proxy_routes_tenant ON proxy_routes;
DROP TRIGGER backup_policies_tenant ON backup_policies;
DROP TRIGGER schedules_tenant ON schedules;
DROP TRIGGER stacks_tenant ON stacks;
DROP FUNCTION con10er_env_tenant();
DROP INDEX approval_requests_tenant;
ALTER TABLE approval_requests DROP COLUMN tenant_id;
ALTER TABLE assistant_conversations DROP COLUMN tenant_id;
DROP INDEX audit_events_tenant;
ALTER TABLE audit_events DROP COLUMN tenant_id;
ALTER TABLE dns_zones DROP COLUMN tenant_id;
ALTER TABLE notification_rules DROP COLUMN tenant_id;
ALTER TABLE notification_channels DROP COLUMN tenant_id;
ALTER TABLE git_credentials DROP COLUMN tenant_id;
ALTER TABLE user_groups DROP COLUMN tenant_id;
ALTER TABLE gateway_hosts DROP COLUMN tenant_id;
ALTER TABLE proxy_routes DROP COLUMN tenant_id;
ALTER TABLE backup_repositories DROP COLUMN tenant_id;
ALTER TABLE backup_policies DROP COLUMN tenant_id;
DROP INDEX jobs_tenant;
ALTER TABLE jobs DROP COLUMN tenant_id;
ALTER TABLE schedules DROP COLUMN tenant_id;
DROP INDEX stacks_tenant;
ALTER TABLE stacks DROP COLUMN tenant_id;
ALTER TABLE environments DROP COLUMN assigned_at;
DROP INDEX environments_tenant;
ALTER TABLE environments DROP COLUMN tenant_id;
