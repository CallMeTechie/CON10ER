package edge

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// limiter keeps one token bucket per key (route and client address).
type limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	sweep   time.Time
}

type bucket struct {
	l    *rate.Limiter
	n    int
	seen time.Time
}

func newLimiter() *limiter { return &limiter{buckets: map[string]*bucket{}, sweep: time.Now()} }

// allow takes one request of key with perMinute requests per minute
// (burst perMinute).
func (l *limiter) allow(key string, perMinute int) bool {
	if perMinute <= 0 {
		return true
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.sweep) > 5*time.Minute {
		for k, b := range l.buckets {
			if now.Sub(b.seen) > 10*time.Minute {
				delete(l.buckets, k)
			}
		}
		l.sweep = now
	}
	b, ok := l.buckets[key]
	if !ok || b.n != perMinute {
		b = &bucket{l: rate.NewLimiter(rate.Every(time.Minute/time.Duration(perMinute)), perMinute), n: perMinute}
		l.buckets[key] = b
	}
	b.seen = now
	return b.l.AllowN(now, 1)
}
