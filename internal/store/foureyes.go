package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Four-eyes rules (0.4.0): where a second person has to approve.
const (
	RuleHostTerminal      = "host_terminal"
	RuleDeploy            = "deploy"
	RuleAssistantCritical = "assistant_critical"
	RuleBackupRestore     = "backup_restore"
	// RuleVaultWrite: write actions of the assistant or MCP with a Tresor
	// entry whose writes need an approval (0.5.0).
	RuleVaultWrite = "vault_write"
)

// ApprovalRuleNames lists the rules in the order of the settings page.
var ApprovalRuleNames = []string{RuleHostTerminal, RuleDeploy, RuleAssistantCritical, RuleBackupRestore, RuleVaultWrite}

// ApprovalRule says whether four eyes are needed for one area in one tenant.
type ApprovalRule struct {
	TenantID string
	Rule     string
	Enabled  bool
	// Hosts and Tags limit the rule (deploy): empty lists mean every host.
	Hosts         []string
	Tags          []string
	ExpiryMinutes int
	UpdatedBy     string
	UpdatedAt     time.Time
}

// DefaultApprovalExpiry is how long a four-eyes request stays open (24 h).
const DefaultApprovalExpiry = 1440

// ListApprovalRules returns the rules of a tenant; missing rules are
// returned switched off.
func (d *DB) ListApprovalRules(ctx context.Context, tenantID string) ([]ApprovalRule, error) {
	rows, err := d.QueryContext(ctx, d.q(`SELECT rule, enabled, hosts, tags, expiry_minutes, updated_by, updated_at
		FROM approval_rules WHERE tenant_id = ?`), tenantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	found := map[string]ApprovalRule{}
	for rows.Next() {
		var (
			r           = ApprovalRule{TenantID: tenantID}
			hosts, tags string
			updated     int64
		)
		if err := rows.Scan(&r.Rule, &r.Enabled, &hosts, &tags, &r.ExpiryMinutes, &r.UpdatedBy, &updated); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(hosts), &r.Hosts)
		_ = json.Unmarshal([]byte(tags), &r.Tags)
		r.UpdatedAt = fromMicros(updated)
		found[r.Rule] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]ApprovalRule, 0, len(ApprovalRuleNames))
	for _, name := range ApprovalRuleNames {
		r, ok := found[name]
		if !ok {
			r = ApprovalRule{TenantID: tenantID, Rule: name, ExpiryMinutes: DefaultApprovalExpiry}
		}
		if r.Hosts == nil {
			r.Hosts = []string{}
		}
		if r.Tags == nil {
			r.Tags = []string{}
		}
		out = append(out, r)
	}
	return out, nil
}

// GetApprovalRule returns one rule of a tenant (switched off when not stored).
func (d *DB) GetApprovalRule(ctx context.Context, tenantID, rule string) (ApprovalRule, error) {
	rules, err := d.ListApprovalRules(ctx, tenantID)
	if err != nil {
		return ApprovalRule{}, err
	}
	for _, r := range rules {
		if r.Rule == rule {
			return r, nil
		}
	}
	return ApprovalRule{}, ErrNotFound
}

// PutApprovalRule stores a rule.
func (d *DB) PutApprovalRule(ctx context.Context, r ApprovalRule) error {
	hosts, _ := json.Marshal(nonNilList(r.Hosts))
	tags, _ := json.Marshal(nonNilList(r.Tags))
	if r.ExpiryMinutes <= 0 {
		r.ExpiryMinutes = DefaultApprovalExpiry
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO approval_rules (tenant_id, rule, enabled, hosts, tags, expiry_minutes, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (tenant_id, rule) DO UPDATE SET enabled = excluded.enabled, hosts = excluded.hosts, tags = excluded.tags,
		expiry_minutes = excluded.expiry_minutes, updated_by = excluded.updated_by, updated_at = excluded.updated_at`),
		r.TenantID, r.Rule, r.Enabled, string(hosts), string(tags), r.ExpiryMinutes, r.UpdatedBy, micros(r.UpdatedAt))
	return err
}

func nonNilList(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ApprovalGrant lets a person do something that four eyes approved, e.g.
// open the terminal of one host until ExpiresAt.
type ApprovalGrant struct {
	ID            string
	TenantID      string
	UserID        string
	Area          string
	EnvironmentID string
	ApprovalID    string
	CreatedAt     time.Time
	ExpiresAt     time.Time
}

// CreateApprovalGrant stores a grant.
func (d *DB) CreateApprovalGrant(ctx context.Context, g ApprovalGrant) error {
	if g.TenantID == "" {
		g.TenantID = tenantOf(ctx)
	}
	_, err := d.ExecContext(ctx, d.q(`INSERT INTO approval_grants (id, tenant_id, user_id, area, environment_id, approval_id, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`), g.ID, g.TenantID, g.UserID, g.Area, g.EnvironmentID, g.ApprovalID,
		micros(g.CreatedAt), micros(g.ExpiresAt))
	return err
}

// ActiveApprovalGrant returns the newest grant of a user for an area and
// host that has not expired.
func (d *DB) ActiveApprovalGrant(ctx context.Context, userID, area, envID string, now time.Time) (ApprovalGrant, error) {
	var (
		g                ApprovalGrant
		created, expires int64
	)
	err := d.QueryRowContext(ctx, d.q(`SELECT id, tenant_id, user_id, area, environment_id, approval_id, created_at, expires_at
		FROM approval_grants WHERE user_id = ? AND area = ? AND environment_id = ? AND expires_at > ?
		ORDER BY expires_at DESC LIMIT 1`), userID, area, envID, micros(now)).
		Scan(&g.ID, &g.TenantID, &g.UserID, &g.Area, &g.EnvironmentID, &g.ApprovalID, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	g.CreatedAt, g.ExpiresAt = fromMicros(created), fromMicros(expires)
	return g, err
}

// DeleteExpiredApprovalGrants removes grants that ran out before t.
func (d *DB) DeleteExpiredApprovalGrants(ctx context.Context, t time.Time) error {
	_, err := d.ExecContext(ctx, d.q(`DELETE FROM approval_grants WHERE expires_at < ?`), micros(t))
	return err
}
