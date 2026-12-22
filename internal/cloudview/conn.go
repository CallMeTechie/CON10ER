package cloudview

import (
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// oneConn is a listener with a single connection.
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
func (l *oneConn) Addr() net.Addr { return addr{} }

type addr struct{}

func (addr) Network() string { return "pipe" }
func (addr) String() string  { return "cloudview" }

// pipeConn is one end of a connection in memory that can close its writing
// side on its own, which ends the input of a program in a container.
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
	return &pipeConn{in: r1, out: w2, once: new(sync.Once), closed: ca, peer: cb},
		&pipeConn{in: r2, out: w1, once: new(sync.Once), closed: cb, peer: ca}
}

// Read reports the end of the input only when the other end has closed its
// writing side; when the other end is gone it reports that, so a session that
// waits for output ends too.
func (c *pipeConn) Read(b []byte) (int, error) {
	n, err := c.in.Read(b)
	if errors.Is(err, io.EOF) {
		select {
		case <-c.peer:
			return n, net.ErrClosed
		default:
		}
	}
	return n, err
}

func (c *pipeConn) Write(b []byte) (int, error) { return c.out.Write(b) }

// CloseWrite ends the input of the other side.
func (c *pipeConn) CloseWrite() error    { return c.out.Close() }
func (c *pipeConn) LocalAddr() net.Addr  { return addr{} }
func (c *pipeConn) RemoteAddr() net.Addr { return addr{} }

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
