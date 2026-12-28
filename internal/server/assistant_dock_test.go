package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// scriptProvider is a Messages API that answers by the last user text:
// script returns the tool calls (name → input) for a text, nil for a plain
// answer. After a tool result it answers with text.
type scriptProvider struct {
	mu      sync.Mutex
	systems []string
	results []string
	script  func(text string) (string, map[string]any)
}

func (f *scriptProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/messages" {
		http.NotFound(w, r)
		return
	}
	var body struct {
		System   any `json:"system"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	sys, _ := json.Marshal(body.System)
	last := body.Messages[len(body.Messages)-1]
	f.mu.Lock()
	f.systems = append(f.systems, string(sys))
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if strings.Contains(string(last.Content), "tool_result") {
		f.mu.Lock()
		f.results = append(f.results, string(last.Content))
		f.mu.Unlock()
		_, _ = fmt.Fprint(w, `{"id":"m","type":"message","role":"assistant","model":"fake","stop_reason":"end_turn",
			"content":[{"type":"text","text":"Fertig."}]}`)
		return
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(last.Content, &blocks)
	text := ""
	for _, b := range blocks {
		text += b.Text
	}
	name, input := f.script(text)
	if name == "" {
		_, _ = fmt.Fprint(w, `{"id":"m","type":"message","role":"assistant","model":"fake","stop_reason":"end_turn",
			"content":[{"type":"text","text":"Verstanden."}]}`)
		return
	}
	in, _ := json.Marshal(input)
	_, _ = fmt.Fprintf(w, `{"id":"m","type":"message","role":"assistant","model":"fake","stop_reason":"tool_use",
		"content":[{"type":"tool_use","id":"tu_%d","name":%q,"input":%s}]}`, time.Now().UnixNano(), name, in)
}

func (f *scriptProvider) lastResult() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.results) == 0 {
		return ""
	}
	return f.results[len(f.results)-1]
}

// dockChat sets up a provider and a conversation of user c.
func dockChat(t *testing.T, admin, c *cl, fp *scriptProvider) string {
	t.Helper()
	prov := httptest.NewServer(fp)
	t.Cleanup(prov.Close)
	key, model := "sk-fake-dock", "test-model"
	if code := admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key, ProviderUrl: &prov.URL, Model: &model}, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	var conv api.Conversation
	if code := c.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv); code != 201 {
		t.Fatalf("conversation: %d", code)
	}
	return conv.Id
}

// askFirst sets the level of a person to "Immer fragen", for tests of plans
// that wait for approval.
func askFirst(t *testing.T, c *cl) {
	t.Helper()
	l := api.AutonomyLevel(autonomyAsk)
	if code := c.do("PUT", "/assistant/autonomy", api.AssistantAutonomyUpdate{Level: &l}, nil); code != 200 {
		t.Fatalf("level: %d", code)
	}
}

func say(t *testing.T, c *cl, conv, text string, pc *[]api.AssistantContextItem) []api.ChatMessage {
	t.Helper()
	var added []api.ChatMessage
	if code := c.do("POST", "/assistant/conversations/"+conv+"/messages", api.SendChatMessageJSONRequestBody{Text: text, Context: pc},
		&added); code != 200 {
		t.Fatalf("send %q: %d", text, code)
	}
	return added
}

func approvalIn(msgs []api.ChatMessage) string {
	for _, m := range msgs {
		for _, b := range m.Blocks {
			if b.ApprovalId != nil {
				return *b.ApprovalId
			}
		}
	}
	return ""
}

func TestAssistantDockContextVaultAndSecrets(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.AssistantPolicy = netguard.Policy{AllowPrivate: true} })
	admin := e.admin()
	op := e.userWithRole(admin, "op", auth.RoleOperator)
	viewer := e.userWithRole(admin, "viewer", auth.RoleViewer)
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: uniqueName("c10dock"),
		Compose: "services:\n  app:\n    image: busybox:1.37\n"}, &st); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	var entry api.VaultEntry
	kind := api.VaultKindSecret
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("smtp/kanzlei"), Kind: &kind, Value: ptr("smtp-geheim-1"),
		AiAccess: ptr(api.VaultAIAccess(store.VaultAIRead)), AiForBuiltin: ptr(true)}, &entry); code != 201 {
		t.Fatalf("vault entry: %d", code)
	}
	fp := &scriptProvider{script: func(text string) (string, map[string]any) {
		switch {
		case strings.Contains(text, "Tresor löschen"):
			return "vault_entry_delete", map[string]any{"entryId": entry.Id}
		case strings.Contains(text, "Löschplan"):
			return "propose_plan", map[string]any{"title": "Aufräumen", "steps": []map[string]any{
				{"tool": "vault_entry_delete", "arguments": map[string]any{"entryId": entry.Id}}}}
		case strings.Contains(text, "Tresor lesen"):
			return "vault_read", map[string]any{"entry": "smtp/kanzlei"}
		case strings.Contains(text, "Secret anlegen"):
			return "propose_plan", map[string]any{"title": "Mailversand", "steps": []map[string]any{
				{"tool": "stack_secret_set", "arguments": map[string]any{"stackId": *st.Id, "name": "SMTP_PASSWORD", "value": "$generate"}}}}
		case strings.Contains(text, "Tresor speichern"):
			return "vault_entry_create", map[string]any{"name": "app/token", "kind": "token", "value": "$generate"}
		case strings.Contains(text, "Stack weg"):
			return "stack_delete", map[string]any{"stackId": *st.Id, "down": false}
		}
		return "", nil
	}}
	conv := dockChat(t, admin, op, fp)
	askFirst(t, op)

	// The page context reaches the model and stays with the message.
	pc := []api.AssistantContextItem{{Kind: "stack", Label: "Stack nextcloud · compose.yaml", Id: st.Id, Section: ptr("compose")}}
	say(t, op, conv, "Was läuft hier?", &pc)
	fp.mu.Lock()
	sys := fp.systems[len(fp.systems)-1]
	fp.mu.Unlock()
	if !strings.Contains(sys, "Stack nextcloud · compose.yaml") || !strings.Contains(sys, *st.Id) {
		t.Fatalf("context not in system prompt: %s", sys)
	}
	var detail api.ConversationDetail
	op.do("GET", "/assistant/conversations/"+conv, nil, &detail)
	if detail.Messages[0].Context == nil || (*detail.Messages[0].Context)[0].Label != "Stack nextcloud · compose.yaml" {
		t.Fatalf("stored context: %+v", detail.Messages[0])
	}
	bad := []api.AssistantContextItem{{Kind: "Stack!", Label: "x"}}
	if code := op.do("POST", "/assistant/conversations/"+conv+"/messages", api.SendChatMessageJSONRequestBody{Text: "x", Context: &bad},
		nil); code != 400 {
		t.Fatalf("bad context: %d", code)
	}

	// Reading the Tresor keeps the value masked.
	say(t, op, conv, "Tresor lesen", nil)
	if r := fp.lastResult(); !strings.Contains(r, vaultMasked) || strings.Contains(r, "smtp-geheim-1") || !strings.Contains(r, `\"usableByAssistant\":true`) {
		t.Fatalf("vault_read: %s", r)
	}

	// Deleting from the Tresor is refused in the tool layer …
	say(t, op, conv, "Tresor löschen", nil)
	if r := fp.lastResult(); !strings.Contains(r, "assistant_vault_delete") || !strings.Contains(r, `"is_error":true`) {
		t.Fatalf("vault delete via tool: %s", r)
	}
	say(t, op, conv, "Löschplan", nil)
	if r := fp.lastResult(); !strings.Contains(r, "assistant_vault_delete") {
		t.Fatalf("vault delete via plan: %s", r)
	}
	// … and in the API handler, whatever reaches it as the assistant.
	u, err := e.db.GetUserByUsername(context.Background(), "op")
	if err != nil {
		t.Fatal(err)
	}
	g, err := e.auth.Grants(context.Background(), u, nil)
	if err != nil {
		t.Fatal(err)
	}
	actx := withAssistant(store.WithTenant(context.WithValue(context.Background(), ctxPrincipal, &principal{User: u, Grants: g}),
		store.DefaultTenantID), assistantCtx{Assistant: true, Connection: connChat})
	if _, err := e.h.DeleteVaultEntry(actx, api.DeleteVaultEntryRequestObject{EntryId: entry.Id}); !errors.Is(err, errAssistantVaultDelete) {
		t.Fatalf("handler delete as assistant: %v", err)
	}
	if code := admin.do("GET", "/vault/"+entry.Id, nil, nil); code != 200 {
		t.Fatalf("entry gone: %d", code)
	}

	// A secret step: generated by CON10ER, other sources chosen when approving.
	id := approvalIn(say(t, op, conv, "Secret anlegen", nil))
	if id == "" {
		t.Fatalf("no plan: %s", fp.lastResult())
	}
	var a api.ApprovalRequest
	op.do("GET", "/approvals/"+id, nil, &a)
	sec := a.Steps[0].Secret
	if sec == nil || sec.Source != api.PlanStepSecretSourceGenerated || sec.Name != "SMTP_PASSWORD" || a.Steps[0].Target == nil ||
		a.Steps[0].Target.Kind != api.PlanStepTargetKindStack || deref(a.Steps[0].Target.Section) != "secrets" {
		t.Fatalf("secret step: %+v %+v", sec, a.Steps[0].Target)
	}
	raw, _ := json.Marshal(a)
	var shown api.SecretValue
	if code := admin.do("POST", fmt.Sprintf("/approvals/%s/steps/1/secret", id), nil, &shown); code != 200 || len(shown.Value) != generatedSecretLen ||
		strings.Contains(string(raw), shown.Value) {
		t.Fatalf("reveal generated: %d %d", code, len(shown.Value))
	}
	if code := viewer.do("POST", fmt.Sprintf("/approvals/%s/steps/1/secret", id), nil, nil); code != 404 && code != 403 {
		t.Fatalf("viewer reveal: %d", code)
	}
	choice := []api.ApprovalSecretChoice{{Step: 1, Source: api.ApprovalSecretChoiceSourceVault, VaultEntryId: &entry.Id}}
	if code := op.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Secrets: &choice}, &a); code != 200 {
		t.Fatalf("approve with vault source: %d", code)
	}
	a = e.waitApproval(op, id, finished)
	if a.Status != api.ApprovalStatusExecuted {
		t.Fatalf("secret plan: %s %v", a.Status, a.Error)
	}
	var secrets []api.StackSecret
	admin.do("GET", "/stacks/"+*st.Id+"/secrets", nil, &secrets)
	if len(secrets) != 1 || secrets[0].VaultEntryId == nil || *secrets[0].VaultEntryId != entry.Id {
		t.Fatalf("stack secret: %+v", secrets)
	}

	// Storing a value in the Tresor: a new entry for the built-in assistant.
	id = approvalIn(say(t, op, conv, "Tresor speichern", nil))
	op.do("GET", "/approvals/"+id, nil, &a)
	if !strings.Contains(a.Steps[0].Summary, "app/token") || !strings.Contains(a.Steps[0].Summary, vaultMasked) {
		t.Fatalf("vault create step: %s", a.Steps[0].Summary)
	}
	op.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, nil)
	if a = e.waitApproval(op, id, finished); a.Status != api.ApprovalStatusExecuted {
		t.Fatalf("vault create: %s %v", a.Status, a.Error)
	}
	var list api.VaultOverview
	admin.do("GET", "/vault", nil, &list)
	found := false
	for _, v := range list.Entries {
		if v.Name == "app/token" && v.AiAccess == api.VaultAIAccess(store.VaultAIRead) && v.AiForBuiltin {
			found = true
		}
	}
	if !found {
		t.Fatalf("created entry: %+v", list)
	}

	// A dangerous step runs only with the typed name.
	id = approvalIn(say(t, op, conv, "Stack weg", nil))
	if id == "" {
		t.Fatalf("no delete plan: %s", fp.lastResult())
	}
	op.do("GET", "/approvals/"+id, nil, &a)
	var del api.PlanStep
	for _, s := range a.Steps {
		if s.Tool == "stack_delete" {
			del = s
		}
	}
	if deref(del.ConfirmName) != st.Name {
		t.Fatalf("confirm name: %+v", a.Steps)
	}
	if code := op.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 400 {
		t.Fatalf("approve without typed name: %d", code)
	}
	wrong := []string{"falsch"}
	if code := op.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Confirmations: &wrong}, nil); code != 400 {
		t.Fatalf("approve with wrong name: %d", code)
	}
	typed := []string{st.Name}
	if code := op.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{Confirmations: &typed}, nil); code != 200 {
		t.Fatalf("approve with typed name: %d", code)
	}
	if code := op.do("POST", "/approvals/"+id+"/pause", nil, nil); code != 409 && code != 200 {
		t.Fatalf("pause: %d", code)
	}
}

func TestPauseAt(t *testing.T) {
	steps := []planStep{{Number: 1, Status: stepSucceeded}, {Number: 2, Status: stepPending},
		{Number: 3, Status: stepPending, Auto: autoVerify, Bound: 2}}
	if !pauseAt(steps, 0) {
		t.Fatal("pause after step 1")
	}
	steps[1].Status = stepSucceeded
	if pauseAt(steps, 1) {
		t.Fatal("verify stays with its deploy")
	}
	if pauseAt(steps, 2) {
		t.Fatal("nothing after the last step")
	}
	if !isAssistantVaultDelete("vault_entry_delete") || !isAssistantVaultDelete("deleteVaultEntry") || isAssistantVaultDelete("vault_read") {
		t.Fatal("vault delete names")
	}
}

func TestAssistantDockStopAndUndo(t *testing.T) {
	dc := dockerClient(t)
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	oldTimeout, oldSettle, oldInterval, oldStable := verifyTimeout, verifySettle, verifyInterval, verifyStable
	verifyStable = 2 * time.Second
	verifyTimeout, verifySettle, verifyInterval = 30*time.Second, time.Second, 300*time.Millisecond
	t.Cleanup(func() {
		verifyTimeout, verifySettle, verifyInterval, verifyStable = oldTimeout, oldSettle, oldInterval, oldStable
	})
	e := newEnvWith(t, func(o *Options) { o.AssistantPolicy = netguard.Policy{AllowPrivate: true} })
	admin := e.admin()
	op := e.userWithRole(admin, "op", auth.RoleOperator)
	name := uniqueName("c10undo")
	t.Cleanup(func() {
		res, _ := dc.ContainerList(context.Background(), client.ContainerListOptions{All: true,
			Filters: client.Filters{}.Add("label", "com.docker.compose.project="+name)})
		for _, c := range res.Items {
			_, _ = dc.ContainerRemove(context.Background(), c.ID, client.ContainerRemoveOptions{Force: true})
		}
	})
	v1 := "services:\n  app:\n    image: busybox:1.37\n    command: [\"sleep\", \"300\"]\n"
	v2 := "services:\n  app:\n    image: busybox:1.37\n    command: [\"sleep\", \"301\"]\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: name, Compose: v1}, &st); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	admin.do("POST", "/stacks/"+*st.Id+"/deploy", api.DeployStackJSONRequestBody{}, nil)
	waitFor(t, func() bool {
		admin.do("GET", "/stacks/"+*st.Id, nil, &st)
		return st.ActiveRevision != nil && !deref(st.Busy)
	})
	fp := &scriptProvider{script: func(text string) (string, map[string]any) {
		if strings.Contains(text, "ändern") {
			return "propose_plan", map[string]any{"title": "Schlafzeit", "steps": []map[string]any{
				{"tool": "stack_update_draft", "arguments": map[string]any{"stackId": *st.Id, "compose": v2}},
				{"tool": "stack_deploy", "arguments": map[string]any{"stackId": *st.Id}}}}
		}
		return "", nil
	}}
	conv := dockChat(t, admin, op, fp)
	askFirst(t, op) // a person approves, stops and undoes
	id := approvalIn(say(t, op, conv, "Bitte ändern", nil))
	if id == "" {
		t.Fatalf("no plan: %s", fp.lastResult())
	}
	if code := op.do("POST", "/approvals/"+id+"/pause", nil, nil); code != 409 {
		t.Fatalf("pause before running: %d", code)
	}
	// "Nach diesem Schritt anhalten": stops after the draft step.
	e.h.requestPause(id)
	if code := op.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	a := e.waitApproval(op, id, finished)
	if a.Status != api.ApprovalStatusExecuted || len(a.Steps) != 1 || a.ContinuationId == nil {
		t.Fatalf("stopped plan: %s %d %v", a.Status, len(a.Steps), a.ContinuationId)
	}
	if a.Undo == nil || a.Undo.Available {
		t.Fatalf("undo of a draft-only plan: %+v", a.Undo)
	}
	var rest api.ApprovalRequest
	op.do("GET", "/approvals/"+*a.ContinuationId, nil, &rest)
	if rest.Status != api.ApprovalStatusPending || rest.Steps[0].Tool != "stack_deploy" || !rest.CanDecide {
		t.Fatalf("continuation: %s %+v", rest.Status, rest.Steps)
	}
	op.do("POST", "/approvals/"+rest.Id+"/approve", api.ApprovalDecisionRequest{}, nil)
	rest = e.waitApproval(op, rest.Id, finished)
	if rest.Status != api.ApprovalStatusExecuted {
		t.Fatalf("rest: %s %v %+v", rest.Status, rest.Error, rest.Steps)
	}
	if rest.Undo == nil || !rest.Undo.Available || deref(rest.Undo.Label) != fmt.Sprintf("Revision %d", *st.ActiveRevision) {
		t.Fatalf("undo offer: %+v %s %s", rest.Undo, deref(rest.Undo.Reason), rest.Steps[0].Result)
	}
	if rest.ApprovedBy == nil || *rest.ApprovedBy != "op" {
		t.Fatalf("approved by: %v", rest.ApprovedBy)
	}
	var u api.ApprovalUndo
	if code := op.do("POST", "/approvals/"+rest.Id+"/undo", nil, &u); code != 200 || deref(u.Reason) != "done" {
		t.Fatalf("undo: %d %+v", code, u)
	}
	waitFor(t, func() bool {
		var s api.StackDetail
		admin.do("GET", "/stacks/"+*st.Id, nil, &s)
		return !deref(s.Busy) && s.ActiveRevision != nil && *s.ActiveRevision > 2
	})
	var after api.StackDetail
	admin.do("GET", "/stacks/"+*st.Id, nil, &after)
	var rev api.StackRevision
	admin.do("GET", fmt.Sprintf("/stacks/%s/revisions/%d", *st.Id, *after.ActiveRevision), nil, &rev)
	if deref(rev.Compose) != v1 {
		t.Fatalf("undo deployed: %q", deref(rev.Compose))
	}
	if code := op.do("POST", "/approvals/"+rest.Id+"/undo", nil, nil); code != 409 {
		t.Fatalf("second undo: %d", code)
	}
	var audit api.AuditPage
	admin.do("GET", "/audit?action=approval.undo", nil, &audit)
	if len(audit.Items) == 0 || audit.Items[0].ActorName != "o***" {
		t.Fatalf("undo audit: %+v", audit.Items)
	}
}
