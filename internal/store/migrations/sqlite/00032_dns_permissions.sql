-- +goose Up
-- Permissions of M28: dns:read for the built-in roles that read, dns:manage
-- for the assistant role (its changes are plans with approval). The
-- administrator role gets every permission at start.
INSERT INTO role_permissions (role, permission)
    SELECT r.name, 'dns:read' FROM roles r
    WHERE r.builtin AND r.name IN ('operator', 'deployer', 'viewer', 'auditor', 'assistant')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT r.name, 'dns:manage' FROM roles r
    WHERE r.builtin AND r.name = 'assistant'
    ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('dns:read', 'dns:manage');
