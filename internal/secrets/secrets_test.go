package secrets

import (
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
