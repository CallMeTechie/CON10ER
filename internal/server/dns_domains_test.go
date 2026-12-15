package server

import (
	"context"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// TestDNSDomainsWiring: stack domains (M26) use the DNS module (M28): own
// zones count as set and need no step for a person, provider zones with a
// token get their records set by CON10ER; all records point to GateControl.
func TestDNSDomainsWiring(t *testing.T) {
	e, _, prov := dnsEnv(t)
	e.h.opts.Gateway.Interval = -1
	ctx := context.Background()
	admin := e.admin()
	now := time.Now()
	if err := e.db.CreateStack(ctx, store.Stack{ID: "st-shop", EnvironmentID: "env-local", Name: "shop-prod", CreatedAt: now,
		CreatedBy: "admin", DraftCompose: domainsTestCompose}); err != nil {
		t.Fatal(err)
	}
	connectFakeGC(t, admin)
	e.h.gc.wg.Wait()
	var z api.DnsZone
	if code := admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: "apps.example.de", Mode: api.DnsZoneModeAuthoritative}, &z); code != 201 {
		t.Fatalf("zone: %d", code)
	}
	e.h.syncDNS(ctx)

	// Authoritative zone: records are automatic, the plan has no step for a person.
	body := map[string]any{"domain": "shop.apps.example.de"}
	var p api.StackDomainProposal
	if code := admin.do("POST", "/stacks/st-shop/domains/proposal", body, &p); code != 200 {
		t.Fatalf("proposal: %d", code)
	}
	if !deref(p.DnsRecordsAutomatic) || deref(p.DnsZoneId) != z.Id || deref(p.ZoneProvider) != "con10er" || !p.GatecontrolConnected ||
		deref(p.Addresses.Ipv4) != "203.0.113.5" || p.Gateway == nil || p.Gateway.Configured {
		t.Fatalf("proposal zone: %+v", p)
	}
	plan := map[string]any{"domain": "shop.apps.example.de", "apply": "plan"}
	var res api.StackDomainApplyResult
	if code := admin.do("POST", "/stacks/st-shop/domains", plan, &res); code != 202 || res.Approval == nil {
		t.Fatalf("plan: %d", code)
	}
	// The host has no gateway yet: it is set up first.
	if res.Approval.Steps[0].Tool != "gateway_setup" || res.Approval.Steps[1].Tool != toolDomainsRoutes ||
		res.Approval.Steps[1].Summary == "" {
		t.Fatalf("first steps %s %s", res.Approval.Steps[0].Tool, res.Approval.Steps[1].Tool)
	}
	// Once the route exists, CON10ER's own record answers: "ok" without any resolver.
	route := store.ProxyRoute{ID: "r-web", EnvironmentID: "env-local", Kind: routes.KindHTTP, Hostname: "shop.apps.example.de",
		TargetKind: routes.TargetService, TargetProject: "shop-prod", TargetService: "web", TargetPort: 80, TLSMode: "auto", Options: "{}",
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

	// Provider zone with a token: missing records are set by CON10ER, pointing to GateControl.
	in := api.DnsZoneInput{Name: "example.org", Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderHetzner), Token: ptr("good-token")}
	if code := admin.do("POST", "/dns/zones", in, nil); code != 201 {
		t.Fatalf("provider zone: %d", code)
	}
	body = map[string]any{"domain": "shop.example.org"}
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
	if len(got) != 1 || got[0] != "203.0.113.5" || len(wild) != 1 {
		t.Fatalf("provider records: %v", prov.recs)
	}
	viewer := e.userWithRole(admin, "viewer-dd", "viewer")
	if code := viewer.do("POST", "/stacks/st-shop/domains/dns-records", body, nil); code != 403 {
		t.Fatalf("viewer: %d", code)
	}
}
