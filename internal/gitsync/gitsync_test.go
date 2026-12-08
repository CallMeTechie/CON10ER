package gitsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// newRepo creates a repository with a commit on branch main and a tag v1.
func newRepo(t *testing.T) (string, func(compose string) string) {
	dir := t.TempDir()
	repo, err := git.PlainInitWithOptions(dir, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{dir}})
	wt, _ := repo.Worktree()
	commit := func(compose string) string {
		if err := os.MkdirAll(filepath.Join(dir, "deploy"), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "deploy", "compose.yaml"), []byte(compose), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "deploy", ".env"), []byte("A=1\n"), 0o644)
		if _, err := wt.Add("."); err != nil {
			t.Fatal(err)
		}
		h, err := wt.Commit("update compose\n\nbody", &git.CommitOptions{Author: &object.Signature{Name: "Tester", Email: "t@example.invalid", When: time.Now()}})
		if err != nil {
			t.Fatal(err)
		}
		return h.String()
	}
	return "file://" + dir, commit
}

func TestFetch(t *testing.T) {
	url, commit := newRepo(t)
	c1 := commit("services:\n  a:\n    image: busybox\n")
	res, err := Fetch(context.Background(), Source{URL: url, Ref: "main", Path: "deploy/compose.yaml", EnvPath: "/deploy/.env"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Commit != c1 || res.Env != "A=1\n" || res.Message != "update compose" || res.Author != "Tester" {
		t.Fatalf("result: %+v", res)
	}
	c2 := commit("services:\n  b:\n    image: busybox\n")
	res, _ = Fetch(context.Background(), Source{URL: url, Path: "deploy/compose.yaml"})
	if res.Commit != c2 {
		t.Fatalf("default branch: %s", res.Commit)
	}
	if _, err := Fetch(context.Background(), Source{URL: url, Path: "missing.yaml"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := Fetch(context.Background(), Source{URL: url, Path: "../etc/passwd"}); err == nil {
		t.Fatal("escape accepted")
	}
	if _, err := Fetch(context.Background(), Source{URL: url, Ref: "nope", Path: "deploy/compose.yaml"}); err == nil {
		t.Fatal("unknown ref accepted")
	}
}

func TestValidateURL(t *testing.T) {
	for u, ok := range map[string]bool{
		"https://github.com/a/b.git": true, "git@github.com:a/b.git": true, "ssh://git@host/a.git": true,
		"file:///tmp/x": false, "ftp://x/y": false, "https://": false,
	} {
		if err := ValidateURL(u, false); (err == nil) != ok {
			t.Errorf("%s: %v", u, err)
		}
	}
}
