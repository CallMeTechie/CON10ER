package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/auth"
)

func TestComposeServiceHelpers(t *testing.T) {
	old := "name: x\nservices:\n  db:\n    image: postgres:16.2\n    volumes:\n      - db-data:/var/lib/postgresql/data\n  api:\n    image: shop/api:1.4\n  web:\n    image: nginx:1.27\nvolumes:\n  db-data:\n"
	upd := strings.Replace(old, "postgres:16.2", "postgres:16.6", 1)
	if got := composeServices(old); len(got) != 3 || !strings.Contains(got["db"], "postgres:16.2") {
		t.Fatalf("services: %v", got)
	}
	if ch, total := changedServices(old, upd); !slices.Equal(ch, []string{"db"}) || total != 3 {
		t.Fatalf("changed: %v %d", ch, total)
	}
	if ch := imageChanges(old, upd); !slices.Equal(ch, []string{"postgres:16.2 → 16.6"}) {
		t.Fatalf("image changes: %v", ch)
	}
	other := strings.Replace(upd, "nginx:1.27", "nginx:1.27\n    ports: [\"80:80\"]", 1)
	if ch := imageChanges(old, other); ch != nil {
		t.Fatalf("not only images: %v", ch)
	}
	if ch, _ := changedServices("", upd); len(ch) != 3 {
		t.Fatalf("new stack: %v", ch)
	}
	if joinAnd([]string{"db", "api"}) != "db und api" || joinAnd([]string{"a", "b", "c"}) != "a, b und c" {
		t.Fatal("joinAnd")
	}
}

func TestSelection(t *testing.T) {
	steps := []planStep{{Number: 1, Auto: autoBackup, Bound: 2}, {Number: 2, Tool: "stack_update_draft"}, {Number: 3, Tool: "stack_deploy"},
		{Number: 4, Auto: autoVerify, Bound: 3}}
	ok := func(p ...int) []int {
		sel, err := selectionFrom(steps, &p)
		if err != nil {
			t.Fatalf("%v: %v", p, err)
		}
		return sel
	}
	bad := func(p ...int) {
		if _, err := selectionFrom(steps, &p); err == nil {
			t.Fatalf("%v accepted", p)
		}
	}
	if sel := ok(1, 2); !slices.Equal(sel, []int{0, 1}) {
		t.Fatalf("1+2: %v", sel)
	}
	ok(1)
	ok(2, 1, 1)
	ok(1, 2, 3, 4)
	bad(2)    // needs step 1 (the backup belongs to step 2)
	bad(1, 3) // step 3 needs step 2
	bad(1, 2, 3)
	bad(5)
	bad()
	if sel, _ := selectionFrom(steps, nil); len(sel) != 4 {
		t.Fatalf("all: %v", sel)
	}
}

// windowAround returns HH:MM strings of a window that contains now (or
// not, with offset) in the rules' time zone.
func hhmm(t time.Time) string { return t.Format("15:04") }

func TestMaintenanceWindowsAndRules(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	op := e.userWithRole(admin, "op", auth.RoleOperator)

	req := api.MaintenanceWindowRequest{Name: "Nacht", Start: "23:00", End: "01:00",
		Weekdays: []api.MaintenanceWindowRequestWeekdays{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}, Labels: &[]string{"name=local"}}
	if code := op.do("POST", "/assistant/windows", req, nil); code != 403 {
		t.Fatalf("operator creates window: %d", code)
	}
	var w api.MaintenanceWindow
	if code := admin.do("POST", "/assistant/windows", req, &w); code != 201 || w.Start != "23:00" || len(w.Weekdays) != 7 ||
		w.NextStart == nil || len(w.Environments) != 1 || w.Environments[0].Name != "local" {
		t.Fatalf("create: %d %+v", code, w)
	}
	if code := admin.do("POST", "/assistant/windows", req, nil); code != 409 {
		t.Fatalf("duplicate name: %d", code)
	}
	for _, b := range []api.MaintenanceWindowRequest{
		{Name: "x", Start: "25:00", End: "01:00", Weekdays: req.Weekdays},
		{Name: "x", Start: "22:00", End: "01:00"},
		{Name: "x", Start: "22:00", End: "01:00", Weekdays: req.Weekdays, Labels: &[]string{"kein label"}},
		{Name: "x", Start: "22:00", End: "01:00", Weekdays: req.Weekdays, WeekOfMonth: ptr(7)},
	} {
		if code := admin.do("POST", "/assistant/windows", b, nil); code != 400 {
			t.Errorf("invalid %+v: %d", b, code)
		}
	}
	var list []api.MaintenanceWindow
	if code := op.do("GET", "/assistant/windows", nil, &list); code != 200 || len(list) != 1 {
		t.Fatalf("list: %d %+v", code, list)
	}
	req.Enabled = ptr(false)
	req.Labels = &[]string{"env=prod"}
	if code := admin.do("PUT", "/assistant/windows/"+w.Id, req, &w); code != 200 || w.Enabled || len(w.Environments) != 0 {
		t.Fatalf("update: %d %+v", code, w)
	}

	// Rules.
	if code := op.do("GET", "/assistant/rules", nil, nil); code != 403 {
		t.Fatalf("operator reads rules: %d", code)
	}
	var rules api.AssistantRules
	if code := admin.do("GET", "/assistant/rules", nil, &rules); code != 200 || rules.DailyLimit != 200 || !rules.RollbackOnFailure ||
		rules.BackupBeforeChange || rules.OnLimit != api.AssistantRulesOnLimitPauseNotify {
		t.Fatalf("default rules: %d %+v", code, rules)
	}
	if code := admin.do("PUT", "/assistant/rules", api.AssistantRulesUpdate{BackupBeforeChange: ptr(true)}, nil); code != 400 {
		t.Fatalf("backup without target: %d", code)
	}
	if code := admin.do("PUT", "/assistant/rules", api.AssistantRulesUpdate{Timezone: ptr("Mars/Olympus")}, nil); code != 400 {
		t.Fatalf("bad zone: %d", code)
	}
	if code := admin.do("PUT", "/assistant/rules", api.AssistantRulesUpdate{DailyLimit: ptr(5), Timezone: ptr("Europe/Berlin")}, &rules); code != 200 ||
		rules.DailyLimit != 5 || rules.Timezone != "Europe/Berlin" {
		t.Fatalf("update rules: %d %+v", code, rules)
	}
	var usage api.AssistantUsage
	if code := op.do("GET", "/assistant/usage", nil, &usage); code != 200 || usage.Limit != 5 || usage.Used != 0 {
		t.Fatalf("usage: %d %+v", code, usage)
	}
	if code := admin.do("DELETE", "/assistant/windows/"+w.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	var audit api.AuditPage
	admin.do("GET", "/audit?action=assistant.window.create", nil, &audit)
	if len(audit.Items) != 1 {
		t.Fatalf("audit: %+v", audit.Items)
	}
}

func approvalOf(t *testing.T, res toolCallResult) string {
	t.Helper()
	var created struct {
		ApprovalID string `json:"approvalId"`
	}
	if res.IsError || json.Unmarshal([]byte(res.Content[0].Text), &created) != nil || created.ApprovalID == "" {
		t.Fatalf("no approval: %s", res.Content[0].Text)
	}
	return created.ApprovalID
}

func TestPartialApprovalAndSchedule(t *testing.T) {
	dc := dockerClient(t)
	e := newEnvWith(t, func(o *Options) { o.ApprovalTick = 200 * time.Millisecond })
	admin := e.admin()
	admin2 := e.userWithRole(admin, "admin2", auth.RoleAdministrator)
	admin3 := e.userWithRole(admin, "admin3", auth.RoleAdministrator)
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)
	a, b := uniqueName("c10-m13-a"), uniqueName("c10-m13-b")
	runBusybox(t, dc, a, nil, "sleep", "300")
	runBusybox(t, dc, b, nil, "sleep", "300")
	running := func(name string) bool {
		insp, err := dc.ContainerInspect(context.Background(), name, client.ContainerInspectOptions{})
		return err == nil && insp.Container.State.Running
	}

	// A plan with two steps through MCP.
	id := approvalOf(t, e.mcpTool(token, "propose_plan", map[string]any{"title": "Zwei stoppen", "reason": "Test",
		"steps": []map[string]any{
			{"tool": "container_stop", "arguments": map[string]any{"environmentId": e.envID, "containerId": a}},
			{"tool": "container_stop", "arguments": map[string]any{"environmentId": e.envID, "containerId": b}},
		}}))
	var p api.ApprovalRequest
	admin2.do("GET", "/approvals/"+id, nil, &p)
	if len(p.Steps) != 2 || deref(p.Actions) != 2 || p.ScheduleOptions == nil || !p.ScheduleOptions.ImmediateAllowed {
		t.Fatalf("plan: %+v", p)
	}
	// Step 2 alone is no valid selection.
	if code := admin2.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Steps: &[]int{2}}, nil); code != 400 {
		t.Fatalf("step 2 alone: %d", code)
	}
	if code := admin2.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Steps: &[]int{1}}, &p); code != 200 {
		t.Fatalf("approve step 1: %d", code)
	}
	p = e.waitApproval(admin, id, finished)
	if p.Status != api.ApprovalStatusExecuted || len(p.Steps) != 1 || running(a) || !running(b) {
		t.Fatalf("partial execution: %+v", p)
	}
	var open []api.ApprovalRequest
	admin2.do("GET", "/approvals?status=pending", nil, &open)
	if len(open) != 1 || deref(open[0].ParentId) != id || len(open[0].Steps) != 1 || deref(open[0].Steps[0].Number) != 2 {
		t.Fatalf("rest: %+v", open)
	}
	rest := open[0].Id

	// The rest runs in a window that is open now, started by the scheduler.
	rules := api.AssistantRules{}
	admin.do("GET", "/assistant/rules", nil, &rules)
	loc, _ := time.LoadLocation(rules.Timezone)
	now := time.Now().In(loc)
	var win api.MaintenanceWindow
	if code := admin.do("POST", "/assistant/windows", api.MaintenanceWindowRequest{Name: "Jetzt", Start: hhmm(now.Add(-time.Hour)),
		End: hhmm(now.Add(time.Hour)), Weekdays: []api.MaintenanceWindowRequestWeekdays{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}}, &win); code != 201 || !win.Active {
		t.Fatalf("window: %d %+v", code, win)
	}
	if code := admin3.do("POST", "/approvals/"+rest+"/approve", api.ApprovalDecisionRequest{Schedule: &api.ApprovalScheduleChoice{
		Mode: api.ApprovalScheduleChoiceModeWindow, WindowId: &win.Id}}, &p); code != 200 || p.ScheduledAt == nil || p.RunUntil == nil ||
		deref(p.WindowName) != "Jetzt" {
		t.Fatalf("approve rest for window: %d %+v", code, p)
	}
	p = e.waitApproval(admin, rest, finished)
	if p.Status != api.ApprovalStatusExecuted || running(b) || deref(p.JobId) == "" {
		t.Fatalf("scheduled execution: %+v", p)
	}
	var audit api.AuditPage
	admin.do("GET", "/audit?action=container.stop", nil, &audit)
	found := false
	for _, ev := range audit.Items {
		if ev.ActorType == api.AuditEventActorTypeAssistant && strings.Contains(fmt.Sprint(ev.Details), "system/scheduler") {
			found = true
		}
	}
	if !found {
		t.Fatalf("scheduler not in audit: %+v", audit.Items)
	}
	var usage api.AssistantUsage
	admin.do("GET", "/assistant/usage", nil, &usage)
	if usage.Used != 2 {
		t.Fatalf("usage: %+v", usage)
	}

	// A plan at a later time can be moved and cancelled.
	id = approvalOf(t, e.mcpTool(token, "container_start", map[string]any{"environmentId": e.envID, "containerId": a}))
	later := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	if code := admin2.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Schedule: &api.ApprovalScheduleChoice{
		Mode: api.ApprovalScheduleChoiceModeAt, At: &later}}, &p); code != 200 || p.Status != api.ApprovalStatusScheduled ||
		!p.ScheduledAt.Equal(later) || !deref(p.CanReschedule) {
		t.Fatalf("approve later: %d %+v", code, p)
	}
	var sum api.ApprovalSummary
	admin.do("GET", "/approvals/summary", nil, &sum)
	if deref(sum.Scheduled) != 1 {
		t.Fatalf("summary: %+v", sum)
	}
	later2 := later.Add(time.Hour)
	if code := admin3.do("POST", "/approvals/"+id+"/reschedule", api.ApprovalScheduleChoice{Mode: api.ApprovalScheduleChoiceModeAt, At: &later2}, &p); code != 200 ||
		!p.ScheduledAt.Equal(later2) {
		t.Fatalf("reschedule: %d %+v", code, p)
	}
	oldJob := deref(p.JobId)
	if code := admin.do("POST", "/approvals/"+id+"/cancel", nil, &p); code != 200 || p.Status != api.ApprovalStatusCancelled {
		t.Fatalf("cancel scheduled: %d %+v", code, p)
	}
	var job api.JobDetail
	admin.do("GET", "/jobs/"+oldJob, nil, &job)
	if job.Job.Status != api.JobStatusCancelled {
		t.Fatalf("job not cancelled: %+v", job.Job)
	}

	// A scheduled plan that missed its window expires.
	id = approvalOf(t, e.mcpTool(token, "container_start", map[string]any{"environmentId": e.envID, "containerId": a}))
	admin2.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Schedule: &api.ApprovalScheduleChoice{
		Mode: api.ApprovalScheduleChoiceModeAt, At: &later}}, &p)
	if _, err := e.db.ExecContext(context.Background(), sqlFor(e.db, `UPDATE approval_requests SET run_until = ? WHERE id = ?`),
		time.Now().Add(-time.Second).UnixMicro(), id); err != nil {
		t.Fatal(err)
	}
	p = e.waitApproval(admin, id, func(a api.ApprovalRequest) bool { return a.Status == api.ApprovalStatusExpired })
}

func TestOnlyInWindowsAndDailyLimit(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	admin2 := e.userWithRole(admin, "admin2", auth.RoleAdministrator)
	admin3 := e.userWithRole(admin, "admin3", auth.RoleAdministrator)
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)
	rules := api.AssistantRules{}
	admin.do("PUT", "/assistant/rules", api.AssistantRulesUpdate{OnlyInWindows: ptr(true), Timezone: ptr("UTC")}, &rules)
	now := time.Now().UTC()
	var win api.MaintenanceWindow
	if code := admin.do("POST", "/assistant/windows", api.MaintenanceWindowRequest{Name: "Später", Start: hhmm(now.Add(3 * time.Hour)),
		End: hhmm(now.Add(4 * time.Hour)), Weekdays: []api.MaintenanceWindowRequestWeekdays{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}}, &win); code != 201 || win.Active {
		t.Fatalf("window: %d %+v", code, win)
	}
	id := approvalOf(t, e.mcpTool(token, "container_restart", map[string]any{"environmentId": e.envID, "containerId": "c10-missing"}))
	var p api.ApprovalRequest
	admin2.do("GET", "/approvals/"+id, nil, &p)
	if o := p.ScheduleOptions; o == nil || !o.OnlyInWindows || o.ImmediateAllowed || len(o.Windows) != 1 || o.Windows[0].WindowName != "Später" {
		t.Fatalf("options: %+v", p.ScheduleOptions)
	}
	var apiErr api.Error
	if code := admin2.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, &apiErr); code != 400 || apiErr.Code != "invalid_schedule" {
		t.Fatalf("immediately outside window: %d %+v", code, apiErr)
	}
	// With the second approval allowed, "immediately" needs four eyes.
	admin.do("PUT", "/assistant/rules", api.AssistantRulesUpdate{ImmediateSecondApproval: ptr(true)}, nil)
	if code := admin2.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Steps: &[]int{1}}, &p); code != 200 ||
		p.Status != api.ApprovalStatusPending || p.RequiredApprovals != 2 {
		t.Fatalf("first of two: %d %+v", code, p)
	}
	at := now.Add(5 * time.Hour)
	if code := admin3.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Schedule: &api.ApprovalScheduleChoice{
		Mode: api.ApprovalScheduleChoiceModeAt, At: &at}}, nil); code != 409 {
		t.Fatalf("second approver with another time: %d", code)
	}
	if code := admin3.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, &p); code != 200 {
		t.Fatalf("second: %d", code)
	}
	e.waitApproval(admin, id, finished)

	// Daily limit: new plans are refused once it is used up.
	admin.do("PUT", "/assistant/rules", api.AssistantRulesUpdate{DailyLimit: ptr(1)}, nil)
	res := e.mcpTool(token, "container_restart", map[string]any{"environmentId": e.envID, "containerId": "c10-missing"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "daily_limit") {
		t.Fatalf("limit: %s", res.Content[0].Text)
	}
	var usage api.AssistantUsage
	admin.do("GET", "/assistant/usage", nil, &usage)
	if usage.Used != 1 || usage.Day != assistant.DayKey(time.Now(), usageLocation()) {
		t.Fatalf("usage: %+v", usage)
	}
	// People's own plans are not limited.
	var own api.ApprovalRequest
	if code := admin.do("POST", "/approvals", api.CreateApprovalRequest{Title: "Mensch", Steps: []api.PlanStepInput{{Tool: "container_restart",
		Arguments: &map[string]any{"environmentId": e.envID, "containerId": "x"}}}}, &own); code != 201 {
		t.Fatalf("human plan: %d", code)
	}
}

func TestBackupBeforeChange(t *testing.T) {
	e := newBackupEnv(t)
	admin := e.admin()
	admin2 := e.userWithRole(admin, "admin2", auth.RoleAdministrator)
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)
	repo := e.createRepo(admin, localRepoReq("storagebox", "/srv/backup/box", "pw"))
	if code := admin.do("POST", "/backup-repositories/"+repo.Id+"/init", api.BackupHostRequest{}, nil); code != 200 {
		t.Fatalf("init: %d", code)
	}
	v1 := "services:\n  db:\n    image: postgres:16.2\n  api:\n    image: busybox:1.37\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: "shopdb", Compose: v1}, &st); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	e.host.volumes["shopdb_db-data"] = true
	e.host.project["shopdb"] = []string{"shopdb_db-data"}
	var rules api.AssistantRules
	if code := admin.do("PUT", "/assistant/rules", api.AssistantRulesUpdate{BackupBeforeChange: ptr(true), BackupRepositoryId: &repo.Id,
		BackupRetentionDays: ptr(14)}, &rules); code != 200 || deref(rules.BackupRepositoryName) != "storagebox" {
		t.Fatalf("rules: %d %+v", code, rules)
	}
	v2 := strings.Replace(v1, "16.2", "16.6", 1)
	id := approvalOf(t, e.mcpTool(token, "propose_plan", map[string]any{"title": "db aktualisieren", "steps": []map[string]any{
		{"tool": "stack_update_draft", "arguments": map[string]any{"stackId": *st.Id, "compose": v2}},
		{"tool": "stack_deploy", "arguments": map[string]any{"stackId": *st.Id}},
	}}))
	var p api.ApprovalRequest
	admin2.do("GET", "/approvals/"+id, nil, &p)
	if len(p.Steps) != 4 || deref(p.Steps[0].Auto) != api.PlanStepAutoBackup || deref(p.Steps[0].BoundTo) != 2 ||
		!strings.Contains(p.Steps[0].Summary, "shopdb_db-data") || !strings.Contains(p.Steps[0].Summary, "storagebox") ||
		!strings.Contains(p.Steps[1].Summary, "`postgres:16.2` → `16.6`") ||
		deref(p.Steps[3].Auto) != api.PlanStepAutoVerify || deref(p.Steps[3].BoundTo) != 3 || deref(p.Actions) != 6 {
		for _, s := range p.Steps {
			t.Logf("%+v %s", s.Auto, s.Summary)
		}
		t.Fatalf("plan with safety steps: %+v", p)
	}
	// The health check stays with its deploy.
	if code := admin2.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Steps: &[]int{1, 2, 3}}, nil); code != 400 {
		t.Fatalf("deploy without health check: %d", code)
	}
	if code := admin2.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Steps: &[]int{1, 2}}, &p); code != 200 {
		t.Fatalf("approve backup and change: %d", code)
	}
	p = e.waitApproval(admin, id, finished)
	if p.Status != api.ApprovalStatusExecuted || len(p.Steps) != 2 {
		t.Fatalf("executed: %+v %v", p, p.Steps)
	}
	bc := e.restic.op("backup")
	if len(bc) != 1 || !slices.Contains(bc[0].flags("tag"), tagAssistantBackup) || !slices.Contains(bc[0].positional(), "/data/shopdb_db-data") {
		t.Fatalf("backup: %+v", bc)
	}
	fc := e.restic.op("forget")
	if len(fc) != 1 || !slices.Equal(fc[0].flags("keep-within"), []string{"14d"}) {
		t.Fatalf("forget: %+v", fc)
	}
	var detail api.StackDetail
	admin.do("GET", "/stacks/"+*st.Id, nil, &detail)
	if !strings.Contains(detail.Draft.Compose, "16.6") {
		t.Fatalf("draft not changed: %s", detail.Draft.Compose)
	}
	// Deploy and health check stay open.
	var open []api.ApprovalRequest
	admin2.do("GET", "/approvals?status=pending", nil, &open)
	if len(open) != 1 || len(open[0].Steps) != 2 || deref(open[0].Steps[1].BoundTo) != 1 {
		t.Fatalf("rest: %+v", open)
	}
}

func TestVerifyRollsBack(t *testing.T) {
	dc := dockerClient(t)
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	oldTimeout, oldSettle, oldInterval, oldStable := verifyTimeout, verifySettle, verifyInterval, verifyStable
	verifyStable = 2 * time.Second
	verifyTimeout, verifySettle, verifyInterval = 20*time.Second, 2*time.Second, 300*time.Millisecond
	t.Cleanup(func() {
		verifyTimeout, verifySettle, verifyInterval, verifyStable = oldTimeout, oldSettle, oldInterval, oldStable
	})
	e := newEnv(t)
	admin := e.admin()
	admin2 := e.userWithRole(admin, "admin2", auth.RoleAdministrator)
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)
	name := uniqueName("c10m13rb")
	t.Cleanup(func() {
		res, _ := dc.ContainerList(context.Background(), client.ContainerListOptions{All: true,
			Filters: client.Filters{}.Add("label", "com.docker.compose.project="+name)})
		for _, c := range res.Items {
			_, _ = dc.ContainerRemove(context.Background(), c.ID, client.ContainerRemoveOptions{Force: true})
		}
	})
	good := "services:\n  app:\n    image: busybox:1.37\n    command: [\"sleep\", \"300\"]\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: name, Compose: good}, &st); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	var op api.StackOperation
	if code := admin.do("POST", "/stacks/"+*st.Id+"/deploy", api.DeployStackJSONRequestBody{}, &op); code != 202 {
		t.Fatalf("deploy: %d", code)
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		admin.do("GET", "/stacks/"+*st.Id, nil, &st)
		if st.ActiveRevision != nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if st.ActiveRevision == nil {
		t.Fatal("first deploy did not finish")
	}
	bad := strings.Replace(good, `["sleep", "300"]`, `["sh", "-c", "exit 3"]`, 1)
	id := approvalOf(t, e.mcpTool(token, "propose_plan", map[string]any{"title": "kaputt", "steps": []map[string]any{
		{"tool": "stack_update_draft", "arguments": map[string]any{"stackId": *st.Id, "compose": bad}},
		{"tool": "stack_deploy", "arguments": map[string]any{"stackId": *st.Id}},
	}}))
	var p api.ApprovalRequest
	admin2.do("GET", "/approvals/"+id, nil, &p)
	if len(p.Steps) != 3 || !strings.Contains(p.Steps[2].Summary, "Revision 1") {
		t.Fatalf("plan: %+v", p.Steps)
	}
	admin2.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, nil)
	p = e.waitApproval(admin, id, finished)
	if p.Status != api.ApprovalStatusFailed || p.Steps[2].Error == nil || !strings.Contains(*p.Steps[2].Error, "zurückgerollt") {
		t.Fatalf("rollback: %+v", p.Steps)
	}
	admin.do("GET", "/stacks/"+*st.Id, nil, &st)
	if st.ActiveRevision == nil || *st.ActiveRevision != 3 {
		t.Fatalf("active revision after rollback: %v", st.ActiveRevision)
	}
}
