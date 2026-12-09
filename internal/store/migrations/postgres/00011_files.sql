-- +goose Up
-- File browser (M8): existing built-in roles get the new permissions (new
-- installations get them from auth.EnsureRoles). Viewer, auditor and
-- assistant get no file access: files may contain secrets. Administrator
-- is completed by auth.EnsureRoles.
INSERT INTO role_permissions (role, permission)
    SELECT name, 'file:read' FROM roles WHERE builtin AND name IN ('operator', 'deployer')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'file:write' FROM roles WHERE builtin AND name IN ('operator')
    ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('file:read', 'file:write');
