package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

func TestRecordsForZoneOwnHost(t *testing.T) {
	hosts := []RouteHost{
		{Hostname: "grafana.apps.example.de", Project: "monitoring"},
		{Hostname: "git.apps.example.de", Project: "gitea", IPv4: "198.51.100.20"},
		{Hostname: "GRAFANA.apps.example.de", Project: "dup"},
		{Hostname: "apps.example.de", Project: "apex"},
		{Hostname: "shop.example.org", Project: "shop"},
	}
	got := RecordsForZone("apps.example.de", "203.0.113.10", "2001:db8:10::10", hosts)
	var lines []string
	for _, r := range got {
		lines = append(lines, r.Name+" "+r.Type+" "+r.Value+" "+r.Project)
	}
	want := "grafana A 203.0.113.10 monitoring|grafana AAAA 2001:db8:10::10 monitoring|git A 198.51.100.20 gitea"
	if strings.Join(lines, "|") != want {
		t.Fatalf("records:\n%s\nwant\n%s", strings.Join(lines, "|"), want)
	}
}

// Managed routes without an A/AAAA record pointing to GateControl get the
// TXT record of GateControl's domain check.
func TestChallengeRecords(t *testing.T) {
	hosts := []RouteHost{
		{Hostname: "ok.apps.example.de", IPv4: "203.0.113.5", Verify: "gc-verify=inst"},
		{Hostname: "manual.apps.example.de", IPv4: "203.0.113.5", Verify: "gc-verify=inst"},
		{Hostname: "apps.example.de", IPv4: "203.0.113.5", Verify: "gc-verify=inst"},
		{Hostname: "tcp.apps.example.de", IPv4: "203.0.113.5"},
		{Hostname: "other.example.org", IPv4: "203.0.113.5", Verify: "gc-verify=inst"},
	}
	existing := []dnsserver.Record{{Name: "ok", Type: "A", Value: "203.0.113.5"}, {Name: "manual", Type: "A", Value: "198.51.100.9"}}
	got := ChallengeRecords("apps.example.de", hosts, existing)
	var lines []string
	for _, r := range got {
		lines = append(lines, r.Name+" "+r.Type+" "+r.Value)
	}
	if want := "_gatecontrol-challenge.manual TXT gc-verify=inst|_gatecontrol-challenge TXT gc-verify=inst"; strings.Join(lines, "|") != want {
		t.Fatalf("challenge records %v", lines)
	}
}

// TestDNSGateControlWiring: authoritative zones answer for the hostnames of
// the routes with the addresses of GateControl (whatever host the route is
// on), and for a name without matching A record with the TXT record of
// GateControl's domain check.
func TestDNSGateControlWiring(t *testing.T) {
	e, _, _ := dnsEnv(t)
	e.h.opts.Gateway.Interval = -1
	ctx := context.Background()
	admin := e.admin()
	now := time.Now()
	for _, env := range []store.Environment{
		{ID: "env-tcp", Name: "srv-tcp", Kind: store.EnvironmentTCP, DockerHost: "tcp://198.51.100.20:2376", CreatedAt: now},
		{ID: "env-agent", Name: "srv-agent", Kind: store.EnvironmentAgent, CreatedAt: now},
	} {
		if err := e.db.CreateEnvironment(ctx, env); err != nil {
			t.Fatal(err)
		}
	}
	route := func(id, envID, host, project string, enabled bool) {
		t.Helper()
		r := store.ProxyRoute{ID: id, EnvironmentID: envID, Kind: routes.KindHTTP, Hostname: host, TargetKind: routes.TargetService,
			TargetProject: project, TargetService: "web", TargetPort: 80, TLSMode: "auto", Options: "{}", Enabled: enabled,
			Source: "manual", CreatedAt: now, UpdatedAt: now}
		if err := e.db.CreateProxyRoute(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	route("r1", "env-local", "grafana.apps.example.de", "monitoring", true)
	route("r2", "env-tcp", "git.apps.example.de", "gitea", true)
	route("r3", "env-agent", "wiki.apps.example.de", "wiki", true)
	route("r4", "env-local", "old.apps.example.de", "old", false)
	route("r5", "env-local", "apps.example.de", "apex", true)

	var z api.DnsZone
	if code := admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: "apps.example.de", Mode: api.DnsZoneModeAuthoritative}, &z); code != 201 {
		t.Fatalf("create: %d", code)
	}
	// Without GateControl there is no public entrance: no records.
	if hosts, _ := e.h.gatewayRouteHosts(ctx); len(hosts) != 0 {
		t.Fatalf("hosts without GateControl: %+v", hosts)
	}
	connectFakeGC(t, admin)
	e.h.gc.wg.Wait()
	e.h.syncDNS(ctx)
	addr := waitDNS(t, e)
	c := &dns.Client{Timeout: 2 * time.Second}
	q := func(name string, qt uint16) []string {
		t.Helper()
		m := new(dns.Msg)
		m.SetQuestion(name, qt)
		r, _, err := c.Exchange(m, addr)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, rr := range r.Answer {
			switch v := rr.(type) {
			case *dns.A:
				out = append(out, v.A.String())
			case *dns.AAAA:
				out = append(out, v.AAAA.String())
			case *dns.TXT:
				out = append(out, strings.Join(v.Txt, ""))
			}
		}
		return out
	}
	for _, n := range []string{"grafana.apps.example.de.", "git.apps.example.de.", "wiki.apps.example.de."} {
		if got := q(n, dns.TypeA); len(got) != 1 || got[0] != "203.0.113.5" {
			t.Fatalf("%s A: %v", n, got)
		}
		if got := q(n, dns.TypeAAAA); len(got) != 1 || got[0] != "2001:db8:5::5" {
			t.Fatalf("%s AAAA: %v", n, got)
		}
	}
	if got := q("old.apps.example.de.", dns.TypeA); len(got) != 0 {
		t.Fatalf("disabled route: %v", got)
	}
	// The name server glue stays the address of this server.
	if got := q("ns1.apps.example.de.", dns.TypeA); len(got) != 1 || got[0] != "203.0.113.10" {
		t.Fatalf("glue: %v", got)
	}
	// The apex has no A record of its own: the domain check uses the TXT record.
	id, _ := e.h.installationID(ctx)
	if got := q("_gatecontrol-challenge.apps.example.de.", dns.TypeTXT); len(got) != 1 || got[0] != "gc-verify="+id {
		t.Fatalf("challenge: %v", got)
	}
	if got := q("_gatecontrol-challenge.grafana.apps.example.de.", dns.TypeTXT); len(got) != 0 {
		t.Fatalf("challenge for a matching A record: %v", got)
	}
	var rl []api.ProxyRoute
	if code := admin.do("GET", "/proxy/routes?dns=true", nil, &rl); code != 200 {
		t.Fatal(code)
	}
	for _, r := range rl {
		if r.Hostname == "apps.example.de" && (r.Dns == nil || !deref(r.Dns.Challenge) || deref(r.Dns.Expected) != "203.0.113.5") {
			t.Fatalf("apex dns: %+v", r.Dns)
		}
		if r.Hostname == "grafana.apps.example.de" && (r.Dns == nil || r.Dns.Status != "ok" || deref(r.Dns.Challenge)) {
			t.Fatalf("grafana dns: %+v", r.Dns)
		}
	}
	var recs api.DnsRecordList
	if code := admin.do("GET", "/dns/zones/"+z.Id+"/records", nil, &recs); code != 200 {
		t.Fatalf("records: %d", code)
	}
	found := false
	for _, r := range recs.Records {
		if r.Name == "grafana" && r.Type == "A" && r.Value == "203.0.113.5" && deref(r.Project) == "monitoring" {
			found = true
		}
	}
	if !found {
		t.Fatalf("project record missing: %+v", recs.Records)
	}
}
