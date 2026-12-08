// Package tunnel carries multiplexed streams between server and agent.
//
// Layering (outside in): HTTPS/WSS (possibly terminated by a reverse proxy)
// → WebSocket binary messages → TLS 1.3 with mutual certificate checks
// against the internal CA → yamux streams. The server opens streams to the
// agent (Docker API, agent endpoints); the agent can open streams to the
// server (certificate renewal).
package tunnel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/callmetechie/con10er/internal/pki"
)

// ConnectPath is the WebSocket endpoint agents dial.
const ConnectPath = "/agent/v1/connect"

// EnrollPath is the HTTPS endpoint for enrollment.
const EnrollPath = "/agent/v1/enroll"

// ProtocolVersion is announced by the agent; the server rejects others.
const ProtocolVersion = "1"

// HeaderProtocol carries ProtocolVersion on the WebSocket request.
const HeaderProtocol = "X-Con10er-Agent-Protocol"

// HeaderAgentVersion carries the agent's software version.
const HeaderAgentVersion = "X-Con10er-Agent-Version"

func yamuxConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.KeepAliveInterval = 15 * time.Second
	c.ConnectionWriteTimeout = 30 * time.Second
	c.LogOutput = io.Discard
	c.MaxStreamWindowSize = 1 << 20
	return c
}

// ServerSession is an authenticated agent connection on the server side.
type ServerSession struct {
	*yamux.Session
	EnvironmentID string
	Cert          *x509.Certificate
	AgentVersion  string
	RemoteAddr    string
}

// Accept upgrades an HTTP request to an agent tunnel. The TLS handshake
// requires a client certificate signed by ca. The caller must check that the
// certificate is still the current one for the environment.
func Accept(w http.ResponseWriter, r *http.Request, ca *pki.CA, serverCert tls.Certificate) (*ServerSession, error) {
	if r.Header.Get(HeaderProtocol) != ProtocolVersion {
		http.Error(w, "unsupported agent protocol version", http.StatusUpgradeRequired)
		return nil, fmt.Errorf("agent protocol %q not supported", r.Header.Get(HeaderProtocol))
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // agents send no Origin
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(-1)
	nc := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	tc := tls.Server(nc, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{serverCert},
		ClientCAs:    ca.Pool(),
		ClientAuth:   tls.RequireAndVerifyClientCert,
	})
	hctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := tc.HandshakeContext(hctx); err != nil {
		_ = nc.Close()
		return nil, fmt.Errorf("agent TLS handshake: %w", err)
	}
	peer := tc.ConnectionState().PeerCertificates[0]
	envID, ok := pki.EnvironmentFromCert(peer)
	if !ok {
		_ = tc.Close()
		return nil, errors.New("agent certificate has no environment")
	}
	sess, err := yamux.Client(tc, yamuxConfig())
	if err != nil {
		_ = tc.Close()
		return nil, err
	}
	return &ServerSession{Session: sess, EnvironmentID: envID, Cert: peer,
		AgentVersion: r.Header.Get(HeaderAgentVersion), RemoteAddr: r.RemoteAddr}, nil
}

// Dial connects an agent to the server. serverURL is the base URL of the
// server (https://... or http://...).
func Dial(ctx context.Context, serverURL string, cert tls.Certificate, caPool *x509.CertPool, agentVersion string, httpClient *http.Client) (*yamux.Session, error) {
	u := strings.TrimRight(serverURL, "/") + ConnectPath
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	hdr := http.Header{}
	hdr.Set(HeaderProtocol, ProtocolVersion)
	hdr.Set(HeaderAgentVersion, agentVersion)
	ws, res, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: hdr, HTTPClient: httpClient})
	if res != nil && res.Body != nil {
		_ = res.Body.Close()
	}
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(-1)
	nc := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	tc := tls.Client(nc, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		RootCAs:      caPool,
		ServerName:   pki.ServerName,
	})
	hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := tc.HandshakeContext(hctx); err != nil {
		_ = nc.Close()
		return nil, fmt.Errorf("server TLS handshake: %w", err)
	}
	sess, err := yamux.Server(tc, yamuxConfig())
	if err != nil {
		_ = tc.Close()
		return nil, err
	}
	return sess, nil
}

// StreamDialer adapts a yamux session to a DialContext function.
func StreamDialer(s *yamux.Session) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		type result struct {
			c   net.Conn
			err error
		}
		ch := make(chan result, 1)
		go func() {
			c, err := s.OpenStream()
			ch <- result{c, err}
		}()
		select {
		case r := <-ch:
			return r.c, r.err
		case <-ctx.Done():
			go func() {
				if r := <-ch; r.c != nil {
					_ = r.c.Close()
				}
			}()
			return nil, ctx.Err()
		}
	}
}

// HTTPClient returns an HTTP client whose connections are tunnel streams.
func HTTPClient(s *yamux.Session) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext:         StreamDialer(s),
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}}
}

// AgentHost is the placeholder host name used for requests over the tunnel.
const AgentHost = "agent.con10er.invalid"
