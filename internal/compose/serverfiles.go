package compose

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// docker-compose and docker stack deploy run on the CON10ER server, not on
// the target host. Some keys of a Compose file make them read local files or
// start local programs. Whoever may edit a stack must not get at the files of
// the server that way, so every file is checked before the first call.

// Blocked is a setting that is refused because it reaches for the server.
type Blocked struct {
	Service string // "" = top level
	Line    int
	Message string
}

// BlockedError reports what CheckServerAccess found.
type BlockedError struct{ Found []Blocked }

func (e *BlockedError) Error() string {
	msgs := make([]string, 0, len(e.Found))
	for _, b := range e.Found {
		m := b.Message
		if b.Service != "" {
			m = b.Service + ": " + m
		}
		msgs = append(msgs, m)
	}
	return strings.Join(msgs, "; ")
}

// maxYAMLNodes bounds the walk over aliases that refer to aliases.
const maxYAMLNodes = 200_000

type fileCheck struct {
	// stackDir is the only directory local paths may point into ("" = none).
	stackDir string
	found    []Blocked
	service  string
	visited  int
}

// CheckServerAccess refuses settings of a Compose file that make the compose
// command read files of the server or start programs there. stackDir is the
// directory of the stack; "" allows no local file at all (Swarm).
func CheckServerAccess(src, stackDir string) error {
	c := &fileCheck{stackDir: stackDir}
	dec := yaml.NewDecoder(bytes.NewReader([]byte(src)))
	for { // compose merges all documents of a file
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			b := Blocked{Message: strings.TrimPrefix(err.Error(), "yaml: ")}
			if m := lineRe.FindStringSubmatch(b.Message); m != nil {
				b.Line, _ = strconv.Atoi(m[1])
			}
			return &BlockedError{Found: []Blocked{b}}
		}
		c.document(&doc)
	}
	if c.visited > maxYAMLNodes {
		c.block(nil, "Die Datei ist zu verschachtelt")
	}
	if len(c.found) > 0 {
		return &BlockedError{Found: c.found}
	}
	return nil
}

func (c *fileCheck) block(n *yaml.Node, msg string) {
	b := Blocked{Service: c.service, Message: msg}
	if n != nil {
		b.Line = n.Line
	}
	c.found = append(c.found, b)
}

func (c *fileCheck) document(doc *yaml.Node) {
	if c.hasBinary(doc) {
		c.block(doc, "!!binary wird nicht unterstützt")
		return
	}
	for _, root := range doc.Content {
		for _, n := range c.get(root, "include") {
			c.block(n, "include wird nicht unterstützt: Schreibe alles in eine Compose-Datei")
		}
		// Compose mounts these files from the target host; it only reads them
		// itself for builds, and docker stack deploy always does.
		for _, section := range []string{"configs", "secrets"} {
			c.each(root, section, func(_ string, v *yaml.Node) {
				for _, f := range c.get(v, "file") {
					if c.stackDir == "" {
						c.block(f, section+" mit file: ist hier nicht möglich, nutze external: true oder ein Swarm-Objekt")
					} else if c.buildSecrets(root) {
						c.path(section+": file", f)
					}
				}
			})
		}
		for _, section := range []string{"services", "jobs"} {
			c.each(root, section, func(name string, v *yaml.Node) {
				c.service = name
				c.checkService(v)
				c.service = ""
			})
		}
	}
}

// hasBinary reports a !!binary value: it could hide the name of a key.
func (c *fileCheck) hasBinary(n *yaml.Node) bool {
	if n.ShortTag() == "!!binary" {
		return true
	}
	for _, ch := range n.Content {
		if c.hasBinary(ch) {
			return true
		}
	}
	return false
}

func (c *fileCheck) buildSecrets(root *yaml.Node) bool {
	used := false
	c.each(root, "services", func(_ string, v *yaml.Node) {
		for _, b := range c.get(v, "build") {
			used = used || len(c.get(b, "secrets")) > 0
		}
	})
	return used
}

func (c *fileCheck) checkService(s *yaml.Node) {
	for _, n := range c.get(s, "provider") {
		c.block(n, "provider wird nicht unterstützt: Es würde ein Programm auf dem CON10ER-Server starten")
	}
	for _, n := range c.get(s, "extends") {
		for _, f := range c.get(n, "file") {
			c.block(f, "extends mit file: wird nicht unterstützt: Schreibe alles in eine Compose-Datei")
		}
	}
	for _, key := range []string{"env_file", "label_file"} {
		for _, n := range c.get(s, key) {
			c.paths(key, n)
		}
	}
	for _, n := range c.get(s, "security_opt") {
		for _, o := range c.items(n) {
			name, v, ok := strings.Cut(strings.Replace(o.Value, ":", "=", 1), "=")
			if strings.Contains(name, "$") {
				c.block(o, "security_opt: Variablen sind hier nicht möglich")
			} else if v = strings.TrimSpace(v); ok && name == "seccomp" && v != "unconfined" && v != "builtin" {
				c.pathValue("security_opt: seccomp", o, v)
			}
		}
	}
	for _, n := range c.get(s, "build") {
		c.checkBuild(n)
	}
}

func (c *fileCheck) checkBuild(n *yaml.Node) {
	n = c.resolve(n)
	if n.Kind == yaml.ScalarNode {
		c.context("build", n, n.Value)
		return
	}
	for _, v := range c.get(n, "context") {
		c.context("build: context", v, c.resolve(v).Value)
	}
	for _, v := range c.get(n, "dockerfile") {
		c.path("build: dockerfile", v)
	}
	for _, key := range []string{"additional_contexts", "cache_from", "cache_to"} {
		for _, v := range c.get(n, key) {
			v = c.resolve(v)
			if v.Kind == yaml.MappingNode {
				for i := 1; i < len(v.Content); i += 2 {
					c.context("build: "+key, v.Content[i], c.resolve(v.Content[i]).Value)
				}
				continue
			}
			for _, item := range c.items(v) {
				if key != "additional_contexts" {
					if strings.Contains(item.Value, "type=local") || strings.Contains(item.Value, "$") {
						c.block(item, "build: "+key+" darf nur auf eine Registry zeigen")
					}
					continue
				}
				_, val, _ := strings.Cut(item.Value, "=")
				c.context("build: "+key, item, val)
			}
		}
	}
	for _, key := range []string{"ssh", "extends"} {
		for _, v := range c.get(n, key) {
			c.block(v, "build: "+key+" wird nicht unterstützt")
		}
	}
}

var remoteContext = regexp.MustCompile(`^(https?|git|ssh|docker-image)://|^(service|target):|^git@|^github\.com/`)

// context checks a build context: a remote one is fetched by the builder.
func (c *fileCheck) context(what string, n *yaml.Node, v string) {
	if !remoteContext.MatchString(v) {
		c.pathValue(what, n, v)
	}
}

// paths checks a path, a list of paths or a list of {path: …}.
func (c *fileCheck) paths(what string, n *yaml.Node) {
	n = c.resolve(n)
	if n.Kind == yaml.MappingNode {
		for _, p := range c.get(n, "path") {
			c.path(what, p)
		}
		return
	}
	if n.Kind != yaml.SequenceNode {
		c.path(what, n)
		return
	}
	for _, item := range n.Content {
		if c.visited++; c.visited > maxYAMLNodes {
			return
		}
		c.paths(what, item)
	}
}

func (c *fileCheck) path(what string, n *yaml.Node) { c.pathValue(what, n, c.resolve(n).Value) }

func (c *fileCheck) pathValue(what string, n *yaml.Node, p string) {
	switch {
	case p == "":
	case c.stackDir == "":
		c.block(n, what+" ist hier nicht möglich: Trage die Werte direkt im Stack ein")
	case strings.Contains(p, "://"):
		c.block(n, what+": Diese Adresse wird nicht unterstützt")
	case strings.Contains(p, "$"):
		c.block(n, what+": Variablen sind im Pfad nicht möglich")
	case !c.inside(p):
		c.block(n, what+": "+p+" liegt außerhalb des Stack-Verzeichnisses")
	}
}

// inside reports whether a path stays in the directory of the stack, also
// after following symbolic links.
func (c *fileCheck) inside(p string) bool {
	if strings.HasPrefix(p, "~") || strings.ContainsAny(p, "\x00\\") {
		return false
	}
	if !path.IsAbs(p) {
		p = path.Join(c.stackDir, p)
	}
	if !within(c.stackDir, path.Clean(p)) {
		return false
	}
	target, err := filepath.EvalSymlinks(p)
	if err != nil {
		return errors.Is(err, os.ErrNotExist) // compose reports the missing file
	}
	dir, err := filepath.EvalSymlinks(c.stackDir)
	return err == nil && within(dir, target)
}

func within(dir, p string) bool {
	dir = path.Clean(dir)
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

func (c *fileCheck) resolve(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

// items returns the scalars of a list, or n itself.
func (c *fileCheck) items(n *yaml.Node) []*yaml.Node {
	n = c.resolve(n)
	if n.Kind != yaml.SequenceNode {
		return []*yaml.Node{n}
	}
	out := make([]*yaml.Node, 0, len(n.Content))
	for _, i := range n.Content {
		out = append(out, c.resolve(i))
	}
	return out
}

// pairs calls f for each entry of a mapping, those of merge keys (<<)
// included; entries that another one overrides are visited too.
func (c *fileCheck) pairs(n *yaml.Node, f func(k, v *yaml.Node)) {
	if c.visited++; c.visited > maxYAMLNodes {
		return
	}
	n = c.resolve(n)
	if n.Kind == yaml.SequenceNode { // <<: [*a, *b]
		for _, i := range n.Content {
			c.pairs(i, f)
		}
		return
	}
	if n.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := c.resolve(n.Content[i]), n.Content[i+1]
		if k.Value == "<<" {
			c.pairs(v, f)
			continue
		}
		f(k, v)
	}
}

func (c *fileCheck) get(n *yaml.Node, key string) []*yaml.Node {
	var out []*yaml.Node
	if c.resolve(n).Kind != yaml.MappingNode {
		return nil
	}
	c.pairs(n, func(k, v *yaml.Node) {
		if k.Value == key {
			out = append(out, v)
		}
	})
	return out
}

func (c *fileCheck) each(n *yaml.Node, section string, f func(name string, v *yaml.Node)) {
	for _, s := range c.get(n, section) {
		c.pairs(s, func(k, v *yaml.Node) { f(k.Value, v) })
	}
}

// reservedEnv are variables that steer the compose command itself: the Docker
// host it talks to, its configuration, the libraries it loads. Names such as
// DOCKER_PASSWORD are fine.
var reservedEnv = regexp.MustCompile(`^(PATH|HOME|PWD|TMPDIR|DOCKER_(HOST|CONTEXT|CONFIG|TLS|TLS_VERIFY|CERT_PATH|API_VERSION|AUTH_CONFIG|CUSTOM_HEADERS|BUILDKIT|CLI_.*)` +
	`|COMPOSE_.*|BUILDX_.*|BUILDKIT_.*|LD_.*|SSL_CERT_(FILE|DIR)|SSH_AUTH_SOCK)$`)

// ReservedEnv reports whether a variable would steer the command. Secrets
// with such a name never reach the environment of the command.
func ReservedEnv(name string) bool { return reservedEnv.MatchString(name) }

// checkSecretNames refuses a Compose file that uses a secret with a reserved
// name: it would silently get the wrong value.
func checkSecretNames(p Project) error {
	var found []Blocked
	for _, v := range Variables(p.Compose, "", nil) {
		if _, secret := p.Secrets[v.Name]; secret && ReservedEnv(v.Name) {
			found = append(found, Blocked{Line: v.Line,
				Message: "Das Secret " + v.Name + " steuert Docker selbst und lässt sich nicht einsetzen. Gib ihm einen anderen Namen."})
		}
	}
	if len(found) > 0 {
		return &BlockedError{Found: found}
	}
	return nil
}
