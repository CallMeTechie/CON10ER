package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSupportGrants(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		g := SupportGrant{ID: "g1", TenantIDs: []string{DefaultTenantID}, Mode: ViewModeRead, Minutes: 60, CreatedBy: "u1",
			CreatedByName: "Jonas Lutz", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := db.CreateSupportGrant(ctx, g); err != nil {
			t.Fatal(err)
		}
		if err := db.SetSupportGrantCode(ctx, "g1", "C10-4827-KQ"); err != nil {
			t.Fatal(err)
		}
		if err := db.BindSupportVendor(ctx, "g1", "marc@con10er.com", "Marc Backes", now); err != nil {
			t.Fatal(err)
		}
		if err := db.BindSupportVendor(ctx, "g1", "marc@con10er.com", "Marc Backes", now.Add(time.Minute)); err != nil {
			t.Fatalf("same person again: %v", err)
		}
		if err := db.BindSupportVendor(ctx, "g1", "eve@example.com", "Eve", now); !errors.Is(err, ErrConflict) {
			t.Fatalf("other person: %v", err)
		}
		if err := db.AddSupportConnected(ctx, "g1", 90); err != nil {
			t.Fatal(err)
		}
		open, err := db.OpenSupportGrants(ctx)
		if err != nil || len(open) != 1 {
			t.Fatalf("open: %v %v", open, err)
		}
		got := open[0]
		if got.Code != "C10-4827-KQ" || got.VendorEmail != "marc@con10er.com" || got.ConnectedSeconds != 90 || got.FirstConnectedAt == nil ||
			!got.FirstConnectedAt.Equal(now) || len(got.TenantIDs) != 1 || !got.Open(now) {
			t.Fatalf("grant: %+v", got)
		}
		if err := db.AddSupportEvent(ctx, SupportEvent{ID: "e1", GrantID: "g1", At: now, Kind: "connect", Data: `{"vendor":"Marc"}`}); err != nil {
			t.Fatal(err)
		}
		if err := db.AddSupportEvent(ctx, SupportEvent{ID: "e2", GrantID: "g1", At: now.Add(time.Second), Kind: "page", Data: `{}`}); err != nil {
			t.Fatal(err)
		}
		ev, err := db.ListSupportEvents(ctx, "g1", 10)
		if err != nil || len(ev) != 2 || ev[0].ID != "e1" {
			t.Fatalf("events: %+v %v", ev, err)
		}
		if err := db.UseSupportToken(ctx, "jti-1", now.Add(time.Minute), now); err != nil {
			t.Fatal(err)
		}
		if err := db.UseSupportToken(ctx, "jti-1", now.Add(time.Minute), now); !errors.Is(err, ErrConflict) {
			t.Fatalf("replay: %v", err)
		}
		ok, err := db.EndSupportGrant(ctx, "g1", now, "revoked", "u1")
		if err != nil || !ok {
			t.Fatalf("end: %v %v", ok, err)
		}
		if ok, _ := db.EndSupportGrant(ctx, "g1", now, "revoked", "u1"); ok {
			t.Fatal("ended twice")
		}
		if err := db.BindSupportVendor(ctx, "g1", "marc@con10er.com", "Marc Backes", now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("bind after end: %v", err)
		}
		list, err := db.ListSupportGrants(ctx, 10)
		if err != nil || len(list) != 1 || list[0].EndReason != "revoked" || list[0].EndedAt == nil {
			t.Fatalf("list: %+v %v", list, err)
		}
		// Vendor views are not orphans of a sign-in session.
		v := ViewSession{ID: "v1", OperatorID: "vendor:marc@con10er.com", OperatorSessionID: VendorSessionPrefix + "g1", Kind: ViewAsVendor,
			TenantID: DefaultTenantID, Mode: ViewModeRead, StartedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := db.CreateViewSession(ctx, v); err != nil {
			t.Fatal(err)
		}
		orphans, err := db.OrphanedViewSessions(ctx)
		if err != nil || len(orphans) != 0 {
			t.Fatalf("orphans: %+v %v", orphans, err)
		}
		views, err := db.VendorViews(ctx, "g1")
		if err != nil || len(views) != 1 {
			t.Fatalf("vendor views: %+v %v", views, err)
		}
	})
}
