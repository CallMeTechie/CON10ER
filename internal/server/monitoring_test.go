package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// rawPath fetches a path of the test server and returns status and body.
func (c *cl) rawPath(method, path, bearer string) (int, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.e.srv.URL+path, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := c.h.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// TestMonitoringCollectAndQuery samples the local Docker host twice and
// reads the history back, also after the rollup.
func TestMonitoringCollectAndQuery(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.MonitoringInterval = -1 })
	admin := e.admin()
	ctx := context.Background()
	for range 2 {
		if err := e.h.opts.LocalStats.Sample(); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	if err := e.h.collectMetrics(ctx, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := e.h.collectMetrics(ctx, now); err != nil {
		t.Fatal(err)
	}
	var q api.MonitoringQueryResult
	if code := admin.do("GET", "/monitoring/query?environmentId="+e.envID+"&range=1h", nil, &q); code != 200 {
		t.Fatalf("query: %d", code)
	}
	if len(q.Points) == 0 || q.Current == nil || q.Summary.MemoryLimitBytes <= 0 || q.ResolutionSeconds != 60 || q.StepSeconds != 60 {
		t.Fatalf("host history: %+v", q)
	}
	// Containers of the shared engine (if any run) are ranked and can be queried.
	if len(q.Containers) > 0 {
		c := q.Containers[0]
		var cq api.MonitoringQueryResult
		if code := admin.do("GET", "/monitoring/query?environmentId="+e.envID+"&range=24h&container="+c.Container, nil, &cq); code != 200 ||
			len(cq.Points) == 0 || cq.Container == nil || *cq.Container != c.Container || len(cq.Containers) != 0 {
			t.Fatalf("container history: %d %+v", code, cq)
		}
	}
	// Rollup and long ranges.
	if _, err := e.h.rollupMetrics(ctx, now.Add(2*time.Hour), func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	for _, rng := range []string{"7d", "30d", "1y"} {
		if code := admin.do("GET", "/monitoring/query?environmentId="+e.envID+"&range="+rng, nil, &q); code != 200 || len(q.Points) == 0 {
			t.Fatalf("%s: %d %d points", rng, code, len(q.Points))
		}
	}
	if code := admin.do("GET", "/monitoring/query?environmentId="+e.envID+"&range=2w", nil, nil); code != 400 {
		t.Fatalf("bad range: %d", code)
	}
	if code := admin.do("GET", "/monitoring/query?environmentId=nope", nil, nil); code != 403 && code != 404 {
		t.Fatalf("unknown host: %d", code)
	}
	// Without container:read only the host, no ranking.
	e.newRole(admin, "hostonly", "environment:read", "monitoring:read")
	u := e.userWithRole(admin, "hans", "hostonly")
	if code := u.do("GET", "/monitoring/query?environmentId="+e.envID, nil, &q); code != 200 || len(q.Containers) != 0 {
		t.Fatalf("host only: %d %d", code, len(q.Containers))
	}
	if code := u.do("GET", "/monitoring/query?environmentId="+e.envID+"&container=x", nil, nil); code != 403 {
		t.Fatalf("container without container:read: %d", code)
	}
}

// monFixture is the tenant fixture with a reachable notification target
// and a resolver that sends every name to 127.0.0.1.
type monFixture struct {
	*tenantFixture
	sink *webhookSink
	web  *httptest.Server
	fail atomic.Bool
	port string
}

func newMonFixture(t *testing.T) *monFixture {
	t.Helper()
	f := &monFixture{tenantFixture: newTenantFixture(t)}
	f.e.h.notifier = newNotifier(Options{NotifyPolicy: netguard.Policy{AllowPrivate: true}})
	f.e.h.mon.prober.Resolver = fixedResolver{netip.MustParseAddr("127.0.0.1")}
	f.sink = newWebhookSink(t)
	f.web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if f.fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("Fehler: interne Datenbank db-intern-07 nicht erreichbar"))
			return
		}
		_, _ = w.Write([]byte("Akten-Portal bereit"))
	}))
	t.Cleanup(f.web.Close)
	_, f.port, _ = net.SplitHostPort(strings.TrimPrefix(f.web.URL, "http://"))
	return f
}

type fixedResolver struct{ a netip.Addr }

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{r.a}, nil
}

// switchTo moves the platform administrator into a tenant.
func (f *monFixture) switchTo(t *testing.T, tenant string) {
	t.Helper()
	if code := f.admin.do("PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: tenant}, nil); code != 200 {
		t.Fatalf("switch tenant: %d", code)
	}
}

// TestUptimeSSRF: checks may not reach internal addresses unless a
// platform administrator allows it for the check; changing the target of
// such a check withdraws the permission.
func TestUptimeSSRF(t *testing.T) {
	f := newMonFixture(t)
	for _, target := range []string{f.web.URL, "http://localhost:" + f.port, "http://169.254.169.254/latest/meta-data", "http://10.1.2.3/"} {
		var e api.Error
		if code := f.adminA.do("POST", "/monitoring/uptime-checks", api.UptimeCheckInput{Name: "x", Kind: "http", Target: target}, &e); code != 400 ||
			e.Code != "internal_target" {
			t.Fatalf("%s: %d %+v", target, code, e)
		}
	}
	if code := f.adminA.do("POST", "/monitoring/uptime-checks", api.UptimeCheckInput{Name: "x", Kind: "tcp", Target: "127.0.0.1:" + f.port,
		AllowInternal: ptr(true)}, nil); code != 403 {
		t.Fatalf("tenant admin allows internal: %d", code)
	}
	// A name that resolves into the loopback network is refused at run time.
	var c api.UptimeCheck
	if code := f.adminA.do("POST", "/monitoring/uptime-checks", api.UptimeCheckInput{Name: "Rebind", Kind: "http",
		Target: "http://rebind.example.com:" + f.port}, &c); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if code := f.adminA.do("POST", "/monitoring/uptime-checks/"+c.Id+"/run", nil, &c); code != 200 || c.Status != "down" ||
		c.LastError == nil || !strings.Contains(*c.LastError, "interne Adresse") {
		t.Fatalf("rebind: %d %+v", code, c)
	}
	// The platform administrator allows it for one check in tenant A.
	f.switchTo(t, f.a.Id)
	var allowed api.UptimeCheck
	if code := f.admin.do("POST", "/monitoring/uptime-checks", api.UptimeCheckInput{Name: "Akten-Portal", Kind: "http", Target: f.web.URL,
		ExpectBody: ptr("bereit"), AllowInternal: ptr(true)}, &allowed); code != 201 || !allowed.AllowInternal {
		t.Fatalf("platform allows: %d %+v", code, allowed)
	}
	if code := f.adminA.do("POST", "/monitoring/uptime-checks/"+allowed.Id+"/run", nil, &allowed); code != 200 || allowed.Status != "ok" ||
		len(allowed.Probes) != 1 || !allowed.Probes[0].Ok {
		t.Fatalf("run allowed: %d %+v", code, allowed)
	}
	// The tenant may rename it, but not point it somewhere else internal.
	if code := f.adminA.do("PATCH", "/monitoring/uptime-checks/"+allowed.Id, api.UptimeCheckPatch{Name: ptr("Akten")}, &allowed); code != 200 ||
		!allowed.AllowInternal {
		t.Fatalf("rename: %d %+v", code, allowed)
	}
	var e api.Error
	if code := f.adminA.do("PATCH", "/monitoring/uptime-checks/"+allowed.Id, api.UptimeCheckPatch{Target: ptr("http://169.254.169.254/")}, &e); code != 400 ||
		e.Code != "internal_target" {
		t.Fatalf("retarget: %d %+v", code, e)
	}
	// Tenant B sees none of it.
	var list []api.UptimeCheck
	if code := f.adminB.do("GET", "/monitoring/uptime-checks", nil, &list); code != 200 || len(list) != 0 {
		t.Fatalf("tenant B: %d %d", code, len(list))
	}
	if code := f.adminB.do("POST", "/monitoring/uptime-checks/"+allowed.Id+"/run", nil, nil); code != 404 {
		t.Fatalf("tenant B runs: %d", code)
	}
	if code := f.adminB.do("DELETE", "/monitoring/uptime-checks/"+allowed.Id, nil, nil); code != 404 {
		t.Fatalf("tenant B deletes: %d", code)
	}
	// The assistant cannot set allowInternal at all.
	for _, tl := range assistantTools() {
		if tl.name == "uptime_create" || tl.name == "uptime_update" {
			b, _ := json.Marshal(tl.schema)
			if strings.Contains(string(b), "allowInternal") {
				t.Fatalf("%s offers allowInternal", tl.name)
			}
		}
	}
}

// TestStatusPagePublic: the public view shows labels, status, days and
// incidents, but nothing internal; other tenants cannot touch the page.
func TestStatusPagePublic(t *testing.T) {
	f := newMonFixture(t)
	f.switchTo(t, f.a.Id)
	var c api.UptimeCheck
	if code := f.admin.do("POST", "/monitoring/uptime-checks", api.UptimeCheckInput{Name: "akten-intern-prod", Kind: "http",
		Target: f.web.URL + "/health", AllowInternal: ptr(true)}, &c); code != 201 {
		t.Fatalf("create check: %d", code)
	}
	ctx := store.Unscoped(context.Background())
	sc, _ := f.e.db.GetUptimeCheck(ctx, c.Id)
	t0 := time.Now().UTC().Add(-10 * time.Minute)
	sc = f.e.h.runCheck(ctx, sc, t0)
	f.fail.Store(true)
	sc = f.e.h.runCheck(ctx, sc, t0.Add(time.Minute))
	if sc.Status != statusDown {
		t.Fatalf("down: %+v", sc)
	}
	var incs []api.MonitoringIncident
	if code := f.adminA.do("GET", "/monitoring/incidents?open=true", nil, &incs); code != 200 || len(incs) != 1 || incs[0].Kind != "down" {
		t.Fatalf("incidents: %d %+v", code, incs)
	}
	f.fail.Store(false)
	sc = f.e.h.runCheck(ctx, sc, t0.Add(5*time.Minute))
	if sc.Status != statusOK {
		t.Fatalf("back: %+v", sc)
	}
	var page api.StatusPage
	if code := f.adminA.do("POST", "/monitoring/status-pages", api.StatusPageInput{Title: "Kanzlei Weber", Description: ptr("Status unserer Online-Dienste"),
		Entries: []api.StatusPageEntry{{CheckId: c.Id, Label: "Akten-Portal", Description: ptr("akten.kanzlei-weber.de")}}}, &page); code != 201 {
		t.Fatalf("create page: %d", code)
	}
	if !strings.HasPrefix(page.Slug, "kanzlei-weber-") || len(page.Slug) < len("kanzlei-weber-")+16 || page.Path != "/status/"+page.Slug {
		t.Fatalf("slug: %+v", page)
	}
	anon := f.e.client()
	code, body := anon.rawPath("GET", "/api/v1/public/status/"+page.Slug, "")
	if code != 200 {
		t.Fatalf("public: %d %s", code, body)
	}
	for _, leak := range []string{f.web.URL, "127.0.0.1", f.port, "/health", c.Id, f.a.Id, "akten-intern-prod", "db-intern", "Status 500", "erwartet",
		"kw-app-01", "server", f.e.envID} {
		if strings.Contains(body, leak) {
			t.Errorf("public view contains %q: %s", leak, body)
		}
	}
	var pub api.PublicStatusPage
	_ = json.Unmarshal([]byte(body), &pub)
	if pub.Title != "Kanzlei Weber" || len(pub.Services) != 1 || pub.Services[0].Label != "Akten-Portal" || len(pub.Services[0].Days) != 90 ||
		pub.Services[0].Status != "operational" || len(pub.Incidents) != 1 || pub.Incidents[0].Title != "Akten-Portal nicht erreichbar" ||
		pub.Incidents[0].EndedAt == nil || pub.Services[0].Availability90d == nil {
		t.Fatalf("public view: %+v", pub)
	}
	if code, feed := anon.rawPath("GET", "/status/"+page.Slug+"/feed.atom", ""); code != 200 || !strings.Contains(feed, "Akten-Portal nicht erreichbar") {
		t.Fatalf("feed: %d %s", code, feed)
	}
	if code, _ := anon.rawPath("GET", "/api/v1/public/status/kanzlei-weber", ""); code != 404 {
		t.Fatalf("guessed slug: %d", code)
	}
	// Tenant B: neither sees nor changes the page, and cannot publish A's check.
	var pages []api.StatusPage
	if code := f.adminB.do("GET", "/monitoring/status-pages", nil, &pages); code != 200 || len(pages) != 0 {
		t.Fatalf("tenant B pages: %d %d", code, len(pages))
	}
	if code := f.adminB.do("PATCH", "/monitoring/status-pages/"+page.Id, api.StatusPageInput{Title: "x", Entries: []api.StatusPageEntry{}}, nil); code != 404 {
		t.Fatalf("tenant B patches: %d", code)
	}
	if code := f.adminB.do("POST", "/monitoring/status-pages", api.StatusPageInput{Title: "Fremd", Entries: []api.StatusPageEntry{{CheckId: c.Id,
		Label: "x"}}}, nil); code != 400 {
		t.Fatalf("tenant B publishes A's check: %d", code)
	}
	// Switched off: gone.
	if code := f.adminA.do("PATCH", "/monitoring/status-pages/"+page.Id, api.StatusPageInput{Title: "Kanzlei Weber", Enabled: ptr(false),
		Entries: page.Entries}, nil); code != 200 {
		t.Fatalf("disable: %d", code)
	}
	if code, _ := anon.rawPath("GET", "/api/v1/public/status/"+page.Slug, ""); code != 404 {
		t.Fatalf("disabled page: %d", code)
	}
}

// TestAlertRulesFlow: a rule fires through the channel of its tenant,
// resolves, shows up in the overview and stays invisible to other tenants;
// the Prometheus export needs its token.
func TestAlertRulesFlow(t *testing.T) {
	f := newMonFixture(t)
	var ch api.NotificationChannel
	if code := f.adminA.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "Technik", Kind: api.NotificationChannelRequestKindWebhook,
		Config: map[string]any{"url": f.sink.srv.URL}}, &ch); code != 201 {
		t.Fatalf("channel: %d", code)
	}
	ctx := store.Unscoped(context.Background())
	now := time.Now().UTC().Truncate(time.Minute)
	sid, err := f.e.db.EnsureMetricSeries(ctx, f.hostA, "", "", now)
	if err != nil {
		t.Fatal(err)
	}
	point := func(at time.Time, cpu int64) {
		if err := f.e.db.AddMetricPoints(ctx, []store.MetricPoint{{SeriesID: sid, Res: 60, TS: at.Unix(), Samples: 1, CPU: cpu, CPUMax: cpu,
			Mem: 1 << 30, MemLimit: 4 << 30, Disk: 10 << 30, DiskTotal: 100 << 30}}); err != nil {
			t.Fatal(err)
		}
	}
	point(now, 950)
	var rule api.AlertRule
	if code := f.adminA.do("POST", "/monitoring/alert-rules", api.AlertRuleInput{Name: "CPU hoch", Metric: api.AlertMetricHostCpu, Threshold: 85,
		DurationSeconds: ptr(0), Steps: &[]api.AlertStep{{AfterMinutes: 0, ChannelId: ch.Id}}}, &rule); code != 201 || rule.Operator != "gt" {
		t.Fatalf("create rule: %d %+v", code, rule)
	}
	// Tenant B cannot use A's channel.
	if code := f.adminB.do("POST", "/monitoring/alert-rules", api.AlertRuleInput{Name: "x", Metric: api.AlertMetricHostCpu, Threshold: 1,
		Steps: &[]api.AlertStep{{ChannelId: ch.Id}}}, nil); code != 400 {
		t.Fatalf("tenant B uses A's channel: %d", code)
	}
	f.e.h.evaluateAlerts(ctx, now.Add(10*time.Second))
	f.sink.waitFor(t, "Alarm: CPU hoch – kw-app-01")
	var rules []api.AlertRule
	if code := f.adminA.do("GET", "/monitoring/alert-rules", nil, &rules); code != 200 || len(rules) != 1 || rules[0].Status != "firing" ||
		rules[0].Triggered30d != 1 || rules[0].Steps[0].ChannelName == nil {
		t.Fatalf("rules: %d %+v", code, rules)
	}
	var ov api.MonitoringOverview
	if code := f.adminA.do("GET", "/monitoring/overview", nil, &ov); code != 200 || ov.FiringAlerts != 1 || ov.OpenIncidents != 1 {
		t.Fatalf("overview A: %d %+v", code, ov)
	}
	var q api.MonitoringQueryResult
	if code := f.adminA.do("GET", "/monitoring/query?environmentId="+f.hostA+"&range=1h", nil, &q); code != 200 || len(q.Thresholds) != 1 ||
		len(q.Events) != 1 || q.Events[0].Kind != "alert" {
		t.Fatalf("query with alert context: %d %+v", code, q)
	}
	// Tenant B sees nothing of it.
	if code := f.adminB.do("GET", "/monitoring/overview", nil, &ov); code != 200 || ov.FiringAlerts != 0 || ov.OpenIncidents != 0 {
		t.Fatalf("overview B: %d %+v", code, ov)
	}
	if code := f.adminB.do("GET", "/monitoring/alert-rules", nil, &rules); code != 200 || len(rules) != 0 {
		t.Fatalf("rules B: %d %d", code, len(rules))
	}
	if code := f.adminB.do("GET", "/monitoring/query?environmentId="+f.hostA, nil, nil); code != 403 && code != 404 {
		t.Fatalf("tenant B reads A's host: %d", code)
	}
	if code := f.adminB.do("DELETE", "/monitoring/alert-rules/"+rule.Id, nil, nil); code != 404 {
		t.Fatalf("tenant B deletes: %d", code)
	}
	// Prometheus export (platform setting).
	if code, _ := f.e.client().rawPath("GET", "/metrics", ""); code != 404 {
		t.Fatalf("metrics while off: %d", code)
	}
	var ps api.PrometheusSettings
	if code := f.adminA.do("PUT", "/monitoring/prometheus", api.PrometheusSettingsInput{Enabled: true}, nil); code != 403 {
		t.Fatalf("tenant admin switches export: %d", code)
	}
	if code := f.admin.do("PUT", "/monitoring/prometheus", api.PrometheusSettingsInput{Enabled: true}, &ps); code != 200 || ps.Token == nil {
		t.Fatalf("enable export: %d %+v", code, ps)
	}
	if code, _ := f.e.client().rawPath("GET", "/metrics", "falsch"); code != 401 {
		t.Fatalf("metrics with wrong token: %d", code)
	}
	code, body := f.e.client().rawPath("GET", "/metrics", *ps.Token)
	if code != 200 || !strings.Contains(body, `con10er_host_cpu_percent{host="kw-app-01",tenant="kanzlei-weber"} 95`) ||
		!strings.Contains(body, `con10er_alerts_firing{rule="CPU hoch",tenant="kanzlei-weber"} 1`) {
		t.Fatalf("metrics: %d %s", code, body)
	}
	// Back below the threshold: resolved.
	point(now.Add(time.Minute), 100)
	f.e.h.evaluateAlerts(ctx, now.Add(70*time.Second))
	f.sink.waitFor(t, "Behoben: CPU hoch")
	if code := f.adminA.do("GET", "/monitoring/overview", nil, &ov); code != 200 || ov.FiringAlerts != 0 || ov.OpenIncidents != 0 {
		t.Fatalf("overview after resolve: %+v", ov)
	}
	// Test alert.
	var tr api.AlertRuleTestResult
	if code := f.adminA.do("POST", "/monitoring/alert-rules/"+rule.Id+"/test", nil, &tr); code != 200 || tr.Sent != 1 {
		t.Fatalf("test alert: %d %+v", code, tr)
	}
	f.sink.waitFor(t, "Testalarm: CPU hoch")
}

// TestAlertRulesLicense: escalation and quiet hours are Pro functions.
func TestAlertRulesLicense(t *testing.T) {
	e := newEnvWith(t, func(o *Options) {
		o.MonitoringInterval = -1
		o.License = LicenseOptions{Limits: license.Community(), NoLoop: true}
	})
	admin := e.admin()
	var ch api.NotificationChannel
	if code := admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "Technik", Kind: api.NotificationChannelRequestKindWebhook,
		Config: map[string]any{"url": "https://example.com/hook"}}, &ch); code != 201 {
		t.Fatalf("channel: %d", code)
	}
	var e1 api.Error
	if code := admin.do("POST", "/monitoring/alert-rules", api.AlertRuleInput{Name: "RAM", Metric: api.AlertMetricHostMemory, Threshold: 90,
		Steps: &[]api.AlertStep{{ChannelId: ch.Id}, {AfterMinutes: 15, ChannelId: ch.Id}}}, &e1); code != 403 || e1.Code != "license_required" {
		t.Fatalf("escalation without Pro: %d %+v", code, e1)
	}
	if code := admin.do("POST", "/monitoring/alert-rules", api.AlertRuleInput{Name: "RAM", Metric: api.AlertMetricHostMemory, Threshold: 90,
		Quiet: &api.AlertQuiet{From: ptr("22:00"), To: ptr("06:00"), Weekdays: &[]int{1, 2, 3, 4, 5}}}, nil); code != 403 {
		t.Fatalf("quiet hours without Pro: %d", code)
	}
	var r api.AlertRule
	if code := admin.do("POST", "/monitoring/alert-rules", api.AlertRuleInput{Name: "RAM", Metric: api.AlertMetricHostMemory, Threshold: 90,
		Steps: &[]api.AlertStep{{ChannelId: ch.Id}}}, &r); code != 201 || r.DurationSeconds != 300 {
		t.Fatalf("simple rule in Community: %d %+v", code, r)
	}
	if code := admin.do("PATCH", "/monitoring/alert-rules/"+r.Id, api.AlertRulePatch{Steps: &[]api.AlertStep{{ChannelId: ch.Id},
		{AfterMinutes: 10, ChannelId: ch.Id}}}, nil); code != 403 {
		t.Fatalf("escalation by patch: %d", code)
	}
	var bad api.Error
	if code := admin.do("PATCH", "/monitoring/alert-rules/"+r.Id, api.AlertRulePatch{Metric: ptr(api.AlertMetric("cpu_magic"))}, &bad); code != 400 {
		t.Fatalf("unknown metric: %d", code)
	}
}
