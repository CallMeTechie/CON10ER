// Package ldapauth authenticates users against an LDAP directory or Active
// Directory with the search-and-bind method (RFC 4511) and reads their
// group memberships.
//
// Flow of Authenticate: connect (LDAPS or StartTLS) → bind as service
// account → search the user (exactly one match) → bind as the user's DN with
// the given password → rebind as service account → read groups (memberOf or
// a group search). Every value inserted into a filter is escaped (RFC 4515).
package ldapauth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// Placeholders in filters.
const (
	PlaceholderUsername = "{username}"
	PlaceholderDN       = "{dn}"
)

// Default filters and attributes.
const (
	DefaultUserFilter   = "(&(objectClass=person)(uid={username}))"
	ADUserFilter        = "(&(objectClass=user)(sAMAccountName={username}))"
	DefaultGroupFilter  = "(&(objectClass=groupOfNames)(member={dn}))"
	ADGroupFilter       = "(&(objectClass=group)(member={dn}))"
	ADNestedGroupFilter = "(&(objectClass=group)(member:1.2.840.113556.1.4.1941:={dn}))"
	DefaultTimeout      = 10 * time.Second
)

// Errors returned by Authenticate. Callers should answer ErrInvalidCredentials
// and ErrUserNotFound identically to the client to avoid user enumeration.
var (
	ErrInvalidConfig      = errors.New("ldap: invalid configuration")
	ErrInvalidCredentials = errors.New("ldap: invalid credentials")
	ErrUserNotFound       = errors.New("ldap: user not found")
	ErrMultipleUsers      = errors.New("ldap: user filter matches more than one entry")
	ErrServiceBind        = errors.New("ldap: service account bind failed")
)

// Config describes one LDAP / AD directory.
type Config struct {
	// URL is ldap://host[:port] or ldaps://host[:port].
	URL string
	// StartTLS upgrades an ldap:// connection before any bind.
	StartTLS bool
	// AllowPlaintext permits ldap:// without StartTLS (passwords travel in
	// clear text). Discouraged; for lab setups only.
	AllowPlaintext bool
	// InsecureSkipVerify disables certificate verification. Discouraged.
	InsecureSkipVerify bool
	// RootCAs is an optional PEM bundle trusted instead of the system pool.
	RootCAs string

	// BindDN and BindPassword are the service account. An empty BindDN
	// searches anonymously.
	BindDN       string
	BindPassword string

	UserBaseDN string
	// UserFilter must contain {username}. Default DefaultUserFilter.
	UserFilter        string
	UsernameAttribute string // default uid
	EmailAttribute    string // default mail
	NameAttribute     string // default cn

	// GroupBaseDN enables the group search; empty and UseMemberOf false
	// means no groups are read.
	GroupBaseDN string
	// GroupFilter may contain {dn} and {username}. Default DefaultGroupFilter.
	GroupFilter        string
	GroupNameAttribute string // default cn
	// UseMemberOf reads groups from the user's memberOf attribute (AD,
	// OpenLDAP memberof overlay) instead of searching. The group name is the
	// value of the first RDN with GroupNameAttribute.
	UseMemberOf bool

	// Timeout for connecting and for each operation. Default DefaultTimeout.
	Timeout time.Duration
}

// ActiveDirectory returns a configuration preset for Active Directory.
func ActiveDirectory() Config {
	return Config{
		UserFilter:         ADUserFilter,
		UsernameAttribute:  "sAMAccountName",
		EmailAttribute:     "mail",
		NameAttribute:      "displayName",
		GroupFilter:        ADGroupFilter,
		GroupNameAttribute: "cn",
		UseMemberOf:        true,
	}
}

// LogValue redacts the bind password.
func (c Config) LogValue() slog.Value {
	pw := ""
	if c.BindPassword != "" {
		pw = "[redacted]"
	}
	return slog.GroupValue(
		slog.String("url", c.URL),
		slog.Bool("startTls", c.StartTLS),
		slog.String("bindDn", c.BindDN),
		slog.String("bindPassword", pw),
		slog.String("userBaseDn", c.UserBaseDN),
		slog.String("userFilter", c.UserFilter),
		slog.String("groupBaseDn", c.GroupBaseDN),
	)
}

func (c Config) withDefaults() Config {
	def := func(s *string, v string) {
		if *s == "" {
			*s = v
		}
	}
	def(&c.UserFilter, DefaultUserFilter)
	def(&c.UsernameAttribute, "uid")
	def(&c.EmailAttribute, "mail")
	def(&c.NameAttribute, "cn")
	def(&c.GroupFilter, DefaultGroupFilter)
	def(&c.GroupNameAttribute, "cn")
	if c.Timeout <= 0 {
		c.Timeout = DefaultTimeout
	}
	return c
}

// Validate checks the configuration without contacting the server.
func (c Config) Validate() error {
	c = c.withDefaults()
	u, err := url.Parse(c.URL)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return fmt.Errorf("%w: URL must be ldap://host[:port] or ldaps://host[:port]", ErrInvalidConfig)
	}
	switch u.Scheme {
	case "ldaps":
		if c.StartTLS {
			return fmt.Errorf("%w: StartTLS cannot be combined with ldaps://", ErrInvalidConfig)
		}
	case "ldap":
		if !c.StartTLS && !c.AllowPlaintext {
			return fmt.Errorf("%w: ldap:// requires StartTLS (or explicitly allowed plaintext)", ErrInvalidConfig)
		}
	default:
		return fmt.Errorf("%w: URL scheme must be ldap or ldaps", ErrInvalidConfig)
	}
	if c.RootCAs != "" {
		if !x509.NewCertPool().AppendCertsFromPEM([]byte(c.RootCAs)) {
			return fmt.Errorf("%w: RootCAs contains no PEM certificate", ErrInvalidConfig)
		}
	}
	if c.BindDN != "" {
		if _, err := ldap.ParseDN(c.BindDN); err != nil {
			return fmt.Errorf("%w: bind DN: %w", ErrInvalidConfig, err)
		}
		if c.BindPassword == "" {
			return fmt.Errorf("%w: bind password is required with a bind DN", ErrInvalidConfig)
		}
	}
	if c.UserBaseDN == "" {
		return fmt.Errorf("%w: user base DN is required", ErrInvalidConfig)
	}
	if _, err := ldap.ParseDN(c.UserBaseDN); err != nil {
		return fmt.Errorf("%w: user base DN: %w", ErrInvalidConfig, err)
	}
	if !strings.Contains(c.UserFilter, PlaceholderUsername) {
		return fmt.Errorf("%w: user filter must contain %s", ErrInvalidConfig, PlaceholderUsername)
	}
	if _, err := ldap.CompileFilter(BuildFilter(c.UserFilter, "x", "cn=x")); err != nil {
		return fmt.Errorf("%w: user filter: %w", ErrInvalidConfig, err)
	}
	for _, a := range []string{c.UsernameAttribute, c.EmailAttribute, c.NameAttribute, c.GroupNameAttribute} {
		if !validAttr(a) {
			return fmt.Errorf("%w: invalid attribute name %q", ErrInvalidConfig, a)
		}
	}
	if c.GroupBaseDN != "" && !c.UseMemberOf {
		if _, err := ldap.ParseDN(c.GroupBaseDN); err != nil {
			return fmt.Errorf("%w: group base DN: %w", ErrInvalidConfig, err)
		}
		if !strings.Contains(c.GroupFilter, PlaceholderDN) && !strings.Contains(c.GroupFilter, PlaceholderUsername) {
			return fmt.Errorf("%w: group filter must contain %s or %s", ErrInvalidConfig, PlaceholderDN, PlaceholderUsername)
		}
		if _, err := ldap.CompileFilter(BuildFilter(c.GroupFilter, "x", "cn=x")); err != nil {
			return fmt.Errorf("%w: group filter: %w", ErrInvalidConfig, err)
		}
	}
	return nil
}

// validAttr accepts attribute descriptions (RFC 4512: keystring or OID,
// optionally with options).
func validAttr(a string) bool {
	if a == "" {
		return false
	}
	for _, r := range a {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == ';'
		if !ok {
			return false
		}
	}
	return true
}

// BuildFilter replaces {username} and {dn} in a filter template with the
// RFC 4515-escaped values.
func BuildFilter(template, username, dn string) string {
	return strings.NewReplacer(
		PlaceholderUsername, ldap.EscapeFilter(username),
		PlaceholderDN, ldap.EscapeFilter(dn),
	).Replace(template)
}

// Identity is an authenticated directory user. Accounts should be linked by
// directory + DN (or a stable attribute), not by display values.
type Identity struct {
	DN       string
	Username string
	Email    string
	Name     string
	Groups   []string
}

// Conn is the subset of an LDAP connection used here; *ldap.Conn
// implements it.
type Conn interface {
	Bind(username, password string) error
	Search(*ldap.SearchRequest) (*ldap.SearchResult, error)
	StartTLS(*tls.Config) error
	Close() error
}

// Dialer opens a connection to the URL with the given TLS configuration
// (used for ldaps://).
type Dialer func(ctx context.Context, rawURL string, tlsConf *tls.Config, timeout time.Duration) (Conn, error)

// Option configures an Authenticator.
type Option func(*Authenticator)

// WithDialer replaces the connection factory (tests, custom transports).
func WithDialer(d Dialer) Option { return func(a *Authenticator) { a.dial = d } }

// WithNetDialer sets the net.Dialer used for TCP connections, e.g. one
// whose Control function enforces an outbound network policy.
func WithNetDialer(nd *net.Dialer) Option { return func(a *Authenticator) { a.netDialer = nd } }

// Authenticator authenticates against one directory. It opens a fresh
// connection per call and is safe for concurrent use.
type Authenticator struct {
	cfg       Config
	tls       *tls.Config
	dial      Dialer
	netDialer *net.Dialer
}

// New validates cfg and returns an Authenticator.
func New(cfg Config, opts ...Option) (*Authenticator, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	cfg = cfg.withDefaults()
	u, _ := url.Parse(cfg.URL)
	tc := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		ServerName:         u.Hostname(),
		InsecureSkipVerify: cfg.InsecureSkipVerify, //nolint:gosec // explicit, discouraged opt-in
	}
	if cfg.RootCAs != "" {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM([]byte(cfg.RootCAs))
		tc.RootCAs = pool
	}
	a := &Authenticator{cfg: cfg, tls: tc}
	for _, o := range opts {
		o(a)
	}
	if a.dial == nil {
		a.dial = a.defaultDial
	}
	return a, nil
}

func (a *Authenticator) defaultDial(ctx context.Context, rawURL string, tlsConf *tls.Config, timeout time.Duration) (Conn, error) {
	nd := &net.Dialer{Timeout: timeout}
	if a.netDialer != nil {
		cp := *a.netDialer
		nd = &cp
		if nd.Timeout == 0 || nd.Timeout > timeout {
			nd.Timeout = timeout
		}
	}
	if dl, ok := ctx.Deadline(); ok && (nd.Deadline.IsZero() || dl.Before(nd.Deadline)) {
		nd.Deadline = dl
	}
	c, err := ldap.DialURL(rawURL, ldap.DialWithDialer(nd), ldap.DialWithTLSConfig(tlsConf))
	if err != nil {
		return nil, err
	}
	c.SetTimeout(timeout)
	return c, nil
}

// connect dials, upgrades with StartTLS if configured, binds the service
// account and closes the connection when ctx ends.
func (a *Authenticator) connect(ctx context.Context) (Conn, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	c, err := a.dial(ctx, a.cfg.URL, a.tls.Clone(), a.cfg.Timeout)
	if err != nil {
		return nil, nil, fmt.Errorf("ldap: connect: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	closeFn := func() {
		stop()
		_ = c.Close()
	}
	if a.cfg.StartTLS {
		if err := c.StartTLS(a.tls.Clone()); err != nil {
			closeFn()
			return nil, nil, fmt.Errorf("ldap: StartTLS: %w", ctxErr(ctx, err))
		}
	}
	if err := a.bindService(c); err != nil {
		closeFn()
		return nil, nil, ctxErr(ctx, err)
	}
	return c, closeFn, nil
}

func (a *Authenticator) bindService(c Conn) error {
	if a.cfg.BindDN == "" {
		return nil
	}
	if err := c.Bind(a.cfg.BindDN, a.cfg.BindPassword); err != nil {
		return fmt.Errorf("%w: %w", ErrServiceBind, err)
	}
	return nil
}

// ctxErr prefers the context error when the operation failed because the
// connection was closed by context cancellation.
func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %w", ctx.Err(), err)
	}
	return err
}

// TestConnection connects, binds the service account and reads the user
// base DN.
func (a *Authenticator) TestConnection(ctx context.Context) error {
	c, closeFn, err := a.connect(ctx)
	if err != nil {
		return err
	}
	defer closeFn()
	_, err = c.Search(ldap.NewSearchRequest(a.cfg.UserBaseDN, ldap.ScopeBaseObject, ldap.NeverDerefAliases,
		1, a.timeLimit(), false, "(objectClass=*)", []string{"1.1"}, nil))
	if err != nil {
		return fmt.Errorf("ldap: read user base DN: %w", ctxErr(ctx, err))
	}
	return nil
}

func (a *Authenticator) timeLimit() int {
	return max(1, int(a.cfg.Timeout/time.Second))
}

// Authenticate verifies username and password and returns the user's
// identity with groups.
func (a *Authenticator) Authenticate(ctx context.Context, username, password string) (*Identity, error) {
	// An empty password would be an unauthenticated bind (RFC 4513 5.1.2),
	// which many servers accept as success.
	if username == "" || password == "" || strings.TrimSpace(username) != username {
		return nil, ErrInvalidCredentials
	}
	c, closeFn, err := a.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer closeFn()

	entry, err := a.findUser(c, username)
	if err != nil {
		return nil, ctxErr(ctx, err)
	}
	if err := c.Bind(entry.DN, password); err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
			return nil, ErrInvalidCredentials
		}
		return nil, fmt.Errorf("ldap: user bind: %w", ctxErr(ctx, err))
	}
	if err := a.bindService(c); err != nil {
		return nil, ctxErr(ctx, err)
	}

	id := &Identity{
		DN:       entry.DN,
		Username: entry.GetAttributeValue(a.cfg.UsernameAttribute),
		Email:    entry.GetAttributeValue(a.cfg.EmailAttribute),
		Name:     entry.GetAttributeValue(a.cfg.NameAttribute),
	}
	if id.Username == "" {
		id.Username = username
	}
	groups, err := a.groups(c, entry, username)
	if err != nil {
		return nil, ctxErr(ctx, err)
	}
	id.Groups = groups
	return id, nil
}

func (a *Authenticator) findUser(c Conn, username string) (*ldap.Entry, error) {
	attrs := []string{a.cfg.UsernameAttribute, a.cfg.EmailAttribute, a.cfg.NameAttribute}
	if a.cfg.UseMemberOf {
		attrs = append(attrs, "memberOf")
	}
	req := ldap.NewSearchRequest(a.cfg.UserBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
		2, a.timeLimit(), false, BuildFilter(a.cfg.UserFilter, username, ""), attrs, nil)
	res, err := c.Search(req)
	if err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) {
			return nil, ErrMultipleUsers
		}
		if ldap.IsErrorWithCode(err, ldap.LDAPResultNoSuchObject) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("ldap: user search: %w", err)
	}
	switch len(res.Entries) {
	case 0:
		return nil, ErrUserNotFound
	case 1:
		if res.Entries[0].DN == "" {
			return nil, ErrUserNotFound
		}
		return res.Entries[0], nil
	default:
		return nil, ErrMultipleUsers
	}
}

func (a *Authenticator) groups(c Conn, user *ldap.Entry, username string) ([]string, error) {
	var names []string
	add := func(n string) {
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if a.cfg.UseMemberOf {
		for _, dn := range user.GetAttributeValues("memberOf") {
			add(GroupNameFromDN(dn, a.cfg.GroupNameAttribute))
		}
		return names, nil
	}
	if a.cfg.GroupBaseDN == "" {
		return nil, nil
	}
	req := ldap.NewSearchRequest(a.cfg.GroupBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
		0, a.timeLimit(), false, BuildFilter(a.cfg.GroupFilter, username, user.DN),
		[]string{a.cfg.GroupNameAttribute}, nil)
	res, err := c.Search(req)
	if err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultNoSuchObject) {
			return nil, nil
		}
		return nil, fmt.Errorf("ldap: group search: %w", err)
	}
	for _, e := range res.Entries {
		n := e.GetAttributeValue(a.cfg.GroupNameAttribute)
		if n == "" {
			n = GroupNameFromDN(e.DN, a.cfg.GroupNameAttribute)
		}
		add(n)
	}
	return names, nil
}

// GroupNameFromDN returns the value of the first RDN attribute named attr
// (case-insensitive) of dn, or "" if dn cannot be parsed or has none.
func GroupNameFromDN(dn, attr string) string {
	d, err := ldap.ParseDN(dn)
	if err != nil || len(d.RDNs) == 0 {
		return ""
	}
	for _, av := range d.RDNs[0].Attributes {
		if strings.EqualFold(av.Type, attr) {
			return av.Value
		}
	}
	return ""
}
