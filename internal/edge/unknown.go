package edge

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// Hostnames without a route. Every name that points to the server ends up
// here, whoever set it up: only the names CON10ER itself is reached by get
// its web interface and API, all others get a neutral page.

// Names are the hostnames CON10ER itself is reached by.
type Names struct {
	// Hosts are the names (lower case, without a trailing dot).
	Hosts []string
	// Restrict limits the web interface and the API to Hosts and local
	// names. False while no public address of CON10ER is known, e.g. during
	// the first setup: then every name without a route reaches it.
	Restrict bool
}

// serves reports whether host reaches CON10ER itself.
func (n *Names) serves(host string) bool {
	return n == nil || !n.Restrict || LocalName(host) || slices.Contains(n.Hosts, host)
}

// localSuffixes are domains that do not exist in the public DNS (or, as
// with fritz.box, belong to a router): names in a home or company network.
var localSuffixes = []string{".localhost", ".local", ".localdomain", ".lan", ".home", ".home.arpa", ".internal", ".intranet", ".fritz.box"}

// LocalName reports whether host cannot be a public name: none at all, an
// IP address, a name without a dot or one of a local domain.
func LocalName(host string) bool {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if !strings.Contains(host, ".") {
		return !strings.Contains(host, ":") || isIP(host)
	}
	return isIP(host) || slices.ContainsFunc(localSuffixes, func(s string) bool { return strings.HasSuffix(host, s) })
}

func isIP(host string) bool {
	_, err := netip.ParseAddr(host)
	return err == nil
}

// anyNamePath reports whether a path without a route is served under every
// name: machines use these paths with the address they were given once, and
// none of them shows a sign-in. Webhooks only over HTTPS, as plain HTTP
// would redirect them.
func anyNamePath(p string, secure bool) bool {
	return p == "/healthz" || p == "/readyz" || strings.HasPrefix(p, "/agent/") ||
		strings.HasPrefix(p, "/.well-known/acme-challenge/") || secure && strings.HasPrefix(p, "/hooks/git/")
}

// SetNames sets the names CON10ER itself is reached by.
func (s *Server) SetNames(n Names) { s.names.Store(&n) }

// serveUnknown answers a request for a host without a route. It returns
// false when it left the answer to the neutral page.
func (s *Server) serveUnknown(w http.ResponseWriter, r *http.Request, host string, secure bool) bool {
	fb := s.o.Fallback
	if secure {
		fb = s.o.FallbackHTTPS
	}
	if fb == nil || !s.names.Load().serves(host) && !anyNamePath(r.URL.Path, secure) {
		return false
	}
	fb.ServeHTTP(w, r)
	return true
}

// unknownCertificate is the certificate for a name without a route. A name
// that is not one of CON10ER only gets one that is valid for it; without
// one the handshake ends with "unrecognized name" (crypto/tls sends that
// alert when there is neither a certificate nor an error).
func (s *Server) unknownCertificate(hello *tls.ClientHelloInfo, name string) (*tls.Certificate, error) {
	if s.names.Load().serves(name) {
		if s.o.FallbackTLS != nil {
			return s.o.FallbackTLS(hello)
		}
		return nil, nil
	}
	if s.o.Certs != nil {
		if c := s.o.Certs.Get(name); validFor(c, name) {
			return c, nil
		}
	}
	if s.o.FallbackTLS != nil {
		if c, err := s.o.FallbackTLS(hello); err == nil && validFor(c, name) {
			return c, nil
		}
	}
	return nil, nil
}

func validFor(c *tls.Certificate, name string) bool {
	if c == nil {
		return false
	}
	leaf := c.Leaf
	if leaf == nil {
		if len(c.Certificate) == 0 {
			return false
		}
		var err error
		if leaf, err = x509.ParseCertificate(c.Certificate[0]); err != nil {
			return false
		}
	}
	return leaf.VerifyHostname(name) == nil
}

// NothingHere writes the page for a name nothing is behind: it names
// neither CON10ER nor anyone who uses it.
func NothingHere(w http.ResponseWriter, r *http.Request) {
	lang, title, msg := "de", "Hier läuft nichts", "Unter dieser Adresse ist keine Seite eingerichtet."
	if !prefersGerman(r.Header.Get("Accept-Language")) {
		lang, title, msg = "en", "Nothing here", "No site is set up at this address."
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Add("Vary", "Accept-Language")
	w.WriteHeader(http.StatusNotFound)
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="%s"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>%s</title>`+
		`<style>body{font:16px system-ui,sans-serif;color:#333;background:#fff;display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0;text-align:center}`+
		`h1{margin:0 0 8px;font-size:20px}p{margin:0;color:#666}</style></head><body><main><h1>%s</h1><p>%s</p></main></body></html>`, lang, title, title, msg)
}

// prefersGerman reports whether German comes before English in an
// Accept-Language header (also without the header).
func prefersGerman(al string) bool {
	for part := range strings.SplitSeq(strings.ToLower(al), ",") {
		tag, _, _ := strings.Cut(strings.TrimSpace(part), ";")
		tag, _, _ = strings.Cut(tag, "-")
		switch tag {
		case "de":
			return true
		case "en":
			return false
		}
	}
	return al == ""
}
