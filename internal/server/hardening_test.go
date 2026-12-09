package server

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
)

func TestSecurityHeadersAndHSTS(t *testing.T) {
	proxy := netip.MustParsePrefix("192.0.2.0/24") // httptest's RemoteAddr is 192.0.2.1
	h := New(Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), DB: fakeDB{}, WebUI: webFS})
	behindProxy := New(Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), DB: fakeDB{}, WebUI: webFS,
		TrustedProxies: []netip.Prefix{proxy}})

	cases := []struct {
		name     string
		handler  http.Handler
		tls      bool
		fwdProto string
		hsts     bool
	}{
		{"plain http", h, false, "", false},
		{"direct tls", h, true, "", true},
		{"forwarded https from untrusted peer", h, false, "https", false},
		{"forwarded https from trusted proxy", behindProxy, false, "https", true},
		{"forwarded http from trusted proxy", behindProxy, false, "http", false},
	}
	for _, c := range cases {
		for _, path := range []string{"/", "/api/v1/system/info"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			if c.tls {
				req.TLS = &tls.ConnectionState{}
			}
			if c.fwdProto != "" {
				req.Header.Set("X-Forwarded-Proto", c.fwdProto)
			}
			rec := httptest.NewRecorder()
			c.handler.ServeHTTP(rec, req)
			hdr := rec.Header()
			if got := hdr.Get("Strict-Transport-Security") != ""; got != c.hsts {
				t.Errorf("%s %s: HSTS = %q, want present %v", c.name, path, hdr.Get("Strict-Transport-Security"), c.hsts)
			}
			for k, want := range map[string]string{
				"X-Content-Type-Options":       "nosniff",
				"X-Frame-Options":              "DENY",
				"Referrer-Policy":              "no-referrer",
				"Cross-Origin-Opener-Policy":   "same-origin",
				"Cross-Origin-Resource-Policy": "same-origin",
			} {
				if hdr.Get(k) != want {
					t.Errorf("%s %s: %s = %q, want %q", c.name, path, k, hdr.Get(k), want)
				}
			}
			if !strings.Contains(hdr.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
				t.Errorf("%s %s: CSP %q", c.name, path, hdr.Get("Content-Security-Policy"))
			}
		}
	}
}

// Oversized bodies are refused before they are decoded, also for endpoints
// that need no login.
func TestRequestBodyLimit(t *testing.T) {
	e := newEnv(t)
	big := `{"username":"` + strings.Repeat("a", maxAPIBody+1) + `","password":"x"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(big))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.srv.Config.Handler.ServeHTTP(rec, req)
	var apiErr api.Error
	if rec.Code != http.StatusRequestEntityTooLarge || json.Unmarshal(rec.Body.Bytes(), &apiErr) != nil || apiErr.Code != "too_large" {
		t.Fatalf("oversized login: %d %s", rec.Code, rec.Body)
	}

	// A normal request still works.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"nobody","password":"wrong password"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	e.srv.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("normal login: %d %s", rec.Code, rec.Body)
	}
}

func expectRateLimited(t *testing.T, name string, attempt func() int) {
	t.Helper()
	for i := 0; i < 30; i++ {
		switch code := attempt(); code {
		case http.StatusTooManyRequests:
			if i < 5 {
				t.Fatalf("%s: limited after only %d attempts", name, i)
			}
			return
		case http.StatusOK, http.StatusNoContent:
			t.Fatalf("%s: attempt %d succeeded", name, i)
		}
	}
	t.Fatalf("%s: never rate limited", name)
}

// A taken-over session must not be able to guess the current password or
// the second factor without limit.
func TestSessionSecretChecksRateLimited(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	code := "000000"
	expectRateLimited(t, "step-up", func() int {
		return admin.do("POST", "/auth/mfa/verify", api.SecondFactorRequest{Method: api.SecondFactorMethodTotp, Code: &code}, nil)
	})

	user := e.userWithRole(admin, "pwuser", auth.RoleViewer)
	expectRateLimited(t, "change password", func() int {
		return user.do("PUT", "/auth/me/password", api.ChangePasswordRequest{CurrentPassword: "wrong password 1", NewPassword: "new password 123"}, nil)
	})
}

// Enrollment needs no login; invalid tokens are throttled before they reach
// the database and the audit log.
func TestEnrollFailuresThrottled(t *testing.T) {
	e := newEnv(t)
	body, _ := json.Marshal(map[string]string{"token": "c10e_invalid", "csr": "x"})
	var codes []int
	for i := 0; i < enrollFailureBurst+3; i++ {
		res, err := http.Post(e.srv.URL+"/agent/v1/enroll", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		codes = append(codes, res.StatusCode)
	}
	for i, c := range codes {
		want := http.StatusUnauthorized
		if i >= enrollFailureBurst {
			want = http.StatusTooManyRequests
		}
		if c != want {
			t.Fatalf("attempt %d: %d, want %d (all: %v)", i, c, want, codes)
		}
	}
}
