package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestProxyStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "lokal", Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetProxyHost(ctx, "e1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing host: %v", err)
		}
		if err := db.PutProxyHost(ctx, ProxyHost{EnvironmentID: "e1", Enabled: true, HTTPPort: 80, HTTPSPort: 443}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetProxyHostState(ctx, "e1", "running", "", "abc"); err != nil {
			t.Fatal(err)
		}
		if err := db.PutProxyHost(ctx, ProxyHost{EnvironmentID: "e1", Enabled: true, HTTPPort: 8080, HTTPSPort: 8443}); err != nil {
			t.Fatal(err)
		}
		h, err := db.GetProxyHost(ctx, "e1")
		if err != nil || h.HTTPPort != 8080 || h.State != "pending" || h.ConfigHash != "abc" || h.AppliedAt == nil {
			t.Fatalf("host %+v %v", h, err)
		}

		r := ProxyRoute{ID: "r1", EnvironmentID: "e1", Kind: "http", Hostname: "shop.example.de", TargetKind: "service", TargetProject: "shop",
			TargetService: "web", TargetPort: 8080, TLSMode: "auto", BasicAuth: []byte{1, 2}, Enabled: true, Source: "manual",
			CreatedAt: now, UpdatedAt: now}
		if err := db.CreateProxyRoute(ctx, r); err != nil {
			t.Fatal(err)
		}
		dup := r
		dup.ID = "r2"
		if err := db.CreateProxyRoute(ctx, dup); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate: %v", err)
		}
		dup.PathPrefix = "/api"
		if err := db.CreateProxyRoute(ctx, dup); err != nil {
			t.Fatal(err)
		}
		r.Hostname, r.UpdatedAt = "www.example.de", now.Add(time.Minute)
		if err := db.UpdateProxyRoute(ctx, r); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetProxyRoute(ctx, "r1")
		if err != nil || got.Hostname != "www.example.de" || got.Options != "{}" || len(got.BasicAuth) != 2 || !got.UpdatedAt.Equal(now.Add(time.Minute)) {
			t.Fatalf("route %+v %v", got, err)
		}
		list, err := db.ListProxyRoutes(ctx, "e1")
		if err != nil || len(list) != 2 || list[0].ID != "r2" {
			t.Fatalf("list %+v %v", list, err)
		}

		na := now.Add(60 * 24 * time.Hour)
		if err := db.PutProxyCertificate(ctx, ProxyCertificate{EnvironmentID: "e1", Name: "*.example.de", SANs: []string{"example.de"},
			NotAfter: &na, Resolver: "le-dns-x"}); err != nil {
			t.Fatal(err)
		}
		certs, err := db.ListProxyCertificates(ctx, "")
		if err != nil || len(certs) != 1 || certs[0].SANs[0] != "example.de" || !certs[0].NotAfter.Equal(na) {
			t.Fatalf("certs %+v %v", certs, err)
		}

		if err := db.PutACMEDNSProvider(ctx, ACMEDNSProvider{ID: "p1", Zone: "example.de", Provider: "hetzner", Credentials: []byte("x")}); err != nil {
			t.Fatal(err)
		}
		if err := db.PutACMEDNSProvider(ctx, ACMEDNSProvider{ID: "p2", Zone: "example.de", Provider: "cloudflare", Credentials: []byte("y")}); err != nil {
			t.Fatal(err)
		}
		provs, err := db.ListACMEDNSProviders(ctx)
		if err != nil || len(provs) != 1 || provs[0].ID != "p1" || provs[0].Provider != "cloudflare" {
			t.Fatalf("providers %+v %v", provs, err)
		}
		if err := db.DeleteACMEDNSProvider(ctx, "p1"); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteProxyRoute(ctx, "nope"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete missing: %v", err)
		}
		// Removing the environment removes its proxy data.
		if err := db.DeleteEnvironment(ctx, "e1"); err != nil {
			t.Fatal(err)
		}
		if list, _ := db.ListProxyRoutes(ctx, ""); len(list) != 0 {
			t.Fatalf("routes left: %d", len(list))
		}
	})
}
