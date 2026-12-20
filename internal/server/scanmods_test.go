package server

import (
	"context"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/store"
)

// fakeModuleEngine answers the containers of the scanner modules with
// recorded reports.
type fakeModuleEngine struct {
	mu      sync.Mutex
	secrets []byte
	sbom    []byte
	specs   []scan.ContainerSpec
}

func (f *fakeModuleEngine) EnsureImage(context.Context, string) error { return nil }
func (f *fakeModuleEngine) EnsureVolume(context.Context, string, map[string]string) error {
	return nil
}
func (f *fakeModuleEngine) ImageDigest(context.Context, string) (string, error) { return "", nil }
func (f *fakeModuleEngine) Run(_ context.Context, spec scan.ContainerSpec) (scan.RunResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.specs = append(f.specs, spec)
	cmd := strings.Join(spec.Cmd, " ")
	switch {
	case spec.Cmd[0] == "sh":
		return scan.RunResult{Stdout: []byte("S|/etc/docker|1|0|0|755|directory\nS|/etc/docker/daemon.json|1|0|0|644|regular file\n" +
			"D|eyJsaXZlLXJlc3RvcmUiOnRydWV9\nM|/\nC|/usr/bin/dockerd -H fd://\nEND|ok\n")}, nil
	case strings.Contains(cmd, "--scanners secret"):
		return scan.RunResult{Stdout: f.secrets}, nil
	case strings.Contains(cmd, "cyclonedx"):
		return scan.RunResult{Stdout: f.sbom}, nil
	}
	return scan.RunResult{ExitCode: 1, Stderr: []byte("unexpected " + cmd)}, nil
}

func testModuleLicence(m map[string]int) *switchLicense {
	l := &switchLicense{fixed: map[string]int{}}
	u := license.Unrestricted()
	for _, k := range license.Keys {
		l.fixed[k] = u.Limit(k)
		if !license.IsNumeric(k) {
			l.fixed[k] = 1
		}
	}
	for _, k := range license.ScanModuleFlags {
		l.fixed[k] = 0
	}
	for k, v := range m {
		l.fixed[k] = v
	}
	return l
}

func findModule(t *testing.T, st api.ScanModuleStatus, key string) api.ScanModuleInfo {
	t.Helper()
	for _, m := range st.Modules {
		if string(m.Key) == key {
			return m
		}
	}
	t.Fatalf("module %s missing", key)
	return api.ScanModuleInfo{}
}

// TestScanModulesBooking covers licence, offers of the operator, bookings
// of a tenant and the billing export.
func TestScanModulesBooking(t *testing.T) {
	lic := testModuleLicence(map[string]int{license.ScanSecrets: 1, license.ScanSecretsQuota: -1, license.ScanConfig: 1, license.ScanConfigQuota: 100,
		license.ScanHostCIS: 1, license.ScanHostCISQuota: 50})
	f := newTenantFixtureWith(t, func(o *Options) { o.License = LicenseOptions{Limits: lic, NoLoop: true} })

	var st api.ScanModuleStatus
	if code := f.adminA.do("GET", "/scan-modules", nil, &st); code != 200 || st.OwnTenant || !st.CanBook || st.TenantName != "Kanzlei Weber" {
		t.Fatalf("status: %d %+v", code, st)
	}
	if m := findModule(t, st, "images"); !m.Included || !m.Usable {
		t.Fatalf("images: %+v", m)
	}
	if m := findModule(t, st, "secrets"); m.Usable || m.Reason == nil || *m.Reason != "no_access" {
		t.Fatalf("secrets before offer: %+v", m)
	}
	if m := findModule(t, st, "sbom"); m.Licensed || *m.Reason != "licence" {
		t.Fatalf("sbom: %+v", m)
	}
	if m := findModule(t, st, "kubernetes"); m.Soon || m.Licensed || *m.Reason != "licence" {
		t.Fatalf("kubernetes: %+v", m)
	}
	// Only the operator sets offers, only for modules of the licence, never for the own tenant.
	if code := f.adminA.do("PUT", "/scan-modules/admin/offers/"+f.a.Id+"/config", api.ScanModuleOfferInput{Mode: "per_scan", PriceCents: ptr(40)}, nil); code != 403 {
		t.Fatalf("tenant admin sets offer: %d", code)
	}
	if code := f.admin.do("PUT", "/scan-modules/admin/offers/"+f.a.Id+"/sbom", api.ScanModuleOfferInput{Mode: "flat", PriceCents: ptr(600)}, nil); code != 409 {
		t.Fatalf("offer outside the licence: %d", code)
	}
	if code := f.admin.do("PUT", "/scan-modules/admin/offers/default/config", api.ScanModuleOfferInput{Mode: "flat", PriceCents: ptr(600)}, nil); code != 409 {
		t.Fatalf("offer for own tenant: %d", code)
	}
	var adm api.ScanModuleAdmin
	if code := f.admin.do("PUT", "/scan-modules/admin/offers/"+f.a.Id+"/config", api.ScanModuleOfferInput{Mode: "per_scan", PriceCents: ptr(40)}, &adm); code != 200 {
		t.Fatalf("offer config: %d", code)
	}
	if code := f.admin.do("PUT", "/scan-modules/admin/offers/"+f.a.Id+"/secrets", api.ScanModuleOfferInput{Mode: "flat", PriceCents: ptr(900)}, &adm); code != 200 {
		t.Fatalf("offer secrets: %d", code)
	}
	if len(adm.Licence) != 6 || adm.Licence[1].Kind != "packs" || adm.Licence[1].Quota != 100 || adm.Licence[0].Kind != "flat" || adm.Licence[3].Licensed {
		t.Fatalf("licence: %+v", adm.Licence)
	}
	i := slices.IndexFunc(adm.Tenants, func(r api.ScanModuleTenantRow) bool { return r.TenantId == f.a.Id })
	if i < 0 || adm.Tenants[i].Offers[1].Mode != "per_scan" || adm.Tenants[i].Offers[1].PriceCents != 40 || adm.Tenants[0].Kind != "own" {
		t.Fatalf("tenant rows: %+v", adm.Tenants)
	}
	// Booking needs the confirmation and scan:book.
	var info api.ScanModuleInfo
	if code := f.adminA.do("POST", "/scan-modules/config/booking", api.ScanModuleBookingRequest{Confirm: false}, nil); code != 400 {
		t.Fatalf("booking without confirmation: %d", code)
	}
	if code := f.adminA.do("POST", "/scan-modules/sbom/booking", api.ScanModuleBookingRequest{Confirm: true}, nil); code != 409 {
		t.Fatalf("booking a module not offered: %d", code)
	}
	if code := f.adminA.do("POST", "/scan-modules/config/booking", api.ScanModuleBookingRequest{Confirm: true, MonthlyCapCents: ptr(80)}, &info); code != 200 ||
		!info.Access.Booked || !info.Usable || info.Access.MonthlyCapCents != 80 {
		t.Fatalf("book config: %d %+v", code, info)
	}
	var q api.ScanModuleQuote
	if code := f.adminA.do("GET", "/scan-modules/config/quote?environmentId="+f.hostA, nil, &q); code != 200 || !q.Allowed || !q.Billable || q.PriceCents != 40 {
		t.Fatalf("quote: %d %+v", code, q)
	}
	// Two billable scans reach the cap: manual scans stop, deploy checks go on unbilled.
	ctx := context.Background()
	for range 2 {
		d, _, err := f.e.h.admitModuleScan(ctx, moduleScanCtx{tenant: f.a.Id, module: scanmods.Config, source: scanmods.SourceManual, envID: f.hostA,
			targetID: "s1", targetName: "gitea"}, "anna")
		if err != nil || !d.Allowed || !d.Billable {
			t.Fatalf("admit: %+v %v", d, err)
		}
	}
	if code := f.adminA.do("GET", "/scan-modules/config/quote?environmentId="+f.hostA, nil, &q); code != 200 || q.Allowed || deref(q.Reason) != "cap_reached" {
		t.Fatalf("quote at the cap: %+v", q)
	}
	d, _, _ := f.e.h.admitModuleScan(ctx, moduleScanCtx{tenant: f.a.Id, module: scanmods.Config, source: scanmods.SourceDeploy, envID: f.hostA,
		targetID: "s1", targetName: "gitea"}, "anna")
	if !d.Allowed || d.Billable {
		t.Fatalf("deploy at the cap: %+v", d)
	}
	if code := f.adminA.do("POST", "/scan-modules/secrets/booking", api.ScanModuleBookingRequest{Confirm: true}, &info); code != 200 || !info.Access.Booked {
		t.Fatalf("book secrets: %d", code)
	}
	if code := f.adminA.do("DELETE", "/scan-modules/secrets/booking", nil, &info); code != 200 || info.Access.CancelAt == nil || !info.Access.Booked {
		t.Fatalf("cancel: %d %+v", code, info)
	}
	if !info.Access.CancelAt.Equal(scanmods.NextMonth(time.Now())) {
		t.Fatalf("cancel at %v", info.Access.CancelAt)
	}
	// Billing: two per-scan scans (0,80 €), one unbilled deploy check, the flat rate of the secret scan (9 €).
	var bill api.ScanModuleBilling
	if code := f.admin.do("GET", "/scan-modules/admin/billing", nil, &bill); code != 200 {
		t.Fatalf("billing: %d", code)
	}
	var cfg, sec *api.ScanModuleBillingRow
	for i := range bill.Rows {
		r := &bill.Rows[i]
		if r.TenantId == f.a.Id && r.Module == "config" {
			cfg = r
		}
		if r.TenantId == f.a.Id && r.Module == "secrets" {
			sec = r
		}
	}
	if cfg == nil || cfg.Scans != 3 || cfg.BillableScans != 2 || cfg.ScanCents != 80 || sec == nil || sec.FlatCents != 900 || bill.TotalCents != 980 {
		t.Fatalf("billing rows: %+v %+v total %d", cfg, sec, bill.TotalCents)
	}
	req, _ := http.NewRequest("GET", f.e.srv.URL+"/api/v1/scan-modules/admin/billing/export?format=csv", nil)
	res, err := f.admin.h.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := new(strings.Builder)
	_, _ = io.Copy(buf, res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(buf.String(), "month,tenant_id,tenant,module") || !strings.Contains(res.Header.Get("Content-Disposition"), ".csv") {
		t.Fatalf("csv: %d %q", res.StatusCode, buf.String())
	}
	if code := f.adminA.do("GET", "/scan-modules/admin/billing", nil, nil); code != 403 {
		t.Fatalf("tenant reads billing: %d", code)
	}
	// Template for new tenants.
	tpl := api.ScanModuleTemplate{Enabled: true}
	tpl.Offers = append(tpl.Offers, struct {
		Mode       api.ScanModuleTemplateOffersMode `json:"mode"`
		Module     api.ScanModuleKey                `json:"module"`
		PriceCents int                              `json:"priceCents"`
	}{"flat", "secrets", 700})
	if code := f.admin.do("PUT", "/scan-modules/admin/settings", api.ScanModuleSettingsUpdate{Template: &tpl,
		EmptyQuota: ptr(api.ScanModuleSettingsUpdateEmptyQuotaUnchecked)}, &adm); code != 200 || adm.EmptyQuota != "unchecked" || !adm.Template.Enabled {
		t.Fatalf("settings: %d %+v", code, adm)
	}
	var nt api.Tenant
	if code := f.admin.do("POST", "/tenants", api.TenantInput{Name: "Praxis Lind"}, &nt); code != 201 {
		t.Fatalf("new tenant: %d", code)
	}
	if o, err := f.e.db.GetModuleOffer(ctx, nt.Id, "secrets"); err != nil || o.Mode != "flat" || o.PriceCents != 700 || o.Booked {
		t.Fatalf("template offer: %+v %v", o, err)
	}
	// Other tenants see nothing of tenant A.
	if code := f.adminB.do("GET", "/scan-modules/config/findings?environmentId="+f.hostA, nil, nil); code != 404 {
		t.Fatalf("findings of another tenant: %d", code)
	}
	if code := f.adminB.do("GET", "/scan-modules/config/quote?environmentId="+f.hostA, nil, nil); code != 404 {
		t.Fatalf("quote for another tenant: %d", code)
	}
	var stB api.ScanModuleStatus
	if code := f.adminB.do("GET", "/scan-modules", nil, &stB); code != 200 || findModule(t, stB, "config").Access.Booked {
		t.Fatalf("status of tenant B: %d %+v", code, findModule(t, stB, "config"))
	}
	// Audit of the booking.
	events, err := f.e.db.ListAudit(store.Unscoped(ctx), store.AuditFilter{ActionPrefix: "scan.module.book", Limit: 10})
	if err != nil || len(events) != 2 {
		t.Fatalf("audit: %d %v", len(events), err)
	}
}

// TestScanModuleRuns runs the modules against the local host with
// recorded scanner output.
func TestScanModuleRuns(t *testing.T) {
	dc := dockerClient(t)
	const img = "mirror.gcr.io/library/busybox:1.37"
	if _, err := dc.ImageInspect(context.Background(), img); err != nil {
		t.Skip("image " + img + " not present")
	}
	secrets, err := os.ReadFile("../scanmods/testdata/trivy-secret.json")
	if err != nil {
		t.Fatal(err)
	}
	sbom, err := os.ReadFile("../scanmods/testdata/trivy-redis.cdx.json")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeModuleEngine{secrets: secrets, sbom: sbom}
	lic := testModuleLicence(map[string]int{license.ScanSecrets: 1, license.ScanSecretsQuota: -1, license.ScanConfig: 1, license.ScanConfigQuota: 3,
		license.ScanHostCIS: 1, license.ScanHostCISQuota: 5, license.ScanSBOM: 1, license.ScanSBOMQuota: -1})
	e := newEnvWith(t, func(o *Options) {
		o.ScanEngine = func(*client.Client) scan.Engine { return fake }
		o.License = LicenseOptions{Limits: lic, NoLoop: true}
	})
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	compose := "services:\n  app:\n    image: " + img + "\n    privileged: true\n    command: [\"sleep\", \"60\"]\n    environment:\n" +
		"      SMTP_PASSWORD: \"Sommer2024!!\"\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: uniqueName("c10mod"), Compose: compose}, &st); code != 201 {
		t.Fatalf("create stack: %d", code)
	}
	stackID := deref(st.Id)
	if code := viewer.do("POST", "/scan-modules/config/scans", api.ModuleScanRequest{EnvironmentId: e.envID, StackId: &stackID}, nil); code != 403 {
		t.Fatalf("viewer starts a scan: %d", code)
	}
	if code := admin.do("POST", "/scan-modules/config/scans", api.ModuleScanRequest{EnvironmentId: e.envID, Image: ptr(img)}, nil); code != 400 {
		t.Fatalf("config scan of an image: %d", code)
	}
	run := func(module string, body api.ModuleScanRequest) {
		t.Helper()
		var j api.Job
		if code := admin.do("POST", "/scan-modules/"+module+"/scans", body, &j); code != 202 || j.Type != moduleScanJob {
			t.Fatalf("start %s: %d", module, code)
		}
		if d := admin.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
			t.Fatalf("%s job: %+v", module, d)
		}
	}
	run("config", api.ModuleScanRequest{EnvironmentId: e.envID, StackId: &stackID})
	var page api.ModuleFindingPage
	if code := viewer.do("GET", "/scan-modules/config/findings?environmentId="+e.envID, nil, &page); code != 200 || len(page.Runs) != 1 {
		t.Fatalf("config findings: %d %+v", code, page)
	}
	var priv *api.ModuleFinding
	for i := range page.Items {
		if page.Items[i].RuleId == scanmods.RulePrivileged {
			priv = &page.Items[i]
		}
	}
	if priv == nil || priv.Action == nil || *priv.Action != "block" || deref(priv.Line) != 4 || deref(page.Blocking) == 0 {
		t.Fatalf("privileged finding: %+v", priv)
	}
	// An exception takes the finding out of the open list.
	var exc api.ScanException
	if code := admin.do("POST", "/scan-exceptions", api.ScanExceptionInput{VulnId: scanmods.RulePrivileged, Image: stackID,
		Module: ptr(api.ScanExceptionInputModuleConfig), Reason: "Test", ExpiresAt: time.Now().Add(24 * time.Hour)}, &exc); code != 201 {
		t.Fatalf("config exception: %d", code)
	}
	if code := viewer.do("GET", "/scan-modules/config/findings?environmentId="+e.envID, nil, &page); code != 200 || page.Excepted != 1 ||
		slices.ContainsFunc(page.Items, func(f api.ModuleFinding) bool { return f.RuleId == scanmods.RulePrivileged }) {
		t.Fatalf("after exception: %+v", page)
	}
	run("secrets", api.ModuleScanRequest{EnvironmentId: e.envID, StackId: &stackID})
	if code := viewer.do("GET", "/scan-modules/secrets/findings?environmentId="+e.envID, nil, &page); code != 200 {
		t.Fatalf("secret findings: %d", code)
	}
	var pw *api.ModuleFinding
	for i := range page.Items {
		if deref(page.Items[i].Detail.Variable) == "SMTP_PASSWORD" {
			pw = &page.Items[i]
		}
		if strings.Contains(deref(page.Items[i].Detail.Masked), "Sommer2024") {
			t.Fatal("secret value stored")
		}
	}
	if pw == nil || deref(pw.Detail.Masked) != "Som"+"••••••••"+"!!" || deref(pw.Detail.Length) != 12 ||
		!slices.ContainsFunc(page.Items, func(f api.ModuleFinding) bool { return f.RuleId == "private-key" }) {
		t.Fatalf("secret findings: %+v", page.Items)
	}
	// Move the password into a stack secret.
	var moved api.MoveSecretResult
	if code := admin.do("POST", "/scan-modules/secrets/findings/vault", api.MoveSecretRequest{RunId: pw.RunId, Seq: pw.Seq}, &moved); code != 200 {
		t.Fatalf("move secret: %d", code)
	}
	var stack api.StackDetail
	if code := admin.do("GET", "/stacks/"+stackID, nil, &stack); code != 200 || !strings.Contains(stack.Draft.Compose, "SMTP_PASSWORD: \"${SMTP_PASSWORD}\"") ||
		strings.Contains(stack.Draft.Compose, "Sommer2024") || !slices.Contains(stack.SecretNames, "SMTP_PASSWORD") {
		t.Fatalf("draft after move: %d %q %v", code, stack.Draft.Compose, stack.SecretNames)
	}
	run("sbom", api.ModuleScanRequest{EnvironmentId: e.envID, StackId: &stackID})
	var pkgs api.SbomPackagePage
	if code := viewer.do("GET", "/scan-modules/sbom/packages?environmentId="+e.envID, nil, &pkgs); code != 200 || pkgs.PackageCount == 0 ||
		len(pkgs.Reviews) != 1 || pkgs.Reviews[0].License != "AGPL-3.0-or-later" || len(pkgs.Families) == 0 {
		t.Fatalf("sbom: %d %+v", code, pkgs)
	}
	sbomRun := pkgs.Runs[0].Id
	for _, format := range []string{"spdx", "cyclonedx"} {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/scan-modules/runs/"+sbomRun+"/export?format="+format, nil)
		res, err := viewer.h.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		buf := new(strings.Builder)
		_, _ = io.Copy(buf, res.Body)
		_ = res.Body.Close()
		want := map[string]string{"spdx": `"spdxVersion": "SPDX-2.3"`, "cyclonedx": `"specVersion": "1.6"`}[format]
		if res.StatusCode != 200 || !strings.Contains(buf.String(), want) {
			t.Fatalf("export %s: %d %s", format, res.StatusCode, buf.String()[:min(200, buf.Len())])
		}
	}
	run("host", api.ModuleScanRequest{EnvironmentId: e.envID})
	if code := viewer.do("GET", "/scan-modules/host/findings?environmentId="+e.envID+"&status=all", nil, &page); code != 200 || page.Score == nil ||
		page.Total != scanmods.HostCheckCount() {
		t.Fatalf("host findings: %d total %d score %+v", code, page.Total, page.Score)
	}
	collector := slices.IndexFunc(fake.specs, func(s scan.ContainerSpec) bool { return s.HostPID })
	if collector < 0 || fake.specs[collector].Mounts[0].Target != "/host" || !fake.specs[collector].Mounts[0].ReadOnly {
		t.Fatalf("collector spec: %+v", fake.specs)
	}
	var ov api.ScanModuleOverview
	if code := viewer.do("GET", "/scan-modules/overview", nil, &ov); code != 200 || len(ov.Modules) != 7 || len(ov.Urgent) == 0 {
		t.Fatalf("overview: %d %+v", code, ov)
	}
	// The config quota (3) is used up by now: a manual scan is refused, a
	// deploy goes on unchecked unless the policy requires the check.
	run("config", api.ModuleScanRequest{EnvironmentId: e.envID, StackId: &stackID})
	run("config", api.ModuleScanRequest{EnvironmentId: e.envID, StackId: &stackID})
	if code := admin.do("DELETE", "/scan-exceptions/"+exc.Id, nil, nil); code != 204 {
		t.Fatalf("delete exception: %d", code)
	}
	if code := admin.do("POST", "/scan-modules/config/scans", api.ModuleScanRequest{EnvironmentId: e.envID, StackId: &stackID}, nil); code != 409 {
		t.Fatalf("scan with empty quota: %d", code)
	}
	var pols []api.ScanPolicy
	if code := admin.do("GET", "/scan-policies", nil, &pols); code != 200 {
		t.Fatalf("policies: %d", code)
	}
	def := pols[slices.IndexFunc(pols, func(p api.ScanPolicy) bool { return p.Scope == "default" })]
	in := api.ScanPolicyInput{CriticalFixed: def.CriticalFixed, CriticalUnfixed: def.CriticalUnfixed, HighFixed: def.HighFixed,
		HighThreshold: &def.HighThreshold, RescanHours: ptr(0), RequireCheck: ptr(true), SecretsAction: ptr(api.ScanPolicyActionShow)}
	if code := admin.do("PUT", "/scan-policies/"+def.Id, in, nil); code != 200 {
		t.Fatalf("policy: %d", code)
	}
	// Overdraft up to +10 % (one scan), then unchecked → blocked by the policy.
	if code := admin.do("POST", "/stacks/"+stackID+"/deploy", api.DeployRequest{}, nil); code != 409 {
		t.Fatalf("deploy with overdraft but privileged: %d", code)
	}
	var apiErr api.Error
	if code := admin.do("POST", "/stacks/"+stackID+"/deploy", api.DeployRequest{}, &apiErr); code != 409 || apiErr.Code != "scan_unchecked" {
		t.Fatalf("deploy without check: %d %+v", code, apiErr)
	}
	runs, _, _ := e.db.ListModuleRuns(context.Background(), store.ModuleRunFilter{Module: scanmods.Config, Status: store.ModuleRunUnchecked})
	if len(runs) == 0 {
		t.Fatal("no unchecked run recorded")
	}
}

// TestScanModuleAssistantTools: the assistant names the price in the plan
// step, its scans count with source assistant, and it cannot set module
// exceptions.
func TestScanModuleAssistantTools(t *testing.T) {
	lic := testModuleLicence(map[string]int{license.ScanConfig: 1, license.ScanConfigQuota: -1})
	e := newEnvWith(t, func(o *Options) {
		o.ScanEngine = func(*client.Client) scan.Engine { return &fakeModuleEngine{} }
		o.License = LicenseOptions{Limits: lic, NoLoop: true}
	})
	admin := e.admin()
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: uniqueName("c10modai"),
		Compose: "services:\n  app:\n    image: busybox:1.37\n    privileged: true\n"}, &st); code != 201 {
		t.Fatalf("create stack: %d", code)
	}
	ctx := context.Background()
	u, err := e.db.GetUserByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	g, err := e.auth.Grants(ctx, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	actx := withAssistant(store.WithTenant(context.WithValue(ctx, ctxPrincipal, &principal{User: u, Grants: g}), store.DefaultTenantID),
		assistantCtx{Assistant: true, Connection: connChat})
	tl, ok := e.h.toolByName("scan_config")
	if !ok {
		t.Fatal("scan_config missing")
	}
	args := []byte(`{"environmentId":"` + e.envID + `","stackId":"` + deref(st.Id) + `"}`)
	prep, err := tl.prepare(actx, e.h, args)
	if err != nil || !strings.Contains(prep.summary, "Konfigurations-Prüfung") || !strings.Contains(prep.summary, "1 Scan") {
		t.Fatalf("prepare: %+v %v", prep, err)
	}
	if _, ok := e.h.toolByName("scan_sbom"); !ok {
		t.Fatal("scan_sbom missing")
	}
	if prep, err := mustTool(t, e.h, "scan_sbom").prepare(actx, e.h, args); err == nil {
		t.Fatalf("sbom without licence: %+v", prep)
	}
	out, err := tl.run(actx, e.h, args)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	j, ok := out.(api.StartModuleScan202JSONResponse)
	if !ok {
		t.Fatalf("run output %T", out)
	}
	if d := admin.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("job: %+v", d)
	}
	us, err := e.db.ListModuleUsage(ctx, store.ModuleUsageFilter{Module: scanmods.Config, Since: time.Now().Add(-time.Hour)})
	if err != nil || len(us) != 1 || us[0].Source != scanmods.SourceAssistant {
		t.Fatalf("usage: %+v %v", us, err)
	}
	// Module exceptions are not offered to the assistant.
	exc := mustTool(t, e.h, "scan_exception_create")
	if _, err := exc.prepare(actx, e.h, []byte(`{"vulnId":"privileged","image":"`+deref(st.Id)+`","module":"config","reason":"x","expiresAt":"2030-01-01T00:00:00Z"}`)); err == nil {
		t.Fatal("assistant set a module exception")
	}
	read := mustTool(t, e.h, "get_scan_modules")
	res, err := read.run(actx, e.h, []byte(`{"module":"config","environmentId":"`+e.envID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := res.(map[string]any); !ok || m["quote"] == nil || m["configRules"] == nil {
		t.Fatalf("get_scan_modules: %+v", res)
	}
}

func mustTool(t *testing.T, h *handlers, name string) toolDef {
	t.Helper()
	tl, ok := h.toolByName(name)
	if !ok {
		t.Fatalf("tool %s missing", name)
	}
	return tl
}
