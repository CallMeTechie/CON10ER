package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Deleting a CON10ER Cloud tenant (0.11.0). Every table of the schema is
// named here once, in one of the lists below: what is deleted and how
// (purgeSteps), what goes with its parent through a foreign key
// (purgeCascades) and what stays (purgeKeeps, with the reason).
// TestPurgeCoversEveryTable fails when a table is missing, so a new table
// needs a decision.

// Rows of the hosts and people of the tenant; ? is the tenant.
const (
	purgeEnvs  = `(SELECT id FROM environments WHERE tenant_id = ?)`
	purgeUsers = `(SELECT id FROM users WHERE tenant_id = ?)`
	// purgeProviders are the tenant's own sign-in providers.
	purgeProviders = `(SELECT id FROM identity_providers WHERE tenant_id = ?)`
)

// purgeStep changes one table; every ? of the query is the tenant ID.
type purgeStep struct {
	table string
	// where selects the rows to delete. query replaces the DELETE by
	// another statement (rows that stay without the tenant's data).
	where string
	query string
}

func (s purgeStep) sql() string {
	if s.query != "" {
		return s.query
	}
	return `DELETE FROM ` + s.table + ` WHERE ` + s.where
}

// purgeSteps are the statements of PurgeTenant in order: a table comes
// before the tables its rows point at. A table may appear twice.
var purgeSteps = []purgeStep{
	// An operator whose session looks at the tenant goes back to their own
	// tenant instead of being signed out; tokens for the tenant go.
	{table: "sessions", query: `UPDATE sessions SET tenant_id = COALESCE((SELECT u.tenant_id FROM users u WHERE u.id = sessions.user_id), 'default')
		WHERE tenant_id = ? AND user_id NOT IN ` + purgeUsers},
	{table: "sessions", where: `user_id IN ` + purgeUsers},
	{table: "view_sessions", where: `tenant_id = ? OR active_tenant_id = ? OR target_user_id IN ` + purgeUsers},
	{table: "auth_challenges", where: `user_id IN ` + purgeUsers},
	{table: "oauth_codes", where: `tenant_id = ? OR user_id IN ` + purgeUsers},
	{table: "oauth_grants", where: `tenant_id = ? OR user_id IN ` + purgeUsers},
	{table: "api_tokens", where: `tenant_id = ? OR user_id IN ` + purgeUsers},
	{table: "user_notices", where: `tenant_id = ? OR user_id IN ` + purgeUsers},

	// Assistant and approvals
	{table: "assistant_conversations", where: `tenant_id = ? OR user_id IN ` + purgeUsers},
	{table: "assistant_accounts", where: `tenant_id = ? OR user_id IN ` + purgeUsers},
	{table: "assistant_provider_usage", where: `tenant_id = ?`},
	{table: "approval_requests", where: `tenant_id = ? OR requested_by_id IN ` + purgeUsers},
	{table: "approval_grants", where: `tenant_id = ? OR user_id IN ` + purgeUsers},
	{table: "approval_rules", where: `tenant_id = ?`},

	// Support tickets with their files and messages
	{table: "support_escalations", where: `ticket_id IN (SELECT id FROM support_tickets WHERE tenant_id = ?)`},
	{table: "support_ticket_files", where: `ticket_id IN (SELECT id FROM support_tickets WHERE tenant_id = ?)`},
	{table: "support_ticket_messages", where: `ticket_id IN (SELECT id FROM support_tickets WHERE tenant_id = ?)`},
	{table: "support_tickets", where: `tenant_id = ?`},

	// Domains. Certificates are named after a host name; one another tenant
	// uses as well stays.
	{table: "proxy_certificates", where: `(name IN (SELECT hostname FROM proxy_routes WHERE tenant_id = ?)
		OR name IN (SELECT '*.' || domain FROM edge_wildcards WHERE tenant_id = ?))
		AND name NOT IN (SELECT hostname FROM proxy_routes WHERE tenant_id <> ?)
		AND name NOT IN (SELECT '*.' || domain FROM edge_wildcards WHERE tenant_id <> ?)`},
	// The same for their private keys: "edge/<12 hex digits>/cert/<name>"
	// and ".../backoff/<name>" (edge.CertManager).
	{table: "tls_acme_cache", where: `key LIKE 'edge/%/%/%' AND substr(key, 19) IN (
		SELECT p.kind || n.name FROM (SELECT hostname AS name FROM proxy_routes WHERE tenant_id = ?
			UNION SELECT '*.' || domain FROM edge_wildcards WHERE tenant_id = ?) n
		CROSS JOIN (SELECT 'cert/' AS kind UNION SELECT 'backoff/') p
		WHERE n.name NOT IN (SELECT hostname FROM proxy_routes WHERE tenant_id <> ?)
			AND n.name NOT IN (SELECT '*.' || domain FROM edge_wildcards WHERE tenant_id <> ?))`},
	{table: "edge_access_log", where: `tenant_id = ?`},
	{table: "edge_wildcards", where: `tenant_id = ?`},
	{table: "dns_zones", where: `tenant_id = ?`},
	{table: "proxy_routes", where: `tenant_id = ? OR environment_id IN ` + purgeEnvs},
	{table: "route_users", where: `tenant_id = ?`},
	{table: "gateway_hosts", where: `tenant_id = ? OR environment_id IN ` + purgeEnvs},
	{table: "tenant_addresses", where: `tenant_id = ?`},

	// Monitoring and notifications
	{table: "alert_rules", where: `tenant_id = ?`},
	{table: "monitoring_incidents", where: `tenant_id = ?`},
	{table: "uptime_checks", where: `tenant_id = ?`},
	{table: "status_pages", where: `tenant_id = ?`},
	{table: "notification_rules", where: `tenant_id = ?`},
	{table: "notification_channels", where: `tenant_id = ?`},

	// Scanner modules. The usage counts against the quota of the server's
	// licence, so the rows stay as bare numbers.
	{table: "scan_module_usage", query: `UPDATE scan_module_usage SET tenant_id = 'deleted', environment_id = '', target_id = '', target_name = '',
		run_id = '', created_by = '' WHERE tenant_id = ?`},
	{table: "scan_module_offers", where: `tenant_id = ?`},
	{table: "module_scan_runs", where: `tenant_id = ? OR environment_id IN ` + purgeEnvs},
	{table: "external_scan_runs", where: `tenant_id = ?`},
	{table: "external_domains", where: `tenant_id = ?`},

	// Jobs, schedules, terminals, agent updates
	{table: "jobs", where: `tenant_id = ? OR environment_id IN ` + purgeEnvs},
	{table: "schedules", where: `tenant_id = ? OR environment_id IN ` + purgeEnvs},
	{table: "maintenance_windows", where: `tenant_id = ?`},
	{table: "terminal_sessions", where: `environment_id IN ` + purgeEnvs},
	{table: "update_runs", where: `environment_id IN ` + purgeEnvs},

	// Backups and Komplettsicherungen (their files are removed before)
	{table: "backup_policies", where: `tenant_id = ? OR environment_id IN ` + purgeEnvs},
	{table: "backup_repositories", where: `tenant_id = ?`},
	{table: "fullbackup_files", where: `tenant_id = ? OR scope = 'tenant:' || ?`},
	{table: "fullbackup_runs", where: `tenant_id = ? OR scope = 'tenant:' || ?`},
	{table: "fullbackup_schedules", where: `tenant_id = ? OR scope = 'tenant:' || ?`},
	{table: "fullbackup_keys", where: `scope = 'tenant:' || ?`},

	// Stacks before the vault entries they use
	{table: "stacks", where: `tenant_id = ? OR environment_id IN ` + purgeEnvs},
	{table: "stack_groups", where: `tenant_id = ?`},
	{table: "app_catalog_sources", where: `tenant_id = ?`},
	{table: "vault_usage", where: `tenant_id = ?`},
	{table: "vault_entries", where: `tenant_id = ?`},

	// Roles after their bindings
	{table: "role_bindings", where: `tenant_id = ? OR environment_id IN ` + purgeEnvs + `
		OR (subject_type = 'user' AND subject_id IN ` + purgeUsers + `)
		OR (subject_type = 'group' AND subject_id IN (SELECT id FROM user_groups WHERE tenant_id = ?))`},
	{table: "group_mappings", where: `environment_id IN ` + purgeEnvs + ` OR provider_id IN ` + purgeProviders},
	// The sign-in providers of the tenant; those of the server stay.
	{table: "user_identities", where: `user_id IN ` + purgeUsers + ` OR provider_id IN ` + purgeProviders},
	{table: "user_group_members", where: `source IN (SELECT 'external:' || id FROM identity_providers WHERE tenant_id = ?)`},
	{table: "identity_providers", where: `tenant_id = ?`},
	{table: "user_groups", where: `tenant_id = ?`},
	{table: "roles", where: `tenant_id = ?`},

	// Server settings kept per host or per person
	{table: "settings", where: `key IN (SELECT 'edge.kubeToken.' || id FROM environments WHERE tenant_id = ?)
		OR key IN (SELECT '` + SettingEmailLoginNotice + `.dismissed.' || id FROM users WHERE tenant_id = ?)`},
	{table: "tenant_settings", where: `tenant_id = ?`},
	// Stored answers of the cloud API name the tenant and its administrator.
	{table: "cloud_idempotency", where: `response LIKE '%' || ? || '%'`},

	// The live log of remote support mirrors the audit log.
	{table: "support_events", where: `grant_id IN (SELECT id FROM support_grants WHERE tenant_ids LIKE '%' || ? || '%')`},

	// purgeAuditPersonal has deleted the rest before; this is the step the
	// list needs.
	{table: "audit_personal", where: `part <> 1 AND seq IN (SELECT seq FROM audit_events WHERE tenant_id = ?)`},

	{table: "cloud_backups", where: `tenant_id = ?`},
	{table: "cloud_move_items", where: `tenant_id = ?`},
	{table: "cloud_slots", where: `tenant_id = ?`},
	{table: "environments", where: `tenant_id = ?`},
	{table: "users", where: `tenant_id = ?`},
	{table: "tenants", where: `id = ? AND kind = 'cloud'`},
}

// purgeCascades are tables whose rows go with a row purgeSteps deletes:
// table → parent, both checked against the schema by the test.
var purgeCascades = map[string]string{ //nolint:gosec // G101: names of tables, not credentials
	"alert_states":          "alert_rules",
	"app_installs":          "stacks",
	"approval_decisions":    "approval_requests",
	"assistant_messages":    "assistant_conversations",
	"assistant_preferences": "users",
	"backup_snapshots":      "backup_repositories",
	"cloud_delete_mails":    "tenants",
	"cloud_holds":           "cloud_slots",
	"cloud_images":          "cloud_slots",
	"cloud_no_address":      "stacks",
	"cloud_notices":         "stacks",
	"cloud_usage":           "cloud_slots",
	"dns_records":           "dns_zones",
	"environment_labels":    "environments",
	"host_load_samples":     "environments",
	"image_update_checks":   "environments",
	"job_runs":              "jobs",
	"metric_points":         "metric_series",
	"metric_series":         "environments",
	"module_findings":       "module_scan_runs",
	"monitoring_events":     "environments",
	"oauth_tokens":          "oauth_grants",
	"recovery_codes":        "users",
	"role_permissions":      "roles",
	"sbom_packages":         "module_scan_runs",
	"scan_assessments":      "scan_runs",
	"scan_policies":         "stacks",
	"scan_runs":             "environments",
	"stack_domains":         "stacks",
	"stack_git":             "stacks",
	"stack_git_requests":    "stacks",
	"stack_group_members":   "environments",
	"stack_operations":      "stacks",
	"stack_revisions":       "stacks",
	"stack_secrets":         "stacks",
	"swarm_stacks":          "environments",
	"uptime_daily":          "uptime_checks",
	"uptime_results":        "uptime_checks",
	"user_avatars":          "users",
	"user_email_tokens":     "users",
	"user_known_devices":    "users",
	"vulnerabilities":       "scan_runs",
	"webauthn_credentials":  "users",
}

// purgeKeeps are tables PurgeTenant leaves alone, with the reason.
var purgeKeeps = map[string]string{
	"audit_events":       "append-only log with a hash chain; it keeps IDs only, names and addresses are in audit_personal",
	"audit_conversion":   "how the log was converted once, no tenant",
	"cloud_tenants":      "tombstone: the shop can still ask what happened to a subscription",
	"assistant_usage":    "numbers per day of the whole server",
	"cloud_cleanups":     "what is still to be removed on cloud hosts and in backup targets, also after the tenant",
	"cloud_hosts":        "hosts of the operator",
	"cloud_host_images":  "images on hosts of the operator, without a name; the next round removes them there",
	"cloud_moves":        "moves between hosts of the operator; what they say about customers is in cloud_move_items",
	"cloud_repos":        "passwords of backups, needed until a cleanup has removed them; deleted then",
	"oauth_clients":      "public metadata of assistant clients, shared by all tenants",
	"oauth_requests":     "sign-ins of assistant clients not yet tied to a person; expire within minutes",
	"scan_exceptions":    "exceptions of the server, set by the operator",
	"support_grants":     "remote support of the operator (names tenants by ID only)",
	"support_token_uses": "used one-time tokens, no tenant",
	"tls_events":         "history of the server certificate",
}

// ErrNotCloudTenant means a tenant that is no CON10ER Cloud tenant: it is
// never purged.
var ErrNotCloudTenant = errors.New("not a cloud tenant")

// DeletedCloudName stands for the name and the short name of a deleted cloud
// tenant: both usually name a person or a company.
func DeletedCloudName(tenantID string) string { return "deleted-" + tenantID[:min(8, len(tenantID))] }

// PurgeTenant deletes a CON10ER Cloud tenant with everything it owns and
// marks its cloud row as deleted, all in one transaction: either the whole
// tenant goes or nothing. Tenants of another kind, the default tenant and
// tenants with sub-tenants are refused. Call ScrubDeleted afterwards.
func (d *DB) PurgeTenant(ctx context.Context, tenantID string, at time.Time) error {
	ctx = Unscoped(ctx)
	// Entries of the old chain cannot lose their names before they are converted.
	if err := d.ConvertAudit(ctx, false); err != nil {
		return err
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		var kind string
		err := tx.QueryRowContext(ctx, d.q(`SELECT kind FROM tenants WHERE id = ?`), tenantID).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if kind != TenantKindCloud || tenantID == DefaultTenantID {
			return ErrNotCloudTenant
		}
		var subs int
		if err := tx.QueryRowContext(ctx, d.q(`SELECT COUNT(*) FROM tenants WHERE parent_id = ?`), tenantID).Scan(&subs); err != nil {
			return err
		}
		if subs > 0 {
			return ErrTenantNotEmpty
		}
		if err := d.planTenantCleanups(ctx, tx, tenantID, at); err != nil {
			return err
		}
		if err := d.purgeAuditPersonal(ctx, tx, tenantID); err != nil {
			return err
		}
		for _, s := range purgeSteps {
			q := s.sql()
			args := make([]any, strings.Count(q, "?"))
			for i := range args {
				args[i] = tenantID
			}
			if _, err := tx.ExecContext(ctx, d.q(q), args...); err != nil {
				return fmt.Errorf("purging %s: %w", s.table, err)
			}
		}
		// The tombstone keeps dates and technical IDs, not the person.
		gone := DeletedCloudName(tenantID)
		_, err = tx.ExecContext(ctx, d.q(`UPDATE cloud_tenants SET state = ?, state_since = ?, name = ?, slug = ?, admin_email = '', contact_email = '', contact_lang = '', updated_at = ?
			WHERE tenant_id = ?`), CloudDeleted, micros(at), gone, gone, micros(at), tenantID)
		return err
	})
}
