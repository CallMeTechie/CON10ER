package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// The test needs a Docker daemon of its own with userns-remap, never a shared
// one:
//
//	CON10ER_TEST_CLOUD_SOCKET   its Unix socket
//	CON10ER_TEST_CLOUD_GATEWAY  an address of this machine that containers on
//	                            its default bridge reach
//
// Images by CON10ER_TEST_CLOUD_{ALPINE,WHOAMI,RESTIC}. Without the socket it
// is skipped.
func cloudDocker(t *testing.T) (sock, gateway string, image func(name, def string) string) {
	t.Helper()
	sock, gateway = os.Getenv("CON10ER_TEST_CLOUD_SOCKET"), os.Getenv("CON10ER_TEST_CLOUD_GATEWAY")
	if sock == "" || gateway == "" {
		t.Skip("CON10ER_TEST_CLOUD_SOCKET and CON10ER_TEST_CLOUD_GATEWAY not set")
	}
	return sock, gateway, func(name, def string) string {
		if v := os.Getenv("CON10ER_TEST_CLOUD_" + name); v != "" {
			return v
		}
		return def
	}
}

// restRepo is a restic REST server in memory.
type restRepo struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (s *restRepo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := path.Clean(r.URL.Path)
	if strings.HasSuffix(r.URL.Path, "/") && r.Method == http.MethodGet {
		type entry struct {
			Name string `json:"name"`
			Size int    `json:"size"`
		}
		list := []entry{}
		for n, b := range s.files {
			if path.Dir(n) == p {
				list = append(list, entry{path.Base(n), len(b)})
			}
		}
		w.Header().Set("Content-Type", "application/vnd.x.restic.rest.v2")
		_ = json.NewEncoder(w).Encode(list)
		return
	}
	switch r.Method {
	case http.MethodPost:
		if r.URL.Query().Get("create") == "" {
			s.files[p], _ = io.ReadAll(r.Body)
		}
	case http.MethodDelete:
		delete(s.files, p)
	default:
		b, ok := s.files[p]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(b)))
	}
}

// One customer from the first stack to the end on a real host with an agent.
func TestCloudWithDocker(t *testing.T) {
	sock, gateway, image := cloudDocker(t)
	alpine, whoami := image("ALPINE", "alpine:3.22"), image("WHOAMI", "traefik/whoami:latest")
	raw, err := client.New(client.WithHost("unix://" + sock))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	ctx := store.Unscoped(context.Background())
	e := newCloudTest(t, func(o *Options) {
		o.Logger = slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
		o.Edge.ACMEDirectory = "http://127.0.0.1:1/directory" // no real certificates
		o.BackupPolicy = netguard.Policy{AllowPrivate: true}
		o.Files.HelperImage, o.BackupImage = alpine, image("RESTIC", "restic/restic:0.18.1")
	})
	if e.h.opts.Compose == nil {
		t.Fatal("docker-compose not available")
	}

	// The operator adds a host with an agent.
	e.agentEnv("env-cloudhost")
	if err := e.hub.Register("env-cloudhost"); err != nil {
		t.Fatal(err)
	}
	if code := e.admin.do("POST", "/cloud/hosts", map[string]any{"environmentId": "env-cloudhost"}, nil); code != 422 {
		t.Errorf("host without agent: %d", code)
	}
	if code := e.admin.do("POST", "/cloud/hosts", map[string]any{"environmentId": e.envID}, nil); code != 422 {
		t.Errorf("the server itself: %d", code)
	}
	if err := e.db.SetEnrollToken(ctx, "env-cloudhost", HashEnrollToken("tok"), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	cfg := agent.Config{ServerURL: e.srv.URL, DataDir: t.TempDir(), DockerHost: "unix://" + sock, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		ReconnectBase: 50 * time.Millisecond}
	if _, err := agent.Enroll(ctx, cfg, "tok", ""); err != nil {
		t.Fatal(err)
	}
	a, err := agent.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	actx, stopAgent := context.WithCancel(ctx)
	t.Cleanup(stopAgent)
	go func() { _ = a.Run(actx) }()
	waitFor(t, func() bool { return e.hub.Online("env-cloudhost") })
	code, body := e.admin.keyed("POST", "/cloud/hosts", map[string]any{"environmentId": "env-cloudhost", "maxStacks": 3}, "")
	if code != 201 || !strings.Contains(body, `"userns"`) {
		t.Fatalf("add host: %d %s", code, body)
	}

	// Backups go to a REST server that containers reach; restic runs on
	// Docker of the server, which here is the same daemon.
	e.h.opts.Docker.Remove(e.envID)
	if err := e.h.opts.Docker.AddRemote(e.envID, func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}); err != nil {
		t.Fatal(err)
	}
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", net.JoinHostPort(gateway, "0"))
	if err != nil {
		t.Fatal(err)
	}
	target := &restRepo{files: map[string][]byte{}}
	rest := &httptest.Server{Listener: l, Config: &http.Server{Handler: target, ReadHeaderTimeout: time.Minute}}
	rest.Start()
	t.Cleanup(rest.Close)
	var repo api.BackupRepository
	if code, body := e.admin.keyed("POST", "/backup-repositories", map[string]any{"name": "Cloud", "kind": "rest",
		"config": map[string]any{"restUrl": rest.URL + "/", "password": "repo password 12"}}, ""); code != 201 || json.Unmarshal([]byte(body), &repo) != nil {
		t.Fatalf("backup target: %d %s", code, body)
	}
	var set api.CloudSettings
	e.admin.do("GET", "/cloud/settings", nil, &set)
	set.AppDomain, set.BackupRepositoryId, set.MemoryMb, set.Pids, set.MaxContainers = "apps.example.net", repo.Id, 96, 64, 2
	if code := e.admin.do("PUT", "/cloud/settings", set, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	if err := e.db.SetSetting(ctx, settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}

	// The customer creates and deploys a stack.
	ct, jana := e.order(t, cloudOrder("lena"))
	const secret = "correct horse battery"
	text := "services:\n  web:\n    image: " + whoami + "\n    restart: unless-stopped\n    ports: [\"8080:80\"]\n  db:\n    image: " + alpine +
		"\n    restart: always\n    container_name: datenbank\n    command: [\"sh\", \"-c\", \"trap '' TERM; while :; do sleep 0.2; done\"]\n    stop_grace_period: 1000h\n    environment:\n      PW: ${DB_PW}\n    volumes: [\"data:/data\"]\nvolumes:\n  data: {}\n"
	var st api.StackDetail
	if code := jana.do("POST", "/environments/cloud/stacks", api.CreateStackRequest{Name: "shop", Compose: text}, &st); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	if code := jana.do("PUT", "/stacks/"+*st.Id+"/secrets/DB_PW", map[string]any{"value": secret}, nil); code >= 300 {
		t.Fatalf("secret: %d", code)
	}
	sl, err := e.db.GetCloudSlot(ctx, st.EnvironmentId)
	if err != nil {
		t.Fatal(err)
	}
	left := func() []string {
		var out []string
		cs, _ := raw.ContainerList(ctx, client.ContainerListOptions{All: true})
		for _, c := range cs.Items {
			out = append(out, c.Names...)
		}
		ns, _ := raw.NetworkList(ctx, client.NetworkListOptions{})
		for _, n := range ns.Items {
			out = append(out, n.Name)
		}
		vs, _ := raw.VolumeList(ctx, client.VolumeListOptions{})
		for _, v := range vs.Items {
			out = append(out, v.Name)
		}
		var mine []string
		for _, n := range out {
			if strings.HasPrefix(strings.TrimPrefix(n, "/"), sl.Prefix) {
				mine = append(mine, n)
			}
		}
		return mine
	}
	t.Cleanup(func() {
		if n := left(); len(n) > 0 {
			t.Errorf("left on the host: %v", n)
			c, err := e.h.cloudCleaner("env-cloudhost", ct.TenantId, sl.Prefix)
			if err == nil {
				_ = removeObjects(ctx, c, "", true)
			}
		}
	})
	op := func(what string, code int, body string) api.StackOperation {
		t.Helper()
		var o api.StackOperation
		if code != 202 || json.Unmarshal([]byte(body), &o) != nil {
			t.Fatalf("%s: %d %s", what, code, body)
		}
		o = waitOp(t, jana, *st.Id, o)
		if o.Status != api.StackOperationStatusSucceeded {
			t.Fatalf("%s: %s", what, asJSON(o))
		}
		for _, no := range []string{sl.Prefix, "env-cloudhost", gateway, sock, secret} {
			if strings.Contains(asJSON(o), no) {
				t.Errorf("%s shows %q: %s", what, no, asJSON(o))
			}
		}
		return o
	}
	code, body = jana.keyed("POST", "/stacks/"+*st.Id+"/deploy", map[string]any{}, "")
	o := op("deploy", code, body)
	if !strings.Contains(deref(o.Log), "https://shop-lena.apps.example.net") {
		t.Errorf("no address in the log: %s", deref(o.Log))
	}

	// The host has the limits, no ports and the names with the prefix.
	insp, err := raw.ContainerInspect(ctx, sl.Prefix+"datenbank", client.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// It ignores SIGTERM and wants to be waited for almost forever.
	if st := insp.Container.Config.StopTimeout; st == nil || *st != 120 {
		t.Errorf("stop timeout: %v", st)
	}
	if hc := insp.Container.HostConfig; hc.Memory != 96<<20 || hc.PidsLimit == nil || *hc.PidsLimit != 64 || hc.NanoCPUs != int64(set.Cpus*1e9) {
		t.Errorf("limits: %d %v %d", hc.Memory, hc.PidsLimit, hc.NanoCPUs)
	}
	web, err := raw.ContainerInspect(ctx, sl.Prefix+"shop-web-1", client.ContainerInspectOptions{})
	if err != nil || len(web.Container.HostConfig.PortBindings) != 0 {
		t.Errorf("web: %v, ports %v", err, web.Container.HostConfig.PortBindings)
	}

	// The customer sees the own names, an address that works and nothing of the limits.
	var cs []api.ContainerSummary
	jana.do("GET", "/environments/"+sl.EnvID+"/containers", nil, &cs)
	if len(cs) != 2 {
		t.Errorf("containers: %s", asJSON(cs))
	}
	_, body = jana.keyed("GET", "/environments/"+sl.EnvID+"/containers/datenbank/inspect", nil, "")
	for _, no := range []string{sl.Prefix, `"Memory"`, "NanoCpus", "env-cloudhost", "docker/volumes"} {
		if strings.Contains(body, no) {
			t.Errorf("inspect shows %q", no)
		}
	}
	cfgEdge, problems, _, _, err := e.h.buildEdgeConfig(ctx, e.h.loadEdgeSettings(ctx))
	if err != nil || len(cfgEdge.Routes) != 1 {
		t.Fatalf("edge: %v %+v %v", err, cfgEdge.Routes, problems)
	}
	conn, err := edgeDialer{e.h}.DialTarget(ctx, cfgEdge.Routes[0].Target)
	if err != nil {
		t.Fatalf("edge to the container: %v", err)
	}
	if out, err := httpOver(conn, "shop-lena.apps.example.net", "/"); err != nil || !strings.Contains(out, "Hostname:") {
		t.Errorf("through the agent: %v %q", err, out)
	}

	// Files in a volume, a terminal.
	vol := "/environments/" + sl.EnvID + "/volumes/shop_data/files/content"
	write := func(s string) {
		t.Helper()
		if code, body := jana.keyed("PUT", vol, map[string]any{"path": "/wert", "content": s}, ""); code != 200 {
			t.Fatalf("write: %d %s", code, body)
		}
	}
	read := func() string {
		t.Helper()
		code, body := jana.keyed("GET", vol+"?path="+url.QueryEscape("/wert"), nil, "")
		if code != 200 {
			t.Fatalf("read: %d %s", code, body)
		}
		var f struct{ Content string }
		_ = json.Unmarshal([]byte(body), &f)
		return f.Content
	}
	write("eins")
	ws, code := jana.wsDial(t, "/environments/"+sl.EnvID+"/containers/datenbank/exec?cmd=sh")
	if ws == nil {
		t.Fatalf("terminal: %d", code)
	}

	// Files that customers write belong to them, not to nobody.
	sh := func(script string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, "docker", "-H", "unix://"+sock, "exec", sl.Prefix+"datenbank", "sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", script, err, out)
		}
		return string(out)
	}
	if o := strings.TrimSpace(sh("stat -c %u:%g /data/wert")); o != "0:0" {
		t.Errorf("owner of a written file: %s", o)
	}
	sh("mkdir -m 1711 /data/leer && echo a >/data/s && chown 1234:5678 /data/s && chmod 4750 /data/s && ln -s ../../etc /data/l && ln /data/s /data/h && chown 1234:5678 /data")
	const show = "cd /data && stat -c '%n %u:%g %a %F %h' . leer s l h && readlink l"
	tree := sh(show)

	// Backup, change, restore.
	repoRow, err := e.db.GetBackupRepository(ctx, repo.Id)
	if err != nil {
		t.Fatal(err)
	}
	e.h.backupRounds(ctx, &repoRow, time.Now().Add(time.Second))
	list := func() []api.CloudStackBackup {
		var out []api.CloudStackBackup
		jana.do("GET", "/stacks/"+*st.Id+"/cloud-backups", nil, &out)
		return out
	}
	bs := list()
	if len(bs) != 1 || bs[0].Status != "ok" || bs[0].Volumes != 1 {
		t.Fatalf("backups: %s", asJSON(bs))
	}
	write("zwei")
	sh("rm /data/s /data/l && rmdir /data/leer && echo neu >/data/neu && chown 0:0 /data")
	code, body = jana.keyed("POST", "/stacks/"+*st.Id+"/cloud-backups/"+bs[0].Id+"/restore", nil, "")
	op("restore", code, body)
	if v := read(); v != "eins" {
		t.Errorf("after the restore: %q", v)
	}
	if now := sh(show); now != tree {
		t.Errorf("after the restore:\n%swant\n%s", now, tree)
	}
	if n := list(); len(n) != 2 {
		t.Errorf("no backup of the state before: %s", asJSON(n))
	}
	insp, err = raw.ContainerInspect(ctx, sl.Prefix+"datenbank", client.ContainerInspectOptions{})
	if err != nil || !insp.Container.State.Running {
		t.Errorf("not running after the restore: %v", err)
	}

	// Measuring: two containers are the limit. The customer reads a hint
	// without figures, the operator sees them.
	e.h.cloudMeasure(ctx)
	var wsp api.CloudWorkspace
	if code := jana.do("GET", "/cloud/workspace", nil, &wsp); code != 200 || len(wsp.Notices) != 1 || wsp.Notices[0].Kind != "containers" ||
		strings.ContainsAny(strings.ReplaceAll(wsp.Notices[0].Message, "CON10ER", ""), "0123456789") {
		t.Errorf("notices: %d %s", code, asJSON(wsp.Notices))
	}
	var ov api.CloudHostOverview
	if code := e.admin.do("GET", "/cloud/hosts", nil, &ov); code != 200 || len(ov.Hosts) != 1 || ov.Hosts[0].Stacks != 1 ||
		len(ov.Notices) != 1 {
		t.Errorf("overview: %d %s", code, asJSON(ov))
	}

	// Read only: open terminals end, the containers stop and stay stopped, the
	// data can still be read. One of them the customer had stopped before.
	if code := jana.do("POST", "/environments/"+sl.EnvID+"/containers/shop-web-1/actions/stop", map[string]any{}, nil); code >= 300 {
		t.Fatalf("stop: %d", code)
	}
	state := func(name string) string {
		t.Helper()
		res, err := raw.ContainerInspect(ctx, sl.Prefix+name, client.ContainerInspectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return string(res.Container.State.Status) + " " + string(res.Container.HostConfig.RestartPolicy.Name)
	}
	hold := func(st string) {
		t.Helper()
		e.patch(t, ct.TenantId, map[string]any{"state": st})
		var wg sync.WaitGroup
		e.h.cloudHoldRound(ctx, &wg)
		wg.Wait()
	}
	// One from before the filter knew the limit, without any.
	forever, cfgOld := -1, *insp.Container.Config
	cfgOld.StopTimeout = &forever
	old, err := raw.ContainerCreate(ctx, client.ContainerCreateOptions{Name: sl.Prefix + "alt", Config: &cfgOld,
		HostConfig: &container.HostConfig{RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyAlways}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ContainerStart(ctx, old.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
	since := time.Now()
	hold("read_only")
	if took := time.Since(since); took > 90*time.Second {
		t.Errorf("stopping took %s", took)
	}
	if st := state("alt"); st != "exited no" {
		t.Errorf("a container that never ends: %q", st)
	}
	if _, err := raw.ContainerRemove(ctx, old.ID, client.ContainerRemoveOptions{Force: true}); err != nil {
		t.Error(err)
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		if _, _, err := ws.Read(rctx); err != nil {
			if rctx.Err() != nil {
				t.Error("the terminal stayed open")
			}
			break
		}
	}
	if db, web := state("datenbank"), state("shop-web-1"); db != "exited no" || web != "exited no" {
		t.Errorf("read_only: db %q, web %q", db, web)
	}
	if v := read(); v != "eins" {
		t.Errorf("the volume while held: %q", v)
	}
	e.h.backupRounds(ctx, &repoRow, time.Now().Add(time.Second))
	if n := list(); len(n) != 3 || n[0].Status != "ok" {
		t.Errorf("backup while held: %s", asJSON(n))
	}
	if cfgEdge, problems, _, _, err = e.h.buildEdgeConfig(ctx, e.h.loadEdgeSettings(ctx)); err != nil || len(cfgEdge.Routes) != 1 || !cfgEdge.Routes[0].Off {
		t.Errorf("edge while held: %v %+v %v", err, cfgEdge.Routes, problems)
	}
	if db := state("datenbank"); db != "exited no" {
		t.Errorf("after the backup: %q", db)
	}
	hold("active")
	if db, web := state("datenbank"), state("shop-web-1"); db != "running always" || web != "exited unless-stopped" {
		t.Errorf("active again: db %q, web %q", db, web)
	}
	hold("suspended")
	if db := state("datenbank"); db != "exited no" {
		t.Errorf("suspended: %q", db)
	}

	// The end: everything goes, the backups too.
	if code := e.shop.do("DELETE", "/cloud/tenants/"+ct.TenantId, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	e.h.waitBackground(t)
	e.h.cloudCleanups(ctx)
	if n := left(); len(n) > 0 {
		t.Errorf("left: %v", n)
	}
	if n, _ := e.db.ListCloudCleanups(ctx); len(n) > 0 {
		t.Errorf("cleanups: %+v", n)
	}
	target.mu.Lock()
	defer target.mu.Unlock()
	seen := false
	for n := range target.files {
		seen = seen || strings.HasPrefix(n, "/con10er-cloud-"+ct.TenantId+"/")
		if strings.Contains(n, "/data/") || strings.Contains(n, "/snapshots/") || strings.Contains(n, "/index/") {
			t.Errorf("backups after the end: %s", n)
		}
	}
	if !seen {
		t.Error("the customer had no repository of its own")
	}
}
