package edge

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStaticAssetExemptFromRateLimit(t *testing.T) {
	for _, c := range []struct {
		method, target string
		want           bool
	}{
		{http.MethodGet, "/_app/immutable/chunks/abc123.js", true},
		{http.MethodGet, "/_app/immutable/nodes/0", true},
		{http.MethodHead, "/app.mjs", true},
		{http.MethodGet, "/style.CSS", true},
		{http.MethodGet, "/bundle.js.map", true},
		{http.MethodGet, "/fonts/inter.woff2?v=3", true},
		{http.MethodGet, "/favicon.ico", true},
		{http.MethodGet, "/manifest.webmanifest", true},
		{http.MethodGet, "/img/logo.svg", true},
		{http.MethodGet, "/assets/index-4f2a.js", true},
		{http.MethodGet, "/static/anything", true},
		{http.MethodGet, "/", false},
		{http.MethodGet, "/index.html", false},
		{http.MethodGet, "/login", false},
		{http.MethodGet, "/api/v1/items", false},
		{http.MethodGet, "/data.json", false},
		{http.MethodGet, "/download.zip", false},
		{http.MethodGet, "/assetsx/a", false},
		{http.MethodPost, "/_app/immutable/chunks/abc123.js", false},
		{http.MethodPost, "/upload.png", false},
		{http.MethodPut, "/static/x.css", false},
		{http.MethodDelete, "/a.js", false},
		{http.MethodOptions, "/a.js", false},
	} {
		r := httptest.NewRequest(c.method, c.target, nil)
		if got := staticAsset(r); got != c.want {
			t.Errorf("%s %s: got %v, want %v", c.method, c.target, got, c.want)
		}
	}
}

func TestLimiterStillTriggers(t *testing.T) {
	l := newLimiter()
	for i := range 5 {
		if !l.allow("r|1.2.3.4", 5) {
			t.Fatalf("request %d refused within the burst", i+1)
		}
	}
	if l.allow("r|1.2.3.4", 5) {
		t.Fatal("sixth request allowed")
	}
	if !l.allow("r|5.6.7.8", 5) {
		t.Fatal("other client limited")
	}
	if !l.allow("r|1.2.3.4", 0) {
		t.Fatal("limit 0 must not limit")
	}
}
