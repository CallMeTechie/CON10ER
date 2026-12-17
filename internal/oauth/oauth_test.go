package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseClientID(t *testing.T) {
	for s, ok := range map[string]bool{
		"https://claude.ai/oauth/claude-code-client-metadata": true,
		"https://example.com:8443/client":                     true,
		"http://example.com/client":                           false,
		"https://example.com":                                 false,
		"https://example.com/":                                false,
		"https://user@example.com/client":                     false,
		"https://example.com/client#x":                        false,
		"https://example.com/a/../client":                     false,
		"https://example.com/./client":                        false,
		"":                                                    false,
	} {
		if _, err := ParseClientID(s); (err == nil) != ok {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestMatchRedirect(t *testing.T) {
	reg := []string{"https://claude.ai/api/mcp/auth_callback", "http://localhost/callback", "http://127.0.0.1/callback"}
	for s, ok := range map[string]bool{
		"https://claude.ai/api/mcp/auth_callback":     true,
		"https://claude.ai/api/mcp/auth_callback/":    false,
		"https://CLAUDE.ai/api/mcp/auth_callback":     false,
		"https://claude.ai:443/api/mcp/auth_callback": false,
		"http://localhost:3118/callback":              true,
		"http://127.0.0.1:51234/callback":             true,
		"http://127.0.0.1:51234/other":                false,
		"http://[::1]:5000/callback":                  false, // not registered
		"http://localhost.evil.example/callback":      false,
		"https://localhost:3118/callback":             false,
		"http://127.0.0.1:1/callback?x=1":             false,
	} {
		if MatchRedirect(reg, s) != ok {
			t.Errorf("%s: want %v", s, ok)
		}
	}
	if !OnlyLoopback([]string{"http://127.0.0.1:5/cb"}) || OnlyLoopback(reg) {
		t.Error("OnlyLoopback")
	}
}

func TestPKCE(t *testing.T) {
	v := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	sum := sha256.Sum256([]byte(v))
	c := base64.RawURLEncoding.EncodeToString(sum[:])
	if c != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" || !ValidChallenge(c) {
		t.Fatalf("challenge %s", c)
	}
	if !VerifyPKCE(v, c) || VerifyPKCE(v+"x", c) || VerifyPKCE("short", c) || VerifyPKCE(strings.Repeat("a", 129), c) {
		t.Fatal("verify")
	}
}

func TestCanonicalResource(t *testing.T) {
	for in, want := range map[string]string{
		"https://Con10er.Example.com/mcp/": "https://con10er.example.com/mcp",
		"HTTPS://x.example/mcp":            "https://x.example/mcp",
		"https://x.example":                "https://x.example",
		"x.example/mcp":                    "",
		"https://x.example/mcp#f":          "",
		"ftp://x.example/mcp":              "",
	} {
		if got := CanonicalResource(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
	if GrantedScope("mcp offline_access foo") != "mcp offline_access" || GrantedScope("") != "mcp" {
		t.Error("scope")
	}
}

func TestFetcher(t *testing.T) {
	var hits int
	var body, ctype, cache string
	status := 200
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Header.Get("Cookie") != "" || (r.URL.Path != "/logo.png" && r.Header.Get("Accept") != "application/json") {
			t.Errorf("request headers: %v", r.Header)
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/client", http.StatusFound)
			return
		}
		if r.URL.Path == "/logo.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n0000"))
			return
		}
		w.Header().Set("Content-Type", ctype)
		if cache != "" {
			w.Header().Set("Cache-Control", cache)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(strings.ReplaceAll(body, "$ID", srvURL(r))))
	}))
	defer srv.Close()
	now := time.Now()
	f := &Fetcher{HTTP: srv.Client(), Now: func() time.Time { return now }}
	id := srv.URL + "/client"
	ctx := context.Background()

	ctype = "application/json"
	body = `{"client_id":"$ID/client","client_name":"Demo\u202e","logo_uri":"$ID/logo.png","client_uri":"javascript:alert(1)",
		"redirect_uris":["https://demo.example/cb","http://127.0.0.1/cb"],"token_endpoint_auth_method":"none"}`
	c, err := f.Get(ctx, id)
	if err != nil || c.Name != "Demo" || c.URI != "" || !strings.HasPrefix(c.Logo, "data:image/png;base64,") || c.Host() != strings.TrimPrefix(srv.URL, "https://") {
		t.Fatalf("get: %v %+v", err, c)
	}
	n := hits
	if _, err := f.Get(ctx, id); err != nil || hits != n {
		t.Fatalf("not cached: %v %d", err, hits)
	}
	// Expired cache plus a server error: the old copy stays usable.
	now = now.Add(time.Hour)
	status = 503
	if c2, err := f.Get(ctx, id); err != nil || c2 != c {
		t.Fatalf("transient: %v", err)
	}
	status = 200

	bad := map[string]string{
		"mismatch":     `{"client_id":"https://other.example/client","client_name":"x","redirect_uris":["https://a.example/cb"]}`,
		"no redirect":  `{"client_id":"$ID/client","client_name":"x","redirect_uris":[]}`,
		"http":         `{"client_id":"$ID/client","client_name":"x","redirect_uris":["http://a.example/cb"]}`,
		"scheme":       `{"client_id":"$ID/client","client_name":"x","redirect_uris":["myapp:/cb"]}`,
		"secret":       `{"client_id":"$ID/client","client_name":"x","client_secret":"s","redirect_uris":["https://a.example/cb"]}`,
		"jwt only":     `{"client_id":"$ID/client","client_name":"x","token_endpoint_auth_methods_supported":["private_key_jwt"],"redirect_uris":["https://a.example/cb"]}`,
		"grant":        `{"client_id":"$ID/client","client_name":"x","grant_types":["client_credentials"],"redirect_uris":["https://a.example/cb"]}`,
		"no name":      `{"client_id":"$ID/client","redirect_uris":["https://a.example/cb"]}`,
		"not json":     `<html>`,
		"too large":    `{"client_id":"$ID/client","client_name":"` + strings.Repeat("x", MaxDocumentSize) + `","redirect_uris":["https://a.example/cb"]}`,
		"content type": ``,
	}
	for name, b := range bad {
		body = b
		ctype = "application/json"
		if name == "content type" {
			body, ctype = `{}`, "text/html"
		}
		f2 := &Fetcher{HTTP: srv.Client()}
		_, err := f2.Get(ctx, id)
		var de *DocumentError
		if !errors.As(err, &de) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Redirects are not followed.
	if _, err := (&Fetcher{HTTP: srv.Client()}).Get(ctx, srv.URL+"/redirect"); err == nil {
		t.Error("redirect followed")
	}
	if _, err := (&Fetcher{HTTP: srv.Client()}).Get(ctx, "http://example.com/client"); !errors.Is(err, ErrInvalidClientID) {
		t.Errorf("http client id: %v", err)
	}
}

func srvURL(r *http.Request) string { return "https://" + r.Host }

func TestCacheTTL(t *testing.T) {
	h := http.Header{}
	if cacheTTL(h) != defaultCache {
		t.Error("default")
	}
	h.Set("Cache-Control", "public, max-age=5")
	if cacheTTL(h) != minCache {
		t.Error("min")
	}
	h.Set("Cache-Control", "max-age=999999")
	if cacheTTL(h) != maxCache {
		t.Error("max")
	}
	h.Set("Cache-Control", "no-store")
	if cacheTTL(h) != 0 {
		t.Error("no-store")
	}
}
