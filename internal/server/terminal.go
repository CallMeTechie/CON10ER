package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// terminalInput is sent by the browser.
type terminalInput struct {
	Type string `json:"type"` // input | resize
	Data string `json:"data,omitempty"`
	Cols uint   `json:"cols,omitempty"`
	Rows uint   `json:"rows,omitempty"`
}

// terminalHello is the first (text) message the browser receives.
type terminalHello struct {
	Type      string `json:"type"` // session
	ID        string `json:"id"`
	Recording bool   `json:"recording"`
}

func parseSize(v string, def, maxV uint) uint {
	n, err := strconv.ParseUint(v, 10, 16)
	if err != nil || n == 0 || uint(n) > maxV {
		return def
	}
	return uint(n)
}

// terminalCommand turns the cmd query into an argv. Shell names are tried in
// order when cmd is empty ("auto").
func terminalCommand(q string) ([]string, error) {
	q = strings.TrimSpace(q)
	if q == "" || q == "auto" {
		return []string{"/bin/sh", "-c", "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi"}, nil
	}
	if len(q) > 512 || strings.ContainsRune(q, 0) {
		return nil, badRequest("Befehl ist zu lang")
	}
	return strings.Fields(q), nil
}

// execTerminal opens an interactive TTY in a container over a WebSocket.
// Browser → server: JSON terminalInput. Server → browser: binary output.
func (h *handlers) execTerminal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	envID, containerID := chi.URLParam(r, "envId"), chi.URLParam(r, "containerId")
	p, err := requireEnv(ctx, auth.PermContainerExec, envID)
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	c, env, err := h.engine(ctx, envID)
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	insp, err := c.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		h.writeAPIError(w, r, dockerError(err))
		return
	}
	ct := insp.Container
	if ct.State == nil || !ct.State.Running {
		h.writeAPIError(w, r, errStatus(http.StatusConflict, "not_running", "Container läuft nicht"))
		return
	}
	argv, err := terminalCommand(r.URL.Query().Get("cmd"))
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	user := r.URL.Query().Get("user")
	cols, rows := parseSize(r.URL.Query().Get("cols"), 80, 1000), parseSize(r.URL.Query().Get("rows"), 24, 500)
	name := strings.TrimPrefix(ct.Name, "/")

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(64 << 10)
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()

	ex, err := c.ExecCreate(ctx, ct.ID, client.ExecCreateOptions{
		User: user, TTY: true, AttachStdin: true, AttachStdout: true, AttachStderr: true,
		ConsoleSize: client.ConsoleSize{Height: rows, Width: cols}, Cmd: argv,
		Env: []string{"TERM=xterm-256color"},
	})
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, truncate("exec: "+cleanDockerMessage(err), 120))
		return
	}
	att, err := c.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{TTY: true, ConsoleSize: client.ConsoleSize{Height: rows, Width: cols}})
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "attach failed")
		return
	}
	defer att.Close()

	ts := store.TerminalSession{ID: uuid.NewString(), UserID: p.User.ID, Username: p.User.Username, EnvironmentID: env.ID,
		ContainerID: ct.ID, ContainerName: name, Command: strings.Join(argv, " "), StartedAt: time.Now()}
	rec := h.openRecording(ts.ID, cols, rows, ts.StartedAt)
	if rec != nil {
		ts.Recording = rec.path
		defer rec.close()
	}
	if err := h.opts.Store.CreateTerminalSession(ctx, ts); err != nil {
		h.log.Error("store terminal session", "err", err)
	}
	h.audit(r.Context(), auditEntry{Action: "container.exec", ResourceType: "container", ResourceID: ct.ID, ResourceName: name,
		EnvironmentID: env.ID, Outcome: "success", Details: map[string]any{"terminalSession": ts.ID, "command": ts.Command, "user": user, "recorded": rec != nil}})

	// One text frame tells the browser about the session before any output;
	// terminal output itself is always sent as binary frames.
	hello, _ := json.Marshal(terminalHello{Type: "session", ID: ts.ID, Recording: rec != nil})
	_ = conn.Write(ctx, websocket.MessageText, hello)

	// Reading from the WebSocket must not use ctx: cancelling a read closes
	// the connection, and we still want to send a proper close frame.
	readCtx, readCancel := context.WithCancel(context.Background())
	defer readCancel()
	outDone := make(chan struct{})
	inDone := make(chan struct{})
	go func() { // container → browser
		defer close(outDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := att.Reader.Read(buf)
			if n > 0 {
				if rec != nil {
					rec.output(buf[:n])
				}
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				werr := conn.Write(wctx, websocket.MessageBinary, buf[:n])
				wcancel()
				if werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() { // browser → container
		defer close(inDone)
		for {
			_, data, err := conn.Read(readCtx)
			if err != nil {
				return
			}
			var in terminalInput
			if json.Unmarshal(data, &in) != nil {
				continue
			}
			switch in.Type {
			case "input":
				if _, err := io.WriteString(att.Conn, in.Data); err != nil {
					return
				}
			case "resize":
				if in.Cols > 0 && in.Rows > 0 && in.Cols <= 1000 && in.Rows <= 500 {
					_, _ = c.ExecResize(ctx, ex.ID, client.ExecResizeOptions{Height: in.Rows, Width: in.Cols})
					if rec != nil {
						rec.resize(in.Cols, in.Rows)
					}
				}
			}
		}
	}()
	browserGone := false
	select {
	case <-outDone:
	case <-inDone:
		browserGone = true
	}
	att.Close()
	<-outDone

	ictx, icancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer icancel()
	var code *int
	if res, err := c.ExecInspect(ictx, ex.ID, client.ExecInspectOptions{}); err == nil && !res.Running {
		code = &res.ExitCode
	}
	h.endTerminalSession(context.Background(), ts.ID, time.Now(), code)
	reason := "session ended"
	if code != nil {
		reason = fmt.Sprintf("exit %d", *code)
	}
	if !browserGone {
		_ = conn.Close(websocket.StatusNormalClosure, reason)
	}
}

// recording writes an asciicast v2 file.
type recording struct {
	mu    sync.Mutex
	path  string
	f     *os.File
	w     *bufio.Writer
	start time.Time
	carry []byte
}

func (h *handlers) openRecording(id string, cols, rows uint, start time.Time) *recording {
	return h.openRecordingIn(h.opts.TerminalRecordingDir, id, cols, rows, start)
}

// openRecordingIn starts a recording in dir; nil when dir is "" or on errors.
func (h *handlers) openRecordingIn(dir, id string, cols, rows uint, start time.Time) *recording {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		h.log.Error("recording dir", "err", err)
		return nil
	}
	path := filepath.Join(dir, id+".cast")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // id is a UUID
	if err != nil {
		h.log.Error("recording file", "err", err)
		return nil
	}
	rec := &recording{path: path, f: f, w: bufio.NewWriter(f), start: start}
	hdr, _ := json.Marshal(map[string]any{"version": 2, "width": cols, "height": rows, "timestamp": start.Unix(),
		"env": map[string]string{"TERM": "xterm-256color"}})
	_, _ = rec.w.Write(append(hdr, '\n'))
	return rec
}

func (r *recording) event(kind, data string) {
	line, _ := json.Marshal([]any{time.Since(r.start).Seconds(), kind, data})
	_, _ = r.w.Write(append(line, '\n'))
}

func (r *recording) output(b []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data := append(r.carry, b...)
	// Keep an incomplete UTF-8 sequence for the next chunk.
	cut := len(data)
	for i := len(data) - 1; i >= 0 && i >= len(data)-3; i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				cut = i
			}
			break
		}
	}
	r.carry = append([]byte(nil), data[cut:]...)
	r.event("o", strings.ToValidUTF8(string(data[:cut]), "�"))
}

// input records what the user typed (host terminal).
func (r *recording) input(data string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.event("i", strings.ToValidUTF8(data, "�"))
}

func (r *recording) resize(cols, rows uint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.event("r", fmt.Sprintf("%dx%d", cols, rows))
}

// flush writes what was recorded so far to the file.
func (r *recording) flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.w.Flush()
}

func (r *recording) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.w.Flush()
	_ = r.f.Close()
}

func (h *handlers) ListTerminalSessions(ctx context.Context, req api.ListTerminalSessionsRequestObject) (api.ListTerminalSessionsResponseObject, error) {
	p, err := require(ctx, auth.PermAuditRead)
	if err != nil {
		return nil, err
	}
	limit := 100
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	list, err := h.opts.Store.ListTerminalSessions(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make(api.ListTerminalSessions200JSONResponse, 0, len(list))
	for _, t := range list {
		if !p.Grants.AllowsEnv(t.EnvironmentID) {
			continue // sessions on hosts of other tenants
		}
		out = append(out, api.TerminalSession{Id: t.ID, Kind: api.TerminalSessionKind(t.Kind), Username: t.Username, EnvironmentId: t.EnvironmentID, ContainerId: t.ContainerID,
			ContainerName: t.ContainerName, Command: t.Command, StartedAt: t.StartedAt, EndedAt: t.EndedAt, ExitCode: t.ExitCode,
			HasRecording: t.Recording != ""})
	}
	return out, nil
}

func (h *handlers) GetTerminalRecording(ctx context.Context, req api.GetTerminalRecordingRequestObject) (api.GetTerminalRecordingResponseObject, error) {
	p, err := require(ctx, auth.PermAuditRead)
	if err != nil {
		return nil, err
	}
	t, err := h.opts.Store.GetTerminalSession(ctx, req.SessionId)
	if err != nil || t.Recording == "" || !p.Grants.AllowsEnv(t.EnvironmentID) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Aufzeichnung nicht gefunden")
	}
	f, err := os.Open(t.Recording)
	if err != nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Aufzeichnung nicht gefunden")
	}
	st, _ := f.Stat()
	h.audit(ctx, auditEntry{Action: "terminal.recording.download", ResourceType: "terminal_session", ResourceID: t.ID,
		ResourceName: t.ContainerName, EnvironmentID: t.EnvironmentID, Outcome: "success"})
	return api.GetTerminalRecording200ApplicationxAsciicastResponse{Body: f, ContentLength: st.Size()}, nil
}
