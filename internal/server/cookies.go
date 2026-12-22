package server

import (
	"net/http"

	"github.com/callmetechie/con10er/internal/auth"
)

// hostPrefix makes browsers accept a cookie only from this host itself over
// HTTPS: a page on a neighboring host (an app of a customer below the same
// domain) cannot replace it.
const hostPrefix = "__Host-"

// cookieName returns the name a cookie has over HTTPS or plain HTTP, where
// the prefix is not possible.
func cookieName(name string, secure bool) string {
	if secure {
		return hostPrefix + name
	}
	return name
}

// cookiePath returns the path of a cookie: the prefix demands "/".
func cookiePath(path string, secure bool) string {
	if secure {
		return "/"
	}
	return path
}

// sessionToken returns the session token of a request. upgrade is true for
// a session from before the prefix (0.10.1 and older): it stays valid over
// HTTPS and gets the new cookie. Newer tokens under the old name were not
// set by this server over HTTPS, and neither were two different ones.
func sessionToken(r *http.Request, secure bool) (token string, upgrade bool) {
	if c, err := r.Cookie(cookieName(SessionCookie, secure)); err == nil && c.Value != "" {
		return c.Value, false
	}
	if !secure {
		return "", false
	}
	for _, c := range r.CookiesNamed(SessionCookie) {
		if c.Value == "" || auth.HostBoundSession(c.Value) || token != "" && token != c.Value {
			return "", false
		}
		token = c.Value
	}
	return token, token != ""
}

func (h *handlers) clearCookie(w http.ResponseWriter, secure bool) {
	if w == nil {
		return
	}
	names := []string{cookieName(SessionCookie, secure)}
	if secure {
		names = append(names, SessionCookie)
	}
	for _, n := range names {
		http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: see setCookie
			Name: n, Value: "", Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	}
}
