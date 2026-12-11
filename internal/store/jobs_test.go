package store

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/callmetechie/con10er/internal/config"
)

func testEnvironment(t *testing.T, db *DB, id string) {
	t.Helper()
	if err := db.CreateEnvironment(context.Background(), Environment{ID: id, Name: id, Kind: EnvironmentLocal,
		DockerHost: "unix:///var/run/docker.sock", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func TestJobQueue(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		testEnvironment(t, db, "e1")
		now := time.Now().UTC().Truncate(time.Microsecond)
		mk := func(id, typ, lock string, after time.Duration) {
			if err := db.CreateJob(ctx, Job{ID: id, Type: typ, EnvironmentID: "e1", Target: `{"a":1}`, Status: JobQueued,
				MaxAttempts: 3, RunAfter: now.Add(after), LockKey: lock, CreatedBy: "alice", ActorType: "user", CreatedAt: now.Add(after)}); err != nil {
				t.Fatal(err)
			}
		}
		mk("j1", "scan", "L", 0)
		mk("j2", "scan", "L", time.Second)
		mk("j3", "prune", "", time.Hour)

		if next, err := db.NextQueuedJobAt(ctx); err != nil || next == nil || !next.Equal(now) {
			t.Fatalf("next: %v %v", next, err)
		}
		if _, ok, err := db.ClaimJob(ctx, now, []string{"other"}, nil); ok || err != nil {
			t.Fatalf("unknown type claimed: %v", err)
		}
		j, ok, err := db.ClaimJob(ctx, now.Add(2*time.Second), []string{"scan", "prune"}, nil)
		if err != nil || !ok || j.ID != "j1" || j.Status != JobRunning || j.Attempts != 1 || j.StartedAt == nil {
			t.Fatalf("claim: %+v %v %v", j, ok, err)
		}
		// j2 shares the lock with the running j1.
		if _, ok, _ := db.ClaimJob(ctx, now.Add(2*time.Second), []string{"scan", "prune"}, map[string]bool{"L": true}); ok {
			t.Fatal("locked job claimed")
		}
		if err := db.FinishJobRun(ctx, "j1", 1, JobFailed, "log line", "boom", now.Add(3*time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := db.RequeueJob(ctx, "j1", now.Add(time.Minute), "boom"); err != nil {
			t.Fatal(err)
		}
		if j, _ := db.GetJob(ctx, "j1"); j.Status != JobQueued || j.Error != "boom" || !j.RunAfter.Equal(now.Add(time.Minute)) {
			t.Fatalf("requeued: %+v", j)
		}
		j, ok, _ = db.ClaimJob(ctx, now.Add(2*time.Minute), []string{"scan"}, nil)
		if !ok || j.ID != "j2" {
			t.Fatalf("second claim: %+v", j)
		}
		j, ok, _ = db.ClaimJob(ctx, now.Add(2*time.Minute), []string{"scan"}, map[string]bool{})
		if !ok || j.ID != "j1" || j.Attempts != 2 {
			t.Fatalf("retry claim: %+v", j)
		}
		if err := db.FinishJobRun(ctx, "j1", 2, JobSucceeded, "ok", "", now.Add(3*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteJob(ctx, "j1", JobSucceeded, `{"n":1}`, "", now.Add(3*time.Minute)); err != nil {
			t.Fatal(err)
		}
		runs, err := db.ListJobRuns(ctx, "j1")
		if err != nil || len(runs) != 2 || runs[0].Attempt != 1 || runs[0].Log != "log line" || runs[0].Error != "boom" || runs[1].Status != JobSucceeded {
			t.Fatalf("runs: %+v %v", runs, err)
		}
		if j, _ := db.GetJob(ctx, "j1"); j.Status != JobSucceeded || j.Result != `{"n":1}` || j.FinishedAt == nil {
			t.Fatalf("completed: %+v", j)
		}

		// Cancel: queued jobs end at once, running ones get a request.
		if ok, err := db.CancelQueuedJob(ctx, "j3", now); err != nil || !ok {
			t.Fatalf("cancel queued: %v %v", ok, err)
		}
		if ok, _ := db.CancelQueuedJob(ctx, "j2", now); ok {
			t.Fatal("running job cancelled as queued")
		}
		if err := db.RequestJobCancel(ctx, "j2"); err != nil {
			t.Fatal(err)
		}
		if j, _ := db.GetJob(ctx, "j2"); !j.CancelRequested {
			t.Fatal("cancel not requested")
		}

		// Listing and filters.
		all, err := db.ListJobs(ctx, JobFilter{})
		if err != nil || len(all) != 3 || all[0].ID != "j3" {
			t.Fatalf("list: %v %v", len(all), err)
		}
		if l, _ := db.ListJobs(ctx, JobFilter{Type: "scan", Status: JobRunning}); len(l) != 1 || l[0].ID != "j2" {
			t.Fatalf("filter: %+v", l)
		}
		if l, _ := db.ListJobs(ctx, JobFilter{EnvironmentIDs: []string{}}); len(l) != 0 {
			t.Fatal("empty env filter matched")
		}
		if l, _ := db.ListJobs(ctx, JobFilter{EnvironmentIDs: []string{"e1", "x"}, Limit: 1}); len(l) != 1 {
			t.Fatal("limit")
		}
		before := now.Add(30 * time.Minute)
		if l, _ := db.ListJobs(ctx, JobFilter{Before: &before}); len(l) != 2 {
			t.Fatalf("before: %d", len(l))
		}

		// Restart recovery.
		if n, err := db.FailRunningJobs(ctx, now.Add(time.Hour)); err != nil || n != 1 {
			t.Fatalf("fail running: %d %v", n, err)
		}
		if j, _ := db.GetJob(ctx, "j2"); j.Status != JobFailed || j.Error == "" {
			t.Fatalf("recovered: %+v", j)
		}
		if n, err := db.DeleteFinishedJobs(ctx, now.Add(48*time.Hour)); err != nil || n != 3 {
			t.Fatalf("delete finished: %d %v", n, err)
		}
		if _, err := db.GetJob(ctx, "j1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted job: %v", err)
		}
	})
}

func TestSchedules(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		testEnvironment(t, db, "e1")
		now := time.Now().UTC().Truncate(time.Microsecond)
		due, later := now.Add(-time.Minute), now.Add(time.Hour)
		s := Schedule{ID: "s1", Name: "nightly", JobType: "scan", EnvironmentID: "e1", Target: `{}`, Cron: "0 3 * * *", Timezone: "Europe/Berlin",
			JitterSeconds: 60, Enabled: true, NextRunAt: &due, CreatedBy: "alice", CreatedAt: now, UpdatedBy: "alice", UpdatedAt: now}
		if err := db.CreateSchedule(ctx, s); err != nil {
			t.Fatal(err)
		}
		s2 := s
		s2.ID, s2.Name, s2.NextRunAt = "s2", "later", &later
		if err := db.CreateSchedule(ctx, s2); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateSchedule(ctx, s2); err == nil {
			t.Fatal("duplicate id accepted")
		}
		dueList, err := db.ListDueSchedules(ctx, now)
		if err != nil || len(dueList) != 1 || dueList[0].ID != "s1" {
			t.Fatalf("due: %+v %v", dueList, err)
		}
		if next, _ := db.NextScheduleAt(ctx); next == nil || !next.Equal(due) {
			t.Fatalf("next: %v", next)
		}
		if err := db.CreateJob(ctx, Job{ID: "j1", Type: "scan", EnvironmentID: "e1", Status: JobQueued, MaxAttempts: 1, RunAfter: now,
			ScheduleID: "s1", CreatedBy: "scheduler", ActorType: "system", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if id, err := db.ActiveJobForSchedule(ctx, "s1"); err != nil || id != "j1" {
			t.Fatalf("active: %q %v", id, err)
		}
		if err := db.MarkScheduleRun(ctx, "s1", now, "j1", &later); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetSchedule(ctx, "s1")
		if err != nil || got.LastJobID != "j1" || got.LastRunAt == nil || !got.NextRunAt.Equal(later) || got.Timezone != "Europe/Berlin" || got.JitterSeconds != 60 {
			t.Fatalf("marked: %+v %v", got, err)
		}
		got.Enabled, got.Cron = false, "*/5 * * * *"
		if err := db.UpdateSchedule(ctx, got); err != nil {
			t.Fatal(err)
		}
		if err := db.SetScheduleNext(ctx, "s1", nil); err != nil {
			t.Fatal(err)
		}
		if got, _ := db.GetSchedule(ctx, "s1"); got.Enabled || got.Cron != "*/5 * * * *" || got.NextRunAt != nil {
			t.Fatalf("updated: %+v", got)
		}
		if l, _ := db.ListSchedules(ctx); len(l) != 2 {
			t.Fatalf("list: %d", len(l))
		}
		if err := db.DeleteSchedule(ctx, "s1"); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteSchedule(ctx, "s1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete twice: %v", err)
		}
		// The job outlives its schedule.
		if j, err := db.GetJob(ctx, "j1"); err != nil || j.ScheduleID != "" {
			t.Fatalf("job after schedule delete: %+v %v", j, err)
		}
		// Schedules go with their environment.
		if err := db.DeleteEnvironment(ctx, "e1"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetSchedule(ctx, "s2"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("schedule after env delete: %v", err)
		}
	})
}

func TestScanRuns(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		testEnvironment(t, db, "e1")
		now := time.Now().UTC().Truncate(time.Microsecond)
		mk := func(id, image string, at time.Time) ScanRun {
			r := ScanRun{ID: id, EnvironmentID: "e1", ImageRef: image, Scanner: "grype", Status: ScanRunning, StartedAt: at, CreatedBy: "alice"}
			if err := db.CreateScanRun(ctx, r); err != nil {
				t.Fatal(err)
			}
			return r
		}
		old := mk("r-old", "nginx:1", now.Add(-200*24*time.Hour))
		old.Status, old.Summary = ScanSucceeded, `{}`
		fin := now.Add(-199 * 24 * time.Hour)
		old.FinishedAt = &fin
		if err := db.FinishScanRun(ctx, old, nil); err != nil {
			t.Fatal(err)
		}
		r := mk("r1", "nginx:1", now)
		r.Status, r.ImageDigest, r.ScannerVersion, r.DBVersion = ScanSucceeded, "nginx@sha256:abc", "0.1", "db1"
		r.Total, r.Critical, r.High, r.Fixable, r.Summary = 3, 1, 1, 2, `{"critical":1,"high":1,"low":1}`
		r.FinishedAt = &now
		findings := []Vulnerability{
			{VulnID: "CVE-1", PkgName: "openssl", PkgType: "deb", InstalledVersion: "1", FixedVersion: "2", Severity: "critical", SeverityRank: 5, Title: "bad 100% bug"},
			{VulnID: "CVE-2", PkgName: "zlib", InstalledVersion: "1", FixedVersion: "1.1", Severity: "high", SeverityRank: 4},
			{VulnID: "CVE-3", PkgName: "busybox", InstalledVersion: "1", Severity: "low", SeverityRank: 2},
		}
		if err := db.FinishScanRun(ctx, r, findings); err != nil {
			t.Fatal(err)
		}
		mk("r2", "redis:7", now.Add(time.Second))

		got, err := db.GetScanRun(ctx, "r1")
		if err != nil || got.Status != ScanSucceeded || got.Critical != 1 || got.Summary == "" || got.ImageDigest != "nginx@sha256:abc" {
			t.Fatalf("get: %+v %v", got, err)
		}
		list, total, err := db.ListScanRuns(ctx, ScanFilter{EnvironmentIDs: []string{"e1"}, Limit: 2})
		if err != nil || total != 3 || len(list) != 2 || list[0].ID != "r2" {
			t.Fatalf("list: %d %d %v", total, len(list), err)
		}
		if list, total, _ := db.ListScanRuns(ctx, ScanFilter{ImageRef: "nginx:1", Status: ScanSucceeded}); total != 2 || len(list) != 2 {
			t.Fatalf("filter: %d", total)
		}
		latest, err := db.LatestScans(ctx, "e1")
		// Only successful scans count; redis:7 is still running.
		if err != nil || len(latest) != 1 || latest[0].ID != "r1" {
			t.Fatalf("latest: %+v %v", latest, err)
		}
		v, n, err := db.ListVulnerabilities(ctx, "r1", FindingFilter{})
		if err != nil || n != 3 || len(v) != 3 || v[0].VulnID != "CVE-1" {
			t.Fatalf("findings: %+v %v", v, err)
		}
		if _, n, _ := db.ListVulnerabilities(ctx, "r1", FindingFilter{MinSeverityRank: 4}); n != 2 {
			t.Fatalf("severity: %d", n)
		}
		if _, n, _ := db.ListVulnerabilities(ctx, "r1", FindingFilter{FixableOnly: true}); n != 2 {
			t.Fatalf("fixable: %d", n)
		}
		if v, n, _ := db.ListVulnerabilities(ctx, "r1", FindingFilter{Search: "ZLIB"}); n != 1 || v[0].VulnID != "CVE-2" {
			t.Fatalf("search: %d", n)
		}
		if _, n, _ := db.ListVulnerabilities(ctx, "r1", FindingFilter{Search: "100%"}); n != 1 {
			t.Fatalf("search escape: %d", n)
		}
		if _, n, _ := db.ListVulnerabilities(ctx, "r1", FindingFilter{Search: "_"}); n != 0 {
			t.Fatalf("underscore is not a wildcard: %d", n)
		}
		if v, _, _ := db.ListVulnerabilities(ctx, "r1", FindingFilter{Limit: 1, Offset: 2}); len(v) != 1 || v[0].VulnID != "CVE-3" {
			t.Fatalf("paging: %+v", v)
		}

		// Retention keeps the newest successful scan per image and running scans.
		old2 := mk("r-old2", "alpine:3", now.Add(-300*24*time.Hour))
		old2.Status = ScanSucceeded
		old2.FinishedAt = &fin
		if err := db.FinishScanRun(ctx, old2, nil); err != nil {
			t.Fatal(err)
		}
		if n, err := db.DeleteOldScanRuns(ctx, now.Add(-90*24*time.Hour)); err != nil || n != 1 {
			t.Fatalf("retention: %d %v", n, err)
		}
		if _, err := db.GetScanRun(ctx, "r-old"); !errors.Is(err, ErrNotFound) {
			t.Fatal("old scan kept")
		}
		if _, err := db.GetScanRun(ctx, "r-old2"); err != nil {
			t.Fatal("newest scan of alpine deleted")
		}
		if err := db.FailRunningScans(ctx, now); err != nil {
			t.Fatal(err)
		}
		if r, _ := db.GetScanRun(ctx, "r2"); r.Status != ScanFailed || r.Error == "" {
			t.Fatalf("interrupted: %+v", r)
		}
		if err := db.DeleteScanRun(ctx, "r1"); err != nil {
			t.Fatal(err)
		}
		if _, n, _ := db.ListVulnerabilities(ctx, "r1", FindingFilter{}); n != 0 {
			t.Fatal("findings not deleted")
		}
		if err := db.DeleteScanRun(ctx, "r1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete twice: %v", err)
		}
	})
}

func TestNotificationStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		c := NotificationChannel{ID: "c1", Name: "ops", Kind: "webhook", Config: `{"url":"https://x"}`, Secrets: []byte{1, 2, 3},
			SecretFields: []string{"token"}, Enabled: true, CreatedBy: "alice", CreatedAt: now, UpdatedBy: "alice", UpdatedAt: now}
		if err := db.CreateNotificationChannel(ctx, c); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateNotificationChannel(ctx, NotificationChannel{ID: "c2", Name: "ops", Kind: "webhook", Config: `{}`,
			CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate name: %v", err)
		}
		got, err := db.GetNotificationChannel(ctx, "c1")
		if err != nil || string(got.Secrets) != "\x01\x02\x03" || !slices.Equal(got.SecretFields, []string{"token"}) || !got.Enabled {
			t.Fatalf("get: %+v %v", got, err)
		}
		got.Name, got.Enabled, got.Secrets, got.SecretFields = "ops2", false, nil, []string{}
		if err := db.UpdateNotificationChannel(ctx, got); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordNotificationDelivery(ctx, "c1", now, "HTTP 500"); err != nil {
			t.Fatal(err)
		}
		if got, _ := db.GetNotificationChannel(ctx, "c1"); got.Name != "ops2" || got.Enabled || len(got.Secrets) != 0 ||
			got.LastError != "HTTP 500" || got.LastDeliveryAt == nil {
			t.Fatalf("updated: %+v", got)
		}
		r := NotificationRule{ID: "r1", ChannelID: "c1", Events: []string{"job.failed", "scan.*"}, Environments: []string{"e1"},
			MinSeverity: "warning", Enabled: true, CreatedBy: "alice", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateNotificationRule(ctx, r); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateNotificationRule(ctx, NotificationRule{ID: "r2", ChannelID: "nope", CreatedAt: now, UpdatedAt: now}); err == nil {
			t.Fatal("rule for missing channel accepted")
		}
		rules, err := db.ListNotificationRules(ctx, "")
		if err != nil || len(rules) != 1 || !slices.Equal(rules[0].Events, r.Events) || !slices.Equal(rules[0].Environments, r.Environments) {
			t.Fatalf("rules: %+v %v", rules, err)
		}
		rules[0].Events, rules[0].Environments = []string{"*"}, nil
		if err := db.UpdateNotificationRule(ctx, rules[0]); err != nil {
			t.Fatal(err)
		}
		if got, _ := db.GetNotificationRule(ctx, "r1"); !slices.Equal(got.Events, []string{"*"}) || len(got.Environments) != 0 {
			t.Fatalf("rule updated: %+v", got)
		}
		if l, _ := db.ListNotificationRules(ctx, "other"); len(l) != 0 {
			t.Fatal("channel filter")
		}
		if err := db.DeleteNotificationChannel(ctx, "c1"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetNotificationRule(ctx, "r1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("rule after channel delete: %v", err)
		}
		if l, _ := db.ListNotificationChannels(ctx); len(l) != 0 {
			t.Fatal("channel not deleted")
		}
	})
}

func TestImageUpdateChecks(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		testEnvironment(t, db, "e1")
		now := time.Now().UTC().Truncate(time.Microsecond)
		c := ImageUpdateCheck{EnvironmentID: "e1", ImageRef: "docker.io/library/nginx:1", ImageID: "sha256:1", LocalDigests: []string{"sha256:a"},
			RemoteDigest: "sha256:b", Status: "update-available", CheckedAt: now}
		if err := db.PutImageUpdateCheck(ctx, c); err != nil {
			t.Fatal(err)
		}
		c.Status, c.RemoteDigest, c.NotifiedDigest = "up-to-date", "sha256:a", "sha256:b"
		if err := db.PutImageUpdateCheck(ctx, c); err != nil {
			t.Fatal(err)
		}
		l, err := db.ListImageUpdateChecks(ctx, "e1")
		if err != nil || len(l) != 1 || l[0].Status != "up-to-date" || l[0].NotifiedDigest != "sha256:b" || !slices.Equal(l[0].LocalDigests, []string{"sha256:a"}) {
			t.Fatalf("list: %+v %v", l, err)
		}
		if err := db.DeleteEnvironment(ctx, "e1"); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListImageUpdateChecks(ctx, "e1"); len(l) != 0 {
			t.Fatal("checks survive their environment")
		}
	})
}

func TestEnvironmentScanSettings(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		testEnvironment(t, db, "e1")
		if e, _ := db.GetEnvironment(ctx, "e1"); e.Scanner != "" || e.ScanAfterDeploy {
			t.Fatalf("defaults: %+v", e)
		}
		if err := db.SetScanSettings(ctx, "e1", "trivy", true); err != nil {
			t.Fatal(err)
		}
		if e, _ := db.GetEnvironment(ctx, "e1"); e.Scanner != "trivy" || !e.ScanAfterDeploy {
			t.Fatalf("set: %+v", e)
		}
		if err := db.SetScanSettings(ctx, "nope", "", false); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing env: %v", err)
		}
	})
}

func TestJobsMigrationGrantsBuiltinRoles(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, config.DriverSQLite, filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	fsys, _ := fs.Sub(migrations, "migrations/sqlite")
	p, err := goose.NewProvider(goose.DialectSQLite3, db.DB, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"operator", "deployer", "viewer", "auditor", "assistant", "custom"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO roles (name, builtin, created_at, updated_at) VALUES (?, ?, 0, 0)`, r, r != "custom"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Migrate(ctx, quiet); err != nil {
		t.Fatal(err)
	}
	perms := func(role string) []string {
		r, err := db.GetRole(ctx, role)
		if err != nil {
			t.Fatal(err)
		}
		return r.Permissions
	}
	want := map[string][]string{
		"operator":  {"job:read", "job:manage", "scan:read", "scan:run", "notification:read"},
		"deployer":  {"job:read", "scan:read"},
		"viewer":    {"job:read", "scan:read"},
		"auditor":   {"job:read", "scan:read"},
		"assistant": {"job:read", "scan:read", "scan:run"},
	}
	for role, ps := range want {
		got := perms(role)
		for _, p := range ps {
			if !slices.Contains(got, p) {
				t.Errorf("%s lacks %s: %v", role, p, got)
			}
		}
		// The assistant role gets job:manage and notification:read later (migration 00028).
		if role != "operator" && role != "assistant" && (slices.Contains(got, "job:manage") || slices.Contains(got, "notification:read")) {
			t.Errorf("%s got operator permissions: %v", role, got)
		}
	}
	if p := perms("custom"); len(p) != 0 {
		t.Fatalf("custom: %v", p)
	}
}
