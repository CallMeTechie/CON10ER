package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
)

// Moving on two real hosts: CON10ER_TEST_CLOUD_SOCKET and _SOCKET2 are two
// Docker daemons with userns-remap, see scripts/test-cloud-docker.sh.
func TestCloudMoveWithDocker(t *testing.T) {
	sock, gateway, image := cloudDocker(t)
	sock2 := os.Getenv("CON10ER_TEST_CLOUD_SOCKET2")
	if sock2 == "" {
		t.Skip("CON10ER_TEST_CLOUD_SOCKET2 not set")
	}
	oldGrace := cloudLostGrace
	cloudLostGrace = 0
	t.Cleanup(func() { cloudLostGrace = oldGrace })
	alpine, whoami := image("ALPINE", "alpine:3.22"), image("WHOAMI", "traefik/whoami:latest")
	ctx := store.Unscoped(context.Background())
	e := newCloudTest(t, func(o *Options) {
		o.Logger = slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))
		o.Edge.ACMEDirectory = "http://127.0.0.1:1/directory"
		o.BackupPolicy = netguard.Policy{AllowPrivate: true}
		o.Files.HelperImage, o.BackupImage = alpine, image("RESTIC", "restic/restic:0.18.1")
	})
	socks := map[string]string{"env-one": sock, "env-two": sock2}
	raw := map[string]*client.Client{}
	stop := map[string]context.CancelFunc{}
	cfgs := map[string]agent.Config{}
	run := func(id string) {
		t.Helper()
		a, err := agent.New(cfgs[id])
		if err != nil {
			t.Fatal(err)
		}
		actx, cancel := context.WithCancel(ctx)
		stop[id] = cancel
		go func() { _ = a.Run(actx) }()
		waitFor(t, func() bool { return e.hub.Online(id) })
	}
	t.Cleanup(func() {
		for _, f := range stop {
			f()
		}
	})
	for _, id := range []string{"env-one", "env-two"} {
		c, err := client.New(client.WithHost("unix://" + socks[id]))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		raw[id] = c
		e.agentEnv(id)
		if err := e.hub.Register(id); err != nil {
			t.Fatal(err)
		}
		if err := e.db.SetEnrollToken(ctx, id, HashEnrollToken("tok-"+id), time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		cfgs[id] = agent.Config{ServerURL: e.srv.URL, DataDir: t.TempDir(), DockerHost: "unix://" + socks[id], Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			ReconnectBase: 50 * time.Millisecond}
		if _, err := agent.Enroll(ctx, cfgs[id], "tok-"+id, ""); err != nil {
			t.Fatal(err)
		}
		run(id)
		if id == "env-one" { // the second one comes when everything is in place
			if code, body := e.admin.keyed("POST", "/cloud/hosts", map[string]any{"environmentId": id, "maxStacks": 9}, ""); code != 201 {
				t.Fatalf("add host: %d %s", code, body)
			}
		}
	}

	// The operator's Docker and backup target, as in TestCloudWithDocker.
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
	rest := &httptest.Server{Listener: l, Config: &http.Server{Handler: &restRepo{files: map[string][]byte{}}, ReadHeaderTimeout: time.Minute}}
	rest.Start()
	t.Cleanup(rest.Close)
	var repo api.BackupRepository
	if code, body := e.admin.keyed("POST", "/backup-repositories", map[string]any{"name": "Cloud", "kind": "rest",
		"config": map[string]any{"restUrl": rest.URL + "/", "password": "repo password 12"}}, ""); code != 201 || json.Unmarshal([]byte(body), &repo) != nil {
		t.Fatalf("backup target: %d %s", code, body)
	}
	if err := e.db.SetSetting(ctx, settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}
	var set api.CloudSettings
	e.admin.do("GET", "/cloud/settings", nil, &set)
	set.AppDomain = "apps.example.net"
	if code := e.admin.do("PUT", "/cloud/settings", set, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}

	order := cloudOrder("lena")
	order.Plan = "team"
	ct, jana := e.order(t, order)
	bobT, bob := e.order(t, cloudOrder("bob"))
	pre, preB := store.CloudPrefix(ct.TenantId), store.CloudPrefix(bobT.TenantId)
	left := func(id string) []string {
		var out []string
		cs, _ := raw[id].ContainerList(ctx, client.ContainerListOptions{All: true})
		for _, c := range cs.Items {
			out = append(out, c.Names...)
		}
		ns, _ := raw[id].NetworkList(ctx, client.NetworkListOptions{})
		for _, n := range ns.Items {
			out = append(out, n.Name)
		}
		vs, _ := raw[id].VolumeList(ctx, client.VolumeListOptions{})
		for _, v := range vs.Items {
			out = append(out, v.Name)
		}
		return slices.DeleteFunc(out, func(n string) bool {
			n = strings.TrimPrefix(n, "/")
			return !strings.HasPrefix(n, pre) && !strings.HasPrefix(n, preB) && !anonymousVolume(n)
		})
	}
	t.Cleanup(func() { // also of a host whose agent is stopped
		for id, c := range raw {
			for _, n := range left(id) {
				if n, ok := strings.CutPrefix(n, "/"); ok {
					_, _ = c.ContainerRemove(ctx, n, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
				}
			}
			for _, n := range left(id) {
				_, _ = c.NetworkRemove(ctx, n, client.NetworkRemoveOptions{})
				_, _ = c.VolumeRemove(ctx, n, client.VolumeRemoveOptions{})
			}
		}
	})
	deploy := func(c *cl, name, text string) api.StackDetail {
		t.Helper()
		var st api.StackDetail
		if code := c.do("POST", "/environments/cloud/stacks", api.CreateStackRequest{Name: name, Compose: text}, &st); code != 201 {
			t.Fatalf("stack %s: %d", name, code)
		}
		code, body := c.keyed("POST", "/stacks/"+*st.Id+"/deploy", map[string]any{}, "")
		var o api.StackOperation
		if code != 202 || json.Unmarshal([]byte(body), &o) != nil {
			t.Fatalf("deploy %s: %d %s", name, code, body)
		}
		if o = waitOp(t, c, *st.Id, o); o.Status != api.StackOperationStatusSucceeded {
			t.Fatalf("deploy %s: %s", name, asJSON(o))
		}
		return st
	}
	sleep := "    command: [\"sleep\", \"100000\"]\n    init: true\n"
	shop := deploy(jana, "shop", "services:\n  init:\n    image: "+alpine+"\n    command: [\"sh\", \"-c\", \"echo x >>/data/laeufe\"]\n    volumes: [\"data:/data\"]\n"+
		"  db:\n    image: "+alpine+"\n    restart: always\n"+sleep+"    depends_on: {init: {condition: service_completed_successfully}}\n"+
		"    healthcheck: {test: [\"CMD\", \"test\", \"-f\", \"/data/laeufe\"], interval: 1s}\n    volumes: [\"data:/data\", \"/namenlos\"]\n"+
		"  web:\n    image: "+whoami+"\n    restart: unless-stopped\n    ports: [\"8080:80\"]\n    depends_on: {db: {condition: service_healthy}}\n"+
		"  pause:\n    image: "+alpine+"\n    restart: unless-stopped\n"+sleep+"volumes:\n  data: {}\n")
	// It uses the volume and the network of shop.
	blog := deploy(jana, "blog", "services:\n  leser:\n    image: "+alpine+"\n"+sleep+"    volumes: [\"fremd:/daten\"]\n    networks: [gemeinsam]\n"+
		"volumes:\n  fremd: {external: true, name: shop_data}\nnetworks:\n  gemeinsam: {external: true, name: shop_default}\n")
	// An image that no registry has.
	const secret = "registry.example.com/lena/geheim:1"
	docker := func(id string, args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, "docker", append([]string{"-H", "unix://" + socks[id]}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	docker("env-one", "tag", alpine, secret)
	sl, err := e.db.GetCloudSlot(ctx, shop.EnvironmentId)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.db.AddCloudImage(ctx, sl.EnvID, secret, docker("env-one", "image", "inspect", "-f", "{{.Id}}", secret), time.Now()); err != nil {
		t.Fatal(err)
	}
	geheim := deploy(jana, "geheim", "services:\n  app:\n    image: "+secret+"\n"+sleep)
	bobs := deploy(bob, "shop", "services:\n  db:\n    image: "+alpine+"\n    restart: always\n"+sleep+"    volumes: [\"data:/data\"]\nvolumes:\n  data: {}\n")
	// The customer stopped one service.
	if code := jana.do("POST", "/environments/"+sl.EnvID+"/containers/shop-pause-1/actions/stop", map[string]any{}, nil); code >= 300 {
		t.Fatalf("stop: %d", code)
	}
	docker("env-one", "exec", pre+"shop-db-1", "sh", "-c", `cd /data && mkdir -m 1711 leer && echo a >s && chown 1234:5678 s && chmod 4750 s && ln -s ../../etc l && ln s h &&
		mkfifo rohr && printf z >"zwei
zeilen" && head -c 20000000 /dev/urandom >gross && truncate -s 50M duenn && chown 1234:5678 . && touch -d 2001-02-03 s && (nc -lU /data/steckdose >/dev/null 2>&1 & sleep 1)
		echo auch >/namenlos/da`)
	docker("env-one", "exec", preB+"shop-db-1", "sh", "-c", "echo bob >/data/wert")
	const show = `cd /data && { find . ! -type s ! -type f -exec stat -c '%n %u:%g %a %F %h' {} +; find . -type f -exec stat -c '%n %u:%g %a %F %h %s %Y' {} +; } | grep -v '^\./laeufe ' | sort && sha256sum gross s && readlink l && cat /namenlos/da`
	tree := docker("env-one", "exec", pre+"shop-db-1", "sh", "-c", show)
	e.patch(t, bobT.TenantId, map[string]any{"state": "suspended"})
	e.h.holdNow(ctx, func() store.CloudSlot { s, _ := e.db.GetCloudSlot(ctx, bobs.EnvironmentId); return s }())

	if code, body := e.admin.keyed("POST", "/cloud/hosts", map[string]any{"environmentId": "env-two", "maxStacks": 9}, ""); code != 201 {
		t.Fatalf("add the second host: %d %s", code, body)
	}
	move := func(b api.CloudMoveStart) api.CloudMove {
		t.Helper()
		var mv api.CloudMove
		if code, body := e.admin.keyed("POST", "/cloud/moves", b, ""); code != 202 || json.Unmarshal([]byte(body), &mv) != nil {
			t.Fatalf("move: %d %s", code, body)
		}
		id := mv.Id
		for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var list []api.CloudMove
			e.admin.do("GET", "/cloud/moves", nil, &list)
			i := slices.IndexFunc(list, func(x api.CloudMove) bool { return x.Id == id })
			if i >= 0 && list[i].FinishedAt != nil {
				return list[i]
			}
		}
		t.Fatal("the move does not end")
		return mv
	}
	allMoved := func(what string, mv api.CloudMove) {
		t.Helper()
		for _, i := range mv.Items {
			if i.State != api.CloudMoveItemStateMoved {
				t.Errorf("%s: %s", what, asJSON(i))
			}
		}
		if t.Failed() {
			t.FailNow()
		}
	}
	state := func(id, name string) string {
		t.Helper()
		return docker(id, "inspect", "-f", "{{.State.Status}} {{.HostConfig.RestartPolicy.Name}}", name)
	}

	// A stack that brings another one along.
	mv := move(api.CloudMoveStart{Kind: api.CloudMoveKindStack, StackId: shop.Id})
	allMoved("shop", mv)
	if len(mv.Items) != 1 || mv.Items[0].Stacks != 2 {
		t.Errorf("shop and blog: %s", asJSON(mv))
	}
	if now := docker("env-two", "exec", pre+"shop-db-1", "sh", "-c", show); now != tree {
		t.Errorf("the data on the second host:\n%s\nwant\n%s", now, tree)
	}
	// getent asks like a program does; nslookup fails where the host has a search domain.
	if v := docker("env-two", "exec", pre+"blog-leser-1", "sh", "-c", "cat /daten/s && getent hosts db && echo netz"); !strings.Contains(v, "a") || !strings.Contains(v, "netz") {
		t.Errorf("blog: %s", v)
	}
	for name, want := range map[string]string{"shop-db-1": "running always", "shop-web-1": "running unless-stopped", "shop-pause-1": "created unless-stopped",
		"shop-init-1": "exited no", "blog-leser-1": "running no"} {
		if got := state("env-two", pre+name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	for _, n := range left("env-one") {
		if strings.Contains(n, pre+"shop") || strings.Contains(n, pre+"blog") || anonymousVolume(n) {
			t.Errorf("still on the first host: %s", n)
		}
	}
	if d := docker("env-two", "image", "inspect", "-f", "{{len .RepoDigests}}", alpine); d == "0" {
		t.Error("the image has lost its digest: updates are no longer found")
	}
	var sum []api.StackSummary
	jana.do("GET", "/environments/cloud/stacks", nil, &sum)
	if len(sum) != 3 {
		t.Errorf("the customer sees %s", asJSON(sum))
	}
	noHostSecrets(t, "stacks", asJSON(sum))
	through := func(host string) {
		t.Helper()
		cfg, problems, _, _, err := e.h.buildEdgeConfig(ctx, e.h.loadEdgeSettings(ctx))
		i := slices.IndexFunc(cfg.Routes, func(r edge.Route) bool { return strings.HasPrefix(r.Hostname, "shop-lena.") })
		if err != nil || i < 0 || cfg.Routes[i].Upkeep || cfg.Routes[i].Target.EnvID != host {
			t.Fatalf("edge: %v %+v %v", err, cfg.Routes, problems)
		}
		conn, err := edgeDialer{e.h}.DialTarget(ctx, cfg.Routes[i].Target)
		if err != nil {
			t.Fatalf("edge to the container: %v", err)
		}
		if out, err := httpOver(conn, "shop-lena.apps.example.net", "/"); err != nil || !strings.Contains(out, "Hostname:") {
			t.Errorf("through the agent: %v %q", err, out)
		}
	}
	through("env-two")
	// The customer goes on as before: nothing is made anew by the next deploy.
	before := docker("env-two", "inspect", "-f", "{{.Id}}", pre+"shop-db-1")
	code, body := jana.keyed("POST", "/stacks/"+*shop.Id+"/deploy", map[string]any{}, "")
	var o api.StackOperation
	if code != 202 || json.Unmarshal([]byte(body), &o) != nil {
		t.Fatalf("deploy after the move: %d %s", code, body)
	}
	if o = waitOp(t, jana, *shop.Id, o); o.Status != api.StackOperationStatusSucceeded {
		t.Errorf("deploy after the move: %s", asJSON(o))
	}
	if now := docker("env-two", "inspect", "-f", "{{.Id}}", pre+"shop-db-1"); now != before {
		t.Error("the next deploy makes the container anew")
	}

	// The rest of the host: an image without a registry and a suspended customer.
	one, two := "env-one", "env-two"
	allMoved("host", move(api.CloudMoveStart{Kind: api.CloudMoveKindHost, HostId: &one}))
	if got := state("env-two", pre+"geheim-app-1"); got != "running no" {
		t.Errorf("geheim: %s", got)
	}
	if got := state("env-two", preB+"shop-db-1"); !strings.HasPrefix(got, "created") {
		t.Errorf("bob is suspended: %s", got)
	}
	if n := left("env-one"); len(n) != 0 {
		t.Errorf("left on the first host: %v", n)
	}
	e.patch(t, bobT.TenantId, map[string]any{"state": "active"})
	bobSlot := func() store.CloudSlot {
		s, err := e.db.GetStack(ctx, *bobs.Id)
		if err != nil {
			t.Fatal(err)
		}
		x, err := e.db.GetCloudSlot(ctx, s.EnvironmentID)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	e.h.holdNow(ctx, bobSlot())
	if got := state("env-two", preB+"shop-db-1"); got != "running always" {
		t.Errorf("bob is back: %s", got)
	}
	if v := docker("env-two", "exec", preB+"shop-db-1", "cat", "/data/wert"); v != "bob" {
		t.Errorf("bob's data: %q", v)
	}
	if code := e.admin.do("DELETE", "/cloud/hosts/env-one", nil, nil); code != 204 {
		t.Errorf("the empty host: %d", code)
	}
	if code, body := e.admin.keyed("POST", "/cloud/hosts", map[string]any{"environmentId": "env-one", "maxStacks": 9}, ""); code != 201 {
		t.Fatalf("add it again: %d %s", code, body)
	}

	// The second host is lost after a backup.
	repoRow, err := e.db.GetBackupRepository(ctx, repo.Id)
	if err != nil {
		t.Fatal(err)
	}
	e.h.backupRounds(ctx, &repoRow, time.Now().Add(time.Second))
	docker("env-two", "exec", pre+"shop-db-1", "sh", "-c", "echo neuer >/data/s")
	stop["env-two"]()
	waitFor(t, func() bool { return !e.hub.Online("env-two") })
	mv = move(api.CloudMoveStart{Kind: api.CloudMoveKindLost, HostId: &two})
	for _, i := range mv.Items {
		// Its image was only on the host.
		lost := strings.HasSuffix(i.Label, "/ geheim")
		if lost && deref(i.Code) != "image" || !lost && i.State != api.CloudMoveItemStateMoved {
			t.Fatalf("lost: %s", asJSON(i))
		}
	}
	if v := docker("env-one", "exec", pre+"shop-db-1", "cat", "/data/s"); v != "a" {
		t.Errorf("from the backup: %q", v)
	}
	if got := state("env-one", pre+"blog-leser-1"); got != "running no" {
		t.Errorf("blog: %s", got)
	}
	through("env-one")
	run("env-two")
	e.h.cloudCleanups(ctx)
	for _, n := range left("env-two") {
		if strings.HasPrefix(n, "/") && !strings.Contains(n, "geheim") {
			t.Errorf("still a container on the lost host: %s", n)
		}
	}
	if v := docker("env-two", "volume", "ls", "-q"); !strings.Contains(v, pre+"shop_data") {
		t.Errorf("the newer data is gone: %s", v)
	}
	var ov api.CloudHostOverview
	e.admin.do("GET", "/cloud/hosts", nil, &ov)
	if ov.Leftovers == nil || len(*ov.Leftovers) != 2 {
		t.Fatalf("left over: %s", asJSON(ov.Leftovers))
	}
	for _, x := range *ov.Leftovers {
		if code := e.admin.do("DELETE", "/cloud/leftovers/"+x.Id, nil, nil); code != 204 {
			t.Errorf("delete: %d", code)
		}
	}
	if n := left("env-two"); len(n) != 2 || !strings.Contains(strings.Join(n, " "), "/"+pre+"geheim-app-1") {
		t.Errorf("on the lost host: %v", n)
	}
	allMoved("last", move(api.CloudMoveStart{Kind: api.CloudMoveKindStack, StackId: geheim.Id}))
	if l, _ := e.db.ListCloudCleanups(ctx); len(l) != 0 {
		t.Errorf("removals: %+v", l)
	}
	_ = blog
}
