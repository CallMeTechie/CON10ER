package cloudproxy

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Dial opens a connection to the filtered API, for docker.Registry.AddRemote
// and the Unix socket of docker compose.
func (p *Proxy) Dial(ctx context.Context) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client, server := newPipe()
	go func() { _ = p.server.Serve(&oneConn{conn: server}) }()
	return client, nil
}

// oneConn is a listener with a single connection. Serve returns after it, the
// connection lives on until one side closes it.
type oneConn struct{ conn net.Conn }

func (l *oneConn) Accept() (net.Conn, error) {
	if l.conn == nil {
		return nil, net.ErrClosed
	}
	c := l.conn
	l.conn = nil
	return c, nil
}

func (l *oneConn) Close() error   { return nil }
func (l *oneConn) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "cloudproxy" }

// pipeConn is one end of an in-memory connection. Unlike net.Pipe it can close
// one direction, which ends the input of an attached process.
type pipeConn struct {
	in, out net.Conn
	once    *sync.Once
	closed  chan struct{} // this end was closed
	peer    chan struct{} // the other end was closed
}

func newPipe() (a, b *pipeConn) {
	r1, w1 := net.Pipe()
	r2, w2 := net.Pipe()
	ca, cb := make(chan struct{}), make(chan struct{})
	a = &pipeConn{in: r1, out: w2, once: new(sync.Once), closed: ca, peer: cb}
	b = &pipeConn{in: r2, out: w1, once: new(sync.Once), closed: cb, peer: ca}
	return a, b
}

func (c *pipeConn) Read(b []byte) (int, error)  { return c.in.Read(b) }
func (c *pipeConn) Write(b []byte) (int, error) { return c.out.Write(b) }
func (c *pipeConn) CloseWrite() error           { return c.out.Close() }
func (c *pipeConn) LocalAddr() net.Addr         { return pipeAddr{} }
func (c *pipeConn) RemoteAddr() net.Addr        { return pipeAddr{} }

func (c *pipeConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	_ = c.in.Close()
	return c.out.Close()
}

func (c *pipeConn) SetDeadline(t time.Time) error {
	_ = c.in.SetReadDeadline(t)
	return c.out.SetWriteDeadline(t)
}
func (c *pipeConn) SetReadDeadline(t time.Time) error  { return c.in.SetReadDeadline(t) }
func (c *pipeConn) SetWriteDeadline(t time.Time) error { return c.out.SetWriteDeadline(t) }

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

// hijack sends a checked request to Docker and joins both connections (attach,
// exec). Each session has a connection of its own that is closed afterwards,
// so nothing the customer sends can become a second request to Docker.
func (c *call) hijack(path string, q url.Values, body string) error {
	if !strings.EqualFold(c.r.Header.Get("Upgrade"), "tcp") {
		return &refusal{http.StatusBadRequest, "CON10ER Cloud: Upgrade: tcp erforderlich"}
	}
	ctx := c.r.Context()
	up, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = up.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = up.Close() })
	defer stop()
	req, err := c.request(http.MethodPost, path, q, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	if err := req.Write(up); err != nil {
		return err
	}
	upBuf := bufio.NewReader(up)
	res, err := http.ReadResponse(upBuf, req)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		if res.StatusCode < http.StatusBadRequest {
			_ = res.Body.Close()
			return &refusal{http.StatusBadGateway, "CON10ER Cloud: keine Verbindung zum Container"}
		}
		return c.relay(res)
	}
	_ = res.Body.Close()
	conn, buf, err := http.NewResponseController(c.w).Hijack()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Time{})
	head := "HTTP/1.1 101 UPGRADED\r\n"
	if t := res.Header.Get("Content-Type"); t != "" {
		head += "Content-Type: " + t + "\r\n"
	}
	// From here on the answer is written: errors only end the session.
	if _, err := io.WriteString(conn, head+"Connection: Upgrade\r\nUpgrade: tcp\r\n\r\n"); err != nil {
		return nil
	}
	stop() // the end of the customer's input ends the request, not the session
	broken := make(chan struct{})
	go func() {
		if _, err := io.Copy(up, buf); err != nil {
			close(broken)
			return
		}
		closeWrite(up)
	}()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(conn, upBuf)
		close(done)
	}()
	var gone chan struct{} // nil waits forever
	if pc, ok := conn.(*pipeConn); ok {
		gone = pc.peer
	}
	select {
	case <-done:
	case <-broken:
	case <-gone:
	}
	return nil
}
