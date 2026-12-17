-- +goose Up
-- CON10ER Edge (M30): the built-in entrance of the CON10ER server.
-- login_method says how the route login of a route works when Edge is the
-- entrance ('' = the default: the CON10ER sign-in; users = own route users
-- of the tenant; con10er = sign-in through CON10ER incl. OIDC/2FA);
-- route_login still switches the login on and off, so GateControl keeps
-- its meaning. login_groups (JSON list of group IDs) limits the CON10ER
-- sign-in to members of these groups, login_mfa asks for a second factor.
-- rate_limit is the number of requests per minute and client address
-- (0 = the default of the entrance, -1 = no limit).
-- TCP entry ports are no longer unique over all hosts: with Edge they are
-- unique per address (an own address per tenant, M35). The server checks
-- the uniqueness for the entrance in use (with GateControl still over
-- all hosts).
ALTER TABLE proxy_routes ADD COLUMN login_method TEXT NOT NULL DEFAULT '';
ALTER TABLE proxy_routes ADD COLUMN login_groups TEXT NOT NULL DEFAULT '[]';
ALTER TABLE proxy_routes ADD COLUMN login_mfa BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE proxy_routes ADD COLUMN rate_limit BIGINT NOT NULL DEFAULT 0;
DROP INDEX proxy_routes_tcp;
CREATE INDEX proxy_routes_tcp ON proxy_routes (entry_port) WHERE kind = 'tcp';

-- +goose Down
DROP INDEX proxy_routes_tcp;
CREATE UNIQUE INDEX proxy_routes_tcp ON proxy_routes (entry_port) WHERE kind = 'tcp';
ALTER TABLE proxy_routes DROP COLUMN rate_limit;
ALTER TABLE proxy_routes DROP COLUMN login_mfa;
ALTER TABLE proxy_routes DROP COLUMN login_groups;
ALTER TABLE proxy_routes DROP COLUMN login_method;
