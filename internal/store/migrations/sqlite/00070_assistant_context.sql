-- +goose Up
-- Assistant panel (0.8.0): the page context a message was written on
-- (JSON array of AssistantContextItem, '' for none).
ALTER TABLE assistant_messages ADD COLUMN context TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE assistant_messages DROP COLUMN context;
