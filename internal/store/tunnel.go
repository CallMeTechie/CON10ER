package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// TunnelDNSRecord is a DNS record CON10ER created for a tunnel (API mode).
type TunnelDNSRecord struct {
	ZoneID   string `json:"zoneId"`
	RecordID string `json:"recordId"`
	Hostname string `json:"hostname"`
}

// ProxyTunnel is the tunnel of one environment (M29).
type ProxyTunnel struct {
	EnvironmentID string
	Enabled       bool
	Provider      string
	// Mode is token (from the Cloudflare dashboard) or api (created by CON10ER).
	Mode string
	// Token and APIToken are sealed with the server key (nil: none).
	Token      []byte
	APIToken   []byte
	AccountID  string
	TunnelID   string
	TunnelName string
	DNSRecords []TunnelDNSRecord
	// State is pending, running, error or stopped.
	State      string
	Message    string
	ConfigHash string
	AppliedAt  *time.Time
	CreatedBy  string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

const proxyTunnelColumns = `environment_id, enabled, provider, mode, token, api_token, account_id, tunnel_id, tunnel_name, dns_records,
	state, message, config_hash, applied_at, created_by, created_at, updated_at`

func scanProxyTunnel(row interface{ Scan(...any) error }) (ProxyTunnel, error) {
	var (
		t                ProxyTunnel
		records          string
		applied          sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&t.EnvironmentID, &t.Enabled, &t.Provider, &t.Mode, &t.Token, &t.APIToken, &t.AccountID, &t.TunnelID, &t.TunnelName,
		&records, &t.State, &t.Message, &t.ConfigHash, &applied, &t.CreatedBy, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	_ = json.Unmarshal([]byte(records), &t.DNSRecords)
	t.AppliedAt, t.CreatedAt, t.UpdatedAt = fromNullMicros(applied), fromMicros(created), fromMicros(updated)
	return t, nil
}

// ListProxyTunnels returns the tunnels of all environments.
func (d *DB) ListProxyTunnels(ctx context.Context) ([]ProxyTunnel, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+proxyTunnelColumns+` FROM proxy_tunnels ORDER BY environment_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ProxyTunnel
	for rows.Next() {
		t, err := scanProxyTunnel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetProxyTunnel returns the tunnel of an environment.
func (d *DB) GetProxyTunnel(ctx context.Context, envID string) (ProxyTunnel, error) {
	return scanProxyTunnel(d.QueryRowContext(ctx, d.q(`SELECT `+proxyTunnelColumns+` FROM proxy_tunnels WHERE environment_id = ?`), envID))
}

// PutProxyTunnel creates or replaces the tunnel of an environment (all
// fields but the creation); the state is reset to pending.
func (d *DB) PutProxyTunnel(ctx context.Context, t ProxyTunnel) error {
	now := micros(time.Now())
	if t.Provider == "" {
		t.Provider = "cloudflare"
	}
	records, err := json.Marshal(nonNilRecords(t.DNSRecords))
	if err != nil {
		return err
	}
	_, err = d.ExecContext(ctx, d.q(`INSERT INTO proxy_tunnels (environment_id, enabled, provider, mode, token, api_token, account_id,
			tunnel_id, tunnel_name, dns_records, state, message, config_hash, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', '', '', ?, ?, ?)
		ON CONFLICT (environment_id) DO UPDATE SET enabled = excluded.enabled, provider = excluded.provider, mode = excluded.mode,
			token = excluded.token, api_token = excluded.api_token, account_id = excluded.account_id, tunnel_id = excluded.tunnel_id,
			tunnel_name = excluded.tunnel_name, dns_records = excluded.dns_records, state = 'pending', message = '', config_hash = '',
			updated_at = excluded.updated_at`),
		t.EnvironmentID, t.Enabled, t.Provider, t.Mode, t.Token, t.APIToken, t.AccountID, t.TunnelID, t.TunnelName, string(records),
		t.CreatedBy, now, now)
	return err
}

func nonNilRecords(r []TunnelDNSRecord) []TunnelDNSRecord {
	if r == nil {
		return []TunnelDNSRecord{}
	}
	return r
}

// SetProxyTunnelState records the result of applying a tunnel.
func (d *DB) SetProxyTunnelState(ctx context.Context, envID, state, message, hash string) error {
	res, err := d.ExecContext(ctx, d.q(`UPDATE proxy_tunnels SET state = ?, message = ?, config_hash = ?, applied_at = ? WHERE environment_id = ?`),
		state, message, hash, micros(time.Now()), envID)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// SetProxyTunnelRemote records what CON10ER created at Cloudflare (API
// mode): the tunnel, its token and the DNS records.
func (d *DB) SetProxyTunnelRemote(ctx context.Context, envID, tunnelID string, token []byte, records []TunnelDNSRecord) error {
	b, err := json.Marshal(nonNilRecords(records))
	if err != nil {
		return err
	}
	res, err := d.ExecContext(ctx, d.q(`UPDATE proxy_tunnels SET tunnel_id = ?, token = ?, dns_records = ? WHERE environment_id = ?`),
		tunnelID, token, string(b), envID)
	if err != nil {
		return err
	}
	return expectOne(res)
}

// DeleteProxyTunnel removes the tunnel record of an environment.
func (d *DB) DeleteProxyTunnel(ctx context.Context, envID string) error {
	res, err := d.ExecContext(ctx, d.q(`DELETE FROM proxy_tunnels WHERE environment_id = ?`), envID)
	if err != nil {
		return err
	}
	return expectOne(res)
}
