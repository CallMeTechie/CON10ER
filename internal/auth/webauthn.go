package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/store"
)

// RelyingParty identifies the site WebAuthn credentials are bound to. ID is
// the host name (without port), Origin the full origin of the web interface.
type RelyingParty struct {
	ID     string
	Origin string
}

// Errors of the WebAuthn flows.
var (
	ErrWebAuthnFailed  = errors.New("WebAuthn verification failed")
	ErrCredentialName  = errors.New("credential name must be 1-64 characters")
	ErrNoRelyingParty  = errors.New("no relying party configured")
	ErrPasskeyDisabled = errors.New("account cannot sign in")
)

func (s *Service) webauthn(rp RelyingParty) (*webauthn.WebAuthn, error) {
	if rp.ID == "" || rp.Origin == "" {
		return nil, ErrNoRelyingParty
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPID: rp.ID, RPDisplayName: "CON10ER", RPOrigins: []string{rp.Origin},
	})
	if err != nil {
		// E.g. an IP address: WebAuthn needs a host name.
		return nil, fmt.Errorf("%w: %v", ErrNoRelyingParty, err) //nolint:errorlint // only the sentinel is matched
	}
	return wa, nil
}

// waUser adapts a user and their stored credentials to the library.
type waUser struct {
	u     store.User
	creds []webauthn.Credential
	rows  []store.WebAuthnCredential
}

func (w *waUser) WebAuthnID() []byte                         { return []byte(w.u.ID) }
func (w *waUser) WebAuthnName() string                       { return w.u.Username }
func (w *waUser) WebAuthnDisplayName() string                { return w.u.DisplayName }
func (w *waUser) WebAuthnCredentials() []webauthn.Credential { return w.creds }

func (s *Service) loadWAUser(ctx context.Context, u store.User) (*waUser, error) {
	rows, err := s.db.ListWebAuthnCredentials(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	w := &waUser{u: u, rows: rows}
	for _, r := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(r.Data), &c); err != nil {
			s.log.Warn("skipping unreadable WebAuthn credential", "id", r.ID, "error", err)
			continue
		}
		w.creds = append(w.creds, c)
	}
	return w, nil
}

// optionsJSON returns the publicKey options a browser passes to
// navigator.credentials.create/get.
func optionsJSON(v any) (json.RawMessage, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var wrapper struct {
		PublicKey json.RawMessage `json:"publicKey"`
	}
	if err := json.Unmarshal(b, &wrapper); err != nil {
		return nil, err
	}
	return wrapper.PublicKey, nil
}

func (s *Service) putCeremony(ctx context.Context, id, kind, userID string, sd *webauthn.SessionData) error {
	b, err := json.Marshal(sd)
	if err != nil {
		return err
	}
	return s.db.PutChallenge(ctx, store.Challenge{ID: id, Kind: kind, UserID: userID, Data: string(b),
		ExpiresAt: s.now().UTC().Add(CeremonyTTL)})
}

func decodeCeremony(data string) (webauthn.SessionData, error) {
	var sd webauthn.SessionData
	err := json.Unmarshal([]byte(data), &sd)
	return sd, err
}

// BeginWebAuthnRegistration starts registering a new credential for the
// signed-in user. Credentials are created as discoverable where possible so
// they also work for passwordless sign-in.
func (s *Service) BeginWebAuthnRegistration(ctx context.Context, u store.User, sess store.Session, rp RelyingParty) (json.RawMessage, error) {
	wa, err := s.webauthn(rp)
	if err != nil {
		return nil, err
	}
	w, err := s.loadWAUser(ctx, u)
	if err != nil {
		return nil, err
	}
	excl := make([]protocol.CredentialDescriptor, 0, len(w.creds))
	for i := range w.creds {
		excl = append(excl, w.creds[i].Descriptor())
	}
	opts, sd, err := wa.BeginRegistration(w,
		webauthn.WithExclusions(excl),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementPreferred,
			UserVerification: protocol.VerificationPreferred,
		}),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation))
	if err != nil {
		return nil, err
	}
	if err := s.putCeremony(ctx, registerID(sess.ID), challengeRegister, u.ID, sd); err != nil {
		return nil, err
	}
	return optionsJSON(opts)
}

// FinishWebAuthnRegistration verifies the attestation and stores the credential.
func (s *Service) FinishWebAuthnRegistration(ctx context.Context, u store.User, sess store.Session, rp RelyingParty, name string, response []byte) (store.WebAuthnCredential, []string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Sicherheitsschlüssel"
	}
	if utf8.RuneCountInString(name) > 64 {
		return store.WebAuthnCredential{}, nil, ErrCredentialName
	}
	wa, err := s.webauthn(rp)
	if err != nil {
		return store.WebAuthnCredential{}, nil, err
	}
	c, err := s.db.GetChallenge(ctx, registerID(sess.ID), challengeRegister, s.now().UTC())
	if err != nil || c.UserID != u.ID {
		return store.WebAuthnCredential{}, nil, ErrChallengeMissing
	}
	if s.db.DeleteChallenge(ctx, c.ID) != nil {
		return store.WebAuthnCredential{}, nil, ErrChallengeMissing
	}
	sd, err := decodeCeremony(c.Data)
	if err != nil {
		return store.WebAuthnCredential{}, nil, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return store.WebAuthnCredential{}, nil, ErrWebAuthnFailed
	}
	w, err := s.loadWAUser(ctx, u)
	if err != nil {
		return store.WebAuthnCredential{}, nil, err
	}
	cred, err := wa.CreateCredential(w, sd, parsed)
	if err != nil {
		s.log.Debug("WebAuthn registration rejected", "error", err)
		return store.WebAuthnCredential{}, nil, ErrWebAuthnFailed
	}
	data, err := json.Marshal(cred)
	if err != nil {
		return store.WebAuthnCredential{}, nil, err
	}
	row := store.WebAuthnCredential{
		ID: uuid.NewString(), UserID: u.ID, CredentialID: base64.RawURLEncoding.EncodeToString(cred.ID),
		Name: name, Data: string(data), CreatedAt: s.now().UTC(),
	}
	if err := s.db.CreateWebAuthnCredential(ctx, row); err != nil {
		return store.WebAuthnCredential{}, nil, err
	}
	codes, err := s.ensureRecoveryCodes(ctx, u)
	return row, codes, err
}

// beginAssertion starts an assertion for a known user (second factor).
func (s *Service) beginAssertion(ctx context.Context, u store.User, rp RelyingParty, id, kind string) (json.RawMessage, error) {
	wa, err := s.webauthn(rp)
	if err != nil {
		return nil, err
	}
	w, err := s.loadWAUser(ctx, u)
	if err != nil {
		return nil, err
	}
	if len(w.creds) == 0 {
		return nil, ErrNoSecondFactor
	}
	opts, sd, err := wa.BeginLogin(w, webauthn.WithUserVerification(protocol.VerificationPreferred))
	if err != nil {
		return nil, err
	}
	if err := s.putCeremony(ctx, id, kind, u.ID, sd); err != nil {
		return nil, err
	}
	return optionsJSON(opts)
}

// BeginWebAuthnLogin starts the WebAuthn second factor of a pending login.
func (s *Service) BeginWebAuthnLogin(ctx context.Context, pendingRaw string, rp RelyingParty) (json.RawMessage, error) {
	c, u, err := s.pendingLogin(ctx, pendingRaw)
	if err != nil {
		return nil, err
	}
	return s.beginAssertion(ctx, u, rp, mfaLoginID(c.ID), challengeMFALogin)
}

// BeginWebAuthnStepUp starts a WebAuthn step-up for a session.
func (s *Service) BeginWebAuthnStepUp(ctx context.Context, u store.User, sess store.Session, rp RelyingParty) (json.RawMessage, error) {
	return s.beginAssertion(ctx, u, rp, stepUpID(sess.ID), challengeStepUp)
}

// finishAssertion verifies an assertion of u against the stored ceremony.
func (s *Service) finishAssertion(ctx context.Context, u store.User, rp RelyingParty, ceremony string, response []byte) error {
	wa, err := s.webauthn(rp)
	if err != nil {
		return err
	}
	sd, err := decodeCeremony(ceremony)
	if err != nil {
		return ErrInvalidSecondFactor
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return ErrInvalidSecondFactor
	}
	w, err := s.loadWAUser(ctx, u)
	if err != nil {
		return err
	}
	cred, err := wa.ValidateLogin(w, sd, parsed)
	if err != nil {
		s.log.Debug("WebAuthn assertion rejected", "error", err)
		return ErrInvalidSecondFactor
	}
	return s.touchCredential(ctx, w, cred)
}

// touchCredential stores the new signature counter and the time of use.
func (s *Service) touchCredential(ctx context.Context, w *waUser, cred *webauthn.Credential) error {
	id := base64.RawURLEncoding.EncodeToString(cred.ID)
	for _, r := range w.rows {
		if r.CredentialID != id {
			continue
		}
		data, err := json.Marshal(cred)
		if err != nil {
			return err
		}
		now := s.now().UTC()
		r.Data, r.LastUsedAt = string(data), &now
		return s.db.UpdateWebAuthnCredential(ctx, r)
	}
	return nil
}

// BeginPasskeyLogin starts a passwordless sign-in with a discoverable
// credential. The challenge itself identifies the ceremony.
func (s *Service) BeginPasskeyLogin(ctx context.Context, rp RelyingParty) (json.RawMessage, error) {
	wa, err := s.webauthn(rp)
	if err != nil {
		return nil, err
	}
	opts, sd, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, err
	}
	if err := s.putCeremony(ctx, "passkey:"+sd.Challenge, challengePasskey, "", sd); err != nil {
		return nil, err
	}
	return optionsJSON(opts)
}

// FinishPasskeyLogin verifies a passkey assertion and starts a session.
// A passkey with user verification counts as second factor as well.
func (s *Service) FinishPasskeyLogin(ctx context.Context, rp RelyingParty, response []byte, meta ClientMeta) (store.User, string, error) {
	if !s.allow(meta.IP) {
		return store.User{}, "", ErrRateLimited
	}
	wa, err := s.webauthn(rp)
	if err != nil {
		return store.User{}, "", err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return store.User{}, "", ErrWebAuthnFailed
	}
	now := s.now().UTC()
	c, err := s.db.GetChallenge(ctx, "passkey:"+parsed.Response.CollectedClientData.Challenge, challengePasskey, now)
	if err != nil || s.db.DeleteChallenge(ctx, c.ID) != nil {
		return store.User{}, "", ErrChallengeMissing
	}
	sd, err := decodeCeremony(c.Data)
	if err != nil {
		return store.User{}, "", err
	}
	var found *waUser
	handler := func(_, userHandle []byte) (webauthn.User, error) {
		u, err := s.db.GetUser(ctx, string(userHandle))
		if err != nil {
			return nil, err
		}
		if u.Disabled || u.Kind != store.UserKindUser {
			return nil, ErrPasskeyDisabled
		}
		w, err := s.loadWAUser(ctx, u)
		if err != nil {
			return nil, err
		}
		found = w
		return w, nil
	}
	_, cred, err := wa.ValidatePasskeyLogin(handler, sd, parsed)
	if err != nil || found == nil {
		s.log.Debug("passkey sign-in rejected", "error", err)
		return store.User{}, "", ErrWebAuthnFailed
	}
	u := found.u
	if u.LockedUntil != nil && now.Before(*u.LockedUntil) {
		return store.User{}, "", &LockedError{Until: *u.LockedUntil}
	}
	if err := s.touchCredential(ctx, found, cred); err != nil {
		return store.User{}, "", err
	}
	u.FailedLogins, u.LockedUntil, u.LastLoginAt, u.UpdatedAt = 0, nil, &now, now
	if err := s.db.UpdateUser(ctx, u); err != nil {
		return store.User{}, "", err
	}
	raw, err := s.startSession(ctx, &u, meta, &now)
	return u, raw, err
}

// ListWebAuthnCredentials returns the credentials of a user.
func (s *Service) ListWebAuthnCredentials(ctx context.Context, u store.User) ([]store.WebAuthnCredential, error) {
	return s.db.ListWebAuthnCredentials(ctx, u.ID)
}

// RenameWebAuthnCredential changes the display name of a credential.
func (s *Service) RenameWebAuthnCredential(ctx context.Context, u store.User, id, name string) (store.WebAuthnCredential, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return store.WebAuthnCredential{}, ErrCredentialName
	}
	c, err := s.db.GetWebAuthnCredential(ctx, u.ID, id)
	if err != nil {
		return c, err
	}
	c.Name = name
	return c, s.db.UpdateWebAuthnCredential(ctx, c)
}

// DeleteWebAuthnCredential removes a credential.
func (s *Service) DeleteWebAuthnCredential(ctx context.Context, u store.User, id string) error {
	if err := s.db.DeleteWebAuthnCredential(ctx, u.ID, id); err != nil {
		return err
	}
	return s.dropRecoveryIfUnused(ctx, u)
}
