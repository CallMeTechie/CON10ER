package restic

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRepositoryURLAndEnv(t *testing.T) {
	tests := []struct {
		name string
		repo Repository
		url  string
		env  []string
	}{
		{"local", Repository{Kind: KindLocal, Path: "/backup/repo", Password: "pw"},
			"/backup/repo", nil},
		{"sftp", Repository{Kind: KindSFTP, User: "bak", Host: "nas.lan", Path: "/srv/restic", Password: "pw"},
			"sftp:bak@nas.lan:/srv/restic", nil},
		{"sftp relative no user", Repository{Kind: KindSFTP, Host: "nas.lan", Port: 22, Path: "restic", Password: "pw"},
			"sftp:nas.lan:restic", nil},
		{"sftp port", Repository{Kind: KindSFTP, User: "bak", Host: "nas.lan", Port: 2222, Path: "/srv/restic", Password: "pw"},
			"sftp://bak@nas.lan:2222//srv/restic", nil},
		{"sftp ipv6", Repository{Kind: KindSFTP, User: "bak", Host: "::1", Path: "/srv/restic", Password: "pw"},
			"sftp://bak@[::1]:22//srv/restic", nil},
		{"s3", Repository{Kind: KindS3, Endpoint: "https://s3.example.com/", Bucket: "backups", Prefix: "/host1/", Region: "eu-central-1",
			AccessKeyID: "AKID", SecretAccessKey: "s3cret", Password: "pw"},
			"s3:https://s3.example.com/backups/host1",
			[]string{"AWS_ACCESS_KEY_ID=AKID", "AWS_SECRET_ACCESS_KEY=s3cret", "AWS_DEFAULT_REGION=eu-central-1"}},
		{"s3 no prefix", Repository{Kind: KindS3, Endpoint: "http://minio:9000", Bucket: "backups", AccessKeyID: "a", SecretAccessKey: "b", Password: "pw"},
			"s3:http://minio:9000/backups", []string{"AWS_ACCESS_KEY_ID=a", "AWS_SECRET_ACCESS_KEY=b"}},
		{"b2", Repository{Kind: KindB2, Bucket: "my-bucket", Prefix: "con10er/host1", AccountID: "id1", AccountKey: "key1", Password: "pw"},
			"b2:my-bucket:con10er/host1", []string{"B2_ACCOUNT_ID=id1", "B2_ACCOUNT_KEY=key1"}},
		{"b2 no prefix", Repository{Kind: KindB2, Bucket: "my-bucket", AccountID: "id1", AccountKey: "key1", Password: "pw"},
			"b2:my-bucket", []string{"B2_ACCOUNT_ID=id1", "B2_ACCOUNT_KEY=key1"}},
		{"rest", Repository{Kind: KindREST, RESTURL: "https://alice@rest.example.com:8000/alice/", RESTPassword: "restpw", Password: "pw"},
			"rest:https://rest.example.com:8000/alice/", []string{"RESTIC_REST_USERNAME=alice", "RESTIC_REST_PASSWORD=restpw"}},
		{"rest anonymous", Repository{Kind: KindREST, RESTURL: "http://10.0.0.5:8000/", Password: "pw"},
			"rest:http://10.0.0.5:8000/", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.repo.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			if got := tc.repo.URL(); got != tc.url {
				t.Fatalf("URL = %q, want %q", got, tc.url)
			}
			want := append([]string{"RESTIC_REPOSITORY=" + tc.url, "RESTIC_PASSWORD=pw"}, tc.env...)
			if got := tc.repo.Env(); !reflect.DeepEqual(got, want) {
				t.Fatalf("Env = %q, want %q", got, want)
			}
		})
	}
}

func TestRepositoryValidate(t *testing.T) {
	bad := []Repository{
		{Kind: KindLocal, Path: "/x"},
		{Kind: "ftp", Path: "/x", Password: "pw"},
		{Password: "pw"},
		{Kind: KindLocal, Path: "relative", Password: "pw"},
		{Kind: KindLocal, Path: "/a/../b", Password: "pw"},
		{Kind: KindLocal, Path: "/x", Password: "p\nw"},
		{Kind: KindSFTP, Host: "-oProxyCommand=evil", Path: "/x", Password: "pw"},
		{Kind: KindSFTP, User: "-x", Host: "h", Path: "/x", Password: "pw"},
		{Kind: KindSFTP, Host: "h", Port: 70000, Path: "/x", Password: "pw"},
		{Kind: KindSFTP, Host: "h", Password: "pw"},
		{Kind: KindS3, Endpoint: "s3.example.com", Bucket: "bk1", AccessKeyID: "a", SecretAccessKey: "b", Password: "pw"},
		{Kind: KindS3, Endpoint: "https://u:p@s3.example.com", Bucket: "bk1", AccessKeyID: "a", SecretAccessKey: "b", Password: "pw"},
		{Kind: KindS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKeyID: "a", SecretAccessKey: "b", Password: "pw"},
		{Kind: KindS3, Endpoint: "https://s3.example.com", Bucket: "bk1", Password: "pw"},
		{Kind: KindB2, Bucket: "short", AccountID: "a", AccountKey: "b", Password: "pw"},
		{Kind: KindB2, Bucket: "my-bucket", Password: "pw"},
		{Kind: KindREST, RESTURL: "https://u:secret@rest.example.com/", Password: "pw"},
		{Kind: KindREST, RESTURL: "ftp://rest.example.com/", Password: "pw"},
	}
	for i, r := range bad {
		if err := r.Validate(); err == nil {
			t.Errorf("case %d (%+v): expected error", i, r)
		}
	}
}

func TestSecretFieldsAndRedactor(t *testing.T) {
	r := Repository{Kind: KindS3, SecretAccessKey: "topsecret", Password: "repopw"}
	if got := r.SecretFields(); !slices.Equal(got, []string{"password", "secretAccessKey"}) {
		t.Fatalf("SecretFields = %v", got)
	}
	if got := (Repository{Kind: KindREST}).SecretFields(); !slices.Contains(got, "restPassword") {
		t.Fatalf("rest SecretFields = %v", got)
	}
	out := r.Redactor().Redact("key topsecret pw repopw url https://bob:hunter2@x.example/")
	if strings.Contains(out, "topsecret") || strings.Contains(out, "repopw") || strings.Contains(out, "hunter2") {
		t.Fatalf("not redacted: %q", out)
	}
	if !strings.Contains(out, "https://bob:***@x.example/") {
		t.Fatalf("url not redacted as expected: %q", out)
	}
}

func TestPolicy(t *testing.T) {
	p := Policy{KeepLast: 3, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 12, KeepWithin: "1y2m", Tags: []string{"job-7", "auto"}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	want := []string{"--keep-last=3", "--keep-daily=7", "--keep-weekly=4", "--keep-monthly=12", "--keep-within=1y2m", "--tag=job-7,auto"}
	if got := p.Args(); !slices.Equal(got, want) {
		t.Fatalf("Args = %q", got)
	}
	if got := p.Describe("de"); got != "letzte 3, 7 täglich, 4 wöchentlich, 12 monatlich, alle innerhalb 1y2m" {
		t.Fatalf("Describe(de) = %q", got)
	}
	if got := p.Describe("en"); got != "last 3, 7 daily, 4 weekly, 12 monthly, all within 1y2m" {
		t.Fatalf("Describe(en) = %q", got)
	}
	for _, bad := range []Policy{{}, {KeepDaily: -1}, {KeepWithin: "7 days"}, {KeepLast: 1, Tags: []string{"a,b"}}} {
		if bad.Validate() == nil {
			t.Errorf("%+v: expected error", bad)
		}
	}
}

func TestHookValidate(t *testing.T) {
	good := []Hook{
		{When: HookBefore, Kind: HookExec, Container: "db", Command: []string{"pg_dumpall", "-f", "/dump.sql"}, Timeout: time.Minute},
		{When: HookBefore, Kind: HookStop, Container: "app_1"},
		{When: HookAfter, Kind: HookStart, Container: "app_1"},
	}
	for _, h := range good {
		if err := h.Validate(); err != nil {
			t.Errorf("%+v: %v", h, err)
		}
	}
	bad := []Hook{
		{When: "during", Kind: HookStop, Container: "db"},
		{When: HookBefore, Kind: "kill", Container: "db"},
		{When: HookBefore, Kind: HookExec, Container: "db"},
		{When: HookBefore, Kind: HookStop, Container: "db", Command: []string{"x"}},
		{When: HookBefore, Kind: HookStop, Container: "-db"},
		{When: HookBefore, Kind: HookStop, Container: "db", Timeout: -time.Second},
	}
	for _, h := range bad {
		if h.Validate() == nil {
			t.Errorf("%+v: expected error", h)
		}
	}
}

func TestParseBackup(t *testing.T) {
	var statuses []BackupStatus
	var errs []BackupError
	in := append(fixture(t, "backup_stdout.jsonl"), fixture(t, "backup_stderr.jsonl")...)
	sum, err := parseBackup(bytes.NewReader(in), func(s BackupStatus) { statuses = append(statuses, s) },
		func(e BackupError) { errs = append(errs, e) })
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 2 || statuses[0].PercentDone != 0.25 || statuses[0].CurrentFiles[0] != "/srv/data/a.txt" || statuses[1].ErrorCount != 1 {
		t.Fatalf("statuses = %+v", statuses)
	}
	if !strings.HasPrefix(sum.SnapshotID, "8f1e2d3c") || sum.FilesNew != 3 || sum.DataAdded != 5120 || sum.TotalDuration != 2.5 ||
		!sum.BackupEnd.Equal(time.Date(2026, 1, 2, 3, 4, 7, 5e8, time.UTC)) {
		t.Fatalf("summary = %+v", sum)
	}
	if len(errs) != 2 || errs[0].Item != "/srv/data/locked" || !strings.Contains(errs[0].Message, "permission denied") ||
		errs[1].Message != "lstat /srv/data/gone: no such file or directory" || errs[1].During != "scan" {
		t.Fatalf("errors = %+v", errs)
	}
	if len(sum.Errors) != 2 {
		t.Fatalf("summary errors = %+v", sum.Errors)
	}
	if _, err := parseBackup(strings.NewReader(`{"message_type":"status"}`), nil, nil); err == nil {
		t.Fatal("expected error without summary")
	}
}

func TestParseSnapshotsAndForget(t *testing.T) {
	var snaps []Snapshot
	if err := decodeFirst(fixture(t, "snapshots.json"), &snaps); err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 2 || snaps[0].ShortID != "01234567" || snaps[0].Hostname != "web1" || !slices.Equal(snaps[0].Tags, []string{"job-7", "daily"}) ||
		snaps[0].Summary == nil || snaps[0].Summary.FilesNew != 10 || snaps[1].Summary != nil || snaps[1].Parent != snaps[0].ID {
		t.Fatalf("snapshots = %+v", snaps)
	}
	// forget --prune prints prune output after the JSON document.
	out := append(fixture(t, "forget.json"), []byte("\nloading indexes...\ndone\n")...)
	groups, err := parseForget(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Host != "web1" || len(groups[0].Keep) != 1 || len(groups[0].Remove) != 1 ||
		groups[0].Remove[0].ShortID != "01234567" || !slices.Equal(groups[0].Reasons[0].Matches, []string{"last snapshot", "daily snapshot"}) {
		t.Fatalf("groups = %+v", groups)
	}
	if g, err := parseForget(nil); err != nil || len(g) != 0 {
		t.Fatalf("empty forget: %v %v", g, err)
	}
}

func TestParseLs(t *testing.T) {
	snap, nodes, err := parseLs(bytes.NewReader(fixture(t, "ls.jsonl")), "/srv/data")
	if err != nil {
		t.Fatal(err)
	}
	if snap.ShortID != "01234567" {
		t.Fatalf("snapshot = %+v", snap)
	}
	if len(nodes) != 2 || nodes[0].Name != "db.sql" || nodes[0].Size != 123456 || nodes[0].UID != 999 ||
		nodes[1].Type != "dir" || nodes[1].Path != "/srv/data/uploads" {
		t.Fatalf("nodes = %+v", nodes)
	}
	if _, _, err := parseLs(strings.NewReader(""), "/"); err == nil {
		t.Fatal("expected error without snapshot line")
	}
}

func TestParseRestoreCheckStats(t *testing.T) {
	var n int
	sum, err := parseRestore(bytes.NewReader(fixture(t, "restore.jsonl")), func(RestoreStatus) { n++ })
	if err != nil || n != 1 || sum.FilesRestored != 2 || sum.BytesRestored != 200 {
		t.Fatalf("restore: %+v %d %v", sum, n, err)
	}
	res, got, err := parseCheck(bytes.NewReader(fixture(t, "check_errors.jsonl")))
	if err != nil || !got || res.NumErrors != 1 || !res.SuggestRepairIndex || len(res.Errors) != 1 || res.BrokenPacks[0] != "3a4b5c6d" {
		t.Fatalf("check: %+v %v %v", res, got, err)
	}
	var st Stats
	if err := decodeFirst(fixture(t, "stats.json"), &st); err != nil || st.TotalSize != 918 || st.SnapshotsCount != 2 || st.TotalBlobCount != 5 {
		t.Fatalf("stats: %+v %v", st, err)
	}
}

func TestExitError(t *testing.T) {
	tests := []struct {
		err  *ExitError
		want error
	}{
		{&ExitError{Code: 12}, ErrWrongPassword},
		{&ExitError{Code: 10}, ErrRepoNotFound},
		{&ExitError{Code: 11}, ErrLocked},
		{&ExitError{Code: 3}, ErrIncomplete},
		{&ExitError{Code: 130}, ErrInterrupted},
		{&ExitError{Code: 1, Message: "Fatal: wrong password or no key found"}, ErrWrongPassword},
		{&ExitError{Code: 1, Message: "Fatal: create repository at /x failed: Fatal: config file already exists"}, ErrRepoExists},
		{&ExitError{Code: 1, Message: "Fatal: unable to open config file: stat /x/config: no such file or directory\nIs there a repository at the following location?"}, ErrRepoNotFound},
		{&ExitError{Code: 1, Message: "unable to create lock in backend: repository is already locked by PID 1"}, ErrLocked},
	}
	for _, tc := range tests {
		if !errors.Is(tc.err, tc.want) {
			t.Errorf("%v: not %v", tc.err, tc.want)
		}
	}
	if errors.Is(&ExitError{Code: 1, Message: "boom"}, ErrWrongPassword) {
		t.Error("unexpected match")
	}
	stderr := "some text\n" + string(fixture(t, "backup_stderr.jsonl"))
	if got := exitMessage(stderr); got != "Warning: at least one source file could not be read" {
		t.Fatalf("exitMessage = %q", got)
	}
	want := []string{"failed to save /srv/data/locked: open /srv/data/locked: permission denied", "lstat /srv/data/gone: no such file or directory"}
	if got := fileErrors(stderr); !slices.Equal(got, want) {
		t.Fatalf("fileErrors = %q", got)
	}
	if got := exitMessage("Fatal: plain old error\n"); got != "Fatal: plain old error" {
		t.Fatalf("exitMessage plain = %q", got)
	}
}

// fakeRestic writes a shell script standing in for restic. It records its
// arguments and environment and then runs body.
func fakeRestic(t *testing.T, body string) (bin, argsFile, envFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	envFile = filepath.Join(dir, "env")
	bin = filepath.Join(dir, "restic")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > " + argsFile + "\nenv > " + envFile + "\n" + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, argsFile, envFile
}

func TestRunnerFake(t *testing.T) {
	t.Setenv("AWS_SECRET_ACCESS_KEY", "leaked-from-parent")
	bin, argsFile, envFile := fakeRestic(t, `
cat <<'X'
{"message_type":"status","percent_done":0.5}
{"message_type":"summary","snapshot_id":"abc","files_new":1}
X
echo '{"message_type":"error","error":{"message":"read /data/x: key s3cret-key"},"during":"archival","item":"/data/x"}' >&2
echo '{"message_type":"exit_error","code":3,"message":"Warning: at least one source file could not be read (s3cret-key)"}' >&2
exit 3`)
	repo := Repository{Kind: KindS3, Endpoint: "https://s3.example.com", Bucket: "bk1", AccessKeyID: "AKID", SecretAccessKey: "s3cret-key", Password: "repo-pw"}
	r := &Runner{Binary: bin, CacheDir: "/var/cache/restic", Timeout: 10 * time.Second}
	var progress, onErr int
	sum, err := r.Backup(context.Background(), repo, []string{"/data"}, BackupOptions{
		Tags: []string{"job-1"}, Host: "web1", Excludes: []string{"*.tmp"}, ExcludeCaches: true,
		Progress: func(BackupStatus) { progress++ },
		OnError: func(e BackupError) {
			onErr++
			if strings.Contains(e.Message, "s3cret-key") {
				t.Errorf("secret in OnError: %q", e.Message)
			}
		},
	})
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "s3cret-key") {
		t.Fatalf("secret in error: %v", err)
	}
	if sum.SnapshotID != "abc" || progress != 1 || onErr != 1 || len(sum.Errors) != 1 || strings.Contains(sum.Errors[0].Message, "s3cret") {
		t.Fatalf("sum = %+v progress=%d onErr=%d", sum, progress, onErr)
	}
	args, _ := os.ReadFile(argsFile)
	wantArgs := "--cache-dir=/var/cache/restic\nbackup\n--json\n--tag=job-1\n--host=web1\n--exclude=*.tmp\n--exclude-caches\n--\n/data\n"
	if string(args) != wantArgs {
		t.Fatalf("args = %q", args)
	}
	env, _ := os.ReadFile(envFile)
	for _, want := range []string{"RESTIC_PASSWORD=repo-pw", "AWS_SECRET_ACCESS_KEY=s3cret-key", "RESTIC_REPOSITORY=s3:https://s3.example.com/bk1"} {
		if !strings.Contains(string(env), want+"\n") {
			t.Errorf("env lacks %s", want)
		}
	}
	if strings.Contains(string(env), "leaked-from-parent") {
		t.Error("parent credentials passed to restic")
	}
}

func TestRunnerFakeErrors(t *testing.T) {
	repo := Repository{Kind: KindLocal, Path: "/repo", Password: "pw-123"}
	bin, _, _ := fakeRestic(t, `echo '{"message_type":"exit_error","code":12,"message":"Fatal: wrong password or no key found"}' >&2; exit 12`)
	_, err := (&Runner{Binary: bin}).Snapshots(context.Background(), repo, SnapshotFilter{})
	if !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("err = %v", err)
	}
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Op != "snapshots" || ee.Code != 12 {
		t.Fatalf("exit error = %#v", err)
	}

	bin, _, _ = fakeRestic(t, `exec sleep 5`)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = (&Runner{Binary: bin}).Unlock(ctx, repo, false)
	if !errors.Is(err, ErrInterrupted) || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 4*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}

	_, err = (&Runner{Binary: filepath.Join(t.TempDir(), "missing")}).Version(context.Background())
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing binary: %v", err)
	}

	if _, _, err := (&Runner{Binary: bin}).Ls(context.Background(), repo, "--help", "/"); err == nil {
		t.Fatal("expected invalid snapshot id")
	}
	if _, err := (&Runner{Binary: bin}).Backup(context.Background(), repo, []string{"relative"}, BackupOptions{}); err == nil {
		t.Fatal("expected relative path error")
	}
	if _, err := (&Runner{Binary: bin}).Check(context.Background(), repo, "lots"); err == nil {
		t.Fatal("expected invalid subset")
	}
}

func TestSFTPKeyCommand(t *testing.T) {
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHKdDDWHCUVYiZLgvA9ym6MFHCPWyrnxnsfB8I8S9HJX"
	r := Repository{Kind: KindSFTP, User: "u1", Host: "box.example", Port: 23, Path: "/b", Password: "pw", SSHPrivateKey: "-----BEGIN X-----\nabc\n"}
	if err := r.Validate(); err == nil {
		t.Fatal("key without host key accepted")
	}
	r.HostKey = key
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := r.KnownHostsLine(); got != "[box.example]:23 "+key+"\n" {
		t.Fatalf("known_hosts: %q", got)
	}
	cmd := r.SFTPCommand()
	if !strings.HasPrefix(cmd, "ssh -F /dev/null -i /ssh/id") || !strings.HasSuffix(cmd, "-p 23 u1@box.example -s sftp") ||
		strings.Contains(cmd, "abc") {
		t.Fatalf("command: %q", cmd)
	}
	if !slices.Contains(r.SecretFields(), "sshPrivateKey") || !strings.Contains(r.Redactor().Redact("x -----BEGIN X-----\nabc\n y"), Redacted) {
		t.Fatal("key not treated as secret")
	}
	r.Path = "/b c"
	if err := r.Validate(); err == nil {
		t.Fatal("path with space accepted")
	}
	if (Repository{Kind: KindLocal, Path: "/x", Password: "pw"}).SFTPCommand() != "" {
		t.Fatal("command for local repository")
	}
}

func TestHostKeyChangedError(t *testing.T) {
	e := &ExitError{Op: "snapshots", Code: 1, Message: "unable to open repository", HostKeyChanged: hostKeyChanged("subprocess ssh: Host key verification failed.\n")}
	if !errors.Is(e, ErrHostKeyChanged) || errors.Is(&ExitError{Op: "x", Code: 1}, ErrHostKeyChanged) {
		t.Fatal("host key change not detected")
	}
}

func TestBackupStdin(t *testing.T) {
	bin, argsFile, _ := fakeRestic(t, `n=$(wc -c); echo "{\"message_type\":\"summary\",\"snapshot_id\":\"abc\",\"data_added\":$n}"`)
	r := &Runner{Binary: bin, Timeout: 10 * time.Second}
	repo := Repository{Kind: KindLocal, Path: "/r", Password: "x"}
	sum, err := r.BackupStdin(t.Context(), repo, "/volumes.tar", strings.NewReader("12345"), BackupOptions{Host: "h"})
	if err != nil || sum.SnapshotID != "abc" || sum.DataAdded != 5 {
		t.Fatalf("%+v %v", sum, err)
	}
	args, _ := os.ReadFile(argsFile) //nolint:gosec // written by the fake
	if !strings.Contains(string(args), "--stdin\n--stdin-filename=/volumes.tar\n") {
		t.Errorf("args: %s", args)
	}
	// The end of a broken stream is not the end of the file.
	bad := io.MultiReader(strings.NewReader("123"), iotest.ErrReader(errors.New("connection lost")))
	ex := executorFunc(func(ctx context.Context, c Command) (int, error) {
		// Like the container executor: the copy runs next to it.
		go func() {
			if _, err := io.Copy(io.Discard, c.Stdin); err == nil {
				t.Error("restic saw a regular end")
			}
		}()
		<-ctx.Done()
		return ExitInterrupted, nil
	})
	if sum, err := (&Runner{Executor: ex}).BackupStdin(t.Context(), repo, "/volumes.tar", bad, BackupOptions{}); err == nil || sum.SnapshotID != "" ||
		!strings.Contains(err.Error(), "connection lost") {
		t.Errorf("broken stream: %+v %v", sum, err)
	}
}

type executorFunc func(context.Context, Command) (int, error)

func (f executorFunc) Execute(ctx context.Context, c Command) (int, error) { return f(ctx, c) }

func TestRepositorySub(t *testing.T) {
	for _, c := range []struct {
		repo Repository
		want string
	}{
		{Repository{Kind: KindSFTP, Host: "h.example", Path: "/srv/r/"}, "sftp:h.example:/srv/r/t1"},
		{Repository{Kind: KindS3, Endpoint: "https://s3.example.com", Bucket: "bk1", Prefix: "/a/"}, "s3:https://s3.example.com/bk1/a/t1"},
		{Repository{Kind: KindS3, Endpoint: "https://s3.example.com", Bucket: "bk1"}, "s3:https://s3.example.com/bk1/t1"},
		{Repository{Kind: KindB2, Bucket: "bucket1"}, "b2:bucket1:t1"},
		{Repository{Kind: KindREST, RESTURL: "https://u@r.example/main/"}, "rest:https://r.example/main/t1"},
	} {
		got, err := c.repo.Sub("t1")
		if err != nil || got.URL() != c.want {
			t.Errorf("%s %v, want %s", got.URL(), err, c.want)
		}
		for _, bad := range []string{"", "..", ".", "a/b", "../x", "a/../../x", "%2e%2e", "a b", "A", "a\n", "-a", "a--b", "/a", `a\b`} {
			if got, err := c.repo.Sub(bad); err == nil {
				t.Errorf("%q gives %s", bad, got.URL())
			}
		}
	}
}
