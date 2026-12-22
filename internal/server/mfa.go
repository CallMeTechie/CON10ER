package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// PendingCookie identifies a sign-in that waits for its second factor.
const PendingCookie = "con10er_pending"

// StepUpWindow is how recent a second-factor confirmation must be for
// sensitive actions.
const StepUpWindow = 5 * time.Minute

var errStepUpRequired = errStatus(http.StatusForbidden, "step_up_required",
	"Bitte bestätige zuerst deinen zweiten Faktor erneut")

func (h *handlers) setPendingCookie(ri *reqInfo, token string) {
	if ri.w == nil {
		return
	}
	http.SetCookie(ri.w, &http.Cookie{ //nolint:gosec // G124: see setCookie
		Name: cookieName(PendingCookie, ri.secure), Value: token, Path: cookiePath("/api/v1/auth/", ri.secure), HttpOnly: true, Secure: ri.secure,
		SameSite: http.SameSiteStrictMode, MaxAge: int(auth.PendingLoginTTL / time.Second),
	})
}

func (h *handlers) clearPendingCookie(ri *reqInfo) {
	if ri.w == nil || ri.r == nil {
		return
	}
	if _, err := ri.r.Cookie(cookieName(PendingCookie, ri.secure)); err != nil {
		return
	}
	http.SetCookie(ri.w, &http.Cookie{ //nolint:gosec // G124: see setCookie
		Name: cookieName(PendingCookie, ri.secure), Value: "", Path: cookiePath("/api/v1/auth/", ri.secure), HttpOnly: true, Secure: ri.secure,
		SameSite: http.SameSiteStrictMode, MaxAge: -1,
	})
}

func pendingToken(ctx context.Context) string {
	ri := reqFrom(ctx)
	if ri.r == nil {
		return ""
	}
	c, err := ri.r.Cookie(cookieName(PendingCookie, ri.secure))
	if err != nil {
		return ""
	}
	return c.Value
}

// relyingParty derives the WebAuthn relying party from CON10ER_PUBLIC_URL or,
// without it, from the request (Host header and scheme).
func (h *handlers) relyingParty(ctx context.Context) auth.RelyingParty {
	u, err := url.Parse(h.publicURL(ctx))
	if err != nil || u.Host == "" {
		return auth.RelyingParty{}
	}
	return auth.RelyingParty{ID: u.Hostname(), Origin: u.Scheme + "://" + u.Host}
}

func toSecondFactor(b api.SecondFactorRequest) (auth.SecondFactor, error) {
	f := auth.SecondFactor{Method: string(b.Method), Code: deref(b.Code)}
	if b.Method == api.SecondFactorMethodWebauthn {
		if b.Credential == nil {
			return f, badRequest("WebAuthn-Antwort fehlt")
		}
		raw, err := json.Marshal(*b.Credential)
		if err != nil {
			return f, badRequest("WebAuthn-Antwort ungültig")
		}
		f.Assertion = raw
	}
	return f, nil
}

func toOptions(raw json.RawMessage) (api.WebAuthnOptions, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return api.WebAuthnOptions{}, err
	}
	return api.WebAuthnOptions{PublicKey: m}, nil
}

// webauthnError maps errors of WebAuthn ceremonies.
func webauthnError(err error) error {
	switch {
	case errors.Is(err, auth.ErrNoRelyingParty):
		return errStatus(http.StatusConflict, "webauthn_unavailable", "WebAuthn ist nicht verfügbar: der Server braucht einen Hostnamen (keine IP-Adresse), siehe CON10ER_PUBLIC_URL")
	case errors.Is(err, auth.ErrChallengeMissing):
		return errStatus(http.StatusBadRequest, "webauthn_expired", "Der Vorgang ist abgelaufen, bitte erneut starten")
	case errors.Is(err, auth.ErrWebAuthnFailed):
		return errStatus(http.StatusBadRequest, "webauthn_failed", "Der Sicherheitsschlüssel wurde nicht akzeptiert")
	case errors.Is(err, auth.ErrNoSecondFactor):
		return errStatus(http.StatusBadRequest, "mfa_not_configured", "Es ist kein passender zweiter Faktor eingerichtet")
	case errors.Is(err, auth.ErrCredentialName):
		return badRequest("Der Name muss 1–64 Zeichen lang sein")
	}
	return err
}

func (h *handlers) CompleteLogin(ctx context.Context, req api.CompleteLoginRequestObject) (api.CompleteLoginResponseObject, error) {
	f, err := toSecondFactor(*req.Body)
	if err != nil {
		return nil, err
	}
	ri := reqFrom(ctx)
	u, token, err := h.opts.Auth.CompleteLogin(ctx, pendingToken(ctx), f, h.relyingParty(ctx), ri.meta)
	if err := h.loginError(ctx, err, ""); err != nil {
		return nil, err
	}
	if err := h.refuseSuspendedLogin(ctx, u); err != nil {
		return nil, err
	}
	h.signedIn(ctx, u, token, f.Method)
	return api.CompleteLogin200JSONResponse(toAPIUser(u)), nil
}

func (h *handlers) BeginLoginWebAuthn(ctx context.Context, _ api.BeginLoginWebAuthnRequestObject) (api.BeginLoginWebAuthnResponseObject, error) {
	raw, err := h.opts.Auth.BeginWebAuthnLogin(ctx, pendingToken(ctx), h.relyingParty(ctx))
	if errors.Is(err, auth.ErrChallengeMissing) {
		return nil, h.loginError(ctx, err, "")
	}
	if err != nil {
		return nil, webauthnError(err)
	}
	o, err := toOptions(raw)
	if err != nil {
		return nil, err
	}
	return api.BeginLoginWebAuthn200JSONResponse(o), nil
}

func (h *handlers) BeginPasskeyLogin(ctx context.Context, _ api.BeginPasskeyLoginRequestObject) (api.BeginPasskeyLoginResponseObject, error) {
	raw, err := h.opts.Auth.BeginPasskeyLogin(ctx, h.relyingParty(ctx))
	if err != nil {
		return nil, webauthnError(err)
	}
	o, err := toOptions(raw)
	if err != nil {
		return nil, err
	}
	return api.BeginPasskeyLogin200JSONResponse(o), nil
}

func (h *handlers) PasskeyLogin(ctx context.Context, req api.PasskeyLoginRequestObject) (api.PasskeyLoginResponseObject, error) {
	body, err := json.Marshal(req.Body.Credential)
	if err != nil {
		return nil, badRequest("WebAuthn-Antwort ungültig")
	}
	u, token, err := h.opts.Auth.FinishPasskeyLogin(ctx, h.relyingParty(ctx), body, reqFrom(ctx).meta)
	if errors.Is(err, auth.ErrNoRelyingParty) {
		return nil, webauthnError(err)
	}
	if err := h.loginError(ctx, err, ""); err != nil {
		return nil, err
	}
	if err := h.refuseSuspendedLogin(ctx, u); err != nil {
		return nil, err
	}
	h.signedIn(ctx, u, token, "passkey")
	return api.PasskeyLogin200JSONResponse(toAPIUser(u)), nil
}

func (h *handlers) mfaStatus(ctx context.Context, p *principal, sess store.Session) (api.MfaStatus, error) {
	st, err := h.opts.Auth.MFAStatus(ctx, p.User)
	if err != nil {
		return api.MfaStatus{}, err
	}
	return api.MfaStatus{
		TotpEnabled: st.TOTP, WebauthnCredentials: st.WebAuthn, RecoveryCodesRemaining: st.RecoveryRemaining,
		Required: p.Grants.RequireMFA, SetupRequired: p.Grants.MFASetupRequired && !st.Enabled(), VerifiedAt: sess.MFAAt,
	}, nil
}

func (h *handlers) GetMfaStatus(ctx context.Context, _ api.GetMfaStatusRequestObject) (api.GetMfaStatusResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	st, err := h.mfaStatus(ctx, p, p.Session)
	if err != nil {
		return nil, err
	}
	return api.GetMfaStatus200JSONResponse(st), nil
}

// requireFreshIfEnrolled demands a recent second-factor confirmation from
// users that already have a second factor, so a taken-over session cannot
// change them.
func (h *handlers) requireFreshIfEnrolled(ctx context.Context, p *principal) error {
	has, err := h.opts.Auth.HasSecondFactor(ctx, p.User)
	if err != nil {
		return err
	}
	if has && !h.opts.Auth.MFAFresh(p.Session, StepUpWindow) {
		return errStepUpRequired
	}
	return nil
}

func (h *handlers) StepUpMfa(ctx context.Context, req api.StepUpMfaRequestObject) (api.StepUpMfaResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	f, err := toSecondFactor(*req.Body)
	if err != nil {
		return nil, err
	}
	err = h.opts.Auth.StepUp(ctx, p.User, p.Session, f, h.relyingParty(ctx))
	switch {
	case errors.Is(err, auth.ErrRateLimited):
		return nil, errRateLimited
	case errors.Is(err, auth.ErrInvalidSecondFactor):
		h.audit(ctx, auditEntry{Action: "auth.mfa.verify", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(),
			Outcome: outcomeFailure, Details: map[string]any{"method": f.Method}})
		return nil, errStatus(http.StatusBadRequest, "invalid_second_factor", "Der zweite Faktor ist ungültig")
	case err != nil:
		return nil, webauthnError(err)
	}
	h.audit(ctx, auditEntry{Action: "auth.mfa.verify", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(),
		Outcome: outcomeSuccess, Details: map[string]any{"method": f.Method}})
	sess := p.Session
	now := time.Now().UTC()
	sess.MFAAt = &now
	st, err := h.mfaStatus(ctx, p, sess)
	if err != nil {
		return nil, err
	}
	return api.StepUpMfa200JSONResponse(st), nil
}

func (h *handlers) BeginStepUpWebAuthn(ctx context.Context, _ api.BeginStepUpWebAuthnRequestObject) (api.BeginStepUpWebAuthnResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := h.opts.Auth.BeginWebAuthnStepUp(ctx, p.User, p.Session, h.relyingParty(ctx))
	if err != nil {
		return nil, webauthnError(err)
	}
	o, err := toOptions(raw)
	if err != nil {
		return nil, err
	}
	return api.BeginStepUpWebAuthn200JSONResponse(o), nil
}

func (h *handlers) BeginTotp(ctx context.Context, _ api.BeginTotpRequestObject) (api.BeginTotpResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.requireFreshIfEnrolled(ctx, p); err != nil {
		return nil, err
	}
	secret, uri, err := h.opts.Auth.BeginTOTP(ctx, p.User)
	switch {
	case errors.Is(err, auth.ErrTOTPEnabled):
		return nil, errStatus(http.StatusConflict, "totp_enabled", "TOTP ist bereits eingerichtet")
	case errors.Is(err, auth.ErrSecretsUnavailable):
		return nil, errStatus(http.StatusInternalServerError, "secrets_unavailable", "Kein Schlüssel für Geheimnisse konfiguriert")
	case err != nil:
		return nil, err
	}
	return api.BeginTotp200JSONResponse{Secret: secret, Uri: uri}, nil
}

func (h *handlers) ConfirmTotp(ctx context.Context, req api.ConfirmTotpRequestObject) (api.ConfirmTotpResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	codes, err := h.opts.Auth.ConfirmTOTP(ctx, p.User, req.Body.Code)
	switch {
	case errors.Is(err, auth.ErrTOTPEnabled):
		return nil, errStatus(http.StatusConflict, "totp_enabled", "TOTP ist bereits eingerichtet")
	case errors.Is(err, auth.ErrTOTPNotPending):
		return nil, errStatus(http.StatusConflict, "totp_not_pending", "Bitte die Einrichtung zuerst starten")
	case errors.Is(err, auth.ErrInvalidSecondFactor):
		return nil, errStatus(http.StatusBadRequest, "invalid_second_factor", "Der Code ist ungültig")
	case err != nil:
		return nil, err
	}
	// Confirming proves possession: count it as a fresh second factor.
	if err := h.opts.Store.SetSessionMFA(ctx, p.Session.ID, time.Now().UTC()); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "auth.mfa.totp.enable", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(), Outcome: outcomeSuccess})
	if codes == nil {
		codes = []string{}
	}
	return api.ConfirmTotp200JSONResponse{Codes: codes}, nil
}

func (h *handlers) DisableTotp(ctx context.Context, req api.DisableTotpRequestObject) (api.DisableTotpResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	err = h.opts.Auth.DisableTOTP(ctx, p.User, deref(req.Body.Password), deref(req.Body.Code))
	switch {
	case errors.Is(err, auth.ErrRateLimited):
		return nil, errRateLimited
	case errors.Is(err, auth.ErrNoSecondFactor):
		return nil, errStatus(http.StatusConflict, "totp_disabled", "TOTP ist nicht eingerichtet")
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrInvalidSecondFactor):
		h.audit(ctx, auditEntry{Action: "auth.mfa.totp.disable", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(), Outcome: outcomeFailure})
		return nil, errStatus(http.StatusBadRequest, "invalid_password", "Passwort oder Code ist falsch")
	case err != nil:
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "auth.mfa.totp.disable", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(), Outcome: outcomeSuccess})
	return api.DisableTotp204Response{}, nil
}

func (h *handlers) RegenerateRecoveryCodes(ctx context.Context, _ api.RegenerateRecoveryCodesRequestObject) (api.RegenerateRecoveryCodesResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if !h.opts.Auth.MFAFresh(p.Session, StepUpWindow) {
		return nil, errStepUpRequired
	}
	codes, err := h.opts.Auth.RegenerateRecoveryCodes(ctx, p.User)
	if err != nil {
		return nil, webauthnError(err)
	}
	h.audit(ctx, auditEntry{Action: "auth.mfa.recovery.regenerate", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(), Outcome: outcomeSuccess})
	return api.RegenerateRecoveryCodes200JSONResponse{Codes: codes}, nil
}

func toAPICredential(c store.WebAuthnCredential) api.WebAuthnCredential {
	return api.WebAuthnCredential{Id: c.ID, Name: c.Name, CreatedAt: c.CreatedAt, LastUsedAt: c.LastUsedAt}
}

func (h *handlers) ListWebAuthnCredentials(ctx context.Context, _ api.ListWebAuthnCredentialsRequestObject) (api.ListWebAuthnCredentialsResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Auth.ListWebAuthnCredentials(ctx, p.User)
	if err != nil {
		return nil, err
	}
	out := make(api.ListWebAuthnCredentials200JSONResponse, 0, len(list))
	for _, c := range list {
		out = append(out, toAPICredential(c))
	}
	return out, nil
}

func (h *handlers) BeginWebAuthnRegistration(ctx context.Context, _ api.BeginWebAuthnRegistrationRequestObject) (api.BeginWebAuthnRegistrationResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.requireFreshIfEnrolled(ctx, p); err != nil {
		return nil, err
	}
	raw, err := h.opts.Auth.BeginWebAuthnRegistration(ctx, p.User, p.Session, h.relyingParty(ctx))
	if err != nil {
		return nil, webauthnError(err)
	}
	o, err := toOptions(raw)
	if err != nil {
		return nil, err
	}
	return api.BeginWebAuthnRegistration200JSONResponse(o), nil
}

func (h *handlers) RegisterWebAuthnCredential(ctx context.Context, req api.RegisterWebAuthnCredentialRequestObject) (api.RegisterWebAuthnCredentialResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(req.Body.Credential)
	if err != nil {
		return nil, badRequest("WebAuthn-Antwort ungültig")
	}
	c, codes, err := h.opts.Auth.FinishWebAuthnRegistration(ctx, p.User, p.Session, h.relyingParty(ctx), deref(req.Body.Name), body)
	if err != nil {
		h.audit(ctx, auditEntry{Action: "auth.webauthn.register", ResourceType: "user", ResourceID: p.User.ID, ResourceName: p.User.LoginName(), Outcome: outcomeFailure})
		return nil, webauthnError(err)
	}
	out := api.WebAuthnCredentialCreated{Credential: toAPICredential(c)}
	if codes != nil {
		// First second factor: its recovery codes are shown once, and the
		// registration counts as a fresh confirmation.
		out.RecoveryCodes = &codes
		if err := h.opts.Store.SetSessionMFA(ctx, p.Session.ID, time.Now().UTC()); err != nil {
			return nil, err
		}
	}
	h.audit(ctx, auditEntry{Action: "auth.webauthn.register", ResourceType: "webauthn_credential", ResourceID: c.ID, ResourceName: c.Name, Outcome: outcomeSuccess})
	return api.RegisterWebAuthnCredential201JSONResponse(out), nil
}

func (h *handlers) RenameWebAuthnCredential(ctx context.Context, req api.RenameWebAuthnCredentialRequestObject) (api.RenameWebAuthnCredentialResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.opts.Auth.RenameWebAuthnCredential(ctx, p.User, req.CredentialId, req.Body.Name)
	if isStoreNotFound(err) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, webauthnError(err)
	}
	return api.RenameWebAuthnCredential200JSONResponse(toAPICredential(c)), nil
}

func (h *handlers) DeleteWebAuthnCredential(ctx context.Context, req api.DeleteWebAuthnCredentialRequestObject) (api.DeleteWebAuthnCredentialResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if !h.opts.Auth.MFAFresh(p.Session, StepUpWindow) {
		return nil, errStepUpRequired
	}
	if err := h.opts.Auth.DeleteWebAuthnCredential(ctx, p.User, req.CredentialId); err != nil {
		if isStoreNotFound(err) {
			return nil, errNotFound
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "auth.webauthn.delete", ResourceType: "webauthn_credential", ResourceID: req.CredentialId, Outcome: outcomeSuccess})
	return api.DeleteWebAuthnCredential204Response{}, nil
}
