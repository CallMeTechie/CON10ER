package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/labels"
	"github.com/callmetechie/con10er/internal/store"
)

func TestHostLabels(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer-labels", auth.RoleViewer)

	var env api.Environment
	body := map[string]any{"location": "  Falkenstein ", "labels": []string{"env=prod", "team=shop", "ssd", "SSD"}}
	if code := admin.do("PATCH", "/environments/"+e.envID, body, &env); code != 200 {
		t.Fatalf("patch: %d", code)
	}
	if deref(env.Location) != "Falkenstein" || env.Labels == nil || !slices.Equal(*env.Labels, []string{"env=prod", "team=shop", "ssd"}) {
		t.Fatalf("labels %v %v", env.Location, env.Labels)
	}
	if code := admin.do("PATCH", "/environments/"+e.envID, map[string]any{"labels": []string{"bad label"}}, nil); code != 400 {
		t.Fatalf("invalid label: %d", code)
	}
	if code := viewer.do("PATCH", "/environments/"+e.envID, map[string]any{"location": "x"}, nil); code != 403 {
		t.Fatalf("viewer patch: %d", code)
	}
	var sum api.HostLabelSummary
	if code := viewer.do("GET", "/host-labels", nil, &sum); code != 200 {
		t.Fatalf("summary: %d", code)
	}
	if len(sum.Locations) != 1 || sum.Locations[0].Value != "Falkenstein" || sum.Locations[0].Count != 1 || len(sum.Labels) != 3 {
		t.Fatalf("summary %+v", sum)
	}
	ids, err := e.h.EnvironmentsMatching(context.Background(), mustSel(t, "env=prod"))
	if err != nil || !slices.Equal(ids, []string{e.envID}) {
		t.Fatalf("matching %v %v", ids, err)
	}
	ids, _ = e.h.EnvironmentsMatching(context.Background(), mustSel(t, "env=lab"))
	if len(ids) != 0 {
		t.Fatalf("env=lab matched %v", ids)
	}
	events, _ := e.db.ListAudit(context.Background(), store.AuditFilter{ActionPrefix: "environment.labels"})
	if len(events) != 1 {
		t.Fatalf("audit events %d", len(events))
	}
}

func TestScanPoliciesAndExceptions(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	operator := e.userWithRole(admin, "op-policy", auth.RoleOperator)

	var list []api.ScanPolicy
	if code := operator.do("GET", "/scan-policies", nil, &list); code != 200 || len(list) != 1 || list[0].Scope != api.ScanPolicyScopeDefault {
		t.Fatalf("list: %d %+v", code, list)
	}
	in := api.ScanPolicyInput{Scope: ptr(api.ScanPolicyScopeLabel), Label: &[]string{"env=prod"}, CriticalFixed: "block",
		CriticalUnfixed: "warn", HighFixed: "warn", HighThreshold: ptr(5)}
	if code := operator.do("POST", "/scan-policies", in, nil); code != 403 {
		t.Fatalf("operator create: %d", code)
	}
	var pol api.ScanPolicy
	if code := admin.do("POST", "/scan-policies", in, &pol); code != 201 || pol.HighThreshold != 5 || pol.Label[0] != "env=prod" {
		t.Fatalf("create: %d %+v", code, pol)
	}
	if code := admin.do("POST", "/scan-policies", in, nil); code != 409 {
		t.Fatalf("duplicate: %d", code)
	}
	in.CriticalFixed = "nonsense"
	if code := admin.do("PUT", "/scan-policies/"+pol.Id, in, nil); code != 400 {
		t.Fatalf("invalid action: %d", code)
	}
	if code := admin.do("DELETE", "/scan-policies/default", nil, nil); code != 409 {
		t.Fatalf("delete default: %d", code)
	}
	if code := admin.do("DELETE", "/scan-policies/"+pol.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}

	xin := api.ScanExceptionInput{VulnId: "cve-2024-1", Image: "nginx:1.27", Reason: "nicht erreichbar", ExpiresAt: time.Now().Add(48 * time.Hour)}
	var x api.ScanException
	if code := admin.do("POST", "/scan-exceptions", xin, &x); code != 201 || x.VulnId != "CVE-2024-1" || x.Expired {
		t.Fatalf("exception: %d %+v", code, x)
	}
	xin.Reason = ""
	if code := admin.do("POST", "/scan-exceptions", xin, nil); code != 400 {
		t.Fatalf("no reason: %d", code)
	}
	xin.Reason, xin.ExpiresAt = "x", time.Now().Add(-time.Hour)
	if code := admin.do("POST", "/scan-exceptions", xin, nil); code != 400 {
		t.Fatalf("past expiry: %d", code)
	}
	var xs []api.ScanException
	if code := operator.do("GET", "/scan-exceptions", nil, &xs); code != 200 || len(xs) != 1 {
		t.Fatalf("list exceptions: %d %d", code, len(xs))
	}
}

func TestDeployBlockedByScanPolicy(t *testing.T) {
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	dockerClient(t)
	e := newEnv(t)
	admin := e.admin()
	deployer := e.userWithRole(admin, "deployer-policy", auth.RoleDeployer)
	ctx := context.Background()
	name := "c10testpolicy"
	compose := "services:\n  app:\n    image: busybox:1.37\n    command: [\"sleep\", \"300\"]\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: name, Compose: compose}, &st); code != 201 {
		t.Fatalf("create stack: %d", code)
	}
	t.Cleanup(func() { admin.do("DELETE", "/stacks/"+*st.Id+"?down=true", nil, nil) })

	// A fresh scan result with a critical finding that has a fix.
	now := time.Now().UTC()
	run := store.ScanRun{ID: "scan-1", EnvironmentID: e.envID, ImageRef: "busybox:1.37", Scanner: "grype", Status: store.ScanRunning, StartedAt: now}
	if err := e.db.CreateScanRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	run.Status, run.FinishedAt, run.Total, run.Critical = store.ScanSucceeded, &now, 1, 1
	if err := e.db.FinishScanRun(ctx, run, []store.Vulnerability{{VulnID: "CVE-2025-1", PkgName: "busybox", InstalledVersion: "1.37.0",
		FixedVersion: "1.37.1", Severity: "Critical", SeverityRank: 5}}); err != nil {
		t.Fatal(err)
	}
	in := api.ScanPolicyInput{Scope: ptr(api.ScanPolicyScopeStack), StackId: st.Id, CriticalFixed: "block", CriticalUnfixed: "warn",
		HighFixed: "warn"}
	if code := admin.do("POST", "/scan-policies", in, nil); code != 201 {
		t.Fatalf("policy: %d", code)
	}

	var chk api.ScanCheck
	if code := deployer.do("POST", "/stacks/"+*st.Id+"/scan-check", map[string]any{}, &chk); code != 200 {
		t.Fatalf("check: %d", code)
	}
	if chk.Decision != api.ScanCheckDecisionBlock || len(chk.Items) != 1 || chk.Items[0].VulnId != "CVE-2025-1" || chk.CanOverride ||
		chk.Policy.Scope != api.ScanPolicyScopeStack || len(chk.Images) != 1 || chk.Images[0].State != api.ScanCheckImageStateFresh {
		t.Fatalf("check %+v", chk)
	}
	var apiErr api.Error
	if code := deployer.do("POST", "/stacks/"+*st.Id+"/deploy", api.DeployRequest{}, &apiErr); code != 409 || apiErr.Code != "scan_policy_blocked" {
		t.Fatalf("deploy: %d %+v", code, apiErr)
	}
	if code := deployer.do("POST", "/stacks/"+*st.Id+"/deploy", api.DeployRequest{OverrideReason: ptr("Hotfix")}, nil); code != 403 {
		t.Fatalf("deployer override: %d", code)
	}
	var op api.StackOperation
	if code := admin.do("POST", "/stacks/"+*st.Id+"/deploy", api.DeployRequest{OverrideReason: ptr("Hotfix, Update folgt")}, &op); code != 202 {
		t.Fatalf("admin override: %d", code)
	}
	if o := waitOp(t, admin, *st.Id, op); o.Status != api.StackOperationStatusSucceeded {
		t.Fatalf("op %s", o.Status)
	}
	events, _ := e.db.ListAudit(ctx, store.AuditFilter{ActionPrefix: "scan.policy."})
	var outcomes []string
	for _, ev := range events {
		outcomes = append(outcomes, ev.Action+":"+ev.Outcome)
	}
	for _, want := range []string{"scan.policy.block:failure", "scan.policy.override:denied", "scan.policy.override:success"} {
		if !slices.Contains(outcomes, want) {
			t.Fatalf("audit %v misses %s", outcomes, want)
		}
	}

	// An exception lets the deployer deploy again.
	x := api.ScanExceptionInput{VulnId: "CVE-2025-1", Image: "busybox", Reason: "Shell nicht erreichbar", ExpiresAt: now.Add(24 * time.Hour)}
	if code := admin.do("POST", "/scan-exceptions", x, nil); code != 201 {
		t.Fatalf("exception: %d", code)
	}
	if code := deployer.do("POST", "/stacks/"+*st.Id+"/deploy", api.DeployRequest{}, &op); code != 202 {
		t.Fatalf("deploy with exception: %d", code)
	}
	waitOp(t, admin, *st.Id, op)
}

func TestRegistryCredentials(t *testing.T) {
	reg := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "robot" || p != "s3cret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="r"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer reg.Close()
	e := newEnvWith(t, func(o *Options) { o.RegistryClient = reg.Client() })
	admin := e.admin()
	operator := e.userWithRole(admin, "op-reg", auth.RoleOperator)
	host := strings.TrimPrefix(reg.URL, "https://")

	in := api.RegistryCredentialInput{Host: "https://" + host + "/", Username: "robot", Password: ptr("s3cret"), Label: &[]string{"env=lab"}}
	if code := operator.do("POST", "/registry-credentials", in, nil); code != 403 {
		t.Fatalf("operator: %d", code)
	}
	var c api.RegistryCredential
	if code := admin.do("POST", "/registry-credentials", in, &c); code != 201 || c.Host != host || !c.HasPassword || c.Label[0] != "env=lab" {
		t.Fatalf("create: %d %+v", code, c)
	}
	var res api.RegistryTestResult
	if code := admin.do("POST", "/registry-credentials/test", api.RegistryTestRequest{CredentialId: &c.Id}, &res); code != 200 || !res.Ok {
		t.Fatalf("test: %d %+v", code, res)
	}
	if code := admin.do("POST", "/registry-credentials/test", api.RegistryTestRequest{CredentialId: &c.Id, Password: ptr("wrong")}, &res); code != 200 ||
		res.Ok || !strings.Contains(res.Message, "401") {
		t.Fatalf("test wrong: %d %+v", code, res)
	}
	// An empty password keeps the stored one.
	in.Password = nil
	if code := admin.do("PUT", "/registry-credentials/"+c.Id, in, &c); code != 200 || !c.HasPassword {
		t.Fatalf("update: %d", code)
	}
	var list []api.RegistryCredential
	if code := admin.do("GET", "/registry-credentials", nil, &list); code != 200 || len(list) != 1 || list[0].LastTestOk ||
		list[0].LastTestMessage == nil {
		t.Fatalf("list: %d %+v", code, list)
	}

	// Pull credentials only for hosts with matching labels.
	ctx := context.Background()
	if cfg := e.h.dockerConfigFor(ctx, e.envID, []string{host + "/p/app:1"}); cfg != nil {
		t.Fatalf("config without matching label: %s", cfg)
	}
	if code := admin.do("PATCH", "/environments/"+e.envID, map[string]any{"labels": []string{"env=lab"}}, nil); code != 200 {
		t.Fatalf("labels: %d", code)
	}
	cfg := e.h.dockerConfigFor(ctx, e.envID, []string{host + "/p/app:1"})
	if !strings.Contains(string(cfg), `"auths"`) || !strings.Contains(string(cfg), host) {
		t.Fatalf("config: %s", cfg)
	}
	if env := e.h.scannerEnvFor(ctx, e.envID, "trivy", host+"/p/app:1"); !slices.Contains(env, "TRIVY_PASSWORD=s3cret") {
		t.Fatalf("scanner env %v", env)
	}
	if code := admin.do("DELETE", "/registry-credentials/"+c.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}

func mustSel(t *testing.T, terms ...string) labels.Selector {
	t.Helper()
	s, err := labels.ParseSelector(terms)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
