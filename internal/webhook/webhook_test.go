package webhook

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestVerify(t *testing.T) {
	secret := []byte("s3cret")
	body := []byte(`{"ref":"refs/heads/main","after":"abc"}`)
	now := time.Now()

	h := http.Header{}
	h.Set("X-Hub-Signature-256", SignHub(secret, body))
	h.Set("X-GitHub-Delivery", "d1")
	h.Set("X-GitHub-Event", "push")
	ev, err := Verify(h, body, secret, now)
	if err != nil || ev.Sender != "github" || ev.Branch() != "main" || ev.After != "abc" || ev.Delivery != "d1" {
		t.Fatalf("github: %+v %v", ev, err)
	}
	if _, err := Verify(h, append(body, ' '), secret, now); !errors.Is(err, ErrSignature) {
		t.Fatalf("tampered body: %v", err)
	}

	h = http.Header{}
	h.Set("X-Gitea-Signature", SignHub(secret, body)[7:])
	if ev, err := Verify(h, body, secret, now); err != nil || ev.Sender != "gitea" {
		t.Fatalf("gitea: %+v %v", ev, err)
	}

	h = http.Header{}
	h.Set("X-Gitlab-Token", "s3cret")
	h.Set("X-Gitlab-Event", "Push Hook")
	if ev, err := Verify(h, body, secret, now); err != nil || ev.Sender != "gitlab" || ev.Kind != "push" {
		t.Fatalf("gitlab: %+v %v", ev, err)
	}
	h.Set("X-Gitlab-Token", "wrong")
	if _, err := Verify(h, body, secret, now); !errors.Is(err, ErrSignature) {
		t.Fatal("gitlab wrong token accepted")
	}

	ts, sig := SignGeneric(secret, body, now)
	h = http.Header{}
	h.Set("X-Con10er-Timestamp", ts)
	h.Set("X-Con10er-Signature", sig)
	if _, err := Verify(h, body, secret, now); err != nil {
		t.Fatalf("generic: %v", err)
	}
	if _, err := Verify(h, body, secret, now.Add(10*time.Minute)); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	if _, err := Verify(http.Header{}, body, secret, now); !errors.Is(err, ErrNoSignature) {
		t.Fatal("unsigned accepted")
	}
}

func TestReplayGuard(t *testing.T) {
	var g ReplayGuard
	now := time.Now()
	if g.Seen("a", now) || !g.Seen("a", now) || g.Seen("b", now) {
		t.Fatal("replay guard")
	}
	if g.Seen("a", now.Add(25*time.Hour)) {
		t.Fatal("expired id still blocked")
	}
}
