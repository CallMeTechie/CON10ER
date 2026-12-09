package ldapauth

import (
	"context"
	"crypto/tls"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// fakeConn simulates a directory: binds check a password map, searches are
// answered by a callback. Every call is recorded.
type fakeConn struct {
	mu        sync.Mutex
	passwords map[string]string
	search    func(r *ldap.SearchRequest) (*ldap.SearchResult, error)
	calls     []string
	boundAs   string
	startTLS  bool
	closed    bool
	block     chan struct{} // if set, Search blocks until closed
}

func (f *fakeConn) Bind(dn, pw string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "bind "+dn)
	if want, ok := f.passwords[dn]; ok && pw != "" && want == pw {
		f.boundAs = dn
		return nil
	}
	return ldap.NewError(ldap.LDAPResultInvalidCredentials, errors.New("invalid credentials"))
}

func (f *fakeConn) Search(r *ldap.SearchRequest) (*ldap.SearchResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, "search("+f.boundAs+") "+r.BaseDN+" "+r.Filter)
	block := f.block
	f.mu.Unlock()
	if block != nil {
		<-block
		return nil, ldap.NewError(ldap.ErrorNetwork, errors.New("connection closed"))
	}
	return f.search(r)
}

func (f *fakeConn) StartTLS(*tls.Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "starttls")
	f.startTLS = true
	return nil
}

func (f *fakeConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed && f.block != nil {
		close(f.block)
	}
	f.closed = true
	return nil
}

const (
	svcDN   = "cn=svc,dc=example,dc=org"
	aliceDN = "uid=alice,ou=people,dc=example,dc=org"
)

func entry(dn string, attrs map[string][]string) *ldap.Entry {
	return ldap.NewEntry(dn, attrs)
}

func newDir() *fakeConn {
	return &fakeConn{
		passwords: map[string]string{svcDN: "svcpw", aliceDN: "alicepw"},
		search: func(r *ldap.SearchRequest) (*ldap.SearchResult, error) {
			switch {
			case r.BaseDN == "ou=people,dc=example,dc=org" && r.Filter == "(&(objectClass=person)(uid=alice))":
				return &ldap.SearchResult{Entries: []*ldap.Entry{entry(aliceDN, map[string][]string{
					"uid": {"alice"}, "mail": {"alice@example.org"}, "cn": {"Alice A"},
					"memberOf": {"cn=admins,ou=groups,dc=example,dc=org", "CN=Ops\\, Team,ou=groups,dc=example,dc=org"},
				})}}, nil
			case r.BaseDN == "ou=people,dc=example,dc=org" && r.Filter == "(&(objectClass=person)(uid=dup))":
				return &ldap.SearchResult{Entries: []*ldap.Entry{entry("uid=a,dc=x", nil), entry("uid=b,dc=x", nil)}}, nil
			case r.BaseDN == "ou=people,dc=example,dc=org" && r.Filter == "(&(objectClass=person)(uid=many))":
				return &ldap.SearchResult{}, ldap.NewError(ldap.LDAPResultSizeLimitExceeded, errors.New("size limit"))
			case r.BaseDN == "ou=groups,dc=example,dc=org":
				if r.Filter != "(&(objectClass=groupOfNames)(member=uid=alice,ou=people,dc=example,dc=org))" {
					return &ldap.SearchResult{}, nil
				}
				return &ldap.SearchResult{Entries: []*ldap.Entry{
					entry("cn=devs,ou=groups,dc=example,dc=org", map[string][]string{"cn": {"devs"}}),
					entry("cn=ops,ou=groups,dc=example,dc=org", nil),
					entry("cn=devs,ou=other,dc=example,dc=org", map[string][]string{"cn": {"devs"}}),
				}}, nil
			case r.Scope == ldap.ScopeBaseObject:
				return &ldap.SearchResult{Entries: []*ldap.Entry{entry(r.BaseDN, nil)}}, nil
			}
			return &ldap.SearchResult{}, nil
		},
	}
}

func baseConfig() Config {
	return Config{
		URL: "ldaps://ldap.example.org", BindDN: svcDN, BindPassword: "svcpw",
		UserBaseDN: "ou=people,dc=example,dc=org", GroupBaseDN: "ou=groups,dc=example,dc=org",
	}
}

func newAuth(t *testing.T, cfg Config, fc *fakeConn) *Authenticator {
	t.Helper()
	a, err := New(cfg, WithDialer(func(_ context.Context, u string, tc *tls.Config, _ time.Duration) (Conn, error) {
		if u != cfg.URL || tc.ServerName != "ldap.example.org" || tc.MinVersion < tls.VersionTLS12 {
			t.Errorf("dial %s %+v", u, tc)
		}
		return fc, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAuthenticateGroupSearch(t *testing.T) {
	fc := newDir()
	a := newAuth(t, baseConfig(), fc)
	id, err := a.Authenticate(context.Background(), "alice", "alicepw")
	if err != nil {
		t.Fatal(err)
	}
	if id.DN != aliceDN || id.Username != "alice" || id.Email != "alice@example.org" || id.Name != "Alice A" {
		t.Fatalf("identity %+v", id)
	}
	if !slices.Equal(id.Groups, []string{"devs", "ops"}) {
		t.Fatalf("groups %v", id.Groups)
	}
	want := []string{
		"bind " + svcDN,
		"search(" + svcDN + ") ou=people,dc=example,dc=org (&(objectClass=person)(uid=alice))",
		"bind " + aliceDN,
		"bind " + svcDN,
		"search(" + svcDN + ") ou=groups,dc=example,dc=org (&(objectClass=groupOfNames)(member=uid=alice,ou=people,dc=example,dc=org))",
	}
	if !slices.Equal(fc.calls, want) {
		t.Fatalf("calls:\n%s", strings.Join(fc.calls, "\n"))
	}
	if !fc.closed {
		t.Fatal("connection not closed")
	}
}

func TestAuthenticateMemberOf(t *testing.T) {
	cfg := baseConfig()
	cfg.UseMemberOf = true
	fc := newDir()
	id, err := newAuth(t, cfg, fc).Authenticate(context.Background(), "alice", "alicepw")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(id.Groups, []string{"admins", "Ops, Team"}) {
		t.Fatalf("groups %v", id.Groups)
	}
	for _, c := range fc.calls {
		if strings.Contains(c, "ou=groups") {
			t.Fatalf("group search with memberOf: %s", c)
		}
	}
}

func TestAuthenticateErrors(t *testing.T) {
	cases := []struct {
		user, pw string
		want     error
	}{
		{"alice", "", ErrInvalidCredentials},
		{"", "x", ErrInvalidCredentials},
		{" alice", "alicepw", ErrInvalidCredentials},
		{"alice", "wrong", ErrInvalidCredentials},
		{"nobody", "x", ErrUserNotFound},
		{"dup", "x", ErrMultipleUsers},
		{"many", "x", ErrMultipleUsers},
	}
	for _, tc := range cases {
		fc := newDir()
		_, err := newAuth(t, baseConfig(), fc).Authenticate(context.Background(), tc.user, tc.pw)
		if !errors.Is(err, tc.want) {
			t.Errorf("%q/%q: got %v, want %v", tc.user, tc.pw, err, tc.want)
		}
		if tc.pw == "" && len(fc.calls) != 0 {
			t.Errorf("empty password reached the server: %v", fc.calls)
		}
	}
}

func TestInjectionIsEscaped(t *testing.T) {
	fc := newDir()
	_, err := newAuth(t, baseConfig(), fc).Authenticate(context.Background(), "*)(uid=*))(|(uid=*", "x")
	if !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("got %v", err)
	}
	want := `(&(objectClass=person)(uid=\2a\29\28uid=\2a\29\29\28|\28uid=\2a))`
	if !strings.HasSuffix(fc.calls[1], want) {
		t.Fatalf("filter not escaped: %s", fc.calls[1])
	}
}

func TestServiceBindFailure(t *testing.T) {
	cfg := baseConfig()
	cfg.BindPassword = "wrong"
	_, err := newAuth(t, cfg, newDir()).Authenticate(context.Background(), "alice", "alicepw")
	if !errors.Is(err, ErrServiceBind) || errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("got %v", err)
	}
}

func TestStartTLSAndTestConnection(t *testing.T) {
	cfg := baseConfig()
	cfg.URL, cfg.StartTLS = "ldap://ldap.example.org:389", true
	fc := newDir()
	if err := newAuth(t, cfg, fc).TestConnection(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fc.calls) < 2 || fc.calls[0] != "starttls" || fc.calls[1] != "bind "+svcDN {
		t.Fatalf("StartTLS must precede bind: %v", fc.calls)
	}
}

func TestContextCancelClosesConnection(t *testing.T) {
	fc := newDir()
	fc.block = make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := newAuth(t, baseConfig(), fc).Authenticate(ctx, "alice", "alicepw")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestBuildFilter(t *testing.T) {
	got := BuildFilter("(&(uid={username})(member={dn}))", `a*b(c)\d`, "cn=x\\,y,dc=z")
	want := `(&(uid=a\2ab\28c\29\5cd)(member=cn=x\5c,y,dc=z))`
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if _, err := ldap.CompileFilter(got); err != nil {
		t.Fatal(err)
	}
	if got := BuildFilter(ADUserFilter, "bob", ""); got != "(&(objectClass=user)(sAMAccountName=bob))" {
		t.Fatal(got)
	}
}

func TestGroupNameFromDN(t *testing.T) {
	for dn, want := range map[string]string{
		"cn=admins,ou=g,dc=x":    "admins",
		"CN=Domain Admins,DC=ad": "Domain Admins",
		"ou=team,dc=x":           "",
		"not a dn":               "",
		`cn=a\2cb,dc=x`:          "a,b",
		"cn=multi+uid=u,dc=x":    "multi",
	} {
		if got := GroupNameFromDN(dn, "cn"); got != want {
			t.Errorf("%q: got %q, want %q", dn, got, want)
		}
	}
}

func TestValidate(t *testing.T) {
	if err := baseConfig().Validate(); err != nil {
		t.Fatal(err)
	}
	ad := ActiveDirectory()
	ad.URL, ad.UserBaseDN, ad.BindDN, ad.BindPassword = "ldaps://dc.corp.example", "DC=corp,DC=example", "CN=svc,DC=corp,DC=example", "pw"
	if err := ad.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(c *Config){
		"http scheme":         func(c *Config) { c.URL = "http://x" },
		"plaintext":           func(c *Config) { c.URL = "ldap://x" },
		"ldaps+starttls":      func(c *Config) { c.StartTLS = true },
		"path":                func(c *Config) { c.URL = "ldaps://x/dc=x" },
		"no base":             func(c *Config) { c.UserBaseDN = "" },
		"bad base":            func(c *Config) { c.UserBaseDN = "not a dn" },
		"bind without pw":     func(c *Config) { c.BindPassword = "" },
		"filter w/o username": func(c *Config) { c.UserFilter = "(uid=x)" },
		"broken filter":       func(c *Config) { c.UserFilter = "(uid={username}" },
		"group filter w/o ph": func(c *Config) { c.GroupFilter = "(cn=x)" },
		"bad attribute":       func(c *Config) { c.EmailAttribute = "mail)(x" },
		"bad CA":              func(c *Config) { c.RootCAs = "garbage" },
	}
	for name, m := range bad {
		c := baseConfig()
		m(&c)
		if err := c.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%s accepted", name)
		}
	}
	c := baseConfig()
	c.URL, c.AllowPlaintext = "ldap://x", true
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c = baseConfig()
	c.BindDN, c.BindPassword = "", ""
	if err := c.Validate(); err != nil {
		t.Fatalf("anonymous search: %v", err)
	}
}

func TestDefaultDialerUnreachable(t *testing.T) {
	cfg := baseConfig()
	cfg.URL, cfg.Timeout = "ldaps://127.0.0.1:1", time.Second
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.TestConnection(context.Background()); err == nil {
		t.Fatal("expected connection error")
	}
}
