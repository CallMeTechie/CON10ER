package store

import (
	"context"
	"testing"
	"time"
)

// TestProviderUsage: the assistant's provider usage per tenant and month
// (0.8.0) adds up, keeps sources apart and marks each notification once.
func TestProviderUsage(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
		for range 2 {
			if _, err := db.AddProviderUsage(ctx, "t1", "2026-12", UsageSourceOperator, 1000, 500, 10500, at); err != nil {
				t.Fatal(err)
			}
		}
		u, err := db.AddProviderUsage(ctx, "t1", "2026-12", UsageSourceTenant, 10, 5, 0, at)
		if err != nil || u.Requests != 1 || u.Source != UsageSourceTenant {
			t.Fatalf("tenant source: %+v %v", u, err)
		}
		u, err = db.GetProviderUsage(ctx, "t1", "2026-12", UsageSourceOperator)
		if err != nil || u.Requests != 2 || u.InputTokens != 2000 || u.OutputTokens != 1000 || u.CostMicros != 21000 {
			t.Fatalf("operator: %+v %v", u, err)
		}
		if u, err := db.GetProviderUsage(ctx, "t2", "2026-12", UsageSourceOperator); err != nil || u.Requests != 0 {
			t.Fatalf("none: %+v %v", u, err)
		}
		for _, x := range []struct {
			level int
			want  bool
		}{{80, true}, {80, false}, {100, true}, {80, false}} {
			if ok, err := db.MarkProviderUsageNotified(ctx, "t1", "2026-12", UsageSourceOperator, x.level); err != nil || ok != x.want {
				t.Fatalf("notified %d: %v %v", x.level, ok, err)
			}
		}
		list, err := db.ListProviderUsage(ctx, "2026-12")
		if err != nil || len(list) != 2 || list[0].Notified != 100 {
			t.Fatalf("list: %+v %v", list, err)
		}
	})
}
