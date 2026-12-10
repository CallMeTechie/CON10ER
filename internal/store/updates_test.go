package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTLSEventsACMECacheAndUpdateRuns(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		base := time.Now().UTC().Truncate(time.Microsecond)
		for i := range 205 {
			if err := db.AddTLSEvent(ctx, TLSEvent{At: base.Add(time.Duration(i) * time.Second), Kind: TLSEventRenewed, Message: "x"}); err != nil {
				t.Fatal(err)
			}
		}
		ev, err := db.ListTLSEvents(ctx, 500)
		if err != nil || len(ev) != 200 || !ev[0].At.Equal(base.Add(204*time.Second)) {
			t.Fatalf("events: %d %v", len(ev), err)
		}

		if _, err := db.GetACMECache(ctx, "k"); !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		for _, v := range []string{"a", "b"} {
			if err := db.PutACMECache(ctx, "k", v); err != nil {
				t.Fatal(err)
			}
		}
		if v, err := db.GetACMECache(ctx, "k"); err != nil || v != "b" {
			t.Fatalf("cache %q %v", v, err)
		}
		if err := db.DeleteACMECache(ctx, "k"); err != nil {
			t.Fatal(err)
		}

		r := UpdateRun{ID: "r1", Kind: UpdateKindAgent, BatchID: "b", EnvironmentID: "e1", FromVersion: "0.1.0", ToVersion: "0.2.0",
			Status: UpdateQueued, Steps: 3, Actor: "admin", StartedAt: base}
		if err := db.CreateUpdateRun(ctx, r); err != nil {
			t.Fatal(err)
		}
		open, err := db.OpenUpdateRuns(ctx)
		if err != nil || len(open) != 1 || open[0].FinishedAt != nil {
			t.Fatalf("open %+v %v", open, err)
		}
		fin := base.Add(time.Minute)
		r.Status, r.Step, r.Message, r.FinishedAt = UpdateSucceeded, 3, "Aktualisiert", &fin
		if err := db.UpdateUpdateRun(ctx, r); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetUpdateRun(ctx, "r1")
		if err != nil || got.Status != UpdateSucceeded || got.FinishedAt == nil || !got.FinishedAt.Equal(fin) || got.Step != 3 {
			t.Fatalf("run %+v %v", got, err)
		}
		if open, _ := db.OpenUpdateRuns(ctx); len(open) != 0 {
			t.Fatal("still open")
		}
		if err := db.UpdateUpdateRun(ctx, UpdateRun{ID: "nope"}); !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		list, err := db.ListUpdateRuns(ctx, 10)
		if err != nil || len(list) != 1 {
			t.Fatalf("list %v", err)
		}
	})
}
