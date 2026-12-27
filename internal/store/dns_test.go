package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestDNSZonesAndRecords(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		z := DNSZone{ID: "z1", Name: "apps.example.de", Mode: DNSModeAuthoritative, State: DNSStateSetup, WildcardNames: []string{"*"},
			TargetIPv4: "203.0.113.10", TTL: 300, SecondaryIPs: []string{"198.51.100.20"}, TransferTSIG: true, Notify: true,
			TSIGSecret: []byte{1, 2}, CreatedBy: "admin", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateDNSZone(ctx, z); err != nil {
			t.Fatal(err)
		}
		dup := z
		dup.ID = "z2"
		if err := db.CreateDNSZone(ctx, dup); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate name: %v", err)
		}
		got, err := db.GetDNSZone(ctx, "z1")
		if err != nil || got.Name != z.Name || !slices.Equal(got.SecondaryIPs, z.SecondaryIPs) || !slices.Equal(got.TSIGSecret, z.TSIGSecret) ||
			got.Token != nil || !got.TransferTSIG || got.AssistantNames || got.TokenCheckedAt != nil {
			t.Fatalf("get: %+v %v", got, err)
		}
		got.Mode, got.Provider, got.Token, got.TokenOK, got.TokenCheckedAt = DNSModeProvider, "hetzner", []byte{9}, true, &now
		got.State, got.DynDNS, got.AssistantNames = DNSStateActive, true, true
		if err := db.UpdateDNSZone(ctx, got); err != nil {
			t.Fatal(err)
		}
		if err := db.SetDNSZoneSerial(ctx, "z1", 2026121401, "abc"); err != nil {
			t.Fatal(err)
		}
		if err := db.SetDNSZoneStatus(ctx, "z1", "last_transfer", `{"ip":"198.51.100.20"}`); err != nil {
			t.Fatal(err)
		}
		if err := db.SetDNSZoneStatus(ctx, "z1", "name", "x"); err == nil {
			t.Fatal("unknown status field accepted")
		}
		list, err := db.ListDNSZones(ctx)
		if err != nil || len(list) != 1 || list[0].Serial != 2026121401 || list[0].ContentHash != "abc" || !slices.Equal(list[0].Token, []byte{9}) ||
			list[0].TokenCheckedAt == nil || list[0].LastTransfer == "" || !list[0].AssistantNames || list[0].Mode != DNSModeProvider {
			t.Fatalf("list: %+v %v", list, err)
		}

		exp := now.Add(-time.Minute)
		for _, r := range []DNSRecord{
			{ID: "r1", ZoneID: "z1", Name: "grafana", Type: "A", Value: "203.0.113.20", Source: DNSSourceManual, CreatedBy: "a", CreatedAt: now},
			{ID: "r2", ZoneID: "z1", Name: "_acme-challenge.git", Type: "TXT", Value: "abc", Source: "temp", CreatedBy: "a", CreatedAt: now, ExpiresAt: &exp},
			{ID: "r3", ZoneID: "z1", Name: "_acme-challenge.git", Type: "TXT", Value: "def", Source: "temp", CreatedBy: "a", CreatedAt: now},
		} {
			if err := db.CreateDNSRecord(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
		if n, err := db.DeleteExpiredDNSRecords(ctx, now); err != nil || n != 1 {
			t.Fatalf("expired: %d %v", n, err)
		}
		if n, err := db.DeleteDNSRecordsWhere(ctx, "z1", "_acme-challenge.git", "TXT", "temp", ""); err != nil || n != 1 {
			t.Fatalf("where: %d %v", n, err)
		}
		recs, err := db.ListDNSRecords(ctx, "z1")
		if err != nil || len(recs) != 1 || recs[0].ID != "r1" {
			t.Fatalf("records: %+v %v", recs, err)
		}
		if err := db.DeleteDNSZone(ctx, "z1"); err != nil {
			t.Fatal(err)
		}
		if recs, _ := db.ListDNSRecords(ctx, ""); len(recs) != 0 {
			t.Fatalf("records survived the zone: %v", recs)
		}
		if _, err := db.GetDNSRecord(ctx, "r1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("get deleted: %v", err)
		}
	})
}
