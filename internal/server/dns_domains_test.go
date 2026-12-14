package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/proxy"
	"github.com/callmetechie/con10er/internal/store"
)

func TestRecordsForZoneTunnel(t *testing.T) {
	got := RecordsForZone("apps.example.de", "203.0.113.10", "", []RouteHost{
		{Hostname: "cloud.apps.example.de", Project: "nextcloud", CNAME: "abc.cfargotunnel.com"},
	})
	if len(got) != 1 || got[0].Type != "CNAME" || got[0].Value != "abc.cfargotunnel.com." || got[0].Name != "cloud" {
		t.Fatalf("records: %+v", got)
	}
}

// TestDNSDomainsWiring: stack domains (M26) use the DNS module (M28): own
// zones count as set and need no step for a person, provider zones with a
// token get their records set by CON10ER, stored host addresses and tunnels
// (M29) shape the records of authoritative zones.
func TestDNSDomainsWiring(t *testing.T) {
	e, _, prov := dnsEnv(t)
	ctx := context.Background()
	admin := e.admin()
	now := time.Now()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-far", Name: "srv-far", Kind: store.EnvironmentAgent, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := e.db.CreateStack(ctx, store.Stack{ID: "st-shop", EnvironmentID: "env-local", Name: "shop-prod", CreatedAt: now,
		CreatedBy: "admin", DraftCompose: domainsTestCompose}); err != nil {
		t.Fatal(err)
	}
	var z api.DnsZone
	if code := admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: "apps.example.de", Mode: api.DnsZoneModeAuthoritative}, &z); code != 201 {
		t.Fatalf("zone: %d", code)
	}
	e.h.syncDNS(ctx)

	// Authoritative zone: records are automatic, the plan has no step for a person.
	body := map[string]any{"domain": "shop.apps.example.de", "addresses": map[string]any{"ipv4": "203.0.113.10"}}
	var p api.StackDomainProposal
	if code := admin.do("POST", "/stacks/st-shop/domains/proposal", body, &p); code != 200 {
		t.Fatalf("proposal: %d", code)
	}
	if !deref(p.DnsRecordsAutomatic) || deref(p.DnsZoneId) != z.Id || deref(p.ZoneProvider) != "con10er" {
		t.Fatalf("proposal zone: %+v %v %v", p.DnsRecordsAutomatic, p.DnsZoneId, p.ZoneProvider)
	}
	plan := map[string]any{"domain": "shop.apps.example.de", "apply": "plan", "addresses": map[string]any{"ipv4": "203.0.113.10"}}
	var res api.StackDomainApplyResult
	if code := admin.do("POST", "/stacks/st-shop/domains", plan, &res); code != 202 || res.Approval == nil {
		t.Fatalf("plan: %d", code)
	}
	if res.Approval.Steps[0].Tool != toolDomainsRoutes {
		t.Fatalf("first step %s", res.Approval.Steps[0].Tool)
	}
	// Once the route exists, CON10ER's own record answers: "ok" without any resolver.
	route := store.ProxyRoute{ID: "r-web", EnvironmentID: "env-local", Kind: proxy.KindHTTP, Hostname: "shop.apps.example.de",
		TargetKind: proxy.TargetService, TargetProject: "shop-prod", TargetService: "web", TargetPort: 80, TLSMode: "auto", Options: "{}",
		Enabled: true, Source: "stack", CreatedAt: now, UpdatedAt: now}
	if err := e.db.CreateProxyRoute(ctx, route); err != nil {
		t.Fatal(err)
	}
	body["refresh"] = true
	if code := admin.do("POST", "/stacks/st-shop/domains/proposal", body, &p); code != 200 {
		t.Fatalf("proposal: %d", code)
	}
	if web := svcOf(t, p, "web"); web.Dns == nil || web.Dns.Status != "ok" || deref(web.Dns.ZoneMode) != "authoritative" {
		t.Fatalf("web dns: %+v", web.Dns)
	}

	// Provider zone with a token: missing records are set by CON10ER.
	in := api.DnsZoneInput{Name: "example.org", Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderHetzner), Token: ptr("good-token")}
	if code := admin.do("POST", "/dns/zones", in, nil); code != 201 {
		t.Fatalf("provider zone: %d", code)
	}
	body = map[string]any{"domain": "shop.example.org", "addresses": map[string]any{"ipv4": "203.0.113.10"}}
	p = api.StackDomainProposal{}
	if code := admin.do("POST", "/stacks/st-shop/domains/proposal", body, &p); code != 200 || !deref(p.DnsCanSet) || deref(p.DnsRecordsAutomatic) {
		t.Fatalf("provider proposal: %d %v %v %v %v", code, deref(p.DnsCanSet), deref(p.DnsRecordsAutomatic), deref(p.DnsZoneMode), deref(p.Zone))
	}
	plan["domain"] = "shop.example.org"
	res = api.StackDomainApplyResult{}
	if code := admin.do("POST", "/stacks/st-shop/domains", plan, &res); code != 202 || res.Approval.Steps[0].Tool != toolDomainsDNS {
		t.Fatalf("provider plan: %d %+v", code, res.Approval)
	}
	var recs []api.DomainDnsRecord
	if code := admin.do("POST", "/stacks/st-shop/domains/dns-records", body, &recs); code != 200 || len(recs) == 0 {
		t.Fatalf("set records: %d %v", code, recs)
	}
	prov.mu.Lock()
	got, wild := prov.recs["shop A"], prov.recs["*.shop A"]
	prov.mu.Unlock()
	if len(got) != 1 || got[0] != "203.0.113.10" || len(wild) != 1 {
		t.Fatalf("provider records: %v", prov.recs)
	}
	viewer := e.userWithRole(admin, "viewer-dd", "viewer")
	if code := viewer.do("POST", "/stacks/st-shop/domains/dns-records", body, nil); code != 403 {
		t.Fatalf("viewer: %d", code)
	}

	// Agent host: stored public addresses make its names answerable.
	far := route
	far.ID, far.EnvironmentID, far.Hostname, far.TargetProject = "r-far", "env-far", "wiki.apps.example.de", "wiki"
	if err := e.db.CreateProxyRoute(ctx, far); err != nil {
		t.Fatal(err)
	}
	hosts, _ := e.h.proxyRouteHosts(ctx)
	for _, rh := range hosts {
		if rh.Hostname == "wiki.apps.example.de" {
			t.Fatal("agent host without address must stay out")
		}
	}
	if code := admin.do("PUT", "/environments/env-far/proxy/addresses", map[string]any{"ipv4": "198.51.100.7"}, nil); code != 200 {
		t.Fatalf("addresses: %d", code)
	}
	if a, ok := e.h.ownZoneAnswer(ctx, "wiki.apps.example.de"); !ok || len(a.IPv4) != 1 || a.IPv4[0] != "198.51.100.7" {
		t.Fatalf("agent record: %+v %v", a, ok)
	}

	// Tunnel on the agent host: a CNAME, and a warning because the zone is not at Cloudflare.
	if err := e.db.PutProxyTunnel(ctx, store.ProxyTunnel{EnvironmentID: "env-far", Enabled: true, Provider: "cloudflare", Mode: "token",
		TunnelID: "abc", State: "running", CreatedBy: "admin", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	hosts, _ = e.h.proxyRouteHosts(ctx)
	var cname string
	for _, rh := range hosts {
		if rh.Hostname == "wiki.apps.example.de" {
			cname = rh.CNAME
		}
	}
	if cname != "abc.cfargotunnel.com" {
		t.Fatalf("tunnel cname: %q", cname)
	}
	var routes []api.ProxyRoute
	if code := admin.do("GET", "/proxy/routes?dns=true", nil, &routes); code != 200 {
		t.Fatalf("routes: %d", code)
	}
	for _, r := range routes {
		if r.Hostname == "wiki.apps.example.de" {
			if r.Dns == nil || !deref(r.Dns.Tunnel) || !strings.Contains(deref(r.Dns.Warning), "Cloudflare") {
				t.Fatalf("tunnel dns: %+v", r.Dns)
			}
		}
	}
	var phs []api.ProxyHost
	if code := admin.do("GET", "/proxy/hosts", nil, &phs); code != 200 {
		t.Fatalf("hosts: %d", code)
	}
	for _, ph := range phs {
		if ph.EnvironmentId == "env-far" && (ph.Addresses == nil || deref(ph.Addresses.Ipv4) != "198.51.100.7" || deref(ph.Addresses.Guessed)) {
			t.Fatalf("host addresses: %+v", ph.Addresses)
		}
	}
}
