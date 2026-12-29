package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// Tools of the domains per project (M26). domains_propose reads; domains_apply
// becomes a plan of several steps when it is proposed: a step for a person
// when DNS records are missing ("DU"), the routes, the new revision of
// compose.yaml without the host ports, the certificates and a test of all
// addresses (rolling back on failure). Backups before the change are added
// by the rules of the assistant.

const (
	toolDomainsApply        = "domains_apply"
	toolDomainsRoutes       = "domains_routes"
	toolDomainsCompose      = "domains_compose"
	toolDomainsCertificates = "domains_certificates"
	toolDomainsVerify       = "domains_verify"
	toolDomainsDNS          = "domains_dns"

	humanCheckDNS = "dns_records"
)

// domainApplyArgs are the arguments of domains_apply and its steps.
type domainApplyArgs struct {
	StackID string `json:"stackId"`
	api.StackDomainInput
	Reason string `json:"reason,omitempty"`
	// RollbackRevision is set by the plan for domains_verify.
	RollbackRevision int64 `json:"rollbackRevision,omitempty"`
}

func (a *domainApplyArgs) input(ctx context.Context) (domainInput, error) {
	in, err := toDomainInput(ctx, a.StackDomainInput)
	if err != nil {
		return in, err
	}
	in.plan = false
	return in, nil
}

func domainArgsSchema(extra map[string]any) map[string]any {
	props := map[string]any{
		"stackId": strProp("ID des Stacks"),
		"domain":  strProp("Domain des Projekts, z. B. shop.example.de"),
		"services": map[string]any{"type": "array", "description": "Entscheidung pro Dienst (fehlende bekommen den Vorschlag)",
			"items": objSchema(map[string]any{
				"service":   strProp("Name des Dienstes"),
				"mode":      map[string]any{"type": "string", "enum": []string{"main", "subdomain", "path", "internal", "tcp"}},
				"port":      intProp("Port im Container", 1, 65535),
				"label":     strProp("Subdomain, z. B. api"),
				"path":      strProp("Pfad, z. B. /api"),
				"entryPort": intProp("TCP: Port am Proxy", 1, 65535),
				"tls":       boolProp("TCP: TLS am Proxy (mit Zertifikat)"),
				"basicAuth": boolProp("Mit Basic Auth schützen"),
				"ipAllow":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			}, "service", "mode")},
		"keepHostPorts": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
			"description": "Dienste, deren Host-Ports bleiben"},
		"addresses": objSchema(map[string]any{"ipv4": strProp("Öffentliche IPv4 des Hosts"), "ipv6": strProp("Öffentliche IPv6 des Hosts")}),
		"backup":    boolProp("Vorher ein Backup des Stacks"),
	}
	for k, v := range extra {
		props[k] = v
	}
	return objSchema(withReason(props), "stackId", "domain")
}

// domainsTools returns the tools of M26.
func domainsTools() []toolDef {
	return []toolDef{
		tool(toolDef{name: toolDomainsApply, title: "Domain zuweisen", category: catChange, perm: auth.PermProxyManage, risk: medium,
			description: "Gibt einem Stack eine Domain: Routen in GateControl über das Gateway seines Hosts (Haupt-, Subdomain, Pfad, " +
				"TCP), Host-Ports raus aus compose.yaml (neue Revision, Deploy), Zertifikate durch GateControl (HTTP-01 pro Hostname), " +
				"Test von außen mit Rückrollen. Als Plan vorgeschlagen wird daraus eine Schrittfolge; hat der Host noch kein Gateway, kommt " +
				"gateway_setup davor; fehlen DNS-Einträge (Ziel: die IP von GateControl), kommt ein Schritt für den Menschen davor, der " +
				"sich selbst erledigt, sobald die Einträge sichtbar sind. Ohne GateControl-Verbindung werden die Routen nur gespeichert. " +
				"Gilt für den Host die Vier-Augen-Regel deploy, braucht der Plan eine Vier-Augen-Freigabe; direkt angewendet werden Routen " +
				"und Revision gespeichert und das Deploy wartet auf eine Freigabe (four_eyes_deploy). " +
				"Vorher domains_propose aufrufen und die Entscheidung pro Dienst übernehmen oder ändern.",
			schema: domainArgsSchema(nil)},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (toolPrep, error) {
				in, err := a.input(ctx)
				if err != nil {
					return toolPrep{}, err
				}
				dc, cs, err := h.prepareDomainApply(ctx, a.StackID, in)
				if err != nil {
					return toolPrep{}, err
				}
				a.Services = ptr(toSavedChoices(cs))
				return toolPrep{envID: dc.env.ID, stackID: dc.stack.ID, perms: []string{auth.PermStackWrite, auth.PermStackDeploy},
					summary: fmt.Sprintf("Domain %s für Stack %s: %s", in.domain, dc.stack.Name, routeSummary(in.domain, cs))}, nil
			},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (any, error) {
				in, err := a.input(ctx)
				if err != nil {
					return nil, err
				}
				out, live, err := h.applyDomainNow(ctx, a.StackID, in)
				if err != nil {
					return nil, err
				}
				if live != nil {
					if err := live.wait(ctx); err != nil {
						return nil, err
					}
				}
				return domainResult(out), nil
			}),
		tool(toolDef{name: toolDomainsDNS, title: "DNS-Einträge einer Domain beim Anbieter setzen", category: catChange,
			perm: auth.PermDNSManage, risk: low,
			description: "Setzt die fehlenden A/AAAA-Einträge einer Domain über das API-Token ihrer Zone beim DNS-Anbieter (Zone im " +
				"DNS-Modul mit Wildcard beim Anbieter und Token). Ersetzt in Plänen den Schritt für den Menschen; Teil von domains_apply.",
			schema: domainArgsSchema(nil)},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (toolPrep, error) {
				in, err := a.input(ctx)
				if err != nil {
					return toolPrep{}, err
				}
				dc, _, err := h.prepareDomainApply(ctx, a.StackID, in)
				if err != nil {
					return toolPrep{}, err
				}
				return toolPrep{envID: dc.env.ID, stackID: dc.stack.ID, perms: []string{auth.PermDNSManage},
					summary: "DNS-Einträge für " + in.domain + " beim Anbieter setzen"}, nil
			},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (any, error) {
				in, err := a.input(ctx)
				if err != nil {
					return nil, err
				}
				dc, _, err := h.prepareDomainApply(ctx, a.StackID, in)
				if err != nil {
					return nil, err
				}
				recs, err := h.setDomainRecords(ctx, dc, in)
				if err != nil {
					return nil, err
				}
				return map[string]any{"records": recs}, nil
			}),
		tool(toolDef{name: toolDomainsRoutes, title: "Routen einer Domain in GateControl", category: catChange, perm: auth.PermProxyManage,
			risk:        medium,
			description: "Legt die Routen eines Stacks für seine Domain an oder ändert sie und gleicht sie mit GateControl ab (Teil von domains_apply).",
			schema:      domainArgsSchema(nil)},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (toolPrep, error) {
				in, err := a.input(ctx)
				if err != nil {
					return toolPrep{}, err
				}
				dc, cs, err := h.prepareDomainApply(ctx, a.StackID, in)
				if err != nil {
					return toolPrep{}, err
				}
				a.Services = ptr(toSavedChoices(cs))
				return toolPrep{envID: dc.env.ID, stackID: dc.stack.ID, summary: h.routesPlanText(ctx, dc, in.domain, cs),
					details: routeDetails(in.domain, dc.stack.Name, cs)}, nil
			},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (any, error) {
				in, err := a.input(ctx)
				if err != nil {
					return nil, err
				}
				dc, cs, err := h.prepareDomainApply(ctx, a.StackID, in)
				if err != nil {
					return nil, err
				}
				res, err := h.applyDomainRoutes(ctx, dc, in, cs)
				if err != nil {
					return nil, err
				}
				names := make([]string, 0, len(res.routes))
				for _, r := range res.routes {
					names = append(names, routeLabel(r))
				}
				out := map[string]any{"routes": names, "removed": len(res.removed)}
				if err := h.syncRoutes(ctx, false); err != nil {
					out["gatecontrol"] = "Abgleich mit GateControl: " + errMessage(err)
				} else if rows, err := h.opts.Store.ListProxyRoutes(ctx, dc.env.ID); err == nil {
					var conflicts []string
					for _, r := range rows {
						if r.Source == "stack" && r.TargetProject == dc.stack.Name && (r.Sync.Status == "conflict" || r.Sync.Status == "error") {
							conflicts = append(conflicts, routeLabel(r)+": "+r.Sync.Message)
						}
					}
					if len(conflicts) > 0 {
						return nil, errStatus(http.StatusConflict, "gatecontrol_conflict", "GateControl hat nicht alles übernommen – "+
							strings.Join(conflicts, "; "))
					}
				}
				return out, nil
			}),
		tool(toolDef{name: toolDomainsCompose, title: "Host-Ports aus compose.yaml entfernen", category: catChange, perm: auth.PermStackDeploy,
			risk: medium,
			description: "Entfernt die Host-Ports der Dienste, die jetzt über GateControl laufen oder intern bleiben, in einer neuen Revision " +
				"von compose.yaml und deployt sie (Teil von domains_apply). Unter der Vier-Augen-Regel deploy nur nach Vier-Augen-Freigabe.",
			schema: domainArgsSchema(nil)},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (toolPrep, error) {
				in, err := a.input(ctx)
				if err != nil {
					return toolPrep{}, err
				}
				dc, cs, err := h.prepareDomainApply(ctx, a.StackID, in)
				if err != nil {
					return toolPrep{}, err
				}
				a.Services = ptr(toSavedChoices(cs))
				keep := keepOf(dc, in, cs)
				a.KeepHostPorts = &keep
				_, removed, err := composeChange(dc, cs, keep)
				if err != nil {
					return toolPrep{}, badRequest(err.Error())
				}
				var ports []string
				for _, c := range cs {
					for _, p := range removed[c.Service] {
						if p.Published > 0 {
							ports = append(ports, strconv.Itoa(p.Published))
						} else {
							ports = append(ports, p.Raw)
						}
					}
				}
				next := int64(1)
				if revs, err := h.opts.Store.ListStackRevisions(ctx, dc.stack.ID); err == nil && len(revs) > 0 {
					next = revs[0].Revision + 1
				}
				sum := fmt.Sprintf("Host-Ports %s aus compose.yaml entfernen (Revision %d)", joinAnd(ports), next)
				if len(ports) == 1 {
					sum = fmt.Sprintf("Host-Port %s aus compose.yaml entfernen (Revision %d)", ports[0], next)
				}
				if len(ports) == 0 {
					sum = fmt.Sprintf("Stack %s neu deployen", dc.stack.Name)
				}
				return toolPrep{envID: dc.env.ID, stackID: dc.stack.ID, summary: sum, actions: max(len(removed), 1),
					perms: []string{auth.PermStackWrite}}, nil
			},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (any, error) {
				return h.runDomainsCompose(ctx, a)
			}),
		tool(toolDef{name: toolDomainsCertificates, title: "Zertifikate einer Domain", category: catChange, perm: auth.PermProxyManage, risk: low,
			description: "Wartet, bis GateControl die Zertifikate der Routen eines Stacks geholt hat (HTTP-01 pro Hostname, Teil von domains_apply).",
			schema:      domainArgsSchema(nil)},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (toolPrep, error) {
				in, err := a.input(ctx)
				if err != nil {
					return toolPrep{}, err
				}
				dc, cs, err := h.prepareDomainApply(ctx, a.StackID, in)
				if err != nil {
					return toolPrep{}, err
				}
				var names []string
				for _, r := range planRoutes(dc, in.domain, cs) {
					if r.route.TLSMode == routes.TLSNone {
						continue
					}
					if !slices.Contains(names, r.route.Hostname) {
						names = append(names, r.route.Hostname)
					}
				}
				return toolPrep{envID: dc.env.ID, stackID: dc.stack.ID,
					summary: fmt.Sprintf("GateControl holt die Zertifikate für %s (HTTP-01)", joinAnd(names))}, nil
			},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (any, error) {
				return h.waitDomainCertificates(ctx, a.StackID, 3*time.Minute)
			}),
		tool(toolDef{name: toolDomainsVerify, title: "Adressen einer Domain testen", category: catChange, perm: auth.PermStackDeploy, risk: low,
			description: "Ruft alle Adressen eines Stacks über GateControl auf; bei einem Fehler rollt er auf die Revision vor der Änderung zurück.",
			schema:      domainArgsSchema(map[string]any{"rollbackRevision": intProp("Revision, auf die bei Fehler zurückgerollt wird", 0, 1<<30)})},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (toolPrep, error) {
				s, err := h.stackEnv(ctx, auth.PermStackDeploy, a.StackID)
				if err != nil {
					return toolPrep{}, err
				}
				sum := "Alle Adressen von außen über GateControl testen"
				if a.RollbackRevision > 0 {
					sum += fmt.Sprintf(", bei Fehler auf Revision %d zurück", a.RollbackRevision)
				}
				return toolPrep{envID: s.EnvironmentID, stackID: s.ID, summary: sum}, nil
			},
			func(ctx context.Context, h *handlers, a *domainApplyArgs) (any, error) {
				return h.verifyDomain(ctx, a)
			}),
	}
}

func keepOf(dc *domainContext, in domainInput, cs []domains.Choice) []string {
	if in.keepSet {
		return in.keep
	}
	if dc.saved != nil && dc.saved.Domain == in.domain {
		return dc.keep
	}
	return defaultKeep(cs)
}

func routeLabel(r store.ProxyRoute) string {
	return routeName(r)
}

// routesPlanText is the plan text of the routes of a domain, e.g.
// "Routen in GateControl über Gateway srv-hetzner-01: shop.example.de → web".
func (h *handlers) routesPlanText(ctx context.Context, dc *domainContext, domain string, cs []domains.Choice) string {
	if h.ingressMode(store.Unscoped(ctx)) == IngressEdge {
		return "Routen in CON10ER Edge: " + routeSummary(domain, cs)
	}
	if _, ok, _ := h.loadGCConnection(ctx); !ok {
		return "Routen speichern (keine GateControl-Verbindung, nur intern erreichbar): " + routeSummary(domain, cs)
	}
	return "Routen in GateControl über Gateway " + dc.env.Name + ": " + routeSummary(domain, cs)
}

// routeDetails lists the routes of a domain step for the plan card
// (0.8.0): "cloud.example.de → Stack nextcloud" and the target service.
func routeDetails(domain, stack string, cs []domains.Choice) []planDetail {
	var out []planDetail
	for _, c := range cs {
		if c.Mode == domains.ModeInternal {
			continue
		}
		addr := domains.Hostname(domain, c)
		switch c.Mode {
		case domains.ModePath:
			addr += c.Path
		case domains.ModeTCP:
			addr += ":" + strconv.Itoa(c.EntryPort)
		}
		out = append(out, planDetail{Label: "Neue Route", Value: addr + " → Stack " + stack})
		target := "Dienst " + c.Service
		if c.Port > 0 {
			target += ", Port " + strconv.Itoa(c.Port)
		}
		out = append(out, planDetail{Label: "Ziel", Value: target})
	}
	return out
}

// routeSummary describes the public services: "nextshop.de → web, api.nextshop.de → api".
func routeSummary(domain string, cs []domains.Choice) string {
	var parts, internal []string
	for _, c := range cs {
		if c.Mode == domains.ModeInternal {
			internal = append(internal, c.Service)
			continue
		}
		addr := domains.Hostname(domain, c)
		switch c.Mode {
		case domains.ModePath:
			addr += c.Path
		case domains.ModeTCP:
			addr += ":" + strconv.Itoa(c.EntryPort)
		}
		parts = append(parts, addr+" → "+c.Service)
	}
	out := strings.Join(parts, ", ")
	if len(parts) == 0 {
		out = "kein Dienst öffentlich"
	}
	if len(internal) > 0 {
		out += "; intern: " + strings.Join(internal, ", ")
	}
	return out
}

func domainResult(out api.StackDomainApplyResult) map[string]any {
	routes := make([]string, 0, len(out.Routes))
	for _, r := range out.Routes {
		n := r.Hostname + r.PathPrefix
		if r.Kind == api.ProxyRouteKindTcp && r.EntryPort != nil {
			n = r.Hostname + ":" + strconv.Itoa(*r.EntryPort)
		}
		routes = append(routes, n)
	}
	res := map[string]any{"domain": out.Domain, "routes": routes, "composeChanged": out.ComposeChanged}
	if out.Operation != nil {
		res["operation"] = out.Operation.Id
	}
	if deref(out.DeployAwaitsApproval) && out.Approval != nil {
		res["deployAwaitsApproval"], res["approvalId"] = true, out.Approval.Id
	}
	return res
}

// runDomainsCompose removes the host ports and deploys the new revision.
func (h *handlers) runDomainsCompose(ctx context.Context, a *domainApplyArgs) (any, error) {
	in, err := a.input(ctx)
	if err != nil {
		return nil, err
	}
	dc, cs, err := h.prepareDomainApply(ctx, a.StackID, in)
	if err != nil {
		return nil, err
	}
	keep := keepOf(dc, in, cs)
	newCompose, removed, err := composeChange(dc, cs, keep)
	if err != nil {
		return nil, badRequest(err.Error())
	}
	var ports []string
	for svc, ps := range removed {
		for _, p := range ps {
			ports = append(ports, svc+" "+p.Raw)
		}
	}
	slices.Sort(ports)
	s := dc.stack
	if newCompose != s.DraftCompose {
		p, err := require(ctx, "")
		if err != nil {
			return nil, err
		}
		v, err := h.opts.Store.SaveStackDraft(ctx, s.ID, newCompose, s.DraftEnv, s.DraftVersion, p.User.Username, time.Now())
		if err != nil {
			return nil, err
		}
		h.audit(ctx, auditEntry{Action: "stack.draft.save", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
			EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"version": v, "reason": "domain " + in.domain}})
		s.DraftCompose, s.DraftVersion = newCompose, v
	}
	comment := domainDeployComment(in.domain, ports)
	if _, on := h.fourEyesRule(ctx, store.RuleDeploy, dc.env.ID); on && !approvedByFourEyes(ctx) {
		// Only when the rule was switched on after the plan was approved:
		// the deploy waits for its own four-eyes approval.
		return nil, h.fileFourEyes(ctx, fmt.Sprintf("Deploy %s nach Domain %s auf %s", s.Name, in.domain, dc.env.Name), toolFourEyesDeploy,
			fourEyesDeployArgs{StackID: s.ID, Comment: comment, DraftVersion: s.DraftVersion, Domain: in.domain, Backup: in.backup})
	}
	var repo *store.BackupRepository
	if in.backup {
		r, ok := h.domainBackupRepo(ctx, dc.env.ID)
		if !ok {
			return nil, errStatus(http.StatusConflict, "backup_target", "Für ein Backup vorher fehlt ein Backup-Ziel")
		}
		repo = &r
	}
	op, live, err := h.deploy(ctx, s, dc.env, h.domainDeployment(s, dc.env.ID, comment, repo, actorName(ctx)))
	if err != nil {
		return nil, err
	}
	if err := live.wait(ctx); err != nil {
		return nil, err
	}
	return map[string]any{"operation": op.Id, "removedPorts": ports}, nil
}

// waitDomainCertificates waits until the certificates of the routes of a
// stack are valid; pending ones after the wait are reported, not failed.
func (h *handlers) waitDomainCertificates(ctx context.Context, stackID string, wait time.Duration) (any, error) {
	s, _, err := h.domainStack(ctx, auth.PermStackRead, auth.PermProxyRead, stackID)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		_ = h.syncCertificates(ctx)
		rows, err := h.opts.Store.ListProxyRoutes(ctx, s.EnvironmentID)
		if err != nil {
			return nil, err
		}
		certs, err := h.opts.Store.ListProxyCertificates(ctx)
		if err != nil {
			return nil, err
		}
		state := map[string]string{}
		done, failed := true, ""
		for _, r := range rows {
			if r.Source != "stack" || r.TargetProject != s.Name || r.TLSMode == routes.TLSNone {
				continue
			}
			c := routeCertificate(r, certs, time.Now())
			state[routeLabel(r)] = string(c.Status)
			switch c.Status {
			case "valid", "expiring":
			case "failed":
				failed = routeLabel(r) + ": " + deref(c.Error)
			default:
				done = false
			}
		}
		if failed != "" {
			return nil, errStatus(http.StatusConflict, "certificate_failed", "Zertifikat fehlgeschlagen – "+failed)
		}
		if done || time.Now().After(deadline) {
			return map[string]any{"certificates": state, "complete": done}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
}

// verifyAttempts and verifyPause bound how long the test of the addresses
// waits for GateControl and the gateway.
var (
	verifyAttempts = 5
	verifyPause    = 3 * time.Second
)

// verifyDomain calls every address of a stack through GateControl and
// rolls back on failure.
func (h *handlers) verifyDomain(ctx context.Context, a *domainApplyArgs) (any, error) {
	s, env, err := h.domainStack(ctx, auth.PermStackDeploy, auth.PermProxyRead, a.StackID)
	if err != nil {
		return nil, err
	}
	// GateControl and the gateway pick up new routes within seconds: sync
	// now and try a few times.
	if err := h.syncRoutes(ctx, false); err != nil {
		return nil, errStatus(http.StatusConflict, "gatecontrol_failed", "GateControl: "+errMessage(err))
	}
	var results map[string]string
	var failed []string
	for attempt := 0; attempt < verifyAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(verifyPause):
			}
		}
		if results, failed = h.probeDomainRoutes(ctx, s, env); len(failed) == 0 {
			break
		}
	}
	if len(failed) == 0 {
		return map[string]any{"checked": results}, nil
	}
	msg := "Nicht erreichbar: " + strings.Join(failed, "; ")
	if a.RollbackRevision > 0 {
		if _, err := h.deployAndWait(ctx, api.DeployStackRequestObject{StackId: s.ID, Body: &api.DeployStackJSONRequestBody{
			Revision: ptr(int(a.RollbackRevision)), Comment: ptr(fmt.Sprintf("Zurück nach fehlgeschlagenem Test der Domain (Revision %d)",
				a.RollbackRevision))}}); err != nil {
			return nil, errStatus(http.StatusConflict, "verify_failed", msg+" – Rückrollen fehlgeschlagen: "+errMessage(err))
		}
		msg += fmt.Sprintf(" – auf Revision %d zurückgerollt", a.RollbackRevision)
	}
	return nil, errStatus(http.StatusConflict, "verify_failed", msg)
}

// probeDomainRoutes calls the routes of a stack at GateControl: HTTP(S)
// requests with the hostname to its public address, TCP connections to the
// entry port.
func (h *handlers) probeDomainRoutes(ctx context.Context, s store.Stack, env store.Environment) (map[string]string, []string) {
	results := map[string]string{}
	var failed []string
	v4, v6, ok := h.ingressTargets(ctx, env.TenantID)
	if !ok {
		return results, []string{"kein Eingang (oder seine öffentliche Adresse ist unbekannt)"}
	}
	httpPort, httpsPort := 80, 443
	if h.lastIngress() == IngressEdge && h.edge != nil && h.edge.srv != nil {
		httpPort, httpsPort = h.edge.srv.Ports()
	}
	addr := v4
	if addr == "" {
		addr = v6
	}
	rows, err := h.opts.Store.ListProxyRoutes(ctx, env.ID)
	if err != nil {
		return results, []string{err.Error()}
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	for _, r := range rows {
		if r.Source != "stack" || r.TargetProject != s.Name || !r.Enabled {
			continue
		}
		label := routeLabel(r)
		if r.Kind == routes.KindTCP {
			c, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(addr, strconv.Itoa(r.EntryPort)))
			if err != nil {
				results[label] = "Fehler: " + err.Error()
				failed = append(failed, label+": "+err.Error())
				continue
			}
			_ = c.Close()
			results[label] = "TCP ok"
			continue
		}
		scheme, port := "https", httpsPort
		if r.TLSMode == routes.TLSNone {
			scheme, port = "http", httpPort
		}
		target := net.JoinHostPort(addr, strconv.Itoa(port))
		tr := &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, target)
			},
			// Certificates may still be pending (or come from a test CA); the
			// check is about the route reaching the service.
			TLSClientConfig: &tls.Config{ServerName: r.Hostname, InsecureSkipVerify: true}, //nolint:gosec // see above
		}
		cl := &http.Client{Transport: tr, Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+r.Hostname+r.PathPrefix+"/", nil)
		resp, err := cl.Do(req)
		tr.CloseIdleConnections()
		if err != nil {
			results[label] = "Fehler: " + err.Error()
			failed = append(failed, label+": "+err.Error())
			continue
		}
		_ = resp.Body.Close()
		results[label] = strconv.Itoa(resp.StatusCode)
		if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusGatewayTimeout || resp.StatusCode == http.StatusNotFound && strings.Contains(resp.Header.Get("Content-Type"), "text/plain") {
			failed = append(failed, fmt.Sprintf("%s: HTTP %d", label, resp.StatusCode))
		}
	}
	return results, failed
}

// expandDomainsApply turns a domains_apply step of a plan into its parts.
func (h *handlers) expandDomainsApply(ctx context.Context, raw json.RawMessage) ([]stepInput, error) {
	a, err := decodeArgs[domainApplyArgs](raw)
	if err != nil {
		return nil, err
	}
	in, err := a.input(ctx)
	if err != nil {
		return nil, err
	}
	dc, cs, err := h.prepareDomainApply(ctx, a.StackID, in)
	if err != nil {
		return nil, err
	}
	in.choices = toSavedChoices(cs)
	keep := keepOf(dc, in, cs)
	in.keep, in.keepSet = keep, true
	prop, _, err := h.buildProposal(ctx, dc, in)
	if err != nil {
		return nil, err
	}
	base := *a
	base.Services = ptr(in.choices)
	base.KeepHostPorts = &keep
	base.Apply, base.Refresh, base.Reason = nil, nil, ""
	step := func(tool string, mod func(*domainApplyArgs)) stepInput {
		b := base
		if mod != nil {
			mod(&b)
		}
		r, _ := json.Marshal(b)
		return stepInput{tool: tool, args: r}
	}
	var out []stepInput
	switch {
	case deref(prop.DnsRecordsAutomatic):
		// CON10ER serves the zone: the records come with the routes.
	case deref(prop.DnsCanSet) && slices.ContainsFunc(prop.DnsRecords, func(r api.DomainDnsRecord) bool {
		return r.Status != api.DomainDnsRecordStatus(domains.DNSOK)
	}):
		// The zone's provider token sets them: no step for a person.
		out = append(out, step(toolDomainsDNS, func(b *domainApplyArgs) { b.Backup = nil }))
	default:
		if hs, ok := h.dnsHumanStep(ctx, dc, prop); ok {
			r, _ := json.Marshal(hs)
			out = append(out, stepInput{tool: toolHumanStep, args: r})
		}
	}
	public := slices.ContainsFunc(cs, func(c domains.Choice) bool { return c.Mode != domains.ModeInternal })
	_, connected, _ := h.loadGCConnection(ctx)
	if public && connected && h.ingressMode(store.Unscoped(ctx)) == IngressGateControl {
		// The host needs a gateway first: set it up in the proposed mode.
		if _, err := h.opts.Store.GetGatewayHost(ctx, dc.env.ID); isStoreNotFound(err) {
			v4, v6 := h.hostPublicAddresses(ctx, dc.env)
			gcV4, gcV6, _ := h.gcTargets(ctx)
			sug := gatecontrol.SuggestMode(v4, v6, gcV4, gcV6)
			r, _ := json.Marshal(map[string]any{"envId": dc.env.ID, "mode": sug.Mode})
			out = append(out, stepInput{tool: "gateway_setup", args: r})
		}
	}
	if public || len(dc.routes) > 0 {
		out = append(out, step(toolDomainsRoutes, func(b *domainApplyArgs) { b.Backup = nil }))
	}
	if prop.Preview.ComposeChanged {
		out = append(out, step(toolDomainsCompose, nil))
	}
	if len(prop.Preview.Certificates) > 0 && connected {
		out = append(out, step(toolDomainsCertificates, func(b *domainApplyArgs) { b.Backup = nil }))
	}
	if public && connected {
		out = append(out, step(toolDomainsVerify, func(b *domainApplyArgs) {
			b.Backup = nil
			if prop.Preview.ComposeChanged && dc.stack.ActiveRevision != nil {
				b.RollbackRevision = *dc.stack.ActiveRevision
			}
		}))
	}
	if len(out) == 0 {
		return nil, badRequest("Nichts zu tun: kein Dienst bekommt eine Adresse")
	}
	return out, nil
}

// dnsHumanStep is the step for a person when DNS records are missing.
func (h *handlers) dnsHumanStep(ctx context.Context, dc *domainContext, prop api.StackDomainProposal) (humanArgs, bool) {
	var recs []humanDNSRecord
	var lines []string
	for _, r := range prop.DnsRecords {
		if r.Status == api.DomainDnsRecordStatus(domains.DNSOK) {
			continue
		}
		recs = append(recs, humanDNSRecord{Name: r.Name, Type: string(r.Type), Value: r.Value})
	}
	if len(recs) == 0 {
		return humanArgs{}, false
	}
	// Collapse "@" and "*" of the same type and value for the text.
	for _, typ := range []string{"A", "AAAA"} {
		var names []string
		val := ""
		for _, r := range recs {
			if r.Type == typ {
				names = append(names, relName(r.Name, prop.Domain))
				val = r.Value
			}
		}
		if len(names) > 0 {
			lines = append(lines, fmt.Sprintf("%s %s → %s", typ, strings.Join(names, " und "), val))
		}
	}
	// Without a zone in CON10ER the name servers tell where the domain is
	// (e.g. INWX), so the person knows where to set the records.
	provider := ""
	if prop.ZoneProvider != nil {
		provider = *prop.ZoneProvider
	} else if h.dns != nil && h.dns.check != nil {
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		provider = h.dns.check.Provider(pctx, prop.Domain)
		cancel()
	}
	where := "beim DNS-Anbieter"
	if provider != "" {
		where = "bei " + provider
	}
	kinds := "Einträge"
	if len(recs) == 1 {
		kinds = "Eintrag"
	}
	return humanArgs{Kind: humanManual,
		Instruction: fmt.Sprintf("DNS-%s für %s %s setzen", kinds, prop.Domain, where),
		Detail:      strings.Join(lines, "; ") + ". CON10ER prüft die Einträge laufend und macht weiter, sobald sie sichtbar sind.",
		Link:        "/stacks/" + url0(dc.stack.ID) + "?tab=domains", LinkLabel: "Domains des Stacks",
		Check: &humanCheck{Kind: humanCheckDNS, StackID: dc.stack.ID, Name: prop.Domain, Records: recs, Provider: provider}}, true
}

// relName returns "@" for the domain itself, "*" for its wildcard, else the
// label below the domain.
func relName(name, domain string) string {
	switch {
	case name == domain:
		return "@"
	case strings.HasSuffix(name, "."+domain):
		return strings.TrimSuffix(name, "."+domain)
	}
	return name
}

// humanDNSRecord is a record a person sets at the DNS provider.
type humanDNSRecord struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

// dnsRecordsState checks the records of a human step.
func (h *handlers) dnsRecordsState(ctx context.Context, recs []humanDNSRecord, fresh bool) []api.DomainDnsRecord {
	out := make([]api.DomainDnsRecord, len(recs))
	for i, r := range recs {
		q := r.Name
		if strings.HasPrefix(q, "*.") {
			q = "c10-check" + q[1:]
		}
		rec := api.DomainDnsRecord{Name: r.Name, Type: api.DomainDnsRecordType(r.Type), Value: r.Value,
			Status: api.DomainDnsRecordStatus(domains.DNSUnknown), Found: []string{}}
		a, _, err := h.dnsChecker().Lookup(ctx, q, fresh)
		if err == nil {
			found := a.IPv4
			if r.Type == "AAAA" {
				found = a.IPv6
			}
			if found != nil {
				rec.Found = found
			}
			rec.Status = api.DomainDnsRecordStatus(domains.FamilyStatus(found, r.Value))
		}
		out[i] = rec
	}
	return out
}

// humanDNSRecords returns the records of a DNS step with their state (nil
// for other steps).
func (h *handlers) humanDNSRecords(ctx context.Context, s planStep) []api.DomainDnsRecord {
	if s.Tool != toolHumanStep {
		return nil
	}
	a := decodeHuman(s)
	if a.Check == nil || a.Check.Kind != humanCheckDNS || len(a.Check.Records) == 0 {
		return nil
	}
	return h.dnsRecordsState(ctx, a.Check.Records, false)
}

// dnsRecordsDone reports whether all records of a check are visible.
func (h *handlers) dnsRecordsDone(ctx context.Context, c *humanCheck) bool {
	if len(c.Records) == 0 {
		return false
	}
	for _, r := range h.dnsRecordsState(ctx, c.Records, true) {
		if r.Status != api.DomainDnsRecordStatus(domains.DNSOK) {
			return false
		}
	}
	return true
}
