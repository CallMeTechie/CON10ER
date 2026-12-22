package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Kinds of identity providers.
const (
	IDPKindOIDC = "oidc"
	IDPKindLDAP = "ldap"
)

// IdentityProvider is an external sign-in source (OIDC or LDAP). Config
// holds the non-secret configuration as JSON, Secrets the sealed JSON object
// of the secret fields and SecretFields their names.
type IdentityProvider struct {
	ID              string
	Name            string
	Kind            string
	Enabled         bool
	Config          string
	Secrets         []byte
	SecretFields    []string
	JITProvisioning bool
	// DefaultRole is the global role of users created on first sign-in;
	// "" means the provider does not create users.
	DefaultRole string
	SortOrder   int
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedBy   string
	UpdatedAt   time.Time
	// TenantID is the CON10ER Cloud tenant the provider belongs to: it only
	// signs in people of that tenant. "" is a provider of the whole server.
	TenantID string
}

const idpColumns = `id, name, kind, enabled, config, secrets, secret_fields, jit_provisioning, default_role, sort_order,
	created_by, created_at, updated_by, updated_at, tenant_id`

func scanIDP(row interface{ Scan(...any) error }) (IdentityProvider, error) {
	var (
		p                IdentityProvider
		fields           string
		role             sql.NullString
		created, updated int64
	)
	err := row.Scan(&p.ID, &p.Name, &p.Kind, &p.Enabled, &p.Config, &p.Secrets, &fields, &p.JITProvisioning, &role, &p.SortOrder,
		&p.CreatedBy, &created, &p.UpdatedBy, &updated, &p.TenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	_ = json.Unmarshal([]byte(fields), &p.SecretFields)
	p.DefaultRole = role.String
	p.CreatedAt, p.UpdatedAt = fromMicros(created), fromMicros(updated)
	return p, nil
}

// CreateIdentityProvider inserts a provider; a name taken in the same area
// (server or tenant) yields ErrConflict.
func (d *DB) CreateIdentityProvider(ctx context.Context, p IdentityProvider) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO identity_providers (`+idpColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		p.ID, p.Name, p.Kind, p.Enabled, p.Config, p.Secrets, jsonList(p.SecretFields), p.JITProvisioning, nullString(p.DefaultRole),
		p.SortOrder, p.CreatedBy, micros(p.CreatedAt), p.UpdatedBy, micros(p.UpdatedAt), p.TenantID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetIdentityProvider returns a provider of the whole server. Providers of
// tenants do not exist for it (GetTenantIdentityProvider).
func (d *DB) GetIdentityProvider(ctx context.Context, id string) (IdentityProvider, error) {
	return d.GetTenantIdentityProvider(ctx, "", id)
}

// GetTenantIdentityProvider returns a provider of the tenant ("" for the
// providers of the whole server); one of another area yields ErrNotFound.
func (d *DB) GetTenantIdentityProvider(ctx context.Context, tenantID, id string) (IdentityProvider, error) {
	return scanIDP(d.QueryRowContext(ctx, d.q(`SELECT `+idpColumns+` FROM identity_providers WHERE id = ? AND tenant_id = ?`), id, tenantID))
}

// GetAnyIdentityProvider returns a provider of the server or of any tenant.
// It serves the sign-in, which then checks the tenant itself.
func (d *DB) GetAnyIdentityProvider(ctx context.Context, id string) (IdentityProvider, error) {
	return scanIDP(d.QueryRowContext(ctx, d.q(`SELECT `+idpColumns+` FROM identity_providers WHERE id = ?`), id))
}

// ListIdentityProviders returns the providers of the whole server ordered
// by sort order and name; those of tenants are left out.
func (d *DB) ListIdentityProviders(ctx context.Context) ([]IdentityProvider, error) {
	return d.ListTenantIdentityProviders(ctx, "")
}

// ListTenantIdentityProviders returns the providers of a tenant ("" for
// those of the whole server, ordered by sort order and name). Those of a
// tenant are ordered by sort order and age: the first one gets the sign-in
// link of the tenant, and a new provider must not take it over by its name.
func (d *DB) ListTenantIdentityProviders(ctx context.Context, tenantID string) ([]IdentityProvider, error) {
	order := `lower(name)`
	if tenantID != "" {
		order = `created_at`
	}
	return d.queryIDPs(ctx, ` WHERE tenant_id = ? ORDER BY sort_order, `+order+`, id`, tenantID)
}

// ListAllIdentityProviders returns the providers of the server and of every tenant.
func (d *DB) ListAllIdentityProviders(ctx context.Context) ([]IdentityProvider, error) {
	return d.queryIDPs(ctx, ` ORDER BY sort_order, lower(name), id`)
}

func (d *DB) queryIDPs(ctx context.Context, tail string, args ...any) ([]IdentityProvider, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+idpColumns+` FROM identity_providers`+tail), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []IdentityProvider{}
	for rows.Next() {
		p, err := scanIDP(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateIdentityProvider writes the mutable fields of p (kind and tenant are fixed).
func (d *DB) UpdateIdentityProvider(ctx context.Context, p IdentityProvider) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE identity_providers SET name = ?, enabled = ?, config = ?, secrets = ?,
		secret_fields = ?, jit_provisioning = ?, default_role = ?, sort_order = ?, updated_by = ?, updated_at = ?
		WHERE id = ? AND tenant_id = ?`),
		p.Name, p.Enabled, p.Config, p.Secrets, jsonList(p.SecretFields), p.JITProvisioning, nullString(p.DefaultRole), p.SortOrder,
		p.UpdatedBy, micros(p.UpdatedAt), p.ID, p.TenantID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteIdentityProvider removes a provider with its identity links and
// group mappings, and the role bindings and group memberships that its group
// sync created (those stored with source). Users created through the
// provider stay.
func (d *DB) DeleteIdentityProvider(ctx context.Context, id, source string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if source != "" {
			if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM role_bindings WHERE source = ?`), source); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM user_group_members WHERE source = ?`), source); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, d.q(`DELETE FROM identity_providers WHERE id = ?`), id)
		if err != nil {
			return err
		}
		return mustAffect(res)
	})
}

// UserIdentity links a local user to an account at an identity provider.
// ExternalID is "<issuer>|<subject>" for OIDC and the DN for LDAP.
type UserIdentity struct {
	ID          string
	UserID      string
	ProviderID  string
	ExternalID  string
	Username    string
	Email       string
	CreatedAt   time.Time
	LastLoginAt *time.Time
}

const identityColumns = `id, user_id, provider_id, external_id, username, email, created_at, last_login_at`

func scanIdentity(row interface{ Scan(...any) error }) (UserIdentity, error) {
	var (
		i       UserIdentity
		created int64
		last    sql.NullInt64
	)
	err := row.Scan(&i.ID, &i.UserID, &i.ProviderID, &i.ExternalID, &i.Username, &i.Email, &created, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return i, ErrNotFound
	}
	if err != nil {
		return i, err
	}
	i.CreatedAt, i.LastLoginAt = fromMicros(created), fromNullMicros(last)
	return i, nil
}

func (d *DB) createIdentity(ctx context.Context, x querier, i UserIdentity) error {
	_, err := x.ExecContext(ctx, d.q(`INSERT INTO user_identities (`+identityColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		i.ID, i.UserID, i.ProviderID, i.ExternalID, i.Username, i.Email, micros(i.CreatedAt), nullMicros(i.LastLoginAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "foreign key") {
		return ErrNotFound
	}
	return err
}

// CreateIdentity links an existing user; an already linked external
// account yields ErrConflict, an unknown user or provider ErrNotFound.
func (d *DB) CreateIdentity(ctx context.Context, i UserIdentity) error {
	return d.createIdentity(ctx, d.DB, i)
}

// CreateExternalUser creates a user together with its first identity link.
// A taken username or an already linked account yields ErrConflict.
func (d *DB) CreateExternalUser(ctx context.Context, u User, i UserIdentity) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if err := d.createUser(ctx, tx, u); err != nil {
			return err
		}
		return d.createIdentity(ctx, tx, i)
	})
}

// GetIdentityByExternal returns the link of an external account.
func (d *DB) GetIdentityByExternal(ctx context.Context, providerID, externalID string) (UserIdentity, error) {
	return scanIdentity(d.QueryRowContext(ctx, d.q(`SELECT `+identityColumns+` FROM user_identities
		WHERE provider_id = ? AND external_id = ?`), providerID, externalID))
}

// GetIdentityByUsername returns a link of the provider whose reported
// username matches (case-insensitive). It serves the lockout of directory
// sign-ins before the directory is asked, never for linking.
func (d *DB) GetIdentityByUsername(ctx context.Context, providerID, username string) (UserIdentity, error) {
	return scanIdentity(d.QueryRowContext(ctx, d.q(`SELECT `+identityColumns+` FROM user_identities
		WHERE provider_id = ? AND lower(username) = ? ORDER BY created_at, id LIMIT 1`), providerID, strings.ToLower(username)))
}

// ListIdentities returns the identity links of a user, or of all users for
// userID "", oldest first.
func (d *DB) ListIdentities(ctx context.Context, userID string) ([]UserIdentity, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+identityColumns+` FROM user_identities
		WHERE user_id = ? OR ? = '' ORDER BY created_at, id`), userID, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []UserIdentity{}
	for rows.Next() {
		i, err := scanIdentity(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// TouchIdentity records a sign-in through the link and refreshes the
// reported username and e-mail address.
func (d *DB) TouchIdentity(ctx context.Context, id, username, email string, at time.Time) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE user_identities SET username = ?, email = ?, last_login_at = ? WHERE id = ?`),
		username, email, micros(at), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteIdentity removes a link of a user.
func (d *DB) DeleteIdentity(ctx context.Context, userID, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM user_identities WHERE id = ? AND user_id = ?`), id, userID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// GroupMapping maps an external group (exact name or glob) of a provider to
// a role (global or for EnvironmentID) and/or a local group (LocalGroup is
// the group ID). Empty strings mean "none".
type GroupMapping struct {
	ID            string
	ProviderID    string
	ExternalGroup string
	IgnoreCase    bool
	Role          string
	EnvironmentID string
	LocalGroup    string
	CreatedAt     time.Time
}

const mappingColumns = `id, provider_id, external_group, ignore_case, role, environment_id, local_group, created_at`

// ListGroupMappings returns the mappings of a provider, or of all providers
// for providerID "", in the order they were saved.
func (d *DB) ListGroupMappings(ctx context.Context, providerID string) ([]GroupMapping, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+mappingColumns+` FROM group_mappings
		WHERE provider_id = ? OR ? = '' ORDER BY provider_id, created_at, id`), providerID, providerID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []GroupMapping{}
	for rows.Next() {
		var (
			m       GroupMapping
			created int64
		)
		if err := rows.Scan(&m.ID, &m.ProviderID, &m.ExternalGroup, &m.IgnoreCase, &m.Role, &m.EnvironmentID, &m.LocalGroup, &created); err != nil {
			return nil, err
		}
		m.CreatedAt = fromMicros(created)
		out = append(out, m)
	}
	return out, rows.Err()
}

// ReplaceGroupMappings replaces all mappings of a provider. CreatedAt of the
// new mappings should increase in list order to keep it.
func (d *DB) ReplaceGroupMappings(ctx context.Context, providerID string, list []GroupMapping) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM group_mappings WHERE provider_id = ?`), providerID); err != nil {
			return err
		}
		for _, m := range list {
			_, err := tx.ExecContext(ctx, d.q(`INSERT INTO group_mappings (`+mappingColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
				m.ID, providerID, m.ExternalGroup, m.IgnoreCase, m.Role, m.EnvironmentID, m.LocalGroup, micros(m.CreatedAt))
			if err != nil {
				if strings.Contains(strings.ToLower(err.Error()), "foreign key") {
					return ErrNotFound
				}
				return err
			}
		}
		return nil
	})
}

// Membership is a group membership of a user with its source.
type Membership struct {
	GroupID string
	Source  string
}

// UserMemberships returns the group memberships of a user.
func (d *DB) UserMemberships(ctx context.Context, userID string) ([]Membership, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT group_id, source FROM user_group_members WHERE user_id = ? ORDER BY group_id`), userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Membership{}
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.GroupID, &m.Source); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SyncChanges are the changes of one group sync for a user. Added bindings
// and memberships are stored with Source; removals only affect items that
// carry Source, so manual assignments survive.
type SyncChanges struct {
	Source         string
	AddBindings    []RoleBinding // ID, Role, EnvironmentID, CreatedAt and CreatedBy are used
	RemoveBindings []RoleBinding // Role and EnvironmentID are used
	AddGroups      []string
	RemoveGroups   []string
	At             time.Time
}

// ApplySync applies group sync changes for a user in one transaction.
// Bindings or memberships that exist already (with any source) are kept.
func (d *DB) ApplySync(ctx context.Context, userID string, c SyncChanges) error {
	if c.Source == "" || c.Source == SourceLocal {
		return errors.New("store: sync needs an external source")
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		for _, b := range c.RemoveBindings {
			if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM role_bindings WHERE subject_type = ? AND subject_id = ?
				AND role = ? AND environment_id = ? AND source = ?`), SubjectUser, userID, b.Role, b.EnvironmentID, c.Source); err != nil {
				return err
			}
		}
		for _, g := range c.RemoveGroups {
			if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM user_group_members WHERE group_id = ? AND user_id = ? AND source = ?`),
				g, userID, c.Source); err != nil {
				return err
			}
		}
		for _, b := range c.AddBindings {
			b.SubjectType, b.SubjectID, b.Source = SubjectUser, userID, c.Source
			// Check first: a failed INSERT would abort a Postgres transaction.
			var n int
			if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM role_bindings WHERE subject_type = ? AND subject_id = ?
				AND role = ? AND environment_id = ?`), b.SubjectType, userID, b.Role, b.EnvironmentID).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				continue
			}
			if err := d.createBinding(ctx, tx, b); err != nil {
				return err
			}
		}
		for _, g := range c.AddGroups {
			var n int
			if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM user_group_members WHERE group_id = ? AND user_id = ?`),
				g, userID).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO user_group_members (group_id, user_id, added_at, source) VALUES (?, ?, ?, ?)`),
				g, userID, micros(c.At), c.Source); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetSetting returns the value of a server setting or ErrNotFound.
func (d *DB) GetSetting(ctx context.Context, key string) (string, error) {
	var v string
	err := d.QueryRowContext(ctx, d.q(`SELECT value FROM settings WHERE key = ?`), key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return v, err
}

// SetSetting stores the value of a server setting.
func (d *DB) SetSetting(ctx context.Context, key, value string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM settings WHERE key = ?`), key); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO settings (key, value) VALUES (?, ?)`), key, value)
		return err
	})
}

// DeleteSetting removes a server setting (no error when it is not set).
func (d *DB) DeleteSetting(ctx context.Context, key string) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM settings WHERE key = ?`), key)
	return err
}
