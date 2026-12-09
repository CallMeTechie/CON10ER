package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

// raw sends a request with an arbitrary body and returns status, headers and body.
func (c *cl) raw(method, path, contentType string, body io.Reader, hdr map[string]string) (int, http.Header, []byte) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.e.srv.URL+"/api/v1"+path, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	res, err := c.h.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, data
}

// apiCode returns the error code of an error response body.
func apiCode(b []byte) string {
	var e api.Error
	_ = json.Unmarshal(b, &e)
	return e.Code
}

// fileErr performs a JSON request and returns status and error code.
func (c *cl) fileErr(method, path string, body any) (int, string) {
	c.t.Helper()
	var e api.Error
	code := c.do(method, path, body, &e)
	return code, e.Code
}

type uploadFile struct {
	name     string
	data     []byte
	withSize bool
}

func multipartBody(t *testing.T, fs ...uploadFile) (string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, f := range fs {
		if f.withSize {
			_ = mw.WriteField("size", fmt.Sprint(len(f.data)))
		}
		w, err := mw.CreateFormFile("file", f.name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(f.data)
	}
	_ = mw.Close()
	return mw.FormDataContentType(), &buf
}

// tarGzNames returns the regular files of a tar.gz with their content.
func tarGzNames(t *testing.T, b []byte) map[string]string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	tr := tar.NewReader(zr)
	out := map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			data, _ := io.ReadAll(tr)
			out[strings.TrimPrefix(h.Name, "/")] = string(data)
		} else {
			out[strings.TrimPrefix(h.Name, "/")] = "<" + string(h.Typeflag) + ">"
		}
	}
	return out
}

func q(p string) string { return "?path=" + url.QueryEscape(p) }

func newFilesEnv(t *testing.T, readOnly bool) *env {
	return newEnvWith(t, func(o *Options) {
		o.Files = FilesOptions{ReadOnly: readOnly, MaxUpload: 2 << 20, SpoolDir: t.TempDir()}
	})
}

func newTestVolume(t *testing.T, c *client.Client) string {
	t.Helper()
	name := uniqueName("c10-m8srv-")
	if _, err := c.VolumeCreate(context.Background(), client.VolumeCreateOptions{Name: name}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.VolumeRemove(context.Background(), name, client.VolumeRemoveOptions{Force: true}) })
	return name
}

func TestFilePermissions(t *testing.T) {
	dc := dockerClient(t)
	e := newFilesEnv(t, false)
	admin := e.admin()
	id := runBusybox(t, dc, uniqueName("c10-m8srv-"), nil, "sleep", "300")
	base := "/environments/" + e.envID + "/containers/" + id + "/files"

	viewer := e.userWithRole(admin, "vera", "viewer")
	auditor := e.userWithRole(admin, "otto", "auditor")
	deployer := e.userWithRole(admin, "dora", "deployer")
	operator := e.userWithRole(admin, "olga", "operator")
	for name, c := range map[string]*cl{"viewer": viewer, "auditor": auditor} {
		if code, _ := c.fileErr("GET", base+q("/"), nil); code != 403 {
			t.Fatalf("%s list: %d", name, code)
		}
		if code, _, _ := c.raw("GET", base+"/download"+q("/etc/hostname"), "", nil, nil); code != 403 {
			t.Fatalf("%s download: %d", name, code)
		}
	}
	if code := deployer.do("GET", base+q("/etc"), nil, nil); code != 200 {
		t.Fatalf("deployer list: %d", code)
	}
	write := api.FileWriteRequest{Path: "/tmp/perm.txt", Content: "x"}
	if code, _ := deployer.fileErr("PUT", base+"/content", write); code != 403 {
		t.Fatalf("deployer write: %d", code)
	}
	ct, body := multipartBody(t, uploadFile{name: "u.txt", data: []byte("u")})
	if code, _, _ := deployer.raw("POST", base+"/upload"+q("/tmp"), ct, body, nil); code != 403 {
		t.Fatalf("deployer upload: %d", code)
	}
	if code := operator.do("PUT", base+"/content", write, nil); code != 200 {
		t.Fatalf("operator write: %d", code)
	}

	// Environment-scoped binding: file:read only for this environment.
	e.newRole(admin, "files-reader", "file:read")
	e.newRole(admin, "nothing")
	fred := e.userWithRole(admin, "fred", "nothing")
	if code := fred.do("GET", base+q("/"), nil, nil); code != 403 {
		t.Fatalf("fred unbound: %d", code)
	}
	e.bind(admin, api.SubjectTypeUser, fred.me().User.Id, "files-reader", e.envID)
	if code := fred.do("GET", base+q("/"), nil, nil); code != 200 {
		t.Fatalf("fred bound: %d", code)
	}
	if code, _ := fred.fileErr("POST", base+"/mkdir", api.FileMkdirRequest{Path: "/tmp/fred"}); code != 403 {
		t.Fatalf("fred mkdir: %d", code)
	}
}

func TestContainerFiles(t *testing.T) {
	dc := dockerClient(t)
	e := newFilesEnv(t, false)
	admin := e.admin()
	name := uniqueName("c10-m8srv-")
	id := runBusybox(t, dc, name, nil, "sleep", "300")
	base := "/environments/" + e.envID + "/containers/" + name + "/files"

	var dir api.FileEntry
	if code := admin.do("POST", base+"/mkdir", api.FileMkdirRequest{Path: "/tmp/c10", Mode: ptr("0750")}, &dir); code != 201 ||
		dir.Type != api.FileEntryTypeDir || dir.Mode != "drwxr-x---" {
		t.Fatalf("mkdir: %d %+v", code, dir)
	}
	if code, c := admin.fileErr("POST", base+"/mkdir", api.FileMkdirRequest{Path: "/tmp/c10"}); code != 409 || c != "exists" {
		t.Fatalf("mkdir again: %d %s", code, c)
	}
	var f api.FileEntry
	if code := admin.do("PUT", base+"/content", api.FileWriteRequest{Path: "/tmp/c10/hello.txt", Content: "hello\n"}, &f); code != 200 ||
		f.Size != 6 || f.Type != api.FileEntryTypeFile {
		t.Fatalf("write: %d %+v", code, f)
	}
	bin := []byte{0, 1, 2, 0xff}
	if code := admin.do("PUT", base+"/content", api.FileWriteRequest{Path: "/tmp/c10/data.bin", Content: base64.StdEncoding.EncodeToString(bin),
		Encoding: ptr(api.FileEncodingBase64), Mode: ptr("0600")}, &f); code != 200 || f.Mode != "-rw-------" {
		t.Fatalf("write binary: %d %+v", code, f)
	}

	var c api.FileContent
	if code := admin.do("GET", base+"/content"+q("/tmp/c10/hello.txt"), nil, &c); code != 200 || c.Binary || c.Encoding != api.FileEncodingUtf8 || c.Content != "hello\n" {
		t.Fatalf("read: %d %+v", code, c)
	}
	if code := admin.do("GET", base+"/content"+q("/tmp/c10/data.bin"), nil, &c); code != 200 || !c.Binary || c.Encoding != api.FileEncodingBase64 ||
		c.Content != base64.StdEncoding.EncodeToString(bin) {
		t.Fatalf("read binary: %d %+v", code, c)
	}
	if code, cd := admin.fileErr("GET", base+"/content"+q("/tmp/c10"), nil); code != 409 || cd != "is_dir" {
		t.Fatalf("read dir: %d %s", code, cd)
	}

	var l api.FileListing
	if code := admin.do("GET", base+q("/tmp/c10"), nil, &l); code != 200 || len(l.Entries) != 2 || l.ReadOnly || l.DeleteRenameSupported ||
		l.Limits.MaxUploadBytes != 2<<20 || l.Limits.MaxEditBytes != maxEditBytes {
		t.Fatalf("list: %d %+v", code, l)
	}
	if code := admin.do("GET", base+"/stat"+q("/tmp/c10/hello.txt"), nil, &f); code != 200 || f.Name != "hello.txt" {
		t.Fatalf("stat: %d %+v", code, f)
	}
	for p, want := range map[string]string{"/../etc": "invalid_path", "/nope/x": "not_found"} {
		if code, cd := admin.fileErr("GET", base+"/stat"+q(p), nil); cd != want {
			t.Fatalf("stat %s: %d %s", p, code, cd)
		}
	}
	if code, cd := admin.fileErr("GET", "/environments/"+e.envID+"/containers/no-such-c10/files"+q("/"), nil); code != 404 || cd != "not_found" {
		t.Fatalf("missing container: %d %s", code, cd)
	}

	// Download a file and a directory (tar.gz).
	code, hdr, data := admin.raw("GET", base+"/download"+q("/tmp/c10/hello.txt"), "", nil, nil)
	if code != 200 || string(data) != "hello\n" || hdr.Get("Content-Type") != "application/octet-stream" ||
		!strings.Contains(hdr.Get("Content-Disposition"), `filename="hello.txt"; filename*=UTF-8''hello.txt`) {
		t.Fatalf("download file: %d %q %v", code, data, hdr)
	}
	code, hdr, data = admin.raw("GET", base+"/download"+q("/tmp/c10"), "", nil, nil)
	if code != 200 || hdr.Get("Content-Type") != "application/gzip" || !strings.Contains(hdr.Get("Content-Disposition"), "c10.tar.gz") {
		t.Fatalf("download dir: %d %v", code, hdr)
	}
	names := tarGzNames(t, data)
	if names["c10/hello.txt"] != "hello\n" || names["c10/data.bin"] != string(bin) {
		t.Fatalf("archive: %v", names)
	}
	if code, _, _ := admin.raw("GET", base+"/download"+q("/tmp/c10/hello.txt"), "", nil, map[string]string{"Sec-Fetch-Site": "cross-site"}); code != 403 {
		t.Fatalf("cross-site download: %d", code)
	}

	// Upload with and without announced sizes, then over the limit.
	ct, body := multipartBody(t, uploadFile{name: "a.txt", data: []byte("aaa"), withSize: true}, uploadFile{name: "b.txt", data: []byte("bb")})
	code, _, data = admin.raw("POST", base+"/upload"+q("/tmp/c10"), ct, body, nil)
	var up struct{ Uploaded []api.FileEntry }
	_ = json.Unmarshal(data, &up)
	if code != 200 || len(up.Uploaded) != 2 || up.Uploaded[0].Size != 3 || up.Uploaded[1].Path != "/tmp/c10/b.txt" {
		t.Fatalf("upload: %d %s", code, data)
	}
	if admin.do("GET", base+"/content"+q("/tmp/c10/b.txt"), nil, &c); c.Content != "bb" {
		t.Fatalf("uploaded content: %+v", c)
	}
	big := bytes.Repeat([]byte("x"), 1536<<10)
	ct, body = multipartBody(t, uploadFile{name: "big.txt", data: big})
	if code, _, data := admin.raw("POST", base+"/upload"+q("/tmp/c10"), ct, body, nil); code != 200 {
		t.Fatalf("upload big: %d %s", code, data)
	}
	if code, cd := admin.fileErr("GET", base+"/content"+q("/tmp/c10/big.txt"), nil); code != 422 || cd != "too_large" {
		t.Fatalf("read big: %d %s", code, cd)
	}
	ct, body = multipartBody(t, uploadFile{name: "huge.txt", data: bytes.Repeat([]byte("x"), 4<<20)})
	if code, _, data := admin.raw("POST", base+"/upload"+q("/tmp/c10"), ct, body, nil); code != 413 || apiCode(data) != "too_large" {
		t.Fatalf("upload too large: %d %s", code, data)
	}
	ct, body = multipartBody(t, uploadFile{name: "small.txt", data: []byte("s"), withSize: true}, uploadFile{name: "huge.txt", data: bytes.Repeat([]byte("x"), 2<<20), withSize: true})
	if code, _, data := admin.raw("POST", base+"/upload"+q("/tmp/c10"), ct, body, nil); code != 413 {
		t.Fatalf("upload over total limit: %d %s", code, data)
	}
	if code, cd := admin.fileErr("PUT", base+"/content", api.FileWriteRequest{Path: "/tmp/c10/w.txt", Content: strings.Repeat("y", 6<<20)}); code != 413 || cd != "too_large" {
		t.Fatalf("write too large: %d %s", code, cd)
	}

	// Delete and rename do not work in containers.
	if code, cd := admin.fileErr("DELETE", base+q("/tmp/c10/hello.txt"), nil); code != 409 || cd != "unsupported" {
		t.Fatalf("delete in container: %d %s", code, cd)
	}
	if code, cd := admin.fileErr("POST", base+"/rename", api.FileRenameRequest{From: "/tmp/c10/hello.txt", To: "/tmp/c10/x"}); code != 409 || cd != "unsupported" {
		t.Fatalf("rename in container: %d %s", code, cd)
	}

	// Audit: downloads, reads and changes are recorded; content never.
	events, err := e.db.ListAudit(context.Background(), store.AuditFilter{Limit: 200, ActionPrefix: "file."})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, ev := range events {
		seen[ev.Action+"/"+ev.Outcome]++
		if ev.ResourceID != id || ev.ResourceName != name || ev.ResourceType != "container" || ev.EnvironmentID != e.envID {
			t.Fatalf("audit resource: %+v", ev)
		}
		if strings.Contains(ev.Details, `hello\\n`) || strings.Contains(ev.Details, `"content"`) {
			t.Fatalf("audit leaks content: %s", ev.Details)
		}
	}
	for _, want := range []string{"file.mkdir/success", "file.mkdir/failure", "file.write/success", "file.read/success",
		"file.download/success", "file.upload/success"} {
		if seen[want] == 0 {
			t.Fatalf("audit lacks %s: %v", want, seen)
		}
	}
	if seen["file.download/success"] != 2 || seen["file.upload/success"] != 4 {
		t.Fatalf("audit counts: %v", seen)
	}
}

func TestVolumeFiles(t *testing.T) {
	dc := dockerClient(t)
	e := newFilesEnv(t, false)
	admin := e.admin()
	vol := newTestVolume(t, dc)
	base := "/environments/" + e.envID + "/volumes/" + vol + "/files"

	var l api.FileListing
	if code := admin.do("GET", base, nil, &l); code != 200 || len(l.Entries) != 0 || !l.DeleteRenameSupported || l.Path != "/" {
		t.Fatalf("list empty: %d %+v", code, l)
	}
	if code := admin.do("POST", base+"/mkdir", api.FileMkdirRequest{Path: "/conf"}, nil); code != 201 {
		t.Fatalf("mkdir: %d", code)
	}
	if code := admin.do("PUT", base+"/content", api.FileWriteRequest{Path: "/conf/app.yaml", Content: "a: 1\n"}, nil); code != 200 {
		t.Fatalf("write: %d", code)
	}
	ct, body := multipartBody(t, uploadFile{name: "Grüße.txt", data: []byte("hi"), withSize: true})
	if code, _, data := admin.raw("POST", base+"/upload"+q("/conf"), ct, body, nil); code != 200 {
		t.Fatalf("upload: %d %s", code, data)
	}
	var f api.FileEntry
	if code := admin.do("POST", base+"/rename", api.FileRenameRequest{From: "/conf/app.yaml", To: "/conf/app.yml"}, &f); code != 200 || f.Path != "/conf/app.yml" {
		t.Fatalf("rename: %d %+v", code, f)
	}
	if code, cd := admin.fileErr("POST", base+"/rename", api.FileRenameRequest{From: "/conf/app.yml", To: "/conf/Grüße.txt"}); code != 409 || cd != "exists" {
		t.Fatalf("rename onto existing: %d %s", code, cd)
	}
	if code := admin.do("GET", base+q("/conf"), nil, &l); code != 200 || len(l.Entries) != 2 {
		t.Fatalf("list: %d %+v", code, l)
	}
	code, hdr, data := admin.raw("GET", base+"/download"+q("/conf/Grüße.txt"), "", nil, nil)
	if code != 200 || string(data) != "hi" || !strings.Contains(hdr.Get("Content-Disposition"), `filename="Gr__e.txt"; filename*=UTF-8''Gr%C3%BC%C3%9Fe.txt`) {
		t.Fatalf("download: %d %q %v", code, data, hdr)
	}
	code, hdr, data = admin.raw("GET", base+"/download"+q("/"), "", nil, nil)
	if code != 200 || !strings.Contains(hdr.Get("Content-Disposition"), vol+".tar.gz") {
		t.Fatalf("download root: %d %v", code, hdr)
	}
	names := tarGzNames(t, data)
	var keys []string
	for k := range names {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if names["v/conf/app.yml"] != "a: 1\n" && names[vol+"/conf/app.yml"] != "a: 1\n" {
		t.Fatalf("archive: %v", keys)
	}
	if code := admin.do("DELETE", base+q("/conf"), nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := admin.do("GET", base, nil, &l); code != 200 || len(l.Entries) != 0 {
		t.Fatalf("list after delete: %d %+v", code, l)
	}
	if code, cd := admin.fileErr("DELETE", base+q("/"), nil); code != 400 || cd != "invalid_path" {
		t.Fatalf("delete root: %d %s", code, cd)
	}
	if code, cd := admin.fileErr("GET", "/environments/"+e.envID+"/volumes/"+uniqueName("c10-m8none-")+"/files", nil); code != 404 || cd != "volume_not_found" {
		t.Fatalf("missing volume: %d %s", code, cd)
	}

	events, err := e.db.ListAudit(context.Background(), store.AuditFilter{Limit: 100, ActionPrefix: "file."})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, ev := range events {
		if ev.ResourceType == "volume" && ev.ResourceName == vol {
			seen[ev.Action] = true
		}
	}
	for _, a := range []string{"file.mkdir", "file.write", "file.upload", "file.rename", "file.download", "file.delete"} {
		if !seen[a] {
			t.Fatalf("audit lacks %s: %v", a, seen)
		}
	}
}

func TestFilesReadOnly(t *testing.T) {
	dc := dockerClient(t)
	e := newFilesEnv(t, true)
	admin := e.admin()
	vol := newTestVolume(t, dc)
	base := "/environments/" + e.envID + "/volumes/" + vol + "/files"
	var l api.FileListing
	if code := admin.do("GET", base, nil, &l); code != 200 || !l.ReadOnly {
		t.Fatalf("list: %d %+v", code, l)
	}
	if code, cd := admin.fileErr("POST", base+"/mkdir", api.FileMkdirRequest{Path: "/x"}); code != 403 || cd != "read_only" {
		t.Fatalf("mkdir: %d %s", code, cd)
	}
	ct, body := multipartBody(t, uploadFile{name: "u.txt", data: []byte("u")})
	if code, _, data := admin.raw("POST", base+"/upload"+q("/"), ct, body, nil); code != 403 || apiCode(data) != "read_only" {
		t.Fatalf("upload: %d %s", code, data)
	}
}

func TestContentDisposition(t *testing.T) {
	for in, want := range map[string]string{
		"a b.txt":    `attachment; filename="a b.txt"; filename*=UTF-8''a%20b.txt`,
		`x"y\z%.tar`: `attachment; filename="x_y_z_.tar"; filename*=UTF-8''x%22y%5Cz%25.tar`,
		"ä.gz":       `attachment; filename="_.gz"; filename*=UTF-8''%C3%A4.gz`,
	} {
		if got := contentDisposition(in); got != want {
			t.Errorf("contentDisposition(%q) = %s", in, got)
		}
	}
}

func TestFilesHelperImageMissing(t *testing.T) {
	dc := dockerClient(t)
	e := newEnvWith(t, func(o *Options) {
		// A registry that refuses connections: the automatic pull fails fast.
		o.Files = FilesOptions{HelperImage: "127.0.0.1:1/c10-missing-helper:1", SpoolDir: t.TempDir()}
	})
	admin := e.admin()
	vol := newTestVolume(t, dc)
	if code, cd := admin.fileErr("GET", "/environments/"+e.envID+"/volumes/"+vol+"/files", nil); code != 503 || cd != "helper_image_missing" {
		t.Fatalf("list: %d %s", code, cd)
	}
	events, err := e.db.ListAudit(context.Background(), store.AuditFilter{Limit: 10, ActionPrefix: "file.helper.pull"})
	if err != nil || len(events) != 1 || events[0].Outcome != outcomeFailure {
		t.Fatalf("audit: %v %+v", err, events)
	}
}
