package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/store"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func testDB(t *testing.T) *store.DB {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, config.DriverSQLite, filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(ctx, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	return db
}

func newRunner(t *testing.T, workers int) (*Runner, *store.DB, *clock) {
	t.Helper()
	db := testDB(t)
	c := &clock{t: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)}
	r := New(Options{DB: db, Workers: workers, Now: c.Now})
	return r, db, c
}

func waitStatus(t *testing.T, db *store.DB, id, status string) store.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, err := db.GetJob(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == status {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s: status %s, want %s (error %q)", id, j.Status, status, j.Error)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRunSucceedsWithResultAndLog(t *testing.T) {
	r, db, _ := newRunner(t, 2)
	var finished atomic.Int32
	r.o.OnFinish = func(_ context.Context, j store.Job) {
		if j.Status == store.JobSucceeded {
			finished.Add(1)
		}
	}
	r.Register(Type{Name: "echo", Handler: func(_ context.Context, run *Run) (any, error) {
		var tgt struct{ Msg, Token string }
		if err := run.Target(&tgt); err != nil {
			return nil, err
		}
		run.Redact(tgt.Token)
		run.Logf("message %s with %s", tgt.Msg, tgt.Token)
		return map[string]string{"echo": tgt.Msg}, nil
	}})
	ctx := context.Background()
	j, err := r.Enqueue(ctx, Spec{Type: "echo", EnvironmentID: "e1", Target: map[string]string{"msg": "hi", "token": "s3cret-token"},
		CreatedBy: "alice", ActorType: "user"})
	if err != nil || j.Status != store.JobQueued || j.MaxAttempts != 1 || j.CreatedBy != "alice" {
		t.Fatalf("enqueue: %+v %v", j, err)
	}
	if _, err := r.Enqueue(ctx, Spec{Type: "nope"}); !errors.Is(err, ErrUnknownType) {
		t.Fatalf("unknown type: %v", err)
	}
	if n := r.Dispatch(ctx); n != 1 {
		t.Fatalf("dispatched %d", n)
	}
	r.Wait()
	j = waitStatus(t, db, j.ID, store.JobSucceeded)
	if j.Result != `{"echo":"hi"}` || j.FinishedAt == nil || j.Attempts != 1 {
		t.Fatalf("job: %+v", j)
	}
	runs, _ := db.ListJobRuns(ctx, j.ID)
	if len(runs) != 1 || !strings.Contains(runs[0].Log, "message hi with ********") || strings.Contains(runs[0].Log, "s3cret") {
		t.Fatalf("runs: %+v", runs)
	}
	if finished.Load() != 1 {
		t.Fatal("OnFinish not called")
	}
	if _, err := r.Cancel(ctx, j.ID); !errors.Is(err, ErrNotCancelable) {
		t.Fatalf("cancel finished: %v", err)
	}
}

func TestLocksSerialiseJobs(t *testing.T) {
	r, db, _ := newRunner(t, 4)
	release := make(chan struct{})
	var running, peak atomic.Int32
	r.Register(Type{Name: "slow", Handler: func(ctx context.Context, _ *Run) (any, error) {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		defer running.Add(-1)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, nil
	}, Lock: func(env string, _ json.RawMessage) string { return "env:" + env }})
	ctx := context.Background()
	a, _ := r.Enqueue(ctx, Spec{Type: "slow", EnvironmentID: "e1"})
	b, _ := r.Enqueue(ctx, Spec{Type: "slow", EnvironmentID: "e1"})
	c, _ := r.Enqueue(ctx, Spec{Type: "slow", EnvironmentID: "e2"})
	if a.LockKey != "env:e1" {
		t.Fatalf("lock key: %q", a.LockKey)
	}
	if n := r.Dispatch(ctx); n != 2 {
		t.Fatalf("dispatched %d, want 2 (one per lock)", n)
	}
	waitStatus(t, db, a.ID, store.JobRunning)
	waitStatus(t, db, c.ID, store.JobRunning)
	if j, _ := db.GetJob(ctx, b.ID); j.Status != store.JobQueued {
		t.Fatalf("b should wait for the lock: %s", j.Status)
	}
	for deadline := time.Now().Add(5 * time.Second); running.Load() < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("handlers did not start")
		}
	}
	close(release)
	r.Wait()
	if n := r.Dispatch(ctx); n != 1 {
		t.Fatalf("second dispatch %d", n)
	}
	r.Wait()
	waitStatus(t, db, b.ID, store.JobSucceeded)
	if peak.Load() != 2 {
		t.Fatalf("peak concurrency %d", peak.Load())
	}
}

func TestWorkerLimit(t *testing.T) {
	r, _, _ := newRunner(t, 1)
	release := make(chan struct{})
	r.Register(Type{Name: "w", Handler: func(context.Context, *Run) (any, error) { <-release; return nil, nil }})
	ctx := context.Background()
	for range 3 {
		if _, err := r.Enqueue(ctx, Spec{Type: "w"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := r.Dispatch(ctx); n != 1 {
		t.Fatalf("dispatched %d with one worker", n)
	}
	close(release)
	r.Wait()
}

func TestRetriesWithBackoff(t *testing.T) {
	r, db, clk := newRunner(t, 1)
	var calls atomic.Int32
	r.Register(Type{Name: "flaky", MaxAttempts: 3, Backoff: time.Minute, Handler: func(_ context.Context, run *Run) (any, error) {
		n := calls.Add(1)
		run.Logf("attempt %d", run.Attempt)
		if n < 3 {
			return nil, errors.New("temporary")
		}
		return "ok", nil
	}})
	r.Register(Type{Name: "fatal", MaxAttempts: 5, Handler: func(context.Context, *Run) (any, error) {
		return nil, Permanent(errors.New("bad input"))
	}})
	ctx := context.Background()
	j, _ := r.Enqueue(ctx, Spec{Type: "flaky"})
	r.Dispatch(ctx)
	r.Wait()
	got := waitStatus(t, db, j.ID, store.JobQueued)
	if got.Attempts != 1 || got.Error != "temporary" || !got.RunAfter.Equal(clk.Now().Add(time.Minute)) {
		t.Fatalf("after first attempt: %+v", got)
	}
	if n := r.Dispatch(ctx); n != 0 {
		t.Fatal("retry must wait for the backoff")
	}
	clk.Add(time.Minute)
	r.Dispatch(ctx)
	r.Wait()
	got = waitStatus(t, db, j.ID, store.JobQueued)
	if !got.RunAfter.Equal(clk.Now().Add(2 * time.Minute)) {
		t.Fatalf("backoff should double: %v", got.RunAfter.Sub(clk.Now()))
	}
	clk.Add(2 * time.Minute)
	r.Dispatch(ctx)
	r.Wait()
	got = waitStatus(t, db, j.ID, store.JobSucceeded)
	if got.Attempts != 3 || got.Error != "" {
		t.Fatalf("final: %+v", got)
	}
	runs, _ := db.ListJobRuns(ctx, j.ID)
	if len(runs) != 3 || runs[0].Status != store.JobFailed || runs[2].Status != store.JobSucceeded || !strings.Contains(runs[1].Log, "attempt 2") {
		t.Fatalf("runs: %+v", runs)
	}

	f, _ := r.Enqueue(ctx, Spec{Type: "fatal"})
	r.Dispatch(ctx)
	r.Wait()
	if got := waitStatus(t, db, f.ID, store.JobFailed); got.Attempts != 1 || got.Error != "bad input" {
		t.Fatalf("permanent: %+v", got)
	}
	if backoff(time.Minute, 5*time.Minute, 10) != 5*time.Minute {
		t.Fatal("backoff cap")
	}
}

func TestCancel(t *testing.T) {
	r, db, _ := newRunner(t, 1)
	started := make(chan struct{})
	r.Register(Type{Name: "block", Handler: func(ctx context.Context, _ *Run) (any, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	ctx := context.Background()
	running, _ := r.Enqueue(ctx, Spec{Type: "block"})
	queued, _ := r.Enqueue(ctx, Spec{Type: "block"})
	r.Dispatch(ctx)
	<-started
	j, err := r.Cancel(ctx, queued.ID)
	if err != nil || j.Status != store.JobCancelled {
		t.Fatalf("cancel queued: %+v %v", j, err)
	}
	if _, err := r.Cancel(ctx, running.ID); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	got := waitStatus(t, db, running.ID, store.JobCancelled)
	if got.Error != "abgebrochen" {
		t.Fatalf("cancelled: %+v", got)
	}
	if _, err := r.Cancel(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestTimeout(t *testing.T) {
	r, db, _ := newRunner(t, 1)
	r.Register(Type{Name: "hang", Timeout: 50 * time.Millisecond, Handler: func(ctx context.Context, _ *Run) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	ctx := context.Background()
	j, _ := r.Enqueue(ctx, Spec{Type: "hang"})
	r.Dispatch(ctx)
	r.Wait()
	got := waitStatus(t, db, j.ID, store.JobFailed)
	if !strings.Contains(got.Error, "Zeitlimit") {
		t.Fatalf("timeout: %+v", got)
	}
}

func TestPanicAndRecover(t *testing.T) {
	r, db, _ := newRunner(t, 1)
	r.Register(Type{Name: "boom", MaxAttempts: 3, Handler: func(context.Context, *Run) (any, error) { panic("kaputt") }})
	ctx := context.Background()
	j, _ := r.Enqueue(ctx, Spec{Type: "boom"})
	r.Dispatch(ctx)
	r.Wait()
	if got := waitStatus(t, db, j.ID, store.JobFailed); !strings.Contains(got.Error, "kaputt") || got.Attempts != 1 {
		t.Fatalf("panic: %+v", got)
	}

	// A job left running by a crashed server is failed on recovery.
	now := time.Now()
	stale := store.Job{ID: "stale", Type: "boom", Status: store.JobQueued, MaxAttempts: 3, RunAfter: now.Add(-time.Hour),
		CreatedBy: "x", ActorType: "system", CreatedAt: now}
	if err := db.CreateJob(ctx, stale); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.ClaimJob(ctx, now, []string{"boom"}, nil); !ok || err != nil {
		t.Fatalf("claim: %v %v", ok, err)
	}
	n, err := r.Recover(ctx)
	if err != nil || n != 1 {
		t.Fatalf("recover: %d %v", n, err)
	}
	got, _ := db.GetJob(ctx, "stale")
	runs, _ := db.ListJobRuns(ctx, "stale")
	if got.Status != store.JobFailed || len(runs) != 1 || runs[0].Status != store.JobFailed || !strings.Contains(runs[0].Log, "neu gestartet") {
		t.Fatalf("recovered: %+v %+v", got, runs)
	}
}

func TestRunLoopWakesOnEnqueue(t *testing.T) {
	db := testDB(t)
	r := New(Options{DB: db, Workers: 2, PollInterval: time.Hour})
	done := make(chan string, 1)
	r.Register(Type{Name: "x", Handler: func(_ context.Context, run *Run) (any, error) { done <- run.Job.ID; return nil, nil }})
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { r.Run(ctx); close(stopped) }()
	j, err := r.Enqueue(ctx, Spec{Type: "x"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-done:
		if id != j.ID {
			t.Fatal(id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("job did not run")
	}
	cancel()
	<-stopped
}

func TestScheduler(t *testing.T) {
	r, db, clk := newRunner(t, 1)
	r.Register(Type{Name: "tick", Handler: func(context.Context, *Run) (any, error) { return nil, nil }})
	ctx := context.Background()
	now := clk.Now()
	if err := db.CreateEnvironment(ctx, store.Environment{ID: "e1", Name: "local", Kind: store.EnvironmentLocal, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	sc := store.Schedule{ID: "s1", Name: "hourly", JobType: "tick", EnvironmentID: "e1", Target: `{"a":1}`, Cron: "0 * * * *",
		Timezone: "Europe/Berlin", Enabled: true, CreatedBy: "admin", CreatedAt: now, UpdatedAt: now}
	next, err := NextRun(sc, now)
	if err != nil || !next.Equal(time.Date(2026, 3, 1, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("next: %v %v", next, err)
	}
	sc.NextRunAt = next
	if err := db.CreateSchedule(ctx, sc); err != nil {
		t.Fatal(err)
	}
	var fired []store.Job
	s := &Scheduler{DB: db, Runner: r, Now: clk.Now, OnFire: func(_ context.Context, _ store.Schedule, j store.Job, err error) {
		if err != nil {
			t.Error(err)
		}
		fired = append(fired, j)
	}}
	if n := s.RunOnce(ctx); n != 0 {
		t.Fatal("not due yet")
	}
	// The server was down for three hours: one run, not three.
	clk.Add(3*time.Hour + 10*time.Minute)
	if n := s.RunOnce(ctx); n != 1 {
		t.Fatalf("fired %d", n)
	}
	got, _ := db.GetSchedule(ctx, "s1")
	if got.NextRunAt == nil || !got.NextRunAt.Equal(time.Date(2026, 3, 1, 14, 0, 0, 0, time.UTC)) || got.LastJobID != fired[0].ID {
		t.Fatalf("schedule after run: %+v", got)
	}
	if fired[0].ScheduleID != "s1" || fired[0].Target != `{"a":1}` || fired[0].CreatedBy != "scheduler" || fired[0].ActorType != "system" {
		t.Fatalf("job: %+v", fired[0])
	}
	// The previous job is still queued: the next turn is skipped.
	clk.Add(time.Hour)
	if n := s.RunOnce(ctx); n != 0 {
		t.Fatal("must skip while the previous job is active")
	}
	got, _ = db.GetSchedule(ctx, "s1")
	if !got.NextRunAt.Equal(time.Date(2026, 3, 1, 15, 0, 0, 0, time.UTC)) || got.LastJobID != fired[0].ID {
		t.Fatalf("after skip: %+v", got)
	}
	r.Dispatch(ctx)
	r.Wait()
	clk.Add(time.Hour)
	if n := s.RunOnce(ctx); n != 1 {
		t.Fatal("should fire again")
	}
	// Disabled schedules do not fire.
	got, _ = db.GetSchedule(ctx, "s1")
	got.Enabled = false
	_ = db.UpdateSchedule(ctx, got)
	clk.Add(24 * time.Hour)
	if n := s.RunOnce(ctx); n != 0 {
		t.Fatal("disabled schedule fired")
	}
	// Jitter is stable per schedule.
	j1, _ := NextRun(store.Schedule{ID: "a", Cron: "0 3 * * *", JitterSeconds: 600}, now)
	j2, _ := NextRun(store.Schedule{ID: "a", Cron: "0 3 * * *", JitterSeconds: 600}, now)
	if !j1.Equal(*j2) || j1.Before(time.Date(2026, 3, 2, 3, 0, 0, 0, time.UTC)) || !j1.Before(time.Date(2026, 3, 2, 3, 10, 0, 0, time.UTC)) {
		t.Fatalf("jitter: %v %v", j1, j2)
	}
	if _, err := NextRun(store.Schedule{Cron: "bad"}, now); err == nil {
		t.Fatal("invalid cron accepted")
	}
}

// What a job needs is on its way: it waits, however few attempts it has.
func TestLater(t *testing.T) {
	r, db, clk := newRunner(t, 1)
	var there atomic.Bool
	r.Register(Type{Name: "waits", MaxAttempts: 1, Handler: func(context.Context, *Run) (any, error) {
		if !there.Load() {
			return nil, Later(errors.New("on its way"), 7*time.Minute)
		}
		return "ok", nil
	}})
	ctx := context.Background()
	j, _ := r.Enqueue(ctx, Spec{Type: "waits"})
	for range 3 {
		r.Dispatch(ctx)
		r.Wait()
		if got := waitStatus(t, db, j.ID, store.JobQueued); !got.RunAfter.Equal(clk.Now().Add(7*time.Minute)) || got.Error != "on its way" {
			t.Fatalf("waiting: %+v", got)
		}
		clk.Add(7 * time.Minute)
	}
	there.Store(true)
	r.Dispatch(ctx)
	r.Wait()
	waitStatus(t, db, j.ID, store.JobSucceeded)
}
