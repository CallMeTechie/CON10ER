package server

import (
	"strings"

	"github.com/callmetechie/con10er/internal/store"
)

// What a Komplettsicherung (0.7.0) of a tenant contains: whole rows of
// these tables, grouped into categories (one encrypted part each). Root
// tables hold the items the preview shows (a stack, a domain, a vault
// entry, a user); child tables belong to their root row through fk.
// Secrets sealed with the installation's key are decrypted on export (the
// file itself is encrypted) and sealed again with the key of the server
// that imports them, with the additional data of their final row.

// Categories of a tenant file, in the order they are applied.
const (
	fbCatVault         = "vault"
	fbCatUsers         = "users"
	fbCatSettings      = "settings"
	fbCatNotifications = "notifications"
	fbCatMonitoring    = "monitoring"
	fbCatBackup        = "backup"
	fbCatDomains       = "domains"
	fbCatStacks        = "stacks"
	fbCatSchedules     = "schedules"
	fbCatAudit         = "audit"
)

var fbCategoryOrder = []string{fbCatVault, fbCatUsers, fbCatSettings, fbCatNotifications, fbCatMonitoring, fbCatBackup,
	fbCatDomains, fbCatStacks, fbCatSchedules, fbCatAudit}

// fbSchemas are the newest schema versions of the parts this release
// writes and reads. A part from an older version is migrated step by step
// with fbMigrations before it is read.
var fbSchemas = map[string]int{
	"index": 1, fbCatVault: 1, fbCatUsers: 1, fbCatSettings: 1, fbCatNotifications: 1, fbCatMonitoring: 1, fbCatBackup: 1,
	fbCatDomains: 1, fbCatStacks: 1, fbCatSchedules: 1, fbCatAudit: 1, "server": 1, "data": 1,
}

// fbMigrations upgrade the content of a part from schema version v to
// v+1 (key: part name, then v). Empty while every part is at version 1.
var fbMigrations = map[string]map[int]func(*fbCategory) error{}

// fbSealed is a column sealed with the installation's secret key.
type fbSealed struct {
	col string
	aad func(r store.Row) string
	// b64: the column holds base64 text instead of bytes.
	b64 bool
	// digest is a column holding the keyed hash of the plain value.
	digest string
}

type fbTable struct {
	name string
	cat  string
	// parent and fk make a child table: fk references parent's first key column.
	parent string
	fk     string
	pk     []string
	// sel selects the rows of a root table for one tenant (one "?").
	sel string
	// key is the natural key that matches a row of the file with a row
	// here; label is what the preview shows.
	key   func(r store.Row, c *fbKeyCtx) string
	label func(r store.Row) string
	// kind is shown as the type of the item.
	kind   string
	sealed []fbSealed
	// envCols hold host IDs, mapped on import.
	envCols []string
	// refs are columns referencing rows of other tables (table name); they
	// are set to NULL (nullable) or the row is dropped when the row is
	// neither imported nor here.
	refs map[string]string
	// dropIfMissing lists refs whose row must exist (the row is dropped).
	dropIfMissing []string
	// rename is the column renamed for copies; noCopy items are only
	// added when missing in mode copy.
	rename string
	noCopy bool
	// unique are columns unique on the whole server (all tenants).
	unique []string
}

// fbKeyCtx resolves references for natural keys.
type fbKeyCtx struct {
	env   func(id string) string
	user  func(id string) string
	group func(id string) string
}

func col(name string) func(store.Row, *fbKeyCtx) string {
	return func(r store.Row, _ *fbKeyCtx) string { return strings.ToLower(r.Str(name)) }
}

func lbl(name string) func(store.Row) string {
	return func(r store.Row) string { return r.Str(name) }
}

// fbVolatile are status columns of any table: not compared, not
// overwritten on replace.
var fbVolatile = map[string]bool{
	"updated_at": true, "updated_by": true, "last_used_at": true, "last_used_ip": true, "last_login_at": true, "failed_logins": true,
	"locked_until": true, "last_run_at": true, "last_status": true, "last_error": true, "last_job_id": true, "last_snapshot_id": true,
	"next_run_at": true, "last_check_at": true, "last_check_status": true, "last_check_error": true, "snapshots_refreshed_at": true,
	"usage_used": true, "usage_total": true, "usage_free": true, "usage_repo_size": true, "usage_refreshed_at": true, "usage_error": true,
	"sync_status": true, "sync_code": true, "sync_message": true, "synced_at": true, "gc_route_id": true, "gc_ui_url": true,
	"last_delivery_at": true, "expiry_notified_at": true, "last_test_at": true, "last_test_ok": true, "last_test_message": true,
	"status": false, "status_since": true, "last_checked_at": true, "last_latency_ms": true, "tls_expires_at": true,
	"assistant_names": true, "token_ok": true, "token_info": true, "token_checked_at": true, "last_transfer": true, "last_check": true, "serial": true,
	"content_hash": true, "dyndns_state": true, "state": true, "host_key_seen": true, "host_key_changed_at": true,
	"initialized_at": true, "restic_id": true, "deployed_at": true, "applied_at": true, "applied_by": true, "fetched_at": true,
	"commit_id": true, "totp_last_step": true, "value_hash": true, "seal_aad": true, "draft_version": true,
}

func fbStackKey(r store.Row, c *fbKeyCtx) string {
	return c.env(r.Str("environment_id")) + "/" + strings.ToLower(r.Str("name"))
}

func fbBindingKey(r store.Row, c *fbKeyCtx) string {
	subj := r.Str("subject_id")
	switch r.Str("subject_type") {
	case store.SubjectUser:
		subj = "user:" + c.user(subj)
	default:
		subj = "group:" + c.group(subj)
	}
	return subj + "|" + r.Str("role") + "|" + c.env(r.Str("environment_id"))
}

// fbTenantTables lists the tables of a tenant file, roots before their
// children, in apply order within each category.
var fbTenantTables = []fbTable{
	// Tresor
	{name: "vault_entries", cat: fbCatVault, pk: []string{"id"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"), kind: "vault",
		sealed: []fbSealed{{col: "secret", aad: func(r store.Row) string { return store.VaultAAD(r.Str("id")) }, digest: "value_hash"}},
		rename: "name"},

	// Users, roles, groups
	{name: "users", cat: fbCatUsers, pk: []string{"id"}, sel: "tenant_id = ?", key: col("username"), label: lbl("username"), kind: "user",
		sealed: []fbSealed{{col: "totp_secret", b64: true, aad: func(r store.Row) string { return "totp:" + r.Str("id") }}},
		rename: "username", noCopy: true, unique: []string{"username", "email"}},
	{name: "recovery_codes", cat: fbCatUsers, parent: "users", fk: "user_id", pk: []string{"user_id", "code_hash"}},
	{name: "webauthn_credentials", cat: fbCatUsers, parent: "users", fk: "user_id", pk: []string{"id"}, unique: []string{"credential_id"}},
	{name: "user_avatars", cat: fbCatUsers, parent: "users", fk: "user_id", pk: []string{"user_id"}},
	{name: "roles", cat: fbCatUsers, pk: []string{"name"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"), kind: "role",
		rename: "name", noCopy: true, unique: []string{"name"}},
	{name: "role_permissions", cat: fbCatUsers, parent: "roles", fk: "role", pk: []string{"role", "permission"}},
	{name: "user_groups", cat: fbCatUsers, pk: []string{"id"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"), kind: "group",
		rename: "name", noCopy: true, unique: []string{"name"}},
	{name: "user_group_members", cat: fbCatUsers, parent: "user_groups", fk: "group_id", pk: []string{"group_id", "user_id"},
		refs: map[string]string{"user_id": "users"}, dropIfMissing: []string{"user_id"}},
	{name: "role_bindings", cat: fbCatUsers, pk: []string{"id"}, sel: "tenant_id = ?", key: fbBindingKey, kind: "binding",
		label: func(r store.Row) string { return r.Str("role") }, envCols: []string{"environment_id"}, noCopy: true,
		refs: map[string]string{"role": "roles"}},

	// Tenant settings, maintenance windows, four-eyes rules, app sources
	{name: "tenant_settings", cat: fbCatSettings, pk: []string{"tenant_id", "key"}, sel: "tenant_id = ?", key: col("key"), label: lbl("key"),
		kind: "setting", noCopy: true},
	{name: "maintenance_windows", cat: fbCatSettings, pk: []string{"id"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"),
		kind: "maintenance", rename: "name"},
	{name: "approval_rules", cat: fbCatSettings, pk: []string{"tenant_id", "rule"}, sel: "tenant_id = ?", key: col("rule"), label: lbl("rule"),
		kind: "approval", noCopy: true},
	{name: "app_catalog_sources", cat: fbCatSettings, pk: []string{"id"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"),
		kind: "appsource", rename: "name", refs: map[string]string{"credential_id": "vault_entries"}},

	// Notifications
	{name: "notification_channels", cat: fbCatNotifications, pk: []string{"id"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"),
		kind: "channel", sealed: []fbSealed{{col: "secrets", aad: func(r store.Row) string { return channelAAD(r.Str("id")) }}},
		rename: "name", unique: []string{"name"}},
	{name: "notification_rules", cat: fbCatNotifications, parent: "notification_channels", fk: "channel_id", pk: []string{"id"}},

	// Monitoring
	{name: "alert_rules", cat: fbCatMonitoring, pk: []string{"id"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"),
		kind: "alert", rename: "name"},
	{name: "uptime_checks", cat: fbCatMonitoring, pk: []string{"id"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"),
		kind: "uptime", rename: "name", envCols: []string{"second_environment_id"}},
	{name: "status_pages", cat: fbCatMonitoring, pk: []string{"id"}, sel: "tenant_id = ?", key: col("slug"), label: lbl("title"),
		kind: "statuspage", rename: "slug", unique: []string{"slug"}},

	// Backup targets and policies
	{name: "backup_repositories", cat: fbCatBackup, pk: []string{"id"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"),
		kind: "target", rename: "name", unique: []string{"name"}, envCols: []string{"environment_id"},
		sealed: []fbSealed{
			{col: "secrets", aad: func(r store.Row) string { return backupRepoAAD(r.Str("id")) }},
			{col: "password", aad: func(r store.Row) string { return backupPasswordAAD(r.Str("id")) }},
		}},
	{name: "backup_policies", cat: fbCatBackup, pk: []string{"id"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"),
		kind: "policy", rename: "name", unique: []string{"name"}, envCols: []string{"environment_id"},
		refs: map[string]string{"repository_id": "backup_repositories"}, dropIfMissing: []string{"repository_id"}},

	// Domains, route logins, wildcards, DNS zones
	{name: "dns_zones", cat: fbCatDomains, pk: []string{"id"}, sel: "tenant_id = ?", key: col("name"), label: lbl("name"), kind: "zone",
		noCopy: true, unique: []string{"name"},
		sealed: []fbSealed{
			{col: "token", aad: func(r store.Row) string { return dnsTokenAAD + r.Str("id") }},
			{col: "tsig_secret", aad: func(r store.Row) string { return dnsTSIGAAD + r.Str("id") + ":transfer" }},
		}},
	{name: "dns_records", cat: fbCatDomains, parent: "dns_zones", fk: "zone_id", pk: []string{"id"}},
	{name: "edge_wildcards", cat: fbCatDomains, pk: []string{"id"}, sel: "tenant_id = ?", key: col("domain"), label: lbl("domain"),
		kind: "wildcard", noCopy: true, unique: []string{"domain"},
		sealed: []fbSealed{{col: "rfc_secret", aad: func(r store.Row) string { return wildcardSecretAAD + r.Str("id") }}}},
	{name: "proxy_routes", cat: fbCatDomains, pk: []string{"id"}, sel: "tenant_id = ?",
		key: func(r store.Row, _ *fbKeyCtx) string {
			if r.Str("kind") == "tcp" {
				return "tcp:" + r.Str("entry_port")
			}
			return strings.ToLower(r.Str("hostname")) + r.Str("path_prefix")
		},
		label: func(r store.Row) string {
			if r.Str("kind") == "tcp" {
				return "TCP " + r.Str("entry_port")
			}
			return r.Str("hostname") + r.Str("path_prefix")
		},
		kind: "route", noCopy: true, envCols: []string{"environment_id"}},
	{name: "route_users", cat: fbCatDomains, pk: []string{"id"}, sel: "tenant_id = ?", key: col("username"), label: lbl("username"),
		kind: "routeuser", noCopy: true},

	// Stacks with revisions, secrets, Git source, domains and app installs
	{name: "stacks", cat: fbCatStacks, pk: []string{"id"}, sel: "tenant_id = ?", key: fbStackKey, label: lbl("name"), kind: "stack",
		rename: "name", envCols: []string{"environment_id"}},
	{name: "stack_revisions", cat: fbCatStacks, parent: "stacks", fk: "stack_id", pk: []string{"stack_id", "revision"}},
	{name: "stack_secrets", cat: fbCatStacks, parent: "stacks", fk: "stack_id", pk: []string{"stack_id", "name"},
		sealed:        []fbSealed{{col: "value", aad: func(r store.Row) string { return r.Str("stack_id") + "/" + r.Str("name") }, digest: "value_hash"}},
		refs:          map[string]string{"vault_entry_id": "vault_entries"},
		dropIfMissing: []string{"vault_entry_id"}},
	{name: "stack_git", cat: fbCatStacks, parent: "stacks", fk: "stack_id", pk: []string{"stack_id"},
		sealed: []fbSealed{{col: "webhook_secret", aad: func(r store.Row) string { return webhookAAD(r.Str("stack_id")) }}},
		refs:   map[string]string{"credential_id": "vault_entries"}},
	{name: "stack_domains", cat: fbCatStacks, parent: "stacks", fk: "stack_id", pk: []string{"stack_id"}},
	{name: "app_installs", cat: fbCatStacks, parent: "stacks", fk: "stack_id", pk: []string{"stack_id"}},

	// Schedules (jobs are history and stay)
	{name: "schedules", cat: fbCatSchedules, pk: []string{"id"}, sel: "tenant_id = ?", key: func(r store.Row, c *fbKeyCtx) string {
		return c.env(r.Str("environment_id")) + "/" + strings.ToLower(r.Str("name"))
	}, label: lbl("name"), kind: "schedule", rename: "name", envCols: []string{"environment_id"}},
}

func fbTableByName(name string) *fbTable {
	for i := range fbTenantTables {
		if fbTenantTables[i].name == name {
			return &fbTenantTables[i]
		}
	}
	return nil
}

func fbChildren(parent string) []*fbTable {
	var out []*fbTable
	for i := range fbTenantTables {
		if fbTenantTables[i].parent == parent {
			out = append(out, &fbTenantTables[i])
		}
	}
	return out
}

func fbTablesOf(cat string) []*fbTable {
	var out []*fbTable
	for i := range fbTenantTables {
		if fbTenantTables[i].cat == cat {
			out = append(out, &fbTenantTables[i])
		}
	}
	return out
}
