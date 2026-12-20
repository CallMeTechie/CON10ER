package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/extscan"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/scanmods"
	"github.com/callmetechie/con10er/internal/store"
)

// fakeScanCluster is an API server with one namespace "shop": a privileged
// Deployment with :latest, no NetworkPolicy, a NodePort Service; the
// ClusterRoleBindings may not be read.
func fakeScanCluster(t *testing.T, token string) *httptest.Server {
	t.Helper()
	empty := `{"kind":"List","apiVersion":"v1","metadata":{},"items":[]}`
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch p := r.URL.Path; {
		case p == "/version":
			_, _ = io.WriteString(w, `{"major":"1","minor":"31","gitVersion":"v1.31.4+k3s1"}`)
		case p == "/api/v1/nodes":
			_, _ = io.WriteString(w, `{"kind":"NodeList","apiVersion":"v1","metadata":{},"items":[{"metadata":{"name":"n1"}},{"metadata":{"name":"n2"}}]}`)
		case p == "/api/v1/namespaces/shop":
			_, _ = io.WriteString(w, `{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"shop"}}`)
		case p == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
			_, _ = io.WriteString(w, `{"kind":"SelfSubjectAccessReview","apiVersion":"authorization.k8s.io/v1","spec":{},"status":{"allowed":true}}`)
		case p == "/apis/apps/v1/namespaces/shop/deployments":
			_, _ = io.WriteString(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","metadata":{},"items":[{"metadata":{"name":"api","namespace":"shop"},
				"spec":{"selector":{"matchLabels":{"app":"api"}},"template":{"spec":{"containers":[{"name":"api","image":"shop/api:latest",
				"securityContext":{"privileged":true}}]}}},"status":{"replicas":2}}]}`)
		case p == "/api/v1/namespaces/shop/services":
			_, _ = io.WriteString(w, `{"kind":"ServiceList","apiVersion":"v1","metadata":{},"items":[{"metadata":{"name":"api","namespace":"shop"},
				"spec":{"type":"NodePort","ports":[{"port":80,"nodePort":30080}]}}]}`)
		case p == "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"clusterrolebindings is forbidden","reason":"Forbidden","code":403}`)
		case strings.HasPrefix(p, "/api/v1/namespaces/shop/"), strings.HasPrefix(p, "/apis/"):
			_, _ = io.WriteString(w, empty)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
		}
	})
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestKubernetesCheck(t *testing.T) {
	lic := testModuleLicence(map[string]int{license.ScanK8s: 1, license.ScanK8sQuota: 2})
	e := newEnvWith(t, func(o *Options) { o.License = LicenseOptions{Limits: lic, NoLoop: true} })
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	srv := fakeScanCluster(t, "tok")
	conn := api.KubernetesConnection{Auth: api.KubernetesConnectionAuthToken, Server: ptr(srv.URL), Ca: ptr(pemCert(srv.Certificate().Raw)),
		Token: ptr("tok"), Namespaces: &[]string{"shop"}}
	var env api.Environment
	if code := admin.do("POST", "/kubernetes-environments", api.CreateKubernetesEnvironmentRequest{Name: "k3s-prod", Connection: conn}, &env); code != 201 {
		t.Fatalf("create: %d", code)
	}
	// Docker modules refuse a cluster, the Kubernetes check a Docker host.
	if code := admin.do("POST", "/scan-modules/config/scans", api.ModuleScanRequest{EnvironmentId: env.Id, StackId: ptr("x")}, nil); code != 400 {
		t.Fatalf("config on a cluster: %d", code)
	}
	if code := admin.do("POST", "/scan-modules/kubernetes/scans", api.ModuleScanRequest{EnvironmentId: e.envID}, nil); code != 400 {
		t.Fatalf("kubernetes on a docker host: %d", code)
	}
	if code := viewer.do("POST", "/scan-modules/kubernetes/scans", api.ModuleScanRequest{EnvironmentId: env.Id}, nil); code != 403 {
		t.Fatalf("viewer starts: %d", code)
	}
	run := func() {
		t.Helper()
		var j api.Job
		if code := admin.do("POST", "/scan-modules/kubernetes/scans", api.ModuleScanRequest{EnvironmentId: env.Id}, &j); code != 202 {
			t.Fatalf("start: %d", code)
		}
		if d := admin.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
			t.Fatalf("job: %+v", d)
		}
	}
	run()
	var page api.ModuleFindingPage
	if code := viewer.do("GET", "/scan-modules/kubernetes/findings?environmentId="+env.Id, nil, &page); code != 200 || len(page.Runs) != 1 {
		t.Fatalf("findings: %d %+v", code, page)
	}
	r := page.Runs[0]
	if r.TargetKind != "cluster" || r.Cluster == nil || deref(r.Cluster.Version) != "v1.31.4+k3s1" || deref(r.Cluster.Nodes) != 2 ||
		r.Notes == nil || !strings.Contains(strings.Join(*r.Notes, " "), "ClusterRoleBindings") {
		t.Fatalf("run: %+v cluster %+v notes %v", r, r.Cluster, r.Notes)
	}
	rules := map[string]api.ModuleFinding{}
	for _, f := range page.Items {
		rules[f.RuleId] = f
	}
	for _, id := range []string{scanmods.K8sPrivileged, scanmods.K8sNetpolMissing, scanmods.K8sServiceExposed, scanmods.K8sImageLatest} {
		if _, ok := rules[id]; !ok {
			t.Errorf("missing %s", id)
		}
	}
	np := rules[scanmods.K8sNetpolMissing]
	if np.Detail.Manifest == nil || !strings.Contains(*np.Detail.Manifest, "kind: NetworkPolicy") || np.Detail.Object == nil ||
		np.Detail.Object.Kind != "Namespace" || deref(np.Detail.Affected) != 2 {
		t.Fatalf("netpol finding: %+v", np.Detail)
	}
	// An exception of the cluster hides a finding.
	priv := rules[scanmods.K8sPrivileged]
	if code := admin.do("POST", "/scan-exceptions", api.ScanExceptionInput{Module: ptr(api.ScanExceptionInputModule("kubernetes")), VulnId: priv.RuleId,
		Image: env.Id, Package: priv.Service, Reason: "node-exporter braucht das", ExpiresAt: time.Now().Add(24 * time.Hour)}, nil); code != 201 {
		t.Fatalf("exception: %d", code)
	}
	page = api.ModuleFindingPage{}
	viewer.do("GET", "/scan-modules/kubernetes/findings?environmentId="+env.Id, nil, &page)
	if page.Excepted != 1 || slices.ContainsFunc(page.Items, func(f api.ModuleFinding) bool { return f.RuleId == scanmods.K8sPrivileged }) {
		t.Fatalf("exception not applied: %+v", page.Excepted)
	}
	// The assistant gets the manifest of the fix.
	fix, err := e.h.k8sFixSuggestion(e.adminCtx(), np.RunId, np.Seq)
	if err != nil || fix["manifest"] == nil || !strings.Contains(fix["howToApply"].(string), "k8s_apply_manifest") {
		t.Fatalf("fix: %v %v", fix, err)
	}
	// After every apply: setting, then an apply starts a check (source deploy).
	var set api.KubernetesCheckSettings
	if code := viewer.do("PUT", "/scan-modules/kubernetes/settings", api.KubernetesCheckSettings{EnvironmentId: env.Id, AfterApply: true}, nil); code != 403 {
		t.Fatalf("viewer changes settings: %d", code)
	}
	if code := admin.do("PUT", "/scan-modules/kubernetes/settings", api.KubernetesCheckSettings{EnvironmentId: env.Id, AfterApply: true}, &set); code != 200 ||
		!set.AfterApply {
		t.Fatalf("settings: %d %+v", code, set)
	}
	envRec, _ := e.db.GetEnvironment(context.Background(), env.Id)
	e.h.k8sCheckAfterApply(e.adminCtx(), envRec)
	deadline := time.Now().Add(20 * time.Second)
	for {
		runs, _, _ := e.db.ListModuleRuns(context.Background(), store.ModuleRunFilter{Module: scanmods.Kubernetes, Limit: 10})
		if len(runs) == 2 && runs[0].Source == scanmods.SourceDeploy && runs[0].Status == store.ScanSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no check after apply: %+v", runs)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// The quota (2) is used up: a manual check is refused.
	if code := admin.do("POST", "/scan-modules/kubernetes/scans", api.ModuleScanRequest{EnvironmentId: env.Id}, nil); code != 409 {
		t.Fatalf("quota empty: %d", code)
	}
	var rl []api.KubernetesRule
	if code := viewer.do("GET", "/scan-modules/kubernetes/rules", nil, &rl); code != 200 || len(rl) != len(scanmods.K8sRules) {
		t.Fatalf("rules: %d %d", code, len(rl))
	}
}

// adminCtx is a context of the user admin (as in a request).
func (e *env) adminCtx() context.Context {
	e.t.Helper()
	u, err := e.db.GetUserByUsername(context.Background(), "admin")
	if err != nil {
		e.t.Fatal(err)
	}
	g, err := e.auth.Grants(context.Background(), u, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return store.WithTenant(context.WithValue(context.Background(), ctxPrincipal, &principal{User: u, Grants: g}), store.DefaultTenantID)
}

// fakeTXT answers TXT lookups from a map.
type fakeTXT map[string][]string

func (f fakeTXT) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := f[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

// localSite serves HTTPS for every name (self-signed): the local checker
// maps every domain to it, so nothing leaves the test.
func localSite(t *testing.T) *extscan.Checker {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return &extscan.Checker{Timeout: time.Second,
		Resolve: func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil },
		Dial: func(ctx context.Context, n, addr string) (net.Conn, error) {
			if _, port, _ := net.SplitHostPort(addr); port == "443" {
				var d net.Dialer
				return d.DialContext(ctx, n, srv.Listener.Addr().String())
			}
			return nil, errors.New("closed")
		}}
}

func TestExternalScan(t *testing.T) {
	lic := testModuleLicence(map[string]int{license.ScanExternal: 1, license.ScanExternalQuota: 3})
	var remoteCalls atomic.Int32
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remoteCalls.Add(1)
		var req extscan.Request
		_ = json.NewDecoder(r.Body).Decode(&req)
		res := extscan.Response{SchemaVersion: extscan.SchemaVersion, Scanner: extscan.Scanner{Mode: "remote", Location: "Frankfurt"}}
		for _, d := range req.Domains {
			res.Results = append(res.Results, extscan.Report{Domain: d, Grade: "C", Certificate: &extscan.CertInfo{DaysLeft: 9, HostnameMatch: true,
				ChainValid: true}, Findings: []extscan.Finding{{ID: "ext-cert-expiring", Severity: "high", Title: "Zertifikat läuft in 9 Tagen ab"}}})
		}
		_ = json.NewEncoder(w).Encode(res)
	}))
	defer vendor.Close()
	resolver := fakeTXT{}
	e := newEnvWith(t, func(o *Options) {
		o.License = LicenseOptions{Limits: lic, NoLoop: true}
		o.ExternalScan = ExternalScanOptions{Endpoint: vendor.URL, Resolver: resolver, NoLoop: true}
		o.VendorSupport.License = func(context.Context) (VendorLicense, error) {
			return VendorLicense{Key: "CNPR-TEST", Installation: "inst"}, nil
		}
	})
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	ctx := context.Background()
	// A managed domain: a proxy host of the default tenant.
	if err := e.db.CreateProxyRoute(ctx, store.ProxyRoute{ID: "r1", EnvironmentID: e.envID, Kind: "http", Hostname: "shop.example.de", EntryPort: 443,
		TargetKind: "url", TLSMode: "acme", Options: "{}", Enabled: true, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var st api.ExternalScanStatus
	if code := viewer.do("GET", "/external-scan", nil, &st); code != 200 || st.Runner != "remote" || st.VerifyToken == "" || st.CanRun ||
		len(st.Domains) != 1 || st.Domains[0].Origin != "managed" {
		t.Fatalf("status: %d %+v", code, st)
	}
	// A foreign domain waits for its TXT record and cannot be checked.
	var d api.ExternalDomain
	if code := admin.do("POST", "/external-scan/domains", api.ExternalDomainRequest{Domain: "Status.Example.org"}, &d); code != 200 ||
		d.Origin != "pending" || deref(d.VerifyRecord) != "_con10er-verify.status.example.org" {
		t.Fatalf("add: %d %+v", code, d)
	}
	if code := admin.do("POST", "/external-scan/scans", api.ExternalScanRequest{Domains: []string{"status.example.org"}}, nil); code != 409 {
		t.Fatalf("unverified scan: %d", code)
	}
	if code := admin.do("POST", "/external-scan/scans", api.ExternalScanRequest{Domains: []string{"evil.example.net"}}, nil); code != 409 {
		t.Fatalf("foreign scan: %d", code)
	}
	if code := admin.do("POST", "/external-scan/domains/status.example.org/verification", nil, nil); code != 409 {
		t.Fatalf("verify without record: %d", code)
	}
	resolver["_con10er-verify.example.org"] = []string{"con10er-verify=" + st.VerifyToken}
	if code := admin.do("POST", "/external-scan/domains/status.example.org/verification", nil, &d); code != 200 || d.Origin != "verified" ||
		deref(d.VerifiedName) != "example.org" {
		t.Fatalf("verify: %d %+v", code, d)
	}
	// Remote runner: both domains in one request, one scan each.
	var runs []api.ExternalRun
	if code := admin.do("POST", "/external-scan/scans", api.ExternalScanRequest{Domains: []string{"shop.example.de", "status.example.org"}},
		&runs); code != 202 || len(runs) != 2 || runs[0].Status != "running" {
		t.Fatalf("start: %d %+v", code, runs)
	}
	waitExt := func(n int) []store.ExternalRun {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			list, _ := e.db.ListExternalRuns(ctx, store.ExternalRunFilter{TenantID: store.DefaultTenantID})
			done := 0
			for _, r := range list {
				if r.Status != "running" {
					done++
				}
			}
			if done >= n {
				return list
			}
			if time.Now().After(deadline) {
				t.Fatalf("runs not finished: %+v", list)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	list := waitExt(2)
	if remoteCalls.Load() != 1 || list[0].Grade != "C" || list[0].Location != "Frankfurt" || list[0].DaysLeft == nil || *list[0].DaysLeft != 9 {
		t.Fatalf("runs: %d %+v", remoteCalls.Load(), list)
	}
	used, _ := e.db.CountModuleUsage(ctx, store.ModuleUsageFilter{Module: scanmods.External, CountedOnly: true})
	if used != 2 {
		t.Fatalf("usage = %d", used)
	}
	var detail api.ExternalRunDetail
	if code := viewer.do("GET", "/external-scan/runs/"+list[0].ID, nil, &detail); code != 200 || detail.Report == nil ||
		detail.Report.Certificate == nil || detail.Report.Certificate.DaysLeft != 9 {
		t.Fatalf("detail: %d %+v", code, detail)
	}
	// Local runner: the operator switches; the checks run from this server.
	if code := admin.do("PUT", "/scan-modules/admin/settings", api.ScanModuleSettingsUpdate{ExternalRunner: ptr(api.ScanModuleSettingsUpdateExternalRunner("local"))},
		nil); code != 200 {
		t.Fatalf("runner: %d", code)
	}
	e.h.opts.ExternalScan.Checker = localSite(t)
	if code := admin.do("POST", "/external-scan/scans", api.ExternalScanRequest{Domains: []string{"shop.example.de"}}, &runs); code != 202 ||
		runs[0].Mode != "local" {
		t.Fatalf("local start: %d %+v", code, runs)
	}
	list = waitExt(3)
	if list[0].Mode != "local" || list[0].Status != "succeeded" || list[0].Grade != "F" || remoteCalls.Load() != 1 {
		t.Fatalf("local run: %+v", list[0])
	}
	// The quota (3) is used up.
	if code := admin.do("POST", "/external-scan/scans", api.ExternalScanRequest{Domains: []string{"shop.example.de"}}, nil); code != 409 {
		t.Fatalf("quota empty: %d", code)
	}
	st = api.ExternalScanStatus{}
	viewer.do("GET", "/external-scan", nil, &st)
	i := slices.IndexFunc(st.Domains, func(d api.ExternalDomain) bool { return d.Domain == "shop.example.de" })
	if i < 0 || st.Domains[i].Last == nil || deref((*api.ExternalRun)(st.Domains[i].Last).Grade) != "F" || deref(st.Domains[i].PreviousGrade) != "C" {
		t.Fatalf("domains: %+v", st.Domains)
	}
	// Weekly: due when the last check is a week old.
	if code := admin.do("PUT", "/external-scan/domains/shop.example.de", api.ExternalDomainSettings{Weekly: true}, &d); code != 200 || !d.Weekly {
		t.Fatalf("weekly: %d %+v", code, d)
	}
	lic.fixed[license.ScanExternalQuota] = 10
	e.h.externalWeeklyTick(e.adminCtx(), time.Now().UTC())
	time.Sleep(100 * time.Millisecond)
	if l, _ := e.db.ListExternalRuns(ctx, store.ExternalRunFilter{TenantID: store.DefaultTenantID}); len(l) != 3 {
		t.Fatalf("weekly ran too early: %d", len(l))
	}
	e.h.externalWeeklyTick(e.adminCtx(), time.Now().UTC().Add(8*24*time.Hour))
	list = waitExt(4)
	if list[0].Source != scanmods.SourceSchedule || list[0].Domain != "shop.example.de" {
		t.Fatalf("weekly run: %+v", list[0])
	}
	if code := admin.do("DELETE", "/external-scan/domains/status.example.org", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}
