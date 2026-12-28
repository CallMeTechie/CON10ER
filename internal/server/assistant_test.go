package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/moby/moby/client"
)

// assistantBot creates a service account with the assistant role and
// returns its token.
func (e *env) assistantBot(admin *cl, name, role string) (api.User, string) {
	e.t.Helper()
	var sa api.User
	if code := admin.do("POST", "/service-accounts", api.CreateServiceAccountRequest{Name: name, Role: role}, &sa); code != 201 {
		e.t.Fatalf("create service account: %d", code)
	}
	var tok api.ApiTokenCreated
	if code := admin.do("POST", "/service-accounts/"+sa.Id+"/tokens", api.CreateTokenRequest{Name: "mcp"}, &tok); code != 201 {
		e.t.Fatalf("token: %d", code)
	}
	return sa, tok.Secret
}

type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// mcpCall posts one JSON-RPC message to /mcp.
func (e *env) mcpCall(token string, method string, params any, id int) (int, rpcReply) {
	e.t.Helper()
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	if id > 0 {
		msg["id"] = id
	}
	b, _ := json.Marshal(msg)
	req, _ := http.NewRequest("POST", e.srv.URL+"/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(res.Body)
	var r rpcReply
	if len(data) > 0 {
		_ = json.Unmarshal(data, &r)
	}
	return res.StatusCode, r
}

type toolCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

func (e *env) mcpTool(token, name string, args map[string]any) toolCallResult {
	e.t.Helper()
	code, r := e.mcpCall(token, "tools/call", map[string]any{"name": name, "arguments": args}, 7)
	if code != 200 || r.Error != nil {
		e.t.Fatalf("tools/call %s: %d %+v", name, code, r.Error)
	}
	var out toolCallResult
	if err := json.Unmarshal(r.Result, &out); err != nil || len(out.Content) != 1 {
		e.t.Fatalf("tools/call %s result: %s", name, r.Result)
	}
	return out
}

func TestMCPProtocol(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)

	// Authentication.
	if code, _ := e.mcpCall("", "ping", nil, 1); code != 401 {
		t.Fatalf("no token: %d", code)
	}
	if code, _ := e.mcpCall("c10t_bogus", "ping", nil, 1); code != 401 {
		t.Fatalf("bad token: %d", code)
	}
	var personal api.ApiTokenCreated
	admin.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "mine"}, &personal)
	if code, _ := e.mcpCall(personal.Secret, "ping", nil, 1); code != 403 {
		t.Fatalf("personal token: %d", code)
	}

	code, r := e.mcpCall(token, "initialize", map[string]any{"protocolVersion": "2025-06-18",
		"capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}}, 1)
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools map[string]any `json:"tools"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	if code != 200 || r.Error != nil || json.Unmarshal(r.Result, &init) != nil || init.ProtocolVersion != "2025-06-18" ||
		init.Capabilities.Tools == nil || init.ServerInfo.Name != "con10er" || string(r.ID) != "1" {
		t.Fatalf("initialize: %d %+v %s", code, r.Error, r.Result)
	}
	if code, _ := e.mcpCall(token, "notifications/initialized", nil, 0); code != 202 {
		t.Fatalf("notification: %d", code)
	}
	if code, r := e.mcpCall(token, "ping", nil, 2); code != 200 || r.Error != nil {
		t.Fatalf("ping: %d %+v", code, r.Error)
	}
	if _, r := e.mcpCall(token, "resources/list", nil, 3); r.Error == nil || r.Error.Code != -32601 {
		t.Fatalf("unknown method: %+v", r.Error)
	}
	// GET (server-sent stream) is not offered.
	getReq, _ := http.NewRequest("GET", e.srv.URL+"/mcp", nil)
	getReq.Header.Set("Authorization", "Bearer "+token)
	if res, err := http.DefaultClient.Do(getReq); err != nil || res.StatusCode != 405 {
		t.Fatalf("GET: %v %v", err, res)
	} else {
		_ = res.Body.Close()
	}

	_, r = e.mcpCall(token, "tools/list", nil, 4)
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
			Annotations struct {
				ReadOnlyHint    bool `json:"readOnlyHint"`
				DestructiveHint bool `json:"destructiveHint"`
			} `json:"annotations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(r.Result, &list); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tl := range list.Tools {
		names[tl.Name] = true
		if tl.InputSchema["type"] != "object" {
			t.Errorf("%s: schema %v", tl.Name, tl.InputSchema)
		}
		if tl.Name == "list_containers" && !tl.Annotations.ReadOnlyHint {
			t.Error("list_containers not read-only")
		}
		if tl.Name == "container_remove" && !tl.Annotations.DestructiveHint {
			t.Error("container_remove not destructive")
		}
	}
	for _, want := range []string{"list_environments", "list_containers", "get_container_logs", "container_restart", "stack_deploy", "container_remove"} {
		if !names[want] {
			t.Errorf("tool %s missing: %v", want, names)
		}
	}
	// Never offered: shell, exec, revealing secret values, file access, access
	// control. (Secrets may be set: their values are sealed in the plan, see
	// TestToolSecretsSealed.) Since 0.2.0 the assistant role manages jobs.
	if !names["job_create"] {
		t.Errorf("tool job_create missing: %v", names)
	}
	for n := range names {
		// github.file.read reads a file of a GitHub repository (0.5.0), not of a host or container.
		hostFile := strings.Contains(n, "file") && !strings.HasPrefix(n, "github.")
		if strings.Contains(n, "exec") || strings.Contains(n, "shell") || strings.Contains(n, "reveal") || hostFile ||
			n == "user_update" || n == "role_binding_create" {
			t.Errorf("tool %s must not be offered", n)
		}
	}

	// Read tool.
	res := e.mcpTool(token, "list_environments", nil)
	if res.IsError || !strings.Contains(res.Content[0].Text, e.envID) {
		t.Fatalf("list_environments: %+v", res)
	}
	// Invalid arguments and unknown tools.
	if res := e.mcpTool(token, "get_stack", map[string]any{"bogus": 1}); !res.IsError {
		t.Fatalf("unknown argument accepted: %+v", res)
	}
	if _, r := e.mcpCall(token, "tools/call", map[string]any{"name": "host_shell"}, 5); r.Error == nil || r.Error.Code != -32602 {
		t.Fatalf("unknown tool: %+v", r.Error)
	}

	// A change tool creates an approval instead of acting.
	res = e.mcpTool(token, "container_restart", map[string]any{"environmentId": e.envID, "containerId": "c10-does-not-exist",
		"reason": "hängt"})
	var created struct {
		ApprovalID string `json:"approvalId"`
		Status     string `json:"status"`
	}
	if res.IsError || json.Unmarshal([]byte(res.Content[0].Text), &created) != nil || created.ApprovalID == "" || created.Status != "pending" {
		t.Fatalf("change tool: %+v", res)
	}
	var a api.ApprovalRequest
	if code := admin.do("GET", "/approvals/"+created.ApprovalID, nil, &a); code != 200 || a.Connection != api.ApprovalRequestConnectionMcp ||
		a.ActorKind != api.ApprovalRequestActorKindAssistant || a.Reason != "hängt" || a.RequiredApprovals != 1 || !a.CanDecide {
		t.Fatalf("approval: %d %+v", code, a)
	}
	// The bot can follow up on its own request.
	if res := e.mcpTool(token, "get_approval", map[string]any{"approvalId": created.ApprovalID}); res.IsError ||
		!strings.Contains(res.Content[0].Text, "pending") {
		t.Fatalf("get_approval: %+v", res)
	}
	// Audit: actor kind assistant.
	var audit api.AuditPage
	admin.do("GET", "/audit?action=assistant.tool.call", nil, &audit)
	if len(audit.Items) == 0 || audit.Items[0].ActorType != api.AuditEventActorTypeAssistant {
		t.Fatalf("audit: %+v", audit.Items)
	}

	// Batch.
	b := []byte(`[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"}]`)
	req, _ := http.NewRequest("POST", e.srv.URL+"/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	hres, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var batch []rpcReply
	_ = json.NewDecoder(hres.Body).Decode(&batch)
	_ = hres.Body.Close()
	if hres.StatusCode != 200 || len(batch) != 1 {
		t.Fatalf("batch: %d %+v", hres.StatusCode, batch)
	}
	// Cross-origin browser requests are refused.
	req, _ = http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", "https://evil.example")
	if hres, err := http.DefaultClient.Do(req); err != nil || hres.StatusCode != 403 {
		t.Fatalf("cross origin: %v %v", err, hres)
	} else {
		_ = hres.Body.Close()
	}
}

func TestMCPRateLimit(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.MCPRateLimit = 2 })
	admin := e.admin()
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)
	limited := false
	for range 5 {
		if code, _ := e.mcpCall(token, "ping", nil, 1); code == 429 {
			limited = true
		}
	}
	if !limited {
		t.Fatal("no rate limit")
	}
}

func TestKillSwitch(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	op := e.userWithRole(admin, "op", auth.RoleOperator)
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)
	res := e.mcpTool(token, "container_restart", map[string]any{"environmentId": e.envID, "containerId": "x"})
	var created struct {
		ApprovalID string `json:"approvalId"`
	}
	_ = json.Unmarshal([]byte(res.Content[0].Text), &created)
	// A request by a person stays open.
	var own api.ApprovalRequest
	if code := op.do("POST", "/approvals", api.CreateApprovalRequest{Title: "Neustart", Steps: []api.PlanStepInput{{Tool: "container_restart",
		Arguments: &map[string]any{"environmentId": e.envID, "containerId": "x"}}}}, &own); code != 201 || own.ActorKind != api.ApprovalRequestActorKindUser {
		t.Fatalf("own request: %d %+v", code, own)
	}

	if code := op.do("PUT", "/assistant/enabled", api.SetAssistantEnabledJSONRequestBody{Enabled: false}, nil); code != 403 {
		t.Fatalf("operator toggles: %d", code)
	}
	var st api.AssistantStatus
	if code := admin.do("PUT", "/assistant/enabled", api.SetAssistantEnabledJSONRequestBody{Enabled: false}, &st); code != 200 || st.Enabled ||
		st.ChangedBy == nil || *st.ChangedBy != "admin" {
		t.Fatalf("disable: %d %+v", code, st)
	}
	if code, _ := e.mcpCall(token, "ping", nil, 1); code != 503 {
		t.Fatalf("mcp while off: %d", code)
	}
	if code := e.withToken(token).do("GET", "/environments", nil, nil); code != 503 {
		t.Fatalf("assistant token on API while off: %d", code)
	}
	var a api.ApprovalRequest
	admin.do("GET", "/approvals/"+created.ApprovalID, nil, &a)
	if a.Status != api.ApprovalStatusCancelled {
		t.Fatalf("assistant approval not cancelled: %s", a.Status)
	}
	admin.do("GET", "/approvals/"+own.Id, nil, &a)
	if a.Status != api.ApprovalStatusPending {
		t.Fatalf("own approval: %s", a.Status)
	}
	var sum api.ApprovalSummary
	op.do("GET", "/approvals/summary", nil, &sum)
	if sum.AssistantEnabled || sum.MyPending != 1 {
		t.Fatalf("summary: %+v", sum)
	}
	var audit api.AuditPage
	admin.do("GET", "/audit?action=assistant.disable", nil, &audit)
	if len(audit.Items) != 1 {
		t.Fatalf("audit: %+v", audit.Items)
	}
	if code := admin.do("PUT", "/assistant/enabled", api.SetAssistantEnabledJSONRequestBody{Enabled: true}, &st); code != 200 || !st.Enabled {
		t.Fatalf("enable: %d", code)
	}
	if code, _ := e.mcpCall(token, "ping", nil, 1); code != 200 {
		t.Fatalf("mcp after enable: %d", code)
	}
}

func (e *env) waitApproval(c *cl, id string, done func(api.ApprovalRequest) bool) api.ApprovalRequest {
	e.t.Helper()
	var a api.ApprovalRequest
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		c.do("GET", "/approvals/"+id, nil, &a)
		if done(a) {
			return a
		}
		time.Sleep(100 * time.Millisecond)
	}
	e.t.Fatalf("approval %s: %+v", id, a)
	return a
}

func finished(a api.ApprovalRequest) bool {
	return a.Status == api.ApprovalStatusExecuted || a.Status == api.ApprovalStatusFailed
}

func TestApprovalRules(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	admin2 := e.userWithRole(admin, "admin2", auth.RoleAdministrator)
	admin3 := e.userWithRole(admin, "admin3", auth.RoleAdministrator)
	viewer := e.userWithRole(admin, "viewer", auth.RoleViewer)
	op := e.userWithRole(admin, "op", auth.RoleOperator)
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)
	// A service account with the admin role but marked as assistant
	// through the role binding is still no approver.
	sa, adminBotToken := e.assistantBot(admin, "robot", auth.RoleAdministrator)
	_ = sa

	restart := func(c *cl, title string) api.ApprovalRequest {
		var a api.ApprovalRequest
		if code := c.do("POST", "/approvals", api.CreateApprovalRequest{Title: title, Steps: []api.PlanStepInput{{Tool: "container_restart",
			Arguments: &map[string]any{"environmentId": e.envID, "containerId": "c10-missing"}}}}, &a); code != 201 {
			t.Fatalf("create: %d", code)
		}
		return a
	}
	// Viewers cannot request changes they could not make.
	if code := viewer.do("POST", "/approvals", api.CreateApprovalRequest{Title: "x", Steps: []api.PlanStepInput{{Tool: "container_restart",
		Arguments: &map[string]any{"environmentId": e.envID, "containerId": "x"}}}}, nil); code != 403 {
		t.Fatalf("viewer request: %d", code)
	}
	if code := admin.do("POST", "/approvals", api.CreateApprovalRequest{Title: "x", Steps: []api.PlanStepInput{{Tool: "list_containers"}}}, nil); code != 400 {
		t.Fatalf("read tool in plan: %d", code)
	}

	a := restart(admin, "Neustart")
	if a.CanDecide || a.CannotDecideReason == nil || *a.CannotDecideReason != "own_request" {
		t.Fatalf("own: %+v", a)
	}
	if code := admin.do("POST", "/approvals/"+a.Id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 403 {
		t.Fatalf("approve own: %d", code)
	}
	if code := viewer.do("POST", "/approvals/"+a.Id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 404 {
		t.Fatalf("viewer approves: %d", code)
	}
	if code := viewer.do("GET", "/approvals/"+a.Id, nil, nil); code != 404 {
		t.Fatalf("viewer sees foreign request: %d", code)
	}
	if code := e.withToken(adminBotToken).do("POST", "/approvals/"+a.Id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 403 {
		t.Fatalf("service account approves: %d", code)
	}
	var admin2Tok api.ApiTokenCreated
	admin2.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "t"}, &admin2Tok)
	if code := e.withToken(admin2Tok.Secret).do("POST", "/approvals/"+a.Id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 403 {
		t.Fatalf("approve with API token: %d", code)
	}
	var sum api.ApprovalSummary
	admin2.do("GET", "/approvals/summary", nil, &sum)
	if sum.PendingForMe != 1 {
		t.Fatalf("summary: %+v", sum)
	}
	comment := "ok"
	if code := admin2.do("POST", "/approvals/"+a.Id+"/approve", api.ApprovalDecisionRequest{Comment: &comment}, &a); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	a = e.waitApproval(admin, a.Id, finished)
	// The container does not exist: the step fails, but it was run.
	if a.Status != api.ApprovalStatusFailed || a.Steps[0].Error == nil || strings.Contains(*a.Steps[0].Error, "forbidden") {
		t.Fatalf("executed: %+v", a)
	}
	if code := admin3.do("POST", "/approvals/"+a.Id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 409 {
		t.Fatalf("approve finished: %d", code)
	}

	// Rejection and cancel.
	b := restart(admin, "Zweiter")
	if code := admin2.do("POST", "/approvals/"+b.Id+"/reject", api.ApprovalDecisionRequest{Comment: &comment}, &b); code != 200 || b.Status != api.ApprovalStatusRejected {
		t.Fatalf("reject: %d %+v", code, b)
	}
	c := restart(admin, "Dritter")
	if code := admin2.do("POST", "/approvals/"+c.Id+"/cancel", nil, nil); code != 200 {
		// admin2 holds assistant:manage and may cancel others' requests.
		t.Fatalf("cancel by manager: %d", code)
	}
	d := restart(op, "Vierter")
	if code := viewer.do("POST", "/approvals/"+d.Id+"/cancel", nil, nil); code != 404 {
		t.Fatalf("viewer cancels: %d", code)
	}
	if code := op.do("POST", "/approvals/"+d.Id+"/cancel", nil, &d); code != 200 || d.Status != api.ApprovalStatusCancelled {
		t.Fatalf("cancel own: %d", code)
	}

	// Four eyes are off by default (0.4.0): a critical plan needs one approval.
	res := e.mcpTool(token, "container_remove", map[string]any{"environmentId": e.envID, "containerId": "c10-missing"})
	var created struct {
		ApprovalID string `json:"approvalId"`
	}
	_ = json.Unmarshal([]byte(res.Content[0].Text), &created)
	var f api.ApprovalRequest
	admin.do("GET", "/approvals/"+created.ApprovalID, nil, &f)
	if f.RequiredApprovals != 1 || f.FourEyes == nil || *f.FourEyes {
		t.Fatalf("default without four eyes: %+v", f)
	}
	admin.do("POST", "/approvals/"+created.ApprovalID+"/cancel", nil, nil)

	// Switched on: two people allowed to grant four-eyes approvals (MCP plan).
	if code := admin.do("PUT", "/approval-rules/assistant_critical", api.ApprovalRuleInput{Enabled: true}, nil); code != 200 {
		t.Fatalf("rule on: %d", code)
	}
	res = e.mcpTool(token, "container_remove", map[string]any{"environmentId": e.envID, "containerId": "c10-missing"})
	_ = json.Unmarshal([]byte(res.Content[0].Text), &created)
	if code := admin2.do("POST", "/approvals/"+created.ApprovalID+"/approve", api.ApprovalDecisionRequest{}, nil); code != 403 {
		t.Fatalf("approve without the four-eyes flag: %d", code)
	}
	for _, n := range []string{"admin2", "admin3"} {
		if code := admin.do("PATCH", "/users/"+userID(t, admin, n), api.UpdateUserRequest{CanApprove: ptr(true)}, nil); code != 200 {
			t.Fatalf("flag %s: %d", n, code)
		}
	}

	if code := admin2.do("POST", "/approvals/"+created.ApprovalID+"/approve", api.ApprovalDecisionRequest{}, &f); code != 200 ||
		f.Status != api.ApprovalStatusPending || f.ApprovalCount != 1 || f.RequiredApprovals != 2 || f.Level != api.ApprovalLevelCritical {
		t.Fatalf("first eye: %d %+v", code, f)
	}
	if code := admin2.do("POST", "/approvals/"+created.ApprovalID+"/approve", api.ApprovalDecisionRequest{}, nil); code != 409 {
		t.Fatalf("same person twice: %d", code)
	}
	// approval:decide alone is not enough: the approver also needs the
	// permission of each step.
	e.newRole(admin, "approver", auth.PermApprovalDecide, auth.PermContainerRead, auth.PermEnvironmentRead)
	approver := e.userWithRole(admin, "approver", "approver")
	if code := approver.do("POST", "/approvals/"+created.ApprovalID+"/approve", api.ApprovalDecisionRequest{}, nil); code != 403 {
		t.Fatalf("approver without container:remove: %d", code)
	}
	if code := admin3.do("POST", "/approvals/"+created.ApprovalID+"/approve", api.ApprovalDecisionRequest{}, &f); code != 200 {
		t.Fatalf("second eye: %d", code)
	}
	f = e.waitApproval(admin, created.ApprovalID, finished)
	if len(f.Decisions) != 2 {
		t.Fatalf("decisions: %+v", f.Decisions)
	}

	// Expiry.
	g := restart(op, "Abgelaufen")
	if _, err := e.db.ExecContext(context.Background(), sqlFor(e.db, `UPDATE approval_requests SET expires_at = ? WHERE id = ?`),
		time.Now().Add(-time.Second).UnixMicro(), g.Id); err != nil {
		t.Fatal(err)
	}
	if code := admin.do("POST", "/approvals/"+g.Id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 409 {
		t.Fatalf("approve expired: %d", code)
	}
	admin.do("GET", "/approvals/"+g.Id, nil, &g)
	if g.Status != api.ApprovalStatusExpired {
		t.Fatalf("expired: %s", g.Status)
	}

	// Permissions are checked again on execution: the requester lost the
	// right in between.
	h := restart(op, "Rechte weg")
	var users []api.User
	admin.do("GET", "/users", nil, &users)
	for _, u := range users {
		if u.Username == "op" {
			if code := admin.do("PATCH", "/users/"+u.Id, api.UpdateUserRequest{Role: ptr(auth.RoleViewer)}, nil); code != 200 {
				t.Fatalf("demote: %d", code)
			}
		}
	}
	admin.do("POST", "/approvals/"+h.Id+"/approve", api.ApprovalDecisionRequest{}, nil)
	h = e.waitApproval(admin, h.Id, finished)
	if h.Status != api.ApprovalStatusFailed || h.Steps[0].Error == nil || !strings.Contains(*h.Steps[0].Error, "forbidden") {
		t.Fatalf("re-check: %+v", h.Steps)
	}

	// History lists.
	var mine []api.ApprovalRequest
	op.do("GET", "/approvals?mine=true", nil, &mine)
	if len(mine) != 3 {
		t.Fatalf("mine: %d", len(mine))
	}
	var audit api.AuditPage
	admin.do("GET", "/audit?action=approval.execute", nil, &audit)
	if len(audit.Items) == 0 {
		t.Fatal("no execution audit")
	}
}

func TestApprovalExecutesWithDocker(t *testing.T) {
	dc := dockerClient(t)
	e := newEnv(t)
	admin := e.admin()
	admin2 := e.userWithRole(admin, "admin2", auth.RoleAdministrator)
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)
	name := uniqueName("c10-m9-restart")
	runBusybox(t, dc, name, nil, "sleep", "300")
	res := e.mcpTool(token, "container_stop", map[string]any{"environmentId": e.envID, "containerId": name})
	var created struct {
		ApprovalID string `json:"approvalId"`
	}
	_ = json.Unmarshal([]byte(res.Content[0].Text), &created)
	var a api.ApprovalRequest
	admin2.do("GET", "/approvals/"+created.ApprovalID, nil, &a)
	if !strings.Contains(a.Steps[0].Summary, name) {
		t.Fatalf("summary: %q", a.Steps[0].Summary)
	}
	if code := admin2.do("POST", "/approvals/"+created.ApprovalID+"/approve", api.ApprovalDecisionRequest{}, nil); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	a = e.waitApproval(admin, created.ApprovalID, finished)
	if a.Status != api.ApprovalStatusExecuted {
		t.Fatalf("executed: %+v", a.Steps)
	}
	insp, err := dc.ContainerInspect(context.Background(), name, client.ContainerInspectOptions{})
	if err != nil || insp.Container.State.Running {
		t.Fatalf("still running: %v", err)
	}
	var audit api.AuditPage
	admin.do("GET", "/audit?action=container.stop", nil, &audit)
	if len(audit.Items) == 0 || audit.Items[0].ActorType != api.AuditEventActorTypeAssistant {
		t.Fatalf("audit: %+v", audit.Items)
	}
}

func TestToolRedaction(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)
	secret := "s3cr3t-Wert-4711"
	compose := "services:\n  app:\n    image: busybox:1.37\n    labels:\n      note: \"" + secret + "\"\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: uniqueName("c10red"), Compose: compose}, &st); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	if code := admin.do("PUT", "/stacks/"+*st.Id+"/secrets/TOKEN", api.SetSecretRequest{Value: ptr(secret)}, nil); code != 200 {
		t.Fatalf("secret: %d", code)
	}
	e.h.invalidateSecretCache()
	res := e.mcpTool(token, "get_stack", map[string]any{"stackId": *st.Id})
	if res.IsError || strings.Contains(res.Content[0].Text, secret) || !strings.Contains(res.Content[0].Text, "[REDACTED]") ||
		!strings.Contains(res.Content[0].Text, "TOKEN") {
		t.Fatalf("get_stack: %s", res.Content[0].Text)
	}
}

// fakeProvider is a tiny Messages API: the first call asks for a tool,
// the second answers with text.
type fakeProvider struct {
	mu       sync.Mutex
	requests []map[string]any
	keys     []string
}

func (f *fakeProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/messages" || r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.requests = append(f.requests, body)
	f.keys = append(f.keys, r.Header.Get("x-api-key"))
	n := len(f.requests)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	msgs, _ := body["messages"].([]any)
	last, _ := msgs[len(msgs)-1].(map[string]any)
	lastText, _ := json.Marshal(last)
	switch {
	case strings.Contains(string(lastText), "tool_result"):
		_, _ = fmt.Fprintf(w, `{"id":"m%d","type":"message","role":"assistant","model":"fake","stop_reason":"end_turn",
			"content":[{"type":"text","text":"Es gibt eine Umgebung."}]}`, n)
	case strings.Contains(string(lastText), "neu starten"):
		_, _ = fmt.Fprintf(w, `{"id":"m%d","type":"message","role":"assistant","model":"fake","stop_reason":"tool_use",
			"content":[{"type":"text","text":"Ich beantrage den Neustart."},
			{"type":"tool_use","id":"tu_2","name":"container_restart","input":{"environmentId":"env-local","containerId":"web"}}]}`, n)
	default:
		_, _ = fmt.Fprintf(w, `{"id":"m%d","type":"message","role":"assistant","model":"fake","stop_reason":"tool_use",
			"content":[{"type":"thinking","thinking":"…","signature":"sig"},{"type":"tool_use","id":"tu_1","name":"list_environments","input":{}}]}`, n)
	}
}

func TestChatWithFakeProvider(t *testing.T) {
	fp := &fakeProvider{}
	prov := httptest.NewServer(fp)
	defer prov.Close()
	e := newEnvWith(t, func(o *Options) { o.AssistantPolicy = netguard.Policy{AllowPrivate: true} })
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer", auth.RoleViewer)
	op := e.userWithRole(admin, "op", auth.RoleOperator)

	askFirst(t, op)
	if code := viewer.do("GET", "/assistant/conversations", nil, nil); code != 403 {
		t.Fatalf("viewer chat: %d", code)
	}
	var conv api.Conversation
	if code := op.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if code := op.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Hallo"}, nil); code != 409 {
		t.Fatalf("without provider: %d", code)
	}
	var st api.AssistantStatus
	op.do("GET", "/assistant/status", nil, &st)
	if st.ChatConfigured || !st.Enabled {
		t.Fatalf("status: %+v", st)
	}
	key := "sk-fake-key-123456"
	model := "test-model"
	if code := op.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key}, nil); code != 403 {
		t.Fatalf("operator configures: %d", code)
	}
	var set api.AssistantSettings
	if code := admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key, ProviderUrl: &prov.URL, Model: &model}, &set); code != 200 ||
		!set.ApiKeySet {
		t.Fatalf("settings: %d %+v", code, set)
	}
	raw, _ := json.Marshal(set)
	if strings.Contains(string(raw), key) {
		t.Fatal("API key returned")
	}

	var added []api.ChatMessage
	if code := op.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Welche Umgebungen gibt es?"}, &added); code != 200 {
		t.Fatalf("send: %d", code)
	}
	// user, assistant(tool_use), user(tool_result), assistant(text)
	if len(added) != 4 || added[3].Blocks[0].Text == nil || *added[3].Blocks[0].Text != "Es gibt eine Umgebung." {
		t.Fatalf("messages: %+v", added)
	}
	tr := added[2].Blocks[0]
	if tr.Type != api.ChatBlockTypeToolResult || tr.ToolName == nil || *tr.ToolName != "list_environments" || tr.Output == nil ||
		!strings.Contains(*tr.Output, e.envID) {
		t.Fatalf("tool result: %+v", tr)
	}
	fp.mu.Lock()
	if len(fp.requests) != 2 || fp.keys[0] != key {
		t.Fatalf("provider calls: %d", len(fp.requests))
	}
	// Tools offered: the user's permissions ∩ the assistant role.
	tools, _ := fp.requests[0]["tools"].([]any)
	var names []string
	for _, tl := range tools {
		names = append(names, tl.(map[string]any)["name"].(string))
	}
	// Since 0.2.0 the assistant role manages jobs too; access control stays out.
	if all := strings.Join(names, ","); !strings.Contains(all, "container_restart") || !strings.Contains(all, "job_create") ||
		strings.Contains(all, "user_update") || strings.Contains(all, "role_binding_create") {
		t.Fatalf("tools: %v", names)
	}
	// The thinking block is sent back unchanged.
	second, _ := json.Marshal(fp.requests[1]["messages"])
	if !strings.Contains(string(second), `"signature":"sig"`) {
		t.Fatalf("thinking not replayed: %s", second)
	}
	fp.mu.Unlock()

	// A change tool creates an approval from the chat.
	if code := op.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Bitte web neu starten"}, &added); code != 200 {
		t.Fatalf("send 2: %d", code)
	}
	var approvalID string
	for _, m := range added {
		for _, b := range m.Blocks {
			if b.ApprovalId != nil {
				approvalID = *b.ApprovalId
			}
		}
	}
	if approvalID == "" {
		t.Fatalf("no approval: %+v", added)
	}
	var a api.ApprovalRequest
	if code := admin.do("GET", "/approvals/"+approvalID, nil, &a); code != 200 || a.Connection != api.ApprovalRequestConnectionChat ||
		a.ActorKind != api.ApprovalRequestActorKindAssistant || a.RequestedBy != "op" || a.ConversationId == nil || *a.ConversationId != conv.Id {
		t.Fatalf("approval: %d %+v", code, a)
	}
	if len(a.Steps) != 1 || a.Steps[0].Risk == nil || *a.Steps[0].Risk != api.PlanStepRiskMedium {
		t.Fatalf("step risk: %+v", a.Steps)
	}
	// The assistant's activity for the caller, without audit:read.
	var act []api.AuditEvent
	if code := op.do("GET", "/assistant/activity?limit=5", nil, &act); code != 200 || len(act) == 0 {
		t.Fatalf("activity: %d %d", code, len(act))
	}
	for _, ev := range act {
		if ev.ActorName != "assistant:o***" || deref(ev.ActorId) != userID(t, admin, "op") {
			t.Fatalf("foreign activity: %+v", ev)
		}
	}
	if code := viewer.do("GET", "/assistant/activity", nil, nil); code != 403 {
		t.Fatalf("viewer activity: %d", code)
	}
	var adminAct []api.AuditEvent
	if code := admin.do("GET", "/assistant/activity", nil, &adminAct); code != 200 || len(adminAct) != 0 {
		t.Fatalf("admin activity: %d %d", code, len(adminAct))
	}
	// Own chat plans may be approved by the requester (selfApproveChat, default on);
	// with the setting off, the requester's own chat request needs someone else.
	var own api.ApprovalRequest
	if code := op.do("GET", "/approvals/"+approvalID, nil, &own); code != 200 || !own.CanDecide {
		t.Fatalf("own chat plan not decidable by default: %d %+v", code, own.CannotDecideReason)
	}
	off := false
	if code := admin.do("PUT", "/assistant/rules", api.AssistantRulesUpdate{SelfApproveChat: &off}, nil); code != 200 {
		t.Fatalf("rules: %d", code)
	}
	if code := op.do("POST", "/approvals/"+approvalID+"/approve", api.ApprovalDecisionRequest{}, nil); code != 403 {
		t.Fatalf("own chat approval with setting off: %d", code)
	}

	var detail api.ConversationDetail
	if code := op.do("GET", "/assistant/conversations/"+conv.Id, nil, &detail); code != 200 || len(detail.Messages) != 8 {
		t.Fatalf("detail: %d %d", code, len(detail.Messages))
	}
	if code := admin.do("GET", "/assistant/conversations/"+conv.Id, nil, nil); code != 404 {
		t.Fatalf("foreign conversation: %d", code)
	}
	// Kill switch: chat refused, pending assistant requests cancelled.
	admin.do("PUT", "/assistant/enabled", api.SetAssistantEnabledJSONRequestBody{Enabled: false}, nil)
	if code := op.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Hallo"}, nil); code != 503 {
		t.Fatalf("chat while off: %d", code)
	}
	admin.do("GET", "/approvals/"+approvalID, nil, &a)
	if a.Status != api.ApprovalStatusCancelled {
		t.Fatalf("chat approval after kill switch: %s", a.Status)
	}
	if code := op.do("DELETE", "/assistant/conversations/"+conv.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}

func TestStepRisk(t *testing.T) {
	cases := []struct {
		tool, category string
		want           api.PlanStepRisk
	}{
		{"backup_run", catChange, api.PlanStepRiskLow},
		{"image_pull", catChange, api.PlanStepRiskLow},
		{"stack_deploy", catChange, api.PlanStepRiskMedium},
		{"container_restart", catChange, api.PlanStepRiskMedium},
		{"container_remove", catCritical, api.PlanStepRiskHigh},
		{"list_stacks", catRead, api.PlanStepRiskLow},
	}
	for _, c := range cases {
		if got := stepRisk(c.tool, c.category); got != c.want {
			t.Errorf("%s: %s, want %s", c.tool, got, c.want)
		}
	}
}

func TestChatProviderError(t *testing.T) {
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(401)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
	}))
	defer prov.Close()
	e := newEnvWith(t, func(o *Options) { o.AssistantPolicy = netguard.Policy{AllowPrivate: true} })
	admin := e.admin()
	key := "sk-wrong-key"
	model := "test-model"
	admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key, ProviderUrl: &prov.URL, Model: &model}, nil)
	var conv api.Conversation
	admin.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv)
	var er api.Error
	if code := admin.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Hallo"}, &er); code != 502 ||
		er.Code != "provider_error" {
		t.Fatalf("provider error: %d %+v", code, er)
	}
}
