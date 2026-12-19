package scan

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// findings071 are the findings of the CON10ER 0.7.1 image (Grype 0.122.1):
// docker-compose built with go1.27.4 and old dependencies, the server with
// golang.org/x/net v0.63.0.
func findings071() []Finding {
	const compose, server = "/usr/local/bin/docker-compose", "/usr/local/bin/con10er-server"
	f := func(sev Severity, id, pkg, ver, fix, loc string) Finding {
		return Finding{VulnID: id, PkgName: pkg, PkgType: "go-module", InstalledVersion: ver, FixedVersion: fix, Severity: sev,
			Title: "Title of " + id, URL: "https://pkg.go.dev/vuln/" + id, Scanner: Grype, Location: loc}
	}
	return Dedupe([]Finding{
		f(SeverityHigh, "GO-2026-7051", "golang.org/x/net", "v0.60.0", "0.64.0", compose),
		f(SeverityHigh, "GO-2026-7051", "golang.org/x/net", "v0.63.0", "0.64.0", server),
		f(SeverityHigh, "GO-2026-7051", "stdlib", "go1.27.4", "1.27.5", compose),
		f(SeverityHigh, "GO-2026-7052", "stdlib", "go1.27.4", "1.27.5", compose),
		f(SeverityHigh, "GO-2026-7037", "stdlib", "go1.27.4", "1.26.12, 1.27.5", compose),
		f(SeverityHigh, "GO-2026-7038", "stdlib", "go1.27.4", "1.27.5", compose),
		f(SeverityMedium, "GO-2026-7039", "stdlib", "go1.27.4", "1.26.12, 1.27.5", compose),
		f(SeverityMedium, "GHSA-q7gw-24fr-5p69", "go.opentelemetry.io/otel/sdk", "v1.46.0", "1.47.0", compose),
		f(SeverityMedium, "GHSA-q7gw-24fr-5p69", "go.opentelemetry.io/otel/trace", "v1.46.0", "1.47.0", compose),
		f(SeverityLow, "GO-2026-7049", "stdlib", "go1.27.4", "1.26.12, 1.27.5", compose),
		f(SeverityMedium, "GO-2026-6975", "go.opentelemetry.io/otel", "v1.46.0", "1.47.0", compose),
	})
}

func meta071(lang string) ExportMeta {
	fs := findings071()
	return ExportMeta{ScanID: "s1", Image: "ghcr.io/callmetechie/con10er:0.7.1", ImageDigest: "ghcr.io/callmetechie/con10er@sha256:abc",
		Host: "local", Scanner: Grype, ScannerVersion: "0.122.1", ScannerImage: DefaultGrypeImage, DBVersion: "2026-12-19T06:18:18Z (schema v6.1.3)",
		StartedAt: time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC), Summary: Summarize(fs), Generator: "CON10ER 0.7.2",
		GeneratedAt: time.Date(2026, 12, 19, 11, 0, 0, 0, time.UTC), Lang: lang}
}

func TestBestFix(t *testing.T) {
	tests := []struct{ installed, fixed, want string }{
		{"go1.27.4", "1.26.12, 1.27.5", "1.27.5"},
		{"go1.26.3", "1.26.12, 1.27.5", "1.26.12"},
		{"v1.21.5", "1.21.11, 1.22.4", "1.21.11"},
		{"go1.25.1", "1.26.12, 1.27.5", "1.26.12"},
		{"v0.60.0", "0.64.0", "0.64.0"},
		{"2.5.0-1", "2.5.0-1+deb12u1", "2.5.0-1+deb12u1"},
		{"1.0", "", ""},
		{"2026b-0+deb12u1", "2026c-0+deb12u1", "2026c-0+deb12u1"},
		{"1.9.0", "1.10.0, 1.9.1", "1.9.1"},
	}
	for _, tt := range tests {
		if got := bestFix(tt.installed, tt.fixed); got != tt.want {
			t.Errorf("bestFix(%q, %q) = %q, want %q", tt.installed, tt.fixed, got, tt.want)
		}
	}
}

func TestRemediations(t *testing.T) {
	rs := Remediations(findings071(), "de")
	if len(rs) != 6 {
		t.Fatalf("groups = %d: %+v", len(rs), rs)
	}
	// Most severe and largest group first: the Go toolchain of docker-compose.
	first := rs[0]
	if first.PkgName != "stdlib" || first.Location != "/usr/local/bin/docker-compose" || first.FixedVersion != "1.27.5" ||
		len(first.VulnIDs) != 6 || first.Severity != SeverityHigh {
		t.Fatalf("first = %+v", first)
	}
	if !strings.Contains(first.Hint, "toolchain go1.27.5") || !strings.Contains(first.Hint, "golang:1.27.5") || first.Command != "go get toolchain@go1.27.5" {
		t.Fatalf("hint = %q, command = %q", first.Hint, first.Command)
	}
	var xnet *Remediation
	for i := range rs {
		if rs[i].PkgName == "golang.org/x/net" && rs[i].InstalledVersion == "v0.63.0" {
			xnet = &rs[i]
		}
	}
	if xnet == nil || xnet.Command != "go get golang.org/x/net@v0.64.0 && go mod tidy" || xnet.Location != "/usr/local/bin/con10er-server" {
		t.Fatalf("x/net = %+v", xnet)
	}
	en := Remediations(findings071(), "en")
	if !strings.HasPrefix(en[0].Hint, "The Go binary") {
		t.Fatalf("en hint = %q", en[0].Hint)
	}
	// No fix known for one finding: the group has no fixed version.
	nf := Remediations([]Finding{
		{VulnID: "CVE-1", PkgName: "libc6", PkgType: "deb", InstalledVersion: "2.36", FixedVersion: "2.36-9", Severity: SeverityHigh},
		{VulnID: "CVE-2", PkgName: "libc6", PkgType: "deb", InstalledVersion: "2.36", Severity: SeverityLow},
	}, "de")
	if len(nf) != 1 || nf[0].FixedVersion != "" || !strings.Contains(nf[0].Hint, "keine korrigierte Version") {
		t.Fatalf("no fix = %+v", nf)
	}
	// Several advisories of one package: the highest fix resolves them all.
	tz := Remediations([]Finding{
		{VulnID: "DLA-1", PkgName: "tzdata", PkgType: "debian", InstalledVersion: "2026b-0+deb12u1", FixedVersion: "2026c-0+deb12u1"},
		{VulnID: "DLA-3", PkgName: "tzdata", PkgType: "debian", InstalledVersion: "2026b-0+deb12u1", FixedVersion: "2026f-0+deb12u1"},
		{VulnID: "DLA-2", PkgName: "tzdata", PkgType: "debian", InstalledVersion: "2026b-0+deb12u1", FixedVersion: "2026e-0+deb12u1"},
	}, "de")
	if len(tz) != 1 || tz[0].FixedVersion != "2026f-0+deb12u1" {
		t.Fatalf("tzdata = %+v", tz)
	}
	os := Remediations([]Finding{{VulnID: "CVE-3", PkgName: "openssl", PkgType: "deb", InstalledVersion: "3.0.1", FixedVersion: "3.0.2",
		Severity: SeverityCritical}}, "de")
	if os[0].Command != "docker build --pull ." || !strings.Contains(os[0].Hint, "Basis-Image") {
		t.Fatalf("os = %+v", os[0])
	}
}

func TestExportFilename(t *testing.T) {
	at := time.Date(2026, 12, 19, 23, 0, 0, 0, time.UTC)
	tests := map[string]string{
		"ghcr.io/callmetechie/con10er:0.7.1":       "con10er-0.7.1-scan-2026-12-19.md",
		"nginx":                                    "nginx-scan-2026-12-19.md",
		"localhost:5000/app:1.0":                   "app-1.0-scan-2026-12-19.md",
		"busybox@sha256:abc":                       "busybox-scan-2026-12-19.md",
		"sha256:1234567890abcdef":                  "image-scan-2026-12-19.md",
		"registry.example.com/a/b:\"evil\"\n.json": "b-_evil_.json-scan-2026-12-19.md",
	}
	for in, want := range tests {
		if got := ExportFilename(in, at, "md"); got != want {
			t.Errorf("ExportFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExportMarkdown(t *testing.T) {
	md := string(ExportMarkdown(meta071("de"), findings071()))
	for _, want := range []string{
		"# Schwachstellen-Scan: ghcr.io/callmetechie/con10er:0.7.1",
		"| Digest | `ghcr.io/callmetechie/con10er@sha256:abc` |",
		"| Scanner | Grype 0.122.1 (`anchore/grype:v0.122.1`) |",
		"| Schwachstellen-Datenbank | 2026-12-19T06:18:18Z (schema v6.1.3) |",
		"| Hoch | 6 | 6 |",
		"| Mittel | 4 | 4 |",
		"| **Gesamt** | **11** | **11** |",
		"## Was zu tun ist",
		"1. **stdlib** `go1.27.4` in `/usr/local/bin/docker-compose`",
		"`go get golang.org/x/net@v0.64.0 && go mod tidy`",
		"[GO-2026-7051](https://pkg.go.dev/vuln/GO-2026-7051)",
		"| alle Befunde |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	if n := strings.Count(md, "\n| Hoch | [GO-") + strings.Count(md, "\n| Mittel | [") + strings.Count(md, "\n| Niedrig | ["); n != 11 {
		t.Errorf("finding rows = %d", n)
	}
	en := string(ExportMarkdown(meta071("en"), nil))
	if !strings.Contains(en, "# Vulnerability scan:") || !strings.Contains(en, "No findings") {
		t.Errorf("english/empty:\n%s", en)
	}
	// Table cells cannot be broken by titles with pipes or newlines; unsafe links are dropped.
	m := meta071("de")
	m.Filter = "gefiltert: mindestens hoch"
	evil := []Finding{{VulnID: "CVE-1", PkgName: "p|q", PkgType: "npm", InstalledVersion: "1", Severity: SeverityHigh,
		Title: "a | b\n# heading", URL: "javascript:alert(1)"}}
	out := string(ExportMarkdown(m, evil))
	if strings.Contains(out, "\n# heading") || strings.Contains(out, "javascript:") || !strings.Contains(out, `a \| b # heading`) ||
		!strings.Contains(out, "gefiltert: mindestens hoch") {
		t.Errorf("escaping:\n%s", out)
	}
}

func TestExportCSV(t *testing.T) {
	fs := append(findings071(), Finding{VulnID: "=HYPERLINK(\"x\")", PkgName: "@evil", PkgType: "npm", InstalledVersion: "1",
		Severity: SeverityLow})
	rows, err := csv.NewReader(bytes.NewReader(ExportCSV(meta071("de"), fs))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 13 || rows[0][0] != "severity" || rows[0][1] != "vuln_id" || len(rows[0]) != 17 {
		t.Fatalf("rows = %d, header = %v", len(rows), rows[0])
	}
	if rows[1][0] != "high" || rows[1][6] != "true" || rows[1][7] == "" {
		t.Fatalf("row 1 = %v", rows[1])
	}
	last := rows[len(rows)-1]
	if last[1] != `'=HYPERLINK("x")` || last[2] != "'@evil" {
		t.Fatalf("formula cells not neutralized: %v", last)
	}
}

func TestExportSARIF(t *testing.T) {
	b, err := ExportSARIF(meta071("de"), findings071())
	if err != nil {
		t.Fatal(err)
	}
	var log struct {
		Version string `json:"version"`
		Schema  string `json:"$schema"`
		Runs    []struct {
			Tool struct {
				Driver struct {
					Name    string `json:"name"`
					Version string `json:"version"`
					Rules   []struct {
						ID         string         `json:"id"`
						Properties map[string]any `json:"properties"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []struct {
				RuleID    string `json:"ruleId"`
				RuleIndex int    `json:"ruleIndex"`
				Level     string `json:"level"`
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
					} `json:"physicalLocation"`
				} `json:"locations"`
				PartialFingerprints map[string]string `json:"partialFingerprints"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(b, &log); err != nil {
		t.Fatal(err)
	}
	if log.Version != "2.1.0" || len(log.Runs) != 1 || log.Runs[0].Tool.Driver.Name != "Grype" || log.Runs[0].Tool.Driver.Version != "0.122.1" {
		t.Fatalf("log = %+v", log)
	}
	run := log.Runs[0]
	// 8 distinct IDs, 11 results.
	if len(run.Tool.Driver.Rules) != 8 || len(run.Results) != 11 {
		t.Fatalf("rules = %d, results = %d", len(run.Tool.Driver.Rules), len(run.Results))
	}
	fps := map[string]bool{}
	for _, r := range run.Results {
		if run.Tool.Driver.Rules[r.RuleIndex].ID != r.RuleID {
			t.Errorf("rule index of %s wrong", r.RuleID)
		}
		if len(r.Locations) != 1 || strings.HasPrefix(r.Locations[0].PhysicalLocation.ArtifactLocation.URI, "/") {
			t.Errorf("locations of %s = %+v", r.RuleID, r.Locations)
		}
		fps[r.PartialFingerprints["con10erFinding/v1"]] = true
	}
	if len(fps) != 11 {
		t.Errorf("fingerprints not unique: %d", len(fps))
	}
	if run.Results[0].Level != "error" || run.Tool.Driver.Rules[0].Properties["security-severity"] != "8.0" {
		t.Errorf("level = %s, props = %v", run.Results[0].Level, run.Tool.Driver.Rules[0].Properties)
	}
	// Without location the result points to the Dockerfile.
	b, _ = ExportSARIF(meta071("en"), []Finding{{VulnID: "CVE-1", PkgName: "libc6", PkgType: "deb", InstalledVersion: "1", Severity: SeverityLow}})
	if !strings.Contains(string(b), `"uri": "Dockerfile"`) {
		t.Errorf("no Dockerfile location:\n%s", b)
	}
}
