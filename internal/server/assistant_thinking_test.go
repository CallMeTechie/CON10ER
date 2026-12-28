package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// bindingProvider signs its thinking for the request that produced it, as
// the current models do: system prompt, tools and every message before the
// block. Any other request with that block is refused.
type bindingProvider struct {
	t        *testing.T
	requests int
	replayed int
	broken   []string
}

func (f *bindingProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		System   json.RawMessage `json:"system"`
		Tools    json.RawMessage `json:"tools"`
		Messages []struct {
			Role    string           `json:"role"`
			Content []map[string]any `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		f.t.Error(err)
	}
	f.requests++
	sum := sha256.New()
	_, _ = sum.Write(body.System)
	_, _ = sum.Write(body.Tools)
	sign := func() string { return hex.EncodeToString(sum.Sum(nil)) }
	w.Header().Set("Content-Type", "application/json")
	for i, m := range body.Messages {
		for k, b := range m.Content {
			if b["type"] == "thinking" {
				f.replayed++
				if b["signature"] != sign() {
					f.broken = append(f.broken, fmt.Sprintf("messages.%d.content.%d", i, k))
					w.WriteHeader(http.StatusBadRequest)
					_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":"messages.%d.content.%d: Invalid signature in thinking block. `+
						`The block is bound to a different conversation."}}`, i, k)
					return
				}
				continue
			}
			raw, _ := json.Marshal(b)
			_, _ = sum.Write([]byte(m.Role))
			_, _ = sum.Write(raw)
		}
	}
	think := fmt.Sprintf(`{"type":"thinking","thinking":"","signature":%q}`, sign())
	last := body.Messages[len(body.Messages)-1].Content
	if last[len(last)-1]["type"] == "tool_result" {
		_, _ = fmt.Fprintf(w, `{"model":"fake","stop_reason":"end_turn","content":[%s,{"type":"text","text":"Fertig."}]}`, think)
		return
	}
	_, _ = fmt.Fprintf(w, `{"model":"fake","stop_reason":"tool_use","content":[%s,{"type":"tool_use","id":"tu_%d","name":"list_environments","input":{}}]}`,
		think, f.requests)
}

// The page the person is on goes into the system prompt: changing the page
// between two messages must not make the provider refuse the conversation.
func TestChatThinkingAcrossPages(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.AssistantPolicy = netguard.Policy{AllowPrivate: true} })
	admin := e.admin()
	fp := &bindingProvider{t: t}
	srv := httptest.NewServer(fp)
	t.Cleanup(srv.Close)
	conv := dockChat(t, admin, admin, &scriptProvider{})
	key, model := "sk-fake", "test-model"
	if code := admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key, ProviderUrl: &srv.URL, Model: &model}, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	for _, page := range []string{"/", "/domains/dns", "/stacks"} {
		pc := []api.AssistantContextItem{{Kind: "page", Label: "Seite " + page, Path: ptr(page)}}
		if msgs := say(t, admin, conv, "Was siehst du?", &pc); len(msgs) != 4 {
			t.Fatalf("%s: %+v", page, msgs)
		}
	}
	if len(fp.broken) > 0 || fp.requests != 6 || fp.replayed != 3 {
		// Within a turn the thinking goes back with the tool result.
		t.Fatalf("refused %v, %d requests, %d thinking blocks", fp.broken, fp.requests, fp.replayed)
	}
}

func TestEarlierTurns(t *testing.T) {
	msg := func(role, c string) store.ChatMessage { return store.ChatMessage{Role: role, Content: c} }
	got := mergeRoles(earlierTurns([]store.ChatMessage{
		msg("user", `[{"type":"text","text":"a"}]`),
		msg("assistant", `[{"type":"thinking","signature":"x"}]`),
		msg("user", `[{"type":"text","text":"b"}]`),
		msg("assistant", `[{"type":"redacted_thinking","data":"x"},{"type":"tool_use","id":"1","name":"n","input":{"z":1,"a":2}}]`),
		msg("user", `[{"type":"tool_result","tool_use_id":"1","content":"thinking"}]`),
	}))
	want := []assistant.Message{
		{Role: "user", Content: json.RawMessage(`[{"type":"text","text":"a"},{"type":"text","text":"b"}]`)},
		{Role: "assistant", Content: json.RawMessage(`[{"type":"tool_use","id":"1","name":"n","input":{"z":1,"a":2}}]`)},
		{Role: "user", Content: json.RawMessage(`[{"type":"tool_result","tool_use_id":"1","content":"thinking"}]`)},
	}
	if a, b := asJSON(got), asJSON(want); strings.TrimSpace(a) != strings.TrimSpace(b) {
		t.Fatalf("got %s\nwant %s", a, b)
	}
}
