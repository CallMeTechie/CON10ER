package edge

import (
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// Shared client addresses. When Docker publishes the ports on IPv6 but the
// container has no IPv6 address, a proxy process of Docker accepts IPv6
// connections and opens new ones to the container: every IPv6 visitor
// arrives with the address of the Docker gateway. Edge cannot tell them
// apart then. It counts such requests, so that the operator hears of it, and
// does not mistake all of them for one busy visitor.

// sharedFactor is how many times the rate limit of a route a shared address
// gets for reading.
const sharedFactor = 10

type sharedAddrs struct {
	addrs atomic.Pointer[[]netip.Addr]
	n     atomic.Int64
	last  atomic.Int64 // Unix seconds
}

// SetSharedAddrs names the client addresses many visitors share.
func (s *Server) SetSharedAddrs(addrs []netip.Addr) {
	addrs = slices.Clone(addrs)
	s.shared.addrs.Store(&addrs)
}

// SharedAddrs returns the addresses of SetSharedAddrs.
func (s *Server) SharedAddrs() []netip.Addr {
	if p := s.shared.addrs.Load(); p != nil {
		return slices.Clone(*p)
	}
	return nil
}

// SharedSeen returns how many requests arrived from a shared address since
// the start and when the last one did.
func (s *Server) SharedSeen() (int64, time.Time) {
	n := s.shared.n.Load()
	if n == 0 {
		return 0, time.Time{}
	}
	return n, time.Unix(s.shared.last.Load(), 0).UTC()
}

// is reports whether many visitors share the client address ip.
func (a *sharedAddrs) is(ip string) bool {
	p := a.addrs.Load()
	if p == nil || len(*p) == 0 {
		return false
	}
	x, err := netip.ParseAddr(ip)
	return err == nil && slices.Contains(*p, x.Unmap().WithZone(""))
}

func (a *sharedAddrs) seen() {
	a.last.Store(time.Now().Unix())
	a.n.Add(1)
}

// uptimeAgent is the monitoring of CON10ER: its checks of the own routes
// leave the server and come back through the gateway, too.
const uptimeAgent = "con10er-uptime"

// allowRate applies the rate limit of a route. Visitors behind a shared
// address get a multiple of it together, but only for reading: requests that
// could try passwords (anything that sends data or credentials, and the
// route login) keep the limit of a single address.
func (s *Server) allowRate(rt *Route, r *http.Request, ip string) bool {
	if s.shared.is(ip) && (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		r.Header.Get("Authorization") == "" && !strings.HasPrefix(r.URL.Path, pathPrefix) {
		return s.limit.allow(rt.ID+"|"+ip+"|read", rt.RateLimit*sharedFactor)
	}
	return s.limit.allow(rt.ID+"|"+ip, rt.RateLimit)
}
