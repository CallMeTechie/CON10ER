-- +goose Up
-- The vendor's assistant in remote support (0.8.0): plans the support
-- person's assistant proposed in a vendor view belong to that view. Only it
-- sees and decides them; '' for every other request.
ALTER TABLE approval_requests ADD COLUMN view_session_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE approval_requests DROP COLUMN view_session_id;
