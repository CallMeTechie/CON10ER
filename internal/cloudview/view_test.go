package cloudview

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const testPrefix = "cabcdefghij-"

// through sends one request through the view; the answer is body.
func through(t *testing.T, public bool, method, target, reqBody, body string, status int) (path string, query url.Values, sent map[string]any, res *httptest.ResponseRecorder) {
	t.Helper()
	v := New(testPrefix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.Path, r.URL.Query()
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &sent)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	v.Public = public
	res = httptest.NewRecorder()
	v.ServeHTTP(res, httptest.NewRequest(method, target, strings.NewReader(reqBody)))
	return path, query, sent, res
}

func TestViewPaths(t *testing.T) {
	id := strings.Repeat("ab", 32)
	for in, want := range map[string]string{
		"/v1.44/containers/web/json":                  "/v1.44/containers/" + testPrefix + "web/json",
		"/containers/json":                            "/containers/json",
		"/containers/" + id + "/json":                 "/containers/" + id + "/json",
		"/containers/" + testPrefix + "web/start":     "/containers/" + testPrefix + "web/start",
		"/containers/0123456789ab_web/json":           "/containers/0123456789ab_" + testPrefix + "web/json",
		"/volumes/shop_data":                          "/volumes/" + testPrefix + "shop_data",
		"/volumes/" + id:                              "/volumes/" + id,
		"/networks/shop_default":                      "/networks/" + testPrefix + "shop_default",
		"/networks/bridge":                            "/networks/bridge",
		"/images/alpine/json":                         "/images/alpine/json",
		"/containers/" + "cother12345-" + "shop/json": "/containers/" + testPrefix + "cother12345-shop/json", // never another customer
	} {
		if got, _, _, _ := through(t, false, "GET", in, "", "{}", 200); got != want {
			t.Errorf("%s → %s, want %s", in, got, want)
		}
	}
}

func TestViewFilters(t *testing.T) {
	_, q, _, _ := through(t, false, "GET", "/containers/json?filters="+url.QueryEscape(
		`{"label":["com.docker.compose.project=shop","x=y"],"name":{"^/shop$":true},"network":["shop_default"]}`), "", "[]", 200)
	var got map[string]map[string]bool
	if err := json.Unmarshal([]byte(q.Get("filters")), &got); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct{ k, v string }{{"label", "com.docker.compose.project=" + testPrefix + "shop"}, {"label", "x=y"},
		{"name", "^/" + testPrefix + "shop$"}, {"network", testPrefix + "shop_default"}} {
		if !got[x.k][x.v] {
			t.Errorf("%s=%s missing in %v", x.k, x.v, got)
		}
	}
	if _, _, _, res := through(t, false, "GET", "/containers/json?filters=nonsense", "", "[]", 200); res.Code != 400 {
		t.Errorf("broken filter: %d", res.Code)
	}
}

func TestViewCreate(t *testing.T) {
	_, q, m, _ := through(t, false, "POST", "/containers/create?name=web", `{"Labels":{"com.docker.compose.project":"shop"},"HostConfig":{
		"Memory":9007199254740993,"Binds":["shop_data:/data:ro","/etc:/etc"],"Mounts":[{"Type":"volume","Source":"m"}],"NetworkMode":"shop_default",
		"PidMode":"container:db","VolumesFrom":["db"]},"NetworkingConfig":{"EndpointsConfig":{"shop_default":{}}}}`, "{}", 201)
	raw, _ := json.Marshal(m)
	s := string(raw)
	if q.Get("name") != testPrefix+"web" {
		t.Errorf("name %q", q.Get("name"))
	}
	for _, want := range []string{`"com.docker.compose.project":"` + testPrefix + `shop"`, `"` + testPrefix + `shop_data:/data:ro"`, `"/etc:/etc"`,
		`"Source":"` + testPrefix + `m"`, `"NetworkMode":"` + testPrefix + `shop_default"`, `"container:` + testPrefix + `db"`,
		`"` + testPrefix + `shop_default":{}`} {
		if !strings.Contains(s, want) {
			t.Errorf("%s missing in %s", want, s)
		}
	}
}

func TestViewAnswers(t *testing.T) {
	_, _, _, res := through(t, true, "GET", "/containers/web/json", "", `{"Name":"/`+testPrefix+`web","HostConfig":{"Memory":5,"NanoCpus":7,"PidsLimit":3,"Privileged":false}}`, 200)
	b := res.Body.String()
	if strings.Contains(b, testPrefix) || strings.Contains(b, "Memory") || strings.Contains(b, "NanoCpus") || strings.Contains(b, "PidsLimit") ||
		!strings.Contains(b, `"/web"`) || !strings.Contains(b, "Privileged") {
		t.Errorf("inspect: %s", b)
	}
	if _, _, _, res := through(t, true, "GET", "/containers/web/stats", "", `{"cpu":1}`, 200); res.Code != 403 {
		t.Errorf("stats for customers: %d", res.Code)
	}
	if _, _, _, res := through(t, false, "GET", "/containers/web/stats", "", `{"cpu":1}`, 200); res.Code != 200 {
		t.Errorf("stats for the server: %d", res.Code)
	}
	_, _, _, res = through(t, true, "POST", "/images/create?fromImage=x", "", `{"status":"dial tcp 10.0.0.2:53: timeout"}`+"\n", 200)
	if b := res.Body.String(); strings.Contains(b, "10.0.0.2") || !strings.Contains(b, "timeout") {
		t.Errorf("pull: %s", b)
	}
	_, _, _, res = through(t, true, "GET", "/volumes/x", "", `{"message":"open /var/lib/docker/100000.100000/volumes/x: no such file"}`, 500)
	if b := res.Body.String(); strings.Contains(b, "/var/lib/docker") || !strings.Contains(b, "no such file") {
		t.Errorf("error: %s", b)
	}
}

// The prefix disappears however the answer is cut into pieces.
func TestStripper(t *testing.T) {
	in := `["` + testPrefix + `a","cabc","` + testPrefix + testPrefix[:5] + `","` + testPrefix + `b"]`
	want := strings.ReplaceAll(in, testPrefix, "")
	for size := 1; size <= len(in); size++ {
		var out bytes.Buffer
		s := NewStripper(&out, testPrefix)
		for i := 0; i < len(in); i += size {
			if _, err := s.Write([]byte(in[i:min(i+size, len(in))])); err != nil {
				t.Fatal(err)
			}
		}
		_ = s.Flush()
		if out.String() != want {
			t.Fatalf("pieces of %d: %s", size, out.String())
		}
	}
}

func TestScrub(t *testing.T) {
	for in, want := range map[string]string{
		"lookup ghcr.io on 10.0.0.2:53: no such host": "lookup ghcr.io on …: no such host",
		"dial tcp [fd00::1]:443: refused":             "dial tcp …: refused",
		"write /var/lib/docker/overlay2/x/y: full":    "write …: full",
		"Container web  Started":                      "Container web  Started",
		"time 12:30:45, version 1.2.3":                "time 12:30:45, version 1.2.3",
	} {
		if got := string(Scrub([]byte(in))); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
	var out bytes.Buffer
	s := NewScrubber(&out)
	_, _ = io.WriteString(s, "at 10.0.")
	_, _ = io.WriteString(s, "0.2:53\nrest")
	_ = s.Flush()
	if out.String() != "at …\nrest" {
		t.Errorf("in pieces: %q", out.String())
	}
}
