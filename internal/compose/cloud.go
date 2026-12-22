package compose

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Compose files for a place in the CON10ER Cloud. The host is shared: names get
// the prefix of the customer, host ports do not exist. The Docker filter on
// the way to the host insists on all of it; this file makes ordinary Compose
// files work there and says in advance, and all at once, what does not.

// rewrite gives everything with a fixed name the prefix and turns published
// ports into exposed ones.
func rewrite(root *yaml.Node, prefix string) {
	scalar := func(v string) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v, Style: yaml.DoubleQuotedStyle}
	}
	key := func(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
	add := func(n *yaml.Node) {
		if n != nil && n.Kind == yaml.ScalarNode && n.Value != "" && !strings.HasPrefix(n.Value, prefix) {
			*n = *scalar(prefix + n.Value)
		}
	}
	addContainer := func(n *yaml.Node) {
		if n == nil || n.Kind != yaml.ScalarNode {
			return
		}
		if ref, ok := strings.CutPrefix(n.Value, "container:"); ok && !strings.HasPrefix(ref, prefix) {
			*n = *scalar("container:" + prefix + ref)
		}
	}
	drop(root, func(k string) bool { return k == "name" || k == "version" })
	each(get(root, "services"), func(_, svc *yaml.Node) {
		add(get(svc, "container_name"))
		for _, k := range []string{"network_mode", "pid", "ipc"} {
			addContainer(get(svc, k))
		}
		if from := get(svc, "volumes_from"); from != nil {
			for _, f := range from.Content {
				addContainer(f)
			}
		}
		if ports := get(svc, "ports"); ports != nil {
			exposed := get(svc, "expose")
			if exposed == nil || exposed.Kind != yaml.SequenceNode {
				exposed = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
				drop(svc, func(k string) bool { return k == "expose" })
				svc.Content = append(svc.Content, key("expose"), exposed)
			}
			for _, p := range ports.Content {
				if c := containerPort(p); c != "" {
					exposed.Content = append(exposed.Content, scalar(c))
				}
			}
			drop(svc, func(k string) bool { return k == "ports" })
		}
	})
	for _, kind := range []string{"volumes", "networks"} {
		each(get(root, kind), func(object, def *yaml.Node) {
			if n := get(def, "name"); n != nil {
				add(n)
			} else if ext := get(def, "external"); ext != nil {
				// An external object without a name is called like its key.
				def.Content = append(def.Content, key("name"), scalar(prefix+object.Value))
			}
		})
	}
}

// containerPort returns the port in the container of an entry under ports.
func containerPort(n *yaml.Node) string {
	if n.Kind == yaml.MappingNode {
		t := get(n, "target")
		if t == nil {
			return ""
		}
		if pr := get(n, "protocol"); pr != nil && pr.Value != "" {
			return t.Value + "/" + pr.Value
		}
		return t.Value
	}
	// "ip:host:container/proto", but ":" also appears in "${PORT:-80}".
	s, depth, cut := n.Value, 0, 0
	for i := range len(s) {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
		case ':':
			if depth == 0 {
				cut = i + 1
			}
		}
	}
	return s[cut:]
}

// cloudService is what the filter refuses, as "docker compose config" shows it
// with all variables filled in.
type cloudService struct {
	Privileged  bool     `json:"privileged"`
	NetworkMode string   `json:"network_mode"`
	Pid         string   `json:"pid"`
	Ipc         string   `json:"ipc"`
	Cgroup      string   `json:"cgroup"`
	CapAdd      []string `json:"cap_add"`
	SecurityOpt []string `json:"security_opt"`
	CPUShares   float64  `json:"cpu_shares"`
	OomScoreAdj int      `json:"oom_score_adj"`
	Logging     *struct {
		Driver string `json:"driver"`
	} `json:"logging"`
	Volumes []struct {
		Type   string `json:"type"`
		Source string `json:"source"`
		Target string `json:"target"`
		Volume *struct {
			Subpath string `json:"subpath"`
		} `json:"volume"`
	} `json:"volumes"`
	Networks map[string]*struct {
		IPv4       string            `json:"ipv4_address"`
		IPv6       string            `json:"ipv6_address"`
		LinkLocal  []string          `json:"link_local_ips"`
		MacAddress string            `json:"mac_address"`
		DriverOpts map[string]string `json:"driver_opts"`
		Interface  string            `json:"interface_name"`
	} `json:"networks"`
	ExtraHosts []string                   `json:"extra_hosts"`
	Ulimits    map[string]json.RawMessage `json:"ulimits"`
	Labels     map[string]string          `json:"labels"`
	Deploy     *struct {
		Mode      string `json:"mode"`
		Replicas  *int   `json:"replicas"`
		Resources struct {
			Reservations struct {
				Devices []json.RawMessage `json:"devices"`
			} `json:"reservations"`
		} `json:"resources"`
	} `json:"deploy"`
	PostStart []hook            `json:"post_start"`
	PreStop   []hook            `json:"pre_stop"`
	Ports     []json.RawMessage `json:"ports"`
}

type hook struct {
	Privileged bool `json:"privileged"`
}

var (
	cloudCaps = set(`AUDIT_WRITE CHOWN DAC_OVERRIDE FOWNER FSETID IPC_LOCK KILL NET_BIND_SERVICE SETFCAP SETGID SETPCAP
		SETUID SYS_CHROOT`)
	cloudUlimits = set("core data fsize memlock nofile nproc stack")
)

func (s cloudService) problems() []Issue {
	var out []Issue
	bad := func(key, format string, args ...any) {
		out = append(out, Issue{Severity: "error", Message: fmt.Sprintf(format, args...), key: key})
	}
	if s.Privileged {
		bad("privileged", "privileged gibt es in der CON10ER Cloud nicht")
	}
	switch m := s.NetworkMode; {
	case m == "", m == "none", m == "default", strings.HasPrefix(m, "service:"), strings.HasPrefix(m, "container:"):
	default:
		bad("network_mode", "network_mode: %s gibt es in der CON10ER Cloud nicht, bitte die Netzwerke des Stacks nutzen", m)
	}
	for _, ns := range []struct{ key, mode string }{{"pid", s.Pid}, {"ipc", s.Ipc}, {"cgroup", s.Cgroup}} {
		if ns.mode == "host" {
			bad(ns.key, "%s: host gibt es in der CON10ER Cloud nicht", ns.key)
		}
	}
	for _, c := range s.CapAdd {
		if !cloudCaps[strings.TrimPrefix(strings.ToUpper(c), "CAP_")] {
			bad("cap_add", "cap_add: %s ist in der CON10ER Cloud nicht erlaubt", c)
		}
	}
	for _, o := range s.SecurityOpt {
		if o != "no-new-privileges" && o != "no-new-privileges:true" && o != "no-new-privileges=true" {
			bad("security_opt", "security_opt: %s ist in der CON10ER Cloud nicht erlaubt", o)
		}
	}
	if s.CPUShares > 1024 {
		bad("cpu_shares", "cpu_shares darf höchstens 1024 sein")
	}
	if s.OomScoreAdj < 0 {
		bad("oom_score_adj", "oom_score_adj unter 0 ist nicht erlaubt")
	}
	if l := s.Logging; l != nil && l.Driver != "" && l.Driver != "json-file" && l.Driver != "local" && l.Driver != "none" {
		bad("logging", "der Logging-Treiber %s ist in der CON10ER Cloud nicht erlaubt", l.Driver)
	}
	for _, v := range s.Volumes {
		switch {
		case v.Type == "bind" && strings.HasSuffix(v.Source, "/docker.sock"):
			bad("volumes", "der Docker-Socket kann in der CON10ER Cloud nicht eingebunden werden")
		case v.Type == "bind":
			bad("volumes", "Ordner und Dateien des Hosts gibt es in der CON10ER Cloud nicht (Ziel %s). Bitte ein benanntes Volume nutzen, z. B. daten:%s",
				v.Target, v.Target)
		case v.Type != "volume" && v.Type != "tmpfs":
			bad("volumes", "Einbindungen vom Typ %s gibt es in der CON10ER Cloud nicht", v.Type)
		case !strings.HasPrefix(v.Target, "/"):
			// A name with one letter looks like a Windows drive to Compose.
			bad("volumes", "die Volume-Angabe %s ist ungültig (der Name braucht mindestens zwei Zeichen, das Ziel beginnt mit /)", v.Target)
		case v.Volume != nil && v.Volume.Subpath != "":
			bad("volumes", "subpath gibt es in der CON10ER Cloud nicht")
		}
	}
	for name, n := range s.Networks {
		if n != nil && (n.IPv4 != "" || n.IPv6 != "" || len(n.LinkLocal) > 0 || n.MacAddress != "" || len(n.DriverOpts) > 0 || n.Interface != "") {
			bad("networks", "feste Adressen und Treiberoptionen im Netzwerk %s gibt es in der CON10ER Cloud nicht", name)
		}
	}
	for _, h := range s.ExtraHosts {
		if strings.Contains(h, "host-gateway") {
			bad("extra_hosts", "extra_hosts mit host-gateway gibt es in der CON10ER Cloud nicht")
		}
	}
	for u := range s.Ulimits {
		if !cloudUlimits[u] {
			bad("ulimits", "ulimits: %s ist in der CON10ER Cloud nicht erlaubt", u)
		}
	}
	for l := range s.Labels {
		if k := strings.ToLower(l); strings.HasPrefix(k, "io.con10er.") || strings.HasPrefix(k, "com.docker.") {
			bad("labels", "das Label %s ist reserviert", l)
		}
	}
	if s.Deploy != nil && len(s.Deploy.Resources.Reservations.Devices) > 0 {
		bad("deploy", "Geräte wie Grafikkarten gibt es in der CON10ER Cloud nicht")
	}
	for _, h := range append(s.PostStart, s.PreStop...) {
		if h.Privileged {
			bad("post_start", "privilegierte Befehle gibt es in der CON10ER Cloud nicht")
		}
	}
	if len(s.Ports) > 0 {
		out = append(out, Issue{Severity: "warning", key: "ports",
			Message: "Host-Ports gibt es in der CON10ER Cloud nicht: ports wird übergangen, deine App erreichst du über ihre Adresse"})
	}
	return out
}

// plainProblems finds the problems that are plain to see in the file itself,
// for a file that Compose may not read. What needs Compose to understand it
// (variables, short forms) comes up once the rest is right.
func plainProblems(root *yaml.Node) []Issue {
	var out []Issue
	each(get(root, "services"), func(name, svc *yaml.Node) {
		each(svc, func(k, v *yaml.Node) {
			if v.Kind != yaml.ScalarNode && v.Kind != yaml.SequenceNode {
				return
			}
			var value any
			if v.Decode(&value) != nil {
				return
			}
			if k.Value == "volumes" {
				value = plainMounts(v)
			}
			raw, err := json.Marshal(map[string]any{k.Value: value})
			var s cloudService
			if err != nil || strings.Contains(string(raw), "$") || json.Unmarshal(raw, &s) != nil {
				return
			}
			for _, is := range s.problems() {
				if is.Severity == "error" {
					is.Service, is.Line = name.Value, k.Line
					out = append(out, is)
				}
			}
		})
	})
	return out
}

// plainMounts are the folders of the host in the short form of volumes.
func plainMounts(n *yaml.Node) []any {
	out := []any{}
	for _, c := range n.Content {
		if src, target, ok := strings.Cut(c.Value, ":"); ok && src != "" && strings.ContainsRune("/.~", rune(src[0])) {
			target, _, _ = strings.Cut(target, ":")
			out = append(out, map[string]string{"type": "bind", "source": src, "target": target})
		}
	}
	return out
}

type cloudObject struct {
	Driver     string            `json:"driver"`
	DriverOpts map[string]string `json:"driver_opts"`
	EnableIPv6 *bool             `json:"enable_ipv6"`
	IPAM       struct {
		Driver  string            `json:"driver"`
		Config  []json.RawMessage `json:"config"`
		Options map[string]string `json:"options"`
	} `json:"ipam"`
	External bool `json:"external"`
}

// cloudProblems checks the output of "docker compose config --format json".
func cloudProblems(raw []byte, limit int) ([]Issue, error) {
	var cfg struct {
		Services map[string]cloudService `json:"services"`
		Volumes  map[string]cloudObject  `json:"volumes"`
		Networks map[string]cloudObject  `json:"networks"`
		Configs  map[string]cloudObject  `json:"configs"`
		Secrets  map[string]cloudObject  `json:"secrets"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("compose config output: %w", err)
	}
	var out []Issue
	bad := func(format string, args ...any) {
		out = append(out, Issue{Severity: "error", Message: fmt.Sprintf(format, args...)})
	}
	containers := 0
	for _, name := range sortedKeys(cfg.Services) {
		s := cfg.Services[name]
		n := 1
		if s.Deploy != nil && s.Deploy.Replicas != nil {
			n = *s.Deploy.Replicas
		}
		containers += n
		for _, is := range s.problems() {
			is.Service = name
			out = append(out, is)
		}
	}
	if limit > 0 && containers > limit {
		bad("der Stack hat %d Container, in der CON10ER Cloud sind höchstens %d je Stack möglich", containers, limit)
	}
	for _, name := range sortedKeys(cfg.Volumes) {
		if v := cfg.Volumes[name]; v.Driver != "" && v.Driver != "local" || len(v.DriverOpts) > 0 {
			bad("Volume %s: driver und driver_opts gibt es in der CON10ER Cloud nicht", name)
		}
	}
	for _, name := range sortedKeys(cfg.Networks) {
		n := cfg.Networks[name]
		if n.Driver != "" && n.Driver != "bridge" || len(n.DriverOpts) > 0 {
			bad("Netzwerk %s: driver und driver_opts gibt es in der CON10ER Cloud nicht", name)
		}
		if n.IPAM.Driver != "" && n.IPAM.Driver != "default" || len(n.IPAM.Config) > 0 || len(n.IPAM.Options) > 0 ||
			n.EnableIPv6 != nil && *n.EnableIPv6 {
			bad("Netzwerk %s: eigene IP-Bereiche und IPv6 gibt es in der CON10ER Cloud nicht", name)
		}
	}
	for _, kind := range []struct {
		name string
		m    map[string]cloudObject
	}{{"configs", cfg.Configs}, {"secrets", cfg.Secrets}} {
		for _, name := range sortedKeys(kind.m) {
			if kind.m[name].External {
				bad("%s.%s: external gibt es nur in einem Swarm", kind.name, name)
			}
		}
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
