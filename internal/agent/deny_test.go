package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDenyPrivileged(t *testing.T) {
	var lastBody string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		lastBody = string(b)
		w.WriteHeader(http.StatusCreated)
	}))
	defer backend.Close()
	host := "tcp://" + strings.TrimPrefix(backend.URL, "http://")

	cases := []struct {
		path, body string
		deny       bool
	}{
		{"/v1.47/containers/create", `{"Image":"nginx","HostConfig":{"Binds":["data:/data","/srv/app:/app:ro"],"CapAdd":["NET_ADMIN"]}}`, false},
		{"/containers/create", `{"Image":"nginx"}`, false},
		{"/containers/create", ``, false},
		{"/v1.47/containers/create", `{"HostConfig":{"Privileged":true}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"PidMode":"host"}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"IpcMode":"host"}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"NetworkMode":"HOST"}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"UsernsMode":"host"}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"CapAdd":["all"]}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"CapAdd":["CAP_SYS_ADMIN"]}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"Binds":["/:/host"]}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"Binds":["/var/run/docker.sock:/var/run/docker.sock"]}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"Binds":["/run//docker.sock:/s"]}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"Binds":["/var/run:/r"]}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"Mounts":[{"Type":"bind","Source":"/"}]}}`, true},
		{"/v1.47/containers/create", `{"HostConfig":{"Mounts":[{"Type":"volume","Source":"data"}]}}`, false},
		{"/v1.47/containers/create", `{not json`, true},
		{"/v1.47/containers/abc/exec", `{"Cmd":["sh"],"Privileged":true}`, true},
		{"/v1.47/containers/abc/exec", `{"Cmd":["sh"]}`, false},
	}
	for _, deny := range []bool{true, false} {
		h, err := dockerProxy(host, deny)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			lastBody = ""
			req := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(c.body))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			wantDeny := deny && c.deny
			if wantDeny {
				var m map[string]string
				if rec.Code != http.StatusForbidden || json.Unmarshal(rec.Body.Bytes(), &m) != nil || !strings.Contains(m["message"], "CON10ER_AGENT_DENY_PRIVILEGED") {
					t.Errorf("deny=%v %s %s: got %d %s", deny, c.path, c.body, rec.Code, rec.Body)
				}
				continue
			}
			if rec.Code != http.StatusCreated || lastBody != c.body {
				t.Errorf("deny=%v %s %s: got %d, backend saw %q", deny, c.path, c.body, rec.Code, lastBody)
			}
		}
	}
}
