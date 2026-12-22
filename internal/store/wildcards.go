package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Ways of a wildcard certificate (M36): where the DNS-01 record is written.
const (
	WildcardOwnDNS   = "con10er_dns"  // zone of the built-in DNS server
	WildcardProvider = "provider_api" // zone at a DNS provider, written through its API
	WildcardRFC2136  = "rfc2136"      // DNS server of the customer, dynamic update with TSIG
	WildcardCNAME    = "cname"        // CNAME at the provider into a zone of the built-in DNS server
)

// EdgeWildcard is a wildcard certificate of CON10ER Edge (*.Domain and Domain).
type EdgeWildcard struct {
	ID       string
	TenantID string
	Domain   string
	Method   string
	// ZoneID is the zone of the built-in DNS server (con10er_dns: the zone
	// the domain lies in; cname: the zone the CNAME points into) or the zone
	// at the provider whose access is used (provider_api).
	ZoneID string
	// RFC 2136 access; RFCSecret is encrypted.
	RFCServer, RFCZone, RFCKeyName, RFCAlgorithm string
	RFCSecret                                    []byte
	Enabled                                      bool
	LastCheck                                    string // JSON
	CreatedBy                                    string
	CreatedAt                                    time.Time
	UpdatedBy                                    string
	UpdatedAt                                    time.Time
}

const edgeWildcardColumns = `id, tenant_id, domain, method, zone_id, rfc_server, rfc_zone, rfc_key_name, rfc_algorithm, rfc_secret,
	enabled, last_check, created_by, created_at, updated_by, updated_at`

func scanEdgeWildcard(row interface{ Scan(...any) error }) (EdgeWildcard, error) {
	var (
		w                EdgeWildcard
		created, updated int64
	)
	err := row.Scan(&w.ID, &w.TenantID, &w.Domain, &w.Method, &w.ZoneID, &w.RFCServer, &w.RFCZone, &w.RFCKeyName, &w.RFCAlgorithm,
		&w.RFCSecret, &w.Enabled, &w.LastCheck, &w.CreatedBy, &created, &w.UpdatedBy, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return w, ErrNotFound
	}
	w.CreatedAt, w.UpdatedAt = fromMicros(created), fromMicros(updated)
	return w, err
}

// ListEdgeWildcards returns the wildcard certificates of the tenant of ctx
// (all with an unscoped context), ordered by domain.
func (d *DB) ListEdgeWildcards(ctx context.Context) ([]EdgeWildcard, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+edgeWildcardColumns+` FROM edge_wildcards WHERE 1 = 1`+cond+` ORDER BY domain`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []EdgeWildcard
	for rows.Next() {
		w, err := scanEdgeWildcard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetEdgeWildcard returns one wildcard certificate (in the tenant of ctx).
func (d *DB) GetEdgeWildcard(ctx context.Context, id string) (EdgeWildcard, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanEdgeWildcard(d.QueryRowContext(ctx, d.q(`SELECT `+edgeWildcardColumns+` FROM edge_wildcards WHERE id = ?`+cond),
		append([]any{id}, args...)...))
}

// CreateEdgeWildcard inserts a wildcard certificate in the tenant of ctx;
// ErrConflict when the domain has one already (in any tenant).
func (d *DB) CreateEdgeWildcard(ctx context.Context, w EdgeWildcard) error {
	err := d.writeName(ctx, "*."+w.Domain, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO edge_wildcards (`+edgeWildcardColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			w.ID, tenantOf(ctx), w.Domain, w.Method, w.ZoneID, w.RFCServer, w.RFCZone, w.RFCKeyName, w.RFCAlgorithm, nullBytes(w.RFCSecret),
			w.Enabled, w.LastCheck, w.CreatedBy, micros(w.CreatedAt), w.UpdatedBy, micros(w.UpdatedAt))
		return err
	})
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateEdgeWildcard stores the way and the state of a wildcard
// certificate (not its domain).
func (d *DB) UpdateEdgeWildcard(ctx context.Context, w EdgeWildcard) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`UPDATE edge_wildcards SET method = ?, zone_id = ?, rfc_server = ?, rfc_zone = ?,
		rfc_key_name = ?, rfc_algorithm = ?, rfc_secret = ?, enabled = ?, updated_by = ?, updated_at = ? WHERE id = ?`+cond),
		append([]any{w.Method, w.ZoneID, w.RFCServer, w.RFCZone, w.RFCKeyName, w.RFCAlgorithm, nullBytes(w.RFCSecret), w.Enabled,
			w.UpdatedBy, micros(w.UpdatedAt), w.ID}, args...)...)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// SetEdgeWildcardCheck stores the last live check.
func (d *DB) SetEdgeWildcardCheck(ctx context.Context, id, check string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE edge_wildcards SET last_check = ? WHERE id = ?`), check, id)
	return err
}

// DeleteEdgeWildcard removes a wildcard certificate (in the tenant of ctx).
func (d *DB) DeleteEdgeWildcard(ctx context.Context, id string) error {
	cond, args := tenantCond(ctx, "tenant_id")
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM edge_wildcards WHERE id = ?`+cond), append([]any{id}, args...)...)
	if err != nil {
		return err
	}
	return expectOne(res)
}
