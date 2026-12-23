-- +goose Up
-- How independently the built-in assistant works for a person: 'read', 'ask',
-- 'auto' or '' (the default). notice marks people who used the assistant
-- before the default changed; they are told once.
CREATE TABLE assistant_preferences (
    user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    autonomy   TEXT NOT NULL DEFAULT '',
    notice     BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at BIGINT NOT NULL DEFAULT 0
);
INSERT INTO assistant_preferences (user_id, notice) SELECT id, TRUE FROM users WHERE kind <> 'service';

-- autonomous marks plans the assistant ran without asking.
ALTER TABLE approval_requests ADD COLUMN autonomous BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE approval_requests DROP COLUMN autonomous;
DROP TABLE assistant_preferences;
