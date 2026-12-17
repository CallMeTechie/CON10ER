// Package dnstest provides small DNS servers for tests of DNS-01 (M36): an
// authoritative server with dynamic updates (RFC 2136) signed with TSIG, as
// a DNS server of a customer would run it, and a resolver that follows
// delegations and CNAMEs across several such servers (what Let's Encrypt
// or Pebble see). Only for tests; it listens on 127.0.0.1.
package dnstest

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// Authority answers authoritatively for its zones and accepts updates.
type Authority struct {
	// Keys are the TSIG keys (name → base64 secret) allowed to update; an
	// update must be signed by one of them.
	Keys map[string]string
	// Addr is the UDP/TCP address after Start.
	Addr string

	mu      sync.Mutex
	zones   []string
	records map[string][]dns.RR // owner (canonical) → records
	// Updates counts the accepted updates.
	Updates int
}

// NewAuthority returns a server for zones (with an SOA each).
func NewAuthority(zones ...string) *Authority {
	a := &Authority{Keys: map[string]string{}, records: map[string][]dns.RR{}}
	for _, z := range zones {
		z = dns.CanonicalName(z)
		a.zones = append(a.zones, z)
		soa, _ := dns.NewRR(z + " 300 IN SOA ns1." + z + " hostmaster." + z + " 1 3600 600 86400 60")
		a.records[z] = append(a.records[z], soa)
	}
	return a
}

// Add adds a record in presentation format, e.g. "_acme-challenge.x.test. 300 IN CNAME y.test.".
func (a *Authority) Add(t testing.TB, rr string) {
	r, err := dns.NewRR(rr)
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	n := dns.CanonicalName(r.Header().Name)
	a.records[n] = append(a.records[n], r)
}

// TXT returns the TXT values at name.
func (a *Authority) TXT(name string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, rr := range a.records[dns.CanonicalName(name)] {
		if t, ok := rr.(*dns.TXT); ok {
			out = append(out, strings.Join(t.Txt, ""))
		}
	}
	return out
}

func (a *Authority) zoneOf(name string) string {
	best := ""
	for _, z := range a.zones {
		if dns.IsSubDomain(z, name) && len(z) > len(best) {
			best = z
		}
	}
	return best
}

// Start listens on UDP and TCP of a free port on 127.0.0.1 until the test ends.
func (a *Authority) Start(t testing.TB) string {
	a.Addr = serve(t, a, a.Keys)
	return a.Addr
}

// ServeDNS implements dns.Handler.
func (a *Authority) ServeDNS(w dns.ResponseWriter, r *dns.Msg) {
	m := new(dns.Msg)
	m.SetReply(r)
	if len(r.Question) == 0 {
		m.Rcode = dns.RcodeFormatError
		_ = w.WriteMsg(m)
		return
	}
	if r.Opcode == dns.OpcodeUpdate {
		a.update(w, r, m)
		return
	}
	q := r.Question[0]
	name := dns.CanonicalName(q.Name)
	zone := a.zoneOf(name)
	if zone == "" {
		m.Rcode = dns.RcodeRefused
		_ = w.WriteMsg(m)
		return
	}
	m.Authoritative = true
	a.mu.Lock()
	set := a.records[name]
	var soa dns.RR
	for _, rr := range a.records[zone] {
		if rr.Header().Rrtype == dns.TypeSOA {
			soa = rr
		}
	}
	for _, rr := range set {
		if rr.Header().Rrtype == q.Qtype || rr.Header().Rrtype == dns.TypeCNAME && q.Qtype != dns.TypeCNAME {
			m.Answer = append(m.Answer, dns.Copy(rr))
		}
	}
	a.mu.Unlock()
	if len(m.Answer) == 0 {
		if len(set) == 0 {
			m.Rcode = dns.RcodeNameError
		}
		if soa != nil {
			m.Ns = append(m.Ns, soa)
		}
	}
	_ = w.WriteMsg(m)
}

func (a *Authority) update(w dns.ResponseWriter, r *dns.Msg, m *dns.Msg) {
	t := r.IsTsig()
	if t == nil || w.TsigStatus() != nil {
		// Unsigned NOTAUTH (a server cannot sign with a key it rejects).
		m.Rcode = dns.RcodeNotAuth
		_ = w.WriteMsg(m)
		return
	}
	zone := dns.CanonicalName(r.Question[0].Name)
	if a.zoneOf(zone) != zone {
		m.Rcode = dns.RcodeNotAuth
		m.SetTsig(t.Hdr.Name, t.Algorithm, 300, time.Now().Unix())
		_ = w.WriteMsg(m)
		return
	}
	a.mu.Lock()
	for _, rr := range r.Ns {
		h := rr.Header()
		n := dns.CanonicalName(h.Name)
		if !dns.IsSubDomain(zone, n) {
			a.mu.Unlock()
			m.Rcode = dns.RcodeNotZone
			m.SetTsig(t.Hdr.Name, t.Algorithm, 300, time.Now().Unix())
			_ = w.WriteMsg(m)
			return
		}
		switch h.Class {
		case dns.ClassINET: // add
			c := dns.Copy(rr)
			c.Header().Name = n
			a.records[n] = append(a.records[n], c)
		case dns.ClassNONE: // delete one record
			keep := a.records[n][:0]
			for _, x := range a.records[n] {
				y := dns.Copy(rr)
				y.Header().Class, y.Header().Ttl, y.Header().Name = dns.ClassINET, x.Header().Ttl, n
				if !dns.IsDuplicate(x, y) {
					keep = append(keep, x)
				}
			}
			a.records[n] = keep
			if len(keep) == 0 {
				delete(a.records, n)
			}
		case dns.ClassANY:
			delete(a.records, n)
		}
	}
	a.Updates++
	a.mu.Unlock()
	m.SetTsig(t.Hdr.Name, t.Algorithm, 300, time.Now().Unix())
	_ = w.WriteMsg(m)
}

// Resolver answers recursive questions by asking the authority of the
// longest matching zone and following CNAMEs (like a public resolver).
type Resolver struct {
	// Zones maps zone names to the address of their authoritative server.
	Zones map[string]string
	// Addr after Start.
	Addr string
	mu   sync.Mutex
	// Asked records the questions ("TXT name").
	Asked []string
}

// Start listens on a free port on 127.0.0.1 until the test ends.
func (r *Resolver) Start(t testing.TB) string { return r.StartOn(t, "127.0.0.1:0") }

// StartOn listens on addr (e.g. the port a Pebble container was told).
func (r *Resolver) StartOn(t testing.TB, addr string) string {
	r.Addr = serveOn(t, r, nil, addr)
	return r.Addr
}

func (r *Resolver) server(name string) string {
	best, addr := "", ""
	for z, a := range r.Zones {
		z = dns.CanonicalName(z)
		if dns.IsSubDomain(z, name) && len(z) > len(best) {
			best, addr = z, a
		}
	}
	return addr
}

// ServeDNS implements dns.Handler.
func (r *Resolver) ServeDNS(w dns.ResponseWriter, q *dns.Msg) {
	m := new(dns.Msg)
	m.SetReply(q)
	m.RecursionAvailable = true
	if len(q.Question) == 0 {
		_ = w.WriteMsg(m)
		return
	}
	qt := q.Question[0].Qtype
	name := dns.CanonicalName(q.Question[0].Name)
	r.mu.Lock()
	r.Asked = append(r.Asked, dns.TypeToString[qt]+" "+name)
	r.mu.Unlock()
	cl := &dns.Client{Net: "udp", UDPSize: 4096}
	for range 8 {
		addr := r.server(name)
		if addr == "" {
			m.Rcode = dns.RcodeNameError
			break
		}
		ask := new(dns.Msg)
		ask.SetQuestion(name, qt)
		ask.RecursionDesired = false
		ask.SetEdns0(4096, false)
		resp, _, err := cl.Exchange(ask, addr)
		if err == nil && resp.Truncated {
			resp, _, err = (&dns.Client{Net: "tcp"}).Exchange(ask, addr)
		}
		if err != nil {
			m.Rcode = dns.RcodeServerFailure
			break
		}
		m.Rcode = resp.Rcode
		var next string
		for _, rr := range resp.Answer {
			m.Answer = append(m.Answer, rr)
			if c, ok := rr.(*dns.CNAME); ok && qt != dns.TypeCNAME && dns.CanonicalName(c.Hdr.Name) == name {
				next = dns.CanonicalName(c.Target)
			}
		}
		if next == "" || slicesHasType(resp.Answer, qt) {
			if len(m.Answer) == 0 {
				m.Ns = resp.Ns
			}
			break
		}
		name = next
	}
	_ = w.WriteMsg(m)
}

func slicesHasType(rrs []dns.RR, t uint16) bool {
	for _, rr := range rrs {
		if rr.Header().Rrtype == t {
			return true
		}
	}
	return false
}

func serve(t testing.TB, h dns.Handler, keys map[string]string) string {
	return serveOn(t, h, keys, "127.0.0.1:0")
}

func serveOn(t testing.TB, h dns.Handler, keys map[string]string, at string) string {
	var lc net.ListenConfig
	pc, err := lc.ListenPacket(context.Background(), "udp", at)
	if err != nil {
		t.Fatal(err)
	}
	addr := pc.LocalAddr().String()
	ln, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		_ = pc.Close()
		t.Fatal(err)
	}
	secrets := map[string]string{}
	for k, v := range keys {
		secrets[dns.CanonicalName(k)] = v
	}
	accept := func(dns.Header) dns.MsgAcceptAction { return dns.MsgAccept } // updates, too
	udp := &dns.Server{PacketConn: pc, Handler: h, TsigSecret: secrets, MsgAcceptFunc: accept}
	tcp := &dns.Server{Listener: ln, Handler: h, TsigSecret: secrets, MsgAcceptFunc: accept}
	go func() { _ = udp.ActivateAndServe() }()
	go func() { _ = tcp.ActivateAndServe() }()
	t.Cleanup(func() {
		_ = udp.Shutdown()
		_ = tcp.Shutdown()
	})
	return addr
}
