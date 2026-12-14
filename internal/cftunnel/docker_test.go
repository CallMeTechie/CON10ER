package cftunnel

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/moby/moby/client"
)

// fakeDocker keeps containers and networks in memory and answers the parts
// of the Docker Engine API the tunnel uses.
type fakeDocker struct {
	mu         sync.Mutex
	containers map[string]map[string]any // name → inspect JSON
	created    []map[string]any          // create bodies
	networks   map[string]map[string]any // name → create body
	removed    []string
	started    int
	logs       string
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Api-Version", "1.47")
	p := r.URL.Path
	if i := strings.Index(p[1:], "/"); strings.HasPrefix(p, "/v1.") && i > 0 {
		p = p[i+1:]
	}
	writeJSON := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	notFound := func() { writeJSON(http.StatusNotFound, map[string]string{"message": "No such object"}) }
	parts := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case p == "/_ping":
		_, _ = w.Write([]byte("OK"))
	case p == "/containers/create" && r.Method == http.MethodPost:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		name := r.URL.Query().Get("name")
		f.created = append(f.created, body)
		f.containers[name] = map[string]any{"Id": "id-" + name, "Name": "/" + name, "RestartCount": 0,
			"State":  map[string]any{"Status": "created", "StartedAt": "0001-01-01T00:00:00Z"},
			"Config": map[string]any{"Image": body["Image"], "Labels": body["Labels"]}}
		writeJSON(http.StatusCreated, map[string]any{"Id": "id-" + name})
	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "json":
		if c, ok := f.containers[parts[1]]; ok {
			writeJSON(200, c)
			return
		}
		notFound()
	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "start":
		name := strings.TrimPrefix(parts[1], "id-")
		c, ok := f.containers[name]
		if !ok {
			notFound()
			return
		}
		c["State"] = map[string]any{"Status": "running", "StartedAt": "2026-12-14T10:00:00Z"}
		f.started++
		w.WriteHeader(http.StatusNoContent)
	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "logs":
		w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
		var buf bytes.Buffer
		hdr := make([]byte, 8)
		hdr[0] = 2                                               // stderr
		binary.BigEndian.PutUint32(hdr[4:], uint32(len(f.logs))) //nolint:gosec // test data
		buf.Write(hdr)
		buf.WriteString(f.logs)
		_, _ = w.Write(buf.Bytes())
	case len(parts) == 2 && parts[0] == "containers" && r.Method == http.MethodDelete:
		if _, ok := f.containers[parts[1]]; !ok {
			notFound()
			return
		}
		delete(f.containers, parts[1])
		f.removed = append(f.removed, parts[1])
		w.WriteHeader(http.StatusNoContent)
	case p == "/networks/create":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.networks[body["Name"].(string)] = body
		writeJSON(http.StatusCreated, map[string]any{"Id": "net-1"})
	case len(parts) == 2 && parts[0] == "networks" && r.Method == http.MethodGet:
		if n, ok := f.networks[parts[1]]; ok {
			writeJSON(200, map[string]any{"Id": "net-1", "Name": parts[1], "Driver": n["Driver"]})
			return
		}
		notFound()
	case len(parts) == 2 && parts[0] == "networks" && r.Method == http.MethodDelete:
		if _, ok := f.networks[parts[1]]; !ok {
			notFound()
			return
		}
		delete(f.networks, parts[1])
		w.WriteHeader(http.StatusNoContent)
	default:
		notFound()
	}
}

func TestEngine(t *testing.T) {
	f := &fakeDocker{containers: map[string]map[string]any{}, networks: map[string]map[string]any{},
		logs: `{"level":"info","message":"Starting tunnel","time":"2026-12-14T10:00:00Z"}` + "\n" +
			`{"connIndex":0,"ip":"198.41.200.13","level":"info","location":"fra06","message":"Registered tunnel connection","protocol":"quic","time":"2026-12-14T10:00:03Z"}` + "\n"}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := client.New(client.WithHost("tcp://"+strings.TrimPrefix(srv.URL, "http://")), client.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	ctx := context.Background()
	eng := Engine{C: c}

	st, err := eng.Inspect(ctx)
	if err != nil || st.State != "missing" {
		t.Fatalf("inspect empty: %+v %v", st, err)
	}
	if err := eng.EnsureNetwork(ctx, true); err != nil {
		t.Fatal(err)
	}
	if n := f.networks[NetworkName]; n["Driver"] != "overlay" || n["Attachable"] != true {
		t.Fatalf("network %+v", n)
	}
	if err := eng.EnsureNetwork(ctx, true); err != nil || len(f.networks) != 1 {
		t.Fatalf("second ensure: %v", err)
	}

	sp := Spec{Image: DefaultImage, Token: "eyJgeheim", TunnelID: "tid", Version: "0.3.0"}
	st, err = eng.Apply(ctx, sp)
	if err != nil || st.State != "running" || st.Hash != sp.Hash() || f.started != 1 {
		t.Fatalf("apply: %+v %v", st, err)
	}
	body := f.created[0]
	cmd, _ := json.Marshal(body["Cmd"])
	env, _ := json.Marshal(body["Env"])
	if string(cmd) != `["tunnel","--no-autoupdate","--output","json","run"]` || string(env) != `["TUNNEL_TOKEN=eyJgeheim"]` {
		t.Fatalf("cmd %s env %s", cmd, env)
	}
	if strings.Contains(string(cmd), "geheim") {
		t.Fatal("token on the command line")
	}
	hc, _ := json.Marshal(body["HostConfig"])
	for _, want := range []string{`"ReadonlyRootfs":true`, `"CapDrop":["ALL"]`, `"no-new-privileges:true"`, `"unless-stopped"`} {
		if !strings.Contains(string(hc), want) {
			t.Errorf("host config lacks %s: %s", want, hc)
		}
	}
	nc, _ := json.Marshal(body["NetworkingConfig"])
	if !strings.Contains(string(nc), NetworkName) {
		t.Fatalf("networking %s", nc)
	}
	labels, _ := body["Labels"].(map[string]any)
	if labels["io.con10er.role"] != "tunnel" || labels[LabelTunnel] != "tid" {
		t.Fatalf("labels %+v", labels)
	}

	// Same spec: nothing happens. New token: recreated.
	if _, err := eng.Apply(ctx, sp); err != nil || len(f.created) != 1 || f.started != 1 {
		t.Fatalf("idempotent: %v %d", err, len(f.created))
	}
	sp.Token = "eyJneu"
	if _, err := eng.Apply(ctx, sp); err != nil || len(f.created) != 2 || !slices.Contains(f.removed, ContainerName) {
		t.Fatalf("recreate: %v %d %v", err, len(f.created), f.removed)
	}

	logs, err := eng.Logs(ctx, st.ContainerID, st.StartedAt, 500)
	if err != nil {
		t.Fatal(err)
	}
	if rep := ParseLogs(bytes.NewReader(logs)); len(rep.Connections) != 1 || rep.Connections[0].Location != "fra06" {
		t.Fatalf("logs %+v", rep)
	}

	if err := eng.Remove(ctx); err != nil || len(f.containers) != 0 {
		t.Fatalf("remove: %v", err)
	}
	if err := eng.Remove(ctx); err != nil {
		t.Fatalf("remove twice: %v", err)
	}
	if err := eng.RemoveNetwork(ctx); err != nil || len(f.networks) != 0 {
		t.Fatalf("remove network: %v", err)
	}
}
