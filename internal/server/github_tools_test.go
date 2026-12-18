package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/github/githubtest"
	"github.com/callmetechie/con10er/internal/netguard"
)

const ghToken = "github_pat_11AAfakeTOKEN4711"

const shopCompose = "services:\n  shop:\n    image: ghcr.io/callmetechie/con10er-shop:0.1.4\n    restart: unless-stopped\n"

// githubEnv starts a fake GitHub and a server whose GitHub tools use it,
// with an entry "GitHub CallMeTechie (Token)" for the assistant and MCP.
func githubEnv(t *testing.T) (*env, *cl, *githubtest.Server, api.VaultEntry) {
	t.Helper()
	fake := githubtest.New(ghToken)
	t.Cleanup(fake.Close)
	fake.AddRepo("CallMeTechie/con10er-shop", "main", map[string]string{"compose.yaml": shopCompose, "README.md": "# Shop\n"})
	e := newEnvWith(t, func(o *Options) {
		o.GitHubAPIURL = fake.URL
		o.GitHubHTTP = fake.Client()
		o.AssistantPolicy = netguard.Policy{AllowPrivate: true}
	})
	host := strings.TrimPrefix(fake.URL, "http://")
	var gh api.VaultEntry
	admin := e.admin()
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("GitHub CallMeTechie (Token)"), Kind: ptr(api.VaultKind("git")),
		Value: ptr(ghToken), AiAccess: ptr(api.VaultAIAccess("write")), AiForBuiltin: ptr(true), AiForMcp: ptr(true),
		WriteNeedsApproval: ptr(true), Targets: &[]string{"github.com", host}}, &gh); code != 201 {
		t.Fatalf("entry: %d", code)
	}
	return e, admin, fake, gh
}

func usageLines(t *testing.T, c *cl, id string) []api.VaultUsageLine {
	t.Helper()
	var lines []api.VaultUsageLine
	if code := c.do("GET", "/vault/"+id+"/usage?limit=100", nil, &lines); code != 200 {
		t.Fatalf("usage: %d", code)
	}
	return lines
}

func TestGithubToolsMCP(t *testing.T) {
	e, admin, fake, gh := githubEnv(t)
	_, token := e.assistantBot(admin, "claude-code", auth.RoleAssistant)

	// The tools are offered to MCP clients.
	_, r := e.mcpCall(token, "tools/list", nil, 3)
	for _, n := range []string{toolGithubRepo, toolGithubFile, toolGithubPR, toolGithubStatus} {
		if !strings.Contains(string(r.Result), `"`+n+`"`) {
			t.Fatalf("tool %s missing", n)
		}
	}
	if strings.Contains(string(r.Result), toolGithubUpdate) {
		t.Fatal("internal step offered")
	}

	// Reads run at once; the token never shows.
	res := e.mcpTool(token, toolGithubRepo, map[string]any{})
	if res.IsError || !strings.Contains(res.Content[0].Text, "CallMeTechie/con10er-shop") || strings.Contains(res.Content[0].Text, ghToken) {
		t.Fatalf("repos: %+v", res)
	}
	res = e.mcpTool(token, toolGithubFile, map[string]any{"entry": "github callmetechie (token)", "repo": "CallMeTechie/con10er-shop", "path": "compose.yaml"})
	if res.IsError || !strings.Contains(res.Content[0].Text, "0.1.4") || !strings.Contains(res.Content[0].Text, `"mode":"read"`) {
		t.Fatalf("file: %+v", res)
	}

	// Writing to the default branch is refused and logged as blocked.
	res = e.mcpTool(token, toolGithubPR, map[string]any{"repo": "CallMeTechie/con10er-shop", "branch": "main", "title": "Direkt",
		"files": []map[string]any{{"path": "compose.yaml", "content": "x"}}})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "nur über Pull Request") {
		t.Fatalf("main: %+v", res)
	}
	lines := usageLines(t, admin, gh.Id)
	if lines[0].Outcome != "blocked" || lines[0].Mode != "write" || lines[0].ActorKind != "mcp" || lines[0].ActorName != "MCP · claude-code" ||
		deref(lines[0].ActorDetail) != "Dienstkonto" || !strings.Contains(lines[0].Action, "Direkt auf main") {
		t.Fatalf("blocked line: %+v", lines[0])
	}
	if len(fake.Writes()) != 0 {
		t.Fatal("wrote to GitHub")
	}

	// A pull request becomes a plan: branch, commit, pull request.
	res = e.mcpTool(token, toolGithubPR, map[string]any{"repo": "CallMeTechie/con10er-shop", "title": "Shop-Image auf 0.2.0",
		"body": "Neue Version", "reason": "Neue Version liegt auf ghcr.io",
		"files": []map[string]any{{"path": "compose.yaml", "replace": []map[string]string{{"old": "con10er-shop:0.1.4", "new": "con10er-shop:0.2.0"}}}}})
	if res.IsError {
		t.Fatalf("pr: %s", res.Content[0].Text)
	}
	var created struct {
		ApprovalID string `json:"approvalId"`
		Link       string `json:"link"`
		Message    string `json:"message"`
	}
	_ = json.Unmarshal([]byte(res.Content[0].Text), &created)
	if created.ApprovalID == "" || !strings.HasSuffix(created.Link, "/approvals/"+created.ApprovalID) ||
		!strings.Contains(created.Message, "Freigabe angefragt") {
		t.Fatalf("created: %s", res.Content[0].Text)
	}
	var a api.ApprovalRequest
	admin.do("GET", "/approvals/"+created.ApprovalID, nil, &a)
	if a.Title != "Pull Request in CallMeTechie/con10er-shop anlegen" || len(a.Steps) != 3 || a.Steps[0].Tool != toolGithubBranch ||
		a.Steps[1].Tool != toolGithubUpdate || a.Steps[2].Tool != toolGithubOpen || a.RequiredApprovals != 1 || deref(a.FourEyes) ||
		a.Connection != api.ApprovalRequestConnectionMcp {
		t.Fatalf("plan: %+v", a)
	}
	if v := a.Steps[1].Vault; v == nil || v.EntryName != gh.Name || deref(v.Branch) != "c10/shop-image-auf-0.2.0" || deref(v.Base) != "main" || !v.Write {
		t.Fatalf("step vault: %+v", a.Steps[1].Vault)
	}
	if d := deref(a.Steps[1].Diff); !strings.Contains(d, "-    image: ghcr.io/callmetechie/con10er-shop:0.1.4") ||
		!strings.Contains(d, "+    image: ghcr.io/callmetechie/con10er-shop:0.2.0") {
		t.Fatalf("diff: %q", d)
	}
	if a.Vault == nil || len(*a.Vault) != 1 || (*a.Vault)[0].Name != gh.Name || !(*a.Vault)[0].WriteNeedsApproval || (*a.Vault)[0].UsesToday < 3 {
		t.Fatalf("approval vault: %+v", a.Vault)
	}
	raw, _ := json.Marshal(a)
	if strings.Contains(string(raw), ghToken) {
		t.Fatal("token in approval")
	}
	if len(fake.Writes()) != 0 || len(fake.Branches("CallMeTechie/con10er-shop")) != 1 {
		t.Fatal("changed before approval")
	}

	// A person approves; CON10ER runs the steps with the token.
	if code := admin.do("POST", "/approvals/"+created.ApprovalID+"/approve", api.ApprovalDecisionRequest{}, nil); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	a = e.waitApproval(admin, created.ApprovalID, finished)
	if a.Status != api.ApprovalStatusExecuted {
		t.Fatalf("executed: %+v", a)
	}
	pulls := fake.Pulls()
	if len(pulls) != 1 || pulls[0].Head != "c10/shop-image-auf-0.2.0" || pulls[0].Base != "main" || pulls[0].Title != "Shop-Image auf 0.2.0" {
		t.Fatalf("pulls: %+v", pulls)
	}
	if c, _ := fake.File("CallMeTechie/con10er-shop", "main", "compose.yaml"); c != shopCompose {
		t.Fatal("main changed")
	}
	if w := fake.Writes(); len(w) != 1 || w[0].Branch != "c10/shop-image-auf-0.2.0" || !strings.Contains(w[0].Content, "0.2.0") {
		t.Fatalf("writes: %+v", w)
	}
	res3, _ := json.Marshal(a.Steps[2].Result)
	if !strings.Contains(string(res3), `"number":12`) || !strings.Contains(string(res3), "/pull/12") {
		t.Fatalf("result: %s", res3)
	}
	lines = usageLines(t, admin, gh.Id)
	if lines[0].Action != "Pull Request #12 in con10er-shop angelegt" || lines[0].Outcome != "ok" || lines[0].Mode != "write" ||
		deref(lines[0].Reason) != "freigegeben von admin" {
		t.Fatalf("done line: %+v", lines[0])
	}
	for _, l := range lines {
		raw, _ := json.Marshal(l)
		if strings.Contains(string(raw), ghToken) {
			t.Fatal("token in usage")
		}
	}
	// Status of the pull request (read).
	fake.Checks = "pending"
	res = e.mcpTool(token, toolGithubStatus, map[string]any{"repo": "CallMeTechie/con10er-shop", "number": 12})
	if res.IsError || !strings.Contains(res.Content[0].Text, `"checks":"pending"`) || !strings.Contains(res.Content[0].Text, `"state":"open"`) {
		t.Fatalf("status: %+v", res)
	}

	// The entry lists the AI tools that may use it.
	var refs api.VaultReferences
	admin.do("GET", "/vault/"+gh.Id+"/references", nil, &refs)
	if len(refs.AiTools) != 4 || refs.AiTools[3].Tool != toolGithubPR || !refs.AiTools[3].Approval {
		t.Fatalf("ai tools: %+v", refs.AiTools)
	}

	// Four eyes: the rule vault_write makes a second person approve.
	if code := admin.do("PUT", "/approval-rules/vault_write", api.ApprovalRuleInput{Enabled: true}, nil); code != 200 {
		t.Fatalf("rule: %d", code)
	}
	res = e.mcpTool(token, toolGithubPR, map[string]any{"repo": "CallMeTechie/con10er-shop", "title": "README", "branch": "readme",
		"files": []map[string]any{{"path": "README.md", "content": "# Shop\n\nNeu.\n"}}})
	_ = json.Unmarshal([]byte(res.Content[0].Text), &created)
	admin.do("GET", "/approvals/"+created.ApprovalID, nil, &a)
	if !deref(a.FourEyes) || deref(a.Rule) != "vault_write" || a.Steps[0].Vault == nil || deref(a.Steps[0].Vault.Branch) != "c10/readme" {
		t.Fatalf("four eyes: %+v", a)
	}
	admin.do("POST", "/approvals/"+created.ApprovalID+"/cancel", nil, nil)

	// Read only: writes are blocked before a plan is made.
	if code := admin.do("PATCH", "/vault/"+gh.Id, api.VaultEntryInput{AiAccess: ptr(api.VaultAIAccess("read"))}, nil); code != 200 {
		t.Fatalf("read only: %d", code)
	}
	res = e.mcpTool(token, toolGithubPR, map[string]any{"repo": "CallMeTechie/con10er-shop", "title": "x",
		"files": []map[string]any{{"path": "README.md", "content": "y"}}})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "nur Lesen erlaubt") {
		t.Fatalf("read only: %+v", res)
	}
	// GitHub errors never carry the token.
	fake.LeakToken = true
	res = e.mcpTool(token, toolGithubFile, map[string]any{"repo": "CallMeTechie/con10er-shop", "path": "missing.txt"})
	if !res.IsError || strings.Contains(res.Content[0].Text, ghToken) || !strings.Contains(res.Content[0].Text, "404") {
		t.Fatalf("leak: %+v", res)
	}
	lines = usageLines(t, admin, gh.Id)
	if lines[0].Outcome != "failed" || strings.Contains(deref(lines[0].Reason), ghToken) {
		t.Fatalf("failed line: %+v", lines[0])
	}
	// The assistant off for MCP: blocked.
	if code := admin.do("PATCH", "/vault/"+gh.Id, api.VaultEntryInput{AiForMcp: ptr(false)}, nil); code != 200 {
		t.Fatal("mcp off")
	}
	res = e.mcpTool(token, toolGithubRepo, map[string]any{"entry": gh.Id})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "MCP") {
		t.Fatalf("mcp off: %+v", res)
	}
}

// githubChatProvider asks for github.repo.read, then answers.
type githubChatProvider struct {
	mu sync.Mutex
	n  int
}

func (f *githubChatProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	msgs, _ := body["messages"].([]any)
	last, _ := json.Marshal(msgs[len(msgs)-1])
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.Contains(string(last), "tool_result"):
		_, _ = fmt.Fprintf(w, `{"id":"m%d","type":"message","role":"assistant","model":"fake","stop_reason":"end_turn","content":[{"type":"text","text":"Gelesen."}]}`, n)
	case strings.Contains(string(last), "PR"):
		_, _ = fmt.Fprintf(w, `{"id":"m%d","type":"message","role":"assistant","model":"fake","stop_reason":"tool_use","content":[
			{"type":"tool_use","id":"tu_2","name":"github_pull_request_create","input":{"repo":"CallMeTechie/con10er-shop","title":"Shop 0.2.0 %d",
			"files":[{"path":"compose.yaml","replace":[{"old":":0.1.4","new":":0.2.0"}]}]}}]}`, n, n)
	default:
		_, _ = fmt.Fprintf(w, `{"id":"m%d","type":"message","role":"assistant","model":"fake","stop_reason":"tool_use","content":[
			{"type":"tool_use","id":"tu_1","name":"github_repo_read","input":{"repo":"CallMeTechie/con10er-shop"}}]}`, n)
	}
}

func TestGithubToolsChat(t *testing.T) {
	e, admin, fake, gh := githubEnv(t)
	prov := httptest.NewServer(&githubChatProvider{})
	defer prov.Close()
	key, model := "sk-fake", "m"
	if code := admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key, ProviderUrl: &prov.URL, Model: &model}, nil); code != 200 {
		t.Fatal("settings")
	}
	op := e.userWithRole(admin, "marc", auth.RoleOperator)
	var conv api.Conversation
	op.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv)
	var added []api.ChatMessage
	if code := op.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Lies das Repo"}, &added); code != 200 {
		t.Fatalf("send: %d", code)
	}
	out := deref(added[2].Blocks[0].Output)
	if !strings.Contains(out, `"defaultBranch":"main"`) || strings.Contains(out, ghToken) {
		t.Fatalf("tool output: %s", out)
	}
	var used []api.ConversationVaultEntry
	if code := op.do("GET", "/assistant/conversations/"+conv.Id+"/vault", nil, &used); code != 200 || len(used) != 1 || used[0].Name != gh.Name ||
		used[0].Uses != 1 || used[0].Writes != 0 {
		t.Fatalf("conversation vault: %d %+v", code, used)
	}
	if code := admin.do("GET", "/assistant/conversations/"+conv.Id+"/vault", nil, nil); code != 404 {
		t.Fatalf("other person's conversation: %d", code)
	}
	lines := usageLines(t, admin, gh.Id)
	if lines[0].ActorKind != "assistant" || lines[0].ActorName != "KI-Assistent" || deref(lines[0].ActorDetail) != "Chat · marc" ||
		deref(lines[0].ResourceType) != "conversation" {
		t.Fatalf("chat line: %+v", lines[0])
	}

	// The person in the chat approves the pull request themselves.
	if code := op.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Mach einen PR"}, &added); code != 200 {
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
	var a api.ApprovalRequest
	if code := op.do("GET", "/approvals/"+approvalID, nil, &a); code != 200 || !a.CanDecide || a.Connection != api.ApprovalRequestConnectionChat {
		t.Fatalf("chat plan: %d %+v", code, a)
	}
	if code := op.do("POST", "/approvals/"+approvalID+"/approve", api.ApprovalDecisionRequest{}, nil); code != 200 {
		t.Fatalf("self approve: %d", code)
	}
	a = e.waitApproval(op, approvalID, finished)
	if a.Status != api.ApprovalStatusExecuted || len(fake.Pulls()) != 1 {
		t.Fatalf("executed: %+v", a)
	}
	lines = usageLines(t, admin, gh.Id)
	if deref(lines[0].Reason) != "im Chat freigegeben von marc" || lines[0].ActorName != "KI-Assistent" {
		t.Fatalf("approved line: %+v", lines[0])
	}
	if code := op.do("GET", "/assistant/conversations/"+conv.Id+"/vault", nil, &used); code != 200 || used[0].Writes != 3 {
		t.Fatalf("writes: %+v", used)
	}

	// With the rule vault_write on, the requester cannot approve alone.
	if code := admin.do("PUT", "/approval-rules/vault_write", api.ApprovalRuleInput{Enabled: true}, nil); code != 200 {
		t.Fatal("rule")
	}
	if code := op.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Noch ein PR"}, &added); code != 200 {
		t.Fatalf("send 3: %d", code)
	}
	approvalID = ""
	for _, m := range added {
		for _, b := range m.Blocks {
			if b.ApprovalId != nil {
				approvalID = *b.ApprovalId
			}
		}
	}
	op.do("GET", "/approvals/"+approvalID, nil, &a)
	if a.CanDecide || deref(a.CannotDecideReason) != "own_request" || !deref(a.FourEyes) {
		t.Fatalf("four eyes in chat: %+v", a)
	}
}
