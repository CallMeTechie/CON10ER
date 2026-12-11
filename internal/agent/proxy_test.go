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
		{"POST", "/v1.47/swarm/leave"},
		{"POST", "/v1.47/swarm/init"},
		{"GET", "/v1.47/swarm/unlockkey"},
		{"DELETE", "/v1.47/nodes/abc"},
		{"GET", "/v1.47/plugins"},
	}
	for _, c := range denied {
		if Allowed(c.method, c.path) {
			t.Errorf("%s %s should be denied", c.method, c.path)
		}
	}
}

// TestAllowedSwarm pins the calls a Swarm environment and docker stack deploy
// need on a manager.
func TestAllowedSwarm(t *testing.T) {
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1.47/swarm"},
		{"GET", "/v1.47/nodes"},
		{"POST", "/v1.47/nodes/n1/update"},
		{"GET", "/v1.47/services"},
		{"POST", "/v1.47/services/create"},
		{"POST", "/v1.47/services/web_api/update"},
		{"GET", "/v1.47/services/web_api/logs"},
		{"DELETE", "/v1.47/services/web_api"},
		{"GET", "/v1.47/tasks"},
		{"POST", "/v1.47/secrets/create"},
		{"DELETE", "/v1.47/configs/c1"},
	} {
		if !Allowed(c.method, c.path) {
			t.Errorf("%s %s should be allowed", c.method, c.path)
		}
	}
	if !ServiceWrite("POST", "/v1.47/services/create") || !ServiceWrite("POST", "/v1.47/services/web/update") {
		t.Error("service writes not recognised")
	}
	if ServiceWrite("GET", "/v1.47/services") || ServiceWrite("POST", "/v1.47/nodes/n1/update") {
		t.Error("not a service write")
	}
}
