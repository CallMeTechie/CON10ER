package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
	s.h.notifier.wg.Wait() // its messages contain the URL
	s.h.opts.PublicURL = "https://panel.con10er.example"
	if err := s.db.CreateEdgeWildcard(ctx, store.EdgeWildcard{ID: "w", Domain: "kanzlei.example", Method: "cname"}); err != nil {
		t.Fatal(err)
	}
	must(409, "domain_reserved", bert, theirs, "panel.con10er.example")
	must(409, "domain_conflict", bert, theirs, "x.panel.con10er.example")
	// So are the additional names of CON10ER.
	es := s.h.loadEdgeSettings(ctx)
	es.ManagementNames = []string{"alt.panel.example"}
	if err := s.h.saveEdgeSettings(ctx, es); err != nil {
		t.Fatal(err)
	}
	must(409, "domain_reserved", bert, theirs, "alt.panel.example")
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

// Below a public suffix everybody has names: no customer can have all of it.
func TestCloudPublicSuffix(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	lena, jana := s.order(t, cloudOrder("lena"))
	_, bert := s.order(t, cloudOrder("bert"))
	mine, _, _ := s.stack(t, jana, "shop")
	theirs, _, _ := s.stack(t, bert, "shop")
	zone := func(c *cl, name string) (int, string) {
		var e api.Error
		code := c.do("POST", "/dns/zones", map[string]any{"name": name, "mode": "authoritative", "targetIpv4": "192.0.2.1"}, &e)
		return code, e.Code
	}
	wildcard := func(c *cl, domain string) (int, string) {
		var e api.Error
		code := c.do("POST", "/edge/wildcards", map[string]any{"domain": domain, "method": "cname"}, &e)
		return code, e.Code
	}
	if code, e := zone(jana, "lena-shop.co.uk"); code != 201 {
		t.Fatalf("an own zone: %d %s", code, e)
	}
	for _, d := range []string{"co.uk", "github.io", "com.de", "foo.ck"} {
		if code, e := zone(jana, d); code != 400 || e != "domain_public_suffix" {
			t.Errorf("zone %s: %d %s", d, code, e)
		}
		if code, e := wildcard(jana, d); code != 400 || e != "domain_public_suffix" {
			t.Errorf("wildcard %s: %d %s", d, code, e)
		}
		route := map[string]any{"environmentId": mine.EnvironmentId, "kind": "http", "hostname": "*." + d,
			"target": map[string]any{"kind": "service", "project": "shop", "service": "web", "port": 80}}
		var e api.Error
		if code := jana.do("POST", "/proxy/routes", route, &e); code < 400 {
			t.Errorf("route *.%s: %d %s", d, code, e.Code)
		}
	}
	if code, e := wildcard(jana, "lena.github.io"); code != 201 {
		t.Errorf("an own name below: %d %s", code, e)
	}
	if err := s.db.CreateProxyRoute(ctx, store.ProxyRoute{ID: "r", EnvironmentID: theirs.EnvironmentId, Kind: "http", Hostname: "bert.github.io",
		TargetKind: "service"}); err != nil {
		t.Errorf("somebody else below: %v", err)
	}
	if err := s.db.CreateEdgeWildcard(store.WithTenant(ctx, lena.TenantId), store.EdgeWildcard{ID: "w", Domain: "com.de", Method: "cname"}); !errors.Is(err, errDomainShared) {
		t.Errorf("the store: %v", err)
	}
	if code, e := zone(s.admin, "co.uk"); code != 201 {
		t.Errorf("the operator: %d %s", code, e)
	}

	// For the import: its rows are written first and then checked.
	policy, err := s.h.namePolicy(ctx, lena.TenantId)
	if err != nil {
		t.Fatal(err)
	}
	policies := map[string]store.NamePolicy{lena.TenantId: policy}
	n := 0
	for _, c := range []struct {
		table, column, name string
		want                error
	}{
		{"dns_zones", "name", "github.io", errDomainShared},
		{"dns_zones", "name", "x.bert.github.io", errDomainConflict},
		{"dns_zones", "name", "fein.example", nil},
		{"edge_wildcards", "domain", "com.de", errDomainShared},
		{"edge_wildcards", "domain", "bert.github.io", errDomainConflict},
		{"edge_wildcards", "domain", "fein.example", nil},
	} {
		n++
		id := fmt.Sprint("imported-", n)
		err := s.db.InTx(ctx, func(tx *sql.Tx) error {
			rows, err := s.db.SelectRows(ctx, tx, c.table, "1 = 1")
			if err != nil || len(rows) == 0 {
				return fmt.Errorf("no row in %s: %w", c.table, err)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE `+c.table+` SET id = '`+id+`', tenant_id = '`+lena.TenantId+`', `+c.column+` = '`+c.name+`' WHERE id = '`+rows[0].Str("id")+`'`); err != nil {
				return err
			}
			if err := s.h.fbCheckZones(ctx, tx, &fbPlan{Items: []*fbItem{{Table: c.table, Action: fbActNew, finalID: id}}}, policies); !errors.Is(err, c.want) {
				t.Errorf("import %s %s: %v, want %v", c.table, c.name, err, c.want)
			}
			// With a guard the item is left out, else the import ends.
			it := &fbItem{Table: c.table, Action: fbActNew, finalID: id, targetTenant: lena.TenantId}
			plan := &fbPlan{Items: []*fbItem{it}}
			names, err := s.h.fbNamePolicies(ctx, plan, fbPlanSettings{})
			if err != nil {
				return err
			}
			bad := map[*fbItem]error{}
			if err := s.h.fbCheckOwners(ctx, tx, plan, plan.Items, names, &fbGuard{}, bad); err != nil || !errors.Is(bad[it], c.want) {
				t.Errorf("import %s %s: %v, refused %v, want %v", c.table, c.name, err, bad[it], c.want)
			}
			if err := s.h.fbCheckOwners(ctx, tx, plan, plan.Items, names, nil, nil); !errors.Is(err, c.want) {
				t.Errorf("import %s %s without a guard: %v, want %v", c.table, c.name, err, c.want)
			}
			return errUndo
		})
		if !errors.Is(err, errUndo) {
			t.Fatal(err)
		}
	}
}

var errUndo = errors.New("undo")

// The same for zones and wildcards against routes.
func TestCloudZonesAtTheSameTime(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	lena, jana := s.order(t, cloudOrder("lena"))
	bert, bc := s.order(t, cloudOrder("bert"))
	mine, _, _ := s.stack(t, jana, "shop")
	_, _, _ = s.stack(t, bc, "shop")
	for i := range 20 {
		d := fmt.Sprintf("x-race%d.example", i)
		var wg sync.WaitGroup
		errs := make([]error, 3)
		for j, fn := range []func() error{
			func() error {
				return s.db.CreateDNSZone(store.WithTenant(ctx, bert.TenantId), store.DNSZone{ID: "z" + d, Name: d, Mode: "provider", State: "ready"})
			},
			func() error {
				return s.db.CreateProxyRoute(ctx, store.ProxyRoute{ID: "r" + d, EnvironmentID: mine.EnvironmentId, Kind: "http", Hostname: "www." + d, TargetKind: "service"})
			},
			func() error {
				return s.db.CreateEdgeWildcard(store.WithTenant(ctx, []string{lena.TenantId, bert.TenantId}[i%2]), store.EdgeWildcard{ID: "w" + d, Domain: d, Method: "cname"})
			},
		} {
			wg.Add(1)
			go func() { defer wg.Done(); errs[j] = fn() }()
		}
		wg.Wait()
		claims, err := s.db.ListNameClaims(ctx)
		if err != nil {
			t.Fatal(err)
		}
		owners := map[string]bool{}
		for _, c := range claims {
			if strings.HasSuffix(c.Name, d) {
				owners[c.TenantID] = true
			}
		}
		if len(owners) != 1 {
			t.Fatalf("%s belongs to %v: %v", d, owners, errs)
		}
	}
}

// Whose domains exist is answered rarely, on every way; the normal way of a
// customer with one taken domain is not disturbed.
func TestCloudTakenDomainsAreNotEnumerable(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	bert, _ := s.order(t, cloudOrder("bert"))
	for i := range takenBurst + 2 {
		if err := s.db.CreateEdgeWildcard(store.WithTenant(ctx, bert.TenantId), store.EdgeWildcard{ID: newUUID(), Domain: fmt.Sprintf("b%d.example", i), Method: "cname"}); err != nil {
			t.Fatal(err)
		}
	}
	_, jana := s.order(t, cloudOrder("lena"))
	ask := func(c *cl, domain string) string {
		var e api.Error
		c.do("POST", "/edge/wildcards", map[string]any{"domain": domain, "method": "cname"}, &e)
		return e.Code
	}
	for range takenBurst + 5 {
		if got := ask(jana, "www.b0.example"); got != "domain_conflict" {
			t.Fatalf("the same domain again: %q", got)
		}
	}
	for i := 1; i < takenBurst; i++ {
		if got := ask(jana, fmt.Sprintf("www.b%d.example", i)); got != "domain_conflict" {
			t.Fatalf("domain %d: %q", i, got)
		}
	}
	for _, d := range []string{fmt.Sprintf("www.b%d.example", takenBurst), "frei.example"} {
		if got := ask(jana, d); got != "rate_limited" {
			t.Errorf("%s: %q", d, got)
		}
		if _, body := jana.keyed("POST", "/apps/uptime-kuma/preview", map[string]any{"environmentId": cloudTarget, "stackName": "kuma", "domain": d,
			"values": map[string]any{}}, ""); !strings.Contains(body, errMessage(errTakenOften)) {
			t.Errorf("preview with %s: %s", d, body)
		}
		if code, body := jana.keyed("POST", "/environments/cloud/stacks", map[string]any{"name": "kuma", "compose": "services: {}", "domain": d}, ""); code != 429 {
			t.Errorf("stack with %s: %d %s", d, code, body)
		}
	}
	// Without such a domain everything goes on.
	if _, code, _ := s.stack(t, jana, "shop"); code != 201 {
		t.Errorf("a stack: %d", code)
	}
	_, eve := s.order(t, cloudOrder("eve"))
	if got := ask(eve, "frei.example"); got == "rate_limited" || got == "domain_conflict" {
		t.Errorf("another customer: %q", got)
	}
}
