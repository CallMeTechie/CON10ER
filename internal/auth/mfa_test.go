package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestTOTPFlow(t *testing.T) {
	s, db, clk := newTestService(t)
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "me", "", "long enough password", RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	m := func() ClientMeta { n++; return ClientMeta{IP: "ip" + string(rune('a'+n))} }

	secret, uri, err := s.BeginTOTP(ctx, u)
	if err != nil || secret == "" || uri == "" {
		t.Fatalf("begin: %v %q", err, uri)
	}
	// Not active before confirmation.
	if r, err := s.Login(ctx, "me", "long enough password", m()); err != nil || r.SessionToken == "" {
		t.Fatalf("login before confirm: %+v %v", r, err)
	}
	if _, err := s.ConfirmTOTP(ctx, u, "000000"); !errors.Is(err, ErrInvalidSecondFactor) {
		t.Fatalf("wrong confirm: %v", err)
	}
	code, _ := totp.GenerateCode(secret, clk.t)
	codes, err := s.ConfirmTOTP(ctx, u, code)
	if err != nil || len(codes) != RecoveryCodeCount {
		t.Fatalf("confirm: %v %d", err, len(codes))
	}
	if _, _, err := s.BeginTOTP(ctx, u); !errors.Is(err, ErrTOTPEnabled) {
		t.Fatalf("re-begin: %v", err)
	}

	// Password login now needs a second factor.
	r, err := s.Login(ctx, "me", "long enough password", m())
	if err != nil || r.SessionToken != "" || r.PendingToken == "" {
		t.Fatalf("pending: %+v %v", r, err)
	}
	if len(r.Methods) != 2 || r.Methods[0] != MethodTOTP || r.Methods[1] != MethodRecovery {
		t.Fatalf("methods: %v", r.Methods)
	}
	// The code used for confirmation cannot be replayed.
	if _, _, err := s.CompleteLogin(ctx, r.PendingToken, SecondFactor{Method: MethodTOTP, Code: code}, RelyingParty{}, m()); !errors.Is(err, ErrInvalidSecondFactor) {
		t.Fatalf("replay: %v", err)
	}
	clk.t = clk.t.Add(30 * time.Second)
	code, _ = totp.GenerateCode(secret, clk.t)
	_, raw, err := s.CompleteLogin(ctx, r.PendingToken, SecondFactor{Method: MethodTOTP, Code: code}, RelyingParty{}, m())
	if err != nil || raw == "" {
		t.Fatalf("complete: %v", err)
	}
	_, sess, err := s.Authenticate(ctx, raw)
	if err != nil || sess.MFAAt == nil || !s.MFAFresh(sess, 5*time.Minute) {
		t.Fatalf("session mfa: %+v %v", sess, err)
	}
	// The pending login is consumed.
	if _, _, err := s.CompleteLogin(ctx, r.PendingToken, SecondFactor{Method: MethodTOTP, Code: code}, RelyingParty{}, m()); !errors.Is(err, ErrChallengeMissing) {
		t.Fatalf("reuse pending: %v", err)
	}

	// Recovery code works once.
	r, _ = s.Login(ctx, "me", "long enough password", m())
	if _, _, err := s.CompleteLogin(ctx, r.PendingToken, SecondFactor{Method: MethodRecovery, Code: codes[0]}, RelyingParty{}, m()); err != nil {
		t.Fatalf("recovery: %v", err)
	}
	r, _ = s.Login(ctx, "me", "long enough password", m())
	if _, _, err := s.CompleteLogin(ctx, r.PendingToken, SecondFactor{Method: MethodRecovery, Code: codes[0]}, RelyingParty{}, m()); !errors.Is(err, ErrInvalidSecondFactor) {
		t.Fatalf("recovery reuse: %v", err)
	}
	st, _ := s.MFAStatus(ctx, u)
	if st.RecoveryRemaining != RecoveryCodeCount-1 {
		t.Fatalf("remaining: %d", st.RecoveryRemaining)
	}

	// Pending logins expire.
	r, _ = s.Login(ctx, "me", "long enough password", m())
	clk.t = clk.t.Add(PendingLoginTTL + time.Second)
	code, _ = totp.GenerateCode(secret, clk.t)
	if _, _, err := s.CompleteLogin(ctx, r.PendingToken, SecondFactor{Method: MethodTOTP, Code: code}, RelyingParty{}, m()); !errors.Is(err, ErrChallengeMissing) {
		t.Fatalf("expired: %v", err)
	}

	// Disable needs the password or a code.
	u, _ = db.GetUser(ctx, u.ID)
	if err := s.DisableTOTP(ctx, u, "wrong", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("disable wrong: %v", err)
	}
	if err := s.DisableTOTP(ctx, u, "long enough password", ""); err != nil {
		t.Fatal(err)
	}
	st, _ = s.MFAStatus(ctx, u)
	if st.Enabled() || st.RecoveryRemaining != 0 {
		t.Fatalf("after disable: %+v", st)
	}
	if r, err := s.Login(ctx, "me", "long enough password", m()); err != nil || r.SessionToken == "" {
		t.Fatalf("login after disable: %v", err)
	}
}

func TestSecondFactorLockout(t *testing.T) {
	s, _, clk := newTestService(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, "me", "", "long enough password", RoleViewer)
	secret, _, _ := s.BeginTOTP(ctx, u)
	code, _ := totp.GenerateCode(secret, clk.t)
	if _, err := s.ConfirmTOTP(ctx, u, code); err != nil {
		t.Fatal(err)
	}
	r, _ := s.Login(ctx, "me", "long enough password", ClientMeta{IP: "x"})
	for i := range maxSecondFactorAttempts {
		_, _, err := s.CompleteLogin(ctx, r.PendingToken, SecondFactor{Method: MethodTOTP, Code: "123456"}, RelyingParty{},
			ClientMeta{IP: "ip" + string(rune('a'+i))})
		if !errors.Is(err, ErrInvalidSecondFactor) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	// The pending login is gone and the account is locked.
	if _, _, err := s.CompleteLogin(ctx, r.PendingToken, SecondFactor{Method: MethodTOTP, Code: "123456"}, RelyingParty{}, ClientMeta{IP: "z"}); !errors.Is(err, ErrChallengeMissing) {
		t.Fatalf("after attempts: %v", err)
	}
	var le *LockedError
	if _, err := s.Login(ctx, "me", "long enough password", ClientMeta{IP: "z"}); !errors.As(err, &le) {
		t.Fatalf("locked: %v", err)
	}
}
