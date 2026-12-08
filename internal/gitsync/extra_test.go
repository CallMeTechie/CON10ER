package gitsync

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

func TestHead(t *testing.T) {
	url, commit := newRepo(t)
	c1 := commit("services: {}\n")
	ctx := context.Background()
	for _, ref := range []string{"", "main"} {
		if h, err := Head(ctx, Source{URL: url, Ref: ref}); err != nil || h != c1 {
			t.Fatalf("head %q: %s %v", ref, h, err)
		}
	}
	repo, err := git.PlainOpen(strings.TrimPrefix(url, "file://"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateTag("v1", plumbing.NewHash(c1), nil); err != nil {
		t.Fatal(err)
	}
	c2 := commit("services: {a: {image: x}}\n")
	if h, _ := Head(ctx, Source{URL: url, Ref: "v1"}); h != c1 {
		t.Fatalf("tag: %s", h)
	}
	if h, _ := Head(ctx, Source{URL: url, Ref: "main"}); h != c2 {
		t.Fatalf("after commit: %s", h)
	}
	if _, err := Head(ctx, Source{URL: url, Ref: "nope"}); err == nil {
		t.Fatal("unknown ref accepted")
	}
}

func TestCheckHost(t *testing.T) {
	ctx := context.Background()
	for _, h := range []string{"127.0.0.1", "10.1.2.3", "192.168.0.1", "169.254.169.254", "::1", "fd00::1", "100.64.1.1", "localhost", "0.0.0.0", "[::1]"} {
		if err := CheckHost(ctx, h, false); !errors.Is(err, ErrPrivateHost) {
			t.Errorf("%s accepted: %v", h, err)
		}
		if err := CheckHost(ctx, h, true); err != nil {
			t.Errorf("%s with allowPrivate: %v", h, err)
		}
	}
	if err := CheckHost(ctx, "8.8.8.8", false); err != nil {
		t.Errorf("public: %v", err)
	}
	for raw, want := range map[string]string{"git@github.com:a/b.git": "github.com", "https://u:p@example.com:8443/x": "example.com",
		"ssh://git@[::1]:22/x": "::1", "file:///tmp/x": ""} {
		if h, err := HostOf(raw); err != nil || h != want {
			t.Errorf("HostOf(%s) = %q %v", raw, h, err)
		}
	}
	if err := CheckURL(ctx, "https://127.0.0.1/x.git", false, false); !errors.Is(err, ErrPrivateHost) {
		t.Errorf("CheckURL: %v", err)
	}
}

func TestKeys(t *testing.T) {
	priv, pub, fp, err := GenerateKey("con10er")
	if err != nil {
		t.Fatal(err)
	}
	pub2, fp2, err := PublicKey(priv)
	if err != nil || fp2 != fp || !strings.HasPrefix(pub, pub2) || !strings.HasPrefix(fp, "SHA256:") {
		t.Fatalf("roundtrip: %s %s %v", pub2, fp2, err)
	}
	if _, _, err := PublicKey("garbage"); err == nil {
		t.Fatal("garbage accepted")
	}
	keys, err := ParseHostKeys("# comment\n" + pub + "\ngithub.com " + pub2 + "\n")
	if err != nil || len(keys) != 2 {
		t.Fatalf("host keys: %d %v", len(keys), err)
	}
	if _, err := ParseHostKeys("nonsense"); err == nil {
		t.Fatal("bad host key accepted")
	}
	if _, err := auth(&Credential{Kind: "ssh", Secret: priv, KnownHostKey: pub}); err != nil {
		t.Fatal(err)
	}
}
