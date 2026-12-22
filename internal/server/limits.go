package server

import (
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"golang.org/x/time/rate"
)

// addrLimiter holds a token bucket per key (client address, host, tenant).
type addrLimiter struct {
	every time.Duration
	burst int

	mu sync.Mutex
	m  map[string]*rate.Limiter
}

func (a *addrLimiter) get(key string) *rate.Limiter {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.m == nil {
		a.m = map[string]*rate.Limiter{}
	}
	if len(a.m) > 10000 {
		for k, l := range a.m {
			if l.Tokens() >= float64(l.Burst()) {
				delete(a.m, k)
			}
		}
	}
	l := a.m[key]
	if l == nil {
		l = rate.NewLimiter(rate.Every(a.every), a.burst)
		a.m[key] = l
	}
	return l
}

// limitKey groups an IPv6 address by its /64, which one client owns.
func limitKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return a.String()
	}
	p, _ := a.Prefix(64)
	return p.String()
}

// enrollAddr is the address of an agent that enrolls.
func enrollAddr(r *http.Request) string {
	if ri := reqFrom(r.Context()); ri.meta.IP != "" {
		return ri.meta.IP
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Certificates are valid for months; a few renewals in a row happen when a
// connection breaks.
const (
	renewEvery = time.Hour
	renewBurst = 5
)

// takenPaths create or rename what is unique on the whole server. The
// answer "already taken" tells that somebody else, maybe another tenant,
// has it.
var takenPaths = regexp.MustCompile(`^/api/v1/(users|service-accounts|backup-repositories|proxy/routes|dns/zones)(/[^/]+)?$|` +
	`^/api/v1/(auth/me/email|stacks/[^/]+/domains(/adopt|/proposal)?|tenants/[^/]+/users|provider/sub-tenants/[^/]+/users)$`)

const (
	takenEvery = 2 * time.Minute
	takenBurst = 30
)

var errTakenOften = errStatus(http.StatusTooManyRequests, "rate_limited", "Zu viele Versuche mit vergebenen Namen, bitte einige Minuten warten")

// takenGuard limits how often a tenant learns that something is taken.
// Then these requests are refused before they are looked at.
func (h *handlers) takenGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok || p.Grants == nil || p.Grants.PlatformAdmin() || r.Method == http.MethodGet || r.Method == http.MethodDelete ||
			!takenPaths.MatchString(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		l := h.taken.get(p.Grants.Tenant())
		if l.Tokens() < 1 {
			w.Header().Set("Retry-After", "120")
			writeError(w, r, http.StatusTooManyRequests, "rate_limited", errMessage(errTakenOften))
			return
		}
		sw := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(sw, r)
		if sw.Status() == http.StatusConflict {
			l.Allow()
		}
	})
}
