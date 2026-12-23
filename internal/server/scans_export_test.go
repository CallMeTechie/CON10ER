package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/store"
)

// seedScan stores a finished scan run with findings like those of the
// CON10ER 0.7.1 image.
func seedScan(t *testing.T, e *env) store.ScanRun {
	t.Helper()
	ctx := context.Background()
	const compose = "/usr/local/bin/docker-compose"
	findings := []scan.Finding{
		{VulnID: "GO-2026-7051", PkgName: "stdlib", PkgType: "go-module", InstalledVersion: "go1.27.4", FixedVersion: "1.27.5",
			Severity: scan.SeverityHigh, Title: "Excessive CPU consumption in IDNA processing in net/http", URL: "https://pkg.go.dev/vuln/GO-2026-7051", Location: compose},
		{VulnID: "GO-2026-7037", PkgName: "stdlib", PkgType: "go-module", InstalledVersion: "go1.27.4", FixedVersion: "1.26.12, 1.27.5",
			Severity: scan.SeverityHigh, Title: "Excessive allocations in media type parsing", URL: "https://pkg.go.dev/vuln/GO-2026-7037", Location: compose},
		{VulnID: "GO-2026-7051", PkgName: "golang.org/x/net", PkgType: "go-module", InstalledVersion: "v0.63.0", FixedVersion: "0.64.0",
			Severity: scan.SeverityHigh, Location: "/usr/local/bin/con10er-server"},
		{VulnID: "GO-2026-6975", PkgName: "go.opentelemetry.io/otel", PkgType: "go-module", InstalledVersion: "v1.46.0", FixedVersion: "1.47.0",
			Severity: scan.SeverityMedium, Location: compose},
		{VulnID: "CVE-2099-1", PkgName: "tzdata", PkgType: "deb", InstalledVersion: "2026b", Severity: scan.SeverityLow},
	}
	sum := scan.Summarize(findings)
	b, _ := json.Marshal(sum)
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	r := store.ScanRun{ID: "scan-1", EnvironmentID: e.envID, ImageRef: "ghcr.io/callmetechie/con10er:0.7.1", ImageID: "sha256:abc",
		ImageDigest: "ghcr.io/callmetechie/con10er@sha256:def", Scanner: scan.Grype, Status: store.ScanRunning, StartedAt: now, CreatedBy: "admin"}
	if err := e.db.CreateScanRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	fin := now.Add(time.Minute)
	r.FinishedAt, r.Status, r.Summary = &fin, store.ScanSucceeded, string(b)
	r.ScannerImage, r.ScannerVersion, r.DBVersion = scan.DefaultGrypeImage, "0.122.1", "2026-12-19T06:18:18Z (schema v6.1.3)"
	r.Total, r.High, r.Fixable = sum.Total, sum.BySeverity.High, sum.Fixable
	var vs []store.Vulnerability
	for _, f := range findings {
		vs = append(vs, store.Vulnerability{VulnID: f.VulnID, PkgName: f.PkgName, PkgType: f.PkgType, InstalledVersion: f.InstalledVersion,
			FixedVersion: f.FixedVersion, Severity: string(f.Severity), SeverityRank: f.Severity.Rank(), Title: f.Title, URL: f.URL, Location: f.Location})
	}
	if err := e.db.FinishScanRun(ctx, r, vs); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestScanExport(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	r := seedScan(t, e)

	// Location reaches the result page.
	var detail api.ScanDetail
	if code := viewer.do("GET", "/scans/"+r.ID, nil, &detail); code != 200 || len(detail.Findings) != 5 {
		t.Fatalf("detail: %d %+v", code, detail)
	}
	if deref(detail.Findings[0].Location) == "" {
		t.Fatalf("location missing: %+v", detail.Findings[0])
	}

	// Markdown is the default.
	code, hdr, body := viewer.raw("GET", "/scans/"+r.ID+"/export", "", nil, nil)
	if code != 200 || hdr.Get("Content-Type") != "text/markdown" ||
		hdr.Get("Content-Disposition") != `attachment; filename="con10er-0.7.1-scan-2026-12-19.md"; filename*=UTF-8''con10er-0.7.1-scan-2026-12-19.md` {
		t.Fatalf("md: %d %v", code, hdr)
	}
	md := string(body)
	for _, want := range []string{"# Schwachstellen-Scan: ghcr.io/callmetechie/con10er:0.7.1", "| Host | local |", "Grype 0.122.1",
		"**stdlib** `go1.27.4` in `/usr/local/bin/docker-compose`", "toolchain go1.27.5", "go get golang.org/x/net@v0.64.0", "| **Gesamt** | **5** | **4** |"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	_, _, en := viewer.raw("GET", "/scans/"+r.ID+"/export?format=md&lang=en&severity=high", "", nil, nil)
	if !strings.Contains(string(en), "# Vulnerability scan:") || !strings.Contains(string(en), "filtered: at least high") ||
		strings.Contains(string(en), "tzdata") {
		t.Fatalf("filtered english:\n%s", en)
	}

	// JSON with the stable schema.
	code, hdr, body = viewer.raw("GET", "/scans/"+r.ID+"/export?format=json&fixable=true", "", nil, nil)
	var x api.ScanExport
	if code != 200 || hdr.Get("Content-Type") != "application/json" || json.Unmarshal(body, &x) != nil {
		t.Fatalf("json: %d %s", code, body)
	}
	if x.SchemaVersion != scan.ExportSchemaVersion || x.Scan.Id != r.ID || len(x.Findings) != 4 || !x.Filter.Filtered ||
		deref(x.Filter.Fixable) != true || deref(x.EnvironmentName) != "local" || len(x.Remediation) != 3 || x.Generator.Name != "CON10ER" {
		t.Fatalf("json export: %+v", x)
	}
	if x.Remediation[0].PkgName != "stdlib" || deref(x.Remediation[0].FixedVersion) != "1.27.5" || len(x.Remediation[0].VulnIds) != 2 {
		t.Fatalf("remediation: %+v", x.Remediation[0])
	}

	// CSV.
	code, hdr, body = viewer.raw("GET", "/scans/"+r.ID+"/export?format=csv", "", nil, nil)
	rows, err := csv.NewReader(strings.NewReader(string(body))).ReadAll()
	if code != 200 || hdr.Get("Content-Type") != "text/csv" || err != nil || len(rows) != 6 ||
		!strings.Contains(hdr.Get("Content-Disposition"), "con10er-0.7.1-scan-2026-12-19.csv") {
		t.Fatalf("csv: %d %v %v %d", code, hdr, err, len(rows))
	}

	// SARIF 2.1.0.
	code, hdr, body = viewer.raw("GET", "/scans/"+r.ID+"/export?format=sarif", "", nil, nil)
	var sarif struct {
		Version string `json:"version"`
		Runs    []struct {
			Results []map[string]any `json:"results"`
		} `json:"runs"`
	}
	if code != 200 || hdr.Get("Content-Type") != "application/sarif+json" || json.Unmarshal(body, &sarif) != nil ||
		sarif.Version != "2.1.0" || len(sarif.Runs) != 1 || len(sarif.Runs[0].Results) != 5 ||
		!strings.HasSuffix(hdr.Get("Content-Disposition"), ".sarif") {
		t.Fatalf("sarif: %d %v %s", code, hdr, body)
	}

	if code, _, _ := viewer.raw("GET", "/scans/"+r.ID+"/export?format=pdf", "", nil, nil); code != 400 {
		t.Fatalf("unknown format: %d", code)
	}
	if code, _, _ := viewer.raw("GET", "/scans/nope/export", "", nil, nil); code != 404 {
		t.Fatalf("unknown scan: %d", code)
	}
	// Without scan:read for the host there is nothing to export.
	if code := admin.do("POST", "/roles", api.CreateRoleRequest{Name: "hosts-only", Permissions: []string{auth.PermEnvironmentRead}}, nil); code != 201 {
		t.Fatalf("role: %d", code)
	}
	nobody := e.userWithRole(admin, "nora", "hosts-only")
	if code, _, _ := nobody.raw("GET", "/scans/"+r.ID+"/export", "", nil, nil); code != 403 && code != 404 {
		t.Fatalf("export without scan:read: %d", code)
	}
	if !admin.waitAudit(func(ev api.AuditEvent) bool {
		return ev.Action == "scan.export" && deref(ev.ResourceId) == r.ID && ev.ActorName == "v***"
	}) {
		t.Fatal("scan.export not audited")
	}

	// The assistant reads the same report.
	_, token := e.assistantBot(admin, "helper", auth.RoleViewer)
	res := e.mcpTool(token, "export_scan_report", map[string]any{"scanId": r.ID, "lang": "en"})
	var tr struct {
		FileName string `json:"fileName"`
		Markdown string `json:"markdown"`
	}
	if res.IsError || json.Unmarshal([]byte(res.Content[0].Text), &tr) != nil || tr.FileName != "con10er-0.7.1-scan-2026-12-19.md" ||
		!strings.Contains(tr.Markdown, "# Vulnerability scan:") {
		t.Fatalf("export_scan_report: %+v", res)
	}
}

func TestScanSettings(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DefaultScanner = "grype" })
	admin := e.admin()
	operator := e.userWithRole(admin, "otto", auth.RoleOperator)
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)

	var s api.ScanSettings
	if code := admin.do("GET", "/settings/scanning", nil, &s); code != 200 || s.DefaultScanner != api.ScannerNameGrype || s.Configured ||
		s.TenantOverride || s.EnvDefault != api.ScannerNameGrype || s.TrivyImage != scan.DefaultTrivyImage {
		t.Fatalf("defaults: %d %+v", code, s)
	}
	if code := operator.do("PUT", "/settings/scanning", api.ScanSettingsUpdate{DefaultScanner: "trivy"}, nil); code != 403 {
		t.Fatalf("operator sets server default: %d", code)
	}
	if code := admin.do("PUT", "/settings/scanning", api.ScanSettingsUpdate{DefaultScanner: "clair"}, nil); code != 400 {
		t.Fatalf("invalid scanner: %d", code)
	}
	if code := admin.do("PUT", "/settings/scanning", api.ScanSettingsUpdate{DefaultScanner: "trivy"}, &s); code != 200 ||
		s.DefaultScanner != api.ScannerNameTrivy || !s.Configured || s.TenantOverride {
		t.Fatalf("set default: %d %+v", code, s)
	}
	// The environment without own choice follows the server default.
	var envOut api.Environment
	admin.do("GET", "/environments/"+e.envID, nil, &envOut)
	if deref(envOut.Scanner) != api.EnvironmentScannerTrivy {
		t.Fatalf("environment scanner: %+v", envOut.Scanner)
	}

	// Tenants may not choose while the operator does not allow it.
	var ts api.TenantScanSettings
	if code := viewer.do("GET", "/settings/scanning/tenant", nil, &ts); code != 200 || ts.Allowed || ts.CanEdit ||
		ts.Effective != api.ScannerNameTrivy || ts.ServerDefault != api.ScannerNameTrivy {
		t.Fatalf("tenant view: %d %+v", code, ts)
	}
	if code := operator.do("PUT", "/settings/scanning/tenant", api.TenantScanSettingsUpdate{Scanner: "grype"}, nil); code != 409 {
		t.Fatalf("tenant choice without permission of the operator: %d", code)
	}
	admin.do("PUT", "/settings/scanning", api.ScanSettingsUpdate{DefaultScanner: "trivy", TenantOverride: true}, nil)
	if code := viewer.do("PUT", "/settings/scanning/tenant", api.TenantScanSettingsUpdate{Scanner: "grype"}, nil); code != 403 {
		t.Fatalf("viewer chooses: %d", code)
	}
	if code := operator.do("PUT", "/settings/scanning/tenant", api.TenantScanSettingsUpdate{Scanner: "grype"}, &ts); code != 200 ||
		ts.Scanner != api.TenantScanSettingsScannerGrype || ts.Effective != api.ScannerNameGrype || !ts.Allowed || !ts.CanEdit {
		t.Fatalf("tenant choice: %d %+v", code, ts)
	}
	admin.do("GET", "/environments/"+e.envID, nil, &envOut)
	if deref(envOut.Scanner) != api.EnvironmentScannerGrype {
		t.Fatalf("environment follows the tenant: %+v", envOut.Scanner)
	}
	// Taking the permission back makes the server default apply again.
	admin.do("PUT", "/settings/scanning", api.ScanSettingsUpdate{DefaultScanner: "trivy", TenantOverride: false}, nil)
	admin.do("GET", "/environments/"+e.envID, nil, &envOut)
	if deref(envOut.Scanner) != api.EnvironmentScannerTrivy {
		t.Fatalf("override withdrawn: %+v", envOut.Scanner)
	}
	// The environment's own choice beats both; "" returns to CON10ER_SCANNER.
	g := api.UpdateEnvironmentRequestScannerGrype
	admin.do("PATCH", "/environments/"+e.envID, api.UpdateEnvironmentRequest{Scanner: &g}, nil)
	admin.do("GET", "/environments/"+e.envID, nil, &envOut)
	if deref(envOut.Scanner) != api.EnvironmentScannerGrype {
		t.Fatalf("environment choice: %+v", envOut.Scanner)
	}
	if code := admin.do("PUT", "/settings/scanning", api.ScanSettingsUpdate{DefaultScanner: ""}, &s); code != 200 || s.Configured ||
		s.DefaultScanner != api.ScannerNameGrype {
		t.Fatalf("reset: %d %+v", code, s)
	}
	for _, a := range []string{"settings.scanning.update", "tenant.scanning.update"} {
		if !admin.waitAudit(func(ev api.AuditEvent) bool { return ev.Action == a }) {
			t.Errorf("%s not audited", a)
		}
	}
}
