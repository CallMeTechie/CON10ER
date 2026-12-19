package scanmods

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/callmetechie/con10er/internal/store"
)

// Configuration check of compose stacks: rules on the normalized services
// of "docker compose config" (what Docker really starts), with lines from
// the compose file for the finding page.

// Rule describes a rule of the configuration check.
type Rule struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	// Action is the default action in a deploy policy (show, warn, block).
	Action string `json:"defaultAction"`
	Why    string `json:"why"`
}

// Config rule IDs.
const (
	RulePrivileged     = "privileged"
	RuleDockerSocket   = "docker-socket"
	RulePortBindAll    = "port-bind-all"
	RuleHostNamespace  = "host-namespace"
	RuleCapAdd         = "cap-add"
	RuleUnconfined     = "unconfined"
	RuleRunAsRoot      = "run-as-root"
	RuleNoLimits       = "no-limits"
	RuleImageLatest    = "image-latest"
	RuleNoHealthcheck  = "no-healthcheck"
	RuleWritableRootfs = "writable-rootfs"
	RuleEnvSecret      = "env-secret"
)

// Rules lists the rules of the configuration check in display order.
var Rules = []Rule{
	{RulePrivileged, "Privilegierter Modus", SevCritical, store.ScanActionBlock,
		"Ein privilegierter Container hat praktisch alle Rechte des Hosts: Geräte, Kernel-Module, alle Capabilities."},
	{RuleDockerSocket, "Docker-Socket eingebunden", SevCritical, store.ScanActionBlock,
		"Wer den Docker-Socket hat, kann beliebige Container starten – also den ganzen Host übernehmen."},
	{RulePortBindAll, "Port auf allen Adressen offen", SevHigh, store.ScanActionBlock,
		"Docker veröffentlicht den Port an der Firewall des Hosts vorbei auf allen Adressen. Hinter einem Reverse Proxy reicht 127.0.0.1 oder ein internes Netz."},
	{RuleHostNamespace, "Host-Netzwerk / Host-PID", SevHigh, store.ScanActionBlock,
		"Mit dem Netzwerk, den Prozessen oder der IPC des Hosts fällt die Trennung zwischen Container und Host weg."},
	{RuleCapAdd, "Zusätzliche Capabilities", SevHigh, store.ScanActionWarn,
		"Capabilities wie SYS_ADMIN oder NET_ADMIN geben dem Container Rechte, die einem Ausbruch den Weg ebnen."},
	{RuleUnconfined, "Sicherheitsprofil abgeschaltet", SevHigh, store.ScanActionWarn,
		"seccomp oder AppArmor sind abgeschaltet: der Container darf alle Systemaufrufe nutzen."},
	{RuleEnvSecret, "Secret im Klartext in der Umgebung", SevHigh, store.ScanActionShow,
		"Der Wert steht in der Compose-Datei und damit in allen Revisionen und Backups."},
	{RuleRunAsRoot, "Läuft als root", SevMedium, store.ScanActionWarn,
		"Läuft der Dienst als root, wird aus einer Lücke in der Anwendung schnell root im Container – ein Schritt näher am Host."},
	{RuleNoLimits, "Keine Speicher-/CPU-Limits", SevMedium, store.ScanActionWarn,
		"Ohne Limit kann ein Dienst den Speicher oder die CPU des Hosts aufbrauchen und andere Dienste mitreißen."},
	{RuleImageLatest, "Image ohne feste Version (latest)", SevMedium, store.ScanActionWarn,
		"Ohne feste Version startet bei jedem Pull etwas anderes – Updates kommen ungeprüft, ein Rollback ist schwer."},
	{RuleNoHealthcheck, "Kein Healthcheck", SevLow, store.ScanActionWarn,
		"Ohne Healthcheck merkt Docker nicht, wenn der Dienst hängt; Neustarts und Abhängigkeiten greifen nicht."},
	{RuleWritableRootfs, "Schreibbares Root-Dateisystem", SevInfo, store.ScanActionShow,
		"Ein schreibgeschütztes Root-Dateisystem erschwert es, nach einem Einbruch Werkzeuge abzulegen. Nicht jedes Image verträgt das."},
}

// RuleByID returns a rule.
func RuleByID(id string) (Rule, bool) {
	i := slices.IndexFunc(Rules, func(r Rule) bool { return r.ID == id })
	if i < 0 {
		return Rule{}, false
	}
	return Rules[i], true
}

// dangerousCaps are capabilities that are flagged when added.
var dangerousCaps = []string{"ALL", "SYS_ADMIN", "NET_ADMIN", "SYS_PTRACE", "SYS_MODULE", "SYS_RAWIO", "DAC_READ_SEARCH", "SYS_BOOT",
	"SYS_TIME", "MAC_ADMIN", "MAC_OVERRIDE", "BPF", "PERFMON"}

// ImageInfo is what the check knows about the image of a service.
type ImageInfo struct {
	Known       bool
	User        string
	Healthcheck bool
}

// composeService is the part of a normalized service the rules read.
type composeService struct {
	Image       string          `json:"image"`
	Privileged  bool            `json:"privileged"`
	User        string          `json:"user"`
	CapAdd      []string        `json:"cap_add"`
	NetworkMode string          `json:"network_mode"`
	Pid         string          `json:"pid"`
	Ipc         string          `json:"ipc"`
	ReadOnly    bool            `json:"read_only"`
	SecurityOpt []string        `json:"security_opt"`
	MemLimit    json.RawMessage `json:"mem_limit"`
	CPUs        json.RawMessage `json:"cpus"`
	Healthcheck *struct {
		Disable bool     `json:"disable"`
		Test    []string `json:"test"`
	} `json:"healthcheck"`
	Deploy *struct {
		Resources struct {
			Limits *struct {
				Memory json.RawMessage `json:"memory"`
				CPUs   json.RawMessage `json:"cpus"`
			} `json:"limits"`
		} `json:"resources"`
	} `json:"deploy"`
	Ports []struct {
		Mode      string          `json:"mode"`
		HostIP    string          `json:"host_ip"`
		Target    int             `json:"target"`
		Published json.RawMessage `json:"published"`
		Protocol  string          `json:"protocol"`
	} `json:"ports"`
	Volumes []struct {
		Type   string `json:"type"`
		Source string `json:"source"`
		Target string `json:"target"`
	} `json:"volumes"`
	Environment map[string]*string `json:"environment"`
}

func rawSet(r json.RawMessage) bool {
	s := strings.TrimSpace(string(r))
	return s != "" && s != "null" && s != `""` && s != "0" && s != `"0"`
}

func rawString(r json.RawMessage) string {
	var s string
	if json.Unmarshal(r, &s) == nil {
		return s
	}
	return strings.Trim(string(r), `"`)
}

// lineIndex finds lines of keys in the compose file.
type lineIndex struct {
	services *yaml.Node
}

func newLineIndex(composeText string) lineIndex {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(composeText), &doc) != nil || len(doc.Content) == 0 {
		return lineIndex{}
	}
	return lineIndex{services: mapValue(doc.Content[0], "services")}
}

// line returns the line of a key of a service (or of the service itself).
func (li lineIndex) line(service string, keys ...string) int {
	if li.services == nil {
		return 0
	}
	var key *yaml.Node
	for i := 0; i+1 < len(li.services.Content); i += 2 {
		if li.services.Content[i].Value == service {
			key = li.services.Content[i]
			svc := li.services.Content[i+1]
			for _, k := range keys {
				for j := 0; j+1 < len(svc.Content); j += 2 {
					if svc.Content[j].Value == k {
						return svc.Content[j].Line
					}
				}
			}
			break
		}
	}
	if key == nil {
		return 0
	}
	return key.Line
}

// lineOfValue returns the line of an item of a list under a key of a
// service whose text contains needle.
func (li lineIndex) lineOfValue(service, key, needle string) int {
	if li.services == nil {
		return 0
	}
	svc := mapValue(li.services, service)
	list := mapValue(svc, key)
	if list == nil {
		return li.line(service, key)
	}
	for _, c := range list.Content {
		if strings.Contains(c.Value, needle) {
			return c.Line
		}
		for _, cc := range c.Content {
			if strings.Contains(cc.Value, needle) {
				return cc.Line
			}
		}
	}
	return li.line(service, key)
}

func ruleFinding(id, service string, line int, title string, d Detail) Finding {
	r, _ := RuleByID(id)
	if title == "" {
		title = r.Title
	}
	if d.Why == "" {
		d.Why = r.Why
	}
	return Finding{RuleID: id, Severity: r.Severity, Title: title, Service: service, Location: "compose.yaml", Line: line, Detail: d}
}

// CheckConfig applies the rules to the normalized services of a stack.
// imageInfo may be nil (rules that need the image are then skipped).
func CheckConfig(stack string, services map[string]json.RawMessage, composeText string, imageInfo func(image string) ImageInfo) []Finding {
	li := newLineIndex(composeText)
	names := make([]string, 0, len(services))
	for n := range services {
		names = append(names, n)
	}
	slices.Sort(names)
	var out []Finding
	for _, name := range names {
		var s composeService
		if err := json.Unmarshal(services[name], &s); err != nil {
			continue
		}
		var info ImageInfo
		if imageInfo != nil && s.Image != "" {
			info = imageInfo(s.Image)
		}
		if s.Privileged {
			out = append(out, ruleFinding(RulePrivileged, name, li.line(name, "privileged"), "",
				Detail{Value: "privileged: true", Before: []string{"privileged: true"}, After: []string{"# privileged entfernen; nötige Capabilities einzeln mit cap_add"},
					Fix: "privileged entfernen und nur die Capabilities freigeben, die der Dienst wirklich braucht."}))
		}
		for _, v := range s.Volumes {
			if v.Type == "bind" && (v.Source == "/var/run/docker.sock" || v.Source == "/run/docker.sock") {
				out = append(out, ruleFinding(RuleDockerSocket, name, li.lineOfValue(name, "volumes", "docker.sock"), "",
					Detail{Value: v.Source + ":" + v.Target, Fix: "Den Socket nicht einbinden. Braucht der Dienst Docker (z. B. CI-Runner), " +
						"einen Socket-Proxy mit eingeschränkten Aufrufen davorschalten oder den Dienst auf einen eigenen Host legen."}))
			}
		}
		for _, p := range s.Ports {
			pub := rawString(p.Published)
			if pub == "" {
				continue
			}
			ip := strings.Trim(p.HostIP, "[]")
			if ip != "" && ip != "0.0.0.0" && ip != "::" {
				continue
			}
			if publicWebPort(pub) {
				continue // a web server or reverse proxy is meant to be reachable
			}
			target := strconv.Itoa(p.Target)
			proto := ""
			if p.Protocol != "" && p.Protocol != "tcp" {
				proto = "/" + p.Protocol
			}
			mode := ""
			if p.Mode == "host" {
				mode = " (Host-Modus)"
			}
			before := fmt.Sprintf("- \"%s:%s%s\"", pub, target, proto)
			after := fmt.Sprintf("- \"127.0.0.1:%s:%s%s\"", pub, target, proto)
			out = append(out, ruleFinding(RulePortBindAll, name, li.lineOfValue(name, "ports", pub), "",
				Detail{Value: "0.0.0.0:" + pub + " → " + target + mode, Before: []string{before}, After: []string{after},
					Fix: "Den Port nur an 127.0.0.1 (oder eine interne Adresse) binden. Über eine Domain erreicht der Reverse Proxy " +
						"den Dienst weiter über das interne Netz."}))
		}
		var ns []string
		for _, kv := range [][2]string{{"network_mode", s.NetworkMode}, {"pid", s.Pid}, {"ipc", s.Ipc}} {
			if kv[1] == "host" {
				ns = append(ns, kv[0]+": host")
			}
		}
		if len(ns) > 0 {
			title := "Host-Netzwerk / Host-PID"
			if len(ns) == 1 && ns[0] == "network_mode: host" {
				title = "Host-Netzwerk"
			}
			out = append(out, ruleFinding(RuleHostNamespace, name, li.line(name, "network_mode", "pid", "ipc"), title,
				Detail{Value: strings.Join(ns, ", "), Before: ns, Fix: "Eigene Netzwerke und Prozessräume verwenden; Ports gezielt veröffentlichen."}))
		}
		var caps []string
		for _, c := range s.CapAdd {
			c = strings.TrimPrefix(strings.ToUpper(c), "CAP_")
			if slices.Contains(dangerousCaps, c) {
				caps = append(caps, c)
			}
		}
		if len(caps) > 0 {
			out = append(out, ruleFinding(RuleCapAdd, name, li.line(name, "cap_add"), "Zusätzliche Capabilities: "+strings.Join(caps, ", "),
				Detail{Value: strings.Join(caps, ", "), Fix: "Prüfen, ob der Dienst die Capability wirklich braucht; sonst aus cap_add entfernen."}))
		}
		for _, o := range s.SecurityOpt {
			lo := strings.ToLower(strings.ReplaceAll(o, "=", ":"))
			if lo == "seccomp:unconfined" || lo == "apparmor:unconfined" || lo == "label:disable" {
				out = append(out, ruleFinding(RuleUnconfined, name, li.line(name, "security_opt"), "",
					Detail{Value: o, Fix: "security_opt-Eintrag entfernen, damit das Standardprofil wieder greift."}))
				break
			}
		}
		for k, v := range s.Environment {
			if v == nil || !literalValue(*v) {
				continue
			}
			if _, kind, _, ok := envSecretRule(k); ok {
				masked, n := Mask(*v)
				out = append(out, ruleFinding(RuleEnvSecret, name, li.lineOfValue(name, "environment", k), kind+" im Klartext: "+k,
					Detail{Variable: k, Masked: masked, Length: n, Before: []string{k + ": \"" + masked + "\""}, After: []string{k + ": ${" + k + "}"},
						Fix: "Den Wert als Secret des Stacks in den Tresor verschieben und über ${" + k + "} einsetzen."}))
			}
		}
		user := strings.TrimSpace(s.User)
		if user == "" && info.Known {
			user = strings.TrimSpace(info.User)
		}
		if (s.User != "" || info.Known) && (user == "" || user == "root" || user == "0" || strings.HasPrefix(user, "0:") || strings.HasPrefix(user, "root:")) {
			out = append(out, ruleFinding(RuleRunAsRoot, name, li.line(name, "user", "image"), "",
				Detail{Value: "user: " + orDash(user), After: []string{"user: \"1000:1000\""},
					Fix: "Einen unprivilegierten Benutzer setzen (user:), sofern das Image das unterstützt; manche Images starten als root und wechseln selbst."}))
		}
		mem := rawSet(s.MemLimit)
		cpu := rawSet(s.CPUs)
		if s.Deploy != nil && s.Deploy.Resources.Limits != nil {
			mem = mem || rawSet(s.Deploy.Resources.Limits.Memory)
			cpu = cpu || rawSet(s.Deploy.Resources.Limits.CPUs)
		}
		if !mem || !cpu {
			title := "Keine Speicher-/CPU-Limits"
			switch {
			case !mem && cpu:
				title = "Keine Speicherlimits"
			case mem && !cpu:
				title = "Kein CPU-Limit"
			}
			after := []string{"deploy:", "  resources:", "    limits:"}
			if !mem {
				after = append(after, "      memory: 512M")
			}
			if !cpu {
				after = append(after, "      cpus: \"1.0\"")
			}
			f := ruleFinding(RuleNoLimits, name, li.line(name, "deploy", "mem_limit", "image"), title,
				Detail{After: after, Fix: "Limits nach dem gemessenen Verbrauch setzen (Monitoring › Container) mit etwas Reserve."})
			if mem {
				f.Severity = SevLow
			}
			out = append(out, f)
		}
		if s.Image != "" && imageUntagged(s.Image) {
			out = append(out, ruleFinding(RuleImageLatest, name, li.line(name, "image"), "",
				Detail{Value: s.Image, Fix: "Eine feste Version angeben (z. B. image:1.2.3) und Updates bewusst einspielen."}))
		}
		hc := s.Healthcheck != nil && !s.Healthcheck.Disable && len(s.Healthcheck.Test) > 0 && !strings.EqualFold(s.Healthcheck.Test[0], "NONE")
		if s.Healthcheck != nil && s.Healthcheck.Disable {
			hc = false
		} else if !hc && info.Known && info.Healthcheck {
			hc = true
		}
		if !hc {
			out = append(out, ruleFinding(RuleNoHealthcheck, name, li.line(name, "healthcheck", "image"), "",
				Detail{After: []string{"healthcheck:", "  test: [\"CMD\", \"wget\", \"-q\", \"--spider\", \"http://localhost/\"]", "  interval: 30s"},
					Fix: "Einen Healthcheck angeben, der prüft, ob der Dienst antwortet."}))
		}
		if !s.ReadOnly {
			out = append(out, ruleFinding(RuleWritableRootfs, name, li.line(name, "read_only", "image"), "",
				Detail{After: []string{"read_only: true", "tmpfs: [/tmp]"}, Fix: "read_only: true setzen und beschreibbare Pfade als Volume oder tmpfs einbinden, wo das Image es verträgt."}))
		}
	}
	for i := range out {
		out[i].Fingerprint = SecretFingerprint(stack, out[i].RuleID, out[i].Service, out[i].Detail.Value)
	}
	SortFindings(out)
	return out
}

// publicWebPort reports whether a published port is 80 or 443.
func publicWebPort(p string) bool { return p == "80" || p == "443" }

func orDash(s string) string {
	if s == "" {
		return "root (Standard des Images)"
	}
	return s
}

// imageUntagged reports whether an image has no tag, or the tag latest.
func imageUntagged(ref string) bool {
	if strings.Contains(ref, "@") {
		return false
	}
	slash := strings.LastIndex(ref, "/")
	i := strings.LastIndex(ref, ":")
	if i <= slash {
		return true
	}
	return ref[i+1:] == "latest"
}

// ConfigAction returns the action of a rule under a policy.
func ConfigAction(p store.ScanPolicy, rule string) string {
	if a, ok := p.ConfigActions[rule]; ok && (a == store.ScanActionShow || a == store.ScanActionWarn || a == store.ScanActionBlock) {
		return a
	}
	if r, ok := RuleByID(rule); ok {
		return r.Action
	}
	return store.ScanActionShow
}

// Gated is a finding with the action of the policy.
type Gated struct {
	Finding
	Action string
	// Excepted: an active exception covers the finding.
	Excepted bool
}

// GateResult is the outcome of a module check before a deploy.
type GateResult struct {
	Decision string // allow, warn, block
	Items    []Gated
	Excepted int
}

// Exempt reports whether an active exception covers a finding of a module;
// target is the ID of the stack or host (image reference for images).
func Exempt(xs []store.ScanException, module, target string, f Finding, now time.Time) bool {
	for _, x := range xs {
		if x.Module != module || !now.Before(x.ExpiresAt) {
			continue
		}
		switch module {
		case store.ExceptionSecrets:
			if x.VulnID == f.Fingerprint && strings.EqualFold(x.Image, target) {
				return true
			}
		default:
			if strings.EqualFold(x.VulnID, f.RuleID) && strings.EqualFold(x.Image, target) &&
				(x.Package == "" || strings.EqualFold(x.Package, f.Service)) {
				return true
			}
		}
	}
	return false
}

// Evaluate applies actions to findings: action(f) returns show, warn or block.
func Evaluate(findings []Finding, module, target string, exceptions []store.ScanException, now time.Time, action func(Finding) string) GateResult {
	res := GateResult{Decision: "allow"}
	for _, f := range findings {
		g := Gated{Finding: f, Action: action(f)}
		if Exempt(exceptions, module, target, f, now) {
			g.Excepted = true
			res.Excepted++
			res.Items = append(res.Items, g)
			continue
		}
		switch g.Action {
		case store.ScanActionBlock:
			res.Decision = "block"
		case store.ScanActionWarn:
			if res.Decision == "allow" {
				res.Decision = "warn"
			}
		}
		res.Items = append(res.Items, g)
	}
	return res
}
