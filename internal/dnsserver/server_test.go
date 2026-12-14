package dnsserver

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
)

const (
	axfrKey   = "con10er-axfr.apps.example.de."
	updateKey = "con10er-acme.apps.example.de."
)

var (
	axfrSecret   = NewSecret()
	updateSecret = NewSecret()
)

func testZone() Zone {
	return Zone{
		Name: "apps.example.de", Serial: 2026121401,
		NS: []string{"ns1.apps.example.de", "ns2.apps.example.de"},
		Glue: map[string][]netip.Addr{
			"ns1.apps.example.de.": {netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("2001:db8:10::10")},
			"ns2.apps.example.de.": {netip.MustParseAddr("198.51.100.20")},
		},
		Records: []Record{
			{Name: "grafana", Type: "A", Value: "203.0.113.20"},
			{Name: "git", Type: "AAAA", Value: "2001:db8:20::20"},
			{Name: "www", Type: "CNAME", Value: "grafana"},
			{Name: "*.shop", Type: "A", Value: "203.0.113.30"},
			{Name: "deep.sub", Type: "TXT", Value: "hello"},
			{Name: "@", Type: "CAA", Value: `0 issue "letsencrypt.org"`},
			{Name: "big", Type: "TXT", Value: strings.Repeat("x", 1500)},
		},
		TransferFrom: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		TransferKey:  axfrKey,
		UpdateKey:    updateKey,
	}
}

type updates struct {
	mu  sync.Mutex
	ops []UpdateOp
}

func start(t *testing.T) (*Server, string, *updates) {
	t.Helper()
	u := &updates{}
	s := New(Options{Addr: "127.0.0.1:0", Update: func(_ context.Context, _ string, ops []UpdateOp) error {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.ops = append(u.ops, ops...)
		return nil
	}})
	probs := s.SetZones([]Zone{testZone()}, []Key{
		{Name: axfrKey, Algorithm: dns.HmacSHA256, Secret: axfrSecret},
		{Name: updateKey, Algorithm: dns.HmacSHA256, Secret: updateSecret},
	})
	if len(probs) > 0 {
		t.Fatalf("problems: %v", probs)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	running, addrs, _ := s.Status()
	if !running || len(addrs) != 2 {
		t.Fatalf("status %v %v", running, addrs)
	}
	return s, s.LocalAddr(), u
}

func tcpAddr(s *Server) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addrs[1].String()
}

func ask(t *testing.T, addr, net, name string, qtype uint16, edit func(*dns.Msg)) *dns.Msg {
	t.Helper()
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(name), qtype)
	if edit != nil {
		edit(m)
	}
	c := &dns.Client{Net: net, Timeout: 2 * time.Second, UDPSize: 4096}
	r, _, err := c.Exchange(m, addr)
	if err != nil {
		t.Fatalf("%s %s: %v", name, dns.TypeToString[qtype], err)
	}
	return r
}

func TestQueries(t *testing.T) {
	s, addr, _ := start(t)
	cases := []struct {
		name  string
		qtype uint16
		rcode int
		want  string // substring of the first answer
		nAns  int
	}{
		{"grafana.apps.example.de", dns.TypeA, dns.RcodeSuccess, "203.0.113.20", 1},
		{"GRAFANA.Apps.Example.De", dns.TypeA, dns.RcodeSuccess, "203.0.113.20", 1},
		{"git.apps.example.de", dns.TypeAAAA, dns.RcodeSuccess, "2001:db8:20::20", 1},
		{"git.apps.example.de", dns.TypeA, dns.RcodeSuccess, "", 0}, // NODATA
		{"nope.apps.example.de", dns.TypeA, dns.RcodeNameError, "", 0},
		{"sub.apps.example.de", dns.TypeTXT, dns.RcodeSuccess, "", 0}, // empty non-terminal
		{"www.apps.example.de", dns.TypeA, dns.RcodeSuccess, "CNAME", 2},
		{"anything.shop.apps.example.de", dns.TypeA, dns.RcodeSuccess, "203.0.113.30", 1},
		{"apps.example.de", dns.TypeSOA, dns.RcodeSuccess, "2026121401", 1},
		{"apps.example.de", dns.TypeNS, dns.RcodeSuccess, "ns1.apps.example.de.", 2},
		{"apps.example.de", dns.TypeCAA, dns.RcodeSuccess, "letsencrypt.org", 1},
		{"ns1.apps.example.de", dns.TypeAAAA, dns.RcodeSuccess, "2001:db8:10::10", 1},
		{"example.com", dns.TypeA, dns.RcodeRefused, "", 0},
		{"example.de", dns.TypeNS, dns.RcodeRefused, "", 0},
	}
	for _, c := range cases {
		r := ask(t, addr, "udp", c.name, c.qtype, func(m *dns.Msg) { m.RecursionDesired = true })
		if r.Rcode != c.rcode {
			t.Errorf("%s %s: rcode %s, want %s", c.name, dns.TypeToString[c.qtype], dns.RcodeToString[r.Rcode], dns.RcodeToString[c.rcode])
			continue
		}
		if r.RecursionAvailable {
			t.Errorf("%s: RA set", c.name)
		}
		if len(r.Answer) != c.nAns {
			t.Errorf("%s %s: %d answers, want %d: %v", c.name, dns.TypeToString[c.qtype], len(r.Answer), c.nAns, r.Answer)
			continue
		}
		if c.want != "" && !strings.Contains(r.Answer[0].String(), c.want) {
			t.Errorf("%s: answer %s lacks %q", c.name, r.Answer[0], c.want)
		}
		if c.rcode != dns.RcodeRefused && !r.Authoritative {
			t.Errorf("%s: AA not set", c.name)
		}
		if (c.rcode == dns.RcodeNameError || (c.rcode == dns.RcodeSuccess && c.nAns == 0)) && (len(r.Ns) != 1 || r.Ns[0].Header().Rrtype != dns.TypeSOA) {
			t.Errorf("%s: negative answer without SOA: %v", c.name, r.Ns)
		}
	}
	// NS answer carries glue.
	r := ask(t, addr, "udp", "apps.example.de", dns.TypeNS, nil)
	if len(r.Extra) < 3 {
		t.Errorf("NS without glue: %v", r.Extra)
	}
	// Ephemeral test record.
	s.AddEphemeral("c10-check-abc.apps.example.de", []string{"token"}, time.Minute)
	r = ask(t, addr, "udp", "c10-check-abc.apps.example.de", dns.TypeTXT, nil)
	if len(r.Answer) != 1 || !strings.Contains(r.Answer[0].String(), "token") {
		t.Errorf("ephemeral: %v", r.Answer)
	}
	// A value longer than one character-string (the TCP check) is served in
	// pieces of 255 bytes over TCP.
	big := strings.Repeat("c10-check-big-", 110)
	s.AddEphemeral("c10-check-big.apps.example.de", []string{big}, time.Minute)
	r = ask(t, tcpAddr(s), "tcp", "c10-check-big.apps.example.de", dns.TypeTXT, nil)
	if r.Rcode != dns.RcodeSuccess || len(r.Answer) != 1 {
		t.Fatalf("big ephemeral over TCP: rcode %d, %v", r.Rcode, r.Answer)
	}
	if txt := r.Answer[0].(*dns.TXT); strings.Join(txt.Txt, "") != big || len(txt.Txt) != 7 {
		t.Errorf("big ephemeral: %d strings", len(txt.Txt))
	}
}

func TestNoAmplification(t *testing.T) {
	s, addr, _ := start(t)
	// ANY gets the minimal RFC 8482 answer.
	r := ask(t, addr, "udp", "apps.example.de", dns.TypeANY, nil)
	if len(r.Answer) != 1 || r.Answer[0].Header().Rrtype != dns.TypeHINFO {
		t.Errorf("ANY: %v", r.Answer)
	}
	// Large answers are truncated over UDP, even with a large EDNS buffer.
	r = ask(t, addr, "udp", "big.apps.example.de", dns.TypeTXT, func(m *dns.Msg) { m.SetEdns0(4096, false) })
	if !r.Truncated || r.Len() > maxUDPSize {
		t.Errorf("big TXT over UDP: tc=%v len=%d", r.Truncated, r.Len())
	}
	// ... and complete over TCP.
	r = ask(t, tcpAddr(s), "tcp", "big.apps.example.de", dns.TypeTXT, nil)
	if r.Truncated || len(r.Answer) != 1 {
		t.Errorf("big TXT over TCP: tc=%v %d", r.Truncated, len(r.Answer))
	}
	// No transfer over UDP.
	r = ask(t, addr, "udp", "apps.example.de", dns.TypeAXFR, nil)
	if r.Rcode != dns.RcodeRefused {
		t.Errorf("AXFR over UDP: %s", dns.RcodeToString[r.Rcode])
	}
	// CHAOS (version.bind) is refused.
	r = ask(t, addr, "udp", "version.bind", dns.TypeTXT, func(m *dns.Msg) { m.Question[0].Qclass = dns.ClassCHAOS })
	if r.Rcode != dns.RcodeRefused {
		t.Errorf("CHAOS: %s", dns.RcodeToString[r.Rcode])
	}
}

func transfer(t *testing.T, addr string, key *Key) ([]dns.RR, error) {
	t.Helper()
	m := new(dns.Msg)
	m.SetAxfr("apps.example.de.")
	tr := &dns.Transfer{}
	if key != nil {
		m.SetTsig(key.Name, key.Algorithm, 300, time.Now().Unix())
		tr.TsigProvider = KeyProvider(*key)
	}
	ch, err := tr.In(m, addr)
	if err != nil {
		return nil, err
	}
	var out []dns.RR
	for env := range ch {
		if env.Error != nil {
			return out, env.Error
		}
		out = append(out, env.RR...)
	}
	return out, nil
}

func TestTransfer(t *testing.T) {
	s, _, _ := start(t)
	var events []TransferEvent
	var mu sync.Mutex
	s.opts.OnTransfer = func(e TransferEvent) { mu.Lock(); events = append(events, e); mu.Unlock() }
	tcp := tcpAddr(s)

	// Without TSIG: refused.
	if rrs, err := transfer(t, tcp, nil); err == nil && len(rrs) > 0 {
		t.Fatalf("transfer without key succeeded: %d records", len(rrs))
	}
	// Wrong secret: refused.
	bad := Key{Name: axfrKey, Algorithm: dns.HmacSHA256, Secret: NewSecret()}
	if rrs, err := transfer(t, tcp, &bad); err == nil && len(rrs) > 0 {
		t.Fatal("transfer with wrong secret succeeded")
	}
	// The update key is not the transfer key.
	upd := Key{Name: updateKey, Algorithm: dns.HmacSHA256, Secret: updateSecret}
	if rrs, err := transfer(t, tcp, &upd); err == nil && len(rrs) > 0 {
		t.Fatal("transfer with the update key succeeded")
	}
	// Right key: full zone between two SOAs.
	good := Key{Name: axfrKey, Algorithm: dns.HmacSHA256, Secret: axfrSecret}
	rrs, err := transfer(t, tcp, &good)
	if err != nil {
		t.Fatal(err)
	}
	if len(rrs) < 10 || rrs[0].Header().Rrtype != dns.TypeSOA || rrs[len(rrs)-1].Header().Rrtype != dns.TypeSOA {
		t.Fatalf("transfer: %d records: %v", len(rrs), rrs)
	}
	// The server reports a served transfer after the last message went out,
	// so the client may be done first: wait for the event.
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		mu.Lock()
		served := slices.ContainsFunc(events, func(e TransferEvent) bool { return e.Allowed })
		mu.Unlock()
		if served {
			break
		}
	}
	// Address not on the list: refused even with the key.
	z := testZone()
	z.TransferFrom = []netip.Prefix{netip.MustParsePrefix("198.51.100.20/32")}
	s.SetZones([]Zone{z}, []Key{good, upd})
	if rrs, err := transfer(t, tcp, &good); err == nil && len(rrs) > 0 {
		t.Fatal("transfer from a foreign address succeeded")
	}
	mu.Lock()
	defer mu.Unlock()
	allowed := 0
	for _, e := range events {
		if e.Allowed {
			allowed++
		}
	}
	if allowed != 1 || len(events) < 4 {
		t.Errorf("events: %+v", events)
	}
}

func sendUpdate(t *testing.T, addr string, key *Key, build func(m *dns.Msg)) *dns.Msg {
	t.Helper()
	m := new(dns.Msg)
	m.SetUpdate("apps.example.de.")
	build(m)
	c := &dns.Client{Net: "tcp", Timeout: 2 * time.Second}
	if key != nil {
		m.SetTsig(key.Name, key.Algorithm, 300, time.Now().Unix())
		c.TsigProvider = KeyProvider(*key)
	}
	r, _, err := c.Exchange(m, addr)
	if err != nil && r == nil {
		t.Fatal(err)
	}
	return r
}

func txtRR(s string) dns.RR {
	rr, _ := dns.NewRR(s)
	return rr
}

func TestUpdateLimits(t *testing.T) {
	s, _, u := start(t)
	tcp := tcpAddr(s)
	upd := Key{Name: updateKey, Algorithm: dns.HmacSHA256, Secret: updateSecret}
	axfr := Key{Name: axfrKey, Algorithm: dns.HmacSHA256, Secret: axfrSecret}
	acme := func(m *dns.Msg) { m.Insert([]dns.RR{txtRR(`_acme-challenge.git.apps.example.de. 60 IN TXT "kX9q"`)}) }

	if r := sendUpdate(t, tcp, nil, acme); r.Rcode != dns.RcodeRefused {
		t.Errorf("unsigned update: %s", dns.RcodeToString[r.Rcode])
	}
	if r := sendUpdate(t, tcp, &axfr, acme); r.Rcode != dns.RcodeRefused {
		t.Errorf("update with the transfer key: %s", dns.RcodeToString[r.Rcode])
	}
	for name, build := range map[string]func(*dns.Msg){
		"A record":       func(m *dns.Msg) { m.Insert([]dns.RR{txtRR(`_acme-challenge.apps.example.de. 60 IN A 1.2.3.4`)}) },
		"other TXT name": func(m *dns.Msg) { m.Insert([]dns.RR{txtRR(`www.apps.example.de. 60 IN TXT "x"`)}) },
		"delete name":    func(m *dns.Msg) { m.RemoveName([]dns.RR{txtRR(`grafana.apps.example.de. 60 IN A 1.2.3.4`)}) },
		"prerequisite": func(m *dns.Msg) {
			m.NameUsed([]dns.RR{txtRR(`grafana.apps.example.de. 60 IN A 1.2.3.4`)})
			acme(m)
		},
		"mixed": func(m *dns.Msg) {
			acme(m)
			m.Insert([]dns.RR{txtRR(`evil.apps.example.de. 60 IN TXT "x"`)})
		},
	} {
		if r := sendUpdate(t, tcp, &upd, build); r.Rcode != dns.RcodeRefused {
			t.Errorf("%s: %s", name, dns.RcodeToString[r.Rcode])
		}
	}
	u.mu.Lock()
	if len(u.ops) != 0 {
		t.Fatalf("refused updates were applied: %+v", u.ops)
	}
	u.mu.Unlock()

	r := sendUpdate(t, tcp, &upd, acme)
	if r.Rcode != dns.RcodeSuccess {
		t.Fatalf("acme update: %s", dns.RcodeToString[r.Rcode])
	}
	r = sendUpdate(t, tcp, &upd, func(m *dns.Msg) {
		m.Remove([]dns.RR{txtRR(`_acme-challenge.git.apps.example.de. 60 IN TXT "kX9q"`)})
	})
	if r.Rcode != dns.RcodeSuccess {
		t.Fatalf("acme delete: %s", dns.RcodeToString[r.Rcode])
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.ops) != 2 || u.ops[0].Value != "kX9q" || u.ops[0].Delete || !u.ops[1].Delete || u.ops[1].Value != "kX9q" {
		t.Errorf("ops: %+v", u.ops)
	}
}

func TestTSIGQuery(t *testing.T) {
	_, addr, _ := start(t)
	// A query signed with an unknown key gets NOTAUTH.
	m := new(dns.Msg)
	m.SetQuestion("grafana.apps.example.de.", dns.TypeA)
	m.SetTsig("unknown.", dns.HmacSHA256, 300, time.Now().Unix())
	c := &dns.Client{Net: "udp", Timeout: 2 * time.Second, TsigProvider: KeyProvider(Key{Name: "unknown.", Algorithm: dns.HmacSHA256, Secret: NewSecret()})}
	r, _, _ := c.Exchange(m, addr)
	if r == nil || r.Rcode != dns.RcodeNotAuth || len(r.Answer) != 0 {
		t.Errorf("bad TSIG: %v", r)
	}
}

func TestRateLimit(t *testing.T) {
	rl := newRateLimiter(5)
	a := netip.MustParseAddr("192.0.2.1")
	b := netip.MustParseAddr("192.0.2.200") // same /24
	pass, slip, drop := 0, 0, 0
	for i := range 40 {
		ip := a
		if i%2 == 1 {
			ip = b
		}
		switch rl.check(ip) {
		case rlPass:
			pass++
		case rlSlip:
			slip++
		case rlDrop:
			drop++
		}
	}
	if pass > 11 || slip == 0 || drop == 0 {
		t.Errorf("pass %d slip %d drop %d", pass, slip, drop)
	}
	if rl.check(netip.MustParseAddr("198.51.100.1")) != rlPass {
		t.Error("other network limited")
	}
}

func TestNotify(t *testing.T) {
	// A fake secondary that records NOTIFY messages.
	got := make(chan *dns.Msg, 4)
	sec := &dns.Server{Addr: "127.0.0.1:0", Net: "udp", TsigProvider: KeyProvider(Key{Name: axfrKey, Algorithm: dns.HmacSHA256, Secret: axfrSecret}),
		Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
			if w.TsigStatus() == nil && r.IsTsig() != nil {
				got <- r
			}
			m := new(dns.Msg)
			m.SetReply(r)
			if t := r.IsTsig(); t != nil {
				m.SetTsig(t.Hdr.Name, t.Algorithm, 300, time.Now().Unix())
			}
			_ = w.WriteMsg(m)
		})}
	ready := make(chan struct{})
	sec.NotifyStartedFunc = func() { close(ready) }
	go func() { _ = sec.ListenAndServe() }()
	<-ready
	defer func() { _ = sec.Shutdown() }()

	s := New(Options{Addr: "127.0.0.1:0"})
	z := testZone()
	z.Notify = []string{sec.PacketConn.LocalAddr().String()}
	s.SetZones([]Zone{z}, []Key{{Name: axfrKey, Algorithm: dns.HmacSHA256, Secret: axfrSecret}})
	res := s.Notify(context.Background(), "apps.example.de")
	for target, err := range res {
		if err != nil {
			t.Fatalf("notify %s: %v", target, err)
		}
	}
	select {
	case m := <-got:
		if m.Opcode != dns.OpcodeNotify || m.Question[0].Name != "apps.example.de." {
			t.Errorf("notify message: %v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no notify received")
	}
}

func TestZoneHelpers(t *testing.T) {
	if NextSerial(2026121401, "20261214") != 2026121402 || NextSerial(2026121301, "20261214") != 2026121400 {
		t.Error("NextSerial")
	}
	z := testZone()
	h1 := ContentHash(z)
	z.Serial++
	if ContentHash(z) != h1 {
		t.Error("hash depends on serial")
	}
	z.Records = append(z.Records, Record{Name: "new", Type: "A", Value: "203.0.113.99"})
	if ContentHash(z) == h1 {
		t.Error("hash ignores records")
	}
	bad := []Record{
		{Name: "x", Type: "A", Value: "2001:db8::1"},
		{Name: "x", Type: "MX", Value: "10 mail"},
		{Name: "www", Type: "A", Value: "203.0.113.1"}, // next to the CNAME
		{Name: "@", Type: "NS", Value: "evil.example."},
		{Name: "outside.example.org.", Type: "A", Value: "203.0.113.1"},
	}
	z.Records = append(testZone().Records, bad...)
	if p := Validate(z); len(p) != len(bad) {
		t.Errorf("problems: %v", p)
	}
	for _, n := range []string{"@", "*", "www", "_acme-challenge.git", "*.shop"} {
		if err := ValidRecordName(n); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	for _, n := range []string{"", "a..b", "www.", "a.*", "-x", "ä"} {
		if ValidRecordName(n) == nil {
			t.Errorf("%q accepted", n)
		}
	}
	if ValidZoneName("de") == nil || ValidZoneName("apps.example.de") != nil {
		t.Error("ValidZoneName")
	}
}
