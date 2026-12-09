package restic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// stderrTail is how much of restic's stderr is kept for error messages.
const stderrTail = 64 << 10

// cancelGrace is how long restic gets after SIGINT to release its lock.
const cancelGrace = 30 * time.Second

// passEnv lists the variables of the current process handed to restic.
// Everything else, in particular other credentials, is left out.
var passEnv = []string{
	"PATH", "HOME", "USER", "LOGNAME", "TMPDIR", "TZ", "LANG", "LC_ALL", "SSH_AUTH_SOCK",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
}

// Runner executes restic commands. The zero value runs "restic" from PATH
// with restic's default cache and no timeout.
type Runner struct {
	// Binary is the restic executable; "restic" when empty.
	Binary string
	// CacheDir is passed as --cache-dir when set.
	CacheDir string
	// Timeout limits each command; zero means no limit.
	Timeout time.Duration
}

// call describes one restic invocation.
type call struct {
	op     string
	args   []string
	repo   *Repository
	stdout func(io.Reader) error
	// stderrLine is called for each stderr line (unredacted).
	stderrLine func([]byte)
}

func (r *Runner) binary() string {
	if r.Binary == "" {
		return "restic"
	}
	return r.Binary
}

func (r *Runner) env(repo *Repository) []string {
	var env []string
	for _, k := range passEnv {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	if repo != nil {
		env = append(env, repo.Env()...)
	}
	return env
}

// run executes restic and maps its exit status to errors.
func (r *Runner) run(ctx context.Context, c call) error {
	red := NewRedactor()
	if c.repo != nil {
		if err := c.repo.Validate(); err != nil {
			return fmt.Errorf("restic %s: invalid repository: %w", c.op, err)
		}
		red = c.repo.Redactor()
	}
	if r.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}
	args := append([]string{c.op}, c.args...)
	if r.CacheDir != "" {
		args = append([]string{"--cache-dir=" + r.CacheDir}, args...)
	}
	cmd := exec.CommandContext(ctx, r.binary(), args...) //nolint:gosec // arguments are validated, secrets go through the environment
	cmd.Env = r.env(c.repo)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = cancelGrace
	stderr := &lineWriter{fn: c.stderrLine}
	cmd.Stderr = stderr
	var out io.ReadCloser
	if c.stdout != nil {
		var err error
		if out, err = cmd.StdoutPipe(); err != nil {
			return fmt.Errorf("restic %s: %w", c.op, err)
		}
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrNotFound, r.binary())
		}
		return fmt.Errorf("restic %s: %s", c.op, red.Redact(err.Error()))
	}
	var parseErr error
	if out != nil {
		parseErr = c.stdout(out)
		_, _ = io.Copy(io.Discard, out)
	}
	waitErr := cmd.Wait()
	stderr.flush()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("restic %s: %w: %w", c.op, ErrInterrupted, ctxErr)
	}
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) && ee.ExitCode() >= 0 {
			return &ExitError{Op: c.op, Code: ee.ExitCode(), Message: red.Redact(exitMessage(stderr.String()))}
		}
		return fmt.Errorf("restic %s: %s", c.op, red.Redact(waitErr.Error()))
	}
	if parseErr != nil {
		return fmt.Errorf("restic %s: %s", c.op, red.Redact(parseErr.Error()))
	}
	return nil
}

// lineWriter keeps the tail of what is written and calls fn per line.
type lineWriter struct {
	mu      sync.Mutex
	fn      func([]byte)
	partial []byte
	tail    []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tail = append(w.tail, p...)
	if len(w.tail) > stderrTail {
		w.tail = w.tail[len(w.tail)-stderrTail:]
	}
	if w.fn != nil {
		w.partial = append(w.partial, p...)
		for {
			i := bytes.IndexByte(w.partial, '\n')
			if i < 0 {
				break
			}
			if line := bytes.TrimSpace(w.partial[:i]); len(line) > 0 {
				w.fn(line)
			}
			w.partial = w.partial[i+1:]
		}
		if len(w.partial) > maxLine {
			w.partial = w.partial[:0]
		}
	}
	return len(p), nil
}

// flush passes a last line without newline to fn.
func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fn != nil {
		if line := bytes.TrimSpace(w.partial); len(line) > 0 {
			w.fn(line)
		}
	}
	w.partial = nil
}

func (w *lineWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.TrimSpace(string(w.tail))
}
