package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

// sftpProvider proposes a plan for an SFTP backup target on the first
// message and answers with text after the tool result.
type sftpProvider struct {
	mu    sync.Mutex
	tools []string
}

func (f *sftpProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	if f.tools == nil {
		for _, t := range body["tools"].([]any) {
			f.tools = append(f.tools, t.(map[string]any)["name"].(string))
		}
	}
	f.mu.Unlock()
	msgs, _ := body["messages"].([]any)
	last, _ := json.Marshal(msgs[len(msgs)-1])
	w.Header().Set("Content-Type", "application/json")
	if strings.Contains(string(last), "tool_result") {
		_, _ = fmt.Fprint(w, `{"id":"m2","type":"message","role":"assistant","model":"fake","stop_reason":"end_turn",
			"content":[{"type":"text","text":"Der Plan wartet auf deine Freigabe."}]}`)
		return
	}
	_, _ = fmt.Fprint(w, `{"id":"m1","type":"message","role":"assistant","model":"fake","stop_reason":"tool_use",
		"content":[{"type":"tool_use","id":"tu_1","name":"propose_plan","input":{"title":"SFTP-Ziel storagebox-fsn einrichten",
		"steps":[{"tool":"backup_target_create","arguments":{"name":"storagebox-fsn","kind":"sftp","environmentId":"env-local",
			"config":{"host":"sftp.example.com","port":23,"user":"u412877","path":"/backups/con10er"}}},
		{"tool":"backup_target_init","arguments":{"repositoryId":"$result:1"}}]}}]}`)
}

func TestHumanStepsSFTPPlan(t *testing.T) {
	fp := &sftpProvider{}
	prov := httptest.NewServer(fp)
	defer prov.Close()
	fr, fh := &fakeRestic{repos: map[string]*fakeRepo{}}, newFakeHost()
	e := newEnvWith(t, func(o *Options) {
		o.AssistantPolicy = netguard.Policy{AllowPrivate: true}
		o.BackupExecutor = func(_ *client.Client, ex *backup.ContainerExecutor) restic.Executor { return fakeExec{f: fr, ex: ex} }
		o.BackupHost = func(*client.Client) backup.Host { return fh }
	})
	admin := e.admin()
	op := e.userWithRole(admin, "op", auth.RoleOperator)
	key, model := "sk-fake", "test-model"
	if code := admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key, ProviderUrl: &prov.URL, Model: &model}, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	// The assistant role does not manage backups by default: the admin
	// extends it.
	var role api.RoleDefinition
	admin.do("GET", "/roles/"+auth.RoleAssistant, nil, &role)
	perms := append(slices.Clone(role.Permissions), auth.PermBackupManage)
	if code := admin.do("PATCH", "/roles/"+auth.RoleAssistant, api.UpdateRoleRequest{Permissions: &perms}, nil); code != 200 {
		t.Fatalf("extend assistant role: %d", code)
	}

	var conv api.Conversation
	op.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv)
	var added []api.ChatMessage
	if code := op.do("POST", "/assistant/conversations/"+conv.Id+"/messages",
		api.SendChatMessageJSONRequestBody{Text: "Richte mir die Storage-Box per SFTP ein"}, &added); code != 200 {
		t.Fatalf("send: %d", code)
	}
	fp.mu.Lock()
	for _, want := range []string{"backup_target_create", "human_step", "backup_policy_update", "list_backup_targets"} {
		if !slices.Contains(fp.tools, want) {
			t.Errorf("tool %s not offered in the chat", want)
		}
	}
	fp.mu.Unlock()
	var id string
	for _, m := range added {
		for _, b := range m.Blocks {
			if b.ApprovalId != nil {
				id = *b.ApprovalId
			}
		}
	}
	if id == "" {
		t.Fatalf("no plan: %+v", added)
	}
	var a api.ApprovalRequest
	admin.do("GET", "/approvals/"+id, nil, &a)
	kinds := []string{}
	for _, s := range a.Steps {
		k := s.Tool
		if s.Human != nil {
			k += ":" + string(s.Human.Kind)
			if *s.Risk != api.PlanStepRiskHuman || deref(s.Actions) != 0 {
				t.Errorf("human step risk/actions: %+v", s)
			}
		}
		kinds = append(kinds, k)
	}
	want := []string{"human_step:secret", "human_step:host_key", "backup_target_create", "human_step:manual", "backup_target_init"}
	if !slices.Equal(kinds, want) || a.Actions == nil || *a.Actions != 2 {
		t.Fatalf("plan: %v actions %v", kinds, a.Actions)
	}
	if !strings.Contains(a.Steps[1].Summary, "sftp.example.com:23") || deref(a.Steps[1].Human.Detail) == "" {
		t.Fatalf("host key step: %+v", a.Steps[1])
	}

	// Approve all; the plan stops at the first step for a person.
	if code := admin.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, &a); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	a = e.waitApproval(admin, id, func(a api.ApprovalRequest) bool { return a.Status == api.ApprovalStatusWaiting })
	if a.Steps[0].Status != api.PlanStepStatusWaiting {
		t.Fatalf("not waiting at step 1: %+v", a.Steps[0])
	}
	// Service accounts and the assistant never complete them.
	_, token := e.assistantBot(admin, "bot", auth.RoleAdministrator)
	bot := e.client()
	bot.bearer = token
	if code := bot.do("POST", "/approvals/"+id+"/steps/1/complete", api.ApprovalStepCompletion{Secret: ptr("x")}, nil); code != 403 && code != 404 {
		t.Fatalf("service account completes: %d", code)
	}
	// Wrong step, missing value.
	if code := op.do("POST", "/approvals/"+id+"/steps/2/complete", api.ApprovalStepCompletion{}, nil); code != 409 {
		t.Fatalf("not the waiting step: %d", code)
	}
	if code := op.do("POST", "/approvals/"+id+"/steps/1/complete", api.ApprovalStepCompletion{}, nil); code != 400 {
		t.Fatalf("without secret: %d", code)
	}
	var mine api.ApprovalRequest
	op.do("GET", "/approvals/"+id, nil, &mine)
	if mine.Steps[0].Human.CanComplete == nil || !*mine.Steps[0].Human.CanComplete {
		t.Fatalf("requester cannot complete: %+v", mine.Steps[0].Human)
	}
	const password = "restic passphrase 4711"
	if code := op.do("POST", "/approvals/"+id+"/steps/1/complete", api.ApprovalStepCompletion{Secret: ptr(password)}, nil); code != 200 {
		t.Fatalf("complete secret: %d", code)
	}
	a = e.waitApproval(admin, id, func(a api.ApprovalRequest) bool {
		return a.Status == api.ApprovalStatusWaiting && a.Steps[1].Status == api.PlanStepStatusWaiting
	})
	hostKey, fingerprint := testHostKey(t)
	if code := op.do("POST", "/approvals/"+id+"/steps/2/complete", api.ApprovalStepCompletion{HostKey: ptr("nonsense")}, nil); code != 400 {
		t.Fatalf("bad host key: %d", code)
	}
	if code := op.do("POST", "/approvals/"+id+"/steps/2/complete", api.ApprovalStepCompletion{HostKey: &hostKey}, nil); code != 200 {
		t.Fatalf("confirm host key: %d", code)
	}
	a = e.waitApproval(admin, id, func(a api.ApprovalRequest) bool {
		return a.Status == api.ApprovalStatusWaiting && a.Steps[3].Status == api.PlanStepStatusWaiting || finished(a)
	})
	if a.Steps[2].Status != api.PlanStepStatusSucceeded || deref(a.Steps[1].Human.Fingerprint) != fingerprint ||
		deref(a.Steps[1].Human.CompletedBy) != "op" {
		t.Fatalf("after host key: %+v", a)
	}
	var repos []api.BackupRepository
	admin.do("GET", "/backup-repositories", nil, &repos)
	if len(repos) != 1 || repos[0].HostKey == nil || repos[0].HostKey.Fingerprint != fingerprint || !repos[0].SecretFields["password"] ||
		!repos[0].SecretFields["sshPrivateKey"] || deref(repos[0].Config.SshPublicKey) == "" || repos[0].InitializedAt != nil {
		t.Fatalf("repository: %+v", repos)
	}
	// The secret never shows up in the plan, the API or the audit log.
	r, _ := e.h.opts.Store.GetApproval(context.Background(), id)
	raw, _ := json.Marshal(a)
	var audit api.AuditPage
	admin.do("GET", "/audit?limit=500", nil, &audit)
	araw, _ := json.Marshal(audit)
	if strings.Contains(r.Plan, password) || strings.Contains(string(raw), password) || strings.Contains(string(araw), password) {
		t.Fatal("secret leaked")
	}
	if code := op.do("POST", "/approvals/"+id+"/steps/4/complete", api.ApprovalStepCompletion{Comment: ptr("eingetragen")}, nil); code != 200 {
		t.Fatalf("complete manual: %d", code)
	}
	a = e.waitApproval(admin, id, finished)
	if a.Status != api.ApprovalStatusExecuted {
		t.Fatalf("plan: %s %v", a.Status, a.Error)
	}
	admin.do("GET", "/backup-repositories", nil, &repos)
	if repos[0].InitializedAt == nil {
		t.Fatalf("not initialized: %+v", repos[0])
	}
}

func TestToolSecretsSealedAndOwnPrivileges(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	sa, token := e.assistantBot(admin, "codex", auth.RoleAdministrator)
	// Platform tools (hosts, registries, updates) need a global binding (M35).
	if code := admin.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeUser, SubjectId: sa.Id,
		Role: auth.RoleAdministrator, Scope: ptr(api.CreateRoleBindingRequestScopeGlobal)}, nil); code != 201 {
		t.Fatalf("global binding: %d", code)
	}

	// MCP: tools/list carries the new tools with their schema.
	_, r := e.mcpCall(token, "tools/list", map[string]any{}, 2)
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(r.Result, &list)
	names := map[string]map[string]any{}
	for _, tl := range list.Tools {
		names[tl.Name] = tl.InputSchema
	}
	for _, want := range []string{"registry_credential_create", "notification_channel_create", "schedule_create", "backup_target_create",
		"environment_create", "human_step", "server_update_apply", "group_member_add", "list_users"} {
		if names[want] == nil {
			t.Errorf("tool %s missing", want)
		}
	}
	if p, _ := names["registry_credential_create"]["properties"].(map[string]any); p["host"] == nil || p["reason"] == nil {
		t.Fatalf("schema: %+v", names["registry_credential_create"])
	}

	// Read tool through the API in-process.
	res := e.mcpTool(token, "list_registry_credentials", nil)
	if res.IsError || strings.TrimSpace(res.Content[0].Text) != "[]" {
		t.Fatalf("list_registry_credentials: %+v", res)
	}
	// A secret in the arguments is sealed in the plan.
	const pw = "glpat-very-secret-token"
	res = e.mcpTool(token, "registry_credential_create", map[string]any{"host": "registry.example.com", "username": "ci", "password": pw})
	if res.IsError || strings.Contains(res.Content[0].Text, pw) {
		t.Fatalf("create: %+v", res)
	}
	var out struct {
		ApprovalID string `json:"approvalId"`
	}
	_ = json.Unmarshal([]byte(res.Content[0].Text), &out)
	var a api.ApprovalRequest
	admin.do("GET", "/approvals/"+out.ApprovalID, nil, &a)
	raw, _ := json.Marshal(a)
	stored, _ := e.h.opts.Store.GetApproval(context.Background(), out.ApprovalID)
	if strings.Contains(string(raw), pw) || strings.Contains(stored.Plan, pw) || a.Steps[0].Arguments["password"] != "[versiegelt]" ||
		!strings.Contains(a.Steps[0].Summary, "registry.example.com") {
		t.Fatalf("plan: %s", raw)
	}
	other := e.platformAdmin(admin, "approver")
	if code := other.do("POST", "/approvals/"+a.Id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	if a.RequiredApprovals != 1 || a.Level != api.ApprovalLevelChange {
		t.Fatalf("level: %+v", a)
	}
	a = e.waitApproval(admin, a.Id, finished)
	if a.Status != api.ApprovalStatusExecuted {
		t.Fatalf("run: %s %v %+v", a.Status, a.Error, a.Steps)
	}
	creds, _ := e.h.opts.Store.ListRegistryCredentials(context.Background())
	if len(creds) != 1 || creds[0].Host != "registry.example.com" || len(creds[0].Secret) == 0 {
		t.Fatalf("credential: %+v", creds)
	}

	// Never the own privileges.
	var g api.Group
	admin.do("POST", "/groups", api.GroupRequest{Name: "ops"}, &g)
	res = e.mcpTool(token, "group_member_add", map[string]any{"groupId": g.Id, "userId": sa.Id})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "own_privileges") {
		t.Fatalf("own group: %+v", res)
	}
	res = e.mcpTool(token, "role_binding_create", map[string]any{"subjectType": "user", "subjectId": sa.Id, "role": "administrator"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "own_privileges") {
		t.Fatalf("own binding: %+v", res)
	}
	res = e.mcpTool(token, "user_update", map[string]any{"userId": sa.Id, "role": "administrator"})
	if !res.IsError {
		t.Fatalf("own user: %+v", res)
	}
	// Unknown arguments and dropped fields are refused.
	res = e.mcpTool(token, "user_update", map[string]any{"userId": "x", "password": "y"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "Unbekanntes Argument") {
		t.Fatalf("dropped field: %+v", res)
	}

	// A human step proposed over MCP: visible in the plan status.
	res = e.mcpTool(token, "propose_plan", map[string]any{"title": "Agent-Host", "steps": []any{
		map[string]any{"tool": "environment_create", "arguments": map[string]any{"name": "edge-01", "connection": "agent"}},
	}})
	if res.IsError || !strings.Contains(res.Content[0].Text, "DU") {
		t.Fatalf("plan with human step: %+v", res)
	}
	_ = json.Unmarshal([]byte(res.Content[0].Text), &out)
	res = e.mcpTool(token, "get_approval", map[string]any{"approvalId": out.ApprovalID})
	if res.IsError || !strings.Contains(res.Content[0].Text, `"kind":"manual"`) || !strings.Contains(res.Content[0].Text, "/hosts/new?enroll={id}") {
		t.Fatalf("get_approval: %s", res.Content[0].Text)
	}
	stored, _ = e.h.opts.Store.GetApproval(context.Background(), out.ApprovalID)
	if stored.Status != store.ApprovalPending {
		t.Fatalf("status: %s", stored.Status)
	}
}
