package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// TestOAuthAutomaticAccount: without a chosen account, the client gets its
// own account, created once and reused on the next connection.
func TestOAuthAutomaticAccount(t *testing.T) {
	c := newCIMDServer(t)
	e := newOAuthEnv(t, c, true)
	admin := e.admin()
	clientID := c.clientID()
	p := newPKCE()

	loc := e.authorize(admin, e.authorizeURL(clientID, testRedirect, p, nil))
	var req api.OAuthConsentRequest
	admin.do("GET", "/oauth/requests/"+loc.Query().Get("request"), nil, &req)
	if req.AutoAccount != "test-client" || req.Access != api.AssistantAccessPropose {
		t.Fatalf("consent: %+v", req)
	}
	tr := e.exchange(clientID, e.consent(admin, clientID, p, api.OAuthApproveRequest{}), p)
	tr2 := e.exchange(clientID, e.consent(admin, clientID, p, api.OAuthApproveRequest{}), p)
	var grants []api.OAuthGrant
	admin.do("GET", "/oauth/grants", nil, &grants)
	if len(grants) != 2 || grants[0].ServiceAccountName != "test-client" || grants[1].ServiceAccountId != grants[0].ServiceAccountId {
		t.Fatalf("grants: %+v", grants)
	}
	for _, at := range []string{tr.AccessToken, tr2.AccessToken} {
		if code, _ := e.mcpCall(at, "ping", nil, 1); code != 200 {
			t.Fatalf("mcp: %d", code)
		}
	}
	var sa api.User
	admin.do("GET", "/service-accounts/"+grants[0].ServiceAccountId, nil, &sa)
	if sa.Role != auth.RoleAssistant || sa.DisplayName != "Test Client" {
		t.Fatalf("account: %+v", sa)
	}
}

func TestProgramAccessAndRights(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	op := e.userWithRole(admin, "op", auth.RoleOperator)
	if code := op.do("POST", "/assistant/access", api.AssistantProgramAccessRequest{Program: api.AssistantProgramClaudeCode}, nil); code != 403 {
		t.Fatalf("operator: %d", code)
	}
	var a1, a2 api.AssistantProgramAccess
	if code := admin.do("POST", "/assistant/access", api.AssistantProgramAccessRequest{Program: api.AssistantProgramClaudeCode}, &a1); code != 201 ||
		!strings.HasPrefix(a1.Secret, "c10t_") || a1.AccountName != "claude-code" || time.Until(a1.ExpiresAt) < 89*24*time.Hour {
		t.Fatalf("access: %d %+v", code, a1)
	}
	admin.do("POST", "/assistant/access", api.AssistantProgramAccessRequest{Program: api.AssistantProgramClaudeCode}, &a2)
	if a2.AccountName != "claude-code" || a2.TokenId == a1.TokenId {
		t.Fatalf("second access: %+v", a2)
	}
	var list []api.AssistantProgramToken
	if code := admin.do("GET", "/assistant/access", nil, &list); code != 200 || len(list) != 2 || list[0].Program != api.AssistantProgramClaudeCode {
		t.Fatalf("list: %d %+v", code, list)
	}

	// Default: read and propose. The tool list has changing tools.
	if !hasTool(e, a1.Secret, "container_restart") {
		t.Fatal("propose: no change tools")
	}
	// Read only and one host.
	if err := e.db.CreateEnvironment(t.Context(), store.Environment{ID: "env-other", Name: "other", Kind: store.EnvironmentLocal,
		DockerHost: "unix:///nonexistent.sock", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	read := api.AssistantAccessRead
	envs := []string{e.envID}
	var set api.AssistantSettings
	if code := admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{Access: &read, EnvironmentIds: &envs}, &set); code != 200 ||
		set.Access != read || len(set.EnvironmentIds) != 1 {
		t.Fatalf("settings: %d %+v", code, set)
	}
	if hasTool(e, a1.Secret, "container_restart") {
		t.Fatal("read only: change tool still offered")
	}
	res := e.mcpTool(a1.Secret, "list_environments", nil)
	if strings.Contains(res.Content[0].Text, "env-other") || !strings.Contains(res.Content[0].Text, e.envID) {
		t.Fatalf("host limit: %s", res.Content[0].Text)
	}
	// The REST API with the token follows the same limits.
	var hosts []api.Environment
	e.withToken(a1.Secret).do("GET", "/environments", nil, &hosts)
	if len(hosts) != 1 || hosts[0].Id != e.envID {
		t.Fatalf("rest hosts: %+v", hosts)
	}
	bad := []string{"nope"}
	if code := admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{EnvironmentIds: &bad}, nil); code != 400 {
		t.Fatalf("unknown host: %d", code)
	}
}

func hasTool(e *env, token, name string) bool {
	e.t.Helper()
	code, r := e.mcpCall(token, "tools/list", nil, 1)
	if code != 200 {
		e.t.Fatalf("tools/list: %d", code)
	}
	var out struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(r.Result, &out)
	for _, tl := range out.Tools {
		if tl.Name == name {
			return true
		}
	}
	return false
}

func TestAssistantHousekeeping(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	var a api.AssistantProgramAccess
	admin.do("POST", "/assistant/access", api.AssistantProgramAccessRequest{Program: api.AssistantProgramCodex}, &a)
	ctx := t.Context()
	now := time.Now().UTC()
	// Expires in 3 days: one reminder.
	if _, err := e.db.ExecContext(ctx, sqlFor(e.db, `UPDATE api_tokens SET expires_at = ?`), now.Add(72*time.Hour).UnixMicro()); err != nil {
		t.Fatal(err)
	}
	e.h.assistantHousekeeping(ctx, now)
	acc, err := e.db.ListAssistantAccounts(ctx)
	if err != nil || len(acc) != 1 || acc[0].RemindedAt == nil {
		t.Fatalf("reminder: %+v %v", acc, err)
	}
	// A manual service account without tokens is never touched.
	admin.do("POST", "/service-accounts", api.CreateServiceAccountRequest{Name: "manual", Role: auth.RoleAssistant}, nil)
	// 30 days after the token expired the automatic account goes away.
	later := now.Add(72*time.Hour + 31*24*time.Hour)
	if _, err := e.db.ExecContext(ctx, sqlFor(e.db, `UPDATE assistant_accounts SET created_at = ?`), now.Add(-60*24*time.Hour).UnixMicro()); err != nil {
		t.Fatal(err)
	}
	e.h.assistantHousekeeping(ctx, later)
	var list []api.User
	admin.do("GET", "/service-accounts", nil, &list)
	if len(list) != 1 || list[0].Username != "manual" {
		t.Fatalf("after cleanup: %+v", list)
	}
	var audit api.AuditPage
	admin.do("GET", "/audit?action=assistant.access.cleanup", nil, &audit)
	if len(audit.Items) != 1 {
		t.Fatalf("cleanup audit: %+v", audit.Items)
	}
	// Recreating works (idempotent creation after cleanup).
	if code := admin.do("POST", "/assistant/access", api.AssistantProgramAccessRequest{Program: api.AssistantProgramCodex}, &a); code != 201 || a.AccountName != "codex" {
		t.Fatalf("recreate: %d %+v", code, a)
	}
}
