package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestMonitoringStore covers the history (raw points, rollup to 15 min and
// 1 h, queries over ranges with the newest hours filled from finer
// points, retention) on both drivers.
func TestMonitoringStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "kw-app-01", Kind: EnvironmentAgent, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		host, err := db.EnsureMetricSeries(ctx, "e1", "", "", now)
		if err != nil {
			t.Fatal(err)
		}
		ocr, err := db.EnsureMetricSeries(ctx, "e1", "dms-prod-ocr-1", "dms-prod", now)
		if err != nil || ocr == host {
			t.Fatal(ocr, err)
		}
		if again, err := db.EnsureMetricSeries(ctx, "e1", "dms-prod-ocr-1", "dms-prod", now.Add(time.Minute)); err != nil || again != ocr {
			t.Fatalf("same series: %d %v", again, err)
		}
		// Three hours of minute points: CPU 10 % in the first two hours,
		// 40 % in the third; one restart at 11:30.
		start := now.Add(-3 * time.Hour)
		var pts []MetricPoint
		for i := range 180 {
			ts := start.Add(time.Duration(i) * time.Minute).Unix()
			cpu := int64(100)
			if i >= 120 {
				cpu = 400
			}
			p := MetricPoint{SeriesID: ocr, Res: 60, TS: ts, Samples: 1, CPU: cpu, CPUMax: cpu, Mem: 1 << 30, MemMax: 1 << 30,
				MemLimit: 2 << 30, Rx: 1000, Tx: 500, NetMax: 1000}
			if i == 150 {
				p.Restarts = 1
			}
			pts = append(pts, p, MetricPoint{SeriesID: host, Res: 60, TS: ts, Samples: 1, CPU: 200, CPUMax: 200, Mem: 4 << 30,
				MemLimit: 16 << 30, Disk: 100 << 30, DiskTotal: 400 << 30})
		}
		if err := db.AddMetricPoints(ctx, pts); err != nil {
			t.Fatal(err)
		}
		// Hour buckets from minute points.
		aggs, err := db.QueryMetrics(ctx, []int64{ocr}, 60, start.Unix(), now.Unix(), 3600)
		if err != nil || len(aggs) != 3 {
			t.Fatalf("hourly: %+v %v", aggs, err)
		}
		if aggs[0].CPU != 10 || aggs[2].CPU != 40 || aggs[2].Restarts != 1 || aggs[0].Samples != 60 || aggs[0].MemLimit != 2<<30 {
			t.Fatalf("values: %+v", aggs)
		}
		// Rollup to 15 min (only the first two hours so far), then to 1 h.
		if _, err := db.RollupMetrics(ctx, 60, 900, start.Unix(), start.Add(2*time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
		if _, err := db.RollupMetrics(ctx, 60, 900, start.Unix(), start.Add(2*time.Hour).Unix()); err != nil {
			t.Fatal("rollup again:", err)
		}
		coarse, err := db.QueryMetrics(ctx, []int64{ocr}, 900, start.Unix(), now.Unix(), 900)
		if err != nil {
			t.Fatal(err)
		}
		// 8 rolled buckets plus 4 filled from the minute points of the third hour.
		if len(coarse) != 12 || coarse[0].Samples != 15 || coarse[11].CPU != 40 {
			t.Fatalf("15 min with tail: %d %+v", len(coarse), coarse)
		}
		var restarts int64
		for _, a := range coarse {
			restarts += a.Restarts
		}
		if restarts != 1 {
			t.Fatalf("restart counted %d times", restarts)
		}
		if _, err := db.RollupMetrics(ctx, 900, 3600, start.Unix(), start.Add(2*time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
		year, err := db.QueryMetrics(ctx, []int64{ocr, host}, 3600, start.Unix(), now.Unix(), 86400)
		if err != nil || len(year) != 2 {
			t.Fatalf("day buckets: %+v %v", year, err)
		}
		for _, a := range year {
			if a.Samples != 180 {
				t.Fatalf("not every minute counted once: %+v", a)
			}
			if a.SeriesID == ocr && a.CPU != 20 {
				t.Fatalf("weighted mean: %+v", a)
			}
			if a.SeriesID == host && (a.DiskTotal != 400<<30 || a.CPU != 20) {
				t.Fatalf("host: %+v", a)
			}
		}
		// Retention removes old minute points; the coarse ones stay.
		if n, err := db.DeleteMetricPointsBefore(ctx, 60, start.Add(time.Hour).Unix()); err != nil || n != 120 {
			t.Fatalf("delete: %d %v", n, err)
		}
		if a, _ := db.QueryMetrics(ctx, []int64{ocr}, 3600, start.Unix(), now.Unix(), 3600); len(a) != 3 {
			t.Fatalf("after retention: %+v", a)
		}
		series, err := db.ListMetricSeries(ctx, "e1")
		if err != nil || len(series) != 2 || series[0].Container != "" || series[1].Stack != "dms-prod" {
			t.Fatalf("series: %+v %v", series, err)
		}
		// Events.
		if err := db.AddMonitoringEvent(ctx, MonitoringEvent{ID: "ev1", EnvironmentID: "e1", Container: "dms-prod-ocr-1", Kind: "oom",
			Message: "Neustart: OOM", At: now.Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if ev, err := db.ListMonitoringEvents(ctx, "e1", "dms-prod-ocr-1", now.Add(-2*time.Hour), now, 10); err != nil || len(ev) != 1 {
			t.Fatalf("events: %+v %v", ev, err)
		}
		if ev, _ := db.ListMonitoringEvents(ctx, "e1", "andere", now.Add(-2*time.Hour), now, 10); len(ev) != 0 {
			t.Fatal("other container")
		}
		// Deleting the host removes its history.
		if err := db.DeleteEnvironment(ctx, "e1"); err != nil {
			t.Fatal(err)
		}
		if ids, _ := db.AllMetricSeriesIDs(ctx); len(ids) != 0 {
			t.Fatalf("series left: %v", ids)
		}
	})
}

// TestUptimeAlertsStore covers checks, results, days, incidents, status
// pages and alert rules with the tenant scope.
func TestUptimeAlertsStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Second)
		for _, x := range []Tenant{{ID: "ta", Name: "A", Slug: "a", CreatedAt: now, UpdatedAt: now},
			{ID: "tb", Name: "B", Slug: "b", CreatedAt: now, UpdatedAt: now}} {
			if err := db.CreateTenant(ctx, x); err != nil {
				t.Fatal(err)
			}
		}
		ctxA, ctxB := WithTenant(ctx, "ta"), WithTenant(ctx, "tb")
		c := UptimeCheck{ID: "c1", Name: "Akten-Portal", Kind: "http", Target: "https://akten.example.de", IntervalSeconds: 60,
			TimeoutSeconds: 10, SlowMs: 1000, TLSWarnDays: 14, Enabled: true, CreatedAt: now, UpdatedAt: now}
		if err := db.CreateUptimeCheck(ctxA, c); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetUptimeCheck(ctxB, "c1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("other tenant sees the check: %v", err)
		}
		if l, _ := db.ListUptimeChecks(ctxB); len(l) != 0 {
			t.Fatal("other tenant lists the check")
		}
		if l, _ := db.ListUptimeChecks(ctx); len(l) != 1 || l[0].TenantID != "ta" {
			t.Fatalf("unscoped: %+v", l)
		}
		if err := db.DeleteUptimeCheck(ctxB, "c1"); !errors.Is(err, ErrNotFound) {
			t.Fatal("other tenant deletes")
		}
		lat := int64(182)
		c.Status, c.StatusSince, c.LastCheckedAt, c.LastLatencyMs, c.Probes = "ok", &now, &now, &lat, `{"server":{"ok":true}}`
		if err := db.SetUptimeStatus(ctx, c); err != nil {
			t.Fatal(err)
		}
		for i := range 10 {
			r := UptimeResult{At: now.Add(time.Duration(i-10) * time.Minute), OK: i != 3, LatencyMs: 100}
			if err := db.RecordUptimeResult(ctx, "c1", r, i == 5); err != nil {
				t.Fatal(err)
			}
		}
		if rs, err := db.UptimeResults(ctx, "c1", now.Add(-time.Hour)); err != nil || len(rs) != 10 || rs[3].OK {
			t.Fatalf("results: %+v %v", rs, err)
		}
		days, err := db.UptimeDays(ctx, []string{"c1"}, now.Add(-48*time.Hour))
		var total, up, slow int64
		for _, d := range days {
			total, up, slow = total+d.Total, up+d.Up, slow+d.Slow
		}
		if err != nil || total != 10 || up != 9 || slow != 1 {
			t.Fatalf("days: %+v %v", days, err)
		}
		got, _ := db.GetUptimeCheck(ctxA, "c1")
		if got.Status != "ok" || got.LastLatencyMs == nil || *got.LastLatencyMs != 182 {
			t.Fatalf("status: %+v", got)
		}
		// Incidents.
		inc := Incident{ID: "i1", CheckID: "c1", Kind: "down", Title: "Akten-Portal nicht erreichbar", StartedAt: now.Add(-5 * time.Minute)}
		if err := db.CreateIncident(ctxA, inc); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListIncidents(ctxB, IncidentFilter{}); len(l) != 0 {
			t.Fatal("other tenant sees the incident")
		}
		if _, err := db.AcknowledgeIncident(ctxB, "i1", "bob", now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("other tenant acknowledges: %v", err)
		}
		if i, err := db.AcknowledgeIncident(ctxA, "i1", "anna", now); err != nil || i.AcknowledgedBy != "anna" {
			t.Fatalf("ack: %+v %v", i, err)
		}
		if l, _ := db.ListIncidents(ctxA, IncidentFilter{OpenOnly: true}); len(l) != 1 {
			t.Fatal("open")
		}
		if err := db.EndIncident(ctx, "i1", now); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListIncidents(ctxA, IncidentFilter{OpenOnly: true}); len(l) != 0 {
			t.Fatal("ended")
		}
		if l, _ := db.ListIncidents(ctxA, IncidentFilter{CheckIDs: []string{"c1"}}); len(l) != 1 || l[0].EndedAt == nil {
			t.Fatal("by check")
		}
		// Status pages.
		p := StatusPage{ID: "p1", Title: "Kanzlei Weber", Slug: "kanzlei-weber-abc", Entries: []StatusPageEntry{{CheckID: "c1", Label: "Akten-Portal"}},
			Enabled: true, CreatedAt: now, UpdatedAt: now}
		if err := db.CreateStatusPage(ctxA, p); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateStatusPage(ctxB, StatusPage{ID: "p2", Title: "x", Slug: "kanzlei-weber-abc", CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("slug twice: %v", err)
		}
		if got, err := db.GetStatusPageBySlug(ctx, "kanzlei-weber-abc"); err != nil || got.TenantID != "ta" || len(got.Entries) != 1 {
			t.Fatalf("by slug: %+v %v", got, err)
		}
		if _, err := db.GetStatusPage(ctxB, "p1"); !errors.Is(err, ErrNotFound) {
			t.Fatal("other tenant reads the page")
		}
		// Alert rules and states.
		r := AlertRule{ID: "r1", Name: "CPU hoch", Metric: "host_cpu", Operator: "gt", Threshold: 85, DurationSeconds: 300,
			Environments: []string{"e1"}, Steps: []AlertStep{{0, "mail"}, {15, "push"}}, Enabled: true, CreatedAt: now, UpdatedAt: now}
		if err := db.CreateAlertRule(ctxA, r); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListAlertRules(ctxB); len(l) != 0 {
			t.Fatal("other tenant lists the rule")
		}
		got2, err := db.GetAlertRule(ctxA, "r1")
		if err != nil || len(got2.Steps) != 2 || got2.Steps[1].AfterMinutes != 15 || got2.Environments[0] != "e1" {
			t.Fatalf("rule: %+v %v", got2, err)
		}
		st := AlertState{RuleID: "r1", Subject: "e1", Phase: "firing", FiringSince: &now, Level: 1, Notified: 1, Value: 92,
			IncidentID: "i1", UpdatedAt: now}
		if err := db.PutAlertState(ctx, st); err != nil {
			t.Fatal(err)
		}
		if err := db.AcknowledgeAlertStates(ctx, "i1"); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListAlertStates(ctx, "r1"); len(l) != 1 || !l[0].Acknowledged || l[0].Value != 92 {
			t.Fatalf("states: %+v", l)
		}
		if err := db.PutAlertState(ctx, AlertState{RuleID: "r1", Subject: "e1", Phase: "ok", UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if l, _ := db.ListAlertStates(ctx, "r1"); len(l) != 0 {
			t.Fatal("ok state kept")
		}
		if err := db.PutAlertState(ctx, AlertState{RuleID: "gone", Subject: "x", Phase: "pending", UpdatedAt: now}); err != nil {
			t.Fatalf("deleted rule: %v", err)
		}
		if err := db.DeleteAlertRule(ctxB, "r1"); !errors.Is(err, ErrNotFound) {
			t.Fatal("other tenant deletes the rule")
		}
	})
}
