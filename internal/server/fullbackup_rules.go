package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/gitsync"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/monitoring"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/notify"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

// fbRules holds a rule for every table of fbTenantTables. The checks are
// those of the API: what cannot be created there cannot be imported either.
// It is filled in init because the checks reach the import code again.
var fbRules map[string]fbRule

func init() {
	fbRules = map[string]fbRule{
		"vault_entries": {perm: fbPerm(auth.PermVaultManage), check: (*fbGuard).checkVaultEntry,
			cols: "k:id,tenant_id c:name,kind,auth_mode,username,secret,seal_aad,value_hash,public_key,known_hosts,host,description,targets,ai_access," +
				"write_needs_approval,ai_for_builtin,ai_for_mcp,expires_at,remind_days,use_pulls,use_scans,host_label,ca_cert,ca_name " +
				"s:expiry_notified_at,last_test_at,last_test_ok,last_test_message,last_used_at f:origin,value_changed_at,value_changed_by," +
				"created_by,created_at,updated_by,updated_at"},

		"users": {perm: (*fbGuard).permUser, before: (*fbGuard).beforeUser, check: (*fbGuard).checkUser, rights: true,
			cols: "k:id,tenant_id c:username,display_name,password_hash,role,kind,auth_source,can_approve,email,pending_email,locale,timezone," +
				"notify_prefs,totp_secret s:failed_logins,locked_until,last_login_at,totp_last_step f:disabled,totp_enabled_at,email_verified_at," +
				"avatar_at,password_change_required,created_at,updated_at"},
		"recovery_codes": {cols: "k:user_id f:code_hash,used_at"},
		"webauthn_credentials": {check: (*fbGuard).checkPasskey,
			cols: "k:id,user_id c:data,name f:credential_id,created_at,last_used_at"},
		"user_avatars": {check: (*fbGuard).checkAvatar, cols: "k:user_id c:content_type,data f:updated_at"},
		"roles": {perm: fbPerm(auth.PermRoleManage), before: (*fbGuard).beforeRole, check: (*fbGuard).checkRole, rights: true,
			cols: "k:tenant_id c:name,builtin f:description,require_mfa,created_at,updated_at"},
		// Checked together with the role.
		"role_permissions": {cols: "k:role c:permission"},
		"user_groups": {perm: fbPerm(auth.PermUserManage), before: (*fbGuard).beforeGroup, check: (*fbGuard).checkGroup, rights: true,
			cols: "k:id,tenant_id c:name f:description,created_at,updated_at"},
		// user_id is a reference inside the tenant, the group is checked.
		"user_group_members": {cols: "k:group_id c:user_id f:added_at,source"},
		"role_bindings": {perm: fbPerm(auth.PermRoleManage), before: (*fbGuard).beforeBinding, check: (*fbGuard).checkBinding, rights: true,
			cols: "k:id,tenant_id c:subject_type,subject_id,role,environment_id f:source,created_at,created_by"},

		"tenant_settings": {perm: (*fbGuard).permSetting, check: (*fbGuard).checkSetting, cols: "k:tenant_id c:key,value"},
		"maintenance_windows": {perm: fbPerm(auth.PermAssistantManage), check: (*fbGuard).checkWindow,
			cols: "k:id,tenant_id c:name,start_minute,end_minute,weekdays,week_of_month,labels f:enabled,created_by,created_at,updated_by,updated_at"},
		"approval_rules": {perm: fbPerm(auth.PermApprovalManage), check: (*fbGuard).checkApprovalRule,
			cols: "k:tenant_id c:rule,enabled,hosts,tags,expiry_minutes f:updated_by,updated_at"},
		// What a catalog contains is read again from its repository.
		"app_catalog_sources": {perm: fbPerm(auth.PermGitManage), check: (*fbGuard).checkAppSource,
			cols: "k:id,tenant_id c:name,url,ref,path,credential_id,public_key s:files,commit_id,fetched_at,signature,key_id,last_error " +
				"f:enabled,created_by,created_at,updated_by,updated_at"},

		"notification_channels": {perm: fbPerm(auth.PermNotificationManage), check: (*fbGuard).checkChannel,
			cols: "k:id,tenant_id c:name,kind,config,secrets,secret_fields s:last_delivery_at,last_error f:enabled,created_by,created_at,updated_by,updated_at"},
		"notification_rules": {check: (*fbGuard).checkNotificationRule,
			cols: "k:id,tenant_id c:channel_id,events,environments,min_severity f:enabled,created_by,created_at,updated_at"},

		"alert_rules": {perm: fbPerm(auth.PermMonitoringManage), check: (*fbGuard).checkAlertRule,
			cols: "k:id,tenant_id c:name,metric,operator,threshold,duration_seconds,environments,stacks,checks,quiet,steps " +
				"f:enabled,created_by,created_at,updated_by,updated_at"},
		"uptime_checks": {perm: fbPerm(auth.PermMonitoringManage), check: (*fbGuard).checkUptime,
			cols: "k:id,tenant_id c:name,kind,target,expect_status,expect_body,interval_seconds,timeout_seconds,slow_ms,tls_warn_days," +
				"second_environment_id o:allow_internal s:status,status_since,last_checked_at,last_latency_ms,last_error,tls_expires_at,probes " +
				"f:enabled,created_by,created_at,updated_by,updated_at"},
		"status_pages": {perm: fbPerm(auth.PermMonitoringManage), check: (*fbGuard).checkStatusPage,
			cols: "k:id,tenant_id c:stack_id,title,description,slug,domain,entries f:enabled,created_by,created_at,updated_by,updated_at"},

		"backup_repositories": {perm: fbPerm(auth.PermBackupManage), check: (*fbGuard).checkRepository,
			cols: "k:id,tenant_id c:name,kind,config,secrets,password,secret_fields,environment_id s:last_check_at,last_check_status,last_check_error," +
				"snapshots_refreshed_at,host_key_seen,host_key_changed_at,usage_used,usage_total,usage_free,usage_repo_size,usage_refreshed_at," +
				"usage_error f:restic_id,initialized_at,created_by,created_at,updated_by,updated_at"},
		"backup_policies": {perm: fbEnvPerm(auth.PermBackupManage), check: (*fbGuard).checkPolicy,
			cols: "k:id,tenant_id c:name,environment_id,repository_id,sources,tags,excludes,hooks,retention " +
				"s:last_run_at,last_status,last_error,last_job_id,last_snapshot_id f:prune,created_by,created_at,updated_by,updated_at"},

		"dns_zones": {perm: fbPerm(auth.PermDNSManage), check: (*fbGuard).checkZone,
			cols: "k:id,tenant_id c:name,mode,provider,token,wildcard_names,target_ipv4,target_ipv6,dyndns,ttl,serial,secondary_name,secondary_ips," +
				"transfer_tsig,notify,tsig_secret s:state,token_ok,token_info,token_checked_at,dyndns_state,content_hash,last_transfer,last_check," +
				"assistant_names f:created_by,created_at,updated_by,updated_at"},
		// Records CON10ER sets itself (ACME) are not imported, see fbInsertChildren.
		"dns_records": {check: (*fbGuard).checkRecord,
			cols: "k:id,zone_id c:name,type,value,ttl,source,note f:expires_at,created_by,created_at"},
		"edge_wildcards": {perm: fbPerm(auth.PermDNSManage), check: (*fbGuard).checkWildcard,
			cols: "k:id,tenant_id c:domain,method,zone_id,rfc_server,rfc_zone,rfc_key_name,rfc_algorithm,rfc_secret s:last_check " +
				"f:enabled,created_by,created_at,updated_by,updated_at"},
		"proxy_routes": {perm: (*fbGuard).permRoute, check: (*fbGuard).checkRoute,
			cols: "k:id,tenant_id c:environment_id,kind,hostname,path_prefix,entry_port,target_kind,target_project,target_service,target_port,tls_mode," +
				"options,route_login,strip_prefix,source,note,login_method,login_groups,login_mfa,rate_limit " +
				"s:sync_status,sync_code,sync_message,gc_route_id,gc_ui_url,protection,synced_at f:enabled,created_by,created_at,updated_at"},
		"route_users": {perm: (*fbGuard).permRouteUser, check: (*fbGuard).checkRouteUser,
			cols: "k:id,tenant_id c:username,note,password_hash,route_ids s:last_used_at f:valid_until,disabled,created_by,created_at,updated_at"},

		"stacks": {perm: fbEnvPerm(auth.PermStackWrite), check: (*fbGuard).checkStack,
			cols: "k:id,tenant_id c:environment_id,name,draft_compose,draft_env,active_revision,graph_layout " +
				"f:draft_version,draft_updated_at,draft_updated_by,deployed_at,created_at,created_by"},
		"stack_revisions": {check: (*fbGuard).checkRevision, cols: "k:stack_id c:revision,compose,env f:comment,created_at,created_by"},
		"stack_secrets": {check: (*fbGuard).checkStackSecret,
			cols: "k:stack_id c:name,value,vault_entry_id,vault_field,value_hash f:updated_at,updated_by"},
		"stack_git": {check: (*fbGuard).checkStackGit,
			cols: "k:stack_id c:repo_url,ref,compose_path,env_path,credential_id,poll_interval_seconds,webhook_secret f:auto_deploy,last_commit," +
				"last_commit_message,last_checked_at,last_error,pending_commit,synced_commit,synced_compose_hash,synced_env_hash,deployed_commit," +
				"created_at,created_by,updated_at,updated_by"},
		"stack_domains": {check: (*fbGuard).checkStackDomain,
			cols: "k:stack_id c:domain,choices,keep_ports f:services_hash,applied_at,applied_by,created_at,updated_at"},
		"app_installs": {check: (*fbGuard).checkAppInstall,
			cols: "k:stack_id c:params,setup_state f:source_id,app_id,template_version,app_version,compose_hash,domain,installed_by,installed_at,updated_by,updated_at,setup_at"},

		"schedules": {perm: fbEnvPerm(auth.PermJobManage), check: (*fbGuard).checkSchedule,
			cols: "k:id,tenant_id c:name,job_type,environment_id,target,cron,timezone,jitter_seconds,next_run_at s:last_run_at,last_job_id " +
				"f:enabled,created_by,created_at,updated_by,updated_at"},
	}
}

// fbJSON reads a JSON column; empty text leaves the zero value.
func fbJSON[T any](s, what string) (T, error) {
	var v T
	if s == "" {
		return v, nil
	}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return v, badRequest(what + ": ungültiges JSON")
	}
	return v, nil
}

func fbList(l []string) string {
	if l == nil {
		l = []string{}
	}
	b, _ := json.Marshal(l)
	return string(b)
}

func fbAny(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func fbStr[T ~string](v string) *T { t := T(v); return &t }

func fbBool(r store.Row, col string) bool { b, _ := r[col].(bool); return b }

// ---- Tresor ----

func (g *fbGuard) checkVaultEntry(ctx context.Context, c *fbCheck) error {
	h := g.h
	old, err := h.opts.Store.GetVaultEntry(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	value, err := h.openVault(old)
	if err != nil {
		return err
	}
	in := api.VaultEntryInput{Kind: fbStr[api.VaultKind](old.Kind), Name: &old.Name, Username: &old.Username, Description: &old.Description,
		Targets: &old.Targets, AiAccess: fbStr[api.VaultAIAccess](old.AIAccess), WriteNeedsApproval: &old.WriteNeedsApproval,
		AiForBuiltin: &old.AIForBuiltin, AiForMcp: &old.AIForMCP, ExpiresAt: old.ExpiresAt, RemindDays: &old.RemindDays,
		KnownHosts: &old.KnownHosts, Value: ptr(string(value))}
	switch old.Kind {
	case store.VaultGit:
		in.AuthMode = fbStr[api.VaultEntryInputAuthMode](old.AuthMode)
		if old.AuthMode != store.GitCredentialHTTPS && old.AuthMode != store.GitCredentialSSH {
			return badRequest("Anmeldung per: https oder ssh")
		}
	case store.VaultRegistry:
		in.Host, in.HostLabel, in.UsePulls, in.UseScans = &old.Host, &old.HostLabel, &old.UsePulls, &old.UseScans
		in.CaCert, in.CaName = &old.CACert, &old.CAName
	}
	e := store.VaultEntry{ID: old.ID, TenantID: old.TenantID, UsePulls: true, UseScans: true}
	if _, _, err := h.applyVaultInput(&e, in, true, g.p.User.Username, time.Now().UTC()); err != nil {
		return err
	}
	p, err := requireAccount(ctx)
	if err != nil {
		return err
	}
	if err := vendorVaultWrite(p, e, nil, true); err != nil {
		return err
	}
	if err := c.want("name", e.Name); err != nil {
		return err
	}
	for col, v := range map[string]any{"username": e.Username, "auth_mode": e.AuthMode, "description": e.Description, "targets": fbList(e.Targets),
		"public_key": e.PublicKey, "known_hosts": e.KnownHosts, "host": e.Host, "host_label": fbList(e.HostLabel), "ca_cert": e.CACert,
		"ca_name": e.CAName} {
		c.fix(col, v)
	}
	return nil
}

// ---- Users, roles, groups ----

func (g *fbGuard) permUser(ctx context.Context, r store.Row) error {
	perm := auth.PermUserManage
	switch r.Str("kind") {
	case "", store.UserKindUser:
	case store.UserKindService:
		perm = auth.PermTokenManage
	default:
		return badRequest("Unbekannte Art von Konto")
	}
	_, err := require(ctx, perm)
	return err
}

func (g *fbGuard) beforeUser(ctx context.Context, r store.Row) error {
	p, err := requireAccount(ctx)
	if err != nil {
		return err
	}
	u, err := g.h.opts.Store.GetUser(ctx, r.Str("id"))
	if err != nil {
		return err
	}
	return g.h.checkAccountCovered(ctx, p, u)
}

func (g *fbGuard) checkUser(ctx context.Context, c *fbCheck) error {
	h := g.h
	p, err := requireAccount(ctx)
	if err != nil {
		return err
	}
	u, err := h.opts.Store.GetUser(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	if u.Role != "" {
		if err := h.checkRoleGrant(ctx, p.Grants, u.Role); err != nil {
			return err
		}
	}
	if err := h.checkAccountCovered(ctx, p, u); err != nil {
		return err
	}
	had := c.old != nil && fbBool(c.old, "can_approve")
	if u.CanApprove && !had {
		if _, err := require(ctx, auth.PermApprovalManage); err != nil {
			return err
		}
	}
	if g.trusted {
		return nil
	}
	if !auth.ValidUsername(u.Username) {
		return badRequest("Ungültiger Benutzername")
	}
	if utf8.RuneCountInString(u.DisplayName) > 200 {
		return badRequest("Der Anzeigename ist zu lang")
	}
	if u.AuthSource != store.AuthSourceLocal && u.AuthSource != store.AuthSourceExternal {
		return badRequest("Unbekannte Anmeldeart")
	}
	if u.PasswordHash != "" && !auth.ValidPasswordHash(u.PasswordHash) {
		return badRequest("Das Kennwort des Kontos hat ein unbekanntes Format")
	}
	if _, err := normalizeEmail(u.Email); err != nil {
		return err
	}
	if !slices.Contains([]string{"", "de", "en"}, u.Locale) {
		c.fix("locale", "")
	}
	if u.Timezone != "" {
		if _, err := time.LoadLocation(u.Timezone); err != nil {
			c.fix("timezone", "")
		}
	}
	if u.NotifyPrefs != "" && !json.Valid([]byte(u.NotifyPrefs)) {
		c.fix("notify_prefs", "")
	}
	// A confirmation link of the other server does not work here.
	c.fix("pending_email", "")
	return nil
}

func (g *fbGuard) checkPasskey(_ context.Context, c *fbCheck) error {
	if !json.Valid([]byte(c.row.Str("data"))) || len(c.row.Str("name")) > 200 {
		return badRequest("Ungültiger Passkey")
	}
	return nil
}

func (g *fbGuard) checkAvatar(_ context.Context, c *fbCheck) error {
	b := c.row.Bytes("data")
	// The only type the server writes, and never one a browser would run.
	if c.row.Str("content_type") != "image/png" || len(b) > 1<<20 || !strings.HasPrefix(string(b), "\x89PNG\r\n") {
		return badRequest("Ungültiges Profilbild")
	}
	return nil
}

func (g *fbGuard) beforeRole(ctx context.Context, r store.Row) error {
	p, err := requireAccount(ctx)
	if err != nil {
		return err
	}
	role, err := g.h.opts.Store.GetRole(ctx, r.Str("name"))
	if err != nil {
		return err
	}
	if role.Builtin {
		return badRequest("Eingebaute Rollen lassen sich nicht ändern")
	}
	_, err = checkPermissions(p, role.Permissions)
	return err
}

func (g *fbGuard) checkRole(ctx context.Context, c *fbCheck) error {
	if !g.trusted && !auth.ValidRoleName(c.row.Str("name")) || auth.IsBuiltinRole(c.row.Str("name")) {
		return badRequest("Ungültiger Rollenname")
	}
	return g.beforeRole(ctx, c.row)
}

func (g *fbGuard) beforeGroup(ctx context.Context, r store.Row) error {
	p, err := requireAccount(ctx)
	if err != nil {
		return err
	}
	return g.h.checkGroupCovered(ctx, p.Grants, r.Str("id"))
}

func (g *fbGuard) checkGroup(ctx context.Context, c *fbCheck) error {
	if n, err := validName(c.row.Str("name"), "Name"); err != nil {
		return err
	} else if !g.trusted {
		if err := c.want("name", n); err != nil {
			return err
		}
	}
	return g.beforeGroup(ctx, c.row)
}

func (g *fbGuard) beforeBinding(ctx context.Context, r store.Row) error {
	p, err := requireAccount(ctx)
	if err != nil {
		return err
	}
	role, err := g.h.opts.Store.GetRole(ctx, r.Str("role"))
	if err != nil {
		return err
	}
	return checkRoleCovered(p.Grants, role.Permissions, r.Str("environment_id"), false)
}

func (g *fbGuard) checkBinding(ctx context.Context, c *fbCheck) error {
	st, env := g.h.opts.Store, c.row.Str("environment_id")
	var err error
	switch c.row.Str("subject_type") {
	case store.SubjectUser:
		_, err = st.GetUser(ctx, c.row.Str("subject_id"))
	case store.SubjectGroup:
		_, err = st.GetGroup(ctx, c.row.Str("subject_id"))
	default:
		return badRequest("Eine Rolle bekommt ein Benutzer oder eine Gruppe")
	}
	if err != nil {
		return badRequest("Benutzer oder Gruppe nicht gefunden")
	}
	role, err := st.GetRole(ctx, c.row.Str("role"))
	if err != nil {
		return badRequest("Unbekannte Rolle")
	}
	if env != "" {
		if _, err := st.GetEnvironment(ctx, env); err != nil {
			return badRequest("Umgebung nicht gefunden")
		}
	} else {
		if c.it.file.Str("environment_id") != "" {
			return badRequest("Der Host der Bindung ist keinem Host hier zugeordnet")
		}
		if slices.ContainsFunc(role.Permissions, func(perm string) bool { return auth.PermissionScope(perm) == auth.ScopeEnvironmentOnly }) {
			return badRequest("Rollen mit host:shell können nur für einzelne Umgebungen gebunden werden")
		}
	}
	return g.beforeBinding(ctx, c.row)
}

// ---- Settings ----

func (g *fbGuard) permSetting(ctx context.Context, r store.Row) error {
	switch r.Str("key") {
	case settingAssistantShareOperator, settingAssistantShareLimit:
		if !g.platform() {
			return errStatus(403, "forbidden", "Diese Einstellung ändert nur der Betreiber")
		}
		return nil
	case settingTenantScanner:
		_, err := require(ctx, auth.PermScanRun)
		return err
	}
	_, err := require(ctx, auth.PermAssistantManage)
	return err
}

func (g *fbGuard) checkSetting(ctx context.Context, c *fbCheck) error {
	h, v := g.h, c.row.Str("value")
	switch c.row.Str("key") {
	case settingAssistantShareOperator, settingAssistantEnabled:
		if v != "true" && v != "false" {
			return badRequest("true oder false")
		}
	case settingAssistantShareLimit:
		if !regexp.MustCompile(`^[0-9]{1,18}$`).MatchString(v) {
			return badRequest("Ungültiges Limit")
		}
	case settingAssistantChanged:
		if v != "" && !json.Valid([]byte(v)) {
			return badRequest("Ungültiger Wert")
		}
	case settingTenantScanner:
		if v != "" && !validScanner(v) {
			return badRequest("scanner: grype, trivy oder leer")
		}
		if !h.scanTenantOverride(ctx) {
			return errScanTenantNotAllowed
		}
	case settingAssistantConfig:
		return g.checkAssistantConfig(ctx, c, v)
	case settingAssistantRules:
		return g.checkAssistantRules(ctx, v)
	case settingAssistantTenantConn:
		t, err := fbJSON[tenantProviderConn](v, "Modellanbieter")
		if err != nil {
			return err
		}
		if t.ProviderURL != "" {
			if _, err := netguard.ValidateURL(t.ProviderURL); err != nil {
				return badRequest("Basis-URL: " + err.Error())
			}
		}
		if len(t.Model) > 200 {
			return badRequest("Modellname ist zu lang")
		}
		c.fix("value", fbAny(t))
	case settingAssistantTenantKey:
		if v == "" {
			return nil
		}
		raw, err := base64.StdEncoding.DecodeString(v)
		if err == nil {
			_, err = h.opts.Secrets.Open(raw, tenantKeyAAD(c.tenant))
		}
		if err != nil {
			return badRequest("Der API-Schlüssel gehört zu einem anderen Server oder Mandanten – bitte neu eintragen")
		}
	default:
		return badRequest("Unbekannte Einstellung")
	}
	return nil
}

func (g *fbGuard) checkAssistantConfig(ctx context.Context, c *fbCheck, v string) error {
	cfg, err := fbJSON[assistantConfig](v, "KI-Assistent")
	if err != nil {
		return err
	}
	for cat, m := range cfg.Levels {
		if cat != catChange && cat != catCritical || !validLevel(api.LevelMode(m)) {
			return badRequest("Stufe: approval oder four_eyes")
		}
	}
	if cfg.ExpiryMinutes != 0 && (cfg.ExpiryMinutes < 5 || cfg.ExpiryMinutes > 1440) {
		return badRequest("Ablaufzeit: 5 bis 1440 Minuten")
	}
	if cfg.Access != "" && cfg.Access != string(api.AssistantAccessRead) && cfg.Access != string(api.AssistantAccessPropose) {
		return badRequest("Rechte: read oder propose")
	}
	for _, id := range cfg.Environments {
		if _, err := g.h.opts.Store.GetEnvironment(ctx, id); err != nil {
			return badRequest("Unbekannter Host: " + truncate(id, 64))
		}
	}
	// The connection of the server is the operator's.
	cfg.ProviderURL, cfg.Model = "", ""
	c.fix("value", fbAny(cfg))
	return nil
}

func (g *fbGuard) checkAssistantRules(ctx context.Context, v string) error {
	r := defaultAssistantRules()
	if err := json.Unmarshal([]byte(v), &r); err != nil {
		return badRequest("Ausführungsregeln: ungültiges JSON")
	}
	if _, err := time.LoadLocation(r.Timezone); err != nil {
		return badRequest("Unbekannte Zeitzone: " + truncate(r.Timezone, 64))
	}
	if r.DailyLimit < 1 || r.DailyLimit > 100000 {
		return badRequest("Tageslimit: 1 bis 100000 Aktionen")
	}
	if r.OnLimit != onLimitPause && r.OnLimit != onLimitFail {
		return badRequest("onLimit: pause_notify oder fail_notify")
	}
	if r.BackupRetentionDays < 1 || r.BackupRetentionDays > 3650 {
		return badRequest("Aufbewahrung: 1 bis 3650 Tage")
	}
	if r.BackupRepositoryID != "" {
		p, err := requireAccount(ctx)
		if err != nil {
			return err
		}
		if !p.Grants.HasAnyEnv(auth.PermBackupRead) {
			return errForbidden
		}
		if _, err := g.h.opts.Store.GetBackupRepository(ctx, r.BackupRepositoryID); err != nil {
			return badRequest("Backup-Ziel nicht gefunden")
		}
	}
	return nil
}

func (g *fbGuard) checkWindow(ctx context.Context, c *fbCheck) error {
	w, err := g.h.opts.Store.GetMaintenanceWindow(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	hhmm := func(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }
	if w.StartMinute < 0 || w.StartMinute >= 24*60 || w.EndMinute < 0 || w.EndMinute > 24*60 || w.Weekdays < 0 || w.Weekdays >= 1<<7 {
		return badRequest("Ungültiges Wartungsfenster")
	}
	b := api.MaintenanceWindowRequest{Name: w.Name, Start: hhmm(w.StartMinute), End: hhmm(w.EndMinute % (24 * 60)), Labels: &w.Labels, WeekOfMonth: &w.WeekOfMonth}
	for i, d := range weekdayNames {
		if w.Weekdays&(1<<i) != 0 {
			b.Weekdays = append(b.Weekdays, d)
		}
	}
	if err := g.h.applyWindowRequest(&w, b); err != nil {
		return err
	}
	c.fix("labels", fbList(w.Labels))
	return c.want("name", w.Name)
}

func (g *fbGuard) checkApprovalRule(ctx context.Context, c *fbCheck) error {
	rule := c.row.Str("rule")
	if !slices.Contains(store.ApprovalRuleNames, rule) {
		return badRequest("Unbekannte Regel")
	}
	if fbBool(c.row, "enabled") && !g.h.tenantFeature(ctx, licFourEyes) {
		return errStatus(403, "four_eyes_not_licensed", "Vier-Augen-Freigaben gehören zur Edition Pro")
	}
	hosts, err := fbJSON[[]string](c.row.Str("hosts"), "hosts")
	if err != nil {
		return err
	}
	tags, err := fbJSON[[]string](c.row.Str("tags"), "tags")
	if err != nil {
		return err
	}
	for _, id := range hosts {
		if _, err := g.h.opts.Store.GetEnvironment(ctx, id); err != nil {
			return badRequest("Unbekannter Host: " + truncate(id, 64))
		}
	}
	if slices.ContainsFunc(tags, func(t string) bool { return t == "" || len(t) > 128 }) {
		return badRequest("Ungültiger Tag")
	}
	if rule != store.RuleDeploy && len(hosts)+len(tags) > 0 {
		c.fix("hosts", "[]")
		c.fix("tags", "[]")
	}
	if m := c.row.Int("expiry_minutes"); m < 5 || m > 10080 {
		return badRequest("Ablauf: 5 Minuten bis 7 Tage")
	}
	return nil
}

func (g *fbGuard) checkAppSource(ctx context.Context, c *fbCheck) error {
	if err := g.h.requireGitCatalogs(); err != nil {
		return err
	}
	s, err := g.h.opts.Store.GetAppCatalogSource(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	if err := g.h.applySourceInput(ctx, &s, api.AppCatalogSourceInput{Name: s.Name, Url: s.URL, Ref: &s.Ref, Path: &s.Path,
		CredentialId: &s.CredentialID, PublicKey: &s.PublicKey, Enabled: &s.Enabled}); err != nil {
		return err
	}
	c.fix("url", s.URL)
	c.fix("ref", s.Ref)
	c.fix("path", s.Path)
	c.fix("public_key", s.PublicKey)
	return c.want("name", s.Name)
}

// ---- Notifications and monitoring ----

func (g *fbGuard) checkChannel(ctx context.Context, c *fbCheck) error {
	h := g.h
	ch, err := h.opts.Store.GetNotificationChannel(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	n, err := validChannelName(ch.Name)
	if err != nil {
		return err
	}
	if err := c.want("name", n); err != nil {
		return err
	}
	cfg, err := fbJSON[map[string]any](ch.Config, "config")
	if err != nil {
		return err
	}
	if err := h.applyChannelConfig(&ch, cfg, nil); err != nil {
		return err
	}
	if use, _ := notify.UsesSystemMail(ch.Kind, []byte(ch.Config)); use {
		p, err := requireAccount(ctx)
		if err != nil {
			return err
		}
		if !p.Grants.PlatformAdmin() {
			return errSystemMailPlatformOnly
		}
	}
	c.fix("config", ch.Config)
	c.fix("secret_fields", fbList(ch.SecretFields))
	if len(ch.Secrets) == 0 {
		c.fix("secrets", nil)
	} else {
		c.fix("secrets", ch.Secrets)
	}
	return nil
}

func (g *fbGuard) checkNotificationRule(ctx context.Context, c *fbCheck) error {
	r, err := g.h.opts.Store.GetNotificationRule(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	b := api.NotificationRuleRequest{ChannelId: r.ChannelID, Enabled: &r.Enabled, Environments: &r.Environments, Events: r.Events}
	if r.MinSeverity != "" {
		b.MinSeverity = fbStr[api.NotificationSeverity](r.MinSeverity)
	}
	return g.h.checkRule(ctx, &r, b)
}

func (g *fbGuard) checkAlertRule(ctx context.Context, c *fbCheck) error {
	r, err := g.h.opts.Store.GetAlertRule(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	in := alertInput{envs: &r.Environments, stacks: &r.Stacks, checks: &r.Checks, operator: &r.Operator}
	if r.Quiet != "" {
		q, err := fbJSON[monitoring.Quiet](r.Quiet, "Ruhezeiten")
		if err != nil {
			return err
		}
		in.quiet = &api.AlertQuiet{From: &q.From, To: &q.To, UptimeAlways: &q.UptimeAlways, Weekend: &q.Weekend}
		if q.Weekdays != nil {
			in.quiet.Weekdays = &q.Weekdays
		}
	}
	steps := []api.AlertStep{}
	for _, s := range r.Steps {
		steps = append(steps, api.AlertStep{AfterMinutes: s.AfterMinutes, ChannelId: s.ChannelID})
	}
	in.steps = &steps
	if err := g.h.applyRule(ctx, &r, in); err != nil {
		return err
	}
	c.fix("operator", r.Operator)
	c.fix("threshold", r.Threshold)
	c.fix("environments", fbList(r.Environments))
	c.fix("stacks", fbList(r.Stacks))
	c.fix("checks", fbList(r.Checks))
	c.fix("quiet", r.Quiet)
	if r.Steps == nil {
		r.Steps = []store.AlertStep{}
	}
	c.fix("steps", fbAny(r.Steps))
	return c.want("name", r.Name)
}

func (g *fbGuard) checkUptime(ctx context.Context, c *fbCheck) error {
	u, err := g.h.opts.Store.GetUptimeCheck(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	// An exception the operator made for a check here does not carry over
	// to another target of the file.
	if u.AllowInternal && !g.platform() && (c.old == nil || c.old.Str("target") != u.Target || c.old.Str("kind") != u.Kind) {
		u.AllowInternal = false
		c.fix("allow_internal", false)
	}
	if err := g.h.validateCheck(ctx, &u, g.platform() || u.AllowInternal); err != nil {
		return err
	}
	if u.TimeoutSeconds < 1 || u.TimeoutSeconds > 60 || u.SlowMs < 50 || u.SlowMs > 60000 || u.TLSWarnDays < 1 || u.TLSWarnDays > 90 {
		return badRequest("Zeitlimit, Schwelle oder Zertifikatswarnung liegt außerhalb der Grenzen")
	}
	c.fix("target", u.Target)
	c.fix("expect_status", u.ExpectStatus)
	c.fix("expect_body", u.ExpectBody)
	c.fix("interval_seconds", int64(u.IntervalSeconds))
	c.fix("timeout_seconds", int64(u.TimeoutSeconds))
	c.fix("slow_ms", int64(u.SlowMs))
	c.fix("tls_warn_days", int64(u.TLSWarnDays))
	return c.want("name", u.Name)
}

var fbSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,127}$`)

func (g *fbGuard) checkStatusPage(ctx context.Context, c *fbCheck) error {
	p, err := g.h.opts.Store.GetStatusPage(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	if !fbSlugRE.MatchString(p.Slug) {
		return badRequest("Ungültige Adresse der Statusseite")
	}
	in := api.StatusPageInput{Title: p.Title, Description: &p.Description, Domain: &p.Domain, Enabled: &p.Enabled, Entries: []api.StatusPageEntry{}}
	if p.StackID != "" {
		in.StackId = &p.StackID
	}
	for _, e := range p.Entries {
		in.Entries = append(in.Entries, api.StatusPageEntry{CheckId: e.CheckID, Label: e.Label, Description: ptr(e.Description)})
	}
	if err := g.h.applyPage(ctx, &p, in); err != nil {
		return err
	}
	if p.Entries == nil {
		p.Entries = []store.StatusPageEntry{}
	}
	c.fix("title", p.Title)
	c.fix("description", p.Description)
	c.fix("domain", p.Domain)
	c.fix("entries", fbAny(p.Entries))
	return nil
}

// ---- Backups ----

// fbRepoOfFile reads the address of a backup target of the file.
func fbRepoOfFile(r store.Row) restic.Repository {
	var repo restic.Repository
	_ = json.Unmarshal([]byte(r.Str("config")), &repo)
	repo.Kind = restic.Kind(r.Str("kind"))
	return repo
}

func (g *fbGuard) checkRepository(ctx context.Context, c *fbCheck) error {
	h := g.h
	r, err := h.opts.Store.GetBackupRepository(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	n, err := validBackupName(r.Name)
	if err != nil {
		return err
	}
	if err := c.want("name", n); err != nil {
		return err
	}
	if err := validRepoKind(api.BackupRepositoryKind(r.Kind)); err != nil {
		return err
	}
	if r.EnvironmentID != "" {
		if _, err := h.opts.Store.GetEnvironment(ctx, r.EnvironmentID); err != nil {
			return badRequest("Umgebung nicht gefunden")
		}
	}
	cfg, err := fbJSON[api.BackupRepositoryConfig](r.Config, "config")
	if err != nil {
		return err
	}
	if err := h.applyBackupRepoConfig(ctx, &r, cfg, nil); err != nil {
		return err
	}
	c.fix("config", r.Config)
	c.fix("secret_fields", fbList(r.SecretFields))
	c.fix("password", r.Password)
	if len(r.Secrets) == 0 {
		c.fix("secrets", nil)
	} else {
		c.fix("secrets", r.Secrets)
	}
	return nil
}

func (g *fbGuard) checkPolicy(ctx context.Context, c *fbCheck) error {
	h := g.h
	p, err := h.opts.Store.GetBackupPolicy(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	b := api.BackupPolicyRequest{EnvironmentId: p.EnvironmentID, Name: p.Name, RepositoryId: p.RepositoryID, Tags: &p.Tags, Excludes: &p.Excludes,
		Prune: &p.Prune}
	if b.Sources, err = fbJSON[[]api.BackupSource](p.Sources, "sources"); err != nil {
		return err
	}
	for _, s := range b.Sources {
		if s.Type == api.BackupSourceTypeBindMount && !bindSourceAllowed(deref(s.Path)) {
			return badRequest("Dieser Pfad lässt sich nicht sichern: " + truncate(deref(s.Path), 200))
		}
	}
	hooks, err := fbJSON[[]api.BackupHook](p.Hooks, "hooks")
	if err != nil {
		return err
	}
	b.Hooks = &hooks
	if p.Retention != "" {
		r, err := fbJSON[api.BackupRetention](p.Retention, "retention")
		if err != nil {
			return err
		}
		b.Retention = &r
	}
	perms, err := h.applyPolicyRequest(ctx, &p, b)
	if err != nil {
		return err
	}
	if err := requirePerms(ctx, p.EnvironmentID, perms); err != nil {
		return err
	}
	c.fix("sources", p.Sources)
	c.fix("tags", fbList(p.Tags))
	c.fix("excludes", fbList(p.Excludes))
	c.fix("hooks", p.Hooks)
	c.fix("retention", p.Retention)
	return c.want("name", p.Name)
}

// ---- Domains ----

func (g *fbGuard) checkZone(ctx context.Context, c *fbCheck) error {
	z, err := g.h.opts.Store.GetDNSZone(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	if err := dnsserver.ValidZoneName(z.Name); err != nil || z.Name != strings.ToLower(z.Name) || strings.HasSuffix(z.Name, ".") {
		return badRequest("Ungültiger Name der Zone")
	}
	if z.TTL < 0 || z.TTL > 604800 || z.Serial < 0 || z.Serial > 1<<32-1 {
		return badRequest("TTL oder Seriennummer der Zone ist ungültig")
	}
	if err := g.h.applyZoneInput(&z, zoneInput{mode: &z.Mode, provider: &z.Provider, wildcards: &z.WildcardNames, secondaryIPs: &z.SecondaryIPs,
		v4: &z.TargetIPv4, v6: &z.TargetIPv6, secondaryName: &z.SecondaryName}); err != nil {
		return err
	}
	if err := checkSecondaries(z.TenantID, z.SecondaryIPs); err != nil {
		return err
	}
	// What the assistant may do alone is decided here by a person, never by a
	// file, and not for a zone that now has another access.
	c.fix("assistant_names", false)
	c.fix("wildcard_names", fbList(z.WildcardNames))
	c.fix("target_ipv4", z.TargetIPv4)
	c.fix("target_ipv6", z.TargetIPv6)
	c.fix("secondary_name", z.SecondaryName)
	c.fix("secondary_ips", fbList(z.SecondaryIPs))
	if len(z.TSIGSecret) > 0 {
		c.fix("tsig_secret", z.TSIGSecret)
	}
	if len(c.children["dns_records"]) > 0 && z.Mode != store.DNSModeAuthoritative {
		return badRequest("Einträge gibt es nur in Zonen, für die CON10ER der DNS-Server ist")
	}
	if len(c.children["dns_records"]) > 1000 {
		return badRequest("Zu viele Einträge in dieser Zone (höchstens 1000)")
	}
	return nil
}

func (g *fbGuard) checkRecord(ctx context.Context, c *fbCheck) error {
	z, err := g.h.opts.Store.GetDNSZone(ctx, c.row.Str("zone_id"))
	if err != nil {
		return err
	}
	name := c.row.Str("name")
	if err := dnsserver.ValidRecordName(name); err != nil {
		return badRequest(err.Error())
	}
	rec := dnsserver.Record{Name: name, Type: c.row.Str("type"), TTL: u32(c.row.Int("ttl")), Value: c.row.Str("value")}
	if _, err := dnsserver.ParseRecord(rec, z.Name, u32(int64(z.TTL))); err != nil {
		return badRequest(err.Error())
	}
	c.fix("ttl", int64(rec.TTL))
	c.fix("note", truncate(c.row.Str("note"), 200))
	return nil
}

func (g *fbGuard) checkWildcard(ctx context.Context, c *fbCheck) error {
	if err := g.h.requireFeature(license.WildcardCerts); err != nil {
		return err
	}
	w, err := g.h.opts.Store.GetEdgeWildcard(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	if err := dnsserver.ValidZoneName(w.Domain); err != nil || w.Domain != strings.ToLower(w.Domain) || strings.HasSuffix(w.Domain, ".") {
		return badRequest("Ungültige Domain")
	}
	in := api.EdgeWildcardInput{Method: api.EdgeWildcardMethod(w.Method), Enabled: &w.Enabled}
	// The zone at the provider may already be here under another id: it is found by the domain.
	if w.ZoneID != "" && w.Method != store.WildcardProvider {
		in.ZoneId = &w.ZoneID
	}
	if w.Method == store.WildcardRFC2136 {
		in.Rfc2136 = &api.EdgeWildcardRfc2136Input{Server: w.RFCServer, Zone: &w.RFCZone, KeyName: w.RFCKeyName,
			Algorithm: fbStr[api.EdgeWildcardRfc2136InputAlgorithm](w.RFCAlgorithm)}
	}
	if err := g.h.applyWildcardInput(ctx, &w, in); err != nil {
		return err
	}
	c.fix("zone_id", w.ZoneID)
	c.fix("rfc_server", w.RFCServer)
	c.fix("rfc_zone", w.RFCZone)
	c.fix("rfc_key_name", w.RFCKeyName)
	c.fix("rfc_algorithm", w.RFCAlgorithm)
	if len(w.RFCSecret) == 0 {
		c.fix("rfc_secret", nil)
	}
	return nil
}

func (g *fbGuard) permRoute(ctx context.Context, r store.Row) error {
	_, err := g.h.proxyEnv(ctx, auth.PermProxyManage, r.Str("environment_id"))
	return err
}

func (g *fbGuard) checkRoute(ctx context.Context, c *fbCheck) error {
	env, err := g.h.proxyEnv(ctx, auth.PermProxyManage, c.row.Str("environment_id"))
	if err != nil {
		return err
	}
	r, err := g.h.opts.Store.GetProxyRoute(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	in := api.ProxyRouteInput{Kind: api.ProxyRouteInputKind(r.Kind), Hostname: r.Hostname, PathPrefix: &r.PathPrefix, EntryPort: &r.EntryPort,
		Target: api.ProxyRouteTarget{Kind: api.ProxyRouteTargetKind(r.TargetKind), Port: &r.TargetPort, Project: &r.TargetProject, Service: &r.TargetService},
		Tls:    fbStr[api.ProxyRouteInputTls](r.TLSMode), RouteLogin: &r.RouteLogin, StripPrefix: &r.StripPrefix, LoginMfa: &r.LoginMFA,
		LoginMethod: fbStr[api.ProxyRouteInputLoginMethod](r.LoginMethod), LoginGroups: &r.LoginGroups, RateLimit: &r.RateLimit, Note: &r.Note, Source: &r.Source,
		EnvironmentId: r.EnvironmentID, Enabled: &r.Enabled}
	o := toRoute(r).Options
	in.RedirectHttps, in.Hsts, in.MaxUploadMb, in.BackendHttps, in.Waf = o.RedirectHTTPS, o.HSTS, o.MaxUploadMB, &o.BackendHTTPS, o.WAF
	in.IpAllow, in.Aliases, in.RedirectAliases = &o.IPAllow, &o.Aliases, &o.RedirectAliases
	// The input points into r: check a copy.
	out := r
	if err := g.h.routeFromInput(ctx, in, env, &out); err != nil {
		return err
	}
	for col, v := range map[string]string{"hostname": out.Hostname, "path_prefix": out.PathPrefix, "target_project": out.TargetProject,
		"target_service": out.TargetService} {
		if err := c.want(col, v); err != nil {
			return err
		}
	}
	c.fix("options", out.Options)
	c.fix("strip_prefix", out.StripPrefix)
	c.fix("login_method", out.LoginMethod)
	c.fix("login_groups", fbList(out.LoginGroups))
	c.fix("login_mfa", out.LoginMFA)
	c.fix("note", out.Note)
	return nil
}

func (g *fbGuard) permRouteUser(ctx context.Context, _ store.Row) error {
	p, err := require(ctx, "")
	if err != nil {
		return err
	}
	if !p.Grants.HasAnyEnv(auth.PermProxyManage) {
		return errForbidden
	}
	return nil
}

func (g *fbGuard) checkRouteUser(ctx context.Context, c *fbCheck) error {
	u, err := g.h.opts.Store.GetRouteUser(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	if !routeUserRE.MatchString(u.Username) {
		return badRequest("Ungültiger Benutzername")
	}
	if !auth.ValidPasswordHash(u.PasswordHash) {
		return badRequest("Das Kennwort des Routen-Benutzers hat ein unbekanntes Format")
	}
	if len(u.RouteIDs) == 0 {
		return badRequest("Ein Routen-Benutzer braucht mindestens eine Route")
	}
	_, ids, err := g.h.routeUserRoutes(ctx, u.RouteIDs)
	if err != nil {
		return err
	}
	c.fix("route_ids", fbList(ids))
	c.fix("note", truncate(u.Note, 200))
	return nil
}

// ---- Stacks ----

func (g *fbGuard) checkStack(ctx context.Context, c *fbCheck) error {
	h, r := g.h, c.row
	if _, err := h.opts.Store.GetEnvironment(ctx, r.Str("environment_id")); err != nil {
		return badRequest("Umgebung nicht gefunden")
	}
	if !compose.ValidName(r.Str("name")) {
		return badRequest("Ungültiger Name des Stacks")
	}
	if err := checkStackContent(r.Str("draft_compose"), r.Str("draft_env")); err != nil {
		return err
	}
	if l := r.Str("graph_layout"); l != "" && (len(l) > maxStackFile || !json.Valid([]byte(l))) {
		c.fix("graph_layout", "")
	}
	if a := r.Int("active_revision"); a != 0 &&
		!slices.ContainsFunc(c.children["stack_revisions"], func(v store.Row) bool { return v.Int("revision") == a }) {
		return badRequest("Der ausgerollte Stand des Stacks fehlt in der Datei")
	}
	if c.old != nil {
		return nil
	}
	// The stacks of the file count already: leave out as many as are over.
	t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), c.tenant)
	if err != nil || t.QuotaStacks <= 0 {
		return nil //nolint:nilerr // no tenant row: no quota
	}
	usage, err := h.opts.Store.TenantUsages(store.Unscoped(ctx))
	if err != nil {
		return err
	}
	if usage[t.ID].Stacks-g.quota[t.ID] > t.QuotaStacks {
		g.quota[t.ID]++
		return errQuota(fmt.Sprintf("Das Stack-Kontingent des Mandanten %s ist ausgeschöpft (%d Stacks)", t.Name, t.QuotaStacks))
	}
	return nil
}

func (g *fbGuard) checkRevision(_ context.Context, c *fbCheck) error {
	if c.row.Int("revision") < 1 {
		return badRequest("Ungültige Versionsnummer")
	}
	return checkStackContent(c.row.Str("compose"), c.row.Str("env"))
}

func (g *fbGuard) checkStackSecret(ctx context.Context, c *fbCheck) error {
	h, name := g.h, c.row.Str("name")
	if !compose.ValidSecretName(name) {
		return badRequest("Ungültiger Name eines Secrets: " + truncate(name, 64))
	}
	if len(c.row.Bytes("value")) > 65536+64 {
		return badRequest("Das Secret " + name + " ist zu lang")
	}
	id := c.row.Str("vault_entry_id")
	if id == "" {
		return nil
	}
	if slices.ContainsFunc(c.it.targetChildren["stack_secrets"], func(o store.Row) bool {
		return c.it.Action == fbActReplace && o.Str("name") == name && o.Str("vault_entry_id") == id && o.Str("vault_field") == c.row.Str("vault_field")
	}) {
		return nil // linked before the import
	}
	p, err := requireAccount(ctx)
	if err != nil {
		return err
	}
	sec, _, err := h.linkStackSecret(ctx, p, store.Stack{ID: c.row.Str("stack_id")}, name, id, c.row.Str("vault_field"))
	if err != nil {
		return err
	}
	c.fix("vault_field", sec.VaultField)
	return nil
}

func (g *fbGuard) checkStackGit(ctx context.Context, c *fbCheck) error {
	h := g.h
	s, err := h.opts.Store.GetStack(ctx, c.row.Str("stack_id"))
	if err != nil {
		return err
	}
	p, err := requireEnv(ctx, auth.PermGitManage, s.EnvironmentID)
	if err != nil {
		return err
	}
	sg, err := h.opts.Store.GetStackGit(ctx, s.ID)
	if err != nil {
		return err
	}
	if err := checkRepoURL(sg.RepoURL); err != nil {
		return err
	}
	if err := gitsync.ValidateURL(sg.RepoURL, h.opts.GitAllowFile); err != nil {
		return badRequest("Ungültige Repository-URL: " + err.Error())
	}
	if sg.Ref != "" && (!refRE.MatchString(sg.Ref) || strings.Contains(sg.Ref, "..") || strings.HasPrefix(sg.Ref, "-") ||
		strings.HasPrefix(sg.Ref, "/") || strings.HasSuffix(sg.Ref, "/")) {
		return badRequest("Ungültiger Branch- oder Tag-Name")
	}
	path, err := gitsync.CleanPath(sg.ComposePath)
	if err != nil {
		return badRequest("Pfad der Compose-Datei: " + err.Error())
	}
	c.fix("compose_path", path)
	if sg.EnvPath != "" {
		if path, err = gitsync.CleanPath(sg.EnvPath); err != nil {
			return badRequest("Pfad der .env-Datei: " + err.Error())
		}
		c.fix("env_path", path)
	}
	if sg.PollIntervalSeconds != 0 && (sg.PollIntervalSeconds < gitMinPoll || sg.PollIntervalSeconds > gitMaxPoll) {
		return badRequest(fmt.Sprintf("Abfrageintervall: 0 (aus) oder %d bis %d Sekunden", gitMinPoll, gitMaxPoll))
	}
	if sg.CredentialID == "" {
		return nil
	}
	if strings.HasPrefix(strings.ToLower(sg.RepoURL), "http://") {
		return badRequest("Zugangsdaten werden nicht über unverschlüsseltes HTTP gesendet")
	}
	if _, err := h.opts.Store.GetGitCredential(ctx, sg.CredentialID); err != nil {
		return badRequest("Unbekannte Git-Zugangsdaten")
	}
	same := c.it.Action == fbActReplace && slices.ContainsFunc(c.it.targetChildren["stack_git"], func(o store.Row) bool {
		return o.Str("credential_id") == sg.CredentialID && o.Str("repo_url") == sg.RepoURL
	})
	if !same && !p.Grants.Has(auth.PermGitManage) {
		return errStatus(403, "forbidden", "Git-Zugangsdaten zuweisen erfordert git:manage global")
	}
	return nil
}

func (g *fbGuard) checkStackDomain(_ context.Context, c *fbCheck) error {
	d := c.row.Str("domain")
	if d != "" && (normDomain(d) != d || !validHostname(d)) {
		return badRequest("Ungültige Domain des Stacks")
	}
	if _, err := fbJSON[[]savedChoice](c.row.Str("choices"), "Domains"); err != nil {
		return err
	}
	_, err := fbJSON[[]string](c.row.Str("keep_ports"), "Ports")
	return err
}

func (g *fbGuard) checkAppInstall(_ context.Context, c *fbCheck) error {
	if p := c.row.Str("params"); p != "" && (len(p) > maxStackFile || !json.Valid([]byte(p))) {
		return badRequest("Ungültige Angaben der App")
	}
	switch c.row.Str("setup_state") {
	case "", store.AppSetupPending, store.AppSetupKept, store.AppSetupOpen:
	default:
		return badRequest("Ungültige Angaben der App")
	}
	return nil
}

// ---- Schedules ----

func (g *fbGuard) checkSchedule(ctx context.Context, c *fbCheck) error {
	h := g.h
	s, err := h.opts.Store.GetSchedule(ctx, c.row.Str("id"))
	if err != nil {
		return err
	}
	k, ok := h.kinds[s.JobType]
	if !ok {
		return badRequest("Unbekannter Job-Typ: " + truncate(s.JobType, 64))
	}
	if _, err := h.opts.Store.GetEnvironment(ctx, s.EnvironmentID); err != nil {
		return envNotFound(err)
	}
	target := json.RawMessage(s.Target)
	if !json.Valid(target) {
		return badRequest("Ziel des Zeitplans: ungültiges JSON")
	}
	if _, err := h.checkJobPerms(ctx, k, s.EnvironmentID, target); err != nil {
		return err
	}
	n, err := validScheduleName(s.Name)
	if err != nil {
		return err
	}
	norm, _, err := k.prepare(ctx, s.EnvironmentID, target)
	if err != nil {
		return err
	}
	s.Cron = strings.TrimSpace(s.Cron)
	if err := checkScheduleTiming(&s, time.Now().UTC()); err != nil {
		return err
	}
	c.fix("target", string(norm))
	c.fix("cron", s.Cron)
	c.fix("timezone", s.Timezone)
	c.fix("next_run_at", nil)
	if s.NextRunAt != nil {
		c.fix("next_run_at", s.NextRunAt.UnixMicro())
	}
	return c.want("name", n)
}
