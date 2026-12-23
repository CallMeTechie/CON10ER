package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestScanAssessments(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e", Name: "e", Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateScanRun(ctx, ScanRun{ID: "s", EnvironmentID: "e", ImageRef: "nginx", Scanner: "grype", Status: ScanSucceeded, StartedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateModuleRun(ctx, ModuleRun{ID: "m", TenantID: DefaultTenantID, EnvironmentID: "e", Module: "host", TargetKind: "host", TargetID: "e", Status: ScanSucceeded, StartedAt: now}); err != nil {
			t.Fatal(err)
		}
		stale := func(n time.Time) time.Time { return n.Add(-3 * time.Minute) }
		for _, tg := range []AssessmentTarget{{ScanRunID: "s"}, {ModuleRunID: "m"}} {
			if _, err := db.GetScanAssessment(ctx, tg, "de"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("empty: %v", err)
			}
			// Many ask at once, one gets it.
			var won atomic.Int32
			var mu sync.Mutex
			var a ScanAssessment
			var wg sync.WaitGroup
			for range 12 {
				wg.Go(func() {
					got, ok, err := db.ClaimScanAssessment(ctx, tg, "de", "vic", now, stale(now), nil)
					if err != nil {
						t.Error(err)
					}
					if ok {
						won.Add(1)
						mu.Lock()
						a = got
						mu.Unlock()
					}
				})
			}
			wg.Wait()
			if won.Load() != 1 || a.Status != AssessmentRunning || a.Target != tg {
				t.Fatalf("%d claims, %+v", won.Load(), a)
			}
			if _, ok, _ := db.ClaimScanAssessment(ctx, tg, "en", "vic", now, stale(now), nil); !ok {
				t.Error("another language is another assessment")
			}
			other := tg
			other.Exceptions = "abc"
			if x, ok, err := db.ClaimScanAssessment(ctx, other, "de", "vic", now, stale(now), nil); !ok || err != nil || x.Target != other {
				t.Errorf("another state of the exceptions is another assessment: %v %+v %v", ok, x, err)
			}
			// Lost by a restart: taken over, the late answer changes nothing.
			later := now.Add(4 * time.Minute)
			b, ok, err := db.ClaimScanAssessment(ctx, tg, "de", "otto", later, stale(later), nil)
			if err != nil || !ok || b.CreatedBy != "otto" {
				t.Fatalf("take over: %v %+v %v", ok, b, err)
			}
			a.Status, a.Verdict, a.FinishedAt = AssessmentDone, "now", &later
			if err := db.FinishScanAssessment(ctx, a); err != nil {
				t.Fatal(err)
			}
			b.Status, b.Verdict, b.Answer, b.Facts, b.FinishedAt = AssessmentDone, "none", `{"verdict":"none"}`, `{}`, &later
			if err := db.FinishScanAssessment(ctx, b); err != nil {
				t.Fatal(err)
			}
			if got, err := db.GetScanAssessment(ctx, tg, "de"); err != nil || got.Verdict != "none" || got.CreatedBy != "otto" || got.FinishedAt == nil {
				t.Fatalf("%+v %v", got, err)
			}
			// Done: only on request, and not right away.
			if _, ok, _ := db.ClaimScanAssessment(ctx, tg, "de", "x", later, stale(later), nil); ok {
				t.Error("done must not be claimed again")
			}
			if _, ok, _ := db.ClaimScanAssessment(ctx, tg, "de", "x", later, stale(later), &now); ok {
				t.Error("too early")
			}
			after := later.Add(time.Minute)
			if _, ok, _ := db.ClaimScanAssessment(ctx, tg, "de", "x", after, stale(after), &after); !ok {
				t.Error("refresh")
			}
		}
		if m, err := db.ScanAssessmentsDone(ctx, []string{"s", "other"}, "de"); err != nil || len(m) != 0 {
			t.Errorf("running is not done: %v %v", m, err)
		}
		if err := db.DeleteScanRun(ctx, "s"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetScanAssessment(ctx, AssessmentTarget{ScanRunID: "s"}, "de"); !errors.Is(err, ErrNotFound) {
			t.Errorf("must go with the scan: %v", err)
		}
	})
}
