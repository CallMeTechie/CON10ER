-- +goose Up
-- Host labels (M14): a free-text location and a list of labels
-- ("key=value" or plain tags, JSON array) per environment. Kept in a table of
-- its own so features that scope by label can read them in one query.
CREATE TABLE environment_labels (
    environment_id TEXT PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
    location       TEXT NOT NULL DEFAULT '',
    labels         TEXT NOT NULL DEFAULT '[]',
    updated_by     TEXT NOT NULL DEFAULT '',
    updated_at     INTEGER NOT NULL
);
CREATE INDEX environment_labels_location ON environment_labels (location);

-- +goose Down
DROP TABLE environment_labels;
