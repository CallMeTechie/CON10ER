package scanpolicy

import (
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

func pol(id, scope string, mod func(*store.ScanPolicy)) store.ScanPolicy {
	p := store.ScanPolicy{ID: id, Scope: scope, Enabled: true, CriticalFixed: "block", CriticalUnfixed: "warn", HighFixed: "warn", HighThreshold: 1}
	if mod != nil {
		mod(&p)
	}
	return p
}

func TestSelect(t *testing.T) {
	ps := []store.ScanPolicy{
		pol("default", store.ScanScopeDefault, nil),
		pol("prod", store.ScanScopeLabel, func(p *store.ScanPolicy) { p.Label = []string{"env=prod"} }),
		pol("prodshop", store.ScanScopeLabel, func(p *store.ScanPolicy) { p.Label = []string{"env=prod", "team=shop"} }),
		pol("stack", store.ScanScopeStack, func(p *store.ScanPolicy) { p.StackID = "s1" }),
		pol("off", store.ScanScopeStack, func(p *store.ScanPolicy) { p.StackID = "s2"; p.Enabled = false }),
	}
	cases := []struct {
		stack  string
		labels []string
		want   string
	}{
		{"s1", []string{"env=prod"}, "stack"},
		{"s2", []string{"env=prod"}, "prod"},
		{"s3", []string{"env=prod", "team=shop"}, "prodshop"},
		{"s3", []string{"env=lab"}, "default"},
		{"s3", nil, "default"},
	}
	for _, c := range cases {
		p, ok := Select(ps, c.stack, c.labels)
		if !ok || p.ID != c.want {
			t.Errorf("Select(%s, %v) = %s, %v; want %s", c.stack, c.labels, p.ID, ok, c.want)
		}
	}
	if _, ok := Select(nil, "s", nil); ok {
		t.Fatal("no policies must select nothing")
	}
}

func TestEvaluate(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	images := []Image{{Service: "api", Image: "ghcr.io/acme/shop-api:2.15", Findings: []Finding{
		{VulnID: "CVE-1", Severity: "Critical", PkgName: "crypto", FixedVersion: "0.35.0"},
		{VulnID: "CVE-2", Severity: "Critical", PkgName: "jwt", FixedVersion: "5.2.2"},
		{VulnID: "CVE-3", Severity: "Critical", PkgName: "busybox"},
		{VulnID: "CVE-4", Severity: "High", PkgName: "x", FixedVersion: "1"},
		{VulnID: "CVE-5", Severity: "Medium", PkgName: "y", FixedVersion: "1"},
	}}}
	p := pol("p", store.ScanScopeDefault, func(p *store.ScanPolicy) { p.HighThreshold = 2 })
	r := Evaluate(p, images, nil, now)
	if r.Decision != Block {
		t.Fatalf("decision %s", r.Decision)
	}
	// 2 blocked criticals + 1 warned unfixed critical; the single high is below the threshold.
	if len(r.Items) != 3 || r.Items[0].Action != "block" || r.Items[2].Class != ClassCriticalUnfixed {
		t.Fatalf("items %+v", r.Items)
	}

	ex := []store.ScanException{
		{VulnID: "CVE-1", Image: "ghcr.io/acme/shop-api", ExpiresAt: now.Add(time.Hour)},
		{VulnID: "CVE-2", Image: "ghcr.io/acme/shop-api:2.15", Package: "jwt", ExpiresAt: now.Add(time.Hour)},
		{VulnID: "CVE-3", Image: "ghcr.io/acme/shop-api:2.15", ExpiresAt: now.Add(-time.Hour)}, // expired
	}
	r = Evaluate(p, images, ex, now)
	if r.Decision != Warn || r.Excepted != 2 {
		t.Fatalf("with exceptions: %s, excepted %d, items %+v", r.Decision, r.Excepted, r.Items)
	}

	show := pol("s", store.ScanScopeDefault, func(p *store.ScanPolicy) {
		p.CriticalFixed, p.CriticalUnfixed, p.HighFixed = "show", "show", "show"
	})
	if r := Evaluate(show, images, nil, now); r.Decision != Allow || len(r.Items) != 0 {
		t.Fatalf("show-only: %+v", r)
	}
}

func TestImageMatches(t *testing.T) {
	cases := []struct {
		ex, ref string
		want    bool
	}{
		{"nginx:1.27-alpine", "nginx:1.27-alpine", true},
		{"nginx", "nginx:1.27-alpine", true},
		{"nginx", "docker.io/library/nginx:1.27", true},
		{"nginx:1.26", "nginx:1.27", false},
		{"registry:5000/app", "registry:5000/app:1", true},
		{"registry:5000/app:1", "registry:5000/app:2", false},
	}
	for _, c := range cases {
		if got := ImageMatches(c.ex, c.ref); got != c.want {
			t.Errorf("ImageMatches(%q, %q) = %v", c.ex, c.ref, got)
		}
	}
}
