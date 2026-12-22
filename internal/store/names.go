package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/callmetechie/con10er/internal/config"
)

// NameClaim is a hostname that somebody uses: the hostname or an alias of a
// route, a DNS zone or a wildcard certificate.
type NameClaim struct {
	Name     string
	TenantID string
	// RouteID is "" for zones and wildcards.
	RouteID string
	alias   bool
	http    bool
}

// NamePolicy decides whether a tenant may use names next to those of others.
// It runs inside a transaction and must not use the database.
type NamePolicy func(names []string, others []NameClaim) error

// ListNameClaims returns the hostnames of all tenants.
func (d *DB) ListNameClaims(ctx context.Context) ([]NameClaim, error) {
	return nameClaims(ctx, d.DB)
}

func nameClaims(ctx context.Context, q querier) ([]NameClaim, error) {
	var out []NameClaim
	read := func(query string, scan func(*sql.Rows) error) error {
		rows, err := q.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	err := read(`SELECT r.id, r.kind, r.hostname, r.options, e.tenant_id FROM proxy_routes r JOIN environments e ON e.id = r.environment_id`,
		func(rows *sql.Rows) error {
			var c NameClaim
			var kind, options string
			if err := rows.Scan(&c.RouteID, &kind, &c.Name, &options, &c.TenantID); err != nil {
				return err
			}
			if c.http = kind == "http"; c.Name != "" {
				out = append(out, c)
			}
			for _, a := range routeAliases(options) {
				c.Name, c.alias = a, true
				out = append(out, c)
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	err = read(`SELECT name, tenant_id FROM dns_zones UNION ALL SELECT '*.' || domain, tenant_id FROM edge_wildcards`, func(rows *sql.Rows) error {
		var c NameClaim
		err := rows.Scan(&c.Name, &c.TenantID)
		out = append(out, c)
		return err
	})
	return out, err
}

func routeAliases(options string) []string {
	var o struct {
		Aliases []string `json:"aliases"`
	}
	_ = json.Unmarshal([]byte(options), &o)
	return o.Aliases
}

// RoutePolicies prepares the name policies for routes of environments.
func (d *DB) RoutePolicies(ctx context.Context, envIDs ...string) (map[string]NamePolicy, error) {
	out := map[string]NamePolicy{}
	if d.NamePolicyOf == nil {
		return out, nil
	}
	for _, id := range envIDs {
		if _, ok := out[id]; ok {
			continue
		}
		var tenant string
		err := d.QueryRowContext(ctx, d.q(`SELECT tenant_id FROM environments WHERE id = ?`), id).Scan(&tenant)
		if errors.Is(err, sql.ErrNoRows) {
			continue // the foreign key refuses the route
		}
		if err != nil {
			return nil, err
		}
		if out[id], err = d.NamePolicyOf(ctx, tenant); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// lockNames lets one transaction at a time check and write hostnames. On
// SQLite every write transaction is alone anyway.
func (d *DB) lockNames(ctx context.Context, tx *sql.Tx) error {
	if d.Driver != config.DriverPostgres {
		return nil
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(4210112)`)
	return err
}

// writeRoute writes a route when its names are free. Check and write are one
// transaction, so that two routes never get the same name.
func (d *DB) writeRoute(ctx context.Context, r ProxyRoute, write func(tx *sql.Tx) error) error {
	policies, err := d.RoutePolicies(ctx, r.EnvironmentID)
	if err != nil {
		return err
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if err := d.lockNames(ctx, tx); err != nil {
			return err
		}
		all, err := nameClaims(ctx, tx)
		if err != nil {
			return err
		}
		// What the route already has it may keep, also when others with the
		// same names are left from before this check.
		var had []string
		var tenant string
		if err := tx.QueryRowContext(ctx, d.q(`SELECT tenant_id FROM environments WHERE id = ?`), r.EnvironmentID).Scan(&tenant); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		for _, c := range all {
			if c.RouteID == r.ID && c.TenantID == tenant && c.http == (r.Kind == "http") {
				had = append(had, c.Name)
			}
		}
		if err := checkRouteNames(r, had, all, policies[r.EnvironmentID]); err != nil {
			return err
		}
		return write(tx)
	})
}

// writeName is writeRoute for a zone or a wildcard certificate of the tenant
// of ctx.
func (d *DB) writeName(ctx context.Context, name string, write func(tx *sql.Tx) error) error {
	var policy NamePolicy
	if d.NamePolicyOf != nil {
		var err error
		if policy, err = d.NamePolicyOf(ctx, tenantOf(ctx)); err != nil {
			return err
		}
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if policy != nil {
			if err := d.CheckNames(ctx, tx, []string{name}, policy); err != nil {
				return err
			}
		}
		return write(tx)
	})
}

// CheckNames checks names of zones and wildcards ("*.domain") that a
// transaction writes.
func (d *DB) CheckNames(ctx context.Context, tx *sql.Tx, names []string, policy NamePolicy) error {
	if err := d.lockNames(ctx, tx); err != nil {
		return err
	}
	all, err := nameClaims(ctx, tx)
	if err != nil {
		return err
	}
	return policy(names, all)
}

// CheckRouteNames checks routes that this transaction has written, with the
// policies from RoutePolicies.
func (d *DB) CheckRouteNames(ctx context.Context, tx *sql.Tx, routes []ProxyRoute, policies map[string]NamePolicy) error {
	if err := d.lockNames(ctx, tx); err != nil {
		return err
	}
	all, err := nameClaims(ctx, tx)
	if err != nil {
		return err
	}
	for _, r := range routes {
		if err := checkRouteNames(r, nil, all, policies[r.EnvironmentID]); err != nil {
			return err
		}
	}
	return nil
}

func checkRouteNames(r ProxyRoute, had []string, all []NameClaim, policy NamePolicy) error {
	others := slices.DeleteFunc(slices.Clone(all), func(c NameClaim) bool { return c.RouteID == r.ID })
	var names []string
	for i, n := range append([]string{r.Hostname}, routeAliases(r.Options)...) {
		if n == "" || slices.Contains(had, n) {
			continue
		}
		names = append(names, n)
		// Routes may share a hostname with different paths, never an alias.
		if r.Kind == "http" && slices.ContainsFunc(others, func(c NameClaim) bool { return c.http && c.Name == n && (c.alias || i > 0) }) {
			return ErrConflict
		}
	}
	if policy == nil || len(names) == 0 {
		return nil
	}
	return policy(names, others)
}
