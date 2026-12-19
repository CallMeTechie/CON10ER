package scanmods

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

func TestMask(t *testing.T) {
	m, n := Mask("Sommer2024!!")
	if m != "Som"+maskDots+"!!" || n != 12 {
		t.Fatalf("mask = %q %d", m, n)
	}
	if m, n := Mask("short1"); m != maskShort || n != 6 {
		t.Fatalf("short mask = %q %d", m, n)
	}
}

const composeWithSecrets = `services:
  server:
    image: gitea/gitea:1.22
    environment:
      GITEA__security__SECRET_KEY: "a1b2c3d4e5f6a7b8c9d0e1f2c81e"
      GITEA__mailer__PASSWD: "Sommer2024!!"
      GITEA__mailer__PASSWD__FILE: /run/secrets/smtp
      DB_PASSWORD: ${DB_PASSWORD}
      LOG_LEVEL: info
  runner:
    image: gitea/act_runner
    environment:
      - DATABASE_URL=postgres://gitea:Geheim123456@db/gitea
      - GITHUB_TOKEN=ghp_abcdefghijklmnopqrstuvwxyzABCDEFGHIJ
`

func TestScanStackFiles(t *testing.T) {
	env := "GITEA_RUNNER_REGISTRATION_TOKEN=abcdefghijklmnopHq7Z\n# comment\nPORT=3000\n"
	fs := ScanStackFiles("gitea", composeWithSecrets, env)
	byVar := map[string]Finding{}
	for _, f := range fs {
		key := f.Detail.Variable
		if key == "" {
			key = f.RuleID
		}
		byVar[key] = f
		if strings.Contains(f.Detail.Masked, "Sommer2024") || strings.Contains(f.Detail.Masked, "Geheim123456") {
			t.Fatalf("value leaked: %+v", f)
		}
	}
	pw, ok := byVar["GITEA__mailer__PASSWD"]
	if !ok || pw.Severity != SevHigh || pw.Line != 6 || pw.Service != "server" || pw.Detail.Length != 12 {
		t.Fatalf("password finding = %+v", pw)
	}
	if _, ok := byVar["GITEA__mailer__PASSWD__FILE"]; ok {
		t.Fatal("a _FILE reference is no secret")
	}
	if _, ok := byVar["DB_PASSWORD"]; ok {
		t.Fatal("a variable reference is no secret")
	}
	if f, ok := byVar["GITEA_RUNNER_REGISTRATION_TOKEN"]; !ok || f.Severity != SevMedium || f.Location != ".env" || f.Line != 1 {
		t.Fatalf("env token = %+v", f)
	}
	if _, ok := byVar[RulePasswordInURL]; !ok {
		t.Fatalf("password in URL not found: %+v", fs)
	}
	if f := byVar["GITHUB_TOKEN"]; f.RuleID != RulePlatformToken || f.Severity != SevHigh {
		t.Fatalf("GitHub token not found: %+v", fs)
	}
	if fs[0].Severity != SevHigh {
		t.Fatalf("not sorted by severity: %+v", fs[0])
	}
}

func TestParseTrivySecrets(t *testing.T) {
	raw, err := os.ReadFile("testdata/trivy-secret.json")
	if err != nil {
		t.Fatal(err)
	}
	fs, ver, err := ParseTrivySecrets("kanzlei/belegportal:2.3", raw)
	if err != nil || ver != "0.77.0" || len(fs) != 1 {
		t.Fatalf("parse = %+v %q %v", fs, ver, err)
	}
	f := fs[0]
	if f.Severity != SevCritical || f.Location != "/etc/ssl/private/server.key" || !strings.Contains(f.Detail.Masked, "PRIVATE KEY") ||
		!strings.Contains(f.Detail.Layer, "COPY") || f.Detail.Length == 0 {
		t.Fatalf("finding = %+v", f)
	}
}

func svcJSON(t *testing.T, m map[string]any) map[string]json.RawMessage {
	t.Helper()
	out := map[string]json.RawMessage{}
	for k, v := range m {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out[k] = b
	}
	return out
}

func TestCheckConfig(t *testing.T) {
	compose := "services:\n  server:\n    image: gitea/gitea\n    ports:\n      - \"3000:3000\"\n      - \"127.0.0.1:2222:22\"\n  runner:\n    image: gitea/act_runner:0.2.10\n    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock\n"
	services := svcJSON(t, map[string]any{
		"server": map[string]any{"image": "gitea/gitea", "ports": []any{
			map[string]any{"mode": "ingress", "target": 3000, "published": "3000", "protocol": "tcp"},
			map[string]any{"mode": "ingress", "host_ip": "127.0.0.1", "target": 22, "published": "2222", "protocol": "tcp"}},
			"deploy":      map[string]any{"resources": map[string]any{"limits": map[string]any{"memory": "1073741824", "cpus": 1}}},
			"healthcheck": map[string]any{"test": []string{"CMD", "true"}}, "read_only": true, "user": "1000"},
		"runner": map[string]any{"image": "gitea/act_runner:0.2.10", "privileged": true, "cap_add": []string{"NET_ADMIN", "CHOWN"},
			"volumes":     []any{map[string]any{"type": "bind", "source": "/var/run/docker.sock", "target": "/var/run/docker.sock"}},
			"environment": map[string]any{"API_KEY": "0123456789abcdef", "MODE": "x"}},
	})
	fs := CheckConfig("gitea", services, compose, func(string) ImageInfo { return ImageInfo{Known: true, User: "root"} })
	got := map[string]Finding{}
	for _, f := range fs {
		got[f.Service+"/"+f.RuleID] = f
	}
	for _, want := range []string{"server/port-bind-all", "server/image-latest", "runner/privileged", "runner/docker-socket", "runner/cap-add",
		"runner/env-secret", "runner/run-as-root", "runner/no-limits", "runner/no-healthcheck", "runner/writable-rootfs"} {
		if _, ok := got[want]; !ok {
			t.Errorf("missing %s in %v", want, keys(got))
		}
	}
	for _, unwanted := range []string{"server/no-limits", "server/run-as-root", "server/no-healthcheck", "server/writable-rootfs"} {
		if _, ok := got[unwanted]; ok {
			t.Errorf("unexpected %s", unwanted)
		}
	}
	p := got["server/port-bind-all"]
	if p.Line != 5 || p.Detail.After[0] != `- "127.0.0.1:3000:3000"` {
		t.Errorf("port finding = %+v", p)
	}
	if got["runner/docker-socket"].Line != 10 {
		t.Errorf("socket line = %d", got["runner/docker-socket"].Line)
	}
	if fs[0].Severity != SevCritical {
		t.Errorf("not sorted: %+v", fs[0])
	}
	// Policy: block by default for the socket; an exception for runner takes it out.
	pol := store.ScanPolicy{ConfigActions: map[string]string{RuleCapAdd: store.ScanActionBlock}}
	now := time.Now()
	xs := []store.ScanException{{Module: store.ExceptionConfig, VulnID: RuleDockerSocket, Image: "stack-1", Package: "runner", ExpiresAt: now.Add(time.Hour)},
		{Module: store.ExceptionConfig, VulnID: RulePrivileged, Image: "stack-1", ExpiresAt: now.Add(-time.Hour)},
		{Module: store.ExceptionConfig, VulnID: RuleCapAdd, Image: "other-stack", ExpiresAt: now.Add(time.Hour)}}
	res := Evaluate(fs, store.ExceptionConfig, "stack-1", xs, now, func(f Finding) string { return ConfigAction(pol, f.RuleID) })
	if res.Decision != "block" || res.Excepted != 1 {
		t.Fatalf("evaluate = %s %d", res.Decision, res.Excepted)
	}
	if ConfigAction(pol, RuleCapAdd) != store.ScanActionBlock || ConfigAction(pol, RuleWritableRootfs) != store.ScanActionShow {
		t.Fatal("config actions")
	}
}

func keys(m map[string]Finding) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestGate(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	cancel := now.Add(24 * time.Hour)
	perScan := &store.ModuleOffer{Mode: store.ModuleModePerScan, PriceCents: 40, Booked: true, MonthlyCapCents: 100}
	cases := []struct {
		name string
		in   GateInput
		ok   bool
		want Decision
	}{
		{"no licence", GateInput{Module: Config, Licensed: false}, false, Decision{Reason: ReasonLicence}},
		{"own tenant free", GateInput{Module: Config, Licensed: true, Quota: -1, OwnTenant: true}, true, Decision{Counted: true}},
		{"no access", GateInput{Module: Config, Licensed: true, Quota: -1}, false, Decision{Reason: ReasonNoAccess}},
		{"not booked", GateInput{Module: Config, Licensed: true, Quota: -1, Offer: &store.ModuleOffer{Mode: store.ModuleModeFlat}}, false,
			Decision{Reason: ReasonNotBooked}},
		{"cancelled, still running", GateInput{Module: Config, Licensed: true, Quota: -1, Now: now,
			Offer: &store.ModuleOffer{Mode: store.ModuleModeFlat, Booked: true, CancelAt: &cancel}}, true, Decision{Counted: true}},
		{"per scan billed", GateInput{Module: Config, Licensed: true, Quota: 10, Used: 3, Offer: perScan}, true,
			Decision{Billable: true, PriceCents: 40, Counted: true}},
		{"cap reached manual", GateInput{Module: Config, Licensed: true, Quota: -1, Offer: perScan, MonthBilledCents: 80}, false,
			Decision{Reason: ReasonCapReached}},
		{"cap reached deploy goes on unbilled", GateInput{Module: Config, Source: SourceDeploy, Licensed: true, Quota: -1, Offer: perScan,
			MonthBilledCents: 80}, true, Decision{Counted: true}},
		{"quota empty manual", GateInput{Module: Host, Licensed: true, Quota: 50, Used: 50, OwnTenant: true}, false, Decision{Reason: ReasonQuotaEmpty}},
		{"quota empty deploy overdraft", GateInput{Module: Config, Source: SourceDeploy, Licensed: true, Quota: 50, Used: 52, OwnTenant: true}, true,
			Decision{Counted: true, Overdraft: true}},
		{"overdraft used up", GateInput{Module: Config, Source: SourceDeploy, Licensed: true, Quota: 50, Used: 55, OwnTenant: true}, false,
			Decision{Unchecked: true, Reason: ReasonQuotaEmpty}},
		{"unchecked setting", GateInput{Module: Config, Source: SourceDeploy, Licensed: true, Quota: 50, Used: 50, OwnTenant: true,
			EmptyQuota: EmptyUnchecked}, false, Decision{Unchecked: true, Reason: ReasonQuotaEmpty}},
		{"free recheck", GateInput{Module: Config, Source: SourceAssistant, Licensed: true, Quota: 1, Used: 1, Offer: perScan, FreeRecheck: true}, true,
			Decision{FreeReason: "recheck"}},
	}
	for _, c := range cases {
		c.in.Now = now
		d := Gate(c.in)
		if d.Allowed != c.ok || d.Reason != c.want.Reason || d.Billable != c.want.Billable || d.PriceCents != c.want.PriceCents ||
			d.Counted != c.want.Counted || d.Overdraft != c.want.Overdraft || d.Unchecked != c.want.Unchecked || d.FreeReason != c.want.FreeReason {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
	if OverdraftLimit(50) != 55 || OverdraftLimit(5) != 6 {
		t.Fatal("overdraft limit")
	}
	if QuotaLevel(50, 40) != 80 || QuotaLevel(50, 50) != 100 || QuotaLevel(50, 10) != 0 || QuotaLevel(-1, 10) != 0 {
		t.Fatal("quota level")
	}
	booked := now.AddDate(0, -1, 0)
	o := store.ModuleOffer{Mode: store.ModuleModeFlat, Booked: true, BookedAt: &booked}
	if !FlatDue(o, MonthStart(now)) {
		t.Fatal("flat due")
	}
	end := MonthStart(now)
	o.CancelAt = &end
	if FlatDue(o, MonthStart(now)) {
		t.Fatal("cancelled before the month")
	}
}

func TestHostCheck(t *testing.T) {
	f := &HostFacts{Daemon: DaemonFacts{ServerVersion: "29.1", DockerRootDir: "/var/lib/docker", Driver: "overlay2", LoggingDriver: "json-file",
		SecurityOptions: []string{"name=apparmor", "name=seccomp,profile=builtin"}, LiveRestore: true}}
	out := "S|/etc/docker|1|0|0|755|directory\nS|/etc/docker/daemon.json|1|0|0|666|regular file\nS|/var/run/docker.sock|1|0|998|660|socket\n" +
		"S|/etc/default/docker|0||||\nD|eyJsaXZlLXJlc3RvcmUiOnRydWUsImljYyI6ZmFsc2V9\nA|-w /usr/bin/dockerd -k docker\nM|/\nM|/var/lib/docker\n" +
		"C|/usr/bin/dockerd -H fd:// --containerd=/run/containerd/containerd.sock\nG|docker:x:998:marc\nEND|ok\n"
	if err := ParseCollector(out, f); err != nil {
		t.Fatal(err)
	}
	if f.DaemonJSON["icc"] != false || f.DockerGID != "998" || len(f.Mounts) != 2 {
		t.Fatalf("facts = %+v", f)
	}
	f.Containers = []ContainerFacts{{Name: "web", Image: "nginx", User: "", Privileged: true, Ports: []PortFacts{{HostIP: "0.0.0.0", HostPort: 80}},
		Mounts: []MountFacts{{Source: "/var/run/docker.sock", RW: true}}, NetworkMode: "bridge", Networks: []string{"bridge"}, RestartPolicy: "always"},
		{Name: "app", Image: "app:1", User: "1000", Memory: 1 << 30, PidsLimit: 100, HasHealth: true, SecurityOpt: []string{"no-new-privileges"}}}
	f.Images = []ImageFacts{{Ref: "nginx", Healthcheck: false}, {Ref: "app:1", Healthcheck: true}}
	fs := EvaluateHost(f)
	if len(fs) != HostCheckCount() {
		t.Fatalf("%d results, want %d", len(fs), HostCheckCount())
	}
	res := map[string]Finding{}
	for _, x := range fs {
		res[x.RuleID] = x
	}
	expect := map[string]string{"1.1.1": ResultPass, "1.1.2": ResultWarn, "1.1.3": ResultPass, "1.1.6": ResultFail, "1.1.10": ResultNA,
		"2.2": ResultPass, "2.14": ResultFail, "2.15": ResultPass, "2.16": ResultFail, "3.5": ResultPass, "3.15": ResultPass, "3.16": ResultPass,
		"3.18": ResultFail, "3.19": ResultNA, "5.4": ResultFail, "5.31": ResultFail, "5.13": ResultFail, "5.10": ResultFail, "4.6": ResultWarn,
		"7.1": ResultNA, "2.7": ResultNA}
	for id, want := range expect {
		if res[id].Result != want {
			t.Errorf("%s = %s (%s), want %s", id, res[id].Result, res[id].Detail.Value, want)
		}
	}
	if res["5.4"].Severity != SevCritical || !strings.Contains(res["5.4"].Detail.Value, "web") {
		t.Errorf("5.4 = %+v", res["5.4"])
	}
	if res["2.14"].Detail.After[0] != `"no-new-privileges": true` {
		t.Errorf("2.14 fix = %+v", res["2.14"].Detail)
	}
	s := ScoreHost(fs)
	if s.Total != len(fs) || s.Percent <= 0 || s.Percent >= 100 || s.Fail == 0 {
		t.Errorf("score = %+v", s)
	}
	if !strings.Contains(CollectorScript(), "END|ok") {
		t.Fatal("collector script")
	}
	if err := ParseCollector("S|/x|1|0|0|644|file\n", &HostFacts{}); err == nil {
		t.Fatal("incomplete output accepted")
	}
}

func TestSBOM(t *testing.T) {
	raw, err := os.ReadFile("testdata/trivy-redis.cdx.json")
	if err != nil {
		t.Fatal(err)
	}
	pkgs, tool, err := ParseCycloneDX("redis:7.4", raw)
	if err != nil || !strings.HasPrefix(tool, "trivy") || len(pkgs) < 4 {
		t.Fatalf("parse = %d %q %v", len(pkgs), tool, err)
	}
	var agpl, none *Package
	for i := range pkgs {
		switch pkgs[i].Name {
		case "nextcloud":
			agpl = &pkgs[i]
		case "mystery":
			none = &pkgs[i]
		}
	}
	if agpl == nil || none == nil {
		t.Fatal("packages missing")
	}
	if c, fam := ClassifyLicenses(agpl.Licenses); c != LicenseReview || fam != FamilyReview {
		t.Fatalf("agpl = %s %s", c, fam)
	}
	if c, fam := ClassifyLicenses(none.Licenses); c != LicenseNone || fam != FamilyNone {
		t.Fatalf("none = %s %s", c, fam)
	}
	if c, fam := ClassifyLicenses([]string{"GPL-2.0-or-later"}); c != LicenseOK || fam != FamilyGPL {
		t.Fatal("gpl")
	}
	if c, _ := ClassifyLicenses([]string{"BSL-1.0"}); c != LicenseOK {
		t.Fatal("Boost is free")
	}
	if !strings.Contains(LicenseHint("SSPL-1.0"), "Open-Source") {
		t.Fatal("hint")
	}
	info := DocumentInfo{Name: "nextcloud", Namespace: "https://example.com/spdx/1", Tool: "CON10ER-0.9.0", Created: time.Unix(0, 0), SerialID: "00000000-0000-4000-8000-000000000000"}
	pkgs = append(pkgs, Package{Name: "x", Version: "1", Licenses: []string{"public domain"}, Image: "redis:7.4"})
	b, err := SPDX(info, pkgs)
	if err != nil {
		t.Fatal(err)
	}
	var spdx struct {
		SpdxVersion string `json:"spdxVersion"`
		Packages    []struct {
			SPDXID          string `json:"SPDXID"`
			LicenseDeclared string `json:"licenseDeclared"`
		} `json:"packages"`
		Extracted []map[string]string `json:"hasExtractedLicensingInfos"`
	}
	if err := json.Unmarshal(b, &spdx); err != nil || spdx.SpdxVersion != "SPDX-2.3" || len(spdx.Packages) != len(pkgs)+1 || len(spdx.Extracted) == 0 {
		t.Fatalf("spdx = %s", b)
	}
	b, err = CycloneDX(info, pkgs)
	if err != nil {
		t.Fatal(err)
	}
	var cdx struct {
		SpecVersion string           `json:"specVersion"`
		Components  []map[string]any `json:"components"`
	}
	if err := json.Unmarshal(b, &cdx); err != nil || cdx.SpecVersion != "1.6" || len(cdx.Components) != len(pkgs) {
		t.Fatalf("cyclonedx = %s", b)
	}
}

func TestExports(t *testing.T) {
	fs := ScanStackFiles("gitea", composeWithSecrets, "")
	m := ExportMeta{RunID: "r1", Module: Secrets, Target: "gitea", TargetKind: TargetStack, Host: "kw-01", StartedAt: time.Now(), Generator: "CON10ER test",
		GeneratedAt: time.Now()}
	md := string(ExportMarkdown(m, fs))
	if !strings.Contains(md, "Secret-Scan: gitea") || strings.Contains(md, "Sommer2024") {
		t.Fatalf("markdown:\n%s", md)
	}
	csv := string(ExportCSV(m, fs))
	if !strings.HasPrefix(csv, "severity,rule_id") || strings.Contains(csv, "Sommer2024") {
		t.Fatalf("csv:\n%s", csv)
	}
	sarif, err := ExportSARIF(m, fs)
	if err != nil || !strings.Contains(string(sarif), `"version": "2.1.0"`) || !strings.Contains(string(sarif), "gitea/compose.yaml") {
		t.Fatalf("sarif: %s %v", sarif, err)
	}
	js, err := ExportJSON(m, fs)
	if err != nil || !strings.Contains(string(js), ExportSchemaVersion) {
		t.Fatalf("json: %v", err)
	}
	if n := ExportFilename(Config, "Gitea Stack", time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), "md"); n != "con10er-config-gitea-stack-2026-12-19.md" {
		t.Fatalf("filename %s", n)
	}
}
