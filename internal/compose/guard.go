package compose

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Docker Compose runs on the CON10ER server, whatever host a stack is for. A
// Compose file can start programs there (provider), read its files (env_file,
// include, build, …) and be steered by variables (COMPOSE_FILE, DOCKER_HOST).
// That is fine while the author runs the server. For the customers of CON10ER
// Cloud the guard lets only known settings through.

// Guard says how far the author of a Compose file is trusted.
type Guard int

const (
	// GuardUnset is GuardServer on a server with CON10ER Cloud, else GuardOff.
	GuardUnset Guard = iota
	// GuardOff is for authors who may use the server itself.
	GuardOff
	// GuardServer protects the CON10ER server. The host belongs to the author.
	GuardServer
	// GuardCloud also protects a host that several customers share.
	GuardCloud
)

// GuardError lists everything the guard refuses in a project.
type GuardError struct{ Issues []Issue }

func (e *GuardError) Error() string {
	msgs := make([]string, len(e.Issues))
	for i, is := range e.Issues {
		msgs[i] = is.Text()
	}
	return strings.Join(msgs, "; ")
}

// Text is the message with the service and the line.
func (i Issue) Text() string {
	where := ""
	if i.Service != "" {
		where = "Dienst " + i.Service
	}
	if i.Line > 0 {
		if where != "" {
			where += ", "
		}
		where += fmt.Sprintf("Zeile %d", i.Line)
	}
	if where == "" {
		return i.Message
	}
	return where + ": " + i.Message
}

func set(names string) map[string]bool {
	out := map[string]bool{}
	for _, n := range strings.Fields(names) {
		out[n] = true
	}
	return out
}

// The settings that exist. Everything else is refused, also what a later
// version of Compose adds.
var (
	topKeys = set("version name services networks volumes configs secrets")

	serviceKeys = set(`attach cap_add cap_drop cgroup command configs container_name cpu_shares cpus depends_on deploy
		dns dns_opt dns_search domainname entrypoint environment expose extends extra_hosts group_add healthcheck hostname
		image init ipc labels links logging mem_limit mem_reservation memswap_limit network_mode networks oom_score_adj pid
		pids_limit platform ports post_start pre_stop privileged profiles pull_policy pull_refresh_after read_only restart
		scale secrets security_opt shm_size stdin_open stop_grace_period stop_signal tmpfs tty ulimits user volumes
		volumes_from working_dir`)

	// hostKeys reach out to the host: fine on one's own.
	hostKeys = set(`annotations blkio_config cgroup_parent cpu_count cpu_percent cpu_period cpu_quota cpu_rt_period
		cpu_rt_runtime cpuset device_cgroup_rules devices external_links gpus isolation mac_address mem_swappiness
		oom_kill_disable runtime storage_opt sysctls userns_mode uts`)

	fileKeys = set("name external environment content labels")
)

// reasons explain the settings that people miss.
var reasons = map[string]string{ //nolint:gosec // messages, no credentials
	"build":           "build ist nicht möglich, bitte ein fertiges Image aus einer Registry angeben",
	"env_file":        "env_file ist nicht möglich, bitte die Werte unter environment oder in der .env des Stacks eintragen",
	"label_file":      "label_file ist nicht möglich, bitte die Labels unter labels eintragen",
	"include":         "include ist nicht möglich, bitte alles in eine Compose-Datei schreiben",
	"file":            "file ist nicht möglich, bitte den Inhalt mit content oder environment angeben",
	"extends.file":    "extends aus einer anderen Datei ist nicht möglich",
	"provider":        "provider ist nicht möglich",
	"use_api_socket":  "use_api_socket ist nicht möglich",
	"credential_spec": "credential_spec ist nicht möglich",
	"develop":         "develop ist nicht möglich",
	"models":          "models ist nicht möglich",
}

func reason(key string) string {
	if r, ok := reasons[key]; ok {
		return r
	}
	return "die Angabe " + truncateKey(key) + " wird nicht unterstützt"
}

func truncateKey(k string) string {
	if len(k) > 60 {
		k = k[:60] + "…"
	}
	return fmt.Sprintf("%q", k)
}

// controlRE are variables that steer docker-compose, the Docker client, the Go
// runtime or the loader when they are in the environment of the process.
var controlRE = regexp.MustCompile(`(?i)^(COMPOSE|BUILDKIT|BUILDX|OTEL|LD|GO|SSH|SSL|XDG|GIT|MALLOC|GLIBC|LC)_|` +
	`^(GO[A-Z0-9]+|[A-Z]+_PROXY|PATH|HOME|TMPDIR|TEMP|TMP|TERM|LANG|LANGUAGE|USER|SHELL|PWD|ENV|BASH_ENV|IFS|HOSTALIASES|` +
	`RES_OPTIONS|LOCALDOMAIN|RESOLV_[A-Z_]+|GCONV_PATH|NLSPATH|LOCPATH|TZDIR|TZ|NO_COLOR|CLICOLOR[A-Z_]*|KUBECONFIG|USERPROFILE)$`)

// ControlVariable reports whether a stack secret with this name would steer
// the programs on the server: secrets are in the environment of docker-compose.
func ControlVariable(name string) bool {
	return controlRE.MatchString(name) || ReservedEnv(strings.ToUpper(name))
}

// envControlRE finds such variables in a .env file, wherever they are in it:
// Compose takes COMPOSE_* from there into its own environment. It is stricter
// than any parser of the file, so none can find one that it does not: what
// counts as a space before the = differs (U+00A0, a carriage return, …), so
// everything that is no part of a name does.
var envControlRE = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])((?:COMPOSE|OTEL|BUILDX|BUILDKIT)_[A-Za-z0-9_]*|DOCKER_(?:HOST|CONTEXT|CONFIG|TLS|TLS_VERIFY|CERT_PATH|API_VERSION|AUTH_CONFIG|CUSTOM_HEADERS|CLI_[A-Za-z0-9_]*))[^A-Za-z0-9_=:]*[=:]`)

func guardEnv(env string) []Issue {
	var out []Issue
	seen := map[string]bool{}
	for _, m := range envControlRE.FindAllStringSubmatchIndex(env, -1) {
		name := env[m[2]:m[3]]
		if name == "COMPOSE_PROFILES" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, Issue{Severity: "error", Message: "Die Variable " + truncateKey(name) + " in der .env ist reserviert"})
	}
	return out
}

func guardSecrets(secrets map[string]string) []Issue {
	var out []Issue
	for name := range secrets {
		if ControlVariable(name) || !ValidSecretName(name) {
			out = append(out, Issue{Severity: "error", Message: "Das Geheimnis " + truncateKey(name) +
				" hat einen reservierten Namen, bitte umbenennen (z. B. APP_" + name + ")"})
		}
	}
	slices.SortFunc(out, func(a, b Issue) int { return strings.Compare(a.Message, b.Message) })
	return out
}

// Limits for files that grow through aliases.
const (
	maxNodes = 50000
	maxDepth = 60
)

// expander copies a YAML tree without anchors, aliases and merge keys, so that
// what is checked is what Compose reads.
type expander struct {
	nodes  int
	issues []Issue
}

var errTooBig = errors.New("die Compose-Datei ist durch Anker und Verweise zu groß")

var yamlTags = set("!!str !!int !!float !!bool !!null !!timestamp !!binary !!map !!seq !!merge")

func (x *expander) refuse(n *yaml.Node, format string, args ...any) {
	x.issues = append(x.issues, Issue{Severity: "error", Message: fmt.Sprintf(format, args...), Line: n.Line})
}

func (x *expander) copy(n *yaml.Node, depth int) (*yaml.Node, error) {
	if x.nodes++; x.nodes > maxNodes || depth > maxDepth {
		return nil, errTooBig
	}
	if n.Kind == yaml.AliasNode {
		return x.copy(n.Alias, depth+1)
	}
	if !yamlTags[n.ShortTag()] {
		x.refuse(n, "das YAML-Tag %s wird nicht unterstützt", truncateKey(n.Tag))
	}
	out := &yaml.Node{Kind: n.Kind, Style: n.Style, Tag: n.Tag, Value: n.Value, Line: n.Line, Column: n.Column}
	switch n.Kind {
	case yaml.SequenceNode:
		for _, c := range n.Content {
			cc, err := x.copy(c, depth+1)
			if err != nil {
				return nil, err
			}
			out.Content = append(out.Content, cc)
		}
	case yaml.MappingNode:
		return out, x.mapping(n, out, depth)
	case yaml.ScalarNode:
	default:
		return nil, errors.New("die Compose-Datei ist kein gültiges YAML")
	}
	return out, nil
}

// mapping copies the pairs of n. Merged keys come after the own ones and only
// where the key is missing.
func (x *expander) mapping(n, out *yaml.Node, depth int) error {
	have := map[string]bool{}
	var merges []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind == yaml.ScalarNode && k.ShortTag() == "!!merge" {
			merges = append(merges, v)
			continue
		}
		kk, err := x.copy(k, depth+1)
		if err != nil {
			return err
		}
		if kk.Kind != yaml.ScalarNode {
			x.refuse(k, "ein Schlüssel muss ein Text sein")
			continue
		}
		if have[kk.Value] {
			x.refuse(k, "der Schlüssel %s kommt doppelt vor", truncateKey(kk.Value))
			continue
		}
		have[kk.Value] = true
		vv, err := x.copy(v, depth+1)
		if err != nil {
			return err
		}
		out.Content = append(out.Content, kk, vv)
	}
	for _, m := range merges {
		for m.Kind == yaml.AliasNode {
			m = m.Alias
		}
		list := []*yaml.Node{m}
		if m.Kind == yaml.SequenceNode {
			list = m.Content
		}
		for _, src := range list {
			cc, err := x.copy(src, depth+1)
			if err != nil {
				return err
			}
			if cc.Kind != yaml.MappingNode {
				x.refuse(m, "<< braucht eine Zuordnung")
				continue
			}
			for i := 0; i+1 < len(cc.Content); i += 2 {
				if k := cc.Content[i]; !have[k.Value] {
					have[k.Value] = true
					out.Content = append(out.Content, k, cc.Content[i+1])
				}
			}
		}
	}
	return nil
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

// each calls f for the pairs of a mapping. A missing or empty node has none.
func each(n *yaml.Node, f func(k, v *yaml.Node)) {
	if n == nil || n.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		f(n.Content[i], n.Content[i+1])
	}
}

// drop removes the pairs whose key f matches.
func drop(n *yaml.Node, f func(key string) bool) {
	if n == nil || n.Kind != yaml.MappingNode {
		return
	}
	var kept []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		if !f(n.Content[i].Value) {
			kept = append(kept, n.Content[i], n.Content[i+1])
		}
	}
	n.Content = kept
}

func isExtra(key string) bool { return strings.HasPrefix(key, "x-") }

// guard checks a project before docker-compose sees any of it. It returns the
// tree that may be written, which is not the author's text: the text could
// mean something else to the YAML parser of Compose.
func guard(p Project) (*yaml.Node, error) {
	issues := append(guardSecrets(p.Secrets), guardEnv(p.Env)...)
	dec := yaml.NewDecoder(strings.NewReader(p.Compose))
	var doc, more yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, &GuardError{Issues: append(issues, yamlIssue(err))}
	}
	if err := dec.Decode(&more); err == nil {
		return nil, &GuardError{Issues: append(issues, Issue{Severity: "error", Line: more.Line,
			Message: "die Compose-Datei darf nur ein YAML-Dokument enthalten (kein weiteres nach ---)"})}
	} else if err.Error() != "EOF" {
		return nil, &GuardError{Issues: append(issues, yamlIssue(err))}
	}
	x := &expander{}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, &GuardError{Issues: append(issues, Issue{Severity: "error", Message: "die Compose-Datei ist leer"})}
	}
	root, err := x.copy(doc.Content[0], 0)
	if err != nil {
		return nil, &GuardError{Issues: append(issues, Issue{Severity: "error", Message: err.Error()})}
	}
	if root.Kind != yaml.MappingNode {
		return nil, &GuardError{Issues: append(issues, Issue{Severity: "error", Message: "die Compose-Datei hat keine Dienste (services)"})}
	}
	issues = append(issues, x.issues...)
	bad := func(service string, n *yaml.Node, msg string) {
		issues = append(issues, Issue{Severity: "error", Message: msg, Service: service, Line: n.Line})
	}
	drop(root, isExtra)
	each(root, func(k, v *yaml.Node) {
		if !topKeys[k.Value] {
			bad("", k, reason(k.Value))
		} else if k.Value != "version" && k.Value != "name" && v.Kind != yaml.MappingNode && v.ShortTag() != "!!null" {
			bad("", k, k.Value+" muss eine Zuordnung sein")
		}
	})
	each(get(root, "services"), func(name, svc *yaml.Node) {
		if svc.Kind != yaml.MappingNode {
			bad(name.Value, name, "der Dienst ist leer")
			return
		}
		drop(svc, isExtra)
		each(svc, func(k, v *yaml.Node) {
			switch {
			case k.Value == "extends":
				each(v, func(ek, _ *yaml.Node) {
					if ek.Value != "service" {
						bad(name.Value, ek, reason("extends."+ek.Value))
					}
				})
			case serviceKeys[k.Value], hostKeys[k.Value] && p.Guard != GuardCloud:
			case hostKeys[k.Value]:
				bad(name.Value, k, k.Value+" gibt es in der CON10ER Cloud nicht")
			default:
				bad(name.Value, k, reason(k.Value))
			}
		})
	})
	for _, kind := range []string{"configs", "secrets"} {
		each(get(root, kind), func(name, def *yaml.Node) {
			if def.Kind != yaml.MappingNode {
				bad("", name, kind+"."+name.Value+" ist leer")
				return
			}
			drop(def, isExtra)
			each(def, func(k, _ *yaml.Node) {
				if !fileKeys[k.Value] {
					bad("", k, kind+"."+name.Value+": "+reason(k.Value))
				}
			})
		})
	}
	if expandedSize(root, p.Env, p.Secrets) > maxExpanded {
		issues = append(issues, Issue{Severity: "error", Message: errExpanded})
	}
	if len(issues) > 0 {
		// A customer reads everything at once, not one problem per try.
		if p.Guard == GuardCloud {
			issues = append(issues, plainProblems(root)...)
		}
		return nil, &GuardError{Issues: issues}
	}
	return root, nil
}

func yamlIssue(err error) Issue {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	is := Issue{Severity: "error", Message: "die Compose-Datei ist kein gültiges YAML: " + msg}
	if m := lineRe.FindStringSubmatch(msg); m != nil {
		_, _ = fmt.Sscan(m[1], &is.Line)
	}
	if msg == "EOF" {
		is.Message = "die Compose-Datei ist leer"
	}
	return is
}
