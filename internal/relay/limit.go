package relay

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// keyedLimiter is a token bucket per key (usually a client address).
type keyedLimiter struct {
	mu    sync.Mutex
	every rate.Limit
	burst int
	m     map[string]*limEntry
}

type limEntry struct {
	l    *rate.Limiter
	seen time.Time
}

func newKeyedLimiter(per time.Duration, burst int) *keyedLimiter {
	return &keyedLimiter{every: rate.Every(per), burst: burst, m: map[string]*limEntry{}}
}

func (k *keyedLimiter) allow(key string, now time.Time) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	e := k.m[key]
	if e == nil {
		if len(k.m) > 100_000 {
			k.gcLocked(now)
		}
		e = &limEntry{l: rate.NewLimiter(k.every, k.burst)}
		k.m[key] = e
	}
	e.seen = now
	return e.l.AllowN(now, 1)
}

func (k *keyedLimiter) gc(now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.gcLocked(now)
}

func (k *keyedLimiter) gcLocked(now time.Time) {
	for key, e := range k.m {
		if now.Sub(e.seen) > 30*time.Minute {
			delete(k.m, key)
		}
	}
}

// failures counts failed attempts per key in a window and blocks a key
// that reached max until the window has passed.
type failures struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	m      map[string][]time.Time
}

func newFailures(maxFails int, window time.Duration) *failures {
	return &failures{max: maxFails, window: window, m: map[string][]time.Time{}}
}

func (f *failures) prune(key string, now time.Time) []time.Time {
	list := f.m[key]
	i := 0
	for i < len(list) && now.Sub(list[i]) > f.window {
		i++
	}
	list = list[i:]
	if len(list) == 0 {
		delete(f.m, key)
	} else {
		f.m[key] = list
	}
	return list
}

func (f *failures) blocked(key string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.prune(key, now)) >= f.max
}

func (f *failures) add(key string, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[key] = append(f.prune(key, now), now)
}

func (f *failures) gc(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key := range f.m {
		f.prune(key, now)
	}
}
