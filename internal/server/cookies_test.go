package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// Over HTTPS the browser takes the session cookie only from this host; a
// neighboring host of the same domain cannot sign somebody in elsewhere.
func TestSessionCookieBelongsToTheHost(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.CookieSecure = "true" })
	b, _ := json.Marshal(api.SetupRequest{SetupToken: e.token, Username: ptr("admin"), Password: "admin password 1"})
	res, err := http.Post(e.srv.URL+"/api/v1/auth/setup", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	cs := res.Cookies()
	if len(cs) != 1 || cs[0].Name != "__Host-con10er_session" || !cs[0].Secure || cs[0].Path != "/" || cs[0].Domain != "" {
		t.Fatalf("cookies over HTTPS: %v", cs)
	}
	own := cs[0].Value

	me := func(cookies ...string) (int, []*http.Cookie) {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/auth/me", nil)
		req.Header.Set("Cookie", strings.Join(cookies, "; "))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode, res.Cookies()
	}
	if code, _ := me("__Host-con10er_session=" + own); code != 200 {
		t.Errorf("own session: %d", code)
	}
	if code, _ := me("con10er_session=" + own); code != 401 {
		t.Errorf("session of this version under the old name: %d", code)
	}
	if code, _ := me("con10er_session=foreign", "__Host-con10er_session="+own); code != 200 {
		t.Errorf("own session beside a foreign cookie: %d", code)
	}

	// Sessions of an older version stay signed in and get the new cookie.
	ctx := context.Background()
	u, err := e.db.GetUserByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	old := func(id, token string) {
		now := time.Now().UTC()
		if err := e.db.CreateSession(ctx, store.Session{ID: id, TokenHash: auth.HashToken(token), UserID: u.ID, CreatedAt: now, LastSeenAt: now,
			ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	old("old-1", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1")
	old("old-2", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa2")
	code, cs := me("con10er_session=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1")
	if code != 200 || len(cs) != 1 || cs[0].Name != "__Host-con10er_session" || cs[0].Value != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1" {
		t.Errorf("session of an older version: %d %v", code, cs)
	}
	if code, _ := me("con10er_session=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa2",
		"con10er_session=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1"); code != 401 {
		t.Errorf("two different old cookies: %d", code)
	}
}

// The cookies of a sign-in under way are bound the same way, and plain HTTP
// keeps working with the names it had.
func TestCookieNames(t *testing.T) {
	h := &handlers{}
	for _, secure := range []bool{true, false} {
		w := httptest.NewRecorder()
		ri := &reqInfo{w: w, r: httptest.NewRequest("GET", "/", nil), secure: secure}
		h.setPendingCookie(ri, "x")
		h.setOIDCCookie(ri, "x", 60)
		h.clearCookie(w, secure)
		names := map[string]string{}
		for _, c := range (&http.Response{Header: w.Header()}).Cookies() {
			names[c.Name] = c.Path
			if c.Secure != secure || strings.HasPrefix(c.Name, "__Host-") && c.Path != "/" {
				t.Errorf("%v", c)
			}
		}
		want := map[string]string{PendingCookie: "/api/v1/auth/", OIDCCookie: "/api/v1/auth/oidc/", SessionCookie: "/"}
		if secure {
			want = map[string]string{"__Host-" + PendingCookie: "/", "__Host-" + OIDCCookie: "/", "__Host-" + SessionCookie: "/", SessionCookie: "/"}
		}
		if len(names) != len(want) {
			t.Errorf("secure %v: %v, want %v", secure, names, want)
		}
		for n, p := range want {
			if names[n] != p {
				t.Errorf("secure %v: %s has path %q, want %q", secure, n, names[n], p)
			}
		}
	}
}
