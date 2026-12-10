-- +goose Up
-- Stack editor (M16): node positions of the graphical view (JSON, one entry
-- per service or volume) and changes written back to the Git repository as
-- a branch with pull/merge request.
ALTER TABLE stacks ADD COLUMN graph_layout TEXT NOT NULL DEFAULT '';

-- compose_hash/env_hash: SHA-256 of the files as written to the branch; a
-- sync that brings exactly this content marks the request as merged.
CREATE TABLE stack_git_requests (
    id                 TEXT PRIMARY KEY,
    stack_id           TEXT NOT NULL REFERENCES stacks(id) ON DELETE CASCADE,
    provider           TEXT NOT NULL DEFAULT '',
    branch             TEXT NOT NULL,
    target_branch      TEXT NOT NULL,
    commit_sha         TEXT NOT NULL,
    number             BIGINT NOT NULL DEFAULT 0,
    url                TEXT NOT NULL DEFAULT '',
    draft              BOOLEAN NOT NULL DEFAULT FALSE,
    deploy_after_merge BOOLEAN NOT NULL DEFAULT FALSE,
    compose_hash       TEXT NOT NULL,
    env_hash           TEXT NOT NULL DEFAULT '',
    state              TEXT NOT NULL DEFAULT 'open',
    merged_commit      TEXT NOT NULL DEFAULT '',
    created_at         BIGINT NOT NULL,
    created_by         TEXT NOT NULL,
    closed_at          BIGINT
);
CREATE INDEX stack_git_requests_stack ON stack_git_requests (stack_id, state);

-- +goose Down
DROP TABLE stack_git_requests;
ALTER TABLE stacks DROP COLUMN graph_layout;
