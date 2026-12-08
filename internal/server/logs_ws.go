package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/auth"
)

const (
	maxLogLine     = 16 << 10 // longer lines are cut
	logStreamQueue = 512
)

type logMessage struct {
	Stream string `json:"stream"`
	Line   string `json:"line"`
}

// streamLogs follows a container's logs over a WebSocket. Each message is a
// JSON object with the stream name and one line of output.
func (h *handlers) streamLogs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if _, err := require(ctx, auth.PermContainerLogs); err != nil {
		var he *httpError
		errors.As(err, &he)
		writeError(w, r, he.Status, he.Code, he.Message)
		return
	}
	envID, containerID := chi.URLParam(r, "envId"), chi.URLParam(r, "containerId")
	c, _, err := h.engine(ctx, envID)
	if err != nil {
		h.writeAPIError(w, r, err)
		return
	}
	insp, err := c.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		h.writeAPIError(w, r, dockerError(err))
		return
	}
	tail := r.URL.Query().Get("tail")
	if n, err := strconv.Atoi(tail); tail != "all" && (err != nil || n < 0 || n > 100000) {
		tail = "200"
	}
	timestamps := r.URL.Query().Get("timestamps") == "true"
	// since lets a reconnecting client continue without a gap (RFC 3339 or Unix seconds).
	since := ""
	if v := r.URL.Query().Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			since = strconv.FormatFloat(float64(t.UnixNano())/1e9, 'f', 9, 64)
		} else if _, err := strconv.ParseFloat(v, 64); err == nil {
			since = v
		}
		if since != "" {
			tail = "all"
		}
	}

	// websocket.Accept rejects cross-origin requests (Origin must match Host).
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	ctx = conn.CloseRead(ctx)

	rc, err := c.ContainerLogs(ctx, insp.Container.ID, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Follow: true, Tail: tail, Timestamps: timestamps, Since: since,
	})
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "logs unavailable")
		return
	}
	defer func() { _ = rc.Close() }()

	out := make(chan logMessage, logStreamQueue)
	var dropped sync.Once
	emit := func(m logMessage) {
		select {
		case out <- m:
		default:
			// The client is too slow; tell it once and keep the newest lines flowing.
			dropped.Do(func() { h.log.DebugContext(ctx, "log stream client too slow, dropping lines") })
		}
	}
	stdout := &lineSplitter{stream: "stdout", emit: emit}
	stderr := &lineSplitter{stream: "stderr", emit: emit}
	go func() {
		defer close(out)
		if insp.Container.Config != nil && insp.Container.Config.Tty {
			_, _ = io.Copy(stdout, rc)
		} else {
			_, _ = stdcopy.StdCopy(stdout, stderr, rc)
		}
		stdout.flush()
		stderr.flush()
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

func (h *handlers) writeAPIError(w http.ResponseWriter, r *http.Request, err error) {
	var he *httpError
	if errors.As(err, &he) {
		writeError(w, r, he.Status, he.Code, he.Message)
		return
	}
	h.log.ErrorContext(r.Context(), "request failed", "error", err, "path", r.URL.Path)
	writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
}

// lineSplitter turns a byte stream into lines. Invalid UTF-8 is replaced.
type lineSplitter struct {
	stream string
	emit   func(logMessage)
	buf    []byte
}

func (s *lineSplitter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			s.buf = append(s.buf, p...)
			if len(s.buf) >= maxLogLine {
				s.flush()
			}
			break
		}
		s.buf = append(s.buf, p[:i]...)
		s.flush()
		p = p[i+1:]
	}
	return n, nil
}

func (s *lineSplitter) flush() {
	if len(s.buf) == 0 {
		return
	}
	line := bytes.TrimSuffix(s.buf, []byte{'\r'})
	if len(line) > maxLogLine {
		line = line[:maxLogLine]
	}
	text := string(line)
	if !utf8.ValidString(text) {
		text = string(bytes.ToValidUTF8(line, []byte("�")))
	}
	s.emit(logMessage{Stream: s.stream, Line: text})
	s.buf = s.buf[:0]
}
