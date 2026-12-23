package server

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsprovider/ovhfake"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/store"
)

// ovhDNS answers for a zone at the fake of OVH: the resolvers know its two
// name servers, those hand out the published records. behind lists servers
// that do not have the last changes yet, silent ones that do not answer.
type ovhDNS struct {
	api            *ovhfake.API
	zone           string
	mu             sync.Mutex
	behind, silent map[string]bool
}

const ovhNS1, ovhNS2 = "192.0.2.11:53", "192.0.2.12:53"

func (f *ovhDNS) set(m *map[string]bool, addrs ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	*m = map[string]bool{}
	for _, a := range addrs {
		(*m)[a] = true
	}
}

func (f *ovhDNS) Exchange(_ context.Context, m *dns.Msg, addr, _ string) (*dns.Msg, time.Duration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := m.Question[0]
	r := new(dns.Msg)
	r.SetReply(m)
	add := func(s string) {
		rr, err := dns.NewRR(s)
		if err != nil {
			panic(err)
		}
		r.Answer = append(r.Answer, rr)
	}
	name := strings.TrimSuffix(strings.ToLower(q.Name), ".")
	switch {
	case f.silent[addr]:
		return nil, 0, context.DeadlineExceeded
	case name == f.zone && q.Qtype == dns.TypeNS:
		add(q.Name + " 3600 IN NS dns1.ovh.example.")
		add(q.Name + " 3600 IN NS ns1.ovh.example.")
	case name == "dns1.ovh.example" && q.Qtype == dns.TypeA:
		add(q.Name + " 3600 IN A 192.0.2.11")
	case name == "ns1.ovh.example" && q.Qtype == dns.TypeA:
		add(q.Name + " 3600 IN A 192.0.2.12")
	default:
		if f.behind[addr] {
			break
		}
		sub := strings.TrimSuffix(strings.TrimSuffix(name, f.zone), ".")
		typ := dns.TypeToString[q.Qtype]
		vals := f.api.Published(f.zone, sub, typ)
		if len(vals) == 0 && !strings.HasPrefix(sub, "_") && !strings.Contains(sub, ".") {
			vals = f.api.Published(f.zone, "*", typ)
		}
		for _, v := range vals {
			if typ == "TXT" {
				v = `"` + v + `"`
			}
			add(q.Name + " 60 IN " + typ + " " + v)
		}
	}
	if len(r.Answer) == 0 {
		r.Rcode = dns.RcodeNameError
	}
	return r, time.Millisecond, nil
}

// ovhOptions let the server use the fake, with short waits.
func ovhOptions(o *Options, a *ovhfake.API, zone string) *ovhDNS {
	f := &ovhDNS{api: a, zone: zone}
	o.DNS = DNSOptions{Listen: "127.0.0.1:0", SyncInterval: time.Hour, DynDNSInterval: time.Hour,
		Checker: &dnscheck.Checker{Ex: f, Resolvers: dnscheck.PublicResolvers},
		PublicIPs: func(context.Context) (netip.Addr, netip.Addr) {
			return netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("2001:db8::10")
		},
		Provider: func(kind, token, zone string) (dnsprovider.Provider, error) {
			return dnsprovider.New(kind, token, zone, dnsprovider.Options{BaseURL: a.URL()})
		},
		providerWait: providerWait{limit: 300 * time.Millisecond, check: 30 * time.Millisecond, pause: 10 * time.Millisecond}}
	o.Edge.Interval = time.Hour
	o.Edge.ACMEDirectory = "https://127.0.0.1:1/dir" // never a real CA
	o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:0", "127.0.0.1:0"
	return f
}

func checkItemOf(c api.EdgeWildcardCheck, id string) string {
	for _, it := range c.Items {
		if it.Id == id {
			return string(it.State)
		}
	}
	return ""
}

func TestEdgeWildcardProviderAPI(t *testing.T) {
	const zoneName, challenge = "example.net", "_acme-challenge.apps"
	a := ovhfake.New(zoneName)
	defer a.Close()
	sw := &switchLimits{}
	sw.pro.Store(true)
	var f *ovhDNS
	e := newEnvWith(t, func(o *Options) {
		f = ovhOptions(o, a, zoneName)
		o.License = LicenseOptions{Limits: sw, NoLoop: true}
	})
	admin := e.admin()
	ctx := context.Background()
	a.Seed(zoneName, challenge, "TXT", "somebody-else")

	var apiErr api.Error
	in := api.EdgeWildcardInput{Domain: ptr("apps.example.net"), Method: api.EdgeWildcardMethodProviderApi}
	if code := admin.do("POST", "/edge/wildcards", in, &apiErr); code != 400 || !strings.Contains(apiErr.Message, "Zone beim Anbieter") {
		t.Fatalf("without a zone: %d %+v", code, apiErr)
	}
	var noAPI, zone api.DnsZone
	admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: "strato.example", Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderStrato)}, &noAPI)
	if code := admin.do("POST", "/edge/wildcards", api.EdgeWildcardInput{Domain: ptr("strato.example"), Method: api.EdgeWildcardMethodProviderApi}, &apiErr); code != 400 ||
		!strings.Contains(apiErr.Message, "keine API-Anbindung") {
		t.Fatalf("provider without API: %d %+v", code, apiErr)
	}
	if code := admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: zoneName, Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderOvh),
		Token: ptr(a.Token())}, &zone); code != 201 || !zone.HasToken {
		t.Fatalf("zone: %d", code)
	}
	sw.pro.Store(false)
	if code := admin.do("POST", "/edge/wildcards", in, &apiErr); code != 403 {
		t.Fatalf("without licence: %d", code)
	}
	sw.pro.Store(true)
	// A zone the domain does not lie in.
	if code := admin.do("POST", "/edge/wildcards", api.EdgeWildcardInput{Domain: ptr("other.example"), Method: api.EdgeWildcardMethodProviderApi,
		ZoneId: ptr(zone.Id)}, &apiErr); code != 400 {
		t.Fatalf("foreign zone: %d", code)
	}
	var w api.EdgeWildcard
	if code := admin.do("POST", "/edge/wildcards", in, &w); code != 201 || deref(w.ZoneId) != zone.Id || deref(w.Provider) != "OVH" {
		t.Fatalf("create: %d %+v", code, w)
	}

	check := func() api.EdgeWildcardCheck {
		t.Helper()
		var c api.EdgeWildcardCheck
		if code := admin.do("POST", "/edge/wildcards/"+w.Id+"/check", nil, &c); code != 200 {
			t.Fatalf("check: %d", code)
		}
		return c
	}
	onlyForeign := func() {
		t.Helper()
		if got := a.Published(zoneName, challenge, "TXT"); !slices.Equal(got, []string{"somebody-else"}) {
			t.Fatalf("TXT after cleanup: %v", got)
		}
	}
	if c := check(); !c.Ok || len(c.Items) != 5 {
		raw, _ := json.Marshal(c)
		t.Fatalf("good access: %s", raw)
	}
	onlyForeign()

	// Each problem is named.
	for _, x := range []struct {
		name       string
		breakIt    func()
		item, text string
	}{
		{"secret", func() { a.AppSecret = "other00000000000" }, "access", "Application Secret"},
		{"zone", func() { a.Zones = nil }, "provider_zone", "in diesem OVH-Konto nicht"},
		{"right", func() { a.Rules = a.Rules[:3] }, "right", "DELETE /domain/zone/example.net/record/*"},
		{"write right only", func() { a.Rules, a.HideCredential = a.Rules[:2], true }, "right", "fehlt ein Recht"},
	} {
		secret, zones, rules := a.AppSecret, a.Zones, a.Rules
		x.breakIt()
		c := check()
		a.AppSecret, a.Zones, a.Rules, a.HideCredential = secret, zones, rules, false
		if c.Ok || checkItemOf(c, x.item) != "error" || !strings.Contains(deref(c.Message), x.text) {
			raw, _ := json.Marshal(c)
			t.Errorf("%s: %s", x.name, raw)
		}
		onlyForeign()
	}

	// Not visible at one of the servers yet: no error, the same value stays
	// and the next check finishes.
	f.set(&f.behind, ovhNS2)
	c := check()
	if c.Ok || checkItemOf(c, "visible") != "warning" || !strings.Contains(deref(c.Message), "ns1.ovh.example") || strings.Contains(deref(c.Message), "dns1.ovh.example") {
		raw, _ := json.Marshal(c)
		t.Fatalf("not visible yet: %s", raw)
	}
	probe := a.Published(zoneName, challenge, "TXT")
	if len(probe) != 2 || !strings.HasPrefix(probe[0], probePrefix) {
		t.Fatalf("probe: %v", probe)
	}
	check()
	if again := a.Published(zoneName, challenge, "TXT"); !slices.Equal(probe, again) {
		t.Fatalf("a second probe: %v", again)
	}
	f.set(&f.behind)
	if c := check(); !c.Ok {
		t.Fatalf("visible now: %+v", c)
	}
	onlyForeign()
	// One left behind by a restart is removed.
	a.Seed(zoneName, challenge, "TXT", probePrefix+"old")
	check()
	onlyForeign()

	// The solver: two values at once, wait for all servers, clean up.
	row, err := e.db.GetEdgeWildcard(store.Unscoped(ctx), w.Id)
	if err != nil {
		t.Fatal(err)
	}
	s := e.h.wildcardSolver(row, nil)
	if err := s.(edge.Preparer).Ready(ctx, row.Domain); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"value-domain", "value-wildcard"} {
		if err := s.Present(ctx, row.Domain, "", v); err != nil {
			t.Fatal(err)
		}
	}
	if got := a.Published(zoneName, challenge, "TXT"); len(got) != 3 {
		t.Fatalf("both values: %v", got)
	}
	f.set(&f.behind, ovhNS1)
	if err := s.(edge.Waiter).Wait(ctx, row.Domain, "value-domain"); err == nil || !strings.Contains(err.Error(), "dns1.ovh.example") {
		t.Fatalf("not visible: %v", err)
	}
	go func() { time.Sleep(50 * time.Millisecond); f.set(&f.behind) }()
	if err := s.(edge.Waiter).Wait(ctx, row.Domain, "value-domain"); err != nil {
		t.Fatalf("visible after a while: %v", err)
	}
	// A dead server does not hold it up, but one has to answer.
	f.set(&f.silent, ovhNS2)
	if err := s.(edge.Waiter).Wait(ctx, row.Domain, "value-wildcard"); err != nil {
		t.Fatalf("one server silent: %v", err)
	}
	f.set(&f.silent, ovhNS1, ovhNS2)
	if err := s.(edge.Waiter).Wait(ctx, row.Domain, "value-wildcard"); err == nil || !strings.Contains(err.Error(), "antworten nicht") {
		t.Fatalf("all silent: %v", err)
	}
	f.set(&f.silent)
	_ = s.CleanUp(ctx, row.Domain, "", "value-domain")
	if got := a.Published(zoneName, challenge, "TXT"); !slices.Equal(got, []string{"somebody-else", "value-wildcard"}) {
		t.Fatalf("after the first cleanup: %v", got)
	}
	_ = s.CleanUp(ctx, row.Domain, "", "value-wildcard")
	onlyForeign()

	// A CNAME of the delegation is in the way.
	id := a.Seed(zoneName, challenge, "CNAME", "apps.acme.example.")
	if err := s.(edge.Preparer).Ready(ctx, row.Domain); err == nil || !strings.Contains(err.Error(), "CNAME") {
		t.Fatalf("leftover CNAME %d: %v", id, err)
	}
	if c := check(); c.Ok || checkItemOf(c, "cname") != "error" {
		t.Fatalf("check with CNAME: %+v", c)
	}

	// Another provider never gets the access of this one.
	var moved api.DnsZone
	admin.do("PATCH", "/dns/zones/"+zone.Id, api.UpdateDNSZoneJSONRequestBody{Provider: ptr(api.DnsProviderCloudflare)}, &moved)
	if moved.HasToken {
		t.Fatal("the access stays with the new provider")
	}
	admin.do("PATCH", "/dns/zones/"+zone.Id, api.UpdateDNSZoneJSONRequestBody{Provider: ptr(api.DnsProviderOvh), Token: ptr(a.Token())}, &moved)
	if !moved.HasToken {
		t.Fatal("no access stored")
	}

	// Without the access it says so; nothing of it gets out.
	admin.do("PATCH", "/dns/zones/"+zone.Id, api.UpdateDNSZoneJSONRequestBody{ClearToken: ptr(true)}, nil)
	if err := s.(edge.Preparer).Ready(ctx, row.Domain); err == nil || !strings.Contains(err.Error(), "kein API-Zugang") {
		t.Fatalf("no token: %v", err)
	}
	admin.do("DELETE", "/dns/zones/"+zone.Id, nil, nil)
	if c := check(); c.Ok || !strings.Contains(deref(c.Message), "gibt es in CON10ER nicht mehr") {
		t.Fatalf("zone deleted: %+v", c)
	}
	events, _ := e.db.ListAudit(ctx, store.AuditFilter{})
	raw, _ := json.Marshal(events)
	for _, secret := range []string{a.AppKey, a.AppSecret, a.ConsumerKey} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("a key in the audit log")
		}
	}
}

// The operator sees whether the app domain is ready and can set it up;
// customers neither see nor change anything of it.
func TestCloudAppDomain(t *testing.T) {
	const app = "apps.example.net"
	a := ovhfake.New(app)
	defer a.Close()
	s := newStackCloudWith(t, func(o *Options) { ovhOptions(o, a, app) }, 10)
	ctx := store.Unscoped(context.Background())
	if err := s.db.SetSetting(ctx, settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}
	get := func() api.CloudAppDomain {
		t.Helper()
		var d api.CloudAppDomain
		if code := s.admin.do("GET", "/cloud/app-domain", nil, &d); code != 200 {
			t.Fatalf("app domain: %d", code)
		}
		return d
	}
	if d := get(); d.Domain != "" || d.Dns.State != "none" || d.Certificate.State != "none" || !d.OwnTenant {
		t.Fatalf("no app domain: %+v", d)
	}
	var set api.CloudSettings
	s.admin.do("GET", "/cloud/settings", nil, &set)
	set.AppDomain = app
	if code := s.admin.do("PUT", "/cloud/settings", set, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	if d := get(); d.Dns.State != "missing" || !slices.Equal(d.Dns.Expected, []string{"203.0.113.10", "2001:db8::10"}) || d.Zone != nil {
		t.Fatalf("nothing set up: %+v", d)
	}
	_, lena := s.order(t, cloudOrder("lena"))
	// Zone, access and certificate for the app domain are the operator's.
	zoneIn := api.DnsZoneInput{Name: app, Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderOvh), Token: ptr(a.Token())}
	wcIn := api.EdgeWildcardInput{Domain: ptr(app), Method: api.EdgeWildcardMethodProviderApi}
	for path, body := range map[string]any{"/dns/zones": zoneIn, "/edge/wildcards": wcIn} {
		if code := lena.do("POST", path, body, nil); code < 400 {
			t.Errorf("customer sets up %s: %d", path, code)
		}
	}
	if code := lena.do("GET", "/cloud/app-domain", nil, nil); code != 403 {
		t.Errorf("customer reads the state: %d", code)
	}
	var zone api.DnsZone
	if code := s.admin.do("POST", "/dns/zones", zoneIn, &zone); code != 201 {
		t.Fatalf("zone: %d", code)
	}
	a.Seed(app, "*", "A", "198.51.100.7")
	if d := get(); d.Dns.State != "different" || d.Zone == nil || !d.Zone.CanApply || d.Zone.Provider != "ovh" {
		t.Fatalf("other address: %+v", d)
	}
	if code := s.admin.do("POST", "/dns/zones/"+zone.Id+"/wildcard-apply", nil, nil); code != 200 {
		t.Fatalf("apply: %d", code)
	}
	if d := get(); d.Dns.State != "ok" || !slices.Equal(d.Dns.Found, []string{"203.0.113.10", "2001:db8::10"}) {
		t.Fatalf("after apply: %+v", d)
	}
	var w api.EdgeWildcard
	if code := s.admin.do("POST", "/edge/wildcards", wcIn, &w); code != 201 {
		t.Fatalf("wildcard: %d", code)
	}
	if d := get(); d.Certificate.State != "setup" || deref(d.Certificate.Method) != api.EdgeWildcardMethodProviderApi {
		t.Fatalf("certificate: %+v", d)
	}
	for _, x := range [][2]string{{"GET", "/dns/zones/" + zone.Id}, {"PATCH", "/dns/zones/" + zone.Id}, {"DELETE", "/dns/zones/" + zone.Id},
		{"POST", "/dns/zones/" + zone.Id + "/token-check"}, {"POST", "/dns/zones/" + zone.Id + "/wildcard-apply"},
		{"POST", "/edge/wildcards/" + w.Id + "/check"}, {"POST", "/edge/wildcards/" + w.Id + "/issue"}, {"DELETE", "/edge/wildcards/" + w.Id}} {
		var body any
		if x[0] == "PATCH" {
			body = api.UpdateDNSZoneJSONRequestBody{ClearToken: ptr(true)}
		}
		if code := lena.do(x[0], x[1], body, nil); code != 404 && code != 403 {
			t.Errorf("customer %s %s: %d", x[0], x[1], code)
		}
	}
	var zones []api.DnsZone
	var list api.EdgeWildcardList
	lena.do("GET", "/dns/zones", nil, &zones)
	lena.do("GET", "/edge/wildcards", nil, &list)
	if len(zones) != 0 || len(list.Items) != 0 {
		t.Errorf("customer sees %v %v", zones, list.Items)
	}
}
