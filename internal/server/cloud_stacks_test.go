package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// Everything a customer may never see: names and values of the hosts.
var hostSecrets = []string{"fsn1-operator", "env-cloudhost", "host-secret", "203.0.113.77", "/var/lib/docker"}

// dockerHost is a small Docker of a cloud host: containers, networks and
// volumes by name.
type dockerHost struct {
	mu         sync.Mutex
	online     bool
	containers map[string]map[string]string // name → labels
	networks   map[string]bool
	volumes    map[string]bool
	created    []string          // bodies of containers/create
	state      map[string]string // "" is running
	policy     map[string]string // restart policy, "" is unless-stopped
	calls      []string          // start, stop and update, in order
	broken     bool              // refuses to start and stop
	noStart    bool
	uses       map[string]string // container → volume, else that of its stack
	onStop     func()
	onRemove   func()
	dfBroken   bool
	pools      []map[string]any
	keptVols   []string          // containers removed without their anonymous volumes
	dfWait     chan struct{}     // /system/df answers when it is closed
	stopWait   []string          // the "t" of every stop
	stubborn   map[string]bool   // ends only when it is killed
	images     map[string]int64  // ID → bytes, all share 10 MB
	usesImage  map[string]string // container → image ID
	sizes      map[string]int64  // of containers and volumes
	addr       string
	name       string            // as the time everything was made
	made       map[string]string // volume or network → when, and the labels of what a move made
	labels     map[string]map[string]string
	imageID    string // of alpine:3.22, "" has no images by name
	tagged     []string
	exits      map[string]bool   // ends right after its start
	onCall     func(call string) // before start, stop and the like, without the lock
	onInspect  func(name string) // before a look at a container, without the lock
}

func (d *dockerHost) set(on bool) { d.mu.Lock(); d.online = on; d.mu.Unlock() }
func (d *dockerHost) up() bool    { d.mu.Lock(); defer d.mu.Unlock(); return d.online }

func (d *dockerHost) add(prefix, stack string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.containers[prefix+stack+"-web-1"] = map[string]string{"com.docker.compose.project": prefix + stack, "com.docker.compose.service": "web"}
	d.networks[prefix+stack+"_default"], d.volumes[prefix+stack+"_data"] = true, true
}

func (d *dockerHost) stateOf(n string) string {
	if s := d.state[n]; s != "" {
		return s
	}
	return "running"
}

func (d *dockerHost) policyOf(n string) string {
	if s := d.policy[n]; s != "" {
		return s
	}
	return "unless-stopped"
}

func (d *dockerHost) setState(n, s string) {
	if d.state == nil {
		d.state = map[string]string{}
	}
	d.state[n] = s
}

func (d *dockerHost) setPolicy(n, s string) {
	if d.policy == nil {
		d.policy = map[string]string{}
	}
	d.policy[n] = s
}

// do changes the host under its lock.
func (d *dockerHost) do(fn func()) { d.mu.Lock(); defer d.mu.Unlock(); fn() }

// is tells state and restart policy of a container.
func (d *dockerHost) is(n string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stateOf(n) + " " + d.policyOf(n)
}

// left lists what a prefix still has.
func (d *dockerHost) left(prefix string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for n := range d.containers {
		out = append(out, n)
	}
	for n := range d.networks {
		out = append(out, n)
	}
	for n := range d.volumes {
		out = append(out, n)
	}
	var mine []string
	for _, n := range out {
		if strings.HasPrefix(n, prefix) {
			mine = append(mine, n)
		}
	}
	return mine
}

func (d *dockerHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	d.mu.Lock()
	defer d.mu.Unlock()
	path := r.URL.Path
	if strings.HasPrefix(path, "/v1.") {
		_, rest, _ := strings.Cut(path[1:], "/")
		path = "/" + rest
	}
	answer := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != 204 {
			_ = json.NewEncoder(w).Encode(v)
		}
	}
	type m = map[string]any
	id := func(n string) string { return fmt.Sprintf("%064x", []byte((n + strings.Repeat("_", 32))[:32])) }
	ct := func(n string, l map[string]string) m {
		vol := d.uses[n]
		if vol == "" {
			vol = strings.TrimSuffix(n, "-web-1") + "_data"
		}
		return m{"Id": id(n), "Names": []string{"/" + n}, "Labels": l, "State": d.stateOf(n), "Status": "Up", "Image": "alpine:3.22",
			"ImageID": d.usesImage[n], "SizeRw": d.sizes[n],
			"Mounts": []m{{"Type": "volume", "Name": vol, "Source": "/var/lib/docker/x", "Destination": "/data"}}}
	}
	labelsOf := func(n, def string) map[string]string {
		if l, ok := d.labels[n]; ok {
			return l
		}
		return map[string]string{"com.docker.compose.project": def}
	}
	var flt struct {
		Label map[string]bool `json:"label"`
	}
	_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &flt)
	match := func(project string) bool {
		for l := range flt.Label {
			if k, v, ok := strings.Cut(l, "="); ok && k == "com.docker.compose.project" && v != project {
				return false
			}
		}
		return true
	}
	seg := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case path == "/_ping":
		w.Header().Set("Api-Version", "1.51")
		_, _ = io.WriteString(w, "OK")
	case path == "/version":
		answer(200, m{"Version": "29.0.0", "ApiVersion": "1.51", "Os": "linux", "Arch": "amd64", "KernelVersion": "host-secret"})
	case path == "/info":
		answer(200, m{"Name": "fsn1-operator", "NCPU": 64, "MemTotal": 1 << 40, "OSType": "linux", "OperatingSystem": "host-secret",
			"DockerRootDir": "/var/lib/docker", "SecurityOptions": []string{"name=userns"}, "Runtimes": m{}, "DefaultAddressPools": d.pools, "Architecture": "x86_64"})
	case path == "/containers/json":
		list := []m{}
		for n, l := range d.containers {
			if match(l["com.docker.compose.project"]) {
				list = append(list, ct(n, l))
			}
		}
		answer(200, list)
	case path == "/containers/create":
		d.created = append(d.created, string(body))
		answer(500, m{"message": "host-secret: no containers here"})
	case path == "/volumes/create" || path == "/networks/create":
		var in struct {
			Name   string
			Labels map[string]string
		}
		_ = json.Unmarshal(body, &in)
		if d.labels == nil {
			d.labels, d.made = map[string]map[string]string{}, map[string]string{}
		}
		d.labels[in.Name], d.made[in.Name] = in.Labels, d.name
		if seg[0] == "volumes" {
			d.volumes[in.Name] = true
		} else {
			d.networks[in.Name] = true
		}
		answer(201, m{"Id": id(in.Name), "Name": in.Name, "CreatedAt": d.name, "Labels": in.Labels})
	case d.imageID != "" && seg[0] == "images" && seg[len(seg)-1] == "tag":
		d.tagged = append(d.tagged, r.URL.Query().Get("repo")+":"+r.URL.Query().Get("tag"))
		answer(201, m{})
	case d.imageID != "" && seg[0] == "images" && r.Method == http.MethodGet && (strings.Contains(path, "alpine:3.22") || strings.Contains(path, d.imageID)):
		answer(200, m{"Id": d.imageID, "Size": 1 << 20, "RepoTags": []string{"alpine:3.22"}})
	case seg[0] == "containers" && len(seg) == 3 && seg[2] == "logs":
	case seg[0] == "containers" && len(seg) == 3 && seg[2] == "archive":
		answer(404, m{"message": "no such path"})
	case seg[0] == "containers" && len(seg) >= 2:
		for n, l := range d.containers {
			if n != seg[1] && id(n) != seg[1] {
				continue
			}
			if r.Method == http.MethodDelete {
				if fn := d.onRemove; fn != nil {
					d.onRemove = nil
					d.mu.Unlock() // it may ask this host too
					fn()
					d.mu.Lock()
				}
				if r.URL.Query().Get("v") != "1" {
					d.keptVols = append(d.keptVols, n)
				}
				delete(d.containers, n)
				answer(204, nil)
				return
			}
			if len(seg) == 3 && r.Method == http.MethodPost {
				d.calls = append(d.calls, seg[2]+" "+n)
				if fn := d.onCall; fn != nil {
					d.mu.Unlock()
					fn(seg[2] + " " + n)
					d.mu.Lock()
				}
				switch {
				case d.broken || d.noStart && seg[2] == "start":
					answer(500, m{"message": "host-secret: broken"})
					return
				case seg[2] == "start" || seg[2] == "unpause":
					d.setState(n, "running")
				case seg[2] == "pause":
					d.setState(n, "paused")
				case seg[2] == "stop" && d.stubborn[n]:
					d.stopWait = append(d.stopWait, r.URL.Query().Get("t"))
					answer(500, m{"message": "host-secret: it does not end"})
					return
				case seg[2] == "kill":
					d.setState(n, "exited")
				case seg[2] == "stop":
					d.stopWait = append(d.stopWait, r.URL.Query().Get("t"))
					d.setState(n, "exited")
					if d.onStop != nil {
						d.onStop()
					}
				case seg[2] == "update":
					var u struct{ RestartPolicy struct{ Name string } }
					_ = json.Unmarshal(body, &u)
					d.setPolicy(n, u.RestartPolicy.Name)
					answer(200, m{})
					return
				}
				answer(204, nil)
				return
			}
			if fn := d.onInspect; fn != nil {
				d.mu.Unlock()
				fn(n)
				d.mu.Lock()
			}
			c, st := ct(n, l), d.stateOf(n)
			c["Name"], c["State"], c["Config"] = "/"+n, m{"Status": st, "Running": st == "running" || st == "paused", "Paused": st == "paused", "Pid": 4711},
				m{"Labels": l, "Image": "alpine:3.22"}
			c["Image"] = d.imageID
			c["LogPath"], c["HostConfig"] = "/var/lib/docker/log", m{"Runtime": "host-secret", "RestartPolicy": m{"Name": d.policyOf(n)}}
			answer(200, c)
			return
		}
		answer(404, m{"message": "no such container"})
	case path == "/networks":
		list := []m{}
		for n := range d.networks {
			if l := labelsOf(n, strings.TrimSuffix(n, "_default")); match(l["com.docker.compose.project"]) {
				list = append(list, m{"Id": id(n), "Name": n, "Driver": "bridge", "Labels": l})
			}
		}
		answer(200, list)
	case path == "/volumes":
		list := []m{}
		for n := range d.volumes {
			if l := labelsOf(n, strings.TrimSuffix(n, "_data")); match(l["com.docker.compose.project"]) {
				list = append(list, m{"Name": n, "Mountpoint": "/var/lib/docker/volumes/" + n, "Labels": l, "CreatedAt": d.made[n]})
			}
		}
		answer(200, m{"Volumes": list})
	case (seg[0] == "networks" || seg[0] == "volumes") && len(seg) == 2:
		set := d.networks
		if seg[0] == "volumes" {
			set = d.volumes
		}
		inUse := map[string]bool{}
		for _, v := range d.uses {
			inUse[v] = true
		}
		for n := range set {
			if n == seg[1] || id(n) == seg[1] {
				if _, used := inUse[n]; used && r.Method == http.MethodDelete && seg[0] == "volumes" {
					answer(409, m{"message": "volume is in use"})
				} else if r.Method == http.MethodDelete {
					delete(set, n)
					answer(204, nil)
				} else {
					answer(200, m{"Id": id(n), "Name": n, "Driver": "local", "Mountpoint": "/var/lib/docker/" + n, "CreatedAt": d.made[n]})
				}
				return
			}
		}
		answer(404, m{"message": "not found"})
	case path == "/images/json":
		answer(200, []m{})
	case path == "/system/df":
		if wait := d.dfWait; wait != nil {
			d.mu.Unlock()
			<-wait
			d.mu.Lock()
		}
		if d.dfBroken {
			answer(500, m{"message": "host-secret: too many files"})
			return
		}
		var cs, vs, is []m
		for n, l := range d.containers {
			cs = append(cs, ct(n, l))
		}
		for n := range d.volumes {
			vs = append(vs, m{"Name": n, "UsageData": m{"Size": d.sizes[n], "RefCount": 1}})
		}
		for i, size := range d.images {
			is = append(is, m{"Id": i, "Size": size, "SharedSize": 10 << 20})
		}
		answer(200, m{"ContainerUsage": m{"Items": cs}, "VolumeUsage": m{"Items": vs}, "ImageUsage": m{"Items": is},
			"Containers": cs, "Volumes": vs, "Images": is})
	case seg[0] == "images" && len(seg) >= 2:
		i := strings.TrimSuffix(strings.TrimPrefix(path, "/images/"), "/json")
		_, there := d.images[i]
		switch inUse := slices.Contains(slices.Collect(maps.Values(d.usesImage)), i); {
		case !there:
			answer(404, m{"message": "no such image"})
		case r.Method == http.MethodDelete && inUse:
			answer(409, m{"message": "image is being used"})
		case r.Method == http.MethodDelete:
			delete(d.images, i)
			answer(200, []m{})
		default:
			answer(200, m{"Id": i})
		}
	default:
		answer(404, m{"message": "host-secret: " + path})
	}
}

// stackCloud is a server with CON10ER Cloud and cloud hosts that are fakes.
type stackCloud struct {
	*cloudTest
	hosts map[string]*dockerHost
}

func newStackCloud(t *testing.T, places ...int) *stackCloud {
	t.Helper()
	return newStackCloudWith(t, nil, places...)
}

func newStackCloudWith(t *testing.T, mod func(*Options), places ...int) *stackCloud {
	t.Helper()
	s := &stackCloud{hosts: map[string]*dockerHost{}}
	for i := range places {
		d := &dockerHost{online: true, containers: map[string]map[string]string{}, networks: map[string]bool{}, volumes: map[string]bool{}}
		srv := httptest.NewServer(d)
		t.Cleanup(srv.Close)
		d.addr = srv.Listener.Addr().String()
		s.hosts[fmt.Sprintf("env-cloudhost-%d", i+1)] = d
	}
	s.cloudTest = newCloudTest(t, func(o *Options) {
		o.Cloud.Online = func(id string) bool { d := s.hosts[id]; return d != nil && d.up() }
		o.Cloud.Dial = func(ctx context.Context, id string) (net.Conn, error) {
			d := s.hosts[id]
			if d == nil || !d.up() {
				return nil, errors.New("agent of fsn1-operator (203.0.113.77) is offline")
			}
			var nd net.Dialer
			return nd.DialContext(ctx, "tcp", d.addr)
		}
		if mod != nil {
			mod(o)
		}
	})
	ctx := context.Background()
	for i, n := range places {
		id := fmt.Sprintf("env-cloudhost-%d", i+1)
		if err := s.db.CreateEnvironment(ctx, store.Environment{ID: id, Name: fmt.Sprintf("fsn1-operator-%d", i+1), Kind: store.EnvironmentAgent,
			Runtime: "docker", Hostname: "fsn1-operator", CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := s.db.AddCloudHost(ctx, store.CloudHost{EnvID: id, MaxStacks: n, Isolation: store.CloudIsolationUserns, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

const cloudCompose = "services:\n  web:\n    image: alpine:3.22\n    volumes:\n      - data:/data\nvolumes:\n  data: {}\n"

// stack creates a stack in the cloud as c.
func (s *stackCloud) stack(t *testing.T, c *cl, name string) (api.StackDetail, int, api.Error) {
	t.Helper()
	st, body := c.keyed("POST", "/environments/cloud/stacks", api.CreateStackRequest{Name: name, Compose: cloudCompose}, "")
	var out api.StackDetail
	var er api.Error
	_ = json.Unmarshal([]byte(body), &out)
	_ = json.Unmarshal([]byte(body), &er)
	return out, st, er
}

func (s *stackCloud) slot(t *testing.T, envID string) store.CloudSlot {
	t.Helper()
	sl, err := s.db.GetCloudSlot(store.Unscoped(context.Background()), envID)
	if err != nil {
		t.Fatal(err)
	}
	return sl
}

func noHostSecrets(t *testing.T, where, body string) {
	t.Helper()
	for _, s := range hostSecrets {
		if strings.Contains(body, s) {
			i := strings.Index(body, s)
			t.Errorf("%s shows %q: …%s…", where, s, body[max(0, i-120):min(len(body), i+80)])
		}
	}
}

func TestCloudStackPlacement(t *testing.T) {
	s := newStackCloud(t, 2, 4)
	ct, jana := s.order(t, cloudOrder("lena"))
	s.patch(t, ct.TenantId, map[string]any{"limits": map[string]any{"stacks": 5, "users": 3}})
	used := map[string]int{}
	var envs []string
	for i := range 3 {
		st, code, er := s.stack(t, jana, fmt.Sprintf("app-%d", i))
		if code != 201 {
			t.Fatalf("stack %d: %d %+v", i, code, er)
		}
		noHostSecrets(t, "new stack", asJSON(st))
		used[s.slot(t, st.EnvironmentId).HostEnvID]++
		envs = append(envs, st.EnvironmentId)
	}
	// The share decides: 0/2 0/4 → 1, then 1/2 0/4 → 2, then 1/2 1/4 → 2.
	if used["env-cloudhost-1"] != 1 || used["env-cloudhost-2"] != 2 {
		t.Errorf("places = %v", used)
	}
	// One place per customer and host; the name is taken in the whole cloud.
	if envs[1] != envs[2] || envs[0] == envs[1] {
		t.Errorf("places of the customer: %v", envs)
	}
	if _, code, er := s.stack(t, jana, "app-0"); code != 409 || er.Code != "conflict" {
		t.Errorf("same name: %d %+v", code, er)
	}
	// Hosts that are drained or offline get nothing new.
	s.hosts["env-cloudhost-2"].set(false)
	if code := s.admin.do("PATCH", "/cloud/hosts/env-cloudhost-1", map[string]any{"drain": true}, nil); code != 200 {
		t.Fatalf("drain: %d", code)
	}
	_, code, er := s.stack(t, jana, "late")
	if code != 503 || er.Code != "cloud_full" {
		t.Errorf("no place: %d %+v", code, er)
	}
	noHostSecrets(t, "cloud_full", asJSON(er))
	var list []api.StackSummary
	if code := jana.do("GET", "/environments/cloud/stacks", nil, &list); code != 200 || len(list) != 3 {
		t.Errorf("stacks of the cloud: %d, %d", code, len(list))
	}
	if code := s.admin.do("DELETE", "/cloud/hosts/env-cloudhost-1", nil, nil); code != 409 {
		t.Errorf("host with stacks removed: %d", code)
	}
	if code := s.admin.do("DELETE", "/environments/env-cloudhost-1", nil, nil); code != 409 {
		t.Errorf("environment of a cloud host deleted: %d", code)
	}
}

// Many at once: neither the plan nor a host is ever exceeded.
func TestCloudStacksInParallel(t *testing.T) {
	s := newStackCloud(t, 3, 2)
	run := func(c *cl, prefix string, n int) (codes map[string]int) {
		codes = map[string]int{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, code, er := s.stack(t, c, fmt.Sprintf("%s-%d", prefix, i))
				mu.Lock()
				codes[fmt.Sprintf("%d %s", code, er.Code)]++
				mu.Unlock()
			}()
		}
		wg.Wait()
		return codes
	}
	_, jana := s.order(t, cloudOrder("lena"))
	if got := run(jana, "a", 8); got["201 "] != 3 || got["403 plan_limit"] != 5 {
		t.Errorf("start plan with 3 stacks: %v", got)
	}
	b := cloudOrder("beta")
	b.Plan = "team"
	_, bert := s.order(t, b)
	if got := run(bert, "b", 6); got["201 "] != 2 || got["503 cloud_full"] != 4 {
		t.Errorf("2 places left: %v", got)
	}
	hosts, err := s.db.ListCloudHosts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range hosts {
		if c.Stacks != c.MaxStacks {
			t.Errorf("%s has %d of %d", c.Name, c.Stacks, c.MaxStacks)
		}
	}
}

// Every way to a new stack ends at the limit of the plan.
func TestCloudStackLimitEverywhere(t *testing.T) {
	s := newStackCloud(t, 50)
	_, jana := s.order(t, cloudOrder("lena"))
	_, token := s.assistantBot(jana, "bot", auth.RoleAssistant)
	var first api.StackDetail
	var id string
	for i := range 3 {
		if i == 2 {
			id = approvalOf(t, s.mcpTool(token, "stack_create", map[string]any{"envId": "cloud", "name": "x", "compose": cloudCompose}))
		}
		st, code, _ := s.stack(t, jana, fmt.Sprintf("app-%d", i))
		if code != 201 {
			t.Fatalf("stack: %d", code)
		}
		if i == 0 {
			first = st
		}
	}
	limit := func(where string, status int, body string) {
		t.Helper()
		var er api.Error
		_ = json.Unmarshal([]byte(body), &er)
		if status != 403 || er.Code != "plan_limit" || deref(er.Resource) != "stacks" || deref(er.Limit) != 3 || deref(er.Used) != 3 {
			t.Errorf("%s: %d %s", where, status, body)
		}
	}
	st, body := jana.keyed("POST", "/environments/cloud/stacks", api.CreateStackRequest{Name: "x", Compose: cloudCompose}, "")
	limit("cloud", st, body)
	st, body = jana.keyed("POST", "/environments/"+first.EnvironmentId+"/stacks", api.CreateStackRequest{Name: "x", Compose: cloudCompose}, "")
	limit("place by ID", st, body)
	st, body = jana.keyed("POST", "/apps/uptime-kuma/install", map[string]any{"environmentId": "cloud", "stackName": "kuma", "values": map[string]any{}}, "")
	limit("app", st, body)
	// Through the assistant: planned while there was room, approved too late.
	if code, body := jana.keyed("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, ""); code != 200 {
		t.Fatalf("approve: %d %s", code, body)
	}
	if ap := s.waitApproval(jana, id, finished); ap.Status != api.ApprovalStatusFailed || !strings.Contains(asJSON(ap), "3 Stacks") {
		t.Errorf("assistant: %s", asJSON(ap))
	}
	var ws api.CloudWorkspace
	if code := jana.do("GET", "/cloud/workspace", nil, &ws); code != 200 || ws.Usage.Stacks != 3 {
		t.Errorf("workspace: %d %+v", code, ws.Usage)
	}
}
