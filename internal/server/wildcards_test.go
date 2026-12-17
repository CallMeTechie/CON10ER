package server

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnscheck"
	"github.com/callmetechie/con10er/internal/dnstest"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// wildcardResolvers answer like public resolvers and the name server of
// the provider (INWX) for kanzlei-weber.de: cname is the CNAME of
// _acme-challenge.kanzlei-weber.de (empty = none). Names in the zone of the
// built-in DNS server are asked from it (own), so that the test TXT through
// the delegation is real.
type wildcardResolvers struct {
	mu    sync.Mutex
	cname string
	own   string
}

func (f *wildcardResolvers) set(v string) {
	f.mu.Lock()
	f.cname = v
	f.mu.Unlock()
}

func (f *wildcardResolvers) Exchange(ctx context.Context, m *dns.Msg, addr, _ string) (*dns.Msg, time.Duration, error) {
	q := m.Question[0]
	r := new(dns.Msg)
	r.SetReply(m)
	add := func(s string) {
		rr, _ := dns.NewRR(s)
		r.Answer = append(r.Answer, rr)
	}
	f.mu.Lock()
	cname, own := f.cname, f.own
	f.mu.Unlock()
	name := strings.ToLower(q.Name)
	switch {
	case name == "kanzlei-weber.de." && q.Qtype == dns.TypeNS:
		add("kanzlei-weber.de. 3600 IN NS ns.inwx.de.")
	case name == "ns.inwx.de." && q.Qtype == dns.TypeA:
		add("ns.inwx.de. 3600 IN A 192.0.2.99")
	case name == "_acme-challenge.kanzlei-weber.de." && cname != "":
		add("_acme-challenge.kanzlei-weber.de. 300 IN CNAME " + cname)
		if q.Qtype == dns.TypeTXT && addr != "192.0.2.99:53" && own != "" {
			ask := new(dns.Msg)
			ask.SetQuestion(dns.Fqdn(cname), dns.TypeTXT)
			if resp, err := dns.ExchangeContext(ctx, ask, own); err == nil {
				r.Answer = append(r.Answer, resp.Answer...)
			}
		}
	case strings.HasSuffix(name, ".apps.kanzlei-weber.de.") && own != "":
		ask := new(dns.Msg)
		ask.SetQuestion(q.Name, q.Qtype)
		resp, err := dns.ExchangeContext(ctx, ask, own)
		if err != nil {
			return nil, 0, err
		}
		r.Answer, r.Rcode = resp.Answer, resp.Rcode
	default:
		r.Rcode = dns.RcodeNameError
	}
	return r, 2 * time.Millisecond, nil
}

func TestEdgeWildcards(t *testing.T) {
	f := &wildcardResolvers{}
	sw := &switchLimits{}
	e := newEnvWith(t, func(o *Options) {
		o.DNS = DNSOptions{Listen: "127.0.0.1:0", SyncInterval: time.Hour, DynDNSInterval: time.Hour,
			Checker: &dnscheck.Checker{Ex: f, Resolvers: dnscheck.PublicResolvers},
			PublicIPs: func(context.Context) (netip.Addr, netip.Addr) {
				return netip.MustParseAddr("203.0.113.10"), netip.Addr{}
			}}
		o.License = LicenseOptions{Limits: sw, NoLoop: true}
		o.Edge.Interval = time.Hour
		o.Edge.ACMEDirectory = "https://127.0.0.1:1/dir" // never a real CA
		o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:0", "127.0.0.1:0"
	})
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer-wc", auth.RoleViewer)
	ctx := context.Background()

	// Without the licence nothing can be set up (clear message, audited).
	var apiErr api.Error
	in := api.EdgeWildcardInput{Domain: ptr("kanzlei-weber.de"), Method: api.EdgeWildcardMethodCname}
	if code := admin.do("POST", "/edge/wildcards", in, &apiErr); code != 403 || !strings.Contains(apiErr.Message, "Wildcard-Zertifikate") {
		t.Fatalf("without licence: %d %+v", code, apiErr)
	}
	sw.pro.Store(true)

	// The CNAME delegation needs a zone of the built-in DNS server.
	if code := admin.do("POST", "/edge/wildcards", in, &apiErr); code != 400 || !strings.Contains(apiErr.Message, "eigene Zone") {
		t.Fatalf("without own zone: %d %+v", code, apiErr)
	}
	var zone api.DnsZone
	if code := admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: "apps.kanzlei-weber.de", Mode: api.DnsZoneModeAuthoritative}, &zone); code != 201 {
		t.Fatalf("zone: %d", code)
	}
	e.h.syncDNS(ctx)
	f.mu.Lock()
	f.own = waitDNS(t, e)
	f.mu.Unlock()

	if code := viewer.do("POST", "/edge/wildcards", in, nil); code != 403 {
		t.Fatalf("viewer creates: %d", code)
	}
	var w api.EdgeWildcard
	if code := admin.do("POST", "/edge/wildcards", in, &w); code != 201 {
		t.Fatalf("create: %d", code)
	}
	target := "kanzlei-weber-de.acme.apps.kanzlei-weber.de"
	if w.State != api.EdgeWildcardStateSetup || deref(w.CnameTarget) != target || deref(w.Provider) != "INWX" ||
		w.ChallengeName != "_acme-challenge.kanzlei-weber.de" || deref(w.ZoneName) != "apps.kanzlei-weber.de" {
		t.Fatalf("wildcard %+v", w)
	}
	if code := admin.do("POST", "/edge/wildcards", api.EdgeWildcardInput{Domain: ptr("*.kanzlei-weber.de"), Method: api.EdgeWildcardMethodCname}, nil); code != 409 {
		t.Fatalf("same domain twice: %d", code)
	}

	// Live check: missing, wrong and correct CNAME.
	var chk api.EdgeWildcardCheck
	if code := viewer.do("POST", "/edge/wildcards/"+w.Id+"/check", nil, &chk); code != 200 || chk.Ok {
		t.Fatalf("check without CNAME: %d %+v", code, chk)
	}
	f.set("anderswo.example.")
	if admin.do("POST", "/edge/wildcards/"+w.Id+"/check", nil, &chk); chk.Ok || !strings.Contains(deref(chk.Message), "statt auf "+target) {
		t.Fatalf("wrong CNAME: %+v", chk)
	}
	solver := e.h.wildcardSolver(store.EdgeWildcard{Domain: "kanzlei-weber.de", Method: store.WildcardCNAME, ZoneID: zone.Id},
		[]store.DNSZone{{ID: zone.Id, Name: "apps.kanzlei-weber.de", Mode: store.DNSModeAuthoritative}})
	if err := solver.(edge.Preparer).Ready(ctx, "kanzlei-weber.de"); err == nil || !strings.Contains(err.Error(), "anderswo.example") {
		t.Fatalf("solver accepts a wrong CNAME: %v", err)
	}
	f.set(target + ".")
	chk = api.EdgeWildcardCheck{}
	if code := admin.do("POST", "/edge/wildcards/"+w.Id+"/check", nil, &chk); code != 200 || !chk.Ok || len(chk.Rows) != 2 ||
		chk.Rows[0].Visible != 5 || chk.Rows[1].Visible != 5 || chk.Servers[4].Label != "INWX" {
		raw, _ := json.Marshal(chk)
		t.Fatalf("correct CNAME: %d %s", code, raw)
	}
	if err := solver.(edge.Preparer).Ready(ctx, "kanzlei-weber.de"); err != nil {
		t.Fatalf("solver: %v", err)
	}
	// The challenge itself is served at the target of the CNAME.
	if err := solver.Present(ctx, "kanzlei-weber.de", "", "wert-1"); err != nil {
		t.Fatal(err)
	}
	m := new(dns.Msg)
	m.SetQuestion(target+".", dns.TypeTXT)
	if r, err := dns.Exchange(m, f.own); err != nil || len(r.Answer) != 1 || r.Answer[0].(*dns.TXT).Txt[0] != "wert-1" {
		t.Fatalf("challenge at the target: %v %v", r, err)
	}
	_ = solver.CleanUp(ctx, "kanzlei-weber.de", "", "wert-1")
	var list api.EdgeWildcardList
	if admin.do("GET", "/edge/wildcards", nil, &list); len(list.Items) != 1 || list.Items[0].LastCheck == nil || !list.Items[0].LastCheck.Ok ||
		!list.Licensed || list.Ingress == api.EdgeWildcardListIngressEdge || !list.DnsServerRunning {
		t.Fatalf("list %+v", list)
	}

	// The zone in the built-in DNS server itself.
	var own api.EdgeWildcard
	if code := admin.do("POST", "/edge/wildcards", api.EdgeWildcardInput{Domain: ptr("apps.kanzlei-weber.de"), Method: api.EdgeWildcardMethodCon10erDns}, &own); code != 201 ||
		deref(own.ZoneId) != zone.Id {
		t.Fatalf("own zone: %d %+v", code, own)
	}
	if code := admin.do("POST", "/edge/wildcards", api.EdgeWildcardInput{Domain: ptr("fremd.de"), Method: api.EdgeWildcardMethodCon10erDns}, &apiErr); code != 400 {
		t.Fatalf("foreign domain in own DNS: %d", code)
	}

	// RFC 2136 to a DNS server of the customer, with TSIG.
	const secret = "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LTEyMzQ="
	cust := dnstest.NewAuthority("extern.test")
	cust.Keys["acme-con10er."] = secret
	addr := cust.Start(t)
	rin := api.EdgeWildcardInput{Domain: ptr("extern.test"), Method: api.EdgeWildcardMethodRfc2136,
		Rfc2136: &api.EdgeWildcardRfc2136Input{Server: addr, KeyName: "acme-con10er"}}
	if code := admin.do("POST", "/edge/wildcards", rin, &apiErr); code != 400 || !strings.Contains(apiErr.Message, "Secret") {
		t.Fatalf("without secret: %d %+v", code, apiErr)
	}
	rin.Rfc2136.Secret = ptr(secret)
	var ext api.EdgeWildcard
	if code := admin.do("POST", "/edge/wildcards", rin, &ext); code != 201 || ext.Rfc2136 == nil || !ext.Rfc2136.HasSecret ||
		ext.Rfc2136.Algorithm != "hmac-sha256" {
		t.Fatalf("rfc2136: %d %+v", code, ext)
	}
	chk = api.EdgeWildcardCheck{}
	if code := admin.do("POST", "/edge/wildcards/"+ext.Id+"/check", nil, &chk); code != 200 || !chk.Ok || len(chk.Items) != 4 {
		t.Fatalf("rfc2136 check: %d %+v", code, chk)
	}
	if len(cust.TXT("_acme-challenge.extern.test")) != 0 || cust.Updates != 2 {
		t.Fatalf("test record left: %v (%d updates)", cust.TXT("_acme-challenge.extern.test"), cust.Updates)
	}
	// An empty secret keeps the stored one; a wrong one fails the check.
	upd := api.EdgeWildcardInput{Method: api.EdgeWildcardMethodRfc2136, Rfc2136: &api.EdgeWildcardRfc2136Input{Server: addr, KeyName: "acme-con10er"}}
	if code := admin.do("PUT", "/edge/wildcards/"+ext.Id, upd, &ext); code != 200 || !ext.Rfc2136.HasSecret {
		t.Fatalf("keep secret: %d", code)
	}
	upd.Rfc2136.Secret = ptr("d3Jvbmctd3Jvbmctd3Jvbmc=")
	admin.do("PUT", "/edge/wildcards/"+ext.Id, upd, &ext)
	if admin.do("POST", "/edge/wildcards/"+ext.Id+"/check", nil, &chk); chk.Ok || !strings.Contains(deref(chk.Message), "TSIG") {
		t.Fatalf("wrong secret: %+v", chk)
	}

	// Obtaining needs CON10ER Edge as entrance (GateControl has no DNS-01).
	if code := admin.do("POST", "/edge/wildcards/"+w.Id+"/issue", nil, &apiErr); code != 409 || !strings.Contains(apiErr.Message, "GateControl") {
		t.Fatalf("issue without Edge: %d %+v", code, apiErr)
	}
	if err := e.db.SetSetting(ctx, settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}
	if code := admin.do("POST", "/edge/wildcards/"+w.Id+"/issue", nil, &w); code != 200 || !w.Enabled || w.State != api.EdgeWildcardStatePending {
		t.Fatalf("issue: %d %+v", code, w)
	}

	// Edge gets the enabled wildcards; without licence they are not renewed.
	ws := e.h.edgeWildcards(ctx)
	if len(ws) != 1 || ws[0].Domain != "kanzlei-weber.de" || ws[0].NoRenew {
		t.Fatalf("edge wildcards %+v", ws)
	}
	sw.pro.Store(false)
	if ws := e.h.edgeWildcards(ctx); len(ws) != 1 || !ws[0].NoRenew {
		t.Fatalf("without licence %+v", ws)
	}
	if code := admin.do("POST", "/edge/wildcards/"+w.Id+"/issue", nil, nil); code != 403 {
		t.Fatalf("issue without licence: %d", code)
	}
	// Removing stays possible.
	if code := admin.do("DELETE", "/edge/wildcards/"+own.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}

	events, _ := e.db.ListAudit(ctx, store.AuditFilter{ActionPrefix: "edge.wildcard."})
	got := map[string]bool{}
	for _, ev := range events {
		got[ev.Action+"/"+ev.Outcome] = true
		if raw, _ := json.Marshal(ev); strings.Contains(string(raw), secret) {
			t.Fatal("TSIG secret in the audit log")
		}
	}
	for _, a := range []string{"edge.wildcard.create/denied", "edge.wildcard.create/success", "edge.wildcard.update/success",
		"edge.wildcard.issue/denied", "edge.wildcard.issue/success", "edge.wildcard.delete/success"} {
		if !got[a] {
			t.Errorf("audit %s missing: %v", a, got)
		}
	}
}

// The assistant sets up a delegated wildcard: the plan creates it, waits at
// the step for a person at the provider and continues once the CNAME is
// visible.
func TestEdgeWildcardAssistantPlan(t *testing.T) {
	f := &wildcardResolvers{}
	e := newEnvWith(t, func(o *Options) {
		o.DNS = DNSOptions{Listen: "127.0.0.1:0", SyncInterval: time.Hour, DynDNSInterval: time.Hour,
			Checker: &dnscheck.Checker{Ex: f, Resolvers: dnscheck.PublicResolvers}}
		o.ApprovalTick = 200 * time.Millisecond
		o.Edge.Interval = time.Hour
	})
	admin := e.admin()
	var zone api.DnsZone
	if code := admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: "apps.kanzlei-weber.de", Mode: api.DnsZoneModeAuthoritative}, &zone); code != 201 {
		t.Fatalf("zone: %d", code)
	}
	_, token := e.assistantBot(admin, "wc-bot", auth.RoleAssistant)
	if res := e.mcpTool(token, "wildcard_list", nil); res.IsError || !strings.Contains(res.Content[0].Text, `"licensed":true`) {
		t.Fatalf("wildcard_list: %+v", res)
	}
	res := e.mcpTool(token, "wildcard_create", map[string]any{"domain": "kanzlei-weber.de", "method": "cname"})
	if res.IsError {
		t.Fatalf("propose: %+v", res)
	}
	var out struct {
		ApprovalID string `json:"approvalId"`
	}
	_ = json.Unmarshal([]byte(res.Content[0].Text), &out)
	var a api.ApprovalRequest
	admin.do("GET", "/approvals/"+out.ApprovalID, nil, &a)
	if len(a.Steps) != 2 || deref(a.Steps[0].Risk) != api.PlanStepRiskHigh || a.Steps[1].Human == nil ||
		deref(a.Steps[1].Human.AutoCheck) != "wildcard_cname" ||
		!strings.Contains(a.Steps[1].Human.Instruction, "bei INWX") ||
		!strings.Contains(a.Steps[1].Human.Instruction, "CNAME kanzlei-weber-de.acme.apps.kanzlei-weber.de.") {
		raw, _ := json.Marshal(a.Steps)
		t.Fatalf("plan: %s", raw)
	}
	if code := admin.do("POST", "/approvals/"+out.ApprovalID+"/approve", api.ApprovalDecisionRequest{}, &a); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	a = e.waitApproval(admin, out.ApprovalID, func(a api.ApprovalRequest) bool { return a.Status == api.ApprovalStatusWaiting })
	f.set("kanzlei-weber-de.acme.apps.kanzlei-weber.de.")
	a = e.waitApproval(admin, out.ApprovalID, finished)
	if a.Status != api.ApprovalStatusExecuted || deref(a.Steps[1].Human.CompletedBy) != "CON10ER" {
		t.Fatalf("plan: %s %+v", a.Status, a.Steps[1].Human)
	}
}

func TestRouteCertificateFromWildcard(t *testing.T) {
	now := time.Now()
	na := now.Add(60 * 24 * time.Hour)
	certs := []store.ProxyCertificate{{Name: "*.kanzlei-weber.de", Status: "valid", Issuer: "Let's Encrypt", NotAfter: &na}}
	for host, want := range map[string]string{"shop.kanzlei-weber.de": "*.kanzlei-weber.de", "kanzlei-weber.de": "*.kanzlei-weber.de",
		"a.b.kanzlei-weber.de": "a.b.kanzlei-weber.de"} {
		c := routeCertificate(store.ProxyRoute{Hostname: host, TLSMode: routes.TLSAuto}, certs, now)
		if deref(c.Name) != want {
			t.Errorf("%s: %+v", host, c)
		}
	}
}
