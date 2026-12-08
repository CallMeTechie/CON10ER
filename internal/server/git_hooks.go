package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/callmetechie/con10er/internal/gitsync"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/webhook"
)

const (
	hookMaxBody     = 1 << 20
	defaultPollTick = 30 * time.Second
)

func writeHookStatus(w http.ResponseWriter, status int, state, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := map[string]string{"status": state}
	if reason != "" {
		body["reason"] = reason
	}
	_ = json.NewEncoder(w).Encode(body)
}

// gitWebhook receives pushes for one stack: POST /hooks/git/{stackId}.
// It answers quickly and syncs (and deploys) in the background.
func (h *handlers) gitWebhook(w http.ResponseWriter, r *http.Request) {
	if !h.git.all.Allow() {
		writeError(w, r, http.StatusTooManyRequests, "rate_limited", "Zu viele Webhook-Aufrufe")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hookMaxBody))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "Webhook-Inhalt ist größer als 1 MiB")
			return
		}
		writeError(w, r, http.StatusBadRequest, "bad_request", "Inhalt nicht lesbar")
		return
	}
	ctx := withActor(r.Context(), actor{Type: "webhook", Name: "webhook"})
	stackID := chi.URLParam(r, "stackId")
	now := time.Now()

	var (
		secret []byte
		g      store.StackGit
		s      store.Stack
	)
	g, err = h.opts.Store.GetStackGit(ctx, stackID)
	if err == nil && g.WebhookSecret != nil && h.opts.Secrets != nil {
		if secret, err = h.opts.Secrets.Open(g.WebhookSecret, webhookAAD(stackID)); err == nil {
			s, err = h.opts.Store.GetStack(ctx, stackID)
		}
	}
	if err != nil || secret == nil {
		// Same work as for a known stack, so the answer time says little.
		_, _ = webhook.Verify(r.Header, body, h.git.dummy, now)
		writeError(w, r, http.StatusNotFound, "not_found", "not found")
		return
	}
	if !h.git.limiter(stackID).Allow() {
		writeError(w, r, http.StatusTooManyRequests, "rate_limited", "Zu viele Webhook-Aufrufe für diesen Stack")
		return
	}
	entry := auditEntry{ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: s.EnvironmentID}
	ev, err := webhook.Verify(r.Header, body, secret, now)
	if err != nil {
		entry.Action, entry.Outcome, entry.Details = "git.webhook.rejected", outcomeDenied, map[string]any{"reason": err.Error(), "sender": ev.Sender}
		h.audit(ctx, entry)
		writeError(w, r, http.StatusUnauthorized, "invalid_signature", "Signatur ungültig")
		return
	}
	details := map[string]any{"sender": ev.Sender, "event": ev.Kind, "delivery": truncate(ev.Delivery, 100), "ref": truncate(ev.Ref, 255),
		"after": truncate(ev.After, 64)}
	if h.git.replay.Seen(stackID+"/"+ev.Delivery, now) {
		entry.Action, entry.Outcome, entry.Details = "git.webhook.rejected", outcomeDenied, details
		details["reason"] = "replay"
		h.audit(ctx, entry)
		writeError(w, r, http.StatusConflict, "replay", "Diese Zustellung wurde bereits verarbeitet")
		return
	}
	ignore := ""
	switch {
	case ev.Kind == "ping":
		ignore = "ping"
	case !strings.Contains(ev.Kind, "push"):
		ignore = "event"
	case ev.After != "" && strings.Trim(ev.After, "0") == "":
		ignore = "deleted"
	case ev.Ref != "" && g.Ref != "" && ev.Branch() != g.Ref:
		ignore = "ref"
	}
	if ignore != "" {
		writeHookStatus(w, http.StatusAccepted, "ignored", ignore)
		return
	}
	entry.Action, entry.Outcome, entry.Details = "git.webhook.received", outcomeSuccess, details
	h.audit(ctx, entry)

	// The work outlives the request: keep actor, source and request ID only.
	ri := reqFrom(ctx)
	bg := context.WithValue(h.bg, ctxRequest, &reqInfo{meta: ri.meta})
	bg = context.WithValue(bg, middleware.RequestIDKey, middleware.GetReqID(ctx))
	bg = withActor(bg, actor{Type: "webhook", Name: "webhook"})
	h.git.runJob(stackID, true, func() { h.gitAutomatic(bg, stackID, "webhook") })
	writeHookStatus(w, http.StatusAccepted, "accepted", "")
}

// gitPoller checks stacks with polling enabled every tick until ctx ends.
func (h *handlers) gitPoller(ctx context.Context, tick time.Duration) {
	if tick <= 0 {
		tick = defaultPollTick
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		h.gitPollOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (h *handlers) gitPollOnce(ctx context.Context) {
	due, err := h.opts.Store.ListDueStackGit(ctx, time.Now())
	if err != nil {
		if ctx.Err() == nil {
			h.log.ErrorContext(ctx, "list git sources to poll", "error", err)
		}
		return
	}
	pctx := withActor(ctx, actor{Type: "system", Name: "git-poll"})
	for _, g := range due {
		h.git.runJob(g.StackID, false, func() {
			select {
			case h.git.pollSem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-h.git.pollSem }()
			h.gitPollStack(pctx, g)
		})
	}
}

// gitPollStack looks at the remote head (without fetching) and syncs when
// it moved, or retries an automatic deploy that did not start.
func (h *handlers) gitPollStack(ctx context.Context, g store.StackGit) {
	s, err := h.opts.Store.GetStack(ctx, g.StackID)
	if err != nil {
		return
	}
	src, err := h.gitSource(ctx, g)
	head := ""
	if err == nil {
		head, err = gitsync.Head(ctx, src)
	}
	if err != nil {
		if ctx.Err() == nil {
			h.recordGitError(ctx, s, g, "poll", gitError(err))
		}
		return
	}
	retryDeploy := g.AutoDeploy && g.PendingCommit == "" && g.SyncedCommit != "" && g.SyncedCommit != g.DeployedCommit
	if head == g.LastCommit && !retryDeploy {
		if err := h.opts.Store.RecordStackGitCheck(ctx, g.StackID, store.GitCheck{Commit: head, Error: g.LastError, At: time.Now()}); err != nil && ctx.Err() == nil {
			h.log.ErrorContext(ctx, "record git check", "error", err)
		}
		return
	}
	h.gitAutomatic(ctx, g.StackID, "poll")
}
