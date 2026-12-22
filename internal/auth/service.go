package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/time/rate"

	"github.com/callmetechie/con10er/internal/secrets"
	"github.com/callmetechie/con10er/internal/store"
)

// Errors returned by the service.
var (
	ErrInvalidCredentials = errors.New("invalid e-mail address or password")
	ErrEmailRequired      = errors.New("an e-mail address is required")
	ErrRateLimited        = errors.New("too many login attempts, try again later")
	ErrSetupDone          = errors.New("setup has already been completed")
	ErrBadSetupToken      = errors.New("invalid setup token")
	ErrInvalidUsername    = errors.New("username must be 1-64 characters: letters, digits, dot, dash, underscore or @")
	ErrNoSession          = errors.New("not signed in")
)

// LockedError is returned while an account is temporarily locked.
type LockedError struct{ Until time.Time }

func (e *LockedError) Error() string {
	return fmt.Sprintf("account temporarily locked until %s", e.Until.Format(time.RFC3339))
}

// Account lockout: after lockThreshold consecutive failures the account is
// locked for lockBase, doubling with every further failure up to lockMax.
const (
	lockThreshold = 5
	lockBase      = time.Minute
	lockMax       = 15 * time.Minute
)

var usernameRE = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

// ValidUsername reports whether name is an acceptable username.
func ValidUsername(name string) bool { return usernameRE.MatchString(name) }

// ClientMeta describes where a request came from.
type ClientMeta struct {
	IP        string
	UserAgent string
}

// Options configures the Service.
type Options struct {
	DB          *store.DB
	Logger      *slog.Logger
	Argon2      Argon2Params
	IdleTimeout time.Duration
	MaxAge      time.Duration
	Now         func() time.Time
	// Secrets encrypts TOTP secrets. Without it TOTP cannot be enrolled.
	Secrets *secrets.Box
}

// Service handles setup, login and sessions.
type Service struct {
	db         *store.DB
	log        *slog.Logger
	argon      Argon2Params
	idle       time.Duration
	maxAge     time.Duration
	now        func() time.Time
	box        *secrets.Box
	dummyHash  string
	hashSlots  chan struct{}
	limiterMu  sync.Mutex
	limiters   map[string]*rate.Limiter
	setupMu    sync.Mutex
	setupToken string

	policyMu    sync.Mutex
	policy      string
	policyUntil time.Time
}

// NewService creates the service.
func NewService(o Options) (*Service, error) {
	if o.Argon2 == (Argon2Params{}) {
		o.Argon2 = DefaultArgon2
	}
	if o.IdleTimeout <= 0 {
		o.IdleTimeout = 12 * time.Hour
	}
	if o.MaxAge <= 0 {
		o.MaxAge = 7 * 24 * time.Hour
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	dummy, err := HashPassword("timing-equaliser-not-a-password", o.Argon2)
	if err != nil {
		return nil, err
	}
	return &Service{
		db: o.DB, log: o.Logger, argon: o.Argon2, idle: o.IdleTimeout, maxAge: o.MaxAge, now: o.Now,
		box: o.Secrets, dummyHash: dummy,
		hashSlots: make(chan struct{}, 4), // bounds memory used by concurrent Argon2 hashing
		limiters:  map[string]*rate.Limiter{},
	}, nil
}

// IdleTimeout returns the session idle timeout.
func (s *Service) IdleTimeout() time.Duration { return s.idle }

// HashPassword hashes with the service parameters, bounded in concurrency.
func (s *Service) HashPassword(ctx context.Context, pw string) (string, error) {
	if err := s.acquire(ctx); err != nil {
		return "", err
	}
	defer s.release()
	return HashPassword(pw, s.argon)
}

func (s *Service) verify(ctx context.Context, pw, hash string) (bool, error) {
	if err := s.acquire(ctx); err != nil {
		return false, err
	}
	defer s.release()
	if hash == "" {
		// Accounts without password (created through an identity provider)
		// never match; spend the same time as a real check.
		_, _ = VerifyPassword(pw, s.dummyHash)
		return false, nil
	}
	return VerifyPassword(pw, hash)
}

func (s *Service) acquire(ctx context.Context) error {
	select {
	case s.hashSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) release() { <-s.hashSlots }

// SetupRequired reports whether no user exists yet.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	n, err := s.db.CountUsers(ctx)
	return n == 0, err
}

// PrepareSetup creates the built-in roles if needed, and a one-time setup
// token that it logs when no user exists.
func (s *Service) PrepareSetup(ctx context.Context) error {
	if err := s.EnsureRoles(ctx); err != nil {
		return err
	}
	required, err := s.SetupRequired(ctx)
	if err != nil || !required {
		return err
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if s.setupToken == "" {
		s.setupToken = randomToken(18)
	}
	s.log.Warn("no user exists yet: open the web interface and create the first administrator with this setup token",
		"setup_token", s.setupToken)
	return nil
}

// PendingSetupToken returns the current setup token, or "" once setup is done.
func (s *Service) PendingSetupToken() string {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	return s.setupToken
}

// CheckSetupToken reports whether token is the pending setup token.
func (s *Service) CheckSetupToken(token string) bool {
	s.setupMu.Lock()
	expected := s.setupToken
	s.setupMu.Unlock()
	return expected != "" && subtle.ConstantTimeCompare([]byte(token), []byte(expected)) == 1
}

// FinishSetup ends the setup without creating an administrator (the
// restore of a server backup brought the accounts).
func (s *Service) FinishSetup() {
	s.setupMu.Lock()
	s.setupToken = ""
	s.setupMu.Unlock()
}

// Setup creates the first administrator and signs them in.
func (s *Service) Setup(ctx context.Context, token, username, displayName, password string, meta ClientMeta) (store.User, string, error) {
	return s.SetupAccount(ctx, token, NewAccount{Username: username, DisplayName: displayName, Password: password}, meta)
}

// SetupAccount creates the first administrator from a for a new account
// (e-mail address as login name, 0.10.0) and signs them in.
func (s *Service) SetupAccount(ctx context.Context, token string, a NewAccount, meta ClientMeta) (store.User, string, error) {
	s.setupMu.Lock()
	expected := s.setupToken
	s.setupMu.Unlock()
	if expected == "" {
		return store.User{}, "", ErrSetupDone
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(expected)) != 1 {
		return store.User{}, "", ErrBadSetupToken
	}
	a.Role = RoleAdministrator
	if a.Password == "" {
		return store.User{}, "", ErrWeakPassword
	}
	u, err := s.newAccount(ctx, a)
	if err != nil {
		return store.User{}, "", err
	}
	u.TenantID = store.DefaultTenantID
	if err := s.db.CreateFirstUser(ctx, u); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return store.User{}, "", ErrSetupDone
		}
		return store.User{}, "", err
	}
	if u.Email != "" {
		// Confirmed later, once the system e-mail is set up.
		if err := s.db.SetUserEmail(ctx, u.ID, u.Email, nil, "", u.CreatedAt); err != nil {
			return store.User{}, "", err
		}
	}
	// The first administrator is the platform administrator (M35): a global
	// binding, valid in every tenant.
	if err := s.db.CreateBinding(ctx, store.RoleBinding{ID: "platform-" + u.ID, SubjectType: store.SubjectUser, SubjectID: u.ID,
		Role: RoleAdministrator, Global: true, CreatedAt: u.CreatedAt, CreatedBy: "setup"}); err != nil {
		return store.User{}, "", err
	}
	s.setupMu.Lock()
	s.setupToken = ""
	s.setupMu.Unlock()
	raw, err := s.startSession(ctx, &u, meta, nil)
	return u, raw, err
}

// NewAccount describes a local account to create. Email is the login name;
// Username is only needed by old API clients that do not send an address
// (empty: derived from the address). Password may be empty for an
// invitation: the person sets it through the link.
type NewAccount struct {
	Email                  string
	Username               string
	DisplayName            string
	Password               string
	Role                   string
	PasswordChangeRequired bool
}

// newAccount validates input and builds a user record (not yet stored).
func (s *Service) newAccount(ctx context.Context, a NewAccount) (store.User, error) {
	a.Email = strings.TrimSpace(a.Email)
	username := strings.TrimSpace(a.Username)
	switch {
	case username != "":
		if !ValidUsername(username) {
			return store.User{}, ErrInvalidUsername
		}
	case a.Email != "":
		name, err := s.usernameFor(ctx, a.Email)
		if err != nil {
			return store.User{}, err
		}
		username = name
	default:
		return store.User{}, ErrEmailRequired
	}
	if ok, err := s.RoleExists(ctx, a.Role); err != nil {
		return store.User{}, err
	} else if !ok {
		return store.User{}, &PolicyError{Msg: fmt.Sprintf("Unbekannte Rolle %q", a.Role)}
	}
	hash := ""
	if a.Password != "" {
		if err := CheckPasswordPolicy(a.Password); err != nil {
			return store.User{}, err
		}
		h, err := s.HashPassword(ctx, a.Password)
		if err != nil {
			return store.User{}, err
		}
		hash = h
	}
	now := s.now().UTC()
	displayName := strings.TrimSpace(a.DisplayName)
	if displayName == "" {
		displayName = username
		if a.Email != "" {
			displayName = a.Email
		}
	}
	return store.User{
		ID: uuid.NewString(), Username: username, DisplayName: displayName, Email: a.Email,
		PasswordHash: hash, Role: a.Role, Kind: store.UserKindUser, CreatedAt: now, UpdatedAt: now,
		PasswordChangeRequired: a.PasswordChangeRequired && hash != "",
	}, nil
}

// usernameFor returns the internal username of a new account with the
// address email: the address itself when it fits and is free, otherwise a
// generated name. It is never shown as login name.
func (s *Service) usernameFor(ctx context.Context, email string) (string, error) {
	name := strings.ToLower(email)
	if ValidUsername(name) {
		taken, err := s.db.UsernameTaken(ctx, name)
		if err != nil {
			return "", err
		}
		if !taken {
			return name, nil
		}
	}
	return "user-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12], nil
}

// CreateUser validates and stores a new user with a username (old API
// clients and tests).
func (s *Service) CreateUser(ctx context.Context, username, displayName, password, role string) (store.User, error) {
	if password == "" {
		return store.User{}, ErrWeakPassword
	}
	return s.CreateAccount(ctx, NewAccount{Username: username, DisplayName: displayName, Password: password, Role: role})
}

// CreateAccount validates and stores a new account. The e-mail address
// is stored separately (see store.SetUserEmail): the caller checks and
// confirms it.
func (s *Service) CreateAccount(ctx context.Context, a NewAccount) (store.User, error) {
	u, err := s.newAccount(ctx, a)
	if err != nil {
		return store.User{}, err
	}
	email := u.Email
	u.Email = ""
	if err := s.db.CreateUser(ctx, u); err != nil {
		return store.User{}, err
	}
	u.Email = email
	return u, nil
}

// UsernameLoginWindow is how long the old username still signs in accounts
// that have their own address, after the switch to sign-in with the e-mail
// address.
const UsernameLoginWindow = 90 * 24 * time.Hour

// UsernameLoginUntil returns until when u may still sign in with the old
// username: zero for no deadline (no address, or an address shared with
// other accounts), the end of the transition otherwise. ok is false when
// the username does not sign u in at all (any more).
func (s *Service) UsernameLoginUntil(ctx context.Context, u store.User) (until time.Time, ok bool, err error) {
	if u.Email == "" {
		return time.Time{}, true, nil
	}
	dup, err := s.emailShared(ctx, u)
	if err != nil || dup {
		return time.Time{}, dup, err
	}
	since, err := s.db.EmailLoginSince(ctx)
	// Accounts created since the switch got their address as internal
	// username: it never is a second login name (it would outlive a change
	// of the address). Names given by old API clients count like old ones.
	if err != nil || since.IsZero() || (!u.CreatedAt.Before(since) && strings.Contains(u.Username, "@")) {
		return time.Time{}, false, err
	}
	end := since.Add(UsernameLoginWindow)
	return end, s.now().Before(end), nil
}

// emailShared reports whether another account has the address of u.
func (s *Service) emailShared(ctx context.Context, u store.User) (bool, error) {
	if u.Email == "" {
		return false, nil
	}
	list, err := s.db.ListUserEmails(store.Unscoped(ctx))
	if err != nil {
		return false, err
	}
	for _, e := range list {
		if e.ID != u.ID && store.FoldEmail(e.Email) == store.FoldEmail(u.Email) {
			return true, nil
		}
	}
	return false, nil
}

// lookupLogin finds the account a login name stands for: the e-mail
// address in force (unless several accounts share it), otherwise, as a
// transition, the old username (see UsernameLoginUntil).
func (s *Service) lookupLogin(ctx context.Context, login string) (store.User, error) {
	login = strings.TrimSpace(login)
	if login == "" || len(login) > 254 {
		return store.User{}, store.ErrNotFound
	}
	uctx := store.Unscoped(ctx)
	if strings.Contains(login, "@") {
		list, err := s.db.UsersByLoginEmail(uctx, login)
		if err != nil {
			return store.User{}, err
		}
		if len(list) == 1 {
			dup, err := s.emailShared(ctx, list[0])
			if err != nil {
				return store.User{}, err
			}
			if !dup {
				return list[0], nil
			}
		}
	}
	u, err := s.db.GetUserByUsername(uctx, login)
	if err != nil {
		return store.User{}, err
	}
	if _, ok, err := s.UsernameLoginUntil(ctx, u); err != nil {
		return store.User{}, err
	} else if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

// Login checks credentials. Without a second factor it starts a session;
// otherwise it returns a pending login that CompleteLogin finishes.
func (s *Service) Login(ctx context.Context, username, password string, meta ClientMeta) (LoginResult, error) {
	if !s.allow(meta.IP) {
		return LoginResult{}, ErrRateLimited
	}
	u, err := s.lookupLogin(ctx, username)
	// Service accounts have no password and only use API tokens.
	if errors.Is(err, store.ErrNotFound) || (err == nil && (u.Disabled || u.Kind == store.UserKindService)) {
		// Spend the same time as a real check so usernames cannot be probed.
		_, _ = s.verify(ctx, password, s.dummyHash)
		return LoginResult{}, ErrInvalidCredentials
	}
	if err != nil {
		return LoginResult{}, err
	}
	now := s.now().UTC()
	if u.LockedUntil != nil && now.Before(*u.LockedUntil) {
		return LoginResult{}, &LockedError{Until: *u.LockedUntil}
	}
	ok, err := s.verify(ctx, password, u.PasswordHash)
	if err != nil {
		return LoginResult{}, err
	}
	if !ok {
		if err := s.recordFailure(ctx, &u); err != nil {
			return LoginResult{}, err
		}
		return LoginResult{}, ErrInvalidCredentials
	}
	return s.FinishPrimary(ctx, u, meta)
}

// FinishPrimary continues a sign-in after the first factor (password,
// identity provider) was verified for u: with a second factor set up it
// returns a pending login, otherwise it starts a session.
func (s *Service) FinishPrimary(ctx context.Context, u store.User, meta ClientMeta) (LoginResult, error) {
	st, err := s.MFAStatus(ctx, u)
	if err != nil {
		return LoginResult{}, err
	}
	if st.Enabled() {
		// The failure counter is only reset once the second factor follows,
		// so wrong codes count towards the lockout as well.
		pending, err := s.startPending(ctx, u)
		return LoginResult{User: u, PendingToken: pending, Methods: st.Methods()}, err
	}
	now := s.now().UTC()
	u.FailedLogins, u.LockedUntil, u.LastLoginAt, u.UpdatedAt = 0, nil, &now, now
	if err := s.db.UpdateUser(ctx, u); err != nil {
		return LoginResult{}, err
	}
	raw, err := s.startSession(ctx, &u, meta, nil)
	return LoginResult{User: u, SessionToken: raw}, err
}

// AllowLogin applies the per-IP sign-in rate limit; external sign-ins share
// it with password logins.
func (s *Service) AllowLogin(ip string) bool { return s.allow(ip) }

// CheckLocked returns a *LockedError while u is temporarily locked.
func (s *Service) CheckLocked(u store.User) error {
	if u.LockedUntil != nil && s.now().UTC().Before(*u.LockedUntil) {
		return &LockedError{Until: *u.LockedUntil}
	}
	return nil
}

// RecordFailure counts a failed sign-in of u (e.g. a wrong directory
// password) towards the account lockout.
func (s *Service) RecordFailure(ctx context.Context, u *store.User) error {
	return s.recordFailure(ctx, u)
}

// recordFailure counts a failed sign-in and locks the account after too many.
func (s *Service) recordFailure(ctx context.Context, u *store.User) error {
	now := s.now().UTC()
	u.FailedLogins++
	if u.FailedLogins >= lockThreshold {
		d := lockBase << min(u.FailedLogins-lockThreshold, 4)
		until := now.Add(min(d, lockMax))
		u.LockedUntil = &until
	}
	u.UpdatedAt = now
	return s.db.UpdateUser(ctx, *u)
}

func (s *Service) startSession(ctx context.Context, u *store.User, meta ClientMeta, mfaAt *time.Time) (string, error) {
	raw := newSession + randomToken(32)
	now := s.now().UTC()
	ua := meta.UserAgent
	if len(ua) > 256 {
		ua = ua[:256]
	}
	err := s.db.CreateSession(ctx, store.Session{
		ID: uuid.NewString(), TokenHash: HashToken(raw), UserID: u.ID,
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(s.maxAge), IP: meta.IP, UserAgent: ua,
		MFAAt: mfaAt,
	})
	return raw, err
}

// Authenticate resolves a session token. It refreshes the last-seen time at
// most once a minute.
func (s *Service) Authenticate(ctx context.Context, raw string) (store.User, store.Session, error) {
	if raw == "" {
		return store.User{}, store.Session{}, ErrNoSession
	}
	sess, err := s.db.GetSessionByTokenHash(ctx, HashToken(raw))
	if errors.Is(err, store.ErrNotFound) {
		return store.User{}, store.Session{}, ErrNoSession
	}
	if err != nil {
		return store.User{}, store.Session{}, err
	}
	now := s.now().UTC()
	if now.After(sess.ExpiresAt) || now.Sub(sess.LastSeenAt) > s.idle {
		_ = s.db.DeleteSession(ctx, sess.UserID, sess.ID)
		return store.User{}, store.Session{}, ErrNoSession
	}
	u, err := s.db.GetUser(ctx, sess.UserID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && u.Disabled) {
		_ = s.db.DeleteSession(ctx, sess.UserID, sess.ID)
		return store.User{}, store.Session{}, ErrNoSession
	}
	if err != nil {
		return store.User{}, store.Session{}, err
	}
	if now.Sub(sess.LastSeenAt) > time.Minute {
		if err := s.db.TouchSession(ctx, sess.ID, now); err == nil {
			sess.LastSeenAt = now
		}
	}
	return u, sess, nil
}

// ChangePassword verifies the current password, stores the new one and ends
// all other sessions of the user.
func (s *Service) ChangePassword(ctx context.Context, u store.User, keepSession, current, next string) error {
	// A taken-over session must not be able to guess the current password.
	if !s.allowUser(u.ID) {
		return ErrRateLimited
	}
	ok, err := s.verify(ctx, current, u.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInvalidCredentials
	}
	return s.SetPassword(ctx, u, keepSession, next)
}

// SetPassword sets a new password and ends all sessions except keepSession.
func (s *Service) SetPassword(ctx context.Context, u store.User, keepSession, next string) error {
	if err := CheckPasswordPolicy(next); err != nil {
		return err
	}
	hash, err := s.HashPassword(ctx, next)
	if err != nil {
		return err
	}
	u.PasswordHash, u.FailedLogins, u.LockedUntil, u.UpdatedAt = hash, 0, nil, s.now().UTC()
	u.PasswordChangeRequired = false
	if err := s.db.UpdateUser(ctx, u); err != nil {
		return err
	}
	return s.db.DeleteUserSessions(ctx, u.ID, keepSession)
}

// CleanupSessions deletes expired sessions periodically until ctx ends.
func (s *Service) CleanupSessions(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := s.db.DeleteExpiredSessions(ctx, s.now().UTC(), s.idle); err != nil && ctx.Err() == nil {
			s.log.Warn("session cleanup failed", "error", err)
		} else if n > 0 {
			s.log.Debug("removed expired sessions", "count", n)
		}
		s.pruneLimiters()
		s.CleanupChallenges(ctx)
		if err := s.db.DeleteExpiredEmailTokens(ctx, s.now().UTC()); err != nil && ctx.Err() == nil {
			s.log.Warn("e-mail token cleanup failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// allow applies a per-IP rate limit to login attempts: bursts of 10, then one every 6 s.
func (s *Service) allow(ip string) bool {
	s.limiterMu.Lock()
	defer s.limiterMu.Unlock()
	l, ok := s.limiters[ip]
	if !ok {
		l = rate.NewLimiter(rate.Every(6*time.Second), 10)
		s.limiters[ip] = l
	}
	return l.Allow()
}

// allowUser applies the same limit per account to checks of secrets within
// an existing session (current password, step-up second factor), so a
// taken-over session cannot guess them from many addresses.
func (s *Service) allowUser(userID string) bool { return s.allow("user:" + userID) }

func (s *Service) pruneLimiters() {
	s.limiterMu.Lock()
	defer s.limiterMu.Unlock()
	for ip, l := range s.limiters {
		if l.Tokens() >= float64(l.Burst()) {
			delete(s.limiters, ip)
		}
	}
}

// HashToken returns the stored form of a session token.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// newSession marks tokens issued since cookies are bound to the host over
// HTTPS ("__Host-"). The dot does not occur in older tokens.
const newSession = "2."

// HostBoundSession reports whether a session token was issued since then.
func HostBoundSession(raw string) bool { return strings.HasPrefix(raw, newSession) }

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// CheckPassword verifies the current password of u within a session (e.g.
// before the e-mail address changes), with the per-account rate limit.
func (s *Service) CheckPassword(ctx context.Context, u store.User, pw string) error {
	if !s.allowUser(u.ID) {
		return ErrRateLimited
	}
	ok, err := s.verify(ctx, pw, u.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInvalidCredentials
	}
	return nil
}

// NewEmailToken returns a random one-time token for links sent by e-mail
// and the hash under which it is stored.
func NewEmailToken() (raw, hash string) {
	raw = randomToken(32)
	return raw, HashToken(raw)
}
