-- +goose Up
-- assistant_names: the built-in assistant may create new names in this zone on
-- its own. Only a person in their own session turns it on.
ALTER TABLE dns_zones ADD COLUMN assistant_names BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE dns_zones DROP COLUMN assistant_names;
