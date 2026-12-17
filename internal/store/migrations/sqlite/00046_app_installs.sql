-- +goose Up
-- Stacks installed from an app template (M33). source_id is "official" or
-- the id of a catalog source; template_version and app_version are those
-- of the installed (or last applied) template. params holds the
-- non-secret values (JSON) so an update renders the new version with
-- them; secrets stay in stack_secrets. The tenant is that of the stack.
-- compose_hash is the SHA-256 of the rendered compose.yaml: a different
-- draft means somebody edited it.
CREATE TABLE app_installs (
    stack_id         TEXT PRIMARY KEY REFERENCES stacks(id) ON DELETE CASCADE,
    source_id        TEXT NOT NULL,
    app_id           TEXT NOT NULL,
    template_version INTEGER NOT NULL,
    app_version      TEXT NOT NULL DEFAULT '',
    params           TEXT NOT NULL DEFAULT '{}',
    compose_hash     TEXT NOT NULL DEFAULT '',
    domain           TEXT NOT NULL DEFAULT '',
    installed_by     TEXT NOT NULL DEFAULT '',
    installed_at     INTEGER NOT NULL,
    updated_by       TEXT NOT NULL DEFAULT '',
    updated_at       INTEGER NOT NULL
);
CREATE INDEX app_installs_app ON app_installs (source_id, app_id);

-- +goose Down
DROP INDEX app_installs_app;
DROP TABLE app_installs;
