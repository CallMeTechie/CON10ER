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
		for _, id := range []string{"e1", "e2"} {
			if err := db.CreateEnvironment(ctx, Environment{ID: id, Name: id, Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		r := ProxyRoute{ID: "r1", EnvironmentID: "e1", Kind: "http", Hostname: "shop.example.de", TargetKind: "service", TargetProject: "shop",
			TargetService: "web", TargetPort: 8080, TLSMode: "auto", RouteLogin: true, Enabled: true, Source: "manual",
			CreatedAt: now, UpdatedAt: now}
		if err := db.CreateProxyRoute(ctx, r); err != nil {
			t.Fatal(err)
		}
		// Hostnames are unique over all hosts (one public entrance).
		dup := r
		dup.ID, dup.EnvironmentID = "r2", "e2"
		if err := db.CreateProxyRoute(ctx, dup); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate on another host: %v", err)
		}
		dup.PathPrefix, dup.StripPrefix = "/api", true
		if err := db.CreateProxyRoute(ctx, dup); err != nil {
			t.Fatal(err)
		}
		if got, err := db.GetProxyRoute(ctx, "r2"); err != nil || !got.StripPrefix || got.PathPrefix != "/api" {
			t.Fatalf("strip prefix: %+v %v", got, err)
		}
		dup.StripPrefix, dup.UpdatedAt = false, now.Add(time.Second)
		if err := db.UpdateProxyRoute(ctx, dup); err != nil {
			t.Fatal(err)
		}
		if got, err := db.GetProxyRoute(ctx, "r2"); err != nil || got.StripPrefix {
			t.Fatalf("strip prefix after update: %+v %v", got, err)
		}
		// TCP entry ports too; the same hostname as an HTTP route is fine.
		tcp := ProxyRoute{ID: "t1", EnvironmentID: "e1", Kind: "tcp", Hostname: "shop.example.de", EntryPort: 2222, TargetKind: "service",
			TargetProject: "git", TargetService: "ssh", TargetPort: 22, TLSMode: "none", Enabled: true, Source: "manual", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateProxyRoute(ctx, tcp); err != nil {
			t.Fatal(err)
		}
		tcp2 := tcp
		tcp2.ID, tcp2.EnvironmentID, tcp2.Hostname = "t2", "e2", "other.example.de"
		// Since CON10ER Edge (M30) TCP ports are unique per address: the
		// server checks them for the entrance in use, the database allows both.
		if err := db.CreateProxyRoute(ctx, tcp2); err != nil {
			t.Fatalf("tcp port twice: %v", err)
		}
		_ = db.DeleteProxyRoute(ctx, "t2")
		if err := db.SetProxyRouteSync(ctx, "r1", RouteSync{Status: "conflict", Code: "conflict_domain", Message: "manuell", GCRouteID: 7,
			UIURL: "https://gc/routes/7", SyncedAt: &now}); err != nil {
			t.Fatal(err)
		}
		r.Hostname, r.UpdatedAt, r.RouteLogin = "www.example.de", now.Add(time.Minute), false
		if err := db.UpdateProxyRoute(ctx, r); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetProxyRoute(ctx, "r1")
		if err != nil || got.Hostname != "www.example.de" || got.Options != "{}" || got.RouteLogin || !got.UpdatedAt.Equal(now.Add(time.Minute)) ||
			got.Sync.Status != "pending" || got.Sync.Code != "conflict_domain" || got.Sync.GCRouteID != 7 || got.Sync.Protection != "{}" ||
			got.Sync.SyncedAt == nil {
			t.Fatalf("route %+v %v", got, err)
		}
		list, err := db.ListProxyRoutes(ctx, "e1")
		if err != nil || len(list) != 2 {
			t.Fatalf("list %+v %v", list, err)
		}
		if all, _ := db.ListProxyRoutes(ctx, ""); len(all) != 3 {
			t.Fatalf("all %d", len(all))
		}

		na := now.Add(60 * 24 * time.Hour)
		if err := db.PutProxyCertificate(ctx, ProxyCertificate{Name: "shop.example.de", Status: "valid", Issuer: "Let's Encrypt", NotAfter: &na}); err != nil {
			t.Fatal(err)
		}
		if err := db.PutProxyCertificate(ctx, ProxyCertificate{Name: "shop.example.de", Status: "error", LastError: "x", NotAfter: &na,
			Notified: "failed:1"}); err != nil {
			t.Fatal(err)
		}
		certs, err := db.ListProxyCertificates(ctx)
		if err != nil || len(certs) != 1 || certs[0].Status != "error" || !certs[0].NotAfter.Equal(na) || certs[0].Notified != "failed:1" {
			t.Fatalf("certs %+v %v", certs, err)
		}
		if err := db.DeleteProxyCertificate(ctx, "shop.example.de"); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteProxyRoute(ctx, "nope"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete missing: %v", err)
		}

		// Gateways.
		if _, err := db.GetGatewayHost(ctx, "e1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing gateway: %v", err)
		}
		if err := db.PutGatewayHost(ctx, GatewayHost{EnvironmentID: "e1", Mode: "direct", EndpointHost: "198.51.100.44", EndpointPort: 8443,
			CreatedBy: "admin"}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetGatewayPairing(ctx, "e1", 17, []byte{1, 2, 3}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetGatewayState(ctx, "e1", "running", ""); err != nil {
			t.Fatal(err)
		}
		if err := db.SetGatewayReport(ctx, "e1", "1.60.0", "h1", &now); err != nil {
			t.Fatal(err)
		}
		if err := db.PutGatewayHost(ctx, GatewayHost{EnvironmentID: "e1", Mode: "tunnel"}); err != nil {
			t.Fatal(err)
		}
		g, err := db.GetGatewayHost(ctx, "e1")
		if err != nil || g.Mode != "tunnel" || g.State != "pending" || g.GCGatewayID != 17 || len(g.EnvSecret) != 3 || g.Version != "1.60.0" ||
			g.LastSeen == nil || !g.LastSeen.Equal(now) || g.CreatedBy != "admin" || g.AppliedAt == nil {
			t.Fatalf("gateway %+v %v", g, err)
		}
		if gs, err := db.ListGatewayHosts(ctx); err != nil || len(gs) != 1 {
			t.Fatalf("gateways %+v %v", gs, err)
		}
		if err := db.SetGatewayPairing(ctx, "e1", 0, nil); err != nil {
			t.Fatal(err)
		}
		if g, _ := db.GetGatewayHost(ctx, "e1"); g.EnvSecret != nil || g.GCGatewayID != 0 {
			t.Fatalf("pairing kept %+v", g)
		}
		if err := db.SetGatewayState(ctx, "nope", "x", ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("state of missing: %v", err)
		}

		// Removing an environment removes its routes and its gateway.
		if err := db.DeleteEnvironment(ctx, "e1"); err != nil {
			t.Fatal(err)
		}
		if list, _ := db.ListProxyRoutes(ctx, "e1"); len(list) != 0 {
			t.Fatalf("routes left: %d", len(list))
		}
		if _, err := db.GetGatewayHost(ctx, "e1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("gateway left: %v", err)
		}
	})
}
