package edge

import (
	"net/http"
	"path"
	"strings"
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

// Static asset requests are exempt from the per-route rate limit. A single-page
// app loads hundreds of hashed chunks, fonts and icons on its first visit; with
// those counted, the default of 100 requests per minute answered half of them
// with 429 and the page stayed blank. Such files are cacheable, cheap to serve
// and no target for guessing or flooding forms, so only the requests that do
// work in the application count:
//
//   - Only GET and HEAD can be exempt; every other method always counts.
//   - The path (without query) ends in one of staticExts (case-insensitive), or
//   - it starts with one of staticPrefixes (build output of common bundlers).
//
// HTML pages, API calls and paths without an extension always count. The
// bucket keeps a burst of the limit itself: a full minute of requests at once
// is enough once assets no longer count, and a larger burst would double what
// a client may send in its first minute.
var staticExts = map[string]bool{
	".js": true, ".mjs": true, ".css": true, ".map": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".avif": true, ".svg": true, ".ico": true,
	".webmanifest": true,
}

var staticPrefixes = []string{"/_app/immutable/", "/assets/", "/static/"}

// staticAsset reports whether r is a GET or HEAD request for a static asset,
// which the rate limit does not count.
func staticAsset(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p := r.URL.Path
	for _, pre := range staticPrefixes {
		if strings.HasPrefix(p, pre) {
			return true
		}
	}
	return staticExts[strings.ToLower(path.Ext(p))]
}
