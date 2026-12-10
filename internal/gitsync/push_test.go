package gitsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// bareRepo creates a bare repository (served via file://) with one commit
// on main and returns its URL and a function that adds commits to main.
func bareRepo(t *testing.T, files map[string]string) (string, func(map[string]string) string) {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "origin.git")
	if _, err := git.PlainInitWithOptions(bare, &git.PlainInitOptions{Bare: true,
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}}); err != nil {
		t.Fatal(err)
	}
	first := true
	commit := func(fs map[string]string) string {
		t.Helper()
		work := t.TempDir()
		var repo *git.Repository
		var err error
		if first {
			repo, err = git.PlainInitWithOptions(work, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}})
			if err == nil {
				_, err = repo.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{bare}})
			}
		} else {
			repo, err = git.PlainClone(work, false, &git.CloneOptions{URL: bare})
		}
		if err != nil {
			t.Fatal(err)
		}
		wt, _ := repo.Worktree()
		for p, c := range fs {
			full := filepath.Join(work, p)
			_ = os.MkdirAll(filepath.Dir(full), 0o755)
			if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := wt.Add("."); err != nil {
			t.Fatal(err)
		}
		h, err := wt.Commit("update", &git.CommitOptions{Author: &object.Signature{Name: "T", Email: "t@example.invalid", When: time.Now()}})
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.Push(&git.PushOptions{RemoteName: "origin", RefSpecs: []gitconfig.RefSpec{"refs/heads/main:refs/heads/main"}}); err != nil {
			t.Fatal(err)
		}
		first = false
		return h.String()
	}
	commit(files)
	return "file://" + bare, commit
}

func TestPushDirectAndBranch(t *testing.T) {
	ctx := context.Background()
	url, push := bareRepo(t, map[string]string{"stacks/shop/compose.yaml": "services:\n  web:\n    image: nginx:1.27\n"})
	src := Source{URL: url, Ref: "main", Path: "stacks/shop/compose.yaml"}
	before, err := Fetch(ctx, src)
	if err != nil {
		t.Fatal(err)
	}

	newCompose := "services:\n  web:\n    image: nginx:1.27\n    restart: always\n"
	spec := PushSpec{Source: src, Files: map[string]string{"stacks/shop/compose.yaml": newCompose}, Message: "web: restart always",
		Author: Signature{Name: "Admin", Email: "admin@example.invalid"}, Committer: Signature{Name: "CON10ER", Email: "con10er@example.invalid"},
		ExpectHead: before.Commit}
	res, err := Push(ctx, spec)
	if err != nil {
		t.Fatalf("push: %v", err)
	}
	if res.Base != before.Commit || res.BaseBranch != "main" || res.Branch != "main" {
		t.Fatalf("result %+v", res)
	}
	if res.Previous["stacks/shop/compose.yaml"] != before.Compose {
		t.Fatalf("previous content %q", res.Previous)
	}
	after, err := Fetch(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if after.Commit != res.Commit || after.Compose != newCompose || after.Message != "web: restart always" || after.Author != "Admin" {
		t.Fatalf("fetched %+v", after)
	}

	// Same content again: nothing to commit.
	spec.ExpectHead = res.Commit
	if _, err := Push(ctx, spec); !errors.Is(err, ErrNoChanges) {
		t.Fatalf("no changes: %v", err)
	}
	// The branch moved: refuse.
	push(map[string]string{"README.md": "x\n"})
	spec.Files["stacks/shop/compose.yaml"] = "services: {}\n"
	if _, err := Push(ctx, spec); !errors.Is(err, ErrHeadMoved) {
		t.Fatalf("head moved: %v", err)
	}

	// New branch from the current head.
	spec.ExpectHead, spec.Branch = "", "con10er/shop-change"
	res, err = Push(ctx, spec)
	if err != nil {
		t.Fatalf("branch push: %v", err)
	}
	if res.Branch != "con10er/shop-change" {
		t.Fatalf("branch %q", res.Branch)
	}
	onBranch, err := Fetch(ctx, Source{URL: url, Ref: "con10er/shop-change", Path: "stacks/shop/compose.yaml"})
	if err != nil || onBranch.Compose != "services: {}\n" || onBranch.Commit != res.Commit {
		t.Fatalf("branch content %+v %v", onBranch, err)
	}
	main, _ := Fetch(ctx, src)
	if main.Compose != newCompose {
		t.Fatal("main must stay unchanged")
	}
	// The branch exists now.
	if _, err := Push(ctx, spec); !errors.Is(err, ErrBranchExists) {
		t.Fatalf("branch exists: %v", err)
	}
	// New files and directories are created.
	spec.Branch = "con10er/new-file"
	spec.Files = map[string]string{"other/dir/.env": "A=1\n"}
	if _, err := Push(ctx, spec); err != nil {
		t.Fatalf("new file: %v", err)
	}
}
