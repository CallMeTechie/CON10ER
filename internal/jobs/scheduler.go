package jobs

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/callmetechie/con10er/internal/schedule"
	"github.com/callmetechie/con10er/internal/store"
)

// DefaultTick is the longest the scheduler sleeps between looks at the
// schedules table.
const DefaultTick = 15 * time.Second

// NextRun returns the next run of s strictly after after, including the
// schedule's jitter (keyed by its ID, so it is stable across restarts).
// It returns nil if the expression never fires again.
func NextRun(s store.Schedule, after time.Time) (*time.Time, error) {
	sc, err := schedule.Parse(s.Cron, s.Timezone)
	if err != nil {
		return nil, err
	}
	if s.JitterSeconds > 0 {
		sc = sc.WithJitter(time.Duration(s.JitterSeconds)*time.Second, s.ID)
	}
	n := sc.Next(after)
	if n.IsZero() {
		return nil, nil
	}
	n = n.UTC()
	return &n, nil
}

// Scheduler enqueues jobs for due schedules.
//
// A schedule that was due while the server was down runs once at the next
// look (no catch-up of every missed run); its next run is computed from the
// current time. A schedule whose previous job is still queued or running is
// skipped for that turn.
type Scheduler struct {
	DB     *store.DB
	Runner *Runner
	Logger *slog.Logger
	Now    func() time.Time
	Tick   time.Duration
	// Spec turns a due schedule into a job; nil enqueues the schedule's type,
	// environment and target as is with actor "scheduler".
	Spec func(ctx context.Context, s store.Schedule) (Spec, error)
	// OnFire is called after a job was enqueued (err nil) or could not be
	// (err set), e.g. for the audit log.
	OnFire func(ctx context.Context, s store.Schedule, j store.Job, err error)

	wake chan struct{}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Scheduler) log() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.New(slog.DiscardHandler)
}

// Wake makes the scheduler look at the schedules now (after a change).
func (s *Scheduler) Wake() {
	if s.wake == nil {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run looks for due schedules until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	if s.wake == nil {
		s.wake = make(chan struct{}, 1)
	}
	tick := s.Tick
	if tick <= 0 {
		tick = DefaultTick
	}
	for {
		s.RunOnce(ctx)
		wait := tick
		if next, err := s.DB.NextScheduleAt(ctx); err == nil && next != nil {
			if d := next.Sub(s.now()); d < wait {
				wait = max(d, time.Second)
			}
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// RunOnce enqueues the jobs of all due schedules and returns how many it
// enqueued.
func (s *Scheduler) RunOnce(ctx context.Context) int {
	now := s.now()
	due, err := s.DB.ListDueSchedules(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			s.log().ErrorContext(ctx, "list due schedules", "error", err)
		}
		return 0
	}
	fired := 0
	for _, sc := range due {
		next, err := NextRun(sc, now)
		if err != nil {
			// Validated on save; an invalid stored expression stops firing.
			s.log().ErrorContext(ctx, "invalid schedule", "schedule", sc.ID, "error", err)
			_ = s.DB.SetScheduleNext(ctx, sc.ID, nil)
			continue
		}
		if active, err := s.DB.ActiveJobForSchedule(ctx, sc.ID); err == nil && active != "" {
			s.log().InfoContext(ctx, "schedule skipped, previous job still active", "schedule", sc.ID, "job", active)
			_ = s.DB.MarkScheduleRun(ctx, sc.ID, now, "", next)
			continue
		}
		spec := Spec{Type: sc.JobType, EnvironmentID: sc.EnvironmentID, Target: json.RawMessage(sc.Target), ScheduleID: sc.ID,
			CreatedBy: "scheduler", ActorType: "system"}
		if s.Spec != nil {
			spec, err = s.Spec(ctx, sc)
		}
		var j store.Job
		if err == nil {
			spec.ScheduleID = sc.ID
			j, err = s.Runner.Enqueue(ctx, spec)
		}
		if merr := s.DB.MarkScheduleRun(ctx, sc.ID, now, j.ID, next); merr != nil {
			s.log().ErrorContext(ctx, "mark schedule run", "schedule", sc.ID, "error", merr)
		}
		if s.OnFire != nil {
			s.OnFire(ctx, sc, j, err)
		}
		if err != nil {
			s.log().WarnContext(ctx, "schedule could not enqueue its job", "schedule", sc.ID, "error", err)
			continue
		}
		fired++
	}
	return fired
}
