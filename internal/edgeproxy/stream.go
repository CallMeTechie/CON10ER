// Package edgeproxy is the proxy stream of the agent protocol (M30): CON10ER
// Edge opens a stream over the existing agent connection and asks the agent
// to connect it to a container of a project. The agent resolves
// <service>.<network> through the Docker API and checks the address with
// the host guard (only container addresses in project networks).
//
// Like every stream of the agent connection it starts as HTTP/1.1: a GET on
// Path with Upgrade: con10er-proxy and the protocol version in a header.
// The agent answers 101 and from then on the stream carries the raw TCP
// connection; any other status is an error with a text body.
package edgeproxy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Path is the agent endpoint of the proxy stream.
const Path = "/_agent/proxy"

// Upgrade is the upgrade token of the proxy stream.
const Upgrade = "con10er-proxy"

// HeaderProtocol carries ProtocolVersion.
const HeaderProtocol = "X-Con10er-Proxy-Protocol"

// ProtocolVersion is the version of the proxy stream.
const ProtocolVersion = 1

// HeaderToken carries the shared token of the proxy in a Kubernetes
// cluster (M31); the agent of a Docker host is authenticated by its
// connection instead.
const HeaderToken = "X-Con10er-Proxy-Token" //nolint:gosec // a header name, not a credential

// Capability is announced by agents that serve the proxy stream (in the
// agent info); the server checks it before using an agent for Edge.
var Capability = "proxy-stream/" + strconv.Itoa(ProtocolVersion)

// SwarmCapability is announced by agents that also reach the services of a
// swarm (M31): they resolve the tasks of a service in an attachable overlay
// network and join that network with their own container.
const SwarmCapability = "proxy-swarm/1"

// Target modes of a request.
const (
	// ModeCompose is a container of a Compose project (the default).
	ModeCompose = ""
	// ModeSwarm is a service of a swarm stack in an overlay network.
	ModeSwarm = "swarm"
	// ModeKubernetes is a Service of a namespace, reached through the
	// cluster DNS (<service>.<namespace>.svc).
	ModeKubernetes = "kubernetes"
)

// Request names the container (or service) to connect to.
type Request struct {
	Mode    string
	Project string
	Service string
	Network string
	Port    int
	// Token is sent as HeaderToken (Kubernetes proxy only).
	Token string
}

// Query encodes a request as URL query.
func (r Request) Query() string {
	v := url.Values{}
	if r.Mode != ModeCompose {
		v.Set("mode", r.Mode)
	}
	if r.Project != "" {
		v.Set("project", r.Project)
	}
	v.Set("service", r.Service)
	if r.Network != "" {
		v.Set("network", r.Network)
	}
	v.Set("port", strconv.Itoa(r.Port))
	return v.Encode()
}

// ParseRequest reads a request from a URL query.
func ParseRequest(q url.Values) (Request, error) {
	p, err := strconv.Atoi(q.Get("port"))
	if err != nil || p < 1 || p > 65535 {
		return Request{}, errors.New("invalid port")
	}
	r := Request{Mode: q.Get("mode"), Project: q.Get("project"), Service: q.Get("service"), Network: q.Get("network"), Port: p}
	switch r.Mode {
	case ModeCompose, ModeSwarm:
		if r.Service == "" || r.Network == "" {
			return Request{}, errors.New("service and network are required")
		}
	case ModeKubernetes:
		if r.Service == "" || r.Project == "" {
			return Request{}, errors.New("service and namespace are required")
		}
	default:
		return Request{}, errors.New("unknown mode " + r.Mode)
	}
	return r, nil
}

// Error is a refusal of the agent.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("agent refused proxy stream (%d): %s", e.Status, e.Message)
}

// Open asks the agent on stream to connect to the container of req. On
// success the returned connection carries the TCP connection; on failure
// stream is closed.
func Open(ctx context.Context, stream net.Conn, req Request) (net.Conn, error) {
	if dl, ok := ctx.Deadline(); ok {
		_ = stream.SetDeadline(dl)
	} else {
		_ = stream.SetDeadline(time.Now().Add(30 * time.Second))
	}
	hr, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://agent"+Path+"?"+req.Query(), nil)
	hr.Header.Set("Connection", "Upgrade")
	hr.Header.Set("Upgrade", Upgrade)
	hr.Header.Set(HeaderProtocol, strconv.Itoa(ProtocolVersion))
	if req.Token != "" {
		hr.Header.Set(HeaderToken, req.Token)
	}
	if err := hr.Write(stream); err != nil {
		_ = stream.Close()
		return nil, err
	}
	br := bufio.NewReader(stream)
	res, err := http.ReadResponse(br, hr)
	if err != nil {
		_ = stream.Close()
		return nil, err
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		_ = res.Body.Close()
		_ = stream.Close()
		return nil, &Error{Status: res.StatusCode, Message: strings.TrimSpace(string(body))}
	}
	_ = stream.SetDeadline(time.Time{})
	return &bufConn{Conn: stream, r: br}, nil
}

// bufConn reads what the response reader buffered first.
type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// CloseWrite half-closes the stream: a yamux stream sends its FIN on
// Close and can still read until the agent closes its side.
func (c *bufConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return c.Close()
}
