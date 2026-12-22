package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

// cloudRestic plays restic and tar. The data of a volume is a string; it
// remembers what every helper container got to see.
type cloudRestic struct {
	mu     sync.Mutex
	server *client.Client
	repos  map[string]*cloudResticRepo // by URL
	data   map[string]string           // of all volumes of a helper together
	runs   []cloudResticRun
	// during runs while an archive is made; tarFails breaks it in the middle.
	during   func()
	tarFails bool
	size     string // files and bytes of all volumes
	dumpFail bool
}

type cloudResticRepo struct {
	password string
	snaps    map[string]string
}

type cloudResticRun struct {
	onHost bool
	args   []string
	env    []string
	ex     *backup.ContainerExecutor
}

func (f *cloudRestic) executor(c *client.Client, ex *backup.ContainerExecutor) restic.Executor {
	return cloudResticExec{f, c, ex}
}

type cloudResticExec struct {
	f  *cloudRestic
	c  *client.Client
	ex *backup.ContainerExecutor
}

func (e cloudResticExec) Execute(ctx context.Context, cmd restic.Command) (int, error) {
	f := e.f
	args := append(slices.Clone(e.ex.Entrypoint), cmd.Args...)
	f.mu.Lock()
	f.runs = append(f.runs, cloudResticRun{e.c != f.server, args, cmd.Env, e.ex})
	key := ""
	for _, m := range e.ex.Mounts {
		key += m.Source + " "
	}
	if args[0] == "sh" && args[2] == cloudScan {
		defer f.mu.Unlock()
		if f.size == "" {
			f.size = "3 100"
		}
		_, _ = io.WriteString(cmd.Stdout, f.size+"\n")
		return 0, nil
	}
	switch args[0] {
	case "tar":
		during, data, fails := f.during, f.data[key], f.tarFails
		f.mu.Unlock()
		if during != nil {
			during()
		}
		_, _ = io.WriteString(cmd.Stdout, "tar:"+data)
		if fails {
			_, _ = io.WriteString(cmd.Stderr, "tar: short read")
			return 1, nil
		}
		return 0, nil
	case "sh":
		f.mu.Unlock()
		b, err := io.ReadAll(cmd.Stdin)
		if err != nil {
			return -1, err
		}
		f.mu.Lock()
		f.data[key] = strings.TrimPrefix(string(b), "tar:")
		f.mu.Unlock()
		return 0, nil
	}
	defer f.mu.Unlock()
	url, pw := envValue(cmd.Env, "RESTIC_REPOSITORY"), envValue(cmd.Env, "RESTIC_PASSWORD")
	out := func(v any) { b, _ := json.Marshal(v); _, _ = cmd.Stdout.Write(append(b, '\n')) }
	op := (fakeCall{args: args}).op()
	repo := f.repos[url]
	if op == "init" {
		f.repos[url] = &cloudResticRepo{pw, map[string]string{}}
		out(map[string]string{"message_type": "initialized", "id": "c0ffee", "repository": url})
		return 0, nil
	}
	if repo == nil {
		return restic.ExitRepoNotFound, nil
	}
	if repo.password != pw {
		return restic.ExitWrongPass, nil
	}
	pos := (fakeCall{args: args}).positional()
	switch op {
	case "backup":
		f.mu.Unlock()
		var b []byte
		read := make(chan struct{})
		go func() {
			var err error
			if b, err = io.ReadAll(cmd.Stdin); err == nil {
				close(read)
			}
		}()
		select {
		case <-read:
		case <-ctx.Done():
		}
		f.mu.Lock()
		if ctx.Err() != nil {
			return restic.ExitInterrupted, nil
		}
		id := randomHex(failT{})
		repo.snaps[id] = string(b)
		out(map[string]any{"message_type": "summary", "snapshot_id": id})
	case "ls":
		out(map[string]any{"message_type": "snapshot", "struct_type": "snapshot", "id": pos[0]})
		out(map[string]any{"message_type": "node", "struct_type": "node", "name": "volumes.tar", "type": "file", "path": "/volumes.tar",
			"size": len(repo.snaps[pos[0]])})
	case "dump":
		data := repo.snaps[pos[0]]
		if f.dumpFail {
			return 1, nil
		}
		f.mu.Unlock()
		_, _ = io.WriteString(cmd.Stdout, data)
		f.mu.Lock()
	case "snapshots":
		list := []restic.Snapshot{}
		for id := range repo.snaps {
			list = append(list, restic.Snapshot{ID: id, ShortID: id[:8]})
		}
		out(list)
	case "forget":
		for _, id := range pos {
			delete(repo.snaps, id)
		}
	case "prune", "unlock":
	default:
		return 1, nil
	}
	return 0, nil
}

func (f *cloudRestic) do(fn func()) { f.mu.Lock(); defer f.mu.Unlock(); fn() }

const cloudTargetSecret = "s3-secret-of-the-operator"

// backups gives the cloud a backup target with a fake restic.
func (s *stackCloud) backups(t *testing.T) (*cloudRestic, store.BackupRepository) {
	t.Helper()
	server, err := s.h.opts.Docker.Get(s.envID)
	if err != nil {
		t.Fatal(err)
	}
	f := &cloudRestic{server: server, repos: map[string]*cloudResticRepo{}, data: map[string]string{}}
	s.h.opts.BackupExecutor = f.executor
	s.h.opts.BackupPolicy.AllowPrivate = true
	var r api.BackupRepository
	if code, body := s.admin.keyed("POST", "/backup-repositories", map[string]any{"name": "Cloud", "kind": "s3", "config": map[string]any{
		"endpoint": "http://127.0.0.1:9000", "bucket": "sicherung", "prefix": "c10", "accessKeyId": "AKIAOPERATOR", "secretAccessKey": cloudTargetSecret,
		"password": "password of the target"}}, ""); code != 201 || json.Unmarshal([]byte(body), &r) != nil {
		t.Fatalf("target: %d %s", code, body)
	}
	row, err := s.db.GetBackupRepository(context.Background(), r.Id)
	if err != nil {
		t.Fatal(err)
	}
	return f, row
}

func (s *stackCloud) backupNow(t *testing.T, st api.StackDetail, r store.BackupRepository) (store.CloudBackup, error) {
	t.Helper()
	ctx := store.Unscoped(context.Background())
	row, err := s.db.GetStack(ctx, *st.Id)
	if err != nil {
		t.Fatal(err)
	}
	return s.h.backupCloudStack(ctx, s.slot(t, st.EnvironmentId), row, r, true)
}

// What opens a backup never comes near a customer: not to a cloud host, and
// restic sees no volume.
func TestCloudBackupSecretsStay(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	host := s.hosts["env-cloudhost-1"]
	f, repo := s.backups(t)
	lena, jana := s.order(t, cloudOrder("lena"))
	_, bob := s.order(t, cloudOrder("bob"))
	shop, _, _ := s.stack(t, jana, "shop")
	blog, _, _ := s.stack(t, jana, "blog")
	other, _, _ := s.stack(t, bob, "shop")
	sl, slB := s.slot(t, shop.EnvironmentId), s.slot(t, other.EnvironmentId)
	for _, n := range []string{"shop", "blog"} {
		host.add(sl.Prefix, n)
	}
	host.add(slB.Prefix, "shop")
	// A container of blog uses the volume of shop, another one does not.
	reader := sl.Prefix + "reader"
	host.do(func() {
		host.containers[reader] = map[string]string{"com.docker.compose.project": sl.Prefix + "blog"}
		host.uses = map[string]string{reader: sl.Prefix + "shop_data"}
	})
	f.data["shop_data "] = "eins"
	f.during = func() {
		for n, want := range map[string]string{sl.Prefix + "shop-web-1": "paused", reader: "paused", sl.Prefix + "blog-web-1": "running", slB.Prefix + "shop-web-1": "running"} {
			if got, _, _ := strings.Cut(host.is(n), " "); got != want {
				t.Errorf("during the backup %s is %s", n, got)
			}
		}
		if s.h.ops.get(*shop.Id) == nil {
			t.Error("a deploy could start during the backup")
		}
	}
	b, err := s.backupNow(t, shop, repo)
	if err != nil || b.SnapshotID == "" || b.Status != "ok" {
		t.Fatalf("backup: %+v %v", b, err)
	}
	f.during = nil
	for _, n := range []string{sl.Prefix + "shop-web-1", reader} {
		if got := host.is(n); got != "running unless-stopped" {
			t.Errorf("after the backup %s is %s", n, got)
		}
	}
	if _, err := s.backupNow(t, other, repo); err != nil {
		t.Fatal(err)
	}

	// Restore, with the container of the other stack stopped meanwhile.
	f.do(func() { f.data["shop_data "] = "zwei" })
	host.do(func() { host.stubborn = map[string]bool{sl.Prefix + "shop-web-1": true} })
	if err := s.h.restoreCloudStack(ctx, io.Discard, sl, store.Stack{ID: *shop.Id, Name: "shop", EnvironmentID: sl.EnvID}, b, repo); err != nil {
		t.Fatal(err)
	}
	if got := f.data["shop_data "]; got != "eins" {
		t.Errorf("after the restore: %q", got)
	}
	host.do(func() {
		if !slices.Contains(host.calls, "kill "+sl.Prefix+"shop-web-1") || slices.ContainsFunc(host.stopWait, func(v string) bool { return v != "30" }) {
			t.Errorf("not stopped firmly: %v, waits %v", host.calls, host.stopWait)
		}
		if !slices.Contains(host.calls, "stop "+reader) || !slices.Contains(host.calls, "start "+reader) {
			t.Errorf("calls: %v", host.calls)
		}
	})

	secrets := []string{cloudTargetSecret, "AKIAOPERATOR", "password of the target", "RESTIC", "AWS_"}
	for _, r := range f.repos {
		secrets = append(secrets, r.password)
	}
	onHost := 0
	for _, r := range f.runs {
		if !r.onHost {
			if len(r.ex.Mounts) > 0 {
				t.Errorf("restic sees %v", r.ex.Mounts)
			}
			continue
		}
		onHost++
		if all := asJSON([]any{r.args, r.env, r.ex.Files, r.ex.Mounts, r.ex.Labels}); len(r.env) > 0 || len(r.ex.Files) > 0 || r.ex.NetworkMode != "none" || r.ex.Cache ||
			slices.ContainsFunc(secrets, func(x string) bool { return strings.Contains(all, x) }) {
			t.Errorf("on the cloud host: %s network %q", all, r.ex.NetworkMode)
		}
	}
	if onHost != 7 {
		t.Errorf("%d helpers on the host", onHost)
	}
	// Each customer has a place and password of their own.
	if len(f.repos) != 2 {
		t.Fatalf("repositories: %v", f.repos)
	}
	a, c := f.repos["s3:http://127.0.0.1:9000/sicherung/c10/con10er-cloud-"+sl.TenantID], f.repos["s3:http://127.0.0.1:9000/sicherung/c10/con10er-cloud-"+slB.TenantID]
	if a == nil || c == nil || a.password == c.password || len(a.password) != 64 || len(a.snaps) != 2 || len(c.snaps) != 1 {
		t.Fatalf("repositories: %+v %+v", a, c)
	}

	// Limits and runtime are those of the policy for helpers.
	p, err := s.h.slotPolicy(ctx, sl, true)
	if err != nil || p.MemoryBytes == 0 || p.NanoCPUs == 0 || p.Pids == 0 || p.Runtime != "" {
		t.Errorf("policy: %+v %v", p, err)
	}
	if p := helperPolicy(store.CloudHost{Isolation: store.CloudIsolationRunsc}, "t", "p"); p.Runtime != "runsc" || !p.System {
		t.Errorf("policy with runsc: %+v", p)
	}

	// The end of the customer: data and password go, the others' stay.
	_ = blog
	if code := s.shop.do("DELETE", "/cloud/tenants/"+lena.TenantId, nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	s.h.waitBackground(t)
	s.h.cloudCleanups(ctx)
	if len(a.snaps) != 0 || len(c.snaps) != 1 {
		t.Errorf("after the end: %d and %d", len(a.snaps), len(c.snaps))
	}
	if _, err := s.db.GetCloudRepo(ctx, sl.TenantID, repo.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the password is still there: %v", err)
	}
	if _, err := s.db.GetCloudRepo(ctx, slB.TenantID, repo.ID); err != nil {
		t.Error(err)
	}
}

// The backups of the cloud run on a host of the operator, with the target of
// the operator. No other pair of tenants gets the access data of a target.
func TestCloudBackupTargetTenants(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	f, operators := s.backups(t)
	b := cloudOrder("lena")
	b.Plan = "business"
	lena, jana := s.order(t, b)
	_, bob := s.order(t, cloudOrder("bob"))
	shop, _, _ := s.stack(t, jana, "shop")
	theirs, _, _ := s.stack(t, bob, "shop")
	s.hosts["env-cloudhost-1"].add(s.slot(t, shop.EnvironmentId).Prefix, "shop")

	if _, err := s.backupNow(t, shop, operators); err != nil {
		t.Fatalf("the backup of a customer: %v", err)
	}

	own := store.BackupRepository{ID: newUUID(), Name: "lena", Kind: "s3", Config: operators.Config, Secrets: operators.Secrets, Password: operators.Password,
		CreatedBy: "x", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := s.db.CreateBackupRepository(store.WithTenant(ctx, lena.TenantId), own); err != nil {
		t.Fatal(err)
	}
	host := store.Environment{ID: "env-lena", TenantID: lena.TenantId, Name: "lena-host", Kind: "agent", CreatedAt: time.Now()}
	if err := s.db.CreateEnvironment(ctx, host); err != nil {
		t.Fatal(err)
	}
	if err := s.h.opts.Docker.AddRemote(host.ID, s.h.cloudHostDial("env-cloudhost-1")); err != nil {
		t.Fatal(err)
	}
	repo := restic.Repository{Kind: restic.KindS3, Endpoint: "http://127.0.0.1:9000", Bucket: "sicherung", Password: "x"}
	runs := len(f.runs)
	for _, c := range []struct {
		name, env, repo string
		ok              bool
	}{
		{"operator's host, operator's target", s.envID, operators.ID, true},
		{"own host, own target", host.ID, own.ID, true},
		{"own host, operator's target", host.ID, operators.ID, false},
		{"operator's host, target of a customer", s.envID, own.ID, false},
		{"own place, operator's target", shop.EnvironmentId, operators.ID, false},
		{"own place, own target", shop.EnvironmentId, own.ID, false},
		{"place of another, own target", theirs.EnvironmentId, own.ID, false},
	} {
		_, err := s.h.resticFor(ctx, c.env, c.repo, repo, nil, nil, nil)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
		if err := s.h.repoUsableFrom(ctx, c.repo, c.env); (err == nil) != c.ok {
			t.Errorf("%s, for a job: %v", c.name, err)
		}
	}
	if len(f.runs) != runs {
		t.Error("something ran")
	}
	// A cloud host never helps with a target, also when no other is there.
	octx := store.WithTenant(ctx, store.DefaultTenantID)
	if got, err := s.h.helperEnv(octx, "", ""); err != nil || got != s.envID {
		t.Errorf("helper: %q %v", got, err)
	}
	if _, err := s.h.helperEnv(store.WithTenant(ctx, lena.TenantId), shop.EnvironmentId, ""); err == nil {
		t.Error("a place helps with a target")
	}
	s.h.opts.Docker.Remove(s.envID)
	if got, err := s.h.helperEnv(octx, "", ""); err == nil {
		t.Errorf("a helper on %s", got)
	}
}

// A broken archive is no backup, and a broken restore says so.
func TestCloudBackupBroken(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	f, repo := s.backups(t)
	_, jana := s.order(t, cloudOrder("lena"))
	shop, _, _ := s.stack(t, jana, "shop")
	sl := s.slot(t, shop.EnvironmentId)
	host := s.hosts["env-cloudhost-1"]
	host.add(sl.Prefix, "shop")
	f.data["shop_data "] = "eins"
	good, err := s.backupNow(t, shop, repo)
	if err != nil {
		t.Fatal(err)
	}
	f.do(func() { f.tarFails = true })
	b, err := s.backupNow(t, shop, repo)
	if err == nil || b.Status != "failed" || b.SnapshotID != "" || !strings.Contains(err.Error(), "short read") {
		t.Errorf("broken archive: %+v %v", b, err)
	}
	for _, r := range f.repos {
		if len(r.snaps) != 1 {
			t.Errorf("snapshots: %v", r.snaps)
		}
	}
	if got := host.is(sl.Prefix + "shop-web-1"); got != "running unless-stopped" {
		t.Errorf("after a broken backup: %s", got)
	}
	// Not even begun: the data stays as it is.
	f.do(func() { f.tarFails, f.dumpFail = false, true })
	st := store.Stack{ID: *shop.Id, Name: "shop", EnvironmentID: sl.EnvID}
	if err := s.h.restoreCloudStack(ctx, io.Discard, sl, st, good, repo); err == nil {
		t.Error("the restore did not fail")
	}
	if got := f.data["shop_data "]; got != "eins" {
		t.Errorf("data after a failed restore: %q", got)
	}
	if got := host.is(sl.Prefix + "shop-web-1"); got != "running unless-stopped" {
		t.Errorf("after a failed restore: %s", got)
	}
	// While somebody works on the stack there is none.
	s.h.ops.start(*shop.Id, "x")
	if _, err := s.backupNow(t, shop, repo); !errors.Is(err, errCloudBusy) {
		t.Errorf("busy: %v", err)
	}
	s.h.ops.done(*shop.Id)
}

// Every customer has a turn before anybody has a second one, who waits
// longest comes first, and what failed is tried again soon.
func TestCloudBackupTurns(t *testing.T) {
	s := newStackCloud(t, 20)
	ctx := store.Unscoped(context.Background())
	host := s.hosts["env-cloudhost-1"]
	f, repo := s.backups(t)
	_, jana := s.order(t, cloudOrder("lena"))
	_, bob := s.order(t, cloudOrder("bob"))
	name, ids := map[string]string{}, map[string]string{}
	now := time.Now()
	add := func(c *cl, who, stack string, lastDays int) {
		t.Helper()
		st, code, _ := s.stack(t, c, stack)
		if code != 201 {
			t.Fatalf("stack: %d", code)
		}
		sl, id := s.slot(t, st.EnvironmentId), *st.Id
		host.add(sl.Prefix, stack)
		if _, err := s.db.AddStackRevision(ctx, store.StackRevision{StackID: id, Compose: cloudCompose, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		name[id], ids[who+"/"+stack] = who+"/"+stack, id
		if err := s.db.AddCloudBackup(ctx, store.CloudBackup{ID: who + stack, StackID: id, TenantID: sl.TenantID, RepositoryID: repo.ID, Status: "ok",
			CreatedAt: now.AddDate(0, 0, -lastDays)}); err != nil {
			t.Fatal(err)
		}
	}
	add(jana, "lena", "a", 2)
	add(jana, "lena", "b", 9)
	add(jana, "lena", "c", 8)
	add(bob, "bob", "a", 3)
	due := time.Now().Add(time.Second)
	now = due.Add(time.Second)
	later := func(d time.Duration) { now = now.Add(d); s.clock.set(now) }
	later(0)
	order := func() string {
		t.Helper()
		tasks, err := s.h.backupTasks(ctx, "env-cloudhost-1", due)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range tasks {
			out = append(out, name[x.stack.ID])
		}
		return strings.Join(out, " ")
	}
	if got := order(); got != "lena/b bob/a lena/c lena/a" {
		t.Errorf("order: %s", got)
	}

	// Too much data: not read at all, said to both sides, tried three times.
	f.do(func() { f.size = "3 99000000000000" })
	archives := func() (n int) {
		f.do(func() {
			for _, r := range f.runs {
				if r.args[0] == "tar" {
					n++
				}
			}
		})
		return n
	}
	s.h.backupRounds(ctx, &repo, due)
	if n := archives(); n != 0 {
		t.Errorf("%d archives of too much data", n)
	}
	list, _ := s.db.ListCloudBackups(ctx, ids["bob/a"])
	if list[0].Status != "failed" || list[0].Message != cloudBackupBig {
		t.Errorf("record: %+v", list[0])
	}
	if s.h.cloud.slots.told["backup_failed"].IsZero() {
		t.Error("the operator was not told")
	}
	for i, after := range []struct {
		wait time.Duration
		want bool
	}{{30 * time.Minute, false}, {31 * time.Minute, true}, {time.Hour + time.Minute, false}, {time.Hour, true}, {5 * time.Hour, false}} {
		later(after.wait)
		if got := order() != ""; got != after.want {
			t.Errorf("step %d: due %v", i, got)
		}
		if after.want {
			s.h.backupRounds(ctx, &repo, due)
		}
	}

	// No second round on a host next to the first; the next day all is well.
	f.do(func() { f.size = "" })
	due = now.Add(time.Second)
	later(2 * time.Second)
	done, ok := s.h.cloud.keep.rounds.try("backup/env-cloudhost-1")
	if !ok {
		t.Fatal("the round is not over")
	}
	s.h.backupRounds(ctx, &repo, due)
	if n := archives(); n != 0 {
		t.Errorf("%d archives in a second round", n)
	}
	done()
	s.h.backupRounds(ctx, &repo, due)
	if n := archives(); n != 4 || order() != "" {
		t.Errorf("%d archives, still due: %s", n, order())
	}

	// A volume that grows without end while it is read ends the archive.
	w := &capWriter{io.Discard, 10}
	if _, err := w.Write(make([]byte, 11)); !errors.Is(err, errBackupTooBig) {
		t.Error(err)
	}
}

// Work on one place never waits for another one.
func TestCloudLocks(t *testing.T) {
	var k keyLocks
	a, err := k.lock(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := k.try("b"); !ok {
		t.Error("b waits for a")
	} else {
		b()
	}
	if _, ok := k.try("a"); ok {
		t.Error("a twice")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := k.lock(ctx, "a"); err == nil {
		t.Error("a twice")
	}
	a()
	a() // twice is harmless
	c, ok := k.try("a")
	if !ok {
		t.Fatal("a is still locked")
	}
	c()
	if len(k.m) != 0 {
		t.Errorf("left: %v", k.m)
	}

	// A customer whose host hangs does not hold up the next one.
	s := newStackCloud(t, 10)
	lena, jana := s.order(t, cloudOrder("lena"))
	_, bob := s.order(t, cloudOrder("bob"))
	first, _, _ := s.stack(t, jana, "shop")
	sl := s.slot(t, first.EnvironmentId)
	busy, err := s.h.cloud.keep.places.lock(t.Context(), placeKey(sl.HostEnvID, sl.Prefix))
	if err != nil {
		t.Fatal(err)
	}
	defer busy()
	defer s.h.cloudHoldLimits(t.Context(), lena.TenantId)()
	code := make(chan int, 1)
	go func() { _, c, _ := s.stack(t, bob, "shop"); code <- c }()
	select {
	case c := <-code:
		if c != 201 {
			t.Errorf("stack of the other customer: %d", c)
		}
	case <-time.After(10 * time.Second):
		t.Error("one customer waits for the other")
	}
}
