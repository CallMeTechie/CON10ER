package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestEdgeWildcards(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		acme := WithTenant(ctx, "default")
		w := EdgeWildcard{ID: "w1", Domain: "kanzlei-weber.de", Method: WildcardCNAME, ZoneID: "z1", CreatedBy: "admin",
			CreatedAt: now, UpdatedAt: now}
		if err := db.CreateEdgeWildcard(acme, w); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateEdgeWildcard(WithTenant(ctx, "other"), EdgeWildcard{ID: "w2", Domain: "kanzlei-weber.de", Method: WildcardCNAME,
			CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Fatalf("same domain in another tenant: %v", err)
		}
		w.Method, w.RFCServer, w.RFCKeyName, w.RFCAlgorithm, w.RFCSecret, w.Enabled = WildcardRFC2136, "ns1.kunde.de", "acme", "hmac-sha256",
			[]byte{1, 2, 3}, true
		w.UpdatedAt = now.Add(time.Minute)
		if err := db.UpdateEdgeWildcard(acme, w); err != nil {
			t.Fatal(err)
		}
		if err := db.SetEdgeWildcardCheck(ctx, "w1", `{"ok":true}`); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetEdgeWildcard(acme, "w1")
		if err != nil || got.Method != WildcardRFC2136 || got.TenantID != "default" || string(got.RFCSecret) != "\x01\x02\x03" || !got.Enabled ||
			got.LastCheck != `{"ok":true}` || !got.UpdatedAt.Equal(now.Add(time.Minute)) || got.RFCServer != "ns1.kunde.de" {
			t.Fatalf("%+v %v", got, err)
		}
		if _, err := db.GetEdgeWildcard(WithTenant(ctx, "other"), "w1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("other tenant sees it: %v", err)
		}
		if l, _ := db.ListEdgeWildcards(WithTenant(ctx, "other")); len(l) != 0 {
			t.Fatal("listed for another tenant")
		}
		if l, _ := db.ListEdgeWildcards(ctx); len(l) != 1 {
			t.Fatal("unscoped list")
		}
		if err := db.DeleteEdgeWildcard(WithTenant(ctx, "other"), "w1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete from another tenant: %v", err)
		}
		if err := db.DeleteEdgeWildcard(acme, "w1"); err != nil {
			t.Fatal(err)
		}
	})
}
