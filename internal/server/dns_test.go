package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/store"
)

// fakeResolvers answers like public resolvers and the parent zone's name
// server; delegated switches the delegation of apps.example.de on.
type fakeResolvers struct {
	delegated atomic.Bool
}

func (f *fakeResolvers) Exchange(_ context.Context, m *dns.Msg, addr, _ string) (*dns.Msg, time.Duration, error) {
	q := m.Question[0]
	r := new(dns.Msg)
	r.SetReply(m)
	add := func(sec *[]dns.RR, s string) {
		rr, _ := dns.NewRR(s)
		*sec = append(*sec, rr)
	}
	name := strings.ToLower(q.Name)
	switch {
	case addr == "1.1.1.1:53" && name == "example.de." && q.Qtype == dns.TypeNS:
		add(&r.Answer, "example.de. 3600 IN NS hydrogen.ns.hetzner.com.")
	case addr == "1.1.1.1:53" && name == "hydrogen.ns.hetzner.com." && q.Qtype == dns.TypeA:
		add(&r.Answer, "hydrogen.ns.hetzner.com. 3600 IN A 192.0.2.53")
	case name == "apps.example.de." && q.Qtype == dns.TypeNS && f.delegated.Load():
		sec := &r.Answer
		if addr == "192.0.2.53:53" {
			sec = &r.Ns
		}
		add(sec, "apps.example.de. 300 IN NS ns1.apps.example.de.")
		add(sec, "apps.example.de. 300 IN NS ns2.apps.example.de.")
	case name == "ns1.apps.example.de." && q.Qtype == dns.TypeA && f.delegated.Load():
		add(&r.Answer, "ns1.apps.example.de. 300 IN A 203.0.113.10")
	case name == "*.example.de." && q.Qtype == dns.TypeA:
		add(&r.Answer, "*.example.de. 300 IN A 203.0.113.10")
	case strings.HasSuffix(name, ".example.de.") && strings.HasPrefix(name, "zufall-") && q.Qtype == dns.TypeA:
		add(&r.Answer, q.Name+" 300 IN A 203.0.113.10")
	default:
		r.Rcode = dns.RcodeNameError
		add(&r.Ns, "example.de. 3600 IN SOA a.example.de. h.example.de. 1 2 3 4 300")
	}
	return r, 3 * time.Millisecond, nil
}

// memProvider is a DNS provider in memory.
type memProvider struct {
	mu   sync.Mutex
	recs map[string][]string
}

func (p *memProvider) Verify(context.Context) (string, error) {
	return "Zugriff auf Zone example.de", nil
}
func (p *memProvider) Get(_ context.Context, name, typ string) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.recs[name+" "+typ], nil
}

func (p *memProvider) Set(_ context.Context, name, typ string, values []string, _ int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.recs[name+" "+typ] = values
	return nil
}
func (p *memProvider) Delete(ctx context.Context, name, typ string) error {
	return p.Set(ctx, name, typ, nil, 0)
}

func (p *memProvider) Add(_ context.Context, name, typ, value string, _ int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.recs[name+" "+typ] = append(p.recs[name+" "+typ], value)
	return nil
}
func (p *memProvider) Remove(_ context.Context, name, typ, value string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.recs[name+" "+typ] = slices.DeleteFunc(p.recs[name+" "+typ], func(v string) bool { return v == value })
	return nil
}

func dnsEnv(t *testing.T) (*env, *fakeResolvers, *memProvider) {
	f := &fakeResolvers{}
	prov := &memProvider{recs: map[string][]string{}}
	e := newEnvWith(t, func(o *Options) {
		o.DNS = DNSOptions{Listen: "127.0.0.1:0", SyncInterval: time.Hour, DynDNSInterval: time.Hour,
			Checker: &dnscheck.Checker{Ex: f, Resolvers: dnscheck.PublicResolvers},
			PublicIPs: func(context.Context) (netip.Addr, netip.Addr) {
				return netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("2001:db8:10::10")
			},
			Provider: func(_, token, _ string) (dnsprovider.Provider, error) {
				if token != "good-token" {
					return nil, errors.New("bad token")
				}
				return prov, nil
			},
		}
		o.ApprovalTick = 200 * time.Millisecond
		o.DNS.DelegationCache = 100 * time.Millisecond
	})
	return e, f, prov
}

func waitDNS(t *testing.T, e *env) string {
	t.Helper()
	for range 100 {
		if a := e.h.dns.srv.LocalAddr(); a != "" {
			return a
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("dns server not running")
	return ""
}

func TestDNSAuthoritativeZone(t *testing.T) {
	e, f, _ := dnsEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer-dns", auth.RoleViewer)

	in := api.DnsZoneInput{Name: "Apps.Example.de", Mode: api.DnsZoneModeAuthoritative}
	if code := viewer.do("POST", "/dns/zones", in, nil); code != 403 {
		t.Fatalf("viewer create: %d", code)
	}
	var z api.DnsZone
	if code := admin.do("POST", "/dns/zones", in, &z); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if z.Name != "apps.example.de" || deref(z.TargetIpv4) != "203.0.113.10" || !slices.Equal(z.Nameservers, []string{"ns1.apps.example.de"}) ||
		z.TsigKeyName != "con10er-axfr.apps.example.de" || z.State != api.DnsZoneStateSetup {
		t.Fatalf("zone: %+v", z)
	}
	if code := admin.do("POST", "/dns/zones", in, nil); code != 409 {
		t.Fatalf("duplicate: %d", code)
	}
	if code := admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: "de", Mode: api.DnsZoneModeAuthoritative}, nil); code != 400 {
		t.Fatalf("one label: %d", code)
	}
	var list []api.DnsZone
	if code := viewer.do("GET", "/dns/zones", nil, &list); code != 200 || len(list) != 1 {
		t.Fatalf("viewer list: %d %d", code, len(list))
	}

	addr := waitDNS(t, e)
	c := &dns.Client{Timeout: 2 * time.Second}
	q := func(name string, qt uint16) *dns.Msg {
		m := new(dns.Msg)
		m.SetQuestion(name, qt)
		r, _, err := c.Exchange(m, addr)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := q("apps.example.de.", dns.TypeSOA); len(r.Answer) != 1 || !r.Authoritative {
		t.Fatalf("SOA: %v", r)
	}

	// Records: manual ones are validated and served at once.
	var rec api.DnsRecord
	if code := admin.do("POST", "/dns/zones/"+z.Id+"/records", api.DnsRecordInput{Name: "grafana", Type: "A", Value: "203.0.113.20"}, &rec); code != 201 {
		t.Fatalf("record: %d", code)
	}
	for _, bad := range []api.DnsRecordInput{
		{Name: "x", Type: "A", Value: "2001:db8::1"},
		{Name: "grafana", Type: "CNAME", Value: "other"},
		{Name: "a..b", Type: "TXT", Value: "x"},
	} {
		if code := admin.do("POST", "/dns/zones/"+z.Id+"/records", bad, nil); code != 400 {
			t.Errorf("bad record %+v: %d", bad, code)
		}
	}
	if r := q("grafana.apps.example.de.", dns.TypeA); len(r.Answer) != 1 {
		t.Fatalf("grafana: %v", r)
	}
	var recs api.DnsRecordList
	if code := viewer.do("GET", "/dns/zones/"+z.Id+"/records", nil, &recs); code != 200 || recs.Serial == 0 {
		t.Fatalf("records: %d %+v", code, recs)
	}
	sources := map[api.DnsRecordSource]int{}
	for _, r := range recs.Records {
		sources[r.Source]++
	}
	if sources[api.DnsRecordSourceSystem] != 3 || sources[api.DnsRecordSourceManual] != 1 {
		t.Fatalf("sources: %v", sources)
	}

	// Second name server on 127.0.0.1: transfer with the revealed key.
	upd := api.DnsZonePatch{SecondaryName: ptr("ns2.apps.example.de"), SecondaryIps: &[]string{"127.0.0.1"}, Notify: ptr(false)}
	if code := admin.do("PATCH", "/dns/zones/"+z.Id, upd, &z); code != 200 || len(z.Nameservers) != 2 {
		t.Fatalf("patch: %d %+v", code, z)
	}
	if code := viewer.do("POST", "/dns/zones/"+z.Id+"/tsig-key", api.DnsTsigKeyRequest{Purpose: "transfer"}, nil); code != 403 {
		t.Fatalf("viewer reveal: %d", code)
	}
	var key api.DnsTsigKey
	if code := admin.do("POST", "/dns/zones/"+z.Id+"/tsig-key", api.DnsTsigKeyRequest{Purpose: "transfer"}, &key); code != 200 || key.Secret == "" {
		t.Fatalf("reveal: %d", code)
	}
	e.h.syncDNS(context.Background())
	tcpAddr := func() string {
		_, addrs, _ := e.h.dns.srv.Status()
		for _, a := range addrs {
			if strings.HasPrefix(a, "tcp ") {
				return strings.TrimPrefix(a, "tcp ")
			}
		}
		t.Fatal("no tcp")
		return ""
	}()
	axfr := func(k *api.DnsTsigKey) int {
		m := new(dns.Msg)
		m.SetAxfr("apps.example.de.")
		tr := &dns.Transfer{}
		if k != nil {
			m.SetTsig(k.Name+".", k.Algorithm+".", 300, time.Now().Unix())
			tr.TsigProvider = dnsserver.KeyProvider(dnsserver.Key{Name: k.Name, Algorithm: k.Algorithm, Secret: k.Secret})
		}
		ch, err := tr.In(m, tcpAddr)
		if err != nil {
			return 0
		}
		n := 0
		for env := range ch {
			if env.Error != nil {
				return 0
			}
			n += len(env.RR)
		}
		return n
	}
	if n := axfr(nil); n != 0 {
		t.Fatalf("transfer without key: %d records", n)
	}
	if n := axfr(&key); n < 6 {
		t.Fatalf("transfer with key: %d records", n)
	}
	// The transfer is recorded after the last envelope has been sent, so the
	// client can see the end of the transfer before the record is written.
	var got api.DnsZone
	for deadline := time.Now().Add(5 * time.Second); ; {
		got = api.DnsZone{}
		admin.do("GET", "/dns/zones/"+z.Id, nil, &got)
		if got.LastTransfer != nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got.LastTransfer == nil || got.LastTransfer.Client != "127.0.0.1" {
		t.Fatalf("last transfer: %+v", got.LastTransfer)
	}

	// RFC 2136 updates are not supported; there is no update key.
	if code := admin.do("POST", "/dns/zones/"+z.Id+"/tsig-key", map[string]any{"purpose": "update"}, nil); code == 200 {
		t.Fatalf("update key: %d", code)
	}
	m := new(dns.Msg)
	m.SetUpdate("apps.example.de.")
	rr, _ := dns.NewRR(`_acme-challenge.git.apps.example.de. 60 IN TXT "kX9q2"`)
	m.Insert([]dns.RR{rr})
	if r, _, _ := (&dns.Client{Net: "tcp", Timeout: 2 * time.Second}).Exchange(m, tcpAddr); r != nil && r.Rcode == dns.RcodeSuccess {
		t.Fatal("update accepted")
	}

	// Live check of the delegation with fake resolvers.
	var chk api.DnsZoneCheck
	if code := viewer.do("POST", "/dns/zones/"+z.Id+"/checks", api.DnsCheckRequest{Kind: "delegation"}, &chk); code != 200 || chk.Ok ||
		len(chk.Servers) != 5 || deref(chk.ParentZone) != "example.de" {
		t.Fatalf("delegation before: %d %+v", code, chk)
	}
	f.delegated.Store(true)
	if code := viewer.do("POST", "/dns/zones/"+z.Id+"/checks", api.DnsCheckRequest{Kind: "delegation"}, &chk); code != 200 || chk.Rows[0].Visible != 5 {
		t.Fatalf("delegation after: %d %+v", code, chk.Rows)
	}
	if code := viewer.do("POST", "/dns/zones/"+z.Id+"/checks", api.DnsCheckRequest{Kind: "wildcard"}, nil); code != 400 {
		t.Fatalf("wildcard check on an authoritative zone: %d", code)
	}
	var lk api.DnsZoneCheck
	if code := viewer.do("POST", "/dns/lookups", api.DnsLookupRequest{Name: "ns1.apps.example.de", Type: "A", Values: &[]string{"203.0.113.10"},
		Authoritative: ptr(true)}, &lk); code != 200 || len(lk.Rows) != 1 || lk.Rows[0].Total != 5 {
		t.Fatalf("lookup: %d %+v", code, lk)
	}

	if code := admin.do("DELETE", "/dns/zones/"+z.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	e.h.syncDNS(context.Background())
	if running, _, _ := e.h.dns.srv.Status(); running {
		t.Fatal("dns server still running without zones")
	}
	events, _ := e.db.ListAudit(context.Background(), store.AuditFilter{ActionPrefix: "dns."})
	actions := map[string]bool{}
	for _, ev := range events {
		actions[ev.Action] = true
		raw, _ := json.Marshal(ev)
		if strings.Contains(string(raw), key.Secret) {
			t.Fatal("secret in the audit log")
		}
	}
	for _, a := range []string{"dns.zone.create", "dns.record.create", "dns.tsig.reveal", "dns.zone.delete"} {
		if !actions[a] {
			t.Errorf("audit %s missing", a)
		}
	}
}

func TestDNSProviderZone(t *testing.T) {
	e, _, prov := dnsEnv(t)
	admin := e.admin()
	const tok = "good-token"
	var z api.DnsZone
	in := api.DnsZoneInput{Name: "example.de", Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderHetzner), Token: ptr("wrong")}
	if code := admin.do("POST", "/dns/zones", in, &z); code != 201 || !z.HasToken || z.TokenOk {
		t.Fatalf("create: %d %+v", code, z)
	}
	var tc api.DnsTokenCheck
	if code := admin.do("POST", "/dns/zones/"+z.Id+"/token-check", nil, &tc); code != 200 || tc.Ok {
		t.Fatalf("wrong token: %d %+v", code, tc)
	}
	if code := admin.do("PATCH", "/dns/zones/"+z.Id, api.DnsZonePatch{Token: ptr(tok)}, nil); code != 200 {
		t.Fatalf("patch token: %d", code)
	}
	if code := admin.do("POST", "/dns/zones/"+z.Id+"/token-check", nil, &tc); code != 200 || !tc.Ok {
		t.Fatalf("token check: %d %+v", code, tc)
	}
	var applied api.DnsApplyResult
	if code := admin.do("POST", "/dns/zones/"+z.Id+"/wildcard-apply", nil, &applied); code != 200 || len(applied.Records) != 2 {
		t.Fatalf("apply: %d %+v", code, applied)
	}
	if v, _ := prov.Get(context.Background(), "*", "AAAA"); !slices.Equal(v, []string{"2001:db8:10::10"}) {
		t.Fatalf("provider records: %v", prov.recs)
	}
	var chk api.DnsZoneCheck
	if code := admin.do("POST", "/dns/zones/"+z.Id+"/checks", api.DnsCheckRequest{Kind: "wildcard"}, &chk); code != 200 || len(chk.Rows) != 2 ||
		chk.Rows[0].Visible == 0 || len(chk.Items) != 1 || chk.Items[0].State != api.DnsCheckItemStateOk {
		t.Fatalf("wildcard check: %d %+v", code, chk)
	}
	// DynDNS: a new public address is written to the provider.
	if code := admin.do("PATCH", "/dns/zones/"+z.Id, api.DnsZonePatch{Dyndns: ptr(true)}, nil); code != 200 {
		t.Fatalf("dyndns on: %d", code)
	}
	cur, _ := e.db.GetDNSZone(context.Background(), z.Id)
	e.h.dynDNSZone(context.Background(), cur, netip.MustParseAddr("203.0.113.99"), netip.Addr{})
	if v, _ := prov.Get(context.Background(), "*", "A"); !slices.Equal(v, []string{"203.0.113.99"}) {
		t.Fatalf("dyndns: %v", v)
	}
	admin.do("GET", "/dns/zones/"+z.Id, nil, &z)
	if z.DyndnsState == nil || deref(z.DyndnsState.Ipv4) != "203.0.113.99" || z.LastChecks["wildcard"].Kind != "wildcard" {
		t.Fatalf("zone state: %+v", z)
	}
	// The token never comes back.
	raw, _ := json.Marshal(z)
	if strings.Contains(string(raw), tok) {
		t.Fatal("token returned")
	}
	if code := admin.do("POST", "/dns/zones/"+z.Id+"/records", api.DnsRecordInput{Name: "x", Type: "A", Value: "203.0.113.1"}, nil); code != 400 {
		t.Fatalf("record in a provider zone: %d", code)
	}
	// The delegation of a subdomain goes into the provider zone via its API.
	var sub api.DnsZone
	if code := admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: "apps.example.de", Mode: api.DnsZoneModeAuthoritative}, &sub); code != 201 {
		t.Fatalf("sub zone: %d", code)
	}
	admin.do("GET", "/dns/zones/"+sub.Id, nil, &sub)
	if deref(sub.DelegationVia) != "example.de" {
		t.Fatalf("delegationVia: %v", sub.DelegationVia)
	}
	var applied2 api.DnsApplyResult
	if code := admin.do("POST", "/dns/zones/"+sub.Id+"/delegation-apply", nil, &applied2); code != 200 || len(applied2.Records) != 3 {
		t.Fatalf("delegation apply: %d %+v", code, applied2)
	}
	if v, _ := prov.Get(context.Background(), "apps", "NS"); !slices.Equal(v, []string{"ns1.apps.example.de"}) {
		t.Fatalf("delegation at the provider: %v", prov.recs)
	}
}

// The assistant runs the wizard: the plan creates the zone, waits at the
// step for a person at the registrar and continues by itself once the
// delegation is visible.
func TestDNSAssistantPlan(t *testing.T) {
	e, f, _ := dnsEnv(t)
	admin := e.admin()
	_, token := e.assistantBot(admin, "dns-bot", auth.RoleAssistant)
	res := e.mcpTool(token, "dns_check", map[string]any{"name": "ns1.apps.example.de", "type": "A"})
	if res.IsError || !strings.Contains(res.Content[0].Text, `"rows"`) {
		t.Fatalf("dns_check: %+v", res)
	}
	res = e.mcpTool(token, "dns_zone_create", map[string]any{"name": "apps.example.de", "mode": "authoritative"})
	if res.IsError {
		t.Fatalf("propose: %+v", res)
	}
	var out struct {
		ApprovalID string `json:"approvalId"`
	}
	_ = json.Unmarshal([]byte(res.Content[0].Text), &out)
	var a api.ApprovalRequest
	admin.do("GET", "/approvals/"+out.ApprovalID, nil, &a)
	if len(a.Steps) != 2 || a.Steps[1].Human == nil || deref(a.Steps[1].Human.AutoCheck) != "dns_delegation" ||
		!strings.Contains(a.Steps[1].Human.Instruction, "ns1.apps NS") && !strings.Contains(a.Steps[1].Human.Instruction, "apps NS ns1.apps.example.de.") {
		t.Fatalf("plan: %+v", a.Steps)
	}
	if code := admin.do("POST", "/approvals/"+out.ApprovalID+"/approve", api.ApprovalDecisionRequest{}, &a); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	a = e.waitApproval(admin, out.ApprovalID, func(a api.ApprovalRequest) bool { return a.Status == api.ApprovalStatusWaiting })
	if a.Steps[0].Status != api.PlanStepStatusSucceeded {
		t.Fatalf("zone step: %+v", a.Steps[0])
	}
	if l := deref(a.Steps[1].Human.Link); !strings.HasPrefix(l, "/domains/dns/new?zone=") || strings.Contains(l, "{id}") {
		t.Fatalf("link: %s", l)
	}
	f.delegated.Store(true)
	a = e.waitApproval(admin, out.ApprovalID, finished)
	if a.Status != api.ApprovalStatusExecuted || deref(a.Steps[1].Human.CompletedBy) != "CON10ER" {
		t.Fatalf("plan: %s %+v", a.Status, a.Steps[1].Human)
	}
}
