// Package vault lets server code use a credential of the Tresor without
// ever handing its value to a person, the assistant or an MCP client.
//
// Use checks who wants the value for what (tenant, AI access level, write
// rules, allowed targets, expiry), writes the usage log line (ok, blocked
// or failed) and returns the decrypted material together with a release
// function that wipes it. The value never appears in errors, logs or the
// usage log.
package vault

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

// Actor kinds.
const (
	ActorUser      = "user"
	ActorAssistant = "assistant" // the built-in assistant
	ActorMCP       = "mcp"       // an MCP client
	ActorStack     = "stack"     // a stack (deploy, Git source)
	ActorSystem    = "system"    // CON10ER itself (image pulls, checks)
)

// Usage modes.
const (
	ModeRead   = "read"
	ModeWrite  = "write"
	ModeManage = "manage"
)

// Actor is who uses an entry.
type Actor struct {
	Kind   string
	Name   string // e.g. user name, "KI-Assistent", MCP client, stack name
	Detail string // e.g. "Chat · Marc Backes", "Dienstkonto", "Git-Abruf"
}

// Resource is what a use belongs to (stack, pull request, chat …).
type Resource struct {
	Type string
	ID   string
	Name string
}

// Purpose describes one use of an entry.
type Purpose struct {
	Actor Actor
	// Target is the host, host:port or URL the value will be sent to.
	// Required for the assistant and MCP; not checked for stacks (the
	// value leaves CON10ER's control inside a container).
	Target string
	// Action says what the value is used for (shown in the usage log).
	Action string
	// Write marks a changing action (e.g. push, create pull request).
	Write bool
	// Approved is set when a person approved this write action.
	Approved bool
	Resource Resource
	// Note is shown with a successful line (e.g. who approved the write).
	Note string
	// Dedupe leaves out a successful log line when the same actor did the
	// same within this time (polling).
	Dedupe time.Duration
}

// Material is the decrypted credential. Secret is the token, password or
// private key; the other fields are the public parts.
type Material struct {
	Kind       string
	AuthMode   string
	Username   string
	Secret     []byte
	PublicKey  string
	KnownHosts string
	Host       string
	// EntryName is the name of the entry (for results and logs).
	EntryName string
	// UsageID is the usage line of this use when the store can update it
	// later (Finish); 0 otherwise.
	UsageID int64
}

// Opener decrypts sealed values (secrets.Box).
type Opener interface {
	Open(sealed []byte, aad string) ([]byte, error)
}

// Store is the part of the store Use needs.
type Store interface {
	GetVaultEntry(ctx context.Context, id string) (store.VaultEntry, error)
	AddVaultUsage(ctx context.Context, u store.VaultUsage, dedupe time.Duration) error
}

// lineStore is implemented by stores that can update a usage line once the
// action is done (the line then says what happened, e.g. which pull request).
type lineStore interface {
	InsertVaultUsage(ctx context.Context, u store.VaultUsage) (int64, error)
	FinishVaultUsage(ctx context.Context, id int64, action, outcome, reason string) error
}

// Service uses vault entries.
type Service struct {
	Store  Store
	Opener Opener
	Now    func() time.Time
}

// ErrNotFound means the entry does not exist in the tenant of the context.
var ErrNotFound = errors.New("Tresor-Eintrag nicht gefunden")

// BlockedError is returned when a rule forbids the use. Reason is a short
// German sentence for people (no value in it).
type BlockedError struct{ Reason string }

func (e *BlockedError) Error() string { return "Tresor: blockiert – " + e.Reason }

// IsBlocked reports whether err is a BlockedError.
func IsBlocked(err error) bool {
	var b *BlockedError
	return errors.As(err, &b)
}

// ErrApprovalRequired is the reason of writes that wait for a person.
const reasonApproval = "Schreibaktionen brauchen eine Freigabe"

// NeedsApproval reports whether err blocked a write that a person may approve.
func NeedsApproval(err error) bool {
	var b *BlockedError
	return errors.As(err, &b) && b.Reason == reasonApproval
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func isAI(kind string) bool { return kind == ActorAssistant || kind == ActorMCP }

// Use checks whether p may use the entry, logs the use and returns the
// material. The caller must call release once done (it wipes the secret).
// A rule violation returns a *BlockedError (and logs "blocked"); a value
// that cannot be decrypted logs "failed".
func (s *Service) Use(ctx context.Context, entryID string, p Purpose) (*Material, func(), error) {
	if isAI(p.Actor.Kind) {
		if _, ok := store.TenantFrom(ctx); !ok {
			// The assistant and MCP always act inside a tenant.
			return nil, nil, ErrNotFound
		}
	}
	e, err := s.Store.GetVaultEntry(ctx, entryID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	now := s.now()
	mode := ModeRead
	if p.Write {
		mode = ModeWrite
	}
	line := store.VaultUsage{TenantID: e.TenantID, EntryID: e.ID, At: now, ActorKind: p.Actor.Kind, ActorName: p.Actor.Name,
		ActorDetail: p.Actor.Detail, Action: p.Action, Mode: mode, Target: displayTarget(p.Target), ResourceType: p.Resource.Type,
		ResourceID: p.Resource.ID, ResourceName: p.Resource.Name}
	if reason := Check(e, p, now); reason != "" {
		line.Outcome, line.Reason = store.VaultOutcomeBlocked, reason
		if lerr := s.Store.AddVaultUsage(ctx, line, 0); lerr != nil {
			return nil, nil, lerr
		}
		return nil, nil, &BlockedError{Reason: reason}
	}
	if s.Opener == nil {
		return nil, nil, errors.New("vault: secret key not configured")
	}
	plain, err := s.Opener.Open(e.Secret, e.AAD())
	if err != nil {
		line.Outcome, line.Reason = store.VaultOutcomeFailed, "Wert lässt sich nicht entschlüsseln (falscher CON10ER_SECRET_KEY?)"
		_ = s.Store.AddVaultUsage(ctx, line, 0)
		return nil, nil, fmt.Errorf("Tresor-Eintrag %q lässt sich nicht entschlüsseln (falscher CON10ER_SECRET_KEY?)", e.Name)
	}
	if e.ExpiresAt != nil && now.After(*e.ExpiresAt) {
		line.Reason = "abgelaufen am " + e.ExpiresAt.Format("02.01.2006")
	}
	line.Outcome = store.VaultOutcomeOK
	if p.Note != "" && line.Reason == "" {
		line.Reason = p.Note
	}
	var usageID int64
	if ls, ok := s.Store.(lineStore); ok && p.Dedupe == 0 {
		usageID, err = ls.InsertVaultUsage(ctx, line)
	} else {
		err = s.Store.AddVaultUsage(ctx, line, p.Dedupe)
	}
	if err != nil {
		clear(plain)
		return nil, nil, err
	}
	m := &Material{Kind: e.Kind, AuthMode: e.AuthMode, Username: e.Username, Secret: plain, PublicKey: e.PublicKey,
		KnownHosts: e.KnownHosts, Host: e.Host, EntryName: e.Name, UsageID: usageID}
	return m, func() { clear(m.Secret); m.Secret = nil }, nil
}

// Finish records how the use of m ended: action is what was done (e.g.
// "Pull Request #12 in shop angelegt"); a non-nil failure marks the line
// failed with its message (never containing the value: callers pass
// scrubbed errors). note replaces the note of a successful line when set.
func (s *Service) Finish(ctx context.Context, m *Material, action string, failure error, note string) {
	ls, ok := s.Store.(lineStore)
	if !ok || m == nil || m.UsageID == 0 {
		return
	}
	outcome, reason := store.VaultOutcomeOK, note
	if failure != nil {
		outcome, reason = store.VaultOutcomeFailed, truncate(failure.Error(), 300)
	}
	_ = ls.FinishVaultUsage(ctx, m.UsageID, action, outcome, reason)
}

// Block writes a "blocked" line for a use a caller refuses by its own rule
// (e.g. writing to the default branch of a repository) and returns the
// BlockedError to hand on.
func (s *Service) Block(ctx context.Context, entryID string, p Purpose, reason string) error {
	e, err := s.Store.GetVaultEntry(ctx, entryID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	mode := ModeRead
	if p.Write {
		mode = ModeWrite
	}
	line := store.VaultUsage{TenantID: e.TenantID, EntryID: e.ID, At: s.now(), ActorKind: p.Actor.Kind, ActorName: p.Actor.Name,
		ActorDetail: p.Actor.Detail, Action: p.Action, Mode: mode, Target: displayTarget(p.Target), Outcome: store.VaultOutcomeBlocked,
		Reason: reason, ResourceType: p.Resource.Type, ResourceID: p.Resource.ID, ResourceName: p.Resource.Name}
	if err := s.Store.AddVaultUsage(ctx, line, 0); err != nil {
		return err
	}
	return &BlockedError{Reason: reason}
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Check returns why p may not use e at now ("" = allowed). Rules:
//   - the assistant and MCP need KI-Nutzung read or write, must be allowed
//     for their channel (built-in / MCP), may write only with level write
//     and, when writes need approval, only an approved write; they need a
//     target that is in the allowed targets, and the entry must not be
//     expired;
//   - stacks, CON10ER itself and people are not limited by these rules
//     (an expired entry is used, the log notes it).
func Check(e store.VaultEntry, p Purpose, now time.Time) string {
	if !isAI(p.Actor.Kind) {
		return ""
	}
	switch {
	case e.AIAccess != store.VaultAIRead && e.AIAccess != store.VaultAIWrite:
		return "KI-Nutzung ist für diesen Eintrag aus"
	case p.Actor.Kind == ActorAssistant && !e.AIForBuiltin:
		return "nicht für den eingebauten Assistenten freigegeben"
	case p.Actor.Kind == ActorMCP && !e.AIForMCP:
		return "nicht für MCP-Verbindungen freigegeben"
	case p.Write && e.AIAccess != store.VaultAIWrite:
		return "nur Lesen erlaubt"
	case p.Write && e.WriteNeedsApproval && !p.Approved:
		return reasonApproval
	case e.ExpiresAt != nil && now.After(*e.ExpiresAt):
		return "abgelaufen am " + e.ExpiresAt.Format("02.01.2006")
	}
	if strings.TrimSpace(p.Target) == "" {
		return "kein Ziel angegeben"
	}
	if !TargetAllowed(e.Targets, p.Target) {
		return displayTarget(p.Target) + " ist kein erlaubtes Ziel"
	}
	return ""
}

// defaultPorts are the ports of URL schemes without an explicit port.
var defaultPorts = map[string]int{"https": 443, "http": 80, "ssh": 22, "git": 9418, "smtps": 465, "smtp": 25, "ftp": 21, "sftp": 22}

// splitTarget returns host (lower case, without trailing dot) and port (0
// = none) of a target: host, host:port, [v6]:port or a URL.
func splitTarget(t string) (string, int) {
	t = strings.TrimSpace(t)
	if t == "" {
		return "", 0
	}
	if strings.Contains(t, "://") {
		u, err := url.Parse(t)
		if err != nil || u.Hostname() == "" {
			return "", 0
		}
		port := defaultPorts[strings.ToLower(u.Scheme)]
		if ps := u.Port(); ps != "" {
			port, _ = strconv.Atoi(ps)
		}
		return normHost(u.Hostname()), port
	}
	// scp-like Git address: user@host:path
	if at := strings.LastIndex(t, "@"); at >= 0 {
		t = t[at+1:]
		if h, _, ok := strings.Cut(t, ":"); ok && !strings.HasPrefix(t, "[") {
			if _, err := strconv.Atoi(strings.SplitN(t[len(h)+1:], "/", 2)[0]); err != nil {
				return normHost(h), 22
			}
		}
	}
	t, _, _ = strings.Cut(t, "/")
	if h, ps, err := net.SplitHostPort(t); err == nil {
		p, err := strconv.Atoi(ps)
		if err != nil || p <= 0 || p > 65535 {
			return "", 0
		}
		return normHost(h), p
	}
	return normHost(strings.Trim(t, "[]")), 0
}

func normHost(h string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".") }

func displayTarget(t string) string {
	h, p := splitTarget(t)
	if h == "" {
		return strings.TrimSpace(t)
	}
	if p == 0 {
		return h
	}
	return net.JoinHostPort(h, strconv.Itoa(p))
}

// TargetAllowed reports whether target matches one of the allowed targets.
// An allowed host without port matches every port; with port only that
// port. "*.example.com" matches every subdomain (not example.com itself).
func TargetAllowed(allowed []string, target string) bool {
	th, tp := splitTarget(target)
	if th == "" {
		return false
	}
	return slices.ContainsFunc(allowed, func(a string) bool {
		ah, ap := splitTarget(a)
		if ah == "" || (ap != 0 && ap != tp) {
			return false
		}
		if rest, ok := strings.CutPrefix(ah, "*."); ok {
			return strings.HasSuffix(th, "."+rest)
		}
		return ah == th
	})
}

// TargetError explains (in German, for people) why a target is invalid.
type TargetError struct{ Target, Problem string }

func (e *TargetError) Error() string { return fmt.Sprintf("Ziel %q: %s", e.Target, e.Problem) }

// NormalizeTarget checks and normalizes an allowed target as entered by a
// person: host, host:port or *.domain (no URL, no path).
func NormalizeTarget(t string) (string, error) {
	t = strings.TrimSpace(t)
	if t == "" || len(t) > 255 || strings.ContainsAny(t, " /\\@\t\r\n") || strings.Contains(t, "://") {
		return "", &TargetError{t, "Host oder Host:Port, z. B. api.github.com oder git.example.com:22"}
	}
	h, p := splitTarget(t)
	wild := strings.HasPrefix(h, "*.")
	name := strings.TrimPrefix(h, "*.")
	if name == "" || strings.Contains(name, "*") || !validHost(name) {
		return "", &TargetError{t, "ungültiger Hostname"}
	}
	if wild {
		name = "*." + name
	}
	if p == 0 {
		if strings.Contains(strings.Trim(t, "[]"), ":") && net.ParseIP(strings.Trim(t, "[]")) == nil {
			return "", &TargetError{t, "ungültiger Port"}
		}
		return name, nil
	}
	return net.JoinHostPort(name, strconv.Itoa(p)), nil
}

func validHost(h string) bool {
	if net.ParseIP(h) != nil {
		return true
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
				return false
			}
		}
	}
	return true
}
