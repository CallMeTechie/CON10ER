package auth

import (
	"context"
	"errors"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

// Server-wide second-factor policies (setting SettingMFAPolicy). They add
// to the per-role requireMfa flag.
const (
	// MFAPolicyOff leaves the decision to the roles.
	MFAPolicyOff = "off"
	// MFAPolicyLocal requires a second factor from accounts that sign in
	// with a local password (auth source "local").
	MFAPolicyLocal = "local"
	// MFAPolicyAll requires a second factor from every person account,
	// including those created through an identity provider.
	MFAPolicyAll = "all"
)

// SettingMFAPolicy is the settings key of the second-factor policy.
const SettingMFAPolicy = "auth.mfa_policy"

// mfaPolicyTTL bounds how long a cached policy is used, so that other
// server instances sharing a database pick up changes.
const mfaPolicyTTL = 30 * time.Second

// ValidMFAPolicy reports whether p is a known policy.
func ValidMFAPolicy(p string) bool {
	return p == MFAPolicyOff || p == MFAPolicyLocal || p == MFAPolicyAll
}

// MFAPolicy returns the server-wide second-factor policy.
func (s *Service) MFAPolicy(ctx context.Context) (string, error) {
	s.policyMu.Lock()
	if s.policy != "" && s.now().Before(s.policyUntil) {
		p := s.policy
		s.policyMu.Unlock()
		return p, nil
	}
	s.policyMu.Unlock()
	p, err := s.db.GetSetting(ctx, SettingMFAPolicy)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !ValidMFAPolicy(p)) {
		p, err = MFAPolicyOff, nil
	}
	if err != nil {
		return "", err
	}
	s.policyMu.Lock()
	s.policy, s.policyUntil = p, s.now().Add(mfaPolicyTTL)
	s.policyMu.Unlock()
	return p, nil
}

// SetMFAPolicy stores the server-wide second-factor policy.
func (s *Service) SetMFAPolicy(ctx context.Context, p string) error {
	if !ValidMFAPolicy(p) {
		return &PolicyError{Msg: "Unbekannte 2FA-Richtlinie"}
	}
	if err := s.db.SetSetting(ctx, SettingMFAPolicy, p); err != nil {
		return err
	}
	s.policyMu.Lock()
	s.policy, s.policyUntil = p, s.now().Add(mfaPolicyTTL)
	s.policyMu.Unlock()
	return nil
}

// PolicyRequiresMFA reports whether the server-wide policy demands a second
// factor from u.
func PolicyRequiresMFA(policy string, u store.User) bool {
	if u.Kind == store.UserKindService {
		return false
	}
	switch policy {
	case MFAPolicyAll:
		return true
	case MFAPolicyLocal:
		return u.AuthSource != store.AuthSourceExternal
	}
	return false
}
