package agent

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/edgeproxy"
)

// serveEdgeProxy is the proxy stream of CON10ER Edge (M30): it resolves
// <service>.<network> through the Docker API, checks the address with the
// host guard, connects and then carries the raw connection over the
// stream.
func (a *Agent) serveEdgeProxy(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(edgeproxy.HeaderProtocol) != strconv.Itoa(edgeproxy.ProtocolVersion) {
		http.Error(w, "proxy stream protocol "+r.Header.Get(edgeproxy.HeaderProtocol)+" not supported (agent speaks "+
			strconv.Itoa(edgeproxy.ProtocolVersion)+")", http.StatusUpgradeRequired)
		return
	}
	if r.Header.Get("Upgrade") != edgeproxy.Upgrade {
		http.Error(w, "upgrade required", http.StatusUpgradeRequired)
		return
	}
	req, err := edgeproxy.ParseRequest(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	dc, err := client.New(client.WithHost(a.cfg.DockerHost))
	if err != nil {
		http.Error(w, "docker client: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = dc.Close() }()
	ip, err := edgeproxy.ResolveContainer(ctx, dc, req.Project, req.Service, req.Network)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, edgeproxy.ErrTargetBlocked) {
			status = http.StatusForbidden
		}
		a.log.Warn("edge proxy target", "service", req.Service, "network", req.Network, "error", err)
		http.Error(w, err.Error(), status)
		return
	}
	var d net.Dialer
	up, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(ip, uint16(req.Port)).String()) //nolint:gosec // port checked in ParseRequest
	if err != nil {
		http.Error(w, "connect: "+err.Error(), http.StatusBadGateway)
		return
	}
	conn, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		_ = up.Close()
		return
	}
	_, _ = conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: " + edgeproxy.Upgrade + "\r\nConnection: Upgrade\r\n\r\n"))
	// Bytes the HTTP server read ahead belong to the connection.
	if n := buf.Reader.Buffered(); n > 0 {
		pending, _ := buf.Peek(n)
		if _, err := up.Write(pending); err != nil {
			_ = up.Close()
			_ = conn.Close()
			return
		}
	}
	// The client's end of the stream half-closes the container connection;
	// the end of the container's answer closes the stream (a yamux stream
	// half-closes on Close) and then everything.
	go func() {
		_, _ = io.Copy(up, conn)
		if tc, ok := up.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	_, _ = io.Copy(conn, up)
	_ = conn.Close()
	time.AfterFunc(5*time.Second, func() { _ = up.Close() })
}
