package domains

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// Resolver looks up the addresses of a hostname. The simple implementation
// here asks the configured resolvers (or the system's); the DNS module (M28)
// can replace it with its live check over public resolvers.
type Resolver interface {
	Lookup(ctx context.Context, host string) (Answer, error)
	// Via names the resolvers asked, for display ("1.1.1.1 und 9.9.9.9").
	Via() string
}

// Answer are the addresses of a hostname.
type Answer struct {
	IPv4, IPv6 []string
	// CNAME is set when the name is an alias without addresses of its own
	// in a zone CON10ER serves (a tunnel hostname, M29).
	CNAME string
	// NotFound is true when the name does not exist or has no addresses.
	NotFound bool
}

// NetResolver uses Go's resolver, optionally against fixed DNS servers.
type NetResolver struct {
	// Servers are host:port of DNS servers; empty uses the system resolver.
	Servers []string
	Timeout time.Duration
}

// Via implements Resolver.
func (r NetResolver) Via() string {
	if len(r.Servers) == 0 {
		return ""
	}
	names := make([]string, len(r.Servers))
	for i, s := range r.Servers {
		h, _, err := net.SplitHostPort(s)
		if err != nil {
			h = s
		}
		names[i] = h
	}
	return strings.Join(names, ", ")
}

// Lookup implements Resolver. With several servers, the first answer wins.
func (r NetResolver) Lookup(ctx context.Context, host string) (Answer, error) {
	timeout := r.Timeout
	if timeout == 0 {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res := &net.Resolver{}
	if len(r.Servers) > 0 {
		servers := r.Servers
		var n int
		var mu sync.Mutex
		res = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			mu.Lock()
			s := servers[n%len(servers)]
			n++
			mu.Unlock()
			if !strings.Contains(s, ":") || strings.Count(s, ":") > 1 && !strings.HasPrefix(s, "[") {
				s = net.JoinHostPort(s, "53")
			}
			var d net.Dialer
			return d.DialContext(ctx, network, s)
		}}
	}
	addrs, err := res.LookupIPAddr(ctx, host)
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return Answer{NotFound: true}, nil
	}
	if err != nil {
		return Answer{}, err
	}
	var a Answer
	for _, ip := range addrs {
		if v4 := ip.IP.To4(); v4 != nil {
			a.IPv4 = append(a.IPv4, v4.String())
		} else {
			a.IPv6 = append(a.IPv6, ip.IP.String())
		}
	}
	slices.Sort(a.IPv4)
	slices.Sort(a.IPv6)
	a.NotFound = len(a.IPv4)+len(a.IPv6) == 0
	return a, nil
}

// Targets are the public addresses DNS records must point to (GateControl).
type Targets struct {
	IPv4 string
	IPv6 string
}

// Empty reports whether no address is known.
func (t Targets) Empty() bool { return t.IPv4 == "" && t.IPv6 == "" }

// DNS states of a hostname.
const (
	DNSOK       = "ok"       // points to GateControl (all known families)
	DNSPartial  = "partial"  // one family points here, the other is missing
	DNSMismatch = "mismatch" // points somewhere else
	DNSMissing  = "missing"  // no record
	DNSUnknown  = "unknown"  // no target address known or lookup failed
)

// HostStatus is the result of a check.
type HostStatus struct {
	Host   string
	Status string
	Found  Answer
	// Wildcard is true when the name was answered by a wildcard record.
	Wildcard  bool
	Error     string
	CheckedAt time.Time
}

// Compare rates an answer against the targets.
func Compare(a Answer, t Targets) string {
	if a.NotFound {
		return DNSMissing
	}
	if t.Empty() {
		return DNSUnknown
	}
	eq := func(list []string, want string) bool {
		w, err := netip.ParseAddr(want)
		if err != nil {
			return false
		}
		for _, s := range list {
			if a, err := netip.ParseAddr(s); err == nil && a.Unmap() == w.Unmap() {
				return true
			}
		}
		return false
	}
	v4ok := t.IPv4 == "" || eq(a.IPv4, t.IPv4)
	v6ok := t.IPv6 == "" || eq(a.IPv6, t.IPv6)
	v4wrong := t.IPv4 != "" && len(a.IPv4) > 0 && !eq(a.IPv4, t.IPv4)
	v6wrong := t.IPv6 != "" && len(a.IPv6) > 0 && !eq(a.IPv6, t.IPv6)
	switch {
	case v4wrong || v6wrong:
		return DNSMismatch
	case v4ok && v6ok:
		return DNSOK
	case t.IPv4 != "" && eq(a.IPv4, t.IPv4) || t.IPv6 != "" && eq(a.IPv6, t.IPv6):
		return DNSPartial
	}
	return DNSMismatch
}

// FamilyStatus rates one address family: ok, missing or mismatch.
func FamilyStatus(found []string, want string) string {
	if want == "" {
		return DNSUnknown
	}
	if len(found) == 0 {
		return DNSMissing
	}
	w, err := netip.ParseAddr(want)
	if err != nil {
		return DNSUnknown
	}
	for _, s := range found {
		if a, err := netip.ParseAddr(s); err == nil && a.Unmap() == w.Unmap() {
			return DNSOK
		}
	}
	return DNSMismatch
}

// Checker checks hostnames and keeps the answers for a while, so pages that
// refresh often do not flood the resolvers.
type Checker struct {
	R Resolver
	// TTL is how long an answer is kept (failures: a quarter of it).
	TTL time.Duration

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	a   Answer
	err error
	at  time.Time
}

// NewChecker returns a checker with a cache of one minute.
func NewChecker(r Resolver) *Checker {
	return &Checker{R: r, TTL: time.Minute, cache: map[string]cached{}}
}

// Lookup returns the (cached) answer for host; fresh skips the cache.
func (c *Checker) Lookup(ctx context.Context, host string, fresh bool) (Answer, time.Time, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	now := time.Now()
	c.mu.Lock()
	e, ok := c.cache[host]
	c.mu.Unlock()
	ttl := c.TTL
	if e.err != nil {
		ttl /= 4
	}
	if ok && !fresh && now.Sub(e.at) < ttl {
		return e.a, e.at, e.err
	}
	a, err := c.R.Lookup(ctx, host)
	c.mu.Lock()
	if len(c.cache) > 5000 {
		c.cache = map[string]cached{}
	}
	c.cache[host] = cached{a: a, err: err, at: now}
	c.mu.Unlock()
	return a, now, err
}

// Check rates host against the targets. A name that does not exist is
// checked against a wildcard record by asking for a random name in the
// same zone ("*.shop.example.de" answers "x1y2.shop.example.de").
func (c *Checker) Check(ctx context.Context, host string, t Targets, fresh bool) HostStatus {
	st := HostStatus{Host: host}
	a, at, err := c.Lookup(ctx, host, fresh)
	st.CheckedAt = at
	if err != nil {
		st.Status, st.Error = DNSUnknown, err.Error()
		return st
	}
	st.Found = a
	st.Status = Compare(a, t)
	return st
}

// CheckWildcard checks whether "*.zone" exists by asking for a random name.
func (c *Checker) CheckWildcard(ctx context.Context, zone string, t Targets, fresh bool) HostStatus {
	st := c.Check(ctx, "c10-"+randomLabel()+"."+zone, t, fresh)
	st.Host = "*." + zone
	st.Wildcard = st.Status != DNSMissing && st.Status != DNSUnknown
	return st
}

// probe labels are cached per zone so the cache does not grow with every check.
var (
	probeMu    sync.Mutex
	probeLabel string
)

func randomLabel() string {
	probeMu.Lock()
	defer probeMu.Unlock()
	if probeLabel == "" {
		b := make([]byte, 5)
		_, _ = rand.Read(b)
		probeLabel = hex.EncodeToString(b)
	}
	return probeLabel
}

// Record is a DNS record someone has to set.
type Record struct {
	// Name is the full name (shop.example.de, *.shop.example.de).
	Name  string
	Type  string // A or AAAA
	Value string
	// Status: ok, missing, mismatch, unknown.
	Status string
	Found  []string
}

// NeededRecords returns the records the hostnames need: the domain itself
// when used, and a wildcard for two or more names below it (else one record
// per name). Records are checked with c (nil: status unknown).
func NeededRecords(ctx context.Context, c *Checker, domain string, hosts []string, t Targets, fresh bool) []Record {
	var names []string
	below := 0
	for _, h := range hosts {
		if h == domain {
			if !slices.Contains(names, h) {
				names = append(names, h)
			}
		} else if strings.HasSuffix(h, "."+domain) {
			below++
		}
	}
	wildcard := below >= 2
	if wildcard {
		names = append(names, "*."+domain)
		// Hostnames outside the domain (aliases such as example.com) need
		// records of their own.
		for _, h := range hosts {
			if h != domain && !strings.HasSuffix(h, "."+domain) && !slices.Contains(names, h) {
				names = append(names, h)
			}
		}
	} else {
		for _, h := range hosts {
			if h != domain && !slices.Contains(names, h) {
				names = append(names, h)
			}
		}
	}
	type res struct {
		a   Answer
		err error
		ok  bool
	}
	answers := make([]res, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		if c == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := n
			if strings.HasPrefix(n, "*.") {
				q = "c10-" + randomLabel() + n[1:]
			}
			a, _, err := c.Lookup(ctx, q, fresh)
			answers[i] = res{a: a, err: err, ok: true}
		}()
	}
	wg.Wait()
	var out []Record
	for i, n := range names {
		for _, fam := range []struct{ typ, want string }{{"A", t.IPv4}, {"AAAA", t.IPv6}} {
			if fam.want == "" {
				continue
			}
			r := Record{Name: n, Type: fam.typ, Value: fam.want, Status: DNSUnknown}
			if answers[i].ok && answers[i].err == nil {
				found := answers[i].a.IPv4
				if fam.typ == "AAAA" {
					found = answers[i].a.IPv6
				}
				r.Found = found
				r.Status = FamilyStatus(found, fam.want)
			}
			out = append(out, r)
		}
	}
	return out
}
