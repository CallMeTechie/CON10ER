package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// StackGroup groups stacks and unmanaged Compose projects of a tenant for
// display (0.8.1), e.g. "CON10ER-Plattform". It changes nothing on the
// stacks themselves. Members may sit on several hosts of the tenant.
type StackGroup struct {
	ID        string
	TenantID  string
	Name      string
	CreatedBy string
	CreatedAt time.Time
	Members   []StackGroupMember
}

// StackGroupMember is a Compose project on a host that belongs to a group.
// Projects are stored by name, so a managed stack and the unmanaged project
// it was adopted from share their group.
type StackGroupMember struct {
	EnvironmentID string
	Project       string
	GroupID       string
	CreatedBy     string
	CreatedAt     time.Time
}

// StackGroupKey is the case-insensitive key of a group name.
func StackGroupKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// ListStackGroups returns the groups (of the scoped tenant) with their
// members, ordered by name. Members on hosts that moved to another tenant
// are left out.
func (d *DB) ListStackGroups(ctx context.Context) ([]StackGroup, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT id, tenant_id, name, created_by, created_at FROM stack_groups WHERE 1 = 1`+cond+
		` ORDER BY name_key`), args...)
	if err != nil {
		return nil, err
	}
	var out []StackGroup
	idx := map[string]int{}
	for rows.Next() {
		var (
			g  StackGroup
			at int64
		)
		if err := rows.Scan(&g.ID, &g.TenantID, &g.Name, &g.CreatedBy, &at); err != nil {
			_ = rows.Close()
			return nil, err
		}
		g.CreatedAt = fromMicros(at)
		idx[g.ID] = len(out)
		out = append(out, g)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	mcond, margs := tenantCond(ctx, "g.tenant_id")
	mrows, err := d.QueryContext(ctx, d.q(`SELECT m.environment_id, m.project, m.group_id, m.created_by, m.created_at
		FROM stack_group_members m JOIN stack_groups g ON g.id = m.group_id
		JOIN environments e ON e.id = m.environment_id AND e.tenant_id = g.tenant_id
		WHERE 1 = 1`+mcond+` ORDER BY m.project, m.environment_id`), margs...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = mrows.Close() }()
	for mrows.Next() {
		m, err := scanStackGroupMember(mrows)
		if err != nil {
			return nil, err
		}
		if i, ok := idx[m.GroupID]; ok {
			out[i].Members = append(out[i].Members, m)
		}
	}
	return out, mrows.Err()
}

func scanStackGroupMember(row interface{ Scan(...any) error }) (StackGroupMember, error) {
	var (
		m  StackGroupMember
		at int64
	)
	if err := row.Scan(&m.EnvironmentID, &m.Project, &m.GroupID, &m.CreatedBy, &at); err != nil {
		return m, err
	}
	m.CreatedAt = fromMicros(at)
	return m, nil
}

// GetStackGroup returns a group with its members.
func (d *DB) GetStackGroup(ctx context.Context, id string) (StackGroup, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	var (
		g  StackGroup
		at int64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT id, tenant_id, name, created_by, created_at FROM stack_groups WHERE id = ?`+cond),
		append([]any{id}, args...)...).Scan(&g.ID, &g.TenantID, &g.Name, &g.CreatedBy, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	if err != nil {
		return g, err
	}
	g.CreatedAt = fromMicros(at)
	rows, err := d.QueryContext(ctx, d.q(`SELECT m.environment_id, m.project, m.group_id, m.created_by, m.created_at
		FROM stack_group_members m JOIN environments e ON e.id = m.environment_id AND e.tenant_id = ?
		WHERE m.group_id = ? ORDER BY m.project, m.environment_id`), g.TenantID, g.ID)
	if err != nil {
		return g, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		m, err := scanStackGroupMember(rows)
		if err != nil {
			return g, err
		}
		g.Members = append(g.Members, m)
	}
	return g, rows.Err()
}

// StackGroupsOf maps the Compose projects of a host to their group.
func (d *DB) StackGroupsOf(ctx context.Context, envID string) (map[string]StackGroup, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT m.project, g.id, g.tenant_id, g.name, g.created_by, g.created_at
		FROM stack_group_members m JOIN stack_groups g ON g.id = m.group_id
		JOIN environments e ON e.id = m.environment_id AND e.tenant_id = g.tenant_id
		WHERE m.environment_id = ?`), envID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]StackGroup{}
	for rows.Next() {
		var (
			project string
			g       StackGroup
			at      int64
		)
		if err := rows.Scan(&project, &g.ID, &g.TenantID, &g.Name, &g.CreatedBy, &at); err != nil {
			return nil, err
		}
		g.CreatedAt = fromMicros(at)
		out[project] = g
	}
	return out, rows.Err()
}

// SetStackGroup puts a project of a host into the group name of tenant,
// creating the group when it does not exist yet (names are compared
// without case). A group the project leaves is removed when it is empty
// then. It returns the group and the one the project was in before ("" ID
// for none).
func (d *DB) SetStackGroup(ctx context.Context, tenant, envID, project, name, by string, at time.Time) (StackGroup, StackGroup, error) {
	var g, prev StackGroup
	name = strings.TrimSpace(name)
	if tenant == "" {
		tenant = DefaultTenantID
	}
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		var created int64
		err := tx.QueryRowContext(ctx, d.q(`SELECT id, tenant_id, name, created_by, created_at FROM stack_groups
			WHERE tenant_id = ? AND name_key = ?`), tenant, StackGroupKey(name)).Scan(&g.ID, &g.TenantID, &g.Name, &g.CreatedBy, &created)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			g = StackGroup{ID: uuid.NewString(), TenantID: tenant, Name: name, CreatedBy: by, CreatedAt: at}
			if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO stack_groups (id, tenant_id, name, name_key, created_by, created_at)
				VALUES (?, ?, ?, ?, ?, ?)`), g.ID, g.TenantID, g.Name, StackGroupKey(name), by, micros(at)); err != nil {
				if isUniqueViolation(err) {
					return ErrConflict
				}
				return err
			}
		case err != nil:
			return err
		default:
			g.CreatedAt = fromMicros(created)
		}
		var prevID string
		err = tx.QueryRowContext(ctx, d.q(`SELECT group_id FROM stack_group_members WHERE environment_id = ? AND project = ?`),
			envID, project).Scan(&prevID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if prevID == g.ID {
			prev = g
			return nil
		}
		if prevID != "" {
			if err := tx.QueryRowContext(ctx, d.q(`SELECT id, tenant_id, name FROM stack_groups WHERE id = ?`), prevID).
				Scan(&prev.ID, &prev.TenantID, &prev.Name); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, d.q(`INSERT INTO stack_group_members (environment_id, project, group_id, created_by, created_at)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT (environment_id, project) DO UPDATE SET group_id = excluded.group_id,
			created_by = excluded.created_by, created_at = excluded.created_at`), envID, project, g.ID, by, micros(at)); err != nil {
			return err
		}
		if prevID != "" {
			return d.dropEmptyStackGroup(ctx, tx, prevID)
		}
		return nil
	})
	return g, prev, err
}

func (d *DB) dropEmptyStackGroup(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, d.q(`DELETE FROM stack_groups WHERE id = ?
		AND NOT EXISTS (SELECT 1 FROM stack_group_members WHERE group_id = ?)`), id, id)
	return err
}

// ClearStackGroup takes a project of a host out of its group and returns
// that group (ErrNotFound when it was in none). An empty group is removed.
func (d *DB) ClearStackGroup(ctx context.Context, envID, project string) (StackGroup, error) {
	var g StackGroup
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, d.q(`SELECT g.id, g.tenant_id, g.name FROM stack_group_members m
			JOIN stack_groups g ON g.id = m.group_id WHERE m.environment_id = ? AND m.project = ?`), envID, project).
			Scan(&g.ID, &g.TenantID, &g.Name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, d.q(`DELETE FROM stack_group_members WHERE environment_id = ? AND project = ?`),
			envID, project); err != nil {
			return err
		}
		return d.dropEmptyStackGroup(ctx, tx, g.ID)
	})
	return g, err
}

// RenameStackGroup renames a group (ErrConflict when the tenant has a
// group of that name already).
func (d *DB) RenameStackGroup(ctx context.Context, id, name string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	name = strings.TrimSpace(name)
	res, err := d.ExecContext(ctx, d.q(`UPDATE stack_groups SET name = ?, name_key = ? WHERE id = ?`+cond),
		append([]any{name, StackGroupKey(name), id}, args...)...)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteStackGroup removes a group and its memberships (never stacks).
func (d *DB) DeleteStackGroup(ctx context.Context, id string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM stack_groups WHERE id = ?`+cond), append([]any{id}, args...)...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}
