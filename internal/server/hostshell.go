package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// HostShellLimits bounds host terminal sessions.
type HostShellLimits struct {
	// MaxSessions per host at the same time.
	MaxSessions int
	// MaxDuration of one session.
	MaxDuration time.Duration
	// IdleTimeout ends sessions without input.
	IdleTimeout time.Duration
}

func (l HostShellLimits) withDefaults() HostShellLimits {
	if l.MaxSessions <= 0 {
		l.MaxSessions = 2
	}
	if l.MaxDuration <= 0 {
		l.MaxDuration = time.Hour
	}
	if l.IdleTimeout <= 0 {
		l.IdleTimeout = 15 * time.Minute
	}
	return l
}

// checkHostShell applies every precondition of the host terminal except the
// session limit. Refusals are audited.
func (h *handlers) checkHostShell(ctx context.Context, envID string) (*principal, store.Environment, error) {
	deny := func(p *principal, e store.Environment, reason string, err error) (*principal, store.Environment, error) {
		if p != nil {
			h.audit(ctx, auditEntry{Action: "host.shell.start", ResourceType: "environment", ResourceID: envID, ResourceName: e.Name,
				EnvironmentID: envID, Outcome: outcomeDenied, Details: map[string]any{"reason": reason}})
		}
		return nil, store.Environment{}, err
	}
	p, err := requireEnv(ctx, auth.PermHostShell, envID)
	if err != nil {
		if p2, ok := principalFrom(ctx); ok && errors.Is(err, errForbidden) {
			return deny(p2, store.Environment{}, "missing permission host:shell", err)
		}
		return nil, store.Environment{}, err
	}
	if p.Token != nil {
		return deny(p, store.Environment{}, "api token", errSessionRequired)
	}
	e, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return nil, store.Environment{}, envNotFound(err)
	}
	if e.Kind != store.EnvironmentAgent {
		return deny(p, e, "local environment", errStatus(http.StatusConflict, "host_shell_unavailable",
			"Die lokale Umgebung hat kein Host-Terminal"))
	}
	if !e.HostShellEnabled {
		return deny(p, e, "disabled for environment", errStatus(http.StatusForbidden, "host_shell_disabled",
			"Das Host-Terminal ist für diese Umgebung nicht freigeschaltet"))
	}
	has, err := h.opts.Auth.HasSecondFactor(ctx, p.User)
	if err != nil {
		return nil, store.Environment{}, err
	}
	if !has {
		return deny(p, e, "no second factor", errStatus(http.StatusForbidden, "mfa_not_configured",
			"Für das Host-Terminal ist ein zweiter Faktor nötig. Bitte richte TOTP oder einen Passkey ein."))
	}
	if !h.opts.Auth.MFAFresh(p.Session, StepUpWindow) {
		return deny(p, e, "second factor not fresh", errStepUpRequired)
	}
	if err := h.hostTerminalAllowed(ctx, p, e.ID); err != nil {
		return deny(p, e, "four eyes required", err)
	}
	if h.opts.Hub == nil || !h.opts.Hub.Online(e.ID) {
		return nil, store.Environment{}, errStatus(http.StatusConflict, "agent_offline", "Der Agent ist nicht verbunden")
	}
	if info, ok := h.opts.Hub.Info(e.ID); !ok || !info.HostShell {
		return deny(p, e, "agent does not offer host shell", errStatus(http.StatusConflict, "host_shell_unavailable",
			"Der Agent bietet kein Host-Terminal an (CON10ER_AGENT_HOST_SHELL=true setzen)"))
	}
	return p, e, nil
}

// acquireShell reserves one of the host terminal slots of an environment.
func (h *handlers) acquireShell(envID string) bool {
	h.shellMu.Lock()
	defer h.shellMu.Unlock()
	if h.shells[envID] >= h.opts.HostShell.MaxSessions {
		return false
	}
	h.shells[envID]++
	return true
}

func (h *handlers) shellSlotsFull(envID string) bool {
	h.shellMu.Lock()
	defer h.shellMu.Unlock()
	return h.shells[envID] >= h.opts.HostShell.MaxSessions
}

func (h *handlers) releaseShell(envID string) {
	h.shellMu.Lock()
	defer h.shellMu.Unlock()
	if h.shells[envID]--; h.shells[envID] <= 0 {
		delete(h.shells, envID)
	}
}

// hostShell relays a host terminal between the browser and the agent. The
// session is always recorded, input included.
func (h *handlers) hostShell(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	envID := chi.URLParam(r, "envId")
	p, e, err := h.checkHostShell(ctx, envID)
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		// Preflight without upgrade: all checks passed, nothing is started.
		if h.shellSlotsFull(e.ID) {
			h.writeAPIError(w, r, errStatus(http.StatusTooManyRequests, "too_many_sessions",
				"Auf diesem Host sind bereits "+strconv.Itoa(h.opts.HostShell.MaxSessions)+" Host-Terminals offen"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !h.acquireShell(e.ID) {
		h.audit(ctx, auditEntry{Action: "host.shell.start", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
			EnvironmentID: e.ID, Outcome: outcomeDenied, Details: map[string]any{"reason": "session limit"}})
		h.writeAPIError(w, r, errStatus(http.StatusTooManyRequests, "too_many_sessions",
			"Auf diesem Host sind bereits "+strconv.Itoa(h.opts.HostShell.MaxSessions)+" Host-Terminals offen"))
		return
	}
	defer h.releaseShell(e.ID)
	cols, rows := parseSize(r.URL.Query().Get("cols"), 80, 1000), parseSize(r.URL.Query().Get("rows"), 24, 500)

	dctx, dcancel := context.WithTimeout(ctx, 2*time.Minute) // may include an image pull on the agent
	agentConn, err := h.opts.Hub.DialHostShell(dctx, e.ID, cols, rows)
	dcancel()
	if err != nil {
		h.log.WarnContext(ctx, "host shell: agent refused", "env", e.ID, "err", err)
		h.writeAPIError(w, r, errStatus(http.StatusBadGateway, "agent_error", "Der Agent konnte das Host-Terminal nicht öffnen"))
		return
	}
	defer func() { _ = agentConn.CloseNow() }()
	agentConn.SetReadLimit(1 << 20)

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(64 << 10)

	start := time.Now()
	ts := store.TerminalSession{ID: uuid.NewString(), Kind: store.TerminalHost, UserID: p.User.ID, Username: p.User.Username,
		EnvironmentID: e.ID, Command: "host-shell", StartedAt: start}
	rec := h.openRecordingIn(h.hostShellRecordingDir(), ts.ID, cols, rows, start)
	if rec == nil {
		// Without a recording there is no host terminal.
		_ = conn.Close(websocket.StatusInternalError, "Aufzeichnung nicht möglich")
		return
	}
	ts.Recording = rec.path
	defer rec.close()
	bg := context.WithoutCancel(ctx)
	if err := h.opts.Store.CreateTerminalSession(bg, ts); err != nil {
		h.log.Error("store terminal session", "err", err)
	}
	h.audit(ctx, auditEntry{Action: "host.shell.start", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
		EnvironmentID: e.ID, Outcome: outcomeSuccess, Details: map[string]any{"terminalSession": ts.ID}})

	limits := h.opts.HostShell
	var (
		mu     sync.Mutex
		reason string
	)
	setReason := func(s string) {
		mu.Lock()
		if reason == "" {
			reason = s
		}
		mu.Unlock()
	}
	relayCtx, stop := context.WithCancel(bg)
	defer stop()
	idle := time.NewTimer(limits.IdleTimeout)
	defer idle.Stop()
	maxDur := time.NewTimer(limits.MaxDuration)
	defer maxDur.Stop()
	activity := make(chan struct{}, 1)

	outDone := make(chan struct{})
	go func() { // agent → browser
		defer close(outDone)
		for {
			typ, data, err := agentConn.Read(relayCtx)
			if err != nil {
				var ce websocket.CloseError
				if errors.As(err, &ce) && ce.Reason != "" {
					setReason(ce.Reason)
				} else {
					setReason("agent disconnected")
				}
				return
			}
			if typ != websocket.MessageBinary {
				continue
			}
			rec.output(data)
			wctx, wcancel := context.WithTimeout(relayCtx, 10*time.Second)
			werr := conn.Write(wctx, websocket.MessageBinary, data)
			wcancel()
			if werr != nil {
				setReason("browser disconnected")
				return
			}
		}
	}()
	inDone := make(chan struct{})
	go func() { // browser → agent
		defer close(inDone)
		for {
			_, data, err := conn.Read(relayCtx)
			if err != nil {
				setReason("browser disconnected")
				return
			}
			var in terminalInput
			if json.Unmarshal(data, &in) != nil {
				continue
			}
			switch in.Type {
			case "input":
				rec.input(in.Data)
				select {
				case activity <- struct{}{}:
				default:
				}
			case "resize":
				if in.Cols == 0 || in.Rows == 0 || in.Cols > 1000 || in.Rows > 500 {
					continue
				}
				rec.resize(in.Cols, in.Rows)
			default:
				continue
			}
			msg, _ := json.Marshal(in)
			wctx, wcancel := context.WithTimeout(relayCtx, 10*time.Second)
			werr := agentConn.Write(wctx, websocket.MessageText, msg)
			wcancel()
			if werr != nil {
				setReason("agent disconnected")
				return
			}
		}
	}()

	timeout := ""
loop:
	for {
		select {
		case <-outDone:
			break loop
		case <-inDone:
			break loop
		case <-activity:
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(limits.IdleTimeout)
		case <-idle.C:
			timeout = "Leerlauf-Zeitlimit erreicht"
			break loop
		case <-maxDur.C:
			timeout = "maximale Sitzungsdauer erreicht"
			break loop
		}
	}
	if timeout != "" {
		setReason(timeout)
	}
	mu.Lock()
	why := reason
	mu.Unlock()

	// Record the end before closing the connections: the close handshake
	// with an agent that is not reading (still starting the helper container)
	// takes up to 10 s, and the session has ended either way.
	var code *int
	if n, ok := strings.CutPrefix(why, "exit "); ok {
		if c, err := strconv.Atoi(n); err == nil {
			code = &c
		}
	}
	end := time.Now()
	rec.flush() // complete once the session shows as ended
	h.endTerminalSession(bg, ts.ID, end, code)
	h.audit(ctx, auditEntry{Action: "host.shell.end", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
		EnvironmentID: e.ID, Outcome: outcomeSuccess, Details: map[string]any{"terminalSession": ts.ID, "reason": why,
			"durationSeconds": int(end.Sub(start).Seconds())}})

	_ = agentConn.Close(websocket.StatusNormalClosure, "session ended")
	_ = conn.Close(websocket.StatusNormalClosure, truncate(why, 120))
	stop()
	<-outDone
	<-inDone
}

func (h *handlers) hostShellRecordingDir() string {
	if h.opts.HostShellRecordingDir != "" {
		return h.opts.HostShellRecordingDir
	}
	return h.opts.TerminalRecordingDir
}
