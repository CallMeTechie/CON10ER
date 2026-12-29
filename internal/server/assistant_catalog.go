package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/notify"
)

// The tool catalog of M24: one tool per operation of the API, except the
// operations listed in excludedOperations. TestToolInventory fails when an
// operation is neither covered nor excluded, and writes
// docs/assistent-werkzeuge.md.
//
// Runtimes: the tools work on every environment through the API; tools of
// further runtimes (e.g. Swarm services, Kubernetes workloads) are added to
// apiToolCatalog with their operations in the same way.

// specOpt adjusts an apiToolSpec.
type specOpt func(*apiToolSpec)

func withRisk(r api.PlanStepRisk) specOpt { return func(s *apiToolSpec) { s.risk = r } }
func withSecrets(p ...string) specOpt     { return func(s *apiToolSpec) { s.secrets = p } }
func withDrop(p ...string) specOpt        { return func(s *apiToolSpec) { s.drop = p } }
func withDesc(d string) specOpt           { return func(s *apiToolSpec) { s.description = d } }
func withCategory(c string) specOpt       { return func(s *apiToolSpec) { s.category = c } }
func withSecretsFn(f func(map[string]any) []string) specOpt {
	return func(s *apiToolSpec) { s.secretsFn = f }
}
func withCheck(f func(context.Context, *handlers, map[string]any) error) specOpt {
	return func(s *apiToolSpec) { s.check = f }
}
func withResult(f func(context.Context, *handlers, map[string]any, any) (any, error)) specOpt {
	return func(s *apiToolSpec) { s.result = f }
}

// readTool is a tool that only reads and runs directly.
func readTool(name, op, perm, title string, opts ...specOpt) toolDef {
	s := apiToolSpec{name: name, op: op, title: title, category: catRead, perm: perm}
	for _, o := range opts {
		o(&s)
	}
	return apiTool(s)
}

// changeTool becomes a plan step that needs approval.
func changeTool(name, op, perm, title, summary string, opts ...specOpt) toolDef {
	s := apiToolSpec{name: name, op: op, title: title, category: catChange, perm: perm, summary: summary}
	for _, o := range opts {
		o(&s)
	}
	return apiTool(s)
}

// criticalTool needs approval at the critical level (by default two people).
func criticalTool(name, op, perm, title, summary string, opts ...specOpt) toolDef {
	opts = append([]specOpt{withCategory(catCritical)}, opts...)
	return changeTool(name, op, perm, title, summary, opts...)
}

const low, medium, high, critical = api.PlanStepRiskLow, api.PlanStepRiskMedium, api.PlanStepRiskHigh, api.PlanStepRiskCritical

// notSelf refuses changes that would widen the rights of the caller: the
// assistant never raises its own privileges (nor those of the person it
// acts for in the chat).
func notSelf(field string) func(context.Context, *handlers, map[string]any) error {
	return func(ctx context.Context, _ *handlers, args map[string]any) error {
		p, err := require(ctx, "")
		if err != nil {
			return err
		}
		if id, _ := args[field].(string); id != "" && (id == p.User.ID || strings.EqualFold(id, p.User.Username) ||
			p.User.Email != "" && strings.EqualFold(id, p.User.Email)) {
			return errStatus(http.StatusForbidden, "own_privileges", "Eigene Rechte und das eigene Konto ändert der Assistent nie")
		}
		return nil
	}
}

// bindingNotSelf refuses role bindings for the caller or a group of theirs.
func bindingNotSelf(ctx context.Context, h *handlers, args map[string]any) error {
	if err := notSelf("subjectId")(ctx, h, args); err != nil {
		return err
	}
	p, _ := require(ctx, "")
	if t, _ := args["subjectType"].(string); t == "group" {
		id, _ := args["subjectId"].(string)
		if g, err := h.opts.Store.GetGroup(ctx, id); err == nil {
			members, _ := h.opts.Store.ListGroupMembers(ctx, g.ID)
			for _, m := range members {
				if m.UserID == p.User.ID {
					return errStatus(http.StatusForbidden, "own_privileges", "Eigene Rechte ändert der Assistent nie (du bist Mitglied der Gruppe)")
				}
			}
		}
	}
	return nil
}

var backupSecretFields = []string{"config.password", "config.secretAccessKey", "config.accountKey", "config.restPassword",
	"config.sshPrivateKey", "config.sshKeyPassphrase"}

func channelSecrets(args map[string]any) []string {
	kind, _ := args["kind"].(string)
	var out []string
	for _, f := range notify.SecretFields(kind) {
		out = append(out, "config."+f)
	}
	return out
}

// apiToolCatalog returns the tools that wrap one API operation each.
func apiToolCatalog() []toolDef {
	return []toolDef{
		// System and the own account.
		readTool("get_system_info", "getSystemInfo", "", "Server-Version und Laufzeit"),
		readTool("get_system_health", "getSystemHealth", "", "Zustand des Servers"),
		readTool("get_support_status", "getSupportStatus", "", "Status und Diagnose des Servers (Datenbank, Lizenz- und Update-Server, Speicher)"),
		readTool("get_me", "getMe", "", "Eigenes Konto und Rechte",
			withDesc("Das Konto, mit dem du arbeitest, mit Rolle und Rechten. Rechte bestimmen, welche Werkzeuge gehen.")),
		readTool("get_handbook_index", "getHandbook", "", "Inhaltsverzeichnis des Handbuchs"),
		readTool("get_dashboard_load", "getHostLoadHistory", auth.PermEnvironmentRead, "CPU- und Speicherverlauf"),

		// Environments.
		readTool("get_environment", "getEnvironment", auth.PermEnvironmentRead, "Umgebung"),
		readTool("list_host_labels", "getHostLabelSummary", auth.PermEnvironmentRead, "Standorte und Labels"),
		readTool("test_environment_connection", "testEnvironmentConnection", auth.PermEnvironmentManage, "Verbindung testen",
			withDesc("Testet eine Socket- oder Docker-TCP-Verbindung, bevor ein Host angelegt wird (ändert nichts)."),
			withSecrets("tls.key")),
		environmentCreateTool(),
		changeTool("environment_update", "updateEnvironment", auth.PermEnvironmentManage, "Umgebung ändern",
			"Umgebung {env} ändern (Name, Standort, Labels oder Verbindung)", withRisk(medium), withSecrets("tls.key"),
			withDrop("hostShellEnabled")),
		criticalTool("environment_delete", "deleteEnvironment", auth.PermEnvironmentManage, "Umgebung entfernen",
			"Umgebung {env} entfernen (Agent-Zertifikat wird widerrufen)", withRisk(critical)),

		// Containers.
		readTool("list_container_stats", "listContainerStats", auth.PermContainerRead, "Container-Auslastung"),

		// Stacks.
		changeTool("stack_create", "createStack", auth.PermStackWrite, "Stack anlegen",
			"Stack {name} auf {env} anlegen (Entwurf, ohne Deploy)", withRisk(low), withDrop("env"), withCheck(planRoom),
			withDesc("Legt einen Compose-Stack als Entwurf an (deployt nicht). Secrets nicht in die Compose-Datei, sondern mit stack_secret_set als ${NAME}.")),
		criticalTool("stack_delete", "deleteStack", auth.PermStackDeploy, "Stack löschen", "Stack {stack} löschen", withRisk(high)),
		readTool("stack_validate", "validateStack", auth.PermStackRead, "Compose prüfen", withDrop("env")),
		readTool("stack_plan", "planStack", auth.PermStackDeploy, "Probelauf eines Deploys", withDrop("env")),
		changeTool("stack_action", "stackAction", auth.PermStackDeploy, "Compose-Befehl", "Compose {action} für Stack {stack}",
			withRisk(medium)),
		readTool("list_stack_operations", "listStackOperations", auth.PermStackRead, "Stack-Vorgänge"),
		readTool("get_stack_operation", "getStackOperation", auth.PermStackRead, "Stack-Vorgang mit Ausgabe"),
		readTool("list_stack_revisions", "listStackRevisions", auth.PermStackRead, "Revisionen"),
		readTool("get_stack_revision", "getStackRevision", auth.PermStackRead, "Revision mit Inhalt"),
		readTool("list_stack_secrets", "listStackSecrets", auth.PermStackRead, "Namen der Secrets",
			withDesc("Namen der Secrets eines Stacks. Werte bekommst du nie.")),
		readTool("stack_variables", "getStackVariables", auth.PermStackRead, "Erwartete Variablen",
			withDesc("Variablen, die die gespeicherte Compose-Datei eines Stacks erwartet (${NAME}, ${NAME:?} …), mit Status "+
				"(env, secret, default, missing), Pflicht und Vorschlag secret/env. Fehlende Pflichtvariablen verhindern den Deploy: "+
				"Secrets mit stack_secret_set (Wert per human_step), sonst in die .env. Werte bekommst du nie.")),
		changeTool("stack_secret_set", "setStackSecret", auth.PermStackWrite, "Secret setzen", "Secret {name} von Stack {stack} setzen",
			withRisk(medium), withSecrets("value"),
			withDesc("Setzt ein Secret eines Stacks (in Compose als ${NAME}). Der Wert kommt aus dem Tresor (vaultEntryId, vorher "+
				"vault_read), wird von CON10ER erzeugt (value \"$generate\", 32 zufällige Zeichen) oder ein Mensch trägt ihn ein: "+
				"human_step (kind secret) davor und value \"$step:N\". Wer freigibt, kann die Quelle noch wechseln.")),
		changeTool("stack_secret_delete", "deleteStackSecret", auth.PermStackWrite, "Secret löschen",
			"Secret {name} von Stack {stack} löschen", withRisk(medium)),
		readTool("check_stack_scan_policy", "checkStackScanPolicy", auth.PermStackDeploy, "Scan-Richtlinie prüfen"),
		readTool("list_stack_git_updates", "listStackGitUpdates", auth.PermStackRead, "Neue Commits"),

		// Git.
		readTool("list_git_credentials", "listGitCredentials", auth.PermGitRead, "Git-Zugangsdaten"),
		changeTool("git_credential_create", "createGitCredential", auth.PermGitManage, "Git-Zugangsdaten anlegen",
			"Git-Zugangsdaten {name} ({kind}) anlegen", withRisk(low), withSecrets("secret")),
		changeTool("git_credential_update", "updateGitCredential", auth.PermGitManage, "Git-Zugangsdaten ändern",
			"Git-Zugangsdaten {gitCredentialId} ändern", withRisk(medium), withSecrets("secret")),
		changeTool("git_credential_delete", "deleteGitCredential", auth.PermGitManage, "Git-Zugangsdaten löschen",
			"Git-Zugangsdaten {gitCredentialId} löschen", withRisk(medium)),
		readTool("get_stack_git", "getStackGit", auth.PermGitRead, "Git-Quelle eines Stacks"),
		changeTool("stack_git_configure", "putStackGit", auth.PermGitManage, "Stack mit Git verbinden",
			"Stack {stack} mit {repoUrl} ({ref}) verbinden", withRisk(medium)),
		changeTool("stack_git_disconnect", "deleteStackGit", auth.PermGitManage, "Git trennen", "Stack {stack} von Git trennen",
			withRisk(low)),
		changeTool("stack_git_sync", "syncStackGit", auth.PermGitManage, "Git abgleichen",
			"Git-Repository von Stack {stack} abgleichen (Entwurf aktualisieren)", withRisk(low)),
		changeTool("stack_git_apply", "applyStackGit", auth.PermGitManage, "Git abgleichen und deployen",
			"Stack {stack} aus Git abgleichen und deployen", withRisk(medium)),
		changeTool("stack_git_webhook_secret_delete", "deleteStackGitWebhookSecret", auth.PermGitManage, "Webhook-Secret entfernen",
			"Webhook-Secret von Stack {stack} entfernen", withRisk(low)),
		readTool("get_stack_git_writeback", "getStackGitWriteback", auth.PermGitManage, "Zurückschreiben prüfen"),
		changeTool("stack_git_writeback", "writeStackGitBack", auth.PermGitManage, "Entwurf ins Repository schreiben",
			"Entwurf von Stack {stack} ins Repository schreiben ({mode})", withRisk(medium)),

		// Images, networks, volumes.
		changeTool("image_remove", "removeImage", auth.PermImageManage, "Image entfernen", "Image {imageId} auf {env} entfernen",
			withRisk(medium)),
		readTool("list_image_updates", "listImageUpdates", auth.PermImageRead, "Image-Updates"),
		changeTool("image_updates_check", "checkImageUpdates", auth.PermJobManage, "Nach Image-Updates suchen",
			"Auf {env} nach neuen Image-Versionen suchen", withRisk(low)),
		readTool("list_networks", "listNetworks", auth.PermNetworkRead, "Netzwerke"),
		changeTool("network_remove", "removeNetwork", auth.PermNetworkManage, "Netzwerk entfernen",
			"Netzwerk {networkId} auf {env} entfernen", withRisk(medium)),
		readTool("list_volumes", "listVolumes", auth.PermVolumeRead, "Volumes"),
		criticalTool("volume_remove", "removeVolume", auth.PermVolumeManage, "Volume entfernen",
			"Volume {volumeName} auf {env} entfernen (Daten gehen verloren)", withRisk(high)),
		criticalTool("prune_resources", "pruneResources", auth.PermImageManage, "Unbenutztes entfernen",
			"Auf {env} Unbenutztes entfernen (Images {images}, Netzwerke {networks}, Volumes {volumes})", withRisk(high)),

		// Tenants (M35): platform administrators only (tenant:manage through a
		// global binding); the assistant itself stays in the tenant of its token.
		readTool("tenant_list", "listTenants", "", "Mandanten",
			withDesc("Mandanten mit Kontingenten und Verbrauch (Plattform-Admins alle, sonst der eigene).")),
		readTool("tenant_get", "getTenant", auth.PermTenantManage, "Mandant",
			withDesc("Ein Mandant mit Hosts, eigenen IPs, Domains, Benutzern und den letzten Audit-Einträgen.")),
		changeTool("tenant_create", "createTenant", auth.PermTenantManage, "Mandant anlegen", "Mandant {name} anlegen", withRisk(medium)),
		criticalTool("tenant_update", "updateTenant", auth.PermTenantManage, "Mandant ändern",
			"Mandant {tenant} ändern (Name, Kontingente oder Sperre)", withRisk(high)),
		criticalTool("tenant_delete", "deleteTenant", auth.PermTenantManage, "Mandant löschen", "Leeren Mandanten {tenant} löschen",
			withRisk(high)),
		criticalTool("tenant_assign_host", "assignTenantHost", auth.PermTenantManage, "Host zuweisen",
			"Host {env} dem Mandanten {tenant} zuweisen (Stacks und Routen ziehen mit)", withRisk(high)),
		readTool("tenant_users", "listTenantUsers", auth.PermTenantManage, "Benutzer eines Mandanten"),
		readTool("tenant_address_list", "listTenantAddresses", auth.PermTenantManage, "Eigene IPs der Mandanten",
			withDesc("Eigene öffentliche IPs der Mandanten und die Adressen, die am Server gefunden wurden.")),
		changeTool("tenant_address_create", "createTenantAddress", auth.PermTenantManage, "Eigene IP zuweisen",
			"IP {ip} dem Mandanten {tenant} geben", withRisk(medium)),
		changeTool("tenant_address_update", "updateTenantAddress", auth.PermTenantManage, "Eigene IP umhängen",
			"IP {address} dem Mandanten {tenant} zuweisen", withRisk(medium)),
		changeTool("tenant_address_delete", "deleteTenantAddress", auth.PermTenantManage, "Eigene IP entfernen",
			"IP {address} vom Mandanten entfernen", withRisk(medium)),
		readTool("tenant_address_check", "checkTenantAddresses", auth.PermTenantManage, "Eigene IPs prüfen",
			withDesc("Prüft, welche eigenen IPs am Interface des Servers vorhanden sind (ändert nur das Prüfergebnis).")),
		// App templates (M33): the catalog, installation as a stack (a plan
		// with preview), updates of installed apps and catalogs from Git.
		readTool("app_catalog_list", "listApps", "", "App-Katalog",
			withDesc("Apps der Kataloge (offiziell und eigene aus Git) mit Kategorie, Version und wie oft im Mandanten installiert; Filter q, category, sourceId.")),
		readTool("app_get", "getApp", "", "App-Vorlage",
			withDesc("Eine App-Vorlage mit Parametern, Domain-, Backup- und Ressourcen-Hinweisen und compose.yaml.")),
		readTool("app_install_preview", "previewAppInstall", auth.PermStackRead, "Installation vorab prüfen",
			withDesc("Rendert die Vorlage mit den Werten, ohne etwas zu ändern: compose.yaml, .env, erzeugte Geheimnisse, Domain-Vorschlag, Backup-Vorschlag, "+
				"Portprüfung (ports: belegt/frei/unbekannt je Host-Port und Protokoll mit Vorschlag) und Probleme. Belegte Ports verhindern die Installation.")),
		readTool("host_ports_check", "checkHostPorts", auth.PermStackRead, "Host-Ports prüfen",
			withDesc("Prüft je Port und Protokoll (tcp, udp, tcp+udp), ob ein Host-Port auf einem Host frei ist: belegt durch einen Container, "+
				"CON10ER selbst (Edge, DNS, Oberfläche) oder ein Programm außerhalb von Docker; mit Hinweisen (Port 53, unter 1024, UDP) und dem nächsten freien Port.")),
		changeTool("app_install", "installApp", auth.PermStackWrite, "App installieren",
			"App {appId} als Stack {stackName} auf {env} installieren (Domain {domain}, Backup-Ziel {backupRepositoryId})",
			withRisk(medium), withDesc("Installiert eine App als normalen Stack mit Revision. Soll sie unter einer Domain laufen, nimm app_publish: Das legt auch den DNS-Eintrag an und prüft die Adresse. Vorher app_install_preview aufrufen und die Vorschau zeigen; "+
				"leere Passwörter erzeugt CON10ER. Deploy über den normalen Weg, eine Vier-Augen-Regel für Deploys gilt."),
			withSecretsFn(appInstallSecrets), withResult(installResult), withCheck(planRoom)),
		readTool("app_update_check", "listAppUpdates", auth.PermStackRead, "Neue Vorlagen-Versionen",
			withDesc("Installierte Apps des Mandanten, für die es eine neue Version der Vorlage gibt.")),
		readTool("app_stack_get", "getStackApp", auth.PermStackRead, "Vorlage eines Stacks",
			withDesc("Aus welcher Vorlage ein Stack stammt und, falls es eine neue Version gibt, die Änderungen an compose.yaml und .env.")),
		changeTool("app_update_apply", "updateStackApp", auth.PermStackWrite, "Neue Vorlagen-Version übernehmen",
			"Stack {stackId} auf die neue Version seiner Vorlage bringen (neue Revision)", withRisk(medium)),
		readTool("stack_entry_get", "getStackEntry", auth.PermStackRead, "Adresse eines Stacks",
			withDesc("Unter welcher Adresse die App eines Stacks zu öffnen ist, ob sie schon antwortet (state) und ob ihre Ersteinrichtung noch "+
				"aussteht (setup pending: Die Adresse liegt so lange hinter der CON10ER-Anmeldung).")),
		changeTool("stack_setup_finish", "finishStackSetup", auth.PermProxyManage, "Ersteinrichtung einer App abschließen",
			"Ersteinrichtung der App von Stack {stackId} abschließen (für alle öffnen: {open})", withRisk(high),
			withDesc("Erst aufrufen, wenn der Mensch bestätigt hat, dass er sein Konto in der App angelegt oder das Standardpasswort geändert hat. "+
				"open=true nimmt die CON10ER-Anmeldung vor der Adresse weg, open=false lässt sie dort.")),
		readTool("app_catalog_source_list", "listAppCatalogSources", "", "App-Kataloge",
			withDesc("Der offizielle Katalog und die Kataloge des Mandanten aus Git mit Signatur-Status.")),
		changeTool("app_catalog_source_create", "createAppCatalogSource", auth.PermGitManage, "App-Katalog aus Git hinzufügen",
			"Katalog {name} aus {url} hinzufügen", withRisk(medium)),
		changeTool("app_catalog_source_update", "updateAppCatalogSource", auth.PermGitManage, "App-Katalog ändern",
			"Katalog {sourceId} ändern ({url})", withRisk(medium)),
		changeTool("app_catalog_source_delete", "deleteAppCatalogSource", auth.PermGitManage, "App-Katalog entfernen",
			"Katalog {sourceId} entfernen (installierte Stacks bleiben)", withRisk(medium)),
		changeTool("app_catalog_source_refresh", "refreshAppCatalogSource", "", "App-Katalog neu lesen",
			"Katalog {sourceId} neu lesen", withRisk(low)),

		readTool("list_approval_rules", "listApprovalRules", "", "Vier-Augen-Regeln",
			withDesc("Wo im Mandanten Vier-Augen gilt und wer freigeben darf.")),
		readTool("list_user_approval_decisions", "listUserApprovalDecisions", auth.PermUserManage, "Freigaben einer Person"),

		// Monitoring & alerts (M32).
		readTool("monitoring_overview", "getMonitoringOverview", auth.PermMonitoringRead, "Monitoring-Überblick",
			withDesc("Wie viele Alarmregeln gerade feuern, offene Vorfälle und fehlschlagende Uptime-Checks.")),
		readTool("monitoring_query", "queryMonitoring", auth.PermEnvironmentRead, "Monitoring-Verlauf",
			withDesc("Verlauf von CPU, RAM, Disk, Netz und Neustarts eines Hosts oder Containers über einen Zeitraum "+
				"(1h, 24h, 7d, 30d, 1y) mit Durchschnitt, Spitze und Zeitpunkt der Spitze. Ohne container liefert containers "+
				"die Top-Verbraucher des Hosts nach CPU mit RAM, Netz und Neustarts: die Antwort auf „Warum ist der Host langsam?“. "+
				"events nennt Neustarts (mit Grund, z. B. OOM) und Alarme.")),
		readTool("uptime_list", "listUptimeChecks", auth.PermMonitoringRead, "Uptime-Checks",
			withDesc("Uptime-Checks mit Status, Antwortzeiten der letzten 24 h, Verfügbarkeit über 30 Tage und Ergebnis je Prüfpunkt.")),
		readTool("uptime_get", "getUptimeCheck", auth.PermMonitoringRead, "Uptime-Check"),
		readTool("uptime_suggestions", "listUptimeSuggestions", auth.PermMonitoringRead, "Uptime-Vorschläge",
			withDesc("Domains der Routen ohne Uptime-Check (HTTP und TLS-Ablauf), als Vorschlag für uptime_create.")),
		changeTool("uptime_create", "createUptimeCheck", auth.PermMonitoringManage, "Uptime-Check anlegen",
			"Uptime-Check {name} anlegen ({kind} {target})", withRisk(low), withDrop("allowInternal")),
		changeTool("uptime_update", "updateUptimeCheck", auth.PermMonitoringManage, "Uptime-Check ändern",
			"Uptime-Check {check} ändern", withRisk(low), withDrop("allowInternal")),
		changeTool("uptime_delete", "deleteUptimeCheck", auth.PermMonitoringManage, "Uptime-Check löschen",
			"Uptime-Check {check} mit Verlauf löschen", withRisk(medium)),
		readTool("uptime_run", "runUptimeCheck", auth.PermMonitoringRead, "Uptime-Check jetzt prüfen",
			withDesc("Prüft einen Uptime-Check sofort von allen Prüfpunkten und liefert das Ergebnis.")),
		readTool("incident_list", "listMonitoringIncidents", auth.PermMonitoringRead, "Vorfälle",
			withDesc("Vorfälle von Uptime-Checks und Alarmregeln, neueste zuerst (open=true: nur laufende).")),
		changeTool("incident_acknowledge", "acknowledgeMonitoringIncident", auth.PermMonitoringManage, "Vorfall bestätigen",
			"Vorfall {incidentId} bestätigen (die nächste Eskalationsstufe entfällt)", withRisk(low)),
		readTool("alert_rule_list", "listAlertRules", auth.PermMonitoringRead, "Alarmregeln",
			withDesc("Alarmregeln mit Bedingung, Geltungsbereich, Ruhezeiten, Eskalation, Status und Auslösungen in 30 Tagen.")),
		changeTool("alert_rule_create", "createAlertRule", auth.PermMonitoringManage, "Alarmregel anlegen",
			"Alarmregel {name} anlegen ({metric} {operator} {threshold})", withRisk(low),
			withDesc("Legt eine Alarmregel an. Ruhezeiten und mehr als eine Eskalationsstufe sind Pro-Funktionen.")),
		changeTool("alert_rule_update", "updateAlertRule", auth.PermMonitoringManage, "Alarmregel ändern",
			"Alarmregel {rule} ändern", withRisk(low)),
		changeTool("alert_rule_delete", "deleteAlertRule", auth.PermMonitoringManage, "Alarmregel löschen",
			"Alarmregel {rule} löschen", withRisk(medium)),
		changeTool("alert_rule_test", "testAlertRule", auth.PermMonitoringManage, "Testalarm senden",
			"Testalarm der Regel {rule} an alle Kanäle der Eskalation senden", withRisk(low)),
		readTool("status_page_list", "listStatusPages", auth.PermMonitoringRead, "Statusseiten"),
		changeTool("status_page_create", "createStatusPage", auth.PermMonitoringManage, "Statusseite anlegen",
			"Öffentliche Statusseite {title} anlegen", withRisk(medium)),
		changeTool("status_page_update", "updateStatusPage", auth.PermMonitoringManage, "Statusseite ändern",
			"Statusseite {page} ändern", withRisk(medium)),
		changeTool("status_page_delete", "deleteStatusPage", auth.PermMonitoringManage, "Statusseite löschen",
			"Statusseite {page} löschen", withRisk(medium)),

		// Audit.
		readTool("list_audit_events", "listAuditEvents", auth.PermAuditRead, "Audit-Log"),
		readTool("verify_audit_log", "verifyAuditLog", auth.PermAuditRead, "Audit-Log prüfen"),
		readTool("list_terminal_sessions", "listTerminalSessions", auth.PermAuditRead, "Terminal-Sitzungen"),

		// Users, groups, roles (see the safety rules in docs/assistent-werkzeuge.md).
		readTool("list_permissions", "listPermissions", "", "Rechte"),
		readTool("list_roles", "listRoles", "", "Rollen"),
		readTool("get_role", "getRole", "", "Rolle"),
		readTool("get_my_account", "getMyProfile", "", "Eigenes Profil",
			withDesc("Profil des eigenen Kontos (nur lesend): Anzeigename, Sprache, Zeitzone, Benachrichtigungen. Adressen anderer Benutzer sieht der Assistent nicht.")),
		readTool("list_users", "listUsers", auth.PermUserManage, "Benutzer"),
		readTool("get_user", "getUser", auth.PermUserManage, "Benutzer"),
		readTool("list_user_identities", "listUserIdentities", auth.PermUserManage, "Externe Konten eines Benutzers"),
		criticalTool("user_update", "updateUser", auth.PermUserManage, "Benutzer ändern",
			"Benutzer {user} ändern (Rolle, Anzeigename oder Sperre)", withRisk(high), withDrop("password", "resetMfa", "email", "emailVerified", "passwordChangeRequired"),
			withCheck(notSelf("userId"))),
		criticalTool("user_delete", "deleteUser", auth.PermUserManage, "Benutzer löschen", "Benutzer {user} löschen",
			withRisk(critical), withCheck(notSelf("userId"))),
		readTool("list_groups", "listGroups", auth.PermUserManage, "Gruppen"),
		readTool("get_group", "getGroup", auth.PermUserManage, "Gruppe"),
		changeTool("group_create", "createGroup", auth.PermUserManage, "Gruppe anlegen", "Gruppe {name} anlegen", withRisk(low)),
		changeTool("group_update", "updateGroup", auth.PermUserManage, "Gruppe ändern", "Gruppe {group} umbenennen oder beschreiben",
			withRisk(low)),
		criticalTool("group_delete", "deleteGroup", auth.PermUserManage, "Gruppe löschen",
			"Gruppe {group} mit ihren Rollen-Zuweisungen löschen", withRisk(high)),
		criticalTool("group_member_add", "addGroupMember", auth.PermUserManage, "Mitglied hinzufügen",
			"{user} zur Gruppe {group} hinzufügen", withRisk(high), withCheck(notSelf("userId"))),
		changeTool("group_member_remove", "removeGroupMember", auth.PermUserManage, "Mitglied entfernen",
			"{user} aus Gruppe {group} entfernen", withRisk(medium)),
		readTool("list_role_bindings", "listRoleBindings", auth.PermRoleManage, "Rollen-Zuweisungen"),
		criticalTool("role_binding_create", "createRoleBinding", auth.PermRoleManage, "Rolle zuweisen",
			"Rolle {role} an {subjectType} {subjectId} vergeben", withRisk(critical), withCheck(bindingNotSelf)),
		criticalTool("role_binding_delete", "deleteRoleBinding", auth.PermRoleManage, "Rollen-Zuweisung entfernen",
			"Rollen-Zuweisung {bindingId} entfernen", withRisk(high)),
		readTool("list_service_accounts", "listServiceAccounts", auth.PermTokenManage, "Dienstkonten"),
		readTool("get_service_account", "getServiceAccount", auth.PermTokenManage, "Dienstkonto"),
		readTool("list_identity_providers", "listIdentityProviders", auth.PermSettingsManage, "Identitätsanbieter"),
		readTool("get_identity_provider", "getIdentityProvider", auth.PermSettingsManage, "Identitätsanbieter"),
		readTool("list_group_mappings", "listGroupMappings", auth.PermSettingsManage, "Gruppen-Zuordnungen"),
		readTool("get_auth_settings", "getAuthSettings", auth.PermSettingsManage, "Anmelde-Richtlinie"),

		// Jobs and schedules.
		readTool("list_job_types", "listJobTypes", "", "Job-Typen"),
		changeTool("job_cancel", "cancelJob", auth.PermJobManage, "Job abbrechen", "Job {jobId} abbrechen", withRisk(low)),
		readTool("list_schedules", "listSchedules", auth.PermJobRead, "Zeitpläne"),
		readTool("get_schedule", "getSchedule", auth.PermJobRead, "Zeitplan"),
		readTool("preview_cron", "previewCron", "", "Cron-Ausdruck prüfen"),
		changeTool("schedule_create", "createSchedule", auth.PermJobManage, "Zeitplan anlegen",
			"Zeitplan {name} anlegen: {jobType} auf {env}, {cron}", withRisk(low)),
		changeTool("schedule_update", "updateSchedule", auth.PermJobManage, "Zeitplan ändern", "Zeitplan {schedule} ändern",
			withRisk(low)),
		changeTool("schedule_delete", "deleteSchedule", auth.PermJobManage, "Zeitplan löschen", "Zeitplan {schedule} löschen",
			withRisk(medium)),
		changeTool("schedule_run", "runSchedule", auth.PermJobManage, "Zeitplan jetzt ausführen", "Zeitplan {schedule} jetzt ausführen",
			withRisk(medium)),

		// Scans.
		readTool("list_scan_runs", "listScans", auth.PermScanRead, "Scan-Läufe"),
		readTool("get_scanner_setting", "getTenantScanSettings", "", "Scanner des Mandanten"),
		changeTool("scan_delete", "deleteScan", auth.PermScanRun, "Scan löschen", "Scan {scanId} löschen", withRisk(low)),
		readTool("list_scan_policies", "listScanPolicies", auth.PermScanRead, "Scan-Richtlinien"),
		changeTool("scan_policy_create", "createScanPolicy", auth.PermScanPolicy, "Scan-Richtlinie anlegen",
			"Scan-Richtlinie für {scope} {stackId}{label} anlegen", withRisk(medium)),
		changeTool("scan_policy_update", "updateScanPolicy", auth.PermScanPolicy, "Scan-Richtlinie ändern",
			"Scan-Richtlinie {policyId} ändern", withRisk(medium)),
		changeTool("scan_policy_delete", "deleteScanPolicy", auth.PermScanPolicy, "Scan-Richtlinie löschen",
			"Scan-Richtlinie {policyId} löschen", withRisk(medium)),
		readTool("list_scan_exceptions", "listScanExceptions", auth.PermScanRead, "Ausnahmen"),
		changeTool("scan_exception_create", "createScanException", auth.PermScanPolicy, "Ausnahme anlegen",
			"Ausnahme für {vulnId} in {image} bis {expiresAt} anlegen", withRisk(medium), withDrop("module", "falsePositive")),
		changeTool("scan_exception_update", "updateScanException", auth.PermScanPolicy, "Ausnahme ändern",
			"Ausnahme für {vulnId} in {image} ändern (bis {expiresAt})", withRisk(medium), withDrop("module", "falsePositive")),
		changeTool("scan_exception_delete", "deleteScanException", auth.PermScanPolicy, "Ausnahme löschen",
			"Ausnahme {exceptionId} löschen", withRisk(low)),

		// Notifications.
		readTool("list_notification_events", "listNotificationEvents", "", "Ereignisse"),
		readTool("list_notification_channels", "listNotificationChannels", auth.PermNotificationRead, "Kanäle"),
		readTool("get_notification_channel", "getNotificationChannel", auth.PermNotificationRead, "Kanal"),
		readTool("list_notification_rules", "listNotificationRules", auth.PermNotificationRead, "Regeln"),
		apiTool(apiToolSpec{name: "notification_channel_create", op: "createNotificationChannel", title: "Kanal anlegen",
			category: catChange, perm: auth.PermNotificationManage, risk: low, summary: "Benachrichtigungskanal {name} ({kind}) anlegen",
			secretsFn: channelSecrets}),
		apiTool(apiToolSpec{name: "notification_channel_update", op: "updateNotificationChannel", title: "Kanal ändern",
			category: catChange, perm: auth.PermNotificationManage, risk: low, summary: "Kanal {channel} ändern", secretsFn: channelSecrets}),
		changeTool("notification_channel_delete", "deleteNotificationChannel", auth.PermNotificationManage, "Kanal löschen",
			"Kanal {channel} mit seinen Regeln löschen", withRisk(medium)),
		changeTool("notification_channel_test", "testNotificationChannel", auth.PermNotificationManage, "Testnachricht",
			"Testnachricht über {channel} senden", withRisk(low)),
		changeTool("notification_rule_create", "createNotificationRule", auth.PermNotificationManage, "Regel anlegen",
			"Regel anlegen: {events} → {channel}", withRisk(low)),
		changeTool("notification_rule_update", "updateNotificationRule", auth.PermNotificationManage, "Regel ändern",
			"Regel {ruleId} ändern: {events} → {channel}", withRisk(low)),
		changeTool("notification_rule_delete", "deleteNotificationRule", auth.PermNotificationManage, "Regel löschen",
			"Regel {ruleId} löschen", withRisk(low)),

		// Tresor (0.5.0): metadata only, never values. Changes stay with people.
		readTool("list_vault_entries", "listVault", auth.PermVaultRead, "Tresor-Einträge",
			withDesc("Listet die Einträge des Tresors mit Name, Art, Zweck, erlaubten Zielen, KI-Nutzung, Ablauf und Verwendung. "+
				"Werte sind nie lesbar.")),
		readTool("get_vault_entry", "getVaultEntry", auth.PermVaultRead, "Tresor-Eintrag"),
		readTool("get_vault_references", "getVaultReferences", auth.PermVaultRead, "Verwendung eines Tresor-Eintrags"),
		readTool("list_vault_usage", "listVaultUsage", auth.PermVaultRead, "Nutzungsprotokoll eines Tresor-Eintrags"),

		// Registries.
		readTool("list_registry_credentials", "listRegistryCredentials", auth.PermRegistryManage, "Registry-Zugänge"),
		readTool("test_registry_credential", "testRegistryCredential", auth.PermRegistryManage, "Registry-Anmeldung testen",
			withDrop("password"), withDesc("Meldet sich mit gespeicherten Zugangsdaten (credentialId) an einer Registry an.")),
		changeTool("registry_credential_create", "createRegistryCredential", auth.PermRegistryManage, "Registry-Zugang anlegen",
			"Registry-Zugang für {host} (Benutzer {username}) anlegen", withRisk(low), withSecrets("password"),
			withDesc("Speichert Zugangsdaten einer Registry. Das Token trägt am besten ein Mensch ein: human_step (kind secret) "+
				"davor und password \"$step:N\".")),
		changeTool("registry_credential_update", "updateRegistryCredential", auth.PermRegistryManage, "Registry-Zugang ändern",
			"Registry-Zugang für {host} ändern", withRisk(low), withSecrets("password")),
		changeTool("registry_credential_delete", "deleteRegistryCredential", auth.PermRegistryManage, "Registry-Zugang löschen",
			"Registry-Zugang {credentialId} löschen", withRisk(medium)),

		// Backups.
		readTool("get_backup_overview", "getBackupOverview", auth.PermBackupRead, "Backups im Überblick"),
		readTool("list_backup_targets", "listBackupRepositories", auth.PermBackupRead, "Backup-Ziele"),
		readTool("get_backup_target", "getBackupRepository", auth.PermBackupRead, "Backup-Ziel"),
		backupTargetCreateTool(),
		changeTool("backup_target_update", "updateBackupRepository", auth.PermBackupManage, "Backup-Ziel ändern",
			"Backup-Ziel {repo} ändern", withRisk(medium), withSecrets(backupSecretFields...)),
		criticalTool("backup_target_delete", "deleteBackupRepository", auth.PermBackupManage, "Backup-Ziel vergessen",
			"Backup-Ziel {repo} aus CON10ER entfernen (die Daten im Ziel bleiben)", withRisk(high)),
		changeTool("backup_target_init", "initBackupRepository", auth.PermBackupManage, "restic-Repository initialisieren",
			"restic-Repository im Backup-Ziel {repo} initialisieren", withRisk(medium)),
		readTool("backup_target_test", "testBackupRepository", auth.PermBackupManage, "Backup-Ziel testen"),
		readTool("get_backup_target_stats", "getBackupRepositoryStats", auth.PermBackupRead, "Größe des Repositorys"),
		changeTool("backup_target_check", "checkBackupRepository", auth.PermBackupRun, "Repository prüfen",
			"Repository {repo} prüfen (restic check)", withRisk(low)),
		criticalTool("backup_target_prune", "pruneBackupRepository", auth.PermBackupRun, "Repository aufräumen",
			"Repository {repo} aufräumen (nicht mehr genutzte Daten löschen)", withRisk(high)),
		changeTool("backup_target_usage", "refreshBackupUsage", auth.PermBackupRun, "Belegung messen",
			"Belegung von {repo} messen", withRisk(low)),
		readTool("scan_backup_host_key", "scanBackupHostKey", auth.PermBackupManage, "Host-Schlüssel abrufen",
			withDesc("Ruft die SSH-Host-Schlüssel eines SFTP-Servers ab (zum Zeigen). Bestätigen darf den Fingerprint nur ein "+
				"Mensch: dafür human_step mit kind host_key.")),
		readTool("list_backup_snapshots", "listBackupSnapshots", auth.PermBackupRead, "Snapshots"),
		readTool("refresh_backup_snapshots", "refreshBackupSnapshots", auth.PermBackupRead, "Snapshots neu einlesen"),
		readTool("browse_backup_snapshot", "browseBackupSnapshot", auth.PermBackupRead, "Snapshot durchsuchen"),
		criticalTool("backup_restore", "restoreBackupSnapshot", auth.PermBackupRestore, "Snapshot wiederherstellen",
			"{sourcePath} aus Snapshot {snapshotId} wiederherstellen (inPlace {inPlace}, Ziel-Volume {targetVolume})", withRisk(critical)),
		readTool("get_database_restore_instructions", "getBackupDatabaseRestore", auth.PermBackupRestore,
			"Anleitung: CON10ER-Datenbank wiederherstellen"),
		readTool("list_backup_bind_mounts", "listBackupBindMounts", auth.PermBackupManage, "Bind-Mounts eines Stacks"),
		readTool("get_backup_policy", "getBackupPolicy", auth.PermBackupRead, "Backup-Richtlinie"),
		changeTool("backup_policy_create", "createBackupPolicy", auth.PermBackupManage, "Backup-Richtlinie anlegen",
			"Backup-Richtlinie {name} auf {env} nach {repo} anlegen", withRisk(medium)),
		changeTool("backup_policy_update", "updateBackupPolicy", auth.PermBackupManage, "Backup-Richtlinie ändern",
			"Richtlinie {policy} ändern (Ziel {repo})", withRisk(medium)),
		criticalTool("backup_policy_delete", "deleteBackupPolicy", auth.PermBackupManage, "Backup-Richtlinie löschen",
			"Richtlinie {policy} löschen (Snapshots bleiben)", withRisk(high)),

		// Komplettsicherung (0.7.0): reading, writing files and the preview
		// of an import a person unlocked. Passphrases and Einspielen stay
		// with people.
		readTool("get_full_backup_overview", "getFullBackupOverview", auth.PermBackupRead, "Komplettsicherung im Überblick",
			withDesc("Sicherungsschlüssel (nur Fingerabdruck), Zeitplan, Sicherungsdateien, letzte Importe und was eine Datei enthält.")),
		readTool("get_full_backup", "getFullBackupFile", auth.PermBackupRead, "Sicherungsdatei"),
		readTool("get_full_backup_key", "getFullBackupKey", auth.PermBackupRead, "Sicherungsschlüssel (Status)"),
		readTool("get_full_backup_schedule", "getFullBackupSchedule", auth.PermBackupRead, "Automatische Komplettsicherung"),
		readTool("estimate_full_backup", "estimateFullBackup", auth.PermBackupFullExport, "Größe einer Komplettsicherung schätzen"),
		readTool("get_full_backup_selection", "getFullBackupSelection", auth.PermBackupFullExport, "Auswahl für eine Teilsicherung",
			withDesc("Stacks mit Containern und Volumes; mit stacks die Abhängigkeiten, die automatisch mitkommen.")),
		readTool("check_full_backup", "checkFullBackupFile", auth.PermBackupRead, "Sicherungsdatei prüfen",
			withDesc("Prüft Prüfsumme, Signatur und Vollständigkeit ohne Schlüssel.")),
		readTool("list_full_backup_imports", "listFullBackupImports", auth.PermBackupRead, "Importe und Probe-Wiederherstellungen"),
		readTool("get_full_backup_import", "getFullBackupImport", auth.PermBackupRead, "Import: Vorschau, Fortschritt, Bericht"),
		readTool("full_backup_import_preview", "planFullBackupImport", auth.PermBackupFullImport, "Import-Vorschau neu rechnen",
			withDesc("Probelauf eines Imports, den ein Mensch entsperrt hat: Modus (missing, replace, copy), Zuordnungen und "+
				"Entscheidungen setzen und sehen, was neu, ersetzt, unverändert oder Konflikt wäre. Ändert nichts.")),
		readTool("list_full_backup_tenants", "listFullBackupTenants", auth.PermTenantManage, "Komplettsicherung der Mandanten (Status)"),
		changeTool("full_backup_create", "createFullBackup", auth.PermBackupFullExport, "Komplettsicherung erstellen",
			"Komplettsicherung ({kind}) erstellen, Ziel {destination}", withRisk(low), withSecrets("passphrase")),
		changeTool("full_backup_run_schedule", "runFullBackupSchedule", auth.PermBackupFullExport, "Automatische Komplettsicherung jetzt ausführen",
			"Automatische Komplettsicherung einmal jetzt ausführen", withRisk(low)),
		changeTool("full_backup_schedule_update", "updateFullBackupSchedule", auth.PermBackupFullExport,
			"Automatische Komplettsicherung einstellen", "Automatische Komplettsicherung: an {enabled}, {frequency} um {time}", withRisk(medium)),
		criticalTool("full_backup_delete", "deleteFullBackupFile", auth.PermBackupFullExport, "Sicherungsdatei löschen",
			"Sicherungsdatei {fileId} löschen (auch auf dem Backup-Ziel)", withRisk(high)),
		changeTool("full_backup_remind_tenant", "remindFullBackupTenant", auth.PermTenantManage, "Mandanten an Komplettsicherung erinnern",
			"Admins von Mandant {tenantId} an die Komplettsicherung erinnern", withRisk(low)),

		// The assistant itself (reading only).
		readTool("get_assistant_status", "getAssistantStatus", "", "Status des Assistenten"),
		readTool("get_assistant_usage", "getAssistantUsage", "", "Tageslimit und Sicherheitsnetze",
			withDesc("Aktionen heute gegen das Tageslimit und welche Sicherheitsnetze an sind.")),
		readTool("list_assistant_activity", "listAssistantActivity", auth.PermAssistantUse, "Aktivität des Assistenten"),
		readTool("list_maintenance_windows", "listMaintenanceWindows", auth.PermEnvironmentRead, "Wartungsfenster"),
		readTool("list_approvals", "listApprovals", "", "Freigabe-Anfragen",
			withDesc("Freigabe-Anfragen, die du gestellt hast (mine=true) oder sehen darfst, mit Schritten und Status. "+
				"Status waiting: der Plan wartet auf einen Schritt für einen Menschen (DU).")),

		// TLS and updates of the server.
		readTool("get_server_tls", "getServerTLS", auth.PermSettingsManage, "HTTPS im Server"),
		criticalTool("server_tls_update", "updateServerTLS", auth.PermSettingsManage, "HTTPS-Einstellungen ändern",
			"HTTPS-Einstellungen ändern (Modus {mode}, Port {httpsPort})", withRisk(high), withSecrets("privateKeyPem")),
		changeTool("server_tls_renew", "renewServerTLS", auth.PermSettingsManage, "Zertifikat erneuern",
			"ACME-Zertifikat jetzt erneuern", withRisk(low)),
		readTool("check_server_tls_port", "checkServerTLSPort", auth.PermSettingsManage, "Port 80 prüfen"),
		// Edition and licence (M34).
		readTool("license_status", "getLicense", auth.PermSettingsManage, "Lizenz und Edition",
			withDesc("Edition (Community, Pro, Provider, Betreiber), Zustand (gültig, Kulanz, abgelaufen, ungültig), gültig bis, "+
				"letzte und nächste Online-Prüfung bei ACTIV.8, Kulanzzeit, Lizenzwerte mit Verbrauch (Hosts, Mandanten) und die "+
				"Installations-ID. Ohne Lizenz gilt Community (3 Hosts, keine Pro-Funktionen). Ohne gültige Lizenz sperrt CON10ER nur "+
				"Pro-Funktionen, nie Container oder Daten; 14 Tage ohne erfolgreiche Prüfung bleiben die Funktionen erhalten. "+
				"Dazu die Links in den Shop (offers: Upgrade mit vorgewähltem Plan, customerUrl: Abo verwalten), woher die "+
				"öffentlichen Schlüssel von ACTIV.8 stammen (keys) und ein angekündigtes Ende der Unterstützung (eol); nach einem "+
				"geprüften EOL laufen Lifetime-Lizenzen ohne ACTIV.8 weiter. Kaufen und Bezahlen geht nur im Shop.")),
		licenseSetTool(),
		readTool("license_check", "checkLicense", auth.PermSettingsManage, "Lizenz jetzt online prüfen",
			withDesc("Prüft die Lizenz sofort bei ACTIV.8. Netzwerkfehler ändern nichts an den Funktionen.")),
		criticalTool("license_remove", "removeLicenseKey", auth.PermSettingsManage, "Lizenz entfernen",
			"Lizenz entfernen und Installation bei ACTIV.8 freigeben (danach Community)", withRisk(high),
			withDesc("Gibt die Installation bei ACTIV.8 frei und löscht Schlüssel und Token; danach gilt Community. Container laufen "+
				"weiter, Daten bleiben, Pro-Funktionen werden gesperrt.")),
		readTool("get_updates", "getUpdates", auth.PermSystemUpdate, "Updates"),
		readTool("check_updates", "checkUpdates", auth.PermSystemUpdate, "Nach Updates suchen",
			withDesc("Sucht jetzt nach einer neuen Version und prüft ihre Signatur (installiert nichts).")),
		changeTool("update_settings", "updateUpdateSettings", auth.PermSystemUpdate, "Update-Einstellungen",
			"Update-Einstellungen ändern (Kanal {channel})", withRisk(low)),
		criticalTool("server_update_apply", "applyServerUpdate", auth.PermSystemUpdate, "Server aktualisieren",
			"CON10ER-Server auf Version {version} aktualisieren (Backup vorher: {backup})", withRisk(high),
			withDesc("Aktualisiert den Server auf die neueste geprüfte Version (Neustart). Hohes Risiko.")),
		criticalTool("agents_update", "updateAgents", auth.PermSystemUpdate, "Agenten aktualisieren",
			"Agenten aktualisieren (alle: {all})", withRisk(high)),

		// GateControl, gateways, routes and certificates (M25, M27, M29).
		readTool("gatecontrol_status", "getGateControl", auth.PermProxyRead, "GateControl-Verbindung",
			withDesc("Verbindung zu GateControl: URL, Version und API-Level, öffentliche IPs (Ziel aller DNS-Einträge), Lizenz, "+
				"ACME-Konto und der letzte Abgleich. GateControl ist optional; ohne Verbindung sind die Dienste nur intern erreichbar.")),
		changeTool("gatecontrol_connect", "connectGateControl", auth.PermProxyManage, "Mit GateControl verbinden",
			"CON10ER mit GateControl {url} verbinden", withRisk(medium), withSecrets("token"),
			withDesc("Verbindet diese Installation mit GateControl (eine Verbindung pro Installation). Das Integrations-Token "+
				"(Scope integration) legt ein Mensch in GateControl an und trägt es ein: human_step (kind secret) davor mit der "+
				"Anleitung „In GateControl unter API-Tokens ein Token mit Scope integration anlegen und hier eintragen“ und token "+
				"\"$step:N\". CON10ER prüft den Server und das API-Level, registriert die Installation und speichert das Token verschlüsselt.")),
		criticalTool("gatecontrol_disconnect", "disconnectGateControl", auth.PermProxyManage, "Von GateControl trennen",
			"Von GateControl trennen (aufräumen: {cleanup})", withRisk(high),
			withDesc("Trennt die Verbindung; mit cleanup (Standard) entfernt CON10ER vorher seine Routen und Gateways in GateControl "+
				"und die Gateway-Container. Die Routen bleiben in CON10ER gespeichert.")),
		readTool("gatecontrol_test", "testGateControl", auth.PermProxyManage, "GateControl-Verbindung testen",
			withDrop("url", "token"), withDesc("Prüft die gespeicherte Verbindung: Erreichbarkeit, Antwortzeit, API-Level, Lizenz.")),
		changeTool("gatecontrol_sync", "syncGateControl", auth.PermProxyManage, "Jetzt abgleichen",
			"Gateways und Routen jetzt mit GateControl abgleichen ({environmentId})", withRisk(low)),
		readTool("gatecontrol_conflicts", "listGateControlConflicts", auth.PermProxyRead, "Konflikte in GateControl",
			withDesc("Routen, die GateControl beim letzten Abgleich nicht übernommen hat (Hostname oder TCP-Port dort schon vergeben, "+
				"Lizenzgrenze, ungültig), mit Link in GateControl.")),
		readTool("proxy_access_log", "getGateControlAccessLog", auth.PermProxyRead, "Zugriffslog des Eingangs",
			withDesc("Neueste Anfragen der Routen aus GateControl bzw. bei CON10ER Edge aus dessen eigenem Zugriffslog.")),
		readTool("gateway_status", "listGateways", auth.PermProxyRead, "Gateways der Hosts",
			withDesc("Gateway jedes Hosts: Modus (tunnel, direct, local), Zustand, Version, letzter Herzschlag, Routen; Hosts ohne "+
				"Gateway mit configured false.")),
		readTool("gateway_get", "getGateway", auth.PermProxyRead, "Gateway eines Hosts",
			withDesc("Gateway eines Hosts mit den Schritten der Kopplung, dem Verbindungstest und den Firewall-Regeln (Modus direct).")),
		readTool("gateway_check", "checkGateway", auth.PermProxyRead, "Verbindungstest eines Gateways",
			withDesc("Lässt GateControl den Weg zum Gateway eines Hosts prüfen (Verwaltung, Probe über den HTTP-Proxy, bei Modus direct "+
				"der mTLS-Port) und liefert das Gateway mit dem Ergebnis. Ändert nichts; braucht GateControl mit con10er-v0.2.")),
		readTool("gateway_suggest", "suggestGatewayMode", auth.PermProxyRead, "Modus-Vorschlag für ein Gateway",
			withDesc("Schlägt den Modus vor: local, wenn GateControl dieselbe öffentliche IP hat; tunnel ohne öffentliche IPv4 "+
				"(Heimnetz, DS-Lite, CGNAT); sonst direct (mTLS auf einem Port, Standard 8443).")),
		changeTool("gateway_setup", "setupGateway", auth.PermProxyManage, "Gateway einrichten",
			"Gateway auf {env} einrichten (Modus {mode})", withRisk(medium),
			withDesc("Richtet das Gateway eines Hosts ein oder ändert seinen Modus: in GateControl anlegen, automatisch koppeln, "+
				"Container con10er-gateway mit minimalen Rechten starten, Projektnetze verbinden, Routen abgleichen. Braucht eine "+
				"GateControl-Verbindung. Modus direct veröffentlicht den mTLS-Port (Standard 8443); die Firewall-Regel nur für die IP "+
				"von GateControl setzt ein Mensch (human_step).")),
		criticalTool("gateway_remove", "removeGateway", auth.PermProxyManage, "Gateway entfernen",
			"Gateway auf {env} entfernen", withRisk(high),
			withDesc("Entfernt das Gateway in GateControl (mit seinen Routen dort) und den Container; die Dienste des Hosts sind danach "+
				"nur intern erreichbar. Die Routen bleiben in CON10ER gespeichert.")),
		readTool("proxy_get_settings", "getProxySettings", auth.PermProxyRead, "Standards für Routen"),
		changeTool("proxy_update_settings", "updateProxySettings", auth.PermProxyManage, "Standards für Routen ändern",
			"Standards für alle Routen ändern (HTTPS-Umleitung, HSTS, Upload-Grenze)", withRisk(medium)),
		readTool("route_list", "listProxyRoutes", auth.PermProxyRead, "Routen (Domains)",
			withDesc("Alle Hostnamen mit Ziel, Gateway, Abgleich mit GateControl (applied, conflict, …), Schutz in GateControl und "+
				"Zertifikatsstatus; filterbar nach Host und Projekt.")),
		readTool("route_get", "getProxyRoute", auth.PermProxyRead, "Route"),
		changeTool("route_create", "createProxyRoute", auth.PermProxyManage, "Route anlegen",
			"Route {hostname}{pathPrefix} auf {env} anlegen ({kind})", withRisk(medium),
			withDesc("Leitet einen Hostnamen (optional mit Pfad) oder einen TCP-Port über GateControl und das Gateway des Hosts an "+
				"einen Dienst eines Projekts oder an die CON10ER-Oberfläche. routeLogin schaltet den Routen-Login von GateControl ein. "+
				"Ziel je Plattform: Docker/Podman project = Compose-Projekt, service = Dienst; Swarm project = Stack, service = Dienst "+
				"des Stacks (sein Overlay-Netz muss attachable sein); Kubernetes project = Namespace, service = Service, port = Port "+
				"des Service (nur mit CON10ER Edge; CON10ER richtet dafür den Edge-Agenten in con10er-system ein). "+
				"Die DNS-Einträge (Ziel: IP von GateControl) setzt ein Mensch beim Anbieter, falls CON10ER die Zone nicht selbst pflegt.")),
		changeTool("route_update", "updateProxyRoute", auth.PermProxyManage, "Route ändern",
			"Route {route} ändern", withRisk(medium)),
		changeTool("route_delete", "deleteProxyRoute", auth.PermProxyManage, "Route löschen",
			"Route {route} löschen", withRisk(high)),
		readTool("certificate_list", "listProxyCertificates", auth.PermProxyRead, "Zertifikate",
			withDesc("Zertifikate, die GateControl für die Hostnamen hält (HTTP-01 pro Hostname): Status, Ablauf, letzter Fehler.")),
		changeTool("certificate_renew", "retryProxyCertificate", auth.PermProxyManage, "Zertifikat neu anfordern",
			"GateControl das Zertifikat {name} neu anfordern lassen", withRisk(medium),
			withDesc("Lässt GateControl das Zertifikat sofort erneut anfordern. Vorsicht mit Rate Limits von Let’s Encrypt (5 gleiche Zertifikate pro Woche).")),

		// Entrance and CON10ER Edge (M30).
		readTool("ingress_get", "getIngress", auth.PermProxyRead, "Eingang",
			withDesc("Welcher Eingang aktiv ist (gatecontrol, edge oder none), die Einstellungen von CON10ER Edge (HSTS, ACME-Konto, "+
				"Rate-Limit, Zugriffslog, Sitzungsdauer des Routen-Logins), ihr Zustand und pro Host, wie der Eingang ihn erreicht "+
				"(edge_direct, edge_agent, edge_agent_manager = Agent auf dem Swarm-Manager, edge_kubernetes = Edge-Agent im Cluster, "+
				"needs_agent = Docker-TCP ohne Agent, agent_update = Agent zu alt, unsupported mit message).")),
		readTool("host_platforms", "getIngress", auth.PermProxyRead, "Plattformen und Eingang der Hosts",
			withDesc("Für Fragen wie „Warum hat dieser Host keinen Eingang?“: pro Host Laufzeit (Docker, Podman mit rootless, Swarm "+
				"mit Nodes, Kubernetes mit Version), wie der Eingang ihn erreicht (state, message) und Hinweise: Swarm-Overlay-Netze von "+
				"Stacks, die nicht attachable sind (networks: network, stack, composeName; Abhilfe: im Compose des Stacks unter networks "+
				"<composeName>: { driver: overlay, attachable: true } und den Stack neu deployen, als Plan mit swarm_stack_deploy), "+
				"bei Kubernetes der Edge-Agent (Deployment con10er-agent in con10er-system, bereit/gewünscht, NetworkPolicy und ihre Ziele). "+
				"Hosts nur per Docker-TCP brauchen für Domains den Agenten (Befehl unter Hosts › Host hinzufügen).")),
		criticalTool("ingress_set", "updateIngress", auth.PermProxyManage, "Eingang wählen",
			"Eingang auf {mode} umstellen", withRisk(high),
			withDesc("Wählt den Eingang der Installation: gatecontrol, edge (CON10ER Edge im Server, nimmt 80/443 auf den IPs der "+
				"Mandanten und des Servers an) oder none. Routen, Vorschläge und Domains bleiben gleich; nur das Backend wechselt, "+
				"Zertifikate werden neu geholt. DNS-Einträge zeigen danach auf den neuen Eingang (beim Anbieter setzt sie ein Mensch, "+
				"human_step). Nur Plattform-Administratoren.")),
		readTool("edge_status", "getEdgeStatus", auth.PermProxyRead, "Zustand von CON10ER Edge",
			withDesc("Listener (Adresse, Port, Mandant, Fehler wie „Port belegt“), bediente Routen, Zertifikate und Routen, die Edge "+
				"nicht bedienen kann (z. B. „braucht Agent“ oder „Agent aktualisieren“).")),
		readTool("edge_access_log", "getEdgeAccessLog", auth.PermProxyRead, "Zugriffslog von CON10ER Edge",
			withDesc("Anfragen und TCP-Verbindungen über CON10ER Edge, neueste zuerst; note nennt Abweisungen (auth, ip_denied, "+
				"rate_limited, offline, no_route).")),
		readTool("route_user_list", "listRouteUsers", auth.PermProxyRead, "Routen-Benutzer",
			withDesc("Eigene Benutzer des Mandanten nur für Routen mit Routen-Login „Routen-Benutzer“: Routen, zuletzt, gültig bis.")),
		changeTool("route_user_create", "createRouteUser", auth.PermProxyManage, "Routen-Benutzer anlegen",
			"Routen-Benutzer {username} anlegen", withRisk(medium), withSecrets("password"),
			withDesc("Legt einen Routen-Benutzer an (kein Zugang zu CON10ER). Das Passwort (mindestens 12 Zeichen) gibt ein Mensch "+
				"ein: human_step (kind secret) davor und password \"$step:N\". validUntil beendet den Zugang.")),
		changeTool("route_user_change", "updateRouteUser", auth.PermProxyManage, "Routen-Benutzer ändern",
			"Routen-Benutzer {userId} ändern", withRisk(medium), withSecrets("password")),
		changeTool("route_user_delete", "deleteRouteUser", auth.PermProxyManage, "Routen-Benutzer löschen",
			"Routen-Benutzer {userId} löschen", withRisk(medium)),

		// Domains per project (M26); domains_apply and its steps are in assistant_domains.go.
		readTool("domains_get", "getStackDomains", auth.PermStackRead, "Domain eines Stacks",
			withDesc("Domain eines Stacks mit Entscheidung pro Dienst, DNS- und Zertifikatsstatus und ob sich die Dienste seitdem geändert haben.")),
		readTool("domains_propose", "proposeStackDomains", auth.PermStackRead, "Domain-Vorschlag für einen Stack",
			withDesc("Schlägt vor, wie die Dienste eines Stacks unter einer Domain erreichbar sind (Haupt-, Subdomain, Pfad, TCP oder nur "+
				"intern, mit Begründung), welche DNS-Einträge nötig sind und was sich ändert (Host-Ports, Routen, Revision). Ändert nichts.")),
		criticalTool("domains_remove", "removeStackDomains", auth.PermProxyManage, "Domain eines Stacks entfernen",
			"Domain von Stack {stack} entfernen (Routen löschen)", withRisk(high)),
		changeTool("domains_adopt", "adoptStackDomainRoutes", auth.PermProxyManage, "Bestehende Routen als Domain übernehmen",
			"Bestehende Routen von Stack {stack} als seine Domain übernehmen", withRisk(low),
			withDesc("Für einen Stack ohne gespeicherte Domain, dessen Dienste schon Routen haben (domains_get zeigt existingRoutes und "+
				"adoptDomain): speichert die Domain-Entscheidung aus diesen Routen. Routen, Zertifikate und compose.yaml bleiben, wie sie sind.")),

		// Stack groups (0.8.1): only how stacks are shown together.
		readTool("list_stack_groups", "listStackGroups", auth.PermStackRead, "Stack-Gruppen",
			withDesc("Gruppen von Stacks des Mandanten (z. B. CON10ER-Plattform) mit ihren Mitgliedern (Host und Compose-Projekt). "+
				"Gruppen sind nur eine Anzeige; die Stacks bleiben getrennt.")),
		changeTool("stack_group_set", "setStackGroup", auth.PermStackWrite, "Stack einer Gruppe zuordnen",
			"Stack {project} auf {env} in die Gruppe {name}", withRisk(low),
			withDesc("Ordnet einen Stack oder ein nicht verwaltetes Compose-Projekt (project = Stack-Name) einer Gruppe zu; "+
				"eine Gruppe mit neuem Namen wird angelegt. Ein Projekt ist in höchstens einer Gruppe.")),
		changeTool("stack_group_clear", "clearStackGroup", auth.PermStackWrite, "Stack aus seiner Gruppe nehmen",
			"Stack {project} auf {env} aus seiner Gruppe nehmen", withRisk(low)),
		changeTool("stack_group_rename", "renameStackGroup", auth.PermStackWrite, "Stack-Gruppe umbenennen",
			"Stack-Gruppe {stackGroup} in {name} umbenennen", withRisk(low)),
		changeTool("stack_group_delete", "deleteStackGroup", auth.PermStackWrite, "Stack-Gruppe auflösen",
			"Stack-Gruppe {stackGroup} auflösen (die Stacks bleiben)", withRisk(low)),
	}
}

// backupTargetCreateTool creates a backup target. For SFTP it plans the
// steps only people may do: confirming the host key (before) and putting
// the generated public key on the target (after). Without a password a
// person enters it in a step before.
func backupTargetCreateTool() toolDef {
	return apiTool(apiToolSpec{name: "backup_target_create", op: "createBackupRepository", title: "Backup-Ziel anlegen", category: catChange,
		perm: auth.PermBackupManage, risk: medium, secrets: backupSecretFields, drop: []string{"clearSecrets"},
		summary: "Backup-Ziel {name} ({kind}) anlegen",
		description: "Legt ein Backup-Ziel (restic-Repository) an: local, sftp, s3, b2 oder rest. Ohne config.password plant CON10ER " +
			"einen Schritt, in dem ein Mensch das restic-Passwort einträgt. SFTP: host, port, user, path; ohne sshPrivateKey erzeugt " +
			"CON10ER einen ed25519-Schlüssel, ohne hostKey plant es einen Schritt, in dem ein Mensch den Host-Schlüssel abruft und " +
			"den Fingerprint bestätigt (das darfst du nie selbst), und danach einen Schritt zum Eintragen des öffentlichen Schlüssels " +
			"auf dem Ziel. Initialisieren danach mit backup_target_init (repositoryId \"$result:N\").",
		prepare: func(ctx context.Context, _ *handlers, args map[string]any, p *toolPrep) error {
			cfg, _ := args["config"].(map[string]any)
			if cfg == nil {
				cfg = map[string]any{}
				args["config"] = cfg
			}
			if cfg["sshKeySealed"] != nil || cfg["sshPublicKey"] != nil {
				return badRequest("config.sshKeySealed und sshPublicKey setzt CON10ER selbst")
			}
			if _, ok := cfg["password"]; !ok {
				ref := newRef()
				p.humanBefore = append(p.humanBefore, humanArgs{Kind: humanSecret, Label: "restic-Passwort", Ref: ref,
					Instruction: "restic-Passwort für " + fmt.Sprint(args["name"]) + " eintragen",
					Detail:      "Ohne dieses Passwort lassen sich die Backups nicht lesen. Bewahre es zusätzlich außerhalb von CON10ER auf.",
					Perms:       []string{auth.PermBackupManage}})
				cfg["password"] = secretRefPrefix + ref
			}
			if args["kind"] != "sftp" {
				return nil
			}
			host, _ := cfg["host"].(string)
			port := intArg(cfg["port"], 22)
			if strings.TrimSpace(host) == "" {
				return badRequest("config.host fehlt")
			}
			env, _ := args["environmentId"].(string)
			if hk, _ := cfg["hostKey"].(string); hk == "" {
				if ps := planStateFrom(ctx); ps == nil || !ps.hostKeys[fmt.Sprintf("%s:%d", host, port)] {
					p.humanBefore = append(p.humanBefore, humanArgs{Kind: humanHostKey, Host: host, Port: port, EnvironmentID: env})
				}
			}
			if cfg["sshPrivateKey"] == nil {
				p.summary += ", SSH-Schlüssel (ed25519) erzeugen"
				p.humanAfter = append(p.humanAfter, humanArgs{Kind: humanManual,
					Instruction: "Öffentlichen Schlüssel auf dem Ziel in ~/.ssh/authorized_keys eintragen",
					Detail:      "Den Schlüssel zeigt das Backup-Ziel unter Backups › Ziele.", Link: "/backups?tab=repositories",
					LinkLabel: "Backup-Ziele öffnen", Perms: []string{auth.PermBackupManage}})
			}
			p.summary += fmt.Sprintf(" – %v@%s:%d%v", cfg["user"], host, port, cfg["path"])
			return nil
		},
		before: func(ctx context.Context, h *handlers, args map[string]any) error {
			cfg, _ := args["config"].(map[string]any)
			if args["kind"] != "sftp" || cfg == nil {
				return nil
			}
			host, _ := cfg["host"].(string)
			port := intArg(cfg["port"], 22)
			if hk, _ := cfg["hostKey"].(string); hk == "" {
				hk = h.hostKeyFromPlan(ctx, host, port)
				if hk == "" {
					return errStatus(http.StatusConflict, "host_key_missing",
						"Der Host-Schlüssel wurde noch nicht von einem Menschen bestätigt")
				}
				cfg["hostKey"] = hk
			}
			if cfg["sshPrivateKey"] == nil {
				priv, _, err := backup.GenerateSSHKey(sshKeyComment(fmt.Sprint(args["name"])))
				if err != nil {
					return err
				}
				cfg["sshPrivateKey"] = priv
			}
			return nil
		},
		result: func(_ context.Context, _ *handlers, _ map[string]any, res any) (any, error) {
			m, ok := res.(map[string]any)
			if !ok {
				return res, nil
			}
			out := map[string]any{"id": m["id"], "name": m["name"], "kind": m["kind"]}
			if c, ok := m["config"].(map[string]any); ok && c["sshPublicKey"] != nil {
				out["sshPublicKey"] = c["sshPublicKey"]
			}
			if hk, ok := m["hostKey"].(map[string]any); ok {
				out["hostKeyFingerprint"] = hk["fingerprint"]
			}
			return out, nil
		},
	})
}

// licenseSetTool enters the licence key. The key never goes through the
// chat: a person types it in a step of the plan ("Lizenzschlüssel
// eintragen", kind secret) right before.
func licenseSetTool() toolDef {
	return apiTool(apiToolSpec{name: "license_set", op: "setLicenseKey", title: "Lizenzschlüssel eintragen", category: catChange,
		perm: auth.PermSettingsManage, risk: medium, secrets: []string{"key"},
		summary: "Lizenzschlüssel eintragen und bei ACTIV.8 an diese Installation binden",
		description: "Trägt einen Lizenzschlüssel (CNTR-…) ein, prüft ihn bei ACTIV.8 und bindet ihn an die Installations-ID; ein " +
			"vorher eingetragener anderer Schlüssel wird freigegeben. Den Schlüssel gibst du nie an: lass key weg, dann plant " +
			"CON10ER davor einen Schritt, in dem ein Mensch ihn einträgt (DU, kind secret). Ohne Internet geht es nur mit einer " +
			"signierten Lizenzdatei unter Einstellungen › Server › Lizenz.",
		prepare: func(_ context.Context, _ *handlers, args map[string]any, p *toolPrep) error {
			switch v := args["key"].(type) {
			case nil:
				ref := newRef()
				p.humanBefore = append(p.humanBefore, humanArgs{Kind: humanSecret, Label: "Lizenzschlüssel", Ref: ref,
					Instruction: "Lizenzschlüssel eintragen",
					Detail: "Den Schlüssel (CNTR-…) findest du in der E-Mail nach dem Kauf und im Kundenkonto bei ACTIV.8. " +
						"Er wird an diese Installation gebunden.",
					Link: "/settings/server/license", LinkLabel: "Lizenz öffnen", Perms: []string{auth.PermSettingsManage}})
				args["key"] = secretRefPrefix + ref
			case string:
				if !strings.HasPrefix(v, secretRefPrefix) {
					return badRequest("key: den Lizenzschlüssel trägt ein Mensch ein (key weglassen)")
				}
			default:
				return badRequest("key: den Lizenzschlüssel trägt ein Mensch ein, nie über den Chat (key weglassen)")
			}
			return nil
		},
	})
}

// environmentCreateTool adds a host. An agent host needs a person to run
// the enrollment command on it; the plan waits until the agent connects.
func environmentCreateTool() toolDef {
	return apiTool(apiToolSpec{name: "environment_create", op: "createEnvironment", title: "Umgebung hinzufügen", category: catChange,
		perm: auth.PermEnvironmentManage, risk: medium, secrets: []string{"tls.key"},
		summary: "Umgebung {name} hinzufügen ({connection})",
		description: "Fügt einen Host hinzu: connection agent (Standard; ein Mensch führt danach den Agent-Befehl auf dem Host aus – " +
			"CON10ER plant dafür einen Schritt und macht weiter, sobald der Agent verbunden ist), socket (Unix-Socket auf dem " +
			"Server, z. B. Podman: /run/podman/podman.sock) oder tcp-tls (Docker-API über TCP mit gegenseitigem TLS; den privaten " +
			"Schlüssel tls.key trägt am besten ein Mensch ein). runtime docker oder podman; labels und location für Wartungsfenster und Filter.",
		prepare: func(ctx context.Context, h *handlers, args map[string]any, p *toolPrep) error {
			if err := h.cloudCheckOwnHosts(ctx, tenantOfCtx(ctx)); err != nil {
				return err
			}
			if c, _ := args["connection"].(string); c == "" || c == "agent" {
				p.humanAfter = append(p.humanAfter, humanArgs{Kind: humanManual,
					Instruction: "Agent auf dem Host einrichten: den Befehl kopieren und dort ausführen",
					Detail:      "Der Plan läuft weiter, sobald der Agent verbunden ist.", Link: "/hosts/new?enroll={id}",
					LinkLabel: "Befehl anzeigen", Check: &humanCheck{Kind: "environment_connected", EnvironmentID: "{id}"},
					Perms: []string{auth.PermEnvironmentManage}})
			}
			return nil
		},
	})
}

func intArg(v any, def int) int {
	switch t := v.(type) {
	case nil:
		return def
	case float64:
		return int(t)
	case int:
		return t
	case interface{ Int64() (int64, error) }:
		if n, err := t.Int64(); err == nil {
			return int(n)
		}
	}
	return def
}

func newRef() string { return uuid.NewString() }

// excludedOperations are API operations without a tool, with the reason.
var excludedOperations = map[string]string{ //nolint:gosec // reasons, not credentials
	// CON10ER Cloud (0.11.0): customers and their subscriptions belong to the shop and the operator.
	"getAssistantAutonomy":    "Wie selbständig der Assistent arbeitet, bestimmt der Mensch; dem Chat sagt es CON10ER selbst",
	"updateAssistantAutonomy": "Der Assistent ändert seine eigene Stufe nie; das macht nur ein Mensch in seiner Sitzung",
	"listCloudTenants":        "Cloud-Kunden verwaltet der Shop über sein Dienstkonto oder der Betreiber im Browser",
	"getCloudTenant":          "Cloud-Kunden verwaltet der Shop über sein Dienstkonto oder der Betreiber im Browser",
	"createCloudTenant":       "Cloud-Mandanten legt nur der Shop nach einer Bestellung an",
	"updateCloudTenant":       "Plan, Limits und Sperre eines Kunden ändert nur der Shop oder ein Mensch beim Betreiber",
	"deleteCloudTenant":       "Einen Kunden mit allen Daten löscht nur der Shop, der Ablauf der Frist oder ein Mensch",
	"resendCloudInvitation":   "Einladungen an Kunden verschickt nur der Shop oder ein Mensch beim Betreiber",
	"cloudSlugAvailable":      "Nur für die Bestellung im Shop",
	"cloudEmailAvailable":     "Verrät, ob eine Adresse ein Konto hat – nur für die Bestellung im Shop",
	"getCloudWorkspace":       "Plan und Nutzung zeigt die Oberfläche; Limits meldet jede abgelehnte Änderung selbst",
	"cloudAddressAvailable":   "Die Adresse wählt der Server beim Anlegen selbst; die Prüfung braucht nur das Formular",
	"listCloudHosts":          "Die Hosts von CON10ER Cloud verwaltet nur ein Mensch beim Betreiber",
	"checkCloudHost":          "Die Hosts von CON10ER Cloud verwaltet nur ein Mensch beim Betreiber",
	"addCloudHost":            "Die Hosts von CON10ER Cloud verwaltet nur ein Mensch beim Betreiber",
	"updateCloudHost":         "Die Hosts von CON10ER Cloud verwaltet nur ein Mensch beim Betreiber",
	"removeCloudHost":         "Die Hosts von CON10ER Cloud verwaltet nur ein Mensch beim Betreiber",
	"listCloudHostStacks":     "Umzüge zwischen Cloud-Hosts startet und beendet nur ein Mensch beim Betreiber",
	"listCloudMoves":          "Umzüge zwischen Cloud-Hosts startet und beendet nur ein Mensch beim Betreiber",
	"startCloudMove":          "Umzüge zwischen Cloud-Hosts startet und beendet nur ein Mensch beim Betreiber",
	"cancelCloudMove":         "Umzüge zwischen Cloud-Hosts startet und beendet nur ein Mensch beim Betreiber",
	"deleteCloudLeftover":     "Alte Daten von Kunden löscht nur ein Mensch beim Betreiber",
	"getCloudSettings":        "Obergrenzen, App-Domain und Backup-Ziel legt nur ein Mensch beim Betreiber fest",
	"updateCloudSettings":     "Obergrenzen, App-Domain und Backup-Ziel legt nur ein Mensch beim Betreiber fest",
	"getCloudAppDomain":       "App-Domain und ihr Wildcard-Zertifikat richtet nur ein Mensch beim Betreiber ein",
	"listCloudStackBackups":   "Gehört zum Zurücksetzen eines Stacks, das nur ein Mensch auslöst",
	"restoreCloudStackBackup": "Überschreibt Daten eines Stacks; das löst nur ein Mensch aus",
	"getCloudShopLink":        "Den Zugang des Shops verwaltet nur ein Mensch in seiner Anmeldesitzung",
	"connectCloudShop":        "Den Shop verbindet nur ein Mensch mit frischer Bestätigung, nie ein Assistent",
	"rotateCloudShopToken":    "Das Token des Shops erneuert nur ein Mensch mit frischer Bestätigung, nie ein Assistent",
	"disconnectCloudShop":     "Den Shop trennt nur ein Mensch mit frischer Bestätigung, nie ein Assistent",
	"revealAuditPersonal":     "Namen und Adressen im Audit-Log deckt nur ein Mensch auf; der Assistent sieht sie nie in voller Länge",
	"getAuditPersonal":        "Persönliche Daten im Audit-Log verwaltet nur ein Mensch",
	"eraseAuditPersonal":      "Persönliche Daten im Audit-Log löscht nur ein Mensch, endgültig",
	"updateAuditRetention":    "Die Frist für persönliche Daten im Audit-Log legt nur ein Mensch beim Betreiber fest",
	"exportAuditEvents":       "Datei für Menschen; der Assistent liest das Audit-Log seitenweise (list_audit_events)",
	// Komplettsicherung (0.7.0): passphrases, recovery codes and Einspielen stay with people.
	"setupFullBackupKey":          "Passphrase und Wiederherstellungscode legt nur ein Mensch fest",
	"changeFullBackupPassphrase":  "Passphrase ändert nur ein Mensch",
	"renewFullBackupRecoveryCode": "Wiederherstellungscode erzeugt und notiert nur ein Mensch",
	"testRestoreFullBackup":       "Probe-Wiederherstellung braucht die Passphrase – nur ein Mensch",
	"createFullBackupImport":      "Import öffnen und hochladen: nur im Browser eines Menschen",
	"unlockFullBackupImport":      "Entsperren braucht die Passphrase – nur ein Mensch",
	"applyFullBackupImport":       "Einspielen entscheidet ein Mensch nach der Vorschau (mit Sicherungspunkt)",
	"undoFullBackupImport":        "Rückgängig machen entscheidet ein Mensch",
	"cancelFullBackupImport":      "Import abbrechen: nur der Mensch, der ihn begonnen hat",
	"openSetupRestore":            "Ersteinrichtung eines leeren Servers: nur im Browser mit Setup-Token",
	"getSetupRestore":             "Ersteinrichtung eines leeren Servers: nur im Browser mit Setup-Token",
	"unlockSetupRestore":          "Ersteinrichtung eines leeren Servers: nur im Browser mit Setup-Token",
	"applySetupRestore":           "Ersteinrichtung eines leeren Servers: nur im Browser mit Setup-Token",
	// Signing in, sessions and the own account: only people, in their browser.
	"getAuthStatus": "Anmeldung und Sitzung: nur im Browser eines Menschen",
	// Profile (0.4.2): the assistant only reads its own profile (get_my_account).
	"updateMyProfile":            "Eigenes Profil ändert nur der Mensch selbst (Einstellungen › Persönlich)",
	"changeMyEmail":              "E-Mail-Adresse: nur der Mensch selbst, mit Passwort",
	"resendMyEmailConfirmation":  "E-Mail-Bestätigung: nur der Mensch selbst",
	"cancelMyEmailChange":        "E-Mail-Adresse: nur der Mensch selbst",
	"confirmEmail":               "Bestätigungslink aus einer E-Mail: nur im Browser eines Menschen",
	"setMyAvatar":                "Profilbild lädt der Mensch selbst hoch",
	"deleteMyAvatar":             "Profilbild: nur der Mensch selbst",
	"getUserAvatar":              "Bilddatei für die Oberfläche",
	"getAppLogo":                 "Logo einer App-Vorlage: Bilddatei für die Oberfläche",
	"forgotPassword":             "Passwort vergessen: nur im Browser eines Menschen",
	"resetPassword":              "Passwort-Link aus einer E-Mail: nur im Browser eines Menschen",
	"getSystemEmail":             "E-Mail-Versand richtet ein Admin in der Oberfläche ein (Einstellungen › Server › E-Mail-Versand)",
	"bookScanModule":             "Scanner-Module bucht nur ein Mandanten-Admin in der Oberfläche (Einstellungen › Mandant › Scanner), mit Bestätigung des Preises",
	"cancelScanModule":           "Scanner-Module kündigt nur ein Mandanten-Admin in der Oberfläche (Einstellungen › Mandant › Scanner)",
	"setScanModuleCap":           "Die Kostengrenze eines Moduls setzt nur ein Mandanten-Admin in der Oberfläche (Einstellungen › Mandant › Scanner)",
	"getScanModuleAdmin":         "Preise und Angebote der Scanner-Module verwaltet der Betreiber in der Oberfläche (Einstellungen › Server › Scanner-Module)",
	"setScanModuleSettings":      "Preise und Angebote der Scanner-Module verwaltet der Betreiber in der Oberfläche (Einstellungen › Server › Scanner-Module)",
	"setScanModuleOffer":         "Preise und Angebote der Scanner-Module verwaltet der Betreiber in der Oberfläche (Einstellungen › Server › Scanner-Module)",
	"addScanModuleAddonKey":      "Lizenzschlüssel der Scanner-Add-ons trägt nur ein Mensch ein (Einstellungen › Server › Scanner-Module)",
	"removeScanModuleAddonKey":   "Lizenzschlüssel der Scanner-Add-ons entfernt nur ein Mensch (Einstellungen › Server › Scanner-Module)",
	"getScanModuleBilling":       "Abrechnung der Scanner-Module: nur für den Betreiber in der Oberfläche",
	"exportScanModuleBilling":    "Abrechnungsdatei für den Betreiber: Download im Browser",
	"exportModuleRun":            "Datei für den Browser; get_module_run liefert dieselben Befunde",
	"deleteModuleRun":            "Prüfergebnisse löscht nur ein Mensch",
	"getKubernetesCheckSettings": "Ob nach jedem Manifest die Kubernetes-Prüfung läuft, stellt ein Mensch ein (Schwachstellen › Kubernetes)",
	"setKubernetesCheckSettings": "Ob nach jedem Manifest die Kubernetes-Prüfung läuft, stellt ein Mensch ein (Schwachstellen › Kubernetes)",
	"addExternalDomain":          "Domains für den Externen Scan trägt ein Mensch ein und bestätigt sie per DNS (Schwachstellen › Extern)",
	"verifyExternalDomain":       "Den DNS-Nachweis einer Domain prüft ein Mensch, der den TXT-Eintrag angelegt hat (Schwachstellen › Extern)",
	"updateExternalDomain":       "Die wöchentliche Prüfung einer Domain (kostet Scans) schaltet ein Mensch (Schwachstellen › Extern)",
	"deleteExternalDomain":       "Domains und ihre Prüfungen entfernt nur ein Mensch",
	"getScanSettings":            "Den Standard-Scanner stellt der Betreiber in der Oberfläche ein (Einstellungen › Server › Schwachstellen-Scans)",
	"setScanSettings":            "Den Standard-Scanner stellt der Betreiber in der Oberfläche ein (Einstellungen › Server › Schwachstellen-Scans)",
	"startScanAssessment":        "Die KI-Einordnung startet beim Öffnen des Ergebnisses; der Assistent ordnet selbst ein (get_scan)",
	"startModuleRunAssessment":   "Die KI-Einordnung startet beim Öffnen des Ergebnisses; der Assistent ordnet selbst ein (get_module_run)",
	"getAssessmentSettings":      "Ob die KI Scan-Ergebnisse einordnet, stellt ein Mensch in der Oberfläche ein (Einstellungen › Mandant › Schwachstellen-Scans)",
	"setAssessmentSettings":      "Ob die KI Scan-Ergebnisse einordnet, stellt ein Mensch in der Oberfläche ein (Einstellungen › Mandant › Schwachstellen-Scans)",
	"setTenantScanSettings":      "Den Scanner des Mandanten wählt ein Mensch in der Oberfläche (Einstellungen › Mandant › Schwachstellen-Scans)",
	"setSystemEmail":             "E-Mail-Versand richtet ein Admin in der Oberfläche ein (Einstellungen › Server › E-Mail-Versand)",
	"deleteSystemEmail":          "E-Mail-Versand schaltet ein Admin in der Oberfläche aus (Einstellungen › Server › E-Mail-Versand)",
	"testSystemEmail":            "Testmail an die eigene Adresse: nur ein Mensch",
	"getLicenseSummary":          "Kurzfassung der Lizenz für Kennzeichnungen der Oberfläche; license_status enthält alles",
	"importLicenseFile":          "Offline-Lizenzdatei: lädt ein Mensch im Browser hoch (Einstellungen › Server › Lizenz)",
	"importLicenseKeysFile":      "Öffentliche Schlüssel von ACTIV.8: lädt ein Mensch im Browser hoch (Einstellungen › Server › Lizenz)",
	// "Ansicht übernehmen" (0.6.0) is a tool of a person at the operator's own session: never for the assistant.
	"startViewSession":         "Ansicht übernehmen startet nur ein Mensch in seiner Anmeldesitzung, nie ein Assistent",
	"endCurrentViewSession":    "Gehört zur übernommenen Ansicht eines Menschen",
	"extendCurrentViewSession": "Gehört zur übernommenen Ansicht eines Menschen",
	"getCurrentViewSession":    "Gehört zur übernommenen Ansicht eines Menschen",
	"recordViewEvent":          "Protokoll der übernommenen Ansicht eines Menschen",
	"explainViewPermissions":   "Support-Werkzeug der übernommenen Ansicht eines Menschen",
	"getViewTargets":           "Dialog „Ansicht übernehmen“ eines Menschen",
	"listViewSessions":         "Support-Zugänge sind Sache des Betreibers, nicht des Assistenten",
	"endViewSession":           "Support-Zugänge sind Sache des Betreibers, nicht des Assistenten",
	"getSupportAccess":         "Support-Zugänge sind Sache des Betreibers, nicht des Assistenten",
	"updateSupportAccess":      "Support-Zugänge sind Sache des Betreibers, nicht des Assistenten",
	"listMyNotices":            "Persönliche Hinweise im Eingang eines Menschen",
	"markMyNoticesRead":        "Persönliche Hinweise im Eingang eines Menschen",
	// Fernsupport (0.6.0): only a person opens the way in for the vendor, and only the vendor's support writes notes.
	"getRemoteSupport":         "Fernsupport gibt nur ein Mensch frei (Hilfe & Support › Fernsupport), nie ein Assistent",
	"createRemoteSupportGrant": "Fernsupport gibt nur ein Mensch frei (Hilfe & Support › Fernsupport), nie ein Assistent",
	"endRemoteSupportGrant":    "Fernsupport trennt der Mensch, der ihn freigegeben hat, oder der Betreiber",
	"sendVendorNote":           "Notiz des Hersteller-Supports in seiner Fernsupport-Ansicht",
	// Support-Anfragen (0.6.0): a person asks people for help and decides what goes to whom.
	"listSupportRequests":          "Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent",
	"createSupportRequest":         "Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent",
	"getSupportRoute":              "Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent",
	"getSupportRequest":            "Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent",
	"addSupportRequestMessage":     "Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent",
	"uploadSupportRequestFile":     "Anhänge lädt ein Mensch im Browser hoch",
	"downloadSupportRequestFile":   "Anhänge und Support-Pakete lädt ein Mensch im Browser herunter",
	"forwardSupportRequest":        "Weitergeben entscheidet ein Mensch: was mitgeht, bestimmt die Ebene, die weitergibt",
	"escalateSupportRequest":       "An den Hersteller gibt nur der Betreiber selbst weiter, nie ein Assistent",
	"setSupportRequestStatus":      "Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent",
	"releaseSupportRequestMessage": "Was vom Hersteller nach unten geht, entscheidet der Betreiber selbst",
	"downloadSupportVendorFile":    "Anhänge des Herstellers lädt ein Mensch im Browser herunter",
	"getVendorSupport":             "Weitergaben an den Hersteller sind Sache des Betreibers, nicht des Assistenten",
	"getProviderOverview":          "Provider-Verwaltung bleibt bei den Provider-Admins (0.6.0), noch ohne Assistent",
	"createSubTenant":              "Provider-Verwaltung bleibt bei den Provider-Admins (0.6.0), noch ohne Assistent",
	"updateSubTenant":              "Provider-Verwaltung bleibt bei den Provider-Admins (0.6.0), noch ohne Assistent",
	"createSubTenantUser":          "Benutzer anlegen ändert den Zugriff; das tun nur Menschen",
	"createSupportBundle":          "Support-Paket lädt ein Betreiber im Browser herunter (Hilfe & Support › Support-Paket)",
	"previewSupportBundle":         "Support-Paket sieht sich ein Betreiber im Browser an, bevor er es verschickt",
	"importLicenseEolFile":         "EOL-Datei von ACTIV.8: lädt ein Mensch im Browser hoch (Einstellungen › Server › Lizenz)",
	"setup":                        "Ersteinrichtung: nur ein Mensch",
	"login":                        "Anmeldung: nur Menschen",
	"completeLogin":                "Anmeldung (zweiter Faktor): nur Menschen",
	"beginLoginWebAuthn":           "Anmeldung (Passkey): nur Menschen",
	"beginPasskeyLogin":            "Anmeldung (Passkey): nur Menschen",
	"passkeyLogin":                 "Anmeldung (Passkey): nur Menschen",
	"ldapLogin":                    "Anmeldung (Verzeichnis): nur Menschen",
	"listLoginProviders":           "Anmeldeseite: nur Menschen",
	"getPendingLogin":              "Anmeldung: nur Menschen",
	"logout":                       "Sitzung: nur Menschen",
	"getMfaStatus":                 "Zweiter Faktor: gehört zum eigenen Konto eines Menschen",
	"stepUpMfa":                    "Zweiter Faktor: nur Menschen",
	"beginStepUpWebAuthn":          "Zweiter Faktor: nur Menschen",
	"beginTotp":                    "MFA-Einrichtung: nur der Mensch selbst",
	"confirmTotp":                  "MFA-Einrichtung: nur der Mensch selbst",
	"disableTotp":                  "MFA: nur der Mensch selbst",
	"regenerateRecoveryCodes":      "MFA-Wiederherstellungscodes sind Secrets",
	"listWebAuthnCredentials":      "Passkeys: gehören zum eigenen Konto eines Menschen",
	"registerWebAuthnCredential":   "Passkeys: nur der Mensch selbst",
	"beginWebAuthnRegistration":    "Passkeys: nur der Mensch selbst",
	"renameWebAuthnCredential":     "Passkeys: nur der Mensch selbst",
	"deleteWebAuthnCredential":     "Passkeys: nur der Mensch selbst",
	"changeOwnPassword":            "Eigenes Passwort: nur der Mensch selbst",
	"listOwnSessions":              "Eigene Sitzungen: nur der Mensch selbst",
	"revokeOwnSession":             "Eigene Sitzungen: nur der Mensch selbst",
	"listOwnTokens":                "Tokens für sich selbst: nie durch den Assistenten",
	"createOwnToken":               "Tokens für sich selbst: nie durch den Assistenten (das Token wäre ein Secret für das Modell)",
	"revokeOwnToken":               "Tokens für sich selbst: nie durch den Assistenten",
	// Credentials and the definition of rights: kept with people.
	"listAllTokens":             "Token-Verwaltung bleibt Menschen vorbehalten",
	"revokeToken":               "Token-Verwaltung bleibt Menschen vorbehalten",
	"getOAuthRequest":           "OAuth-Zustimmung ist ein Schritt der Weboberfläche für Menschen",
	"approveOAuthRequest":       "OAuth-Zustimmung bleibt Menschen vorbehalten",
	"denyOAuthRequest":          "OAuth-Zustimmung bleibt Menschen vorbehalten",
	"listOAuthGrants":           "Verbundene OAuth-Clients sind Zugänge: nur Menschen verwalten sie",
	"revokeOAuthGrant":          "Verbundene OAuth-Clients sind Zugänge: nur Menschen verwalten sie",
	"createServiceAccount":      "Dienstkonten sind Zugänge: nur Menschen legen sie an",
	"updateServiceAccount":      "Rolle und Sperre von Dienstkonten (auch dem des Assistenten): nur Menschen",
	"deleteServiceAccount":      "Dienstkonten: nur Menschen",
	"listServiceAccountTokens":  "Token-Verwaltung bleibt Menschen vorbehalten",
	"createServiceAccountToken": "Ein neues Token wäre ein Secret für das Modell",
	"revokeServiceAccountToken": "Token-Verwaltung bleibt Menschen vorbehalten",
	"createUser":                "Neue Benutzer (E-Mail-Adresse als Anmeldename, Einladung oder Passwort) legt ein Mensch an",
	"resendUserInvitation":      "Einladungen gehen an E-Mail-Adressen, die der Assistent nicht sieht: sendet ein Mensch",
	"getEmailLoginReport":       "Anmeldung mit E-Mail: der Bericht nennt Adressen, die der Assistent nicht sieht",
	"dismissEmailLoginNotice":   "Persönlicher Hinweis eines Menschen nach dem Update",
	"revertEmailChange":         "„Das war ich nicht“-Link aus der E-Mail eines Menschen",
	"createRole":                "Rollen definieren die Rechte aller (auch des Assistenten): nur Menschen",
	"updateRole":                "Rollen definieren die Rechte aller (auch des Assistenten): nur Menschen",
	"deleteRole":                "Rollen definieren die Rechte aller: nur Menschen",
	"linkUserIdentity":          "Verknüpfung externer Konten ist Anmeldung: nur Menschen",
	"unlinkUserIdentity":        "Verknüpfung externer Konten ist Anmeldung: nur Menschen",
	"createIdentityProvider":    "Identitätsanbieter steuern die Anmeldung und enthalten Secrets: nur Menschen",
	"updateIdentityProvider":    "Identitätsanbieter steuern die Anmeldung und enthalten Secrets: nur Menschen",
	"deleteIdentityProvider":    "Identitätsanbieter steuern die Anmeldung: nur Menschen",
	"testIdentityProvider":      "Test mit Passwort eines Benutzers: nur Menschen",
	"replaceGroupMappings":      "Gruppen-Zuordnungen vergeben Rollen bei der Anmeldung: nur Menschen",
	"getCloudSso":               "Firmenanmeldung des Cloud-Mandanten steuert die Anmeldung: nur Menschen",
	"getCloudSsoProvider":       "Firmenanmeldung des Cloud-Mandanten steuert die Anmeldung: nur Menschen",
	"createCloudSsoProvider":    "Firmenanmeldung steuert die Anmeldung und enthält Secrets: nur Menschen",
	"updateCloudSsoProvider":    "Firmenanmeldung steuert die Anmeldung und enthält Secrets: nur Menschen",
	"deleteCloudSsoProvider":    "Firmenanmeldung steuert die Anmeldung: nur Menschen",
	"testCloudSsoProvider":      "Verbindungstest der Firmenanmeldung gehört zur Einrichtung: nur Menschen",
	"listCloudSsoMappings":      "Gruppen-Zuordnungen der Firmenanmeldung: nur Menschen",
	"replaceCloudSsoMappings":   "Gruppen-Zuordnungen vergeben Rollen bei der Anmeldung: nur Menschen",
	"updateAuthSettings":        "Anmelde-Richtlinie (MFA): nur Menschen",
	// The assistant and approvals.
	"setAssistantEnabled":           "Der Not-Aus gehört den Menschen",
	"getAssistantSettings":          "Einstellungen des Assistenten (Anbieter, Schlüssel): nur Menschen",
	"updateAssistantSettings":       "Einstellungen des Assistenten: der Assistent ändert seine eigenen Grenzen nie",
	"listAssistantModels":           "Modellauswahl des Chats gehört zu den Einstellungen: nur Menschen",
	"getAssistantSharing":           "Anbieter-Zugang und Kosten des Betreibers: nur Menschen (0.8.0)",
	"updateAssistantSharing":        "Freigabe des Anbieter-Zugangs und Limits: der Assistent ändert seine eigenen Grenzen nie",
	"getAssistantTenantProvider":    "Anbieter-Zugang des Mandanten: nur Menschen",
	"updateAssistantTenantProvider": "Eigener Anbieter-Schlüssel des Mandanten: nur Menschen",
	"testAssistantTenantProvider":   "Verbindungstest des eigenen Anbieters: nur Menschen",
	"listAssistantTenantModels":     "Modellauswahl des eigenen Anbieters gehört zu den Einstellungen: nur Menschen",
	"listAssistantProgramAccess":    "Zugänge des Assistenten verwalten nur Menschen",
	"createAssistantProgramAccess":  "Zugänge des Assistenten legen nur Menschen an",
	"getAssistantRules":             "Regeln des Assistenten: Werte über get_assistant_usage",
	"updateAssistantRules":          "Regeln des Assistenten (Tageslimit, Backup vor Änderungen): der Assistent ändert seine Grenzen nie",
	"createMaintenanceWindow":       "Wartungsfenster begrenzen den Assistenten: nur Menschen",
	"updateMaintenanceWindow":       "Wartungsfenster begrenzen den Assistenten: nur Menschen",
	"deleteMaintenanceWindow":       "Wartungsfenster begrenzen den Assistenten: nur Menschen",
	"approveApproval":               "Freigeben dürfen nur Menschen",
	"updateApprovalRule":            "Vier-Augen-Regeln begrenzen auch den Assistenten: nur Menschen ändern sie",
	"switchTenant":                  "Mandant der Sitzung eines Menschen; der Assistent bleibt im Mandanten seines Tokens",
	// Monitoring (M32).
	"getPublicStatusPage":      "Öffentliche Ansicht ohne Anmeldung; status_page_list und uptime_list liefern dieselben Daten",
	"getPrometheusSettings":    "Prometheus-Export richtet ein Mensch ein (Einstellung der Plattform)",
	"updatePrometheusSettings": "Der Token des Prometheus-Exports ist ein Geheimnis: ein Mensch erzeugt ihn",
	"createTenantUser":         "Neue Benutzer brauchen ein Passwort: legt ein Mensch an",
	"rejectApproval":           "Ablehnen dürfen nur Menschen",
	"rescheduleApproval":       "Den Zeitpunkt wählen die Menschen, die freigeben",
	"cancelApproval":           "Zurückziehen in der Oberfläche; der Assistent schlägt stattdessen einen neuen Plan vor",
	"pauseApproval":            "Anhalten nach einem Schritt entscheidet der Mensch, der zusieht",
	"undoApproval":             "Rückgängig macht der Mensch mit einem Klick; der Assistent schlägt sonst einen neuen Plan vor",
	"revealApprovalSecret":     "Secret-Werte erreichen nie ein Modell",
	"completeApprovalStep":     "Schritte für Menschen (DU) erledigen nur Menschen",
	"getApprovalSummary":       "Zähler der Glocke für die Oberfläche; list_approvals liefert die Anfragen",
	"listAssistantTools":       "Der Werkzeugkatalog selbst (MCP: tools/list)",
	"listConversations":        "Chat-Verläufe: der Chat ist der Assistent",
	"createConversation":       "Chat-Verläufe: der Chat ist der Assistent",
	"getConversation":          "Chat-Verläufe: der Chat ist der Assistent",
	"deleteConversation":       "Chat-Verläufe: der Chat ist der Assistent",
	"listConversationVault":    "Chat-Verläufe: Tresor-Zugänge eines Gesprächs zeigt die Oberfläche",
	"sendChatMessage":          "Chat-Verläufe: der Chat ist der Assistent",
	"sendHandbookFeedback":     "Rückmeldung zum Handbuch gibt ein Mensch",
	// Secrets that must never reach a model.
	"revealStackSecret": "Secret-Werte erreichen nie ein Modell",
	// Tresor (0.5.0): values are set and replaced by people only; the
	// assistant uses entries server-side without seeing them (phase 2).
	"deleteVaultEntry":            "Tresor-Einträge löscht nur ein Mensch (0.8.0: auch der eingebaute Assistent nie, im Werkzeug und im API-Handler gesperrt)",
	"rotateVaultEntry":            "Neue Tresor-Werte trägt nur ein Mensch ein",
	"testVaultEntry":              "Nutzt den gespeicherten Wert; kommt mit den KI-Werkzeugen des Tresors (Phase 2)",
	"moveStackSecretToVault":      "Verschiebt einen Secret-Wert; entscheidet nur ein Mensch",
	"rotateStackGitWebhookSecret": "Das neue Webhook-Secret würde nur in der Antwort stehen (Secret für das Modell)",
	"createEnrollment":            "Das Einmal-Token des Agenten ist ein Secret: den Befehl holt ein Mensch (Schritt nach environment_create)",
	"generateBackupSSHKey":        "Teil von backup_target_create (der Schlüssel entsteht im Server, nie beim Modell)",
	"testBackupRepositoryConfig":  "Test mit eingegebenen Secrets gehört ins Formular; gespeicherte Ziele testet backup_target_test",
	"inspectContainer":            "Rohdaten mit Werten von Umgebungsvariablen; get_container liefert Details ohne Werte",
	"getTerminalRecording":        "Terminal-Aufzeichnungen können eingetippte Secrets enthalten",
	// Terminals and files: deliberately not offered.
	"listContainerFiles":       "Dateizugriff in Containern bleibt Menschen vorbehalten (Secrets in Dateien)",
	"statContainerFile":        "Dateizugriff in Containern bleibt Menschen vorbehalten",
	"readContainerFile":        "Dateizugriff in Containern bleibt Menschen vorbehalten (Secrets in Dateien)",
	"writeContainerFile":       "Dateizugriff in Containern bleibt Menschen vorbehalten",
	"deleteContainerFile":      "Dateizugriff in Containern bleibt Menschen vorbehalten",
	"createContainerDirectory": "Dateizugriff in Containern bleibt Menschen vorbehalten",
	"renameContainerFile":      "Dateizugriff in Containern bleibt Menschen vorbehalten",
	"listVolumeFiles":          "Dateizugriff in Volumes bleibt Menschen vorbehalten (Secrets in Dateien)",
	"statVolumeFile":           "Dateizugriff in Volumes bleibt Menschen vorbehalten",
	"readVolumeFile":           "Dateizugriff in Volumes bleibt Menschen vorbehalten (Secrets in Dateien)",
	"writeVolumeFile":          "Dateizugriff in Volumes bleibt Menschen vorbehalten",
	"deleteVolumeFile":         "Dateizugriff in Volumes bleibt Menschen vorbehalten",
	"createVolumeDirectory":    "Dateizugriff in Volumes bleibt Menschen vorbehalten",
	"renameVolumeFile":         "Dateizugriff in Volumes bleibt Menschen vorbehalten",
	// Display only.
	"getStackLayout": "Nur Darstellung (Positionen der grafischen Ansicht)",
	"putStackLayout": "Nur Darstellung (Positionen der grafischen Ansicht)",
	// Docker Swarm (M21).
	"getSwarmInfo":       "Kopfdaten des Swarms: list_environments liefert sie im Feld swarm",
	"createSwarmService": "Services legt der Assistent über swarm_stack_deploy an (Compose-Datei, im Plan als Diff prüfbar)",
	"listSwarmNetworks":  "Overlay-Netze verwaltet ein Mensch auf der Seite Netzwerke; Stacks bringen ihre Netze in der Compose-Datei mit",
	"createSwarmNetwork": "Overlay-Netze verwaltet ein Mensch auf der Seite Netzwerke; Stacks bringen ihre Netze in der Compose-Datei mit",
	"listSwarmConfigs":   "Configs verwaltet ein Mensch auf der Seite Configs & Secrets",
	"createSwarmConfig":  "Inhalte von Configs können Secrets enthalten: nur Menschen",
	"removeSwarmConfig":  "Configs verwaltet ein Mensch auf der Seite Configs & Secrets",
	"listSwarmSecrets":   "Secrets verwaltet ein Mensch auf der Seite Configs & Secrets",
	"createSwarmSecret":  "Secret-Werte erreichen nie ein Modell",
	"removeSwarmSecret":  "Secrets verwaltet ein Mensch auf der Seite Configs & Secrets",
	// Built-in proxy (M25, M27).
	// Kubernetes (M22).
	"testKubernetesConnection":    "Test mit eingegebenen Zugangsdaten (Token, Kubeconfig) gehört ins Formular",
	"listKubernetesNamespaces":    "Gehört zur Seite Host hinzufügen (mit eingegebenen Zugangsdaten)",
	"listKubeconfigContexts":      "Gehört zur Seite Host hinzufügen (die Kubeconfig enthält Secrets)",
	"createKubernetesEnvironment": "Zugangsdaten (Token, Kubeconfig) sind Secrets: einen Cluster fügt ein Mensch hinzu",
	"getKubernetesOverview":       "Zähler für Seitenleiste und Kopf der Seiten; k8s_list_workloads, k8s_list_pods und k8s_list_nodes liefern die Daten",
	"getKubernetesPod":            "Einzelner Pod: k8s_list_pods und k8s_get_workload liefern dieselben Angaben",
	"getKubernetesObjectYaml":     "Rohdaten eines Objekts für den YAML-Dialog; die k8s_*-Werkzeuge liefern die Angaben aufbereitet",
	"listKubernetesConfigs":       "ConfigMaps und Secrets verwaltet ein Mensch; Manifeste wendet k8s_apply_manifest an",
}

// handWrittenOps names the operations of the tools written by hand.
var handWrittenOps = map[string][]string{
	"list_environments":    {"listEnvironments"},
	"get_host_stats":       {"getHostStats"},
	"list_containers":      {"listContainers"},
	"get_container":        {"getContainer"},
	"get_container_logs":   {"getContainerLogs"},
	"list_stacks":          {"listStacks"},
	"get_stack":            {"getStack"},
	"list_images":          {"listImages"},
	"list_scans":           {"listLatestScans"},
	"get_scan":             {"getScan", "getScanAssessment"},
	"export_scan_report":   {"exportScan"},
	"list_jobs":            {"listJobs"},
	"get_job":              {"getJob"},
	"list_backup_policies": {"listBackupPolicies"},
	"get_approval":         {"getApproval"},
	"container_start":      {"containerAction"},
	"container_remove":     {"removeContainer"},
	"stack_update_draft":   {"saveStackDraft"},
	"stack_deploy":         {"deployStack"},
	"image_pull":           {"pullImage"},
	"scan_image":           {"startScan"},
	"get_scan_modules":     {"getScanModules", "quoteScanModule", "listConfigRules"},
	"get_scan_overview":    {"getScanModuleOverview"},
	"list_module_findings": {"listModuleFindings"},
	"get_module_run":       {"getModuleRun", "listModuleRuns", "getModuleRunAssessment"},
	"list_sbom_packages":   {"listSbomPackages"},
	"scan_secrets":         {"startModuleScan"},
	"scan_config":          {"startModuleScan"},
	"scan_host":            {"startModuleScan"},
	"scan_sbom":            {"startModuleScan"},
	"secret_to_vault":      {"moveSecretToVault"},
	"scan_k8s":             {"startModuleScan"},
	"k8s_fix_suggestion":   {"listKubernetesRules"},
	"get_external_scan":    {"getExternalScan", "getExternalRun", "listExternalRuns"},
	"scan_external":        {"startExternalScan"},
	"backup_run":           {"runBackupPolicy"},
	"job_create":           {"createJob"},
	"propose_plan":         {"createApproval"},
	toolVaultCreate:        {"createVaultEntry"},
	toolVaultSetValue:      {"updateVaultEntry"},
	toolDomainsApply:       {"applyStackDomains"},
	toolAppPublish:         {"installApp"},
	toolDomainsDNS:         {"setStackDomainDNSRecords"},
	toolHandbookSearch:     {"searchHandbook"},
	toolHandbookRead:       {"getHandbookArticle"},
	// Docker Swarm (M21), see swarm_tools.go.
	"swarm_list_nodes":           {"listSwarmNodes"},
	"swarm_list_services":        {"listSwarmServices"},
	"swarm_get_service":          {"getSwarmService"},
	"swarm_service_logs":         {"getSwarmServiceLogs"},
	"swarm_list_stacks":          {"listSwarmStacks"},
	"swarm_get_stack":            {"getSwarmStack"},
	"swarm_service_scale":        {"swarmServiceAction"},
	"swarm_service_update_image": {"swarmServiceAction"},
	"swarm_service_rollback":     {"swarmServiceAction"},
	"swarm_service_restart":      {"swarmServiceAction"},
	"swarm_service_remove":       {"removeSwarmService"},
	"swarm_node_availability":    {"updateSwarmNode"},
	"swarm_stack_deploy":         {"deploySwarmStack"},
	"swarm_stack_remove":         {"removeSwarmStack"},
	// Kubernetes (M22), see assistant_kubernetes.go.
	"k8s_list_workloads":   {"listKubernetesWorkloads"},
	"k8s_get_workload":     {"getKubernetesWorkloadPods"},
	"k8s_list_pods":        {"listKubernetesPods"},
	"k8s_list_services":    {"listKubernetesServices"},
	"k8s_list_nodes":       {"listKubernetesNodes"},
	"k8s_restart_workload": {"restartKubernetesWorkload"},
	"k8s_scale_workload":   {"scaleKubernetesWorkload"},
	"k8s_apply_manifest":   {"previewKubernetesManifest", "applyKubernetesManifest"},
}
