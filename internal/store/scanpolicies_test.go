package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestHostLabelsAndScanPolicies(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "one", Kind: EnvironmentAgent, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if hl, err := db.GetHostLabels(ctx, "e1"); err != nil || hl.Location != "" || len(hl.Labels) != 0 {
			t.Fatalf("empty labels: %+v %v", hl, err)
		}
		for _, l := range [][]string{{"env=prod"}, {"env=prod", "ssd"}} {
			if err := db.SetHostLabels(ctx, HostLabels{EnvironmentID: "e1", Location: "Falkenstein", Labels: l, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		hl, err := db.GetHostLabels(ctx, "e1")
		if err != nil || hl.Location != "Falkenstein" || !slices.Equal(hl.Labels, []string{"env=prod", "ssd"}) {
			t.Fatalf("labels: %+v %v", hl, err)
		}
		all, err := db.AllHostLabels(ctx)
		if err != nil || len(all) != 1 {
			t.Fatalf("all: %v %v", all, err)
		}

		pols, err := db.ListScanPolicies(ctx)
		if err != nil || len(pols) != 1 || pols[0].Scope != ScanScopeDefault || pols[0].HighThreshold != 10 {
			t.Fatalf("default policy: %+v %v", pols, err)
		}
		p := ScanPolicy{ID: "p1", Scope: ScanScopeLabel, Label: []string{"env=prod"}, Enabled: true, CriticalFixed: "block",
			CriticalUnfixed: "warn", HighFixed: "warn", HighThreshold: 5, RescanHours: 24, AdminOverride: true, CreatedBy: "a",
			CreatedAt: now, UpdatedAt: now}
		if err := db.CreateScanPolicy(ctx, p); err != nil {
			t.Fatal(err)
		}
		p.ID = "p2"
		if err := db.CreateScanPolicy(ctx, p); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate label: %v", err)
		}
		p.ID, p.HighThreshold, p.Enabled = "p1", 7, false
		if err := db.UpdateScanPolicy(ctx, p); err != nil {
			t.Fatal(err)
		}
		if got, err := db.GetScanPolicy(ctx, "p1"); err != nil || got.HighThreshold != 7 || got.Enabled || got.Label[0] != "env=prod" {
			t.Fatalf("updated: %+v %v", got, err)
		}
		if err := db.DeleteScanPolicy(ctx, DefaultScanPolicyID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("default deleted: %v", err)
		}

		x := ScanException{ID: "x1", VulnID: "CVE-1", Image: "nginx", Reason: "r", ExpiresAt: now.Add(time.Hour), CreatedBy: "a",
			CreatedAt: now, UpdatedAt: now}
		if err := db.CreateScanException(ctx, x); err != nil {
			t.Fatal(err)
		}
		x.ExpiresAt = now.Add(-time.Hour)
		if err := db.UpdateScanException(ctx, x); err != nil {
			t.Fatal(err)
		}
		xs, err := db.ListScanExceptions(ctx)
		if err != nil || len(xs) != 1 || !xs[0].ExpiresAt.Equal(x.ExpiresAt) {
			t.Fatalf("exceptions: %+v %v", xs, err)
		}

		c := RegistryCredential{ID: "r1", Host: "ghcr.io", Username: "bot", Secret: []byte{1, 2, 3}, UsePulls: true, Label: []string{"env=lab"},
			CreatedBy: "a", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateRegistryCredential(ctx, c); err != nil {
			t.Fatal(err)
		}
		c.ID = "r2"
		if err := db.CreateRegistryCredential(ctx, c); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate host: %v", err)
		}
		if err := db.SetRegistryTestResult(ctx, "r1", now, true, "ok"); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetRegistryCredential(ctx, "r1")
		if err != nil || !got.LastTestOK || got.LastTestAt == nil || got.UseScans || !slices.Equal(got.Secret, []byte{1, 2, 3}) {
			t.Fatalf("registry: %+v %v", got, err)
		}
		if err := db.DeleteRegistryCredential(ctx, "r1"); err != nil {
			t.Fatal(err)
		}
		// Deleting the environment removes its labels.
		if err := db.DeleteEnvironment(ctx, "e1"); err != nil {
			t.Fatal(err)
		}
		if all, _ := db.AllHostLabels(ctx); len(all) != 0 {
			t.Fatalf("labels left: %v", all)
		}
	})
}
