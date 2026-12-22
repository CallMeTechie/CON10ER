package cloudproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRefusedPaths(t *testing.T) {
	b := newBench(t)
	for _, tc := range []string{
		"GET /containers/" + ctB + "%2f..%2f" + ctA + "/json", "GET /containers/..%2f/json", "GET /containers/%2e%2e/json",
		"GET /containers/" + ctB + "/../" + ctA + "/json", "GET //containers/json", "GET /containers//json", "GET /containers/json/",
		"GET /v1.51//info", "GET /v1.51/v1.51/info", "GET /v1.24/containers/json", "GET /v1.43/info", "GET /v2/info", "GET /V1.51/info", "GET /v1.51",
		"GET /", "GET /./info", "GET /containers/json%00", "GET /%69nfo", "GET /containers/" + ctB + ";/json", "GET /containers/\\/json",
		"POST /build", "POST /session", "POST /grpc", "POST /commit?container=" + ctB, "POST /containers/prune", "POST /images/prune",
		"POST /networks/prune", "POST /volumes/prune", "POST /build/prune", "POST /images/load", "GET /images/get", "GET /images/alpine/get",
		"POST /images/alpine/tag?repo=x", "POST /images/alpine/push", "DELETE /images/alpine", "GET /images/search?term=x", "POST /auth",
		"GET /plugins", "POST /plugins/pull", "GET /swarm", "POST /swarm/init", "GET /services", "POST /services/create", "GET /nodes", "GET /tasks",
		"GET /secrets", "GET /configs", "GET /containers/" + ctB + "/export", "GET /containers/" + ctB + "/top?ps_args=aux",
		"GET /containers/" + ctB + "/changes", "GET /containers/" + ctB + "/attach/ws", "POST /containers/" + ctB + "/update",
		"POST /containers/" + ctB + "/checkpoints", "PUT /volumes/" + prefixB + "data", "GET /debug/pprof/", "OPTIONS /info", "PATCH /info",
		"get /info", "GET /_ping/x", "GET /system/df/x", "GET /distribution/json",
	} {
		method, target, _ := strings.Cut(tc, " ")
		if status, body := b.call(method, target, "{}"); status != http.StatusForbidden || !strings.Contains(body, "nicht erlaubt") {
			t.Errorf("%s: %d %s", tc, status, body)
		}
	}
	if len(b.docker.requests) != 0 {
		t.Errorf("reached Docker: %+v", b.docker.requests)
	}
}

// Every route with an object in its path answers 404 for objects of others,
// whatever way they are written, and changes nothing.
func TestForeignObjects(t *testing.T) {
	refs := map[string][]string{
		"containers": {ctA, ctA[:12], ctA[:3], prefixA + "web-web-1", ctHost, "shop-db-1", ctAgent, ctHelperB, "missing"},
		"networks":   {nwA, nwA[:12], prefixA + "web_default", nwHost, "bridge", "host", "none", "missing"},
		"volumes":    {prefixA + "data", anonA, anonHost, "shop_data", hexID("0"), prefixB},
		"exec":       {exA, exB[:12], hexID("0")},
		"images":     {refPrivate, "ghcr.io/a/private", imgPrivateA, imgPrivateA[7:19], "ghcr.io/a/private@sha256:" + hexID("8"), "missing"},
	}
	bodies := map[string]string{"connect": `{"Container":"` + ctB + `"}`, "disconnect": `{"Container":"` + ctB + `"}`}
	b := newBench(t)
	for r := range routes {
		method, path, _ := strings.Cut(r, " ")
		kind := strings.Split(path, "/")[1]
		if !strings.Contains(path, "{") || kind == "distribution" {
			continue
		}
		for _, ref := range refs[kind] {
			for _, version := range []string{"", "/v1.51"} {
				target := version + strings.NewReplacer("{ref}", ref, "{image}", ref).Replace(path)
				status, body := b.call(method, target+"?name="+prefixB+"x", bodies[path[strings.LastIndex(path, "/")+1:]])
				if status != http.StatusNotFound || strings.Contains(body, "host-secret") {
					t.Errorf("%s %s: %d %s", method, target, status, body)
				}
			}
		}
	}
	if ch := b.docker.changes(); len(ch) != 0 {
		t.Errorf("changed something: %+v", ch)
	}
	for _, body := range []string{ctA, prefixA + "web-web-1", ctAgent, "shop-db-1", ""} {
		for _, action := range []string{"connect", "disconnect"} {
			if status, _ := b.call("POST", "/networks/"+nwB+"/"+action, `{"Container":"`+body+`"}`); status != http.StatusNotFound {
				t.Errorf("%s %q: %d", action, body, status)
			}
		}
	}
	if ch := b.docker.changes(); len(ch) != 0 {
		t.Errorf("changed something: %+v", ch)
	}
}

// Actions go to the full ID, with the allowed parameters only.
func TestForwarded(t *testing.T) {
	name := prefixB + "web-web-1"
	for _, tc := range []struct{ method, target, body, path, query, sent string }{
		{"POST", "/v1.51/containers/" + name + "/stop?t=5&signal=SIGTERM&evil=1&t=6", "", "/containers/" + ctB + "/stop", "signal=SIGTERM&t=5", ""},
		{"POST", "/containers/" + ctB[:12] + "/start?checkpoint=x&detachKeys=a", `{"Binds":["/:/h"]}`, "/containers/" + ctB + "/start", "", ""},
		{"DELETE", "/containers/" + name + "?v=1&force=1&link=1", "", "/containers/" + ctB, "force=1&v=1", ""},
		{"POST", "/containers/" + name + "/rename?name=" + prefixB + "x", "", "/containers/" + ctB + "/rename", "name=" + prefixB + "x", ""},
		{"POST", "/networks/" + prefixB + "web_default/connect", `{"container":"` + name + `","EndpointConfig":{"Aliases":["db"]}}`,
			"/networks/" + nwB + "/connect", "", `"Container":"` + ctB + `"`},
		{"DELETE", "/networks/" + nwB[:10], "", "/networks/" + nwB, "", ""},
		{"DELETE", "/volumes/" + prefixB + "data?force=1", "", "/volumes/" + prefixB + "data", "force=1", ""},
		{"DELETE", "/volumes/" + anonB, "", "/volumes/" + anonB, "", ""},
		{"POST", "/containers/" + name + "/exec", `{"Cmd":["sh"],"Tty":true}`, "/containers/" + ctB + "/exec", "", `"Privileged":false`},
		{"POST", "/exec/" + exB + "/start", `{"Detach":true}`, "/exec/" + exB + "/start", "", `"Detach":true`},
		{"POST", "/exec/" + exB + "/resize?h=1&w=2", "", "/exec/" + exB + "/resize", "h=1&w=2", ""},
		{"PUT", "/containers/" + name + "/archive?path=/x", "TAR", "/containers/" + ctB + "/archive", "path=%2Fx", "TAR"},
	} {
		b := newBench(t)
		status, body := b.call(tc.method, tc.target, tc.body)
		ch := b.docker.changes()
		if status != 200 || len(ch) != 1 {
			t.Errorf("%s %s: %d %s %+v", tc.method, tc.target, status, body, ch)
			continue
		}
		if c := ch[0]; c.method != tc.method || c.path != tc.path || c.query != tc.query || !strings.Contains(c.body, tc.sent) || tc.sent == "" && c.body != "" {
			t.Errorf("%s %s became %+v", tc.method, tc.target, c)
		}
	}
}

func TestRefusedRequests(t *testing.T) {
	b := newBench(t)
	nw := func(s string) string {
		return `{"Name":"` + prefixB + `n","Labels":{"com.docker.compose.project":"` + prefixB + `web"}` + s + `}`
	}
	for _, tc := range []struct{ method, target, body string }{
		{"POST", "/containers/" + ctB + "/rename?name=" + prefixA + "x", ""},
		{"POST", "/containers/" + ctB + "/rename?name=shop", ""},
		{"POST", "/containers/" + ctB + "/rename?name=" + prefixB, ""},
		{"POST", "/containers/" + ctB + "/rename?name=" + prefixB + "x/y", ""},
		{"POST", "/containers/" + ctB + "/exec", `{"Cmd":["sh"],"Privileged":true}`},
		{"POST", "/containers/" + ctB + "/exec", `{"Cmd":["sh"],"privileged":true}`},
		{"POST", "/containers/" + ctB + "/exec", `{"Cmd":["sh"],"Privileged":false,"PRIVILEGED":true}`},
		{"POST", "/containers/" + ctB + "/exec", `{"Cmd":["sh"],"New":1}`},
		{"POST", "/containers/" + ctB + "/exec", `{"Cmd":["sh"]}{"Privileged":true}`},
		{"POST", "/exec/" + exB + "/start", `{"Detach":true,"Privileged":true}`},
		{"POST", "/networks/create", nw(`,"Driver":"host"`)},
		{"POST", "/networks/create", nw(`,"Driver":"macvlan"`)},
		{"POST", "/networks/create", nw(`,"Driver":"ipvlan"`)},
		{"POST", "/networks/create", nw(`,"Driver":"overlay"`)},
		{"POST", "/networks/create", nw(`,"driver":"bridge","DRIVER":"macvlan"`)},
		{"POST", "/networks/create", nw(`,"Options":{"com.docker.network.bridge.name":"docker0"}`)},
		{"POST", "/networks/create", nw(`,"Options":{"com.docker.network.bridge.gateway_mode_ipv4":"nat-unprotected"}`)},
		{"POST", "/networks/create", nw(`,"IPAM":{"Config":[{"Subnet":"10.0.0.0/8"}]}`)},
		{"POST", "/networks/create", nw(`,"IPAM":{"Driver":"x"}`)},
		{"POST", "/networks/create", nw(`,"EnableIPv6":true`)},
		{"POST", "/networks/create", nw(`,"Ingress":true`)},
		{"POST", "/networks/create", nw(`,"ConfigOnly":true`)},
		{"POST", "/networks/create", nw(`,"ConfigFrom":{"Network":"x"}`)},
		{"POST", "/networks/create", nw(`,"Scope":"swarm"`)},
		{"POST", "/networks/create", nw(`,"CheckDuplicate":true`)},
		{"POST", "/networks/create", `{"Name":"` + prefixA + `n","Labels":{"com.docker.compose.project":"` + prefixB + `web"}}`},
		{"POST", "/networks/create", `{"Name":"` + prefixB + `n","Labels":{"com.docker.compose.project":"` + prefixA + `web"}}`},
		{"POST", "/networks/create", `{"Name":"` + prefixB + `n"}`},
		{"POST", "/networks/" + nwB + "/connect", `{"Container":"` + ctB + `","EndpointConfig":{"IPAMConfig":{"IPv4Address":"10.0.0.1"}}}`},
		{"POST", "/networks/" + nwB + "/connect", `{"Container":"` + ctB + `","EndpointConfig":{"DriverOpts":{"com.docker.network.endpoint.sysctls":"x"}}}`},
		{"POST", "/networks/" + nwB + "/connect", `{"Container":"` + ctB + `","EndpointConfig":{"Links":["` + prefixA + `web-web-1:x"]}}`},
		{"POST", "/volumes/create", `{"Name":"` + prefixA + `v"}`},
		{"POST", "/volumes/create", `{"Name":"shop_data"}`},
		{"POST", "/volumes/create", `{}`},
		{"POST", "/volumes/create", `{"Name":"` + prefixB + `v","Driver":"nfs"}`},
		{"POST", "/volumes/create", `{"Name":"` + prefixB + `v","DriverOpts":{"type":"none","o":"bind","device":"/"}}`},
		{"POST", "/volumes/create", `{"Name":"` + prefixB + `v","driveropts":{"type":"nfs","o":"addr=10.0.0.1","device":":/"}}`},
		{"POST", "/volumes/create", `{"Name":"` + prefixB + `v","ClusterVolumeSpec":{}}`},
		{"POST", "/volumes/create", `{"Name":"` + prefixB + `v","Labels":{"IO.con10er.restored-from":"x"}}`},
		{"POST", "/volumes/create", `{"Name":"` + prefixB + `v","Labels":{"com.docker.compose.project":"shop"}}`},
		{"GET", `/containers/json?filters={"before":{"` + ctA + `":true}}`, ""},
		{"GET", `/containers/json?filters={"since":["` + ctA + `"]}`, ""},
		{"GET", `/containers/json?filters=[]`, ""},
		{"GET", `/events?filters={"daemon":["x"]}`, ""},
		{"GET", "/info?a;b", ""},
		{"POST", "/images/create?fromSrc=-&repo=x", "TAR"},
		{"POST", "/images/create?fromImage=alpine&fromSrc=http://x", ""},
		{"POST", "/images/create?fromImage=localhost:5000/x&tag=1", ""},
		{"POST", "/images/create?fromImage=127.0.0.1:5000/x&tag=1", ""},
		{"POST", "/images/create?fromImage=169.254.169.254/x&tag=1", ""},
		{"POST", "/images/create?fromImage=[::1]:5000/x&tag=1", ""},
		{"POST", "/images/create?fromImage=2130706433:80/x&tag=1", ""},
		{"POST", "/images/create?fromImage=0x7f.1:80/x&tag=1", ""},
		{"POST", "/images/create?fromImage=registry:5000/x&tag=1", ""},
		{"POST", "/images/create?fromImage=db.internal/x&tag=1", ""},
		{"POST", "/images/create?fromImage=alpine&tag=3&platform=windows/amd64", ""},
		{"POST", "/images/create?fromImage=ALPINE&tag=3", ""},
		{"GET", "/distribution/localhost:5000/x/json", ""},
	} {
		if status, body := b.call(tc.method, tc.target, tc.body); status != http.StatusForbidden {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.target, tc.body, status, body)
		}
	}
	if ch := b.docker.changes(); len(ch) != 0 {
		t.Errorf("changed something: %+v", ch)
	}
}

func TestPolicy(t *testing.T) {
	b := newBench(t)
	for _, prefix := range []string{"", "-", "c", "cbbbbbbbbbb", "CBBBBBBBBBB-", "cbb-bbbbbbb-", "c.........-"} {
		b.pol = Policy{Prefix: prefix}
		if status, _ := b.call("GET", "/containers/json", ""); status != http.StatusServiceUnavailable {
			t.Errorf("prefix %q: %d", prefix, status)
		}
	}
	p := New(func(context.Context) (Policy, error) { return Policy{Prefix: prefixB}, errors.New("db host-secret") }, b.images, b.docker.dial, nil)
	b2 := &bench{t: t, docker: b.docker, proxy: p}
	if status, body := b2.call("GET", "/containers/json", ""); status != http.StatusServiceUnavailable || strings.Contains(body, "secret") {
		t.Errorf("policy error: %d %s", status, body)
	}
	if len(b.docker.requests) != 0 {
		t.Errorf("reached Docker: %+v", b.docker.requests)
	}

	b.pol = Policy{Prefix: prefixB, ReadOnly: true}
	for r := range routes {
		method, path, _ := strings.Cut(r, " ")
		if method == "GET" || method == "HEAD" {
			continue
		}
		target := strings.NewReplacer("{ref}", ctB).Replace(path)
		if status, _ := b.call(method, target, "{}"); status != http.StatusForbidden {
			t.Errorf("read only: %s: %d", r, status)
		}
	}
	if status, _ := b.call("GET", "/containers/"+ctB+"/logs", ""); status != http.StatusOK {
		t.Errorf("read only logs: %d", status)
	}
}

func TestAnswersAreFiltered(t *testing.T) {
	b := newBench(t)
	for _, target := range []string{"/info", "/version", "/_ping", "/containers/json?all=1", "/containers/" + ctB + "/json", "/networks", "/networks/" + nwB,
		"/volumes", "/volumes/" + prefixB + "data", "/images/json", "/images/alpine:3.22/json", "/system/df", "/events", "/exec/" + exB + "/json"} {
		status, body := b.call("GET", target, "")
		if status != http.StatusOK {
			t.Errorf("%s: %d %s", target, status, body)
		}
		for _, secret := range []string{"host-secret", prefixA, "private", "shop", "agent", "4242", ctA, ctHelperB, "999", "1099511627776"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s shows %q: %s", target, secret, body)
			}
		}
	}
	if _, body := b.call("GET", "/containers/json", ""); strings.Count(body, `"Id"`) != 1 || !strings.Contains(body, ctB) {
		t.Errorf("containers: %s", body)
	}
	if _, body := b.call("GET", "/system/df", ""); !strings.Contains(body, `"TotalSize":7`) {
		t.Errorf("df: %s", body)
	}
	if _, body := b.call("GET", "/events", ""); strings.Count(body, "\n") != 3 {
		t.Errorf("events: %s", body)
	}
	if _, body := b.call("GET", "/images/json", ""); !strings.Contains(body, "alpine@sha256") {
		t.Errorf("images: %s", body)
	}
}

func TestDockerErrorsHideHostPaths(t *testing.T) {
	res := &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader(`{"message":"mount /var/lib/docker/volumes/x/_data: no; exec /etc/app: missing"}`))}
	if msg := dockerError(res).Error(); msg != "mount … no; exec /etc/app: missing" {
		t.Error(msg)
	}
}

func TestPull(t *testing.T) {
	digest := `{"status":"Pulling from a/private","id":"1"}` + "\n" + `{"status":"Digest: sha256:DIGEST"}` + "\n" + `{"status":"Status: Image is up to date"}` + "\n"
	for name, tc := range map[string]struct {
		progress string
		allowed  bool
	}{
		"ok":                 {strings.Replace(digest, "DIGEST", hexID("8"), 1), true},
		"denied":             {`{"errorDetail":{"message":"denied"},"error":"denied"}`, false},
		"error after digest": {strings.Replace(digest, "DIGEST", hexID("8"), 1) + `{"errorDetail":{"message":"x"}}`, false},
		"other digest":       {strings.Replace(digest, "DIGEST", hexID("9"), 1), false},
		"no digest":          {`{"status":"Status: Image is up to date"}`, false},
		"digest of a layer":  {`{"status":"Digest: sha256:` + hexID("8") + `","id":"x"}`, false},
		"empty":              {"", false},
		"garbage":            {strings.Replace(digest, "DIGEST", hexID("8"), 1) + "garbage", false},
	} {
		b := newBench(t)
		b.docker.pull = tc.progress
		if status, _ := b.call("GET", "/images/"+refPrivate+"/json", ""); status != http.StatusNotFound {
			t.Errorf("%s: visible before the pull: %d", name, status)
		}
		if status, body := b.call("POST", "/images/create?fromImage=ghcr.io/a/private&tag=1&repo=x&message=y", ""); status != 200 {
			t.Errorf("%s: %d %s", name, status, body)
		}
		if q := b.docker.changes()[0].query; q != "fromImage=ghcr.io%2Fa%2Fprivate&tag=1" {
			t.Errorf("%s: query %s", name, q)
		}
		status, _ := b.call("GET", "/images/"+refPrivate+"/json", "")
		if (status == 200) != tc.allowed || b.images.refs[refPrivate] != tc.allowed || b.images.refs[imgPrivateA] != tc.allowed {
			t.Errorf("%s: %d, recorded %v", name, status, b.images.refs)
		}
	}
	// All tags of a repository are never pulled.
	b := newBench(t)
	b.call("POST", "/images/create?fromImage=alpine", "")
	if q := b.docker.changes()[0].query; q != "fromImage=docker.io%2Flibrary%2Falpine&tag=latest" {
		t.Error(q)
	}
}

// Somebody else pulled a newer image under a name this customer knows.
func TestImageNameMovedOn(t *testing.T) {
	b := newBench(t)
	b.images.refs[refPrivate] = true // an older image, the ID is unknown
	if status, _ := b.call("GET", "/images/"+refPrivate+"/json", ""); status != http.StatusNotFound {
		t.Errorf("inspect: %d", status)
	}
	if status, _ := b.call("POST", "/containers/create?name="+prefixB+"x", createBody(func(m obj) { m["Image"] = refPrivate })); status != http.StatusNotFound {
		t.Errorf("create: %d", status)
	}
	if len(b.docker.changes()) != 0 {
		t.Error("created")
	}
	// The same between the check and the creation.
	b.docker.createdImage = imgPrivateA
	if status, _ := b.call("POST", "/containers/create?name="+prefixB+"x", createBody(nil)); status != http.StatusConflict {
		t.Errorf("race: %d", status)
	}
	if ch := b.docker.changes(); len(ch) != 2 || ch[1].method != "DELETE" {
		t.Errorf("race: %+v", ch)
	}
}

// What follows a request on the same connection is a request of its own and
// checked like any other.
func TestSmuggling(t *testing.T) {
	evil := "POST /containers/" + ctA + "/stop HTTP/1.1\r\nHost: x\r\nContent-Length: 0\r\n\r\n"
	for name, raw := range map[string]string{
		"body of GET":  "GET /containers/" + ctB + "/json HTTP/1.1\r\nHost: x\r\nContent-Length: " + itoa(len(evil)) + "\r\n\r\n" + evil,
		"pipelined":    "GET /_ping HTTP/1.1\r\nHost: x\r\n\r\n" + evil,
		"te and cl":    "POST /containers/" + ctB + "/start HTTP/1.1\r\nHost: x\r\nContent-Length: 5\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n" + evil,
		"two lengths":  "POST /containers/" + ctB + "/start HTTP/1.1\r\nHost: x\r\nContent-Length: 0\r\nContent-Length: " + itoa(len(evil)) + "\r\n\r\n" + evil,
		"te variant":   "POST /containers/" + ctB + "/start HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: xchunked\r\n\r\n" + evil,
		"upgrade":      "POST /containers/" + ctB + "/attach HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n" + evil,
		"absolute":     "GET http://docker/containers/" + ctA + "/json HTTP/1.1\r\nHost: x\r\n\r\n",
		"line in path": "GET /containers/" + ctB + "\r\n/json HTTP/1.1\r\nHost: x\r\n\r\n",
	} {
		b := newBench(t)
		c, err := b.proxy.Dial(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		go func() { _, _ = io.WriteString(c, raw+"GET /_ping HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n") }()
		_, _ = io.Copy(io.Discard, c)
		_ = c.Close()
		for _, r := range b.docker.changes() {
			if strings.Contains(r.path, ctA) {
				t.Errorf("%s reached Docker: %+v", name, r)
			}
		}
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestHugeBody(t *testing.T) {
	b := newBench(t)
	if status, _ := b.call("POST", "/containers/create?name="+prefixB+"x", `{"Image":"`+strings.Repeat("a", maxBody)+`"}`); status != http.StatusRequestEntityTooLarge {
		t.Error(status)
	}
	if status, _ := b.call("POST", "/containers/create?name="+prefixB+"x", strings.Repeat(`{"Labels":`, 100000)); status != http.StatusForbidden {
		t.Error(status)
	}
}

// Closing the input of a session does not end its output.
func TestPipeHalfClose(t *testing.T) {
	a, b := newPipe()
	go func() {
		in, _ := io.ReadAll(b)
		_, _ = b.Write(append(in, "-answer"...))
		_ = b.Close()
	}()
	_, _ = io.WriteString(a, "question")
	_ = a.CloseWrite()
	if out, err := io.ReadAll(a); err != nil || string(out) != "question-answer" {
		t.Errorf("%q %v", out, err)
	}
	select {
	case <-a.peer:
	case <-time.After(time.Second):
		t.Error("closing was not noticed")
	}
}

// A connection that a client left without a word is closed towards Docker.
func TestAttachClientGone(t *testing.T) {
	b := newBench(t)
	up, docker := newPipe()
	first := true
	dial := b.docker.dial
	b.proxy = New(func(context.Context) (Policy, error) { return b.pol, nil }, b.images, nil, nil)
	b.proxy.transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }
	b.proxy.dial = func(context.Context) (net.Conn, error) {
		if !first {
			return nil, errors.New("second connection")
		}
		first = false
		return up, nil
	}
	c, err := b.proxy.Dial(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(c, "POST /containers/"+ctB+"/attach?stream=1&stdin=1 HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
	br := bufio.NewReader(docker)
	req, err := http.ReadRequest(br)
	if err != nil || req.URL.Path != "/containers/"+ctB+"/attach" {
		t.Fatalf("%+v %v", req, err)
	}
	_, _ = io.WriteString(docker, "HTTP/1.1 101 UPGRADED\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\nhello")
	cr := bufio.NewReader(c)
	res, err := http.ReadResponse(cr, nil)
	if err != nil || res.StatusCode != 101 {
		t.Fatalf("%+v %v", res, err)
	}
	_ = res.Body.Close()
	hello := make([]byte, 5)
	if _, err := io.ReadFull(cr, hello); err != nil || string(hello) != "hello" {
		t.Fatalf("%q %v", hello, err)
	}
	_ = c.Close()
	select {
	case <-docker.peer:
	case <-time.After(5 * time.Second):
		t.Error("the connection to Docker stays open")
	}
}

// Parallel requests do not get past the limit.
func TestMaxContainers(t *testing.T) {
	b := newBench(t)
	b.pol.MaxContainers = 3 // one exists
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := []int{}
	for i := range 8 {
		wg.Go(func() {
			status, _ := b.call("POST", "/containers/create?name="+prefixB+"n"+itoa(i), createBody(nil))
			mu.Lock()
			codes = append(codes, status)
			mu.Unlock()
		})
	}
	wg.Wait()
	slices.Sort(codes)
	if n := slices.Index(codes, 403); n != 2 {
		t.Errorf("created %d: %v", n, codes)
	}
	// While compose replaces a container, both exist.
	replace := "/containers/create?name=" + ctB[:12] + "_" + prefixB
	for i, want := range []int{201, 201, 201, 403} {
		if status, body := b.call("POST", replace+itoa(i), createBody(nil)); status != want {
			t.Errorf("replacement %d: %d %s", i, status, body)
		}
	}
}

// A pull whose reader went away after the image was there still counts.
func TestPullAborted(t *testing.T) {
	b := newBench(t)
	b.docker.pull = `{"status":"Digest: sha256:` + hexID("8") + `"}` + "\n" + `{"status":"Status: Downloaded"}` + "\n"
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("POST", "/images/create?fromImage=ghcr.io/a/private&tag=1", nil).WithContext(ctx)
	b.proxy.ServeHTTP(goneWriter{httptest.NewRecorder(), cancel}, req)
	if !b.images.refs[refPrivate] || !b.images.refs[imgPrivateA] {
		t.Errorf("recorded %v", b.images.refs)
	}
}

type goneWriter struct {
	http.ResponseWriter
	cancel func()
}

func (w goneWriter) Write([]byte) (int, error) { w.cancel(); return 0, errors.New("gone") }

func TestKeepVolumes(t *testing.T) {
	b := newBench(t)
	b.pol.KeepVolumes = true
	b.call("DELETE", "/containers/"+ctB+"?v=1&force=1", "")
	if ch := b.docker.changes(); len(ch) != 1 || ch[0].query != "force=1" {
		t.Errorf("%+v", ch)
	}
}
