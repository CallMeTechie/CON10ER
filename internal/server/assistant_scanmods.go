package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/scanmods"
)

// Tools of the scanner modules (0.9.0). The assistant may start the
// modules the tenant booked; every scan counts like one started by a
// person, and the plan step names the price. The re-check right after a
// fix of the same stack is free. Findings come with a suggested change
// (compose lines, daemon.json lines); changes of the host are manual
// instructions for a person. The assistant never creates exceptions or
// false alarms of the modules: a person decides those.

type moduleScanArgs struct {
	EnvironmentID string `json:"environmentId"`
	StackID       string `json:"stackId,omitempty"`
	Image         string `json:"image,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

type externalScanArgs struct {
	Domains []string `json:"domains"`
	Reason  string   `json:"reason,omitempty"`
}

type moduleReadArgs struct {
	Module        string `json:"module"`
	EnvironmentID string `json:"environmentId,omitempty"`
	StackID       string `json:"stackId,omitempty"`
	Severity      string `json:"severity,omitempty"`
	Result        string `json:"result,omitempty"`
	Limit         int    `json:"limit,omitempty"`
}

// moduleScanTool starts a scan of one module as plan step.
func moduleScanTool(name, module, title, what string, schema map[string]any) toolDef {
	return tool(toolDef{name: name, title: title, category: catChange, perm: auth.PermScanRun, risk: low,
		description: what + " Kostet einen Scan des Moduls " + scanmods.Name(module) + " (siehe get_scan_modules: Preis und Kontingent); " +
			"die Nachprüfung gleich nach deiner Korrektur desselben Stacks ist kostenlos. Ohne Buchung lehnt CON10ER ab.",
		schema: schema},
		func(ctx context.Context, h *handlers, a *moduleScanArgs) (toolPrep, error) {
			if err := requireArg("environmentId", a.EnvironmentID); err != nil {
				return toolPrep{}, err
			}
			if module == scanmods.Config || (module != scanmods.Host && module != scanmods.Kubernetes && a.Image == "") {
				if err := requireArg("stackId", a.StackID); err != nil && module == scanmods.Config {
					return toolPrep{}, err
				}
			}
			if _, err := requireEnv(ctx, auth.PermScanRun, a.EnvironmentID); err != nil {
				return toolPrep{}, err
			}
			e, err := h.opts.Store.GetEnvironment(ctx, a.EnvironmentID)
			if err != nil {
				return toolPrep{}, envNotFound(err)
			}
			t := moduleScanTarget{Module: module, StackID: a.StackID, Image: a.Image, Host: module == scanmods.Host, Cluster: module == scanmods.Kubernetes,
				Source: scanmods.SourceAssistant}
			if err := h.validModuleTarget(ctx, e.ID, &t); err != nil {
				return toolPrep{}, err
			}
			tenant := envTenant(e)
			now := time.Now().UTC()
			d, err := h.gateModule(ctx, moduleScanCtx{tenant: tenant, module: module, source: scanmods.SourceAssistant,
				freeRecheck: h.freeRecheck(ctx, tenant, module, scanmods.SourceAssistant, a.StackID, now)}, now)
			if err != nil {
				return toolPrep{}, err
			}
			if !d.Allowed {
				return toolPrep{}, errModuleLocked(d)
			}
			target := "Host " + e.Name
			switch {
			case module == scanmods.Kubernetes:
				target = "Cluster " + e.Name
			case a.StackID != "":
				if s, err := h.opts.Store.GetStack(ctx, a.StackID); err == nil {
					target = "Stack " + s.Name
				}
			case a.Image != "":
				target = "Image " + a.Image
			}
			cost := "1 Scan"
			switch {
			case d.FreeReason != "":
				cost += " · kostenlose Nachprüfung"
			case d.Billable:
				cost += " · " + euro(d.PriceCents)
			default:
				cost += " · ohne Einzelpreis"
			}
			return toolPrep{envID: e.ID, stackID: a.StackID, perms: []string{auth.PermScanRun},
				summary: fmt.Sprintf("%s: %s prüfen · %s", scanmods.Name(module), target, cost),
				details: []planDetail{{Label: "Kosten", Value: cost}}}, nil
		},
		func(ctx context.Context, h *handlers, a *moduleScanArgs) (any, error) {
			body := api.ModuleScanRequest{EnvironmentId: a.EnvironmentID}
			if a.StackID != "" {
				body.StackId = &a.StackID
			}
			if a.Image != "" {
				body.Image = &a.Image
			}
			return h.StartModuleScan(ctx, api.StartModuleScanRequestObject{Module: api.ScanModuleKey(module), Body: &body})
		})
}

func scanModuleTools() []toolDef {
	stackOrImage := objSchema(withReason(map[string]any{"environmentId": strProp("ID der Umgebung"),
		"stackId": strProp("ID des Stacks (Compose-Datei, .env und seine Images)"), "image": strProp("Oder: ein einzelnes Image")}), "environmentId")
	stackOnly := objSchema(withReason(map[string]any{"environmentId": strProp("ID der Umgebung"), "stackId": strProp("ID des Stacks")}),
		"environmentId", "stackId")
	hostOnly := objSchema(withReason(map[string]any{"environmentId": strProp("ID der Umgebung (des Hosts)")}), "environmentId")
	clusterOnly := objSchema(withReason(map[string]any{"environmentId": strProp("ID der Kubernetes-Umgebung")}), "environmentId")
	moduleEnum := map[string]any{"type": "string", "enum": scanmods.Paid, "description": "Modul"}
	return []toolDef{
		readOnly(toolDef{name: "get_scan_modules", title: "Scanner-Module des Mandanten",
			description: "Welche Scanner-Module der Mandant hat (Schwachstellen-Scan der Images ist immer dabei; Secrets, Konfiguration, " +
				"Host-Check, SBOM, Kubernetes-Prüfung und Externer Scan sind gebucht oder nicht), zu welchem Preis, was der Monat bisher kostet und ob ein Scan jetzt möglich ist. " +
				"Mit module (und environmentId, stackId) kommt das Angebot für genau diesen Scan dazu: nenne den Preis, bevor du einen " +
				"kostenpflichtigen Scan vorschlägst. Dazu die Regeln der Konfigurations-Prüfung mit ihrer Standard-Aktion.",
			schema: objSchema(map[string]any{"module": moduleEnum, "environmentId": strProp("ID der Umgebung"), "stackId": strProp("ID des Stacks")})},
			noCheck[moduleReadArgs],
			func(ctx context.Context, h *handlers, a *moduleReadArgs) (any, error) {
				res, err := h.GetScanModules(ctx, api.GetScanModulesRequestObject{})
				if err != nil {
					return nil, err
				}
				out := map[string]any{"modules": res}
				if a.Module != "" {
					q, err := h.QuoteScanModule(ctx, api.QuoteScanModuleRequestObject{Module: api.ScanModuleKey(a.Module),
						Params: api.QuoteScanModuleParams{EnvironmentId: nonEmpty(a.EnvironmentID), StackId: nonEmpty(a.StackID)}})
					if err != nil {
						return nil, err
					}
					out["quote"] = q
				}
				rules, err := h.ListConfigRules(ctx, api.ListConfigRulesRequestObject{})
				if err != nil {
					return nil, err
				}
				out["configRules"] = rules
				return out, nil
			}),
		readOnly(toolDef{name: "get_scan_overview", title: "Schwachstellen-Übersicht", perm: auth.PermScanRead,
			description: "Befunde aller Scanner auf einen Blick: Zähler je Modul, was Deploys blockiert und die dringendsten Befunde " +
				"(Zuerst angehen). Ausnahmen und Fehlalarme sind ausgeblendet.",
			schema: objSchema(map[string]any{"environmentId": strProp("Nur diese Umgebung")})},
			noCheck[moduleReadArgs],
			func(ctx context.Context, h *handlers, a *moduleReadArgs) (any, error) {
				return h.GetScanModuleOverview(ctx, api.GetScanModuleOverviewRequestObject{
					Params: api.GetScanModuleOverviewParams{EnvironmentId: nonEmpty(a.EnvironmentID)}})
			}),
		readOnly(toolDef{name: "list_module_findings", title: "Befunde eines Scanner-Moduls", perm: auth.PermScanRead,
			description: "Befunde der letzten Prüfung je Stack, Image, Host oder Cluster eines Moduls (secrets, config, host, kubernetes). " +
				"Jeder Befund nennt Regel, " +
				"Fundort mit Zeile, die Wirkung der Deploy-Richtlinie (action) und einen Korrekturvorschlag (detail.before/after). " +
				"Secret-Werte bleiben verdeckt (nur Anfang, Ende, Länge). Beim Host-Check (alle Ergebnisse mit result) sind Korrekturen " +
				"am Host (z. B. daemon.json) Anleitungen für einen Menschen, keine Schritte für dich.",
			schema: objSchema(map[string]any{"module": map[string]any{"type": "string",
				"enum": []string{scanmods.Secrets, scanmods.Config, scanmods.Host, scanmods.Kubernetes}},
				"environmentId": strProp("ID der Umgebung"), "stackId": strProp("Nur dieser Stack"),
				"severity": map[string]any{"type": "string", "enum": []string{"critical", "high", "medium", "low", "info"}, "description": "Mindestschwere"},
				"result":   map[string]any{"type": "string", "enum": []string{"fail", "warn", "pass", "info", "na"}, "description": "Host-Check: nur dieses Ergebnis"},
				"limit":    intProp("Höchstens so viele Befunde (Standard 50)", 1, 200)}, "module")},
			func(_ context.Context, a *moduleReadArgs) error { return requireArg("module", a.Module) },
			func(ctx context.Context, h *handlers, a *moduleReadArgs) (any, error) {
				limit := a.Limit
				if limit <= 0 || limit > 200 {
					limit = 50
				}
				p := api.ListModuleFindingsParams{EnvironmentId: nonEmpty(a.EnvironmentID), StackId: nonEmpty(a.StackID), Limit: ptr(limit)}
				if a.Severity != "" {
					p.Severity = ptr(api.ModuleSeverity(a.Severity))
				}
				if a.Result != "" {
					p.Result = ptr(api.ListModuleFindingsParamsResult(a.Result))
				}
				return h.ListModuleFindings(ctx, api.ListModuleFindingsRequestObject{Module: api.ScanModuleKey(a.Module), Params: p})
			}),
		readOnly(toolDef{name: "get_module_run", title: "Prüfung eines Scanner-Moduls", perm: auth.PermScanRead,
			description: "Eine Prüfung mit allen Befunden (runId; bei Host und Kubernetes mit Einordnung), oder ohne runId die letzten Prüfungen eines Moduls bzw. Stacks.",
			schema: objSchema(map[string]any{"runId": strProp("ID der Prüfung"), "module": moduleEnum, "environmentId": strProp("ID der Umgebung"),
				"stackId": strProp("ID des Stacks")})},
			noCheck[struct {
				RunID         string `json:"runId,omitempty"`
				Module        string `json:"module,omitempty"`
				EnvironmentID string `json:"environmentId,omitempty"`
				StackID       string `json:"stackId,omitempty"`
			}],
			func(ctx context.Context, h *handlers, a *struct {
				RunID         string `json:"runId,omitempty"`
				Module        string `json:"module,omitempty"`
				EnvironmentID string `json:"environmentId,omitempty"`
				StackID       string `json:"stackId,omitempty"`
			},
			) (any, error) {
				if a.RunID != "" {
					return h.moduleRunForTool(ctx, api.GetModuleRunRequestObject{RunId: a.RunID, Params: api.GetModuleRunParams{Limit: ptr(200)}})
				}
				p := api.ListModuleRunsParams{EnvironmentId: nonEmpty(a.EnvironmentID), TargetId: nonEmpty(a.StackID), Limit: ptr(20)}
				if a.Module != "" {
					p.Module = ptr(api.ScanModuleKey(a.Module))
				}
				return h.ListModuleRuns(ctx, api.ListModuleRunsRequestObject{Params: p})
			}),
		readOnly(toolDef{name: "list_sbom_packages", title: "SBOM und Lizenzen", perm: auth.PermScanRead,
			description: "Pakete und Lizenzen der letzten SBOM eines Stacks oder Hosts, mit Lizenzfamilien und den Lizenzen, die einen Blick " +
				"brauchen (AGPL, SSPL, RSAL, BUSL …) samt Hinweis. Keine Rechtsberatung.",
			schema: objSchema(map[string]any{"environmentId": strProp("ID der Umgebung"), "stackId": strProp("ID des Stacks"),
				"licenseClass": map[string]any{"type": "string", "enum": []string{"review", "none", "ok"}},
				"limit":        intProp("Höchstens so viele Pakete (Standard 50)", 1, 200)})},
			noCheck[struct {
				EnvironmentID string `json:"environmentId,omitempty"`
				StackID       string `json:"stackId,omitempty"`
				LicenseClass  string `json:"licenseClass,omitempty"`
				Limit         int    `json:"limit,omitempty"`
			}],
			func(ctx context.Context, h *handlers, a *struct {
				EnvironmentID string `json:"environmentId,omitempty"`
				StackID       string `json:"stackId,omitempty"`
				LicenseClass  string `json:"licenseClass,omitempty"`
				Limit         int    `json:"limit,omitempty"`
			},
			) (any, error) {
				limit := a.Limit
				if limit <= 0 || limit > 200 {
					limit = 50
				}
				p := api.ListSbomPackagesParams{EnvironmentId: nonEmpty(a.EnvironmentID), StackId: nonEmpty(a.StackID), Limit: ptr(limit)}
				if a.LicenseClass != "" {
					p.LicenseClass = ptr(api.ListSbomPackagesParamsLicenseClass(a.LicenseClass))
				}
				return h.ListSbomPackages(ctx, api.ListSbomPackagesRequestObject{Params: p})
			}),
		moduleScanTool("scan_secrets", scanmods.Secrets, "Secrets suchen",
			"Sucht Secrets im Klartext: in compose.yaml und .env eines Stacks und in seinen Images (oder in einem einzelnen Image).", stackOrImage),
		moduleScanTool("scan_config", scanmods.Config, "Konfiguration prüfen",
			"Prüft die Compose-Konfiguration eines Stacks: privilegiert, Docker-Socket, Capabilities, root, Limits, offene Ports, latest, "+
				"Host-Netzwerk, Healthcheck, schreibbares Dateisystem, Secrets in der Umgebung.", stackOnly),
		moduleScanTool("scan_host", scanmods.Host, "Host-Check (CIS)",
			"Prüft den Docker-Host nach dem CIS Docker Benchmark (Daemon, Dateien, Audit, laufende Container). Korrekturen am Host "+
				"(daemon.json, Rechte, Audit-Regeln) schlägst du nur als Anleitung für einen Menschen vor.", hostOnly),
		moduleScanTool("scan_sbom", scanmods.SBOM, "SBOM erstellen",
			"Erstellt die Stückliste (SBOM) der Images eines Stacks oder eines Images mit Lizenzen; Export als SPDX 2.3 und CycloneDX 1.6.", stackOrImage),
		moduleScanTool("scan_k8s", scanmods.Kubernetes, "Kubernetes-Cluster prüfen",
			"Prüft einen Kubernetes-Cluster nur lesend: RBAC (cluster-admin, Platzhalter, Secrets lesen, default-Dienstkonto), "+
				"Pod-Sicherheit (privilegiert, Host-Namespaces, hostPath, root, Rechteausweitung, Capabilities), NetworkPolicies, "+
				"LoadBalancer/NodePort, Requests/Limits, latest/Digest und Secrets im Klartext. Die Befunde liest du danach mit "+
				"list_module_findings (module kubernetes), Korrekturen mit k8s_fix_suggestion.", clusterOnly),
		readOnly(toolDef{name: "get_external_scan", title: "Externer Scan: Domains und Noten", perm: auth.PermScanRead,
			description: "Die Domains des Mandanten für den Externen Scan (von CON10ER verwaltet, per DNS bestätigt oder wartend) mit der " +
				"letzten Note (A+ bis F) und den Tagen bis zum Ablauf des Zertifikats. Mit runId kommt der ganze Bericht einer Prüfung " +
				"(TLS-Versionen, Cipher, Zertifikat, offene Ports, Sicherheits-Header, Befunde mit Begründung und Korrektur).",
			schema: objSchema(map[string]any{"runId": strProp("ID einer Prüfung (last.id einer Domain)"),
				"domain": strProp("Oder: die letzten Prüfungen dieser Domain")})},
			noCheck[struct {
				RunID  string `json:"runId,omitempty"`
				Domain string `json:"domain,omitempty"`
			}],
			func(ctx context.Context, h *handlers, a *struct {
				RunID  string `json:"runId,omitempty"`
				Domain string `json:"domain,omitempty"`
			},
			) (any, error) {
				if a.RunID != "" {
					return h.GetExternalRun(ctx, api.GetExternalRunRequestObject{RunId: a.RunID})
				}
				if a.Domain != "" {
					return h.ListExternalRuns(ctx, api.ListExternalRunsRequestObject{Params: api.ListExternalRunsParams{Domain: &a.Domain,
						Limit: ptr(10)}})
				}
				return h.GetExternalScan(ctx, api.GetExternalScanRequestObject{})
			}),
		tool(toolDef{name: "scan_external", title: "Domains von außen prüfen", category: catChange, perm: auth.PermScanRun, risk: low,
			description: "Prüft Domains des Mandanten von außen: TLS-Versionen und Cipher, Zertifikat (Kette, Ablauf, Name), offene Ports " +
				"(u. a. Datenbanken, Docker-API, Metriken), Sicherheits-Header, Umleitung auf HTTPS; Note A+ bis F. Nur Domains, die " +
				"CON10ER verwaltet oder die per DNS bestätigt sind (get_external_scan). Jede Domain kostet einen Scan des Moduls " +
				"Externer Scan; ohne Buchung lehnt CON10ER ab. Das Ergebnis liest du danach mit get_external_scan.",
			schema: objSchema(withReason(map[string]any{"domains": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
				"minItems": 1, "maxItems": 20, "description": "Domains (z. B. shop.example.de)"}}), "domains")},
			func(ctx context.Context, h *handlers, a *externalScanArgs) (toolPrep, error) {
				if len(a.Domains) == 0 {
					return toolPrep{}, requireArg("domains", "")
				}
				if _, err := extPrincipal(ctx, auth.PermScanRun); err != nil {
					return toolPrep{}, err
				}
				tenant := settingsTenant(ctx)
				managed := h.managedDomains(ctx, tenant)
				for _, d := range a.Domains {
					if !h.extAllowed(ctx, tenant, strings.ToLower(strings.TrimSpace(d)), managed) {
						return toolPrep{}, fmt.Errorf("%s ist weder von CON10ER verwaltet noch per DNS bestätigt", d)
					}
				}
				now := time.Now().UTC()
				d, err := h.gateModule(ctx, moduleScanCtx{tenant: tenant, module: scanmods.External, source: scanmods.SourceAssistant}, now)
				if err != nil {
					return toolPrep{}, err
				}
				if !d.Allowed {
					return toolPrep{}, errModuleLocked(d)
				}
				cost := fmt.Sprintf("%d Scans", len(a.Domains))
				if d.Billable {
					cost += " · je " + euro(d.PriceCents)
				}
				return toolPrep{perms: []string{auth.PermScanRun}, summary: fmt.Sprintf("Externer Scan: %s prüfen · %s", strings.Join(a.Domains, ", "), cost),
					details: []planDetail{{Label: "Kosten", Value: cost}}}, nil
			},
			func(ctx context.Context, h *handlers, a *externalScanArgs) (any, error) {
				return h.StartExternalScan(ctx, api.StartExternalScanRequestObject{Body: &api.ExternalScanRequest{Domains: a.Domains}})
			}),
		readOnly(toolDef{name: "k8s_fix_suggestion", title: "Korrektur eines Kubernetes-Befunds", perm: auth.PermScanRead,
			description: "Der Korrekturvorschlag zu einem Befund der Kubernetes-Prüfung: ein Manifest (z. B. NetworkPolicy „default-deny“) " +
				"oder die Änderung am Objekt als YAML-Ausschnitt, mit Begründung. Anwenden nur über k8s_apply_manifest (Probelauf und " +
				"Freigabe durch einen Menschen) – nie automatisch.",
			schema: objSchema(map[string]any{"runId": strProp("ID der Prüfung (list_module_findings)"),
				"seq": intProp("Nummer des Befunds (seq)", 1, 1000000)}, "runId", "seq")},
			func(_ context.Context, a *struct {
				RunID string `json:"runId"`
				Seq   int    `json:"seq"`
			},
			) error {
				return requireArg("runId", a.RunID)
			},
			func(ctx context.Context, h *handlers, a *struct {
				RunID string `json:"runId"`
				Seq   int    `json:"seq"`
			},
			) (any, error) {
				return h.k8sFixSuggestion(ctx, a.RunID, a.Seq)
			}),
		tool(toolDef{name: "secret_to_vault", title: "Secret in den Tresor verschieben", category: catChange, perm: auth.PermStackWrite, risk: medium,
			description: "Verschiebt ein vom Secret-Scan gefundenes Passwort oder Token aus compose.yaml oder .env eines Stacks in ein " +
				"Secret des Stacks (verschlüsselt) und ersetzt die Zeile durch ${NAME}. Der Wert verlässt den Server nie, auch nicht zu dir. " +
				"Speichert nur den Entwurf; deploye danach mit stack_deploy und prüfe mit scan_secrets nach.",
			schema: objSchema(withReason(map[string]any{"runId": strProp("ID der Prüfung (list_module_findings)"),
				"seq": intProp("Nummer des Befunds (seq)", 1, 1000000), "name": strProp("Name des Secrets (Standard: Name der Variablen)")}), "runId", "seq")},
			func(ctx context.Context, h *handlers, a *struct {
				RunID  string `json:"runId"`
				Seq    int    `json:"seq"`
				Name   string `json:"name,omitempty"`
				Reason string `json:"reason,omitempty"`
			},
			) (toolPrep, error) {
				if err := requireArg("runId", a.RunID); err != nil {
					return toolPrep{}, err
				}
				r, err := h.loadModuleRun(ctx, auth.PermScanRead, a.RunID)
				if err != nil {
					return toolPrep{}, err
				}
				if r.Module != scanmods.Secrets || r.TargetKind != scanmods.TargetStack {
					return toolPrep{}, errors.New("nur Secrets aus Stack-Dateien lassen sich verschieben")
				}
				if _, _, err := h.loadStack(ctx, auth.PermStackWrite, r.TargetID); err != nil {
					return toolPrep{}, err
				}
				return toolPrep{envID: r.EnvironmentID, stackID: r.TargetID,
					summary: fmt.Sprintf("Secret aus Stack %s (Befund %d) in den Tresor verschieben", r.TargetName, a.Seq)}, nil
			},
			func(ctx context.Context, h *handlers, a *struct {
				RunID  string `json:"runId"`
				Seq    int    `json:"seq"`
				Name   string `json:"name,omitempty"`
				Reason string `json:"reason,omitempty"`
			},
			) (any, error) {
				body := api.MoveSecretRequest{RunId: a.RunID, Seq: a.Seq}
				if a.Name != "" {
					body.Name = &a.Name
				}
				return h.MoveSecretToVault(ctx, api.MoveSecretToVaultRequestObject{Body: &body})
			}),
	}
}
