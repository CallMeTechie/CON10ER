package imageupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	digestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestParseReference(t *testing.T) {
	tests := []struct {
		in                               string
		registry, repo, tag, digest, api string
		str                              string
	}{
		{"nginx", "docker.io", "library/nginx", "latest", "", "registry-1.docker.io", "docker.io/library/nginx:latest"},
		{"nginx:1.27-alpine", "docker.io", "library/nginx", "1.27-alpine", "", "registry-1.docker.io", "docker.io/library/nginx:1.27-alpine"},
		{"docker.io/library/nginx", "docker.io", "library/nginx", "latest", "", "registry-1.docker.io", "docker.io/library/nginx:latest"},
		{"index.docker.io/library/nginx:1", "docker.io", "library/nginx", "1", "", "registry-1.docker.io", "docker.io/library/nginx:1"},
		{"registry-1.docker.io/grafana/grafana:11", "docker.io", "grafana/grafana", "11", "", "registry-1.docker.io", "docker.io/grafana/grafana:11"},
		{"grafana/grafana", "docker.io", "grafana/grafana", "latest", "", "registry-1.docker.io", "docker.io/grafana/grafana:latest"},
		{"ghcr.io/owner/app:v1.2.3", "ghcr.io", "owner/app", "v1.2.3", "", "ghcr.io", "ghcr.io/owner/app:v1.2.3"},
		{"registry.local:5000/team/app", "registry.local:5000", "team/app", "latest", "", "registry.local:5000", "registry.local:5000/team/app:latest"},
		{"localhost/app:dev", "localhost", "app", "dev", "", "localhost", "localhost/app:dev"},
		{"localhost:5000/app", "localhost:5000", "app", "latest", "", "localhost:5000", "localhost:5000/app:latest"},
		{"[::1]:5000/app:1", "[::1]:5000", "app", "1", "", "[::1]:5000", "[::1]:5000/app:1"},
		{"nginx@" + digestA, "docker.io", "library/nginx", "", digestA, "registry-1.docker.io", "docker.io/library/nginx@" + digestA},
		{"nginx:1.27@" + digestA, "docker.io", "library/nginx", "1.27", digestA, "registry-1.docker.io", "docker.io/library/nginx:1.27@" + digestA},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			r, err := ParseReference(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if r.Registry != tt.registry || r.Repository != tt.repo || r.Tag != tt.tag || r.Digest != tt.digest ||
				r.APIHost() != tt.api || r.String() != tt.str {
				t.Fatalf("got %+v api=%s str=%s", r, r.APIHost(), r.String())
			}
		})
	}
	for _, bad := range []string{"", "library/UPPER", "nginx:", "a b", "nginx@sha256:short", "://x", ":tag"} {
		if _, err := ParseReference(bad); err == nil {
			t.Errorf("ParseReference(%q) should fail", bad)
		}
	}
}

func TestLocalDigests(t *testing.T) {
	r, _ := ParseReference("nginx:latest")
	got := LocalDigests(r, []string{
		"nginx@" + digestA,
		"docker.io/library/nginx@" + digestA, // duplicate
		"ghcr.io/x/nginx@" + digestB,         // other repository
		"nginx:latest",                       // not a digest
		"garbage!!",
		"index.docker.io/library/nginx@" + digestB,
	})
	if strings.Join(got, ",") != digestA+","+digestB {
		t.Fatalf("got %v", got)
	}
}

func TestParseChallenge(t *testing.T) {
	tests := []struct {
		in     string
		scheme string
		params map[string]string
	}{
		{`Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/nginx:pull"`,
			"Bearer", map[string]string{"realm": "https://auth.docker.io/token", "service": "registry.docker.io", "scope": "repository:library/nginx:pull"}},
		{`Bearer realm="https://r.example/token", scope="repository:a/b:pull,push"`,
			"Bearer", map[string]string{"realm": "https://r.example/token", "scope": "repository:a/b:pull,push"}},
		{`Basic realm="Registry \"Realm\""`, "Basic", map[string]string{"realm": `Registry "Realm"`}},
		{`Basic realm=unquoted, charset=UTF-8`, "Basic", map[string]string{"realm": "unquoted", "charset": "UTF-8"}},
		{`Bearer`, "Bearer", map[string]string{}},
		{``, "", map[string]string{}},
		{`Bearer realm="unterminated`, "Bearer", map[string]string{"realm": "unterminated"}},
	}
	for _, tt := range tests {
		scheme, params := parseChallenge(tt.in)
		if scheme != tt.scheme || fmt.Sprint(params) != fmt.Sprint(tt.params) {
			t.Errorf("parseChallenge(%q) = %q %v", tt.in, scheme, params)
		}
	}
}

// fakeRegistry is a minimal OCI registry with a token server.
type fakeRegistry struct {
	srv *httptest.Server

	mu          sync.Mutex
	auth        string            // "bearer", "basic" or "" (open)
	user, pass  string            // required credentials; empty: anonymous tokens allowed
	manifests   map[string]string // "repo:tag" -> body
	noDigest    bool              // omit Docker-Content-Digest
	headStatus  int               // override HEAD status
	status      int               // override all manifest responses
	badDigest   bool
	realmScheme string
	requests    []string
}

func newRegistry(t *testing.T) *fakeRegistry {
	t.Helper()
	f := &fakeRegistry{auth: "bearer", manifests: map[string]string{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRegistry) host() string { return strings.TrimPrefix(f.srv.URL, "https://") }

func digestOf(body string) string {
	s := sha256.Sum256([]byte(body))
	return "sha256:" + hex.EncodeToString(s[:])
}

func (f *fakeRegistry) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)

	if r.URL.Path == "/token" {
		if r.URL.Query().Get("service") != "fake-registry" || !strings.HasPrefix(r.URL.Query().Get("scope"), "repository:") {
			http.Error(w, "bad token request", http.StatusBadRequest)
			return
		}
		u, p, ok := r.BasicAuth()
		if f.user != "" && (!ok || u != f.user || p != f.pass) {
			http.Error(w, `{"errors":[{"code":"UNAUTHORIZED"}]}`, http.StatusUnauthorized)
			return
		}
		tok := "anon-token"
		if ok {
			tok = "user-token"
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"expires_in":300}`, tok)
		return
	}

	if !strings.HasPrefix(r.URL.Path, "/v2/") {
		http.NotFound(w, r)
		return
	}
	if !strings.Contains(r.Header.Get("Accept"), "application/vnd.oci.image.index.v1+json") {
		http.Error(w, "missing accept", http.StatusBadRequest)
		return
	}
	switch f.auth {
	case "bearer":
		want := "Bearer anon-token"
		if f.user != "" {
			want = "Bearer user-token"
		}
		if r.Header.Get("Authorization") != want {
			scheme := f.realmScheme
			if scheme == "" {
				scheme = "https"
			}
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s://%s/token",service="fake-registry",scope="repository:%s:pull"`,
				scheme, f.host(), strings.SplitN(strings.TrimPrefix(r.URL.Path, "/v2/"), "/manifests/", 2)[0]))
			http.Error(w, `{"errors":[{"code":"UNAUTHORIZED"}]}`, http.StatusUnauthorized)
			return
		}
	case "basic":
		if u, p, ok := r.BasicAuth(); !ok || u != f.user || p != f.pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="fake"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	if f.status != 0 {
		http.Error(w, `{"errors":[{"code":"TOOMANYREQUESTS","message":"slow down"}]}`, f.status)
		return
	}
	if r.Method == http.MethodHead && f.headStatus != 0 {
		w.WriteHeader(f.headStatus)
		return
	}
	repo, tag, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v2/"), "/manifests/")
	body, ok := f.manifests[repo+":"+tag]
	if !ok {
		http.Error(w, `{"errors":[{"code":"MANIFEST_UNKNOWN"}]}`, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
	switch {
	case f.badDigest:
		w.Header().Set("Docker-Content-Digest", "md5:nope")
	case !f.noDigest:
		w.Header().Set("Docker-Content-Digest", digestOf(body))
	}
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(body))
	}
}

func (f *fakeRegistry) checker() *Checker {
	return &Checker{Client: f.srv.Client(), Now: func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) }}
}

const indexBody = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[]}`

func TestCheck(t *testing.T) {
	remote := digestOf(indexBody)
	tests := []struct {
		name       string
		setup      func(f *fakeRegistry)
		ref        string // %s is replaced by the registry host
		local      []string
		creds      *Credentials
		wantStatus Status
		wantErr    error
		errText    string
		wantReqs   []string
	}{
		{
			name:       "up to date, anonymous token",
			ref:        "%s/team/app:1.0",
			local:      []string{"%s/team/app@" + remote},
			wantStatus: StatusUpToDate,
			wantReqs:   []string{"HEAD /v2/team/app/manifests/1.0", "GET /token", "HEAD /v2/team/app/manifests/1.0"},
		},
		{
			name:       "update available",
			ref:        "%s/team/app:1.0",
			local:      []string{"%s/team/app@" + digestA},
			wantStatus: StatusUpdateAvailable,
		},
		{
			name:       "local digest of other repo only",
			ref:        "%s/team/app:1.0",
			local:      []string{"%s/team/other@" + remote},
			wantStatus: StatusUnknown,
		},
		{
			name:       "credentials for token",
			setup:      func(f *fakeRegistry) { f.user, f.pass = "bob", "s3cret" },
			ref:        "%s/team/app:1.0",
			local:      []string{"%s/team/app@" + remote},
			creds:      &Credentials{Username: "bob", Password: "s3cret"},
			wantStatus: StatusUpToDate,
		},
		{
			name:    "credentials required",
			setup:   func(f *fakeRegistry) { f.user, f.pass = "bob", "s3cret" },
			ref:     "%s/team/app:1.0",
			wantErr: ErrUnauthorized,
		},
		{
			name:    "wrong credentials",
			setup:   func(f *fakeRegistry) { f.user, f.pass = "bob", "s3cret" },
			ref:     "%s/team/app:1.0",
			creds:   &Credentials{Username: "bob", Password: "nope"},
			wantErr: ErrUnauthorized,
		},
		{
			name:       "basic auth",
			setup:      func(f *fakeRegistry) { f.auth, f.user, f.pass = "basic", "bob", "s3cret" },
			ref:        "%s/team/app:1.0",
			local:      []string{"%s/team/app@" + remote},
			creds:      &Credentials{Username: "bob", Password: "s3cret"},
			wantStatus: StatusUpToDate,
		},
		{
			name:    "basic auth without credentials",
			setup:   func(f *fakeRegistry) { f.auth, f.user, f.pass = "basic", "bob", "s3cret" },
			ref:     "%s/team/app:1.0",
			wantErr: ErrUnauthorized,
		},
		{
			name:       "open registry",
			setup:      func(f *fakeRegistry) { f.auth = "" },
			ref:        "%s/team/app:1.0",
			local:      []string{"%s/team/app@" + remote},
			wantStatus: StatusUpToDate,
			wantReqs:   []string{"HEAD /v2/team/app/manifests/1.0"},
		},
		{
			name:       "no digest header falls back to GET",
			setup:      func(f *fakeRegistry) { f.auth, f.noDigest = "", true },
			ref:        "%s/team/app:1.0",
			local:      []string{"%s/team/app@" + remote},
			wantStatus: StatusUpToDate,
			wantReqs:   []string{"HEAD /v2/team/app/manifests/1.0", "GET /v2/team/app/manifests/1.0"},
		},
		{
			name:       "HEAD not allowed falls back to GET",
			setup:      func(f *fakeRegistry) { f.headStatus = http.StatusMethodNotAllowed },
			ref:        "%s/team/app:1.0",
			local:      []string{"%s/team/app@" + remote},
			wantStatus: StatusUpToDate,
			wantReqs:   []string{"HEAD /v2/team/app/manifests/1.0", "GET /token", "HEAD /v2/team/app/manifests/1.0", "GET /v2/team/app/manifests/1.0"},
		},
		{
			name:    "tag not found",
			ref:     "%s/team/app:2.0",
			wantErr: ErrNotFound,
		},
		{
			name:    "rate limited",
			setup:   func(f *fakeRegistry) { f.status = http.StatusTooManyRequests },
			ref:     "%s/team/app:1.0",
			errText: "HTTP 429",
		},
		{
			name:    "invalid digest header",
			setup:   func(f *fakeRegistry) { f.badDigest = true },
			ref:     "%s/team/app:1.0",
			errText: "invalid digest",
		},
		{
			name:    "http realm refused",
			setup:   func(f *fakeRegistry) { f.realmScheme = "http" },
			ref:     "%s/team/app:1.0",
			errText: "must use https",
		},
		{
			name:       "pinned digest is not checked",
			ref:        "%s/team/app@" + digestB,
			wantStatus: StatusPinned,
			wantReqs:   []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRegistry(t)
			f.manifests["team/app:1.0"] = indexBody
			if tt.setup != nil {
				tt.setup(f)
			}
			ref := strings.ReplaceAll(tt.ref, "%s", f.host())
			var local []string
			for _, l := range tt.local {
				local = append(local, strings.ReplaceAll(l, "%s", f.host()))
			}
			res, err := f.checker().Check(context.Background(), ref, local, tt.creds)
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			case tt.errText != "":
				if err == nil || !strings.Contains(err.Error(), tt.errText) {
					t.Fatalf("err = %v, want containing %q", err, tt.errText)
				}
				return
			case err != nil:
				t.Fatal(err)
			}
			if res.Status != tt.wantStatus || res.UpToDate != (tt.wantStatus == StatusUpToDate || tt.wantStatus == StatusPinned) {
				t.Fatalf("result = %+v", res)
			}
			if tt.wantStatus != StatusPinned {
				if res.RemoteDigest != remote || res.MediaType != "application/vnd.oci.image.index.v1+json" {
					t.Fatalf("result = %+v", res)
				}
			}
			if res.CheckedAt.IsZero() || !strings.HasPrefix(res.Reference, f.host()+"/team/app") {
				t.Fatalf("result = %+v", res)
			}
			if tt.wantReqs != nil {
				f.mu.Lock()
				got := strings.Join(f.requests, "|")
				f.mu.Unlock()
				if got != strings.Join(tt.wantReqs, "|") {
					t.Fatalf("requests = %v, want %v", got, tt.wantReqs)
				}
			}
		})
	}
}

func TestCheckFunction(t *testing.T) {
	f := newRegistry(t)
	f.manifests["library/nginx:latest"] = indexBody
	res, err := Check(context.Background(), f.srv.Client(), f.host()+"/library/nginx", []string{f.host() + "/library/nginx@" + digestOf(indexBody)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.UpToDate {
		t.Fatalf("res = %+v", res)
	}
	if _, err := Check(context.Background(), f.srv.Client(), "Not A Ref", nil, nil); err == nil {
		t.Fatal("invalid reference should fail")
	}
}

func TestPlainHTTP(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.Path
		w.Header().Set("Docker-Content-Digest", digestA)
		w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.v2+json; charset=utf-8")
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	c := &Checker{Client: srv.Client(), PlainHTTP: func(h string) bool { return h == host }}
	res, err := c.Check(context.Background(), host+"/app:1", []string{host + "/app@" + digestA}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "HEAD /v2/app/manifests/1" || !res.UpToDate || res.MediaType != "application/vnd.docker.distribution.manifest.v2+json" {
		t.Fatalf("got %s, res %+v", got, res)
	}
}

func TestBasicAuthNotOverPlainHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	c := &Checker{Client: srv.Client(), PlainHTTP: func(string) bool { return true }}
	_, err := c.Check(context.Background(), host+"/app:1", nil, &Credentials{Username: "u", Password: "p"})
	if err == nil || !strings.Contains(err.Error(), "plain HTTP") {
		t.Fatalf("err = %v", err)
	}
}
