package agent

import "testing"

// TestAllowedFileBrowser pins the Docker API calls internal/files needs:
// archive stat/get/put on containers plus the volume helper lifecycle.
func TestAllowedFileBrowser(t *testing.T) {
	allowed := []struct{ method, path string }{
		{"HEAD", "/v1.47/containers/web/archive"},
		{"GET", "/v1.47/containers/web/archive"},
		{"PUT", "/v1.47/containers/0123abcd/archive"},
		{"POST", "/v1.47/containers/create"},
		{"POST", "/v1.47/containers/0123abcd/start"},
		{"POST", "/v1.47/containers/0123abcd/wait"},
		{"DELETE", "/v1.47/containers/0123abcd"},
		{"GET", "/v1.47/containers/json"},
		{"GET", "/v1.47/volumes/app_data"},
	}
	for _, c := range allowed {
		if !Allowed(c.method, c.path) {
			t.Errorf("%s %s should be allowed", c.method, c.path)
		}
	}
	denied := []struct{ method, path string }{
		{"PUT", "/v1.47/containers/web/../archive"},
		{"POST", "/v1.47/containers/web/archive"},
		{"POST", "/v1.47/secrets/create"},
	}
	for _, c := range denied {
		if Allowed(c.method, c.path) {
			t.Errorf("%s %s should be denied", c.method, c.path)
		}
	}
}
