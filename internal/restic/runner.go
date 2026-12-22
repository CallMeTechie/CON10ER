package restic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// stderrTail is how much of restic's stderr is kept for error messages.
const stderrTail = 64 << 10

// Runner executes restic commands. The zero value runs "restic" from PATH
// with restic's default cache and no timeout.
type Runner struct {
	// Binary is the restic executable for the default LocalExecutor;
	// "restic" when empty.
	Binary string
	// Executor runs restic; nil means a LocalExecutor for Binary.
	Executor Executor
	// CacheDir is passed as --cache-dir when set (a path as the executor
	// sees it, e.g. inside a container).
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
	stdin      io.Reader
}

func (r *Runner) executor() Executor {
	if r.Executor != nil {
		return r.Executor
	}
	return &LocalExecutor{Binary: r.Binary}
}

// run executes restic and maps its exit status to errors.
func (r *Runner) run(ctx context.Context, c call) error {
	red := NewRedactor()
	var env []string
	if c.repo != nil {
		if err := c.repo.Validate(); err != nil {
			return fmt.Errorf("restic %s: invalid repository: %w", c.op, err)
		}
		red = c.repo.Redactor()
		env = c.repo.Env()
	}
	if r.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}
	args := append([]string{c.op}, c.args...)
	if c.repo != nil {
		if cmd := c.repo.SFTPCommand(); cmd != "" {
			args = append([]string{"--option=sftp.command=" + cmd}, args...)
		}
	}
	if r.CacheDir != "" {
		args = append([]string{"--cache-dir=" + r.CacheDir}, args...)
	}
	stderr := &lineWriter{fn: c.stderrLine}
	pr, pw := io.Pipe()
	parsed := make(chan error, 1)
	go func() {
		var err error
		if c.stdout != nil {
			err = c.stdout(pr)
		}
		_, _ = io.Copy(io.Discard, pr)
		parsed <- err
	}()
	code, execErr := r.executor().Execute(ctx, Command{Args: args, Env: env, Stdin: c.stdin, Stdout: pw, Stderr: stderr})
	_ = pw.Close()
	parseErr := <-parsed
	stderr.flush()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("restic %s: %w: %w", c.op, ErrInterrupted, ctxErr)
	}
	if execErr != nil {
		if errors.Is(execErr, ErrNotFound) {
			return execErr
		}
		return fmt.Errorf("restic %s: %s", c.op, red.Redact(execErr.Error()))
	}
	if code != 0 {
		e := &ExitError{Op: c.op, Code: code, Message: red.Redact(exitMessage(stderr.String())), HostKeyChanged: hostKeyChanged(stderr.String())}
		for _, d := range fileErrors(stderr.String()) {
			e.Details = append(e.Details, red.Redact(d))
		}
		return e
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
