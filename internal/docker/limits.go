package docker

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"net/http"
	"net/http/httptrace"
	"path"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/moby/moby/api/types/jsonstream"
	"github.com/moby/moby/client"
)

// A remote host belongs to whoever runs it, which may be a customer. What
// it answers must not fill the memory of the server: JSON answers have a
// limit each and one for all answers of the host that are read at the same
// time. Logs, archives, images and terminals have none; they are passed on
// as streams.

// Limits of a remote host.
const (
	maxAnswer  = 32 << 20 // one JSON answer
	maxMessage = 4 << 20  // one message of a JSON stream (events, pull progress)
	maxInUse   = 96 << 20 // all answers of the host being read
)

// ErrAnswerTooLarge is returned when a host sends more than the limits allow.
var ErrAnswerTooLarge = errors.New("the answer of the host is too large")

// hostLimits is the state of one remote host.
type hostLimits struct{ inUse atomic.Int64 }

var apiVersionRE = regexp.MustCompile(`^/v[0-9.]+/`)

// streams reports whether the answer to r is passed on or read message by
// message (Messages) instead of being kept as a whole.
func streams(r *http.Request) bool {
	p := "/" + strings.TrimPrefix(apiVersionRE.ReplaceAllString(r.URL.Path, "/"), "/")
	area, last := strings.Split(p, "/")[1], path.Base(p)
	switch r.Method {
	case http.MethodGet:
		return last == "logs" || area == "containers" && (last == "archive" || last == "export") || area == "images" && last == "get" ||
			area == "containers" && last == "stats" && r.URL.Query().Get("stream") != "false" && r.URL.Query().Get("stream") != "0"
	case http.MethodPost:
		return p == "/images/create" || p == "/images/load" || p == "/build" || area == "images" && last == "push" || area == "plugins"
	}
	return false
}

// opts adds the limits to a client whose connections come from dial. The
// client offers no way to wrap an answer, so the connection counts: a trace
// tells it which request it carries.
func (l *hostLimits) opts(dial func(ctx context.Context) (net.Conn, error)) []client.Opt {
	return []client.Opt{
		client.WithDialContext(func(ctx context.Context, _, _ string) (net.Conn, error) {
			c, err := dial(ctx)
			if err != nil {
				return nil, err
			}
			hc := &hostConn{Conn: c, l: l}
			if cw, ok := c.(client.CloseWriter); ok {
				return &halfConn{hc, cw}, nil
			}
			return hc, nil
		}),
		client.WithHTTPRequestHook(func(r *http.Request) error {
			// The transport must not unpack: a small answer could become a large one.
			r.Header.Set("Accept-Encoding", "identity")
			free := streams(r)
			var hc *hostConn
			*r = *r.WithContext(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{
				GotConn: func(i httptrace.GotConnInfo) {
					switch c := i.Conn.(type) {
					case *hostConn:
						hc = c
					case *halfConn:
						hc = c.hostConn
					}
					if hc != nil {
						hc.begin(free)
					}
				},
				PutIdleConn: func(error) {
					if hc != nil {
						hc.begin(true)
					}
				},
			}))
			return nil
		}),
	}
}

// hostConn counts what the host answers to one request after the other.
// Upgraded connections (attach, exec) carry no request and are not counted.
type hostConn struct {
	net.Conn
	l *hostLimits

	mu      sync.Mutex
	counted bool
	n       int64
}

func (c *hostConn) begin(free bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.l.inUse.Add(-c.n)
	c.n, c.counted = 0, !free
}

func (c *hostConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.counted {
		return n, err
	}
	c.n += int64(n)
	if all := c.l.inUse.Add(int64(n)); c.n > maxAnswer || all > maxInUse {
		return 0, ErrAnswerTooLarge
	}
	return n, err
}

func (c *hostConn) Close() error {
	c.begin(true)
	return c.Conn.Close()
}

// halfConn is a hostConn whose connection can close only its sending side:
// that ends the input of an attached container.
type halfConn struct {
	*hostConn
	cw client.CloseWriter
}

func (c *halfConn) CloseWrite() error { return c.cw.CloseWrite() }

// Messages limits the size of each JSON value of a stream like events,
// statistics or the progress of a pull. A decoder keeps a whole value in
// memory, so a stream must not be decoded without it.
func Messages(r io.Reader) io.Reader { return &messages{r: r} }

// Progress returns the messages of a pull.
func Progress(ctx context.Context, r io.Reader) iter.Seq2[jsonstream.Message, error] {
	return func(yield func(jsonstream.Message, error) bool) {
		dec := json.NewDecoder(Messages(r))
		for {
			var m jsonstream.Message
			err := dec.Decode(&m)
			if errors.Is(err, io.EOF) {
				return
			}
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			if !yield(m, err) || err != nil {
				return
			}
		}
	}
}

// WaitPull reads the messages of a pull until it is done.
func WaitPull(ctx context.Context, r io.Reader) error {
	for m, err := range Progress(ctx, r) {
		if err != nil {
			return err
		}
		if m.Error != nil {
			return m.Error
		}
	}
	return nil
}

type messages struct {
	r        io.Reader
	n        int
	depth    int
	str, esc bool
}

func (m *messages) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	for _, b := range p[:n] {
		m.n++
		switch {
		case m.esc:
			m.esc = false
		case m.str:
			m.esc, m.str = b == '\\', b != '"'
		case b == '"':
			m.str = true
		case b == '{' || b == '[':
			m.depth++
		case b == '}' || b == ']':
			if m.depth--; m.depth <= 0 {
				m.depth, m.n = 0, 0
			}
		}
		if m.n > maxMessage {
			return 0, ErrAnswerTooLarge
		}
	}
	return n, err
}

// StdCopy splits the output of a container (logs, attach, exec) into stdout
// and stderr like stdcopy.StdCopy, but never holds a whole frame: its size
// comes from the host and may be up to 4 GiB.
func StdCopy(stdout, stderr io.Writer, src io.Reader) (int64, error) {
	var (
		written int64
		head    [8]byte
		buf     = make([]byte, 32<<10)
	)
	for {
		if _, err := io.ReadFull(src, head[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return written, nil
			}
			return written, err
		}
		var out io.Writer
		switch head[0] {
		case 0, 1:
			out = stdout
		case 2:
			out = stderr
		case 3:
			msg, _ := io.ReadAll(io.LimitReader(src, min(int64(binary.BigEndian.Uint32(head[4:])), 4<<10)))
			return written, fmt.Errorf("error from daemon in stream: %s", msg)
		default:
			return written, fmt.Errorf("unrecognized stream: %d", head[0])
		}
		for left := int64(binary.BigEndian.Uint32(head[4:])); left > 0; {
			n, err := io.ReadFull(src, buf[:min(left, int64(len(buf)))])
			left -= int64(n)
			if n > 0 {
				w, werr := out.Write(buf[:n])
				written += int64(w)
				if werr != nil {
					return written, werr
				}
				if w != n {
					return written, io.ErrShortWrite
				}
			}
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return written, nil
			}
			if err != nil {
				return written, err
			}
		}
	}
}
