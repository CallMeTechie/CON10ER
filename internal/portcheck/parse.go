// Package portcheck finds out whether the host ports a stack publishes are
// free on its host before it is installed or deployed.
//
// The ports come from the "ports" of a Compose file (short and long syntax,
// ranges, /udp, host addresses). For every port and protocol the check
// looks at the running containers of the host (their published ports) and,
// for the rest, starts a short-lived probe container that publishes exactly
// these ports: Docker binds them on the host the same way the deploy will,
// so a port a program outside Docker holds fails with "address already in
// use". The probe goes through the Docker API of the host and therefore
// works the same on this server, agent hosts and TCP hosts.
package portcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/callmetechie/con10er/internal/domains"
)

// Protocols.
const (
	TCP = "tcp"
	UDP = "udp"
)

// MaxPorts caps the ports one check looks at (a range such as
// 10000-20000 would otherwise start thousands of proxies).
const MaxPorts = 256

// Binding is one host port of one protocol a service publishes.
type Binding struct {
	// Service is the Compose service ("" when unknown).
	Service string
	// HostIP limits the port to one address ("" = all addresses).
	HostIP string
	// Port is the host port.
	Port int
	// PortEnd is the end of a host range when Docker picks one port of
	// it for a single container port ("8000-8010:80"); 0 otherwise.
	PortEnd int
	// Protocol is tcp or udp.
	Protocol string
	// Target is the container port (0 when unknown).
	Target int
	// Param is the template parameter the port comes from ("" for stacks).
	Param string
}

// Key identifies the host socket of a binding.
func (b Binding) Key() string { return fmt.Sprintf("%s|%d/%s", normIP(b.HostIP), b.Port, b.Protocol) }

// AllAddresses reports whether the binding takes every address.
func (b Binding) AllAddresses() bool { return isWildcard(b.HostIP) }

func isWildcard(ip string) bool {
	ip = normIP(ip)
	return ip == "" || ip == "0.0.0.0" || ip == "::"
}

func normIP(ip string) string {
	ip = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(ip), "["), "]")
	if a, err := netip.ParseAddr(ip); err == nil {
		return a.Unmap().String()
	}
	return ip
}

// Overlap reports whether two host addresses of the same port collide:
// an address for all interfaces collides with every address.
func Overlap(a, b string) bool {
	if isWildcard(a) || isWildcard(b) {
		return true
	}
	return normIP(a) == normIP(b)
}

// parseRange reads "8080" or "8080-8090".
func parseRange(s string) (from, to int, err error) {
	s = strings.TrimSpace(s)
	a, b, isRange := strings.Cut(s, "-")
	if from, err = strconv.Atoi(strings.TrimSpace(a)); err != nil || from < 1 || from > 65535 {
		return 0, 0, fmt.Errorf("port %q ist keine Portnummer", s)
	}
	to = from
	if isRange {
		if to, err = strconv.Atoi(strings.TrimSpace(b)); err != nil || to < from || to > 65535 {
			return 0, 0, fmt.Errorf("portbereich %q ist ungültig", s)
		}
	}
	return from, to, nil
}

// expand turns published and target ranges into bindings like Compose
// does: equal lengths map one to one, a single target with a host range
// lets Docker pick one port of the range.
func expand(service, hostIP, published, target, proto string) ([]Binding, error) {
	proto = strings.ToLower(strings.TrimSpace(proto))
	if proto == "" {
		proto = TCP
	}
	if proto != TCP && proto != UDP {
		return nil, fmt.Errorf("protokoll %q wird nicht geprüft", proto)
	}
	if strings.TrimSpace(published) == "" {
		return nil, nil // random host port: nothing to check
	}
	pf, pt, err := parseRange(published)
	if err != nil {
		return nil, err
	}
	tf, tt := 0, 0
	if strings.TrimSpace(target) != "" {
		if tf, tt, err = parseRange(target); err != nil {
			return nil, err
		}
	}
	hostIP = normIP(hostIP)
	switch {
	case pf != pt && tf == tt:
		return []Binding{{Service: service, HostIP: hostIP, Port: pf, PortEnd: pt, Protocol: proto, Target: tf}}, nil
	case tf != 0 && pt-pf != tt-tf:
		return nil, fmt.Errorf("portbereiche %s und %s sind verschieden lang", published, target)
	}
	if pt-pf+1 > MaxPorts {
		return nil, fmt.Errorf("portbereich %s ist zu groß (höchstens %d Ports)", published, MaxPorts)
	}
	out := make([]Binding, 0, pt-pf+1)
	for i := 0; i <= pt-pf; i++ {
		b := Binding{Service: service, HostIP: hostIP, Port: pf + i, Protocol: proto}
		if tf != 0 {
			b.Target = tf + i
		}
		out = append(out, b)
	}
	return out, nil
}

// ParseShort reads the short syntax of a "ports" entry:
// [HOST_IP:][HOST_PORT[-END]:]CONTAINER_PORT[-END][/PROTOCOL], with IPv6
// addresses in brackets. Entries without a host port publish a random port
// and return no bindings.
func ParseShort(service, raw string) ([]Binding, error) {
	s := strings.TrimSpace(raw)
	proto := TCP
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		proto, s = s[i+1:], s[:i]
	}
	var ip string
	if strings.HasPrefix(s, "[") {
		end := strings.IndexByte(s, ']')
		if end < 0 {
			return nil, fmt.Errorf("port %q: Adresse ohne schließende Klammer", raw)
		}
		ip, s = s[1:end], strings.TrimPrefix(s[end+1:], ":")
	}
	parts := strings.Split(s, ":")
	switch {
	case ip == "" && len(parts) == 3:
		ip, parts = parts[0], parts[1:]
	case len(parts) > 2:
		// An IPv6 address without brackets: everything before the last
		// two fields.
		ip, parts = strings.Join(parts[:len(parts)-2], ":"), parts[len(parts)-2:]
	}
	if ip != "" {
		if _, err := netip.ParseAddr(normIP(ip)); err != nil {
			return nil, fmt.Errorf("port %q: %q ist keine IP-Adresse", raw, ip)
		}
	}
	switch len(parts) {
	case 1:
		if _, _, err := parseRange(parts[0]); err != nil {
			return nil, fmt.Errorf("port %q: %w", raw, err)
		}
		return nil, nil
	case 2:
		out, err := expand(service, ip, parts[0], parts[1], proto)
		if err != nil {
			return nil, fmt.Errorf("port %q: %w", raw, err)
		}
		return out, nil
	}
	return nil, fmt.Errorf("port %q ist nicht lesbar", raw)
}

// configPort is a port of the normalized configuration ("compose config").
type configPort struct {
	HostIP    string          `json:"host_ip"`
	Target    json.Number     `json:"target"`
	Published json.RawMessage `json:"published"`
	Protocol  string          `json:"protocol"`
	Mode      string          `json:"mode"`
}

// FromConfig reads the published ports of the normalized configuration of
// each service (compose.Runner.Services): variables are filled in, the
// syntax is the long one. Services with network_mode host publish nothing.
func FromConfig(services map[string]json.RawMessage) ([]Binding, error) {
	var out []Binding
	var errs []error
	for _, name := range sortedKeys(services) {
		var svc struct {
			Ports       []configPort `json:"ports"`
			NetworkMode string       `json:"network_mode"`
		}
		if err := json.Unmarshal(services[name], &svc); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		if svc.NetworkMode == "host" {
			continue
		}
		for _, p := range svc.Ports {
			pub := strings.Trim(string(p.Published), `"`)
			if pub == "null" {
				pub = ""
			}
			bs, err := expand(name, p.HostIP, pub, p.Target.String(), p.Protocol)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
				continue
			}
			out = append(out, bs...)
		}
	}
	return out, errors.Join(errs...)
}

// FromCompose reads the published ports straight from a Compose file with
// the variables of envFile (a fallback when "compose config" is not
// available). YAML anchors and merge keys of services are followed.
func FromCompose(src, envFile string) ([]Binding, error) {
	env := domains.ParseEnv(envFile)
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return nil, fmt.Errorf("compose.yaml: %w", err)
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	services := alias(get(doc.Content[0], "services"))
	if services == nil || services.Kind != yaml.MappingNode {
		return nil, nil
	}
	var out []Binding
	var errs []error
	for i := 0; i+1 < len(services.Content); i += 2 {
		name := services.Content[i].Value
		body := alias(services.Content[i+1])
		if domains.Interpolate(scalar(get(body, "network_mode")), env) == "host" {
			continue
		}
		ports := alias(get(body, "ports"))
		if ports == nil {
			ports = alias(get(alias(get(body, "<<")), "ports"))
		}
		if ports == nil || ports.Kind != yaml.SequenceNode {
			continue
		}
		for _, pn := range ports.Content {
			pn = alias(pn)
			var bs []Binding
			var err error
			switch pn.Kind {
			case yaml.ScalarNode:
				bs, err = ParseShort(name, domains.Interpolate(pn.Value, env))
			case yaml.MappingNode:
				val := func(k string) string { return domains.Interpolate(scalar(get(pn, k)), env) }
				bs, err = expand(name, val("host_ip"), val("published"), val("target"), val("protocol"))
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
				continue
			}
			out = append(out, bs...)
		}
	}
	return out, errors.Join(errs...)
}

func alias(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func get(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func scalar(n *yaml.Node) string {
	n = alias(n)
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return n.Value
}
