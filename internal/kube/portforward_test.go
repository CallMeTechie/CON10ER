package kube

import (
	"context"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/streaming/pkg/httpstream"
	"k8s.io/streaming/pkg/httpstream/spdy"
)

// fakePortForward is an API server that lists one ready pod and forwards
// its port 8443 to target (like the kubelet would).
func fakePortForward(t *testing.T, target string, refuse bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/api/v1/namespaces/con10er-system/pods":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"kind":"PodList","apiVersion":"v1","metadata":{},"items":[
				{"metadata":{"name":"con10er-agent-1","namespace":"con10er-system"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
				{"metadata":{"name":"con10er-agent-0","namespace":"con10er-system"},"status":{"phase":"Pending"}}]}`)
		case r.URL.Path == "/api/v1/namespaces/con10er-system/pods/con10er-agent-1/portforward" && r.Method == http.MethodPost:
			if _, err := httpstream.Handshake(r, w, []string{portForwardProtocol}); err != nil {
				return
			}
			streams := make(chan httpstream.Stream, 4)
			conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(s httpstream.Stream, _ <-chan struct{}) error {
				streams <- s
				return nil
			})
			if conn == nil {
				return
			}
			defer func() { _ = conn.Close() }()
			var errS httpstream.Stream
			for s := range streams {
				switch s.Headers().Get(corev1.StreamType) {
				case corev1.StreamTypeError:
					errS = s
				case corev1.StreamTypeData:
					if s.Headers().Get(corev1.PortHeader) != "8443" || refuse {
						_, _ = io.WriteString(errS, "an error occurred forwarding 8443 -> 8443: connection refused")
						_ = errS.Close()
						<-conn.CloseChan()
						return
					}
					up, err := net.Dial("tcp", target)
					if err != nil {
						return
					}
					go func() { _, _ = io.Copy(up, s); _ = up.(*net.TCPConn).CloseWrite() }()
					_, _ = io.Copy(s, up)
					_ = s.Close()
					<-conn.CloseChan()
					return
				}
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func echoServer(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				b, _ := io.ReadAll(c)
				_, _ = c.Write([]byte(strings.ToUpper(string(b))))
			}()
		}
	}()
	return l.Addr().String()
}

func fakeClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	creds, err := Credentials{Server: srv.URL, Token: "tok", CA: string(ca)}.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(creds)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDialPod(t *testing.T) {
	c := fakeClient(t, fakePortForward(t, echoServer(t), false))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pod, err := c.ReadyPod(ctx, SystemNamespace, EdgeAgentSelector)
	if err != nil || pod != "con10er-agent-1" {
		t.Fatalf("pod %q, %v", pod, err)
	}
	conn, err := c.DialPod(ctx, SystemNamespace, pod, EdgeAgentPort)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Write([]byte("hallo edge")); err != nil {
		t.Fatal(err)
	}
	if err := conn.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(conn)
	if err != nil || string(b) != "HALLO EDGE" {
		t.Fatalf("got %q, %v", b, err)
	}
}

func TestDialPodRefused(t *testing.T) {
	c := fakeClient(t, fakePortForward(t, echoServer(t), true))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := c.DialPod(ctx, SystemNamespace, "con10er-agent-1", EdgeAgentPort)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = conn.Write([]byte("x"))
	_, err = io.ReadAll(conn)
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("err = %v", err)
	}
}
