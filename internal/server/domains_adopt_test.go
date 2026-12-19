package server

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/store"
)

const adoptTestCompose = `services:
  relay:
    image: ghcr.io/acme/relay:1
    ports:
      - "8080:8080"
  redis:
    image: redis:7.4
`

// TestAdoptExistingStackRoutes: a route created with the routes API for a
// stack (no saved domain decision) shows in the stack list and the Domains
// tab as the stack's domain; taking it over saves a decision from which
// applying the domain rebuilds exactly the same route (no new route, no
// change of compose.yaml, aliases and route settings kept).
func TestAdoptExistingStackRoutes(t *testing.T) {
	for _, source := range []string{"stack", "manual"} {
		t.Run(source, func(t *testing.T) { testAdoptRoutes(t, source) })
	}
}

func testAdoptRoutes(t *testing.T, source string) {
	e := newEnvWith(t, func(o *Options) { o.Gateway.Interval = -1 })
	ctx := context.Background()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-ad", Name: "srv-ad", Kind: store.EnvironmentAgent,
		CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := e.db.CreateStack(ctx, store.Stack{ID: "st-ad", EnvironmentID: "env-ad", Name: "relay-ad", CreatedAt: time.Now(),
		CreatedBy: "admin", DraftCompose: adoptTestCompose}); err != nil {
		t.Fatal(err)
	}
	e.h.registerDNSResolver(&fakeDNS{m: map[string]domains.Answer{}})
	admin := e.admin()

	aliases := []string{"s1.support.adopt.test", "s2.support.adopt.test", "s3.support.adopt.test", "s4.support.adopt.test",
		"s5.support.adopt.test"}
	in := api.ProxyRouteInput{EnvironmentId: "env-ad", Kind: "http", Hostname: "support.adopt.test",
		Target: api.ProxyRouteTarget{Kind: "service", Project: ptr("relay-ad"), Service: ptr("relay"), Port: ptr(8080)},
		Source: ptr(source), Enabled: ptr(true), Aliases: ptr(aliases), RedirectAliases: ptr(false),
		RateLimit: ptr(120), Hsts: ptr(false)}
	var created api.ProxyRoute
	if code := admin.do("POST", "/proxy/routes", in, &created); code != 201 && code != 200 {
		t.Fatalf("create route: %d", code)
	}
	before, err := e.db.GetProxyRoute(ctx, created.Id)
	if err != nil {
		t.Fatal(err)
	}
	certsBefore, _ := e.db.ListProxyCertificates(ctx)

	// Stack list: the route names the domain, aliases count as more.
	var list []api.StackSummary
	if code := admin.do("GET", "/environments/env-ad/stacks", nil, &list); code != 200 {
		t.Fatalf("list: %d", code)
	}
	i := slices.IndexFunc(list, func(s api.StackSummary) bool { return s.Name == "relay-ad" })
	if i < 0 || deref(list[i].Domain) != "support.adopt.test" || deref(list[i].DomainMore) != 5 || !deref(list[i].DomainAdoptable) {
		t.Fatalf("summary: %+v", list)
	}

	// Domains tab: the existing route is the current state.
	var p api.StackDomainProposal
	if code := admin.do("GET", "/stacks/st-ad/domains", nil, &p); code != 200 {
		t.Fatalf("get: %d", code)
	}
	if p.Configured || deref(p.AdoptDomain) != "support.adopt.test" || p.AdoptError != nil || p.Domain != "support.adopt.test" ||
		p.ExistingRoutes == nil || len(*p.ExistingRoutes) != 1 || len((*p.ExistingRoutes)[0].Aliases) != 5 {
		t.Fatalf("proposal: configured=%v adopt=%v err=%v domain=%s routes=%+v", p.Configured, p.AdoptDomain, p.AdoptError, p.Domain,
			p.ExistingRoutes)
	}
	if relay := svcOf(t, p, "relay"); relay.Mode != "main" || deref(relay.RouteId) != created.Id || relay.Aliases == nil ||
		len(*relay.Aliases) != 5 {
		t.Fatalf("relay: %+v", relay)
	}
	if redis := svcOf(t, p, "redis"); redis.Mode != "internal" {
		t.Fatalf("redis: %+v", redis)
	}

	// Take over.
	var adopted api.StackDomainProposal
	if code := admin.do("POST", "/stacks/st-ad/domains/adopt", nil, &adopted); code != 200 {
		t.Fatalf("adopt: %d", code)
	}
	if !adopted.Configured || adopted.Domain != "support.adopt.test" {
		t.Fatalf("adopted: %+v", adopted)
	}
	if code := admin.do("POST", "/stacks/st-ad/domains/adopt", nil, nil); code != 409 {
		t.Fatalf("adopt twice: %d", code)
	}
	sd, err := e.db.GetStackDomain(ctx, "st-ad")
	if err != nil || sd.Domain != "support.adopt.test" {
		t.Fatalf("decision: %+v %v", sd, err)
	}
	unchanged := func(stage string) {
		t.Helper()
		rs, _ := e.db.ListProxyRoutes(ctx, "env-ad")
		if len(rs) != 1 || rs[0].ID != before.ID || rs[0].Source != "stack" || !sameRoute(rs[0], before) {
			t.Fatalf("%s: routes changed: %+v (before %+v)", stage, rs, before)
		}
		if certs, _ := e.db.ListProxyCertificates(ctx); len(certs) != len(certsBefore) {
			t.Fatalf("%s: certificates changed", stage)
		}
		st, _ := e.db.GetStack(ctx, "st-ad")
		if st.DraftCompose != adoptTestCompose {
			t.Fatalf("%s: compose changed:\n%s", stage, st.DraftCompose)
		}
	}
	unchanged("adopt")
	list = nil
	if code := admin.do("GET", "/environments/env-ad/stacks", nil, &list); code != 200 {
		t.Fatalf("list: %d", code)
	}
	i = slices.IndexFunc(list, func(s api.StackSummary) bool { return s.Name == "relay-ad" })
	if deref(list[i].Domain) != "support.adopt.test" || list[i].DomainAdoptable != nil {
		t.Fatalf("summary after adopt: %+v", list[i])
	}

	// Applying the domain now rebuilds the same route.
	var res api.StackDomainApplyResult
	if code := admin.do("POST", "/stacks/st-ad/domains", map[string]any{"domain": "support.adopt.test", "deploy": false}, &res); code != 202 {
		t.Fatalf("apply: %d", code)
	}
	if res.ComposeChanged || len(res.Routes) != 1 || res.Routes[0].Id != before.ID {
		t.Fatalf("apply result: %+v", res)
	}
	unchanged("apply")
	p = api.StackDomainProposal{}
	if code := admin.do("GET", "/stacks/st-ad/domains", nil, &p); code != 200 {
		t.Fatalf("get: %d", code)
	}
	if !p.Configured || len(p.Preview.RemovedRoutes) != 0 || p.Preview.ComposeChanged {
		t.Fatalf("after apply: %+v", p.Preview)
	}
}

// TestAdoptRoutesRefused: routes that do not form one domain are shown
// but cannot be taken over.
func TestAdoptRoutesRefused(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Gateway.Interval = -1 })
	ctx := context.Background()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-ar", Name: "srv-ar", Kind: store.EnvironmentAgent,
		CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := e.db.CreateStack(ctx, store.Stack{ID: "st-ar", EnvironmentID: "env-ar", Name: "relay-ar", CreatedAt: time.Now(),
		CreatedBy: "admin", DraftCompose: adoptTestCompose}); err != nil {
		t.Fatal(err)
	}
	e.h.registerDNSResolver(&fakeDNS{m: map[string]domains.Answer{}})
	admin := e.admin()
	for _, r := range []struct{ host, svc string }{{"one.adopt.test", "relay"}, {"other.example.test", "redis"}} {
		in := api.ProxyRouteInput{EnvironmentId: "env-ar", Kind: "http", Hostname: r.host,
			Target: api.ProxyRouteTarget{Kind: "service", Project: ptr("relay-ar"), Service: ptr(r.svc), Port: ptr(8080)},
			Source: ptr("manual"), Enabled: ptr(true)}
		if code := admin.do("POST", "/proxy/routes", in, nil); code != 201 && code != 200 {
			t.Fatalf("create route: %d", code)
		}
	}
	var p api.StackDomainProposal
	if code := admin.do("GET", "/stacks/st-ar/domains", nil, &p); code != 200 {
		t.Fatalf("get: %d", code)
	}
	if p.AdoptError == nil || p.ExistingRoutes == nil || len(*p.ExistingRoutes) != 2 {
		t.Fatalf("proposal: %+v %+v", p.AdoptError, p.ExistingRoutes)
	}
	if code := admin.do("POST", "/stacks/st-ar/domains/adopt", nil, nil); code != 409 {
		t.Fatalf("adopt: %d", code)
	}
	if _, err := e.db.GetStackDomain(ctx, "st-ar"); !isStoreNotFound(err) {
		t.Fatalf("decision saved: %v", err)
	}
}
