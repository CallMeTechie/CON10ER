package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/util/exec"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/kube"
	"github.com/callmetechie/con10er/internal/store"
)

// terminalPod is the kind of terminal sessions in Kubernetes pods.
const terminalPod = "pod"

// kubernetesRoutes adds the WebSocket endpoints of pods: logs and terminal.
// They use the same message formats as the container endpoints, so the
// log viewer and terminal of the UI work unchanged.
func (h *handlers) kubernetesRoutes(r chi.Router) {
	r.Get("/environments/{envId}/kubernetes/pods/{namespace}/{pod}/logs/stream", h.streamPodLogs)
	r.Get("/environments/{envId}/kubernetes/pods/{namespace}/{pod}/exec", h.execPod)
}

// podContainer returns the pod and the chosen (or first) container.
func (h *handlers) podContainer(r *http.Request, perm string) (*kube.Client, store.Environment, *corev1.Pod, string, error) {
	ctx := r.Context()
	c, e, err := h.kubeClient(ctx, perm, chi.URLParam(r, "envId"))
	if err != nil {
		return nil, e, nil, "", err
	}
	pod, err := c.Pod(ctx, chi.URLParam(r, "namespace"), chi.URLParam(r, "pod"))
	if err != nil {
		return nil, e, nil, "", kubeError(err, e.DockerHost)
	}
	names := make([]string, 0, len(pod.Spec.Containers))
	for _, ct := range pod.Spec.Containers {
		names = append(names, ct.Name)
	}
	container := r.URL.Query().Get("container")
	switch {
	case container == "" && len(names) > 0:
		container = names[0]
	case !slices.Contains(names, container):
		return nil, e, nil, "", errStatus(http.StatusNotFound, "not_found", "Container "+container+" gibt es in diesem Pod nicht")
	}
	return c, e, pod, container, nil
}

// streamPodLogs follows the log of a container in a pod over a WebSocket.
func (h *handlers) streamPodLogs(w http.ResponseWriter, r *http.Request) {
	c, _, pod, container, err := h.podContainer(r, auth.PermContainerLogs)
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	tail := int64(200)
	if v := r.URL.Query().Get("tail"); v == "all" {
		tail = 0
	} else if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 && n <= 100000 {
		tail = n
	}
	var since *time.Time
	if v := r.URL.Query().Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			since = &t
		}
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	ctx := conn.CloseRead(r.Context())
	rc, err := c.StreamLogs(ctx, pod.Namespace, pod.Name, container, tail, since)
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, truncate(kube.Message(err, ""), 120))
		return
	}
	defer func() { _ = rc.Close() }()

	out := make(chan logMessage, logStreamQueue)
	emit := func(m logMessage) {
		select {
		case out <- m:
		default:
		}
	}
	stdout := &lineSplitter{stream: "stdout", emit: emit}
	go func() {
		defer close(out)
		_, _ = io.Copy(stdout, rc)
		stdout.flush()
	}()
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		case m, ok := <-out:
			if !ok {
				_ = conn.Close(websocket.StatusNormalClosure, "log stream ended")
				return
			}
			b, _ := json.Marshal(m)
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Write(wctx, websocket.MessageText, b)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

// wsWriter sends terminal output as binary WebSocket frames and records it.
type wsWriter struct {
	ctx  context.Context
	conn *websocket.Conn
	rec  *recording
	mu   sync.Mutex
}

func (w *wsWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.rec != nil {
		w.rec.output(p)
	}
	wctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
	defer cancel()
	if err := w.conn.Write(wctx, websocket.MessageBinary, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// execPod opens an interactive TTY in a container of a pod. It is recorded
// and audited like a container terminal (terminal session of kind "pod").
func (h *handlers) execPod(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := requireEnv(ctx, auth.PermContainerExec, chi.URLParam(r, "envId"))
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	c, env, pod, container, err := h.podContainer(r, auth.PermContainerExec)
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	if pod.Status.Phase != corev1.PodRunning {
		h.writeAPIError(w, r, errStatus(http.StatusConflict, "not_running", "Der Pod läuft nicht ("+kube.PodStatus(*pod)+")"))
		return
	}
	argv, err := terminalCommand(r.URL.Query().Get("cmd"))
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	cols, rows := parseSize(r.URL.Query().Get("cols"), 80, 1000), parseSize(r.URL.Query().Get("rows"), 24, 500)

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(64 << 10)
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()

	ts := store.TerminalSession{ID: uuid.NewString(), Kind: terminalPod, UserID: p.User.ID, Username: p.User.Username, EnvironmentID: env.ID,
		ContainerID: pod.Namespace + "/" + pod.Name + "/" + container, ContainerName: pod.Name + " (" + container + ")",
		Command: strings.Join(argv, " "), StartedAt: time.Now()}
	rec := h.openRecording(ts.ID, cols, rows, ts.StartedAt)
	if rec != nil {
		ts.Recording = rec.path
		defer rec.close()
	}
	if err := h.opts.Store.CreateTerminalSession(ctx, ts); err != nil {
		h.log.Error("store terminal session", "err", err)
	}
	h.audit(r.Context(), auditEntry{Action: "kubernetes.pod.exec", ResourceType: "kubernetes", ResourceID: "Pod/" + pod.Namespace + "/" + pod.Name,
		ResourceName: pod.Name, EnvironmentID: env.ID, Outcome: outcomeSuccess,
		Details: map[string]any{"terminalSession": ts.ID, "namespace": pod.Namespace, "container": container, "command": ts.Command, "recorded": rec != nil}})

	hello, _ := json.Marshal(terminalHello{Type: "session", ID: ts.ID, Recording: rec != nil})
	_ = conn.Write(ctx, websocket.MessageText, hello)

	stdinR, stdinW := io.Pipe()
	sizes := make(chan kube.TerminalSize, 4)
	sizes <- kube.TerminalSize{Width: uint16(cols), Height: uint16(rows)} //nolint:gosec // bounded by parseSize
	readCtx, readCancel := context.WithCancel(context.Background())
	defer readCancel()
	inDone := make(chan struct{})
	go func() { // browser → pod
		defer close(inDone)
		defer func() { _ = stdinW.Close() }()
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
				if _, err := io.WriteString(stdinW, in.Data); err != nil {
					return
				}
			case "resize":
				if in.Cols > 0 && in.Rows > 0 && in.Cols <= 1000 && in.Rows <= 500 {
					select {
					case sizes <- kube.TerminalSize{Width: uint16(in.Cols), Height: uint16(in.Rows)}: //nolint:gosec // bounded above
					default:
					}
					if rec != nil {
						rec.resize(in.Cols, in.Rows)
					}
				}
			}
		}
	}()
	execDone := make(chan error, 1)
	go func() {
		execDone <- c.Exec(ctx, pod.Namespace, pod.Name, container, argv, stdinR, &wsWriter{ctx: ctx, conn: conn, rec: rec}, sizes)
	}()
	browserGone := false
	var execErr error
	select {
	case execErr = <-execDone:
	case <-inDone:
		browserGone = true
		cancel()
		execErr = <-execDone
	}
	cancel()
	_ = stdinR.Close()

	var code *int
	var ee exec.CodeExitError
	switch {
	case execErr == nil:
		code = ptr(0)
	case errors.As(execErr, &ee):
		code = ptr(ee.Code)
	}
	ictx, icancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer icancel()
	_ = h.opts.Store.EndTerminalSession(ictx, ts.ID, time.Now(), code)
	if browserGone {
		return
	}
	reason := "session ended"
	switch {
	case code != nil:
		reason = fmt.Sprintf("exit %d", *code)
	case execErr != nil:
		reason = truncate("exec: "+kube.Message(execErr, env.DockerHost), 120)
	}
	_ = conn.Close(websocket.StatusNormalClosure, reason)
}
