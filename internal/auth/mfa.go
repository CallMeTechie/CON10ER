package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/callmetechie/con10er/internal/store"
)

// Second-factor methods.
const (
	MethodTOTP     = "totp"
	MethodRecovery = "recovery"
	MethodWebAuthn = "webauthn"
)

// Timing and limits of the second-factor flows.
const (
	// PendingLoginTTL is how long a password-verified login waits for the second factor.
	PendingLoginTTL = 5 * time.Minute
	// CeremonyTTL bounds WebAuthn ceremonies.
	CeremonyTTL = 5 * time.Minute
	// RecoveryCodeCount is the number of recovery codes generated at once.
	RecoveryCodeCount       = 10
	maxSecondFactorAttempts = 5
	totpIssuer              = "CON10ER"
)

// Challenge kinds.
const (
	challengeLogin    = "login"
	challengePasskey  = "passkey"
	challengeRegister = "webauthn.register"
	challengeStepUp   = "webauthn.stepup"
	challengeMFALogin = "webauthn.login"
)

// Errors of the second-factor flows.
var (
	ErrInvalidSecondFactor = errors.New("invalid second factor")
	ErrNoSecondFactor      = errors.New("no second factor set up")
	ErrChallengeMissing    = errors.New("sign-in step expired or unknown")
	ErrTOTPEnabled         = errors.New("TOTP is already enabled")
	ErrTOTPNotPending      = errors.New("no TOTP enrollment in progress")
	ErrSecretsUnavailable  = errors.New("no secret key configured")
)

// LoginResult is the outcome of a password check. Either SessionToken is
// set, or PendingToken and Methods: then a second factor must follow.
type LoginResult struct {
	User         store.User
	SessionToken string
	PendingToken string
	Methods      []string
}

// MFAStatus summarises the second factors of a user.
type MFAStatus struct {
	TOTP              bool
	WebAuthn          int
	RecoveryRemaining int
}

// Enabled reports whether any second factor is set up.
func (m MFAStatus) Enabled() bool { return m.TOTP || m.WebAuthn > 0 }

// Methods lists the usable second-factor methods.
func (m MFAStatus) Methods() []string {
	out := []string{}
	if m.TOTP {
		out = append(out, MethodTOTP)
	}
	if m.WebAuthn > 0 {
		out = append(out, MethodWebAuthn)
	}
	if m.Enabled() && m.RecoveryRemaining > 0 {
		out = append(out, MethodRecovery)
	}
	return out
}

// SecondFactor is what a user presents as second factor.
type SecondFactor struct {
	Method string
	// Code is the TOTP or recovery code.
	Code string
	// Assertion is the JSON of a WebAuthn assertion (PublicKeyCredential).
	Assertion []byte
}

// HasSecondFactor reports whether the user has set up a second factor.
func (s *Service) HasSecondFactor(ctx context.Context, u store.User) (bool, error) {
	t, n, err := s.db.SecondFactors(ctx, u.ID)
	return t || n > 0, err
}

// MFAStatus returns the second factors of a user.
func (s *Service) MFAStatus(ctx context.Context, u store.User) (MFAStatus, error) {
	t, n, err := s.db.SecondFactors(ctx, u.ID)
	if err != nil {
		return MFAStatus{}, err
	}
	rc, err := s.db.CountRecoveryCodes(ctx, u.ID)
	return MFAStatus{TOTP: t, WebAuthn: n, RecoveryRemaining: rc}, err
}

// BeginTOTP creates a new TOTP secret for the user. It becomes active once
// ConfirmTOTP accepts a code. The provisioning URI can be shown as QR code.
func (s *Service) BeginTOTP(ctx context.Context, u store.User) (secret, uri string, err error) {
	if s.box == nil {
		return "", "", ErrSecretsUnavailable
	}
	cur, err := s.db.GetTOTP(ctx, u.ID)
	if err != nil {
		return "", "", err
	}
	if cur.EnabledAt != nil {
		return "", "", ErrTOTPEnabled
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: totpIssuer, AccountName: u.Username, SecretSize: 20})
	if err != nil {
		return "", "", err
	}
	sealed := s.box.Seal([]byte(key.Secret()), "totp:"+u.ID)
	cur.Secret = base64.StdEncoding.EncodeToString(sealed)
	if err := s.db.SetTOTP(ctx, u.ID, cur); err != nil {
		return "", "", err
	}
	return key.Secret(), key.URL(), nil
}

// ConfirmTOTP activates a pending TOTP secret. When the user has no unused
// recovery codes yet, new ones are returned (they are shown only once).
func (s *Service) ConfirmTOTP(ctx context.Context, u store.User, code string) ([]string, error) {
	cur, err := s.db.GetTOTP(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	if cur.EnabledAt != nil {
		return nil, ErrTOTPEnabled
	}
	if cur.Secret == "" {
		return nil, ErrTOTPNotPending
	}
	secret, err := s.openTOTP(u.ID, cur.Secret)
	if err != nil {
		return nil, err
	}
	step, ok := s.matchTOTP(secret, code)
	if !ok {
		return nil, ErrInvalidSecondFactor
	}
	now := s.now().UTC()
	cur.EnabledAt, cur.LastStep = &now, step
	if err := s.db.SetTOTP(ctx, u.ID, cur); err != nil {
		return nil, err
	}
	return s.ensureRecoveryCodes(ctx, u)
}

// DisableTOTP turns TOTP off after checking the password or a current code.
func (s *Service) DisableTOTP(ctx context.Context, u store.User, password, code string) error {
	cur, err := s.db.GetTOTP(ctx, u.ID)
	if err != nil {
		return err
	}
	if cur.Secret == "" {
		return ErrNoSecondFactor
	}
	if !s.allowUser(u.ID) {
		return ErrRateLimited
	}
	switch {
	case password != "":
		ok, err := s.verify(ctx, password, u.PasswordHash)
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalidCredentials
		}
	case code != "" && cur.EnabledAt != nil:
		if err := s.verifyTOTP(ctx, u, code); err != nil {
			return err
		}
	default:
		return ErrInvalidSecondFactor
	}
	if err := s.db.SetTOTP(ctx, u.ID, store.TOTP{LastStep: cur.LastStep}); err != nil {
		return err
	}
	return s.dropRecoveryIfUnused(ctx, u)
}

func (s *Service) openTOTP(userID, stored string) (string, error) {
	if s.box == nil {
		return "", ErrSecretsUnavailable
	}
	raw, err := base64.StdEncoding.DecodeString(stored)
	if err != nil {
		return "", err
	}
	secret, err := s.box.Open(raw, "totp:"+userID)
	if err != nil {
		return "", fmt.Errorf("decrypt TOTP secret: %w", err)
	}
	return string(secret), nil
}

var totpOpts = totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}

// matchTOTP checks code against the time steps around now (±30 s) and
// returns the matching step.
func (s *Service) matchTOTP(secret, code string) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return 0, false
	}
	now := s.now()
	for _, d := range []int64{0, -1, 1} {
		t := now.Add(time.Duration(d) * 30 * time.Second)
		want, err := totp.GenerateCodeCustom(secret, t, totpOpts)
		if err == nil && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return t.Unix() / 30, true
		}
	}
	return 0, false
}

// verifyTOTP checks a code of an enabled TOTP and blocks its reuse.
func (s *Service) verifyTOTP(ctx context.Context, u store.User, code string) error {
	cur, err := s.db.GetTOTP(ctx, u.ID)
	if err != nil {
		return err
	}
	if cur.EnabledAt == nil {
		return ErrInvalidSecondFactor
	}
	secret, err := s.openTOTP(u.ID, cur.Secret)
	if err != nil {
		return err
	}
	step, ok := s.matchTOTP(secret, code)
	if !ok {
		return ErrInvalidSecondFactor
	}
	if err := s.db.AdvanceTOTPStep(ctx, u.ID, step); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return ErrInvalidSecondFactor // code was already used
		}
		return err
	}
	return nil
}

// RegenerateRecoveryCodes replaces all recovery codes of a user.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, u store.User) ([]string, error) {
	has, err := s.HasSecondFactor(ctx, u)
	if err != nil {
		return nil, err
	}
	if !has {
		return nil, ErrNoSecondFactor
	}
	return s.newRecoveryCodes(ctx, u)
}

func (s *Service) ensureRecoveryCodes(ctx context.Context, u store.User) ([]string, error) {
	n, err := s.db.CountRecoveryCodes(ctx, u.ID)
	if err != nil || n > 0 {
		return nil, err
	}
	return s.newRecoveryCodes(ctx, u)
}

// Recovery codes use an alphabet without look-alike characters.
var codeEnc = base32.NewEncoding("abcdefghijkmnpqrstuvwxyz23456789").WithPadding(base32.NoPadding)

func (s *Service) newRecoveryCodes(ctx context.Context, u store.User) ([]string, error) {
	codes := make([]string, RecoveryCodeCount)
	hashes := make([]string, RecoveryCodeCount)
	for i := range codes {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		c := codeEnc.EncodeToString(b)[:10]
		codes[i] = c[:5] + "-" + c[5:]
		hashes[i] = recoveryHash(u.ID, c)
	}
	return codes, s.db.ReplaceRecoveryCodes(ctx, u.ID, hashes)
}

func recoveryHash(userID, code string) string {
	sum := sha256.Sum256([]byte("con10er-recovery:" + userID + ":" + code))
	return hex.EncodeToString(sum[:])
}

func normaliseRecovery(code string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToLower(strings.TrimSpace(code)))
}

func (s *Service) useRecoveryCode(ctx context.Context, u store.User, code string) error {
	c := normaliseRecovery(code)
	if len(c) != 10 {
		return ErrInvalidSecondFactor
	}
	if err := s.db.UseRecoveryCode(ctx, u.ID, recoveryHash(u.ID, c), s.now().UTC()); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrInvalidSecondFactor
		}
		return err
	}
	return nil
}

// dropRecoveryIfUnused removes recovery codes once no second factor is left.
func (s *Service) dropRecoveryIfUnused(ctx context.Context, u store.User) error {
	has, err := s.HasSecondFactor(ctx, u)
	if err != nil || has {
		return err
	}
	return s.db.ReplaceRecoveryCodes(ctx, u.ID, nil)
}

// ResetMFA removes all second factors of a user (administrators, lost device).
func (s *Service) ResetMFA(ctx context.Context, u store.User) error {
	return s.db.ResetMFA(ctx, u.ID)
}

// verifySecondFactor checks f for u. ceremony is the stored WebAuthn session
// data for assertions.
func (s *Service) verifySecondFactor(ctx context.Context, u store.User, f SecondFactor, rp RelyingParty, ceremony string) error {
	st, err := s.MFAStatus(ctx, u)
	if err != nil {
		return err
	}
	if !st.Enabled() {
		return ErrNoSecondFactor
	}
	switch f.Method {
	case MethodTOTP:
		if !st.TOTP {
			return ErrInvalidSecondFactor
		}
		return s.verifyTOTP(ctx, u, f.Code)
	case MethodRecovery:
		return s.useRecoveryCode(ctx, u, f.Code)
	case MethodWebAuthn:
		if st.WebAuthn == 0 || ceremony == "" {
			return ErrInvalidSecondFactor
		}
		return s.finishAssertion(ctx, u, rp, ceremony, f.Assertion)
	}
	return ErrInvalidSecondFactor
}

// startPending stores a password-verified login that waits for a second factor.
func (s *Service) startPending(ctx context.Context, u store.User) (string, error) {
	raw := randomToken(32)
	err := s.db.PutChallenge(ctx, store.Challenge{ID: HashToken(raw), Kind: challengeLogin, UserID: u.ID,
		ExpiresAt: s.now().UTC().Add(PendingLoginTTL)})
	return raw, err
}

// pendingLogin resolves the pending login of raw and its user.
func (s *Service) pendingLogin(ctx context.Context, raw string) (store.Challenge, store.User, error) {
	if raw == "" {
		return store.Challenge{}, store.User{}, ErrChallengeMissing
	}
	c, err := s.db.GetChallenge(ctx, HashToken(raw), challengeLogin, s.now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		return c, store.User{}, ErrChallengeMissing
	}
	if err != nil {
		return c, store.User{}, err
	}
	u, err := s.db.GetUser(ctx, c.UserID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && u.Disabled) {
		_ = s.db.DeleteChallenge(ctx, c.ID)
		return c, store.User{}, ErrChallengeMissing
	}
	return c, u, err
}

// PendingMethods returns the second-factor methods of a pending login.
func (s *Service) PendingMethods(ctx context.Context, raw string) ([]string, error) {
	_, u, err := s.pendingLogin(ctx, raw)
	if err != nil {
		return nil, err
	}
	st, err := s.MFAStatus(ctx, u)
	return st.Methods(), err
}

// CompleteLogin finishes a pending login with a second factor and starts a
// session. Wrong factors count towards the account lockout; after too many
// the pending login is discarded.
func (s *Service) CompleteLogin(ctx context.Context, pendingRaw string, f SecondFactor, rp RelyingParty, meta ClientMeta) (store.User, string, error) {
	if !s.allow(meta.IP) {
		return store.User{}, "", ErrRateLimited
	}
	c, u, err := s.pendingLogin(ctx, pendingRaw)
	if err != nil {
		return store.User{}, "", err
	}
	now := s.now().UTC()
	if u.LockedUntil != nil && now.Before(*u.LockedUntil) {
		_ = s.db.DeleteChallenge(ctx, c.ID)
		return store.User{}, "", &LockedError{Until: *u.LockedUntil}
	}
	var ceremony string
	if f.Method == MethodWebAuthn {
		cer, err := s.db.GetChallenge(ctx, mfaLoginID(c.ID), challengeMFALogin, now)
		if err == nil && s.db.DeleteChallenge(ctx, cer.ID) == nil {
			ceremony = cer.Data
		}
	}
	if err := s.verifySecondFactor(ctx, u, f, rp, ceremony); err != nil {
		if !errors.Is(err, ErrInvalidSecondFactor) && !errors.Is(err, ErrNoSecondFactor) {
			return store.User{}, "", err
		}
		if err := s.recordFailure(ctx, &u); err != nil {
			return store.User{}, "", err
		}
		c.Attempts++
		if c.Attempts >= maxSecondFactorAttempts {
			_ = s.db.DeleteChallenge(ctx, c.ID)
		} else {
			_ = s.db.UpdateChallenge(ctx, c)
		}
		return store.User{}, "", ErrInvalidSecondFactor
	}
	if err := s.db.DeleteChallenge(ctx, c.ID); err != nil {
		return store.User{}, "", ErrChallengeMissing // consumed concurrently
	}
	u.FailedLogins, u.LockedUntil, u.LastLoginAt, u.UpdatedAt = 0, nil, &now, now
	if err := s.db.UpdateUser(ctx, u); err != nil {
		return store.User{}, "", err
	}
	raw, err := s.startSession(ctx, &u, meta, &now)
	return u, raw, err
}

// StepUp verifies a second factor for an existing session and records the
// time, which fresh-MFA checks rely on.
func (s *Service) StepUp(ctx context.Context, u store.User, sess store.Session, f SecondFactor, rp RelyingParty) error {
	// A taken-over session must not be able to guess the second factor.
	if !s.allowUser(u.ID) {
		return ErrRateLimited
	}
	var ceremony string
	if f.Method == MethodWebAuthn {
		c, err := s.db.GetChallenge(ctx, stepUpID(sess.ID), challengeStepUp, s.now().UTC())
		if err != nil {
			return ErrInvalidSecondFactor
		}
		if s.db.DeleteChallenge(ctx, c.ID) != nil {
			return ErrInvalidSecondFactor
		}
		ceremony = c.Data
	}
	if err := s.verifySecondFactor(ctx, u, f, rp, ceremony); err != nil {
		return err
	}
	return s.db.SetSessionMFA(ctx, sess.ID, s.now().UTC())
}

// MFAFresh reports whether the session verified a second factor within d.
func (s *Service) MFAFresh(sess store.Session, d time.Duration) bool {
	return sess.MFAAt != nil && s.now().Sub(*sess.MFAAt) <= d
}

func stepUpID(sessionID string) string   { return "stepup:" + sessionID }
func registerID(sessionID string) string { return "register:" + sessionID }
func mfaLoginID(pendingID string) string { return "mfa:" + pendingID }

// CleanupChallenges removes expired challenges.
func (s *Service) CleanupChallenges(ctx context.Context) {
	if _, err := s.db.DeleteExpiredChallenges(ctx, s.now().UTC()); err != nil && ctx.Err() == nil {
		s.log.Warn("challenge cleanup failed", "error", err)
	}
}
