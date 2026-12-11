-- +goose Up
-- Docker Swarm (M21). Stacks on a swarm are deployed with docker stack deploy;
-- the services carry the label com.docker.stack.namespace, so the swarm itself
-- knows which stacks exist. This table keeps what CON10ER deployed: the last
-- compose file and .env content, how often it was deployed (revision) and
-- when and by whom. Stacks deployed by other means appear without an entry.
CREATE TABLE swarm_stacks (
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    compose        TEXT NOT NULL,
    env            TEXT NOT NULL DEFAULT '',
    revision       INTEGER NOT NULL DEFAULT 1,
    deployed_at    INTEGER NOT NULL,
    deployed_by    TEXT NOT NULL,
    PRIMARY KEY (environment_id, name)
);

-- Existing built-in roles get the new permissions (new installations get
-- them from auth.EnsureRoles).
INSERT INTO role_permissions (role, permission)
    SELECT name, 'swarm:read' FROM roles WHERE builtin AND name IN ('operator', 'deployer', 'viewer', 'auditor', 'assistant')
    ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role, permission)
    SELECT name, 'swarm:manage' FROM roles WHERE builtin AND name IN ('operator', 'assistant')
    ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission IN ('swarm:read', 'swarm:manage');
DROP TABLE swarm_stacks;
