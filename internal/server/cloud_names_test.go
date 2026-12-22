package server

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

func TestNamesOverlap(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"shop.de", "shop.de", true},
		{"shop.de", "www.shop.de", true},
		{"a.b.shop.de", "b.shop.de", true},
		{"a.shop.de", "b.shop.de", false},
		{"shop.de", "myshop.de", false},
		{"*.shop.de", "www.shop.de", true},
		{"*.shop.de", "shop.de", true},
		{"*.a.shop.de", "shop.de", true},
		{"co.uk", "shop.co.uk", false},
		{"github.io", "lena.github.io", false},
		{"lena.github.io", "x.lena.github.io", true},
		{"*.github.io", "lena.github.io", true},
		{"de", "shop.de", false},
		{"localhost", "a.localhost", false},
	} {
		if got := namesOverlap(c.a, c.b); got != c.want {
			t.Errorf("%s %s: %v", c.a, c.b, got)
		}
		if got := namesOverlap(c.b, c.a); got != c.want {
			t.Errorf("%s %s: %v", c.b, c.a, got)
		}
	}
}

// Domains above and below each other belong to one customer, unless the
// operator allows it.
func TestCloudDomainOverlap(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	if err := s.db.SetSetting(ctx, settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}
	lena, jana := s.order(t, cloudOrder("lena"))
	_, bert := s.order(t, cloudOrder("bert"))
	mine, _, _ := s.stack(t, jana, "shop")
	theirs, _, _ := s.stack(t, bert, "shop")
	routeBody := func(env, host string, aliases ...string) map[string]any {
		return map[string]any{"environmentId": env, "kind": "http", "hostname": host, "aliases": aliases,
			"target": map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 80}}
	}
	claim := func(c *cl, st api.StackDetail, host string, aliases ...string) (int, api.Error, string) {
		var out struct {
			api.Error
			Id string `json:"id"` //nolint:revive // as in the API
		}
		code := c.do("POST", "/proxy/routes", routeBody(st.EnvironmentId, host, aliases...), &out)
		return code, out.Error, out.Id
	}
	must := func(want int, code string, c *cl, st api.StackDetail, host string, aliases ...string) string {
		t.Helper()
		got, e, id := claim(c, st, host, aliases...)
		if got != want || e.Code != code {
			t.Errorf("%s %v: %d %s %q, want %d %s", host, aliases, got, e.Code, e.Message, want, code)
		}
		if strings.Contains(e.Message, "lena") || strings.Contains(e.Message, "shop.de") {
			t.Errorf("%s names somebody: %s", host, e.Message)
		}
		return id
	}
	must(201, "", jana, mine, "www.shop.de")
	must(201, "", jana, mine, "lena.github.io")
	must(409, "domain_reserved", bert, theirs, "www.shop.de")
	must(409, "domain_conflict", bert, theirs, "a.www.shop.de")
	must(409, "domain_conflict", bert, theirs, "shop.de")
	must(409, "domain_conflict", bert, theirs, "ok.example.org", "shop.de")
	must(201, "", bert, theirs, "other.shop.de")
	must(201, "", bert, theirs, "bert.github.io")
	must(201, "", jana, mine, "a.www.shop.de") // one's own
	must(409, "domain_conflict", jana, mine, "x.other.shop.de")

	// The operator: names of the server, wildcards and zones.
	s.h.opts.PublicURL = "https://panel.con10er.example"
	if err := s.db.CreateEdgeWildcard(ctx, store.EdgeWildcard{ID: "w", Domain: "kanzlei.example", Method: "cname"}); err != nil {
		t.Fatal(err)
	}
	must(409, "domain_reserved", bert, theirs, "panel.con10er.example")
	must(409, "domain_conflict", bert, theirs, "x.panel.con10er.example")
	must(409, "domain_conflict", bert, theirs, "con10er.example")
	must(409, "domain_conflict", bert, theirs, "mail.kanzlei.example")
	if s.h.cloud.slots.told["domain_conflict:"+lena.TenantId].IsZero() {
		t.Error("the operator was not told")
	}

	// Allowed for one customer, not for others.
	var set api.CloudSettings
	s.admin.do("GET", "/cloud/settings", nil, &set)
	set.DomainGrants = &[]api.CloudDomainGrant{{Domain: "Kanzlei.example.", TenantId: lena.TenantId}, {Domain: "gone.example", TenantId: "nobody"}}
	if code := s.admin.do("PUT", "/cloud/settings", set, &set); code != 200 || len(*set.DomainGrants) != 1 || (*set.DomainGrants)[0].Domain != "kanzlei.example" {
		t.Fatalf("settings: %d %s", code, asJSON(set))
	}
	mail := must(201, "", jana, mine, "mail.kanzlei.example")
	must(409, "domain_conflict", bert, theirs, "web.kanzlei.example")
	set.DomainGrants = nil // not given: kept
	if code := s.admin.do("PUT", "/cloud/settings", set, &set); code != 200 || len(*set.DomainGrants) != 1 {
		t.Fatalf("settings: %d %s", code, asJSON(set))
	}
	set.DomainGrants = &[]api.CloudDomainGrant{}
	if code := s.admin.do("PUT", "/cloud/settings", set, &set); code != 200 || len(*set.DomainGrants) != 0 {
		t.Fatalf("settings: %d %s", code, asJSON(set))
	}
	// What a route has it keeps, new names are checked.
	if code := jana.do("PUT", "/proxy/routes/"+mail, routeBody(mine.EnvironmentId, "mail.kanzlei.example"), nil); code != 200 {
		t.Errorf("unchanged names: %d", code)
	}
	var e api.Error
	if code := jana.do("PUT", "/proxy/routes/"+mail, routeBody(mine.EnvironmentId, "mail.kanzlei.example", "web.kanzlei.example"), &e); code != 409 || e.Code != "domain_conflict" {
		t.Errorf("a new alias: %d %+v", code, e)
	}
}

// Two customers want the same names at the same moment: one gets them.
func TestCloudNamesAtTheSameTime(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	_, jana := s.order(t, cloudOrder("lena"))
	_, bert := s.order(t, cloudOrder("bert"))
	mine, _, _ := s.stack(t, jana, "shop")
	theirs, _, _ := s.stack(t, bert, "shop")
	for i := range 20 {
		n := string(rune('a'+i)) + ".example"
		routes := []store.ProxyRoute{
			{EnvironmentID: mine.EnvironmentId, Hostname: "one." + n, Options: `{"aliases":["same.` + n + `"]}`},
			{EnvironmentID: theirs.EnvironmentId, Hostname: "two." + n, Options: `{"aliases":["same.` + n + `"]}`},
			{EnvironmentID: mine.EnvironmentId, Hostname: "x.same." + n},
			{EnvironmentID: theirs.EnvironmentId, Hostname: "x.same." + n, PathPrefix: "/a"},
		}
		var wg sync.WaitGroup
		for j, r := range routes {
			r.ID, r.Kind, r.TargetKind = n+string(rune('0'+j)), "http", "service"
			wg.Add(1)
			go func() { defer wg.Done(); _ = s.db.CreateProxyRoute(ctx, r) }()
		}
		wg.Wait()
		claims, err := s.db.ListNameClaims(ctx)
		if err != nil {
			t.Fatal(err)
		}
		owner := ""
		for _, c := range claims {
			if !strings.HasSuffix(c.Name, "same."+n) {
				continue
			}
			if owner != "" && owner != c.TenantID {
				t.Fatalf("%s belongs to two customers", c.Name)
			}
			owner = c.TenantID
		}
		if owner == "" {
			t.Fatalf("nobody got %s", n)
		}
	}
}
