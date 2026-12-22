package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/restic"
)

// fakeRepo is the state of one fake restic repository.
type fakeRepo struct {
	password  string
	snapshots []restic.Snapshot
}

// fakeRestic emulates the restic CLI for the server tests.
type fakeRestic struct {
	mu    sync.Mutex
	repos map[string]*fakeRepo
	calls []fakeCall
	// hostKey is what ssh-keyscan reports; sftpMismatch makes ssh fail with
	// a host key error; fileHeads records the start of files streamed in.
	hostKey      string
	sftpMismatch bool
	fileHeads    map[string]string
}

type fakeCall struct {
	args   []string
	env    []string
	mounts []backup.Mount
	files  []backup.File
	caps   []string
}

func (f *fakeRestic) op(name string) []fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fakeCall
	for _, c := range f.calls {
		if c.op() == name {
			out = append(out, c)
		}
	}
	return out
}

func (c fakeCall) op() string {
	for _, a := range c.args {
		if !strings.HasPrefix(a, "--") {
			return a
		}
	}
	return ""
}

// flags returns the values of --name=value in args.
func (c fakeCall) flags(name string) []string {
	var out []string
	for _, a := range c.args {
		if a == "--" {
			break
		}
		if v, ok := strings.CutPrefix(a, "--"+name+"="); ok {
			out = append(out, v)
		}
	}
	return out
}

// positional returns the arguments after "--".
func (c fakeCall) positional() []string {
	i := slices.Index(c.args, "--")
	if i < 0 {
		return nil
	}
	return c.args[i+1:]
}

func envValue(env []string, key string) string {
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, key+"="); ok {
			return v
		}
	}
	return ""
}

func randomHex(t interface{ Fatal(...any) }) string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

type fakeExec struct {
	f  *fakeRestic
	ex *backup.ContainerExecutor
}

func (e fakeExec) Execute(_ context.Context, cmd restic.Command) (int, error) {
	f := e.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(e.ex.Entrypoint) > 0 {
		return f.helper(e.ex, cmd)
	}
	c := fakeCall{args: cmd.Args, env: cmd.Env, mounts: e.ex.Mounts, files: e.ex.Files, caps: e.ex.CapAdd}
	f.calls = append(f.calls, c)
	for _, fl := range e.ex.Files {
		if fl.Source != "" {
			b, err := os.ReadFile(fl.Source)
			if err != nil {
				return -1, err
			}
			if f.fileHeads == nil {
				f.fileHeads = map[string]string{}
			}
			f.fileHeads[fl.Path] = string(b[:min(len(b), 16)])
		}
	}
	if f.sftpMismatch && strings.HasPrefix(envValue(cmd.Env, "RESTIC_REPOSITORY"), "sftp") {
		_, _ = io.WriteString(cmd.Stderr, "subprocess ssh: Host key verification failed.\nFatal: unable to open repository\n")
		return 1, nil
	}
	out := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = cmd.Stdout.Write(append(b, '\n'))
	}
	fail := func(code int, msg string) (int, error) {
		_, _ = io.WriteString(cmd.Stderr, msg+"\n")
		return code, nil
	}
	url, pass := envValue(cmd.Env, "RESTIC_REPOSITORY"), envValue(cmd.Env, "RESTIC_PASSWORD")
	repo := f.repos[url]
	op := c.op()
	if op == "init" {
		if repo != nil {
			return fail(1, "Fatal: create repository at "+url+" failed: config file already exists")
		}
		f.repos[url] = &fakeRepo{password: pass}
		out(map[string]string{"message_type": "initialized", "id": "c0ffee", "repository": url})
		return 0, nil
	}
	if repo == nil {
		return fail(10, "Fatal: repository does not exist: unable to open config file")
	}
	if repo.password != pass {
		return fail(12, "Fatal: wrong password or no key found")
	}
	switch op {
	case "snapshots":
		out(repo.snapshots)
	case "backup":
		id := randomHex(failT{})
		host := ""
		if h := c.flags("host"); len(h) > 0 {
			host = h[0]
		}
		s := restic.Snapshot{ID: id, ShortID: id[:8], Time: time.Now().UTC(), Tree: "aa", Paths: c.positional(), Hostname: host, Tags: c.flags("tag")}
		repo.snapshots = append(repo.snapshots, s)
		out(map[string]any{"message_type": "status", "percent_done": 0.5, "total_files": 2, "files_done": 1})
		out(map[string]any{"message_type": "summary", "files_new": 2, "data_added": 42, "total_files_processed": 2, "total_duration": 0.1,
			"snapshot_id": id})
	case "forget":
		keep := len(repo.snapshots)
		if k := c.flags("keep-last"); len(k) > 0 {
			keep, _ = strconv.Atoi(k[0])
		}
		tags := c.flags("tag")
		var matching, other []restic.Snapshot
		for _, s := range repo.snapshots {
			if len(tags) == 0 || slices.Contains(s.Tags, tags[0]) {
				matching = append(matching, s)
			} else {
				other = append(other, s)
			}
		}
		var removed []restic.Snapshot
		if len(matching) > keep {
			removed, matching = matching[:len(matching)-keep], matching[len(matching)-keep:]
		}
		repo.snapshots = append(other, matching...)
		out([]map[string]any{{"tags": tags, "keep": matching, "remove": removed}})
	case "ls":
		pos := c.positional()
		for _, s := range repo.snapshots {
			if s.ID == pos[0] {
				out(map[string]any{"message_type": "snapshot", "struct_type": "snapshot", "id": s.ID, "short_id": s.ShortID, "time": s.Time,
					"paths": s.Paths, "hostname": s.Hostname, "tree": "aa"})
				dir := strings.TrimSuffix(pos[1], "/")
				out(map[string]any{"message_type": "node", "struct_type": "node", "name": "a.txt", "type": "file", "path": dir + "/a.txt", "size": 5,
					"uid": 1000, "gid": 1000, "permissions": "-rw-r--r--", "mtime": s.Time})
				out(map[string]any{"message_type": "node", "struct_type": "node", "name": "sub", "type": "dir", "path": dir + "/sub",
					"mtime": s.Time})
				return 0, nil
			}
		}
		return fail(1, "Fatal: no matching ID found")
	case "restore":
		out(map[string]any{"message_type": "summary", "total_files": 2, "files_restored": 2, "total_bytes": 10, "bytes_restored": 10})
	case "check":
		out(map[string]any{"message_type": "summary", "num_errors": 0})
	case "stats":
		out(map[string]any{"total_size": 100, "total_uncompressed_size": 200, "snapshots_count": len(repo.snapshots)})
	case "prune", "unlock":
	default:
		return fail(1, "unknown command "+op)
	}
	return 0, nil
}

// helper emulates the non-restic commands of the restic image.
func (f *fakeRestic) helper(ex *backup.ContainerExecutor, cmd restic.Command) (int, error) {
	args := append(slices.Clone(ex.Entrypoint), cmd.Args...)
	f.calls = append(f.calls, fakeCall{args: args, env: cmd.Env, mounts: ex.Mounts, files: ex.Files, caps: ex.CapAdd})
	switch args[0] {
	case "ssh-keyscan":
		host := args[len(args)-1]
		_, _ = fmt.Fprintf(cmd.Stdout, "# %s SSH-2.0-OpenSSH_10.3\n[%s]:23 %s\n", host, host, f.hostKey)
	case "sftp":
		if f.sftpMismatch {
			_, _ = io.WriteString(cmd.Stderr, "@@@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @@@\nHost key verification failed.\n")
			return 255, nil
		}
		_, _ = io.WriteString(cmd.Stdout, "sftp> -df /backups/con10er\nsftp> -df\n        Size         Used        Avail       (root)    %Capacity\n"+
			"  1073741824    429496730    644245094    644245094          40%\nsftp> -ls -1a /backups/con10er\n")
		_, _ = io.WriteString(cmd.Stderr, "Can't ls: \"/backups/con10er\" not found\n")
	case "df":
		_, _ = io.WriteString(cmd.Stdout, "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 1000 400 600 40% /srv\n")
	case "sh":
		if !strings.Contains(args[len(args)-1], "pg_dump --format=custom") || !strings.HasPrefix(envValue(cmd.Env, "CON10ER_DB_DSN"), "postgres://") {
			return 127, nil
		}
		_, _ = io.WriteString(cmd.Stdout, "PGDMP\x01\x10 the dump")
	default:
		return 127, nil
	}
	return 0, nil
}

type failT struct{}

func (failT) Fatal(args ...any) { panic(fmt.Sprint(args...)) }

// fakeHost records the Docker operations of backup jobs.
type fakeHost struct {
	mu       sync.Mutex
	volumes  map[string]bool
	running  map[string]bool
	using    map[string][]string
	project  map[string][]string
	execCode map[string]int
	binds    map[string][]backup.BindMount
	log      []string
}

func newFakeHost() *fakeHost {
	return &fakeHost{volumes: map[string]bool{}, running: map[string]bool{}, using: map[string][]string{}, project: map[string][]string{},
		execCode: map[string]int{}, binds: map[string][]backup.BindMount{}}
}

func (h *fakeHost) record(s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.log = append(h.log, s)
}

func (h *fakeHost) calls() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.log)
}

func (h *fakeHost) reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.log = nil
}

func (h *fakeHost) Running(_ context.Context, c string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running[c], nil
}

func (h *fakeHost) Stop(_ context.Context, c string, _ time.Duration) error {
	h.record("stop " + c)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running[c] = false
	return nil
}

func (h *fakeHost) Start(_ context.Context, c string) error {
	h.record("start " + c)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running[c] = true
	return nil
}

func (h *fakeHost) Exec(_ context.Context, c string, cmd []string) (int, string, error) {
	h.record("exec " + c + " " + strings.Join(cmd, " "))
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.execCode[c], "", nil
}

func (h *fakeHost) VolumeExists(_ context.Context, name string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.volumes[name], nil
}

func (h *fakeHost) CreateVolume(_ context.Context, name string, _ map[string]string) error {
	h.record("create volume " + name)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.volumes[name] = true
	return nil
}

func (h *fakeHost) RemoveVolume(_ context.Context, name string) error {
	h.record("remove volume " + name)
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.volumes, name)
	return nil
}

func (h *fakeHost) ProjectVolumes(_ context.Context, project string) ([]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.project[project], nil
}

func (h *fakeHost) ProjectBindMounts(_ context.Context, project string) ([]backup.BindMount, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.binds[project], nil
}

func (h *fakeHost) ContainersUsing(_ context.Context, volume string) ([]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.using[volume], nil
}

type fakeResolver map[string][]netip.Addr

func (r fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if a, ok := r[host]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("no such host %s", host)
}

type backupEnv struct {
	*env
	restic *fakeRestic
	host   *fakeHost
}

func newBackupEnv(t *testing.T) *backupEnv {
	fr := &fakeRestic{repos: map[string]*fakeRepo{}}
	fh := newFakeHost()
	e := newEnvWith(t, func(o *Options) {
		o.BackupExecutor = func(_ *client.Client, ex *backup.ContainerExecutor) restic.Executor { return fakeExec{f: fr, ex: ex} }
		o.BackupHost = func(*client.Client) backup.Host { return fh }
		o.BackupResolver = fakeResolver{
			"s3.example.com":    {netip.MustParseAddr("93.184.216.34")},
			"minio.internal":    {netip.MustParseAddr("10.1.2.3")},
			"rest.example.test": {netip.MustParseAddr("93.184.216.35")},
		}
	})
	return &backupEnv{env: e, restic: fr, host: fh}
}

func localRepoReq(name, path, password string) api.BackupRepositoryRequest {
	env := "env-local"
	return api.BackupRepositoryRequest{Name: name, Kind: api.BackupRepositoryKind("local"), EnvironmentId: &env,
		Config: api.BackupRepositoryConfig{Path: &path, Password: &password}}
}

func (e *backupEnv) createRepo(c *cl, req api.BackupRepositoryRequest) api.BackupRepository {
	e.t.Helper()
	var r api.BackupRepository
	if code := c.do("POST", "/backup-repositories", req, &r); code != 201 {
		e.t.Fatalf("create repository: %d", code)
	}
	return r
}

func TestBackupRepositoryAPI(t *testing.T) {
	e := newBackupEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	operator := e.userWithRole(admin, "otto", auth.RoleOperator)

	if code := viewer.do("POST", "/backup-repositories", localRepoReq("v", "/srv/backup/v", "pw"), nil); code != 403 {
		t.Fatalf("viewer create: %d", code)
	}
	r := e.createRepo(operator, localRepoReq("main", "/srv/backup/main", "very secret password"))
	if r.Config.Password != nil || !r.SecretFields["password"] || r.InitializedAt != nil {
		t.Fatalf("repository: %+v", r)
	}
	// Secrets are write-only, also in the list and for readers.
	for _, c := range []*cl{admin, viewer} {
		var list []api.BackupRepository
		if code := c.do("GET", "/backup-repositories", nil, &list); code != 200 || len(list) != 1 || list[0].Config.Password != nil {
			t.Fatalf("list: %d %+v", code, list)
		}
	}
	var raw json.RawMessage
	admin.do("GET", "/backup-repositories/"+r.Id, nil, &raw)
	if strings.Contains(string(raw), "very secret password") {
		t.Fatal("password returned")
	}

	// Forbidden local paths and blocked network targets.
	for _, p := range []string{"/", "/etc/restic", "/proc", "/var/run/docker.sock"} {
		if code := admin.do("POST", "/backup-repositories", localRepoReq("bad", p, "pw"), nil); code != 400 {
			t.Errorf("path %s: %d", p, code)
		}
	}
	s3 := func(name, endpoint string) api.BackupRepositoryRequest {
		bucket, key, secret, pw := "backups", "AKIA", "s3 secret", "pw"
		return api.BackupRepositoryRequest{Name: name, Kind: api.BackupRepositoryKind("s3"), Config: api.BackupRepositoryConfig{
			Endpoint: &endpoint, Bucket: &bucket, AccessKeyId: &key, SecretAccessKey: &secret, Password: &pw}}
	}
	var apiErr api.Error
	if code := admin.do("POST", "/backup-repositories", s3("private", "https://minio.internal:9000"), &apiErr); code != 400 ||
		apiErr.Code != "destination_blocked" {
		t.Fatalf("private s3: %d %+v", code, apiErr)
	}
	for _, ep := range []string{"http://127.0.0.1:9000", "http://169.254.169.254", "https://unknown.invalid"} {
		if code := admin.do("POST", "/backup-repositories", s3("bad", ep), nil); code != 400 {
			t.Errorf("endpoint %s: %d", ep, code)
		}
	}
	pub := e.createRepo(admin, s3("public", "https://s3.example.com"))
	if pub.Config.SecretAccessKey != nil || !pub.SecretFields["secretAccessKey"] || deref(pub.Config.AccessKeyId) != "AKIA" {
		t.Fatalf("s3 repository: %+v", pub)
	}

	// Test before init, init, init again, test.
	var res api.BackupRepositoryTestResult
	if code := operator.do("POST", "/backup-repositories/"+r.Id+"/test", api.BackupHostRequest{}, &res); code != 200 || res.Ok || res.Initialized {
		t.Fatalf("test before init: %d %+v", code, res)
	}
	if code := viewer.do("POST", "/backup-repositories/"+r.Id+"/init", api.BackupHostRequest{}, nil); code != 403 {
		t.Fatalf("viewer init: %d", code)
	}
	if code := operator.do("POST", "/backup-repositories/"+r.Id+"/init", api.BackupHostRequest{}, &res); code != 200 || !res.Ok ||
		deref(res.ResticId) != "c0ffee" {
		t.Fatalf("init: %d %+v", code, res)
	}
	res = api.BackupRepositoryTestResult{}
	if code := operator.do("POST", "/backup-repositories/"+r.Id+"/init", api.BackupHostRequest{}, &res); code != 200 || !res.Ok ||
		!deref(res.AlreadyInitialized) {
		t.Fatalf("init again: %d %+v", code, res)
	}
	res = api.BackupRepositoryTestResult{}
	if code := operator.do("POST", "/backup-repositories/"+r.Id+"/test", api.BackupHostRequest{}, &res); code != 200 || !res.Ok ||
		deref(res.SnapshotCount) != 0 {
		t.Fatalf("test: %d %+v", code, res)
	}
	// The password reaches restic only through the environment. The usage
	// job may still append calls: read them under the lock.
	e.restic.mu.Lock()
	calls := slices.Clone(e.restic.calls)
	e.restic.mu.Unlock()
	for _, c := range calls {
		if c.op() == "df" { // usage measurement after init
			continue
		}
		if envValue(c.env, "RESTIC_PASSWORD") != "very secret password" || slices.ContainsFunc(c.args, func(a string) bool {
			return strings.Contains(a, "very secret")
		}) {
			t.Fatalf("call %+v", c.args)
		}
		if len(c.mounts) == 0 || c.mounts[0].Source != "/srv/backup/main" || c.mounts[0].Volume {
			t.Fatalf("local repository not mounted: %+v", c.mounts)
		}
	}

	// Updating keeps the password unless a new one is sent; a wrong one
	// shows up in the test.
	upd := localRepoReq("main", "/srv/backup/main", "")
	upd.Config.Password = nil
	if code := operator.do("PUT", "/backup-repositories/"+r.Id, upd, &r); code != 200 || !r.SecretFields["password"] || r.InitializedAt == nil {
		t.Fatalf("update: %d %+v", code, r)
	}
	upd.Config.Password = ptr("wrong")
	if code := operator.do("PUT", "/backup-repositories/"+r.Id, upd, nil); code != 200 {
		t.Fatalf("update password: %d", code)
	}
	res = api.BackupRepositoryTestResult{}
	if code := operator.do("POST", "/backup-repositories/"+r.Id+"/test", api.BackupHostRequest{}, &res); code != 200 || res.Ok || !res.Initialized {
		t.Fatalf("test wrong password: %d %+v", code, res)
	}
	if code := operator.do("GET", "/backup-repositories/"+r.Id, nil, &r); code != 200 || deref((*string)(r.LastCheckStatus)) != "error" {
		t.Fatalf("check status: %+v", r)
	}
	if code := viewer.do("DELETE", "/backup-repositories/"+pub.Id, nil, nil); code != 403 {
		t.Fatalf("viewer delete: %d", code)
	}
	if code := operator.do("DELETE", "/backup-repositories/"+pub.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}

func TestBackupPolicyRunAndRestore(t *testing.T) {
	e := newBackupEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	operator := e.userWithRole(admin, "otto", auth.RoleOperator)
	e.newRole(admin, "backupper", auth.PermBackupRead, auth.PermBackupManage, auth.PermBackupRun)
	backupper := e.userWithRole(admin, "bert", api.Role("backupper"))

	e.host.volumes["appdata"] = true
	e.host.running["db"], e.host.running["web"] = true, true
	repo := e.createRepo(operator, localRepoReq("main", "/srv/backup/main", "pw"))
	if code := operator.do("POST", "/backup-repositories/"+repo.Id+"/init", api.BackupHostRequest{}, nil); code != 200 {
		t.Fatalf("init: %d", code)
	}

	vol := "appdata"
	hooks := []api.BackupHook{
		{When: "before", Kind: "exec", Container: "db", Command: &[]string{"sh", "-c", "dump"}},
		{When: "before", Kind: "stop", Container: "web"},
		{When: "after", Kind: "exec", Container: "db", Command: &[]string{"rm", "/dump"}},
	}
	req := api.BackupPolicyRequest{Name: "nightly", EnvironmentId: "env-local", RepositoryId: repo.Id,
		Sources: []api.BackupSource{{Type: api.BackupSourceTypeVolume, Name: &vol}}, Hooks: &hooks, Tags: &[]string{"app"},
		Retention: &api.BackupRetention{KeepLast: ptr(1)}, Prune: ptr(true)}

	// Exec hooks need container:exec, reserved tags are refused.
	if code := backupper.do("POST", "/backup-policies", req, nil); code != 403 {
		t.Fatalf("policy with exec hooks without container:exec: %d", code)
	}
	if code := viewer.do("POST", "/backup-policies", req, nil); code != 403 {
		t.Fatalf("viewer create policy: %d", code)
	}
	bad := req
	bad.Tags = &[]string{"policy:x"}
	if code := operator.do("POST", "/backup-policies", bad, nil); code != 400 {
		t.Fatalf("reserved tag: %d", code)
	}
	var p api.BackupPolicy
	if code := operator.do("POST", "/backup-policies", req, &p); code != 201 || deref(p.RetentionDescription) == "" {
		t.Fatalf("create policy: %d %+v", code, p)
	}

	var types []api.JobTypeInfo
	if code := viewer.do("GET", "/job-types", nil, &types); code != 200 {
		t.Fatalf("job types: %d", code)
	}
	i := slices.IndexFunc(types, func(j api.JobTypeInfo) bool { return j.Name == jobBackup })
	if i < 0 || types[i].TargetSchema == nil || !strings.Contains(fmt.Sprint((*types[i].TargetSchema)["required"]), "policyId") {
		t.Fatalf("backup job type: %+v", types)
	}

	if code := viewer.do("POST", "/backup-policies/"+p.Id+"/run", nil, nil); code != 403 {
		t.Fatalf("viewer run: %d", code)
	}
	var snap string
	for range 2 {
		e.host.reset()
		var j api.Job
		if code := operator.do("POST", "/backup-policies/"+p.Id+"/run", nil, &j); code != 202 {
			t.Fatalf("run: %d", code)
		}
		d := operator.waitJob(j.Id)
		if d.Job.Status != api.JobStatusSucceeded {
			t.Fatalf("backup job: %+v", d.Job)
		}
		want := []string{"exec db sh -c dump", "stop web", "exec db rm /dump", "start web"}
		if got := e.host.calls(); !slices.Equal(got, want) {
			t.Fatalf("hooks: %v", got)
		}
	}
	bc := e.restic.op("backup")
	last := bc[len(bc)-1]
	if !slices.Equal(last.positional(), []string{"/data/appdata"}) || !slices.Equal(last.flags("host"), []string{"local"}) {
		t.Fatalf("backup args: %v", last.args)
	}
	tags := last.flags("tag")
	for _, want := range []string{"con10er", "policy:" + p.Id, "env:env-local", "volume:appdata", "app"} {
		if !slices.Contains(tags, want) {
			t.Fatalf("tag %s missing: %v", want, tags)
		}
	}
	if !slices.ContainsFunc(last.mounts, func(m backup.Mount) bool {
		return m.Volume && m.Source == "appdata" && m.Target == "/data/appdata" && m.ReadOnly
	}) || !slices.Equal(last.caps, backup.ReadCaps) {
		t.Fatalf("backup container: %+v %v", last.mounts, last.caps)
	}
	fc := e.restic.op("forget")
	if len(fc) != 2 || !slices.Equal(fc[1].flags("tag"), []string{"policy:" + p.Id}) || !slices.Contains(fc[1].args, "--prune") {
		t.Fatalf("forget: %+v", fc)
	}

	// The policy and the snapshot cache are updated; keep-last 1 left one.
	if code := viewer.do("GET", "/backup-policies/"+p.Id, nil, &p); code != 200 || deref((*string)(p.LastStatus)) != "succeeded" ||
		p.LastSnapshotId == nil || p.LastJobId == nil {
		t.Fatalf("policy after run: %d %+v", code, p)
	}
	var snaps api.BackupSnapshotList
	if code := viewer.do("GET", "/backup-repositories/"+repo.Id+"/snapshots?policyId="+p.Id, nil, &snaps); code != 200 ||
		len(snaps.Items) != 1 || snaps.Items[0].Id != *p.LastSnapshotId || !slices.Equal(snaps.Items[0].Volumes, []string{"appdata"}) {
		t.Fatalf("snapshots: %d %+v", code, snaps)
	}
	snap = snaps.Items[0].Id

	// Browse.
	var ls api.BackupSnapshotListing
	if code := viewer.do("GET", "/backup-repositories/"+repo.Id+"/snapshots/"+snap+"/ls?path=/data/appdata", nil, &ls); code != 200 ||
		len(ls.Entries) != 2 || ls.Entries[0].Name != "sub" || ls.Entries[1].Name != "a.txt" {
		t.Fatalf("ls: %d %+v", code, ls)
	}
	if code := viewer.do("GET", "/backup-repositories/"+repo.Id+"/snapshots/"+snap+"/ls?path=/../etc", nil, nil); code != 400 {
		t.Fatalf("ls with ..: %d", code)
	}

	// Restore: needs backup:restore, in place needs confirm.
	restore := func(c *cl, body api.BackupRestoreRequest) (api.Job, int) {
		var j api.Job
		code := c.do("POST", "/backup-repositories/"+repo.Id+"/snapshots/"+snap+"/restore", body, &j)
		return j, code
	}
	if _, code := restore(viewer, api.BackupRestoreRequest{SourcePath: "/data/appdata", TargetVolume: ptr("copy")}); code != 403 {
		t.Fatalf("viewer restore: %d", code)
	}
	if _, code := restore(backupper, api.BackupRestoreRequest{SourcePath: "/data/appdata", TargetVolume: ptr("copy")}); code != 403 {
		t.Fatalf("restore without backup:restore: %d", code)
	}
	if _, code := restore(operator, api.BackupRestoreRequest{SourcePath: "/data/appdata", InPlace: ptr(true)}); code != 400 {
		t.Fatalf("in place without confirm: %d", code)
	}
	if _, code := restore(operator, api.BackupRestoreRequest{SourcePath: "/data/appdata", TargetVolume: ptr("bad name!")}); code != 400 {
		t.Fatalf("invalid volume: %d", code)
	}
	e.host.reset()
	j, code := restore(operator, api.BackupRestoreRequest{SourcePath: "/data/appdata", TargetVolume: ptr("copy"), Includes: &[]string{"/a.txt"}})
	if code != 202 {
		t.Fatalf("restore: %d", code)
	}
	if d := operator.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("restore job: %+v", d.Job)
	}
	rc := e.restic.op("restore")
	if len(rc) != 1 || !slices.Equal(rc[0].positional(), []string{snap + ":/data/appdata"}) || !slices.Equal(rc[0].flags("include"), []string{"/a.txt"}) ||
		!slices.ContainsFunc(rc[0].mounts, func(m backup.Mount) bool { return m.Volume && m.Source == "copy" && m.Target == "/restore" }) {
		t.Fatalf("restore call: %+v", rc)
	}
	if got := e.host.calls(); !slices.Equal(got, []string{"create volume copy"}) {
		t.Fatalf("restore host calls: %v", got)
	}
	// The volume exists now.
	j, _ = restore(operator, api.BackupRestoreRequest{SourcePath: "/data/appdata", TargetVolume: ptr("copy")})
	if d := operator.waitJob(j.Id); d.Job.Status != api.JobStatusFailed {
		t.Fatalf("restore into existing volume: %+v", d.Job)
	}

	// In place with stopping the containers using the volume.
	e.host.reset()
	e.host.using["appdata"] = []string{"web"}
	j, code = restore(operator, api.BackupRestoreRequest{SourcePath: "/data/appdata", InPlace: ptr(true), Confirm: ptr(true), StopContainers: ptr(true)})
	if code != 202 {
		t.Fatalf("restore in place: %d", code)
	}
	if d := operator.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("restore in place job: %+v", d.Job)
	}
	if got := e.host.calls(); !slices.Equal(got, []string{"stop web", "start web"}) {
		t.Fatalf("in place host calls: %v", got)
	}

	// Check and prune jobs.
	var cj api.Job
	if code := viewer.do("POST", "/backup-repositories/"+repo.Id+"/check", api.BackupCheckRequest{}, nil); code != 403 {
		t.Fatalf("viewer check: %d", code)
	}
	if code := operator.do("POST", "/backup-repositories/"+repo.Id+"/check", api.BackupCheckRequest{ReadDataSubset: ptr("5%")}, &cj); code != 202 {
		t.Fatalf("check: %d", code)
	}
	if d := operator.waitJob(cj.Id); d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("check job: %+v", d.Job)
	}
	if c := e.restic.op("check"); len(c) != 1 || !slices.Equal(c[0].flags("read-data-subset"), []string{"5%"}) {
		t.Fatalf("check call: %+v", c)
	}
	if code := operator.do("POST", "/backup-repositories/"+repo.Id+"/prune", api.BackupHostRequest{}, &cj); code != 202 {
		t.Fatalf("prune: %d", code)
	}
	if d := operator.waitJob(cj.Id); d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("prune job: %+v", d.Job)
	}

	// A repository in use cannot be deleted.
	if code := operator.do("DELETE", "/backup-repositories/"+repo.Id, nil, nil); code != 409 {
		t.Fatalf("delete used repository: %d", code)
	}
}

func TestBackupFailureRestartsContainers(t *testing.T) {
	e := newBackupEnv(t)
	admin := e.admin()
	e.host.volumes["appdata"] = true
	e.host.running["web"] = true
	// Not initialized: restic fails permanently, after the before hooks.
	repo := e.createRepo(admin, localRepoReq("main", "/srv/backup/main", "pw"))
	vol := "appdata"
	hooks := []api.BackupHook{{When: "before", Kind: "stop", Container: "web"}}
	var p api.BackupPolicy
	if code := admin.do("POST", "/backup-policies", api.BackupPolicyRequest{Name: "p", EnvironmentId: "env-local", RepositoryId: repo.Id,
		Sources: []api.BackupSource{{Type: api.BackupSourceTypeVolume, Name: &vol}}, Hooks: &hooks}, &p); code != 201 {
		t.Fatalf("create policy: %d", code)
	}
	j, code := admin.createJob(jobBackup, "env-local", map[string]any{"policyId": p.Id})
	if code != 202 {
		t.Fatalf("create job: %d", code)
	}
	d := admin.waitJob(j.Id)
	if d.Job.Status != api.JobStatusFailed || !strings.Contains(deref(d.Job.Error), "nicht initialisiert") {
		t.Fatalf("job: %+v", d.Job)
	}
	if got := e.host.calls(); !slices.Equal(got, []string{"stop web", "start web"}) {
		t.Fatalf("host calls: %v", got)
	}
	if code := admin.do("GET", "/backup-policies/"+p.Id, nil, &p); code != 200 || deref((*string)(p.LastStatus)) != "failed" || p.LastError == nil {
		t.Fatalf("policy: %+v", p)
	}
	// A missing volume fails without running restic.
	delete(e.host.volumes, "appdata")
	n := len(e.restic.op("backup"))
	j, _ = admin.createJob(jobBackup, "env-local", map[string]any{"policyId": p.Id})
	if d := admin.waitJob(j.Id); d.Job.Status != api.JobStatusFailed || len(e.restic.op("backup")) != n {
		t.Fatalf("missing volume: %+v", d.Job)
	}
}
