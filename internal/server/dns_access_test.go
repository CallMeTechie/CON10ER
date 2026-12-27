package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnsprovider/ovhfake"
	"github.com/callmetechie/con10er/internal/store"
)

func takeOver(t *testing.T, c *cl, in api.DnsTakeOverInput) map[string]api.DnsTakeOverZone {
	t.Helper()
	var res api.DnsTakeOverResult
	if code := c.do("POST", "/dns/access/zones/take-over", in, &res); code != 200 {
		t.Fatalf("take over: %d", code)
	}
	out := map[string]api.DnsTakeOverZone{}
	for _, z := range res.Zones {
		out[z.Name] = z
	}
	return out
}

func TestDNSAccessTakeOver(t *testing.T) {
	a := ovhfake.New("example.net")
	defer a.Close()
	a.Zones = []string{"example.net", "example.org", "own.example", "taken.example", "old.example"}
	f := newTenantFixtureWith(t, func(o *Options) { ovhOptions(o, a, "example.net") })
	ctx := context.Background()
	c := f.adminA
	access := func(token string) api.DnsAccessInput {
		return api.DnsAccessInput{Provider: ptr(api.DnsProviderOvh), Token: &token}
	}
	take := func(zones ...string) api.DnsTakeOverInput {
		return api.DnsTakeOverInput{Provider: ptr(api.DnsProviderOvh), Token: ptr(a.AccountToken()), Zones: zones}
	}

	// What exists before: an own DNS server, a zone at another provider, a
	// zone of another tenant.
	var own, old api.DnsZone
	c.do("POST", "/dns/zones", api.DnsZoneInput{Name: "own.example", Mode: api.DnsZoneModeAuthoritative, TargetIpv4: ptr("203.0.113.9")}, &own)
	c.do("POST", "/dns/zones", api.DnsZoneInput{Name: "old.example", Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderHetzner),
		Token: ptr("hetzner-token"), WildcardNames: &[]string{"apps"}}, &old)
	if code := f.adminB.do("POST", "/dns/zones", api.DnsZoneInput{Name: "taken.example", Mode: api.DnsZoneModeProvider}, nil); code != 201 {
		t.Fatalf("zone of B: %d", code)
	}

	// Errors of the access come through, without the secret.
	var apiErr api.Error
	wrong := "eu:" + a.ClientID + ":wrongsecret"
	if code := c.do("POST", "/dns/access/zones", access(wrong), &apiErr); code != 400 || !strings.Contains(apiErr.Message, "Client-Secret ist falsch") ||
		strings.Contains(apiErr.Message, "wrongsecret") {
		t.Fatalf("wrong secret: %d %+v", code, apiErr)
	}
	for _, in := range []api.DnsAccessInput{{}, access(""), {Provider: ptr(api.DnsProviderStrato), Token: ptr("x")}, {ZoneId: &own.Id},
		{ZoneId: &old.Id, Token: ptr("x")}} {
		if code := c.do("POST", "/dns/access/zones", in, nil); code != 400 {
			t.Errorf("%+v: %d", in, code)
		}
	}

	var list api.DnsAccessZoneList
	if code := c.do("POST", "/dns/access/zones", access(a.AccountToken()), &list); code != 200 {
		t.Fatalf("list: %d", code)
	}
	got := map[string]string{}
	for _, z := range list.Zones {
		got[z.Name] = string(z.State)
	}
	if len(got) != 5 || got["example.net"] != "new" || got["own.example"] != "authoritative" || got["old.example"] != "connected" || got["taken.example"] != "new" {
		t.Fatalf("list: %v", got)
	}

	res := takeOver(t, c, take("Example.net.", "example.net", "example.org", "own.example", "old.example", "taken.example", "stranger.example"))
	for name, want := range map[string]api.DnsTakeOverZoneResult{"example.net": "created", "example.org": "created", "old.example": "updated",
		"own.example": "skipped", "taken.example": "skipped", "stranger.example": "skipped"} {
		if r := res[name]; r.Result != want || (want == "skipped") != (r.Message != nil) {
			t.Errorf("%s: %+v", name, r)
		}
	}
	z := res["example.net"].Zone
	if z == nil || !z.HasToken || !z.TokenOk || z.State != "active" || z.AssistantNames || deref(z.Provider) != "ovh" {
		t.Fatalf("created: %+v", z)
	}
	if u := res["old.example"].Zone; u.Id != old.Id || deref(u.Provider) != "ovh" || !slices.Equal(u.WildcardNames, []string{"apps"}) {
		t.Fatalf("updated: %+v", u)
	}
	if s, err := f.e.db.GetDNSZone(store.Unscoped(ctx), own.Id); err != nil || s.Mode != store.DNSModeAuthoritative || len(s.Token) != 0 || s.TargetIPv4 != "203.0.113.9" {
		t.Fatalf("own zone changed: %+v %v", s, err)
	}
	// Every zone has its own sealed copy that opens, in the right tenant.
	s, err := f.e.db.GetDNSZone(store.Unscoped(ctx), z.Id)
	if err != nil || s.TenantID != f.a.Id || strings.Contains(string(s.Token), a.ClientSecret) {
		t.Fatalf("stored: %+v %v", s, err)
	}
	if tok, err := f.e.h.openDNSToken(s); err != nil || tok != a.AccountToken() {
		t.Fatalf("token: %v", err)
	}
	for _, l := range a.Log() {
		if !strings.HasPrefix(l, "GET ") {
			t.Errorf("taking over changes something at OVH: %s", l)
		}
	}

	// Later with the stored access; a new domain shows up.
	a.Zones = append(a.Zones, "later.example")
	if code := c.do("POST", "/dns/access/zones", api.DnsAccessInput{ZoneId: &z.Id}, &list); code != 200 || len(list.Zones) != 6 {
		t.Fatalf("list with the stored access: %d %+v", code, list)
	}
	if r := takeOver(t, c, api.DnsTakeOverInput{ZoneId: &z.Id, Zones: []string{"later.example"}, AssistantNames: ptr(true)})["later.example"]; r.Result != "created" ||
		!r.Zone.AssistantNames {
		t.Fatalf("later: %+v", r)
	}
	// Not ticked again: the choice for an existing zone stays.
	if r := takeOver(t, c, api.DnsTakeOverInput{ZoneId: &z.Id, Zones: []string{"later.example"}, AssistantNames: ptr(false)})["later.example"]; r.Result != "updated" ||
		!r.Zone.AssistantNames {
		t.Fatalf("again: %+v", r)
	}

	// Other tenants and people without the right.
	if code := f.adminB.do("POST", "/dns/access/zones", api.DnsAccessInput{ZoneId: &z.Id}, nil); code != 404 {
		t.Errorf("access of another tenant: %d", code)
	}
	viewer := f.e.userWithRole(f.admin, "leser", auth.RoleViewer)
	if code := viewer.do("POST", "/dns/access/zones", access(a.AccountToken()), nil); code != 403 {
		t.Errorf("list without the right: %d", code)
	}
	if code := viewer.do("POST", "/dns/access/zones/take-over", take("example.net"), nil); code != 403 {
		t.Errorf("take over without the right: %d", code)
	}

	// A policy that is not enough is stored as such.
	a.Actions = a.Actions[:2]
	if r := takeOver(t, c, take("example.org"))["example.org"]; r.Result != "updated" || r.Zone.TokenOk || !strings.Contains(deref(r.Zone.TokenInfo), "record/create") {
		t.Errorf("right missing: %+v", r.Zone)
	}

	var page api.AuditPage
	c.do("GET", "/audit?action=dns.zone.&limit=100", nil, &page)
	b, _ := json.Marshal(page)
	if strings.Contains(string(b), a.ClientSecret) || strings.Count(string(b), `"takeOver":true`) != 6 {
		t.Errorf("audit: %s", b)
	}
}

func TestDNSAssistantNames(t *testing.T) {
	a := ovhfake.New("example.net")
	defer a.Close()
	a.Zones = []string{"example.net", "example.org"}
	f := newTenantFixtureWith(t, func(o *Options) { ovhOptions(o, a, "example.net") })
	c := f.admin
	zoneOf := func(id string) (z api.DnsZone) {
		t.Helper()
		if code := c.do("GET", "/dns/zones/"+id, nil, &z); code != 200 {
			t.Fatalf("zone: %d", code)
		}
		return z
	}
	var zone, manual, own api.DnsZone
	c.do("POST", "/dns/zones", api.DnsZoneInput{Name: "example.net", Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderOvh), Token: ptr(a.AccountToken())}, &zone)
	c.do("POST", "/dns/zones", api.DnsZoneInput{Name: "manual.example", Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderStrato)}, &manual)
	if zone.Id == "" || zone.AssistantNames || manual.Id == "" {
		t.Fatalf("zones: %+v %+v", zone, manual)
	}
	on, off := api.DnsZonePatch{AssistantNames: ptr(true)}, api.DnsZonePatch{AssistantNames: ptr(false)}

	// Nobody but a person in their own session, whatever the value.
	var full api.ApiTokenCreated
	c.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "ci"}, &full)
	_, bot := f.e.assistantBot(c, "bot", auth.RoleAdministrator)
	for name, tok := range map[string]*cl{"API token": f.e.withToken(full.Secret), "service account": f.e.withToken(bot)} {
		for _, p := range []api.DnsZonePatch{on, off} {
			if code := tok.do("PATCH", "/dns/zones/"+zone.Id, p, nil); code != 403 {
				t.Errorf("%s changes the zone: %d", name, code)
			}
		}
		if code := tok.do("POST", "/dns/zones", api.DnsZoneInput{Name: "new.example", Mode: api.DnsZoneModeAuthoritative, AssistantNames: ptr(true)}, nil); code != 403 {
			t.Errorf("%s creates a zone: %d", name, code)
		}
		if code := tok.do("POST", "/dns/access/zones/take-over", api.DnsTakeOverInput{ZoneId: &zone.Id, Zones: []string{"example.org"}, AssistantNames: ptr(true)}, nil); code != 403 {
			t.Errorf("%s takes over: %d", name, code)
		}
		// Everything else still works with a token.
		if code := tok.do("PATCH", "/dns/zones/"+zone.Id, api.DnsZonePatch{TargetIpv4: ptr("203.0.113.7")}, nil); code != 200 {
			t.Errorf("%s: patch: %d", name, code)
		}
	}
	// The assistant acting for the person of the session, and a borrowed view.
	u, err := f.e.db.GetUserByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	g, err := f.e.h.opts.Auth.GrantsIn(context.Background(), u, nil, store.DefaultTenantID)
	if err != nil {
		t.Fatal(err)
	}
	person := func(p principal) context.Context {
		p.User, p.Grants = u, g
		return store.WithTenant(context.WithValue(context.Background(), ctxPrincipal, &p), store.DefaultTenantID)
	}
	for name, ctx := range map[string]context.Context{
		"assistant": withAssistant(person(principal{}), assistantCtx{Assistant: true, Connection: connChat}),
		"view":      person(principal{View: &viewCtx{}}),
	} {
		var he *httpError
		if _, err := f.e.h.UpdateDNSZone(ctx, api.UpdateDNSZoneRequestObject{ZoneId: zone.Id, Body: &on}); !errors.As(err, &he) || he.Status != 403 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if zoneOf(zone.Id).AssistantNames {
		t.Fatal("switched on by a token")
	}

	if code := c.do("PATCH", "/dns/zones/"+manual.Id, on, nil); code != 400 {
		t.Errorf("without access to the provider: %d", code)
	}
	if code := c.do("PATCH", "/dns/zones/"+zone.Id, on, nil); code != 200 || !zoneOf(zone.Id).AssistantNames {
		t.Fatalf("person: %d", code)
	}
	if code := c.do("POST", "/dns/zones", api.DnsZoneInput{Name: "own.example", Mode: api.DnsZoneModeAuthoritative, TargetIpv4: ptr("203.0.113.9"), AssistantNames: ptr(true)}, &own); code != 201 ||
		!own.AssistantNames {
		t.Fatalf("own DNS server: %d %+v", code, own)
	}
	// A new check keeps it, without the access it goes.
	c.do("POST", "/dns/zones/"+zone.Id+"/token-check", nil, nil)
	if z := zoneOf(zone.Id); !z.AssistantNames || !z.TokenOk {
		t.Errorf("after a check: %+v", z)
	}
	if code := c.do("PATCH", "/dns/zones/"+zone.Id, api.DnsZonePatch{ClearToken: ptr(true)}, nil); code != 200 || zoneOf(zone.Id).AssistantNames {
		t.Errorf("without the access: %d", code)
	}
	var page api.AuditPage
	c.do("GET", "/audit?action=dns.zone.update&limit=100", nil, &page)
	b, _ := json.Marshal(page)
	if !strings.Contains(string(b), `"assistantNames":true`) {
		t.Errorf("not in the audit log: %s", b)
	}

	// The tools neither know the field nor accept it.
	for _, tl := range assistantTools() {
		b, _ := json.Marshal(tl.schema)
		if strings.Contains(string(b), "assistantNames") {
			t.Errorf("%s offers assistantNames", tl.name)
		}
		if tl.name == "dns_zone_update" {
			if _, err := tl.prepare(context.Background(), f.e.h, json.RawMessage(`{"zoneId":"`+zone.Id+`","assistantNames":true}`)); err == nil ||
				!strings.Contains(err.Error(), "Unbekanntes Argument") {
				t.Errorf("dns_zone_update: %v", err)
			}
		}
	}
}
