-- +goose Up
-- The built-in role "assistant" may manage everything except access control,
-- terminals and files (0.2.0). Every change of an assistant account is a plan
-- that a person approves; REST changes by assistant accounts are refused.
INSERT INTO role_permissions (role, permission)
    SELECT r.name, p.permission FROM roles r
    CROSS JOIN (
        SELECT 'git:manage' AS permission UNION ALL SELECT 'job:manage' UNION ALL SELECT 'backup:manage'
        UNION ALL SELECT 'backup:restore' UNION ALL SELECT 'notification:read' UNION ALL SELECT 'notification:manage'
        UNION ALL SELECT 'registry:manage' UNION ALL SELECT 'scan:policy' UNION ALL SELECT 'environment:manage'
        UNION ALL SELECT 'system:update' UNION ALL SELECT 'settings:manage'
    ) p
    WHERE r.builtin AND r.name = 'assistant'
    ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE role = 'assistant' AND permission IN ('git:manage', 'job:manage', 'backup:manage',
    'backup:restore', 'notification:read', 'notification:manage', 'registry:manage', 'scan:policy', 'environment:manage',
    'system:update', 'settings:manage');
