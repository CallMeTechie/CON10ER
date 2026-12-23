package auth

import (
	"maps"
	"regexp"
	"slices"
)

// Built-in roles. They are created at start (EnsureRoles) and can be edited
// like custom roles, except that the administrator role always keeps every
// permission (apart from host:shell).
const (
	RoleAdministrator = "administrator"
	RoleOperator      = "operator"
	RoleDeployer      = "deployer"
	RoleViewer        = "viewer"
	RoleAuditor       = "auditor"
	RoleAssistant     = "assistant"
)

// Permissions.
const (
	PermEnvironmentRead    = "environment:read"
	PermContainerRead      = "container:read"
	PermContainerLogs      = "container:logs"
	PermContainerStart     = "container:start"
	PermContainerStop      = "container:stop"
	PermContainerRestart   = "container:restart"
	PermContainerKill      = "container:kill"
	PermContainerPause     = "container:pause"
	PermContainerRemove    = "container:remove"
	PermContainerExec      = "container:exec"
	PermEnvironmentManage  = "environment:manage"
	PermStackRead          = "stack:read"
	PermStackWrite         = "stack:write"
	PermStackDeploy        = "stack:deploy"
	PermStackSecretsRead   = "stack:secrets.read"
	PermImageRead          = "image:read"
	PermImageManage        = "image:manage"
	PermNetworkRead        = "network:read"
	PermNetworkManage      = "network:manage"
	PermVolumeRead         = "volume:read"
	PermVolumeManage       = "volume:manage"
	PermAuditRead          = "audit:read"
	PermAuditReveal        = "audit:reveal"
	PermUserManage         = "user:manage"
	PermRoleManage         = "role:manage"
	PermTokenManage        = "token:manage"
	PermSettingsManage     = "settings:manage"
	PermHostShell          = "host:shell"
	PermGitRead            = "git:read"
	PermGitManage          = "git:manage"
	PermJobRead            = "job:read"
	PermJobManage          = "job:manage"
	PermScanRead           = "scan:read"
	PermScanRun            = "scan:run"
	PermNotificationRead   = "notification:read"
	PermNotificationManage = "notification:manage"
	PermFileRead           = "file:read"
	PermFileWrite          = "file:write"
	PermBackupRead         = "backup:read"
	PermBackupRun          = "backup:run"
	PermBackupManage       = "backup:manage"
	PermBackupRestore      = "backup:restore"
	PermBackupFullExport   = "backup:full-export"
	PermBackupFullImport   = "backup:full-import"
	PermApprovalDecide     = "approval:decide"
	PermAssistantUse       = "assistant:use"
	PermAssistantManage    = "assistant:manage"
	PermScanPolicy         = "scan:policy"
	PermScanOverride       = "scan:override"
	PermScanBook           = "scan:book"
	PermRegistryManage     = "registry:manage"
	PermSystemUpdate       = "system:update"
	PermSwarmRead          = "swarm:read"
	PermSwarmManage        = "swarm:manage"
	PermProxyRead          = "proxy:read"
	PermProxyManage        = "proxy:manage"
	PermDNSRead            = "dns:read"
	PermDNSManage          = "dns:manage"
	PermTenantManage       = "tenant:manage"
	PermApprovalManage     = "approval:manage"
	PermMonitoringRead     = "monitoring:read"
	PermMonitoringManage   = "monitoring:manage"
	PermVaultRead          = "vault:read"
	PermVaultManage        = "vault:manage"
	PermSupportViewAs      = "support:viewas"
	PermCloudManage        = "cloud:manage"
)

// CloudTenantPermissions are the platform permissions that take effect in
// tenant bindings of a CON10ER Cloud tenant (0.11.0): its administrators
// connect their own hosts through the agent.
var CloudTenantPermissions = []string{PermEnvironmentManage}

// Permission scopes.
const (
	// ScopeGlobal permissions only take effect in global bindings.
	ScopeGlobal = "global"
	// ScopeEnvironment permissions work globally and per environment.
	ScopeEnvironment = "environment"
	// ScopeEnvironmentOnly permissions only take effect in environment-scoped bindings.
	ScopeEnvironmentOnly = "environmentOnly"
	// ScopePlatform permissions only take effect in global bindings (no
	// tenant): they act on the whole instance, across tenants (M35).
	ScopePlatform = "platform"
)

// PermissionInfo describes a permission for the API.
type PermissionInfo struct {
	Name        string
	Description string
	Scope       string
}

// Catalog lists every permission known to the server.
var Catalog = []PermissionInfo{
	{PermEnvironmentRead, "Umgebungen und Host-Statistiken sehen", ScopeEnvironment},
	{PermEnvironmentManage, "Umgebungen (Hosts) anlegen, umbenennen, registrieren und entfernen (Plattform: Hosts gehören genau einem Mandanten)", ScopePlatform},
	{PermContainerRead, "Container und ihre Statistiken sehen", ScopeEnvironment},
	{PermContainerLogs, "Container-Logs lesen und herunterladen", ScopeEnvironment},
	{PermContainerStart, "Container starten", ScopeEnvironment},
	{PermContainerStop, "Container stoppen", ScopeEnvironment},
	{PermContainerRestart, "Container neu starten", ScopeEnvironment},
	{PermContainerKill, "Container hart beenden", ScopeEnvironment},
	{PermContainerPause, "Container pausieren und fortsetzen", ScopeEnvironment},
	{PermContainerRemove, "Container entfernen", ScopeEnvironment},
	{PermContainerExec, "Terminal in Containern öffnen", ScopeEnvironment},
	{PermStackRead, "Stacks, Revisionen und Vorgänge sehen", ScopeEnvironment},
	{PermStackWrite, "Stacks anlegen und bearbeiten, Secrets setzen", ScopeEnvironment},
	{PermStackDeploy, "Stacks deployen, starten, stoppen und löschen", ScopeEnvironment},
	{PermStackSecretsRead, "Werte von Stack-Secrets anzeigen", ScopeEnvironment},
	{PermGitRead, "Git-Quellen von Stacks und Namen der Git-Zugangsdaten sehen", ScopeEnvironment},
	{PermGitManage, "Stacks mit Git verbinden, abgleichen und Webhooks verwalten; global: Git-Zugangsdaten verwalten", ScopeEnvironment},
	{PermVaultRead, "Tresor sehen: Einträge (ohne Werte), Verwendung und Nutzungsprotokoll", ScopeGlobal},
	{PermVaultManage, "Tresor verwalten: Einträge anlegen, ändern, Werte setzen und erneuern, löschen, in Stack-Secrets verwenden (Werte bleiben unlesbar)", ScopeGlobal},
	{PermFileRead, "Dateien in Containern und Volumes durchsuchen, lesen und herunterladen", ScopeEnvironment},
	{PermFileWrite, "Dateien in Containern und Volumes schreiben, hochladen, anlegen, umbenennen und löschen", ScopeEnvironment},
	{PermJobRead, "Jobs, ihre Logs und Zeitpläne sehen", ScopeEnvironment},
	{PermJobManage, "Jobs starten und abbrechen, Zeitpläne verwalten (zusätzlich zum Recht der jeweiligen Aktion)", ScopeEnvironment},
	{PermScanRead, "Schwachstellen-Scans und Befunde sehen", ScopeEnvironment},
	{PermScanRun, "Schwachstellen-Scans starten und löschen", ScopeEnvironment},
	{PermScanPolicy, "Scan-Richtlinien für Deploys und Ausnahmen verwalten (Plattform)", ScopePlatform},
	{PermScanOverride, "Deploy trotz blockierender Scan-Richtlinie ausführen (mit Begründung im Audit-Log)", ScopeEnvironment},
	{PermScanBook, "Scanner-Module des Mandanten zum Preis des Betreibers buchen und kündigen (mit Audit-Log)", ScopeGlobal},
	{PermRegistryManage, "Zugangsdaten für Registries verwalten und testen (Plattform)", ScopePlatform},
	{PermBackupRead, "Backup-Richtlinien, Snapshots und Backup-Ziele (ohne Secrets) sehen, Snapshots durchsuchen", ScopeEnvironment},
	{PermBackupRun, "Sicherungen, Prüfungen und Aufräumläufe von Backup-Zielen starten", ScopeEnvironment},
	{PermBackupManage, "Backup-Richtlinien verwalten; global: Backup-Ziele (Repositories) verwalten", ScopeEnvironment},
	{PermBackupRestore, "Snapshots wiederherstellen, auch in bestehende Volumes", ScopeEnvironment},
	{PermBackupFullExport, "Komplettsicherung: den ganzen Mandanten oder Teile in eine verschlüsselte Datei sichern, herunterladen, Sicherungsschlüssel und Zeitplan verwalten", ScopeGlobal},
	{PermBackupFullImport, "Komplettsicherung: Sicherungsdateien einspielen (mit Vorschau und Sicherungspunkt) und Importe rückgängig machen", ScopeGlobal},
	{PermSwarmRead, "Swarm-Nodes, Services, Tasks, Stacks, Configs und Secrets (ohne Werte) sehen", ScopeEnvironment},
	{PermSwarmManage, "Swarm-Services anlegen, skalieren, aktualisieren, zurückrollen und entfernen, Nodes umschalten, Configs und Secrets anlegen und entfernen", ScopeEnvironment},
	{PermProxyRead, "Domains, GateControl, Gateways und Zertifikate sehen, Zugriffslog aus GateControl lesen", ScopeEnvironment},
	{PermProxyManage, "Gateways einrichten, Routen (Domains) anlegen, ändern und löschen, Zertifikate erneut anfordern, abgleichen; global: GateControl verbinden und trennen, Standards für neue Routen", ScopeEnvironment},
	{PermDNSRead, "DNS-Zonen, ihre Einträge und Prüfergebnisse sehen (ohne Tokens und Schlüssel)", ScopeGlobal},
	{PermDNSManage, "DNS-Zonen einrichten und ändern, Anbieter-Tokens und Einträge verwalten, TSIG-Schlüssel anzeigen", ScopeGlobal},
	{PermImageRead, "Images sehen", ScopeEnvironment},
	{PermImageManage, "Images laden und entfernen", ScopeEnvironment},
	{PermNetworkRead, "Netzwerke sehen", ScopeEnvironment},
	{PermNetworkManage, "Netzwerke entfernen", ScopeEnvironment},
	{PermVolumeRead, "Volumes sehen", ScopeEnvironment},
	{PermVolumeManage, "Volumes entfernen", ScopeEnvironment},
	{PermAuditRead, "Audit-Log lesen und Terminal-Aufzeichnungen abspielen", ScopeGlobal},
	{PermAuditReveal, "Verdeckte Namen, E-Mail- und IP-Adressen im Audit-Log aufdecken und löschen (jedes Aufdecken steht im Audit-Log)", ScopeGlobal},
	{PermNotificationRead, "Benachrichtigungskanäle und -regeln sehen (ohne Secrets)", ScopeGlobal},
	{PermMonitoringRead, "Uptime-Checks, Alarmregeln, Vorfälle und Statusseiten sehen (den Verlauf von Hosts und Containern zeigen environment:read und container:read)", ScopeGlobal},
	{PermMonitoringManage, "Uptime-Checks, Alarmregeln und Statusseiten anlegen, ändern und löschen, Vorfälle bestätigen", ScopeGlobal},
	{PermNotificationManage, "Benachrichtigungskanäle und -regeln verwalten und testen", ScopeGlobal},
	{PermUserManage, "Benutzer und Gruppen verwalten", ScopeGlobal},
	{PermRoleManage, "Rollen und Rollenbindungen verwalten", ScopeGlobal},
	{PermTokenManage, "Dienstkonten und alle API-Tokens verwalten", ScopeGlobal},
	{PermApprovalDecide, "Freigabe-Anfragen (Pläne) freigeben oder ablehnen; zusätzlich nötig sind die Rechte jedes Schritts", ScopeEnvironment},
	{PermAssistantUse, "Den eingebauten KI-Chat benutzen (der Assistent erhält höchstens die Rechte des Benutzers und der Rolle Assistent)", ScopeGlobal},
	{PermAssistantManage, "KI-Assistent des Mandanten einstellen: Not-Aus, Freigabestufen, Werkzeuge, Ausführungsregeln und Wartungsfenster (die KI-Anbindung stellt der Betreiber ein)", ScopeGlobal},
	{PermSettingsManage, "Sicherheitseinstellungen ändern, z. B. Host-Terminal freischalten, Anmeldung oder HTTPS im Server einrichten (Plattform)", ScopePlatform},
	{PermSystemUpdate, "Nach Updates suchen, CON10ER-Server und Agenten aktualisieren (Plattform)", ScopePlatform},
	{PermApprovalManage, "Vier-Augen-Regeln des Mandanten festlegen und Freigebende im Benutzerprofil bestimmen", ScopeGlobal},
	{PermSupportViewAs, "Ansicht übernehmen: CON10ER für begrenzte Zeit so sehen wie ein Mandanten-Admin, ein Benutzer oder ein Provider (mit Grund, im Audit-Log; Plattform)", ScopePlatform},
	{PermTenantManage, "Mandanten anlegen, ändern und sperren, Kontingente, Hosts zuweisen, eigene IPs (Plattform-Administrator)", ScopePlatform},
	{PermCloudManage, "CON10ER Cloud: Cloud-Mandanten über die Cloud-Schnittstelle anlegen, ändern, sperren und löschen (für das Dienstkonto des Shops; Plattform)", ScopePlatform},
	{PermHostShell, "Shell direkt auf dem Docker-Host öffnen (nur pro Umgebung bindbar)", ScopeEnvironmentOnly},
}

// KnownPermission reports whether p is in the catalog.
func KnownPermission(p string) bool { return PermissionScope(p) != "" }

// PermissionScope returns the scope of a permission ("" if unknown).
func PermissionScope(p string) string {
	for _, i := range Catalog {
		if i.Name == p {
			return i.Scope
		}
	}
	return ""
}

// BuiltinRole is the default definition of a built-in role.
type BuiltinRole struct {
	Name        string
	Description string
	Permissions []string
}

var (
	readPerms = []string{PermEnvironmentRead, PermContainerRead, PermStackRead, PermImageRead, PermNetworkRead, PermVolumeRead,
		PermGitRead, PermJobRead, PermScanRead, PermBackupRead, PermSwarmRead, PermProxyRead, PermDNSRead, PermMonitoringRead, PermVaultRead}
	opPerms = []string{PermContainerLogs, PermContainerStart, PermContainerStop, PermContainerRestart, PermContainerKill,
		PermContainerPause, PermContainerRemove, PermContainerExec, PermStackWrite, PermStackDeploy, PermImageManage,
		PermNetworkManage, PermVolumeManage, PermGitManage, PermJobManage, PermScanRun, PermBackupRun, PermBackupManage,
		PermBackupRestore, PermSwarmManage, PermProxyManage, PermVaultManage}
)

// assistantAdminPerms are the management permissions the assistant role holds on top
// of the operator set (M24). Access control (users, roles, tokens, identity providers),
// the assistant's own settings and host shells stay excluded; changes still need a plan.
var assistantAdminPerms = []string{PermNotificationRead, PermNotificationManage, PermRegistryManage, PermScanPolicy,
	PermEnvironmentManage, PermSystemUpdate, PermSettingsManage, PermDNSManage, PermMonitoringManage}

// AdministratorPermissions returns every permission except host:shell.
func AdministratorPermissions() []string {
	var out []string
	for _, i := range Catalog {
		if i.Scope != ScopeEnvironmentOnly {
			out = append(out, i.Name)
		}
	}
	return sorted(out)
}

// BuiltinRoles returns the default definitions of the built-in roles.
func BuiltinRoles() []BuiltinRole {
	return []BuiltinRole{
		{RoleAdministrator, "Alles inklusive Benutzer, Rollen und Einstellungen (ohne Host-Terminal)", AdministratorPermissions()},
		{RoleOperator, "Hosts, Container, Stacks und Jobs betreiben; keine Benutzerverwaltung", sorted(concat(readPerms, opPerms,
			[]string{PermNotificationRead, PermFileRead, PermFileWrite, PermApprovalDecide, PermAssistantUse, PermMonitoringManage}))},
		{RoleDeployer, "Stacks bearbeiten und deployen, sonst nur lesen; kein Terminal", sorted(concat(readPerms,
			[]string{PermContainerLogs, PermStackWrite, PermStackDeploy, PermGitManage, PermVaultManage, PermFileRead}))},
		{RoleViewer, "Nur lesen, keine Secrets", sorted(concat(readPerms, []string{PermContainerLogs}))},
		{RoleAuditor, "Audit-Log und Terminal-Aufzeichnungen, sonst nur lesen", sorted(concat(readPerms, []string{PermAuditRead}))},
		{RoleAssistant, "Für Dienstkonten von KI-Assistenten: verwaltet Hosts, Container, Stacks, Backups, Jobs, Git, Registries, Scan-Richtlinien, Benachrichtigungen, DNS, HTTPS und Updates – jede Änderung nur als Plan mit Freigabe; ohne Terminal, Dateizugriff, Secret-Werte und Zugriffsverwaltung",
			sorted(slices.DeleteFunc(concat(readPerms, opPerms, assistantAdminPerms), func(p string) bool {
				// Changes to the vault are not delegated to AI accounts (0.5.0).
				return p == PermContainerExec || p == PermVaultManage
			}))},
	}
}

// IsBuiltinRole reports whether name is a built-in role.
func IsBuiltinRole(name string) bool {
	return slices.ContainsFunc(BuiltinRoles(), func(r BuiltinRole) bool { return r.Name == name })
}

func concat(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func sorted(s []string) []string {
	slices.Sort(s)
	return slices.Compact(s)
}

var roleNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidRoleName reports whether n can name a role.
func ValidRoleName(n string) bool { return roleNameRE.MatchString(n) }

// Grants are the effective permissions of a principal in its active tenant.
type Grants struct {
	global map[string]bool
	env    map[string]map[string]bool
	// tenant is the active tenant ("" for the platform view or legacy grants).
	tenant string
	// envs are the hosts of the active tenant; nil allows every host
	// (platform view, legacy grants).
	envs map[string]bool
	// limited is set when envs was narrowed to a list (LimitEnvironments).
	limited bool
	// platformAdmin is set when a global binding grants tenant:manage.
	platformAdmin bool
	// RequireMFA is set when any role of the user requires a second factor.
	RequireMFA bool
	// MFASetupRequired is set when RequireMFA holds but the user has no second factor yet.
	MFASetupRequired bool
}

// RoleSet maps role names to the data needed to compute grants.
type RoleSet map[string]RoleData

// RoleData is the part of a role needed to compute grants.
type RoleData struct {
	Permissions []string
	RequireMFA  bool
}

// Binding is a role granted globally (Global), in a tenant (TenantID) or
// for one environment.
type Binding struct {
	Role          string
	EnvironmentID string
	TenantID      string
	Global        bool
}

// ComputeGrants combines a role and bindings without tenants: the role and
// every binding without environment count as global (platform) bindings.
// It serves fixed role sets such as the assistant role.
func ComputeGrants(roles RoleSet, globalRole string, bindings []Binding) *Grants {
	all := []Binding{{Role: globalRole, Global: true}}
	for _, b := range bindings {
		b.Global = b.EnvironmentID == ""
		all = append(all, b)
	}
	return computeGrants(roles, all, "", nil)
}

// TenantGrantInput describes a principal for ComputeTenantGrants.
type TenantGrantInput struct {
	// HomeRole is users.role: the role of the user in HomeTenant.
	HomeRole   string
	HomeTenant string
	Bindings   []Binding
	// ActiveTenant is the tenant the request works in; "" is the platform
	// view (only meaningful for platform administrators).
	ActiveTenant string
	// EnvTenants maps every host to its tenant.
	EnvTenants map[string]string
	// TenantPlatform are platform permissions that also take effect in
	// bindings of ActiveTenant (CloudTenantPermissions for cloud tenants).
	TenantPlatform []string
}

// ComputeTenantGrants computes the permissions of a principal in its
// active tenant (M35): global bindings apply in every tenant, the home role
// and tenant bindings only in their tenant, environment bindings only for
// hosts of the active tenant. Platform permissions only come from global
// bindings. In a tenant, only hosts of that tenant are reachable.
func ComputeTenantGrants(roles RoleSet, in TenantGrantInput) *Grants {
	all := []Binding{{Role: in.HomeRole, TenantID: in.HomeTenant}}
	all = append(all, in.Bindings...)
	var active []Binding
	for _, b := range all {
		switch {
		case b.Global:
			active = append(active, b)
		case b.EnvironmentID != "":
			if in.ActiveTenant == "" || in.EnvTenants[b.EnvironmentID] == in.ActiveTenant {
				active = append(active, b)
			}
		case b.TenantID != "" && b.TenantID == in.ActiveTenant:
			active = append(active, b)
		}
	}
	var envs map[string]bool
	if in.ActiveTenant != "" {
		envs = map[string]bool{}
		for id, t := range in.EnvTenants {
			if t == in.ActiveTenant {
				envs[id] = true
			}
		}
	}
	return computeGrants(roles, active, in.ActiveTenant, envs, in.TenantPlatform...)
}

func computeGrants(roles RoleSet, bindings []Binding, tenant string, envs map[string]bool, tenantPlatform ...string) *Grants {
	g := &Grants{global: map[string]bool{}, env: map[string]map[string]bool{}, tenant: tenant, envs: envs}
	for _, b := range bindings {
		r, ok := roles[b.Role]
		if !ok {
			continue
		}
		g.RequireMFA = g.RequireMFA || r.RequireMFA
		for _, p := range r.Permissions {
			scope := PermissionScope(p)
			switch {
			case b.EnvironmentID == "" && scope == ScopePlatform:
				if b.Global {
					g.global[p] = true
					if p == PermTenantManage {
						g.platformAdmin = true
					}
				} else if b.TenantID != "" && b.TenantID == tenant && slices.Contains(tenantPlatform, p) {
					g.global[p] = true
				}
			case b.EnvironmentID == "" && (scope == ScopeGlobal || scope == ScopeEnvironment):
				g.global[p] = true
			case b.EnvironmentID != "" && (scope == ScopeEnvironment || scope == ScopeEnvironmentOnly):
				if envs != nil && !envs[b.EnvironmentID] {
					continue
				}
				if g.env[b.EnvironmentID] == nil {
					g.env[b.EnvironmentID] = map[string]bool{}
				}
				g.env[b.EnvironmentID][p] = true
			}
		}
	}
	return g
}

// Restrict limits the grants to the given permissions (an API token's scope).
// An empty list leaves the grants unchanged.
func (g *Grants) Restrict(perms []string) {
	if len(perms) == 0 {
		return
	}
	keep := func(m map[string]bool) {
		for p := range m {
			if !slices.Contains(perms, p) {
				delete(m, p)
			}
		}
	}
	keep(g.global)
	for _, m := range g.env {
		keep(m)
	}
	if !g.global[PermTenantManage] {
		g.platformAdmin = false
	}
}

// Has reports whether perm is granted globally.
func (g *Grants) Has(perm string) bool { return g != nil && g.global[perm] }

// HasEnv reports whether perm is granted for an environment, globally or by
// an environment-scoped binding. Hosts of other tenants never pass.
func (g *Grants) HasEnv(perm, envID string) bool {
	if g == nil {
		return false
	}
	if envID != "" && !g.AllowsEnv(envID) {
		return false
	}
	return g.global[perm] || g.env[envID][perm]
}

// AllowsEnv reports whether a host belongs to the active tenant (always
// true in the platform view).
func (g *Grants) AllowsEnv(envID string) bool {
	return g != nil && (g.envs == nil || g.envs[envID])
}

// Tenant returns the active tenant ("" in the platform view).
func (g *Grants) Tenant() string {
	if g == nil {
		return ""
	}
	return g.tenant
}

// PlatformAdmin reports whether a global binding grants tenant:manage.
func (g *Grants) PlatformAdmin() bool { return g != nil && g.platformAdmin }

// Global returns the sorted global permissions.
func (g *Grants) Global() []string {
	return sorted(slices.Collect(maps.Keys(g.global)))
}

// Environments returns, per environment with scoped bindings, the sorted
// permissions effective there (global ones included).
func (g *Grants) Environments() map[string][]string {
	out := map[string][]string{}
	for id, m := range g.env {
		set := maps.Clone(m)
		maps.Copy(set, g.global)
		out[id] = sorted(slices.Collect(maps.Keys(set)))
	}
	return out
}

// Covers reports whether the grants hold every permission in perms
// globally. It stops users from handing out rights they do not hold.
// host:shell is never global and is ignored here.
func (g *Grants) Covers(perms []string) bool {
	return g.CoversIn(perms, true)
}

// CoversIn is Covers for a binding scope: platform permissions only count
// for global bindings (in a tenant binding they have no effect).
func (g *Grants) CoversIn(perms []string, global bool) bool {
	for _, p := range perms {
		scope := PermissionScope(p)
		if scope == ScopeEnvironmentOnly || (scope == ScopePlatform && !global) {
			continue
		}
		if !g.Has(p) {
			return false
		}
	}
	return true
}

// Intersect returns the permissions both g and o grant: globally where
// both hold a permission globally, per environment where both hold it for
// that environment (globally or by binding). It limits the built-in chat
// to what the user and the assistant role may both do.
func (g *Grants) Intersect(o *Grants) *Grants {
	out := &Grants{global: map[string]bool{}, env: map[string]map[string]bool{}}
	if g == nil || o == nil {
		return out
	}
	out.RequireMFA, out.MFASetupRequired = g.RequireMFA, g.MFASetupRequired
	out.tenant, out.envs, out.limited = g.tenant, g.envs, g.limited || o.limited
	if o.envs != nil {
		out.tenant, out.envs = o.tenant, o.envs
	}
	out.platformAdmin = g.platformAdmin && o.platformAdmin
	for p := range g.global {
		if o.global[p] {
			out.global[p] = true
		}
	}
	envs := map[string]bool{}
	for id := range g.env {
		envs[id] = true
	}
	for id := range o.env {
		envs[id] = true
	}
	for id := range envs {
		cand := maps.Clone(g.env[id])
		if cand == nil {
			cand = map[string]bool{}
		}
		maps.Copy(cand, g.global)
		for p := range cand {
			if out.global[p] || !o.HasEnv(p, id) {
				continue
			}
			if out.env[id] == nil {
				out.env[id] = map[string]bool{}
			}
			out.env[id][p] = true
		}
	}
	return out
}

// HasAnyEnv reports whether perm is granted globally or for at least one
// environment.
func (g *Grants) HasAnyEnv(perm string) bool {
	if g == nil {
		return false
	}
	if g.global[perm] {
		return true
	}
	for _, m := range g.env {
		if m[perm] {
			return true
		}
	}
	return false
}

// ReadOnlyPermissions are the permissions of a reading assistant: see
// everything a viewer sees, including container logs and notifications,
// but change nothing (not even as a plan).
func ReadOnlyPermissions() []string {
	return sorted(concat(readPerms, []string{PermContainerLogs, PermNotificationRead}))
}

// LimitEnvironments narrows g to the given environments: hosts outside the
// list do not exist for g, like hosts of another tenant. An empty list
// leaves g unchanged.
func (g *Grants) LimitEnvironments(ids []string) {
	if g == nil || len(ids) == 0 {
		return
	}
	allowed := map[string]bool{}
	for _, id := range ids {
		if g.envs == nil || g.envs[id] {
			allowed[id] = true
		}
	}
	for id := range g.env {
		if !allowed[id] {
			delete(g.env, id)
		}
	}
	g.envs, g.limited = allowed, true
}

// Limited reports whether g only holds for a fixed list of environments.
func (g *Grants) Limited() bool { return g != nil && g.limited }

// Join adds a host that the active tenant got during the request. It reports
// whether g may use it: not with a fixed list of environments.
func (g *Grants) Join(envID string) bool {
	if g == nil || g.limited && !g.envs[envID] {
		return false
	}
	if g.envs != nil && !g.envs[envID] {
		envs := maps.Clone(g.envs)
		envs[envID] = true
		g.envs = envs
	}
	return true
}
