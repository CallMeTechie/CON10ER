// Package netguard protects outbound connections that users configure
// (webhooks, notification channels, registries, Git remotes) against
// server-side request forgery.
//
// A Dialer resolves the destination itself, checks every resolved address
// against a Policy and then dials the checked IP address directly. Because
// the address that is checked is the address that is dialed, a DNS answer
// that changes between check and connect (DNS rebinding) cannot sneak a
// connection into a private network.
//
// By default only public unicast addresses are reachable. Private networks
// (RFC 1918, unique local IPv6, CGNAT, loopback, link-local) need an explicit
// opt-in through Policy.AllowPrivate or an entry in Policy.AllowHosts. Some
// destinations stay blocked even with AllowPrivate, because no legitimate
// notification target lives there: unspecified, multicast, broadcast,
// reserved ranges and the cloud metadata endpoints. Those can only be reached
// through an explicit AllowHosts entry.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrBlocked is returned (wrapped in a *BlockedError) when a destination is
// not allowed by the policy. Test with errors.Is(err, ErrBlocked).
var ErrBlocked = errors.New("destination blocked by network policy")

// BlockedError describes why a destination was refused.
type BlockedError struct {
	Host   string     // host name or address as requested
	Addr   netip.Addr // offending address, if one was resolved
	Reason string     // short category, e.g. "loopback" or "private"
}

func (e *BlockedError) Error() string {
	if e.Addr.IsValid() && e.Addr.String() != e.Host {
		return fmt.Sprintf("%s: %s resolves to %s address %s", ErrBlocked, e.Host, e.Reason, e.Addr)
	}
	return fmt.Sprintf("%s: %s is a %s address", ErrBlocked, e.Host, e.Reason)
}

// Is makes errors.Is(err, ErrBlocked) work.
func (e *BlockedError) Is(target error) bool { return target == ErrBlocked }

// Policy decides which destinations are reachable.
type Policy struct {
	// AllowPrivate opens private, loopback, link-local, ULA and CGNAT
	// ranges. Metadata endpoints, multicast, unspecified and reserved
	// addresses stay blocked.
	AllowPrivate bool
	// AllowHosts lists destinations that are always allowed. An entry is a
	// host name ("nas.lan", matched case-insensitively), a wildcard for
	// subdomains ("*.lan"), an IP address ("10.0.0.5") or a CIDR prefix
	// ("192.168.10.0/24"). Host name entries skip the address check for
	// every address the name resolves to.
	AllowHosts []string
}

// class of a special-purpose address.
type class int

const (
	classPublic  class = iota
	classPrivate       // opened by AllowPrivate
	classAlways        // only opened by an AllowHosts entry
)

type special struct {
	prefix netip.Prefix
	class  class
	reason string
}

func mustPrefix(s string) netip.Prefix { return netip.MustParsePrefix(s) }

// specials is checked in order; more specific entries come first.
var specials = []special{
	// Cloud metadata services (AWS, GCP, Azure, OpenStack, Alibaba, Oracle).
	{mustPrefix("169.254.169.254/32"), classAlways, "metadata"},
	{mustPrefix("169.254.170.2/32"), classAlways, "metadata"},
	{mustPrefix("100.100.100.200/32"), classAlways, "metadata"},
	{mustPrefix("fd00:ec2::254/128"), classAlways, "metadata"},

	// IPv4
	{mustPrefix("0.0.0.0/8"), classAlways, "unspecified"},
	{mustPrefix("10.0.0.0/8"), classPrivate, "private"},
	{mustPrefix("100.64.0.0/10"), classPrivate, "shared (CGNAT)"},
	{mustPrefix("127.0.0.0/8"), classPrivate, "loopback"},
	{mustPrefix("169.254.0.0/16"), classPrivate, "link-local"},
	{mustPrefix("172.16.0.0/12"), classPrivate, "private"},
	{mustPrefix("192.0.0.0/24"), classAlways, "reserved"},
	{mustPrefix("192.0.2.0/24"), classAlways, "documentation"},
	{mustPrefix("192.88.99.0/24"), classAlways, "reserved"},
	{mustPrefix("192.168.0.0/16"), classPrivate, "private"},
	{mustPrefix("198.18.0.0/15"), classPrivate, "benchmarking"},
	{mustPrefix("198.51.100.0/24"), classAlways, "documentation"},
	{mustPrefix("203.0.113.0/24"), classAlways, "documentation"},
	{mustPrefix("224.0.0.0/4"), classAlways, "multicast"},
	{mustPrefix("240.0.0.0/4"), classAlways, "reserved"}, // includes 255.255.255.255

	// IPv6
	{mustPrefix("::1/128"), classPrivate, "loopback"},
	{mustPrefix("::/128"), classAlways, "unspecified"},
	{mustPrefix("::/96"), classAlways, "reserved"}, // deprecated IPv4-compatible
	{mustPrefix("64:ff9b:1::/48"), classPrivate, "private"},
	{mustPrefix("100::/64"), classAlways, "reserved"},
	{mustPrefix("2001::/32"), classAlways, "reserved"}, // Teredo
	{mustPrefix("2001:db8::/32"), classAlways, "documentation"},
	{mustPrefix("3fff::/20"), classAlways, "documentation"},
	{mustPrefix("fc00::/7"), classPrivate, "private"},
	{mustPrefix("fe80::/10"), classPrivate, "link-local"},
	{mustPrefix("fec0::/10"), classPrivate, "site-local"},
	{mustPrefix("ff00::/8"), classAlways, "multicast"},
}

var (
	nat64     = mustPrefix("64:ff9b::/96")
	sixToFour = mustPrefix("2002::/16")
)

// classify returns the class and reason of an address. IPv4-mapped IPv6
// addresses and IPv6 transition addresses that embed an IPv4 address (NAT64,
// 6to4) are judged by the embedded IPv4 address.
func classify(a netip.Addr) (class, string) {
	a = a.Unmap().WithZone("")
	if a.Is6() {
		b := a.As16()
		switch {
		case nat64.Contains(a):
			return classify(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}))
		case sixToFour.Contains(a):
			return classify(netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}))
		}
	}
	for _, s := range specials {
		if s.prefix.Contains(a) {
			return s.class, s.reason
		}
	}
	return classPublic, ""
}

// Classify reports whether a would be blocked under a policy without any
// AllowHosts entries, and why. allowPrivate mirrors Policy.AllowPrivate.
func Classify(a netip.Addr, allowPrivate bool) (blocked bool, reason string) {
	c, r := classify(a)
	switch c {
	case classPublic:
		return false, ""
	case classPrivate:
		return !allowPrivate, r
	default:
		return true, r
	}
}

// hostAllowed reports whether a host name or literal matches an AllowHosts
// entry by name.
func (p Policy) hostAllowed(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, e := range p.AllowHosts {
		e = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(e)), ".")
		if e == "" {
			continue
		}
		if suffix, ok := strings.CutPrefix(e, "*."); ok {
			if strings.HasSuffix(host, "."+suffix) {
				return true
			}
			continue
		}
		if e == host {
			return true
		}
	}
	return false
}

// addrAllowed reports whether an address matches an IP or CIDR entry.
func (p Policy) addrAllowed(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	for _, e := range p.AllowHosts {
		e = strings.TrimSpace(e)
		if pfx, err := netip.ParsePrefix(e); err == nil {
			if pfx.Masked().Contains(a) {
				return true
			}
			continue
		}
		if ip, err := netip.ParseAddr(e); err == nil && ip.Unmap().WithZone("") == a {
			return true
		}
	}
	return false
}

// CheckAddr returns a *BlockedError if the policy refuses a. host is only
// used for the error message and name-based AllowHosts entries.
func (p Policy) CheckAddr(host string, a netip.Addr) error {
	if p.hostAllowed(host) || p.addrAllowed(a) {
		return nil
	}
	if blocked, reason := Classify(a, p.AllowPrivate); blocked {
		return &BlockedError{Host: host, Addr: a, Reason: reason}
	}
	return nil
}

// Resolver looks up the addresses of a host. *net.Resolver implements it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Dialer dials TCP connections after checking the destination against a
// Policy. The zero value uses the system resolver and a 10 s connect timeout.
type Dialer struct {
	Policy   Policy
	Resolver Resolver      // nil: net.DefaultResolver
	Timeout  time.Duration // per connect attempt; 0: 10 s

	// dial is replaced in tests to observe the dialed address.
	dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// DialContext has the signature of net.Dialer.DialContext. Only tcp, tcp4
// and tcp6 are supported.
func (d *Dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, fmt.Errorf("netguard: unsupported network %q", network)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addrs, err := d.resolve(ctx, network, host)
	if err != nil {
		return nil, err
	}
	var allowed []netip.Addr
	var firstBlock error
	for _, a := range addrs {
		if err := d.Policy.CheckAddr(host, a); err != nil {
			if firstBlock == nil {
				firstBlock = err
			}
			continue
		}
		allowed = append(allowed, a)
	}
	if len(allowed) == 0 {
		if firstBlock != nil {
			return nil, firstBlock
		}
		return nil, fmt.Errorf("netguard: no usable address for %s", host)
	}
	dial := d.dial
	if dial == nil {
		timeout := d.Timeout
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		nd := &net.Dialer{Timeout: timeout}
		dial = nd.DialContext
	}
	var lastErr error
	for _, a := range allowed {
		conn, err := dial(ctx, network, net.JoinHostPort(a.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

func (d *Dialer) resolve(ctx context.Context, network, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	if host == "" {
		return nil, errors.New("netguard: empty host")
	}
	r := d.Resolver
	if r == nil {
		r = net.DefaultResolver
	}
	ipNet := "ip"
	switch network {
	case "tcp4":
		ipNet = "ip4"
	case "tcp6":
		ipNet = "ip6"
	}
	addrs, err := r.LookupNetIP(ctx, ipNet, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("netguard: %s has no addresses", host)
	}
	return addrs, nil
}

// MaxRedirects is the number of redirects an HTTPClient follows.
const MaxRedirects = 5

// Client returns an HTTP client whose connections go through d. The
// environment proxy (HTTP_PROXY etc.) is ignored on purpose: with a proxy the
// dialer would only see the proxy address and the check would be pointless.
// Redirects are limited to MaxRedirects and must stay on http/https; every
// redirect target is checked again when it is dialed.
func (d *Dialer) Client(timeout time.Duration) *http.Client {
	t := &http.Transport{
		Proxy:                 nil,
		DialContext:           d.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          50,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: timeout,
	}
	return &http.Client{
		Transport: t,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= MaxRedirects {
				return fmt.Errorf("netguard: stopped after %d redirects", MaxRedirects)
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("netguard: redirect to unsupported scheme %q", req.URL.Scheme)
			}
			return nil
		},
	}
}

// HTTPClient returns an HTTP client that enforces p on every connection,
// including redirects. timeout bounds the whole request; 0 means no limit.
func HTTPClient(p Policy, timeout time.Duration) *http.Client {
	return (&Dialer{Policy: p}).Client(timeout)
}

// ValidateURL parses raw and checks that it is an absolute URL with a host
// and one of the given schemes (default: http, https). It does not resolve
// the host; the Dialer does that at connect time.
func ValidateURL(raw string, schemes ...string) (*url.URL, error) {
	if len(schemes) == 0 {
		schemes = []string{"http", "https"}
	}
	if strings.TrimSpace(raw) != raw || raw == "" {
		return nil, errors.New("invalid URL: empty or surrounded by spaces")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == ' ' {
			return nil, errors.New("invalid URL: contains spaces or control characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("invalid URL")
	}
	scheme := strings.ToLower(u.Scheme)
	ok := false
	for _, s := range schemes {
		if scheme == strings.ToLower(s) {
			ok = true
			break
		}
	}
	if !ok {
		return nil, fmt.Errorf("invalid URL: scheme must be one of %s", strings.Join(schemes, ", "))
	}
	if u.Opaque != "" || u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("invalid URL: host missing")
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New("invalid URL: bad port")
		}
	}
	return u, nil
}
