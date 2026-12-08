package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/callmetechie/con10er/internal/api"
)

type fakeDB struct{ err error }

func (f fakeDB) PingContext(context.Context) error { return f.err }

var webFS = fstest.MapFS{
	"index.html":                  {Data: []byte("<!doctype html><title>app</title>")},
	"favicon.svg":                 {Data: []byte("<svg/>")},
	"_app/immutable/entry/app.js": {Data: []byte("console.log(1)")},
}

func newTestServer(db Pinger, ui fstest.MapFS) http.Handler {
	o := Options{
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:        db,
		DBDriver:  "sqlite",
		StartedAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
	}
	if ui != nil {
		o.WebUI = ui
	}
	return New(o)
}

func do(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestHealthz(t *testing.T) {
	rec := do(t, newTestServer(fakeDB{}, webFS), http.MethodGet, "/healthz")
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestReadyz(t *testing.T) {
	if rec := do(t, newTestServer(fakeDB{}, webFS), http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
		t.Fatalf("ready: got %d", rec.Code)
	}
	if rec := do(t, newTestServer(fakeDB{err: errors.New("down")}, webFS), http.MethodGet, "/readyz"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("not ready: got %d", rec.Code)
	}
}

func TestSystemInfo(t *testing.T) {
	rec := do(t, newTestServer(fakeDB{}, webFS), http.MethodGet, "/api/v1/system/info")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type %q", ct)
	}
	var info api.SystemInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Name != "CON10ER" || info.Database != api.SystemInfoDatabaseSqlite || !info.StartedAt.Equal(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected info: %+v", info)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("api cache-control %q", cc)
	}
}

func TestSystemHealth(t *testing.T) {
	var h api.Health
	rec := do(t, newTestServer(fakeDB{}, webFS), http.MethodGet, "/api/v1/system/health")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &h) != nil || h.Status != api.HealthStatusOk {
		t.Fatalf("healthy: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, newTestServer(fakeDB{err: errors.New("down")}, webFS), http.MethodGet, "/api/v1/system/health")
	if rec.Code != http.StatusServiceUnavailable || json.Unmarshal(rec.Body.Bytes(), &h) != nil || h.Status != api.HealthStatusError {
		t.Fatalf("unhealthy: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "down") {
		t.Fatal("internal error text leaked into the response")
	}
}

func TestAPINotFoundIsJSON(t *testing.T) {
	for _, p := range []string{"/api/v1/nope", "/api/v2/system/info", "/api/"} {
		rec := do(t, newTestServer(fakeDB{}, webFS), http.MethodGet, p)
		var e api.Error
		if rec.Code != http.StatusNotFound || json.Unmarshal(rec.Body.Bytes(), &e) != nil || e.Code != "not_found" {
			t.Errorf("%s: got %d %s", p, rec.Code, rec.Body)
		}
		if e.RequestId == nil || len(*e.RequestId) != 16 || *e.RequestId != rec.Header().Get("X-Request-Id") {
			t.Errorf("%s: request id %v vs header %q", p, e.RequestId, rec.Header().Get("X-Request-Id"))
		}
	}
}

func TestAPIMethodNotAllowed(t *testing.T) {
	rec := do(t, newTestServer(fakeDB{}, webFS), http.MethodPost, "/api/v1/system/info")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestSPA(t *testing.T) {
	h := newTestServer(fakeDB{}, webFS)

	for _, p := range []string{"/", "/containers", "/stacks/web/edit", "/index.html"} {
		rec := do(t, h, http.MethodGet, p)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>app</title>") {
			t.Errorf("%s: got %d %q", p, rec.Code, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: cache-control %q", p, cc)
		}
	}

	rec := do(t, h, http.MethodGet, "/_app/immutable/entry/app.js")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("immutable asset: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if rec := do(t, h, http.MethodGet, "/favicon.svg"); rec.Code != http.StatusOK {
		t.Fatalf("favicon: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/missing.js"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/../../etc/passwd"); rec.Code != http.StatusNotFound && !strings.Contains(rec.Body.String(), "<title>app</title>") {
		t.Fatalf("traversal: %d %q", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, http.MethodPost, "/containers"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", rec.Code)
	}
}

func TestPlaceholderWithoutUI(t *testing.T) {
	rec := do(t, newTestServer(fakeDB{}, fstest.MapFS{".gitkeep": {}}), http.MethodGet, "/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "keine Weboberfläche") {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newTestServer(fakeDB{}, webFS)
	for _, p := range []string{"/", "/api/v1/system/info", "/healthz"} {
		rec := do(t, h, http.MethodGet, p)
		for _, k := range []string{"X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy", "Content-Security-Policy"} {
			if rec.Header().Get(k) == "" {
				t.Errorf("%s: missing %s", p, k)
			}
		}
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s: CSP without frame-ancestors", p)
		}
	}
}
