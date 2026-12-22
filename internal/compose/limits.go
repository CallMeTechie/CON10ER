package compose

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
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
	guardedMemory        = 1 << 30   // hard limit of a process
	configMemory         = 512 << 20 // of "config"
	guardedSoftMemory    = "GOMEMLIMIT=512MiB"
	configSoftMemory     = "GOMEMLIMIT=256MiB"
)

// commandQueue limits how many commands run at a time, of all owners together
// and of one. A free place goes to the owner with the fewest running commands,
// so that nobody waits behind a pile of somebody else.
type commandQueue struct {
	total, each int
	memory      uint64
	soft        string

	mu      sync.Mutex
	running map[string]int
	sum     int
	waiting []*waiter
}

type waiter struct {
	owner string
	ready chan struct{}
}

// queues returns the queues for "config" and for other commands. All commands
// together, at their hard limits, may take about two thirds of the memory.
func (r *Runner) queues() (reads, runs *commandQueue) {
	r.once.Do(func() {
		mem := serverMemory()
		n := func(share uint64) int { return int(min(max(share, 4), 32)) } //nolint:gosec // 4 to 32
		r.reads = &commandQueue{total: n(mem / 8 / configMemory), each: maxOwnerReads, memory: configMemory, soft: configSoftMemory}
		r.runs = &commandQueue{total: n(mem / 2 / guardedMemory), each: maxOwnerRuns, memory: guardedMemory, soft: guardedSoftMemory}
		for _, q := range []*commandQueue{r.reads, r.runs} {
			q.each = min(q.each, q.total/2)
		}
	})
	return r.reads, r.runs
}

// take waits for a place. The returned function gives it back.
func (q *commandQueue) take(ctx context.Context, owner string) (func(), error) {
	w := &waiter{owner: owner, ready: make(chan struct{})}
	q.mu.Lock()
	if q.running == nil {
		q.running = map[string]int{}
	}
	q.waiting = append(q.waiting, w)
	q.next()
	q.mu.Unlock()
	done := func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.sum--
		if q.running[owner]--; q.running[owner] == 0 {
			delete(q.running, owner)
		}
		q.next()
	}
	select {
	case <-w.ready:
		return done, nil
	case <-ctx.Done():
	}
	q.mu.Lock()
	i := slices.Index(q.waiting, w)
	if i >= 0 {
		q.waiting = slices.Delete(q.waiting, i, i+1)
	}
	q.mu.Unlock()
	if i < 0 { // its turn came at the same moment
		done()
	}
	return nil, fmt.Errorf("zu viele Vorgänge gleichzeitig: %w", ctx.Err())
}

// next lets waiting commands start. The caller has the lock.
func (q *commandQueue) next() {
	for q.sum < q.total {
		best := -1
		for i, w := range q.waiting {
			if n := q.running[w.owner]; n < q.each && (best < 0 || n < q.running[q.waiting[best].owner]) {
				best = i
			}
		}
		if best < 0 {
			return
		}
		w := q.waiting[best]
		q.waiting = slices.Delete(q.waiting, best, best+1)
		q.running[w.owner]++
		q.sum++
		close(w.ready)
	}
}

// start runs a command of a project with the limits of its author. The time
// in the queue does not count towards timeout (0 = that of ctx).
func (r *Runner) start(ctx context.Context, p Project, q *commandQueue, timeout time.Duration, build func(context.Context) *exec.Cmd) error {
	guarded := r.guardOf(p) != GuardOff
	if guarded {
		done, err := q.take(ctx, p.Owner)
		if err != nil {
			return err
		}
		defer done()
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	run := func() error {
		cmd := build(ctx)
		if !guarded {
			return cmd.Run()
		}
		cmd.Env = append(cmd.Env, q.soft)
		if err := cmd.Start(); err != nil {
			return err
		}
		if err := limitMemory(cmd.Process.Pid, q.memory); err != nil && !errors.Is(err, errGone) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return fmt.Errorf("limit of docker-compose: %w", err)
		}
		return cmd.Wait()
	}
	err := run()
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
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
	var out, errs cappedBuffer
	if r.guardOf(p) != GuardOff {
		out.max, errs.max = maxConfigOutput, maxConfigOutput
		// Nor does anybody wait forever for a place.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*configTimeout)
		defer cancel()
	}
	reads, _ := r.queues()
	err = r.start(ctx, p, reads, configTimeout, func(ctx context.Context) *exec.Cmd {
		cmd := r.command(ctx, "", p, dir, append(args, "config", "--format", "json"))
		cmd.Stdout, cmd.Stderr = &out, &errs
		return cmd
	})
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return nil, "", err
	}
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	stderr = errs.String()
	if err != nil && out.max > 0 && strings.Contains(stderr, "fatal error: ") { // of the Go runtime, with pages of stacks
		stderr = "docker-compose hat für diese Datei zu viel Speicher gebraucht"
	}
	return out.Bytes(), stderr, err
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
