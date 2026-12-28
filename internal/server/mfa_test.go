package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"
	"github.com/pquerna/otp/totp"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
)

// enableTOTP sets up TOTP for the client's user and returns the secret and
// the recovery codes.
func enableTOTP(t *testing.T, c *cl) (string, []string) {
	t.Helper()
	var en api.TotpEnrollment
	if code := c.do("POST", "/auth/mfa/totp", nil, &en); code != 200 || en.Secret == "" {
		t.Fatalf("begin totp: %d", code)
	}
	if code := c.do("POST", "/auth/mfa/totp/confirm", api.TotpCodeRequest{Code: "000000"}, nil); code != 400 {
		t.Fatalf("wrong confirm code: %d", code)
	}
	// The code of the step before is the oldest one accepted: right before the
	// next step it would be too old by the time it arrives.
	if left := 30*time.Second - time.Duration(time.Now().UnixNano())%(30*time.Second); left < 5*time.Second {
		time.Sleep(left + 100*time.Millisecond)
	}
	code, _ := totp.GenerateCode(en.Secret, time.Now().Add(-30*time.Second))
	var rc api.RecoveryCodes
	if st := c.do("POST", "/auth/mfa/totp/confirm", api.TotpCodeRequest{Code: code}, &rc); st != 200 || len(rc.Codes) != auth.RecoveryCodeCount {
		t.Fatalf("confirm totp: %d %+v", st, rc)
	}
	return en.Secret, rc.Codes
}

func errCode(t *testing.T, c *cl, method, path string, body any) (int, string) {
	t.Helper()
	var e api.Error
	st := c.do(method, path, body, &e)
	return st, e.Code
}

func TestTOTPLogin(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	u := e.userWithRole(admin, "alice", auth.RoleViewer)
	secret, codes := enableTOTP(t, u)

	var st api.MfaStatus
	if code := u.do("GET", "/auth/mfa", nil, &st); code != 200 || !st.TotpEnabled || st.RecoveryCodesRemaining != 10 || st.VerifiedAt == nil {
		t.Fatalf("status: %d %+v", code, st)
	}

	// Password alone no longer signs in.
	c := e.client()
	var mr api.MfaRequired
	if code := c.do("POST", "/auth/login", api.LoginRequest{Username: ptr("alice"), Password: "user password 12"}, &mr); code != 202 || !mr.MfaRequired {
		t.Fatalf("login: %d %+v", code, mr)
	}
	if code := c.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("me while pending: %d", code)
	}
	if st, code := errCode(t, c, "POST", "/auth/login/mfa", api.SecondFactorRequest{Method: api.SecondFactorMethodTotp, Code: ptr("123456")}); st != 401 || code != "invalid_second_factor" {
		t.Fatalf("wrong code: %d %s", st, code)
	}
	// Without the pending cookie nothing can be finished.
	otp, _ := totp.GenerateCode(secret, time.Now())
	if st, code := errCode(t, e.client(), "POST", "/auth/login/mfa", api.SecondFactorRequest{Method: api.SecondFactorMethodTotp, Code: &otp}); st != 401 || code != "mfa_expired" {
		t.Fatalf("no pending: %d %s", st, code)
	}
	if code := c.do("POST", "/auth/login/mfa", api.SecondFactorRequest{Method: api.SecondFactorMethodTotp, Code: &otp}, nil); code != 200 {
		t.Fatalf("totp login: %d", code)
	}
	var me api.Me
	if code := c.do("GET", "/auth/me", nil, &me); code != 200 || me.Mfa == nil || !me.Mfa.Enabled || me.Mfa.VerifiedAt == nil {
		t.Fatalf("me: %d %+v", code, me.Mfa)
	}

	// Recovery code, once.
	r := e.client()
	r.do("POST", "/auth/login", api.LoginRequest{Username: ptr("alice"), Password: "user password 12"}, nil)
	if code := r.do("POST", "/auth/login/mfa", api.SecondFactorRequest{Method: api.SecondFactorMethodRecovery, Code: &codes[0]}, nil); code != 200 {
		t.Fatalf("recovery login: %d", code)
	}
	r2 := e.client()
	r2.do("POST", "/auth/login", api.LoginRequest{Username: ptr("alice"), Password: "user password 12"}, nil)
	if code := r2.do("POST", "/auth/login/mfa", api.SecondFactorRequest{Method: api.SecondFactorMethodRecovery, Code: &codes[0]}, nil); code != 401 {
		t.Fatalf("recovery reuse: %d", code)
	}

	// Step-up refreshes the confirmation time; stale sessions must step up.
	e.ageMFA(t, c)
	if st, code := errCode(t, c, "POST", "/auth/mfa/recovery-codes", nil); st != 403 || code != "step_up_required" {
		t.Fatalf("regenerate without step-up: %d %s", st, code)
	}
	next, _ := totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	if code := c.do("POST", "/auth/mfa/verify", api.SecondFactorRequest{Method: api.SecondFactorMethodTotp, Code: &next}, &st); code != 200 || st.VerifiedAt == nil {
		t.Fatalf("step-up: %d", code)
	}
	var rc api.RecoveryCodes
	if code := c.do("POST", "/auth/mfa/recovery-codes", nil, &rc); code != 200 || len(rc.Codes) != 10 {
		t.Fatalf("regenerate: %d", code)
	}

	// Disable with the password; then the password alone works again.
	if code := c.do("POST", "/auth/mfa/totp/disable", api.DisableTotpRequest{Password: ptr("wrong")}, nil); code != 400 {
		t.Fatalf("disable wrong password: %d", code)
	}
	if code := c.do("POST", "/auth/mfa/totp/disable", api.DisableTotpRequest{Password: ptr("user password 12")}, nil); code != 204 {
		t.Fatalf("disable: %d", code)
	}
	if code := e.client().do("POST", "/auth/login", api.LoginRequest{Username: ptr("alice"), Password: "user password 12"}, nil); code != 200 {
		t.Fatalf("login after disable: %d", code)
	}
}

// ageMFA makes the second-factor confirmation of c's session old.
func (e *env) ageMFA(t *testing.T, c *cl) {
	t.Helper()
	var sessions []api.Session
	c.do("GET", "/auth/sessions", nil, &sessions)
	for _, s := range sessions {
		if s.Current {
			if err := e.db.SetSessionMFA(context.Background(), s.Id, time.Now().Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("no current session")
}

func TestRequireMFA(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	if code := admin.do("POST", "/roles", api.CreateRoleRequest{Name: "secure-viewer", RequireMfa: ptr(true),
		Permissions: []string{auth.PermEnvironmentRead, auth.PermContainerRead}}, nil); code != 201 {
		t.Fatalf("create role: %d", code)
	}
	u := e.userWithRole(admin, "bob", "secure-viewer")
	if st, code := errCode(t, u, "GET", "/environments", nil); st != 403 || code != "mfa_setup_required" {
		t.Fatalf("before setup: %d %s", st, code)
	}
	var me api.Me
	if code := u.do("GET", "/auth/me", nil, &me); code != 200 || me.Mfa == nil || !me.Mfa.Required || !me.Mfa.SetupRequired {
		t.Fatalf("me: %d %+v", code, me.Mfa)
	}
	// Tokens cannot be created to get around it.
	if st, code := errCode(t, u, "POST", "/auth/tokens", api.CreateTokenRequest{Name: "x"}); st != 403 || code != "mfa_setup_required" {
		t.Fatalf("token: %d %s", st, code)
	}
	enableTOTP(t, u)
	if code := u.do("GET", "/environments", nil, nil); code != 200 {
		t.Fatalf("after setup: %d", code)
	}

	// An administrator can reset the factors of a user who lost the device.
	var users []api.User
	admin.do("GET", "/users", nil, &users)
	var id string
	for _, x := range users {
		if x.Username == "bob" {
			id = x.Id
		}
	}
	if code := admin.do("PATCH", "/users/"+id, api.UpdateUserRequest{ResetMfa: ptr(true)}, nil); code != 200 {
		t.Fatalf("reset: %d", code)
	}
	if code := u.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("sessions should end after reset: %d", code)
	}
	again := e.client()
	if code := again.do("POST", "/auth/login", api.LoginRequest{Username: ptr("bob"), Password: "user password 12"}, nil); code != 200 {
		t.Fatalf("login after reset: %d", code)
	}
	if st, code := errCode(t, again, "GET", "/environments", nil); st != 403 || code != "mfa_setup_required" {
		t.Fatalf("after reset: %d %s", st, code)
	}
}

// virtualKey is a software authenticator for tests.
type virtualKey struct {
	rp   virtualwebauthn.RelyingParty
	auth virtualwebauthn.Authenticator
}

func toMap(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func (k *virtualKey) register(t *testing.T, c *cl, name string) api.WebAuthnCredentialCreated {
	t.Helper()
	var o api.WebAuthnOptions
	if code := c.do("POST", "/auth/webauthn/credentials/options", nil, &o); code != 200 {
		t.Fatalf("registration options: %d", code)
	}
	raw, _ := json.Marshal(o.PublicKey)
	opts, err := virtualwebauthn.ParseAttestationOptions(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	cred := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
	resp := virtualwebauthn.CreateAttestationResponse(k.rp, k.auth, cred, *opts)
	k.auth.AddCredential(cred)
	var out api.WebAuthnCredentialCreated
	if code := c.do("POST", "/auth/webauthn/credentials", api.RegisterWebAuthnRequest{Name: &name, Credential: toMap(t, resp)}, &out); code != 201 {
		t.Fatalf("register: %d", code)
	}
	return out
}

func (k *virtualKey) assert(t *testing.T, o api.WebAuthnOptions) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(o.PublicKey)
	opts, err := virtualwebauthn.ParseAssertionOptions(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	cred := k.auth.FindAllowedCredential(*opts)
	if cred == nil {
		cred = &k.auth.Credentials[0] // discoverable: no allow list
	}
	return toMap(t, virtualwebauthn.CreateAssertionResponse(k.rp, k.auth, *cred, *opts))
}

func TestWebAuthn(t *testing.T) {
	e := newEnv(t)
	// WebAuthn needs a host name as relying party ID, not an IP address.
	if code := e.client().do("POST", "/auth/passkey/options", nil, nil); code != 409 {
		t.Fatalf("passkey options on an IP address: %d", code)
	}
	e.srv.URL = strings.Replace(e.srv.URL, "127.0.0.1", "localhost", 1)
	admin := e.admin()
	u := e.userWithRole(admin, "carol", auth.RoleViewer)
	var me api.Me
	u.do("GET", "/auth/me", nil, &me)
	key := &virtualKey{
		rp:   virtualwebauthn.RelyingParty{ID: "localhost", Name: "CON10ER", Origin: e.srv.URL},
		auth: virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{UserHandle: []byte(me.User.Id)}),
	}
	created := key.register(t, u, "YubiKey")
	if created.RecoveryCodes == nil || len(*created.RecoveryCodes) != 10 || created.Credential.Name != "YubiKey" {
		t.Fatalf("created: %+v", created)
	}

	// Second factor after the password.
	c := e.client()
	var mr api.MfaRequired
	if code := c.do("POST", "/auth/login", api.LoginRequest{Username: ptr("carol"), Password: "user password 12"}, &mr); code != 202 {
		t.Fatalf("login: %d", code)
	}
	if len(mr.Methods) != 2 || mr.Methods[0] != api.SecondFactorMethodWebauthn {
		t.Fatalf("methods: %v", mr.Methods)
	}
	var o api.WebAuthnOptions
	if code := c.do("POST", "/auth/login/webauthn/options", nil, &o); code != 200 {
		t.Fatalf("login options: %d", code)
	}
	assertion := key.assert(t, o)
	if code := c.do("POST", "/auth/login/mfa", api.SecondFactorRequest{Method: api.SecondFactorMethodWebauthn, Credential: &assertion}, nil); code != 200 {
		t.Fatalf("webauthn login: %d", code)
	}
	if code := c.do("GET", "/auth/me", nil, nil); code != 200 {
		t.Fatalf("me: %d", code)
	}

	// Passwordless with the discoverable credential.
	p := e.client()
	if code := p.do("POST", "/auth/passkey/options", nil, &o); code != 200 {
		t.Fatalf("passkey options: %d", code)
	}
	assertion = key.assert(t, o)
	var signedIn api.User
	if code := p.do("POST", "/auth/passkey/login", api.WebAuthnResponse{Credential: assertion}, &signedIn); code != 200 || signedIn.Username != "carol" {
		t.Fatalf("passkey login: %d %+v", code, signedIn)
	}
	// The same assertion cannot be replayed.
	if code := e.client().do("POST", "/auth/passkey/login", api.WebAuthnResponse{Credential: assertion}, nil); code != 401 {
		t.Fatalf("passkey replay: %d", code)
	}

	var list []api.WebAuthnCredential
	if code := p.do("GET", "/auth/webauthn/credentials", nil, &list); code != 200 || len(list) != 1 || list[0].LastUsedAt == nil {
		t.Fatalf("list: %d %+v", code, list)
	}
	if code := p.do("PATCH", "/auth/webauthn/credentials/"+list[0].Id, api.RenameWebAuthnRequest{Name: "Laptop"}, nil); code != 200 {
		t.Fatalf("rename: %d", code)
	}

	// Deleting needs a recent confirmation: step up with the key.
	e.ageMFA(t, p)
	if st, code := errCode(t, p, "DELETE", "/auth/webauthn/credentials/"+list[0].Id, nil); st != 403 || code != "step_up_required" {
		t.Fatalf("delete stale: %d %s", st, code)
	}
	if code := p.do("POST", "/auth/mfa/webauthn/options", nil, &o); code != 200 {
		t.Fatalf("step-up options: %d", code)
	}
	assertion = key.assert(t, o)
	if code := p.do("POST", "/auth/mfa/verify", api.SecondFactorRequest{Method: api.SecondFactorMethodWebauthn, Credential: &assertion}, nil); code != 200 {
		t.Fatalf("step-up: %d", code)
	}
	if code := p.do("DELETE", "/auth/webauthn/credentials/"+list[0].Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := e.client().do("POST", "/auth/login", api.LoginRequest{Username: ptr("carol"), Password: "user password 12"}, nil); code != 200 {
		t.Fatalf("password login without factors: %d", code)
	}
}

// totpAt returns the code of secret at now+offset.
func totpAt(t *testing.T, secret string, offset time.Duration) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, time.Now().Add(offset))
	if err != nil {
		t.Fatal(err)
	}
	return code
}
