package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/scanassess"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/store"
)

// assessProvider answers assessments with a fixed text.
type assessProvider struct {
	mu     sync.Mutex
	answer string
	status int
	calls  []string // request bodies
	hold   chan struct{}
}

func (f *assessProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.calls = append(f.calls, string(b))
	answer, status, hold := f.answer, f.status, f.hold
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if status != 0 {
		http.Error(w, `{"type":"error","error":{"type":"api_error","message":"down"}}`, status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"id": "m", "type": "message", "role": "assistant", "stop_reason": "end_turn",
		"content": []any{map[string]any{"type": "text", "text": answer}}, "usage": map[string]any{"input_tokens": 1500, "output_tokens": 300}})
}

func (f *assessProvider) set(answer string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer, f.status = answer, status
}

func (f *assessProvider) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

const aiSoon = `{"verdict":"soon","why":["Drei Funde sind wichtig.","Eine Korrektur gibt es schon."],"steps":["Aktualisiere das Image."],"uncertainty":"Ob die Funktion genutzt wird, ist unklar."}`

type assessEnv struct {
	*env
	prov  *assessProvider
	admin *cl
	run   store.ScanRun
}

// newAssessEnv is a server with one recent scan (3 high findings with a fix)
// whose container runs with a public port.
func newAssessEnv(t *testing.T) *assessEnv {
	t.Helper()
	a := &assessEnv{prov: &assessProvider{answer: aiSoon}}
	a.env = newEnvWith(t, func(o *Options) { o.AssistantPolicy = netguard.Policy{AllowPrivate: true} })
	a.admin = a.env.admin()
	a.run = seedScan(t, a.env)
	a.fresh(t, a.run.ID)
	a.containers(container.Summary{ImageID: "sha256:abc", Image: a.run.ImageRef, State: container.StateRunning,
		Ports: []container.PortSummary{{PublicPort: 8080, IP: netip.MustParseAddr("0.0.0.0")}}})
	return a
}

// fresh moves a scan and its database to now.
func (a *assessEnv) fresh(t *testing.T, id string) {
	t.Helper()
	now := time.Now().UTC()
	if _, err := a.db.Exec(`UPDATE scan_runs SET started_at = ` + itoa64(now.Add(-time.Minute).UnixMicro()) + `, db_version = '` + now.Format(time.RFC3339) + `' WHERE id = '` + id + `'`); err != nil {
		t.Fatal(err)
	}
}

func itoa64(n int64) string { b, _ := json.Marshal(n); return string(b) }

// containers says what runs on the host.
func (a *assessEnv) containers(list ...container.Summary) {
	c := &a.h.assess
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m = map[string]*assessHost{a.envID: {at: time.Now().Add(time.Hour), items: list, ok: true}}
}

func (a *assessEnv) connect(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(a.prov)
	t.Cleanup(srv.Close)
	key, model := "sk-assess-key-1234", "test-model"
	if code := a.admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key, ProviderUrl: &srv.URL, Model: &model}, nil); code != 200 {
		t.Fatalf("provider: %d", code)
	}
}

func (a *assessEnv) get(t *testing.T, c *cl) api.ScanAssessment {
	t.Helper()
	var out api.ScanAssessment
	if code := c.do("GET", "/scans/"+a.run.ID+"/assessment", nil, &out); code != 200 {
		t.Fatalf("assessment: %d", code)
	}
	return out
}

func (a *assessEnv) start(c *cl, refresh bool) int {
	return c.do("POST", "/scans/"+a.run.ID+"/assessment", api.StartAssessmentRequest{Lang: "de", Refresh: &refresh}, nil)
}

func (a *assessEnv) settled(t *testing.T, c *cl) api.ScanAssessment {
	t.Helper()
	for range 200 {
		if out := a.get(t, c); out.AiState != api.ScanAssessmentAiStateRunning {
			return out
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("still running")
	return api.ScanAssessment{}
}

// Without a provider the rules answer, for everybody who may see the scan.
func TestAssessmentRulesOnly(t *testing.T) {
	a := newAssessEnv(t)
	viewer := a.userWithRole(a.admin, "vic", auth.RoleViewer)
	out := a.get(t, viewer)
	if out.Verdict != "soon" || out.Headline != "update" || out.Source != "rule" || out.Rule != "high_fixable" || out.AiState != "unavailable" ||
		*out.AiReason != "not_configured" || out.AutoStart || out.CanStart || out.CanConfigure || *out.Facts.Usage != "running" || *out.Facts.Exposure != "public" {
		t.Fatalf("%+v", out)
	}
	if out := a.get(t, a.admin); !out.CanConfigure || out.AutoStart || out.CanStart {
		t.Fatalf("admin: %+v", out)
	}
	if code := a.start(a.admin, false); code != 409 {
		t.Fatalf("start without provider: %d", code)
	}
	var page api.ScanPage
	if code := viewer.do("GET", "/scans", nil, &page); code != 200 || page.Items[0].Assessment == nil || page.Items[0].Assessment.Headline != "update" ||
		page.Items[0].Assessment.Source != "rule" {
		t.Fatalf("list: %d %+v", code, page)
	}
}

// Opening starts one request, however many ask; the answer is kept.
func TestAssessmentByAI(t *testing.T) {
	a := newAssessEnv(t)
	a.connect(t)
	viewer := a.userWithRole(a.admin, "vic", auth.RoleViewer)
	op := a.userWithRole(a.admin, "otto", auth.RoleOperator)

	if out := a.get(t, op); !out.AutoStart || !out.CanStart || out.AiState != "missing" {
		t.Fatalf("operator: %+v", out)
	}
	if out := a.get(t, viewer); out.AutoStart || out.CanStart {
		t.Fatalf("a viewer may not use the AI: %+v", out)
	}
	if code := a.start(viewer, false); code != 403 {
		t.Fatalf("viewer starts: %d", code)
	}
	// GET, lists, exports and tools ask nothing.
	op.do("GET", "/scans", nil, nil)
	op.raw("GET", "/scans/"+a.run.ID+"/export?format=md", "", nil, nil)
	if n := a.prov.count(); n != 0 {
		t.Fatalf("%d requests without a start", n)
	}

	a.prov.hold = make(chan struct{})
	var wg sync.WaitGroup
	for i := range 8 {
		c := []*cl{op, a.admin}[i%2]
		wg.Go(func() {
			if code := a.start(c, false); code != 202 {
				t.Errorf("start: %d", code)
			}
		})
	}
	wg.Wait()
	if out := a.get(t, viewer); out.AiState != "running" || out.Source != "rule" || len(out.Why) == 0 {
		t.Fatalf("while running: %+v", out)
	}
	close(a.prov.hold)
	out := a.settled(t, viewer)
	if a.prov.count() != 1 || out.AiState != "ready" || out.Source != "ai" || out.Why[0] != "Drei Funde sind wichtig." || out.CreatedAt == nil || *out.Uncertainty == "" {
		t.Fatalf("%d requests, %+v", a.prov.count(), out)
	}
	if out := a.get(t, op); out.AutoStart {
		t.Error("done must not start again")
	}
	if code := a.start(op, true); code != 202 || a.prov.count() != 1 {
		t.Errorf("refresh right away: %d, %d requests", code, a.prov.count())
	}

	// What went out.
	req := a.prov.calls[0]
	for _, no := range []string{"local", "/usr/local/bin", "0.0.0.0", "8080", "sha256", "otto", "admin", `"tools"`} {
		if strings.Contains(req, no) {
			t.Errorf("%q was sent: %s", no, req)
		}
	}
	if !strings.Contains(req, "ghcr.io/callmetechie/con10er:0.7.1") || !strings.Contains(req, `"max_tokens":4000`) {
		t.Errorf("request: %s", req)
	}

	// It counts for the tenant and is in the audit log.
	u, err := a.db.GetProviderUsage(context.Background(), store.DefaultTenantID, usageMonth(time.Now()), store.UsageSourceOperator)
	if err != nil || u.InputTokens != 1500 || u.OutputTokens != 300 {
		t.Errorf("usage: %+v %v", u, err)
	}
	var n int
	if err := a.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE action = 'scan.assess' AND outcome = 'success'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("audit: %d %v", n, err)
	}

	// Lists, exports and the assistant show the stored answer.
	var page api.ScanPage
	if op.do("GET", "/scans", nil, &page); page.Items[0].Assessment.Source != "ai" {
		t.Errorf("list: %+v", page.Items[0].Assessment)
	}
	if page = (api.ScanPage{}); op.do("GET", "/scans?lang=en", nil, &page) != 200 || page.Items[0].Assessment.Source != "rule" {
		t.Errorf("list, other language: %+v", page.Items[0].Assessment)
	}
	_, _, md := op.raw("GET", "/scans/"+a.run.ID+"/export?format=md", "", nil, nil)
	if !strings.Contains(string(md), "## Einordnung\n\n**Bald aktualisieren**\n\nDrei Funde sind wichtig.") || !strings.Contains(string(md), "Einschätzung der KI vom") {
		t.Errorf("markdown: %s", md)
	}
	_, _, js := op.raw("GET", "/scans/"+a.run.ID+"/export?format=json&lang=en", "", nil, nil)
	if !strings.Contains(string(js), `"source":"rule"`) || strings.Contains(string(js), "autoStart") {
		t.Errorf("json: %s", js)
	}

	// The container stops being reachable: the answer no longer fits.
	a.containers(container.Summary{ImageID: "sha256:abc", Image: a.run.ImageRef, State: container.StateExited})
	if out := a.get(t, op); out.AiState != "outdated" || out.Source != "rule" || out.Verdict != "none" || out.AutoStart || !out.CanStart {
		t.Errorf("outdated: %+v", out)
	}
	if a.prov.count() != 1 {
		t.Errorf("%d requests", a.prov.count())
	}
}

// The AI cannot be milder than the rules; a failure is not repeated by itself.
func TestAssessmentFloorAndFailure(t *testing.T) {
	a := newAssessEnv(t)
	a.connect(t)
	a.prov.set(strings.Replace(aiSoon, `"soon"`, `"none"`, 1), 0)
	if code := a.start(a.admin, false); code != 202 {
		t.Fatalf("start: %d", code)
	}
	out := a.settled(t, a.admin)
	if out.AiState != "failed" || out.Source != "rule" || out.Verdict != "soon" || out.AutoStart || !out.CanStart {
		t.Fatalf("%+v", out)
	}
	if code := a.start(a.admin, false); code != 202 || a.prov.count() != 1 {
		t.Errorf("no repetition by itself: %d, %d requests", code, a.prov.count())
	}
	if _, err := a.db.Exec(`UPDATE scan_assessments SET started_at = started_at - 120000000`); err != nil {
		t.Fatal(err)
	}
	a.prov.set("", 500)
	if a.start(a.admin, true); a.settled(t, a.admin).AiState != "failed" || a.prov.count() < 2 {
		t.Errorf("provider down: %d requests", a.prov.count())
	}
	if _, err := a.db.Exec(`UPDATE scan_assessments SET started_at = started_at - 120000000`); err != nil {
		t.Fatal(err)
	}
	a.prov.set(aiSoon, 0)
	if a.start(a.admin, true); a.settled(t, a.admin).AiState != "ready" {
		t.Error("asked again")
	}
}

// Switches: automatic off, assistant off, hosts of the assistant, no token.
func TestAssessmentSwitches(t *testing.T) {
	a := newAssessEnv(t)
	a.connect(t)
	op := a.userWithRole(a.admin, "otto", auth.RoleOperator)
	var set api.AssessmentSettings
	if code := op.do("GET", "/settings/scanning/assessment", nil, &set); code != 200 || !set.Auto || set.CanEdit {
		t.Fatalf("settings: %d %+v", code, set)
	}
	if code := op.do("PUT", "/settings/scanning/assessment", api.AssessmentSettingsUpdate{}, nil); code != 403 {
		t.Errorf("operator changes: %d", code)
	}
	if code := a.admin.do("PUT", "/settings/scanning/assessment", api.AssessmentSettingsUpdate{}, &set); code != 200 || set.Auto || !set.CanEdit {
		t.Fatalf("admin changes: %d %+v", code, set)
	}
	if out := a.get(t, op); out.AutoStart || !out.CanStart {
		t.Errorf("automatic off: %+v", out)
	}
	ctx := context.Background()
	if err := a.db.SetTenantSetting(ctx, store.DefaultTenantID, settingAssistantConfig, `{"environments":["other"]}`); err != nil {
		t.Fatal(err)
	}
	if out := a.get(t, op); out.AiState != "unavailable" || *out.AiReason != "host_excluded" || out.CanStart || a.start(op, false) != 409 {
		t.Errorf("host excluded: %+v", out)
	}
	if err := a.db.SetTenantSetting(ctx, store.DefaultTenantID, settingAssistantEnabled, "false"); err != nil {
		t.Fatal(err)
	}
	if out := a.get(t, op); *out.AiReason != "disabled" || a.start(op, false) != 503 {
		t.Errorf("assistant off: %+v", out)
	}
	if a.prov.count() != 0 {
		t.Errorf("%d requests", a.prov.count())
	}
}

// Another tenant sees nothing; a visitor from the operator does not start a
// request by itself; at the limit nothing is claimed.
func TestAssessmentTenants(t *testing.T) {
	a := newAssessEnv(t)
	a.connect(t)
	ctx := context.Background()
	now := time.Now()
	for _, id := range []string{"t-a", "t-b"} {
		if err := a.db.CreateTenant(ctx, store.Tenant{ID: id, Name: id, Slug: id, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.db.Exec(`UPDATE environments SET tenant_id = 't-a' WHERE id = '` + a.envID + `'`); err != nil {
		t.Fatal(err)
	}
	principalOf := func(tenant, role string) context.Context {
		u := store.User{ID: "u-" + tenant, Username: "u-" + tenant, TenantID: tenant, Role: role}
		g, err := a.h.opts.Auth.Grants(ctx, u, nil)
		if err != nil {
			t.Fatal(err)
		}
		return store.WithTenant(context.WithValue(ctx, ctxPrincipal, &principal{User: u, Grants: g}), tenant)
	}
	other := principalOf("t-b", auth.RoleAdministrator)
	if _, err := a.h.GetScanAssessment(other, api.GetScanAssessmentRequestObject{ScanId: a.run.ID}); err == nil {
		t.Error("another tenant sees the assessment")
	}
	if _, err := a.h.StartScanAssessment(other, api.StartScanAssessmentRequestObject{ScanId: a.run.ID, Body: &api.StartAssessmentRequest{Lang: "de"}}); err == nil {
		t.Error("another tenant starts it")
	}
	e, err := a.db.GetEnvironment(ctx, a.envID)
	if err != nil {
		t.Fatal(err)
	}
	own := principalOf("t-a", auth.RoleAdministrator)
	if acc := a.h.assessAccess(own, e); !acc.auto || !acc.mayAsk || acc.reason != "" {
		t.Errorf("own tenant: %+v", acc)
	}
	visitor := principalOf(store.DefaultTenantID, auth.RoleAdministrator)
	if acc := a.h.assessAccess(visitor, e); acc.auto || !acc.mayAsk {
		t.Errorf("visitor: %+v", acc)
	}
	p, _ := principalFrom(own)
	for name, q := range map[string]*principal{
		"token": {User: p.User, Grants: p.Grants, Token: &store.APIToken{}},
		"view":  {User: p.User, Grants: p.Grants, View: &viewCtx{}},
	} {
		c := context.WithValue(own, ctxPrincipal, q)
		if acc := a.h.assessAccess(c, e); acc.auto || acc.mayAsk {
			t.Errorf("%s: %+v", name, acc)
		}
		if _, err := a.h.startAssessment(c, assessSubject{finished: true, env: e}, "de", false); err == nil {
			t.Errorf("%s may start", name)
		}
	}
	// The limit of the shared key is used up.
	if err := a.db.SetTenantSetting(ctx, "t-a", settingAssistantShareLimit, "1000"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.AddProviderUsage(ctx, "t-a", usageMonth(now), store.UsageSourceOperator, 1, 1, 2000, now); err != nil {
		t.Fatal(err)
	}
	res, err := a.h.GetScanAssessment(own, api.GetScanAssessmentRequestObject{ScanId: a.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	if out := res.(api.GetScanAssessment200JSONResponse); out.AiState != "unavailable" || *out.AiReason != "paused" || out.AutoStart || out.Verdict != "soon" {
		t.Errorf("limit: %+v", out)
	}
	if _, err := a.h.StartScanAssessment(own, api.StartScanAssessmentRequestObject{ScanId: a.run.ID, Body: &api.StartAssessmentRequest{Lang: "de"}}); err != errAssistantPaused { //nolint:errorlint // the very error
		t.Errorf("start at the limit: %v", err)
	}
	if a.prov.count() != 0 {
		t.Errorf("%d requests", a.prov.count())
	}
	// The limit is reached between the check and the request: the claim goes back.
	s, err := a.h.scanSubject(own, a.run)
	if err != nil {
		t.Fatal(err)
	}
	row, ok, err := a.db.ClaimScanAssessment(ctx, s.target, "de", "x", now, now.Add(-time.Hour), nil)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	a.h.askAssessment(own, s, row, a.h.backendFor(providerConn{Source: providerOperator}, "t-a"), false)
	if _, err := a.db.GetScanAssessment(ctx, s.target, "de"); !isStoreNotFound(err) {
		t.Errorf("claim stays: %v", err)
	}
}

// Host and Kubernetes checks have the same card; names of objects stay here.
func TestAssessmentOfModules(t *testing.T) {
	a := newAssessEnv(t)
	a.connect(t)
	ctx := context.Background()
	now := time.Now().UTC()
	rule := scanmods.K8sRules[0]
	add := func(id, module, status string, fs ...store.ModuleFinding) {
		t.Helper()
		r := store.ModuleRun{ID: id, TenantID: store.DefaultTenantID, EnvironmentID: a.envID, Module: module, TargetKind: "host", TargetID: a.envID,
			TargetName: "geheimer-host", Status: store.ScanRunning, StartedAt: now, Source: "manual"}
		if err := a.db.CreateModuleRun(ctx, r); err != nil {
			t.Fatal(err)
		}
		r.Status, r.FinishedAt = status, &now
		if err := a.db.FinishModuleRun(ctx, r, fs, nil); err != nil {
			t.Fatal(err)
		}
	}
	add("host-1", scanmods.Host, store.ScanSucceeded,
		store.ModuleFinding{RuleID: "2.1", Severity: "high", SeverityRank: 4, Result: "fail", Title: "Netzwerkverkehr", Detail: "{}"},
		store.ModuleFinding{Seq: 1, RuleID: "2.2", Severity: "critical", SeverityRank: 5, Result: "pass", Title: "Bestanden", Detail: "{}"})
	add("k8s-1", scanmods.Kubernetes, store.ScanSucceeded,
		store.ModuleFinding{RuleID: rule.ID, Severity: "critical", SeverityRank: 5, Title: "Pod kunde-mueller/web ist offen", Location: "kunde-mueller/web", Detail: "{}"})
	add("sec-1", scanmods.Secrets, store.ScanSucceeded,
		store.ModuleFinding{RuleID: "x", Severity: "critical", SeverityRank: 5, Title: "Token", Detail: `{"masked":"AKIA…1234"}`})

	var out api.ScanAssessment
	if code := a.admin.do("GET", "/scan-modules/runs/host-1/assessment", nil, &out); code != 200 || out.Headline != "fix" || out.Rule != "module_high" || out.Facts.Usage != nil {
		t.Fatalf("host: %d %+v", code, out)
	}
	a.prov.set(`{"verdict":"now","why":["Eine Einstellung ist offen.","Sie gilt für den ganzen Cluster."],"steps":["Ändere sie."]}`, 0)
	if code := a.admin.do("POST", "/scan-modules/runs/k8s-1/assessment", api.StartAssessmentRequest{Lang: "en"}, nil); code != 202 {
		t.Fatalf("cluster: %d", code)
	}
	for range 200 {
		out = api.ScanAssessment{}
		if a.admin.do("GET", "/scan-modules/runs/k8s-1/assessment?lang=en", nil, &out); out.AiState != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if out.AiState != "ready" || out.Headline != "now" {
		t.Fatalf("cluster: %+v", out)
	}
	if strings.Contains(a.prov.calls[0], "mueller") || strings.Contains(a.prov.calls[0], "geheimer-host") || !strings.Contains(a.prov.calls[0], rule.ID) {
		t.Errorf("sent: %s", a.prov.calls[0])
	}
	for _, m := range []string{"GET", "POST"} {
		if code := a.admin.do(m, "/scan-modules/runs/sec-1/assessment", api.StartAssessmentRequest{Lang: "de"}, nil); code != 400 {
			t.Errorf("%s secrets: %d", m, code)
		}
	}
	if a.prov.count() != 1 {
		t.Errorf("%d requests", a.prov.count())
	}
	_, _, md := a.admin.raw("GET", "/scan-modules/runs/k8s-1/export?format=md&lang=en", "", nil, nil)
	_, _, js := a.admin.raw("GET", "/scan-modules/runs/k8s-1/export?format=json&lang=en", "", nil, nil)
	if !strings.Contains(string(md), "## Assessment\n\n**Act now**") || !strings.Contains(string(js), `"assessment": {`) {
		t.Errorf("export:\n%s\n%s", md, js)
	}
}

func TestImageFacts(t *testing.T) {
	now := time.Now()
	r := store.ScanRun{ID: "s", ImageRef: "ghcr.io/a/b:1", ImageID: "sha256:1", StartedAt: now.Add(-24 * 2 * time.Hour),
		DBVersion: now.Add(-24*7*time.Hour).UTC().Format(time.RFC3339) + " (schema v6)", Summary: `{"total":10,"bySeverity":{"high":10}}`}
	c := func(id, image string, state container.ContainerState, ports ...container.PortSummary) container.Summary {
		return container.Summary{ImageID: id, Image: image, State: state, Ports: ports,
			Labels: map[string]string{docker.ComposeProjectLabel: "shop", composeServiceLabel: "web"}}
	}
	port := func(ip string) container.PortSummary {
		return container.PortSummary{PublicPort: 80, IP: netip.MustParseAddr(ip)}
	}
	route := store.ProxyRoute{Enabled: true, TargetKind: routes.TargetService, TargetProject: "shop", TargetService: "web"}
	host := c("sha256:1", "x", container.StateRunning)
	host.HostConfig.NetworkMode = "host"
	traefik := c("sha256:1", "x", container.StateRunning)
	traefik.Labels = map[string]string{"traefik.http.routers.web.rule": "Host(`a.example`)"}
	for name, x := range map[string]struct {
		hf       imageHostFacts
		usage    scanassess.Usage
		exposure scanassess.Exposure
		changed  bool
	}{
		"host silent":       {imageHostFacts{}, scanassess.UsageUnknown, scanassess.ExposureUnknown, false},
		"no container":      {imageHostFacts{known: true}, scanassess.Unused, scanassess.ExposureUnknown, false},
		"stopped":           {imageHostFacts{known: true, containers: []container.Summary{c("sha256:1", "x", container.StateExited)}}, scanassess.Stopped, scanassess.ExposureUnknown, false},
		"running, no port":  {imageHostFacts{known: true, routesOK: true, containers: []container.Summary{c("sha256:1", "x", container.StateRunning)}}, scanassess.Running, scanassess.Internal, false},
		"routes unknown":    {imageHostFacts{known: true, containers: []container.Summary{c("sha256:1", "x", container.StateRunning)}}, scanassess.Running, scanassess.ExposureUnknown, false},
		"local port":        {imageHostFacts{known: true, routesOK: true, containers: []container.Summary{c("sha256:1", "x", container.StateRunning, port("127.0.0.1"), port("::1"))}}, scanassess.Running, scanassess.Internal, false},
		"open port":         {imageHostFacts{known: true, routesOK: true, containers: []container.Summary{c("sha256:1", "x", container.StateRunning, port("::"))}}, scanassess.Running, scanassess.Public, false},
		"domain":            {imageHostFacts{known: true, routesOK: true, routes: []store.ProxyRoute{route}, containers: []container.Summary{c("sha256:1", "x", container.StateRunning)}}, scanassess.Running, scanassess.Public, false},
		"host network":      {imageHostFacts{known: true, routesOK: true, containers: []container.Summary{host}}, scanassess.Running, scanassess.Public, false},
		"other proxy":       {imageHostFacts{known: true, routesOK: true, containers: []container.Summary{traefik}}, scanassess.Running, scanassess.Public, false},
		"same tag, updated": {imageHostFacts{known: true, routesOK: true, containers: []container.Summary{c("sha256:2", "ghcr.io/a/b:1", container.StateRunning)}}, scanassess.Running, scanassess.Internal, true},
	} {
		f, _ := imageFacts(r, x.hf, now)
		if f.Usage != x.usage || f.Exposure != x.exposure || f.Changed != x.changed || f.ScanAgeDays != 2 || f.DBAgeDays != 5 || f.Found.High != 10 {
			t.Errorf("%s: %+v", name, f)
		}
	}
	hf := imageHostFacts{updates: []store.ImageUpdateCheck{{ImageRef: "ghcr.io/a/b:1", ImageID: "sha256:1", Status: "update-available"}},
		latest: map[string]store.ScanRun{r.ImageRef: {ID: "s2", StartedAt: now}}}
	if f, newer := imageFacts(r, hf, now); f.Update != scanassess.UpdateAvailable || !f.NewerScan || newer != "s2" {
		t.Errorf("%+v %s", f, newer)
	}
	hf.updates[0].ImageID = "sha256:9"
	if f, _ := imageFacts(r, hf, now); f.Update != scanassess.UpdateUnknown {
		t.Errorf("a check of another state: %+v", f)
	}
}

const aiNone = `{"verdict":"none","why":["Übrig sind nur kleine Funde.","Dafür musst du nichts tun."],"steps":["Lass das Image weiter scannen."]}`

// except adds an exception for a finding of the image and returns its ID.
func (a *assessEnv) except(t *testing.T, vuln, image string, days int) string {
	t.Helper()
	id := vuln + "-" + image + "-" + itoa64(time.Now().UnixNano())
	now := time.Now().UTC()
	if err := a.db.CreateScanException(context.Background(), store.ScanException{ID: id, VulnID: vuln, Image: image, Reason: "geprüft",
		ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return id
}

// Findings with an active exception do not count, by the rule of the deploy check.
func TestAssessmentExceptions(t *testing.T) {
	a := newAssessEnv(t)
	a.connect(t)
	image := a.run.ImageRef
	ctx := context.Background()
	want := func(when, headline string, excepted int) api.ScanAssessment {
		t.Helper()
		out := a.get(t, a.admin)
		if string(out.Headline) != headline || deref(out.Facts.Excepted) != excepted || (out.Facts.ExceptedUntil != nil) != (excepted > 0) {
			t.Fatalf("%s: %+v", when, out)
		}
		var page api.ScanPage
		if a.admin.do("GET", "/scans", nil, &page); string(page.Items[0].Assessment.Headline) != headline ||
			string(page.Items[0].Assessment.Source) != string(out.Source) {
			t.Fatalf("%s: list %+v", when, page.Items[0].Assessment)
		}
		if s := page.Items[0].Summary; s.Total != 5 || s.BySeverity.High != 3 {
			t.Fatalf("%s: the counts of the scan changed: %+v", when, s)
		}
		return out
	}

	want("without", "update", 0)
	a.except(t, "GO-2026-7051", image, -1)
	want("expired", "update", 0)
	a.except(t, "GO-2026-7051", "ghcr.io/callmetechie/other", 9)
	want("another image", "update", 0)

	// Both packages of 7051, any tag; the longer one of two exceptions counts.
	a.except(t, "go-2026-7051", "ghcr.io/callmetechie/con10er", 5)
	if out := want("part", "update", 2); !strings.HasPrefix(out.Why[0], "Ohne die ausgeklammerten Funde hat der Scan 1 Schwachstelle der Stufe „hoch“ gefunden") {
		t.Errorf("text: %v", out.Why)
	}
	a.except(t, "GO-2026-7051", image, 30)
	last := a.except(t, "GO-2026-7037", image, 20)
	out := want("all high ones", "none", 3)
	if d := time.Until(*out.Facts.ExceptedUntil).Hours() / 24; d < 19 || d > 21 {
		t.Errorf("until: %v", out.Facts.ExceptedUntil)
	}

	// The AI gets the rest only, and its answer is for this state.
	a.prov.set(aiNone, 0)
	if !out.AutoStart || a.start(a.admin, false) != 202 {
		t.Fatalf("start: %+v", out)
	}
	if out := a.settled(t, a.admin); out.Source != "ai" || out.Verdict != "none" {
		t.Fatalf("AI: %+v", out)
	}
	if req := a.prov.calls[0]; strings.Contains(req, "7051") || strings.Contains(req, "7037") || !strings.Contains(req, "6975") || !strings.Contains(req, `\"high\": 0`) {
		t.Errorf("sent: %s", req)
	}
	date := out.Facts.ExceptedUntil.Format("02.01.2006")
	_, _, md := a.admin.raw("GET", "/scans/"+a.run.ID+"/export?format=md", "", nil, nil)
	_, _, js := a.admin.raw("GET", "/scans/"+a.run.ID+"/export?format=json", "", nil, nil)
	if !strings.Contains(string(md), "3 Funde sind durch eine Ausnahme ausgeklammert, gültig bis "+date+".") || !strings.Contains(string(md), "GO-2026-7051") ||
		!strings.Contains(string(js), `"excepted":3`) {
		t.Errorf("export:\n%s\n%s", md, js)
	}
	p := &principal{User: store.User{ID: "x", Username: "x", TenantID: store.DefaultTenantID, Role: auth.RoleAdministrator}}
	var err error
	if p.Grants, err = a.h.opts.Auth.Grants(ctx, p.User, nil); err != nil {
		t.Fatal(err)
	}
	tool, err := a.h.scanForTool(store.WithTenant(context.WithValue(ctx, ctxPrincipal, p), store.DefaultTenantID), api.GetScanRequestObject{ScanId: a.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(tool); !strings.Contains(string(b), `"headline":"none"`) || !strings.Contains(string(b), `"excepted":3`) {
		t.Errorf("tool: %s", b)
	}

	// An exception that changes nothing for this scan leaves the answer.
	a.except(t, "CVE-1999-1", image, 9)
	if out := want("no effect", "none", 3); out.Source != "ai" {
		t.Errorf("no effect: %+v", out)
	}

	// Deleted: the milder answer is gone at once; one new request for the new state.
	if err := a.db.DeleteScanException(ctx, last); err != nil {
		t.Fatal(err)
	}
	if out := want("deleted", "update", 2); out.Source != "rule" || out.AiState != "missing" || !out.AutoStart {
		t.Fatalf("deleted: %+v", out)
	}
	a.start(a.admin, false) // answers "none" again: too mild now
	if out := a.settled(t, a.admin); out.AiState != "failed" || out.Verdict != "soon" || out.AutoStart {
		t.Fatalf("too mild: %+v", out)
	}
	a.start(a.admin, false)
	if n := a.prov.count(); n != 2 {
		t.Fatalf("%d requests for two states", n)
	}

	// Back in the first state its own answer shows again, without a request.
	a.except(t, "GO-2026-7037", image, 3)
	if out := want("back", "none", 3); out.Source != "ai" || out.AutoStart || a.prov.count() != 2 {
		t.Errorf("back: %+v", out)
	}
	// Expired by time alone.
	if _, err := a.db.Exec(`UPDATE scan_exceptions SET expires_at = 1 WHERE vuln_id = 'GO-2026-7037'`); err != nil {
		t.Fatal(err)
	}
	if out := want("ran out", "update", 2); out.Source != "rule" {
		t.Errorf("ran out: %+v", out)
	}
}

// An exception for the name one stack uses does not cover another stack that
// runs the same image under another name.
func TestAssessmentExceptionOneStack(t *testing.T) {
	a := newAssessEnv(t)
	image, mirror := a.run.ImageRef, "registry.example.com/con10er:0.7.1"
	c := func(name, project string) container.Summary {
		return container.Summary{ImageID: "sha256:abc", Image: name, State: container.StateRunning, Labels: map[string]string{docker.ComposeProjectLabel: project}}
	}
	for _, v := range []string{"GO-2026-7051", "GO-2026-7037"} {
		a.except(t, v, image, 9)
	}
	a.containers(c(image, "a"))
	if out := a.get(t, a.admin); out.Verdict != "none" || *out.Facts.Excepted != 3 {
		t.Fatalf("one stack: %+v", out)
	}
	a.containers(c(image, "a"), c(mirror, "b"))
	if out := a.get(t, a.admin); out.Verdict != "soon" || out.Facts.Excepted != nil {
		t.Fatalf("the other stack is not covered: %+v", out)
	}
	for _, v := range []string{"GO-2026-7051", "GO-2026-7037"} {
		a.except(t, v, "registry.example.com/con10er", 4)
	}
	if out := a.get(t, a.admin); out.Verdict != "none" || *out.Facts.Excepted != 3 || time.Until(*out.Facts.ExceptedUntil) > 5*24*time.Hour {
		t.Fatalf("both covered: %+v", out)
	}
}

// Exceptions for images are made by the operator and count for every tenant,
// as in the deploy check; a tenant can neither make one nor use its own
// module exceptions for that.
func TestAssessmentExceptionTenants(t *testing.T) {
	a := newAssessEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := a.db.CreateTenant(ctx, store.Tenant{ID: "t-b", Name: "b", Slug: "b", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	u := store.User{ID: "u-b", Username: "u-b", TenantID: "t-b", Role: auth.RoleAdministrator}
	g, err := a.h.opts.Auth.Grants(ctx, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	other := store.WithTenant(context.WithValue(ctx, ctxPrincipal, &principal{User: u, Grants: g}), "t-b")
	in := api.ScanExceptionInput{VulnId: "GO-2026-7051", Image: a.run.ImageRef, Reason: "fremd", ExpiresAt: now.Add(48 * time.Hour)}
	if _, err := a.h.CreateScanException(other, api.CreateScanExceptionRequestObject{Body: &in}); err == nil {
		t.Error("another tenant excludes findings")
	}
	for _, module := range []string{store.ExceptionConfig, store.ExceptionSecrets, store.ExceptionHost} {
		if err := a.db.CreateScanException(ctx, store.ScanException{ID: module, VulnID: "GO-2026-7051", Image: a.run.ImageRef, Module: module,
			Reason: "x", ExpiresAt: now.Add(48 * time.Hour), CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if out := a.get(t, a.admin); out.Facts.Excepted != nil || out.Verdict != "soon" {
		t.Errorf("exceptions of another module or tenant: %+v", out)
	}
}

// Exceptions of the host check: same rule, same line, own answer.
func TestAssessmentModuleExceptions(t *testing.T) {
	a := newAssessEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	r := store.ModuleRun{ID: "host-1", TenantID: store.DefaultTenantID, EnvironmentID: a.envID, Module: scanmods.Host, TargetKind: "host", TargetID: a.envID,
		TargetName: "h", Status: store.ScanRunning, StartedAt: now, Source: "manual"}
	if err := a.db.CreateModuleRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	r.Status, r.FinishedAt = store.ScanSucceeded, &now
	if err := a.db.FinishModuleRun(ctx, r, []store.ModuleFinding{{RuleID: "2.1", Severity: "high", SeverityRank: 4, Result: "fail", Title: "Netz", Detail: "{}"}}, nil); err != nil {
		t.Fatal(err)
	}
	s, err := a.h.moduleSubject(store.WithTenant(ctx, store.DefaultTenantID), r)
	if err != nil || s.facts.Found.High != 1 || s.target.Exceptions != "" {
		t.Fatalf("%+v %v", s, err)
	}
	if err := a.db.CreateScanException(ctx, store.ScanException{ID: "x", VulnID: "2.1", Image: a.envID, Module: store.ExceptionHost, Reason: "x",
		ExpiresAt: now.Add(48 * time.Hour), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	s, err = a.h.moduleSubject(store.WithTenant(ctx, store.DefaultTenantID), r)
	if err != nil || s.facts.Found.Total() != 0 || s.facts.Excepted != 1 || s.target.Exceptions == "" {
		t.Fatalf("%+v %v", s, err)
	}
}
