package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

const (
	// maxChatRounds bounds the model calls of one chat turn.
	maxChatRounds = 8
	maxChatText   = 16000

	defaultConversationTitle = "Neue Unterhaltung"
)

var (
	errAssistantNotConfigured = errStatus(http.StatusConflict, "assistant_not_configured",
		"Für den Chat sind kein Modell-Anbieter oder kein Modell eingerichtet (Einstellungen → KI-Assistent)")
	errConversationBusy = errStatus(http.StatusConflict, "busy", "In dieser Unterhaltung läuft bereits eine Antwort")
)

// chatUser returns the principal for the chat: a signed-in person (no API
// token) holding assistant:use.
func chatUser(ctx context.Context) (*principal, error) {
	p, err := require(ctx, auth.PermAssistantUse)
	if err != nil {
		return nil, err
	}
	if p.Token != nil {
		return nil, errSessionRequired
	}
	return p, nil
}

func (h *handlers) ownConversation(ctx context.Context, p *principal, id string) (store.Conversation, error) {
	c, err := h.opts.Store.GetConversation(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && c.UserID != p.User.ID) {
		return store.Conversation{}, errNotFound
	}
	return c, err
}

func toAPIConversation(c store.Conversation) api.Conversation {
	return api.Conversation{Id: c.ID, Title: c.Title, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
}

func (h *handlers) ListConversations(ctx context.Context, _ api.ListConversationsRequestObject) (api.ListConversationsResponseObject, error) {
	p, err := chatUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListConversations(ctx, p.User.ID, 200)
	if err != nil {
		return nil, err
	}
	out := make(api.ListConversations200JSONResponse, 0, len(list))
	for _, c := range list {
		out = append(out, toAPIConversation(c))
	}
	return out, nil
}

func (h *handlers) CreateConversation(ctx context.Context, req api.CreateConversationRequestObject) (api.CreateConversationResponseObject, error) {
	p, err := chatUser(ctx)
	if err != nil {
		return nil, err
	}
	title := ""
	if req.Body != nil && req.Body.Title != nil {
		title = strings.TrimSpace(*req.Body.Title)
	}
	if title == "" {
		title = defaultConversationTitle
	}
	now := time.Now().UTC()
	c := store.Conversation{ID: uuid.NewString(), UserID: p.User.ID, Title: truncRunes(title, 120), CreatedAt: now, UpdatedAt: now}
	if err := h.opts.Store.CreateConversation(ctx, c); err != nil {
		return nil, err
	}
	return api.CreateConversation201JSONResponse(toAPIConversation(c)), nil
}

func (h *handlers) GetConversation(ctx context.Context, req api.GetConversationRequestObject) (api.GetConversationResponseObject, error) {
	p, err := chatUser(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.ownConversation(ctx, p, req.ConversationId)
	if err != nil {
		return nil, err
	}
	msgs, err := h.opts.Store.ListChatMessages(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	h.assistant.mu.Lock()
	busy := h.assistant.busy[c.ID]
	h.assistant.mu.Unlock()
	return api.GetConversation200JSONResponse{Id: c.ID, Title: c.Title, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
		Busy: busy, Messages: toAPIChatMessages(msgs, nil)}, nil
}

func (h *handlers) DeleteConversation(ctx context.Context, req api.DeleteConversationRequestObject) (api.DeleteConversationResponseObject, error) {
	p, err := chatUser(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.ownConversation(ctx, p, req.ConversationId)
	if err != nil {
		return nil, err
	}
	h.assistant.mu.Lock()
	busy := h.assistant.busy[c.ID]
	h.assistant.mu.Unlock()
	if busy {
		return nil, errConversationBusy
	}
	if err := h.opts.Store.DeleteConversation(ctx, c.ID); err != nil {
		return nil, err
	}
	return api.DeleteConversation204Response{}, nil
}

// chatSystemPrompt is the system prompt of the built-in chat.
func chatSystemPrompt(user string) string {
	return assistantInstructions + `
- Du sprichst mit ` + user + ` in der Weboberfläche von CON10ER. Antworte knapp und auf Deutsch, außer der Mensch
  schreibt in einer anderen Sprache. Nutze Werkzeuge, statt zu raten.
- Nach einem ändernden Werkzeug: Nenne die Freigabe-ID und dass die Aktion unter „Freigaben“ entschieden wird.
- Quellen aus dem Handbuch zitierst du im Chat als [hb:kapitel/artikel#abschnitt] direkt hinter der Aussage (ref aus
  handbook.search oder handbook.read, ohne Link). Die Oberfläche macht daraus nummerierte Quellen.
Heute ist ` + time.Now().UTC().Format("2006-01-02") + `.`
}

// SendChatMessage runs one chat turn: the user message, then model calls
// and read tools until the model answers (at most maxChatRounds calls).
// Returns the messages added by this turn.
func (h *handlers) SendChatMessage(ctx context.Context, req api.SendChatMessageRequestObject) (api.SendChatMessageResponseObject, error) {
	p, err := chatUser(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil || strings.TrimSpace(req.Body.Text) == "" {
		return nil, badRequest("Nachricht fehlt")
	}
	text := strings.TrimSpace(req.Body.Text)
	if utf8.RuneCountInString(text) > maxChatText {
		return nil, badRequest("Nachricht ist zu lang")
	}
	c, err := h.ownConversation(ctx, p, req.ConversationId)
	if err != nil {
		return nil, err
	}
	if !h.assistantEnabled(ctx) {
		return nil, errAssistantDisabled
	}
	key, err := h.providerKey(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := h.assistantConfig(ctx)
	if err != nil {
		return nil, err
	}
	if key == "" || cfg.Model == "" {
		return nil, errAssistantNotConfigured
	}
	s := h.assistant
	s.mu.Lock()
	if s.busy[c.ID] {
		s.mu.Unlock()
		return nil, errConversationBusy
	}
	s.busy[c.ID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.busy, c.ID)
		s.mu.Unlock()
	}()

	// The assistant acts with the user's permissions limited to what the
	// assistant role may do.
	ag, err := h.assistantRoleGrants(ctx)
	if err != nil {
		return nil, err
	}
	cp := *p
	if cp.Grants, err = h.limitAssistant(ctx, p.Grants.Intersect(ag)); err != nil {
		return nil, err
	}
	actx := withAssistant(context.WithValue(ctx, ctxPrincipal, &cp),
		assistantCtx{Assistant: true, Connection: connChat, Conversation: c.ID})
	actx, cancel := context.WithTimeout(actx, 10*time.Minute)
	defer cancel()

	history, err := h.opts.Store.ListChatMessages(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	if len(history) == 0 && c.Title == defaultConversationTitle {
		// The first message names the conversation.
		title := strings.Join(strings.Fields(text), " ")
		if err := h.opts.Store.SetConversationTitle(ctx, c.ID, truncRunes(title, 80)); err != nil {
			return nil, err
		}
		c.Title = truncRunes(title, 80)
	}
	var firstSeq int64 = 1
	if n := len(history); n > 0 {
		firstSeq = history[n-1].Seq + 1
	}
	msgs := make([]assistant.Message, 0, len(history)+4)
	for _, m := range history {
		msgs = append(msgs, assistant.Message{Role: m.Role, Content: json.RawMessage(m.Content)})
	}
	add := func(role string, content json.RawMessage) error {
		_, err := h.opts.Store.AppendChatMessage(ctx, store.ChatMessage{ConversationID: c.ID, Role: role,
			Content: string(content), CreatedAt: time.Now().UTC()})
		msgs = append(msgs, assistant.Message{Role: role, Content: content})
		return err
	}
	if err := add("user", assistant.TextBlock(text)); err != nil {
		return nil, err
	}
	var tools []assistant.Tool
	for _, t := range h.tools {
		if toolAvailable(&cp, t) {
			desc := t.description
			if t.category != catRead {
				desc += " Führt nichts aus, sondern legt eine Freigabe-Anfrage an."
			}
			tools = append(tools, assistant.Tool{Name: chatToolName(t.name), Description: desc, InputSchema: t.schema})
		}
	}
	client := &assistant.Client{BaseURL: cfg.ProviderURL, APIKey: key, Model: cfg.Model, HTTP: h.providerClient()}
	system := chatSystemPrompt(p.User.Username)
	entry := auditEntry{Action: "assistant.chat", ResourceType: "conversation", ResourceID: c.ID, ResourceName: c.Title,
		Details: map[string]any{"model": cfg.Model}}
	rounds := 0
	for ; rounds < maxChatRounds; rounds++ {
		if !h.assistantEnabled(ctx) {
			_ = add("user", assistant.TextBlock("[Der KI-Assistent wurde per Not-Aus abgeschaltet.]"))
			break
		}
		resp, err := client.Create(actx, system, mergeRoles(msgs), tools)
		if err != nil {
			entry.Outcome, entry.Details["error"] = outcomeFailure, h.redact(ctx, err.Error())
			entry.Details["rounds"] = rounds
			h.audit(actx, entry)
			h.log.WarnContext(ctx, "assistant provider call failed", "error", err)
			msg := "Der Modell-Anbieter hat nicht geantwortet"
			var ae *assistant.APIError
			if errors.As(err, &ae) {
				msg = h.redact(ctx, "Der Modell-Anbieter meldet: "+ae.Error())
			}
			return nil, errStatus(http.StatusBadGateway, "provider_error", msg)
		}
		if err := add("assistant", resp.Content); err != nil {
			return nil, err
		}
		if resp.StopReason != "tool_use" {
			break
		}
		var results []assistant.ToolResult
		for _, b := range resp.Blocks {
			if b.Type != "tool_use" {
				continue
			}
			out, isErr, err := h.callTool(actx, toolFromChat(b.Name), b.Input, connChat, c.ID)
			switch {
			case errors.Is(err, errUnknownTool):
				out, isErr = "Unbekanntes Werkzeug: "+b.Name, true
			case err != nil:
				out, isErr = h.redact(ctx, toolError(err)), true
			}
			results = append(results, assistant.ToolResult{ToolUseID: b.ID, Content: out, IsError: isErr})
		}
		if len(results) == 0 {
			break
		}
		if err := add("user", assistant.ToolResults(results)); err != nil {
			return nil, err
		}
	}
	entry.Outcome, entry.Details["rounds"] = outcomeSuccess, rounds
	h.audit(actx, entry)
	all, err := h.opts.Store.ListChatMessages(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	var prior, added []store.ChatMessage
	for _, m := range all {
		if m.Seq >= firstSeq {
			added = append(added, m)
		} else {
			prior = append(prior, m)
		}
	}
	return api.SendChatMessage200JSONResponse(toAPIChatMessages(added, toolNames(prior))), nil
}

// mergeRoles joins consecutive messages of the same role, as the Messages
// API expects alternating turns (e.g. after an aborted turn).
func mergeRoles(in []assistant.Message) []assistant.Message {
	out := make([]assistant.Message, 0, len(in))
	for _, m := range in {
		if n := len(out); n > 0 && out[n-1].Role == m.Role {
			var a, b []json.RawMessage
			if json.Unmarshal(out[n-1].Content, &a) == nil && json.Unmarshal(m.Content, &b) == nil {
				merged, _ := json.Marshal(append(a, b...))
				out[n-1] = assistant.Message{Role: m.Role, Content: merged}
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

func parseBlocks(content string) []assistant.Block {
	var blocks []assistant.Block
	if err := json.Unmarshal([]byte(content), &blocks); err != nil {
		var s string
		if json.Unmarshal([]byte(content), &s) == nil {
			return []assistant.Block{{Type: "text", Text: s}}
		}
	}
	return blocks
}

// toolNames maps tool_use ids to tool names.
func toolNames(msgs []store.ChatMessage) map[string]string {
	names := map[string]string{}
	for _, m := range msgs {
		for _, b := range parseBlocks(m.Content) {
			if b.Type == "tool_use" {
				names[b.ID] = toolFromChat(b.Name)
			}
		}
	}
	return names
}

func toAPIChatMessages(msgs []store.ChatMessage, names map[string]string) []api.ChatMessage {
	if names == nil {
		names = map[string]string{}
	}
	out := make([]api.ChatMessage, 0, len(msgs))
	for _, m := range msgs {
		blocks := []api.ChatBlock{}
		for _, b := range parseBlocks(m.Content) {
			switch b.Type {
			case "text":
				blocks = append(blocks, api.ChatBlock{Type: api.ChatBlockTypeText, Text: ptr(b.Text)})
			case "tool_use":
				b.Name = toolFromChat(b.Name)
				names[b.ID] = b.Name
				var in map[string]any
				_ = json.Unmarshal(b.Input, &in)
				blk := api.ChatBlock{Type: api.ChatBlockTypeToolUse, ToolUseId: ptr(b.ID), ToolName: ptr(b.Name)}
				if in != nil {
					blk.Input = &in
				}
				blocks = append(blocks, blk)
			case "tool_result":
				outText := resultText(b.Content)
				blk := api.ChatBlock{Type: api.ChatBlockTypeToolResult, ToolUseId: ptr(b.ToolUseID), Output: ptr(outText),
					IsError: ptr(b.IsError)}
				if n := names[b.ToolUseID]; n != "" {
					blk.ToolName = ptr(n)
				}
				var probe struct {
					ApprovalID string `json:"approvalId"`
				}
				if !b.IsError && json.Unmarshal([]byte(outText), &probe) == nil && probe.ApprovalID != "" {
					blk.ApprovalId = ptr(probe.ApprovalID)
				}
				blocks = append(blocks, blk)
			default:
				// thinking and other blocks stay stored for the model but are
				// not shown.
				blocks = append(blocks, api.ChatBlock{Type: api.ChatBlockTypeOther})
			}
		}
		out = append(out, api.ChatMessage{Seq: m.Seq, Role: api.ChatMessageRole(m.Role), CreatedAt: m.CreatedAt, Blocks: blocks})
	}
	return out
}

// resultText returns the text of tool_result content (string or blocks).
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []assistant.Block
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, b := range blocks {
			if b.Type == "text" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return string(raw)
}

// The Messages API only allows letters, digits, "_" and "-" in tool names;
// the catalog's dotted names (handbook.search) go to the model with "_".
func chatToolName(name string) string { return strings.ReplaceAll(name, ".", "_") }

// toolFromChat maps a tool name the model used back to the catalog's name.
func toolFromChat(name string) string {
	for _, t := range []string{toolHandbookSearch, toolHandbookRead, toolGithubRepo, toolGithubFile, toolGithubPR, toolGithubStatus} {
		if chatToolName(t) == name {
			return t
		}
	}
	return name
}

// truncRunes shortens s to at most n runes, adding "…" when cut.
func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// ListAssistantActivity returns what the assistant recently did for the
// caller (its audit events, actor `assistant:<username>`). No audit:read
// is needed: people only see the assistant's work on their own behalf.
func (h *handlers) ListAssistantActivity(ctx context.Context, req api.ListAssistantActivityRequestObject) (api.ListAssistantActivityResponseObject, error) {
	p, err := require(ctx, auth.PermAssistantUse)
	if err != nil {
		return nil, err
	}
	limit := deref(req.Params.Limit)
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	events, err := h.opts.Store.ListAudit(ctx, store.AuditFilter{Limit: limit, Actor: "assistant:" + p.User.Username})
	if err != nil {
		return nil, err
	}
	out := make(api.ListAssistantActivity200JSONResponse, 0, len(events))
	for _, e := range events {
		out = append(out, toAPIAudit(e))
	}
	return out, nil
}
