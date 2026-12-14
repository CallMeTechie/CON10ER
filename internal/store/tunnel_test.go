package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestProxyTunnelStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "nas-keller", Kind: EnvironmentLocal, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetProxyTunnel(ctx, "e1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing tunnel: %v", err)
		}
		tun := ProxyTunnel{EnvironmentID: "e1", Enabled: true, Mode: "token", Token: []byte{1, 2, 3}, AccountID: "acc", TunnelID: "tid",
			CreatedBy: "admin"}
		if err := db.PutProxyTunnel(ctx, tun); err != nil {
			t.Fatal(err)
		}
		if err := db.SetProxyTunnelState(ctx, "e1", "running", "", "h1"); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetProxyTunnel(ctx, "e1")
		if err != nil || got.Provider != "cloudflare" || got.State != "running" || string(got.Token) != "\x01\x02\x03" || got.AppliedAt == nil ||
			got.DNSRecords == nil && len(got.DNSRecords) != 0 || got.CreatedBy != "admin" {
			t.Fatalf("tunnel %+v %v", got, err)
		}
		recs := []TunnelDNSRecord{{ZoneID: "z", RecordID: "r", Hostname: "app.example.de"}}
		if err := db.SetProxyTunnelRemote(ctx, "e1", "tid2", []byte{9}, recs); err != nil {
			t.Fatal(err)
		}
		// Changing the wish resets the state.
		got, _ = db.GetProxyTunnel(ctx, "e1")
		if got.TunnelID != "tid2" || len(got.DNSRecords) != 1 || got.DNSRecords[0].Hostname != "app.example.de" {
			t.Fatalf("remote %+v", got)
		}
		got.Enabled = false
		if err := db.PutProxyTunnel(ctx, got); err != nil {
			t.Fatal(err)
		}
		list, err := db.ListProxyTunnels(ctx)
		if err != nil || len(list) != 1 || list[0].Enabled || list[0].State != "pending" || len(list[0].DNSRecords) != 1 {
			t.Fatalf("list %+v %v", list, err)
		}
		if err := db.DeleteProxyTunnel(ctx, "e1"); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteProxyTunnel(ctx, "e1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete twice: %v", err)
		}
	})
}
