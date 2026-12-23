-- +goose Up
-- The contract partner of a cancelled cloud tenant, told by the shop. CON10ER
-- alone mails before a deletion, so it has to know whom besides the admins.
ALTER TABLE cloud_tenants ADD COLUMN contact_email TEXT NOT NULL DEFAULT '';
ALTER TABLE cloud_tenants ADD COLUMN contact_lang TEXT NOT NULL DEFAULT '';

-- Mails before the deletion that the mail server accepted, per person (user
-- ID or 'contact:<address>') and stage (7d, 1d). delete_at is the date the
-- mail names: before it nothing is deleted.
CREATE TABLE cloud_delete_mails (
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    person    TEXT NOT NULL,
    stage     TEXT NOT NULL,
    delete_at INTEGER NOT NULL,
    sent_at   INTEGER NOT NULL,
    PRIMARY KEY (tenant_id, person, stage)
);

-- +goose Down
DROP TABLE cloud_delete_mails;
ALTER TABLE cloud_tenants DROP COLUMN contact_lang;
ALTER TABLE cloud_tenants DROP COLUMN contact_email;
