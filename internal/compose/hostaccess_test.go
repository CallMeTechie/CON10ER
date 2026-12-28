package compose

import (
	"slices"
	"strings"
	"testing"
)

func TestHostAccess(t *testing.T) {
	const dir = "/opt/con10er/stacks/app"
	for name, c := range map[string]struct {
		cfg    string
		access string // what one entry contains, "" = isolated
		paths  []string
	}{
		"plain":        {`{"services":{"a":{"image":"x","ports":[{"published":"80"}],"volumes":[{"type":"volume","source":"data"},{"type":"bind","source":"` + dir + `/conf"}],"cap_add":["NET_BIND_SERVICE"],"security_opt":["no-new-privileges:true"]}},"volumes":{"data":{}}}`, "", nil},
		"privileged":   {`{"services":{"a":{"privileged":true}}}`, "privileged", nil},
		"host network": {`{"services":{"a":{"network_mode":"host"}}}`, "network_mode", nil},
		"host pid":     {`{"services":{"a":{"pid":"host"}}}`, "pid", nil},
		"userns":       {`{"services":{"a":{"userns_mode":"host"}}}`, "userns_mode", nil},
		"capability":   {`{"services":{"a":{"cap_add":["CAP_NET_ADMIN"]}}}`, "cap_add", nil},
		"unconfined":   {`{"services":{"a":{"security_opt":["seccomp:unconfined"]}}}`, "security_opt", nil},
		"device":       {`{"services":{"a":{"devices":[{"source":"/dev/sda"}]}}}`, "devices", nil},
		"socket":       {`{"services":{"a":{"volumes":[{"type":"bind","source":"/var/run/docker.sock"}]}}}`, "docker.sock", nil},
		"root":         {`{"services":{"a":{"volumes":[{"type":"bind","source":"/opt/../"}]}}}`, "Bind-Mount /", nil},
		"folder":       {`{"services":{"a":{"volumes":[{"type":"bind","source":"/srv/media"}]}}}`, "", []string{"/srv/media"}},
		"way out":      {`{"services":{"a":{"volumes":[{"type":"bind","source":"` + dir + `/../other"}]}}}`, "", []string{"/opt/con10er/stacks/other"}},
		"disguised":    {`{"services":{"a":{}},"volumes":{"d":{"driver_opts":{"type":"none","o":"bind","device":"/etc"}}}}`, "driver_opts", nil},
		"hook":         {`{"services":{"a":{"post_start":[{"privileged":true}]}}}`, "privileged", nil},
	} {
		access, paths, err := hostAccess([]byte(c.cfg), dir)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if (c.access == "") != (len(access) == 0) || c.access != "" && !strings.Contains(access[0], c.access) || !slices.Equal(paths, c.paths) {
			t.Errorf("%s: %v %v", name, access, paths)
		}
	}
	if _, _, err := hostAccess([]byte("x"), dir); err == nil {
		t.Error("no error for unreadable output")
	}
}
