package server

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/store"
)

// TestEdgeStackDomainAliases: "Domain zuweisen" with CON10ER Edge as the
// entrance writes routes that Edge serves, including additional hostnames
// that redirect to the main one.
func TestEdgeStackDomainAliases(t *testing.T) {
	dc := dockerClient(t)
	httpPort, tlsPort := edgeFreePort(t), edgeFreePort(t)
	e := newEnvWith(t, func(o *Options) {
		o.Gateway.Interval, o.Edge.Interval = -1, 200*time.Millisecond
		o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:"+strconv.Itoa(httpPort), "127.0.0.1:"+strconv.Itoa(tlsPort)
		o.PublicURL = "http://con10er.test"
		o.Edge.ServerIPs = []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	})
	project, _ := edgeTestService(t, dc, "c10w4e-alias", "alias-ok")
	ctx := context.Background()
	if err := e.db.CreateStack(ctx, store.Stack{ID: "st-alias", EnvironmentID: "env-local", Name: project, CreatedAt: time.Now(),
		CreatedBy: "admin", DraftCompose: "services:\n  web:\n    image: busybox:1.37\n    expose: [\"8080\"]\n"}); err != nil {
		t.Fatal(err)
	}
	e.h.registerDNSResolver(&fakeDNS{m: map[string]domains.Answer{}})
	admin := e.admin()
	if code := admin.do("PUT", "/ingress", api.IngressInput{Mode: "edge"}, nil); code != 200 {
		t.Fatalf("ingress: %d", code)
	}
	choice := map[string]any{"service": "web", "mode": "main", "port": 8080,
		"aliases": []string{"WWW.shop-alias.test", "shop-alias.example"}, "redirectAliases": true}
	body := map[string]any{"domain": "shop-alias.test", "services": []any{choice}, "deploy": false}
	var p api.StackDomainProposal
	if code := admin.do("POST", "/stacks/st-alias/domains/proposal", body, &p); code != 200 {
		t.Fatalf("proposal: %d", code)
	}
	web := svcOf(t, p, "web")
	if deref((*string)(p.Ingress)) != "edge" || p.GatecontrolConnected || web.Aliases == nil ||
		!slices.Equal(*web.Aliases, []string{"www.shop-alias.test", "shop-alias.example"}) || !deref(web.RedirectAliases) {
		t.Fatalf("proposal: %v %+v", p.Ingress, web)
	}
	if !slices.Contains(p.Preview.Certificates, "shop-alias.example") {
		t.Errorf("alias certificate missing: %v", p.Preview.Certificates)
	}
	if code := admin.do("POST", "/stacks/st-alias/domains", body, nil); code != 200 && code != 202 {
		t.Fatalf("apply: %d", code)
	}
	list, _ := e.db.ListProxyRoutes(ctx, "env-local")
	if len(list) != 1 || list[0].Hostname != "shop-alias.test" {
		t.Fatalf("routes: %+v", list)
	}
	var route api.ProxyRoute
	if code := admin.do("GET", "/proxy/routes/"+list[0].ID, nil, &route); code != 200 || route.Aliases == nil || len(*route.Aliases) != 2 {
		t.Fatalf("route: %d %+v", code, route.Aliases)
	}
	// Edge serves the route (applied) and redirects the aliases with 301.
	waitFor(t, func() bool {
		got, _ := e.db.GetProxyRoute(ctx, list[0].ID)
		return got.Sync.Status == "applied"
	})
	ec := newEdgeClient(t, "127.0.0.1", httpPort, nil)
	waitFor(t, func() bool {
		code, _, h := ec.get("http://www.shop-alias.test/a?b=1")
		return code == 301 && h.Get("Location") == "https://shop-alias.test:"+strconv.Itoa(tlsPort)+"/a?b=1"
	})
	// An alias may not be the hostname of another route.
	other := map[string]any{"environmentId": "env-local", "kind": "http", "hostname": "shop-alias.example", "tls": "none",
		"target": map[string]any{"kind": "service", "project": project, "service": "web", "port": 8080}}
	if code := admin.do("POST", "/proxy/routes", other, nil); code != 409 {
		t.Fatalf("other route: %d", code)
	}
}
