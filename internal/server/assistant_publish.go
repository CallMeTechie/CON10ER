package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/appcatalog"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// "Install app X under domain Y" in one go (0.13.0). app_publish becomes a
// plan of up to three steps: the missing DNS records at the provider of the
// zone (or a step for a person when CON10ER has no access), the installation
// with free host ports and the domain, and a test that waits until the
// address answers with a certificate.
//
// The plan runs without asking only under the conditions of
// publishMayRunAlone: a person allowed it for the DNS zone, typed the
// domain themself, and nothing that exists is touched.

const (
	toolAppPublish       = "app_publish"
	toolAppInstall       = "app_install"
	toolAppPublishDNS    = "app_publish_dns"
	toolAppPublishVerify = "app_publish_verify"
)

// publishWhen is the condition for running without approval, for people
// and the model.
const publishWhen = "die DNS-Zone dem Assistenten neue Adressen erlaubt, der Mensch App und Domain selbst im Chat genannt hat, sie neu ist und " +
	"alle Werte Vorgaben der Vorlage sind oder vom Menschen stammen"

// publishWait bounds the test of a new app and how often it looks: images
// have to be pulled and Let's Encrypt has to answer, that takes several
// times as long as a DNS record.
func (h *handlers) publishWait() (limit, pause time.Duration) {
	w := h.providerWait()
	return 5 * w.limit, w.pause
}

type appPublishArgs struct {
	AppID         string            `json:"appId"`
	SourceID      string            `json:"sourceId,omitempty"`
	EnvironmentID string            `json:"environmentId,omitempty"`
	StackName     string            `json:"stackName,omitempty"`
	Domain        string            `json:"domain"`
	Values        map[string]string `json:"values,omitempty"`
	RouteLogin    *bool             `json:"routeLogin,omitempty"`
	ReplaceDNS    bool              `json:"replaceDns,omitempty"`
	Reason        string            `json:"reason,omitempty"`
}

// publishDNSArgs are the names one plan sets at a provider.
type publishDNSArgs struct {
	EnvironmentID string   `json:"environmentId"`
	Names         []string `json:"names"`
	// Replaces are the records that go away, as people saw them in the
	// plan ("name TYPE value"). Any other record stops the step.
	Replaces []string `json:"replaces,omitempty"`
}

type publishVerifyArgs struct {
	StackID string `json:"stackId"`
	Domain  string `json:"domain"`
}

func appPublishTool() toolDef {
	return tool(toolDef{name: toolAppPublish, title: "App unter einer Domain bereitstellen", category: catChange, perm: auth.PermStackWrite, risk: medium,
		description: "Richtet eine App aus dem Katalog vollständig unter einer Domain ein, in einem Aufruf: legt die Subdomain beim DNS-Anbieter " +
			"der Zone an (Ziel: CON10ER), wählt Host, Stack-Name und freie Ports, installiert die App, legt Routen und Zertifikat an und prüft, " +
			"ob die Adresse antwortet. Das ist der Weg für „Ich möchte App X unter der Adresse Y“; app_get reicht als Vorbereitung. " +
			"Ruf es sofort auf. Gib in values nur Werte an, die der Mensch genannt hat oder ohne die die Vorlage nicht startet; Ports und " +
			"Passwörter bestimmt CON10ER. Fehlt eine Pflichtangabe, nennt der Fehler sie: Frag dann genau danach. " +
			"replaceDns nur, wenn der Mensch einen vorhandenen Eintrag ersetzen will. Gibt es für die Domain keinen Zugang beim DNS-Anbieter, " +
			"steht im Plan ein Schritt für den Menschen. Für einen Stack, den es schon gibt, nimm domains_apply.",
		schema: objSchema(withReason(map[string]any{
			"appId":         strProp("ID der App aus app_catalog_list, z. B. nextcloud"),
			"sourceId":      strProp("Katalog (Standard: der offizielle)"),
			"environmentId": strProp("Host (Standard: der eigene Host von CON10ER)"),
			"stackName":     strProp("Name des Stacks (Standard: Name der App)"),
			"domain":        strProp("Volle Adresse, z. B. cloud.example.de"),
			"values": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"},
				"description": "Werte für Parameter der Vorlage (Name → Wert)"},
			"routeLogin": boolProp("CON10ER-Anmeldung vor der App (Standard: wie die Vorlage empfiehlt)"),
			"replaceDns": boolProp("Vorhandene A/AAAA-Einträge dieser Adresse ersetzen"),
		}), "appId", "domain")},
		func(context.Context, *handlers, *appPublishArgs) (toolPrep, error) {
			return toolPrep{}, badRequest("app_publish wird im Plan in seine Schritte zerlegt")
		},
		func(context.Context, *handlers, *appPublishArgs) (any, error) {
			return nil, errStatus(http.StatusConflict, "plan_only", "app_publish läuft nur als Plan")
		})
}

// publishSteps are the parts of app_publish; they run inside plans only.
func publishSteps() []toolDef {
	return []toolDef{
		tool(toolDef{name: toolAppPublishDNS, title: "Subdomain beim DNS-Anbieter anlegen", category: catChange, perm: auth.PermDNSManage, risk: low,
			description: "Legt die A- und AAAA-Einträge neuer Namen beim DNS-Anbieter der Zone an, mit CON10ER als Ziel (Teil von app_publish).",
			schema: objSchema(map[string]any{"environmentId": strProp("Host"), "names": strListProp("Namen"),
				"replaces": strListProp("Einträge, die ersetzt werden")}, "environmentId", "names")},
			func(ctx context.Context, h *handlers, a *publishDNSArgs) (toolPrep, error) {
				return h.preparePublishDNS(ctx, a)
			},
			func(ctx context.Context, h *handlers, a *publishDNSArgs) (any, error) { return h.runPublishDNS(ctx, a) }),
		tool(toolDef{name: toolAppPublishVerify, title: "Adresse der App prüfen", category: catChange, perm: auth.PermStackRead, risk: low,
			description: "Wartet auf Deploy, Zertifikat und die erste Antwort der App unter ihrer Adresse (Teil von app_publish).",
			schema:      objSchema(map[string]any{"stackId": strProp("Stack"), "domain": strProp("Adresse")}, "stackId", "domain")},
			func(ctx context.Context, _ *handlers, a *publishVerifyArgs) (toolPrep, error) {
				linked, err := linkResults(ctx, a.StackID)
				if err != nil {
					return toolPrep{}, err
				}
				a.StackID, _ = linked.(string)
				return toolPrep{summary: "Warten, bis **" + a.Domain + "** mit Zertifikat antwortet", perms: []string{auth.PermProxyRead}}, nil
			},
			func(ctx context.Context, h *handlers, a *publishVerifyArgs) (any, error) {
				return h.runPublishVerify(ctx, a)
			}),
	}
}

func strListProp(desc string) map[string]any {
	return map[string]any{"type": "array", "description": desc, "items": map[string]any{"type": "string"}}
}

// ---- the plan ----

// publishHosts are the hosts an app can get a domain on, the default first:
// CON10ER Cloud, the host of CON10ER, or the only one.
func (h *handlers) publishHosts(ctx context.Context) ([]store.Environment, error) {
	if _, ok := h.activeCloud(ctx); ok {
		if e, err := h.targetEnv(ctx, auth.PermStackWrite, cloudTarget); err == nil {
			return []store.Environment{e}, nil
		}
	}
	list, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	var out []store.Environment
	for _, e := range list {
		if _, err := requireEnv(ctx, auth.PermStackWrite, e.ID); err != nil || !domainsSupported(e) {
			continue
		}
		if e.Kind == store.EnvironmentLocal {
			out = append([]store.Environment{e}, out...)
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func (h *handlers) publishDefaultHost(ctx context.Context) (store.Environment, error) {
	hosts, err := h.publishHosts(ctx)
	switch {
	case err != nil:
		return store.Environment{}, err
	case len(hosts) == 0:
		return store.Environment{}, errStatus(http.StatusConflict, "no_host", "Es gibt keinen Host, auf dem du Apps mit Domain installieren darfst")
	case len(hosts) > 1 && hosts[0].Kind != store.EnvironmentLocal:
		names := make([]string, 0, len(hosts))
		for _, e := range hosts {
			names = append(names, e.Name+" ("+e.ID+")")
		}
		return store.Environment{}, badRequest("environmentId fehlt, es gibt mehrere Hosts: " + strings.Join(names, ", "))
	}
	return hosts[0], nil
}

// expandAppPublish turns app_publish into its steps. before is the number of
// steps that stand in front of them in the plan.
func (h *handlers) expandAppPublish(ctx context.Context, raw json.RawMessage, before int) ([]stepInput, error) {
	a, err := decodeArgs[appPublishArgs](raw)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(requireArg("appId", a.AppID), requireArg("domain", a.Domain)); err != nil {
		return nil, badRequest("appId und domain sind Pflicht")
	}
	// Nobody asks public resolvers for the name before it exists: they would
	// remember for minutes that it does not.
	ctx = context.WithValue(ctx, ctxNoDNSLookup, true)
	if a.EnvironmentID == "" {
		e, err := h.publishDefaultHost(ctx)
		if err != nil {
			return nil, err
		}
		a.EnvironmentID = e.ID
	}
	in := api.AppInstallInput{EnvironmentId: a.EnvironmentID, StackName: strings.TrimSpace(a.StackName), Domain: &a.Domain, RouteLogin: a.RouteLogin}
	values := map[string]string{}
	for k, v := range a.Values {
		values[k] = v
	}
	in.Values = &values
	p, err := h.planPublish(ctx, a, &in, values)
	if err != nil {
		return nil, err
	}
	names := publishNames(p)
	if len(names) == 0 {
		return nil, badRequest(p.tpl.Name + " hat keine Weboberfläche und bekommt keine Adresse. Installiere sie mit app_install")
	}
	var out []stepInput
	add := func(tool string, args any) {
		b, _ := json.Marshal(args)
		out = append(out, stepInput{tool: tool, args: b})
	}
	step, human, err := h.publishDNSStep(ctx, p, names, a.ReplaceDNS)
	switch {
	case err != nil:
		return nil, err
	case step != nil:
		add(toolAppPublishDNS, step)
	case human != nil:
		add(toolHumanStep, human)
	}
	install := map[string]any{"appId": p.tpl.ID, "environmentId": a.EnvironmentID, "stackName": p.stackName, "domain": p.domain}
	if a.SourceID != "" {
		install["sourceId"] = a.SourceID
	}
	if len(values) > 0 {
		install["values"] = values
	}
	if a.RouteLogin != nil {
		install["routeLogin"] = *a.RouteLogin
	}
	if id := h.publishBackup(ctx, p); id != "" {
		install["backupRepositoryId"] = id
	}
	add(toolAppInstall, install)
	add(toolAppPublishVerify, publishVerifyArgs{StackID: resultRefPrefix + strconv.Itoa(before+len(out)), Domain: p.domain})
	return out, nil
}

// planPublish renders the installation and settles what nobody has to
// decide: a free stack name and free host ports.
func (h *handlers) planPublish(ctx context.Context, a *appPublishArgs, in *api.AppInstallInput, values map[string]string) (*appPlan, error) {
	named := in.StackName != ""
	base := ""
	if !named {
		_, t, err := h.findApp(ctx, a.SourceID, a.AppID)
		if err != nil {
			return nil, err
		}
		base = t.StackName
		if base == "" {
			base = t.ID
		}
		in.StackName = base
	}
	for try := 2; ; try++ {
		p, err := h.planApp(ctx, a.SourceID, a.AppID, *in, auth.PermStackWrite)
		if err != nil {
			return nil, err
		}
		if err := h.sourceUsable(p.cat); err != nil {
			return nil, err
		}
		if p.preview.Valid {
			return p, nil
		}
		again := false
		if p.preview.StackNameTaken && !named && try < 20 {
			in.StackName, again = fmt.Sprintf("%s-%d", base, try), true
		}
		if p.preview.Ports != nil {
			for _, e := range p.preview.Ports.Ports {
				k := deref(e.Param)
				if e.State != api.PortCheckEntryStateBusy || k == "" || e.Suggestion == nil || a.Values[k] != "" || try >= 20 {
					continue
				}
				if v := strconv.Itoa(*e.Suggestion); values[k] != v {
					values[k], again = v, true
				}
			}
		}
		if again {
			continue
		}
		msgs := make([]string, 0, len(p.preview.Problems))
		for _, pb := range p.preview.Problems {
			m := pb.Message
			if k := deref(pb.Param); k != "" {
				m += " (" + k + ")"
			}
			msgs = append(msgs, m)
		}
		return nil, errStatus(http.StatusUnprocessableEntity, "invalid_values", strings.Join(msgs, "; "))
	}
}

// publishNames are the hostnames of the installation.
func publishNames(p *appPlan) []string {
	var out []string
	if p.preview.Domain == nil {
		return nil
	}
	for _, c := range p.preview.Domain.Routes {
		n := domains.Hostname(p.domain, domains.Choice{Mode: domains.Mode(c.Mode), Label: deref(c.Label)})
		if n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// publishBackup is the backup target the installation uses: the one of the
// host, when the caller may set up backups there.
func (h *handlers) publishBackup(ctx context.Context, p *appPlan) string {
	if p.preview.Backup == nil || p.preview.Backup.RepositoryId == nil || isSlot(p.env) || len(p.tpl.Backup.Volumes) == 0 {
		return ""
	}
	for _, perm := range []string{auth.PermBackupManage, auth.PermJobManage} {
		if _, err := requireEnv(ctx, perm, p.env.ID); err != nil {
			return ""
		}
	}
	return *p.preview.Backup.RepositoryId
}

// ---- DNS ----

// publishTargets are the public addresses new names point to.
func (h *handlers) publishTargets(ctx context.Context, env store.Environment) (domains.Targets, error) {
	v4, v6, _ := h.ingressTargets(ctx, env.TenantID)
	t := domains.Targets{IPv4: v4, IPv6: v6}
	if t.Empty() {
		return t, errStatus(http.StatusConflict, "no_ingress",
			"CON10ER kennt seine öffentliche Adresse nicht. Richte zuerst unter Domains den Eingang ein")
	}
	return t, nil
}

// apiZone returns the zone of name when CON10ER can write to it at the
// provider and the caller may.
func (h *handlers) apiZone(ctx context.Context, name string) (store.DNSZone, bool) {
	z, ok := h.dnsZoneFor(ctx, name)
	if !ok || z.Mode != store.DNSModeProvider || len(z.Token) == 0 || !dnsprovider.HasAPI(z.Provider) {
		return z, false
	}
	_, err := require(ctx, auth.PermDNSManage)
	return z, err == nil
}

// publishDNSStep looks at every name and returns the step that sets the
// missing ones, a step for a person when CON10ER has no access, or nothing.
func (h *handlers) publishDNSStep(ctx context.Context, p *appPlan, names []string, replace bool) (*publishDNSArgs, *humanArgs, error) {
	t, err := h.publishTargets(ctx, p.env)
	if err != nil {
		return nil, nil, err
	}
	step := &publishDNSArgs{EnvironmentID: p.env.ID}
	var byHand []humanDNSRecord
	for _, n := range names {
		if z, ok := h.dnsZoneFor(ctx, n); ok && z.Mode == store.DNSModeAuthoritative {
			continue // the record comes with the route
		}
		if a, err := h.nameAnswer(ctx, n); err == nil && pointsTo(a, t) {
			continue // set already, maybe by a wildcard
		}
		z, ok := h.apiZone(ctx, n)
		if !ok {
			for _, r := range targetRecords(t) {
				byHand = append(byHand, humanDNSRecord{Name: n, Type: r.typ, Value: r.value})
			}
			continue
		}
		have, err := h.providerRecords(ctx, z, n, t)
		if err != nil {
			return nil, nil, err
		}
		if len(have) > 0 && !replace {
			return nil, nil, errStatus(http.StatusConflict, "dns_taken", n+" zeigt schon woandershin ("+strings.Join(have, ", ")+
				"). Frag den Menschen, ob dieser Eintrag ersetzt werden soll (dann replaceDns) oder welche Adresse er stattdessen möchte")
		}
		step.Names = append(step.Names, n)
		step.Replaces = append(step.Replaces, have...)
	}
	if len(byHand) > 0 {
		// One hand sets all: half automatic, half by hand helps nobody.
		lines := make([]string, 0, len(byHand))
		for _, r := range byHand {
			lines = append(lines, r.Name+" "+r.Type+" "+r.Value)
		}
		if len(byHand) > 20 || len(step.Names) > 0 {
			return nil, nil, badRequest("Für diese Namen hat CON10ER keinen Zugang beim DNS-Anbieter: " + strings.Join(lines, "; "))
		}
		return nil, &humanArgs{Kind: humanManual, Instruction: "DNS-Einträge für " + p.domain + " beim Anbieter setzen",
			Detail: truncRunes(strings.Join(lines, "; "), 330) + ". CON10ER prüft sie laufend und macht weiter, sobald sie sichtbar sind.",
			Link:   "/domains/dns", LinkLabel: "Zugang zum DNS-Anbieter eintragen",
			Check: &humanCheck{Kind: humanCheckDNS, Name: p.domain, Records: byHand}}, nil
	}
	if len(step.Names) == 0 {
		return nil, nil, nil
	}
	return step, nil, nil
}

type targetRecord struct{ typ, value string }

func targetRecords(t domains.Targets) []targetRecord {
	var out []targetRecord
	if t.IPv4 != "" {
		out = append(out, targetRecord{"A", t.IPv4})
	}
	if t.IPv6 != "" {
		out = append(out, targetRecord{"AAAA", t.IPv6})
	}
	return out
}

func pointsTo(a domains.Answer, t domains.Targets) bool {
	return (t.IPv4 == "" || slices.Equal(a.IPv4, []string{t.IPv4})) && (t.IPv6 == "" || slices.Equal(a.IPv6, []string{t.IPv6})) &&
		(t.IPv4 != "" || len(a.IPv4) == 0) && (t.IPv6 != "" || len(a.IPv6) == 0)
}

// providerRecords lists the address records of name at the provider that
// differ from the targets.
func (h *handlers) providerRecords(ctx context.Context, z store.DNSZone, name string, t domains.Targets) ([]string, error) {
	p, err := h.dnsProvider(z)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, providerCallTimeout)
	defer cancel()
	rel := dnsserver.Relative(name, z.Name)
	var out []string
	for _, typ := range []string{"A", "AAAA", "CNAME"} {
		vals, err := p.Get(ctx, rel, typ)
		if err != nil {
			return nil, errStatus(http.StatusBadGateway, "dns_provider", "DNS-Anbieter der Zone "+z.Name+": "+truncate(err.Error(), 400))
		}
		for _, v := range vals {
			if v != "" && (typ != "A" || v != t.IPv4) && (typ != "AAAA" || v != t.IPv6) {
				out = append(out, name+" "+typ+" "+v)
			}
		}
	}
	return out, nil
}

// nameAnswer asks the name servers of the zone directly: they know a new
// record first and do not remember that a name was missing. Without them the
// public resolvers answer.
func (h *handlers) nameAnswer(ctx context.Context, name string) (domains.Answer, error) {
	if a, ok := h.ownZoneAnswer(ctx, name); ok {
		return a, nil
	}
	if h.dns != nil && h.dns.check != nil {
		if _, servers, err := h.dns.check.ParentServers(ctx, name); err == nil {
			for _, s := range servers {
				if a, err := h.serverAnswer(ctx, s, name); err == nil {
					return a, nil
				}
			}
		}
	}
	a, _, err := h.dnsChecker().Lookup(ctx, name, true)
	return a, err
}

func (h *handlers) serverAnswer(ctx context.Context, s dnscheck.Server, name string) (domains.Answer, error) {
	var a domains.Answer
	for _, qt := range []uint16{dns.TypeA, dns.TypeAAAA} {
		m, _, err := h.dns.check.Query(ctx, s, name, qt, "udp")
		if err != nil {
			return a, err
		}
		if m.Rcode != dns.RcodeSuccess && m.Rcode != dns.RcodeNameError {
			return a, errors.New(dns.RcodeToString[m.Rcode])
		}
		vals, _ := dnscheck.Values(m, name, qt)
		if qt == dns.TypeA {
			a.IPv4 = vals
		} else {
			a.IPv6 = vals
		}
	}
	a.NotFound = len(a.IPv4)+len(a.IPv6) == 0
	return a, nil
}

func (h *handlers) preparePublishDNS(ctx context.Context, a *publishDNSArgs) (toolPrep, error) {
	if len(a.Names) == 0 || len(a.Names) > 20 {
		return toolPrep{}, badRequest("names: 1 bis 20 Namen")
	}
	env, err := h.targetEnv(ctx, auth.PermStackWrite, a.EnvironmentID)
	if err != nil {
		return toolPrep{}, err
	}
	t, err := h.publishTargets(ctx, env)
	if err != nil {
		return toolPrep{}, err
	}
	p := toolPrep{envID: a.EnvironmentID}
	if a.EnvironmentID == cloudTarget {
		p.envID = ""
	}
	provider := ""
	for i, n := range a.Names {
		n = normDomain(n)
		if !routes.ValidHostname(n) || strings.HasPrefix(n, "*.") {
			return toolPrep{}, badRequest("Ungültiger Name: " + n)
		}
		z, ok := h.apiZone(ctx, n)
		if !ok {
			return toolPrep{}, badRequest("Für " + n + " hat CON10ER keinen Zugang beim DNS-Anbieter")
		}
		if err := h.askRouteOwner(ctx, env.TenantID, n); err != nil {
			return toolPrep{}, err
		}
		a.Names[i], provider = n, providerTitle(z.Provider)
	}
	values := make([]string, 0, 2)
	for _, r := range targetRecords(t) {
		values = append(values, r.value)
	}
	p.summary = fmt.Sprintf("**%s** bei %s anlegen, Ziel CON10ER (%s)", strings.Join(a.Names, ", "), provider, strings.Join(values, ", "))
	if len(a.Replaces) > 0 {
		p.summary += "; ersetzt " + strings.Join(a.Replaces, ", ")
	}
	return p, nil
}

func providerTitle(id string) string {
	switch id {
	case "ovh":
		return "OVH"
	case "inwx", "ionos":
		return strings.ToUpper(id)
	case "":
		return "dem DNS-Anbieter"
	}
	r, n := utf8.DecodeRuneInString(id)
	return strings.ToUpper(string(r)) + id[n:]
}

// runPublishDNS sets the records. Nothing that exists is overwritten unless
// the plan showed exactly that record.
func (h *handlers) runPublishDNS(ctx context.Context, a *publishDNSArgs) (any, error) {
	if _, err := require(ctx, auth.PermDNSManage); err != nil {
		return nil, err
	}
	env, err := h.targetEnv(ctx, auth.PermStackWrite, a.EnvironmentID)
	if err != nil {
		return nil, err
	}
	t, err := h.publishTargets(ctx, env)
	if err != nil {
		return nil, err
	}
	var set []string
	for _, n := range a.Names {
		z, ok := h.apiZone(ctx, n)
		if !ok {
			return nil, errStatus(http.StatusConflict, "dns_access", "Für "+n+" hat CON10ER keinen Zugang beim DNS-Anbieter mehr")
		}
		if err := h.askRouteOwner(ctx, env.TenantID, n); err != nil {
			return nil, err
		}
		have, err := h.providerRecords(ctx, z, n, t)
		if err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(have, func(r string) bool { return !slices.Contains(a.Replaces, r) }); i >= 0 {
			return nil, errStatus(http.StatusConflict, "dns_taken", "Inzwischen gibt es einen anderen Eintrag: "+have[i]+". Er bleibt unverändert")
		}
		done, err := h.setNameRecords(ctx, z, n, have, t)
		out, details := outcomeSuccess, map[string]any{"set": done, "replaced": have}
		if err != nil {
			out, details["error"] = outcomeFailure, err.Error()
		}
		h.audit(ctx, auditEntry{Action: "dns.records.set", ResourceType: "dns_zone", ResourceID: z.ID, ResourceName: z.Name, Outcome: out,
			Details: details})
		if err != nil {
			return nil, errStatus(http.StatusBadGateway, "dns_provider", "DNS-Anbieter der Zone "+z.Name+": "+truncate(err.Error(), 400))
		}
		set = append(set, done...)
	}
	res := map[string]any{"set": set, "visible": h.waitNames(ctx, a.Names, t)}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return res, nil
}

func (h *handlers) setNameRecords(ctx context.Context, z store.DNSZone, name string, have []string, t domains.Targets) ([]string, error) {
	p, err := h.dnsProvider(z)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, providerCallTimeout)
	defer cancel()
	rel := dnsserver.Relative(name, z.Name)
	want := targetRecords(t)
	// A CNAME excludes other records; an address of a family CON10ER does
	// not have would send some visitors elsewhere.
	for _, typ := range []string{"CNAME", "A", "AAAA"} {
		stale := slices.ContainsFunc(have, func(r string) bool { return strings.HasPrefix(r, name+" "+typ+" ") })
		if stale && !slices.ContainsFunc(want, func(r targetRecord) bool { return r.typ == typ }) {
			if err := p.Delete(ctx, rel, typ); err != nil {
				return nil, err
			}
		}
	}
	var set []string
	for _, r := range want {
		if err := p.Set(ctx, rel, r.typ, []string{r.value}, max(z.TTL, 60)); err != nil {
			return set, err
		}
		set = append(set, name+" "+r.typ+" "+r.value)
	}
	return set, nil
}

// waitNames waits until all name servers of the zone hand out the new
// records: Let's Encrypt asks any of them. It gives up after a while, the
// certificate is tried again later anyway.
func (h *handlers) waitNames(ctx context.Context, names []string, t domains.Targets) bool {
	w := h.providerWait()
	end := time.Now().Add(w.limit)
	for {
		if !slices.ContainsFunc(names, func(n string) bool { return !h.nameVisible(ctx, n, t) }) {
			return true
		}
		if ctx.Err() != nil || time.Now().After(end) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(w.pause):
		}
	}
}

func (h *handlers) nameVisible(ctx context.Context, name string, t domains.Targets) bool {
	if h.dns != nil && h.dns.check != nil {
		if _, servers, err := h.dns.check.ParentServers(ctx, name); err == nil {
			seen := false
			for _, s := range servers {
				a, err := h.serverAnswer(ctx, s, name)
				if err != nil {
					continue // a silent server does not block the others
				}
				if !pointsTo(a, t) {
					return false
				}
				seen = true
			}
			return seen
		}
	}
	a, err := h.nameAnswer(ctx, name)
	return err == nil && pointsTo(a, t)
}

// ---- the test ----

// runPublishVerify waits until the app answers under its address.
func (h *handlers) runPublishVerify(ctx context.Context, a *publishVerifyArgs) (any, error) {
	id, err := h.resolveResults(ctx, a.StackID)
	if err != nil {
		return nil, err
	}
	stackID, _ := id.(string)
	s, env, err := h.domainStack(ctx, auth.PermStackRead, auth.PermProxyRead, stackID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"stackId": s.ID, "stackName": s.Name, "link": "/stacks/" + url0(s.ID)}
	ops, err := h.opts.Store.ListStackOperations(ctx, s.ID, 1)
	if err != nil {
		return nil, err
	}
	if len(ops) == 0 {
		if _, on := h.fourEyesRule(ctx, store.RuleDeploy, env.ID); on {
			out["state"], out["message"] = "waiting", "Installiert. Das Deploy wartet auf die Freigabe einer zweiten Person"
			return out, nil
		}
		return nil, errStatus(http.StatusConflict, "deploy_failed", "Das Deploy von "+s.Name+" ist nicht gestartet")
	}
	limit, pause := h.publishWait()
	wctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if err := h.waitStackOperation(wctx, s.ID, ops[0].ID); err != nil {
		if wctx.Err() != nil && ctx.Err() == nil {
			return nil, errStatus(http.StatusConflict, "publish_timeout", "Das Deploy von "+s.Name+" ist nach "+limit.String()+" noch nicht fertig")
		}
		return nil, err
	}
	for {
		_ = h.syncCertificates(wctx)
		e, err := h.stackEntry(wctx, s, env)
		if err != nil && wctx.Err() == nil {
			return nil, err
		}
		if err == nil && e.State == api.StackEntryStateReady {
			h.describeApp(ctx, s, e, out)
			return out, nil
		}
		if msg := h.publishProblem(wctx, s); msg != "" {
			return nil, errStatus(http.StatusConflict, "certificate_failed", msg)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wctx.Done():
			what := map[api.StackEntryState]string{api.StackEntryStateCertificate: "das Zertifikat fehlt noch", api.StackEntryStateStopped: "die Container laufen nicht",
				api.StackEntryStateStarting: "die App antwortet noch nicht"}[e.State]
			if what == "" {
				what = "die Adresse ist noch nicht bereit"
			}
			return nil, errStatus(http.StatusConflict, "publish_timeout", "https://"+a.Domain+": "+what)
		case <-time.After(pause):
		}
	}
}

// publishProblem names a certificate that failed for good.
func (h *handlers) publishProblem(ctx context.Context, s store.Stack) string {
	rows, err := h.opts.Store.ListProxyRoutes(ctx, s.EnvironmentID)
	if err != nil {
		return ""
	}
	certs, err := h.opts.Store.ListProxyCertificates(ctx)
	if err != nil {
		return ""
	}
	for _, r := range projectRoutes(rows, s.Name) {
		if r.TLSMode == routes.TLSNone {
			continue
		}
		if c := routeCertificate(r, certs, time.Now()); c.Status == "failed" && h.lastIngress() != IngressEdge {
			return "Zertifikat für " + r.Hostname + " fehlgeschlagen: " + deref(c.Error)
		}
	}
	return ""
}

// describeApp adds what the person needs to use the new app: the address,
// how to sign in and what is left to do. Secret values are only named.
func (h *handlers) describeApp(ctx context.Context, s store.Stack, e api.StackEntry, out map[string]any) {
	out["state"], out["url"] = "ready", deref(e.Url)
	var todo []string
	if e.Setup != nil && string(*e.Setup) == store.AppSetupPending {
		out["setupPending"] = true
		m := "Die App lässt ihren ersten Besucher das Administratorkonto anlegen. Deshalb liegt sie hinter der CON10ER-Anmeldung, bis der Mensch das " +
			"getan und auf der Seite des Stacks „Einrichtung fertig, für alle öffnen“ gewählt hat."
		if e.FirstLogin != nil {
			m = "Erste Anmeldung mit " + e.FirstLogin.User + " und dem Standardpasswort, das die Karte des Plans im Chat und die Seite des Stacks zeigen. Der Mensch ändert es und schließt " +
				"dort die Einrichtung ab. Bis dahin liegt die App hinter der CON10ER-Anmeldung."
		}
		todo = append(todo, m)
	}
	inst, err := h.opts.Store.GetAppInstall(ctx, s.ID)
	if err == nil {
		if _, t, err := h.findApp(ctx, inst.SourceID, inst.AppID); err == nil {
			var names []string
			for _, p := range shownPasswords(t) {
				names = append(names, p.Name)
			}
			if len(names) > 0 {
				out["passwords"] = names
				todo = append(todo, "Das Passwort zeigen die Karte des Plans im Chat unter „Zugang“ und die Seite des Stacks unter Secrets, jeweils mit dem Auge: "+strings.Join(names, ", ")+".")
			}
		}
		var params map[string]string
		if json.Unmarshal([]byte(inst.Params), &params) == nil && len(params) > 0 {
			out["values"] = params
		}
	}
	if len(todo) > 0 {
		out["forTheUser"] = todo
	}
}

// installResult is what the model gets of an installation: no values of
// generated passwords, and the id for the next step.
func installResult(_ context.Context, _ *handlers, _ map[string]any, res any) (any, error) {
	b, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if list, ok := m["shownSecrets"].([]any); ok {
		names := []any{}
		for _, x := range list {
			if s, ok := x.(map[string]any); ok {
				names = append(names, s["name"])
			}
		}
		m["shownSecrets"] = names
		if len(names) > 0 {
			m["shownSecretsNote"] = "Die Werte sieht nur der Mensch: Karte des Plans im Chat, „Zugang“, oder Seite des Stacks, Secrets, Auge."
		}
	}
	if id, ok := m["stackId"]; ok {
		m["id"] = id
	}
	return m, nil
}

// ---- without asking ----

// isPublishPlan reports whether steps are exactly those of app_publish.
func isPublishPlan(steps []planStep) bool {
	tools := make([]string, 0, len(steps))
	for _, s := range steps {
		if s.Category != catChange || s.Auto != "" {
			return false
		}
		tools = append(tools, s.Tool)
	}
	return slices.Equal(tools, []string{toolAppPublishDNS, toolAppInstall, toolAppPublishVerify}) ||
		slices.Equal(tools, []string{toolAppInstall, toolAppPublishVerify})
}

// publishMayRunAlone decides whether an app_publish plan runs without
// asking. Text the model read (logs, web pages) may want an app somewhere,
// so everything that matters must come from a person: the switch at the
// DNS zone, the domain typed into this conversation, and every value that is
// not a default. Only official signed templates, only names nobody uses.
func (h *handlers) publishMayRunAlone(ctx context.Context, r store.ApprovalRequest, steps []planStep) bool {
	if len(steps) == 3 {
		var d publishDNSArgs
		if json.Unmarshal(steps[0].Arguments, &d) != nil || len(d.Replaces) > 0 {
			return false
		}
	}
	at := len(steps) - 2
	dec := map[string]json.RawMessage{}
	if json.Unmarshal(steps[at].Arguments, &dec) != nil {
		return false
	}
	for k := range dec {
		if !slices.Contains([]string{"appId", "sourceId", "environmentId", "stackName", "domain", "values", "routeLogin", "backupRepositoryId"}, k) {
			return false
		}
	}
	var in struct {
		AppID              string            `json:"appId"`
		SourceID           string            `json:"sourceId"`
		EnvironmentID      string            `json:"environmentId"`
		StackName          string            `json:"stackName"`
		Domain             string            `json:"domain"`
		Values             map[string]string `json:"values"`
		RouteLogin         *bool             `json:"routeLogin"`
		BackupRepositoryID string            `json:"backupRepositoryId"`
	}
	if json.Unmarshal(steps[at].Arguments, &in) != nil || in.RouteLogin != nil && !*in.RouteLogin {
		return false
	}
	if _, on := h.fourEyesRule(ctx, store.RuleDeploy, in.EnvironmentID); on {
		return false
	}
	typed := h.typedWords(ctx, r.ConversationID)
	if !typed[in.Domain] {
		return false
	}
	ctx = context.WithValue(ctx, ctxNoDNSLookup, true)
	p, err := h.planApp(ctx, in.SourceID, in.AppID, api.AppInstallInput{EnvironmentId: in.EnvironmentID, StackName: in.StackName, Domain: &in.Domain,
		Values: &in.Values, RouteLogin: in.RouteLogin}, auth.PermStackWrite)
	if err != nil || !p.preview.Valid || p.cat.id != officialSource || !p.cat.signed || p.domain != in.Domain {
		return false
	}
	if !appTyped(p.tpl.ID, p.tpl.Name, typed) {
		return false
	}
	if def, err := h.publishDefaultHost(ctx); (err != nil || def.ID != p.env.ID) && !typed[strings.ToLower(p.env.Name)] {
		return false
	}
	if in.BackupRepositoryID != h.publishBackup(ctx, p) {
		return false
	}
	for k, v := range in.Values {
		prm, ok := p.tpl.Param(k)
		if !ok || !valueFromPerson(prm, v, typed) {
			return false
		}
	}
	names := publishNames(p)
	if len(names) == 0 || !h.namesFree(ctx, names) {
		return false
	}
	step, human, err := h.publishDNSStep(ctx, p, names, false)
	if err != nil || human != nil || (step != nil) != (len(steps) == 3) {
		return false
	}
	if step != nil {
		var d publishDNSArgs
		if json.Unmarshal(steps[0].Arguments, &d) != nil || !slices.Equal(d.Names, step.Names) || d.EnvironmentID != in.EnvironmentID {
			return false
		}
	}
	return true
}

// appTyped reports whether the person named the app: by its id, or with all
// words of its name.
func appTyped(id, name string, typed map[string]bool) bool {
	if typed[strings.ToLower(id)] {
		return true
	}
	words := strings.Fields(strings.ToLower(name))
	return len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool { return !typed[w] })
}

// valueFromPerson reports whether a value needs no approval: the default, a
// port CON10ER found free, or something the person typed. Passwords never.
func valueFromPerson(prm appcatalog.Parameter, v string, typed map[string]bool) bool {
	switch {
	case prm.Secret():
		return false
	case v == prm.Default:
		return true
	case prm.Type == appcatalog.TypeHostPort:
		n, err := strconv.Atoi(v)
		return err == nil && n >= 1024
	case prm.Type == appcatalog.TypeVolume && appcatalog.IsHostPath(v), prm.Type == appcatalog.TypeBool:
		return false
	}
	return typed[strings.ToLower(v)]
}

// namesFree reports whether every name lies in a zone whose owner lets the
// assistant add addresses, and no route uses it.
func (h *handlers) namesFree(ctx context.Context, names []string) bool {
	rows, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return false
	}
	for _, n := range names {
		z, ok := h.dnsZoneFor(ctx, n)
		if !ok || !z.AssistantNames || n == z.Name {
			return false
		}
		if slices.ContainsFunc(rows, func(r store.ProxyRoute) bool { return strings.EqualFold(r.Hostname, n) }) {
			return false
		}
	}
	return true
}

// typedMessages is how many of the latest messages of the person count.
const typedMessages = 6

// typedWords are the words of the latest messages the person typed in a
// conversation, in lower case and without punctuation around them. Results
// of tools and messages CON10ER writes do not count.
func (h *handlers) typedWords(ctx context.Context, conversationID string) map[string]bool {
	out := map[string]bool{}
	msgs, err := h.opts.Store.ListChatMessages(ctx, conversationID)
	if err != nil {
		return out
	}
	left := typedMessages
	for _, m := range slices.Backward(msgs) {
		if left == 0 {
			break
		}
		if m.Role != "user" || slices.ContainsFunc(decodeContext(m.Context), func(c api.AssistantContextItem) bool { return c.Kind == contextPlanResult }) {
			continue
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(m.Content), &blocks) != nil || slices.ContainsFunc(blocks, func(b struct {
			Type string `json:"type"`
			Text string `json:"text"`
		},
		) bool {
			return b.Type != "text"
		}) {
			continue
		}
		left--
		for _, b := range blocks {
			for _, w := range strings.Fields(strings.ToLower(b.Text)) {
				w = strings.Trim(w, "\"'`„“”‚‘’»«<>()[]{},;:!?*")
				out[strings.TrimRight(w, ".")] = true
				if _, rest, ok := strings.Cut(w, "://"); ok {
					host, _, _ := strings.Cut(rest, "/")
					out[strings.TrimRight(host, ".")] = true
				}
			}
		}
	}
	delete(out, "")
	return out
}
