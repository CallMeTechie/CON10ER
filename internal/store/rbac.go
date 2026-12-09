package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// RoleDef is a role with its permissions.
type RoleDef struct {
	Name        string
	Description string
	Builtin     bool
	RequireMFA  bool
	Permissions []string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Group is a local user group.
type Group struct {
	ID          string
	Name        string
	Description string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// GroupMember is a member of a group.
type GroupMember struct {
	UserID      string
	Username    string
	DisplayName string
	Kind        string
	AddedAt     time.Time
	// Source is SourceLocal or "external:<provider id>" (group sync).
	Source string
}

// SourceLocal marks bindings and memberships created by administrators.
// Group sync stores its items as "external:<provider id>".
const SourceLocal = "local"

// Binding subjects.
const (
	SubjectUser  = "user"
	SubjectGroup = "group"
)

// RoleBinding grants a role to a user or group, globally (EnvironmentID "")
// or for one environment.
type RoleBinding struct {
	ID            string
	SubjectType   string
	SubjectID     string
	Role          string
	EnvironmentID string
	CreatedAt     time.Time
	CreatedBy     string
	// Source is SourceLocal or "external:<provider id>" (group sync).
	Source string
}

// ListRoles returns all roles with their permissions, ordered by name.
func (d *DB) ListRoles(ctx context.Context) ([]RoleDef, error) {
	rows, err := d.QueryContext(ctx, `SELECT name, description, builtin, require_mfa, created_at, updated_at FROM roles ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var out []RoleDef
	idx := map[string]int{}
	for rows.Next() {
		var (
			r                RoleDef
			created, updated int64
		)
		if err := rows.Scan(&r.Name, &r.Description, &r.Builtin, &r.RequireMFA, &created, &updated); err != nil {
			_ = rows.Close()
			return nil, err
		}
		r.CreatedAt, r.UpdatedAt = fromMicros(created), fromMicros(updated)
		r.Permissions = []string{}
		idx[r.Name] = len(out)
		out = append(out, r)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	prow, err := d.QueryContext(ctx, `SELECT role, permission FROM role_permissions ORDER BY role, permission`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = prow.Close() }()
	for prow.Next() {
		var role, perm string
		if err := prow.Scan(&role, &perm); err != nil {
			return nil, err
		}
		if i, ok := idx[role]; ok {
			out[i].Permissions = append(out[i].Permissions, perm)
		}
	}
	return out, prow.Err()
}

// GetRole returns one role.
func (d *DB) GetRole(ctx context.Context, name string) (RoleDef, error) {
	roles, err := d.ListRoles(ctx)
	if err != nil {
		return RoleDef{}, err
	}
	i := slices.IndexFunc(roles, func(r RoleDef) bool { return r.Name == name })
	if i < 0 {
		return RoleDef{}, ErrNotFound
	}
	return roles[i], nil
}

// CreateRole inserts a role with its permissions.
func (d *DB) CreateRole(ctx context.Context, r RoleDef) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO roles (name, description, builtin, require_mfa, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)`), r.Name, r.Description, r.Builtin, r.RequireMFA, micros(r.CreatedAt), micros(r.UpdatedAt))
		if isUniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		return d.setRolePermissions(ctx, tx, r.Name, r.Permissions)
	})
}

// UpdateRole writes description, MFA flag and permissions of a role.
func (d *DB) UpdateRole(ctx context.Context, r RoleDef) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, d.q(`UPDATE roles SET description = ?, require_mfa = ?, updated_at = ? WHERE name = ?`),
			r.Description, r.RequireMFA, micros(r.UpdatedAt), r.Name)
		if err != nil {
			return err
		}
		if err := mustAffect(res); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM role_permissions WHERE role = ?`), r.Name); err != nil {
			return err
		}
		return d.setRolePermissions(ctx, tx, r.Name, r.Permissions)
	})
}

func (d *DB) setRolePermissions(ctx context.Context, tx *sql.Tx, role string, perms []string) error {
	seen := map[string]bool{}
	for _, p := range perms {
		if seen[p] {
			continue
		}
		seen[p] = true
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO role_permissions (role, permission) VALUES (?, ?)`), role, p); err != nil {
			return err
		}
	}
	return nil
}

// ErrInUse is returned when a row is still referenced.
var ErrInUse = errors.New("still in use")

// DeleteRole removes a role that no user, binding, group mapping or
// identity provider (default role) uses.
func (d *DB) DeleteRole(ctx context.Context, name string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT (SELECT COUNT(*) FROM users WHERE role = ?) +
			(SELECT COUNT(*) FROM role_bindings WHERE role = ?) +
			(SELECT COUNT(*) FROM group_mappings WHERE role = ?) +
			(SELECT COUNT(*) FROM identity_providers WHERE default_role = ?)`), name, name, name, name).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrInUse
		}
		res, err := tx.ExecContext(ctx, d.q(`DELETE FROM roles WHERE name = ?`), name)
		if err != nil {
			return err
		}
		return mustAffect(res)
	})
}

// ListGroups returns all groups ordered by name.
func (d *DB) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := d.QueryContext(ctx, `SELECT id, name, description, created_at, updated_at FROM user_groups ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Group
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func scanGroup(row interface{ Scan(...any) error }) (Group, error) {
	var (
		g                Group
		created, updated int64
	)
	err := row.Scan(&g.ID, &g.Name, &g.Description, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Group{}, ErrNotFound
	}
	if err != nil {
		return Group{}, err
	}
	g.CreatedAt, g.UpdatedAt = fromMicros(created), fromMicros(updated)
	return g, nil
}

// GetGroup returns one group.
func (d *DB) GetGroup(ctx context.Context, id string) (Group, error) {
	return scanGroup(d.QueryRowContext(ctx, d.q(`SELECT id, name, description, created_at, updated_at FROM user_groups WHERE id = ?`), id))
}

// CreateGroup inserts a group.
func (d *DB) CreateGroup(ctx context.Context, g Group) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO user_groups (id, name, description, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`),
		g.ID, g.Name, g.Description, micros(g.CreatedAt), micros(g.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateGroup writes name and description.
func (d *DB) UpdateGroup(ctx context.Context, g Group) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE user_groups SET name = ?, description = ?, updated_at = ? WHERE id = ?`),
		g.Name, g.Description, micros(g.UpdatedAt), g.ID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteGroup removes a group, its memberships and its bindings, and drops
// it from group mappings.
func (d *DB) DeleteGroup(ctx context.Context, id string) error {
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM role_bindings WHERE subject_type = ? AND subject_id = ?`), SubjectGroup, id); err != nil {
			return err
		}
		// Mappings lose the group; those that only pointed to it go away.
		if _, err := tx.ExecContext(ctx, d.q(`UPDATE group_mappings SET local_group = '' WHERE local_group = ?`), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM group_mappings WHERE role = '' AND local_group = ''`); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, d.q(`DELETE FROM user_groups WHERE id = ?`), id)
		if err != nil {
			return err
		}
		return mustAffect(res)
	})
}

// ListGroupMembers returns the members of a group ordered by username.
func (d *DB) ListGroupMembers(ctx context.Context, groupID string) ([]GroupMember, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT u.id, u.username, u.display_name, u.kind, m.added_at, m.source
		FROM user_group_members m JOIN users u ON u.id = m.user_id WHERE m.group_id = ? ORDER BY lower(u.username)`), groupID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []GroupMember{}
	for rows.Next() {
		var (
			m     GroupMember
			added int64
		)
		if err := rows.Scan(&m.UserID, &m.Username, &m.DisplayName, &m.Kind, &added, &m.Source); err != nil {
			return nil, err
		}
		m.AddedAt = fromMicros(added)
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListUserGroups returns the groups a user belongs to.
func (d *DB) ListUserGroups(ctx context.Context, userID string) ([]Group, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT g.id, g.name, g.description, g.created_at, g.updated_at
		FROM user_groups g JOIN user_group_members m ON m.group_id = g.id WHERE m.user_id = ? ORDER BY lower(g.name)`), userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Group
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// AddGroupMember adds a user to a group; adding an existing member is a no-op.
func (d *DB) AddGroupMember(ctx context.Context, groupID, userID string, at time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO user_group_members (group_id, user_id, added_at) VALUES (?, ?, ?)`),
		groupID, userID, micros(at))
	if isUniqueViolation(err) {
		return nil
	}
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "foreign key") {
		return ErrNotFound
	}
	return err
}

// RemoveGroupMember removes a user from a group.
func (d *DB) RemoveGroupMember(ctx context.Context, groupID, userID string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM user_group_members WHERE group_id = ? AND user_id = ?`), groupID, userID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

const bindingColumns = `id, subject_type, subject_id, role, environment_id, created_at, created_by, source`

func scanBinding(row interface{ Scan(...any) error }) (RoleBinding, error) {
	var (
		b       RoleBinding
		created int64
	)
	err := row.Scan(&b.ID, &b.SubjectType, &b.SubjectID, &b.Role, &b.EnvironmentID, &created, &b.CreatedBy, &b.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return RoleBinding{}, ErrNotFound
	}
	if err != nil {
		return RoleBinding{}, err
	}
	b.CreatedAt = fromMicros(created)
	return b, nil
}

func (d *DB) queryBindings(ctx context.Context, query string, args ...any) ([]RoleBinding, error) {
	rows, err := d.QueryContext(ctx, d.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []RoleBinding{}
	for rows.Next() {
		b, err := scanBinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BindingFilter narrows ListBindings; empty fields match everything.
type BindingFilter struct {
	SubjectType   string
	SubjectID     string
	EnvironmentID string
	Role          string
}

// ListBindings returns bindings matching f, oldest first.
func (d *DB) ListBindings(ctx context.Context, f BindingFilter) ([]RoleBinding, error) {
	q := `SELECT ` + bindingColumns + ` FROM role_bindings WHERE 1 = 1`
	var args []any
	for _, c := range []struct{ col, v string }{{"subject_type", f.SubjectType}, {"subject_id", f.SubjectID},
		{"environment_id", f.EnvironmentID}, {"role", f.Role}} {
		if c.v != "" {
			q += ` AND ` + c.col + ` = ?`
			args = append(args, c.v)
		}
	}
	return d.queryBindings(ctx, q+` ORDER BY created_at, id`, args...)
}

// BindingsForUser returns the bindings of a user and of the groups the user belongs to.
func (d *DB) BindingsForUser(ctx context.Context, userID string) ([]RoleBinding, error) {
	return d.queryBindings(ctx, `SELECT `+bindingColumns+` FROM role_bindings
		WHERE (subject_type = ? AND subject_id = ?)
		   OR (subject_type = ? AND subject_id IN (SELECT group_id FROM user_group_members WHERE user_id = ?))
		ORDER BY created_at, id`, SubjectUser, userID, SubjectGroup, userID)
}

// GetBinding returns one binding.
func (d *DB) GetBinding(ctx context.Context, id string) (RoleBinding, error) {
	return scanBinding(d.QueryRowContext(ctx, d.q(`SELECT `+bindingColumns+` FROM role_bindings WHERE id = ?`), id))
}

// CreateBinding inserts a binding; an identical binding yields ErrConflict.
func (d *DB) CreateBinding(ctx context.Context, b RoleBinding) error {
	return d.createBinding(ctx, d.DB, b)
}

func (d *DB) createBinding(ctx context.Context, x querier, b RoleBinding) error {
	if b.Source == "" {
		b.Source = SourceLocal
	}
	_, err := x.ExecContext(ctx, d.q(`INSERT INTO role_bindings (`+bindingColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		b.ID, b.SubjectType, b.SubjectID, b.Role, b.EnvironmentID, micros(b.CreatedAt), b.CreatedBy, b.Source)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// DeleteBinding removes a binding.
func (d *DB) DeleteBinding(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM role_bindings WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}
