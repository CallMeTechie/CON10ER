package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestScanModuleStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "kw-01", Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		r := ModuleRun{ID: "r1", EnvironmentID: "e1", Module: "config", TargetKind: "stack", TargetID: "s1", TargetName: "gitea",
			Status: ScanRunning, Source: "manual", StartedAt: now}
		if err := db.CreateModuleRun(ctx, r); err != nil {
			t.Fatal(err)
		}
		fin := now.Add(time.Second)
		r.Status, r.FinishedAt, r.Total, r.High = ScanSucceeded, &fin, 2, 1
		findings := []ModuleFinding{{RuleID: "port-bind-all", Severity: "high", SeverityRank: 4, Title: "Port", Service: "server", Line: 22},
			{RuleID: "no-healthcheck", Severity: "low", SeverityRank: 2, Title: "Healthcheck", Service: "web"}}
		pkgs := []SbomPackage{{Name: "redis", Version: "7.4", Licenses: "RSALv2 / SSPL-1.0", LicenseClass: "review", Image: "redis:7.4"},
			{Name: "musl", Version: "1.2", Licenses: "MIT", LicenseClass: "ok", Image: "redis:7.4"}}
		if err := db.FinishModuleRun(ctx, r, findings, pkgs); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetModuleRun(ctx, "r1")
		if err != nil || got.Status != ScanSucceeded || got.Total != 2 || got.FinishedAt == nil || !got.StartedAt.Equal(now) {
			t.Fatalf("run = %+v %v", got, err)
		}
		latest, err := db.LatestModuleRuns(ctx, []string{"e1"}, "config")
		if err != nil || len(latest) != 1 {
			t.Fatalf("latest = %v %v", latest, err)
		}
		fs, total, err := db.ListModuleFindings(ctx, []string{"r1"}, ModuleFindingFilter{MinSeverityRank: 3})
		if err != nil || total != 1 || fs[0].RuleID != "port-bind-all" || fs[0].Seq != 1 {
			t.Fatalf("findings = %+v %d %v", fs, total, err)
		}
		ps, total, err := db.ListSbomPackages(ctx, []string{"r1"}, SbomFilter{Search: "sspl"})
		if err != nil || total != 1 || ps[0].Name != "redis" {
			t.Fatalf("packages = %+v %v", ps, err)
		}
		for i, u := range []ModuleUsage{{ID: "u1", Billable: true, PriceCents: 40}, {ID: "u2", Overdraft: true}, {ID: "u3", FreeReason: "recheck"}} {
			u.TenantID, u.Module, u.Source, u.CreatedAt = "default", "config", "manual", now.Add(time.Duration(i)*time.Second)
			if err := db.AddModuleUsage(ctx, u); err != nil {
				t.Fatal(err)
			}
		}
		n, err := db.CountModuleUsage(ctx, ModuleUsageFilter{Module: "config", Since: now.Add(-time.Hour), CountedOnly: true})
		if err != nil || n != 2 {
			t.Fatalf("counted = %d %v", n, err)
		}
		n, _ = db.CountModuleUsage(ctx, ModuleUsageFilter{Module: "config", Since: now.Add(-time.Hour), OverdraftOnly: true})
		if n != 1 {
			t.Fatalf("overdraft = %d", n)
		}
		if err := db.SetModuleUsageRun(ctx, "u1", "r1"); err != nil {
			t.Fatal(err)
		}
		us, err := db.ListModuleUsage(ctx, ModuleUsageFilter{TenantID: "default", Since: now.Add(-time.Hour)})
		if err != nil || len(us) != 3 || us[0].RunID != "r1" || !us[0].Billable || us[0].PriceCents != 40 {
			t.Fatalf("usage = %+v %v", us, err)
		}
		o := ModuleOffer{TenantID: "default", Module: "config", Mode: ModuleModePerScan, PriceCents: 40, Booked: true, BookedAt: &now, UpdatedAt: now}
		if err := db.SaveModuleOffer(ctx, o); err != nil {
			t.Fatal(err)
		}
		o.MonthlyCapCents = 2500
		if err := db.SaveModuleOffer(ctx, o); err != nil {
			t.Fatal(err)
		}
		go1, err := db.GetModuleOffer(ctx, "default", "config")
		if err != nil || go1.MonthlyCapCents != 2500 || !go1.Booked || go1.BookedAt == nil {
			t.Fatalf("offer = %+v %v", go1, err)
		}
		if list, _ := db.ListModuleOffers(ctx, ""); len(list) != 1 {
			t.Fatalf("offers = %v", list)
		}
		if _, err := db.GetModuleOffer(ctx, "default", "sbom"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing offer: %v", err)
		}
		// Policies and exceptions keep the module columns.
		p, err := db.GetScanPolicy(ctx, DefaultScanPolicyID)
		if err != nil || p.SecretsAction != ScanActionWarn || p.RequireCheck {
			t.Fatalf("default policy = %+v %v", p, err)
		}
		p.ConfigActions, p.RequireCheck = map[string]string{"privileged": "warn"}, true
		if err := db.UpdateScanPolicy(ctx, p); err != nil {
			t.Fatal(err)
		}
		if p, _ = db.GetScanPolicy(ctx, DefaultScanPolicyID); p.ConfigActions["privileged"] != "warn" || !p.RequireCheck {
			t.Fatalf("policy = %+v", p)
		}
		x := ScanException{ID: "x1", VulnID: "abc", Image: "gitea", Reason: "Testschlüssel", ExpiresAt: now.Add(time.Hour), Module: ExceptionSecrets,
			FalsePositive: true, CreatedBy: "anna", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateScanException(ctx, x); err != nil {
			t.Fatal(err)
		}
		if gx, err := db.GetScanException(ctx, "x1"); err != nil || gx.Module != ExceptionSecrets || !gx.FalsePositive {
			t.Fatalf("exception = %+v %v", gx, err)
		}
		if err := db.DeleteModuleRun(ctx, "r1"); err != nil {
			t.Fatal(err)
		}
		if _, total, _ := db.ListModuleFindings(ctx, []string{"r1"}, ModuleFindingFilter{}); total != 0 {
			t.Fatal("findings survived the run")
		}
	})
}
