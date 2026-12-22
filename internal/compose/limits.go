package compose

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Customers of CON10ER Cloud let docker-compose run on the server. These
// limits keep one of them from using it up for the others.
const (
	// maxGuardedContainers is the limit per stack where nothing lower is set,
	// also on hosts of the customers: compose prepares every container in its
	// own memory.
	maxGuardedContainers = 100
	maxOwnerReads        = 4 // "config" commands of one owner at a time
	maxOwnerRuns         = 3 // other commands
	configTimeout        = 30 * time.Second
	maxConfigOutput      = 32 << 20
	guardedMemory        = 2 << 30 // hard limit of a process
	guardedSoftMemory    = "GOMEMLIMIT=1GiB"
)

// ownerSlots limits the commands per owner.
type ownerSlots struct {
	mu sync.Mutex
	m  map[string]chan struct{}
}

func (s *ownerSlots) take(ctx context.Context, owner string, n int) (func(), error) {
	key := fmt.Sprintf("%d/%s", n, owner)
	s.mu.Lock()
	if s.m == nil {
		s.m = map[string]chan struct{}{}
	}
	c := s.m[key]
	if c == nil {
		c = make(chan struct{}, n)
		s.m[key] = c
	}
	s.mu.Unlock()
	select {
	case c <- struct{}{}:
		return func() { <-c }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("zu viele Vorgänge gleichzeitig: %w", ctx.Err())
	}
}

// start runs a command of a project with the limits of its author.
func (r *Runner) start(ctx context.Context, p Project, cmd *exec.Cmd, slots int) error {
	if r.guardOf(p) == GuardOff {
		return cmd.Run()
	}
	done, err := r.owners.take(ctx, p.Owner, slots)
	if err != nil {
		return err
	}
	defer done()
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := limitMemory(cmd.Process.Pid, guardedMemory); err != nil && !errors.Is(err, errGone) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("limit of docker-compose: %w", err)
	}
	return cmd.Wait()
}

// cappedBuffer refuses more than max bytes, which ends the command.
type cappedBuffer struct {
	bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.max > 0 && b.Len()+len(p) > b.max {
		return 0, errors.New("the output is too long")
	}
	return b.Buffer.Write(p)
}

// config returns what "docker compose config" makes of a project in dir.
func (r *Runner) config(ctx context.Context, p Project, dir string, args []string) (stdout []byte, stderr string, err error) {
	ctx, cancel := context.WithTimeout(ctx, configTimeout)
	defer cancel()
	cmd := r.command(ctx, "", p, dir, append(args, "config", "--format", "json"))
	var out, errs cappedBuffer
	if r.guardOf(p) != GuardOff {
		out.max, errs.max = maxConfigOutput, maxConfigOutput
	}
	cmd.Stdout, cmd.Stderr = &out, &errs
	err = r.start(ctx, p, cmd, maxOwnerReads)
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	return out.Bytes(), errs.String(), err
}

// containerLimit is how many containers a stack may have, 0 = any number.
func (r *Runner) containerLimit(p Project) int {
	switch {
	case r.guardOf(p) == GuardOff:
		return 0
	case p.MaxContainers > 0:
		return p.MaxContainers
	}
	return maxGuardedContainers
}

// tooMany checks the number of containers in the output of config.
func tooMany(config []byte, limit int) (string, error) {
	if limit <= 0 {
		return "", nil
	}
	var cfg struct {
		Services map[string]struct {
			Scale  *int64 `json:"scale"`
			Deploy *struct {
				Replicas *int64 `json:"replicas"`
			} `json:"deploy"`
		} `json:"services"`
	}
	if err := json.Unmarshal(config, &cfg); err != nil {
		return "", fmt.Errorf("compose config output: %w", err)
	}
	total := int64(0)
	for _, s := range cfg.Services {
		// Whatever compose goes by: the higher of the two counts.
		n := int64(1)
		if s.Deploy != nil && s.Deploy.Replicas != nil {
			n = *s.Deploy.Replicas
		}
		if s.Scale != nil {
			n = max(*s.Scale, n)
			if s.Deploy == nil || s.Deploy.Replicas == nil {
				n = *s.Scale
			}
		}
		if n < 0 || n > int64(limit) || total+n > int64(limit) { // both are small here
			return fmt.Sprintf("der Stack hat mehr als %d Container, mehr sind je Stack nicht möglich (scale und replicas zählen mit)", limit), nil
		}
		total += n
	}
	return "", nil
}

// checkScale refuses a guarded project with too many containers. It asks
// compose, because the number may come from a variable.
func (r *Runner) checkScale(ctx context.Context, p Project) error {
	limit := r.containerLimit(p)
	if limit == 0 {
		return nil
	}
	dir, args, err := r.prepare(p, false)
	if err != nil {
		return err
	}
	defer removeDir(dir)
	out, stderr, err := r.config(ctx, p, dir, args)
	if err != nil {
		return fmt.Errorf("compose config: %w: %s", err, strings.TrimSpace(stderr))
	}
	msg, err := tooMany(out, limit)
	if err == nil && msg != "" {
		err = &GuardError{Issues: []Issue{{Severity: "error", Message: msg}}}
	}
	return err
}
