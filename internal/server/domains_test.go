package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/gatecontrol/gctest"
	"github.com/callmetechie/con10er/internal/store"
)

const domainsTestCompose = `services:
  web:
    image: nginx:1.27-alpine
    ports:
      - "443:8443"
    depends_on: [api]
  api:
    image: ghcr.io/acme/shop-api
    expose: ["8080"]
    depends_on: [db, redis]
  adminer:
    image: adminer:4.8
    ports:
      - "8081:8080"
  mqtt:
    image: eclipse-mosquitto:2
    ports:
      - "8883:8883"
  db:
    image: postgres:16.6
    ports:
      - "5432:5432"
  redis:
    image: redis:7.4
  worker:
    image: ghcr.io/acme/shop-worker
`

// fakeDNS answers from a map; it can be changed while a test runs.
type fakeDNS struct{ m map[string]domains.Answer }

func (f *fakeDNS) Via() string { return "1.1.1.1, 9.9.9.9" }
func (f *fakeDNS) Lookup(_ context.Context, host string) (domains.Answer, error) {
	if a, ok := f.m[host]; ok {
		return a, nil
	}
	// Like a real zone: a wildcard answers every name below it.
	if i := strings.IndexByte(host, '.'); i > 0 {
		if a, ok := f.m["*"+host[i:]]; ok {
			return a, nil
		}
	}
	return domains.Answer{NotFound: true}, nil
}

func svcOf(t *testing.T, p api.StackDomainProposal, name string) api.StackDomainService {
	t.Helper()
	for _, s := range p.Services {
		if s.Service == name {
			return s
		}
	}
	t.Fatalf("service %s missing", name)
	return api.StackDomainService{}
}

func TestDomainsAPI(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Gateway.Interval = -1 })
	ctx := context.Background()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-far", Name: "srv-far", Kind: store.EnvironmentAgent,
		CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := e.db.CreateStack(ctx, store.Stack{ID: "st-shop", EnvironmentID: "env-far", Name: "shop-prod", CreatedAt: time.Now(),
		CreatedBy: "admin", DraftCompose: domainsTestCompose}); err != nil {
		t.Fatal(err)
	}
	dns := &fakeDNS{m: map[string]domains.Answer{
		"shop.example.de":   {IPv4: []string{"203.0.113.10"}},
		"*.shop.example.de": {IPv4: []string{"203.0.113.10"}},
	}}
	e.h.registerDNSResolver(dns)
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer-dom", auth.RoleViewer)
	// GateControl at 203.0.113.10: the target of the DNS records.
	f := gctest.New(fakeGCToken)
	defer f.Close()
	f.Lock(func(f *gctest.Fake) { f.InfoValue.PublicIPv4, f.InfoValue.PublicIPv6 = "203.0.113.10", "" })
	if code := admin.do("POST", "/gatecontrol/connect", map[string]any{"url": f.URL, "token": fakeGCToken}, nil); code != 200 {
		t.Fatalf("connect: %d", code)
	}
	e.h.gc.wg.Wait()

	var p api.StackDomainProposal
	if code := admin.do("GET", "/stacks/st-shop/domains", nil, &p); code != 200 || p.Configured || len(p.Services) != 7 || !p.Supported {
		t.Fatalf("get: %d %+v", code, p)
	}
	body := map[string]any{"domain": "Shop.Example.de"}
	if code := admin.do("POST", "/stacks/st-shop/domains/proposal", body, &p); code != 200 {
		t.Fatalf("proposal: %d", code)
	}
	if p.Domain != "shop.example.de" || deref(p.DnsVia) != "1.1.1.1, 9.9.9.9" {
		t.Fatalf("proposal %+v", p)
	}
	want := map[string]string{"web": "main", "api": "subdomain", "adminer": "subdomain", "mqtt": "tcp", "db": "internal",
		"redis": "internal", "worker": "internal"}
	for svc, m := range want {
		if s := svcOf(t, p, svc); string(s.Mode) != m {
			t.Errorf("%s: %s (%s)", svc, s.Mode, s.Reason.Text)
		}
	}
	if web := svcOf(t, p, "web"); web.Dns == nil || web.Dns.Status != "ok" || deref(web.Address) != "https://shop.example.de" {
		t.Errorf("web dns/address: %+v", web)
	}
	if api := svcOf(t, p, "api"); api.Dns == nil || !deref(api.Dns.Wildcard) {
		t.Errorf("api wildcard: %+v", api.Dns)
	}
	if len(p.DnsRecords) != 2 || p.DnsRecords[1].Name != "*.shop.example.de" || p.DnsRecords[1].Status != "ok" {
		t.Errorf("records %+v", p.DnsRecords)
	}
	removed := map[string]bool{}
	for _, rp := range p.Preview.RemovedPorts {
		removed[rp.Service+" "+rp.Port] = true
	}
	for _, k := range []string{"web 443:8443", "adminer 8081:8080", "db 5432:5432", "mqtt 8883:8883"} {
		if !removed[k] {
			t.Errorf("preview misses %s: %+v", k, p.Preview.RemovedPorts)
		}
	}
	if !slices.Contains(p.Preview.LostPorts, "5432") || slices.Contains(p.Preview.LostPorts, "443") || slices.Contains(p.Preview.LostPorts, "8883") {
		t.Errorf("lost ports %v", p.Preview.LostPorts)
	}
	if !p.Preview.ComposeChanged || deref(p.Preview.Revision) != 1 || deref(p.Preview.Network) != "shop-prod_default" || len(p.Preview.Routes) != 4 {
		t.Errorf("preview %+v", p.Preview)
	}
	if p.Certificate.Mode != "single" {
		t.Errorf("certificate %+v", p.Certificate)
	}
	// Changing a row: api as path.
	body["services"] = []map[string]any{{"service": "api", "mode": "path"}}
	if code := admin.do("POST", "/stacks/st-shop/domains/proposal", body, &p); code != 200 || deref(svcOf(t, p, "api").Address) != "https://shop.example.de/api" ||
		svcOf(t, p, "api").ProposedMode != "subdomain" {
		t.Fatalf("path: %d %+v", code, svcOf(t, p, "api"))
	}
	if sp := svcOf(t, p, "api").StripPrefix; sp == nil || *sp {
		t.Fatalf("strip prefix default: %v", sp)
	}
	body["services"] = []map[string]any{{"service": "api", "mode": "path", "stripPrefix": true}}
	if code := admin.do("POST", "/stacks/st-shop/domains/proposal", body, &p); code != 200 || !deref(svcOf(t, p, "api").StripPrefix) {
		t.Fatalf("strip prefix: %d %+v", code, svcOf(t, p, "api"))
	}
	body["services"] = []map[string]any{{"service": "api", "mode": "subdomain", "stripPrefix": true}}
	var sub api.StackDomainProposal
	if code := admin.do("POST", "/stacks/st-shop/domains/proposal", body, &sub); code != 200 || svcOf(t, sub, "api").StripPrefix != nil {
		t.Fatalf("strip prefix without path: %d %+v", code, svcOf(t, sub, "api"))
	}
	body["services"] = []map[string]any{{"service": "nope", "mode": "main"}}
	if code := admin.do("POST", "/stacks/st-shop/domains/proposal", body, nil); code != 400 {
		t.Fatalf("unknown service: %d", code)
	}
	delete(body, "services")

	// Viewers may look, not apply.
	if code := viewer.do("GET", "/stacks/st-shop/domains", nil, nil); code != 200 {
		t.Fatalf("viewer get: %d", code)
	}
	if code := viewer.do("POST", "/stacks/st-shop/domains", body, nil); code != 403 {
		t.Fatalf("viewer apply: %d", code)
	}

	// A manual route with the same hostname blocks the apply.
	manual := map[string]any{"environmentId": "env-far", "kind": "http", "hostname": "api.shop.example.de",
		"target": map[string]any{"kind": "service", "project": "other", "service": "x", "port": 80}}
	var mr api.ProxyRoute
	if code := admin.do("POST", "/proxy/routes", manual, &mr); code != 201 {
		t.Fatalf("manual: %d", code)
	}
	body["deploy"] = false
	if code := admin.do("POST", "/stacks/st-shop/domains", body, nil); code != 409 {
		t.Fatalf("conflict: %d", code)
	}
	if routes, _ := e.db.ListProxyRoutes(ctx, "env-far"); len(routes) != 1 {
		t.Fatalf("nothing may be written on a conflict: %d routes", len(routes))
	}
	if code := admin.do("DELETE", "/proxy/routes/"+mr.Id, nil, nil); code != 204 {
		t.Fatal("delete manual")
	}

	var res api.StackDomainApplyResult
	if code := admin.do("POST", "/stacks/st-shop/domains", body, &res); code != 202 {
		t.Fatalf("apply: %d", code)
	}
	if len(res.Routes) != 4 || !res.ComposeChanged || res.Operation != nil {
		t.Fatalf("result %+v", res)
	}
	st, _ := e.db.GetStack(ctx, "st-shop")
	if strings.Contains(st.DraftCompose, "443:8443") || strings.Contains(st.DraftCompose, "5432:5432") || st.DraftVersion != 2 {
		t.Fatalf("draft:\n%s", st.DraftCompose)
	}
	for _, r := range res.Routes {
		if r.Source != "stack" || deref(r.Target.Project) != "shop-prod" {
			t.Errorf("route %+v", r)
		}
		if r.Kind == "tcp" && (deref(r.EntryPort) != 8883 || deref(r.Target.Port) != 1883 || r.Tls != "auto") {
			t.Errorf("tcp route %+v", r)
		}
		if r.Hostname == "admin.shop.example.de" && !r.RouteLogin {
			t.Errorf("admin route %+v", r)
		}
	}

	if code := admin.do("GET", "/stacks/st-shop/domains", nil, &p); code != 200 || !p.Configured || p.Stale || p.Domain != "shop.example.de" ||
		p.AppliedBy == nil || svcOf(t, p, "adminer").RouteId == nil || !svcOf(t, p, "adminer").RouteLogin {
		t.Fatalf("after apply: %d %+v", code, p)
	}
	// Applying again changes nothing in compose.yaml and keeps the routes.
	if code := admin.do("POST", "/stacks/st-shop/domains", body, &res); code != 202 || res.ComposeChanged {
		t.Fatalf("again: %d %+v", code, res)
	}
	if routes, _ := e.db.ListProxyRoutes(ctx, "env-far"); len(routes) != 4 {
		t.Fatalf("routes after second apply: %d", len(routes))
	}
	// A new service makes the decision stale.
	if _, err := e.db.SaveStackDraft(ctx, "st-shop", st.DraftCompose+"  grafana:\n    image: grafana/grafana:11\n", "", 2, "admin", time.Now()); err != nil {
		t.Fatal(err)
	}
	if code := admin.do("GET", "/stacks/st-shop/domains", nil, &p); code != 200 || !p.Stale || len(p.NewServices) != 1 ||
		!deref(svcOf(t, p, "grafana").New) {
		t.Fatalf("stale: %+v", p)
	}

	// Routes in the overview carry the DNS state and the stack.
	var list []api.ProxyRoute
	if code := admin.do("GET", "/proxy/routes?dns=true", nil, &list); code != 200 || len(list) != 4 {
		t.Fatalf("list %d", code)
	}
	for _, r := range list {
		if r.Dns == nil || deref(r.StackId) != "st-shop" {
			t.Errorf("route %s: dns %+v stack %v", r.Hostname, r.Dns, r.StackId)
		}
	}

	// As a plan: nextshop.de has no records yet, so a step for a person comes first.
	if _, err := e.db.SaveStackDraft(ctx, "st-shop", domainsTestCompose, "", 3, "admin", time.Now()); err != nil {
		t.Fatal(err)
	}
	planBody := map[string]any{"domain": "nextshop.de", "apply": "plan"}
	res = api.StackDomainApplyResult{}
	if code := admin.do("POST", "/stacks/st-shop/domains", planBody, &res); code != 202 || res.Approval == nil {
		var ae api.Error
		admin.do("POST", "/stacks/st-shop/domains", planBody, &ae)
		t.Fatalf("plan: %d %s", code, ae.Message)
	}
	var tools []string
	for _, s := range res.Approval.Steps {
		tools = append(tools, s.Tool)
	}
	wantTools := []string{toolHumanStep, "gateway_setup", toolDomainsRoutes, toolDomainsCompose, toolDomainsCertificates, toolDomainsVerify}
	if !slices.Equal(tools, wantTools) {
		t.Fatalf("plan steps %v", tools)
	}
	hs := res.Approval.Steps[0]
	if hs.Human == nil || hs.Human.DnsRecords == nil || len(*hs.Human.DnsRecords) != 2 || deref(hs.Human.AutoCheck) != humanCheckDNS ||
		!strings.Contains(hs.Summary, "nextshop.de") {
		t.Fatalf("human step %+v", hs)
	}
	if !strings.Contains(res.Approval.Steps[3].Summary, "Revision") || !strings.Contains(res.Approval.Steps[2].Summary, "über Gateway srv-far") ||
		!strings.Contains(res.Approval.Steps[4].Summary, "GateControl holt") {
		t.Errorf("steps: %s | %s | %s", res.Approval.Steps[2].Summary, res.Approval.Steps[3].Summary, res.Approval.Steps[4].Summary)
	}
	// The step completes itself once the records resolve.
	r, _ := e.db.GetApproval(ctx, res.Approval.Id)
	steps := decodePlan(r)
	pr, err := e.h.requesterPrincipal(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	ctxP := context.WithValue(ctx, ctxPrincipal, pr)
	if e.h.humanDone(ctxP, steps[0]) {
		t.Fatal("done before the records exist")
	}
	dns.m["nextshop.de"] = domains.Answer{IPv4: []string{"203.0.113.10"}}
	dns.m["*.nextshop.de"] = domains.Answer{IPv4: []string{"203.0.113.10"}}
	if !e.h.humanDone(ctxP, steps[0]) {
		var hc humanArgs
		_ = json.Unmarshal(steps[0].Arguments, &hc)
		t.Fatalf("not done with records: %+v", hc.Check)
	}

	// Removing the domain removes the routes.
	if code := viewer.do("DELETE", "/stacks/st-shop/domains", nil, nil); code != 403 {
		t.Fatalf("viewer remove: %d", code)
	}
	if code := admin.do("DELETE", "/stacks/st-shop/domains", nil, nil); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	if routes, _ := e.db.ListProxyRoutes(ctx, "env-far"); len(routes) != 0 {
		t.Fatalf("routes left: %d", len(routes))
	}
	events, _ := e.db.ListAudit(ctx, store.AuditFilter{ActionPrefix: "stack.domain."})
	if len(events) < 3 {
		for _, ev := range events {
			t.Log(ev.Action, ev.Outcome)
		}
		t.Fatalf("audit events %d", len(events))
	}
}

// TestFourEyesDomainDeploy: under the deploy rule a domain change prepares
// routes and revision, but the deploy waits for a four-eyes approval – when
// applied directly, as a plan and in the step domains_compose.
func TestFourEyesDomainDeploy(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.Gateway.Interval = -1 })
	ctx := context.Background()
	if err := e.db.CreateEnvironment(ctx, store.Environment{ID: "env-fe", Name: "srv-fe", Kind: store.EnvironmentAgent,
		CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := e.db.CreateStack(ctx, store.Stack{ID: "st-fe", EnvironmentID: "env-fe", Name: "shop-fe", CreatedAt: time.Now(),
		CreatedBy: "admin", DraftCompose: domainsTestCompose}); err != nil {
		t.Fatal(err)
	}
	e.h.registerDNSResolver(&fakeDNS{m: map[string]domains.Answer{}})
	admin := e.admin()
	pending := func() []api.ApprovalRequest {
		var list []api.ApprovalRequest
		admin.do("GET", "/approvals?status=pending", nil, &list)
		return list
	}

	// Rule off (default): no request; deploy: false never files one either.
	var res api.StackDomainApplyResult
	if code := admin.do("POST", "/stacks/st-fe/domains", map[string]any{"domain": "fe.example.de", "deploy": false}, &res); code != 202 ||
		res.Approval != nil || deref(res.DeployAwaitsApproval) {
		t.Fatalf("rule off: %d %+v", code, res)
	}
	if _, err := e.db.SaveStackDraft(ctx, "st-fe", domainsTestCompose, "", 2, "admin", time.Now()); err != nil {
		t.Fatal(err)
	}
	if code := admin.do("PUT", "/approval-rules/deploy", api.ApprovalRuleInput{Enabled: true}, nil); code != 200 {
		t.Fatalf("rule: %d", code)
	}
	if code := admin.do("POST", "/stacks/st-fe/domains", map[string]any{"domain": "fe.example.de", "deploy": false}, &res); code != 202 ||
		res.Approval != nil || len(pending()) != 0 {
		t.Fatalf("deploy false: %d %+v", code, res)
	}
	if _, err := e.db.SaveStackDraft(ctx, "st-fe", domainsTestCompose, "", 4, "admin", time.Now()); err != nil {
		t.Fatal(err)
	}

	// Directly: routes and revision are saved, the deploy waits.
	res = api.StackDomainApplyResult{}
	if code := admin.do("POST", "/stacks/st-fe/domains", map[string]any{"domain": "fe.example.de"}, &res); code != 202 {
		var er api.Error
		admin.do("POST", "/stacks/st-fe/domains", map[string]any{"domain": "fe.example.de"}, &er)
		t.Fatalf("apply: %d %+v", code, er)
	}
	if !deref(res.DeployAwaitsApproval) || res.Approval == nil || res.Operation != nil || !res.ComposeChanged || len(res.Routes) != 4 {
		t.Fatalf("result %+v", res)
	}
	a := *res.Approval
	if !deref(a.FourEyes) || deref(a.Rule) != store.RuleDeploy || len(a.Steps) != 1 || a.Steps[0].Tool != toolFourEyesDeploy ||
		a.Steps[0].Arguments["domain"] != "fe.example.de" || !strings.Contains(a.Steps[0].Summary, "nach Domain fe.example.de") ||
		!strings.Contains(a.Title, "Deploy shop-fe nach Domain fe.example.de auf srv-fe") {
		t.Fatalf("request %+v", a)
	}
	st, _ := e.db.GetStack(ctx, "st-fe")
	if st.ActiveRevision != nil || strings.Contains(st.DraftCompose, "443:8443") || st.DraftVersion != 6 ||
		a.Steps[0].Arguments["draftVersion"] != float64(6) {
		t.Fatalf("stack: active %v draft %d args %v", st.ActiveRevision, st.DraftVersion, a.Steps[0].Arguments)
	}
	if list := pending(); len(list) != 1 || list[0].Id != a.Id {
		t.Fatalf("pending %+v", list)
	}
	var audit api.AuditPage
	admin.do("GET", "/audit?action=stack.domain.deploy_held", nil, &audit)
	if len(audit.Items) != 1 || audit.Items[0].ResourceId == nil || *audit.Items[0].ResourceId != "st-fe" {
		t.Fatalf("audit: %+v", audit.Items)
	}
	// The requester cannot approve the own request; a flagged second person
	// can, and then the domain deploy runs (here it fails: the host has no
	// connection – but neither the rule nor the draft check stops it).
	if st, code := errCode(t, admin, "POST", "/approvals/"+a.Id+"/approve", api.ApprovalDecisionRequest{}); st != 403 || code != "own_request" {
		t.Fatalf("own approval: %d %s", st, code)
	}
	e.userWithRole(admin, "vera", auth.RoleAdministrator)
	if code := admin.do("PATCH", "/users/"+userID(t, admin, "vera"), api.UpdateUserRequest{CanApprove: ptr(true)}, nil); code != 200 {
		t.Fatalf("flag: %d", code)
	}
	vera := e.client()
	vera.do("POST", "/auth/login", api.LoginRequest{Username: ptr("vera"), Password: "user password 12"}, nil)
	if code := vera.do("POST", "/approvals/"+a.Id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	var done api.ApprovalRequest
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		admin.do("GET", "/approvals/"+a.Id, nil, &done)
		if done.Steps[0].Status != "pending" && done.Steps[0].Status != "running" {
			break
		}
	}
	if msg := deref(done.Steps[0].Error); done.Steps[0].Status != "failed" || strings.Contains(msg, "Vier-Augen") || strings.Contains(msg, "Entwurf") {
		t.Fatalf("approved deploy: %s %q", done.Steps[0].Status, msg)
	}

	// As a plan: the step domains_compose deploys, so the plan needs four eyes.
	if _, err := e.db.SaveStackDraft(ctx, "st-fe", domainsTestCompose, "", 6, "admin", time.Now()); err != nil {
		t.Fatal(err)
	}
	res = api.StackDomainApplyResult{}
	if code := admin.do("POST", "/stacks/st-fe/domains", map[string]any{"domain": "other.example.de", "apply": "plan"}, &res); code != 202 ||
		res.Approval == nil {
		t.Fatalf("plan: %d %+v", code, res)
	}
	if !deref(res.Approval.FourEyes) || deref(res.Approval.Rule) != store.RuleDeploy || deref(res.DeployAwaitsApproval) {
		t.Fatalf("plan request %+v", res.Approval)
	}

	// domains_compose outside a four-eyes plan (rule switched on later)
	// files its own request instead of deploying.
	r, err := e.db.GetApproval(ctx, a.Id)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := e.h.requesterPrincipal(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	pctx := store.WithTenant(context.WithValue(ctx, ctxPrincipal, pr), store.DefaultTenantID)
	_, err = e.h.runDomainsCompose(pctx, &domainApplyArgs{StackID: "st-fe", StackDomainInput: api.StackDomainInput{Domain: "fe.example.de"}})
	var he *httpError
	if !errors.As(err, &he) || he.Code != "four_eyes_required" {
		t.Fatalf("domains_compose: %v", err)
	}
	if list := pending(); len(list) != 2 {
		t.Fatalf("pending after domains_compose: %d", len(list))
	}
	if st, _ := e.db.GetStack(ctx, "st-fe"); st.ActiveRevision != nil {
		t.Fatal("deployed without four eyes")
	}
	// The plan's steps: domains_compose and a rollback in domains_verify deploy.
	for _, c := range []struct {
		step planStep
		want bool
	}{
		{planStep{Tool: toolDomainsCompose}, true},
		{planStep{Tool: toolDomainsApply, Arguments: json.RawMessage(`{"deploy":false}`)}, false},
		{planStep{Tool: toolDomainsApply, Arguments: json.RawMessage(`{}`)}, true},
		{planStep{Tool: toolDomainsVerify, Arguments: json.RawMessage(`{}`)}, false},
		{planStep{Tool: toolDomainsVerify, Arguments: json.RawMessage(`{"rollbackRevision":3}`)}, true},
	} {
		if got := stepDeploys(c.step); got != c.want {
			t.Errorf("stepDeploys(%s %s) = %v", c.step.Tool, c.step.Arguments, got)
		}
	}
}
