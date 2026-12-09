package restic

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestIntegration runs the real restic binary against a temporary local
// repository. It is skipped when restic is not on PATH.
func TestIntegration(t *testing.T) {
	bin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic not on PATH")
	}
	ctx := context.Background()
	tmp := t.TempDir()
	r := &Runner{Binary: bin, CacheDir: filepath.Join(tmp, "cache"), Timeout: 2 * time.Minute}
	version, err := r.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("restic %s", version)

	repo := Repository{Kind: KindLocal, Path: filepath.Join(tmp, "repo"), Password: "correct horse"}
	if _, err := r.Snapshots(ctx, repo, SnapshotFilter{}); !errors.Is(err, ErrRepoNotFound) {
		t.Fatalf("snapshots before init: %v", err)
	}
	id, err := r.Init(ctx, repo)
	if err != nil || id == "" {
		t.Fatalf("init: %q %v", id, err)
	}
	if _, err := r.Init(ctx, repo); !errors.Is(err, ErrRepoExists) {
		t.Fatalf("second init: %v", err)
	}
	wrong := repo
	wrong.Password = "wrong"
	if _, err := r.Snapshots(ctx, wrong, SnapshotFilter{}); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}

	src := filepath.Join(tmp, "src")
	for name, body := range map[string]string{"a.txt": "alpha", "sub/b.txt": "beta", "skip.tmp": "x"} {
		p := filepath.Join(src, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sum, err := r.Backup(ctx, repo, []string{src}, BackupOptions{
		Tags: []string{"job-1", "test"}, Host: "itest", Excludes: []string{"*.tmp"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sum.SnapshotID == "" || sum.FilesNew != 2 {
		t.Fatalf("backup summary: %+v", sum)
	}
	if _, err := r.Backup(ctx, repo, []string{src}, BackupOptions{Tags: []string{"job-1"}, Host: "itest"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Backup(ctx, repo, []string{src}, BackupOptions{Tags: []string{"job-2"}, Host: "other"}); err != nil {
		t.Fatal(err)
	}

	snaps, err := r.Snapshots(ctx, repo, SnapshotFilter{Tags: []string{"job-1"}, Host: "itest", Paths: []string{src}})
	if err != nil || len(snaps) != 2 {
		t.Fatalf("snapshots: %d %v", len(snaps), err)
	}
	if snaps[0].ID != sum.SnapshotID {
		t.Fatalf("first snapshot %s, want %s", snaps[0].ID, sum.SnapshotID)
	}

	snap, nodes, err := r.Ls(ctx, repo, snaps[0].ShortID, src)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, n := range nodes {
		names[n.Name] = n.Type
	}
	if snap.ID != snaps[0].ID || len(nodes) != 2 || names["a.txt"] != "file" || names["sub"] != "dir" {
		t.Fatalf("ls: %+v %+v", snap, nodes)
	}

	target := filepath.Join(tmp, "restore")
	rs, err := r.Restore(ctx, repo, sum.SnapshotID, target, []string{filepath.Join(src, "sub")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(target, src, "sub", "b.txt")); err != nil || string(b) != "beta" {
		t.Fatalf("restored file: %q %v (summary %+v)", b, err, rs)
	}
	if _, err := os.Stat(filepath.Join(target, src, "a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a.txt should not be restored: %v", err)
	}

	groups, err := r.Forget(ctx, repo, Policy{KeepLast: 1, Tags: []string{"job-1"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Keep) != 1 || len(groups[0].Remove) != 1 {
		t.Fatalf("forget: %+v", groups)
	}
	all, err := r.Snapshots(ctx, repo, SnapshotFilter{})
	if err != nil || len(all) != 2 {
		t.Fatalf("after forget: %d %v", len(all), err)
	}

	if err := r.Prune(ctx, repo); err != nil {
		t.Fatal(err)
	}
	res, err := r.Check(ctx, repo, "50%")
	if err != nil || res.NumErrors != 0 {
		t.Fatalf("check: %+v %v", res, err)
	}
	st, err := r.Stats(ctx, repo, StatsRawData)
	if err != nil || st.SnapshotsCount != 2 || st.TotalSize == 0 {
		t.Fatalf("stats: %+v %v", st, err)
	}
	if st, err = r.Stats(ctx, repo, StatsRestoreSize); err != nil || st.TotalFileCount == 0 {
		t.Fatalf("stats restore-size: %+v %v", st, err)
	}
	if err := r.Unlock(ctx, repo, false); err != nil {
		t.Fatal(err)
	}
}
