package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// DNS zone modes and states (M28).
const (
	DNSModeProvider      = "provider"
	DNSModeAuthoritative = "authoritative"

	DNSStateSetup  = "setup"
	DNSStateActive = "active"

	DNSSourceManual = "manual"
)

// DNSZone is a zone managed by CON10ER.
type DNSZone struct {
	ID string
	// TenantID is set on reading only.
	TenantID string
	Name     string
	Mode     string
	State    string
	Provider string
	// Token is the encrypted API token of the provider (nil = none).
	Token          []byte
	TokenOK        bool
	TokenInfo      string
	TokenCheckedAt *time.Time
	// WildcardNames are the names (relative to the zone) checked and set
	// at the provider, usually "*".
	WildcardNames []string
	TargetIPv4    string
	TargetIPv6    string
	DynDNS        bool
	DynDNSState   string // JSON
	TTL           int
	Serial        int64
	ContentHash   string
	SecondaryName string
	SecondaryIPs  []string
	TransferTSIG  bool
	Notify        bool
	// AssistantNames lets the built-in assistant create new names in the zone
	// on its own. Only a person in their own session may change it.
	AssistantNames bool
	// TSIGSecret is the encrypted TSIG secret for transfers.
	TSIGSecret   []byte
	LastTransfer string // JSON
	LastCheck    string // JSON
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedBy    string
	UpdatedAt    time.Time
}

const dnsZoneColumns = `id, name, mode, state, provider, token, token_ok, token_info, token_checked_at, wildcard_names,
	target_ipv4, target_ipv6, dyndns, dyndns_state, ttl, serial, content_hash, secondary_name, secondary_ips,
	transfer_tsig, notify, tsig_secret, last_transfer, last_check, created_by, created_at, updated_by, updated_at,
	assistant_names`

func scanDNSZone(row interface{ Scan(...any) error }) (DNSZone, error) {
	var (
		z                         DNSZone
		checked                   sql.NullInt64
		wildcards, secondaries    string
		created, updated, serial0 int64
	)
	err := row.Scan(&z.ID, &z.Name, &z.Mode, &z.State, &z.Provider, &z.Token, &z.TokenOK, &z.TokenInfo, &checked, &wildcards,
		&z.TargetIPv4, &z.TargetIPv6, &z.DynDNS, &z.DynDNSState, &z.TTL, &serial0, &z.ContentHash, &z.SecondaryName,
		&secondaries, &z.TransferTSIG, &z.Notify, &z.TSIGSecret, &z.LastTransfer, &z.LastCheck, &z.CreatedBy,
		&created, &z.UpdatedBy, &updated, &z.AssistantNames, &z.TenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return z, ErrNotFound
	}
	if err != nil {
		return z, err
	}
	z.Serial = serial0
	_ = json.Unmarshal([]byte(wildcards), &z.WildcardNames)
	_ = json.Unmarshal([]byte(secondaries), &z.SecondaryIPs)
	z.TokenCheckedAt = fromNullMicros(checked)
	z.CreatedAt, z.UpdatedAt = fromMicros(created), fromMicros(updated)
	return z, nil
}

// ListDNSZones returns all zones by name.
func (d *DB) ListDNSZones(ctx context.Context) ([]DNSZone, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	rows, err := d.QueryContext(ctx, d.q(`SELECT `+dnsZoneColumns+`, tenant_id FROM dns_zones WHERE 1 = 1`+cond+` ORDER BY name`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []DNSZone
	for rows.Next() {
		z, err := scanDNSZone(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, z)
	}
	return out, rows.Err()
}

// GetDNSZone returns one zone.
func (d *DB) GetDNSZone(ctx context.Context, id string) (DNSZone, error) {
	cond, args := tenantCond(ctx, "tenant_id")
	return scanDNSZone(d.QueryRowContext(ctx, d.q(`SELECT `+dnsZoneColumns+`, tenant_id FROM dns_zones WHERE id = ?`+cond), append([]any{id}, args...)...))
}

func nullBytes(b []byte) any {
	if b == nil {
		return nil
	}
	return b
}

// CreateDNSZone inserts a zone; ErrConflict if the name is taken.
func (d *DB) CreateDNSZone(ctx context.Context, z DNSZone) error {
	err := d.writeName(ctx, z.Name, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, d.q(`INSERT INTO dns_zones (`+dnsZoneColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			z.ID, z.Name, z.Mode, z.State, z.Provider, nullBytes(z.Token), z.TokenOK, z.TokenInfo, nullMicros(z.TokenCheckedAt),
			jsonList(z.WildcardNames), z.TargetIPv4, z.TargetIPv6, z.DynDNS, z.DynDNSState, z.TTL, z.Serial, z.ContentHash,
			z.SecondaryName, jsonList(z.SecondaryIPs), z.TransferTSIG, z.Notify, nullBytes(z.TSIGSecret),
			z.LastTransfer, z.LastCheck, z.CreatedBy, micros(z.CreatedAt), z.UpdatedBy, micros(z.UpdatedAt), z.AssistantNames)
		if err == nil {
			_, err = tx.ExecContext(ctx, d.q(`UPDATE dns_zones SET tenant_id = ? WHERE id = ?`), tenantOf(ctx), z.ID)
		}
		return err
	})
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateDNSZone stores the settings of a zone (not its name, serial,
// content hash, transfer or check state).
func (d *DB) UpdateDNSZone(ctx context.Context, z DNSZone) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE dns_zones SET mode = ?, state = ?, provider = ?, token = ?, token_ok = ?,
		token_info = ?, token_checked_at = ?, wildcard_names = ?, target_ipv4 = ?, target_ipv6 = ?, dyndns = ?,
		ttl = ?, secondary_name = ?, secondary_ips = ?, transfer_tsig = ?, notify = ?, tsig_secret = ?,
		assistant_names = ?, updated_by = ?, updated_at = ? WHERE id = ?`),
		z.Mode, z.State, z.Provider, nullBytes(z.Token), z.TokenOK, z.TokenInfo, nullMicros(z.TokenCheckedAt),
		jsonList(z.WildcardNames), z.TargetIPv4, z.TargetIPv6, z.DynDNS, z.TTL, z.SecondaryName,
		jsonList(z.SecondaryIPs), z.TransferTSIG, z.Notify, nullBytes(z.TSIGSecret),
		z.AssistantNames, z.UpdatedBy, micros(z.UpdatedAt), z.ID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// SetDNSZoneSerial stores a new serial with the content hash it belongs to.
func (d *DB) SetDNSZoneSerial(ctx context.Context, id string, serial int64, hash string) error {
	_, err := d.ExecContext(ctx, d.q(`UPDATE dns_zones SET serial = ?, content_hash = ? WHERE id = ?`), serial, hash, id)
	return err
}

// SetDNSZoneStatus stores runtime state: field is last_transfer, last_check
// or dyndns_state.
func (d *DB) SetDNSZoneStatus(ctx context.Context, id, field, value string) error {
	switch field {
	case "last_transfer", "last_check", "dyndns_state":
	default:
		return errors.New("unknown status field")
	}
	_, err := d.ExecContext(ctx, d.q(`UPDATE dns_zones SET `+field+` = ? WHERE id = ?`), value, id)
	return err
}

// DeleteDNSZone removes a zone and its records.
func (d *DB) DeleteDNSZone(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM dns_zones WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DNSRecord is a manual or ACME record of an authoritative zone.
type DNSRecord struct {
	ID        string
	ZoneID    string
	Name      string
	Type      string
	Value     string
	TTL       int
	Source    string
	Note      string
	ExpiresAt *time.Time
	CreatedBy string
	CreatedAt time.Time
}

const dnsRecordColumns = `id, zone_id, name, type, value, ttl, source, note, expires_at, created_by, created_at`

func scanDNSRecord(row interface{ Scan(...any) error }) (DNSRecord, error) {
	var (
		r       DNSRecord
		expires sql.NullInt64
		created int64
	)
	err := row.Scan(&r.ID, &r.ZoneID, &r.Name, &r.Type, &r.Value, &r.TTL, &r.Source, &r.Note, &expires, &r.CreatedBy, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.ExpiresAt, r.CreatedAt = fromNullMicros(expires), fromMicros(created)
	return r, err
}

// ListDNSRecords returns the records of a zone ("" = of all zones).
func (d *DB) ListDNSRecords(ctx context.Context, zoneID string) ([]DNSRecord, error) {
	q, args := `SELECT `+dnsRecordColumns+` FROM dns_records ORDER BY name, type, created_at`, []any{}
	if zoneID != "" {
		q, args = `SELECT `+dnsRecordColumns+` FROM dns_records WHERE zone_id = ? ORDER BY name, type, created_at`, []any{zoneID}
	}
	rows, err := d.QueryContext(ctx, d.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []DNSRecord
	for rows.Next() {
		r, err := scanDNSRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetDNSRecord returns one record.
func (d *DB) GetDNSRecord(ctx context.Context, id string) (DNSRecord, error) {
	return scanDNSRecord(d.QueryRowContext(ctx, d.q(`SELECT `+dnsRecordColumns+` FROM dns_records WHERE id = ?`), id))
}

// CreateDNSRecord inserts a record.
func (d *DB) CreateDNSRecord(ctx context.Context, r DNSRecord) error {
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO dns_records (`+dnsRecordColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.ZoneID, r.Name, r.Type, r.Value, r.TTL, r.Source, r.Note, nullMicros(r.ExpiresAt), r.CreatedBy, micros(r.CreatedAt))
	return err
}

// DeleteDNSRecord removes a record.
func (d *DB) DeleteDNSRecord(ctx context.Context, id string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM dns_records WHERE id = ?`), id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteDNSRecordsWhere removes the records of a zone with name, type and
// source; value "" matches every value. It returns how many were removed.
func (d *DB) DeleteDNSRecordsWhere(ctx context.Context, zoneID, name, typ, source, value string) (int64, error) {
	q := `DELETE FROM dns_records WHERE zone_id = ? AND name = ? AND type = ? AND source = ?`
	args := []any{zoneID, name, typ, source}
	if value != "" {
		q += ` AND value = ?`
		args = append(args, value)
	}
	res, err := d.ExecContext(ctx, d.q(q), args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteExpiredDNSRecords removes records whose expiry has passed.
func (d *DB) DeleteExpiredDNSRecords(ctx context.Context, now time.Time) (int64, error) {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM dns_records WHERE expires_at IS NOT NULL AND expires_at < ?`), micros(now))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
