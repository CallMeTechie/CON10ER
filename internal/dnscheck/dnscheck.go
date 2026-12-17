// Package dnscheck asks public resolvers and authoritative servers what
// they see (M28 live checks): is a delegation, a glue record or a wildcard
// visible, at how many of them, and when do stale caches expire.
package dnscheck

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// Exchanger sends one DNS message (replaced by fakes in tests).
type Exchanger interface {
	Exchange(ctx context.Context, m *dns.Msg, addr, network string) (*dns.Msg, time.Duration, error)
}

// NetExchanger uses the network.
type NetExchanger struct{ Timeout time.Duration }

// Exchange implements Exchanger.
func (e NetExchanger) Exchange(ctx context.Context, m *dns.Msg, addr, network string) (*dns.Msg, time.Duration, error) {
	t := e.Timeout
	if t == 0 {
		t = 3 * time.Second
	}
	c := &dns.Client{Net: network, Timeout: t, UDPSize: 1232}
	r, rtt, err := c.ExchangeContext(ctx, m, addr)
	if err == nil && r.Truncated && network == "udp" {
		c.Net = "tcp"
		r, rtt, err = c.ExchangeContext(ctx, m, addr)
	}
	return r, rtt, err
}

// Server is a resolver or an authoritative server to ask.
type Server struct {
	// Label is shown in the interface, e.g. 1.1.1.1, OpenDNS or Hetzner.
	Label string `json:"label"`
	// Addr is ip:port.
	Addr string `json:"addr"`
	// Recursive is set for public resolvers (RD=1); authoritative servers
	// are asked without recursion and may answer with a referral.
	Recursive bool `json:"recursive"`
	// Host is the name of an authoritative server.
	Host string `json:"host,omitempty"`
}

// PublicResolvers are the resolvers of the live checks.
var PublicResolvers = []Server{
	{Label: "1.1.1.1", Addr: "1.1.1.1:53", Recursive: true},
	{Label: "8.8.8.8", Addr: "8.8.8.8:53", Recursive: true},
	{Label: "9.9.9.9", Addr: "9.9.9.9:53", Recursive: true},
	{Label: "OpenDNS", Addr: "208.67.222.222:53", Recursive: true},
}

// Checker runs live checks.
type Checker struct {
	Ex        Exchanger
	Resolvers []Server
	// Now is replaced in tests.
	Now func() time.Time
}

// New returns a checker that uses the network and the public resolvers.
func New() *Checker {
	return &Checker{Ex: NetExchanger{}, Resolvers: PublicResolvers, Now: time.Now}
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Query asks one server.
func (c *Checker) Query(ctx context.Context, s Server, name string, qtype uint16, network string) (*dns.Msg, time.Duration, error) {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(name), qtype)
	m.RecursionDesired = s.Recursive
	m.SetEdns0(1232, false)
	if network == "" {
		network = "udp"
	}
	return c.Ex.Exchange(ctx, m, s.Addr, network)
}

// Expect is a record that should be visible.
type Expect struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Values []string `json:"values"`
}

// Cell states.
const (
	StateOK        = "ok"
	StateMissing   = "missing"
	StateDifferent = "different"
	StateError     = "error"
)

// Cell is what one server returned for one record.
type Cell struct {
	Server string   `json:"server"`
	State  string   `json:"state"`
	Values []string `json:"values,omitempty"`
	// TTL of the stale answer (different or missing) the server may keep
	// returning.
	TTL   uint32 `json:"ttl,omitempty"`
	Ms    int    `json:"ms"`
	Error string `json:"error,omitempty"`
}

// Row is one expected record across all servers.
type Row struct {
	Expect
	Cells   []Cell `json:"cells"`
	Visible int    `json:"visible"`
	Total   int    `json:"total"`
	// StaleUntil is when every stale cache has expired (zero when all ok).
	StaleUntil time.Time `json:"staleUntil,omitzero"`
}

// Normalize brings a value into a comparable form for its type.
func Normalize(qtype, v string) string {
	v = strings.TrimSpace(v)
	switch strings.ToUpper(qtype) {
	case "A", "AAAA":
		if ip, err := netip.ParseAddr(v); err == nil {
			return ip.Unmap().String()
		}
	case "NS", "CNAME":
		return dns.CanonicalName(v)
	case "TXT":
		return strings.Trim(v, `"`)
	}
	return v
}

func rrValue(rr dns.RR) string {
	switch t := rr.(type) {
	case *dns.A:
		return Normalize("A", t.A.String())
	case *dns.AAAA:
		return Normalize("AAAA", t.AAAA.String())
	case *dns.NS:
		return dns.CanonicalName(t.Ns)
	case *dns.CNAME:
		return dns.CanonicalName(t.Target)
	case *dns.TXT:
		return strings.Join(t.Txt, "")
	case *dns.SOA:
		return dns.CanonicalName(t.Ns)
	}
	f := strings.Fields(rr.String())
	return strings.Join(f[4:], " ")
}

// Values returns the values of name/type in a response, looking at the
// answer and, for referrals, the authority and additional sections. A CNAME
// chain in the answer is followed (a resolver answers a TXT question for a
// delegated _acme-challenge with the CNAME and the TXT of its target).
func Values(r *dns.Msg, name string, qtype uint16) (vals []string, ttl uint32) {
	name = dns.CanonicalName(name)
	if qtype != dns.TypeCNAME {
		for range 8 {
			next := ""
			for _, rr := range r.Answer {
				if c, ok := rr.(*dns.CNAME); ok && dns.CanonicalName(c.Hdr.Name) == name {
					next = dns.CanonicalName(c.Target)
				}
			}
			if next == "" {
				break
			}
			name = next
		}
	}
	for _, sec := range [][]dns.RR{r.Answer, r.Ns, r.Extra} {
		for _, rr := range sec {
			h := rr.Header()
			if dns.CanonicalName(h.Name) == name && h.Rrtype == qtype {
				vals = append(vals, rrValue(rr))
				ttl = max(ttl, h.Ttl)
			}
		}
	}
	slices.Sort(vals)
	return slices.Compact(vals), ttl
}

// negativeTTL is how long a negative answer may be cached (RFC 2308).
func negativeTTL(r *dns.Msg) uint32 {
	for _, rr := range r.Ns {
		if soa, ok := rr.(*dns.SOA); ok {
			return min(soa.Hdr.Ttl, soa.Minttl)
		}
	}
	return 0
}

// Check asks every server for every expected record.
func (c *Checker) Check(ctx context.Context, exps []Expect, servers []Server) []Row {
	rows := make([]Row, len(exps))
	var wg sync.WaitGroup
	for i, e := range exps {
		rows[i] = Row{Expect: e, Cells: make([]Cell, len(servers)), Total: len(servers)}
		for j, s := range servers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rows[i].Cells[j] = c.cell(ctx, s, e)
			}()
		}
	}
	wg.Wait()
	now := c.now()
	for i := range rows {
		for _, cell := range rows[i].Cells {
			if cell.State == StateOK {
				rows[i].Visible++
			} else if cell.TTL > 0 {
				until := now.Add(time.Duration(cell.TTL) * time.Second)
				if until.After(rows[i].StaleUntil) {
					rows[i].StaleUntil = until
				}
			}
		}
	}
	return rows
}

func (c *Checker) cell(ctx context.Context, s Server, e Expect) Cell {
	cell := Cell{Server: s.Label}
	qtype, ok := dns.StringToType[strings.ToUpper(e.Type)]
	if !ok {
		cell.State, cell.Error = StateError, "unknown type"
		return cell
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	r, rtt, err := c.Query(ctx, s, e.Name, qtype, "udp")
	cell.Ms = int(rtt.Milliseconds())
	if err != nil {
		cell.State, cell.Error = StateError, shortError(err)
		return cell
	}
	if r.Rcode != dns.RcodeSuccess && r.Rcode != dns.RcodeNameError {
		cell.State, cell.Error = StateError, dns.RcodeToString[r.Rcode]
		return cell
	}
	vals, ttl := Values(r, e.Name, qtype)
	cell.Values = vals
	want := make([]string, 0, len(e.Values))
	for _, v := range e.Values {
		want = append(want, Normalize(e.Type, v))
	}
	switch {
	case len(vals) == 0:
		cell.State, cell.TTL = StateMissing, negativeTTL(r)
	case containsAll(vals, want):
		cell.State = StateOK
	default:
		cell.State, cell.TTL = StateDifferent, ttl
	}
	return cell
}

func containsAll(have, want []string) bool {
	for _, w := range want {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}

func shortError(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() || errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	s := err.Error()
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

// ParentServers finds the authoritative servers of the zone above zone
// (e.g. example.de for apps.example.de), with their addresses. It returns
// the parent zone and up to four servers.
func (c *Checker) ParentServers(ctx context.Context, zone string) (string, []Server, error) {
	if len(c.Resolvers) == 0 {
		return "", nil, errors.New("no resolvers")
	}
	res := c.Resolvers[0]
	name := dns.CanonicalName(zone)
	var lastErr error
	for {
		i, end := dns.NextLabel(name, 0)
		if end {
			break
		}
		name = name[i:]
		if name == "." {
			break
		}
		r, _, err := c.Query(ctx, res, name, dns.TypeNS, "udp")
		if err != nil {
			lastErr = err
			continue
		}
		var hosts []string
		for _, rr := range r.Answer {
			if ns, ok := rr.(*dns.NS); ok && dns.CanonicalName(ns.Hdr.Name) == name {
				hosts = append(hosts, dns.CanonicalName(ns.Ns))
			}
		}
		if len(hosts) == 0 {
			continue
		}
		slices.Sort(hosts)
		var out []Server
		for _, h := range hosts {
			if len(out) >= 4 {
				break
			}
			ar, _, err := c.Query(ctx, res, h, dns.TypeA, "udp")
			if err != nil {
				continue
			}
			if vals, _ := Values(ar, h, dns.TypeA); len(vals) > 0 {
				out = append(out, Server{Label: ProviderLabel(h), Host: strings.TrimSuffix(h, "."), Addr: net.JoinHostPort(vals[0], "53")})
			}
		}
		if len(out) == 0 {
			return strings.TrimSuffix(name, "."), nil, errors.New("keine Adressen der Nameserver gefunden")
		}
		return strings.TrimSuffix(name, "."), out, nil
	}
	if lastErr == nil {
		lastErr = errors.New("keine übergeordnete Zone gefunden")
	}
	return "", nil, lastErr
}

// Provider returns the DNS provider of name, guessed from the name servers of
// the zone it lies in (e.g. INWX for ns.inwx.de), or "" when unknown.
func (c *Checker) Provider(ctx context.Context, name string) string {
	if len(c.Resolvers) == 0 {
		return ""
	}
	res := c.Resolvers[0]
	n := dns.CanonicalName(name)
	for n != "." {
		r, _, err := c.Query(ctx, res, n, dns.TypeNS, "udp")
		if err == nil {
			var hosts []string
			for _, rr := range r.Answer {
				if ns, ok := rr.(*dns.NS); ok && dns.CanonicalName(ns.Hdr.Name) == n {
					hosts = append(hosts, dns.CanonicalName(ns.Ns))
				}
			}
			if len(hosts) > 0 {
				slices.Sort(hosts)
				if l := ProviderLabel(hosts[0]); !strings.Contains(l, ".") {
					return l
				}
				return ""
			}
		}
		i, end := dns.NextLabel(n, 0)
		if end {
			break
		}
		n = n[i:]
	}
	return ""
}

// ProviderLabel guesses the DNS provider from a name server host.
func ProviderLabel(host string) string {
	h := strings.ToLower(host)
	for _, p := range []struct{ match, label string }{
		{"hetzner", "Hetzner"}, {"inwx", "INWX"}, {"ui-dns", "IONOS"}, {"ionos", "IONOS"}, {"cloudflare", "Cloudflare"},
		{"strato", "Strato"}, {"desec", "deSEC"}, {"awsdns", "AWS"}, {"googledomains", "Google"}, {"domaincontrol", "GoDaddy"},
		{"netcup", "netcup"}, {"ovh", "OVH"}, {"nsone", "NS1"}, {"dns-parking", "Hostinger"}, {"all-inkl", "ALL-INKL"},
		{"kasserver", "ALL-INKL"}, {"udag", "united-domains"}, {"denic", "DENIC"},
	} {
		if strings.Contains(h, p.match) {
			return p.label
		}
	}
	h = strings.TrimSuffix(h, ".")
	parts := strings.Split(h, ".")
	if len(parts) >= 2 {
		return parts[len(parts)-2] + "." + parts[len(parts)-1]
	}
	return h
}

// PublicIPs asks DNS services which address this server is seen from:
// whoami.cloudflare (CHAOS TXT at 1.1.1.1 and its IPv6 address) and, as
// fallback, o-o.myaddr.l.google.com at ns1.google.com.
func (c *Checker) PublicIPs(ctx context.Context) (v4, v6 netip.Addr) {
	ask := func(addr, name string, class uint16) netip.Addr {
		m := new(dns.Msg)
		m.SetQuestion(name, dns.TypeTXT)
		m.Question[0].Qclass = class
		qctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		r, _, err := c.Ex.Exchange(qctx, m, addr, "udp")
		if err != nil {
			return netip.Addr{}
		}
		for _, rr := range r.Answer {
			if t, ok := rr.(*dns.TXT); ok {
				if ip, err := netip.ParseAddr(strings.Join(t.Txt, "")); err == nil {
					return ip.Unmap()
				}
			}
		}
		return netip.Addr{}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if v4 = ask("1.1.1.1:53", "whoami.cloudflare.", dns.ClassCHAOS); !v4.Is4() {
			v4 = ask("216.239.32.10:53", "o-o.myaddr.l.google.com.", dns.ClassINET)
		}
		if !v4.Is4() {
			v4 = netip.Addr{}
		}
	}()
	go func() {
		defer wg.Done()
		if v6 = ask("[2606:4700:4700::1111]:53", "whoami.cloudflare.", dns.ClassCHAOS); !v6.Is6() {
			v6 = ask("[2001:4860:4802:32::a]:53", "o-o.myaddr.l.google.com.", dns.ClassINET)
		}
		if !v6.Is6() || v6.Is4In6() {
			v6 = netip.Addr{}
		}
	}()
	wg.Wait()
	return v4, v6
}

// LocalAddrs returns the global unicast addresses of the network interfaces
// (inside a container: those of the container).
func LocalAddrs() []netip.Addr {
	var out []netip.Addr
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().IsGlobalUnicast() {
			out = append(out, p.Addr().Unmap())
		}
	}
	return out
}

// Probe asks addr for the SOA of zone over network (udp or tcp) without
// recursion and reports the serial and the round trip.
func (c *Checker) Probe(ctx context.Context, addr, zone, network string) (serial uint32, rtt time.Duration, err error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(zone), dns.TypeSOA)
	r, rtt, err := c.Ex.Exchange(ctx, m, addr, network)
	if err != nil {
		return 0, rtt, err
	}
	if r.Rcode != dns.RcodeSuccess {
		return 0, rtt, errors.New(dns.RcodeToString[r.Rcode])
	}
	for _, rr := range r.Answer {
		if soa, ok := rr.(*dns.SOA); ok {
			return soa.Serial, rtt, nil
		}
	}
	return 0, rtt, errors.New("keine SOA in der Antwort")
}
