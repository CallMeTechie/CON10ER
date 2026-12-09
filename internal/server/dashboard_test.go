package server

import (
	"context"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

func TestHostLoadHistoryAPI(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.HostLoadInterval = -1 })
	admin := e.admin()
	ctx := context.Background()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-edge", Name: "edge", Kind: store.EnvironmentAgent, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	// The sampler records the local host (the agent is not connected).
	if err := e.h.opts.LocalStats.Sample(); err != nil {
		t.Fatal(err)
	}
	if err := e.h.sampleHostLoad(ctx, time.Now().UTC().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	// Older samples of both hosts.
	gib := uint64(1 << 30)
	old := time.Now().UTC().Add(-3 * 24 * time.Hour)
	if err := e.db.AddHostLoadSamples(ctx, []store.HostLoadSample{
		{EnvironmentID: "env-edge", At: old, CPUPercent: 40, MemoryUsed: gib, MemoryTotal: 2 * gib},
		{EnvironmentID: "env-local", At: old, CPUPercent: 20, MemoryUsed: gib, MemoryTotal: 2 * gib},
	}); err != nil {
		t.Fatal(err)
	}

	var day api.HostLoadHistory
	if code := admin.do("GET", "/dashboard/host-load", nil, &day); code != 200 {
		t.Fatalf("24h: %d", code)
	}
	if day.Range != "24h" || day.BucketSeconds != 600 || day.Hosts != 2 || len(day.Points) != 1 || day.Points[0].Hosts != 1 ||
		day.Points[0].MemoryPercent <= 0 {
		t.Fatalf("24h: %+v", day)
	}
	var week api.HostLoadHistory
	if code := admin.do("GET", "/dashboard/host-load?range=7d", nil, &week); code != 200 {
		t.Fatalf("7d: %d", code)
	}
	if week.BucketSeconds != 3600 || len(week.Points) != 2 || week.Points[0].CpuPercent != 30 || week.Points[0].MemoryPercent != 50 ||
		week.Points[0].Hosts != 2 {
		t.Fatalf("7d: %+v", week)
	}
	var edgeOnly api.HostLoadHistory
	if code := admin.do("GET", "/dashboard/host-load?range=30d&environmentId=env-edge", nil, &edgeOnly); code != 200 {
		t.Fatalf("30d: %d", code)
	}
	if edgeOnly.Hosts != 1 || len(edgeOnly.Points) != 1 || edgeOnly.Points[0].CpuPercent != 40 {
		t.Fatalf("30d edge: %+v", edgeOnly)
	}
	if code := admin.do("GET", "/dashboard/host-load?range=1y", nil, nil); code != 400 {
		t.Fatalf("bad range: %d", code)
	}

	// Only hosts the caller may read count.
	e.newRole(admin, "basic")
	alice := e.userWithRole(admin, "alice", "basic")
	var none api.HostLoadHistory
	if code := alice.do("GET", "/dashboard/host-load?range=7d", nil, &none); code != 200 || none.Hosts != 0 || len(none.Points) != 0 {
		t.Fatalf("no bindings: %d %+v", code, none)
	}
	if code := alice.do("GET", "/dashboard/host-load?environmentId=env-edge", nil, nil); code != 403 {
		t.Fatalf("foreign host: %d", code)
	}
	e.bind(admin, api.SubjectTypeUser, alice.me().User.Id, auth.RoleViewer, "env-edge")
	var bound api.HostLoadHistory
	if code := alice.do("GET", "/dashboard/host-load?range=7d", nil, &bound); code != 200 || bound.Hosts != 1 || len(bound.Points) != 1 ||
		bound.Points[0].CpuPercent != 40 {
		t.Fatalf("bound: %d %+v", code, bound)
	}
}

func TestStackGitUpdatesAPI(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.HostLoadInterval = -1 })
	admin := e.admin()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, s := range []store.Stack{
		{ID: "s-new", EnvironmentID: e.envID, Name: "monitoring", CreatedAt: now, CreatedBy: "admin"},
		{ID: "s-current", EnvironmentID: e.envID, Name: "web", CreatedAt: now, CreatedBy: "admin"},
		{ID: "s-plain", EnvironmentID: e.envID, Name: "db", CreatedAt: now, CreatedBy: "admin"},
	} {
		if err := e.db.CreateStack(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"s-new", "s-current"} {
		if err := e.db.PutStackGit(ctx, store.StackGit{StackID: id, RepoURL: "https://example.com/r.git", Ref: "main",
			ComposePath: "compose.yaml", UpdatedAt: now, UpdatedBy: "admin"}, false); err != nil {
			t.Fatal(err)
		}
		if err := e.db.RecordStackGitCheck(ctx, id, store.GitCheck{Commit: "c2", Message: "Neue Version", At: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.db.SetStackGitDeployed(ctx, "s-current", "c2"); err != nil {
		t.Fatal(err)
	}

	var list []api.StackGitUpdate
	if code := admin.do("GET", "/dashboard/stack-updates", nil, &list); code != 200 {
		t.Fatalf("list: %d", code)
	}
	if len(list) != 1 || list[0].StackId != "s-new" || list[0].StackName != "monitoring" || list[0].Commit != "c2" ||
		deref(list[0].Ref) != "main" || deref(list[0].CommitMessage) != "Neue Version" {
		t.Fatalf("list: %+v", list)
	}

	e.newRole(admin, "basic")
	bob := e.userWithRole(admin, "bob", "basic")
	if code := bob.do("GET", "/dashboard/stack-updates", nil, &list); code != 200 || len(list) != 0 {
		t.Fatalf("without stack:read: %d %+v", code, list)
	}
}
