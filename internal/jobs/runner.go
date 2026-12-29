// Package jobs runs background work from the persistent job queue and
// enqueues jobs from cron schedules.
//
// A job type is registered once with Register: a name, a Handler and
// options (timeout, attempts, backoff, lock). Jobs are rows in the jobs
// table; every attempt gets a job_runs row with its own log. The Runner
// claims due jobs one at a time (a single dispatcher, so claims never race
// inside one server process) and runs them on a fixed number of workers.
// Jobs that share a lock key never run at the same time, so two jobs on the
// same stack or host resource are serialised while unrelated work runs in
// parallel.
//
// Failed attempts are retried with exponential backoff until MaxAttempts is
// reached, unless the handler returns a Permanent error. Every attempt runs
// with the type's timeout; Cancel stops a queued job at once and cancels
// the context of a running one. After a restart, Recover marks jobs that were
// running as failed (they are not retried: the work may be half done).
//
// The package does not know about Docker or the API: the server registers
// handlers for its job types, and later milestones add theirs (e.g. backups)
// the same way.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/store"
)

// Defaults of job types and the runner.
const (
	DefaultTimeout      = 30 * time.Minute
	DefaultBackoff      = 30 * time.Second
	DefaultMaxBackoff   = 30 * time.Minute
	DefaultWorkers      = 4
	DefaultPollInterval = 5 * time.Second
	// MaxLog is the size of the log kept per attempt; older output is cut.
	MaxLog = 256 << 10
)

// Errors of the runner.
var (
	ErrUnknownType   = errors.New("unknown job type")
	ErrNotFound      = errors.New("job not found")
	ErrNotCancelable = errors.New("job already finished")
)

// Handler does the work of one attempt. The returned result is stored as
// JSON with the job (nil for none). ctx ends at the type's timeout, when the
// job is cancelled or when the server shuts down.
type Handler func(ctx context.Context, r *Run) (any, error)

// Type describes a job type.
type Type struct {
	Name    string
	Handler Handler
	// Timeout bounds one attempt (default DefaultTimeout).
	Timeout time.Duration
	// MaxAttempts is the default number of attempts (default 1: no retry).
	MaxAttempts int
	// Backoff is the delay before the second attempt; it doubles with every
	// further attempt up to the runner's MaxBackoff (default DefaultBackoff).
	Backoff time.Duration
	// Lock derives the lock key of a job whose Spec has none ("" = no lock).
	Lock func(envID string, target json.RawMessage) string
}

// permanent marks errors that must not be retried.
type permanent struct{ err error }

func (p permanent) Error() string { return p.err.Error() }
func (p permanent) Unwrap() error { return p.err }

// Permanent wraps err so that the job fails without further attempts.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanent{err}
}

type laterError struct {
	error
	after time.Duration
}

func (e laterError) Unwrap() error { return e.error }

// Later wraps err so that the job runs again after a while, however many
// attempts it had: what it needs is on its way.
func Later(err error, after time.Duration) error { return laterError{err, after} }

// IsPermanent reports whether err was wrapped with Permanent.
func IsPermanent(err error) bool {
	var p permanent
	return errors.As(err, &p)
}

// Spec describes a job to enqueue.
type Spec struct {
	Type          string
	EnvironmentID string
	Target        any // marshalled to JSON; json.RawMessage is stored as is
	LockKey       string
	MaxAttempts   int       // 0: the type's default
	RunAfter      time.Time // zero: now
	ScheduleID    string
	CreatedBy     string
	ActorType     string // user, token, service, system
}

// Options configure a Runner.
type Options struct {
	DB     *store.DB
	Logger *slog.Logger
	// Workers is the number of jobs that run at the same time (default 4).
	Workers int
	// PollInterval is how often the queue is checked without a wake-up
	// (default 5 s); enqueuing through the runner wakes it at once.
	PollInterval time.Duration
	// MaxBackoff caps the retry delay (default 30 min).
	MaxBackoff time.Duration
	Now        func() time.Time
	// OnFinish is called once a job reached its final state (not after an
	// attempt that is retried). It runs on the worker goroutine.
	OnFinish func(ctx context.Context, j store.Job)
}

// Runner executes queued jobs.
type Runner struct {
	o     Options
	types map[string]Type

	mu      sync.Mutex
	active  map[string]*active // by job ID
	locks   map[string]bool
	wg      sync.WaitGroup
	wake    chan struct{}
	slots   chan struct{}
	baseCtx context.Context
}

type active struct {
	cancel    context.CancelFunc
	cancelled bool
	log       *logBuffer
}

// New creates a runner. Register the job types before calling Run.
func New(o Options) *Runner {
	if o.Workers <= 0 {
		o.Workers = DefaultWorkers
	}
	if o.PollInterval <= 0 {
		o.PollInterval = DefaultPollInterval
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = DefaultMaxBackoff
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	return &Runner{o: o, types: map[string]Type{}, active: map[string]*active{}, locks: map[string]bool{},
		wake: make(chan struct{}, 1), slots: make(chan struct{}, o.Workers), baseCtx: context.Background()}
}

// Register adds a job type. It panics on an empty or duplicate name or a
// missing handler: registration is a programming decision, not input.
func (r *Runner) Register(t Type) {
	if t.Name == "" || t.Handler == nil {
		panic("jobs: type needs a name and a handler")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.types[t.Name]; dup {
		panic("jobs: type registered twice: " + t.Name)
	}
	if t.Timeout <= 0 {
		t.Timeout = DefaultTimeout
	}
	if t.MaxAttempts <= 0 {
		t.MaxAttempts = 1
	}
	if t.Backoff <= 0 {
		t.Backoff = DefaultBackoff
	}
	r.types[t.Name] = t
}

// Type returns a registered type.
func (r *Runner) Type(name string) (Type, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.types[name]
	return t, ok
}

// Types returns the names of the registered types, sorted.
func (r *Runner) Types() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.types))
	for n := range r.types {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Enqueue stores a new job and wakes the dispatcher.
func (r *Runner) Enqueue(ctx context.Context, s Spec) (store.Job, error) {
	t, ok := r.Type(s.Type)
	if !ok {
		return store.Job{}, fmt.Errorf("%w: %s", ErrUnknownType, s.Type)
	}
	var target json.RawMessage
	switch v := s.Target.(type) {
	case nil:
		target = json.RawMessage("{}")
	case json.RawMessage:
		target = v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return store.Job{}, fmt.Errorf("job target: %w", err)
		}
		target = b
	}
	if len(target) == 0 || string(target) == "null" {
		target = json.RawMessage("{}")
	}
	now := r.o.Now().UTC()
	j := store.Job{ID: uuid.NewString(), Type: s.Type, EnvironmentID: s.EnvironmentID, Target: string(target), Status: store.JobQueued,
		MaxAttempts: s.MaxAttempts, RunAfter: s.RunAfter, LockKey: s.LockKey, ScheduleID: s.ScheduleID, CreatedBy: s.CreatedBy,
		ActorType: s.ActorType, CreatedAt: now}
	if j.MaxAttempts <= 0 {
		j.MaxAttempts = t.MaxAttempts
	}
	if j.RunAfter.IsZero() {
		j.RunAfter = now
	}
	if j.LockKey == "" && t.Lock != nil {
		j.LockKey = t.Lock(s.EnvironmentID, target)
	}
	if j.CreatedBy == "" {
		j.CreatedBy = "system"
	}
	if j.ActorType == "" {
		j.ActorType = "system"
	}
	if err := r.o.DB.CreateJob(ctx, j); err != nil {
		return store.Job{}, err
	}
	// Read the stored job before waking the workers: the caller gets the
	// queued job, not whatever state a worker has moved it to meanwhile.
	created, err := r.o.DB.GetJob(ctx, j.ID)
	r.Wake()
	return created, err
}

// Wake makes the dispatcher look at the queue now.
func (r *Runner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Cancel stops a job: a queued job is cancelled at once, a running job's
// context is cancelled and it ends as cancelled when its handler returns.
func (r *Runner) Cancel(ctx context.Context, id string) (store.Job, error) {
	j, err := r.o.DB.GetJob(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return j, ErrNotFound
	}
	if err != nil {
		return j, err
	}
	switch j.Status {
	case store.JobQueued:
		ok, err := r.o.DB.CancelQueuedJob(ctx, id, r.o.Now())
		if err != nil {
			return j, err
		}
		if ok {
			j, err = r.o.DB.GetJob(ctx, id)
			if err == nil && r.o.OnFinish != nil {
				r.o.OnFinish(ctx, j)
			}
			return j, err
		}
		// Claimed in the meantime: cancel the running attempt.
	case store.JobRunning:
	default:
		return j, ErrNotCancelable
	}
	if err := r.o.DB.RequestJobCancel(ctx, id); err != nil {
		return j, err
	}
	r.mu.Lock()
	if a := r.active[id]; a != nil {
		a.cancelled = true
		a.cancel()
	}
	r.mu.Unlock()
	return r.o.DB.GetJob(ctx, id)
}

// LiveLog returns the log of the running attempt of a job.
func (r *Runner) LiveLog(id string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.active[id]
	if a == nil {
		return "", false
	}
	return a.log.String(), true
}

// Running reports whether a job runs in this process.
func (r *Runner) Running(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active[id] != nil
}

// Recover marks jobs that were running when the server stopped as failed.
func (r *Runner) Recover(ctx context.Context) (int64, error) {
	return r.o.DB.FailRunningJobs(ctx, r.o.Now())
}

// Run dispatches jobs until ctx ends, then cancels running jobs and waits
// for their handlers to return.
func (r *Runner) Run(ctx context.Context) {
	r.mu.Lock()
	r.baseCtx = ctx
	r.mu.Unlock()
	defer r.Wait()
	for {
		r.Dispatch(ctx)
		wait := r.o.PollInterval
		if next, err := r.o.DB.NextQueuedJobAt(ctx); err == nil && next != nil {
			if d := next.Sub(r.o.Now()); d < wait {
				wait = max(d, 50*time.Millisecond)
			}
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-r.wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// Wait blocks until all running jobs have finished.
func (r *Runner) Wait() { r.wg.Wait() }

// Dispatch starts due jobs while workers are free and returns how many it
// started. Run calls it; tests call it directly.
func (r *Runner) Dispatch(ctx context.Context) int {
	started := 0
	for ctx.Err() == nil {
		select {
		case r.slots <- struct{}{}:
		default:
			return started
		}
		r.mu.Lock()
		busy := make(map[string]bool, len(r.locks))
		for k := range r.locks {
			busy[k] = true
		}
		types := make([]string, 0, len(r.types))
		for n := range r.types {
			types = append(types, n)
		}
		r.mu.Unlock()
		j, ok, err := r.o.DB.ClaimJob(ctx, r.o.Now(), types, busy)
		if err != nil || !ok {
			<-r.slots
			if err != nil && ctx.Err() == nil {
				r.o.Logger.ErrorContext(ctx, "claim job", "error", err)
			}
			return started
		}
		r.start(j)
		started++
	}
	return started
}

func (r *Runner) start(j store.Job) {
	t, _ := r.Type(j.Type)
	r.mu.Lock()
	base := r.baseCtx
	jctx, cancel := context.WithTimeout(base, t.Timeout)
	a := &active{cancel: cancel, log: &logBuffer{limit: MaxLog}, cancelled: j.CancelRequested}
	r.active[j.ID] = a
	if j.LockKey != "" {
		r.locks[j.LockKey] = true
	}
	r.mu.Unlock()
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer func() { <-r.slots; r.Wake() }()
		defer cancel()
		r.execute(base, jctx, t, j, a)
		r.mu.Lock()
		delete(r.active, j.ID)
		if j.LockKey != "" {
			delete(r.locks, j.LockKey)
		}
		r.mu.Unlock()
	}()
}

func (r *Runner) execute(base, ctx context.Context, t Type, j store.Job, a *active) {
	run := &Run{Job: j, Attempt: j.Attempts, log: a.log}
	var (
		res any
		err error
	)
	// A cancel may have arrived between claiming and registering the job.
	if fresh, gerr := r.o.DB.GetJob(ctx, j.ID); gerr == nil && fresh.CancelRequested {
		r.mu.Lock()
		a.cancelled = true
		r.mu.Unlock()
	}
	r.mu.Lock()
	pre := a.cancelled
	r.mu.Unlock()
	if pre {
		err = context.Canceled
	} else {
		res, err = safeCall(ctx, t.Handler, run)
	}
	r.mu.Lock()
	cancelled := a.cancelled
	r.mu.Unlock()

	now := r.o.Now()
	runStatus, final := store.JobSucceeded, true
	msg := ""
	switch {
	case err == nil:
	case cancelled:
		runStatus, msg = store.JobCancelled, "abgebrochen"
	case base.Err() != nil:
		runStatus, msg = store.JobFailed, "Server wird beendet"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		runStatus, msg = store.JobFailed, fmt.Sprintf("Zeitlimit überschritten (%s)", t.Timeout)
		final = j.Attempts >= j.MaxAttempts
	default:
		runStatus, msg = store.JobFailed, err.Error()
		final = IsPermanent(err) || j.Attempts >= j.MaxAttempts
	}
	var later laterError
	if runStatus == store.JobFailed && errors.As(err, &later) {
		final = false
	}
	if msg != "" {
		run.Logf("Fehler: %s", msg)
	}
	msg = run.redact(truncate(msg, 2000))
	// Record even if the server is shutting down.
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if derr := r.o.DB.FinishJobRun(dctx, j.ID, j.Attempts, runStatus, run.LogString(), msg, now); derr != nil {
		r.o.Logger.ErrorContext(dctx, "finish job run", "job", j.ID, "error", derr)
	}
	if !final {
		delay := backoff(t.Backoff, r.o.MaxBackoff, j.Attempts)
		if later.error != nil {
			delay = later.after
		}
		if derr := r.o.DB.RequeueJob(dctx, j.ID, now.Add(delay), msg); derr != nil {
			r.o.Logger.ErrorContext(dctx, "requeue job", "job", j.ID, "error", derr)
		}
		r.o.Logger.InfoContext(dctx, "job attempt failed, retrying", "job", j.ID, "type", j.Type, "attempt", j.Attempts,
			"retryIn", delay, "error", msg)
		return
	}
	result := ""
	if err == nil && res != nil {
		if b, merr := json.Marshal(res); merr == nil {
			result = string(b)
		}
	}
	if derr := r.o.DB.CompleteJob(dctx, j.ID, runStatus, result, msg, now); derr != nil {
		r.o.Logger.ErrorContext(dctx, "complete job", "job", j.ID, "error", derr)
	}
	if r.o.OnFinish != nil {
		if fj, gerr := r.o.DB.GetJob(dctx, j.ID); gerr == nil {
			r.o.OnFinish(dctx, fj)
		}
	}
}

// safeCall turns a panicking handler into a failed attempt.
func safeCall(ctx context.Context, h Handler, run *Run) (res any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = Permanent(fmt.Errorf("interner Fehler: %v", p))
		}
	}()
	return h(ctx, run)
}

// backoff returns base·2^(attempt-1), capped at limit.
func backoff(base, limit time.Duration, attempt int) time.Duration {
	d := base
	for i := 1; i < attempt && d < limit; i++ {
		d *= 2
	}
	return min(d, limit)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Run is the context of one attempt.
type Run struct {
	Job     store.Job
	Attempt int

	log *logBuffer
}

// Target decodes the job target into v.
func (r *Run) Target(v any) error {
	if err := json.Unmarshal([]byte(r.Job.Target), v); err != nil {
		return Permanent(fmt.Errorf("ungültiges Job-Ziel: %w", err))
	}
	return nil
}

// Log is the writer for the attempt's log (capped, redacted when stored).
func (r *Run) Log() io.Writer { return r.log }

// Logf appends a line to the log.
func (r *Run) Logf(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	_, _ = r.log.Write([]byte(s))
}

// Redact removes values (tokens, passwords) from the stored log and error.
func (r *Run) Redact(values ...string) {
	r.log.mu.Lock()
	defer r.log.mu.Unlock()
	for _, v := range values {
		if len(v) >= 4 && !slices.Contains(r.log.secrets, v) {
			r.log.secrets = append(r.log.secrets, v)
		}
	}
}

// LogString returns the redacted log.
func (r *Run) LogString() string { return r.log.String() }

func (r *Run) redact(s string) string { return r.log.redact(s) }

// logBuffer keeps the last limit bytes written to it.
type logBuffer struct {
	mu      sync.Mutex
	limit   int
	buf     []byte
	cut     bool
	secrets []string
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.limit {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.limit:]...)
		b.cut = true
	}
	return len(p), nil
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := string(b.buf)
	if b.cut {
		s = "[… gekürzt]\n" + s
	}
	return b.redactLocked(s)
}

func (b *logBuffer) redact(s string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.redactLocked(s)
}

func (b *logBuffer) redactLocked(s string) string {
	for _, v := range b.secrets {
		s = strings.ReplaceAll(s, v, "********")
	}
	return s
}
