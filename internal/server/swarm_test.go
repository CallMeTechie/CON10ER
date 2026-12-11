package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
	sw "github.com/callmetechie/con10er/internal/swarm"
)

type swCLI = sw.CLI

// fakeSwarm answers the swarm part of the Docker API of a manager with three
// nodes and one service, and records the changes it receives.
type fakeSwarm struct {
	mu       sync.Mutex
	manager  bool
	replicas int
	drained  string
	updates  []map[string]any
	secret   string
}

func (f *fakeSwarm) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Api-Version", "1.47")
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		if i := strings.Index(p[1:], "/"); strings.HasPrefix(p, "/v1.") && i > 0 {
			p = p[i+1:]
		}
		enc := json.NewEncoder(w)
		node := func(id, host, role, avail string) map[string]any {
			n := map[string]any{"ID": id, "Version": map[string]any{"Index": 7},
				"Spec":        map[string]any{"Role": role, "Availability": avail},
				"Description": map[string]any{"Hostname": host, "Resources": map[string]any{"NanoCPUs": 4e9, "MemoryBytes": 8 << 30}},
				"Status":      map[string]any{"State": "ready", "Addr": "10.0.1.10"}}
			if role == "manager" {
				n["ManagerStatus"] = map[string]any{"Leader": true, "Reachability": "reachable"}
			}
			return n
		}
		service := func() map[string]any {
			return map[string]any{"ID": "svc1", "Version": map[string]any{"Index": 12},
				"Spec": map[string]any{"Name": "web_api", "Labels": map[string]string{"com.docker.stack.namespace": "web"},
					"TaskTemplate": map[string]any{"ContainerSpec": map[string]any{"Image": "ghcr.io/acme/web-api:3.2.1@sha256:aa", "Env": []string{"TOKEN=secret"}}},
					"Mode":         map[string]any{"Replicated": map[string]any{"Replicas": f.replicas}},
					"UpdateConfig": map[string]any{"Parallelism": 1, "Delay": 10e9, "FailureAction": "rollback"}},
				"PreviousSpec":  map[string]any{"Name": "web_api", "TaskTemplate": map[string]any{"ContainerSpec": map[string]any{"Image": "ghcr.io/acme/web-api:3.2.0"}}},
				"ServiceStatus": map[string]any{"RunningTasks": f.replicas, "DesiredTasks": f.replicas}}
		}
		switch {
		case p == "/_ping":
			_, _ = w.Write([]byte("OK"))
		case p == "/version":
			_ = enc.Encode(map[string]any{"Version": "27.4.1", "ApiVersion": "1.47", "Os": "linux", "Arch": "amd64",
				"Platform": map[string]string{"Name": "Docker Engine - Community"}, "Components": []map[string]string{{"Name": "Engine", "Version": "27.4.1"}}})
		case p == "/info":
			sw := map[string]any{"LocalNodeState": "inactive"}
			if f.manager {
				sw = map[string]any{"NodeID": "n1", "LocalNodeState": "active", "ControlAvailable": true, "Nodes": 3, "Managers": 1,
					"Cluster": map[string]any{"ID": "cluster1"}}
			}
			_ = enc.Encode(map[string]any{"Name": "fsn-mgr-1", "ServerVersion": "27.4.1", "Swarm": sw})
		case p == "/nodes" && r.Method == http.MethodGet:
			drain := "active"
			if f.drained == "n3" {
				drain = "drain"
			}
			_ = enc.Encode([]any{node("n1", "fsn-mgr-1", "manager", "active"), node("n2", "fsn-wrk-1", "worker", "active"), node("n3", "fsn-wrk-2", "worker", drain)})
		case p == "/nodes/n3" && r.Method == http.MethodGet:
			avail := "active"
			if f.drained == "n3" {
				avail = "drain"
			}
			_ = enc.Encode(node("n3", "fsn-wrk-2", "worker", avail))
		case p == "/nodes/n3/update" && r.Method == http.MethodPost:
			var spec map[string]any
			_ = json.NewDecoder(r.Body).Decode(&spec)
			if spec["Availability"] == "drain" && r.URL.Query().Get("version") == "7" {
				f.drained = "n3"
			}
		case p == "/services" && r.Method == http.MethodGet:
			_ = enc.Encode([]any{service()})
		case (p == "/services/svc1" || p == "/services/web_api") && r.Method == http.MethodGet:
			_ = enc.Encode(service())
		case p == "/services/svc1/update" && r.Method == http.MethodPost:
			var spec map[string]any
			_ = json.NewDecoder(r.Body).Decode(&spec)
			spec["_rollback"] = r.URL.Query().Get("rollback")
			spec["_version"] = r.URL.Query().Get("version")
			f.updates = append(f.updates, spec)
			if mode, ok := spec["Mode"].(map[string]any); ok {
				if rep, ok := mode["Replicated"].(map[string]any); ok {
					f.replicas = int(rep["Replicas"].(float64))
				}
			}
			_ = enc.Encode(map[string]any{})
		case p == "/tasks":
			_ = enc.Encode([]any{
				map[string]any{"ID": "t1", "ServiceID": "svc1", "Slot": 1, "NodeID": "n1", "DesiredState": "running",
					"Status": map[string]any{"State": "running", "Timestamp": time.Now().Add(-2 * time.Minute)},
					"Spec":   map[string]any{"ContainerSpec": map[string]any{"Image": "ghcr.io/acme/web-api:3.2.1@sha256:aa"}}},
			})
		case p == "/networks":
			_ = enc.Encode([]any{})
		case p == "/secrets/create":
			var spec map[string]any
			_ = json.NewDecoder(r.Body).Decode(&spec)
			f.secret, _ = spec["Data"].(string)
			w.WriteHeader(http.StatusCreated)
			_ = enc.Encode(map[string]any{"ID": "sec1"})
		case p == "/secrets/sec1":
			_ = enc.Encode(map[string]any{"ID": "sec1", "Spec": map[string]any{"Name": "db_password"}})
		default:
			http.NotFound(w, r)
		}
	})
}

func swarmSocket(t *testing.T, f *fakeSwarm) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "c10swarm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "docker.sock")
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: f.handler(), ReadHeaderTimeout: time.Second}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() { _ = hs.Close() })
	return sock
}

func TestSwarmEnvironment(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	f := &fakeSwarm{replicas: 3}
	sock := swarmSocket(t, f)
	conn, rt := api.CreateEnvironmentRequestConnectionSocket, api.CreateEnvironmentRequestRuntimeSwarm

	// A Docker host that is not a manager cannot become a Swarm environment.
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "swarm-fsn", Connection: &conn, Socket: &sock, Runtime: &rt}, nil); code != 422 {
		t.Fatalf("not a manager: %d", code)
	}
	f.mu.Lock()
	f.manager = true
	f.mu.Unlock()
	var res api.EnvironmentConnectionTestResult
	if admin.do("POST", "/environment-connection-tests", api.EnvironmentConnectionTest{Connection: "socket", Socket: &sock}, &res); !res.Ok ||
		res.SwarmManager == nil || !*res.SwarmManager || *res.SwarmNodes != 3 {
		t.Fatalf("probe: %+v", res)
	}
	var env api.Environment
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "swarm-fsn", Connection: &conn, Socket: &sock, Runtime: &rt}, &env); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if *env.Runtime != api.EnvironmentRuntimeSwarm || !slices.Contains(*env.Features, api.EnvironmentFeatureSwarm) ||
		slices.Contains(*env.Features, api.EnvironmentFeatureStacks) || env.Swarm == nil || env.Swarm.Nodes != 3 {
		t.Fatalf("env: %+v", env)
	}
	base := "/environments/" + env.Id + "/swarm"

	var nodes []api.SwarmNode
	if code := admin.do("GET", base+"/nodes", nil, &nodes); code != 200 || len(nodes) != 3 || nodes[0].Name != "fsn-mgr-1" ||
		!nodes[0].Leader || !nodes[0].Self || nodes[0].Tasks != 1 || nodes[0].Cpus != 4 {
		t.Fatalf("nodes: %d %+v", code, nodes)
	}
	var node api.SwarmNode
	if code := admin.do("PATCH", base+"/nodes/n3", map[string]string{"availability": "drain"}, &node); code != 200 || node.Availability != "drain" {
		t.Fatalf("drain: %d %+v", code, node)
	}

	var services []api.SwarmService
	if code := admin.do("GET", base+"/services", nil, &services); code != 200 || len(services) != 1 {
		t.Fatalf("services: %d %+v", code, services)
	}
	s := services[0]
	if s.Image != "ghcr.io/acme/web-api:3.2.1" || *s.Stack != "web" || s.Running != 3 || s.Update.State != api.SwarmUpdateStateCurrent {
		t.Fatalf("service: %+v", s)
	}
	var d api.SwarmServiceDetail
	if code := admin.do("GET", base+"/services/web_api", nil, &d); code != 200 || *d.PreviousImage != "ghcr.io/acme/web-api:3.2.0" ||
		len(d.Tasks) != 1 || d.Tasks[0].Name != "web_api.1" || *d.Tasks[0].NodeName != "fsn-mgr-1" || d.UpdateConfig.DelaySeconds != 10 ||
		d.UpdateConfig.FailureAction != "rollback" || (*d.EnvNames)[0] != "TOKEN" {
		t.Fatalf("detail: %d %+v", code, d)
	}
	if code := admin.do("POST", base+"/services/svc1/actions", api.SwarmServiceAction{Action: "scale", Replicas: ptr(5)}, &d); code != 200 || f.replicas != 5 {
		t.Fatalf("scale: %d %d", code, f.replicas)
	}
	if code := admin.do("POST", base+"/services/svc1/actions", api.SwarmServiceAction{Action: "rollback"}, nil); code != 200 ||
		f.updates[len(f.updates)-1]["_rollback"] != "previous" {
		t.Fatalf("rollback: %d %+v", code, f.updates)
	}
	if code := admin.do("POST", base+"/services/svc1/actions", api.SwarmServiceAction{Action: "image", Image: ptr("bad image")}, nil); code != 400 {
		t.Fatalf("bad image: %d", code)
	}
	if code := admin.do("POST", base+"/services/svc1/actions", api.SwarmServiceAction{Action: "resume"}, nil); code != 409 {
		t.Fatalf("resume without pause: %d", code)
	}

	// Secrets: the value goes to the swarm, never into the audit log.
	var obj api.SwarmObject
	if code := admin.do("POST", base+"/secrets", api.SwarmObjectCreate{Name: "db_password", Data: "hunter2-very-secret"}, &obj); code != 201 || obj.Name != "db_password" {
		t.Fatalf("secret: %d %+v", code, obj)
	}
	if f.secret == "" {
		t.Fatal("secret data not sent")
	}
	events, err := e.db.ListAudit(context.Background(), store.AuditFilter{Limit: 50, ActionPrefix: "swarm."})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for _, ev := range events {
		actions[ev.Action] = true
		if strings.Contains(ev.Details, "hunter2") {
			t.Fatalf("secret in audit: %s", ev.Details)
		}
	}
	for _, a := range []string{"swarm.node.availability", "swarm.service.scale", "swarm.service.rollback", "swarm.secret.create"} {
		if !actions[a] {
			t.Errorf("audit lacks %s: %v", a, actions)
		}
	}

	// Viewers read, but do not change anything.
	viewer := e.userWithRole(admin, "viewer", auth.RoleViewer)
	if code := viewer.do("GET", base+"/services", nil, nil); code != 200 {
		t.Fatalf("viewer list: %d", code)
	}
	if code := viewer.do("POST", base+"/services/svc1/actions", api.SwarmServiceAction{Action: "scale", Replicas: ptr(1)}, nil); code != 403 {
		t.Fatalf("viewer scale: %d", code)
	}
	if code := viewer.do("PUT", base+"/stacks/web", api.SwarmStackDeploy{Compose: "services: {}"}, nil); code != 403 {
		t.Fatalf("viewer deploy: %d", code)
	}
	// The assistant reads directly and asks for approval before changing.
	_, token := e.assistantBot(admin, "bot", auth.RoleAssistant)
	if r := e.mcpTool(token, "swarm_list_services", map[string]any{"environmentId": env.Id}); r.IsError || !strings.Contains(r.Content[0].Text, "web_api") {
		t.Fatalf("swarm_list_services: %+v", r)
	}
	before := f.replicas
	r := e.mcpTool(token, "swarm_service_scale", map[string]any{"environmentId": env.Id, "serviceId": "web_api", "replicas": 2, "reason": "Last"})
	if r.IsError || !strings.Contains(r.Content[0].Text, "approval") || f.replicas != before {
		t.Fatalf("swarm_service_scale: %+v", r)
	}
	// Docker environments have no swarm pages.
	if code := admin.do("GET", "/environments/"+e.envID+"/swarm/services", nil, nil); code != 409 && code != 503 {
		t.Fatalf("docker env: %d", code)
	}
}

func TestSwarmStackCLI(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	f := &fakeSwarm{replicas: 1, manager: true}
	sock := swarmSocket(t, f)
	// A fake docker CLI that records its arguments and environment.
	dir := t.TempDir()
	logFile := filepath.Join(dir, "args")
	script := "#!/bin/sh\necho \"$@\" > " + logFile + "\necho \"TAG=$TAG DOCKER_HOST=$DOCKER_HOST\" >> " + logFile + "\necho Creating service web_api\n"
	bin := filepath.Join(dir, "docker")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { //nolint:gosec // test script
		t.Fatal(err)
	}
	e.h.opts.SwarmCLI = &swCLI{Binary: bin, WorkDir: filepath.Join(dir, "work"), Timeout: time.Minute}
	conn, rt := api.CreateEnvironmentRequestConnectionSocket, api.CreateEnvironmentRequestRuntimeSwarm
	var env api.Environment
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "swarm", Connection: &conn, Socket: &sock, Runtime: &rt}, &env); code != 201 {
		t.Fatalf("create: %d", code)
	}
	base := "/environments/" + env.Id + "/swarm/stacks"
	if code := admin.do("PUT", base+"/Bad", api.SwarmStackDeploy{Compose: "services: {}"}, nil); code != 400 {
		t.Fatalf("bad name: %d", code)
	}
	if code := admin.do("PUT", base+"/web", api.SwarmStackDeploy{Compose: "services: {}", Env: ptr("no equals")}, nil); code != 400 {
		t.Fatalf("bad env: %d", code)
	}
	var out api.SwarmStackDeployResult
	compose := "services:\n  api:\n    image: ghcr.io/acme/web-api:${TAG}\n"
	if code := admin.do("PUT", base+"/web", api.SwarmStackDeploy{Compose: compose, Env: ptr("TAG=3.2.1")}, &out); code != 200 ||
		out.Revision != 1 || !strings.Contains(out.Output, "Creating service") {
		t.Fatalf("deploy: %d %+v", code, out)
	}
	raw, _ := os.ReadFile(logFile) //nolint:gosec // test file
	args := string(raw)
	if !strings.Contains(args, "stack deploy --compose-file") || !strings.Contains(args, "--prune web") ||
		!strings.Contains(args, "TAG=3.2.1") || !strings.Contains(args, "DOCKER_HOST=unix://"+sock) {
		t.Fatalf("cli call: %s", args)
	}
	if code := admin.do("PUT", base+"/web", api.SwarmStackDeploy{Compose: compose, Env: ptr("TAG=3.2.2")}, &out); code != 200 || out.Revision != 2 {
		t.Fatalf("redeploy: %d %+v", code, out)
	}
	var stacks []api.SwarmStack
	if code := admin.do("GET", base, nil, &stacks); code != 200 || len(stacks) != 1 || stacks[0].Name != "web" || !stacks[0].Managed ||
		*stacks[0].Revision != 2 || stacks[0].Services != 1 {
		t.Fatalf("stacks: %d %+v", code, stacks)
	}
	var detail api.SwarmStackDetail
	if code := admin.do("GET", base+"/web", nil, &detail); code != 200 || *detail.Compose != compose || *detail.Env != "TAG=3.2.2" || len(detail.ServiceList) != 1 {
		t.Fatalf("detail: %d %+v", code, detail)
	}
	if code := admin.do("DELETE", base+"/web", nil, nil); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	raw, _ = os.ReadFile(logFile) //nolint:gosec // test file
	if !strings.HasPrefix(string(raw), "stack rm --detach=true web") {
		t.Fatalf("rm call: %s", raw)
	}
	if _, err := e.db.GetSwarmStack(context.Background(), env.Id, "web"); err == nil {
		t.Fatal("stack record kept")
	}
}
