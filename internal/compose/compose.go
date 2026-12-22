// Package compose runs the Docker Compose CLI for stacks.
//
// The server keeps stack files in its database. For every command it writes
// them into a private temporary directory, runs docker-compose against the
// target host (local socket or the per-host socket of an agent tunnel) and
// removes the directory again. Secrets never touch the disk: they are passed
// as environment variables of the compose process and used through ${NAME}.
package compose

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/callmetechie/con10er/internal/cloudview"
)

// Project is what a command needs.
type Project struct {
	Name    string
	Compose string
	Env     string
	Secrets map[string]string
	// DockerConfig is written as config.json of the private DOCKER_CONFIG
	// directory of the command (registry logins for pulls); it is removed
	// with the project directory.
	DockerConfig []byte
	// Guard is how far the author of the file is trusted.
	Guard Guard
	// Prefix is what the names on a shared host begin with (GuardCloud). The
	// output of commands shows the names without it.
	Prefix string
	// MaxContainers is the limit per stack, 0 = the default. It does not
	// apply with GuardOff.
	MaxContainers int
	// Owner is whose commands count together, see limits.go.
	Owner string
}

// Runner executes docker-compose.
type Runner struct {
	// Binary is the docker-compose executable.
	Binary string
	// WorkDir holds temporary project directories (must be private).
	WorkDir string
	// HostDir is the directory on the target host that relative paths in
	// Compose files resolve to: <HostDir>/<stack name>.
	HostDir string
	// Timeout bounds one command.
	Timeout time.Duration
	// Guarded is set on a server with CON10ER Cloud: projects are guarded
	// unless they say otherwise.
	Guarded bool

	once        sync.Once
	reads, runs *commandQueue
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ValidName reports whether n is usable as Compose project name.
func ValidName(n string) bool { return nameRe.MatchString(n) }

var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// ValidSecretName reports whether n can be used as variable name.
func ValidSecretName(n string) bool { return envNameRe.MatchString(n) }

// Find locates a docker-compose binary.
func Find(configured string) (string, error) {
	cands := []string{configured, "docker-compose", "/usr/local/bin/docker-compose",
		"/usr/libexec/docker/cli-plugins/docker-compose", "/usr/local/lib/docker/cli-plugins/docker-compose"}
	for _, c := range cands {
		if c == "" {
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", errors.New("docker-compose not found (set CON10ER_COMPOSE_BINARY)")
}

// prepare writes the files of a project. forHost is for commands that act on
// the host: on a shared one they get the names with the prefix.
func (r *Runner) prepare(p Project, forHost bool) (dir string, args []string, err error) {
	if !ValidName(p.Name) {
		return "", nil, fmt.Errorf("invalid project name %q", p.Name)
	}
	if p, err = r.guarded(p, forHost); err != nil {
		return "", nil, err
	}
	stackDir := r.stackDir(p.Name)
	allowed := stackDir
	if p.Guard != GuardOff {
		allowed = "" // customers have no files on the server
	}
	if err := CheckServerAccess(p.Compose, allowed); err != nil {
		return "", nil, err
	}
	if err := checkSecretNames(p); err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(r.WorkDir, 0o700); err != nil {
		return "", nil, err
	}
	dir, err = os.MkdirTemp(r.WorkDir, p.Name+"-")
	if err != nil {
		return "", nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(p.Compose), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(p.Env), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	if len(p.DockerConfig) > 0 {
		if err := os.Mkdir(filepath.Join(dir, ".docker"), 0o700); err != nil {
			_ = os.RemoveAll(dir)
			return "", nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, ".docker", "config.json"), p.DockerConfig, 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return "", nil, err
		}
	}
	args = []string{"--ansi", "never", "--progress", "plain", "-p", p.Name,
		"-f", filepath.Join(dir, "compose.yaml"), "--env-file", filepath.Join(dir, ".env"),
		"--project-directory", stackDir}
	return dir, args, nil
}

// stackDir is the directory relative paths of a stack resolve to.
func (r *Runner) stackDir(name string) string {
	hostDir := r.HostDir
	if hostDir == "" {
		hostDir = "/opt/con10er/stacks"
	}
	return path.Join(hostDir, name)
}

// guarded returns the project that docker-compose may see.
func (r *Runner) guarded(p Project, forHost bool) (Project, error) {
	p.Guard = r.guardOf(p)
	if p.Guard == GuardOff {
		return p, nil
	}
	root, err := guard(p)
	if err != nil {
		return p, err
	}
	if p.Guard == GuardCloud && forHost {
		if p.Prefix == "" {
			return p, errors.New("project for a shared host without a prefix")
		}
		rewrite(root, p.Prefix)
		p.Name = p.Prefix + p.Name
	}
	raw, err := yaml.Marshal(root)
	if err != nil {
		return p, err
	}
	p.Compose = string(raw)
	return p, nil
}

func (r *Runner) guardOf(p Project) Guard {
	switch {
	case p.Guard != GuardUnset:
		return p.Guard
	case r.Guarded:
		return GuardServer
	}
	return GuardOff
}

func (r *Runner) command(ctx context.Context, dockerHost string, p Project, dir string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.Binary, args...) //nolint:gosec // fixed binary, argument list
	cmd.Dir = dir
	env := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + dir,
		"DOCKER_CONFIG=" + filepath.Join(dir, ".docker"),
		"COMPOSE_ANSI=never",
	}
	if r.guardOf(p) != GuardOff {
		// Nothing but what is listed here steers docker-compose. The secrets
		// come first: the last value of a name counts.
		if dockerHost == "" {
			dockerHost = "unix:///nonexistent/docker.sock"
		}
	}
	if dockerHost != "" {
		env = append(env, "DOCKER_HOST="+dockerHost)
	}
	fixed := env
	env = nil
	if r.guardOf(p) == GuardOff {
		env, fixed = fixed, nil
	}
	names := make([]string, 0, len(p.Secrets))
	for k := range p.Secrets {
		if !ReservedEnv(k) {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	for _, k := range names {
		env = append(env, k+"="+p.Secrets[k])
	}
	cmd.Env = append(env, fixed...)
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// Run executes a compose subcommand (e.g. "up", "-d") against dockerHost and
// streams combined output to out.
func (r *Runner) Run(ctx context.Context, dockerHost string, p Project, out io.Writer, sub ...string) error {
	dir, args, err := r.prepare(p, true)
	if err != nil {
		return err
	}
	defer removeDir(dir)
	if r.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}
	if slices.Contains(sub, "up") {
		if err := r.checkScale(ctx, p); err != nil {
			return err
		}
	}
	scrub := cloudview.NewScrubber(out)
	if p.Prefix != "" {
		out = scrub // nor does the output tell about the host
	}
	strip := cloudview.NewStripper(out, p.Prefix)
	w := &redactor{w: strip, secrets: p.Secrets}
	_, runs := r.queues()
	err = r.start(ctx, p, runs, 0, func(ctx context.Context) *exec.Cmd {
		cmd := r.command(ctx, dockerHost, p, dir, append(args, sub...))
		cmd.Stdout, cmd.Stderr = w, w
		return cmd
	})
	_ = strip.Flush()
	_ = scrub.Flush()
	if ctx.Err() != nil {
		return fmt.Errorf("compose timed out or was cancelled: %w", ctx.Err())
	}
	return err
}

func removeDir(dir string) { _ = os.RemoveAll(dir) }

// redactor replaces secret values in output.
type redactor struct {
	w       io.Writer
	secrets map[string]string
}

func (r *redactor) Write(b []byte) (int, error) {
	s := string(b)
	for _, v := range r.secrets {
		if len(v) >= 4 {
			s = strings.ReplaceAll(s, v, "********")
		}
	}
	if _, err := io.WriteString(r.w, s); err != nil {
		return 0, err
	}
	return len(b), nil
}

// Issue is a validation finding.
type Issue struct {
	Severity string // error | warning
	Message  string
	Service  string
	Line     int
	// key is the service setting the finding is about (to find its line).
	key string
}

// Validation is the result of Validate.
type Validation struct {
	Valid            bool
	Issues           []Issue
	Services         []string
	MissingVariables []string
}

var (
	missingVarRe = regexp.MustCompile(`\\?"([A-Za-z_][A-Za-z0-9_]*)\\?" variable is not set`)
	lineRe       = regexp.MustCompile(`line (\d+)`)
)

// Validate runs "compose config" and checks the result for risky settings.
func (r *Runner) Validate(ctx context.Context, p Project) (Validation, error) {
	dir, args, err := r.prepare(p, false)
	if ge := (*GuardError)(nil); errors.As(err, &ge) {
		return Validation{Issues: ge.Issues}, nil
	}
	if blocked := (*BlockedError)(nil); errors.As(err, &blocked) {
		v := Validation{}
		for _, b := range blocked.Found {
			v.Issues = append(v.Issues, Issue{Severity: "error", Message: b.Message, Service: b.Service, Line: b.Line})
		}
		return v, nil
	}
	if err != nil {
		return Validation{}, err
	}
	defer removeDir(dir)
	stdout, stderr, runErr := r.config(ctx, p, dir, args)
	if errors.Is(runErr, context.DeadlineExceeded) || errors.Is(runErr, context.Canceled) {
		return Validation{}, runErr
	}
	v := Validation{Valid: runErr == nil}
	seen := map[string]bool{}
	for _, m := range missingVarRe.FindAllStringSubmatch(stderr, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			v.MissingVariables = append(v.MissingVariables, m[1])
			v.Issues = append(v.Issues, Issue{Severity: "warning", Message: "Variable " + m[1] + " ist nicht gesetzt (leerer Wert)"})
		}
	}
	if runErr != nil {
		msg := strings.TrimSpace(stderr)
		var lines []string
		for _, l := range strings.Split(msg, "\n") {
			if l = strings.TrimSpace(l); l != "" && !missingVarRe.MatchString(l) {
				lines = append(lines, l)
			}
		}
		if len(lines) == 0 {
			lines = []string{runErr.Error()}
		}
		for _, l := range lines {
			l = strings.ReplaceAll(l, filepath.Join(dir, "compose.yaml"), "compose.yaml")
			l = strings.ReplaceAll(l, dir+string(os.PathSeparator), "")
			is := Issue{Severity: "error", Message: l}
			// The guard writes the file anew: its lines are not the author's.
			if m := lineRe.FindStringSubmatch(l); m != nil && r.guardOf(p) == GuardOff {
				is.Line, _ = strconv.Atoi(m[1])
			}
			v.Issues = append(v.Issues, is)
		}
		return v, nil
	}
	var cfg struct {
		Services map[string]service `json:"services"`
	}
	if err := json.Unmarshal(stdout, &cfg); err != nil {
		return v, fmt.Errorf("compose config output: %w", err)
	}
	for name := range cfg.Services {
		v.Services = append(v.Services, name)
	}
	sort.Strings(v.Services)
	for _, name := range v.Services {
		if r.guardOf(p) == GuardCloud {
			break // the host is out of reach, see cloudProblems
		}
		for _, is := range cfg.Services[name].risks() {
			is.Service = name
			is.Line = keyLine(p.Compose, name, is.key)
			v.Issues = append(v.Issues, is)
		}
	}
	msg, err := tooMany(stdout, r.containerLimit(p))
	if err != nil {
		return v, err
	}
	if msg != "" {
		v.Valid = false
		v.Issues = append(v.Issues, Issue{Severity: "error", Message: msg})
	}
	if r.guardOf(p) == GuardCloud {
		list, err := cloudProblems(stdout)
		if err != nil {
			return v, err
		}
		for _, is := range list {
			if is.Service != "" {
				is.Line = keyLine(p.Compose, is.Service, is.key)
			}
			v.Valid = v.Valid && is.Severity != "error"
			v.Issues = append(v.Issues, is)
		}
	}
	return v, nil
}

type service struct {
	Privileged  bool     `json:"privileged"`
	NetworkMode string   `json:"network_mode"`
	Pid         string   `json:"pid"`
	CapAdd      []string `json:"cap_add"`
	Volumes     []struct {
		Type   string `json:"type"`
		Source string `json:"source"`
	} `json:"volumes"`
	Ports []struct {
		HostIP    string `json:"host_ip"`
		Published string `json:"published"`
	} `json:"ports"`
}

func (s service) risks() []Issue {
	var out []Issue
	warn := func(key, m string) { out = append(out, Issue{Severity: "warning", Message: m, key: key}) }
	if s.Privileged {
		warn("privileged", "privileged: true gibt dem Container vollen Zugriff auf den Host")
	}
	if s.NetworkMode == "host" {
		warn("network_mode", "network_mode: host umgeht die Netzwerk-Isolation")
	}
	if s.Pid == "host" {
		warn("pid", "pid: host macht alle Prozesse des Hosts sichtbar")
	}
	for _, c := range s.CapAdd {
		if c = strings.ToUpper(c); c == "ALL" || c == "SYS_ADMIN" || c == "CAP_SYS_ADMIN" {
			warn("cap_add", "cap_add: "+c+" entspricht nahezu privileged")
		}
	}
	for _, v := range s.Volumes {
		if v.Type == "bind" && (strings.HasSuffix(v.Source, "/docker.sock") || v.Source == "/") {
			warn("volumes", "Bind-Mount "+v.Source+" gibt dem Container Kontrolle über den Host")
		}
	}
	for _, p := range s.Ports {
		if p.Published != "" && (p.HostIP == "" || p.HostIP == "0.0.0.0" || p.HostIP == "::") {
			warn("ports", "Port "+p.Published+" ist auf allen Schnittstellen veröffentlicht (Bind-Adresse angeben, z. B. 127.0.0.1:"+p.Published+")")
		}
	}
	return out
}

// serviceLine finds the line of "  <name>:" below "services:" (best effort).
func serviceLine(src, name string) int {
	inServices := false
	for i, l := range strings.Split(src, "\n") {
		t := strings.TrimRight(l, " \r")
		if t == "services:" {
			inServices = true
			continue
		}
		if inServices && len(t) > 0 && t[0] != ' ' && t[0] != '#' {
			inServices = false
		}
		if inServices && strings.TrimSpace(t) == name+":" && strings.HasPrefix(t, " ") {
			return i + 1
		}
	}
	return 0
}

// keyLine finds the line of setting key inside the block of service name, or
// the line of the service itself (best effort).
func keyLine(src, name, key string) int {
	start := serviceLine(src, name)
	if start == 0 || key == "" {
		return start
	}
	lines := strings.Split(src, "\n")
	indent := func(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }
	own := indent(lines[start-1])
	for i := start; i < len(lines); i++ {
		t := strings.TrimRight(lines[i], " \r")
		trimmed := strings.TrimSpace(t)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if indent(t) <= own {
			break
		}
		if strings.HasPrefix(trimmed, key+":") {
			return i + 1
		}
	}
	return start
}
