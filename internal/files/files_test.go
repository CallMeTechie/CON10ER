package files

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// node is one object of the fake file system.
type node struct {
	mode    fs.FileMode
	uid     int
	data    []byte
	link    string
	modTime time.Time
}

// putCall records one CopyToContainer call.
type putCall struct {
	container string
	opts      client.CopyToContainerOptions
	headers   []*tar.Header
	data      map[string][]byte
}

// fakeDocker implements Docker over an in-memory file system shared by all
// containers (paths of volume helpers start with /v).
type fakeDocker struct {
	mu       sync.Mutex
	nodes    map[string]*node
	archives map[string][]byte // raw GET archive responses by path
	puts     []putCall
	creates  []client.ContainerCreateOptions
	started  []string
	removed  []string
	list     []container.Summary
	exitCode int64
	volumes  map[string]bool
}

func newFake() *fakeDocker {
	f := &fakeDocker{nodes: map[string]*node{}, archives: map[string][]byte{}, volumes: map[string]bool{"data": true}}
	f.add("/", fs.ModeDir|0o755, "")
	f.add("/v", fs.ModeDir|0o755, "")
	return f
}

func (f *fakeDocker) add(p string, mode fs.FileMode, content string) *node {
	n := &node{mode: mode, data: []byte(content), modTime: time.Unix(1700000000, 0).UTC()}
	f.nodes[p] = n
	return n
}

func (f *fakeDocker) ContainerStatPath(_ context.Context, _ string, o client.ContainerStatPathOptions) (client.ContainerStatPathResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.nodes[o.Path]
	if !ok {
		return client.ContainerStatPathResult{}, cerrdefs.ErrNotFound
	}
	return client.ContainerStatPathResult{Stat: container.PathStat{
		Name: path.Base(o.Path), Size: int64(len(n.data)), Mode: n.mode, Mtime: n.modTime, LinkTarget: n.link,
	}}, nil
}

func (f *fakeDocker) header(name string, n *node) *tar.Header {
	h := &tar.Header{Name: name, Mode: int64(n.mode.Perm()), Uid: n.uid, Gid: n.uid, ModTime: n.modTime}
	switch {
	case n.mode.IsDir():
		h.Typeflag = tar.TypeDir
		h.Name = strings.TrimSuffix(h.Name, "/") + "/"
	case n.mode&fs.ModeSymlink != 0:
		h.Typeflag, h.Linkname = tar.TypeSymlink, n.link
	default:
		h.Typeflag, h.Size = tar.TypeReg, int64(len(n.data))
	}
	return h
}

func (f *fakeDocker) CopyFromContainer(_ context.Context, _ string, o client.CopyFromContainerOptions) (client.CopyFromContainerResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := o.SourcePath
	n, ok := f.nodes[p]
	if !ok {
		return client.CopyFromContainerResult{}, cerrdefs.ErrNotFound
	}
	st := container.PathStat{Name: path.Base(p), Size: int64(len(n.data)), Mode: n.mode, Mtime: n.modTime, LinkTarget: n.link}
	if raw, ok := f.archives[p]; ok {
		return client.CopyFromContainerResult{Content: io.NopCloser(bytes.NewReader(raw)), Stat: st}, nil
	}
	var paths []string
	for q := range f.nodes {
		if q == p || (n.mode.IsDir() && strings.HasPrefix(q, strings.TrimSuffix(p, "/")+"/")) {
			paths = append(paths, q)
		}
	}
	sort.Strings(paths)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	base := path.Base(p)
	for _, q := range paths {
		name := base + strings.TrimPrefix(q, p)
		if p == "/" {
			name = q
		}
		m := f.nodes[q]
		_ = tw.WriteHeader(f.header(name, m))
		if m.mode.IsRegular() {
			_, _ = tw.Write(m.data)
		}
	}
	_ = tw.Close()
	return client.CopyFromContainerResult{Content: io.NopCloser(&buf), Stat: st}, nil
}

func (f *fakeDocker) CopyToContainer(_ context.Context, id string, o client.CopyToContainerOptions) (client.CopyToContainerResult, error) {
	call := putCall{container: id, opts: o, data: map[string][]byte{}}
	tr := tar.NewReader(o.Content)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return client.CopyToContainerResult{}, err
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return client.CopyToContainerResult{}, err
		}
		call.headers = append(call.headers, h)
		call.data[h.Name] = data
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.puts = append(f.puts, call)
	for _, h := range call.headers {
		p := path.Join(o.DestinationPath, h.Name)
		n := &node{mode: h.FileInfo().Mode(), uid: h.Uid, data: call.data[h.Name], modTime: h.ModTime}
		f.nodes[p] = n
	}
	return client.CopyToContainerResult{}, nil
}

func (f *fakeDocker) ContainerCreate(_ context.Context, o client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if o.Config.Image == "missing:1" {
		return client.ContainerCreateResult{}, cerrdefs.ErrNotFound
	}
	f.creates = append(f.creates, o)
	return client.ContainerCreateResult{ID: "helper" + string(rune('0'+len(f.creates)))}, nil
}

func (f *fakeDocker) ContainerStart(_ context.Context, id string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, id)
	return client.ContainerStartResult{}, nil
}

func (f *fakeDocker) ContainerWait(context.Context, string, client.ContainerWaitOptions) client.ContainerWaitResult {
	res := make(chan container.WaitResponse, 1)
	res <- container.WaitResponse{StatusCode: f.exitCode}
	return client.ContainerWaitResult{Result: res, Error: make(chan error)}
}

func (f *fakeDocker) ContainerRemove(_ context.Context, id string, _ client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id)
	return client.ContainerRemoveResult{}, nil
}

func (f *fakeDocker) ContainerList(context.Context, client.ContainerListOptions) (client.ContainerListResult, error) {
	return client.ContainerListResult{Items: f.list}, nil
}

func (f *fakeDocker) VolumeInspect(_ context.Context, name string, _ client.VolumeInspectOptions) (client.VolumeInspectResult, error) {
	if !f.volumes[name] {
		return client.VolumeInspectResult{}, cerrdefs.ErrNotFound
	}
	return client.VolumeInspectResult{}, nil
}

var ctx = context.Background()

func TestCleanPath(t *testing.T) {
	ok := map[string]string{
		"/": "/", "etc": "/etc", "/etc/": "/etc", "//a//b/./c": "/a/b/c", "a/../b": "/b",
		"/a/b/..": "/a", `C:\x`: `/C:\x`,
	}
	for in, want := range ok {
		if got, err := CleanPath(in); err != nil || got != want {
			t.Errorf("CleanPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "..", "/..", "/a/../..", "../etc/passwd", "a/\x00b", "/./../x"} {
		if _, err := CleanPath(in); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("CleanPath(%q) = %v, want ErrInvalidPath", in, err)
		}
	}
	for _, n := range []string{"", ".", "..", "a/b", "a\x00"} {
		if validName(n) == nil {
			t.Errorf("validName(%q) accepted", n)
		}
	}
	if got := ancestors("/a/b/c"); len(got) != 2 || got[0] != "/a" || got[1] != "/a/b" {
		t.Errorf("ancestors: %v", got)
	}
	if !isBelow("/a/b", "/a") || isBelow("/ab", "/a") || isBelow("/a", "/a") || !isBelow("/x", "/") {
		t.Error("isBelow")
	}
}

func TestFormatMode(t *testing.T) {
	cases := map[fs.FileMode]string{
		0o644:                                     "-rw-r--r--",
		fs.ModeDir | 0o755:                        "drwxr-xr-x",
		fs.ModeSymlink | 0o777:                    "lrwxrwxrwx",
		fs.ModeSetuid | 0o755:                     "-rwsr-xr-x",
		fs.ModeSetgid | 0o640:                     "-rw-r-S---",
		fs.ModeDir | fs.ModeSticky | 0o777:        "drwxrwxrwt",
		fs.ModeDevice | fs.ModeCharDevice | 0o666: "crw-rw-rw-",
		fs.ModeNamedPipe | 0o600:                  "prw-------",
	}
	for m, want := range cases {
		if got := FormatMode(m); got != want {
			t.Errorf("FormatMode(%v) = %q, want %q", m, got, want)
		}
	}
}

// TestStatDecoding runs the real Docker client against a fake HTTP daemon
// to check the X-Docker-Container-Path-Stat header round trip.
func TestStatDecoding(t *testing.T) {
	stat := container.PathStat{Name: "app.conf", Size: 42, Mode: 0o640, Mtime: time.Unix(1700000000, 0).UTC(), LinkTarget: ""}
	link := container.PathStat{Name: "cur", Mode: fs.ModeSymlink | 0o777, LinkTarget: "/srv/v2"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || !strings.HasSuffix(r.URL.Path, "/containers/web/archive") {
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		var st container.PathStat
		switch r.URL.Query().Get("path") {
		case "/etc/app.conf":
			st = stat
		case "/srv/cur":
			st = link
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		js, _ := json.Marshal(st)
		w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(js))
	}))
	defer srv.Close()
	c, err := client.New(client.WithHost("tcp://"+strings.TrimPrefix(srv.URL, "http://")), client.WithAPIVersion("1.47"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	b := New(c, Options{})
	e, err := b.Stat(ctx, Container("web"), "etc/app.conf")
	if err != nil {
		t.Fatal(err)
	}
	if e.Name != "app.conf" || e.Path != "/etc/app.conf" || e.Size != 42 || e.Type != TypeFile || e.Mode != "-rw-r-----" || !e.ModTime.Equal(stat.Mtime) {
		t.Errorf("stat: %+v", e)
	}
	e, err = b.Stat(ctx, Container("web"), "/srv/cur")
	if err != nil || e.Type != TypeSymlink || e.LinkTarget != "/srv/v2" || e.Mode != "lrwxrwxrwx" {
		t.Errorf("symlink stat: %+v %v", e, err)
	}
	if _, err := b.Stat(ctx, Container("web"), "/missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
}

func TestListDepthOne(t *testing.T) {
	f := newFake()
	f.add("/srv", fs.ModeDir|0o755, "")
	f.add("/srv/b.txt", 0o644, "bbb")
	f.add("/srv/a.txt", 0o600, "a")
	f.add("/srv/zdir", fs.ModeDir|0o750, "")
	f.add("/srv/zdir/deep.txt", 0o644, "deep")
	f.add("/srv/zdir/sub", fs.ModeDir|0o755, "")
	f.add("/srv/zdir/sub/deeper", 0o644, "x")
	f.add("/srv/adir", fs.ModeDir|0o755, "")
	f.add("/srv/link", fs.ModeSymlink|0o777, "").link = "/etc"
	b := New(f, Options{})
	l, err := b.List(ctx, Container("c1"), "/srv", 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range l.Entries {
		got = append(got, e.Name+":"+string(e.Type)+":"+e.Mode)
	}
	want := "adir:dir:drwxr-xr-x zdir:dir:drwxr-x--- a.txt:file:-rw------- b.txt:file:-rw-r--r-- link:symlink:lrwxrwxrwx"
	if strings.Join(got, " ") != want || l.Truncated || l.Path != "/srv" {
		t.Fatalf("got %v truncated=%v", got, l.Truncated)
	}
	if l.Entries[3].Size != 3 || l.Entries[3].Path != "/srv/b.txt" || l.Entries[4].LinkTarget != "/etc" {
		t.Errorf("entries: %+v", l.Entries)
	}
	if _, err := b.List(ctx, Container("c1"), "/srv/a.txt", 0); !errors.Is(err, ErrNotDir) {
		t.Errorf("list file: %v", err)
	}
	if _, err := b.List(ctx, Container("c1"), "/nope", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("list missing: %v", err)
	}
	// Root listing: Docker names entries "/", "/bin/", ...
	l, err = b.List(ctx, Container("c1"), "/", 0)
	if err != nil || len(l.Entries) != 2 || l.Entries[0].Name != "srv" || l.Entries[0].Path != "/srv" {
		t.Errorf("root: %+v %v", l, err)
	}
}

func rawTar(t *testing.T, entries ...*tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range entries {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = tw.Write(make([]byte, h.Size))
		}
	}
	_ = tw.Close()
	return buf.Bytes()
}

func TestListHardlinksAndImplicitDirs(t *testing.T) {
	f := newFake()
	f.add("/bin", fs.ModeDir|0o755, "")
	f.archives["/bin"] = rawTar(t,
		&tar.Header{Name: "bin/", Typeflag: tar.TypeDir, Mode: 0o755},
		&tar.Header{Name: "bin/busybox", Typeflag: tar.TypeReg, Mode: 0o755, Size: 1000},
		&tar.Header{Name: "bin/sh", Typeflag: tar.TypeLink, Linkname: "bin/busybox", Mode: 0o755},
		&tar.Header{Name: "bin/x/y", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1},
		&tar.Header{Name: "bin/w/z", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1},
		&tar.Header{Name: "bin/w/", Typeflag: tar.TypeDir, Mode: 0o700},
	)
	l, err := New(f, Options{}).List(ctx, Container("c"), "/bin", 0)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]Entry{}
	for _, e := range l.Entries {
		m[e.Name] = e
	}
	if len(m) != 4 || m["sh"].Type != TypeFile || m["sh"].Size != 1000 || m["sh"].Mode != "-rwxr-xr-x" {
		t.Errorf("hardlink: %+v", m["sh"])
	}
	if m["x"].Type != TypeDir || m["x"].Mode != unknownDirMode {
		t.Errorf("implicit dir: %+v", m["x"])
	}
	if m["w"].Mode != "drwx------" {
		t.Errorf("implicit dir not upgraded: %+v", m["w"])
	}
}

func TestListTruncation(t *testing.T) {
	f := newFake()
	f.add("/d", fs.ModeDir|0o755, "")
	hdrs := []*tar.Header{{Name: "d/", Typeflag: tar.TypeDir, Mode: 0o755}}
	for i := range 20 {
		hdrs = append(hdrs, &tar.Header{Name: "d/f" + string(rune('a'+i)), Typeflag: tar.TypeReg, Mode: 0o644, Size: 100 << 10})
	}
	f.archives["/d"] = rawTar(t, hdrs...)

	l, err := New(f, Options{}).List(ctx, Container("c"), "/d", 5)
	if err != nil || !l.Truncated || len(l.Entries) != 5 {
		t.Errorf("limit: %d entries, truncated=%v, %v", len(l.Entries), l.Truncated, err)
	}
	l, err = New(f, Options{}).List(ctx, Container("c"), "/d", 20)
	if err != nil || l.Truncated || len(l.Entries) != 20 {
		t.Errorf("exact: %d entries, truncated=%v, %v", len(l.Entries), l.Truncated, err)
	}
	// 300 KiB budget: about three 100 KiB bodies are skipped before stop.
	l, err = New(f, Options{ListByteBudget: 300 << 10}).List(ctx, Container("c"), "/d", 0)
	if err != nil || !l.Truncated || len(l.Entries) < 2 || len(l.Entries) > 4 {
		t.Errorf("budget: %d entries, truncated=%v, %v", len(l.Entries), l.Truncated, err)
	}
}

func TestReadAndDownload(t *testing.T) {
	f := newFake()
	f.add("/etc", fs.ModeDir|0o755, "")
	f.add("/etc/app.conf", 0o644, "key=value\n")
	f.add("/etc/big", 0o644, strings.Repeat("x", 2000))
	f.add("/etc/link", fs.ModeSymlink|0o777, "").link = "app.conf"
	f.add("/etc/fifo", fs.ModeNamedPipe|0o644, "")
	b := New(f, Options{})
	c := Container("c")
	got, err := b.Read(ctx, c, "/etc/app.conf", 100)
	if err != nil || string(got) != "key=value\n" {
		t.Errorf("read: %q %v", got, err)
	}
	if _, err := b.Read(ctx, c, "/etc/big", 1999); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	if got, err := b.Read(ctx, c, "/etc/big", 2000); err != nil || len(got) != 2000 {
		t.Errorf("exact limit: %d %v", len(got), err)
	}
	if _, err := b.Read(ctx, c, "/etc", 100); !errors.Is(err, ErrIsDir) {
		t.Errorf("dir: %v", err)
	}
	if _, err := b.Read(ctx, c, "/etc/link", 100); !errors.Is(err, ErrNotRegular) {
		t.Errorf("symlink: %v", err)
	}
	if _, err := b.Read(ctx, c, "/etc/fifo", 100); !errors.Is(err, ErrNotRegular) {
		t.Errorf("fifo: %v", err)
	}
	if _, err := b.Read(ctx, c, "/etc/../../x", 100); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("escape: %v", err)
	}

	d, err := b.Download(ctx, c, "/etc")
	if err != nil || !d.Archive || d.Filename != "etc.tar" || d.ContentType != "application/x-tar" {
		t.Fatalf("download dir: %+v %v", d, err)
	}
	tr := tar.NewReader(d)
	var names []string
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, h.Name)
	}
	_ = d.Close()
	if len(names) != 5 || names[0] != "etc/" {
		t.Errorf("dir archive: %v", names)
	}
	d, err = b.Download(ctx, c, "/etc/app.conf")
	if err != nil || d.Archive || d.Filename != "app.conf" || d.Entry.Size != 10 {
		t.Fatalf("download file: %+v %v", d, err)
	}
	data, _ := io.ReadAll(d)
	_ = d.Close()
	if string(data) != "key=value\n" {
		t.Errorf("file bytes: %q", data)
	}
	d, err = b.Download(ctx, c, "/")
	if err != nil || d.Filename != "root.tar" {
		t.Errorf("root name: %+v %v", d, err)
	}
	_ = d.Close()
}

func TestWriteTar(t *testing.T) {
	f := newFake()
	f.add("/app", fs.ModeDir|0o755, "").uid = 1000
	f.add("/app/old.conf", 0o640, "old").uid = 1001
	b := New(f, Options{})
	b.now = func() time.Time { return time.Unix(1800000000, 0) }
	c := Container("web")

	if err := b.Write(ctx, c, "/app/new.txt", []byte("hello"), 0); err != nil {
		t.Fatal(err)
	}
	if len(f.puts) != 1 {
		t.Fatalf("puts: %d", len(f.puts))
	}
	p := f.puts[0]
	if p.container != "web" || p.opts.DestinationPath != "/app" || p.opts.AllowOverwriteDirWithFile || p.opts.CopyUIDGID {
		t.Errorf("put options: %+v", p.opts)
	}
	if len(p.headers) != 1 {
		t.Fatalf("headers: %d", len(p.headers))
	}
	h := p.headers[0]
	if h.Name != "new.txt" || h.Typeflag != tar.TypeReg || h.Mode != 0o644 || h.Size != 5 || h.Uid != 1000 || h.Gid != 1000 ||
		!h.ModTime.Equal(time.Unix(1800000000, 0)) || string(p.data["new.txt"]) != "hello" {
		t.Errorf("header: %+v data %q", h, p.data["new.txt"])
	}

	// Replacing keeps owner and permissions.
	if err := b.Write(ctx, c, "/app/old.conf", []byte("new"), 0); err != nil {
		t.Fatal(err)
	}
	if h := f.puts[1].headers[0]; h.Uid != 1001 || h.Mode != 0o640 {
		t.Errorf("replace: %+v", h)
	}
	if err := b.Write(ctx, c, "/app/x.sh", []byte("#!"), fs.ModeSetuid|0o755); err != nil {
		t.Fatal(err)
	}
	if h := f.puts[2].headers[0]; h.Mode != 0o4755 {
		t.Errorf("explicit mode: %o", h.Mode)
	}

	if err := b.Mkdir(ctx, c, "/app/sub", 0); err != nil {
		t.Fatal(err)
	}
	if h := f.puts[3].headers[0]; h.Name != "sub/" || h.Typeflag != tar.TypeDir || h.Mode != 0o755 || h.Uid != 1000 {
		t.Errorf("mkdir: %+v", h)
	}
	if err := b.Mkdir(ctx, c, "/app/sub", 0); !errors.Is(err, ErrExists) {
		t.Errorf("mkdir exists: %v", err)
	}
	if err := b.Write(ctx, c, "/app/sub", nil, 0); !errors.Is(err, ErrIsDir) {
		t.Errorf("write over dir: %v", err)
	}
	if err := b.Write(ctx, c, "/missing/x", nil, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing parent: %v", err)
	}
	if err := b.Write(ctx, c, "/app/old.conf/x", nil, 0); !errors.Is(err, ErrNotDir) {
		t.Errorf("parent is file: %v", err)
	}
	if err := b.Write(ctx, c, "/", nil, 0); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("root: %v", err)
	}
	if err := b.Write(ctx, c, "../../etc/passwd", nil, 0); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("escape: %v", err)
	}
	f.add("/app/lnk", fs.ModeSymlink|0o777, "").link = "/etc/passwd"
	if err := b.Write(ctx, c, "/app/lnk", nil, 0); !errors.Is(err, ErrSymlink) {
		t.Errorf("symlink target: %v", err)
	}

	if err := b.Upload(ctx, c, "/app", "up.bin", strings.NewReader("12345"), 5); err != nil {
		t.Fatal(err)
	}
	if string(f.nodes["/app/up.bin"].data) != "12345" {
		t.Error("upload content")
	}
	n := len(f.puts)
	if err := b.Upload(ctx, c, "/app", "short", strings.NewReader("12"), 5); !errors.Is(err, ErrSizeMismatch) {
		t.Errorf("short: %v", err)
	}
	if err := b.Upload(ctx, c, "/app", "long", strings.NewReader("123456"), 5); !errors.Is(err, ErrSizeMismatch) {
		t.Errorf("long: %v", err)
	}
	if err := b.Upload(ctx, c, "/app", "../x", strings.NewReader(""), 0); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("bad name: %v", err)
	}
	if len(f.puts) != n {
		t.Error("failed uploads reached docker")
	}

	ro := New(f, Options{ReadOnly: true})
	for _, err := range []error{
		ro.Write(ctx, c, "/app/a", nil, 0), ro.Mkdir(ctx, c, "/app/d", 0),
		ro.Upload(ctx, c, "/app", "a", strings.NewReader(""), 0),
		ro.Delete(ctx, Volume("data"), "/a"), ro.Rename(ctx, Volume("data"), "/a", "/b"),
	} {
		if !errors.Is(err, ErrReadOnly) {
			t.Errorf("read-only: %v", err)
		}
	}
	if !ro.ReadOnly() || b.ReadOnly() {
		t.Error("ReadOnly()")
	}
	if err := b.Delete(ctx, c, "/app/a"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("container delete: %v", err)
	}
	if err := b.Rename(ctx, c, "/app/a", "/app/b"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("container rename: %v", err)
	}
}

func TestVolumeHelper(t *testing.T) {
	f := newFake()
	f.add("/v/conf", fs.ModeDir|0o755, "")
	f.add("/v/conf/a.yml", 0o644, "a: 1")
	f.add("/v/out", fs.ModeSymlink|0o777, "").link = "/etc"
	b := New(f, Options{HelperImage: "img:1"})
	vol := Volume("data")

	got, err := b.Read(ctx, vol, "/conf/a.yml", 100)
	if err != nil || string(got) != "a: 1" {
		t.Fatalf("read: %q %v", got, err)
	}
	if len(f.creates) != 1 || len(f.removed) != 1 || f.removed[0] != "helper1" || len(f.started) != 0 {
		t.Fatalf("helper lifecycle: creates=%d removed=%v started=%v", len(f.creates), f.removed, f.started)
	}
	cr := f.creates[0]
	m := cr.HostConfig.Mounts
	if cr.Config.Image != "img:1" || cr.Config.Labels[HelperLabel] != "files" || cr.Config.Labels[HelperVolumeLabel] != "data" ||
		!cr.HostConfig.ReadonlyRootfs || cr.HostConfig.NetworkMode != "none" || !cr.Config.NetworkDisabled ||
		len(m) != 1 || m[0].Source != "data" || m[0].Target != "/v" || !m[0].ReadOnly || !m[0].VolumeOptions.NoCopy ||
		cr.Config.Cmd != nil {
		t.Errorf("read helper: %+v %+v", cr.Config, cr.HostConfig)
	}

	l, err := b.List(ctx, vol, "/", 0)
	if err != nil || len(l.Entries) != 2 || l.Entries[0].Path != "/conf" || l.Entries[1].Name != "out" {
		t.Errorf("list: %+v %v", l, err)
	}

	if err := b.Write(ctx, vol, "/conf/b.yml", []byte("b"), 0); err != nil {
		t.Fatal(err)
	}
	last := f.creates[len(f.creates)-1]
	if last.HostConfig.Mounts[0].ReadOnly {
		t.Error("write helper mounted read-only")
	}
	if p := f.puts[len(f.puts)-1]; p.opts.DestinationPath != "/v/conf" {
		t.Errorf("volume put path: %s", p.opts.DestinationPath)
	}
	if err := b.Write(ctx, vol, "/out/passwd", []byte("x"), 0); !errors.Is(err, ErrSymlink) {
		t.Errorf("write via symlink: %v", err)
	}
	if err := b.Write(ctx, vol, "/out", []byte("x"), 0); !errors.Is(err, ErrSymlink) {
		t.Errorf("write symlink itself: %v", err)
	}

	started := len(f.started)
	if err := b.Delete(ctx, vol, "/conf"); err != nil {
		t.Fatal(err)
	}
	last = f.creates[len(f.creates)-1]
	if strings.Join(last.Config.Cmd, " ") != "rm -rf -- /v/conf" || last.HostConfig.Mounts[0].ReadOnly || len(f.started) != started+1 {
		t.Errorf("delete helper: %v", last.Config.Cmd)
	}
	if err := b.Delete(ctx, vol, "/"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("delete root: %v", err)
	}
	if err := b.Delete(ctx, vol, "/out/x"); !errors.Is(err, ErrSymlink) {
		t.Errorf("delete via symlink: %v", err)
	}
	if err := b.Delete(ctx, vol, "/nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing: %v", err)
	}
	if len(f.started) != started+1 {
		t.Error("refused delete started a helper")
	}

	if err := b.Rename(ctx, vol, "/conf/a.yml", "/conf/c.yml"); err != nil {
		t.Fatal(err)
	}
	if cmd := f.creates[len(f.creates)-1].Config.Cmd; strings.Join(cmd, "|") != "mv|--|/v/conf/a.yml|/v/conf/c.yml" {
		t.Errorf("rename cmd: %q", cmd)
	}
	if err := b.Rename(ctx, vol, "/conf/a.yml", "/conf/b.yml"); !errors.Is(err, ErrExists) {
		t.Errorf("rename onto existing: %v", err)
	}
	if err := b.Rename(ctx, vol, "/conf", "/conf/x"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("rename into itself: %v", err)
	}
	f.exitCode = 1
	if err := b.Delete(ctx, vol, "/conf/a.yml"); !errors.Is(err, ErrCommandFailed) {
		t.Errorf("exit code: %v", err)
	}
	if len(f.removed) != len(f.creates) {
		t.Errorf("helpers leaked: %d created, %d removed", len(f.creates), len(f.removed))
	}

	if _, err := b.List(ctx, Volume("nope"), "/", 0); !errors.Is(err, ErrVolumeNotFound) {
		t.Errorf("missing volume: %v", err)
	}
	if _, err := New(f, Options{HelperImage: "missing:1"}).List(ctx, vol, "/", 0); !errors.Is(err, ErrHelperImage) {
		t.Errorf("missing image: %v", err)
	}
}

func TestCleanupStale(t *testing.T) {
	f := newFake()
	now := time.Unix(1800000000, 0)
	f.list = []container.Summary{
		{ID: "old", Created: now.Add(-time.Hour).Unix(), Labels: map[string]string{HelperLabel: "files"}},
		{ID: "new", Created: now.Add(-time.Minute).Unix(), Labels: map[string]string{HelperLabel: "files"}},
		{ID: "other", Created: now.Add(-time.Hour).Unix(), Labels: map[string]string{HelperLabel: "backup"}},
	}
	b := New(f, Options{})
	b.now = func() time.Time { return now }
	n, err := b.CleanupStale(ctx, 10*time.Minute)
	if err != nil || n != 1 || len(f.removed) != 1 || f.removed[0] != "old" {
		t.Errorf("cleanup: %d %v %v", n, err, f.removed)
	}
}

// With userns-remap Docker reports owners of the host and expects those of
// the container.
func TestWriteRemapped(t *testing.T) {
	f := newFake()
	f.add("/", fs.ModeDir|0o755, "").uid = 100000
	f.add("/app", fs.ModeDir|0o755, "").uid = 101000
	f.add("/root", fs.ModeDir|0o755, "").uid = 100000
	f.add("/lost", fs.ModeDir|0o755, "").uid = 70000 // of nobody in the container
	b := New(f, Options{})
	for i, want := range []struct {
		dir string
		uid int
	}{{"/app", 1000}, {"/root", 0}, {"/lost", 70000}} {
		if err := b.Write(ctx, Container("web"), want.dir+"/new.txt", []byte("x"), 0); err != nil {
			t.Fatal(err)
		}
		if h := f.puts[i].headers[0]; h.Uid != want.uid || h.Gid != want.uid {
			t.Errorf("%s: owner %d:%d, want %d", want.dir, h.Uid, h.Gid, want.uid)
		}
	}
}
