package kube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/transport/spdy"
	"k8s.io/streaming/pkg/httpstream"
)

// portForwardProtocol is the subprotocol of the port forward of a pod.
const portForwardProtocol = "portforward.k8s.io"

// ReadyPod returns the name of a running, ready pod matching selector in ns
// (one at random when there are several).
func (c *Client) ReadyPod(ctx context.Context, ns, selector string) (string, error) {
	pods, err := listAs[corev1.Pod](ctx, c, gvrPods, ns, selector)
	if err != nil {
		return "", err
	}
	var ready []string
	for _, p := range pods {
		if p.DeletionTimestamp != nil || p.Status.Phase != corev1.PodRunning {
			continue
		}
		for _, cond := range p.Status.Conditions {
			if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
				ready = append(ready, p.Name)
			}
		}
	}
	if len(ready) == 0 {
		return "", fmt.Errorf("kein bereiter Pod mit %s in %s", selector, ns)
	}
	return ready[rand.IntN(len(ready))], nil //nolint:gosec // load spreading
}

// DialPod opens a TCP connection to port of a pod through the port forward
// of the API server (SPDY, as kubectl port-forward). The API server checks
// the right pods/portforward; the connection ends inside the pod on
// localhost, so the pod may listen on 127.0.0.1 only.
func (c *Client) DialPod(ctx context.Context, ns, pod string, port int) (net.Conn, error) {
	u, err := c.apiURL("/api/v1/namespaces/"+ns+"/pods/"+pod+"/portforward", nil)
	if err != nil {
		return nil, err
	}
	tr, up, err := spdy.RoundTripperFor(c.Config())
	if err != nil {
		return nil, err
	}
	dialer := spdy.NewDialerForStreaming(up, &http.Client{Transport: tr}, http.MethodPost, u)
	type result struct {
		conn httpstream.Connection
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		conn, proto, err := dialer.Dial(portForwardProtocol)
		if err == nil && proto != portForwardProtocol {
			_ = conn.Close()
			conn, err = nil, fmt.Errorf("port forward: unerwartetes Protokoll %q", proto)
		}
		ch <- result{conn, err}
	}()
	var conn httpstream.Connection
	select {
	case <-ctx.Done():
		go func() {
			if r := <-ch; r.conn != nil {
				_ = r.conn.Close()
			}
		}()
		return nil, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return nil, fmt.Errorf("port forward zu %s/%s: %w", ns, pod, r.err)
		}
		conn = r.conn
	}
	h := http.Header{}
	h.Set(corev1.StreamType, corev1.StreamTypeError)
	h.Set(corev1.PortHeader, strconv.Itoa(port))
	h.Set(corev1.PortForwardRequestIDHeader, "0")
	errStream, err := conn.CreateStream(h)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	// The error stream is read only.
	_ = errStream.Close()
	h.Set(corev1.StreamType, corev1.StreamTypeData)
	data, err := conn.CreateStream(h)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	pc := &podConn{conn: conn, data: data, addr: podAddr(ns + "/" + pod + ":" + strconv.Itoa(port))}
	go pc.watchErrors(errStream)
	return pc, nil
}

// podConn is a port-forwarded connection.
type podConn struct {
	conn httpstream.Connection
	data httpstream.Stream
	addr podAddr

	mu     sync.Mutex
	remote error
	once   sync.Once
}

// watchErrors reads the error stream: the kubelet reports there when it
// cannot connect to the port in the pod.
func (c *podConn) watchErrors(s httpstream.Stream) {
	msg, _ := io.ReadAll(io.LimitReader(s, 4096))
	if m := strings.TrimSpace(string(msg)); m != "" {
		c.mu.Lock()
		c.remote = errors.New(m)
		c.mu.Unlock()
		_ = c.Close()
	}
}

func (c *podConn) err(err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.remote != nil {
		return c.remote
	}
	return err
}

func (c *podConn) Read(b []byte) (int, error) {
	n, err := c.data.Read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		err = c.err(err)
	}
	if n == 0 && errors.Is(err, io.EOF) {
		if e := c.err(nil); e != nil {
			err = e
		}
	}
	return n, err
}

func (c *podConn) Write(b []byte) (int, error) {
	n, err := c.data.Write(b)
	if err != nil {
		err = c.err(err)
	}
	return n, err
}

// CloseWrite half-closes the connection (the SPDY stream sends its FIN).
func (c *podConn) CloseWrite() error { return c.data.Close() }

func (c *podConn) Close() error {
	c.once.Do(func() {
		_ = c.data.Reset()
		_ = c.conn.Close()
	})
	return nil
}

func (c *podConn) LocalAddr() net.Addr  { return podAddr("con10er") }
func (c *podConn) RemoteAddr() net.Addr { return c.addr }

// Deadlines are not supported by the stream; the callers bound their
// work with contexts and close the connection.
func (c *podConn) SetDeadline(time.Time) error      { return nil }
func (c *podConn) SetReadDeadline(time.Time) error  { return nil }
func (c *podConn) SetWriteDeadline(time.Time) error { return nil }

type podAddr string

func (a podAddr) Network() string { return "kube-portforward" }
func (a podAddr) String() string  { return string(a) }
