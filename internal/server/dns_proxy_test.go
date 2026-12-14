package server

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/proxy"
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

func TestLegoProviderEnv(t *testing.T) {
	cases := map[string]string{"cloudflare": "CF_DNS_API_TOKEN", "hetzner": "HETZNER_API_TOKEN", "ionos": "IONOS_API_KEY", "desec": "DESEC_TOKEN"}
	for kind, v := range cases {
		p, env, ok := legoProviderEnv(kind, "tok")
		if !ok || p != kind || env[v] != "tok" || len(env) != 1 {
			t.Fatalf("%s: %s %v %v", kind, p, env, ok)
		}
	}
	if _, env, ok := legoProviderEnv("inwx", "chef:geheim"); !ok || env["INWX_USERNAME"] != "chef" || env["INWX_PASSWORD"] != "geheim" {
		t.Fatalf("inwx: %v", env)
	}
	if _, _, ok := legoProviderEnv("inwx", "nur-token"); ok {
		t.Fatal("inwx without password")
	}
	if _, _, ok := legoProviderEnv("other", "tok"); ok {
		t.Fatal("manual provider")
	}
}

func TestPublicHostIPs(t *testing.T) {
	ctx := context.Background()
	if v4, v6 := publicHostIPs(ctx, "tcp://198.51.100.20:2376"); v4 != "198.51.100.20" || v6 != "" {
		t.Fatalf("public: %q %q", v4, v6)
	}
	for _, ep := range []string{"tcp://10.0.0.5:2376", "tcp://127.0.0.1:2376", "tcp://100.64.1.2:2376", "unix:///var/run/docker.sock", "::"} {
		if v4, v6 := publicHostIPs(ctx, ep); v4 != "" || v6 != "" {
			t.Fatalf("%s: %q %q", ep, v4, v6)
		}
	}
	if !publicAddr(netip.MustParseAddr("2001:db8:20::20")) || publicAddr(netip.MustParseAddr("fd00::1")) {
		t.Fatal("ipv6 classification")
	}
}

// TestDNSProxyWiring: authoritative zones answer for the host names of the
// proxy routes, and their RFC 2136 endpoint becomes a DNS-01 provider of
// the proxies, on the own host without leaving the machine.
func TestDNSProxyWiring(t *testing.T) {
	e, _, _ := dnsEnv(t)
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
		r := store.ProxyRoute{ID: id, EnvironmentID: envID, Kind: proxy.KindHTTP, Hostname: host, TargetKind: proxy.TargetService,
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

	var z api.DnsZone
	if code := admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: "apps.example.de", Mode: api.DnsZoneModeAuthoritative}, &z); code != 201 {
		t.Fatalf("create: %d", code)
	}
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
			}
		}
		return out
	}
	if got := q("grafana.apps.example.de.", dns.TypeA); len(got) != 1 || got[0] != "203.0.113.10" {
		t.Fatalf("grafana A: %v", got)
	}
	if got := q("grafana.apps.example.de.", dns.TypeAAAA); len(got) != 1 || got[0] != "2001:db8:10::10" {
		t.Fatalf("grafana AAAA: %v", got)
	}
	if got := q("git.apps.example.de.", dns.TypeA); len(got) != 1 || got[0] != "198.51.100.20" {
		t.Fatalf("git A: %v", got)
	}
	if got := q("git.apps.example.de.", dns.TypeAAAA); len(got) != 0 {
		t.Fatalf("git AAAA: %v", got)
	}
	for _, n := range []string{"wiki.apps.example.de.", "old.apps.example.de."} {
		if got := q(n, dns.TypeA); len(got) != 0 {
			t.Fatalf("%s: %v", n, got)
		}
	}
	var recs api.DnsRecordList
	if code := admin.do("GET", "/dns/zones/"+z.Id+"/records", nil, &recs); code != 200 {
		t.Fatalf("records: %d", code)
	}
	found := false
	for _, r := range recs.Records {
		if r.Name == "grafana" && r.Type == "A" && deref(r.Project) == "monitoring" {
			found = true
		}
	}
	if !found {
		t.Fatalf("project record missing: %+v", recs.Records)
	}

	// DNS-01: the zone's RFC 2136 endpoint is a provider of the proxies.
	admin.do("POST", "/dns/zones/"+z.Id+"/tsig-key", api.DnsTsigKeyRequest{Purpose: "update"}, nil)
	providers, err := e.h.dnsProviders(ctx)
	if err != nil || len(providers) != 1 || providers[0].Provider != "rfc2136" || providers[0].Zone != "apps.example.de" ||
		providers[0].Env["RFC2136_NAMESERVER"] != "203.0.113.10:53" {
		t.Fatalf("providers: %+v %v", providers, err)
	}
	local, _ := e.db.GetEnvironment(ctx, "env-local")
	far, _ := e.db.GetEnvironment(ctx, "env-tcp")
	// Listening on loopback only: the proxy container cannot reach it.
	if got, _, _ := e.h.localDNSProviders(ctx, local, providers); got[0].Env["RFC2136_NAMESERVER"] != "203.0.113.10:53" {
		t.Fatalf("loopback: %v", got[0].Env)
	}
	e.h.opts.DNS.Listen = ":18553"
	got, _, _ := e.h.localDNSProviders(ctx, local, providers)
	if ns := got[0].Env["RFC2136_NAMESERVER"]; !strings.HasSuffix(ns, ":18553") || ns == "203.0.113.10:53" {
		t.Fatalf("local nameserver: %q", ns)
	}
	if providers[0].Env["RFC2136_NAMESERVER"] != "203.0.113.10:53" {
		t.Fatal("input providers changed")
	}
	if got, _, _ := e.h.localDNSProviders(ctx, far, providers); got[0].Env["RFC2136_NAMESERVER"] != "203.0.113.10:53" {
		t.Fatalf("remote host: %v", got[0].Env)
	}
	e.h.opts.DNS.ACMENameserver = "10.9.8.7:53"
	if got, _, _ := e.h.localDNSProviders(ctx, local, providers); got[0].Env["RFC2136_NAMESERVER"] != "203.0.113.10:53" {
		t.Fatalf("configured nameserver must win: %v", got[0].Env)
	}
	e.h.opts.DNS.ACMENameserver, e.h.opts.DNS.Listen = "", "127.0.0.1:0"

	// A zone with a wildcard at the provider and DNS-01 switched on.
	var pz api.DnsZone
	in := api.DnsZoneInput{Name: "example.de", Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderHetzner), Token: ptr("good-token"),
		AcmeDns01: ptr(true)}
	if code := admin.do("POST", "/dns/zones", in, &pz); code != 201 {
		t.Fatalf("provider zone: %d", code)
	}
	providers, _ = e.h.dnsProviders(ctx)
	var hz *proxy.DNSProvider
	for i := range providers {
		if providers[i].Zone == "example.de" {
			hz = &providers[i]
		}
	}
	if len(providers) != 2 || hz == nil || hz.Provider != "hetzner" || hz.Env["HETZNER_API_TOKEN"] != "good-token" {
		t.Fatalf("provider zone: %+v", providers)
	}
	if code := admin.do("PATCH", "/dns/zones/"+pz.Id, api.DnsZonePatch{AcmeDns01: ptr(false)}, nil); code != 200 {
		t.Fatalf("switch off: %d", code)
	}
	if providers, _ = e.h.dnsProviders(ctx); len(providers) != 1 {
		t.Fatalf("DNS-01 off: %+v", providers)
	}
}
