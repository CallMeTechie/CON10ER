package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

// A task of several plans ends in one message; the last plan decides.
func TestOneMessagePerTask(t *testing.T) {
	old := digestQuiet
	digestQuiet = 700 * time.Millisecond
	t.Cleanup(func() { digestQuiet = old })
	sink := newWebhookSink(t)
	a := newAutonomyEnv(t, func(o *Options) { o.NotifyPolicy.AllowPrivate = true })
	var ch api.NotificationChannel
	if code := a.admin.do("POST", "/notification-channels", api.NotificationChannelRequest{Name: "ops", Kind: api.NotificationChannelRequestKindWebhook,
		Config: map[string]any{"url": sink.srv.URL}}, &ch); code != 201 {
		t.Fatalf("channel: %d", code)
	}
	if code := a.admin.do("POST", "/notification-rules", api.NotificationRuleRequest{ChannelId: ch.Id, Events: []string{"approval.*", "stack.*"}}, nil); code != 201 {
		t.Fatalf("rule: %d", code)
	}
	all := func() []map[string]any {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		var out []map[string]any
		for _, g := range sink.got {
			var m map[string]any
			_ = json.Unmarshal([]byte(g), &m)
			out = append(out, m)
		}
		return out
	}
	a.runs("first plan", "container_stop", a.container("web"))
	a.runs("second plan", "container_restart", a.container("web"))
	waitFor(t, func() bool { return len(all()) > 0 })
	time.Sleep(2 * digestQuiet)
	got := all()
	if body := fmt.Sprint(got[0]["body"]); len(got) != 1 || got[0]["event"] != eventApprovalExecuted ||
		!strings.HasPrefix(fmt.Sprint(got[0]["title"]), "Erledigt: ") || !strings.Contains(body, "Fertig.") || strings.Count(body, "\n- ") != 2 {
		t.Fatalf("messages: %+v", got)
	}

	// A plan that waits for the person is no end; its approval in the chat
	// is no news.
	r, _ := a.call("container_remove", a.container("worker"))
	if r == nil || a.op.do("POST", "/approvals/"+r.Id+"/approve", map[string]any{}, nil) != 200 {
		t.Fatalf("approve: %+v", r)
	}
	waitFor(t, func() bool { return len(all()) > 1 })
	time.Sleep(2 * digestQuiet)
	for _, m := range all()[1:] {
		if m["event"] != eventApprovalRequested && m["event"] != eventApprovalExecuted {
			t.Fatalf("unexpected message: %+v", m)
		}
	}
}

func TestDigestOfFailure(t *testing.T) {
	a := newAutonomyEnv(t)
	ctx, now := context.Background(), time.Now().UTC()
	u, err := a.db.GetUserByUsername(ctx, "op")
	if err != nil {
		t.Fatal(err)
	}
	plan := func(id, status, msg string) {
		r := store.ApprovalRequest{ID: id, RequestedByID: u.ID, RequestedBy: "op", ActorKind: "assistant", Connection: connChat, ConversationID: a.conv, Title: "App einrichten",
			Plan: `[{"tool":"stack_deploy","summary":"**x** deployen","status":"succeeded"}]`, Environments: "[]", Level: "change", Required: 1,
			Status: status, Error: msg, CreatedAt: now, ExpiresAt: now, ExecutedAt: &now}
		if err := a.db.CreateApproval(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	plan("p1", store.ApprovalFailed, "Port belegt")
	plan("p2", store.ApprovalExecuted, "")
	m, _, ok := a.h.digestMessage(ctx, a.conv, []string{"p1", "p2"})
	if !ok || m.event != eventApprovalExecuted || m.severity != sevInfo || strings.Contains(m.body, "Port belegt") {
		t.Fatalf("put right: %+v", m)
	}
	plan("p3", store.ApprovalFailed, "Port belegt")
	if m, _, _ = a.h.digestMessage(ctx, a.conv, []string{"p1", "p3"}); m.event != eventApprovalFailed || m.severity != sevError ||
		!strings.HasPrefix(m.title, "Nicht geschafft: ") || !strings.Contains(m.body, "Port belegt") {
		t.Fatalf("failed: %+v", m)
	}
}

func TestStableRun(t *testing.T) {
	t0 := time.Now()
	at := func(d int) map[string]time.Time {
		return map[string]time.Time{"app": t0.Add(time.Duration(d) * time.Second)}
	}
	var r stableRun
	r.look(at(0), true, t0)
	r.look(at(0), true, t0.Add(5*time.Second))
	if r.restarts != 0 || !r.since.Equal(t0) {
		t.Fatalf("stable: %+v", r)
	}
	r.look(at(7), true, t0.Add(8*time.Second))
	if r.restarts != 1 || r.restarted != "app" || !r.since.Equal(t0.Add(8*time.Second)) {
		t.Fatalf("restarted: %+v", r)
	}
	r.look(at(12), false, t0.Add(13*time.Second))
	if r.restarts != 2 || !r.since.IsZero() {
		t.Fatalf("crash loop: %+v", r)
	}
}

func TestStackHealthFinished(t *testing.T) {
	c := func(state container.ContainerState, status string) container.Summary {
		return container.Summary{Names: []string{"/x"}, State: state, Status: status}
	}
	run, migrated, broken := c(container.StateRunning, "Up 1 minute"), c(container.StateExited, "Exited (0) 1 minute ago"), c(container.StateExited, "Exited (1) 1 minute ago")
	if ok, _, _ := stackHealth([]container.Summary{run, migrated}); !ok {
		t.Error("a finished migration is no failure")
	}
	if ok, _, _ := stackHealth([]container.Summary{run, broken}); ok {
		t.Error("exit code 1 is a failure")
	}
	if ok, _, _ := stackHealth([]container.Summary{migrated}); ok {
		t.Error("nothing runs")
	}
}
