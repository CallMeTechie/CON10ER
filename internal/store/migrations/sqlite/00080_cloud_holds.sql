-- +goose Up
-- Containers in CON10ER Cloud that CON10ER stopped because the subscription
-- ended or the customer was suspended. The host starts none of them meanwhile
-- (restart policy "no"); restart_* is the policy to put back, running whether
-- the container starts again.
CREATE TABLE cloud_holds (
    env_id          TEXT NOT NULL REFERENCES cloud_slots (env_id) ON DELETE CASCADE,
    container_id    TEXT NOT NULL,
    project         TEXT NOT NULL,
    running         BOOLEAN NOT NULL,
    restart_policy  TEXT NOT NULL DEFAULT '',
    restart_retries INTEGER NOT NULL DEFAULT 0,
    attempts        INTEGER NOT NULL DEFAULT 0,
    held_at         INTEGER NOT NULL,
    PRIMARY KEY (env_id, container_id)
);

-- +goose Down
DROP TABLE cloud_holds;
