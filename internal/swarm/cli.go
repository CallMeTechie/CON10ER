package swarm

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/compose"
)

// CLI runs docker stack deploy and docker stack rm with the docker command
// line client. The CLI converts a compose file into services, networks,
// configs and secrets exactly like on the command line, so stacks deployed
// from CON10ER and from a shell behave the same.
type CLI struct {
	// Binary is the docker executable.
	Binary string
	// WorkDir holds the temporary directories of the commands (private).
	WorkDir string
	// Timeout bounds one command.
	Timeout time.Duration
}

// FindCLI locates the docker command line client.
func FindCLI(configured string) (string, error) {
	for _, c := range []string{configured, "docker", "/usr/local/bin/docker", "/usr/bin/docker"} {
		if c == "" {
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", errors.New("docker CLI not found (set CON10ER_DOCKER_CLI)")
}

var stackNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ValidStackName reports whether n is usable as stack name (lower case
// letters, digits, - and _; the CLI prefixes every object with "<name>_").
func ValidStackName(n string) bool { return stackNameRe.MatchString(n) }

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ParseEnv reads KEY=value lines (comments and blank lines ignored, values
// may be quoted) for ${VAR} substitution in the compose file. bad is the
// number of the first line that is not of this form (0 if all are).
func ParseEnv(text string) (vars map[string]string, bad int) {
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		if !ok || !envKeyRe.MatchString(k) {
			return nil, n
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		out[k] = v
	}
	return out, 0
}

// Deployment is what docker stack deploy needs.
type Deployment struct {
	Name    string
	Compose string
	Env     map[string]string
	Prune   bool
	// DockerConfig is written as config.json of a private DOCKER_CONFIG
	// (registry logins; passed on to the nodes with --with-registry-auth).
	DockerConfig []byte
}

// Deploy runs docker stack deploy against dockerHost and writes its output
// to out.
func (c *CLI) Deploy(ctx context.Context, dockerHost string, d Deployment, out io.Writer) error {
	if !ValidStackName(d.Name) {
		return fmt.Errorf("invalid stack name %q", d.Name)
	}
	if err := compose.CheckServerAccess(d.Compose, ""); err != nil {
		return err
	}
	dir, err := c.workdir(d.Name, d.DockerConfig)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "docker-stack.yml")
	if err := os.WriteFile(file, []byte(d.Compose), 0o600); err != nil {
		return err
	}
	args := []string{"stack", "deploy", "--compose-file", file, "--with-registry-auth", "--detach=true"}
	if d.Prune {
		args = append(args, "--prune")
	}
	args = append(args, d.Name)
	return c.run(ctx, dockerHost, dir, d.Env, out, args...)
}

// Remove runs docker stack rm.
func (c *CLI) Remove(ctx context.Context, dockerHost, name string, out io.Writer) error {
	if !ValidStackName(name) {
		return fmt.Errorf("invalid stack name %q", name)
	}
	dir, err := c.workdir(name, nil)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	return c.run(ctx, dockerHost, dir, nil, out, "stack", "rm", "--detach=true", name)
}

func (c *CLI) workdir(name string, dockerConfig []byte) (string, error) {
	if err := os.MkdirAll(c.WorkDir, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(c.WorkDir, "swarm-"+name+"-")
	if err != nil {
		return "", err
	}
	if err := os.Mkdir(filepath.Join(dir, ".docker"), 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	if len(dockerConfig) > 0 {
		if err := os.WriteFile(filepath.Join(dir, ".docker", "config.json"), dockerConfig, 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

// Command builds the docker command (exported for tests).
func (c *CLI) Command(ctx context.Context, dockerHost, dir string, env map[string]string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Binary, args...) //nolint:gosec // fixed binary, argument list
	cmd.Dir = dir
	vars := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + dir,
		"DOCKER_CONFIG=" + filepath.Join(dir, ".docker"),
		"DOCKER_CLI_HINTS=false",
	}
	if dockerHost != "" {
		vars = append(vars, "DOCKER_HOST="+dockerHost)
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if compose.ReservedEnv(k) {
			continue // the environment of the CLI itself is not the stack's
		}
		vars = append(vars, k+"="+env[k])
	}
	cmd.Env = vars
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

func (c *CLI) run(ctx context.Context, dockerHost, dir string, env map[string]string, out io.Writer, args ...string) error {
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	cmd := c.Command(ctx, dockerHost, dir, env, args...)
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	if ctx.Err() != nil {
		return fmt.Errorf("docker %s timed out or was cancelled: %w", strings.Join(args[:2], " "), ctx.Err())
	}
	return err
}
