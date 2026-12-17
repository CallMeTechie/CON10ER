-- +goose Up
-- Route users (M30): accounts of a tenant that only open routes of CON10ER
-- Edge with the route login "users" (no access to CON10ER itself).
-- password_hash is Argon2id (PHC string). route_ids is the JSON list of
-- routes the user may open; valid_until (NULL = unlimited) ends the access;
-- last_used_at is the last successful sign-in.
CREATE TABLE route_users (
    id            TEXT PRIMARY KEY,
    tenant_id     TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    username      TEXT NOT NULL,
    note          TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL,
    route_ids     TEXT NOT NULL DEFAULT '[]',
    valid_until   BIGINT,
    disabled      BOOLEAN NOT NULL DEFAULT FALSE,
    last_used_at  BIGINT,
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    BIGINT NOT NULL,
    updated_at    BIGINT NOT NULL
);
CREATE UNIQUE INDEX route_users_name ON route_users (tenant_id, username);

-- +goose Down
DROP TABLE route_users;
