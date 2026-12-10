-- +goose Up
-- Backup expansion (M15): SFTP targets pin the SSH host key in the
-- repository config; when a connection reports a different key, the key
-- seen is kept here until the user confirms or rejects it. The usage of a
-- target (bytes used, total/quota and free where the backend reports them)
-- is refreshed by a job and cached here, so pages never wait for restic.
ALTER TABLE backup_repositories ADD COLUMN host_key_seen TEXT NOT NULL DEFAULT '';
ALTER TABLE backup_repositories ADD COLUMN host_key_changed_at INTEGER;
ALTER TABLE backup_repositories ADD COLUMN usage_used INTEGER;
ALTER TABLE backup_repositories ADD COLUMN usage_total INTEGER;
ALTER TABLE backup_repositories ADD COLUMN usage_free INTEGER;
ALTER TABLE backup_repositories ADD COLUMN usage_repo_size INTEGER;
ALTER TABLE backup_repositories ADD COLUMN usage_refreshed_at INTEGER;
ALTER TABLE backup_repositories ADD COLUMN usage_error TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE backup_repositories DROP COLUMN usage_error;
ALTER TABLE backup_repositories DROP COLUMN usage_refreshed_at;
ALTER TABLE backup_repositories DROP COLUMN usage_repo_size;
ALTER TABLE backup_repositories DROP COLUMN usage_free;
ALTER TABLE backup_repositories DROP COLUMN usage_total;
ALTER TABLE backup_repositories DROP COLUMN usage_used;
ALTER TABLE backup_repositories DROP COLUMN host_key_changed_at;
ALTER TABLE backup_repositories DROP COLUMN host_key_seen;
