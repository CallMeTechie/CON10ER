package cloudproxy

import (
	"net/http"
	"strings"
	"testing"
)

// What CON10ER brings to a host or takes from it does not exist for the
// customer; what it is copying can be read but not changed.
func TestUpkeep(t *testing.T) {
	b := newBench(t)
	project := prefixB + "web"
	for _, c := range b.docker.containers {
		if c.id == ctB {
			project = c.labels[projectLabel]
		}
	}
	paths := []struct{ method, path, body string }{
		{"POST", "/containers/" + ctB + "/start", ""}, {"DELETE", "/containers/" + ctB, ""}, {"POST", "/containers/" + ctB + "/exec", `{"Cmd":["x"]}`},
		{"POST", "/networks/" + nwB + "/connect", `{"Container":"` + ctB + `"}`}, {"DELETE", "/volumes/" + prefixB + "data", ""},
	}
	for _, system := range []bool{false, true} {
		b.pol.System = system
		b.pol.Frozen, b.pol.FrozenText = Objects{Projects: []string{project}, Volumes: []string{prefixB + "data"}}, "Wartung"
		for _, p := range paths {
			if p.path == "/networks/"+nwB+"/connect" || p.path == "/volumes/"+prefixB+"data" || !system {
				if code, body := b.call(p.method, p.path, p.body); code != http.StatusConflict || !strings.Contains(body, "Wartung") {
					t.Errorf("frozen, system %v: %s %s: %d %s", system, p.method, p.path, code, body)
				}
			}
		}
		if code, _ := b.call("GET", "/containers/"+ctB+"/json", ""); code != 200 {
			t.Errorf("reading what is frozen: %d", code)
		}
		b.pol.Frozen, b.pol.Hidden = Objects{}, b.pol.Frozen
		for _, p := range append(paths, struct{ method, path, body string }{"GET", "/containers/" + ctB + "/json", ""},
			struct{ method, path, body string }{"GET", "/volumes/" + prefixB + "data", ""}) {
			if code, body := b.call(p.method, p.path, p.body); code != http.StatusNotFound {
				t.Errorf("hidden, system %v: %s %s: %d %s", system, p.method, p.path, code, body)
			}
		}
		for _, list := range []string{"/containers/json?all=1", "/volumes", "/networks"} {
			if _, body := b.call("GET", list, ""); strings.Contains(body, ctB) || strings.Contains(body, prefixB+"data") || strings.Contains(body, nwB) {
				t.Errorf("hidden, system %v, but in %s: %s", system, list, body)
			}
		}
		b.pol.Hidden = Objects{}
	}
	if ch := b.docker.changes(); len(ch) != 0 {
		t.Errorf("changed something: %+v", ch)
	}
}
