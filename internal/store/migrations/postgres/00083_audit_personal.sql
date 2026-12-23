-- +goose Up
-- Personal data of the audit log lives in its own table and can be deleted;
-- the hash chain covers a salted digest of it. Existing entries (chain = 1)
-- are rewritten in the background by store.ConvertAudit; audit_conversion
-- keeps how far it came and the last hash of the old chain.
DROP TRIGGER audit_events_no_change ON audit_events;
DROP INDEX audit_events_actor;
ALTER TABLE audit_events ADD COLUMN chain SMALLINT NOT NULL DEFAULT 1;
ALTER TABLE audit_events ADD COLUMN personal TEXT NOT NULL DEFAULT '';
CREATE INDEX audit_events_actor_id ON audit_events(actor_id, seq);

CREATE TABLE audit_personal (
    seq  BIGINT NOT NULL,
    part SMALLINT NOT NULL,
    at   BIGINT NOT NULL,
    salt TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    data TEXT NOT NULL DEFAULT '{}',
    PRIMARY KEY (seq, part)
);
CREATE INDEX audit_personal_at ON audit_personal(at);

CREATE TABLE audit_conversion (
    id            INTEGER PRIMARY KEY,
    last_seq      BIGINT NOT NULL,
    last_hash     TEXT NOT NULL,
    converted_seq BIGINT NOT NULL DEFAULT 0,
    legacy_prev   TEXT NOT NULL,
    new_prev      TEXT NOT NULL,
    anchor_seq    BIGINT NOT NULL DEFAULT 0,
    finish_seq    BIGINT NOT NULL DEFAULT 0,
    broken_seq    BIGINT NOT NULL DEFAULT 0,
    broken_reason TEXT NOT NULL DEFAULT '',
    erase_values  TEXT NOT NULL DEFAULT ''
);
INSERT INTO audit_conversion (id, last_seq, last_hash, legacy_prev, new_prev)
SELECT 1, seq, hash, '0000000000000000000000000000000000000000000000000000000000000000',
    '0000000000000000000000000000000000000000000000000000000000000000'
FROM audit_events ORDER BY seq DESC LIMIT 1;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION audit_events_append_only() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.chain <> 2 THEN
            RAISE EXCEPTION 'audit_events needs a newer release of CON10ER';
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF OLD.chain = 1 AND NEW.chain = 2 AND NEW.seq = OLD.seq AND NEW.id = OLD.id AND NEW.at = OLD.at
            AND NEW.action = OLD.action AND NEW.outcome = OLD.outcome AND NEW.actor_id = OLD.actor_id AND NEW.tenant_id = OLD.tenant_id THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION 'audit_events is append-only';
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd
CREATE TRIGGER audit_events_no_change BEFORE INSERT OR UPDATE OR DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_append_only();
-- +goose StatementBegin
CREATE FUNCTION audit_personal_no_update() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit_personal can only be deleted';
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd
CREATE TRIGGER audit_personal_no_update BEFORE UPDATE ON audit_personal
    FOR EACH ROW EXECUTE FUNCTION audit_personal_no_update();

-- +goose Down
DROP TRIGGER audit_events_no_change ON audit_events;
DROP TABLE audit_conversion;
DROP TABLE audit_personal;
DROP FUNCTION audit_personal_no_update();
DROP INDEX audit_events_actor_id;
ALTER TABLE audit_events DROP COLUMN personal;
ALTER TABLE audit_events DROP COLUMN chain;
CREATE INDEX audit_events_actor ON audit_events(actor_name);
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION audit_events_append_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is append-only';
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd
CREATE TRIGGER audit_events_no_change BEFORE UPDATE OR DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_append_only();
