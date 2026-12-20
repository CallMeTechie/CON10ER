package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestExternalScanStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		x := ExternalDomain{TenantID: DefaultTenantID, Domain: "status.example.de", CreatedAt: now, CreatedBy: "anna"}
		if err := db.SaveExternalDomain(ctx, x); err != nil {
			t.Fatal(err)
		}
		x.VerifiedAt, x.VerifiedName, x.Weekly = &now, "example.de", true
		if err := db.SaveExternalDomain(ctx, x); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetExternalDomain(ctx, DefaultTenantID, "status.example.de")
		if err != nil || !got.Weekly || got.VerifiedAt == nil || !got.VerifiedAt.Equal(now) || got.VerifiedName != "example.de" || got.CreatedBy != "anna" {
			t.Fatalf("domain = %+v %v", got, err)
		}
		if list, err := db.ListExternalDomains(ctx, DefaultTenantID); err != nil || len(list) != 1 {
			t.Fatalf("list = %v %v", list, err)
		}
		days := 9
		for i, id := range []string{"r1", "r2", "r3"} {
			r := ExternalRun{ID: id, TenantID: DefaultTenantID, Domain: "status.example.de", Status: "running", Mode: "remote",
				Source: "manual", StartedAt: now.Add(time.Duration(i) * time.Minute)}
			if err := db.CreateExternalRun(ctx, r); err != nil {
				t.Fatal(err)
			}
			if id != "r3" {
				fin := r.StartedAt.Add(time.Second)
				r.Status, r.Grade, r.FinishedAt, r.DaysLeft, r.Report, r.Critical, r.Total = "succeeded", "C", &fin, &days, `{"grade":"C"}`, 1, 4
				if err := db.FinishExternalRun(ctx, r); err != nil {
					t.Fatal(err)
				}
			}
		}
		latest, err := db.LatestExternalRuns(ctx, DefaultTenantID)
		if err != nil || len(latest) != 1 || latest["status.example.de"].ID != "r2" || *latest["status.example.de"].DaysLeft != 9 {
			t.Fatalf("latest = %+v %v", latest, err)
		}
		runs, err := db.ListExternalRuns(ctx, ExternalRunFilter{TenantID: DefaultTenantID, Domain: "status.example.de"})
		if err != nil || len(runs) != 3 || runs[0].ID != "r3" || runs[0].DaysLeft != nil {
			t.Fatalf("runs = %+v %v", runs, err)
		}
		if err := db.FailRunningExternalRuns(ctx, "Neustart", now); err != nil {
			t.Fatal(err)
		}
		if r, _ := db.GetExternalRun(ctx, "r3"); r.Status != "failed" || r.Error != "Neustart" {
			t.Fatalf("r3 = %+v", r)
		}
		if err := db.DeleteExternalDomain(ctx, DefaultTenantID, "status.example.de"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetExternalRun(ctx, "r1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("run kept: %v", err)
		}
		if err := db.DeleteExternalDomain(ctx, DefaultTenantID, "status.example.de"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("second delete: %v", err)
		}
	})
}
