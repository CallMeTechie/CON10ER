package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"golang.org/x/crypto/ssh"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

func testHostKey(t *testing.T) (string, string) {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pk, _ := ssh.NewPublicKey(pub)
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk))), ssh.FingerprintSHA256(pk)
}

func sftpReq(name, hostKey string, cfg api.BackupRepositoryConfig) api.BackupRepositoryRequest {
	cfg.Host, cfg.Port, cfg.User, cfg.Path = ptr("sftp.example.com"), ptr(23), ptr("u412877"), ptr("/backups/con10er")
	cfg.Password = ptr("repo password")
	if hostKey != "" {
		cfg.HostKey = &hostKey
	}
	return api.BackupRepositoryRequest{Name: name, Kind: api.BackupRepositoryKindSftp, Config: cfg}
}

func TestBackupSFTPTarget(t *testing.T) {
	e := newBackupEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	hostKey, fingerprint := testHostKey(t)
	e.restic.hostKey = hostKey

	// Generated key: the browser only gets the public key and a sealed blob.
	if code := viewer.do("POST", "/backup-repositories/ssh-key", api.BackupSSHKeyRequest{}, nil); code != 403 {
		t.Fatalf("viewer generate: %d", code)
	}
	var key api.BackupSSHKey
	if code := admin.do("POST", "/backup-repositories/ssh-key", api.BackupSSHKeyRequest{Comment: ptr("con10er@storagebox")}, &key); code != 200 ||
		!strings.HasPrefix(key.PublicKey, "ssh-ed25519 ") || !strings.HasSuffix(key.PublicKey, " con10er@storagebox") || key.SealedKey == "" ||
		strings.Contains(key.SealedKey, "PRIVATE") {
		t.Fatalf("generate: %d %+v", code, key)
	}

	// Host key scan runs ssh-keyscan on a host.
	var scan api.BackupHostKeyScan
	if code := admin.do("POST", "/backup-repositories/host-key", api.BackupHostKeyScanRequest{Host: "sftp.example.com", Port: ptr(23)}, &scan); code != 200 ||
		len(scan.Keys) != 1 || scan.Keys[0].Type != "ssh-ed25519" || scan.Keys[0].Fingerprint != fingerprint || scan.EnvironmentName != "local" {
		t.Fatalf("scan: %d %+v", code, scan)
	}
	if code := admin.do("POST", "/backup-repositories/host-key", api.BackupHostKeyScanRequest{Host: "-oProxyCommand=x"}, nil); code != 400 {
		t.Fatalf("scan bad host: %d", code)
	}
	ks := e.restic.op("ssh-keyscan")
	if len(ks) != 1 || !slices.Equal(ks[0].args, []string{"ssh-keyscan", "-T", "15", "-p", "23", "sftp.example.com"}) || len(ks[0].caps) != 0 {
		t.Fatalf("keyscan call: %+v", ks)
	}

	// Test before creating: space and path state from sftp.
	var res api.BackupRepositoryTestResult
	tr := api.BackupRepositoryTestRequest{Kind: api.BackupRepositoryKindSftp, Config: sftpReq("x", scan.Keys[0].Key,
		api.BackupRepositoryConfig{SshKeySealed: &key.SealedKey}).Config}
	if code := admin.do("POST", "/backup-repositories/test-config", tr, &res); code != 200 || !res.Ok || deref(res.TotalBytes) != 1073741824*1024 ||
		deref(res.PathExists) {
		t.Fatalf("test config: %d %+v", code, res)
	}

	// The host key is required; secrets are never returned.
	if code := admin.do("POST", "/backup-repositories", sftpReq("storagebox", "", api.BackupRepositoryConfig{SshKeySealed: &key.SealedKey}), nil); code != 400 {
		t.Fatalf("without host key: %d", code)
	}
	r := e.createRepo(admin, sftpReq("storagebox", scan.Keys[0].Key, api.BackupRepositoryConfig{SshKeySealed: &key.SealedKey}))
	if !strings.HasPrefix(deref(r.Config.SshPublicKey), strings.Join(strings.Fields(key.PublicKey)[:2], " ")) || r.HostKey == nil ||
		r.HostKey.Fingerprint != fingerprint || !r.SecretFields["sshPrivateKey"] {
		t.Fatalf("repository: %+v", r)
	}
	var raw json.RawMessage
	admin.do("GET", "/backup-repositories/"+r.Id, nil, &raw)
	if strings.Contains(string(raw), "PRIVATE KEY") || strings.Contains(string(raw), "repo password") {
		t.Fatal("secret returned")
	}

	// restic gets the key and the pinned host key as files and uses its own ssh command.
	if code := admin.do("POST", "/backup-repositories/"+r.Id+"/init", api.BackupHostRequest{}, &res); code != 200 || !res.Ok {
		t.Fatalf("init: %d %+v", code, res)
	}
	ic := e.restic.op("init")
	if len(ic) != 1 {
		t.Fatalf("init calls: %+v", ic)
	}
	cmd := ic[0].flags("option")
	if len(cmd) != 1 || !strings.Contains(cmd[0], "sftp.command=ssh -F /dev/null -i /ssh/id") || !strings.Contains(cmd[0], "-p 23 u412877@sftp.example.com -s sftp") ||
		!strings.Contains(cmd[0], "StrictHostKeyChecking=yes") {
		t.Fatalf("sftp command: %v", ic[0].args)
	}
	files := map[string]string{}
	for _, f := range ic[0].files {
		files[f.Path] = string(f.Data)
	}
	if !strings.Contains(files["/ssh/id"], "OPENSSH PRIVATE KEY") || files["/ssh/known_hosts"] != "[sftp.example.com]:23 "+scan.Keys[0].Key+"\n" {
		t.Fatalf("ssh files: %v", files)
	}
	if envValue(ic[0].env, "RESTIC_REPOSITORY") != "sftp://u412877@sftp.example.com:23//backups/con10er" {
		t.Fatalf("repository url: %v", ic[0].env)
	}

	// Usage of an SFTP target comes from statvfs.
	var j api.Job
	if code := admin.do("POST", "/backup-repositories/"+r.Id+"/usage", api.BackupHostRequest{}, &j); code != 202 {
		t.Fatalf("usage: %d", code)
	}
	if d := admin.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("usage job: %+v", d.Job)
	}
	admin.do("GET", "/backup-repositories/"+r.Id, nil, &r)
	if u := r.Usage; u == nil || deref(u.TotalBytes) != 1073741824*1024 || deref(u.UsedBytes) != 429496730*1024 || deref(u.TotalIsQuota) {
		t.Fatalf("usage: %+v", r.Usage)
	}

	// A changed host key is noticed and shown until a new key is pinned.
	newKey, newFP := testHostKey(t)
	e.restic.hostKey, e.restic.sftpMismatch = newKey, true
	res = api.BackupRepositoryTestResult{}
	if code := admin.do("POST", "/backup-repositories/"+r.Id+"/test", api.BackupHostRequest{}, &res); code != 200 || res.Ok || !deref(res.HostKeyMismatch) {
		t.Fatalf("test with changed key: %d %+v", code, res)
	}
	admin.do("GET", "/backup-repositories/"+r.Id, nil, &r)
	if r.HostKeyChanged == nil || r.HostKeyChanged.Seen == nil || r.HostKeyChanged.Seen.Fingerprint != newFP || r.HostKey.Fingerprint != fingerprint {
		t.Fatalf("host key change: %+v", r.HostKeyChanged)
	}
	e.restic.sftpMismatch = false
	upd := sftpReq("storagebox", newKey, api.BackupRepositoryConfig{})
	upd.Config.Password = nil
	id := r.Id
	r = api.BackupRepository{}
	if code := admin.do("PUT", "/backup-repositories/"+id, upd, &r); code != 200 || r.HostKeyChanged != nil || r.HostKey.Fingerprint != newFP ||
		!r.SecretFields["sshPrivateKey"] {
		t.Fatalf("accept new key: %d %+v", code, r)
	}

	// A pasted key with passphrase is decrypted once and stored sealed.
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "pasted", []byte("geheim"))
	if err != nil {
		t.Fatal(err)
	}
	pasted := string(pem.EncodeToMemory(block))
	var apiErr api.Error
	if code := admin.do("POST", "/backup-repositories", sftpReq("pasted", hostKey, api.BackupRepositoryConfig{SshPrivateKey: &pasted}), &apiErr); code != 400 ||
		!strings.Contains(apiErr.Message, "Passphrase") {
		t.Fatalf("missing passphrase: %d %+v", code, apiErr)
	}
	if code := admin.do("POST", "/backup-repositories", sftpReq("pasted", hostKey, api.BackupRepositoryConfig{SshPrivateKey: &pasted,
		SshKeyPassphrase: ptr("falsch")}), nil); code != 400 {
		t.Fatalf("wrong passphrase: %d", code)
	}
	p2 := e.createRepo(admin, sftpReq("pasted", hostKey, api.BackupRepositoryConfig{SshPrivateKey: &pasted, SshKeyPassphrase: ptr("geheim")}))
	signer, _ := ssh.NewSignerFromKey(priv)
	if want := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))); !strings.HasPrefix(deref(p2.Config.SshPublicKey), want) {
		t.Fatalf("public key of pasted key: %q", deref(p2.Config.SshPublicKey))
	}

	// A quota set on the target is used as its total.
	q := sftpReq("pasted", hostKey, api.BackupRepositoryConfig{QuotaBytes: ptr(int64(2000))})
	q.Config.Password = nil
	if code := admin.do("PUT", "/backup-repositories/"+p2.Id, q, &p2); code != 200 || p2.Usage == nil || !deref(p2.Usage.TotalIsQuota) ||
		deref(p2.Usage.TotalBytes) != 2000 {
		t.Fatalf("quota: %d %+v", code, p2.Usage)
	}
}

func TestBackupDatabasePolicy(t *testing.T) {
	dataDir := t.TempDir()
	fr := &fakeRestic{repos: map[string]*fakeRepo{}}
	e := &backupEnv{restic: fr, host: newFakeHost()}
	e.env = newEnvWith(t, func(o *Options) {
		o.BackupExecutor = func(_ *client.Client, ex *backup.ContainerExecutor) restic.Executor { return fakeExec{f: fr, ex: ex} }
		o.BackupHost = func(*client.Client) backup.Host { return e.host }
		o.DataDir = dataDir
		if o.DBDriver == config.DriverSQLite {
			o.DBDSN = filepath.Join(dataDir, "con10er.db")
		}
	})
	// What differs between the two databases.
	driver, name, head := "sqlite", "con10er.db", "SQLite format 3"
	if onPostgres(e.db) {
		driver, name, head = "postgres", "con10er.dump", "PGDMP"
	}
	admin := e.admin()
	viewer := e.userWithRole(admin, "vic", auth.RoleViewer)
	repo := e.createRepo(admin, localRepoReq("main", "/srv/backup/main", "pw"))
	if code := admin.do("POST", "/backup-repositories/"+repo.Id+"/init", api.BackupHostRequest{}, nil); code != 200 {
		t.Fatalf("init: %d", code)
	}

	vol := "appdata"
	db := api.BackupSource{Type: api.BackupSourceTypeDatabase, BeforeUpdate: ptr(true)}
	req := api.BackupPolicyRequest{Name: "CON10ER-Datenbank", EnvironmentId: "env-local", RepositoryId: repo.Id, Sources: []api.BackupSource{db,
		{Type: api.BackupSourceTypeVolume, Name: &vol}}, Retention: &api.BackupRetention{KeepDaily: ptr(7)}}
	if code := admin.do("POST", "/backup-policies", req, nil); code != 400 {
		t.Fatalf("database with other sources: %d", code)
	}
	req.Sources = []api.BackupSource{db}
	req.Hooks = &[]api.BackupHook{{When: "before", Kind: "stop", Container: "x"}}
	if code := admin.do("POST", "/backup-policies", req, nil); code != 400 {
		t.Fatalf("database with hooks: %d", code)
	}
	req.Hooks = nil
	var p api.BackupPolicy
	if code := admin.do("POST", "/backup-policies", req, &p); code != 201 || !deref(p.Builtin) || !deref(p.Sources[0].BeforeUpdate) {
		t.Fatalf("create: %d %+v", code, p)
	}

	var j api.Job
	if code := admin.do("POST", "/backup-policies/"+p.Id+"/run", nil, &j); code != 202 {
		t.Fatalf("run: %d", code)
	}
	if d := admin.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("job: %+v", d.Job)
	}
	dbFile := filepath.ToSlash(filepath.Join(dataDir, name))
	bc := e.restic.op("backup")
	if len(bc) != 1 || !slices.Equal(bc[0].positional(), []string{dbFile}) {
		t.Fatalf("backup call: %+v", bc)
	}
	tags := bc[0].flags("tag")
	for _, want := range []string{"con10er", "policy:" + p.Id, "db:" + driver, "reason:manual"} {
		if !slices.Contains(tags, want) {
			t.Fatalf("tag %s missing: %v", want, tags)
		}
	}
	if !slices.ContainsFunc(tags, func(s string) bool { return strings.HasPrefix(s, "schema:") && s != "schema:0" }) {
		t.Fatalf("schema tag: %v", tags)
	}
	if got := e.restic.fileHeads[dbFile]; !strings.HasPrefix(got, head) {
		t.Fatalf("database copy: %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(dataDir, "work", "db-backup", "*")); len(left) != 0 {
		t.Fatalf("temporary copy left: %v", left)
	}

	// The hook used before updates.
	jobsRun, err := e.h.BackupDatabase(context.Background(), DatabaseBackupRequest{Reason: DatabaseBackupUpdate, UpdateTo: "0.2.1", Wait: true})
	if err != nil || len(jobsRun) != 1 || jobsRun[0].Status != store.JobSucceeded {
		t.Fatalf("BackupDatabase: %v %+v", err, jobsRun)
	}
	bc = e.restic.op("backup")
	if tags := bc[len(bc)-1].flags("tag"); !slices.Contains(tags, "reason:update") || !slices.Contains(tags, "update-to:0.2.1") {
		t.Fatalf("update tags: %v", tags)
	}

	var list api.BackupSnapshotList
	admin.do("GET", "/backup-repositories/"+repo.Id+"/snapshots", nil, &list)
	if len(list.Items) != 2 || string(deref(list.Items[0].Database)) != driver || deref(list.Items[0].SchemaVersion) == 0 {
		t.Fatalf("snapshots: %+v", list.Items)
	}
	var snap api.BackupSnapshot
	for _, s := range list.Items {
		if deref((*string)(s.Reason)) == "update" {
			snap = s
		}
	}
	if deref(snap.UpdateTo) != "0.2.1" {
		t.Fatalf("update snapshot: %+v", list.Items)
	}

	// Restore instructions, never with secrets.
	if code := viewer.do("GET", "/backup-repositories/"+repo.Id+"/snapshots/"+snap.Id+"/database-restore", nil, nil); code != 403 {
		t.Fatalf("viewer restore instructions: %d", code)
	}
	var ins api.BackupDatabaseRestore
	if code := admin.do("GET", "/backup-repositories/"+repo.Id+"/snapshots/"+snap.Id+"/database-restore", nil, &ins); code != 200 ||
		len(ins.Variants) != 3 || string(ins.Driver) != driver || ins.CurrentSchemaVersion == 0 {
		t.Fatalf("instructions: %d %+v", code, ins)
	}
	b, _ := json.Marshal(ins)
	if strings.Contains(string(b), "\"pw\"") || strings.Contains(string(b), "RESTIC_PASSWORD=pw") {
		t.Fatal("password in instructions")
	}
	restore, load := "restore "+snap.ShortId+" --target / --include "+dbFile, dbFile+"-wal"
	if onPostgres(e.db) {
		restore, load = "dump "+snap.ShortId+" "+dbFile+" > con10er.dump", "pg_restore --clean --if-exists"
	}
	for _, v := range ins.Variants {
		if !strings.Contains(v.Script, restore) || !strings.Contains(v.Script, load) ||
			!strings.Contains(v.Script, v.StopCommand) {
			t.Fatalf("variant %s: %s", v.Type, v.Script)
		}
	}

	var ov api.BackupOverview
	if code := viewer.do("GET", "/backup-overview", nil, &ov); code != 200 || ov.Policies != 1 || ov.BuiltinPolicies != 1 || ov.Succeeded24h != 2 ||
		ov.Snapshots != 2 || string(ov.Database.Driver) != driver || ov.Database.SchemaVersion == 0 {
		t.Fatalf("overview: %d %+v", code, ov)
	}

	if code := admin.do("DELETE", "/backup-policies/"+p.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if _, err := e.h.BackupDatabase(context.Background(), DatabaseBackupRequest{Reason: DatabaseBackupUpdate}); !errors.Is(err, ErrNoDatabaseBackupPolicy) {
		t.Fatalf("without policy: %v", err)
	}
}

func TestBackupBindMountSource(t *testing.T) {
	e := newBackupEnv(t)
	admin := e.admin()
	ctx := context.Background()
	st := store.Stack{ID: "st-shop", EnvironmentID: "env-local", Name: "shop", CreatedAt: time.Now(), CreatedBy: "admin", DraftCompose: "services: {}\n"}
	if err := e.db.CreateStack(ctx, st); err != nil {
		t.Fatal(err)
	}
	e.host.binds["shop"] = []backup.BindMount{
		{Source: "/srv/stacks/shop/uploads", Destination: "/app/uploads", WorkingDir: "/srv/stacks/shop", Services: []string{"web"}},
		{Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock", WorkingDir: "/srv/stacks/shop"},
		{Source: "/opt/shared", Destination: "/shared", WorkingDir: "/srv/stacks/shop"},
	}
	var mounts []api.BackupBindMount
	if code := admin.do("GET", "/backup-bind-mounts?environmentId=env-local&stackId=st-shop", nil, &mounts); code != 200 || len(mounts) != 2 ||
		mounts[0].Label != "./uploads" || mounts[1].Label != "/opt/shared" {
		t.Fatalf("bind mounts: %d %+v", code, mounts)
	}
	repo := e.createRepo(admin, localRepoReq("main", "/srv/backup/main", "pw"))
	admin.do("POST", "/backup-repositories/"+repo.Id+"/init", api.BackupHostRequest{}, nil)
	src := func(path string) api.BackupSource {
		return api.BackupSource{Type: api.BackupSourceTypeBindMount, StackId: ptr("st-shop"), Path: &path}
	}
	req := api.BackupPolicyRequest{Name: "shop", EnvironmentId: "env-local", RepositoryId: repo.Id, Sources: []api.BackupSource{src("/var/run/docker.sock")}}
	if code := admin.do("POST", "/backup-policies", req, nil); code != 400 {
		t.Fatalf("socket as source: %d", code)
	}
	req.Sources = []api.BackupSource{src("/srv/stacks/shop/uploads")}
	var p api.BackupPolicy
	if code := admin.do("POST", "/backup-policies", req, &p); code != 201 || deref(p.Sources[0].Label) != "./uploads" {
		t.Fatalf("create: %d %+v", code, p)
	}
	var j api.Job
	admin.do("POST", "/backup-policies/"+p.Id+"/run", nil, &j)
	if d := admin.waitJob(j.Id); d.Job.Status != api.JobStatusSucceeded {
		t.Fatalf("job: %+v", d.Job)
	}
	bc := e.restic.op("backup")
	last := bc[len(bc)-1]
	if !slices.Equal(last.positional(), []string{"/bind/shop/uploads"}) || !slices.Contains(last.flags("tag"), "bind:shop") ||
		!slices.ContainsFunc(last.mounts, func(m backup.Mount) bool {
			return !m.Volume && m.Source == "/srv/stacks/shop/uploads" && m.Target == "/bind/shop/uploads" && m.ReadOnly
		}) {
		t.Fatalf("backup: %v %+v", last.args, last.mounts)
	}
	var list api.BackupSnapshotList
	admin.do("GET", "/backup-repositories/"+repo.Id+"/snapshots", nil, &list)
	if len(list.Items) != 1 || list.Items[0].BindMounts == nil || (*list.Items[0].BindMounts)[0] != "/bind/shop/uploads" {
		t.Fatalf("snapshot: %+v", list.Items)
	}
	// The mount disappeared from the stack: the run fails instead of
	// backing up an arbitrary host path.
	e.host.binds["shop"] = nil
	admin.do("POST", "/backup-policies/"+p.Id+"/run", nil, &j)
	if d := admin.waitJob(j.Id); d.Job.Status != api.JobStatusFailed {
		t.Fatalf("job without mount: %+v", d.Job)
	}
}
