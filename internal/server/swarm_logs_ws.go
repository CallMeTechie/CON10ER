package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/auth"
	sw "github.com/callmetechie/con10er/internal/swarm"
)

// serviceLogMessage is one line of a service's logs with the task it came from.
type serviceLogMessage struct {
	Task   string `json:"task"`
	TaskID string `json:"taskId,omitempty"`
	Node   string `json:"node,omitempty"`
	Stream string `json:"stream"`
	Time   string `json:"time,omitempty"`
	Line   string `json:"line"`
}

// streamServiceLogs follows the logs of all tasks of a swarm service over a
// WebSocket (?task= limits it to one task).
func (h *handlers) streamServiceLogs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	envID, serviceID := chi.URLParam(r, "envId"), chi.URLParam(r, "serviceId")
	if _, err := requireEnv(ctx, auth.PermContainerLogs, envID); err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	c, _, err := h.swarmEngine(ctx, auth.PermSwarmRead, envID)
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	res, err := c.ServiceInspect(ctx, serviceID, client.ServiceInspectOptions{})
	if err != nil {
		h.writeAPIError(w, r, swarmError(err, "Service"))
		return
	}
	svc := res.Service
	tail := r.URL.Query().Get("tail")
	if n, err := strconv.Atoi(tail); tail != "all" && (err != nil || n < 0 || n > 10000) {
		tail = "100"
	}
	onlyTask := r.URL.Query().Get("task")

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	ctx = conn.CloseRead(ctx)

	rc, err := serviceLogs(ctx, c, svc.ID, tail, "", true, true)
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "logs unavailable")
		return
	}
	defer func() { _ = rc.Close() }()

	// Task names, refreshed when an unknown task shows up (new tasks during
	// an update or a scale-up).
	var mu sync.Mutex
	names, nodes := taskNames(ctx, c, svc)
	lastRefresh := time.Now()
	lookup := func(id string) (string, string) {
		mu.Lock()
		defer mu.Unlock()
		if _, ok := names[id]; !ok && time.Since(lastRefresh) > 2*time.Second {
			names, nodes = taskNames(ctx, c, svc)
			lastRefresh = time.Now()
		}
		n := names[id]
		if n == "" {
			n = id
		}
		return n, nodes[id]
	}

	out := make(chan serviceLogMessage, logStreamQueue)
	emit := func(m logMessage) {
		l := sw.ParseLogLine(m.Line, true)
		if onlyTask != "" && l.TaskID != onlyTask {
			return
		}
		name, node := lookup(l.TaskID)
		select {
		case out <- serviceLogMessage{Task: name, TaskID: l.TaskID, Node: node, Stream: m.Stream, Time: l.Time, Line: l.Text}:
		default:
			// The client is too slow; keep the newest lines flowing.
		}
	}
	go func() {
		defer close(out)
		_ = demuxServiceLogs(rc, svc, emit)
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
