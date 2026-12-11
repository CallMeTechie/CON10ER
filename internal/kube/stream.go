package kube

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/streaming/pkg/httpstream"
)

func logPath(ns, pod string) string {
	return "/api/v1/namespaces/" + url.PathEscape(ns) + "/pods/" + url.PathEscape(pod) + "/log"
}

// readLog returns the last lines of a container's log, at most limit bytes.
func (c *Client) readLog(ctx context.Context, ns, pod, container string, tail int64, previous bool, limit int64) ([]byte, error) {
	q := url.Values{"container": {container}, "tailLines": {strconv.FormatInt(tail, 10)}, "limitBytes": {strconv.FormatInt(limit, 10)}}
	if previous {
		q.Set("previous", "true")
	}
	resp, err := c.get(ctx, logPath(ns, pod), q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return io.ReadAll(io.LimitReader(resp.Body, limit+1))
}

// StreamLogs follows the log of a container with timestamps. since
// continues after a reconnect; tail limits the lines before it (0 = all).
func (c *Client) StreamLogs(ctx context.Context, ns, pod, container string, tail int64, since *time.Time) (io.ReadCloser, error) {
	if !c.Creds.InScope(ns) {
		return nil, ErrOutOfScope{ns}
	}
	q := url.Values{"container": {container}, "follow": {"true"}, "timestamps": {"true"}}
	if since != nil {
		q.Set("sinceTime", since.UTC().Format(time.RFC3339))
	} else if tail > 0 {
		q.Set("tailLines", strconv.FormatInt(tail, 10))
	}
	resp, err := c.get(ctx, logPath(ns, pod), q)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Pod returns one pod of the scope.
func (c *Client) Pod(ctx context.Context, ns, name string) (*corev1.Pod, error) {
	if !c.Creds.InScope(ns) {
		return nil, ErrOutOfScope{ns}
	}
	return getAs[corev1.Pod](ctx, c, gvrPods, ns, name)
}

// TerminalSize is a terminal size for Exec.
type TerminalSize = remotecommand.TerminalSize

// Exec runs an interactive command with a TTY in a container. The cluster
// is reached over WebSocket, with SPDY as fallback for older API servers.
// sizes delivers terminal size changes until ctx ends.
func (c *Client) Exec(ctx context.Context, ns, pod, container string, cmd []string, stdin io.Reader, stdout io.Writer, sizes <-chan TerminalSize) error {
	if !c.Creds.InScope(ns) {
		return ErrOutOfScope{ns}
	}
	q := url.Values{"container": {container}, "command": cmd, "stdin": {"true"}, "stdout": {"true"}, "tty": {"true"}}
	u, err := c.apiURL("/api/v1/namespaces/"+url.PathEscape(ns)+"/pods/"+url.PathEscape(pod)+"/exec", q)
	if err != nil {
		return err
	}
	cfg := c.Config()
	spdyExec, err := remotecommand.NewSPDYExecutor(cfg, http.MethodPost, u)
	if err != nil {
		return err
	}
	wsExec, err := remotecommand.NewWebSocketExecutor(cfg, http.MethodGet, u.String())
	if err != nil {
		return err
	}
	exec, err := remotecommand.NewFallbackExecutor(wsExec, spdyExec, func(err error) bool {
		return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
	})
	if err != nil {
		return err
	}
	return exec.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Tty: true, TerminalSizeQueue: sizeQueue{ctx: ctx, ch: sizes}})
}

type sizeQueue struct {
	ctx context.Context
	ch  <-chan TerminalSize
}

func (q sizeQueue) Next() *remotecommand.TerminalSize {
	select {
	case s := <-q.ch:
		return &s
	case <-q.ctx.Done():
		return nil
	}
}
