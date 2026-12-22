package restic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
)

// CancelGrace is how long restic gets after SIGINT to release its lock
// before it is killed.
const CancelGrace = 30 * time.Second

// Command is one restic invocation as an Executor receives it.
type Command struct {
	// Args are the arguments after the program name.
	Args []string
	// Env holds the repository variables (RESTIC_REPOSITORY,
	// RESTIC_PASSWORD, backend credentials). Executors must pass them only
	// through the environment, never as arguments or labels.
	Env []string
	// Stdout and Stderr receive restic's output. They are written until
	// Execute returns, never afterwards.
	Stdout io.Writer
	Stderr io.Writer
	// Stdin is what restic reads (backup --stdin); nil for nothing.
	Stdin io.Reader
}

// Executor runs restic somewhere: as a local process (LocalExecutor) or,
// for example, in a container on a Docker host.
type Executor interface {
	// Execute runs restic and returns its exit code. An error means that
	// restic could not be started or did not end normally (killed,
	// interrupted); the exit code is meaningless then. When ctx ends,
	// restic should be interrupted (SIGINT) and given CancelGrace to clean
	// up its locks. A missing program is reported as ErrNotFound.
	Execute(ctx context.Context, cmd Command) (int, error)
}

// passEnv lists the variables of the current process that LocalExecutor
// hands to restic. Everything else, in particular other credentials, is
// left out.
var passEnv = []string{
	"PATH", "HOME", "USER", "LOGNAME", "TMPDIR", "TZ", "LANG", "LC_ALL", "SSH_AUTH_SOCK",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
}

// LocalExecutor runs restic as a child process.
type LocalExecutor struct {
	// Binary is the restic executable; "restic" when empty.
	Binary string
}

func (e *LocalExecutor) binary() string {
	if e.Binary == "" {
		return "restic"
	}
	return e.Binary
}

// Execute implements Executor.
func (e *LocalExecutor) Execute(ctx context.Context, c Command) (int, error) {
	cmd := exec.CommandContext(ctx, e.binary(), c.Args...) //nolint:gosec // arguments are validated, secrets go through the environment
	var env []string
	for _, k := range passEnv {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	cmd.Env = append(env, c.Env...)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = CancelGrace
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return -1, fmt.Errorf("%w: %s", ErrNotFound, e.binary())
		}
		return -1, err
	}
	err := cmd.Wait()
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() >= 0 {
		return ee.ExitCode(), nil
	}
	return -1, err
}
