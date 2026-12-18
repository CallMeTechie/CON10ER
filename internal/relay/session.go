package relay

import (
	"context"
	"crypto/sha256"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/supportlink"
)

// cookieName is CookieName with the "__Host-" prefix over HTTPS: the
// browser then keeps it to exactly this host, secure and for path /.
func (r *Relay) cookieName() string {
	if r.cfg.Scheme == "https" {
		return "__Host-" + CookieName
	}
	return CookieName
}

func (r *Relay) serveSession(w http.ResponseWriter, req *http.Request, host string) {
	now := r.cfg.Now()
	if req.URL.Path == supportlink.EnterPath {
		r.enter(w, req, host, now)
		return
	}
	var s *vendorSess
	if c, err := req.Cookie(r.cookieName()); err == nil && c.Value != "" {
		sum := sha256.Sum256([]byte(c.Value))
		r.mu.Lock()
		s = r.sessions[sum]
		r.mu.Unlock()
	}
	if s == nil || s.host != host {
		baseHeaders(w)
		r.fail(w, http.StatusUnauthorized, "Diese Fernsupport-Sitzung ist beendet. Verbinde dich im Shop neu.",
			"This remote support session has ended. Connect again in the shop.")
		return
	}
	// Static assets of the interface (hashed bundles, fonts, icons) load in one burst of
	// several hundred requests on the first page view; they are not rate-limited.
	if !isStaticAsset(req) && !s.limiter.AllowN(now, 1) {
		r.log.Warn("vendor session rate-limited", "host", host, "path", req.URL.Path)
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	// The installation's interface must not install a service worker on the session host.
	if req.Header.Get("Service-Worker") != "" {
		http.Error(w, "service workers are not allowed", http.StatusForbidden)
		return
	}
	out := req.Clone(req.Context())
	scrubRequest(out, r.cookieName())
	out.Header.Set(supportlink.HeaderSession, s.secret)
	out.Header.Set(supportlink.HeaderVendorIP, r.clientIP(req))
	s.proxy.ServeHTTP(w, out)
}

func (r *Relay) enter(w http.ResponseWriter, req *http.Request, host string, now time.Time) {
	baseHeaders(w)
	n := req.URL.Query().Get("n")
	r.mu.Lock()
	p := r.nonces[n]
	if p != nil {
		delete(r.nonces, n)
	}
	r.mu.Unlock()
	if p == nil || now.After(p.expires) || p.s.host != host {
		r.fail(w, http.StatusForbidden, "Dieser Link ist abgelaufen. Verbinde dich im Shop neu.", "This link has expired. Connect again in the shop.")
		return
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the scheme (http only in development)
		Name: r.cookieName(), Value: p.cookie, Path: "/", HttpOnly: true,
		Secure: r.cfg.Scheme == "https", SameSite: http.SameSiteLaxMode})
	// A pool host may have served another customer before: nothing of that stays.
	w.Header().Set("Clear-Site-Data", `"cache", "storage"`)
	http.Redirect(w, req, "/", http.StatusSeeOther)
}

// scrubRequest removes what must not reach the installation: the relay's
// cookie, credentials and headers only the relay may set.
func scrubRequest(out *http.Request, cookie string) {
	h := out.Header
	h.Del("Authorization")
	h.Del("Proxy-Authorization")
	for k := range h {
		if strings.HasPrefix(strings.ToLower(k), "x-c10-") {
			h.Del(k)
		}
	}
	if cs := out.Cookies(); len(cs) > 0 {
		h.Del("Cookie")
		var keep []string
		for _, c := range cs {
			if c.Name == cookie || c.Name == CookieName || strings.HasPrefix(c.Name, "__Host-") {
				continue
			}
			keep = append(keep, c.Name+"="+c.Value)
		}
		if len(keep) > 0 {
			h.Set("Cookie", strings.Join(keep, "; "))
		}
	}
}

// fixResponse keeps cookies of the installation to the session host and
// away from the relay's own cookie.
func fixResponse(res *http.Response) error {
	cs := res.Cookies()
	res.Header.Del("Set-Cookie")
	for _, c := range cs {
		if c.Name == CookieName || strings.HasPrefix(c.Name, "__Host-") || strings.HasPrefix(c.Name, "__Secure-") {
			continue
		}
		c.Domain = ""
		res.Header.Add("Set-Cookie", c.String())
	}
	res.Header.Del("Clear-Site-Data")
	return nil
}

func (s *vendorSess) setupProxy() {
	s.tr = &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			c, err := s.reg.mux.Open()
			if err != nil {
				return nil, err
			}
			s.smu.Lock()
			defer s.smu.Unlock()
			if s.ended {
				_ = c.Close()
				return nil, net.ErrClosed
			}
			tc := &trackedConn{Conn: c, s: s}
			s.streams[tc] = true
			return tc, nil
		},
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 2 * time.Minute,
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
	}
	s.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			// The Host header stays the session host: the installation checks
			// Origin against it, so its own cross-origin protection keeps working.
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = "installation"
			pr.Out.Host = pr.In.Host
		},
		Transport:      s.tr,
		FlushInterval:  -1,
		ModifyResponse: fixResponse,
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			if s.log != nil {
				s.log.Warn("vendor session: installation not reachable", "host", s.host, "path", req.URL.Path, "error", err)
			}
			http.Error(w, "the installation is not reachable", http.StatusBadGateway)
		},
	}
}

// close ends every stream of the session at once (websockets included).
func (s *vendorSess) close() {
	s.smu.Lock()
	s.ended = true
	streams := make([]net.Conn, 0, len(s.streams))
	for c := range s.streams {
		streams = append(streams, c)
	}
	s.streams = map[net.Conn]bool{}
	s.smu.Unlock()
	for _, c := range streams {
		_ = c.Close()
	}
	s.tr.CloseIdleConnections()
}

type trackedConn struct {
	net.Conn
	s *vendorSess
}

func (c *trackedConn) Close() error {
	c.s.smu.Lock()
	delete(c.s.streams, c)
	c.s.smu.Unlock()
	return c.Conn.Close()
}

// isStaticAsset reports whether req fetches a static file of the web interface.
func isStaticAsset(req *http.Request) bool {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return false
	}
	p := req.URL.Path
	if strings.HasPrefix(p, "/_app/") {
		return true
	}
	switch p {
	case "/favicon.svg", "/favicon.ico", "/manifest.webmanifest", "/apple-touch-icon.png", "/robots.txt":
		return true
	}
	return false
}
