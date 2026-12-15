package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// StackDomain is the domain of a stack and how its services are reachable (M26).
type StackDomain struct {
	StackID string
	Domain  string
	// Choices is JSON (list of the decisions per service).
	Choices string
	// KeepPorts is JSON (services whose host ports stay published).
	KeepPorts    string
	ServicesHash string
	AppliedAt    *time.Time
	AppliedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

const stackDomainColumns = `stack_id, domain, choices, keep_ports, services_hash, applied_at, applied_by, created_at, updated_at`

func scanStackDomain(row interface{ Scan(...any) error }) (StackDomain, error) {
	var (
		s                StackDomain
		applied          sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&s.StackID, &s.Domain, &s.Choices, &s.KeepPorts, &s.ServicesHash, &applied, &s.AppliedBy, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	s.AppliedAt, s.CreatedAt, s.UpdatedAt = fromNullMicros(applied), fromMicros(created), fromMicros(updated)
	return s, nil
}

// GetStackDomain returns the domain of a stack.
func (d *DB) GetStackDomain(ctx context.Context, stackID string) (StackDomain, error) {
	return scanStackDomain(d.QueryRowContext(ctx, d.q(`SELECT `+stackDomainColumns+` FROM stack_domains WHERE stack_id = ?`), stackID))
}

// ListStackDomains returns the domains of all stacks.
func (d *DB) ListStackDomains(ctx context.Context) ([]StackDomain, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+stackDomainColumns+` FROM stack_domains ORDER BY domain`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []StackDomain
	for rows.Next() {
		s, err := scanStackDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PutStackDomain creates or replaces the domain of a stack.
func (d *DB) PutStackDomain(ctx context.Context, s StackDomain) error {
	now := micros(time.Now())
	if s.Choices == "" {
		s.Choices = "[]"
	}
	if s.KeepPorts == "" {
		s.KeepPorts = "[]"
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO stack_domains (`+stackDomainColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (stack_id) DO UPDATE SET domain = excluded.domain, choices = excluded.choices, keep_ports = excluded.keep_ports,
			services_hash = excluded.services_hash, applied_at = excluded.applied_at, applied_by = excluded.applied_by,
			updated_at = excluded.updated_at`),
		s.StackID, s.Domain, s.Choices, s.KeepPorts, s.ServicesHash, nullMicros(s.AppliedAt), s.AppliedBy, now, now)
	return err
}

// DeleteStackDomain forgets the domain of a stack.
func (d *DB) DeleteStackDomain(ctx context.Context, stackID string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM stack_domains WHERE stack_id = ?`), stackID)
	if err != nil {
		return err
	}
	return expectOne(res)
}
