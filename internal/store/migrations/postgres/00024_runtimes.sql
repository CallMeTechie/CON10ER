-- +goose Up
-- Runtimes (M20): every environment has a container runtime (docker, podman,
-- later swarm and kubernetes) and a connection (socket, agent, tcp-tls, later
-- kubeconfig and token). kind stays the coarse class that decides who holds
-- the client: local (the built-in socket of this server, CON10ER_DOCKER_HOST),
-- socket (further Unix sockets on this server, e.g. Podman), agent (tunnel)
-- or tcp (direct Docker API with TLS).
-- runtime_version is the engine version last seen; tls holds the sealed CA,
-- client certificate and key of direct TCP connections (JSON, encrypted with
-- the server's secret key).
ALTER TABLE environments ADD COLUMN runtime TEXT NOT NULL DEFAULT 'docker';
ALTER TABLE environments ADD COLUMN connection TEXT NOT NULL DEFAULT '';
ALTER TABLE environments ADD COLUMN runtime_version TEXT NOT NULL DEFAULT '';
ALTER TABLE environments ADD COLUMN tls BYTEA;
UPDATE environments SET connection = 'socket' WHERE kind IN ('local', 'socket');
UPDATE environments SET connection = 'agent' WHERE kind = 'agent';

-- +goose Down
ALTER TABLE environments DROP COLUMN tls;
ALTER TABLE environments DROP COLUMN runtime_version;
ALTER TABLE environments DROP COLUMN connection;
ALTER TABLE environments DROP COLUMN runtime;
