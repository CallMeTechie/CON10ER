package backup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/restic"
)

// dockerClient returns a client for the local daemon or skips the test.
// The tests only run with CON10ER_TEST_DOCKER=1.
func dockerClient(t *testing.T) *client.Client {
	t.Helper()
	if os.Getenv("CON10ER_TEST_DOCKER") != "1" {
		t.Skip("set CON10ER_TEST_DOCKER=1 to run restic containers against the local Docker daemon")
	}
	c, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := c.Ping(context.Background(), client.PingOptions{}); err != nil {
		t.Skipf("Docker daemon not reachable: %v", err)
	}
	return c
}

// resticImage returns the restic image (CON10ER_TEST_RESTIC_IMAGE, default
// DefaultImage) or skips the test if it is not present and cannot be pulled.
func resticImage(t *testing.T, c *client.Client) string {
	t.Helper()
	img := os.Getenv("CON10ER_TEST_RESTIC_IMAGE")
	if img == "" {
		img = DefaultImage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := EnsureImage(ctx, c, img); err != nil {
		t.Skipf("restic image %s not available (Docker Hub rate limit?): %v", img, err)
	}
	return img
}

// helperImage is a small image with a shell for preparing and reading volumes.
func helperImage(t *testing.T, c *client.Client) string {
	t.Helper()
	img := os.Getenv("CON10ER_TEST_DOCKER_IMAGE")
	if img == "" {
		img = "busybox:1.37"
	}
	if err := EnsureImage(context.Background(), c, img); err != nil {
		t.Skipf("helper image %s not available: %v", img, err)
	}
	return img
}

// sh runs a shell command in a throwaway container with volume vol at /v.
func sh(t *testing.T, c *client.Client, img, vol, script string) string {
	t.Helper()
	ctx := context.Background()
	cr, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:     &container.Config{Image: img, Cmd: []string{"sh", "-c", script}, Labels: map[string]string{HelperLabel: "test"}},
		HostConfig: &container.HostConfig{Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: vol, Target: "/v"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = c.ContainerRemove(ctx, cr.ID, client.ContainerRemoveOptions{Force: true}) }()
	wait := c.ContainerWait(ctx, cr.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := c.ContainerStart(ctx, cr.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wait.Result:
	case err := <-wait.Error:
		t.Fatal(err)
	}
	logs, err := c.ContainerLogs(ctx, cr.ID, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = logs.Close() }()
	var out bytes.Buffer
	_, _ = stdcopy.StdCopy(&out, &out, logs)
	return out.String()
}

func tempVolume(t *testing.T, c *client.Client, name string) string {
	t.Helper()
	ctx := context.Background()
	if _, err := c.VolumeCreate(ctx, client.VolumeCreateOptions{Name: name, Labels: map[string]string{HelperLabel: "test"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.VolumeRemove(context.Background(), name, client.VolumeRemoveOptions{Force: true}) })
	return name
}

// TestContainerExecutor backs up a volume with restic in a container into a
// local repository on the host, browses and restores it into a new volume.
func TestContainerExecutor(t *testing.T) {
	c := dockerClient(t)
	img := resticImage(t, c)
	helper := helperImage(t, c)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := EnsureCacheVolume(ctx, c); err != nil {
		t.Fatal(err)
	}

	suffix := time.Now().Format("150405.000000")
	suffix = strings.ReplaceAll(suffix, ".", "")
	src := tempVolume(t, c, "c10-m7-src-"+suffix)
	sh(t, c, helper, src, "mkdir -p /v/sub && echo alpha > /v/a.txt && echo beta > /v/sub/b.txt && chown 1234 /v/sub/b.txt && chmod 600 /v/sub/b.txt")

	repoDir := filepath.Join(t.TempDir(), "repo")
	repo := restic.Repository{Kind: restic.KindLocal, Path: repoDir, Password: "s3cret-pass"}
	repoMount := Mount{Source: repoDir, Target: repoDir}
	cache := Mount{Volume: true, Source: CacheVolume, Target: CacheDir}
	runner := func(caps []string, mounts ...Mount) *restic.Runner {
		return &restic.Runner{CacheDir: CacheDir, Timeout: 3 * time.Minute, Executor: &ContainerExecutor{
			Client: c, Image: img, CapAdd: caps, Mounts: append([]Mount{cache, repoMount}, mounts...),
			Labels: map[string]string{"io.con10er.test": "m7"},
			Files:  []File{{Path: StackConfigPath("web"), Data: []byte("services: {}\n")}},
		}}
	}
	r := runner(ReadCaps, Mount{Volume: true, Source: src, Target: VolumePath(src), ReadOnly: true})
	if v, err := r.Version(ctx); err != nil || v == "" {
		t.Fatalf("version: %q %v", v, err)
	}
	if _, err := r.Snapshots(ctx, repo, restic.SnapshotFilter{}); !errors.Is(err, restic.ErrRepoNotFound) {
		t.Fatalf("snapshots before init: %v", err)
	}
	if _, err := r.Init(ctx, repo); err != nil {
		t.Fatal(err)
	}
	var progress int
	sum, err := r.Backup(ctx, repo, []string{VolumePath(src), StackConfigPath("web")}, restic.BackupOptions{
		Tags: []string{TagCon10er, VolumeTag(src)}, Host: "itest", Progress: func(restic.BackupStatus) { progress++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	if sum.SnapshotID == "" || sum.FilesNew != 3 {
		t.Fatalf("summary: %+v", sum)
	}
	snaps, err := r.Snapshots(ctx, repo, restic.SnapshotFilter{Tags: []string{VolumeTag(src)}})
	if err != nil || len(snaps) != 1 || snaps[0].Hostname != "itest" {
		t.Fatalf("snapshots: %+v %v", snaps, err)
	}
	_, nodes, err := r.Ls(ctx, repo, snaps[0].ShortID, VolumePath(src))
	if err != nil || len(nodes) != 2 {
		t.Fatalf("ls: %+v %v", nodes, err)
	}

	// Restore only sub/ into a new volume.
	dst := tempVolume(t, c, "c10-m7-dst-"+suffix)
	rr := runner(RestoreCaps, Mount{Volume: true, Source: dst, Target: RestoreDir})
	if _, err := rr.Restore(ctx, repo, sum.SnapshotID+":"+VolumePath(src), RestoreDir, []string{"/sub"}, nil); err != nil {
		t.Fatal(err)
	}
	out := sh(t, c, helper, dst, "cat /v/sub/b.txt; stat -c '%u %a' /v/sub/b.txt; test -e /v/a.txt && echo has-a || echo no-a")
	if want := "beta\n1234 600\nno-a\n"; out != want {
		t.Fatalf("restored volume: %q, want %q", out, want)
	}

	// Wrong password maps to the sentinel error and never shows the secret.
	bad := repo
	bad.Password = "wrong-pass"
	if _, err := r.Snapshots(ctx, bad, restic.SnapshotFilter{}); !errors.Is(err, restic.ErrWrongPassword) || strings.Contains(err.Error(), "wrong-pass") {
		t.Fatalf("wrong password: %v", err)
	}

	// Cancellation interrupts restic and removes the container.
	cctx, ccancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer ccancel()
	slow := &restic.Runner{CacheDir: CacheDir, Executor: &ContainerExecutor{Client: c, Image: img, Grace: 2 * time.Second,
		Mounts: []Mount{cache, repoMount}, Labels: map[string]string{"io.con10er.test": "m7"}}}
	_, err = slow.Check(cctx, repo, "100%")
	if !errors.Is(err, restic.ErrInterrupted) {
		t.Logf("check finished before cancellation: %v", err)
	}
	list, err := c.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: client.Filters{}.Add("label", "io.con10er.test=m7")})
	if err != nil || len(list.Items) != 0 {
		t.Fatalf("helper containers left: %d %v", len(list.Items), err)
	}
}
