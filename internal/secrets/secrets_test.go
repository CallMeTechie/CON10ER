package secrets

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBox(t *testing.T) {
	dir := t.TempDir()
	b, err := LoadOrCreate("", dir)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(filepath.Join(dir, "secret.key"))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %v", st.Mode())
	}
	c := b.Seal([]byte("hunter2"), "s1/DB")
	if p, err := b.Open(c, "s1/DB"); err != nil || string(p) != "hunter2" {
		t.Fatalf("open: %q %v", p, err)
	}
	if _, err := b.Open(c, "s2/DB"); err == nil {
		t.Fatal("wrong aad accepted")
	}
	b2, err := LoadOrCreate("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := b2.Open(c, "s1/DB"); err != nil || string(p) != "hunter2" {
		t.Fatal("reloaded key differs")
	}
	if _, err := LoadOrCreate("bm90IDMyIGJ5dGVz", dir); err == nil {
		t.Fatal("short env key accepted")
	}
}

func TestDigest(t *testing.T) {
	a, _ := New(bytes.Repeat([]byte{1}, 32))
	b, _ := New(bytes.Repeat([]byte{2}, 32))
	x1, x2, y := a.Digest([]byte("x")), a.Digest([]byte("x")), a.Digest([]byte("y"))
	if x1 != x2 || x1 == y || len(x1) != 64 {
		t.Fatal("digest not stable per value")
	}
	if a.Digest([]byte("x")) == b.Digest([]byte("x")) {
		t.Fatal("digest must depend on the key")
	}
}
