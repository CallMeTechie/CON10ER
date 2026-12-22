package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
)

func uploadFiles(t *testing.T, h *handlers) int {
	t.Helper()
	dir, err := h.fbDir("uploads")
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.c10backup"))
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

// A tenant cannot fill the disk with files it never imports.
func TestFullBackupUploadsAreBounded(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	admin := e.admin()
	data := bytes.Repeat([]byte("x"), 1<<20)
	upload := func(body io.Reader) (int, string) {
		code, b := admin.fbRaw("POST", "/full-backups/uploads", body, nil)
		var out struct{ UploadID, Code string }
		_ = json.Unmarshal(b, &out)
		return code, out.UploadID + out.Code
	}
	last := ""
	for range 8 {
		code, id := upload(bytes.NewReader(data))
		if code != 201 {
			t.Fatalf("upload: %d %s", code, id)
		}
		last = id
	}
	if n := uploadFiles(t, e.h); n > fbMaxOpen {
		t.Errorf("%d files on the disk, want at most %d", n, fbMaxOpen)
	}
	dir, _ := e.h.fbDir("uploads")
	if !fileExists(filepath.Join(dir, last+".c10backup")) {
		t.Error("the newest upload is gone")
	}

	// Uploads that are still running cannot be closed for a new one.
	var pipes []*io.PipeWriter
	done := make(chan int, fbMaxOpen)
	for range fbMaxOpen {
		r, w := io.Pipe()
		pipes = append(pipes, w)
		go func() { code, _ := upload(r); done <- code }()
		_, _ = w.Write(data)
	}
	waitFor(t, func() bool {
		e.h.fb.mu.Lock()
		defer e.h.fb.mu.Unlock()
		n := 0
		for _, s := range e.h.fb.spools {
			if s.writing {
				n++
			}
		}
		return n == fbMaxOpen
	})
	if code, msg := upload(bytes.NewReader(data)); code != http.StatusTooManyRequests {
		t.Errorf("upload besides %d running ones: %d %s", fbMaxOpen, code, msg)
	}
	for _, w := range pipes {
		_ = w.Close()
	}
	for range pipes {
		if code := <-done; code != 201 {
			t.Errorf("running upload: %d", code)
		}
	}
}

func TestFullBackupUploadSpace(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	dir, err := e.h.fbDir("uploads")
	if err != nil {
		t.Fatal(err)
	}
	free, total := fbKeepFree, fbMaxTenants
	defer func() { fbKeepFree, fbMaxTenants = free, total }()
	put := func(scope string, operator bool, n int) error {
		p := filepath.Join(dir, scope+".c10backup")
		s, err := e.h.fbNewSpool(scope, operator, p, -1, 0)
		if err != nil {
			return err
		}
		_, err = io.Copy(s, bytes.NewReader(make([]byte, n)))
		err = s.finish(err)
		if (err == nil) != fileExists(p) {
			t.Errorf("%s: file left behind or lost: %v", scope, err)
		}
		return err
	}
	fbMaxTenants = 40 << 20
	if err := put("a", false, 30<<20); err != nil {
		t.Fatal(err)
	}
	if err := put("b", false, 30<<20); !errors.Is(err, errFbTenants) {
		t.Errorf("second tenant above the common limit: %v", err)
	}
	if err := put("operator", true, 60<<20); err != nil {
		t.Errorf("operator: %v", err)
	}
	fbKeepFree = 1 << 60
	if err := put("c", true, 1); !errors.Is(err, errFbDisk) {
		t.Errorf("full disk: %v", err)
	}
}

// What is unlocked is held in memory: a tenant gets less than the operator,
// and only so many files at a time.
func TestFullBackupContentIsBounded(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	admin := e.admin()
	admin.do("PUT", "/full-backups/key", api.FullBackupKeySetupRequest{Passphrase: fbPass}, nil)
	var rec api.FullBackupFile
	if code := admin.do("POST", "/full-backups", api.FullBackupCreateRequest{Kind: "tenant", Encryption: "key", Destination: "download"}, &rec); code != 202 {
		t.Fatalf("export: %d", code)
	}
	rec = fbWaitFile(t, admin, rec.Id)
	_, data := admin.fbRaw("GET", "/full-backups/files/"+rec.Id+"/download", nil, nil)
	limit := fbMaxContentUploaded
	defer func() { fbMaxContentUploaded = limit }()
	fbMaxContentUploaded = 500

	unlock := func(req api.FullBackupImportRequest, platform bool) int {
		var out api.FullBackupImport
		if code := admin.do("POST", "/full-backups/imports", req, &out); code != 201 {
			t.Fatalf("open: %d", code)
		}
		e.h.fb.mu.Lock()
		e.h.fb.sessions[out.Id].platform = platform
		e.h.fb.mu.Unlock()
		return admin.do("POST", "/full-backups/imports/"+out.Id+"/unlock", api.FullBackupSecretRequest{Secret: fbPass}, nil)
	}
	up := fbUpload(t, admin, data, "")
	if code := unlock(api.FullBackupImportRequest{UploadId: &up}, false); code != http.StatusRequestEntityTooLarge {
		t.Errorf("tenant with a large file: %d", code)
	}
	if code := unlock(api.FullBackupImportRequest{FileId: &rec.Id}, false); code != 200 {
		t.Errorf("tenant with the own backup of this server: %d", code)
	}
	up = fbUpload(t, admin, data, "")
	if code := unlock(api.FullBackupImportRequest{UploadId: &up}, true); code != 200 {
		t.Errorf("operator: %d", code)
	}
	for range 6 {
		unlock(api.FullBackupImportRequest{FileId: &rec.Id}, false)
	}
	e.h.fb.mu.Lock()
	defer e.h.fb.mu.Unlock()
	if n := len(e.h.fb.sessions); n > fbMaxOpen {
		t.Errorf("%d sessions, want at most %d", n, fbMaxOpen)
	}
}
