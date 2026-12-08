-- +goose Up
-- Host terminal: an administrator switches it on per environment, and
-- terminal sessions record whether they ran in a container or on the host.
ALTER TABLE environments ADD COLUMN host_shell_enabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE terminal_sessions ADD COLUMN kind TEXT NOT NULL DEFAULT 'container';

-- +goose Down
ALTER TABLE terminal_sessions DROP COLUMN kind;
ALTER TABLE environments DROP COLUMN host_shell_enabled;
