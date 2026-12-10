package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
)

func TestHandbookAPI(t *testing.T) {
	e := newEnv(t)
	if code := e.client().do("GET", "/handbook", nil, nil); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer", auth.RoleViewer)

	var idx api.HandbookIndex
	if code := viewer.do("GET", "/handbook?lang=en", nil, &idx); code != 200 || idx.Lang != "en" || len(idx.Chapters) < 10 {
		t.Fatalf("index: %d %+v", code, idx)
	}
	var art api.HandbookArticle
	if code := viewer.do("GET", "/handbook/articles/backups/ziele", nil, &art); code != 200 || art.ChapterTitle != "Backups" ||
		!strings.Contains(art.Html, `id="sftp"`) || art.Next == nil || len(art.Related) == 0 {
		t.Fatalf("article: %d %+v", code, art)
	}
	if strings.Contains(art.Html, "<script") || strings.Contains(art.Html, " style=") {
		t.Fatal("unsafe article html")
	}
	if code := viewer.do("GET", "/handbook/articles/backups/gibts-nicht", nil, nil); code != 404 {
		t.Fatalf("missing article: %d", code)
	}
	var res api.HandbookSearchResult
	if code := viewer.do("GET", "/handbook/search?q=SFTP%20Backup%20Schl%C3%BCssel", nil, &res); code != 200 || len(res.Hits) == 0 {
		t.Fatalf("search: %d %+v", code, res)
	}
	if res.Hits[0].Chapter != "backups" || len(res.Glossary) == 0 || res.Glossary[0].Term != "SFTP" {
		t.Fatalf("search result: %+v", res)
	}
	marked := false
	for _, s := range res.Hits[0].Snippet {
		marked = marked || s.Match
	}
	if !marked {
		t.Fatalf("no highlight: %+v", res.Hits[0].Snippet)
	}

	if code := viewer.do("POST", "/handbook/feedback", api.HandbookFeedback{Ref: "backups/ziele", Helpful: true}, nil); code != 204 {
		t.Fatalf("feedback: %d", code)
	}
	if code := viewer.do("POST", "/handbook/feedback", api.HandbookFeedback{Ref: "nope/nope", Helpful: false}, nil); code != 404 {
		t.Fatalf("feedback unknown: %d", code)
	}
	var page api.AuditPage
	admin.do("GET", "/audit?action=handbook.feedback", nil, &page)
	if len(page.Items) != 1 || page.Items[0].ResourceId == nil || *page.Items[0].ResourceId != "backups/ziele" {
		t.Fatalf("audit: %+v", page.Items)
	}

	// Diagrams are served as images, nothing else from that path.
	resp, err := http.Get(e.srv.URL + "/handbook-assets/stack-de.svg")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/svg+xml" || !strings.Contains(string(body), "<svg") {
		t.Fatalf("asset: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	for _, p := range []string{"/handbook-assets/nope.svg", "/handbook-assets/../handbuch.go", "/handbook-assets/"} {
		resp, err := http.Get(e.srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Fatalf("%s: %d", p, resp.StatusCode)
		}
	}
}

func TestHandbookMCPTools(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	_, token := e.assistantBot(admin, "claude", auth.RoleAssistant)

	code, r := e.mcpCall(token, "tools/list", nil, 1)
	if code != 200 || r.Error != nil {
		t.Fatalf("tools/list: %d %+v", code, r.Error)
	}
	var list struct {
		Tools []struct {
			Name        string `json:"name"`
			Annotations struct {
				ReadOnlyHint bool `json:"readOnlyHint"`
			} `json:"annotations"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(r.Result, &list)
	found := 0
	for _, tl := range list.Tools {
		if (tl.Name == "handbook.search" || tl.Name == "handbook.read") && tl.Annotations.ReadOnlyHint {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("handbook tools: %+v", list.Tools)
	}

	res := e.mcpTool(token, "handbook.search", map[string]any{"query": "Storage Box SFTP"})
	var hits struct {
		Hits []struct {
			Ref string `json:"ref"`
			URL string `json:"url"`
		} `json:"hits"`
	}
	if res.IsError || json.Unmarshal([]byte(res.Content[0].Text), &hits) != nil || len(hits.Hits) == 0 ||
		!strings.HasPrefix(hits.Hits[0].Ref, "backups/") || !strings.Contains(hits.Hits[0].URL, "/handbook/backups/") {
		t.Fatalf("search: %s", res.Content[0].Text)
	}
	res = e.mcpTool(token, "handbook.read", map[string]any{"ref": "backups/ziele#sftp", "lang": "en"})
	var read struct {
		Section  string `json:"section"`
		Markdown string `json:"markdown"`
	}
	if res.IsError || json.Unmarshal([]byte(res.Content[0].Text), &read) != nil || read.Section != "Set up an SFTP target" ||
		!strings.HasPrefix(read.Markdown, "## Set up an SFTP target") {
		t.Fatalf("read: %s", res.Content[0].Text)
	}
	if res := e.mcpTool(token, "handbook.read", map[string]any{"ref": "backups/nope"}); !res.IsError {
		t.Fatalf("unknown article: %s", res.Content[0].Text)
	}
	if res := e.mcpTool(token, "handbook.search", map[string]any{"query": "x", "lang": "fr"}); !res.IsError {
		t.Fatalf("bad lang: %s", res.Content[0].Text)
	}
}

// handbookProvider asks for handbook_search once, then answers with a citation.
type handbookProvider struct {
	mu    sync.Mutex
	tools []string
}

func (f *handbookProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.tools = nil
	for _, tl := range body["tools"].([]any) {
		f.tools = append(f.tools, tl.(map[string]any)["name"].(string))
	}
	f.mu.Unlock()
	msgs, _ := body["messages"].([]any)
	last, _ := json.Marshal(msgs[len(msgs)-1])
	w.Header().Set("Content-Type", "application/json")
	if strings.Contains(string(last), "tool_result") {
		_, _ = fmt.Fprint(w, `{"id":"m2","type":"message","role":"assistant","model":"fake","stop_reason":"end_turn",
			"content":[{"type":"text","text":"Wähle SFTP [hb:backups/ziele#sftp]."}]}`)
		return
	}
	_, _ = fmt.Fprint(w, `{"id":"m1","type":"message","role":"assistant","model":"fake","stop_reason":"tool_use",
		"content":[{"type":"tool_use","id":"tu_1","name":"handbook_search","input":{"query":"SFTP"}}]}`)
}

func TestHandbookInChat(t *testing.T) {
	fp := &handbookProvider{}
	prov := httptest.NewServer(fp)
	defer prov.Close()
	e := newEnvWith(t, func(o *Options) { o.AssistantPolicy = netguard.Policy{AllowPrivate: true} })
	admin := e.admin()
	key, model := "sk-fake-key-123456", "test-model"
	if code := admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key, ProviderUrl: &prov.URL, Model: &model}, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	var conv api.Conversation
	admin.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv)
	var added []api.ChatMessage
	if code := admin.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "SFTP?"}, &added); code != 200 {
		t.Fatalf("send: %d", code)
	}
	fp.mu.Lock()
	tools := strings.Join(fp.tools, ",")
	fp.mu.Unlock()
	// The Messages API allows no dots in tool names.
	if !strings.Contains(tools, "handbook_search") || strings.Contains(tools, ".") {
		t.Fatalf("tools: %s", tools)
	}
	if len(added) != 4 || added[1].Blocks[0].ToolName == nil || *added[1].Blocks[0].ToolName != "handbook.search" {
		t.Fatalf("tool use: %+v", added)
	}
	tr := added[2].Blocks[0]
	if tr.ToolName == nil || *tr.ToolName != "handbook.search" || tr.IsError == nil || *tr.IsError || !strings.Contains(*tr.Output, "backups/ziele") {
		t.Fatalf("tool result: %+v", tr)
	}
	// Reloading the conversation shows the catalog's name as well.
	var detail api.ConversationDetail
	admin.do("GET", "/assistant/conversations/"+conv.Id, nil, &detail)
	if n := detail.Messages[2].Blocks[0].ToolName; n == nil || *n != "handbook.search" {
		t.Fatalf("stored name: %+v", detail.Messages[2].Blocks[0])
	}
}
