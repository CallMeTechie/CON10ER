package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/secrets"
)

func testCompose(t *testing.T) *compose.Runner {
	bin, err := compose.Find("")
	if err != nil {
		return nil
	}
	return &compose.Runner{Binary: bin, WorkDir: t.TempDir(), HostDir: t.TempDir(), Timeout: 5 * time.Minute}
}

func testBox(t *testing.T) *secrets.Box {
	b, err := secrets.LoadOrCreate("", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func waitOp(t *testing.T, c *cl, stackID string, op api.StackOperation) api.StackOperation {
	t.Helper()
	deadline := time.Now().Add(3 * time.Minute)
	for {
		var o api.StackOperation
		if code := c.do("GET", "/stacks/"+stackID+"/operations/"+op.Id, nil, &o); code != 200 {
			t.Fatalf("op: %d", code)
		}
		if o.Status != api.StackOperationStatusRunning {
			return o
		}
		if time.Now().After(deadline) {
			t.Fatal("operation did not finish")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestStacks(t *testing.T) {
	dc := dockerClient(t)
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	e := newEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer3", auth.RoleViewer)
	name := "c10test" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", ""))
	// Leftovers of an aborted earlier run.
	if res, err := dc.ContainerList(context.Background(), client.ContainerListOptions{All: true,
		Filters: client.Filters{}.Add("label", docker.ComposeProjectLabel+"="+name)}); err == nil {
		for _, c := range res.Items {
			_, _ = dc.ContainerRemove(context.Background(), c.ID, client.ContainerRemoveOptions{Force: true})
		}
	}
	v1 := "services:\n  app:\n    image: busybox:1.37\n    command: [\"sh\", \"-c\", \"echo $$GREETING; sleep 300\"]\n    environment:\n      GREETING: ${GREETING}\n      PASSWORD: ${DB_PASSWORD}\n"
	t.Cleanup(func() {
		var list []api.StackSummary
		admin.do("GET", "/environments/"+e.envID+"/stacks", nil, &list)
		for _, s := range list {
			if s.Id != nil && s.Name == name {
				admin.do("DELETE", "/stacks/"+*s.Id+"?down=true&volumes=true", nil, nil)
			}
		}
	})

	if code := viewer.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: name, Compose: v1}, nil); code != 403 {
		t.Fatalf("viewer create: %d", code)
	}
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: "Bad Name", Compose: v1}, nil); code != 400 {
		t.Fatalf("bad name: %d", code)
	}
	envText := "GREETING=hallo\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: name, Compose: v1, Env: &envText}, &st); code != 201 ||
		st.Status != api.StackStatusDraft || st.Id == nil {
		t.Fatalf("create: %d %+v", code, st)
	}
	id := *st.Id
	var val api.ValidationResult
	admin.do("POST", "/stacks/"+id+"/validate", api.StackContent{Compose: v1, Env: &envText}, &val)
	if !val.Valid || val.MissingVariables == nil || (*val.MissingVariables)[0] != "DB_PASSWORD" {
		t.Fatalf("validate: %+v", val)
	}
	var sec api.StackSecret
	if code := admin.do("PUT", "/stacks/"+id+"/secrets/DB_PASSWORD", api.SetSecretRequest{Value: ptr("geheim-123")}, &sec); code != 200 {
		t.Fatalf("secret: %d", code)
	}
	if code := admin.do("PUT", "/stacks/"+id+"/secrets/1bad", api.SetSecretRequest{Value: ptr("x")}, nil); code != 400 {
		t.Fatalf("bad secret name: %d", code)
	}
	val = api.ValidationResult{}
	admin.do("POST", "/stacks/"+id+"/validate", api.StackContent{Compose: v1, Env: &envText}, &val)
	if !val.Valid || val.MissingVariables != nil {
		t.Fatalf("validate with secret: %+v %v", val, *val.MissingVariables)
	}
	var plan api.StackPlan
	if code := admin.do("POST", "/stacks/"+id+"/plan", nil, &plan); code != 200 || !plan.Valid {
		t.Fatalf("plan: %d %+v", code, plan)
	}
	if plan.Services == nil || len(*plan.Services) != 1 || (*plan.Services)[0].Action != api.StackPlanServiceActionCreate {
		t.Fatalf("plan services before the first deploy: %+v", plan.Services)
	}
	var op api.StackOperation
	if code := admin.do("POST", "/stacks/"+id+"/deploy", api.DeployRequest{Comment: ptr("first")}, &op); code != 202 {
		t.Fatalf("deploy: %d", code)
	}
	if code := admin.do("POST", "/stacks/"+id+"/deploy", api.DeployRequest{}, nil); code != 409 && code != 202 {
		t.Fatalf("parallel deploy: %d", code)
	}
	if o := waitOp(t, admin, id, op); o.Status != api.StackOperationStatusSucceeded || o.Revision == nil || *o.Revision != 1 {
		t.Fatalf("deploy result: %+v log=%s", o, deref(o.Log))
	} else if strings.Contains(deref(o.Log), "geheim-123") {
		t.Fatal("secret leaked into log")
	}
	st = api.StackDetail{}
	admin.do("GET", "/stacks/"+id, nil, &st)
	if st.Status != api.StackStatusRunning || len(st.ServicesDetail) != 1 || st.ServicesDetail[0].Name != "app" || deref(st.Draft.DiffersFromActive) {
		t.Fatalf("after deploy: %+v", st)
	}
	// Viewer sees it but cannot reveal secrets; admin can.
	if code := viewer.do("POST", "/stacks/"+id+"/secrets/DB_PASSWORD/reveal", nil, nil); code != 403 {
		t.Fatalf("viewer reveal: %d", code)
	}
	var sv api.SecretValue
	if code := admin.do("POST", "/stacks/"+id+"/secrets/DB_PASSWORD/reveal", nil, &sv); code != 200 || sv.Value != "geheim-123" {
		t.Fatalf("reveal: %d %+v", code, sv)
	}

	// Concurrent edit detection.
	v2 := strings.Replace(v1, "sleep 300", "sleep 301", 1)
	var d api.StackDraft
	if code := admin.do("PUT", "/stacks/"+id+"/draft", api.SaveDraftRequest{Compose: v2, Env: &envText, Version: st.Draft.Version}, &d); code != 200 || !deref(d.DiffersFromActive) {
		t.Fatalf("save: %d %+v", code, d)
	}
	if code := admin.do("PUT", "/stacks/"+id+"/draft", api.SaveDraftRequest{Compose: v1, Version: st.Draft.Version}, nil); code != 409 {
		t.Fatalf("stale save: %d", code)
	}
	plan = api.StackPlan{}
	if code := admin.do("POST", "/stacks/"+id+"/plan", nil, &plan); code != 200 || plan.Services == nil || len(*plan.Services) != 1 ||
		(*plan.Services)[0].Action != api.StackPlanServiceActionRecreate || !slices.Equal((*plan.Services)[0].Changes, []string{"command"}) {
		t.Fatalf("plan services after an edit: %d %+v", code, plan.Services)
	}
	// Unsaved content can be planned too: the active content changes nothing.
	plan = api.StackPlan{}
	if code := admin.do("POST", "/stacks/"+id+"/plan", api.StackContent{Compose: v1, Env: &envText}, &plan); code != 200 ||
		plan.Services == nil || (*plan.Services)[0].Action != api.StackPlanServiceActionUnchanged || plan.DraftCompose != v1 {
		t.Fatalf("plan of unsaved content: %d %+v", code, plan.Services)
	}
	// Inspect hides secret-looking values; usage covers the running container.
	cid := st.ServicesDetail[0].Containers[0].Id
	var raw map[string]any
	if code := admin.do("GET", "/environments/"+e.envID+"/containers/"+cid+"/inspect", nil, &raw); code != 200 {
		t.Fatalf("inspect: %d", code)
	}
	if b, _ := json.Marshal(raw); strings.Contains(string(b), "geheim-123") || !strings.Contains(string(b), "PASSWORD=") {
		t.Fatalf("inspect env not masked: %s", b)
	}
	var usage []api.ContainerUsage
	if code := viewer.do("GET", "/environments/"+e.envID+"/container-stats", nil, &usage); code != 200 ||
		!slices.ContainsFunc(usage, func(u api.ContainerUsage) bool { return u.Id == cid }) {
		t.Fatalf("container stats: %d %+v", code, usage)
	}
	// Recreating one service replaces its container.
	admin.do("POST", "/stacks/"+id+"/actions/recreate", api.StackActionRequest{Services: &[]string{"app"}}, &op)
	if o := waitOp(t, admin, id, op); o.Status != api.StackOperationStatusSucceeded || o.Kind != api.StackOperationKindRecreate {
		t.Fatalf("recreate: %+v log=%s", o, deref(o.Log))
	}
	st = api.StackDetail{}
	admin.do("GET", "/stacks/"+id, nil, &st)
	if len(st.ServicesDetail) != 1 || st.ServicesDetail[0].Containers[0].Id == cid {
		t.Fatalf("container not recreated: %+v", st.ServicesDetail)
	}
	admin.do("POST", "/stacks/"+id+"/deploy", api.DeployRequest{}, &op)
	if o := waitOp(t, admin, id, op); o.Status != api.StackOperationStatusSucceeded || *o.Revision != 2 {
		t.Fatalf("deploy 2: %+v log=%s", o, deref(o.Log))
	}
	// Rollback to revision 1.
	admin.do("POST", "/stacks/"+id+"/deploy", api.DeployRequest{Revision: ptr(1)}, &op)
	if o := waitOp(t, admin, id, op); o.Status != api.StackOperationStatusSucceeded || o.Kind != api.StackOperationKindRollback || *o.Revision != 3 {
		t.Fatalf("rollback: %+v %s", o, deref(o.Log))
	}
	st = api.StackDetail{}
	admin.do("GET", "/stacks/"+id, nil, &st)
	if st.Draft.Compose != v1 || deref(st.ActiveRevision) != 3 {
		t.Fatalf("draft after rollback: %+v", st.Draft)
	}
	var revs []api.StackRevision
	admin.do("GET", "/stacks/"+id+"/revisions", nil, &revs)
	if len(revs) != 3 || !deref(revs[0].Active) || deref(revs[0].Comment) != "Rollback auf Revision 1" {
		t.Fatalf("revisions: %+v", revs)
	}
	// Invalid compose is refused before anything runs.
	st = api.StackDetail{}
	admin.do("GET", "/stacks/"+id, nil, &st)
	admin.do("PUT", "/stacks/"+id+"/draft", api.SaveDraftRequest{Compose: "services:\n  app:\n    image: [\n", Version: st.Draft.Version}, nil)
	if code := admin.do("POST", "/stacks/"+id+"/deploy", api.DeployRequest{}, nil); code != 422 {
		t.Fatalf("invalid deploy: %d", code)
	}
	// Stop via action.
	admin.do("POST", "/stacks/"+id+"/actions/stop", nil, &op)
	if o := waitOp(t, admin, id, op); o.Status != api.StackOperationStatusSucceeded {
		t.Fatalf("stop: %+v", o)
	}
	st = api.StackDetail{}
	admin.do("GET", "/stacks/"+id, nil, &st)
	if st.Status != api.StackStatusStopped {
		t.Fatalf("status after stop: %s", st.Status)
	}
	var list []api.StackSummary
	viewer.do("GET", "/environments/"+e.envID+"/stacks", nil, &list)
	found := false
	for _, s := range list {
		if s.Name == name && s.Managed {
			found = true
		}
	}
	if !found {
		t.Fatalf("list: %+v", list)
	}
	if code := admin.do("DELETE", "/stacks/"+id+"?down=true", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	viewer.do("GET", "/environments/"+e.envID+"/stacks", nil, &list)
	for _, s := range list {
		if s.Name == name {
			t.Fatalf("still listed: %+v", s)
		}
	}
}

func TestResources(t *testing.T) {
	dockerClient(t)
	e := newEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer4", auth.RoleViewer)
	var imgs []api.ImageSummary
	if code := viewer.do("GET", "/environments/"+e.envID+"/images", nil, &imgs); code != 200 || len(imgs) == 0 {
		t.Fatalf("images: %d %d", code, len(imgs))
	}
	var nets []api.NetworkSummary
	if code := viewer.do("GET", "/environments/"+e.envID+"/networks", nil, &nets); code != 200 || len(nets) == 0 {
		t.Fatalf("networks: %d", code)
	}
	if code := admin.do("DELETE", "/environments/"+e.envID+"/networks/bridge", nil, nil); code != 409 {
		t.Fatalf("remove bridge: %d", code)
	}
	var vols []api.VolumeSummary
	if code := viewer.do("GET", "/environments/"+e.envID+"/volumes", nil, &vols); code != 200 {
		t.Fatalf("volumes: %d", code)
	}
	if code := viewer.do("POST", "/environments/"+e.envID+"/prune", api.PruneRequest{Networks: true}, nil); code != 403 {
		t.Fatalf("viewer prune: %d", code)
	}
	var pr api.PruneResult
	if code := admin.do("POST", "/environments/"+e.envID+"/prune", api.PruneRequest{Networks: true}, &pr); code != 200 {
		t.Fatalf("prune: %d", code)
	}
	if code := admin.do("POST", "/environments/"+e.envID+"/images/pull", api.PullImageRequest{Image: "busybox:1.37"}, nil); code != 200 && code != 502 {
		t.Fatalf("pull: %d", code)
	}
	if code := admin.do("POST", "/environments/"+e.envID+"/images/pull", api.PullImageRequest{Image: "-bad ref"}, nil); code != 400 {
		t.Fatalf("bad ref: %d", code)
	}
}

// A container that prepares something and ends (Vikunja, Docker Registry) does
// not make its stack "partial"; one that failed or was stopped does.
func TestStackStatusFinishedJob(t *testing.T) {
	c := func(svc string, state container.ContainerState, status, needs string) container.Summary {
		return container.Summary{ID: svc, State: state, Status: status, Labels: map[string]string{docker.ComposeProjectLabel: "todo",
			composeServiceLabel: svc, composeDependsLabel: needs}}
	}
	web := c("web", container.StateRunning, "Up 4 minutes", "init:service_completed_successfully:false,db:service_healthy:false")
	db := c("db", container.StateRunning, "Up 4 minutes (healthy)", "")
	for _, x := range []struct {
		name string
		cs   []container.Summary
		want api.StackStatus
	}{
		{"finished", []container.Summary{web, db, c("init", container.StateExited, "Exited (0) 4 minutes ago", "")}, api.StackStatusRunning},
		{"failed", []container.Summary{web, db, c("init", container.StateExited, "Exited (1) 4 minutes ago", "")}, api.StackStatusPartial},
		{"stopped service", []container.Summary{web, c("db", container.StateExited, "Exited (0) 4 minutes ago", "")}, api.StackStatusPartial},
		{"all stopped", []container.Summary{c("web", container.StateExited, "Exited (0) 1 minute ago", "init:service_completed_successfully:false"),
			c("init", container.StateExited, "Exited (0) 4 minutes ago", "")}, api.StackStatusStopped},
	} {
		if got := stackStatus(true, true, stackCounts(x.cs)); got != x.want {
			t.Errorf("%s: %s, want %s", x.name, got, x.want)
		}
	}
}
