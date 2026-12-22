package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// AppCatalogSource is a catalog of app templates from Git (M33). Files is
// the JSON of the last fetched catalog files.
type AppCatalogSource struct {
	ID           string
	TenantID     string
	Name         string
	URL          string
	Ref          string
	Path         string
	CredentialID string
	PublicKey    string
	Enabled      bool
	Files        string
	CommitID     string
	FetchedAt    *time.Time
	Signature    string
	KeyID        string
	LastError    string
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedBy    string
	UpdatedAt    time.Time
}

const appSourceColumns = `id, tenant_id, name, url, ref, path, credential_id, public_key, enabled, files, commit_id, fetched_at, signature,
	key_id, last_error, created_by, created_at, updated_by, updated_at`

func scanAppSource(row interface{ Scan(...any) error }) (AppCatalogSource, error) {
	var (
		s                AppCatalogSource
		cred             sql.NullString
		fetched          sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&s.ID, &s.TenantID, &s.Name, &s.URL, &s.Ref, &s.Path, &cred, &s.PublicKey, &s.Enabled, &s.Files, &s.CommitID, &fetched,
		&s.Signature, &s.KeyID, &s.LastError, &s.CreatedBy, &created, &s.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	s.CredentialID = cred.String
	s.FetchedAt, s.CreatedAt, s.UpdatedAt = fromNullMicros(fetched), fromMicros(created), fromMicros(updated)
	return s, nil
}

// CreateAppCatalogSource inserts a source into the tenant of ctx.
func (d *DB) CreateAppCatalogSource(ctx context.Context, s AppCatalogSource) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO app_catalog_sources (`+appSourceColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		s.ID, tenantOf(ctx), s.Name, s.URL, s.Ref, s.Path, nullString(s.CredentialID), s.PublicKey, s.Enabled, s.Files, s.CommitID,
		nullMicros(s.FetchedAt), s.Signature, s.KeyID, s.LastError, s.CreatedBy, micros(s.CreatedAt), s.UpdatedBy, micros(s.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetAppCatalogSource returns one source of the tenant of ctx.
func (d *DB) GetAppCatalogSource(ctx context.Context, id string) (AppCatalogSource, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanAppSource(d.QueryRowContext(ctx, d.q(`SELECT `+appSourceColumns+` FROM app_catalog_sources WHERE id = ?`+cond),
		append([]any{id}, args...)...))
}

// ListAppCatalogSources returns the sources of the tenant of ctx (all
// tenants when ctx is unscoped) by name.
func (d *DB) ListAppCatalogSources(ctx context.Context) ([]AppCatalogSource, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+appSourceColumns+` FROM app_catalog_sources WHERE 1 = 1`+cond+` ORDER BY name`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AppCatalogSource
	for rows.Next() {
		s, err := scanAppSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpdateAppCatalogSource replaces the settings of a source.
func (d *DB) UpdateAppCatalogSource(ctx context.Context, s AppCatalogSource) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`UPDATE app_catalog_sources SET name = ?, url = ?, ref = ?, path = ?, credential_id = ?,
		public_key = ?, enabled = ?, updated_by = ?, updated_at = ? WHERE id = ?`+cond),
		append([]any{s.Name, s.URL, s.Ref, s.Path, nullString(s.CredentialID), s.PublicKey, s.Enabled, s.UpdatedBy, micros(s.UpdatedAt), s.ID},
			args...)...)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// RecordAppCatalogFetch stores the result of a refresh. A failed refresh
// keeps the files of the last good one (files empty) and records the error
// (and an invalid signature).
func (d *DB) RecordAppCatalogFetch(ctx context.Context, id string, s AppCatalogSource) error {
	if s.LastError != "" && s.Files == "" {
		_, err := d.ExecContext(ctx, d.q(`UPDATE app_catalog_sources SET last_error = ?, fetched_at = ?,
			signature = COALESCE(NULLIF(?, ''), signature) WHERE id = ?`), s.LastError, nullMicros(s.FetchedAt), s.Signature, id)
		return err
	}
	_, err := d.ExecContext(ctx, d.q(`UPDATE app_catalog_sources SET files = ?, commit_id = ?, fetched_at = ?, signature = ?, key_id = ?,
		last_error = ? WHERE id = ?`), s.Files, s.CommitID, nullMicros(s.FetchedAt), s.Signature, s.KeyID, s.LastError, id)
	return err
}

// DeleteAppCatalogSource removes a source of the tenant of ctx.
func (d *DB) DeleteAppCatalogSource(ctx context.Context, id string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM app_catalog_sources WHERE id = ?`+cond), append([]any{id}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// AppInstall records that a stack was installed from a template.
type AppInstall struct {
	StackID         string
	SourceID        string
	AppID           string
	TemplateVersion int
	AppVersion      string
	Params          string
	ComposeHash     string
	Domain          string
	InstalledBy     string
	InstalledAt     time.Time
	UpdatedBy       string
	UpdatedAt       time.Time
	// Setup says whether the first visitor could take the app over (AppSetup…);
	// SetupAt is when that last changed.
	Setup   string
	SetupAt time.Time
}

// States of an app whose first setup is open to whoever comes first.
const (
	// AppSetupPending keeps every web address of the app behind the route
	// login until its owner decides.
	AppSetupPending = "pending"
	// AppSetupKept: the owner has set up the app and keeps the login.
	AppSetupKept = "kept"
	// AppSetupOpen: the owner has set up the app and opened it.
	AppSetupOpen = "open"
)

const appInstallColumns = `stack_id, source_id, app_id, template_version, app_version, params, compose_hash, domain,
	installed_by, installed_at, updated_by, updated_at, setup_state, setup_at`

func scanAppInstall(row interface{ Scan(...any) error }) (AppInstall, error) {
	var (
		a                         AppInstall
		installed, updated, setup int64
	)
	err := row.Scan(&a.StackID, &a.SourceID, &a.AppID, &a.TemplateVersion, &a.AppVersion, &a.Params, &a.ComposeHash,
		&a.Domain, &a.InstalledBy, &installed, &a.UpdatedBy, &updated, &a.Setup, &setup)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.InstalledAt, a.UpdatedAt = fromMicros(installed), fromMicros(updated)
	if setup != 0 {
		a.SetupAt = fromMicros(setup)
	}
	return a, err
}

// PutAppInstall inserts or replaces the record of a stack.
func (d *DB) PutAppInstall(ctx context.Context, a AppInstall) error {
	var setupAt int64
	if !a.SetupAt.IsZero() {
		setupAt = micros(a.SetupAt)
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM app_installs WHERE stack_id = ?`), a.StackID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO app_installs (`+appInstallColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			a.StackID, a.SourceID, a.AppID, a.TemplateVersion, a.AppVersion, a.Params, a.ComposeHash, a.Domain, a.InstalledBy,
			micros(a.InstalledAt), a.UpdatedBy, micros(a.UpdatedAt), a.Setup, setupAt)
		return err
	})
}

// appInstallTenant limits app_installs to the stacks of the tenant of ctx.
func appInstallTenant(ctx context.Context) (string, []any) {
	if id, ok := TenantFrom(ctx); ok {
		return ` AND stack_id IN (SELECT id FROM stacks WHERE tenant_id = ?)`, []any{id}
	}
	return "", nil
}

// GetAppInstall returns the record of a stack.
func (d *DB) GetAppInstall(ctx context.Context, stackID string) (AppInstall, error) {
	cond, args := appInstallTenant(ctx)
	return scanAppInstall(d.QueryRowContext(ctx, d.q(`SELECT `+appInstallColumns+` FROM app_installs WHERE stack_id = ?`+cond),
		append([]any{stackID}, args...)...))
}

// ListAppInstalls returns the records of the tenant of ctx.
func (d *DB) ListAppInstalls(ctx context.Context) ([]AppInstall, error) {
	cond, args := appInstallTenant(ctx)
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+appInstallColumns+` FROM app_installs WHERE 1 = 1`+cond+` ORDER BY installed_at`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AppInstall
	for rows.Next() {
		a, err := scanAppInstall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAppSetup changes the setup state of an app and, in the same
// transaction, the route login of its HTTP routes and of its saved domain
// decision: the address is never open while the state says otherwise.
func (d *DB) SetAppSetup(ctx context.Context, stackID, state string, login bool, routeIDs []string, choices *string, at time.Time) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, d.q(`UPDATE app_installs SET setup_state = ?, setup_at = ? WHERE stack_id = ?`), state, micros(at), stackID)
		if err != nil {
			return err
		}
		if err := mustAffect(res); err != nil {
			return err
		}
		for _, id := range routeIDs {
			if _, err := tx.ExecContext(ctx, d.q(`UPDATE proxy_routes SET route_login = ?, updated_at = ?, sync_status = 'pending' WHERE id = ?`), login, micros(at), id); err != nil {
				return err
			}
		}
		if choices != nil {
			_, err = tx.ExecContext(ctx, d.q(`UPDATE stack_domains SET choices = ? WHERE stack_id = ?`), *choices, stackID)
		}
		return err
	})
}
