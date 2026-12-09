package store

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestHostLoadHistory(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		for _, id := range []string{"e1", "e2", "e3"} {
			if err := db.CreateEnvironment(ctx, Environment{ID: id, Name: id, Kind: EnvironmentAgent, CreatedAt: base}); err != nil {
				t.Fatal(err)
			}
		}
		gib := uint64(1 << 30)
		samples := []HostLoadSample{
			// First hour: e1 at 10 and 30 %, e2 at 50 %.
			{EnvironmentID: "e1", At: base, CPUPercent: 10, MemoryUsed: 1 * gib, MemoryTotal: 4 * gib},
			{EnvironmentID: "e1", At: base.Add(30 * time.Minute), CPUPercent: 30, MemoryUsed: 3 * gib, MemoryTotal: 4 * gib},
			{EnvironmentID: "e2", At: base.Add(10 * time.Minute), CPUPercent: 50, MemoryUsed: 4 * gib, MemoryTotal: 8 * gib},
			// Second hour: only e1.
			{EnvironmentID: "e1", At: base.Add(70 * time.Minute), CPUPercent: 80, MemoryUsed: 2 * gib, MemoryTotal: 4 * gib},
			// e3 is not asked for.
			{EnvironmentID: "e3", At: base, CPUPercent: 100, MemoryUsed: 8 * gib, MemoryTotal: 8 * gib},
			// Outside the range.
			{EnvironmentID: "e1", At: base.Add(-time.Minute), CPUPercent: 99, MemoryUsed: 4 * gib, MemoryTotal: 4 * gib},
		}
		if err := db.AddHostLoadSamples(ctx, samples); err != nil {
			t.Fatal(err)
		}
		// The same moment again is ignored.
		if err := db.AddHostLoadSamples(ctx, samples[:1]); err != nil {
			t.Fatal(err)
		}

		pts, err := db.HostLoadHistory(ctx, []string{"e1", "e2"}, base, base.Add(2*time.Hour), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if len(pts) != 2 {
			t.Fatalf("points: %+v", pts)
		}
		near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
		if !pts[0].At.Equal(base) || !near(pts[0].CPUPercent, 30) || !near(pts[0].MemoryPercent, 50) || pts[0].Hosts != 2 {
			t.Fatalf("first bucket: %+v", pts[0])
		}
		if !pts[1].At.Equal(base.Add(time.Hour)) || !near(pts[1].CPUPercent, 80) || !near(pts[1].MemoryPercent, 50) || pts[1].Hosts != 1 {
			t.Fatalf("second bucket: %+v", pts[1])
		}

		if pts, err := db.HostLoadHistory(ctx, nil, base, base.Add(time.Hour), time.Hour); err != nil || len(pts) != 0 {
			t.Fatalf("no hosts: %v %v", pts, err)
		}

		n, err := db.DeleteHostLoadBefore(ctx, base.Add(time.Hour))
		if err != nil || n != 5 {
			t.Fatalf("retention: %d %v", n, err)
		}
		pts, _ = db.HostLoadHistory(ctx, []string{"e1", "e2", "e3"}, base.Add(-time.Hour), base.Add(3*time.Hour), time.Hour)
		if len(pts) != 1 || !near(pts[0].CPUPercent, 80) {
			t.Fatalf("after retention: %+v", pts)
		}

		// Samples go with their host.
		if err := db.DeleteEnvironment(ctx, "e1"); err != nil {
			t.Fatal(err)
		}
		pts, _ = db.HostLoadHistory(ctx, []string{"e1"}, base.Add(-time.Hour), base.Add(3*time.Hour), time.Hour)
		if len(pts) != 0 {
			t.Fatalf("after delete: %+v", pts)
		}
	})
}

func TestListStackGitSources(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "local", Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"s1", "s2"} {
			if err := db.CreateStack(ctx, Stack{ID: id, EnvironmentID: "e1", Name: "web-" + id, CreatedAt: now, CreatedBy: "admin"}); err != nil {
				t.Fatal(err)
			}
		}
		if list, err := db.ListStackGitSources(ctx); err != nil || len(list) != 0 {
			t.Fatalf("%v %v", list, err)
		}
		if err := db.PutStackGit(ctx, StackGit{StackID: "s2", RepoURL: "https://example.com/r.git", ComposePath: "compose.yaml",
			UpdatedAt: now, UpdatedBy: "admin"}, false); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordStackGitCheck(ctx, "s2", GitCheck{Commit: "abc", Message: "msg", At: now}); err != nil {
			t.Fatal(err)
		}
		list, err := db.ListStackGitSources(ctx)
		if err != nil || len(list) != 1 || list[0].StackID != "s2" || list[0].LastCommit != "abc" {
			t.Fatalf("%+v %v", list, err)
		}
	})
}
