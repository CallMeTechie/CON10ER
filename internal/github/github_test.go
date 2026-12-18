package github_test

import (
	"context"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/github"
	"github.com/callmetechie/con10er/internal/github/githubtest"
)

func TestClientAgainstFake(t *testing.T) {
	const token = "github_pat_fake_4711"
	fake := githubtest.New(token)
	defer fake.Close()
	fake.AddRepo("CallMeTechie/con10er-shop", "main", map[string]string{"compose.yaml": "services:\n  shop:\n    image: shop:0.1.4\n"})
	ctx := context.Background()
	c := &github.Client{BaseURL: fake.URL, Token: token}

	repos, err := c.Repos(ctx)
	if err != nil || len(repos) != 1 || repos[0].FullName != "CallMeTechie/con10er-shop" || repos[0].DefaultBranch != "main" {
		t.Fatalf("repos: %+v %v", repos, err)
	}
	f, err := c.File(ctx, "CallMeTechie", "con10er-shop", "compose.yaml", "")
	if err != nil || !strings.Contains(string(f.Content), "0.1.4") || f.SHA == "" {
		t.Fatalf("file: %+v %v", f, err)
	}
	head, err := c.BranchSHA(ctx, "CallMeTechie", "con10er-shop", "main")
	if err != nil || head == "" {
		t.Fatalf("head: %q %v", head, err)
	}
	if err := c.CreateBranch(ctx, "CallMeTechie", "con10er-shop", "c10/shop-0.2.0", head); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateBranch(ctx, "CallMeTechie", "con10er-shop", "c10/shop-0.2.0", head); err == nil {
		t.Fatal("branch created twice")
	}
	commit, err := c.PutFile(ctx, "CallMeTechie", "con10er-shop", "compose.yaml", "c10/shop-0.2.0", "Shop 0.2.0",
		[]byte("services:\n  shop:\n    image: shop:0.2.0\n"), f.SHA)
	if err != nil || commit == "" {
		t.Fatalf("put: %q %v", commit, err)
	}
	pr, err := c.CreatePull(ctx, "CallMeTechie", "con10er-shop", "Shop 0.2.0", "", "c10/shop-0.2.0", "main")
	if err != nil || pr.Number != 12 || !strings.HasSuffix(pr.HTMLURL, "/pull/12") || pr.ChangedFiles != 1 {
		t.Fatalf("pull: %+v %v", pr, err)
	}
	if c, _ := fake.File("CallMeTechie/con10er-shop", "main", "compose.yaml"); !strings.Contains(c, "0.1.4") {
		t.Fatal("main changed")
	}
	checks, err := c.Checks(ctx, "CallMeTechie", "con10er-shop", pr.Head.SHA)
	if err != nil || checks != "none" {
		t.Fatalf("checks: %q %v", checks, err)
	}
	fake.Checks = "pending"
	if checks, _ := c.Checks(ctx, "CallMeTechie", "con10er-shop", pr.Head.SHA); checks != "pending" {
		t.Fatalf("checks pending: %q", checks)
	}

	// Errors never contain the token, even when GitHub repeats it.
	fake.LeakToken = true
	_, err = c.Repo(ctx, "CallMeTechie", "nope")
	if err == nil || !github.IsNotFound(err) || strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("error: %v", err)
	}
	bad := &github.Client{BaseURL: fake.URL, Token: "wrong"}
	if _, err := bad.Repos(ctx); err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("bad token: %v", err)
	}
	if h := c.Host(); !strings.HasPrefix(h, "127.0.0.1:") {
		t.Fatalf("host: %q", h)
	}
	if h := (&github.Client{}).Host(); h != "api.github.com" {
		t.Fatalf("default host: %q", h)
	}
}

func TestNames(t *testing.T) {
	for _, ok := range []string{"c10/shop-image-0.2.0", "feature/x", "a"} {
		if !github.ValidBranch(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "a..b", "a b", "x.lock", "/x", "x/", "a~1", "a:b", "-x", "a@{1}"} {
		if github.ValidBranch(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
	if o, n, err := github.SplitRepo("https://github.com/CallMeTechie/con10er-shop.git"); err != nil || o != "CallMeTechie" || n != "con10er-shop" {
		t.Fatalf("split: %q %q %v", o, n, err)
	}
	for _, bad := range []string{"x", "a/b/c", "../x", "a/.."} {
		if _, _, err := github.SplitRepo(bad); err == nil {
			t.Errorf("repo %q accepted", bad)
		}
	}
	if p, err := github.CleanPath("/deploy/compose.yaml"); err != nil || p != "deploy/compose.yaml" {
		t.Fatalf("path: %q %v", p, err)
	}
	for _, bad := range []string{"", "../x", "a//b", "a/./b", "a\\b"} {
		if _, err := github.CleanPath(bad); err == nil {
			t.Errorf("path %q accepted", bad)
		}
	}
}
