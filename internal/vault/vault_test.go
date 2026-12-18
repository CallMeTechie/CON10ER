package vault

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/secrets"
	"github.com/callmetechie/con10er/internal/store"
)

type fakeStore struct {
	entries map[string]store.VaultEntry
	lines   []store.VaultUsage
}

func (f *fakeStore) GetVaultEntry(ctx context.Context, id string) (store.VaultEntry, error) {
	e, ok := f.entries[id]
	if !ok {
		return e, store.ErrNotFound
	}
	if t, scoped := store.TenantFrom(ctx); scoped && t != e.TenantID {
		return store.VaultEntry{}, store.ErrNotFound
	}
	return e, nil
}

func (f *fakeStore) AddVaultUsage(_ context.Context, u store.VaultUsage, _ time.Duration) error {
	f.lines = append(f.lines, u)
	return nil
}

const secretValue = "ghp_supersecretvalue"

func setup(t *testing.T, mod func(e *store.VaultEntry)) (*Service, *fakeStore) {
	t.Helper()
	box, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	e := store.VaultEntry{ID: "e1", TenantID: "t1", Name: "GitHub", Kind: store.VaultGit, AuthMode: "https", Username: "git",
		Targets: []string{"github.com", "api.github.com", "git.example.com:22"}, AIAccess: store.VaultAIWrite, WriteNeedsApproval: true,
		AIForBuiltin: true, AIForMCP: true}
	if mod != nil {
		mod(&e)
	}
	e.Secret = box.Seal([]byte(secretValue), e.AAD())
	fs := &fakeStore{entries: map[string]store.VaultEntry{e.ID: e}}
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	return &Service{Store: fs, Opener: box, Now: func() time.Time { return now }}, fs
}

func tenantCtx() context.Context { return store.WithTenant(context.Background(), "t1") }

func ai(kind string) Actor { return Actor{Kind: kind, Name: "KI-Assistent"} }

func TestUseAllowsReadForAssistant(t *testing.T) {
	s, fs := setup(t, nil)
	m, release, err := s.Use(tenantCtx(), "e1", Purpose{Actor: ai(ActorAssistant), Target: "https://api.github.com/repos/x", Action: "Repos lesen"})
	if err != nil {
		t.Fatal(err)
	}
	if string(m.Secret) != secretValue || m.Username != "git" || m.Kind != store.VaultGit {
		t.Fatalf("material = %+v", m)
	}
	release()
	if m.Secret != nil {
		t.Fatal("release must wipe the secret")
	}
	if len(fs.lines) != 1 || fs.lines[0].Outcome != store.VaultOutcomeOK || fs.lines[0].Mode != ModeRead ||
		fs.lines[0].Target != "api.github.com:443" || fs.lines[0].TenantID != "t1" {
		t.Fatalf("log = %+v", fs.lines)
	}
}

func TestUseBlocks(t *testing.T) {
	past := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		mod    func(*store.VaultEntry)
		p      Purpose
		reason string
	}{
		{"ai off", func(e *store.VaultEntry) { e.AIAccess = store.VaultAIOff }, Purpose{Actor: ai(ActorAssistant), Target: "github.com"}, "aus"},
		{"not for builtin", func(e *store.VaultEntry) { e.AIForBuiltin = false }, Purpose{Actor: ai(ActorAssistant), Target: "github.com"}, "eingebauten"},
		{"not for mcp", func(e *store.VaultEntry) { e.AIForMCP = false }, Purpose{Actor: ai(ActorMCP), Target: "github.com"}, "MCP"},
		{"write with read level", func(e *store.VaultEntry) { e.AIAccess = store.VaultAIRead }, Purpose{Actor: ai(ActorMCP), Target: "github.com", Write: true}, "nur Lesen"},
		{"write without approval", nil, Purpose{Actor: ai(ActorMCP), Target: "github.com", Write: true}, "Freigabe"},
		{"expired", func(e *store.VaultEntry) { e.ExpiresAt = &past }, Purpose{Actor: ai(ActorAssistant), Target: "github.com"}, "abgelaufen"},
		{"no target", nil, Purpose{Actor: ai(ActorAssistant)}, "kein Ziel"},
		{"foreign target", nil, Purpose{Actor: ai(ActorAssistant), Target: "evil.example.org"}, "kein erlaubtes Ziel"},
		{"wrong port", nil, Purpose{Actor: ai(ActorAssistant), Target: "git.example.com:2222"}, "kein erlaubtes Ziel"},
		{"lookalike host", nil, Purpose{Actor: ai(ActorAssistant), Target: "github.com.evil.org"}, "kein erlaubtes Ziel"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, fs := setup(t, c.mod)
			m, release, err := s.Use(tenantCtx(), "e1", c.p)
			if m != nil || release != nil || !IsBlocked(err) || !strings.Contains(err.Error(), c.reason) {
				t.Fatalf("Use = %v, %v; want blocked (%s)", m, err, c.reason)
			}
			if strings.Contains(err.Error(), secretValue) {
				t.Fatal("value in error")
			}
			if len(fs.lines) != 1 || fs.lines[0].Outcome != store.VaultOutcomeBlocked || !strings.Contains(fs.lines[0].Reason, c.reason) {
				t.Fatalf("log = %+v", fs.lines)
			}
		})
	}
}

func TestUseApprovedWrite(t *testing.T) {
	s, fs := setup(t, nil)
	_, release, err := s.Use(tenantCtx(), "e1", Purpose{Actor: ai(ActorMCP), Target: "ssh://git@git.example.com/x.git", Write: true, Approved: true})
	if err != nil {
		t.Fatal(err)
	}
	release()
	if fs.lines[0].Mode != ModeWrite || fs.lines[0].Outcome != store.VaultOutcomeOK {
		t.Fatalf("log = %+v", fs.lines)
	}
	// Without the approval rule a write needs no approval.
	s, _ = setup(t, func(e *store.VaultEntry) { e.WriteNeedsApproval = false })
	if _, release, err := s.Use(tenantCtx(), "e1", Purpose{Actor: ai(ActorMCP), Target: "github.com", Write: true}); err != nil {
		t.Fatal(err)
	} else {
		release()
	}
	_, _, err = s.Use(tenantCtx(), "e1", Purpose{Actor: ai(ActorMCP), Target: "github.com", Write: true})
	if err != nil {
		t.Fatal(err)
	}
	if !NeedsApproval(&BlockedError{Reason: reasonApproval}) || NeedsApproval(errors.New("x")) {
		t.Fatal("NeedsApproval")
	}
}

func TestUseTenantAndNotFound(t *testing.T) {
	s, fs := setup(t, nil)
	if _, _, err := s.Use(store.WithTenant(context.Background(), "other"), "e1", Purpose{Actor: ai(ActorAssistant), Target: "github.com"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign tenant: %v", err)
	}
	if _, _, err := s.Use(context.Background(), "e1", Purpose{Actor: ai(ActorMCP), Target: "github.com"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AI without tenant: %v", err)
	}
	if _, _, err := s.Use(tenantCtx(), "nope", Purpose{Actor: Actor{Kind: ActorStack}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if len(fs.lines) != 0 {
		t.Fatalf("log = %+v", fs.lines)
	}
}

func TestUseStacksIgnoreAIRules(t *testing.T) {
	past := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s, fs := setup(t, func(e *store.VaultEntry) {
		e.AIAccess, e.Targets, e.ExpiresAt = store.VaultAIOff, nil, &past
	})
	m, release, err := s.Use(context.Background(), "e1", Purpose{Actor: Actor{Kind: ActorStack, Name: "shop"}, Action: "Deploy"})
	if err != nil {
		t.Fatal(err)
	}
	if string(m.Secret) != secretValue {
		t.Fatal("secret")
	}
	release()
	if fs.lines[0].Outcome != store.VaultOutcomeOK || !strings.Contains(fs.lines[0].Reason, "abgelaufen") {
		t.Fatalf("log = %+v", fs.lines)
	}
}

func TestUseUndecryptable(t *testing.T) {
	s, fs := setup(t, nil)
	e := fs.entries["e1"]
	e.SealAAD = "something-else"
	fs.entries["e1"] = e
	_, _, err := s.Use(tenantCtx(), "e1", Purpose{Actor: Actor{Kind: ActorSystem}})
	if err == nil || IsBlocked(err) {
		t.Fatalf("err = %v", err)
	}
	if fs.lines[0].Outcome != store.VaultOutcomeFailed {
		t.Fatalf("log = %+v", fs.lines)
	}
}

func TestTargetAllowed(t *testing.T) {
	allowed := []string{"github.com", "git.example.com:22", "*.storage.example", "[2001:db8::1]:443"}
	for target, want := range map[string]bool{
		"github.com":                    true,
		"GitHub.com.":                   true,
		"github.com:443":                true,
		"https://github.com/a/b":        true,
		"api.github.com":                false,
		"git.example.com":               false,
		"git.example.com:22":            true,
		"ssh://git@git.example.com/r":   true,
		"git@git.example.com:org/r.git": true,
		"https://git.example.com/r":     false,
		"a.storage.example":             true,
		"storage.example":               false,
		"[2001:db8::1]:443":             true,
		"https://[2001:db8::1]/x":       true,
		"":                              false,
		"github.com.evil.example":       false,
	} {
		if got := TargetAllowed(allowed, target); got != want {
			t.Errorf("TargetAllowed(%q) = %v, want %v", target, got, want)
		}
	}
}

func TestNormalizeTarget(t *testing.T) {
	for in, want := range map[string]string{
		"GitHub.com":        "github.com",
		" api.github.com ":  "api.github.com",
		"ssl0.ovh.net:465":  "ssl0.ovh.net:465",
		"*.storage.example": "*.storage.example",
		"10.0.0.1:5432":     "10.0.0.1:5432",
	} {
		got, err := NormalizeTarget(in)
		if err != nil || got != want {
			t.Errorf("NormalizeTarget(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "https://github.com", "github.com/path", "user@host", "a b", "host:abc", "host:70000", "*", "-bad.com", "a.*.com"} {
		if got, err := NormalizeTarget(in); err == nil {
			t.Errorf("NormalizeTarget(%q) = %q, want error", in, got)
		}
	}
}

// lineFake can update lines (like the real store).
type lineFake struct{ *fakeStore }

func (f lineFake) InsertVaultUsage(_ context.Context, u store.VaultUsage) (int64, error) {
	f.lines = append(f.lines, u)
	return int64(len(f.lines)), nil
}

func (f lineFake) FinishVaultUsage(_ context.Context, id int64, action, outcome, reason string) error {
	l := &f.lines[id-1]
	l.Action, l.Outcome = action, outcome
	if reason != "" {
		l.Reason = reason
	}
	return nil
}

func TestFinishAndBlock(t *testing.T) {
	s, fs := setup(t, nil)
	s.Store = lineFake{fs}
	ctx := tenantCtx()
	m, release, err := s.Use(ctx, "e1", Purpose{Actor: ai(ActorAssistant), Target: "https://api.github.com", Action: "Pull Request anlegen",
		Write: true, Approved: true, Note: "im Chat freigegeben von Marc"})
	if err != nil || m.UsageID != 1 || m.EntryName != "GitHub" {
		t.Fatalf("use: %+v %v", m, err)
	}
	release()
	s.Finish(ctx, m, "Pull Request #12 in shop angelegt", nil, "")
	if l := fs.lines[0]; l.Action != "Pull Request #12 in shop angelegt" || l.Outcome != store.VaultOutcomeOK || l.Reason != "im Chat freigegeben von Marc" {
		t.Fatalf("finished: %+v", l)
	}
	m, release, _ = s.Use(ctx, "e1", Purpose{Actor: ai(ActorMCP), Target: "api.github.com", Action: "Datei lesen"})
	release()
	s.Finish(ctx, m, "", errors.New("GitHub antwortet mit HTTP 404"), "")
	if l := fs.lines[1]; l.Outcome != store.VaultOutcomeFailed || !strings.Contains(l.Reason, "404") {
		t.Fatalf("failed: %+v", l)
	}
	err = s.Block(ctx, "e1", Purpose{Actor: ai(ActorMCP), Target: "api.github.com", Action: "Direkt auf main schreiben", Write: true},
		"nur über Pull Request erlaubt")
	if !IsBlocked(err) || fs.lines[2].Outcome != store.VaultOutcomeBlocked || fs.lines[2].Mode != ModeWrite || fs.lines[2].Target != "api.github.com" {
		t.Fatalf("block: %v %+v", err, fs.lines[2])
	}
	if err := s.Block(ctx, "nope", Purpose{}, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("block unknown: %v", err)
	}
}
