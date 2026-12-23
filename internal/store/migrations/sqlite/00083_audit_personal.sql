-- +goose Up
-- Personal data of the audit log lives in its own table and can be deleted;
-- the hash chain covers a salted digest of it. Existing entries (chain = 1)
-- are rewritten in the background by store.ConvertAudit; audit_conversion
-- keeps how far it came and the last hash of the old chain.
DROP TRIGGER audit_events_no_update;
DROP INDEX audit_events_actor;
ALTER TABLE audit_events ADD COLUMN chain INTEGER NOT NULL DEFAULT 1;
ALTER TABLE audit_events ADD COLUMN personal TEXT NOT NULL DEFAULT '';
CREATE INDEX audit_events_actor_id ON audit_events(actor_id, seq);

CREATE TABLE audit_personal (
    seq  INTEGER NOT NULL,
    part INTEGER NOT NULL,
    at   INTEGER NOT NULL,
    salt TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    data TEXT NOT NULL DEFAULT '{}',
    PRIMARY KEY (seq, part)
) WITHOUT ROWID;
CREATE INDEX audit_personal_at ON audit_personal(at);

CREATE TABLE audit_conversion (
    id            INTEGER PRIMARY KEY,
    last_seq      INTEGER NOT NULL,
    last_hash     TEXT NOT NULL,
    converted_seq INTEGER NOT NULL DEFAULT 0,
    legacy_prev   TEXT NOT NULL,
    new_prev      TEXT NOT NULL,
    anchor_seq    INTEGER NOT NULL DEFAULT 0,
    finish_seq    INTEGER NOT NULL DEFAULT 0,
    broken_seq    INTEGER NOT NULL DEFAULT 0,
    broken_reason TEXT NOT NULL DEFAULT '',
    erase_values  TEXT NOT NULL DEFAULT ''
);
INSERT INTO audit_conversion (id, last_seq, last_hash, legacy_prev, new_prev)
SELECT 1, seq, hash, '0000000000000000000000000000000000000000000000000000000000000000',
    '0000000000000000000000000000000000000000000000000000000000000000'
FROM audit_events ORDER BY seq DESC LIMIT 1;

-- +goose StatementBegin
CREATE TRIGGER audit_events_no_update BEFORE UPDATE ON audit_events
WHEN NOT (OLD.chain = 1 AND NEW.chain = 2 AND NEW.seq = OLD.seq AND NEW.id = OLD.id AND NEW.at = OLD.at
    AND NEW.action = OLD.action AND NEW.outcome = OLD.outcome AND NEW.actor_id = OLD.actor_id AND NEW.tenant_id = OLD.tenant_id)
BEGIN
    SELECT RAISE(ABORT, 'audit_events is append-only');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER audit_events_no_old BEFORE INSERT ON audit_events
WHEN NEW.chain <> 2
BEGIN
    SELECT RAISE(ABORT, 'audit_events needs a newer release of CON10ER');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER audit_personal_no_update BEFORE UPDATE ON audit_personal
BEGIN
    SELECT RAISE(ABORT, 'audit_personal can only be deleted');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER audit_personal_no_update;
DROP TRIGGER audit_events_no_old;
DROP TRIGGER audit_events_no_update;
DROP TABLE audit_conversion;
DROP TABLE audit_personal;
DROP INDEX audit_events_actor_id;
ALTER TABLE audit_events DROP COLUMN personal;
ALTER TABLE audit_events DROP COLUMN chain;
CREATE INDEX audit_events_actor ON audit_events(actor_name);
-- +goose StatementBegin
CREATE TRIGGER audit_events_no_update BEFORE UPDATE ON audit_events
BEGIN
    SELECT RAISE(ABORT, 'audit_events is append-only');
END;
-- +goose StatementEnd
