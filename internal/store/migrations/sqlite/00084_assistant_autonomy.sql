-- +goose Up
-- How independently the built-in assistant works for a person: 'read', 'ask',
-- 'auto' or '' (the default). notice marks people who used the assistant
-- before the default changed; they are told once.
CREATE TABLE assistant_preferences (
    user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    autonomy   TEXT NOT NULL DEFAULT '',
    notice     INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);
INSERT INTO assistant_preferences (user_id, notice) SELECT id, 1 FROM users WHERE kind <> 'service';

-- autonomous marks plans the assistant ran without asking.
ALTER TABLE approval_requests ADD COLUMN autonomous INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE approval_requests DROP COLUMN autonomous;
DROP TABLE assistant_preferences;
