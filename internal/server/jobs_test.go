package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/scan"
)

// waitJob polls a job until it has finished.
func (c *cl) waitJob(id string) api.JobDetail {
	c.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		var d api.JobDetail
		if code := c.do("GET", "/jobs/"+id, nil, &d); code != 200 {
			c.t.Fatalf("get job %s: %d", id, code)
		}
		switch d.Job.Status {
		case api.JobStatusSucceeded, api.JobStatusFailed, api.JobStatusCancelled:
			return d
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("job %s did not finish: %+v", id, d.Job)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitAudit polls the audit log until an event matches. Jobs and schedules
// write their audit event after the job's new state is visible.
func (c *cl) waitAudit(match func(api.AuditEvent) bool) bool {
	c.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var page api.AuditPage
		if code := c.do("GET", "/audit?limit=500", nil, &page); code != 200 {
			c.t.Fatalf("audit: %d", code)
		}
		if slices.ContainsFunc(page.Items, match) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (c *cl) createJob(typ, envID string, target map[string]any) (api.Job, int) {
	c.t.Helper()
	var j api.Job
	req := api.CreateJobRequest{Type: typ, EnvironmentId: envID}
	if target != nil {
		req.Target = &target
	}
	code := c.do("POST", "/jobs", req, &j)
	return j, code
}

func TestJobAPIPermissions(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	operator := e.userWithRole(admin, "otto", auth.RoleOperator)

	var types []api.JobTypeInfo
	if code := viewer.do("GET", "/job-types", nil, &types); code != 200 {
		t.Fatalf("job types: %d", code)
	}
	names := []string{}
	for _, ty := range types {
		names = append(names, ty.Name)
	}
	for _, want := range []string{"scan", "image_update_check", "system_prune", "git_sync", "stack_update", "container_exec"} {
		if !slices.Contains(names, want) {
			t.Fatalf("job type %s missing: %v", want, names)
		}
	}

	if code := viewer.do("GET", "/jobs", nil, nil); code != 200 {
		t.Fatalf("viewer lists jobs: %d", code)
	}
	if _, code := viewer.createJob("container_exec", e.envID, map[string]any{"container": "x", "cmd": []string{"true"}}); code != 403 {
		t.Fatalf("viewer creates job: %d", code)
	}
	// job:manage alone does not allow running commands in containers.
	e.newRole(admin, "jobber", "job:read", "job:manage")
	jobber := e.userWithRole(admin, "jody", "jobber")
	if _, code := jobber.createJob("container_exec", e.envID, map[string]any{"container": "x", "cmd": []string{"true"}}); code != 403 {
		t.Fatalf("exec job without container:exec: %d", code)
	}
	opJob, code := operator.createJob("container_exec", e.envID, map[string]any{"container": "x", "cmd": []string{"true"}})
	if code != 202 {
		t.Fatalf("operator exec job: %d", code)
	}
	if _, code := admin.createJob("nope", e.envID, nil); code != 400 {
		t.Fatalf("unknown type: %d", code)
	}
	if _, code := admin.createJob("container_exec", e.envID, map[string]any{"container": "x", "cmd": []string{}}); code != 400 {
		t.Fatalf("empty cmd: %d", code)
	}
	if _, code := admin.createJob("container_exec", e.envID, map[string]any{"container": "x", "cmd": []string{"true"}, "env": []string{"A=1"}}); code != 400 {
		t.Fatalf("unknown target field: %d", code)
	}
	if _, code := admin.createJob("system_prune", e.envID, map[string]any{}); code != 400 {
		t.Fatalf("prune without selection: %d", code)
	}
	if _, code := admin.createJob("scan", "no-such-env", map[string]any{"image": "busybox:1.37"}); code != 404 && code != 403 {
		t.Fatalf("unknown env: %d", code)
	}

	// A job against a missing container fails permanently after one attempt.
	j, code := admin.createJob("container_exec", e.envID, map[string]any{"container": "c10-m6-does-not-exist", "cmd": []string{"true"}})
	if code != 202 || j.Status != api.JobStatusQueued || j.CreatedBy != "admin" {
		t.Fatalf("create: %d %+v", code, j)
	}
	admin.waitJob(opJob.Id)
	d := admin.waitJob(j.Id)
	if d.Job.Status != api.JobStatusFailed || d.Job.Attempts != 1 || !strings.Contains(deref(d.Job.Error), "nicht gefunden") || len(d.Runs) != 1 {
		t.Fatalf("failed job: %+v", d)
	}
	var page api.JobPage
	if code := viewer.do("GET", "/jobs?type=container_exec&status=failed", nil, &page); code != 200 || len(page.Items) != 2 {
		t.Fatalf("filtered list: %d %+v", code, page)
	}
	if code := admin.do("POST", "/jobs/"+j.Id+"/cancel", nil, nil); code != 409 {
		t.Fatalf("cancel finished job: %d", code)
	}
	if code := admin.do("GET", "/jobs/nope", nil, nil); code != 404 {
		t.Fatalf("missing job: %d", code)
	}

	// Audit has the creation and the failure.
	if !admin.waitAudit(func(a api.AuditEvent) bool { return a.Action == "job.create" }) {
		t.Fatal("job.create not audited")
	}
	if !admin.waitAudit(func(a api.AuditEvent) bool { return a.Action == "job.finish" && a.Outcome == "failure" }) {
		t.Fatal("failed job.finish not audited")
	}
}

func TestCronPreview(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	var p api.CronPreview
	if code := admin.do("GET", "/cron-preview?cron="+url.QueryEscape("30 2 * * 1-5")+"&timezone=Europe/Berlin&count=3&lang=en", nil, &p); code != 200 {
		t.Fatalf("preview: %d", code)
	}
	if !p.Valid || len(p.Next) != 3 || p.Description == nil || !strings.Contains(strings.ToLower(*p.Description), "monday") {
		t.Fatalf("preview: %+v", p)
	}
	if code := admin.do("GET", "/cron-preview?cron="+url.QueryEscape("30 2 * * 1-5"), nil, &p); code != 200 || p.Description == nil ||
		!strings.Contains(*p.Description, "02:30") || strings.Contains(strings.ToLower(*p.Description), "monday") {
		t.Fatalf("preview de: %+v", p)
	}
	if code := admin.do("GET", "/cron-preview?cron=nonsense", nil, &p); code != 200 || p.Valid || p.Error == nil {
		t.Fatalf("invalid: %d %+v", code, p)
	}
}

// fakeScanEngine answers scans with a recorded grype report.
type fakeScanEngine struct {
	mu     sync.Mutex
	report []byte
	err    error
	images []string
}

func (f *fakeScanEngine) EnsureImage(context.Context, string) error { return nil }
func (f *fakeScanEngine) EnsureVolume(context.Context, string, map[string]string) error {
	return nil
}
func (f *fakeScanEngine) ImageDigest(context.Context, string) (string, error) { return "", nil }
func (f *fakeScanEngine) Run(_ context.Context, spec scan.ContainerSpec) (scan.RunResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.images = append(f.images, spec.Image)
	if f.err != nil {
		return scan.RunResult{}, f.err
	}
	return scan.RunResult{Stdout: f.report}, nil
}

func TestScanJob(t *testing.T) {
	dc := dockerClient(t)
	if _, err := dc.ImageInspect(context.Background(), "busybox:1.37"); err != nil {
		t.Skip("image busybox:1.37 not present")
	}
	report, err := os.ReadFile("../scan/testdata/grype.json")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeScanEngine{report: report}
	e := newEnvWith(t, func(o *Options) {
		o.ScanEngine = func(*client.Client) scan.Engine { return fake }
		o.ScanGrypeImage = "example.invalid/grype:test"
	})
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	operator := e.userWithRole(admin, "otto", auth.RoleOperator)

	if code := viewer.do("POST", "/environments/"+e.envID+"/scans", api.StartScanRequest{Image: "busybox:1.37"}, nil); code != 403 {
		t.Fatalf("viewer scans: %d", code)
	}
	if code := operator.do("POST", "/environments/"+e.envID+"/scans", api.StartScanRequest{Image: "not a ref!"}, nil); code != 400 {
		t.Fatalf("invalid ref: %d", code)
	}
	var j api.Job
	if code := operator.do("POST", "/environments/"+e.envID+"/scans", api.StartScanRequest{Image: "busybox:1.37"}, &j); code != 202 || j.Type != "scan" {
		t.Fatalf("start scan: %d %+v", code, j)
	}
	if d := operator.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("scan job: %+v", d)
	}
	if len(fake.images) != 1 || fake.images[0] != "example.invalid/grype:test" {
		t.Fatalf("scanner image: %v", fake.images)
	}
	var page api.ScanPage
	if code := viewer.do("GET", "/scans?environmentId="+e.envID, nil, &page); code != 200 || page.Total != 1 {
		t.Fatalf("list scans: %d %+v", code, page)
	}
	run := page.Items[0]
	if run.Status != api.ScanRunStatusSucceeded || run.Image != "busybox:1.37" || run.Scanner != api.ScanRunScannerGrype || run.Summary.Total == 0 ||
		deref(run.JobId) != j.Id || deref(run.ImageId) == "" {
		t.Fatalf("run: %+v", run)
	}
	var detail api.ScanDetail
	if code := viewer.do("GET", "/scans/"+run.Id+"?limit=1", nil, &detail); code != 200 || len(detail.Findings) != 1 || detail.FindingsTotal != run.Summary.Total {
		t.Fatalf("detail: %d %d/%d", code, len(detail.Findings), detail.FindingsTotal)
	}
	if code := viewer.do("GET", "/scans/"+run.Id+"?severity=critical", nil, &detail); code != 200 {
		t.Fatalf("severity filter: %d", code)
	}
	for _, f := range detail.Findings {
		if f.Severity != api.VulnerabilitySeverityCritical {
			t.Fatalf("severity filter returned %s", f.Severity)
		}
	}
	if code := viewer.do("GET", "/scans/"+run.Id+"?fixable=true", nil, &detail); code != 200 || detail.FindingsTotal != run.Summary.Fixable {
		t.Fatalf("fixable: %d vs %d", detail.FindingsTotal, run.Summary.Fixable)
	}
	var latest []api.ScanRun
	if code := viewer.do("GET", "/environments/"+e.envID+"/scans/latest", nil, &latest); code != 200 || len(latest) != 1 || latest[0].Id != run.Id {
		t.Fatalf("latest: %d %+v", code, latest)
	}

	// A refused privileged container (agent deny mode) gives a clear error.
	fake.mu.Lock()
	fake.err = fmt.Errorf("Error response from daemon: privileged containers are blocked by CON10ER_AGENT_DENY_PRIVILEGED")
	fake.mu.Unlock()
	operator.do("POST", "/environments/"+e.envID+"/scans", api.StartScanRequest{Image: "busybox:1.37"}, &j)
	d := operator.waitJob(j.Id)
	if d.Job.Status != api.JobStatusFailed || d.Job.Attempts != 1 || !strings.Contains(deref(d.Job.Error), "CON10ER_AGENT_DENY_PRIVILEGED") {
		t.Fatalf("blocked scan: %+v", d.Job)
	}
	if code := viewer.do("DELETE", "/scans/"+run.Id, nil, nil); code != 403 {
		t.Fatalf("viewer deletes scan: %d", code)
	}
	if code := operator.do("DELETE", "/scans/"+run.Id, nil, nil); code != 204 {
		t.Fatalf("delete scan: %d", code)
	}
	if code := viewer.do("GET", "/scans/"+run.Id, nil, nil); code != 404 {
		t.Fatalf("deleted scan: %d", code)
	}
}

func TestScheduleAPI(t *testing.T) {
	fake := &fakeScanEngine{report: []byte(`{"matches":[]}`)}
	// A Docker of its own: without one the scan fails and is tried again after a minute, just when
	// waitJob gives up.
	dock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "[]")
	}))
	t.Cleanup(dock.Close)
	e := newEnvWith(t, func(o *Options) {
		o.ScanEngine = func(*client.Client) scan.Engine { return fake }
		if err := o.Docker.AddLocal("env-local", "tcp://"+dock.Listener.Addr().String()); err != nil {
			t.Fatal(err)
		}
	})
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	operator := e.userWithRole(admin, "otto", auth.RoleOperator)

	req := api.CreateScheduleRequest{Name: "Nachtscan", JobType: "scan", EnvironmentId: e.envID, Cron: "0 3 * * *",
		Timezone: ptr("Europe/Berlin"), JitterSeconds: ptr(120), Target: &map[string]any{"allImages": true}}
	if code := viewer.do("POST", "/schedules", req, nil); code != 403 {
		t.Fatalf("viewer creates schedule: %d", code)
	}
	bad := req
	bad.Cron = "61 * * * *"
	if code := operator.do("POST", "/schedules", bad, nil); code != 400 {
		t.Fatalf("invalid cron: %d", code)
	}
	bad = req
	bad.Timezone = ptr("Mars/Olympus")
	if code := operator.do("POST", "/schedules", bad, nil); code != 400 {
		t.Fatalf("invalid timezone: %d", code)
	}
	var s api.Schedule
	if code := operator.do("POST", "/schedules?lang=en", req, &s); code != 201 {
		t.Fatalf("create schedule: %d", code)
	}
	if !s.Enabled || s.NextRunAt == nil || s.NextRunAt.Before(time.Now()) || s.Description == "" || s.CreatedBy != "otto" {
		t.Fatalf("schedule: %+v", s)
	}
	var list []api.Schedule
	if code := viewer.do("GET", "/schedules", nil, &list); code != 200 || len(list) != 1 {
		t.Fatalf("list: %d %d", code, len(list))
	}

	var j api.Job
	if code := operator.do("POST", "/schedules/"+s.Id+"/run", nil, &j); code != 202 || deref(j.ScheduleId) != s.Id {
		t.Fatalf("run now: %d %+v", code, j)
	}
	if d := operator.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("scan: %+v", d.Job)
	}
	if code := viewer.do("GET", "/schedules/"+s.Id, nil, &s); code != 200 || deref(s.LastJobId) != j.Id || s.LastJobStatus == nil {
		t.Fatalf("after run: %+v", s)
	}

	upd := api.UpdateScheduleRequest{Enabled: ptr(false), Cron: ptr("*/10 * * * *")}
	var u api.Schedule
	if code := operator.do("PUT", "/schedules/"+s.Id, upd, &u); code != 200 || u.Enabled || u.Cron != "*/10 * * * *" || u.NextRunAt != nil {
		t.Fatalf("update: %+v", u)
	}
	if code := operator.do("DELETE", "/schedules/"+s.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := operator.do("GET", "/schedules/"+s.Id, nil, nil); code != 404 {
		t.Fatalf("deleted: %d", code)
	}
}

func TestScheduleFiresJob(t *testing.T) {
	fake := &fakeScanEngine{report: []byte(`{"matches":[]}`)}
	e := newEnvWith(t, func(o *Options) {
		o.ScanEngine = func(*client.Client) scan.Engine { return fake }
		o.ScheduleTick = 100 * time.Millisecond
	})
	admin := e.admin()
	var s api.Schedule
	if code := admin.do("POST", "/schedules", api.CreateScheduleRequest{Name: "minütlich", JobType: "scan", EnvironmentId: e.envID,
		Cron: "* * * * *", Target: &map[string]any{"image": "busybox:1.37"}}, &s); code != 201 {
		t.Fatalf("create: %d", code)
	}
	// Make it due now instead of waiting for the next minute.
	past := time.Now().Add(-time.Second)
	if err := e.db.SetScheduleNext(context.Background(), s.Id, &past); err != nil {
		t.Fatal(err)
	}
	e.h.scheduler.Wake()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var page api.JobPage
		admin.do("GET", "/jobs?scheduleId="+s.Id, nil, &page)
		if len(page.Items) > 0 {
			j := page.Items[0]
			if j.CreatedBy != "scheduler" || j.ActorType != "system" {
				t.Fatalf("scheduled job: %+v", j)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("schedule did not fire")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !admin.waitAudit(func(a api.AuditEvent) bool { return a.Action == "schedule.fire" && a.ActorName == "scheduler" }) {
		t.Fatal("schedule.fire not audited by the scheduler")
	}
}

func TestContainerExecJob(t *testing.T) {
	dc := dockerClient(t)
	e := newEnv(t)
	admin := e.admin()
	name := fmt.Sprintf("c10-m6-exec-%d", time.Now().UnixNano())
	runBusybox(t, dc, name, nil, "sleep", "300")

	j, code := admin.createJob("container_exec", e.envID, map[string]any{"container": name,
		"cmd": []string{"sh", "-c", "echo hello from $0; echo oops >&2", "busybox"}})
	if code != 202 {
		t.Fatalf("create: %d", code)
	}
	d := admin.waitJob(j.Id)
	if d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("exec job: %+v", d.Job)
	}
	res, _ := d.Job.Result.(map[string]any)
	if res["exitCode"] != float64(0) || !strings.Contains(fmt.Sprint(res["output"]), "hello from busybox") || !strings.Contains(fmt.Sprint(res["output"]), "oops") {
		t.Fatalf("result: %#v", d.Job.Result)
	}
	if len(d.Runs) != 1 || !strings.Contains(d.Runs[0].Log, "hello from busybox") {
		t.Fatalf("runs: %+v", d.Runs)
	}

	j, _ = admin.createJob("container_exec", e.envID, map[string]any{"container": name, "cmd": []string{"sh", "-c", "exit 3"}})
	d = admin.waitJob(j.Id)
	if d.Job.Status != api.JobStatusFailed || d.Job.Attempts != 1 || !strings.Contains(deref(d.Job.Error), "Exit-Code 3") {
		t.Fatalf("failing exec: %+v", d.Job)
	}

	j, _ = admin.createJob("container_exec", e.envID, map[string]any{"container": name, "cmd": []string{"sleep", "30"}, "timeoutSeconds": 1})
	d = admin.waitJob(j.Id)
	if d.Job.Status != api.JobStatusFailed || !strings.Contains(strings.ToLower(deref(d.Job.Error)), "zeitlimit") {
		t.Fatalf("exec timeout: %+v", d.Job)
	}

	// Cancel a running job.
	j, _ = admin.createJob("container_exec", e.envID, map[string]any{"container": name, "cmd": []string{"sleep", "30"}})
	deadline := time.Now().Add(20 * time.Second)
	for {
		var cur api.JobDetail
		admin.do("GET", "/jobs/"+j.Id, nil, &cur)
		if cur.Job.Status == api.JobStatusRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job did not start: %+v", cur.Job)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code := admin.do("POST", "/jobs/"+j.Id+"/cancel", nil, nil); code != 202 && code != 200 {
		t.Fatalf("cancel: %d", code)
	}
	if d := admin.waitJob(j.Id); d.Job.Status != api.JobStatusCancelled {
		t.Fatalf("cancelled: %+v", d.Job)
	}
}

// fakeRegistry answers manifest requests for any repository with digest.
type fakeRegistry struct {
	mu     sync.Mutex
	digest string
	hits   []string
}

func (f *fakeRegistry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits = append(f.hits, r.Method+" "+r.URL.Path)
	if r.URL.Path == "/v2/library/busybox/manifests/1.37" {
		w.Header().Set("Docker-Content-Digest", f.digest)
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		return
	}
	http.NotFound(w, r)
}

func (f *fakeRegistry) set(d string) {
	f.mu.Lock()
	f.digest = d
	f.mu.Unlock()
}

// redirectTransport sends every request to one test server.
type redirectTransport struct{ target *url.URL }

func (t redirectTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = t.target.Scheme, t.target.Host
	return http.DefaultTransport.RoundTrip(r)
}

func TestImageUpdateCheck(t *testing.T) {
	dc := dockerClient(t)
	insp, err := dc.ImageInspect(context.Background(), "busybox:1.37")
	if err != nil {
		t.Skip("image busybox:1.37 not present")
	}
	var local string
	for _, rd := range insp.RepoDigests {
		if _, d, ok := strings.Cut(rd, "@"); ok && strings.HasPrefix(rd, "busybox@") {
			local = d
		}
	}
	if local == "" {
		t.Skip("busybox:1.37 has no repo digest (not pulled from Docker Hub)")
	}
	reg := &fakeRegistry{digest: "sha256:" + strings.Repeat("ab", 32)}
	rs := httptest.NewServer(reg)
	t.Cleanup(rs.Close)
	target, _ := url.Parse(rs.URL)
	hook := newWebhookSink(t)
	e := newEnvWith(t, func(o *Options) {
		o.RegistryClient = &http.Client{Transport: redirectTransport{target: target}, Timeout: 10 * time.Second}
		o.NotifyPolicy = netguard.Policy{AllowPrivate: true}
	})
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	hook.subscribe(t, admin, []string{"image.update_available"})
	name := fmt.Sprintf("c10-m6-imgcheck-%d", time.Now().UnixNano())
	runBusybox(t, dc, name, nil, "sleep", "300")

	if code := viewer.do("POST", "/environments/"+e.envID+"/image-updates/check", api.ImageUpdateCheckRequest{}, nil); code != 403 {
		t.Fatalf("viewer triggers check: %d", code)
	}
	check := func() api.ImageUpdate {
		t.Helper()
		var j api.Job
		if code := admin.do("POST", "/environments/"+e.envID+"/image-updates/check", api.ImageUpdateCheckRequest{}, &j); code != 202 {
			t.Fatalf("check: %d", code)
		}
		if d := admin.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
			t.Fatalf("check job: %+v", d.Job)
		}
		var list []api.ImageUpdate
		if code := viewer.do("GET", "/environments/"+e.envID+"/image-updates", nil, &list); code != 200 {
			t.Fatalf("list: %d", code)
		}
		for _, u := range list {
			if u.Image == "docker.io/library/busybox:1.37" {
				return u
			}
		}
		t.Fatalf("busybox missing: %+v", list)
		return api.ImageUpdate{}
	}
	u := check()
	if u.Status != api.ImageUpdateStatusUpdateAvailable || deref(u.RemoteDigest) != reg.digest || !slices.Contains(u.LocalDigests, local) {
		t.Fatalf("update: %+v", u)
	}
	hook.waitFor(t, "image.update_available")
	// The same remote digest is not announced twice.
	check()
	reg.set(local)
	if u := check(); u.Status != api.ImageUpdateStatusUpToDate {
		t.Fatalf("up to date: %+v", u)
	}
	time.Sleep(200 * time.Millisecond)
	if n := hook.count("image.update_available"); n != 1 {
		t.Fatalf("notifications: %d", n)
	}
}

// webhookSink is a notification target.
type webhookSink struct {
	srv  *httptest.Server
	mu   sync.Mutex
	got  []string
	auth []string
}

func newWebhookSink(t *testing.T) *webhookSink {
	s := &webhookSink{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.got = append(s.got, string(b))
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.mu.Unlock()
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *webhookSink) subscribe(t *testing.T, admin *cl, events []string) api.NotificationChannel {
	t.Helper()
	var ch api.NotificationChannel
	if code := admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "hook", Kind: api.NotificationChannelRequestKindWebhook,
		Config: map[string]any{"url": s.srv.URL}}, &ch); code != 201 {
		t.Fatalf("create channel: %d", code)
	}
	if code := admin.do("POST", "/notification-rules", api.NotificationRuleRequest{ChannelId: ch.Id, Events: events}, nil); code != 201 {
		t.Fatalf("create rule: %d", code)
	}
	return ch
}

func (s *webhookSink) count(sub string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, g := range s.got {
		if strings.Contains(g, sub) {
			n++
		}
	}
	return n
}

func (s *webhookSink) waitFor(t *testing.T, sub string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for s.count(sub) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("no notification containing %q", sub)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestNotificationAPI(t *testing.T) {
	sink := newWebhookSink(t)
	e := newEnvWith(t, func(o *Options) { o.NotifyPolicy = netguard.Policy{AllowPrivate: true} })
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	operator := e.userWithRole(admin, "otto", auth.RoleOperator)

	var events []api.NotificationEventInfo
	if code := operator.do("GET", "/notification-events", nil, &events); code != 200 || len(events) < 9 {
		t.Fatalf("events: %d %d", code, len(events))
	}
	if code := viewer.do("GET", "/notification-channels", nil, nil); code != 403 {
		t.Fatalf("viewer lists channels: %d", code)
	}
	if code := operator.do("GET", "/notification-channels", nil, nil); code != 200 {
		t.Fatalf("operator lists channels: %d", code)
	}
	req := api.NotificationChannelRequest{Name: "ops", Kind: api.NotificationChannelRequestKindWebhook,
		Config: map[string]any{"url": sink.srv.URL, "authorization": "Bearer s3cret", "headers": map[string]any{"X-Team": "ops"}}}
	if code := operator.do("POST", "/notification-channels", req, nil); code != 403 {
		t.Fatalf("operator creates channel: %d", code)
	}
	bad := req
	bad.Config = map[string]any{"url": "ftp://x"}
	if code := admin.do("POST", "/notification-channels", bad, nil); code != 400 {
		t.Fatalf("invalid config: %d", code)
	}
	var ch api.NotificationChannel
	if code := admin.do("POST", "/notification-channels", req, &ch); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if !ch.SecretFields["url"] || !ch.SecretFields["authorization"] || ch.SecretFields["secret"] || ch.Config["url"] != nil || ch.Config["authorization"] != nil {
		t.Fatalf("secrets leaked or missing: %+v", ch)
	}
	raw, _ := json.Marshal(ch)
	if strings.Contains(string(raw), "s3cret") || strings.Contains(string(raw), sink.srv.URL) {
		t.Fatalf("secret in response: %s", raw)
	}

	var res api.NotificationTestResult
	if code := admin.do("POST", "/notification-channels/"+ch.Id+"/test", nil, &res); code != 200 || !res.Ok {
		t.Fatalf("test: %d %+v", code, res)
	}
	sink.mu.Lock()
	if len(sink.got) != 1 || sink.auth[0] != "Bearer s3cret" {
		t.Fatalf("delivery: %v %v", sink.got, sink.auth)
	}
	sink.mu.Unlock()

	// Update without secrets keeps them; clearSecrets removes optional ones.
	upd := api.NotificationChannelRequest{Name: "ops2", Kind: api.NotificationChannelRequestKindWebhook, Config: map[string]any{},
		ClearSecrets: &[]string{"authorization"}}
	var ch2 api.NotificationChannel
	if code := admin.do("PUT", "/notification-channels/"+ch.Id, upd, &ch2); code != 200 || ch2.Name != "ops2" || !ch2.SecretFields["url"] || ch2.SecretFields["authorization"] {
		t.Fatalf("update: %+v", ch2)
	}
	upd.Kind = api.NotificationChannelRequestKindNtfy
	if code := admin.do("PUT", "/notification-channels/"+ch.Id, upd, nil); code != 400 && code != 409 {
		t.Fatalf("kind change: %d", code)
	}

	// Rules route events.
	if code := admin.do("POST", "/notification-rules", api.NotificationRuleRequest{ChannelId: ch.Id, Events: []string{"no.such"}}, nil); code != 400 {
		t.Fatalf("unknown event: %d", code)
	}
	var rule api.NotificationRule
	if code := admin.do("POST", "/notification-rules", api.NotificationRuleRequest{ChannelId: ch.Id, Events: []string{"job.*"},
		Environments: &[]string{e.envID}}, &rule); code != 201 {
		t.Fatalf("rule: %d", code)
	}
	j, _ := admin.createJob("container_exec", e.envID, map[string]any{"container": "c10-m6-missing", "cmd": []string{"true"}})
	admin.waitJob(j.Id)
	sink.waitFor(t, "job.failed")
	if code := admin.do("PUT", "/notification-rules/"+rule.Id, api.NotificationRuleRequest{ChannelId: ch.Id, Events: []string{"job.failed"},
		MinSeverity: ptr(api.NotificationSeverityCritical)}, &rule); code != 200 || deref(rule.MinSeverity) != api.NotificationSeverityCritical {
		t.Fatalf("update rule: %+v", rule)
	}
	var rules []api.NotificationRule
	if code := operator.do("GET", "/notification-rules?channelId="+ch.Id, nil, &rules); code != 200 || len(rules) != 1 {
		t.Fatalf("rules: %d %d", code, len(rules))
	}
	if code := admin.do("DELETE", "/notification-rules/"+rule.Id, nil, nil); code != 204 {
		t.Fatalf("delete rule: %d", code)
	}
	if code := admin.do("DELETE", "/notification-channels/"+ch.Id, nil, nil); code != 204 {
		t.Fatalf("delete channel: %d", code)
	}
}

func TestNotificationPrivateTargetsBlocked(t *testing.T) {
	sink := newWebhookSink(t)
	e := newEnv(t)
	admin := e.admin()
	var ch api.NotificationChannel
	if code := admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "lan", Kind: api.NotificationChannelRequestKindWebhook,
		Config: map[string]any{"url": sink.srv.URL}}, &ch); code != 201 {
		t.Fatalf("create: %d", code)
	}
	var res api.NotificationTestResult
	if code := admin.do("POST", "/notification-channels/"+ch.Id+"/test", nil, &res); code != 200 || res.Ok || res.Error == nil {
		t.Fatalf("test against loopback: %d %+v", code, res)
	}
	if sink.count("") != 0 {
		t.Fatal("blocked target was reached")
	}
	var got api.NotificationChannel
	admin.do("GET", "/notification-channels/"+ch.Id, nil, &got)
	if got.LastError == nil || got.LastDeliveryAt == nil {
		t.Fatalf("delivery failure not recorded: %+v", got)
	}
}

func TestEnvironmentScanSettings(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DefaultScanner = "trivy" })
	admin := e.admin()
	operator := e.userWithRole(admin, "otto", auth.RoleOperator)
	var env api.Environment
	admin.do("GET", "/environments/"+e.envID, nil, &env)
	if env.Scanner == nil || *env.Scanner != api.EnvironmentScannerTrivy || env.ScanAfterDeploy == nil || *env.ScanAfterDeploy {
		t.Fatalf("defaults: %+v", env)
	}
	g := api.UpdateEnvironmentRequestScannerGrype
	if code := operator.do("PATCH", "/environments/"+e.envID, api.UpdateEnvironmentRequest{Scanner: &g}, nil); code != 403 {
		t.Fatalf("operator changes scanner: %d", code)
	}
	if code := admin.do("PATCH", "/environments/"+e.envID, api.UpdateEnvironmentRequest{Scanner: &g, ScanAfterDeploy: ptr(true)}, &env); code != 200 ||
		*env.Scanner != api.EnvironmentScannerGrype || !*env.ScanAfterDeploy {
		t.Fatalf("update: %d %+v", code, env)
	}
	bad := api.UpdateEnvironmentRequestScanner("clair")
	if code := admin.do("PATCH", "/environments/"+e.envID, api.UpdateEnvironmentRequest{Scanner: &bad}, nil); code != 400 {
		t.Fatalf("invalid scanner: %d", code)
	}
}
