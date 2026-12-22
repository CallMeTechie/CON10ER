package gitsync

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // checksum of the pack format
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// gitHTTP serves a repository over HTTP.
func gitHTTP(t *testing.T, repoURL string) *httptest.Server {
	t.Helper()
	bin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	dir := strings.TrimPrefix(repoURL, "file://")
	srv := httptest.NewServer(&cgi.Handler{Path: bin, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(dir), "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=*"}})
	t.Cleanup(srv.Close)
	return srv
}

// Private addresses are out of reach whatever the name of the host looked
// like before, also through a redirect; the operator's setting opens them.
func TestPrivateAddressesNeedTheSetting(t *testing.T) {
	repo, commit := newRepo(t)
	head := commit("services: {}\n")
	name := filepath.Base(strings.TrimPrefix(repo, "file://"))
	inner := gitHTTP(t, repo)
	var hits atomic.Int64
	counted := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, inner.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	defer counted.Close()
	ctx := context.Background()
	src := Source{URL: counted.URL + "/" + name, Path: "deploy/compose.yaml"}
	if _, err := Head(ctx, src); !errors.Is(err, ErrPrivateHost) {
		t.Errorf("head: %v", err)
	}
	if _, err := Fetch(ctx, src); !errors.Is(err, ErrPrivateHost) {
		t.Errorf("fetch: %v", err)
	}
	if _, _, err := FetchTree(ctx, src, "", TreeLimits{}, nil); !errors.Is(err, ErrPrivateHost) {
		t.Errorf("tree: %v", err)
	}
	if _, _, err := Branch(ctx, src); !errors.Is(err, ErrPrivateHost) {
		t.Errorf("branch: %v", err)
	}
	if _, err := Push(ctx, PushSpec{Source: src, Files: map[string]string{"a": "b"}}); !errors.Is(err, ErrPrivateHost) {
		t.Errorf("push: %v", err)
	}
	c := NewProviderClient(ProviderGitea, RepoRef{WebBase: counted.URL, Host: "x", Path: "a/b"}, "", false)
	if _, err := c.Access(ctx, "main"); !errors.Is(err, ErrPrivateHost) {
		t.Errorf("provider: %v", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests reached a private address", n)
	}
	src.AllowPrivate = true
	if got, err := Head(ctx, src); err != nil || got != head {
		t.Errorf("head with the setting: %q %v", got, err)
	}
	if res, err := Fetch(ctx, src); err != nil || res.Commit != head || res.Compose != "services: {}\n" {
		t.Errorf("fetch with the setting: %+v %v", res, err)
	}
	src.URL, src.Ref = inner.URL+"/"+name, "missing"
	if _, err := Fetch(ctx, src); err == nil || err.Error() != `ref "missing" not found` {
		t.Errorf("missing ref: %v", err)
	}
}

// With a proxy in the environment Git goes through it, except to private
// addresses.
func TestProxyOfTheEnvironment(t *testing.T) {
	repo, commit := newRepo(t)
	head := commit("services: {}\n")
	inner := gitHTTP(t, repo)
	var via atomic.Int64
	px := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		via.Add(1)
		inner.Config.Handler.ServeHTTP(w, r)
	}))
	defer px.Close()
	t.Setenv("HTTP_PROXY", px.URL)
	t.Setenv("NO_PROXY", "")
	name := filepath.Base(strings.TrimPrefix(repo, "file://"))
	if got, err := Head(context.Background(), Source{URL: "http://93.184.215.14/" + name}); err != nil || got != head || via.Load() == 0 {
		t.Errorf("through the proxy: %q %v (%d)", got, err, via.Load())
	}
	n := via.Load()
	if _, err := Head(context.Background(), Source{URL: "http://10.0.0.1/" + name}); !errors.Is(err, ErrPrivateHost) || via.Load() != n {
		t.Errorf("private address through the proxy: %v", err)
	}
}

type endless struct {
	n    atomic.Int64
	line string
}

// serve writes line until the client gives up (or far more than allowed).
func (e *endless) serve(w io.Writer) {
	chunk := []byte(strings.Repeat(e.line, 1+(64<<10)/len(e.line)))
	for e.n.Load() < 4*maxRefs {
		n, err := w.Write(chunk)
		e.n.Add(int64(n))
		if err != nil {
			return
		}
	}
}

// Answers of the server are neither read without limit nor repeated.
func TestAnswersAreBounded(t *testing.T) {
	body, refs := &endless{line: "geheimer interner text "}, &endless{line: "00410123456789012345678901234567890123456789 refs/heads/aaaaaaaa\n"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/refs"):
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = io.WriteString(w, "001e# service=git-upload-pack\n0000"+
				"00460123456789012345678901234567890123456789 refs/heads/first\x00shallow\n")
			refs.serve(w)
		case strings.HasPrefix(r.URL.Path, "/404"):
			w.WriteHeader(404)
			_, _ = io.WriteString(w, body.line)
		case strings.HasPrefix(r.URL.Path, "/403"):
			w.WriteHeader(403)
			body.serve(w)
		default:
			w.WriteHeader(500)
			body.serve(w)
		}
	}))
	defer srv.Close()
	for path, want := range map[string]string{"/500": "the Git server answered with status 500", "/404": "repository not found", "/403": "authentication failed"} {
		body.n.Store(0)
		_, err := Head(context.Background(), Source{URL: srv.URL + path, AllowPrivate: true})
		if err == nil || err.Error() != want {
			t.Errorf("%s: %v", path, err)
		}
		if n := body.n.Load(); n > maxRefs {
			t.Errorf("%s: %d bytes of the answer read", path, n)
		}
	}
	if _, err := Head(context.Background(), Source{URL: srv.URL + "/refs", AllowPrivate: true}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("endless refs: %v", err)
	}
}

// pack builds a pack with one object of n zero bytes.
func pack(typ byte, n int, content []byte) []byte {
	var b bytes.Buffer
	b.WriteString("PACK")
	_ = binary.Write(&b, binary.BigEndian, []uint32{2, 1})
	c, rest := typ<<4|byte(n&15), n>>4
	for ; rest > 0; rest >>= 7 {
		b.WriteByte(c | 0x80)
		c = byte(rest & 127)
	}
	b.WriteByte(c)
	if typ == 7 {
		b.Write(make([]byte, 20)) // base
	}
	z := zlib.NewWriter(&b)
	if content != nil {
		_, _ = z.Write(content)
	} else {
		for left := n; left > 0; left -= 1 << 20 {
			_, _ = z.Write(make([]byte, min(left, 1<<20)))
		}
	}
	_ = z.Close()
	sum := sha1.Sum(b.Bytes()) //nolint:gosec // see import
	return append(b.Bytes(), sum[:]...)
}

// A small pack that unpacks to much more is refused before it does.
func TestPackBomb(t *testing.T) {
	if err := checkPack(pack(3, 1<<20, nil), 2<<20); err != nil {
		t.Errorf("small blob: %v", err)
	}
	if err := checkPack(pack(3, 4<<20, nil), 2<<20); !errors.Is(err, ErrTooLarge) {
		t.Errorf("large blob: %v", err)
	}
	delta := binary.AppendUvarint(binary.AppendUvarint(nil, 5), 4<<20)
	if err := checkPack(pack(7, len(delta), delta), 2<<20); !errors.Is(err, ErrTooLarge) {
		t.Errorf("delta with a large result: %v", err)
	}
	o := &op{}
	w, _ := newObjects(o).PackfileWriter()
	if _, err := w.Write(make([]byte, maxPack+1)); !errors.Is(err, ErrTooLarge) || !o.tooLarge.Load() {
		t.Errorf("large pack: %v", err)
	}
}

// One tenant has at most two clones at a time and never blocks others.
func TestCloneSlots(t *testing.T) {
	s := &slots{total: make(chan struct{}, 4), perGroup: 2}
	short := func() context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}
	var free []func()
	for i, g := range []string{"a", "a", "a", "b"} {
		release, err := s.acquire(short(), g)
		if (err != nil) != (i == 2) || err != nil && !errors.Is(err, ErrBusy) {
			t.Fatalf("slot %d: %v", i, err)
		}
		if err == nil {
			free = append(free, release)
		}
	}
	for _, f := range free {
		f()
	}
	if len(s.groups) != 0 || len(s.total) != 0 {
		t.Fatalf("slots left: %+v", s.groups)
	}
}

// gitSSH serves a directory over SSH with any key.
func gitSSH(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git-upload-pack"); err != nil {
		t.Skip("git not installed")
	}
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	session := func(nc ssh.NewChannel) {
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		for r := range reqs {
			if r.Type != "exec" {
				_ = r.Reply(false, nil)
				continue
			}
			_ = r.Reply(true, nil)
			name, arg, _ := strings.Cut(string(r.Payload[4:]), " ")
			cmd := exec.Command(name, strings.Trim(arg, "'")) //nolint:gosec // test server
			cmd.Stdin, cmd.Stdout = ch, ch
			_ = cmd.Run()
			_, _ = ch.SendRequest("exit-status", false, make([]byte, 4))
			_ = ch.Close()
		}
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					go session(nc)
				}
			}()
		}
	}()
	return "ssh://git@" + ln.Addr().String()
}

func TestSSHGoesThroughTheGuard(t *testing.T) {
	repo, commit := newRepo(t)
	head := commit("services: {}\n")
	base := gitSSH(t)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := ssh.MarshalPrivateKey(key, "")
	src := Source{URL: base + strings.TrimPrefix(repo, "file://"), Path: "deploy/compose.yaml",
		Credential: &Credential{Kind: "ssh", Secret: string(pem.EncodeToMemory(block))}}
	if _, err := Fetch(context.Background(), src); !errors.Is(err, ErrPrivateHost) {
		t.Errorf("private address: %v", err)
	}
	if _, err := Head(context.Background(), src); !errors.Is(err, ErrPrivateHost) {
		t.Errorf("private address: %v", err)
	}
	src.AllowPrivate = true
	if res, err := Fetch(context.Background(), src); err != nil || res.Commit != head {
		t.Errorf("with the setting: %+v %v", res, err)
	}
	if got, err := Head(context.Background(), src); err != nil || got != head {
		t.Errorf("head with the setting: %q %v", got, err)
	}
	n := 0
	sshOps.Range(func(any, any) bool { n++; return true })
	if n != 0 {
		t.Errorf("%d operations left", n)
	}
}
