package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/restic"
)

// Hook defaults.
const (
	// DefaultExecTimeout limits an exec hook without its own timeout.
	DefaultExecTimeout = 5 * time.Minute
	// DefaultStopTimeout is how long a container gets to stop.
	DefaultStopTimeout = 60 * time.Second
	// afterPhaseTimeout bounds the after hooks and restarts as a whole when
	// the job itself was cancelled.
	afterPhaseTimeout = 15 * time.Minute
	// maxHookOutput is how much output of an exec hook is logged.
	maxHookOutput = 4 << 10
)

// ContainerOps is what hooks do with containers. DockerOps implements it.
type ContainerOps interface {
	// Running reports whether a container is running.
	Running(ctx context.Context, container string) (bool, error)
	// Stop stops a container, waiting up to timeout before killing it.
	Stop(ctx context.Context, container string, timeout time.Duration) error
	// Start starts a container.
	Start(ctx context.Context, container string) error
	// Exec runs cmd in a running container and returns its exit code and
	// (truncated) output.
	Exec(ctx context.Context, container string, cmd []string) (int, string, error)
}

// Logf receives progress messages.
type Logf func(format string, args ...any)

// HookError says which hook failed.
type HookError struct {
	Hook restic.Hook
	Err  error
}

func (e *HookError) Error() string {
	return fmt.Sprintf("%s-Hook %s auf %s: %v", e.Hook.When, e.Hook.Kind, e.Hook.Container, e.Err)
}

func (e *HookError) Unwrap() error { return e.Err }

// WithHooks runs the before hooks in order, then fn, then the after hooks.
//
// If a before hook fails, the remaining before hooks and fn are skipped.
// The after phase always runs, also when a before hook or fn failed or ctx
// was cancelled: every after hook is attempted (a failing one does not stop
// the others), and afterwards every container that a before hook stopped
// and that is not running again is started. The returned error joins the
// first failure of the before phase or fn with all errors of the after
// phase.
func WithHooks(ctx context.Context, ops ContainerOps, hooks []restic.Hook, logf Logf, fn func(ctx context.Context) error) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	var stopped []string
	var mainErr error
	for _, h := range hooks {
		if h.When != restic.HookBefore {
			continue
		}
		if err := runHook(ctx, ops, h, logf, &stopped); err != nil {
			mainErr = &HookError{Hook: h, Err: err}
			logf("Vorher-Hook fehlgeschlagen – Sicherung wird übersprungen: %v", err)
			break
		}
	}
	if mainErr == nil {
		mainErr = fn(ctx)
	}

	actx := ctx
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		actx, cancel = context.WithTimeout(context.WithoutCancel(ctx), afterPhaseTimeout)
		defer cancel()
	}
	errs := []error{mainErr}
	for _, h := range hooks {
		if h.When != restic.HookAfter {
			continue
		}
		if err := runHook(actx, ops, h, logf, nil); err != nil {
			logf("Nachher-Hook fehlgeschlagen: %v", err)
			errs = append(errs, &HookError{Hook: h, Err: err})
		}
	}
	for _, name := range stopped {
		running, err := ops.Running(actx, name)
		if err == nil && running {
			continue
		}
		logf("Starte gestoppten Container %s wieder", name)
		if err := ops.Start(actx, name); err != nil {
			logf("Container %s konnte nicht gestartet werden: %v", name, err)
			errs = append(errs, fmt.Errorf("container %s wieder starten: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// runHook executes one hook. Containers stopped by a before hook are added
// to stopped (only if they were running).
func runHook(ctx context.Context, ops ContainerOps, h restic.Hook, logf Logf, stopped *[]string) error {
	if err := h.Validate(); err != nil {
		return err
	}
	switch h.Kind {
	case restic.HookStop:
		running, err := ops.Running(ctx, h.Container)
		if err != nil {
			return err
		}
		if !running {
			logf("Container %s läuft nicht – nichts zu stoppen", h.Container)
			return nil
		}
		timeout := h.Timeout
		if timeout <= 0 {
			timeout = DefaultStopTimeout
		}
		logf("Stoppe Container %s", h.Container)
		if err := ops.Stop(ctx, h.Container, timeout); err != nil {
			return err
		}
		if stopped != nil {
			*stopped = append(*stopped, h.Container)
		}
		return nil
	case restic.HookStart:
		logf("Starte Container %s", h.Container)
		return ops.Start(ctx, h.Container)
	case restic.HookExec:
		timeout := h.Timeout
		if timeout <= 0 {
			timeout = DefaultExecTimeout
		}
		ectx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		logf("Führe in %s aus: %s", h.Container, strings.Join(h.Command, " "))
		code, out, err := ops.Exec(ectx, h.Container, h.Command)
		if out = strings.TrimSpace(out); out != "" {
			logf("%s", out)
		}
		if err != nil {
			if ectx.Err() != nil && ctx.Err() == nil {
				return fmt.Errorf("zeitlimit von %s überschritten", timeout)
			}
			return err
		}
		if code != 0 {
			return fmt.Errorf("exit-code %d", code)
		}
		return nil
	}
	return fmt.Errorf("unbekannte Hook-Art %q", h.Kind)
}

// DockerOps implements ContainerOps with the Docker client.
type DockerOps struct {
	Client *client.Client
}

var _ ContainerOps = DockerOps{}

// Running implements ContainerOps.
func (d DockerOps) Running(ctx context.Context, name string) (bool, error) {
	res, err := d.Client.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if err != nil {
		return false, err
	}
	return res.Container.State != nil && res.Container.State.Running, nil
}

// Stop implements ContainerOps.
func (d DockerOps) Stop(ctx context.Context, name string, timeout time.Duration) error {
	secs := int(timeout / time.Second)
	_, err := d.Client.ContainerStop(ctx, name, client.ContainerStopOptions{Timeout: &secs})
	return err
}

// Start implements ContainerOps.
func (d DockerOps) Start(ctx context.Context, name string) error {
	_, err := d.Client.ContainerStart(ctx, name, client.ContainerStartOptions{})
	return err
}

// Exec implements ContainerOps.
func (d DockerOps) Exec(ctx context.Context, name string, cmd []string) (int, string, error) {
	ex, err := d.Client.ExecCreate(ctx, name, client.ExecCreateOptions{Cmd: cmd, AttachStdout: true, AttachStderr: true})
	if err != nil {
		return -1, "", err
	}
	att, err := d.Client.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{})
	if err != nil {
		return -1, "", err
	}
	defer att.Close()
	stop := context.AfterFunc(ctx, att.Close)
	defer stop()
	out := &tail{limit: maxHookOutput}
	if _, err := docker.StdCopy(out, out, att.Reader); err != nil && ctx.Err() == nil && !errors.Is(err, io.EOF) {
		return -1, out.String(), err
	}
	if ctx.Err() != nil {
		return -1, out.String(), ctx.Err()
	}
	for range 50 {
		insp, err := d.Client.ExecInspect(ctx, ex.ID, client.ExecInspectOptions{})
		if err != nil {
			return -1, out.String(), err
		}
		if !insp.Running {
			return insp.ExitCode, out.String(), nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return -1, out.String(), errors.New("exec did not finish")
}

// tail keeps the last limit bytes written to it.
type tail struct {
	limit int
	buf   []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.limit {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.limit:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.buf) }
