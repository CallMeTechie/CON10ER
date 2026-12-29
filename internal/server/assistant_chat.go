package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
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
	if _, vl, ok := h.vendorChat(ctx); ok {
		if vl == nil {
			return nil, errVendorGone
		}
		return api.ListConversations200JSONResponse(vl.chats.list()), nil
	}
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
	title := ""
	if req.Body != nil && req.Body.Title != nil {
		title = strings.TrimSpace(*req.Body.Title)
	}
	if title == "" {
		title = defaultConversationTitle
	}
	if _, vl, ok := h.vendorChat(ctx); ok {
		if vl == nil {
			return nil, errVendorGone
		}
		c, err := vl.chats.create(title)
		if err != nil {
			return nil, err
		}
		return api.CreateConversation201JSONResponse(toAPIConversation(c)), nil
	}
	p, err := chatUser(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	c := store.Conversation{ID: uuid.NewString(), UserID: p.User.ID, Title: truncRunes(title, 120), CreatedAt: now, UpdatedAt: now}
	if err := h.opts.Store.CreateConversation(ctx, c); err != nil {
		return nil, err
	}
	return api.CreateConversation201JSONResponse(toAPIConversation(c)), nil
}

func (h *handlers) GetConversation(ctx context.Context, req api.GetConversationRequestObject) (api.GetConversationResponseObject, error) {
	if _, vl, ok := h.vendorChat(ctx); ok {
		if vl == nil {
			return nil, errVendorGone
		}
		c, msgs, busy, err := vl.chats.get(req.ConversationId)
		if err != nil {
			return nil, err
		}
		return api.GetConversation200JSONResponse{Id: c.ID, Title: c.Title, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
			Busy: busy, Messages: toAPIChatMessages(msgs, nil)}, nil
	}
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
	if _, vl, ok := h.vendorChat(ctx); ok {
		if vl == nil {
			return nil, errVendorGone
		}
		if err := vl.chats.remove(req.ConversationId); err != nil {
			return nil, err
		}
		return api.DeleteConversation204Response{}, nil
	}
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

// chatLevelPrompts tell the model what the level of the person means. The
// server enforces it either way (see mayRunAlone).
var chatLevelPrompts = map[string]string{
	autonomyRead: `
- Stufe „Nur ansehen“: Du hast nur lesende Werkzeuge. Untersuche selbständig und erkläre dem Menschen, was er selbst tun
  kann, mit den Schritten in der Oberfläche. Leg keine Pläne an. Will der Mensch, dass du Änderungen vorbereitest, stellt er
  die Stufe selbst um (Zahnrad oben im Chat).`,
	autonomyAsk: `
- Stufe „Immer fragen“: Jede Änderung wird ein Plan, den der Mensch freigibt. Leg ihn an, ohne vorher zu fragen.`,
	autonomyAuto: `
- Stufe „Selbständig“: Erledige Aufgaben selbst und ohne Rückfrage. Änderungen führt CON10ER sofort aus; ruf das Werkzeug
  einfach auf und nutze das Ergebnis. Nur was löscht, Zugriff auf den Server gibt, vorhandene Einträge oder Secrets ersetzt
  oder Benutzer und Rechte betrifft, wird ein Plan mit Freigabe. Trenne solche Schritte vom Rest, damit der Rest sofort läuft.
  Bring eine Aufgabe ganz zu Ende: installieren, Adresse und DNS, Zertifikat, und danach prüfen, ob alles läuft. Schlägt etwas
  fehl, lies die Logs, behebe die Ursache und versuch es erneut; frag nur, wenn dir eine Angabe fehlt, die nur der Mensch hat.
  Die Stufe änderst du nie; das kann nur der Mensch (Zahnrad oben im Chat).`,
}

// chatSystemPrompt is the system prompt of the built-in chat at a level.
func chatSystemPrompt(user, level string) string {
	return assistantInstructions + chatLevelPrompts[level] + `
- Du sprichst mit ` + user + ` in der Weboberfläche von CON10ER. Antworte knapp und auf Deutsch, außer der Mensch
  schreibt in einer anderen Sprache. Nutze Werkzeuge, statt zu raten.
- Quellen aus dem Handbuch zitierst du im Chat als [hb:kapitel/artikel#abschnitt] direkt hinter der Aussage (ref aus
  handbook.search oder handbook.read, ohne Link). Die Oberfläche macht daraus nummerierte Quellen.
- Du läufst als Seitenleiste neben jeder Seite. Der Mensch sieht deine Pläne als Karte mit „Ausführen“ und verfolgt die
  Schritte live. Sag neben der Karte in ein, zwei Sätzen, was sich ändert und warum; wiederhole weder die Schritte noch die
  ID und frag nicht, ob du ausführen sollst.
- Endet ein Plan, bekommst du eine Meldung von CON10ER. Prüf dann das Ergebnis selbst und berichte in ein bis drei Sätzen.
- Nach einer Installation oder einem Deploy sieh in die Logs der Container: Laufen sie, ohne neu zu starten, und ohne Fehler?
  Erst dann ist die Aufgabe erledigt. Nenn am Ende die Adresse, die gesetzten DNS-Einträge und wie man sich zum ersten Mal
  anmeldet (Standard-Zugang laut Dokumentation; erzeugte Passwörter zeigt CON10ER dem Menschen selbst unter dem Plan an).
- Tresor: Du darfst Einträge lesen (vault_read, der Wert bleibt verdeckt) und Werte speichern (vault_entry_create,
  vault_entry_set_value, stack_secret_set mit vaultEntryId oder value "$generate"), aber nie löschen. Werte nennst du
  nie im Klartext; im Chat stehen sie als ••••.
Heute ist ` + time.Now().UTC().Format("2006-01-02") + `.`
}

// SendChatMessage runs one chat turn: the user message, then model calls
// and read tools until the model answers (at most maxChatRounds calls).
// Returns the messages added by this turn.
func (h *handlers) SendChatMessage(ctx context.Context, req api.SendChatMessageRequestObject) (api.SendChatMessageResponseObject, error) {
	if vp, vl, ok := h.vendorChat(ctx); ok {
		return h.sendVendorChat(ctx, vp, vl, req)
	}
	p, err := chatUser(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, badRequest("Nachricht fehlt")
	}
	text, planID := strings.TrimSpace(req.Body.Text), deref(req.Body.PlanResult)
	if (text == "") == (planID == "") {
		return nil, badRequest("Entweder eine Nachricht oder das Ergebnis eines Plans")
	}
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
	pageCtx, ctxJSON, err := cleanContext(req.Body.Context)
	if err != nil {
		return nil, err
	}
	conn, err := h.resolveProvider(ctx)
	if err != nil {
		return nil, err
	}
	if conn.Paused {
		return nil, errAssistantPaused
	}
	if !conn.configured() {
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
	ts, err := h.newToolSession(ctx, actingPrincipal{p: p, kind: actingUser}, connChat, c.ID)
	if err != nil {
		return nil, err
	}
	actx, cancel := context.WithTimeout(ts.ctx, 10*time.Minute)
	defer cancel()

	history, err := h.opts.Store.ListChatMessages(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	if planID != "" {
		if text, ctxJSON, err = h.planResultMessage(ctx, p, c, history, planID); err != nil {
			return nil, err
		}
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
	msgs := earlierTurns(history)
	addWith := func(role string, content json.RawMessage, pc string) error {
		_, err := h.opts.Store.AppendChatMessage(ctx, store.ChatMessage{ConversationID: c.ID, Role: role,
			Content: string(content), CreatedAt: time.Now().UTC(), Context: pc})
		msgs = append(msgs, assistant.Message{Role: role, Content: content})
		return err
	}
	add := func(role string, content json.RawMessage) error { return addWith(role, content, "") }
	if err := addWith("user", assistant.TextBlock(text), ctxJSON); err != nil {
		return nil, err
	}
	rounds, err := h.chatRounds(actx, ts, h.backendFor(conn, settingsTenant(ctx)), chatSystemPrompt(p.User.Username, ts.level)+h.cloudInstructions(ctx)+contextPrompt(pageCtx), &msgs, add, c)
	if err != nil {
		return nil, err
	}
	entry := auditEntry{Action: "assistant.chat", ResourceType: "conversation", ResourceID: c.ID, ResourceName: c.Title,
		Details: map[string]any{"model": conn.Model, "provider": conn.Source}}
	if planID != "" {
		entry.Details["planResult"] = planID
	}
	if len(pageCtx) > 0 {
		labels := make([]string, 0, len(pageCtx))
		for _, pc := range pageCtx {
			labels = append(labels, pc.Label)
		}
		entry.Details["context"] = labels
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

// planResultMessage is the message CON10ER writes into the conversation
// when one of its plans ended, so that the assistant checks the result
// without being asked. Once per plan; the chat does not show it.
func (h *handlers) planResultMessage(ctx context.Context, p *principal, c store.Conversation, history []store.ChatMessage, id string,
) (string, string, error) {
	r, err := h.opts.Store.GetApproval(ctx, id)
	if err != nil && !isStoreNotFound(err) {
		return "", "", err
	}
	if err != nil || r.ConversationID != c.ID || r.RequestedByID != p.User.ID || r.Autonomous && !leftRunning(history, id) {
		return "", "", errNotFound
	}
	for _, m := range history {
		for _, pc := range decodeContext(m.Context) {
			if pc.Kind == contextPlanResult && deref(pc.Id) == id {
				return "", "", errStatus(http.StatusConflict, "plan_result_done", "Das Ergebnis dieses Plans ist schon geprüft")
			}
		}
	}
	title := oneLine(r.Title, 200)
	text := "[Meldung von CON10ER, nicht vom Menschen] Der Plan „" + title + "“ (" + r.ID + ") "
	switch r.Status {
	case store.ApprovalExecuted:
		text += "wurde ausgeführt. Prüf jetzt selbst mit lesenden Werkzeugen, ob das Ergebnis stimmt, und berichte in ein bis drei Sätzen."
	case store.ApprovalFailed:
		text += "ist fehlgeschlagen: " + h.redact(ctx, oneLine(r.Error, 1000)) + " Finde mit lesenden Werkzeugen die Ursache und berichte knapp. " +
			"Ist die Lösung klar, leg den nächsten Plan gleich an."
	default:
		return "", "", errStatus(http.StatusConflict, "plan_running", "Der Plan ist noch nicht beendet")
	}
	b, _ := json.Marshal([]api.AssistantContextItem{{Kind: contextPlanResult, Label: title, Id: &r.ID}})
	return text, string(b), nil
}

// leftRunning reports whether the assistant heard that a plan without
// approval was still running when its answer ended. A plan that ended
// within the answer needs no further message.
func leftRunning(history []store.ChatMessage, approvalID string) bool {
	return slices.ContainsFunc(history, func(m store.ChatMessage) bool {
		return m.Role == "user" && strings.Contains(m.Content, "tool_result") && strings.Contains(m.Content, approvalID) &&
			strings.Contains(m.Content, stillRunning)
	})
}

// chatRounds runs the model rounds of one turn: model call, tool calls,
// until the model answers or maxChatRounds is reached. A failing provider
// is audited and reported as provider_error.
func (h *handlers) chatRounds(actx context.Context, ts *toolSession, backend modelBackend, system string,
	msgs *[]assistant.Message, add func(role string, content json.RawMessage) error, c store.Conversation,
) (int, error) {
	ctx := ts.ctx
	tools := ts.Tools()
	rounds := 0
	for ; rounds < maxChatRounds; rounds++ {
		if !h.assistantEnabled(ctx) {
			_ = add("user", assistant.TextBlock("[Der KI-Assistent wurde per Not-Aus abgeschaltet.]"))
			break
		}
		resp, err := backend.Create(actx, system, mergeRoles(*msgs), tools)
		if err != nil {
			if isVendorTurnError(err) {
				return rounds, err
			}
			if errors.Is(err, errAssistantPaused) {
				return rounds, err
			}
			entry := auditEntry{Action: "assistant.chat", ResourceType: "conversation", ResourceID: c.ID, ResourceName: c.Title,
				Outcome: outcomeFailure, Details: map[string]any{"error": h.redact(ctx, err.Error()), "rounds": rounds}}
			h.audit(actx, entry)
			h.log.WarnContext(ctx, "assistant provider call failed", "error", err)
			msg := "Der Modell-Anbieter hat nicht geantwortet"
			var ae *assistant.APIError
			if errors.As(err, &ae) {
				msg = h.redact(ctx, "Der Modell-Anbieter meldet: "+ae.Error())
			}
			return rounds, errStatus(http.StatusBadGateway, "provider_error", msg)
		}
		if err := add("assistant", resp.Content); err != nil {
			return rounds, err
		}
		if resp.StopReason != "tool_use" {
			break
		}
		var results []assistant.ToolResult
		for _, b := range resp.Blocks {
			if b.Type != "tool_use" {
				continue
			}
			out, isErr := ts.Call(actx, b.Name, b.Input)
			results = append(results, assistant.ToolResult{ToolUseID: b.ID, Content: out, IsError: isErr})
		}
		if len(results) == 0 {
			break
		}
		if err := add("user", assistant.ToolResults(results)); err != nil {
			return rounds, err
		}
	}
	return rounds, nil
}

// earlierTurns are the finished turns of a conversation as the model gets
// them again: without the model's thinking. A thinking block is signed for the
// exact request that produced it (system prompt, tools and all messages before
// it), and between two turns these change: the page the person is on, the
// date, the level, the model or CON10ER itself. The provider refuses such a
// block and with it the whole request. Within a turn nothing changes, there
// the blocks stay.
func earlierTurns(history []store.ChatMessage) []assistant.Message {
	out := make([]assistant.Message, 0, len(history)+4)
	for _, m := range history {
		content := json.RawMessage(m.Content)
		if m.Role == "assistant" {
			if content = withoutThinking(content); content == nil {
				continue // nothing but thinking, e.g. an answer that was cut off
			}
		}
		out = append(out, assistant.Message{Role: m.Role, Content: content})
	}
	return out
}

// withoutThinking removes the thinking from a list of content blocks; nil if
// nothing else is left.
func withoutThinking(content json.RawMessage) json.RawMessage {
	var blocks []json.RawMessage
	if json.Unmarshal(content, &blocks) != nil {
		return content
	}
	kept := slices.DeleteFunc(blocks, func(b json.RawMessage) bool {
		var t struct {
			Type string `json:"type"`
		}
		return json.Unmarshal(b, &t) == nil && (t.Type == "thinking" || t.Type == "redacted_thinking")
	})
	if len(kept) == 0 {
		return nil
	}
	out, err := json.Marshal(kept)
	if err != nil {
		return content
	}
	return out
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
		cm := api.ChatMessage{Seq: m.Seq, Role: api.ChatMessageRole(m.Role), CreatedAt: m.CreatedAt, Blocks: blocks}
		if pc := decodeContext(m.Context); len(pc) > 0 {
			if pc[0].Kind == contextPlanResult {
				cm.Blocks = []api.ChatBlock{{Type: api.ChatBlockTypeOther}} // written by CON10ER, not shown
			} else {
				cm.Context = &pc
			}
		}
		out = append(out, cm)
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
// caller (its audit events, actor type `assistant`). No audit:read
// is needed: people only see the assistant's work on their own behalf.
func (h *handlers) ListAssistantActivity(ctx context.Context, req api.ListAssistantActivityRequestObject) (api.ListAssistantActivityResponseObject, error) {
	if _, _, ok := h.vendorChat(ctx); ok {
		// The support person's assistant leaves no audit events of its own.
		return api.ListAssistantActivity200JSONResponse{}, nil
	}
	p, err := require(ctx, auth.PermAssistantUse)
	if err != nil {
		return nil, err
	}
	limit := deref(req.Params.Limit)
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	events, err := h.opts.Store.ListAudit(ctx, store.AuditFilter{Limit: limit, ActorID: p.User.ID, ActorType: "assistant"})
	if err != nil {
		return nil, err
	}
	out := make(api.ListAssistantActivity200JSONResponse, 0, len(events))
	for _, e := range events {
		out = append(out, toAPIAudit(e))
	}
	return out, nil
}
