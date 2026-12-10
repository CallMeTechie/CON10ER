package kube

import (
	"context"
	"io"
	"net/http"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

// StreamLogs follows the log of a container. since continues after a
// reconnect; tail limits the lines before it (0 = all).
func (c *Client) StreamLogs(ctx context.Context, ns, pod, container string, tail int64, since *time.Time) (io.ReadCloser, error) {
	if !c.Creds.InScope(ns) {
		return nil, ErrOutOfScope{ns}
	}
	opts := &corev1.PodLogOptions{Container: container, Follow: true, Timestamps: true}
	if since != nil {
		opts.SinceTime = &metav1.Time{Time: *since}
	} else if tail > 0 {
		opts.TailLines = &tail
	}
	return c.Core.Pods(ns).GetLogs(pod, opts).Stream(ctx)
}

// Pod returns one pod of the scope.
func (c *Client) Pod(ctx context.Context, ns, name string) (*corev1.Pod, error) {
	if !c.Creds.InScope(ns) {
		return nil, ErrOutOfScope{ns}
	}
	return c.Core.Pods(ns).Get(ctx, name, metav1.GetOptions{})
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
	req := c.Core.RESTClient().Post().Resource("pods").Namespace(ns).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{Container: container, Command: cmd, Stdin: true, Stdout: true, Stderr: false, TTY: true},
			scheme.ParameterCodec)
	cfg := c.Config()
	spdyExec, err := remotecommand.NewSPDYExecutor(cfg, http.MethodPost, req.URL())
	if err != nil {
		return err
	}
	wsExec, err := remotecommand.NewWebSocketExecutor(cfg, http.MethodGet, req.URL().String())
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
