package domains

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Port is one entry of "ports" of a Compose service.
type Port struct {
	// Raw is the entry as written ("443:8443", "127.0.0.1:5432:5432").
	Raw string
	// Target is the port in the container.
	Target int
	// Published is the host port (0: none or a random one).
	Published int
	// HostIP limits publishing to one address (e.g. 127.0.0.1).
	HostIP   string
	Protocol string
}

// Local reports whether the port is only published on a loopback address.
func (p Port) Local() bool {
	return p.HostIP == "127.0.0.1" || p.HostIP == "::1" || p.HostIP == "[::1]" || p.HostIP == "localhost"
}

// Service is what the proposal needs to know about a Compose service.
type Service struct {
	Name  string
	Image string
	// Build is true when the image is built from a Dockerfile.
	Build bool
	Ports []Port
	// Expose are ports from "expose" of the Compose file.
	Expose []int
	// ImageExpose are ports the image declares (EXPOSE), if known.
	ImageExpose []int
	Labels      map[string]string
	DependsOn   []string
	NetworkMode string
	Networks    []string
}

var varRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:?[-?])([^}]*))?\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// Interpolate replaces Compose variables in s with values of env (see
// interpolate); the port check uses it for the "ports" of a Compose file.
func Interpolate(s string, env map[string]string) string { return interpolate(s, env) }

// interpolate replaces ${VAR}, ${VAR:-default} and $VAR with values of env;
// unknown variables become their default or the empty string.
func interpolate(s string, env map[string]string) string {
	if !strings.Contains(s, "$") {
		return s
	}
	s = strings.ReplaceAll(s, "$$", "\x00")
	s = varRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := varRe.FindStringSubmatch(m)
		name := sub[1]
		if name == "" {
			name = sub[4]
		}
		v, ok := env[name]
		if (!ok || (v == "" && strings.HasPrefix(sub[2], ":"))) && strings.HasSuffix(sub[2], "-") {
			return sub[3]
		}
		return v
	})
	return strings.ReplaceAll(s, "\x00", "$")
}

// ParseEnv reads NAME=value lines of a .env file.
func ParseEnv(src string) map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(src, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		out[strings.TrimSpace(strings.TrimPrefix(k, "export "))] = v
	}
	return out
}

// ParsePort reads the short or long syntax of a "ports" entry. Ranges
// ("8000-8010:8000-8010") return the first port.
func ParsePort(raw string) (Port, error) {
	p := Port{Raw: raw, Protocol: "tcp"}
	s := raw
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		p.Protocol = strings.ToLower(s[i+1:])
		s = s[:i]
	}
	var parts []string
	if strings.HasPrefix(s, "[") {
		// [::1]:8080:80
		end := strings.Index(s, "]")
		if end < 0 {
			return p, fmt.Errorf("port %q: ungültige Adresse", raw)
		}
		p.HostIP = s[1:end]
		parts = strings.Split(strings.TrimPrefix(s[end+1:], ":"), ":")
	} else {
		parts = strings.Split(s, ":")
		if len(parts) == 3 {
			p.HostIP, parts = parts[0], parts[1:]
		}
	}
	first := func(r string) (int, error) {
		r, _, _ = strings.Cut(r, "-")
		return strconv.Atoi(strings.TrimSpace(r))
	}
	var err error
	switch len(parts) {
	case 1:
		p.Target, err = first(parts[0])
	case 2:
		if strings.TrimSpace(parts[0]) != "" {
			if p.Published, err = first(parts[0]); err != nil {
				break
			}
		}
		p.Target, err = first(parts[1])
	default:
		err = errors.New("zu viele Doppelpunkte")
	}
	if err != nil || p.Target < 1 || p.Target > 65535 {
		return p, fmt.Errorf("port %q: nicht lesbar", raw)
	}
	return p, nil
}

func scalar(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return n.Value
}

func mapGet(n *yaml.Node, key string) *yaml.Node {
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

// resolveAlias follows YAML aliases.
func resolveAlias(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func portOfNode(n *yaml.Node, env map[string]string) (Port, error) {
	n = resolveAlias(n)
	if n.Kind == yaml.ScalarNode {
		return ParsePort(interpolate(n.Value, env))
	}
	if n.Kind != yaml.MappingNode {
		return Port{}, errors.New("port: unbekanntes Format")
	}
	var p Port
	p.Protocol = "tcp"
	var err error
	if v := interpolate(scalar(mapGet(n, "target")), env); v != "" {
		if p.Target, err = strconv.Atoi(v); err != nil {
			return p, fmt.Errorf("port target %q: nicht lesbar", v)
		}
	}
	if v := interpolate(scalar(mapGet(n, "published")), env); v != "" {
		v, _, _ = strings.Cut(v, "-")
		if p.Published, err = strconv.Atoi(v); err != nil {
			return p, fmt.Errorf("port published %q: nicht lesbar", v)
		}
	}
	p.HostIP = interpolate(scalar(mapGet(n, "host_ip")), env)
	if v := scalar(mapGet(n, "protocol")); v != "" {
		p.Protocol = strings.ToLower(v)
	}
	if p.Target < 1 || p.Target > 65535 {
		return p, errors.New("port: target fehlt")
	}
	if p.HostIP != "" {
		p.Raw = fmt.Sprintf("%s:%d:%d", p.HostIP, p.Published, p.Target)
	} else if p.Published > 0 {
		p.Raw = fmt.Sprintf("%d:%d", p.Published, p.Target)
	} else {
		p.Raw = strconv.Itoa(p.Target)
	}
	return p, nil
}

// mergeMaps applies YAML merge keys ("<<: *defaults") of a service mapping.
func mergeKeys(n *yaml.Node) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return n
	}
	has := false
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == "<<" {
			has = true
		}
	}
	if !has {
		return n
	}
	out := &yaml.Node{Kind: yaml.MappingNode}
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value != "<<" {
			out.Content = append(out.Content, n.Content[i], n.Content[i+1])
			seen[n.Content[i].Value] = true
		}
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value != "<<" {
			continue
		}
		v := resolveAlias(n.Content[i+1])
		var srcs []*yaml.Node
		if v.Kind == yaml.SequenceNode {
			for _, c := range v.Content {
				srcs = append(srcs, resolveAlias(c))
			}
		} else {
			srcs = append(srcs, v)
		}
		for _, src := range srcs {
			src = mergeKeys(src)
			if src == nil || src.Kind != yaml.MappingNode {
				continue
			}
			for j := 0; j+1 < len(src.Content); j += 2 {
				if !seen[src.Content[j].Value] {
					seen[src.Content[j].Value] = true
					out.Content = append(out.Content, src.Content[j], src.Content[j+1])
				}
			}
		}
	}
	return out
}

func parseDoc(src string) (*yaml.Node, *yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return nil, nil, fmt.Errorf("compose.yaml: %w", err)
	}
	if len(doc.Content) == 0 {
		return &doc, nil, errors.New("compose.yaml ist leer")
	}
	root := doc.Content[0]
	services := resolveAlias(mapGet(root, "services"))
	if services == nil || services.Kind != yaml.MappingNode {
		return &doc, nil, errors.New("compose.yaml hat keine Dienste (services)")
	}
	return &doc, services, nil
}

// ParseServices reads the services of a Compose file. Variables are taken
// from env (the .env of the stack); secrets are not needed for ports.
func ParseServices(src, envFile string) ([]Service, error) {
	env := ParseEnv(envFile)
	_, services, err := parseDoc(src)
	if err != nil {
		return nil, err
	}
	var out []Service
	for i := 0; i+1 < len(services.Content); i += 2 {
		name := services.Content[i].Value
		body := mergeKeys(resolveAlias(services.Content[i+1]))
		s := Service{Name: name, Labels: map[string]string{}}
		s.Image = interpolate(scalar(mapGet(body, "image")), env)
		s.Build = mapGet(body, "build") != nil
		s.NetworkMode = interpolate(scalar(mapGet(body, "network_mode")), env)
		if ports := resolveAlias(mapGet(body, "ports")); ports != nil && ports.Kind == yaml.SequenceNode {
			for _, pn := range ports.Content {
				p, err := portOfNode(pn, env)
				if err != nil {
					continue
				}
				s.Ports = append(s.Ports, p)
			}
		}
		if ex := resolveAlias(mapGet(body, "expose")); ex != nil && ex.Kind == yaml.SequenceNode {
			for _, e := range ex.Content {
				v, _, _ := strings.Cut(interpolate(scalar(resolveAlias(e)), env), "/")
				v, _, _ = strings.Cut(v, "-")
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 && n < 65536 && !slices.Contains(s.Expose, n) {
					s.Expose = append(s.Expose, n)
				}
			}
		}
		switch l := resolveAlias(mapGet(body, "labels")); {
		case l == nil:
		case l.Kind == yaml.MappingNode:
			for j := 0; j+1 < len(l.Content); j += 2 {
				s.Labels[l.Content[j].Value] = interpolate(scalar(resolveAlias(l.Content[j+1])), env)
			}
		case l.Kind == yaml.SequenceNode:
			for _, e := range l.Content {
				k, v, _ := strings.Cut(interpolate(scalar(e), env), "=")
				s.Labels[k] = v
			}
		}
		switch d := resolveAlias(mapGet(body, "depends_on")); {
		case d == nil:
		case d.Kind == yaml.SequenceNode:
			for _, e := range d.Content {
				s.DependsOn = append(s.DependsOn, scalar(e))
			}
		case d.Kind == yaml.MappingNode:
			for j := 0; j+1 < len(d.Content); j += 2 {
				s.DependsOn = append(s.DependsOn, d.Content[j].Value)
			}
		}
		switch nw := resolveAlias(mapGet(body, "networks")); {
		case nw == nil:
		case nw.Kind == yaml.SequenceNode:
			for _, e := range nw.Content {
				s.Networks = append(s.Networks, scalar(e))
			}
		case nw.Kind == yaml.MappingNode:
			for j := 0; j+1 < len(nw.Content); j += 2 {
				s.Networks = append(s.Networks, nw.Content[j].Value)
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// RemovePorts returns the Compose file without the "ports" entries of the
// given services that remove reports true for. Comments and the order of
// keys stay; a service without remaining ports loses its "ports" key. The
// second result lists what was removed per service.
func RemovePorts(src, envFile string, remove func(service string, p Port) bool) (string, map[string][]Port, error) {
	env := ParseEnv(envFile)
	doc, services, err := parseDoc(src)
	if err != nil {
		return "", nil, err
	}
	removed := map[string][]Port{}
	for i := 0; i+1 < len(services.Content); i += 2 {
		name := services.Content[i].Value
		body := services.Content[i+1]
		if body.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(body.Content); j += 2 {
			if body.Content[j].Value != "ports" {
				continue
			}
			seq := body.Content[j+1]
			if seq.Kind != yaml.SequenceNode {
				continue
			}
			kept := seq.Content[:0:0]
			for _, pn := range seq.Content {
				p, err := portOfNode(pn, env)
				if err == nil && remove(name, p) {
					removed[name] = append(removed[name], p)
					continue
				}
				kept = append(kept, pn)
			}
			if len(kept) == len(seq.Content) {
				continue
			}
			if len(kept) == 0 {
				// Keep the comment above the key on the next key.
				if j+2 < len(body.Content) && body.Content[j].HeadComment != "" && body.Content[j+2].HeadComment == "" {
					body.Content[j+2].HeadComment = body.Content[j].HeadComment
				}
				body.Content = append(body.Content[:j], body.Content[j+2:]...)
			} else {
				seq.Content = kept
			}
			break
		}
	}
	if len(removed) == 0 {
		return src, removed, nil
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(detectIndent(src))
	if err := enc.Encode(doc); err != nil {
		return "", nil, err
	}
	_ = enc.Close()
	return buf.String(), removed, nil
}

// detectIndent guesses the indentation of a YAML file (2 or 4 spaces).
func detectIndent(src string) int {
	for _, l := range strings.Split(src, "\n") {
		t := strings.TrimLeft(l, " ")
		if n := len(l) - len(t); n > 0 && t != "" && !strings.HasPrefix(t, "#") {
			if n >= 4 && n%4 == 0 {
				return 4
			}
			return 2
		}
	}
	return 2
}
