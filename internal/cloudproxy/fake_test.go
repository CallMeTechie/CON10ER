package cloudproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const (
	prefixA = "caaaaaaaaaa-"
	prefixB = "cbbbbbbbbbb-"
)

func hexID(s string) string { return strings.Repeat(s, 64)[:64] }

// Objects of the fake Docker: customer A, customer B and the operator.
var (
	ctA, ctB, ctHost, ctAgent = hexID("a1"), hexID("b1"), hexID("d1"), hexID("d2")
	ctHelperB                 = hexID("b2")
	nwA, nwB, nwHost          = hexID("a3"), hexID("b3"), hexID("d3")
	exA, exB                  = hexID("a4"), hexID("b4")
	anonA, anonB, anonHost    = hexID("a5"), hexID("b5"), hexID("d5")
	imgPublic, imgPrivateA    = "sha256:" + hexID("e1"), "sha256:" + hexID("a6")
	imgLabels                 = "sha256:" + hexID("e2")
)

const (
	refPublic  = "docker.io/library/alpine:3.22"
	refPrivate = "ghcr.io/a/private:1"
	refLabels  = "ghcr.io/b/labels:1"
)

type fakeContainer struct {
	id, name string
	labels   map[string]string
	volumes  []string
	stopTime *int // StopTimeout
}

func composeLabels(project string) map[string]string {
	return map[string]string{projectLabel: project, "com.docker.compose.service": "web"}
}

// seen is a request that reached the fake Docker.
type seen struct{ method, path, query, body string }

type fakeDocker struct {
	mu         sync.Mutex
	containers []fakeContainer
	requests   []seen
	created    int
	// pull is the progress a pull answers with, createdImage the image a new
	// container gets.
	pull, createdImage string
	addr               string
}

func newFake(t testing.TB) *fakeDocker {
	f := &fakeDocker{createdImage: imgPublic, containers: []fakeContainer{
		{ctA, prefixA + "web-web-1", composeLabels(prefixA + "web"), []string{prefixA + "data", anonA}, nil},
		{ctB, prefixB + "web-web-1", composeLabels(prefixB + "web"), []string{prefixB + "data", anonB}, nil},
		{ctHelperB, prefixB + "con10er-1", map[string]string{OwnerLabel: prefixB, "io.con10er.helper": "backup"}, nil, nil},
		{ctHost, "shop-db-1", composeLabels("shop"), []string{anonHost}, nil},
		{ctAgent, "con10er-agent", map[string]string{roleLabel: "agent"}, nil, nil},
	}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	f.addr = srv.Listener.Addr().String()
	return f
}

func (f *fakeDocker) dial(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", f.addr)
}

// changes are the requests that were more than looking something up.
func (f *fakeDocker) changes() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []seen
	for _, r := range f.requests {
		if r.method != http.MethodGet {
			out = append(out, r)
		}
	}
	return out
}

func (f *fakeDocker) find(ref string) *fakeContainer {
	for i, c := range f.containers {
		if c.name == ref || strings.HasPrefix(c.id, ref) {
			return &f.containers[i]
		}
	}
	return nil
}

type obj = map[string]any

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	if rest, ok := strings.CutPrefix(path, "/v1.51"); ok {
		path = rest
	}
	f.requests = append(f.requests, seen{r.Method, path, r.URL.RawQuery, string(body)})
	seg := strings.Split(strings.Trim(path, "/"), "/")
	answer := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Server", "Docker/29 (host-secret)")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	missing := func() { answer(404, obj{"message": "no such object"}) }
	switch {
	case path == "/info":
		answer(200, obj{"Name": "host-secret", "NCPU": 64, "MemTotal": 1 << 40, "OSType": "linux", "Architecture": "x86_64",
			"DockerRootDir": "/host-secret", "Containers": 99, "SecurityOptions": []string{"name=host-secret"}, "KernelVersion": "host-secret"})
	case path == "/version":
		answer(200, obj{"Version": "29.0.0", "ApiVersion": "1.51", "Os": "linux", "Arch": "amd64", "KernelVersion": "host-secret",
			"Components": []obj{{"Name": "Engine", "Version": "29", "Details": obj{"x": "host-secret"}}}})
	case path == "/_ping":
		w.Header().Set("Api-Version", "1.51")
		_, _ = w.Write([]byte("OK"))
	case path == "/containers/json":
		list := []obj{}
		var flt map[string]map[string]bool
		_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &flt)
		for _, c := range f.containers {
			match := true
			for v := range flt["volume"] {
				match = match && contains(c.volumes, v)
			}
			for l := range flt["label"] {
				k, v, _ := strings.Cut(l, "=")
				match = match && c.labels[k] == v
			}
			if match {
				list = append(list, obj{"Id": c.id, "Names": []string{"/" + c.name}, "Labels": c.labels, "SizeRw": 5,
					"Mounts": []obj{{"Type": "volume", "Name": "x", "Source": "/host-secret/x"}}})
			}
		}
		answer(200, list)
	case path == "/containers/create":
		f.created++
		id := fmt.Sprintf("%064x", f.created)
		var in struct{ Labels map[string]string }
		_ = json.Unmarshal(body, &in)
		f.containers = append(f.containers, fakeContainer{id, r.URL.Query().Get("name"), in.Labels, nil, nil})
		answer(201, obj{"Id": id, "Warnings": []string{}})
	case seg[0] == "containers" && len(seg) == 3 && seg[2] == "json":
		c := f.find(seg[1])
		if c == nil {
			missing()
			return
		}
		img := imgPublic
		if f.created > 0 {
			img = f.createdImage
		}
		answer(200, obj{"Id": c.id, "Name": "/" + c.name, "Image": img, "Config": obj{"Labels": c.labels, "StopTimeout": c.stopTime}, "LogPath": "/host-secret/log",
			"State": obj{"Pid": 4242}, "ResolvConfPath": "/host-secret/r", "HostConfig": obj{"Runtime": "host-secret"},
			"Mounts": []obj{{"Type": "volume", "Name": "x", "Source": "/host-secret/x"}}, "Driver": "host-secret"})
	case seg[0] == "exec" && len(seg) == 3 && seg[2] == "json":
		owner := map[string]string{exA: ctA, exB: ctB}[seg[1]]
		if owner == "" {
			missing()
			return
		}
		answer(200, obj{"ID": seg[1], "ContainerID": owner, "Pid": 4242})
	case path == "/networks" || seg[0] == "networks" && len(seg) == 2 && r.Method == http.MethodGet:
		list := []obj{}
		for id, name := range map[string]string{nwA: prefixA + "web_default", nwB: prefixB + "web_default", nwHost: "bridge"} {
			n := obj{"Id": id, "Name": name, "Driver": "bridge", "Labels": composeLabels(strings.TrimSuffix(name, "_default")), "Containers": obj{ctAgent: obj{"Name": "con10er-agent"}, ctB: obj{"Name": prefixB + "web-web-1"}}}
			if len(seg) == 2 && (seg[1] == name || strings.HasPrefix(id, seg[1])) {
				answer(200, n)
				return
			}
			list = append(list, n)
		}
		if len(seg) == 2 {
			missing()
			return
		}
		answer(200, list)
	case path == "/volumes" && r.Method == http.MethodGet:
		list := []obj{}
		for _, n := range []string{prefixA + "data", prefixB + "data", anonA, "shop_data"} {
			list = append(list, obj{"Name": n, "Mountpoint": "/host-secret/" + n})
		}
		answer(200, obj{"Volumes": list})
	case seg[0] == "volumes" && len(seg) == 2 && r.Method == http.MethodGet:
		answer(200, obj{"Name": seg[1], "Mountpoint": "/host-secret/x"})
	case path == "/volumes/create":
		answer(201, obj{"Name": "x", "Mountpoint": "/host-secret/x"})
	case path == "/images/json":
		answer(200, []obj{
			{"Id": imgPublic, "RepoTags": []string{"alpine:3.22", refPrivate}, "RepoDigests": []string{"alpine@sha256:" + hexID("7"), "ghcr.io/a/private@sha256:" + hexID("7")}},
			{"Id": imgPrivateA, "RepoTags": []string{refPrivate}},
		})
	case path == "/images/create":
		_, _ = w.Write([]byte(f.pull))
	case seg[0] == "images" && r.Method == http.MethodGet:
		ref := strings.TrimSuffix(strings.TrimPrefix(path, "/images/"), "/json")
		img := map[string]obj{
			refPublic:  {"Id": imgPublic, "RepoTags": []string{"alpine:3.22"}, "RepoDigests": []string{"alpine@sha256:" + hexID("7")}},
			refPrivate: {"Id": imgPrivateA, "RepoTags": []string{refPrivate}, "RepoDigests": []string{"ghcr.io/a/private@sha256:" + hexID("8")}},
			refLabels:  {"Id": imgLabels, "Config": obj{"Labels": obj{"io.con10er.role": "server"}}},
		}
		for _, i := range img {
			if id := i["Id"].(string); ref == id || strings.HasPrefix(strings.TrimPrefix(id, "sha256:"), strings.TrimPrefix(ref, "sha256:")) {
				answer(200, i)
				return
			}
		}
		if i := img[ref]; i != nil {
			answer(200, i)
			return
		}
		missing()
	case path == "/system/df":
		answer(200, obj{"VolumeUsage": obj{"TotalSize": 999, "TotalCount": 9, "Items": []obj{
			{"Name": prefixA + "data", "UsageData": obj{"Size": 100}, "Mountpoint": "/host-secret"},
			{"Name": prefixB + "data", "UsageData": obj{"Size": 7}, "Mountpoint": "/host-secret"},
		}}, "LayersSize": 999, "BuildCache": []obj{{"ID": "host-secret"}}})
	case path == "/events":
		enc := json.NewEncoder(w)
		for _, c := range f.containers {
			attr := obj{"name": c.name}
			for k, v := range c.labels {
				attr[k] = v
			}
			_ = enc.Encode(obj{"Type": "container", "Action": "start", "Actor": obj{"ID": c.id, "Attributes": attr}})
		}
		for _, n := range []string{prefixA, prefixB, ""} {
			_ = enc.Encode(obj{"Type": "network", "Action": "create", "Actor": obj{"ID": "n", "Attributes": obj{"name": n + "net"}}})
			_ = enc.Encode(obj{"Type": "volume", "Action": "create", "Actor": obj{"ID": n + "vol"}})
		}
		_ = enc.Encode(obj{"Type": "image", "Action": "pull", "Actor": obj{"ID": refPrivate}})
		_ = enc.Encode(obj{"Type": "daemon", "Action": "reload", "Actor": obj{"ID": "host-secret"}})
	default:
		answer(200, obj{})
	}
}

// memImages is an Images in memory.
type memImages struct {
	mu   sync.Mutex
	refs map[string]bool
}

func (m *memImages) Allowed(_ context.Context, ref string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refs[ref], nil
}

func (m *memImages) Pulled(_ context.Context, ref, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refs == nil {
		m.refs = map[string]bool{}
	}
	m.refs[ref], m.refs[id] = true, true
	return nil
}

// bench is customer B in front of the fake Docker.
type bench struct {
	t      testing.TB
	docker *fakeDocker
	images *memImages
	pol    Policy
	proxy  *Proxy
}

func newBench(t testing.TB) *bench {
	b := &bench{t: t, docker: newFake(t), images: &memImages{refs: map[string]bool{
		refPublic: true, imgPublic: true, refLabels: true, imgLabels: true}}, pol: Policy{TenantID: "b", Prefix: prefixB}}
	b.proxy = New(func(context.Context) (Policy, error) { return b.pol, nil }, b.images, b.docker.dial, nil)
	return b
}

// call sends a request; target is used as it is.
func (b *bench) call(method, target, body string) (int, string) {
	b.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	rec := httptest.NewRecorder()
	b.proxy.ServeHTTP(rec, req)
	if s := rec.Header().Get("Server"); s != "" {
		b.t.Errorf("header of the host passed on: %s", s)
	}
	return rec.Code, rec.Body.String()
}
