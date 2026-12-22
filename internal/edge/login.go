package edge

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Authenticator checks route logins for Edge; the server implements it.
type Authenticator interface {
	// CheckUser verifies the password of a route user for a route and
	// returns the user ID.
	CheckUser(ctx context.Context, r *Route, username, password string) (string, bool)
	// Allowed checks again whether a signed-in user may open a route: a
	// route user still active and assigned, a CON10ER user still in the
	// tenant and the groups. Edge caches the answer for a short time.
	Allowed(ctx context.Context, r *Route, method, userID string) bool
	// SignInURL is where the sign-in through CON10ER starts for a route;
	// returnTo is the full URL to come back to.
	SignInURL(r *Route, returnTo string) string
}

// Paths Edge answers itself on every hostname.
const (
	pathPrefix = "/.con10er-edge/"
	pathLogin  = pathPrefix + "login"
	pathLogout = pathPrefix + "logout"
	pathSSO    = pathPrefix + "sso"
	pathProbe  = pathPrefix + "probe"
)

// CookieName is the cookie of a route login (host-only: one per domain).
const CookieName = "con10er_route"

// cookieName returns the name for a request. Over HTTPS the prefix keeps
// pages on other hosts of the same domain from replacing the cookie.
func cookieName(r *http.Request) string {
	if r.TLS != nil {
		return "__Host-" + CookieName
	}
	return CookieName
}

// current returns the session of a request.
func (l *login) current(r *http.Request) (session, bool) {
	if c, err := r.Cookie(cookieName(r)); err == nil {
		return l.verify(c.Value)
	}
	if r.TLS == nil {
		return session{}, false
	}
	// A cookie of a version without the prefix stays valid until it ends.
	c, err := r.Cookie(CookieName)
	if err != nil {
		return session{}, false
	}
	s, ok := l.verify(c.Value)
	return s, ok && s.Version == 0
}

type session struct {
	User    string `json:"u"`
	Method  string `json:"m"`
	Host    string `json:"h"`
	Expires int64  `json:"e"`
	// Version is 1 since cookies have the prefix over HTTPS.
	Version int `json:"v,omitempty"`
}

type grant struct {
	host, user, returnTo string
	expires              time.Time
}

type login struct {
	key   []byte
	auth  Authenticator
	now   func() time.Time
	mu    sync.Mutex
	codes map[string]grant
	// allowed caches Allowed answers (key → expiry).
	allowed map[string]time.Time
	// failures counts failed sign-ins per client address.
	failures *limiter
}

func newLogin(key []byte, a Authenticator) *login {
	if len(key) == 0 {
		key = make([]byte, 32)
		_, _ = rand.Read(key)
	}
	return &login{key: key, auth: a, now: time.Now, codes: map[string]grant{}, allowed: map[string]time.Time{}, failures: newLimiter()}
}

func (l *login) sign(s session) string {
	raw, _ := json.Marshal(s)
	p := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, l.key)
	mac.Write([]byte(p))
	return p + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (l *login) verify(v string) (session, bool) {
	p, sig, ok := strings.Cut(v, ".")
	if !ok {
		return session{}, false
	}
	mac := hmac.New(sha256.New, l.key)
	mac.Write([]byte(p))
	want := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, want) {
		return session{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return session{}, false
	}
	var s session
	if json.Unmarshal(raw, &s) != nil || l.now().Unix() > s.Expires {
		return session{}, false
	}
	return s, true
}

// issueGrant creates a one-time code for the sign-in through CON10ER.
func (l *login) issueGrant(host, user, returnTo string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	code := base64.RawURLEncoding.EncodeToString(b)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for k, g := range l.codes {
		if now.After(g.expires) {
			delete(l.codes, k)
		}
	}
	l.codes[code] = grant{host: host, user: user, returnTo: returnTo, expires: now.Add(time.Minute)}
	return code
}

func (l *login) redeem(code, host string) (grant, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	g, ok := l.codes[code]
	delete(l.codes, code)
	if !ok || l.now().After(g.expires) || g.host != host {
		return grant{}, false
	}
	return g, true
}

func (l *login) isAllowed(ctx context.Context, r *Route, method, user string) bool {
	key := r.ID + "|" + method + "|" + user
	now := l.now()
	l.mu.Lock()
	until, ok := l.allowed[key]
	l.mu.Unlock()
	if ok && now.Before(until) {
		return true
	}
	if l.auth == nil || !l.auth.Allowed(ctx, r, method, user) {
		return false
	}
	l.mu.Lock()
	if len(l.allowed) > 10000 {
		l.allowed = map[string]time.Time{}
	}
	l.allowed[key] = now.Add(30 * time.Second)
	l.mu.Unlock()
	return true
}

// setCookie stores the route session for the host of the request.
func (l *login) setCookie(w http.ResponseWriter, r *http.Request, user, method string, hours int) {
	if hours <= 0 {
		hours = 12
	}
	exp := l.now().Add(time.Duration(hours) * time.Hour)
	// Secure on HTTPS; routes with TLS none have only plain HTTP.
	http.SetCookie(w, &http.Cookie{Name: cookieName(r), Value: l.sign(session{User: user, Method: method, Host: hostOnly(r.Host), //nolint:gosec // see above
		Expires: exp.Unix(), Version: 1}), Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode, Expires: exp})
}

// check answers whether the request may pass the route login. When it
// may not, check has written the response (login page, redirect, 401).
func (l *login) check(w http.ResponseWriter, r *http.Request, rt *Route) (user string, ok bool) {
	method := rt.Login.Method
	if method == LoginNone {
		return "", true
	}
	host := hostOnly(r.Host)
	if s, valid := l.current(r); valid && s.Host == host && s.Method == method && l.isAllowed(r.Context(), rt, method, s.User) {
		return s.User, true
	}
	if method == LoginUsers {
		if u, p, has := r.BasicAuth(); has {
			if !l.failures.allow("login|"+clientIP(r), 10) {
				http.Error(w, "Zu viele Versuche, bitte warte eine Minute.", http.StatusTooManyRequests)
				return "", false
			}
			if l.auth != nil {
				if id, good := l.auth.CheckUser(r.Context(), rt, u, p); good {
					return id, true
				}
			}
		}
		if !wantsHTML(r) {
			w.Header().Set("WWW-Authenticate", `Basic realm="`+host+`", charset="UTF-8"`)
			http.Error(w, "Anmeldung nötig", http.StatusUnauthorized)
			return "", false
		}
		http.Redirect(w, r, pathLogin+"?rd="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		return "", false
	}
	// Sign-in through CON10ER.
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if l.auth == nil {
		http.Error(w, "Anmeldung nicht verfügbar", http.StatusServiceUnavailable)
		return "", false
	}
	target := l.auth.SignInURL(rt, scheme+"://"+r.Host+r.URL.RequestURI())
	if target == "" {
		http.Error(w, "Die Anmeldung über CON10ER braucht eine öffentliche Adresse von CON10ER (CON10ER_PUBLIC_URL).", http.StatusServiceUnavailable)
		return "", false
	}
	if !wantsHTML(r) {
		http.Error(w, "Anmeldung nötig", http.StatusUnauthorized)
		return "", false
	}
	// target is CON10ER's own sign-in URL (from the public URL), not request data.
	http.Redirect(w, r, target, http.StatusSeeOther) //nolint:gosec // see above
	return "", false
}

// pathOf returns the path of a local URL (without query).
func pathOf(u string) string {
	if p, err := url.Parse(u); err == nil && p.Path != "" {
		return p.Path
	}
	return "/"
}

func wantsHTML(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html")
}

// safeReturn keeps only local paths.
func safeReturn(rd string) string {
	if !strings.HasPrefix(rd, "/") || strings.HasPrefix(rd, "//") || strings.HasPrefix(rd, "/\\") {
		return "/"
	}
	return rd
}

var loginPage = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="de"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Anmelden · {{.Host}}</title>
<style>body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#F4F6FA;font:14px system-ui,sans-serif;color:#101828}
form{background:#fff;border:1px solid #E4E8F0;border-radius:12px;padding:24px;width:320px;display:flex;flex-direction:column;gap:12px}
h1{margin:0;font-size:18px}p{margin:0;color:#4B5568;font-size:13px}label{display:flex;flex-direction:column;gap:6px;font-size:12px;font-weight:600;color:#4B5568}
input{height:38px;padding:0 10px;border:1px solid #C9D4E8;border-radius:8px;font:14px system-ui,sans-serif}
button{height:38px;border:0;border-radius:8px;background:#1F4B99;color:#fff;font-weight:600;font-size:14px}.err{color:#B42318}</style></head>
<body><form method="post" action="{{.Action}}"><h1>Anmelden</h1><p>{{.Host}} ist geschützt. Melde dich mit deinem Routen-Benutzer an.</p>
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}
<input type="hidden" name="rd" value="{{.Return}}">
<label>Benutzer<input name="username" autocomplete="username" required autofocus></label>
<label>Passwort<input name="password" type="password" autocomplete="current-password" required></label>
<button type="submit">Anmelden</button><p>Geschützt durch CON10ER Edge</p></form></body></html>`))

func writeLoginPage(w http.ResponseWriter, host, rd, msg string, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = loginPage.Execute(w, map[string]string{"Host": host, "Return": rd, "Error": msg, "Action": pathLogin})
}

// serveLogin handles the own paths of the route login; it reports whether
// the request was one of them.
// lookup finds the route of a path on the requested hostname.
func (l *login) serveLogin(w http.ResponseWriter, r *http.Request, lookup func(path string) *Route, hours int) bool {
	switch r.URL.Path {
	case pathLogout:
		for _, name := range slices.Compact([]string{cookieName(r), CookieName}) {
			http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, //nolint:gosec // deletes the cookie
				SameSite: http.SameSiteLaxMode})
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return true
	case pathSSO:
		g, ok := l.redeem(r.URL.Query().Get("code"), hostOnly(r.Host))
		var rt *Route
		if ok {
			rt = lookup(pathOf(g.returnTo))
		}
		if !ok || rt == nil || rt.Login.Method != LoginCON10ER {
			http.Error(w, "Anmeldung abgelaufen oder ungültig, bitte erneut versuchen.", http.StatusBadRequest)
			return true
		}
		l.setCookie(w, r, g.user, LoginCON10ER, hours)
		http.Redirect(w, r, safeReturn(g.returnTo), http.StatusSeeOther)
		return true
	case pathLogin:
		host := hostOnly(r.Host)
		rd := safeReturn(r.URL.Query().Get("rd"))
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "Ungültige Anfrage", http.StatusBadRequest)
				return true
			}
			rd = safeReturn(r.PostForm.Get("rd"))
		}
		rt := lookup(pathOf(rd))
		if rt == nil || rt.Login.Method != LoginUsers {
			http.NotFound(w, r)
			return true
		}
		if r.Method != http.MethodPost {
			writeLoginPage(w, host, rd, "", http.StatusOK)
			return true
		}
		if !l.failures.allow("login|"+clientIP(r), 10) {
			writeLoginPage(w, host, rd, "Zu viele Versuche, bitte warte eine Minute.", http.StatusTooManyRequests)
			return true
		}
		if l.auth != nil {
			if id, ok := l.auth.CheckUser(r.Context(), rt, r.PostForm.Get("username"), r.PostForm.Get("password")); ok {
				l.setCookie(w, r, id, LoginUsers, hours)
				http.Redirect(w, r, rd, http.StatusSeeOther) //nolint:gosec // rd is a local path (safeReturn)
				return true
			}
		}
		writeLoginPage(w, host, rd, "Benutzer oder Passwort falsch.", http.StatusUnauthorized)
		return true
	}
	return false
}
