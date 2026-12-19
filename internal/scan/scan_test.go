package scan

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func find(fs []Finding, id, pkg string) *Finding {
	for i := range fs {
		if fs[i].VulnID == id && fs[i].PkgName == pkg {
			return &fs[i]
		}
	}
	return nil
}

func TestParseSeverity(t *testing.T) {
	tests := map[string]Severity{
		"CRITICAL": SeverityCritical, "Critical": SeverityCritical, "high": SeverityHigh,
		"MEDIUM": SeverityMedium, "Moderate": SeverityMedium, "Low": SeverityLow,
		"Negligible": SeverityNegligible, "UNKNOWN": SeverityUnknown, "": SeverityUnknown, "weird": SeverityUnknown,
		" High ": SeverityHigh, "Important": SeverityHigh,
	}
	for in, want := range tests {
		if got := ParseSeverity(in); got != want {
			t.Errorf("ParseSeverity(%q) = %q, want %q", in, got, want)
		}
	}
	order := []Severity{SeverityUnknown, SeverityNegligible, SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical}
	for i := 1; i < len(order); i++ {
		if order[i].Rank() <= order[i-1].Rank() {
			t.Fatalf("rank order broken at %s", order[i])
		}
	}
}

func TestParseGrype(t *testing.T) {
	p, err := ParseGrype(fixture(t, "grype.json"))
	if err != nil {
		t.Fatal(err)
	}
	if p.ScannerVersion != "0.122.1" || p.DBVersion != "2026-12-07T01:31:12Z (schema v6.1.3)" {
		t.Fatalf("version = %q, db = %q", p.ScannerVersion, p.DBVersion)
	}
	if p.ImageDigest != "nginx@sha256:a484819eb60211f5299034ac80f6a681b06f89e65866ce91f356ed7c72af059c" {
		t.Fatalf("digest = %q", p.ImageDigest)
	}
	// 6 matches, one duplicate.
	if len(p.Findings) != 5 {
		t.Fatalf("findings = %d: %+v", len(p.Findings), p.Findings)
	}
	tests := []struct {
		id, pkg, typ, ver, fix, url string
		sev                         Severity
		titlePrefix                 string
	}{
		{"CVE-2024-45491", "libexpat1", "deb", "2.5.0-1", "2.5.0-1+deb12u1", "https://security-tracker.debian.org/tracker/CVE-2024-45491", SeverityCritical, "An issue was discovered in libexpat before 2.6.3. dtdCopy"},
		{"CVE-2023-4039", "libgcc-s1", "deb", "12.2.0-14", "", "https://security-tracker.debian.org/tracker/CVE-2023-4039", SeverityNegligible, "A failure in the -fstack-protector"},
		{"GHSA-xr7r-f8xq-vfvv", "github.com/opencontainers/runc", "go-module", "v1.1.5", "1.1.12, 1.2.0", "https://github.com/advisories/GHSA-xr7r-f8xq-vfvv", SeverityHigh, "runc process.cwd"},
		{"CVE-2023-50495", "libtinfo6", "deb", "6.4-4", "", "https://security-tracker.debian.org/tracker/CVE-2023-50495", SeverityLow, "NCurse"},
		{"CVE-2099-0001", "zlib1g", "deb", "1:1.2.13.dfsg-1", "", "", SeverityUnknown, ""},
	}
	for _, tt := range tests {
		f := find(p.Findings, tt.id, tt.pkg)
		if f == nil {
			t.Errorf("%s/%s missing", tt.id, tt.pkg)
			continue
		}
		if f.PkgType != tt.typ || f.InstalledVersion != tt.ver || f.FixedVersion != tt.fix || f.URL != tt.url ||
			f.Severity != tt.sev || !strings.HasPrefix(f.Title, tt.titlePrefix) || f.Scanner != Grype {
			t.Errorf("%s/%s = %+v", tt.id, tt.pkg, *f)
		}
		if strings.Contains(f.Title, "\n") {
			t.Errorf("title must be one line: %q", f.Title)
		}
	}
	// Language packages keep their location, OS packages (package database) do not.
	if f := find(p.Findings, "GHSA-xr7r-f8xq-vfvv", "github.com/opencontainers/runc"); f == nil || f.Location != "/usr/local/bin/app" {
		t.Errorf("runc location = %+v", f)
	}
	if f := find(p.Findings, "CVE-2024-45491", "libexpat1"); f == nil || f.Location != "" {
		t.Errorf("libexpat1 location = %+v", f)
	}
	// Sorted by severity, highest first.
	if p.Findings[0].Severity != SeverityCritical || p.Findings[len(p.Findings)-1].Severity != SeverityUnknown {
		t.Fatalf("not sorted: %v, %v", p.Findings[0].Severity, p.Findings[len(p.Findings)-1].Severity)
	}
}

func TestParseGrypeLegacyEmpty(t *testing.T) {
	p, err := ParseGrype(fixture(t, "grype-empty-legacy.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Findings) != 0 || p.DBVersion != "2024-06-20T01:30:37Z (schema 5)" || p.ScannerVersion != "0.79.0" {
		t.Fatalf("parsed = %+v", p)
	}
	if p.ImageDigest != "sha256:91ef0af61f39ece4d6710e465df5ed6ca12112358344fd51ae6a3b886634148b" {
		t.Fatalf("digest = %q", p.ImageDigest)
	}
}

func TestParseTrivy(t *testing.T) {
	p, err := ParseTrivy(fixture(t, "trivy.json"))
	if err != nil {
		t.Fatal(err)
	}
	if p.ScannerVersion != "0.77.0" || p.DBVersion != "" {
		t.Fatalf("version = %q db = %q", p.ScannerVersion, p.DBVersion)
	}
	if !strings.HasPrefix(p.ImageDigest, "nginx@sha256:a4848") {
		t.Fatalf("digest = %q", p.ImageDigest)
	}
	if len(p.Findings) != 6 {
		t.Fatalf("findings = %d: %+v", len(p.Findings), p.Findings)
	}
	tests := []struct {
		id, pkg, typ, fix string
		sev               Severity
		title             string
	}{
		{"CVE-2024-45491", "libexpat1", "debian", "2.5.0-1+deb12u1", SeverityCritical, "libexpat: Integer Overflow or Wraparound"},
		{"CVE-2023-50495", "libtinfo6", "debian", "", SeverityMedium, "ncurses: segmentation fault via _nc_wrap_entry()"},
		{"CVE-2023-50495", "ncurses-base", "debian", "", SeverityMedium, "ncurses: segmentation fault via _nc_wrap_entry()"},
		{"TEMP-0841856-B18BAF", "bash", "debian", "", SeverityLow, "[Privilege escalation possible to other user than root]"},
		{"CVE-2024-24790", "stdlib", "gobinary", "1.21.11, 1.22.4", SeverityCritical, "golang: net/netip: Unexpected behavior from Is methods for IPv4-mapped IPv6 addresses"},
		{"CVE-2025-99999", "golang.org/x/net", "gobinary", "0.23.0", SeverityUnknown, ""},
	}
	for _, tt := range tests {
		f := find(p.Findings, tt.id, tt.pkg)
		if f == nil {
			t.Errorf("%s/%s missing", tt.id, tt.pkg)
			continue
		}
		if f.PkgType != tt.typ || f.FixedVersion != tt.fix || f.Severity != tt.sev || f.Title != tt.title || f.Scanner != Trivy {
			t.Errorf("%s/%s = %+v", tt.id, tt.pkg, *f)
		}
	}
	if f := find(p.Findings, "CVE-2024-24790", "stdlib"); f == nil || f.Location != "/usr/local/bin/app" {
		t.Errorf("stdlib location = %+v", f)
	}
	if f := find(p.Findings, "CVE-2024-45491", "libexpat1"); f == nil || f.Location != "" {
		t.Errorf("libexpat1 location = %+v", f)
	}
	s := Summarize(p.Findings)
	want := Summary{
		Total: 6, Fixable: 3,
		BySeverity:      Counts{Critical: 2, Medium: 2, Low: 1, Unknown: 1},
		FixableSeverity: Counts{Critical: 2, Unknown: 1},
	}
	if s != want {
		t.Fatalf("summary = %+v, want %+v", s, want)
	}
}

func TestParseTrivyClean(t *testing.T) {
	p, err := ParseTrivy(fixture(t, "trivy-clean.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Findings) != 0 || !strings.HasPrefix(p.ImageDigest, "sha256:91ef") {
		t.Fatalf("parsed = %+v", p)
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		scanner string
		data    string
	}{
		{Grype, `not json`},
		{Grype, `{}`},
		{Grype, `{"matches": "x"}`},
		{Trivy, `[]`},
		{Trivy, `{}`},
		{Trivy, `{"SchemaVersion": 2, "Results": 5}`},
		{"clair", `{}`},
	}
	for _, tt := range tests {
		if _, err := Parse(tt.scanner, []byte(tt.data)); err == nil {
			t.Errorf("Parse(%s, %s) should fail", tt.scanner, tt.data)
		}
	}
}

func TestDedupe(t *testing.T) {
	in := []Finding{
		{VulnID: "B", PkgName: "p", InstalledVersion: "1", Severity: SeverityLow},
		{VulnID: "A", PkgName: "p", InstalledVersion: "1", Severity: SeverityMedium, FixedVersion: "2"},
		{VulnID: "A", PkgName: "p", InstalledVersion: "1", Severity: SeverityHigh, FixedVersion: "2, 3", Title: "t", URL: "u", PkgType: "deb"},
		{VulnID: "A", PkgName: "p", InstalledVersion: "2", Severity: SeverityHigh},
		{VulnID: "A", PkgName: "q", InstalledVersion: "1", Severity: SeverityCritical},
	}
	out := Dedupe(in)
	if len(out) != 4 {
		t.Fatalf("len = %d", len(out))
	}
	ids := make([]string, len(out))
	for i, f := range out {
		ids[i] = f.VulnID + "/" + f.PkgName + "@" + f.InstalledVersion
	}
	if want := []string{"A/q@1", "A/p@1", "A/p@2", "B/p@1"}; !slices.Equal(ids, want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
	merged := out[1]
	if merged.Severity != SeverityHigh || merged.FixedVersion != "2, 3" || merged.Title != "t" || merged.URL != "u" || merged.PkgType != "deb" {
		t.Fatalf("merged = %+v", merged)
	}
	if Dedupe(nil) != nil {
		t.Fatal("nil in, nil out")
	}
}

func TestFirstLine(t *testing.T) {
	if got := firstLine("  a\nb", 10); got != "a" {
		t.Fatalf("got %q", got)
	}
	if got := firstLine(strings.Repeat("ä", 10), 5); got != "ää…" {
		t.Fatalf("got %q", got)
	}
}

// fakeEngine records calls and returns canned results.
type fakeEngine struct {
	mu        sync.Mutex
	images    []string
	volumes   []string
	specs     []ContainerSpec
	result    RunResult
	runErr    error
	imageErr  error
	digest    string
	digestErr error
	block     bool // Run waits for ctx
}

func (f *fakeEngine) EnsureImage(_ context.Context, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.images = append(f.images, ref)
	return f.imageErr
}

func (f *fakeEngine) EnsureVolume(_ context.Context, name string, labels map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if labels[LabelScanner] == "" {
		return errors.New("volume without label")
	}
	f.volumes = append(f.volumes, name)
	return nil
}

func (f *fakeEngine) Run(ctx context.Context, spec ContainerSpec) (RunResult, error) {
	f.mu.Lock()
	f.specs = append(f.specs, spec)
	f.mu.Unlock()
	if f.block {
		<-ctx.Done()
		return RunResult{}, ctx.Err()
	}
	return f.result, f.runErr
}

func (f *fakeEngine) ImageDigest(context.Context, string) (string, error) {
	return f.digest, f.digestErr
}

func TestRunnerSpec(t *testing.T) {
	r := &Runner{SocketPath: "/run/docker.sock", TrivyImage: "mirror.local/trivy:1"}
	g, err := r.Spec(Grype, "nginx:1.25")
	if err != nil {
		t.Fatal(err)
	}
	if g.Image != DefaultGrypeImage || !slices.Equal(g.Cmd, []string{"docker:nginx:1.25", "-o", "json", "-q"}) ||
		!slices.Contains(g.Env, "GRYPE_DB_CACHE_DIR=/cache") || g.Labels[LabelScanner] != Grype {
		t.Fatalf("grype spec = %+v", g)
	}
	wantMounts := []Mount{
		{Source: "/run/docker.sock", Target: "/var/run/docker.sock", ReadOnly: true},
		{Volume: true, Source: GrypeCacheVolume, Target: "/cache"},
	}
	if !slices.Equal(g.Mounts, wantMounts) {
		t.Fatalf("mounts = %+v", g.Mounts)
	}

	tr, err := r.Spec(Trivy, "sha256:abcd")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Image != "mirror.local/trivy:1" || tr.Cmd[0] != "image" || tr.Cmd[len(tr.Cmd)-1] != "sha256:abcd" ||
		!slices.Contains(tr.Cmd, "--image-src") || tr.Mounts[1].Source != TrivyCacheVolume {
		t.Fatalf("trivy spec = %+v", tr)
	}
	idx := slices.Index(tr.Cmd, "--image-src")
	if tr.Cmd[idx+1] != "docker" {
		t.Fatalf("image source = %s", tr.Cmd[idx+1])
	}

	for _, bad := range []string{"", "--config=/etc/x", "a b", "registry://evil/x", "x\n"} {
		if _, err := r.Spec(Grype, bad); err == nil {
			t.Errorf("Spec(%q) should fail", bad)
		}
	}
	if _, err := r.Spec("clair", "nginx"); err == nil {
		t.Error("unknown scanner should fail")
	}
}

func TestRunnerScan(t *testing.T) {
	clock := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	tick := func() time.Time { clock = clock.Add(3 * time.Second); return clock }

	tests := []struct {
		name     string
		scanner  string
		engine   *fakeEngine
		wantErr  string
		isFailed bool
		check    func(t *testing.T, r Report)
	}{
		{
			name:    "grype ok",
			scanner: Grype,
			engine:  &fakeEngine{result: RunResult{Stdout: fixture(t, "grype.json")}, digest: "nginx@sha256:local"},
			check: func(t *testing.T, r Report) {
				if r.Summary.Total != 5 || r.Summary.BySeverity.Critical != 1 || r.Summary.Fixable != 2 {
					t.Fatalf("summary = %+v", r.Summary)
				}
				if r.ImageDigest != "nginx@sha256:local" || r.DBVersion == "" || r.ScannerVersion != "0.122.1" ||
					r.ScannerImage != DefaultGrypeImage || r.Duration != 3*time.Second || r.Image != "nginx:1.25" {
					t.Fatalf("report = %+v", r)
				}
			},
		},
		{
			name:    "trivy ok, digest from report",
			scanner: Trivy,
			engine:  &fakeEngine{result: RunResult{Stdout: fixture(t, "trivy.json")}, digestErr: errors.New("gone")},
			check: func(t *testing.T, r Report) {
				if r.Summary.Total != 6 || !strings.HasPrefix(r.ImageDigest, "nginx@sha256:a4848") {
					t.Fatalf("report = %+v", r)
				}
			},
		},
		{
			name:    "clean image has empty, non-nil findings",
			scanner: Trivy,
			engine:  &fakeEngine{result: RunResult{Stdout: fixture(t, "trivy-clean.json")}},
			check: func(t *testing.T, r Report) {
				if r.Findings == nil || len(r.Findings) != 0 || r.Summary.Total != 0 {
					t.Fatalf("report = %+v", r)
				}
			},
		},
		{
			name:     "non-zero exit",
			scanner:  Grype,
			engine:   &fakeEngine{result: RunResult{ExitCode: 1, Stderr: []byte("could not fetch image: not found\n")}},
			wantErr:  "exited with code 1: could not fetch image: not found",
			isFailed: true,
		},
		{
			name:     "garbage output",
			scanner:  Trivy,
			engine:   &fakeEngine{result: RunResult{Stdout: []byte("FATAL something")}},
			wantErr:  "trivy report",
			isFailed: true,
		},
		{
			name:    "engine error",
			scanner: Grype,
			engine:  &fakeEngine{runErr: errors.New("daemon unreachable")},
			wantErr: "daemon unreachable",
		},
		{
			name:    "image pull error",
			scanner: Grype,
			engine:  &fakeEngine{imageErr: errors.New("pull denied")},
			wantErr: "scanner image anchore/grype",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &Runner{Engine: tt.engine, Now: tick}
			rep, err := r.Scan(context.Background(), tt.scanner, "nginx:1.25")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				if errors.Is(err, ErrScanFailed) != tt.isFailed {
					t.Fatalf("errors.Is(ErrScanFailed) = %v", !tt.isFailed)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(tt.engine.volumes) != 1 || len(tt.engine.images) != 1 || len(tt.engine.specs) != 1 {
				t.Fatalf("calls: volumes=%v images=%v specs=%d", tt.engine.volumes, tt.engine.images, len(tt.engine.specs))
			}
			tt.check(t, rep)
		})
	}
}

func TestRunnerTimeout(t *testing.T) {
	r := &Runner{Engine: &fakeEngine{block: true}, Timeout: 50 * time.Millisecond}
	_, err := r.Scan(context.Background(), Grype, "nginx")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestCappedBuffer(t *testing.T) {
	b := &cappedBuffer{limit: 4}
	if _, err := b.Write([]byte("abcd")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte("e")); !errors.Is(err, errOutputTooLarge) {
		t.Fatalf("err = %v", err)
	}
	tb := &cappedBuffer{limit: 4, tail: true}
	_, _ = tb.Write([]byte("abc"))
	_, _ = tb.Write([]byte("defg"))
	if tb.String() != "defg" {
		t.Fatalf("tail = %q", tb.String())
	}
}
