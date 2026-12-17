// Package rfc2136 sets and removes TXT records on a DNS server by dynamic
// update (RFC 2136) signed with TSIG (RFC 8945). CON10ER Edge uses it for
// ACME DNS-01 challenges on DNS servers of the customer (M36): only the
// _acme-challenge records are written, with a key the customer creates for
// exactly that.
package rfc2136

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// Algorithms are the TSIG algorithms offered (no MD5, no SHA-1).
var Algorithms = []string{"hmac-sha256", "hmac-sha384", "hmac-sha512"}

// Config is the access to one DNS server.
type Config struct {
	// Server is host or host:port (port 53 when missing).
	Server string
	// Zone is the zone to update; empty: asked from the server (SOA).
	Zone string
	// KeyName, Algorithm (hmac-sha256 …) and Secret (base64) of the TSIG key.
	KeyName   string
	Algorithm string
	Secret    string
	// Timeout of one exchange (default 10 s).
	Timeout time.Duration
}

// Error is a refusal of the server, with a message for people.
type Error struct {
	Rcode   int
	Message string
}

func (e *Error) Error() string { return e.Message }

// ErrKey reports a TSIG key the server does not accept (wrong name,
// secret or algorithm).
var ErrKey = errors.New("der DNS-Server lehnt den TSIG-Schlüssel ab (Name, Verfahren oder Secret falsch)")

// Algorithm returns the canonical name of a TSIG algorithm ("hmac-sha256."),
// or an error for unsupported ones.
func Algorithm(a string) (string, error) {
	a = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(a), "."))
	if a == "" {
		a = "hmac-sha256"
	}
	if !slices.Contains(Algorithms, a) {
		return "", fmt.Errorf("TSIG-Verfahren %q wird nicht unterstützt (hmac-sha256, hmac-sha384 oder hmac-sha512)", a)
	}
	return a + ".", nil
}

// Addr returns Server with port.
func (c Config) Addr() string {
	s := strings.TrimSpace(c.Server)
	if _, _, err := net.SplitHostPort(s); err == nil {
		return s
	}
	return net.JoinHostPort(strings.Trim(s, "[]"), "53")
}

// Validate checks the configuration without contacting the server.
func (c Config) Validate() error {
	s := strings.TrimSpace(c.Server)
	if s == "" {
		return errors.New("DNS-Server fehlt")
	}
	host, port, err := net.SplitHostPort(c.Addr())
	if err != nil || host == "" || port == "" || strings.ContainsAny(host, " /") {
		return fmt.Errorf("DNS-Server %q: erwartet Name oder IP, optional mit :Port", s)
	}
	if _, ok := dns.IsDomainName(c.KeyName); !ok || strings.TrimSpace(c.KeyName) == "" {
		return errors.New("TSIG-Schlüsselname fehlt oder ist kein gültiger Name")
	}
	if _, err := Algorithm(c.Algorithm); err != nil {
		return err
	}
	if c.Secret == "" {
		return errors.New("TSIG-Secret fehlt")
	}
	if c.Zone != "" {
		if _, ok := dns.IsDomainName(c.Zone); !ok {
			return fmt.Errorf("die Zone %q ist kein gültiger Name", c.Zone)
		}
	}
	return nil
}

func (c Config) client() (*dns.Client, string, string, error) {
	alg, err := Algorithm(c.Algorithm)
	if err != nil {
		return nil, "", "", err
	}
	key := dns.CanonicalName(c.KeyName)
	t := c.Timeout
	if t <= 0 {
		t = 10 * time.Second
	}
	return &dns.Client{Net: "tcp", Timeout: t, TsigSecret: map[string]string{key: c.Secret}}, key, alg, nil
}

// FindZone returns the zone name lies in, as the server sees it (the owner
// of the SOA in its answer).
func (c Config) FindZone(ctx context.Context, name string) (string, error) {
	if c.Zone != "" {
		return dns.CanonicalName(c.Zone), nil
	}
	m := new(dns.Msg)
	m.SetQuestion(dns.CanonicalName(name), dns.TypeSOA)
	m.RecursionDesired = false
	cl := &dns.Client{Net: "tcp", Timeout: 10 * time.Second}
	if c.Timeout > 0 {
		cl.Timeout = c.Timeout
	}
	r, _, err := cl.ExchangeContext(ctx, m, c.Addr())
	if err != nil {
		return "", fmt.Errorf("DNS-Server %s nicht erreichbar: %w", c.Addr(), err)
	}
	for _, sec := range [][]dns.RR{r.Answer, r.Ns} {
		for _, rr := range sec {
			if soa, ok := rr.(*dns.SOA); ok {
				return dns.CanonicalName(soa.Hdr.Name), nil
			}
		}
	}
	return "", fmt.Errorf("der DNS-Server %s ist für %s nicht zuständig (keine SOA, Antwort %s)", c.Addr(),
		strings.TrimSuffix(name, "."), dns.RcodeToString[r.Rcode])
}

// Add sets a TXT value at name (other values at name stay).
func (c Config) Add(ctx context.Context, name, value string, ttl uint32) error {
	return c.update(ctx, name, value, ttl, true)
}

// Remove deletes a TXT value at name.
func (c Config) Remove(ctx context.Context, name, value string) error {
	return c.update(ctx, name, value, 0, false)
}

func (c Config) update(ctx context.Context, name, value string, ttl uint32, add bool) error {
	cl, key, alg, err := c.client()
	if err != nil {
		return err
	}
	zone, err := c.FindZone(ctx, name)
	if err != nil {
		return err
	}
	name = dns.CanonicalName(name)
	if !dns.IsSubDomain(zone, name) {
		return fmt.Errorf("%s liegt nicht in der Zone %s", strings.TrimSuffix(name, "."), strings.TrimSuffix(zone, "."))
	}
	rr := &dns.TXT{Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: ttl}, Txt: []string{value}}
	m := new(dns.Msg)
	m.SetUpdate(zone)
	if add {
		m.Insert([]dns.RR{rr})
	} else {
		m.Remove([]dns.RR{rr})
	}
	m.SetTsig(key, alg, 300, time.Now().Unix())
	r, _, err := cl.ExchangeContext(ctx, m, c.Addr())
	if err != nil {
		if errors.Is(err, dns.ErrSig) || errors.Is(err, dns.ErrSecret) || errors.Is(err, dns.ErrKeyAlg) {
			return ErrKey
		}
		if errors.Is(err, dns.ErrAuth) { // a signed NOTAUTH
			return rcodeError(&dns.Msg{MsgHdr: dns.MsgHdr{Rcode: dns.RcodeNotAuth}}, zone)
		}
		return fmt.Errorf("das Update an %s ist gescheitert: %w", c.Addr(), err)
	}
	return rcodeError(r, zone)
}

func rcodeError(r *dns.Msg, zone string) error {
	if t := r.IsTsig(); t != nil && t.Error != dns.RcodeSuccess {
		return ErrKey
	}
	z := strings.TrimSuffix(zone, ".")
	switch r.Rcode {
	case dns.RcodeSuccess:
		return nil
	case dns.RcodeNotAuth:
		// NOTAUTH answers both a bad signature (RFC 8945) and a server that
		// is not authoritative for the zone.
		return &Error{Rcode: r.Rcode, Message: "der DNS-Server lehnt das Update ab (NOTAUTH): TSIG-Schlüssel falsch oder nicht zuständig für " + z}
	case dns.RcodeRefused:
		return &Error{Rcode: r.Rcode, Message: "der DNS-Server verweigert das Update (REFUSED): der Schlüssel darf " + z +
			" bzw. _acme-challenge nicht ändern (update-policy prüfen)"}
	case dns.RcodeNotZone:
		return &Error{Rcode: r.Rcode, Message: "der Name liegt nicht in der Zone " + z + " (NOTZONE)"}
	default:
		return &Error{Rcode: r.Rcode, Message: "der DNS-Server antwortet auf das Update mit " + dns.RcodeToString[r.Rcode]}
	}
}

// Lookup asks the server itself (without recursion) for the TXT values at
// name.
func (c Config) Lookup(ctx context.Context, name string) ([]string, error) {
	m := new(dns.Msg)
	m.SetQuestion(dns.CanonicalName(name), dns.TypeTXT)
	m.RecursionDesired = false
	cl := &dns.Client{Net: "tcp", Timeout: 10 * time.Second}
	r, _, err := cl.ExchangeContext(ctx, m, c.Addr())
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rr := range r.Answer {
		if t, ok := rr.(*dns.TXT); ok && dns.CanonicalName(t.Hdr.Name) == dns.CanonicalName(name) {
			out = append(out, strings.Join(t.Txt, ""))
		}
	}
	return out, nil
}

// WaitVisible polls the server until value is served at name.
func (c Config) WaitVisible(ctx context.Context, name, value string) error {
	for {
		vals, err := c.Lookup(ctx, name)
		if err == nil && slices.Contains(vals, value) {
			return nil
		}
		select {
		case <-ctx.Done():
			if err != nil {
				return fmt.Errorf("TXT-Eintrag auf %s nicht sichtbar: %w", c.Addr(), err)
			}
			return fmt.Errorf("TXT-Eintrag auf %s nach dem Update nicht sichtbar", c.Addr())
		case <-time.After(500 * time.Millisecond):
		}
	}
}
