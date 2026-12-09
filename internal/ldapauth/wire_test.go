package ldapauth

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/go-ldap/ldap/v3"

	"github.com/callmetechie/con10er/internal/testutil/fakeldap"
)

// TestWireProtocol runs against a server speaking the real protocol, so the
// default dialer and go-ldap encoding are exercised end to end.
func TestWireProtocol(t *testing.T) {
	s, err := fakeldap.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	s.SetPassword(svcDN, "svcpw")
	s.SetPassword(aliceDN, "alicepw")
	s.SetResult("ou=people,dc=example,dc=org", "(&(objectClass=person)(uid=alice))",
		ldap.NewEntry(aliceDN, map[string][]string{"uid": {"alice"}, "mail": {"alice@example.org"}, "cn": {"Alice"}}))
	s.SetResult("ou=groups,dc=example,dc=org", "(&(objectClass=groupOfNames)(member=uid=alice,ou=people,dc=example,dc=org))",
		ldap.NewEntry("cn=devs,ou=groups,dc=example,dc=org", map[string][]string{"cn": {"devs"}}))
	cfg := baseConfig()
	cfg.URL, cfg.AllowPlaintext = s.URL(), true
	a, err := New(cfg, WithNetDialer(&net.Dialer{}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := a.TestConnection(ctx); err != nil {
		t.Fatal(err)
	}
	id, err := a.Authenticate(ctx, "alice", "alicepw")
	if err != nil {
		t.Fatal(err)
	}
	if id.DN != aliceDN || id.Email != "alice@example.org" || !slices.Equal(id.Groups, []string{"devs"}) {
		t.Fatalf("identity %+v", id)
	}
	if _, err := a.Authenticate(ctx, "alice", "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := a.Authenticate(ctx, "bob", "x"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	if !strings.Contains(strings.Join(s.Log(), "\n"), "bind "+aliceDN) {
		t.Fatalf("log: %v", s.Log())
	}
}
