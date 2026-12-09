package files

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Integration tests against the local Docker daemon. They need the image
// busybox:1.37 and run only with CON10ER_TEST_DOCKER=1. Everything created
// is removed again.

func dockerClient(t *testing.T) *client.Client {
	t.Helper()
	if os.Getenv("CON10ER_TEST_DOCKER") != "1" {
		t.Skip("set CON10ER_TEST_DOCKER=1 to run Docker integration tests")
	}
	c, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func randName(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "c10-m8files-" + hex.EncodeToString(b)
}

// rawPut extracts a tar built from hdrs (content = name) into dir.
func rawPut(t *testing.T, c Docker, id, dir string, hdrs ...*tar.Header) {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range hdrs {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(h.Name))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = tw.Write([]byte(h.Name))
		}
	}
	_ = tw.Close()
	if _, err := c.CopyToContainer(context.Background(), id, client.CopyToContainerOptions{
		DestinationPath: dir, Content: &buf, CopyUIDGID: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func helperCount(t *testing.T, c *client.Client, volume string) int {
	t.Helper()
	res, err := c.ContainerList(context.Background(), client.ContainerListOptions{
		All: true, Filters: make(client.Filters).Add("label", HelperVolumeLabel+"="+volume),
	})
	if err != nil {
		t.Fatal(err)
	}
	return len(res.Items)
}

func TestIntegrationContainer(t *testing.T) {
	c := dockerClient(t)
	ctx := context.Background()
	name := randName(t)
	cr, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:       name,
		Config:     &container.Config{Image: DefaultHelperImage, Cmd: []string{"sleep", "300"}, Labels: map[string]string{"io.con10er.test": "m8files"}},
		HostConfig: &container.HostConfig{NetworkMode: "none"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = c.ContainerRemove(context.Background(), cr.ID, client.ContainerRemoveOptions{Force: true})
	})
	if _, err := c.ContainerStart(ctx, cr.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
	b := New(c, Options{})
	tg := Container(name)

	if err := b.Mkdir(ctx, tg, "/data", 0); err != nil {
		t.Fatal("mkdir:", err)
	}
	if err := b.Mkdir(ctx, tg, "/data", 0); !errors.Is(err, ErrExists) {
		t.Fatalf("mkdir twice: %v", err)
	}
	if err := b.Write(ctx, tg, "/data/hello.txt", []byte("hello world\n"), 0o600); err != nil {
		t.Fatal("write:", err)
	}
	got, err := b.Read(ctx, tg, "/data/hello.txt", 1024)
	if err != nil || string(got) != "hello world\n" {
		t.Fatalf("read: %q %v", got, err)
	}
	if _, err := b.Read(ctx, tg, "/data/hello.txt", 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("read limit: %v", err)
	}
	if _, err := b.Read(ctx, tg, "/data", 4); !errors.Is(err, ErrIsDir) {
		t.Fatalf("read dir: %v", err)
	}
	st, err := b.Stat(ctx, tg, "/data/hello.txt")
	if err != nil || st.Type != TypeFile || st.Size != 12 || st.Mode != "-rw-------" {
		t.Fatalf("stat: %+v %v", st, err)
	}
	if _, err := b.Stat(ctx, tg, "/nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stat missing: %v", err)
	}

	// Ownership: a dir owned by 1000, a file owned by 1001 inside it.
	rawPut(t, c, cr.ID, "/", &tar.Header{Name: "own/", Typeflag: tar.TypeDir, Mode: 0o755, Uid: 1000, Gid: 1000},
		&tar.Header{Name: "own/old.txt", Typeflag: tar.TypeReg, Mode: 0o640, Uid: 1001, Gid: 1001},
		&tar.Header{Name: "own/link", Typeflag: tar.TypeSymlink, Linkname: "/etc"})
	if err := b.Write(ctx, tg, "/own/new.txt", []byte("n"), 0); err != nil {
		t.Fatal(err)
	}
	if err := b.Write(ctx, tg, "/own/old.txt", []byte("replaced"), 0); err != nil {
		t.Fatal(err)
	}
	s, _ := b.open(ctx, tg, false)
	for p, want := range map[string]int{"/own/new.txt": 1000, "/own/old.txt": 1001} {
		h, err := b.header(ctx, s, p)
		if err != nil || h.Uid != want {
			t.Fatalf("owner of %s: %+v %v", p, h, err)
		}
	}
	if h, _ := b.header(ctx, s, "/own/old.txt"); h.Mode&0o777 != 0o640 {
		t.Fatalf("mode not kept: %o", h.Mode)
	}
	if err := b.Write(ctx, tg, "/own/link", []byte("x"), 0); !errors.Is(err, ErrSymlink) {
		t.Fatalf("write symlink: %v", err)
	}
	if err := b.Write(ctx, tg, "/own", []byte("x"), 0); !errors.Is(err, ErrIsDir) {
		t.Fatalf("write dir: %v", err)
	}
	if err := b.Upload(ctx, tg, "/own", "up.bin", bytes.NewReader(make([]byte, 100000)), 100000); err != nil {
		t.Fatal(err)
	}
	if err := b.Upload(ctx, tg, "/own", "short.bin", bytes.NewReader(make([]byte, 10)), 100); !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("short upload: %v", err)
	}

	l, err := b.List(ctx, tg, "/own", 0)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]Entry{}
	for _, e := range l.Entries {
		names[e.Name] = e
	}
	if len(l.Entries) != 4 || l.Truncated || names["link"].Type != TypeSymlink || names["link"].LinkTarget != "/etc" ||
		names["up.bin"].Size != 100000 || names["old.txt"].Mode != "-rw-r-----" {
		t.Fatalf("list /own: %+v", l)
	}
	root, err := b.List(ctx, tg, "/", 0)
	if err != nil || root.Entries[0].Type != TypeDir {
		t.Fatalf("list /: %+v %v", root, err)
	}
	found := false
	for _, e := range root.Entries {
		found = found || (e.Name == "own" && e.Type == TypeDir)
	}
	if !found {
		t.Fatalf("list / misses own: %+v", root.Entries)
	}
	small := New(c, Options{ListByteBudget: 1 << 20})
	if l, err := small.List(ctx, tg, "/bin", 0); err != nil || !l.Truncated {
		t.Fatalf("budget: truncated=%v err=%v", l.Truncated, err)
	}
	if l, err := b.List(ctx, tg, "/etc", 2); err != nil || !l.Truncated || len(l.Entries) != 2 {
		t.Fatalf("limit: %+v %v", l, err)
	}
	if _, err := b.List(ctx, tg, "/data/hello.txt", 0); !errors.Is(err, ErrNotDir) {
		t.Fatalf("list file: %v", err)
	}

	d, err := b.Download(ctx, tg, "/own")
	if err != nil || !d.Archive || d.Filename != "own.tar" {
		t.Fatalf("download dir: %+v %v", d, err)
	}
	n := 0
	tr := tar.NewReader(d)
	for {
		if _, err := tr.Next(); err != nil {
			break
		}
		n++
	}
	_ = d.Close()
	if n != 5 {
		t.Fatalf("tar entries: %d", n)
	}

	if err := b.Delete(ctx, tg, "/data/hello.txt"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("delete: %v", err)
	}
	if err := New(c, Options{ReadOnly: true}).Write(ctx, tg, "/data/x", nil, 0); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only: %v", err)
	}
}

func TestIntegrationVolume(t *testing.T) {
	c := dockerClient(t)
	ctx := context.Background()
	vol := randName(t)
	if _, err := c.VolumeCreate(ctx, client.VolumeCreateOptions{Name: vol, Labels: map[string]string{"io.con10er.test": "m8files"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = c.VolumeRemove(context.Background(), vol, client.VolumeRemoveOptions{Force: true})
	})
	b := New(c, Options{})
	tg := Volume(vol)

	if err := b.Mkdir(ctx, tg, "/sub", 0); err != nil {
		t.Fatal("mkdir:", err)
	}
	if err := b.Write(ctx, tg, "/sub/a.txt", []byte("volume data"), 0); err != nil {
		t.Fatal("write:", err)
	}
	got, err := b.Read(ctx, tg, "/sub/a.txt", 100)
	if err != nil || string(got) != "volume data" {
		t.Fatalf("read: %q %v", got, err)
	}
	l, err := b.List(ctx, tg, "/", 0)
	if err != nil || len(l.Entries) != 1 || l.Entries[0].Name != "sub" || l.Entries[0].Path != "/sub" {
		t.Fatalf("list: %+v %v", l, err)
	}
	st, err := b.Stat(ctx, tg, "/")
	if err != nil || st.Type != TypeDir {
		t.Fatalf("stat root: %+v %v", st, err)
	}
	d, err := b.Download(ctx, tg, "/")
	if err != nil || d.Filename != vol+".tar" {
		t.Fatalf("download: %+v %v", d, err)
	}
	_, _ = io.Copy(io.Discard, d)
	_ = d.Close()

	// A symlink pointing out of the volume: writes through it are refused.
	hid, err := b.createHelper(ctx, vol, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	rawPut(t, c, hid, "/v", &tar.Header{Name: "esc", Typeflag: tar.TypeSymlink, Linkname: "/tmp"})
	// The helper root file system is read-only: nothing lands outside /v.
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "x", Typeflag: tar.TypeReg, Mode: 0o644})
	_ = tw.Close()
	if _, err := c.CopyToContainer(ctx, hid, client.CopyToContainerOptions{DestinationPath: "/tmp", Content: &buf}); err == nil {
		t.Fatal("write to helper rootfs succeeded")
	}
	b.removeHelper(ctx, hid)
	if err := b.Write(ctx, tg, "/esc/x", []byte("x"), 0); !errors.Is(err, ErrSymlink) {
		t.Fatalf("write via symlink: %v", err)
	}
	if err := b.Mkdir(ctx, tg, "/esc/d/e", 0); !errors.Is(err, ErrSymlink) {
		t.Fatalf("mkdir via symlink: %v", err)
	}
	if err := b.Delete(ctx, tg, "/esc/x"); !errors.Is(err, ErrSymlink) {
		t.Fatalf("delete via symlink: %v", err)
	}

	// Read-only mount for read sessions.
	s, err := b.open(ctx, tg, false)
	if err != nil {
		t.Fatal(err)
	}
	w := &writePlan{parent: "/", name: "ro.txt", mode: 0o644}
	if err := b.put(ctx, s, w, false, bytes.NewReader([]byte("x")), 1); err == nil {
		t.Fatal("write through read-only mount succeeded")
	}
	s.close()

	if err := b.Rename(ctx, tg, "/sub/a.txt", "/sub/b.txt"); err != nil {
		t.Fatal("rename:", err)
	}
	if _, err := b.Stat(ctx, tg, "/sub/a.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old name still there: %v", err)
	}
	if err := b.Write(ctx, tg, "/sub/c.txt", []byte("c"), 0); err != nil {
		t.Fatal(err)
	}
	if err := b.Rename(ctx, tg, "/sub/b.txt", "/sub/c.txt"); !errors.Is(err, ErrExists) {
		t.Fatalf("rename onto existing: %v", err)
	}
	if err := b.Rename(ctx, tg, "/sub", "/sub/inner"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("rename into itself: %v", err)
	}
	if err := b.Delete(ctx, tg, "/sub"); err != nil {
		t.Fatal("delete:", err)
	}
	if err := b.Delete(ctx, tg, "/esc"); err != nil {
		t.Fatal("delete symlink:", err)
	}
	if err := b.Delete(ctx, tg, "/sub"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
	if l, err := b.List(ctx, tg, "/", 0); err != nil || len(l.Entries) != 0 {
		t.Fatalf("after delete: %+v %v", l, err)
	}
	if _, err := b.List(ctx, Volume(vol+"-missing"), "/", 0); !errors.Is(err, ErrVolumeNotFound) {
		t.Fatalf("missing volume: %v", err)
	}
	if n := helperCount(t, c, vol); n != 0 {
		t.Fatalf("%d helper containers left", n)
	}

	// CleanupStale removes leftovers.
	if _, err := b.createHelper(ctx, vol, false, nil); err != nil {
		t.Fatal(err)
	}
	b.now = func() time.Time { return time.Now().Add(time.Hour) }
	n, err := b.CleanupStale(ctx, 30*time.Minute)
	if err != nil || n < 1 || helperCount(t, c, vol) != 0 {
		t.Fatalf("cleanup: %d %v", n, err)
	}
}
