package auth

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/store"
)

// TokenPrefix starts every API token, so leaked tokens are easy to find.
const TokenPrefix = "c10t_"

// ErrInvalidToken is returned for unknown, expired or disabled tokens.
var ErrInvalidToken = errors.New("invalid API token")

// TokenRequest describes a new API token.
type TokenRequest struct {
	Name        string
	ExpiresAt   *time.Time
	Permissions []string
	CreatedBy   string
}

// CreateToken issues a token for owner. The raw token is returned once and
// only its hash is stored.
func (s *Service) CreateToken(ctx context.Context, owner store.User, r TokenRequest) (store.APIToken, string, error) {
	name := strings.TrimSpace(r.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsAny(name, "\x00\n\r\t") {
		return store.APIToken{}, "", &PolicyError{Msg: "Der Name des Tokens muss 1–64 Zeichen lang sein"}
	}
	now := s.now().UTC()
	if r.ExpiresAt != nil && !r.ExpiresAt.After(now) {
		return store.APIToken{}, "", &PolicyError{Msg: "Das Ablaufdatum muss in der Zukunft liegen"}
	}
	for _, p := range r.Permissions {
		if !KnownPermission(p) {
			return store.APIToken{}, "", &PolicyError{Msg: "Unbekannte Berechtigung: " + p}
		}
	}
	raw := TokenPrefix + randomToken(32)
	t := store.APIToken{
		ID: uuid.NewString(), UserID: owner.ID, Name: name, Prefix: raw[:len(TokenPrefix)+6], TokenHash: HashToken(raw),
		Permissions: sorted(append([]string(nil), r.Permissions...)), ExpiresAt: r.ExpiresAt, CreatedAt: now, CreatedBy: r.CreatedBy,
		OwnerName: owner.Username, OwnerKind: owner.Kind,
	}
	if t.ExpiresAt != nil {
		exp := t.ExpiresAt.UTC().Truncate(time.Second)
		t.ExpiresAt = &exp
	}
	if err := s.db.CreateAPIToken(ctx, t); err != nil {
		return store.APIToken{}, "", err
	}
	return t, raw, nil
}

// AuthenticateToken resolves a bearer token. The last use is recorded at
// most once a minute.
func (s *Service) AuthenticateToken(ctx context.Context, raw, ip string) (store.User, store.APIToken, error) {
	if !strings.HasPrefix(raw, TokenPrefix) {
		return store.User{}, store.APIToken{}, ErrInvalidToken
	}
	t, err := s.db.GetAPITokenByHash(ctx, HashToken(raw))
	if errors.Is(err, store.ErrNotFound) {
		return store.User{}, store.APIToken{}, ErrInvalidToken
	}
	if err != nil {
		return store.User{}, store.APIToken{}, err
	}
	now := s.now().UTC()
	if t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) {
		return store.User{}, store.APIToken{}, ErrInvalidToken
	}
	u, err := s.db.GetUser(ctx, t.UserID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && u.Disabled) {
		return store.User{}, store.APIToken{}, ErrInvalidToken
	}
	if err != nil {
		return store.User{}, store.APIToken{}, err
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) > time.Minute || t.LastUsedIP != ip {
		if err := s.db.TouchAPIToken(ctx, t.ID, now, ip); err == nil {
			t.LastUsedAt, t.LastUsedIP = &now, ip
		}
	}
	return u, t, nil
}

// CreateServiceAccount stores a service account. It has no password and can
// only authenticate with API tokens.
func (s *Service) CreateServiceAccount(ctx context.Context, name, displayName, role string) (store.User, error) {
	name = strings.TrimSpace(name)
	if !ValidUsername(name) {
		return store.User{}, ErrInvalidUsername
	}
	if ok, err := s.RoleExists(ctx, role); err != nil {
		return store.User{}, err
	} else if !ok {
		return store.User{}, &PolicyError{Msg: "Unbekannte Rolle " + role}
	}
	now := s.now().UTC()
	if strings.TrimSpace(displayName) == "" {
		displayName = name
	}
	u := store.User{ID: uuid.NewString(), Username: name, DisplayName: strings.TrimSpace(displayName), Role: role,
		Kind: store.UserKindService, CreatedAt: now, UpdatedAt: now}
	return u, s.db.CreateUser(ctx, u)
}
