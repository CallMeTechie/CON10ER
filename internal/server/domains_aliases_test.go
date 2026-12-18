package server

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/store"
)

// TestStackDomainKeepsRouteAliases: aliases added directly on a stack's
// route (PUT /proxy/routes/{id}) are written back into the stack's domain
// decision, so applying the domain again (wizard, assistant "domains
// apply") keeps them; aliases of routes from before the write-back are
// adopted; an explicit change in the wizard still wins.
func TestStackDomainKeepsRouteAliases(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Gateway.Interval = -1 })
	ctx := context.Background()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-al", Name: "srv-al", Kind: store.EnvironmentAgent,
		CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := e.db.CreateStack(ctx, store.Stack{ID: "st-al", EnvironmentID: "env-al", Name: "shop-al", CreatedAt: time.Now(),
		CreatedBy: "admin", DraftCompose: domainsTestCompose}); err != nil {
		t.Fatal(err)
	}
	e.h.registerDNSResolver(&fakeDNS{m: map[string]domains.Answer{}})
	admin := e.admin()
	apply := func(body map[string]any) {
		t.Helper()
		body["domain"], body["deploy"] = "shop-al.test", false
		if code := admin.do("POST", "/stacks/st-al/domains", body, nil); code != 202 && code != 200 {
			t.Fatalf("apply: %d", code)
		}
	}
	mainRoute := func() store.ProxyRoute {
		t.Helper()
		list, _ := e.db.ListProxyRoutes(ctx, "env-al")
		for _, r := range list {
			if r.Hostname == "shop-al.test" && r.PathPrefix == "" {
				return r
			}
		}
		t.Fatalf("no route for shop-al.test: %+v", list)
		return store.ProxyRoute{}
	}
	aliasesOf := func(r store.ProxyRoute) ([]string, bool) {
		o := toRoute(r).Options
		return o.Aliases, o.RedirectAliases
	}
	savedAliases := func() []string {
		t.Helper()
		sd, err := e.db.GetStackDomain(ctx, "st-al")
		if err != nil {
			t.Fatal(err)
		}
		var cs []savedChoice
		_ = json.Unmarshal([]byte(sd.Choices), &cs)
		for _, c := range cs {
			if c.Service == "web" && c.Aliases != nil {
				return *c.Aliases
			}
		}
		return nil
	}

	apply(map[string]any{})
	r := mainRoute()
	if a, _ := aliasesOf(r); len(a) != 0 || r.TargetService != "web" {
		t.Fatalf("first apply: %+v", r)
	}

	// Aliases added on the route are written back into the decision.
	var cur api.ProxyRoute
	if code := admin.do("GET", "/proxy/routes/"+r.ID, nil, &cur); code != 200 {
		t.Fatalf("get: %d", code)
	}
	in := api.ProxyRouteInput{EnvironmentId: cur.EnvironmentId, Kind: api.ProxyRouteInputKind(cur.Kind), Hostname: cur.Hostname,
		Target: cur.Target, Tls: (*api.ProxyRouteInputTls)(&cur.Tls), Source: ptr(cur.Source), Enabled: ptr(true),
		Aliases: ptr([]string{"www.shop-al.test", "shop-al.example"}), RedirectAliases: ptr(true)}
	if code := admin.do("PUT", "/proxy/routes/"+r.ID, in, &cur); code != 200 {
		t.Fatalf("put: %d", code)
	}
	if got := savedAliases(); !slices.Equal(got, []string{"www.shop-al.test", "shop-al.example"}) {
		t.Fatalf("decision not updated: %v", got)
	}
	// Applying again (no explicit aliases) keeps them.
	apply(map[string]any{})
	if a, redirect := aliasesOf(mainRoute()); !slices.Equal(a, []string{"www.shop-al.test", "shop-al.example"}) || !redirect {
		t.Fatalf("aliases dropped by apply: %v %v", a, redirect)
	}
	var p api.StackDomainProposal
	if code := admin.do("GET", "/stacks/st-al/domains", nil, &p); code != 200 {
		t.Fatalf("get domain: %d", code)
	}
	if web := svcOf(t, p, "web"); web.Aliases == nil || len(*web.Aliases) != 2 {
		t.Fatalf("wizard does not show the aliases: %+v", web.Aliases)
	}

	// A route from before the write-back: aliases only on the route.
	sd, _ := e.db.GetStackDomain(ctx, "st-al")
	var cs []savedChoice
	_ = json.Unmarshal([]byte(sd.Choices), &cs)
	for i := range cs {
		cs[i].Aliases, cs[i].RedirectAliases = nil, nil
	}
	b, _ := json.Marshal(cs)
	sd.Choices = string(b)
	if err := e.db.PutStackDomain(ctx, sd); err != nil {
		t.Fatal(err)
	}
	legacy := mainRoute()
	o := toRoute(legacy).Options
	o.Aliases, o.RedirectAliases = []string{"alt.shop-al.test"}, false
	raw, _ := json.Marshal(o)
	legacy.Options = string(raw)
	if err := e.db.UpdateProxyRoute(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	apply(map[string]any{})
	if a, _ := aliasesOf(mainRoute()); !slices.Equal(a, []string{"alt.shop-al.test"}) {
		t.Fatalf("legacy aliases dropped: %v", a)
	}

	// The wizard removes them explicitly.
	apply(map[string]any{"services": []any{map[string]any{"service": "web", "mode": "main", "aliases": []string{}}}})
	if a, _ := aliasesOf(mainRoute()); len(a) != 0 {
		t.Fatalf("explicit removal ignored: %v", a)
	}
	apply(map[string]any{})
	if a, _ := aliasesOf(mainRoute()); len(a) != 0 {
		t.Fatalf("removed aliases came back: %v", a)
	}

	// Removing on the route writes the removal back as well.
	apply(map[string]any{"services": []any{map[string]any{"service": "web", "mode": "main", "aliases": []string{"www.shop-al.test"}}}})
	r = mainRoute()
	if code := admin.do("GET", "/proxy/routes/"+r.ID, nil, &cur); code != 200 {
		t.Fatalf("get: %d", code)
	}
	in.Aliases, in.RedirectAliases = ptr([]string{}), nil
	if code := admin.do("PUT", "/proxy/routes/"+r.ID, in, nil); code != 200 {
		t.Fatalf("put: %d", code)
	}
	apply(map[string]any{})
	if a, _ := aliasesOf(mainRoute()); len(a) != 0 || len(savedAliases()) != 0 {
		t.Fatalf("removal on the route not kept: %v %v", a, savedAliases())
	}
}

// TestRouteCertificateEdgeState: the certificate of a route carries what
// only the running CON10ER Edge knows (next attempt, rate limit, raw error);
// a valid certificate with a failed renewal stays "valid".
func TestRouteCertificateEdgeState(t *testing.T) {
	now := time.Date(2026, 12, 18, 13, 0, 0, 0, time.UTC)
	notAfter := time.Date(2027, 3, 18, 0, 0, 0, 0, time.UTC)
	next := time.Date(2026, 12, 19, 5, 25, 34, 0, time.UTC)
	certs := []store.ProxyCertificate{{Name: "con10er.test", Status: "valid", NotAfter: &notAfter,
		LastError: "Limit von Let’s Encrypt erreicht"}}
	live := map[string]edge.CertStatus{"con10er.test": {Name: "con10er.test", Status: edge.CertValid, Error: "Limit von Let’s Encrypt erreicht",
		Detail: "429 urn:ietf:params:acme:error:rateLimited: too many certificates", NextAttempt: &next, RateLimited: true}}
	c := withEdgeState(certificateFor("con10er.test", certs, now), live)
	if c.Status != "valid" || c.NextAttempt == nil || !c.NextAttempt.Equal(next) || !deref(c.RateLimited) || c.Detail == nil || c.Error == nil {
		t.Fatalf("certificate %+v", c)
	}
	if c := withEdgeState(certificateFor("www.con10er.test", certs, now), live); c.Status != "pending" || c.NextAttempt != nil {
		t.Fatalf("alias without certificate %+v", c)
	}
}
