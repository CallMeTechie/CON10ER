package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// CloudRepo is the repository of one customer of CON10ER Cloud in a backup
// target of the operator. It outlives the customer until a cleanup has
// removed the backups.
type CloudRepo struct {
	TenantID     string
	RepositoryID string
	// Password is sealed.
	Password      []byte
	CreatedAt     time.Time
	InitializedAt *time.Time
}

// AddCloudRepo records a repository; one that is there already stays.
func (d *DB) AddCloudRepo(ctx context.Context, r CloudRepo) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO cloud_repos (tenant_id, repository_id, password, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (tenant_id, repository_id) DO NOTHING`), r.TenantID, r.RepositoryID, r.Password, micros(r.CreatedAt))
	return err
}

// GetCloudRepo returns the repository of a customer in a target.
func (d *DB) GetCloudRepo(ctx context.Context, tenantID, repositoryID string) (CloudRepo, error) {
	r := CloudRepo{TenantID: tenantID, RepositoryID: repositoryID}
	var (
		at   int64
		made sql.NullInt64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT password, created_at, initialized_at FROM cloud_repos WHERE tenant_id = ? AND repository_id = ?`),
		tenantID, repositoryID).Scan(&r.Password, &at, &made)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.CreatedAt = fromMicros(at)
	if made.Valid {
		t := fromMicros(made.Int64)
		r.InitializedAt = &t
	}
	return r, err
}

// MarkCloudRepoInitialized records that the repository exists in the target.
func (d *DB) MarkCloudRepoInitialized(ctx context.Context, tenantID, repositoryID string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE cloud_repos SET initialized_at = ? WHERE tenant_id = ? AND repository_id = ?`),
		micros(at), tenantID, repositoryID)
	return err
}

// DeleteCloudRepo forgets a repository and its password for good.
func (d *DB) DeleteCloudRepo(ctx context.Context, tenantID, repositoryID string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM cloud_repos WHERE tenant_id = ? AND repository_id = ?`), tenantID, repositoryID)
	return err
}
