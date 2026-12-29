package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

// moveCloud is a CON10ER Cloud whose hosts can take over stacks: compose and
// the helpers with the data are fakes. The data of a volume is a string.
type moveCloud struct {
	*stackCloud
	t    *testing.T
	mu   sync.Mutex
	data map[string]string // host/volume
	// at runs before a step of compose or a helper: "host up", "host pack",
	// "host unpack", "host list". An error breaks the step.
	at    func(step string) error
	steps []string
	next  func(*client.Client, *backup.ContainerExecutor) restic.Executor // restic itself
	lies  bool                                                            // the copy is not like the original
}

func newMoveCloud(t *testing.T, places ...int) *moveCloud {
	t.Helper()
	oldMax, oldEvery := cloudReadyMax, cloudReadyEvery
	cloudReadyMax, cloudReadyEvery = 3*time.Second, 5*time.Millisecond
	oldGrace := cloudLostGrace
	cloudLostGrace = 0
	t.Cleanup(func() { cloudReadyMax, cloudReadyEvery, cloudLostGrace = oldMax, oldEvery, oldGrace })
	m := &moveCloud{t: t, data: map[string]string{}}
	m.stackCloud = newStackCloudWith(t, func(o *Options) {
		o.Cloud.Compose = m.compose
		o.BackupExecutor = func(c *client.Client, ex *backup.ContainerExecutor) restic.Executor { return moveExec{m, c, ex} }
		o.SocketDir = t.TempDir()
	}, places...)
	for id, d := range m.hosts {
		d.imageID = "sha256:" + strings.Repeat("a", 64)
		d.made, d.labels = map[string]string{}, map[string]map[string]string{}
		d.name = "#" + id
	}
	return m
}

func (m *moveCloud) set(at func(step string) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.at = at
}

func (m *moveCloud) step(host, what string) error {
	m.mu.Lock()
	s := host + " " + what
	m.steps = append(m.steps, s)
	at := m.at
	m.mu.Unlock()
	if at != nil {
		return at(s)
	}
	return nil
}

// deployed gives a customer a running stack on a host.
func (m *moveCloud) deployed(c *cl, name, content string) (store.Stack, store.CloudSlot) {
	m.t.Helper()
	st, code, er := m.stack(m.t, c, name)
	if code != 201 {
		m.t.Fatalf("stack %s: %d %+v", name, code, er)
	}
	ctx := store.Unscoped(context.Background())
	if _, err := m.db.AddStackRevision(ctx, store.StackRevision{StackID: *st.Id, Compose: cloudCompose, CreatedAt: time.Now(), CreatedBy: "t"}); err != nil {
		m.t.Fatal(err)
	}
	sl := m.slot(m.t, st.EnvironmentId)
	d := m.hosts[sl.HostEnvID]
	d.add(sl.Prefix, name)
	d.do(func() {
		web := sl.Prefix + name + "-web-1"
		d.containers[web][composeNumberLabel] = "1"
		if d.usesImage == nil {
			d.usesImage = map[string]string{}
		}
		d.usesImage[web] = d.imageID
		d.made[sl.Prefix+name+"_data"] = d.name
	})
	m.mu.Lock()
	m.data[sl.HostEnvID+"/"+name+"_data"] = content
	m.mu.Unlock()
	s, err := m.db.GetStack(ctx, *st.Id)
	if err != nil {
		m.t.Fatal(err)
	}
	return s, sl
}

// compose plays docker compose on the target.
func (m *moveCloud) compose(_ context.Context, host, engine string, p compose.Project, args ...string) error {
	if !strings.HasPrefix(engine, "unix://") || p.Prefix == "" {
		return errors.New("compose without a socket or prefix")
	}
	if args[0] == "pull" {
		return m.step(host, "pull "+p.Name)
	}
	create := slices.Contains(args, "--no-start")
	what := "up"
	if create {
		what = "create"
	}
	if err := m.step(host, what+" "+p.Name); err != nil {
		return err
	}
	d := m.hosts[host]
	d.do(func() {
		web, vol := p.Prefix+p.Name+"-web-1", p.Prefix+p.Name+"_data"
		if d.containers[web] == nil {
			d.containers[web] = map[string]string{"com.docker.compose.project": p.Prefix + p.Name, "com.docker.compose.service": "web", composeNumberLabel: "1"}
			d.setState(web, "created")
			if d.usesImage == nil {
				d.usesImage = map[string]string{}
			}
			d.usesImage[web] = d.imageID
			d.volumes[vol], d.networks[p.Prefix+p.Name+"_default"] = true, true
			if d.made[vol] == "" {
				d.made[vol] = d.name
			}
		}
		if !create {
			d.setState(web, "running")
			if d.exits[web] {
				d.setState(web, "exited")
			}
		}
	})
	return nil
}

type moveExec struct {
	m  *moveCloud
	c  *client.Client
	ex *backup.ContainerExecutor
}

func (e moveExec) Execute(ctx context.Context, cmd restic.Command) (int, error) {
	m := e.m
	if len(e.ex.Mounts) == 0 || len(e.ex.Entrypoint) < 3 && e.ex.Entrypoint[0] != "tar" {
		return m.next(e.c, e.ex).Execute(ctx, cmd)
	}
	host := ""
	dirs := map[string]string{} // folder → host/volume
	for _, mt := range e.ex.Mounts {
		v, err := e.c.VolumeInspect(ctx, mt.Source, client.VolumeInspectOptions{})
		if err != nil {
			return -1, err
		}
		_, host, _ = strings.Cut(v.Volume.CreatedAt, "#")
		dirs[path.Base(mt.Target)] = host + "/" + mt.Source
	}
	read := func() string {
		m.mu.Lock()
		defer m.mu.Unlock()
		out := map[string]string{}
		for d, v := range dirs {
			out[d] = m.data[v]
		}
		return asJSON(out)
	}
	script := strings.Join(e.ex.Entrypoint, " ")
	fail := func(what string) (int, error) {
		if err := m.step(host, what); err != nil {
			_, _ = io.WriteString(cmd.Stderr, err.Error())
			return 1, nil
		}
		return 0, nil
	}
	switch {
	case strings.Contains(script, cloudScan):
		_, _ = io.WriteString(cmd.Stdout, "3 100\n")
	case strings.Contains(script, cloudMovePack), e.ex.Entrypoint[0] == "tar":
		data := read()
		_, _ = io.WriteString(cmd.Stdout, data[:len(data)/2])
		if code, err := fail("pack"); code != 0 {
			return code, err
		}
		_, _ = io.WriteString(cmd.Stdout, data[len(data)/2:])
	case strings.Contains(script, cloudMoveUnpack), strings.Contains(script, cloudUnpack):
		if e.ex.Mounts[0].ReadOnly {
			m.t.Error("unpacking into a volume for reading")
		}
		var raw []byte
		var err error
		if strings.Contains(script, cloudUnpack) {
			raw, err = io.ReadAll(cmd.Stdin)
		} else {
			for {
				var n int
				if _, err = fmt.Fscanf(cmd.Stdin, "%d\n", &n); err != nil || n == 0 {
					break
				}
				b := make([]byte, n)
				if _, err = io.ReadFull(cmd.Stdin, b); err != nil {
					break
				}
				raw = append(raw, b...)
			}
		}
		if err != nil {
			return -1, err
		}
		if code, err := fail("unpack"); code != 0 {
			return code, err
		}
		var in map[string]string
		if err := json.Unmarshal(raw, &in); err != nil {
			return -1, err
		}
		m.mu.Lock()
		for d, v := range dirs {
			m.data[v] = in[d]
			if m.lies {
				m.data[v] += "?"
			}
		}
		m.mu.Unlock()
	case strings.Contains(script, cloudMoveList):
		if code, err := fail("list"); code != 0 {
			return code, err
		}
		_, _ = io.WriteString(cmd.Stdout, read())
	default:
		return -1, fmt.Errorf("unknown helper %q", script)
	}
	return 0, nil
}

// move starts a move and waits for its end.
func (m *moveCloud) move(body api.CloudMoveStart) api.CloudMove {
	m.t.Helper()
	mv := m.start(body)
	return m.wait(mv.Id)
}

func (m *moveCloud) start(body api.CloudMoveStart) api.CloudMove {
	m.t.Helper()
	code, raw := m.admin.keyed("POST", "/cloud/moves", body, "")
	var mv api.CloudMove
	if code != 202 || json.Unmarshal([]byte(raw), &mv) != nil {
		m.t.Fatalf("move: %d %s", code, raw)
	}
	return mv
}

func (m *moveCloud) wait(id string) api.CloudMove {
	m.t.Helper()
	var out api.CloudMove
	waitFor(m.t, func() bool {
		var list []api.CloudMove
		if code := m.admin.do("GET", "/cloud/moves", nil, &list); code != 200 {
			m.t.Fatalf("moves: %d", code)
		}
		i := slices.IndexFunc(list, func(x api.CloudMove) bool { return x.Id == id })
		if i < 0 {
			m.t.Fatal("the move is gone")
		}
		out = list[i]
		return out.FinishedAt != nil
	})
	m.h.moves().mu.Lock()
	n := len(m.h.moves().active)
	m.h.moves().mu.Unlock()
	if n != 0 {
		m.t.Errorf("still on the way: %d", n)
	}
	return out
}

func (m *moveCloud) codes(mv api.CloudMove) string {
	out := []string{}
	for _, i := range mv.Items {
		out = append(out, strings.TrimSuffix(string(i.State)+":"+deref(i.Code), ":"))
	}
	return strings.Join(out, " ")
}

func (m *moveCloud) content(host, volume string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data[host+"/"+volume]
}

func (m *moveCloud) hostOf(id string) (string, store.CloudSlot) {
	m.t.Helper()
	s, err := m.db.GetStack(store.Unscoped(context.Background()), id)
	if err != nil {
		m.t.Fatal(err)
	}
	sl := m.slot(m.t, s.EnvironmentID)
	return sl.HostEnvID, sl
}

func other(host string) string {
	if host == "env-cloudhost-1" {
		return "env-cloudhost-2"
	}
	return "env-cloudhost-1"
}

// running counts the running containers of a name on all hosts.
func (m *moveCloud) running(name string) (n int) {
	for _, d := range m.hosts {
		d.do(func() {
			if d.containers[name] != nil && d.stateOf(name) == "running" {
				n++
			}
		})
	}
	return n
}

func TestCloudMoveStack(t *testing.T) {
	m := newMoveCloud(t, 5, 5)
	ctx := store.Unscoped(context.Background())
	_, jana := m.order(t, cloudOrder("lena"))
	s, sl := m.deployed(jana, "shop", "eins")
	// Everything that hangs on the place.
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := m.db.ExecContext(ctx, sqlFor(m.db, q), args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.db.CreateProxyRoute(ctx, store.ProxyRoute{ID: "r1", EnvironmentID: sl.EnvID, Kind: "http", Hostname: "shop.example.org", TargetKind: "service",
		TargetProject: "shop", TargetService: "web", TargetPort: 80, Enabled: true, RouteLogin: true}); err != nil {
		t.Fatal(err)
	}
	if code := jana.do("PUT", "/environments/"+sl.EnvID+"/compose-projects/shop/group", map[string]any{"name": "Laden"}, nil); code >= 300 {
		t.Fatalf("group: %d", code)
	}
	exec(`INSERT INTO schedules (id, name, job_type, environment_id, target, cron, created_by, created_at, updated_at) VALUES ('s1', 'n', 'stack_update', ?, ?, '0 3 * * *', 'j', 1, 1)`,
		sl.EnvID, `{"stackId":"`+s.ID+`"}`)
	exec(`INSERT INTO cloud_backups (id, stack_id, tenant_id, repository_id, snapshot_id, status, created_at) VALUES ('b1', ?, ?, 'repo', 'snap', 'ok', 1)`, s.ID, sl.TenantID)

	// During the move: maintenance, nothing else, and never two at once.
	name := sl.Prefix + "shop-web-1"
	src, dst := m.hosts[sl.HostEnvID], m.hosts[other(sl.HostEnvID)]
	m.set(func(step string) error {
		if n := m.running(name); n > 1 {
			t.Errorf("%s: %d running", step, n)
		}
		var list []api.StackSummary
		if code := jana.do("GET", "/environments/cloud/stacks", nil, &list); code != 200 || len(list) != 1 || deref(list[0].Hold) != api.StackHoldMaintenance {
			t.Errorf("%s: the customer sees %d %s", step, code, asJSON(list))
		}
		noHostSecrets(t, "stacks", asJSON(list))
		for _, x := range []struct {
			method, path string
			body         any
		}{
			{"POST", "/stacks/" + s.ID + "/deploy", map[string]any{}},
			{"POST", "/stacks/" + s.ID + "/actions/start", map[string]any{}},
			{"DELETE", "/stacks/" + s.ID, nil},
			{"POST", "/environments/" + sl.EnvID + "/containers/shop-web-1/actions/start", map[string]any{}},
			{"DELETE", "/environments/" + sl.EnvID + "/volumes/shop_data", nil},
		} {
			code, body := jana.keyed(x.method, x.path, x.body, "")
			if code != 409 || !strings.Contains(body, "Wartung läuft") {
				t.Errorf("%s: %s %s: %d %s", step, x.method, x.path, code, body)
			}
			noHostSecrets(t, x.path, body)
		}
		return nil
	})
	// The place on the target must not show a second one.
	mv := m.move(api.CloudMoveStart{Kind: api.CloudMoveKindStack, StackId: &s.ID})
	if got := m.codes(mv); got != "moved" {
		t.Fatalf("move: %s %s", got, asJSON(mv))
	}
	host, now := m.hostOf(s.ID)
	if host != other(sl.HostEnvID) || !slices.Contains(m.steps, host+" create shop") || !slices.Contains(m.steps, host+" unpack") || !slices.Contains(m.steps, host+" up shop") {
		t.Errorf("on %s, steps %v", host, m.steps)
	}
	if got := m.content(host, "shop_data"); got != "eins" {
		t.Errorf("data: %q", got)
	}
	if left := src.left(sl.Prefix); len(left) != 0 {
		t.Errorf("left on the source: %v", left)
	}
	if got := dst.is(name); got != "running unless-stopped" {
		t.Errorf("on the target: %s", got)
	}
	// All of it followed, and the old place is gone.
	r, err := m.db.GetProxyRoute(ctx, "r1")
	if err != nil || r.EnvironmentID != now.EnvID || !r.RouteLogin {
		t.Errorf("route: %v %+v", err, r)
	}
	var sum []api.StackSummary
	jana.do("GET", "/environments/cloud/stacks", nil, &sum)
	if len(sum) != 1 || sum[0].Group == nil || sum[0].Group.Name != "Laden" || sum[0].Hold != nil || sum[0].LastBackupAt == nil || deref(sum[0].Domain) != "shop.example.org" {
		t.Errorf("stack after the move: %s", asJSON(sum))
	}
	if x, err := m.db.GetSchedule(ctx, "s1"); err != nil || x.EnvironmentID != now.EnvID {
		t.Errorf("schedule: %v %+v", err, x)
	}
	if _, err := m.db.GetEnvironment(ctx, sl.EnvID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the old place: %v", err)
	}
	if m.h.slotOf(sl.EnvID) != nil || m.h.slotOf(now.EnvID) == nil {
		t.Error("places are not connected as they should be")
	}
	if l, _ := m.db.ListCloudCleanups(ctx); len(l) != 0 {
		t.Errorf("removals left: %+v", l)
	}

	// The operator has one entry and one notice; the customer has none.
	count := func(path, what string) int {
		_, body := m.admin.keyed("GET", path, nil, "")
		return strings.Count(body, what)
	}
	if n := count("/audit?limit=200", `"cloud.move`); n != 1 {
		t.Errorf("%d entries in the audit log", n)
	}
	if n := count("/auth/me/notices", `"event":"move_`); n != 1 {
		t.Errorf("%d notices", n)
	}
	for _, p := range []string{"/audit?limit=200", "/auth/me/notices", "/jobs", "/stacks/" + s.ID + "/operations"} {
		_, body := jana.keyed("GET", p, nil, "")
		noHostSecrets(t, p, body)
		if strings.Contains(body, "cloud.move") || strings.Contains(body, "Umzug") || strings.Contains(body, "target") {
			t.Errorf("%s tells the customer: %s", p, body)
		}
	}
	for _, p := range []string{"/cloud/moves", "/cloud/hosts/env-cloudhost-1/stacks"} {
		if code := jana.do("GET", p, nil, nil); code != 403 {
			t.Errorf("customer on %s: %d", p, code)
		}
	}
	if code := jana.do("POST", "/cloud/moves", api.CloudMoveStart{Kind: api.CloudMoveKindStack, StackId: &s.ID}, nil); code != 403 {
		t.Errorf("customer starts a move: %d", code)
	}
}

// Whatever step fails, the stack goes on where it was with its data, and
// nothing of it stays on the target.
func TestCloudMoveFails(t *testing.T) {
	m := newMoveCloud(t, 5, 5)
	ctx := store.Unscoped(context.Background())
	_, jana := m.order(t, cloudOrder("lena"))
	s, sl := m.deployed(jana, "shop", "eins")
	name, to := sl.Prefix+"shop-web-1", other(sl.HostEnvID)
	src, dst := m.hosts[sl.HostEnvID], m.hosts[to]
	broken := errors.New("kaputt")
	at := func(step string) func() {
		return func() {
			m.set(func(s string) error {
				if n := m.running(name); n > 1 {
					t.Errorf("%s: %d running", s, n)
				}
				if s == step {
					return broken
				}
				return nil
			})
		}
	}
	for _, tc := range []struct {
		name, code string
		set        func()
		reset      func()
	}{
		{"no place", "no_place", func() { _ = m.db.UpdateCloudHost(ctx, to, 5, true) }, func() { _ = m.db.UpdateCloudHost(ctx, to, 5, false) }},
		{"no disk", "no_disk", func() {
			m.h.opts.Cloud.Disk = func(string) (uint64, uint64, bool) { return 1 << 20, 100 << 30, true }
		}, func() { m.h.opts.Cloud.Disk = nil }},
		{"name taken", "names_taken", func() { dst.do(func() { dst.volumes[sl.Prefix+"shop_data"] = true }) },
			func() { dst.do(func() { delete(dst.volumes, sl.Prefix+"shop_data") }) }},
		{"image", "image", func() { dst.do(func() { dst.imageID = "" }) }, func() { dst.do(func() { dst.imageID = src.imageID }) }},
		{"create", "create", at(to + " create shop"), nil},
		{"stop", "stop", func() { src.do(func() { src.broken = true }) }, func() { src.do(func() { src.broken = false }) }},
		{"pack", "copy", at(sl.HostEnvID + " pack"), nil},
		{"unpack", "copy", at(to + " unpack"), nil},
		{"list", "copy", at(to + " list"), nil},
		{"compare", "compare", func() { m.lies = true }, func() { m.lies = false }},
		{"start", "not_ready", at(to + " up shop"), nil},
		{"not ready", "not_ready", func() { dst.do(func() { dst.exits = map[string]bool{name: true} }) }, func() { dst.do(func() { dst.exits = nil }) }},
		{"source runs again", "changed", func() {
			m.set(func(s string) error {
				if s == to+" up shop" {
					src.do(func() { src.setState(name, "running") })
				}
				return nil
			})
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.t = t
			tc.set()
			mv := m.move(api.CloudMoveStart{Kind: api.CloudMoveKindStack, StackId: &s.ID})
			m.set(nil)
			if tc.reset != nil {
				tc.reset()
			}
			if got := m.codes(mv); got != "failed:"+tc.code {
				t.Errorf("ended as %s: %s", got, asJSON(mv))
			}
			m.holds()
			if got := src.is(name); got != "running unless-stopped" {
				t.Errorf("on the source: %s", got)
			}
			if host, _ := m.hostOf(s.ID); host != sl.HostEnvID || m.content(host, "shop_data") != "eins" {
				t.Errorf("on %s with %q", host, m.content(host, "shop_data"))
			}
			if left := dst.left(sl.Prefix); len(left) != 0 {
				t.Errorf("left on the target: %v", left)
			}
			if l, _ := m.db.ListCloudHolds(ctx, ""); len(l) != 0 {
				t.Errorf("holds: %+v", l)
			}
			if slots, _ := m.db.ListCloudSlots(ctx, sl.TenantID); len(slots) != 1 {
				t.Errorf("places: %+v", slots)
			}
			if m.h.ops.busy(s.ID) {
				t.Error("the stack is still busy")
			}
		})
	}
	m.t = t
	// And then it works.
	if got := m.codes(m.move(api.CloudMoveStart{Kind: api.CloudMoveKindStack, StackId: &s.ID, TargetHostId: &to})); got != "moved" {
		t.Errorf("after all: %s", got)
	}
}

// forget ends the server of a test the hard way: what is in memory is
// gone, what the journal says stays. It returns when the work stood still.
func (m *moveCloud) forget() {
	mo := m.h.moves()
	mo.mu.Lock()
	mo.active, mo.runs = nil, nil
	mo.mu.Unlock()
	m.h.ops.mu.Lock()
	m.h.ops.live = nil
	m.h.ops.mu.Unlock()
}

// The server stops at every step: after the restart exactly one copy runs, no
// data is lost and the move comes to its end.
func TestCloudMoveRestart(t *testing.T) {
	for _, step := range []string{"create shop", "pack", "unpack", "list", "up shop", "ready"} {
		t.Run(step, func(t *testing.T) {
			m := newMoveCloud(t, 5, 5)
			ctx := store.Unscoped(context.Background())
			_, jana := m.order(t, cloudOrder("lena"))
			s, sl := m.deployed(jana, "shop", "eins")
			name, to := sl.Prefix+"shop-web-1", other(sl.HostEnvID)
			src, dst := m.hosts[sl.HostEnvID], m.hosts[to]
			// The step never returns to the server that asked for it.
			reached, gone := make(chan struct{}), make(chan struct{})
			t.Cleanup(func() { close(gone) })
			var once sync.Once
			stop := func() {
				once.Do(func() {
					close(reached)
					<-gone
				})
			}
			m.set(func(s string) error {
				if strings.HasSuffix(s, " "+step) {
					stop()
					return errors.New("the server is gone")
				}
				return nil
			})
			if step == "ready" { // it runs there already
				m.set(nil)
				dst.do(func() {
					dst.onInspect = func(string) {
						if m.running(name) == 1 {
							dst.do(func() { dst.onInspect = nil })
							stop()
						}
					}
				})
			}
			mv := m.start(api.CloudMoveStart{Kind: api.CloudMoveKindStack, StackId: &s.ID})
			<-reached
			m.set(nil)
			m.forget()

			// Up again: the stacks are out of reach at once.
			m.h.recallMoves()
			if !m.h.moves().stack(s.ID) || !m.h.ops.busy(s.ID) {
				t.Error("the stack is within reach of others")
			}
			if code, body := jana.keyed("POST", "/stacks/"+s.ID+"/deploy", map[string]any{}, ""); code != 409 {
				t.Errorf("deploy: %d %s", code, body)
			}
			// While the target does not answer nothing starts if it may run there.
			dst.set(false)
			items, err := m.db.ActiveCloudMoveItems(ctx)
			if err != nil || len(items) != 1 {
				t.Fatalf("journal: %v %+v", err, items)
			}
			if items[0].Phase == store.CloudMoveStart {
				m.h.goMove(mv.Id)
				time.Sleep(100 * time.Millisecond)
				m.holds()
				if n := func() (n int) {
					src.do(func() {
						if src.stateOf(name) == "running" {
							n++
						}
					})
					return n
				}(); n != 0 {
					t.Error("the source started while the target may run")
				}
				dst.set(true)
				m.forget() // rather than wait for the next try
				m.h.recallMoves()
			}
			dst.set(true)
			m.h.goMove(mv.Id)
			end := m.wait(mv.Id)
			if got := m.codes(end); got != "moved" {
				t.Errorf("ended as %s", asJSON(end))
			}
			if n := m.running(name); n != 1 {
				t.Errorf("%d running", n)
			}
			host, _ := m.hostOf(s.ID)
			if m.content(host, "shop_data") != "eins" || host != to {
				t.Errorf("on %s with %q", host, m.content(host, "shop_data"))
			}
			if left := src.left(sl.Prefix); len(left) != 0 {
				t.Errorf("left on the source: %v", left)
			}
		})
	}
}

// Stacks that share a volume or a network go together or not at all.
func TestCloudMoveTogether(t *testing.T) {
	m := newMoveCloud(t, 9, 2)
	_, jana := m.order(t, cloudOrder("lena"))
	shop, sl := m.deployed(jana, "shop", "eins")
	if err := m.db.UpdateCloudHost(context.Background(), other(sl.HostEnvID), 2, true); err != nil {
		t.Fatal(err)
	}
	blog, _ := m.deployed(jana, "blog", "zwei")
	alone, _ := m.deployed(jana, "alone", "drei")
	if err := m.db.UpdateCloudHost(context.Background(), other(sl.HostEnvID), 1, false); err != nil {
		t.Fatal(err)
	}
	src := m.hosts[sl.HostEnvID]
	src.do(func() { src.uses = map[string]string{sl.Prefix + "blog-web-1": sl.Prefix + "shop_data"} })
	var info api.CloudHostStacks
	if code := m.admin.do("GET", "/cloud/hosts/"+sl.HostEnvID+"/stacks", nil, &info); code != 200 || len(info.Stacks) != 3 {
		t.Fatalf("stacks of the host: %d %s", code, asJSON(info))
	}
	for _, x := range info.Stacks {
		if want := map[string]string{"shop": "blog", "blog": "shop", "alone": ""}[x.Name]; strings.Join(x.With, " ") != want {
			t.Errorf("%s moves with %v", x.Name, x.With)
		}
	}
	// There is one place for the two: neither goes.
	if got := m.codes(m.move(api.CloudMoveStart{Kind: api.CloudMoveKindStack, StackId: &blog.ID})); got != "failed:no_place" {
		t.Errorf("two for one place: %s", got)
	}
	if err := m.db.UpdateCloudHost(context.Background(), other(sl.HostEnvID), 2, false); err != nil {
		t.Fatal(err)
	}
	mv := m.move(api.CloudMoveStart{Kind: api.CloudMoveKindStack, StackId: &blog.ID})
	if got := m.codes(mv); got != "moved" || mv.Items[0].Stacks != 2 {
		t.Fatalf("together: %s", asJSON(mv))
	}
	a, _ := m.hostOf(shop.ID)
	b, _ := m.hostOf(blog.ID)
	c, _ := m.hostOf(alone.ID)
	if a != b || a == c || m.content(a, "shop_data") != "eins" || m.content(a, "blog_data") != "zwei" {
		t.Errorf("shop on %s, blog on %s, alone on %s", a, b, c)
	}
}

// All of a host: what works moves, the rest is listed, and then the host can go.
func TestCloudMoveHost(t *testing.T) {
	m := newMoveCloud(t, 9, 9)
	ctx := store.Unscoped(context.Background())
	if err := m.db.UpdateCloudHost(ctx, "env-cloudhost-2", 9, true); err != nil {
		t.Fatal(err)
	}
	lena, jana := m.order(t, cloudOrder("lena"))
	_, bob := m.order(t, cloudOrder("bob"))
	shop, sl := m.deployed(jana, "shop", "eins")
	_, _ = m.deployed(jana, "blog", "zwei")
	other, slB := m.deployed(bob, "shop", "drei")
	src, dst := m.hosts["env-cloudhost-1"], m.hosts["env-cloudhost-2"]
	src.do(func() { src.volumes[sl.Prefix+"alt_data"], src.made[sl.Prefix+"alt_data"] = true, src.name }) // of a stack deleted long ago
	m.data["env-cloudhost-1/alt_data"] = "alt"
	if err := m.db.UpdateCloudHost(ctx, "env-cloudhost-2", 9, false); err != nil {
		t.Fatal(err)
	}
	// Lena is suspended: her stacks stand still before and after.
	m.patch(t, lena.TenantId, map[string]any{"state": "suspended"})
	m.holds()
	m.set(func(s string) error {
		if s == "env-cloudhost-2 create blog" {
			return errors.New("kaputt")
		}
		return nil
	})
	host := "env-cloudhost-1"
	mv := m.move(api.CloudMoveStart{Kind: api.CloudMoveKindHost, HostId: &host})
	m.set(nil)
	if got := m.codes(mv); strings.Count(got, "moved") != 3 || strings.Count(got, "failed:create") != 1 {
		t.Fatalf("host: %s", asJSON(mv))
	}
	if m.content("env-cloudhost-2", "alt_data") != "alt" {
		t.Error("the volume without a stack is lost")
	}
	if got := dst.is(slB.Prefix + "shop-web-1"); got != "running unless-stopped" {
		t.Errorf("bob: %s", got)
	}
	if got := dst.is(sl.Prefix + "shop-web-1"); !strings.HasPrefix(got, "created") {
		t.Errorf("lena is suspended, but: %s", got)
	}
	m.holds()
	if got := dst.is(sl.Prefix + "shop-web-1"); got != "created no" {
		t.Errorf("held: %s", got)
	}
	if code := m.admin.do("DELETE", "/cloud/hosts/env-cloudhost-1", nil, nil); code != 409 {
		t.Errorf("a host with a stack goes: %d", code)
	}
	if got := m.codes(m.move(api.CloudMoveStart{Kind: api.CloudMoveKindHost, HostId: &host})); got != "moved" {
		t.Errorf("once more: %s", got)
	}
	m.patch(t, lena.TenantId, map[string]any{"state": "active"})
	m.holds()
	for _, n := range []string{"shop-web-1", "blog-web-1"} {
		if got := dst.is(sl.Prefix + n); got != "running unless-stopped" {
			t.Errorf("%s after the hold: %s", n, got)
		}
	}
	if left := append(src.left(sl.Prefix), src.left(slB.Prefix)...); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	if code := m.admin.do("DELETE", "/cloud/hosts/env-cloudhost-1", nil, nil); code != 204 {
		t.Errorf("the empty host stays: %d", code)
	}
	for _, id := range []string{shop.ID, other.ID} {
		if h, _ := m.hostOf(id); h != "env-cloudhost-2" {
			t.Errorf("on %s", h)
		}
	}
}

// The operator ends a move: the stack at work goes back, the others stay.
func TestCloudMoveCancel(t *testing.T) {
	m := newMoveCloud(t, 9, 9)
	ctx := store.Unscoped(context.Background())
	if err := m.db.UpdateCloudHost(ctx, "env-cloudhost-2", 9, true); err != nil {
		t.Fatal(err)
	}
	_, jana := m.order(t, cloudOrder("lena"))
	_, sl := m.deployed(jana, "shop", "eins")
	_, _ = m.deployed(jana, "blog", "zwei")
	if err := m.db.UpdateCloudHost(ctx, "env-cloudhost-2", 9, false); err != nil {
		t.Fatal(err)
	}
	host := "env-cloudhost-1"
	at, goOn := make(chan struct{}), make(chan struct{})
	var once sync.Once
	m.set(func(s string) error {
		if strings.HasSuffix(s, " unpack") {
			once.Do(func() { close(at); <-goOn })
		}
		return nil
	})
	mv := m.start(api.CloudMoveStart{Kind: api.CloudMoveKindHost, HostId: &host})
	<-at
	if code := m.admin.do("POST", "/cloud/moves", api.CloudMoveStart{Kind: api.CloudMoveKindHost, HostId: &host}, nil); code != 409 {
		t.Errorf("a second move from the host: %d", code)
	}
	if code := m.admin.do("POST", "/cloud/moves/"+mv.Id+"/cancel", nil, nil); code != 200 {
		t.Fatalf("cancel: %d", code)
	}
	close(goOn)
	end := m.wait(mv.Id)
	if end.Status != api.CloudMoveStatusCanceled || m.codes(end) != "failed:canceled skipped:canceled" {
		t.Errorf("ended as %s", asJSON(end))
	}
	for _, n := range []string{"shop-web-1", "blog-web-1"} {
		if got := m.hosts[host].is(sl.Prefix + n); got != "running unless-stopped" {
			t.Errorf("%s: %s", n, got)
		}
	}
	if left := m.hosts["env-cloudhost-2"].left(sl.Prefix); len(left) != 0 {
		t.Errorf("left on the target: %v", left)
	}
	if code := m.admin.do("POST", "/cloud/moves/"+mv.Id+"/cancel", nil, nil); code != 409 {
		t.Errorf("cancel again: %d", code)
	}
}

// A host is gone: the stacks go on with their backups elsewhere. When it comes
// back nothing runs there again, and its volumes wait for the operator.
func TestCloudMoveLost(t *testing.T) {
	m := newMoveCloud(t, 9, 9)
	ctx := store.Unscoped(context.Background())
	if err := m.db.UpdateCloudHost(ctx, "env-cloudhost-2", 9, true); err != nil {
		t.Fatal(err)
	}
	_, jana := m.order(t, cloudOrder("lena"))
	shop, sl := m.deployed(jana, "shop", "eins")
	blog, _ := m.deployed(jana, "blog", "zwei")
	if err := m.db.UpdateCloudHost(ctx, "env-cloudhost-2", 9, false); err != nil {
		t.Fatal(err)
	}
	exec := m.h.opts.BackupExecutor
	f, repo := m.backups(t)
	m.next, m.h.opts.BackupExecutor = f.executor, exec
	b, err := m.h.backupCloudStack(ctx, sl, shop, repo, true)
	if err != nil || b.SnapshotID == "" {
		t.Fatalf("backup: %v %+v", err, b)
	}
	m.data["env-cloudhost-1/shop_data"] = "neuer als die Sicherung"
	src, dst, host := m.hosts["env-cloudhost-1"], m.hosts["env-cloudhost-2"], "env-cloudhost-1"
	if code := m.admin.do("POST", "/cloud/moves", api.CloudMoveStart{Kind: api.CloudMoveKindLost, HostId: &host}, nil); code != 409 {
		t.Errorf("lost, but it answers: %d", code)
	}
	src.set(false)
	var info api.CloudHostStacks
	m.admin.do("GET", "/cloud/hosts/"+host+"/stacks", nil, &info)
	for _, x := range info.Stacks {
		if want := map[string]api.CloudHostStackBackup{"shop": "ok", "blog": "none"}[x.Name]; x.Backup != want || (x.BackupAt != nil) != (want == "ok") {
			t.Errorf("before the start: %s", asJSON(x))
		}
	}
	mv := m.move(api.CloudMoveStart{Kind: api.CloudMoveKindLost, HostId: &host})
	if got := m.codes(mv); got != "failed:no_backup moved" && got != "moved failed:no_backup" {
		t.Fatalf("lost: %s", asJSON(mv))
	}
	if h, _ := m.hostOf(shop.ID); h != "env-cloudhost-2" || m.content(h, "shop_data") != "eins" {
		t.Errorf("shop on %s with %q", h, m.content(h, "shop_data"))
	}
	if h, _ := m.hostOf(blog.ID); h != host {
		t.Errorf("blog without a backup went to %s", h)
	}
	if got := dst.is(sl.Prefix + "shop-web-1"); got != "running unless-stopped" {
		t.Errorf("shop: %s", got)
	}
	// The host is back.
	src.set(true)
	m.h.cloudCleanups(ctx)
	if n := m.running(sl.Prefix + "shop-web-1"); n != 1 {
		t.Errorf("%d of shop running", n)
	}
	src.do(func() {
		if src.containers[sl.Prefix+"shop-web-1"] != nil || !src.volumes[sl.Prefix+"shop_data"] || src.containers[sl.Prefix+"blog-web-1"] == nil {
			t.Errorf("on the old host: %v %v", src.containers, src.volumes)
		}
	})
	// The customer sees one volume of the name, not the old one too.
	names := 0
	slots, _ := m.db.ListCloudSlots(ctx, sl.TenantID)
	for _, x := range slots {
		var vols []struct{ Name string }
		jana.do("GET", "/environments/"+x.EnvID+"/volumes", nil, &vols)
		for _, v := range vols {
			if v.Name == "shop_data" {
				names++
			}
		}
	}
	if names != 1 {
		t.Errorf("the customer sees shop_data %d times", names)
	}
	var ov api.CloudHostOverview
	m.admin.do("GET", "/cloud/hosts", nil, &ov)
	if ov.Leftovers == nil || len(*ov.Leftovers) != 1 || (*ov.Leftovers)[0].Volumes != 1 || (*ov.Leftovers)[0].BackupAt == nil {
		t.Fatalf("left over: %s", asJSON(ov.Leftovers))
	}
	m.h.cloudCleanups(ctx) // waits, however often it is asked
	src.do(func() {
		if !src.volumes[sl.Prefix+"shop_data"] {
			t.Error("the old data is gone without a word of the operator")
		}
	})
	if code := m.admin.do("DELETE", "/cloud/leftovers/"+(*ov.Leftovers)[0].Id, nil, nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	src.do(func() {
		if src.volumes[sl.Prefix+"shop_data"] || !src.volumes[sl.Prefix+"blog_data"] {
			t.Errorf("volumes: %v", src.volumes)
		}
	})

	// Gone again, and this time also without a backup. Then the host can go.
	src.set(false)
	if got := m.codes(m.move(api.CloudMoveStart{Kind: api.CloudMoveKindLost, HostId: &host, WithoutBackup: ptr(true)})); got != "moved" {
		t.Errorf("without a backup: %s", got)
	}
	if code := m.admin.do("DELETE", "/cloud/hosts/"+host, nil, nil); code != 204 {
		t.Errorf("the lost host stays: %d", code)
	}
	src.set(true)
	m.h.cloudCleanups(ctx)
	if n := m.running(sl.Prefix + "blog-web-1"); n != 1 {
		t.Errorf("%d of blog running", n)
	}
}

// The old host comes back while its stacks are being built anew.
func TestCloudMoveLostComesBack(t *testing.T) {
	m := newMoveCloud(t, 9, 9)
	ctx := store.Unscoped(context.Background())
	_, jana := m.order(t, cloudOrder("lena"))
	s, sl := m.deployed(jana, "shop", "eins")
	src, dst := m.hosts[sl.HostEnvID], m.hosts[other(sl.HostEnvID)]
	src.set(false)
	m.set(func(step string) error {
		if strings.HasSuffix(step, " up shop") {
			src.set(true)
		}
		return nil
	})
	mv := m.move(api.CloudMoveStart{Kind: api.CloudMoveKindLost, HostId: &sl.HostEnvID, WithoutBackup: ptr(true)})
	if got := m.codes(mv); got != "failed:source_back" {
		t.Errorf("ended as %s", asJSON(mv))
	}
	if host, _ := m.hostOf(s.ID); host != sl.HostEnvID || m.content(host, "shop_data") != "eins" || m.running(sl.Prefix+"shop-web-1") != 1 {
		t.Errorf("on %s", host)
	}
	if left := dst.left(sl.Prefix); len(left) != 0 {
		t.Errorf("left on the target: %v", left)
	}
	if l, _ := m.db.ListCloudCleanups(ctx); len(l) != 0 {
		t.Errorf("removals: %+v", l)
	}
}

// The target is cut off while the stack may run there: the stack waits until
// the operator gives the host up.
func TestCloudMoveTargetLost(t *testing.T) {
	m := newMoveCloud(t, 9, 9, 9)
	ctx := store.Unscoped(context.Background())
	_, jana := m.order(t, cloudOrder("lena"))
	s, sl := m.deployed(jana, "shop", "eins")
	name, to := sl.Prefix+"shop-web-1", other(sl.HostEnvID)
	src, dst := m.hosts[sl.HostEnvID], m.hosts[to]
	m.set(func(step string) error {
		if step == to+" up shop" {
			dst.do(func() { dst.setState(name, "running") })
			dst.set(false)
			return errors.New("cut off")
		}
		return nil
	})
	mv := m.start(api.CloudMoveStart{Kind: api.CloudMoveKindStack, StackId: &s.ID, TargetHostId: &to})
	waitFor(t, func() bool {
		l, _ := m.db.ActiveCloudMoveItems(ctx)
		return len(l) == 1 && l[0].Phase == store.CloudMoveUndo
	})
	m.holds()
	if got := src.is(name); got != "exited no" {
		t.Errorf("the source meanwhile: %s", got)
	}
	m.h.giveUpTarget(ctx, to)
	m.forget()
	m.h.recallMoves()
	m.h.goMove(mv.Id)
	began := time.Now()
	if got := m.codes(m.wait(mv.Id)); !strings.HasPrefix(got, "failed") {
		t.Errorf("ended as %s", got)
	}
	// It does not try the host again that was given up.
	if d := time.Since(began); d > 10*time.Second {
		t.Errorf("took %s", d)
	}
	m.set(nil)
	dst.set(true)
	m.h.cloudCleanups(ctx)
	if n := m.running(name); n != 1 {
		t.Errorf("%d running", n)
	}
	if left := dst.left(sl.Prefix); len(left) != 0 {
		t.Errorf("left on the target: %v", left)
	}
}

func TestMoveJobAndAddress(t *testing.T) {
	var m moveState
	a := &activeMove{item: store.CloudMoveItem{ID: "i", Phase: store.CloudMoveStop, Stacks: []store.CloudMoveStackRef{{ID: "s1", Name: "shop"}}},
		d:     moveDetail{Source: store.CloudSlot{EnvID: "a", HostEnvID: "h1", Prefix: "p-"}, Target: store.CloudSlot{EnvID: "b", HostEnvID: "h2"}, Containers: []string{"shop-web-1"}},
		hosts: []string{"shop.example.org"}}
	m.active = map[string]*activeMove{"i": a}
	for target, want := range map[string]bool{`{"stackId":"s1"}`: true, `{"stackId":"s2"}`: false, `{"container":"shop-web-1","cmd":["x"]}`: true,
		`{"container":"blog-web-1"}`: false, `{}`: false, ``: false} {
		if got := m.job("a", target); got != want {
			t.Errorf("job %s: %v", target, got)
		}
	}
	for target, want := range map[string]bool{"https://shop.example.org/x": true, "shop.example.org:443": true, "shop.example.org": true, "https://blog.example.org": false} {
		if got := m.address(target); got != want {
			t.Errorf("address %s: %v", target, got)
		}
	}
	if !m.down("a", "shop") || m.down("b", "shop") || !m.onHost("h2", "p-", "shop") || m.onHost("h2", "q-", "shop") {
		t.Error("where it stands still")
	}

}
