package edge

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The cookie of a route login belongs to its host over HTTPS.
func TestRouteCookieBelongsToTheHost(t *testing.T) {
	l := newLogin([]byte("key"), nil)
	request := func(https bool, cookies ...*http.Cookie) *http.Request {
		r := httptest.NewRequest("GET", "http://akten.example.de/", nil)
		if https {
			r.TLS = &tls.ConnectionState{}
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		return r
	}
	issue := func(https bool) *http.Cookie {
		w := httptest.NewRecorder()
		l.setCookie(w, request(https), "u", LoginUsers, 1)
		return w.Result().Cookies()[0] //nolint:bodyclose // recorder
	}
	c := issue(true)
	if c.Name != "__Host-con10er_route" || !c.Secure || c.Path != "/" || c.Domain != "" {
		t.Fatalf("cookie over HTTPS: %v", c)
	}
	if s, ok := l.current(request(true, c)); !ok || s.User != "u" {
		t.Error("own cookie refused")
	}
	if _, ok := l.current(request(true, &http.Cookie{Name: CookieName, Value: c.Value})); ok {
		t.Error("cookie of this version accepted under the old name")
	}
	old := &http.Cookie{Name: CookieName, Value: l.sign(session{User: "old", Method: LoginUsers, Host: "akten.example.de", Expires: l.now().Unix() + 60})}
	if s, ok := l.current(request(true, old)); !ok || s.User != "old" {
		t.Error("sign-in from before the update lost")
	}
	if s, ok := l.current(request(true, old, c)); !ok || s.User != "u" {
		t.Error("the cookie of the host must win")
	}
	plain := issue(false)
	if plain.Name != CookieName || plain.Secure {
		t.Errorf("cookie over HTTP: %v", plain)
	}
	if _, ok := l.current(request(false, plain)); !ok {
		t.Error("cookie over HTTP refused")
	}
}
