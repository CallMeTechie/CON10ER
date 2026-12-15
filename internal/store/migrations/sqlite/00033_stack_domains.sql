-- +goose Up
-- Domains per project (M26): the domain of a Compose stack and how its
-- services are reachable (choices, JSON list of {service, mode, port, ...}).
-- services_hash remembers the services the choices were made for, so a
-- changed stack shows "neu vorschlagen". The routes themselves are rows of
-- proxy_routes with source 'stack'; GateControl serves them over the
-- gateway of the stack's host.
CREATE TABLE stack_domains (
    stack_id      TEXT PRIMARY KEY REFERENCES stacks(id) ON DELETE CASCADE,
    domain        TEXT NOT NULL,
    choices       TEXT NOT NULL DEFAULT '[]',
    keep_ports    TEXT NOT NULL DEFAULT '[]',
    services_hash TEXT NOT NULL DEFAULT '',
    applied_at    INTEGER,
    applied_by    TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);
CREATE INDEX stack_domains_domain ON stack_domains (domain);

-- +goose Down
DROP TABLE stack_domains;
