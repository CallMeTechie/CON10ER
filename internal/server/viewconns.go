package server

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

// Terminals, log streams and every other WebSocket opened in a borrowed
// view (any kind, vendor views included) belong to that view: when it ends
// or expires they are closed at once, whatever the handler does.

type viewConnSet struct {
	mu sync.Mutex
	m  map[string]map[*viewConn]struct{} // by view ID
}

var viewConns = &viewConnSet{m: map[string]map[*viewConn]struct{}{}}

type viewConn struct {
	net.Conn
	viewID string
	once   sync.Once
	stop   chan struct{}
}

func (c *viewConn) Close() error {
	c.once.Do(func() {
		close(c.stop)
		viewConns.mu.Lock()
		delete(viewConns.m[c.viewID], c)
		if len(viewConns.m[c.viewID]) == 0 {
			delete(viewConns.m, c.viewID)
		}
		viewConns.mu.Unlock()
	})
	return c.Conn.Close()
}

// closeViewConns closes every connection of a view.
func closeViewConns(viewID string) int {
	viewConns.mu.Lock()
	conns := make([]*viewConn, 0, len(viewConns.m[viewID]))
	for c := range viewConns.m[viewID] {
		conns = append(conns, c)
	}
	viewConns.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
	return len(conns)
}

// countViewConns returns how many connections of a view are open (tests).
func countViewConns(viewID string) int {
	viewConns.mu.Lock()
	defer viewConns.mu.Unlock()
	return len(viewConns.m[viewID])
}

func isUpgrade(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") && r.Header.Get("Upgrade") != ""
}

// trackViewConn wraps w for upgrade requests in a view: the hijacked
// connection is registered with the view and watched until the view ends.
func (h *handlers) trackViewConn(w http.ResponseWriter, r *http.Request, v store.ViewSession) http.ResponseWriter {
	if !isUpgrade(r) {
		return w
	}
	return &viewHijacker{ResponseWriter: w, h: h, view: v}
}

type viewHijacker struct {
	http.ResponseWriter
	h    *handlers
	view store.ViewSession
}

func (vh *viewHijacker) Unwrap() http.ResponseWriter { return vh.ResponseWriter }

func (vh *viewHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, brw, err := http.NewResponseController(vh.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	vc := &viewConn{Conn: conn, viewID: vh.view.ID, stop: make(chan struct{})}
	viewConns.mu.Lock()
	if viewConns.m[vc.viewID] == nil {
		viewConns.m[vc.viewID] = map[*viewConn]struct{}{}
	}
	viewConns.m[vc.viewID][vc] = struct{}{}
	viewConns.mu.Unlock()
	go vh.h.watchViewConn(vc, vh.view)
	return vc, brw, nil
}

// watchViewConn closes vc when its view expires (an extension moves the end)
// or was ended elsewhere.
func (h *handlers) watchViewConn(vc *viewConn, v store.ViewSession) {
	check := 15 * time.Second
	for {
		wait := min(time.Until(v.ExpiresAt), check)
		select {
		case <-vc.stop:
			return
		case <-h.bg.Done():
			_ = vc.Close()
			return
		case <-time.After(max(wait, 0)):
		}
		cur, err := h.opts.Store.GetViewSession(store.Unscoped(context.Background()), v.ID)
		if err != nil || !cur.Active(time.Now()) {
			_ = vc.Close()
			return
		}
		v = cur
	}
}
