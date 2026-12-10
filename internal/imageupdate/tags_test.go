package imageupdate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewerTag(t *testing.T) {
	tags := []string{"2.14", "2.15", "2.15.1", "2.16", "3.0", "latest", "2.15-alpine", "2.16-alpine"}
	cases := map[string]string{
		"2.15":        "2.15.1",
		"2.15.1":      "2.16",
		"2.16":        "",
		"latest":      "",
		"2.15-alpine": "2.16-alpine",
		"3.0":         "",
	}
	for cur, want := range cases {
		if got := NewerTag(cur, tags); got != want {
			t.Errorf("NewerTag(%q) = %q, want %q", cur, got, want)
		}
	}
}

func TestLoginAndTags(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "bot" || p != "secret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="reg"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v2/":
			w.WriteHeader(http.StatusOK)
		case "/v2/acme/app/tags/list":
			_, _ = w.Write([]byte(`{"name":"acme/app","tags":["1.0","1.1"]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "https://")
	c := &Checker{Client: srv.Client()}
	if err := c.Login(context.Background(), host, &Credentials{Username: "bot", Password: "secret"}); err != nil {
		t.Fatalf("login: %v", err)
	}
	if err := c.Login(context.Background(), host, &Credentials{Username: "bot", Password: "wrong"}); err == nil {
		t.Fatal("wrong password accepted")
	}
	tags, err := c.Tags(context.Background(), host+"/acme/app:1.0", &Credentials{Username: "bot", Password: "secret"})
	if err != nil || len(tags) != 2 {
		t.Fatalf("tags %v, %v", tags, err)
	}
}
