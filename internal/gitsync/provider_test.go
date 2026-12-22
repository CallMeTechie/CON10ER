package gitsync

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseRepoAndDetect(t *testing.T) {
	cases := []struct {
		url, host, path string
		p               Provider
		api             string
	}{
		{"https://github.com/acme/shop-infra.git", "github.com", "acme/shop-infra", ProviderGitHub, "https://api.github.com"},
		{"git@github.com:acme/shop-infra.git", "github.com", "acme/shop-infra", ProviderGitHub, "https://api.github.com"},
		{"https://gitlab.com/group/sub/project", "gitlab.com", "group/sub/project", ProviderGitLab, "https://gitlab.com/api/v4"},
		{"ssh://git@gitlab.example.org:2222/ops/infra.git", "gitlab.example.org", "ops/infra", ProviderGitLab, "https://gitlab.example.org/api/v4"},
		{"https://codeberg.org/acme/infra.git", "codeberg.org", "acme/infra", ProviderGitea, "https://codeberg.org/api/v1"},
		{"http://gitea.lan:3000/acme/infra", "gitea.lan:3000", "acme/infra", ProviderGitea, "http://gitea.lan:3000/api/v1"},
		{"https://git.example.org/acme/infra", "git.example.org", "acme/infra", "", ""},
	}
	for _, c := range cases {
		r, err := ParseRepo(c.url)
		if err != nil {
			t.Fatalf("%s: %v", c.url, err)
		}
		if r.Host != c.host || r.Path != c.path {
			t.Errorf("%s: %+v", c.url, r)
		}
		if p := DetectProvider(r.Host); p != c.p {
			t.Errorf("%s: provider %q", c.url, p)
		}
		if c.p != "" && APIBase(c.p, r) != c.api {
			t.Errorf("%s: api %q", c.url, APIBase(c.p, r))
		}
	}
	if _, err := ParseRepo("file:///tmp/x"); err == nil {
		t.Error("file URLs have no web host")
	}
	r, _ := ParseRepo("https://gitlab.com/group/sub/project")
	if r.Owner() != "group/sub" || r.Name() != "project" || r.Display() != "gitlab.com/group/sub/project" {
		t.Errorf("owner/name %q %q", r.Owner(), r.Name())
	}
	if u := CompareURL(ProviderGitHub, RepoRef{WebBase: "https://github.com", Host: "github.com", Path: "a/b"}, "x/y", "main"); u != "https://github.com/a/b/compare/main...x/y?expand=1" {
		t.Errorf("compare %s", u)
	}
}

// fakeProvider answers the API calls of one provider and records requests.
type fakeProvider struct {
	t        *testing.T
	auth     string // expected header "Name: value"
	routes   map[string]string
	received map[string]map[string]any
}

func (f *fakeProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, value, _ := strings.Cut(f.auth, ": ")
	if r.Header.Get(name) != value {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"message":"Bad credentials"}`)
		return
	}
	key := r.Method + " " + r.URL.EscapedPath()
	if r.Method == http.MethodPost {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.received[key] = body
	}
	resp, ok := f.routes[key]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"Not Found"}`)
		return
	}
	if r.Method == http.MethodPost {
		w.WriteHeader(http.StatusCreated)
	}
	_, _ = io.WriteString(w, resp)
}

func TestProviderClients(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		p          Provider
		auth       string
		routes     map[string]string
		post       string
		protected  bool
		canPush    bool
		number     int
		url        string
		checkTitle string
		titleKey   string
	}{
		{ProviderGitHub, "Authorization: Bearer tok", map[string]string{
			"GET /repos/acme/infra":               `{"default_branch":"main","permissions":{"push":true}}`,
			"GET /repos/acme/infra/branches/main": `{"name":"main","protected":true}`,
			"POST /repos/acme/infra/pulls":        `{"number":7,"html_url":"https://github.com/acme/infra/pull/7"}`,
		}, "POST /repos/acme/infra/pulls", true, true, 7, "https://github.com/acme/infra/pull/7", "Change", "title"},
		{ProviderGitLab, "PRIVATE-TOKEN: tok", map[string]string{
			"GET /projects/acme%2Finfra":                          `{"default_branch":"main","permissions":{"project_access":{"access_level":40},"group_access":null}}`,
			"GET /projects/acme%2Finfra/repository/branches/main": `{"name":"main","protected":true,"can_push":false}`,
			"POST /projects/acme%2Finfra/merge_requests":          `{"iid":3,"web_url":"https://gitlab.com/acme/infra/-/merge_requests/3"}`,
		}, "POST /projects/acme%2Finfra/merge_requests", true, true, 3, "https://gitlab.com/acme/infra/-/merge_requests/3", "Draft: Change", "title"},
		{ProviderGitea, "Authorization: token tok", map[string]string{
			"GET /repos/acme/infra":               `{"default_branch":"main","permissions":{"push":true}}`,
			"GET /repos/acme/infra/branches/main": `{"name":"main","protected":true,"user_can_push":true}`,
			"POST /repos/acme/infra/pulls":        `{"number":12,"html_url":"https://codeberg.org/acme/infra/pulls/12"}`,
		}, "POST /repos/acme/infra/pulls", false, true, 12, "https://codeberg.org/acme/infra/pulls/12", "WIP: Change", "title"},
	}
	for _, c := range cases {
		t.Run(string(c.p), func(t *testing.T) {
			f := &fakeProvider{t: t, auth: c.auth, routes: c.routes, received: map[string]map[string]any{}}
			srv := httptest.NewServer(f)
			defer srv.Close()
			pc := NewProviderClient(c.p, RepoRef{WebBase: "https://example.invalid", Host: "example.invalid", Path: "acme/infra"}, "tok", true)
			pc.Base = srv.URL
			acc, err := pc.Access(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			if acc.DefaultBranch != "main" || acc.Protected == nil || *acc.Protected != c.protected || acc.CanPush == nil || *acc.CanPush != c.canPush {
				t.Fatalf("access %+v", acc)
			}
			req, err := pc.OpenRequest(ctx, RequestSpec{Title: "Change", Body: "text", Head: "con10er/x", Base: "main", Draft: true})
			if err != nil {
				t.Fatal(err)
			}
			if req.Number != c.number || req.URL != c.url {
				t.Fatalf("request %+v", req)
			}
			got := f.received[c.post]
			if got[c.titleKey] != c.checkTitle {
				t.Fatalf("posted %v", got)
			}
			if c.p == ProviderGitHub && got["draft"] != true {
				t.Fatalf("github draft flag missing: %v", got)
			}
			if c.p == ProviderGitLab && (got["source_branch"] != "con10er/x" || got["target_branch"] != "main") {
				t.Fatalf("gitlab branches: %v", got)
			}
			if c.p != ProviderGitLab && (got["head"] != "con10er/x" || got["base"] != "main") {
				t.Fatalf("branches: %v", got)
			}

			// A wrong token is reported without the token.
			pc.Token = "wrong-token"
			_, err = pc.Access(ctx, "main")
			if err == nil || strings.Contains(err.Error(), "wrong-token") || !strings.Contains(err.Error(), "401") {
				t.Fatalf("bad token: %v", err)
			}
		})
	}
}

func TestProviderClientNoRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("redirect followed with %q", r.Header.Get("PRIVATE-TOKEN"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer srv.Close()
	pc := NewProviderClient(ProviderGitLab, RepoRef{WebBase: srv.URL, Host: "x", Path: "a/b"}, "secret-token", true)
	pc.Base = srv.URL
	if _, err := pc.Access(context.Background(), "main"); err == nil {
		t.Fatal("redirect answer accepted")
	}
}
