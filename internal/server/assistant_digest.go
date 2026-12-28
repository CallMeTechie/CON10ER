package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

// One message per task (0.14.0). A task given to the assistant in the chat
// becomes several plans, deploys and checks. The person sees them live in
// the chat; outside of it (mail, notification channels) they want to know
// one thing: done or not. So the ends of the plans of a conversation are
// collected, and when nothing has happened there for a while, one message
// says how it went.

// digestQuiet is how long a conversation has to be quiet before its
// message goes out. The assistant checks a finished plan and may go on.
var digestQuiet = 90 * time.Second

type chatDigests struct {
	mu   sync.Mutex
	open map[string]*chatDigest // by conversation
}

type chatDigest struct {
	ctx   context.Context
	plans []string
	timer *time.Timer
}

// chatPlan reports whether a plan belongs to a conversation of a person
// with the built-in assistant.
func chatPlan(r store.ApprovalRequest) bool {
	return r.ActorKind == "assistant" && r.Connection == connChat && r.ConversationID != "" && r.ViewSessionID == ""
}

const ctxChatPlan ctxKey = 104

// inChatPlan reports whether ctx runs a plan of a conversation, whose end is
// reported by the message of the task.
func inChatPlan(ctx context.Context) bool {
	v, _ := ctx.Value(ctxChatPlan).(bool)
	return v
}

// planEnded reports the end of a plan: at once, or for a plan of a
// conversation with the message of the task.
func (h *handlers) planEnded(ctx context.Context, r store.ApprovalRequest, m message) {
	if !chatPlan(r) {
		h.notify(ctx, first(stepEnvs(decodePlan(r))), m)
		return
	}
	d := &h.digests
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.open == nil {
		d.open = map[string]*chatDigest{}
	}
	id := r.ConversationID
	t := d.open[id]
	if t == nil {
		t = &chatDigest{ctx: context.WithoutCancel(ctx)}
		t.timer = time.AfterFunc(digestQuiet, func() { h.digest(id) })
		d.open[id] = t
	}
	t.plans = append(t.plans, r.ID)
	t.timer.Reset(digestQuiet)
}

// digest sends the message of a conversation, or waits longer while the
// assistant still works there or a plan is open.
func (h *handlers) digest(id string) {
	d := &h.digests
	d.mu.Lock()
	t := d.open[id]
	d.mu.Unlock()
	if t == nil || h.opts.Background != nil && h.opts.Background.Err() != nil {
		return
	}
	if h.conversationActive(t.ctx, id) {
		t.timer.Reset(digestQuiet)
		return
	}
	d.mu.Lock()
	delete(d.open, id)
	plans := slices.Clone(t.plans)
	d.mu.Unlock()
	if m, env, ok := h.digestMessage(t.ctx, id, plans); ok {
		h.notify(t.ctx, env, m)
	}
}

func (h *handlers) conversationActive(ctx context.Context, id string) bool {
	h.assistant.mu.Lock()
	busy := h.assistant.busy[id]
	h.assistant.mu.Unlock()
	if busy {
		return true
	}
	list, err := h.opts.Store.ListApprovals(ctx, store.ApprovalFilter{Statuses: []string{store.ApprovalPending, store.ApprovalApproved, store.ApprovalWaiting}, Limit: 200})
	return err == nil && slices.ContainsFunc(list, func(r store.ApprovalRequest) bool { return r.ConversationID == id })
}

// digestMessage says how a task went: the last plan decides, an earlier
// failure the assistant has put right is no failure.
func (h *handlers) digestMessage(ctx context.Context, id string, plans []string) (message, string, bool) {
	var (
		last store.ApprovalRequest
		done []string
	)
	for _, p := range plans {
		r, err := h.opts.Store.GetApproval(ctx, p)
		if err != nil {
			continue
		}
		last = r
		for _, s := range decodePlan(r) {
			if line := plainText(s.Summary); s.Status == stepSucceeded && !slices.Contains(done, line) {
				done = append(done, line)
			}
		}
	}
	if last.ID == "" {
		return message{}, "", false
	}
	title := last.Title
	if c, err := h.opts.Store.GetConversation(ctx, id); err == nil && c.Title != "" && c.Title != defaultConversationTitle {
		title = c.Title
	}
	m := message{event: eventApprovalExecuted, severity: sevInfo, title: "Erledigt: " + truncRunes(title, 120), link: "/approvals/" + last.ID}
	var b strings.Builder
	if text := h.lastAnswer(ctx, id, last); text != "" {
		b.WriteString(text + "\n\n")
	}
	if last.Status != store.ApprovalExecuted {
		m.event, m.severity, m.title = eventApprovalFailed, sevError, "Nicht geschafft: "+truncRunes(title, 120)
		if last.Error != "" {
			b.WriteString("Fehler: " + h.redact(ctx, truncate(last.Error, 500)) + "\n\n")
		}
	}
	if len(done) > 0 {
		b.WriteString("Ausgeführt:\n")
		for i, l := range done {
			if i == 15 {
				fmt.Fprintf(&b, "… und %d weitere Schritte\n", len(done)-i)
				break
			}
			b.WriteString("- " + l + "\n")
		}
	}
	m.body = strings.TrimSpace(b.String())
	return m, first(stepEnvs(decodePlan(last))), true
}

// lastAnswer is what the assistant said after the plan ended.
func (h *handlers) lastAnswer(ctx context.Context, id string, r store.ApprovalRequest) string {
	msgs, err := h.opts.Store.ListChatMessages(ctx, id)
	if err != nil {
		return ""
	}
	for _, m := range slices.Backward(msgs) {
		if m.Role != "assistant" {
			continue
		}
		if r.ExecutedAt != nil && m.CreatedAt.Before(*r.ExecutedAt) {
			return ""
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(m.Content), &blocks) != nil {
			return ""
		}
		var out []string
		for _, b := range blocks {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				out = append(out, strings.TrimSpace(b.Text))
			}
		}
		return h.redact(ctx, truncRunes(strings.Join(out, "\n"), 1500))
	}
	return ""
}
