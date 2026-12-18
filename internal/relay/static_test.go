package relay

import (
	"net/http/httptest"
	"testing"
)

func TestIsStaticAsset(t *testing.T) {
	cases := map[string]bool{
		"GET /_app/immutable/nodes/2.DH4e-s8C.js": true,
		"GET /_app/version.json":                  true,
		"HEAD /favicon.svg":                       true,
		"GET /manifest.webmanifest":               true,
		"GET /api/v1/auth/me":                     false,
		"POST /_app/immutable/x.js":               false,
		"GET /":                                   false,
	}
	for in, want := range cases {
		var method, path string
		for i := range in {
			if in[i] == ' ' {
				method, path = in[:i], in[i+1:]
				break
			}
		}
		if got := isStaticAsset(httptest.NewRequest(method, path, nil)); got != want {
			t.Errorf("%s: got %v, want %v", in, got, want)
		}
	}
}
