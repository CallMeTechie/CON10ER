package dnsserver

import (
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type rlAction int

const (
	rlPass rlAction = iota
	rlDrop
	rlSlip // answer with TC=1 so real clients retry over TCP
)

// rateLimiter limits UDP responses per client network (response rate
// limiting): spoofed queries cannot turn the server into an amplifier,
// and every second refused query gets a tiny truncated answer so that
// genuine clients behind the same network fall back to TCP.
type rateLimiter struct {
	mu      sync.Mutex
	per     rate.Limit
	burst   int
	buckets map[netip.Prefix]*bucket
	sweep   time.Time
}

type bucket struct {
	lim  *rate.Limiter
	seen time.Time
	slip bool
}

const maxBuckets = 100000

func newRateLimiter(perSecond int) *rateLimiter {
	return &rateLimiter{per: rate.Limit(perSecond), burst: perSecond * 2, buckets: map[netip.Prefix]*bucket{}}
}

func clientNet(a netip.Addr) netip.Prefix {
	bits := 56
	if a.Is4() {
		bits = 24
	}
	p, _ := a.Prefix(bits)
	return p
}

func (r *rateLimiter) check(a netip.Addr) rlAction {
	if !a.IsValid() || a.IsLoopback() {
		return rlPass
	}
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if now.Sub(r.sweep) > time.Minute || len(r.buckets) > maxBuckets {
		for k, b := range r.buckets {
			if now.Sub(b.seen) > time.Minute || len(r.buckets) > maxBuckets {
				delete(r.buckets, k)
			}
		}
		r.sweep = now
	}
	k := clientNet(a)
	b := r.buckets[k]
	if b == nil {
		b = &bucket{lim: rate.NewLimiter(r.per, r.burst)}
		r.buckets[k] = b
	}
	b.seen = now
	if b.lim.AllowN(now, 1) {
		return rlPass
	}
	b.slip = !b.slip
	if b.slip {
		return rlSlip
	}
	return rlDrop
}
