package edge

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/callmetechie/con10er/internal/dnsprovider"
	"github.com/callmetechie/con10er/internal/dnsprovider/ovhfake"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/dnstest"
	"github.com/callmetechie/con10er/internal/rfc2136"
)

// TestEdgeWildcardDNS01WithPebble obtains wildcard certificates (*.zone and
// the zone) from a local Pebble with real DNS-01 validations, for all
// ways of M36:
//
//  1. apps.c10.test lives in the DNS server of CON10ER: the TXT record is
//     set there directly;
//  2. extern.test lives on a DNS server of the customer: RFC 2136 update
//     signed with TSIG;
//  3. kunde.test lives at a provider: _acme-challenge.kunde.test is a CNAME
//     into the CON10ER zone, where the record is set;
//  4. anbieter.test lives at a provider with an API: the record is set and
//     removed there, beside a TXT record of somebody else.
//
// Pebble asks a resolver (dnstest.Resolver) that follows the delegations
// and CNAMEs. It also checks the failures (wrong CNAME, wrong TSIG secret),
// that a route below a wildcard is served with it, and the renewal.
// It runs only when scripts/test-edge-pebble.sh sets the environment:
//
//	CON10ER_TEST_PEBBLE_DNS01_DIRECTORY  directory URL of the Pebble for DNS-01
//	CON10ER_TEST_PEBBLE_CA               PEM of Pebble's HTTPS certificate
//	CON10ER_TEST_PEBBLE_DNS01_RESOLVER   address Pebble resolves through (127.0.0.1:port)
func TestEdgeWildcardDNS01WithPebble(t *testing.T) {
	dir := os.Getenv("CON10ER_TEST_PEBBLE_DNS01_DIRECTORY")
	if dir == "" {
		t.Skip("CON10ER_TEST_PEBBLE_DNS01_DIRECTORY not set (see scripts/test-edge-pebble.sh)")
	}
	caPEM, err := os.ReadFile(os.Getenv("CON10ER_TEST_PEBBLE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	acmeHTTP := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}

	// The DNS server of CON10ER with its zone.
	own := dnsserver.New(dnsserver.Options{Addr: "127.0.0.1:0"})
	own.SetZones([]dnsserver.Zone{{Name: "apps.c10.test", NS: []string{"ns1.apps.c10.test"},
		Glue: map[string][]netip.Addr{"ns1.apps.c10.test.": {netip.MustParseAddr("127.0.0.1")}}}}, nil)
	if err := own.Start(); err != nil {
		t.Fatal(err)
	}
	defer own.Stop()

	// A DNS server of the customer (RFC 2136) and a provider zone with the CNAME.
	const secret = "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LTEyMzQ="
	cust := dnstest.NewAuthority("extern.test", "kunde.test", "falsch.test", "kaputt.test")
	cust.Keys["acme.extern.test."] = secret
	cust.Add(t, "_acme-challenge.kunde.test. 300 IN CNAME kunde-test.acme.apps.c10.test.")
	cust.Add(t, "_acme-challenge.falsch.test. 300 IN CNAME woanders.example.")
	custAddr := cust.Start(t)

	// A zone at a provider with an API (stand-in for OVH) and its name server.
	prov := ovhfake.New("anbieter.test")
	defer prov.Close()
	prov.Seed("anbieter.test", "_acme-challenge", "TXT", "somebody-else")
	provAddr := serveTXT(t, func(name string) []string {
		return prov.Published("anbieter.test", strings.TrimSuffix(name, ".anbieter.test."), "TXT")
	})
	pc, err := dnsprovider.New(dnsprovider.OVH, prov.Token(), "anbieter.test", dnsprovider.Options{BaseURL: prov.URL()})
	if err != nil {
		t.Fatal(err)
	}
	both := 0 // most values of ours at once
	byAPI := &DNS01{
		Set: func(ctx context.Context, _, v string) error {
			err := pc.Add(ctx, "_acme-challenge", "TXT", v, 60)
			both = max(both, len(prov.Published("anbieter.test", "_acme-challenge", "TXT"))-1)
			return err
		},
		Unset: func(ctx context.Context, _, v string) error { return pc.Remove(ctx, "_acme-challenge", "TXT", v) },
	}

	res := &dnstest.Resolver{Zones: map[string]string{"apps.c10.test": own.LocalAddr(), "extern.test": custAddr,
		"kunde.test": custAddr, "anbieter.test": provAddr, "falsch.test": custAddr, "kaputt.test": custAddr}}
	res.StartOn(t, os.Getenv("CON10ER_TEST_PEBBLE_DNS01_RESOLVER"))

	cnameOf := func(ctx context.Context, domain string) (string, error) {
		m := new(dns.Msg)
		m.SetQuestion(dns.Fqdn(ChallengeName(domain)), dns.TypeCNAME)
		r, err := dns.ExchangeContext(ctx, m, res.Addr)
		if err != nil {
			return "", err
		}
		for _, rr := range r.Answer {
			if c, ok := rr.(*dns.CNAME); ok {
				return c.Target, nil
			}
		}
		return "", nil
	}
	target := func(domain string) string { return strings.ReplaceAll(domain, ".", "-") + ".acme.apps.c10.test." }
	direct := &DNS01{
		Set: func(_ context.Context, d, v string) error {
			own.SetChallenge(ChallengeName(d), v, 10*time.Minute)
			return nil
		},
		Unset: func(_ context.Context, d, v string) error { own.ClearChallenge(ChallengeName(d), v); return nil },
	}
	delegated := &DNS01{
		Set:   func(_ context.Context, d, v string) error { own.SetChallenge(target(d), v, 10*time.Minute); return nil },
		Unset: func(_ context.Context, d, v string) error { own.ClearChallenge(target(d), v); return nil },
		Check: func(ctx context.Context, d string) error {
			got, err := cnameOf(ctx, d)
			if err != nil {
				return err
			}
			if got != target(d) {
				return fmt.Errorf("CNAME %s zeigt auf %q statt auf %s", ChallengeName(d), got, target(d))
			}
			return nil
		},
	}
	update := func(c rfc2136.Config) *DNS01 {
		return &DNS01{
			Set:     func(ctx context.Context, d, v string) error { return c.Add(ctx, ChallengeName(d), v, 60) },
			Unset:   func(ctx context.Context, d, v string) error { return c.Remove(ctx, ChallengeName(d), v) },
			Visible: func(ctx context.Context, d, v string) error { return c.WaitVisible(ctx, ChallengeName(d), v) },
		}
	}
	good := rfc2136.Config{Server: custAddr, KeyName: "acme.extern.test", Secret: secret}
	bad := good
	bad.Secret = "d3Jvbmctd3Jvbmctd3Jvbmc="

	store := &memStore{m: map[string][]byte{}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cm := NewCertManager(store, log, NewHTTP01())
	var mu sync.Mutex
	last := map[string]CertStatus{}
	removed := map[string]bool{}
	cm.OnStatus = func(s CertStatus) {
		mu.Lock()
		last[s.Name] = s
		mu.Unlock()
	}
	cm.OnRemove = func(n string) {
		mu.Lock()
		removed[n] = true
		mu.Unlock()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cm.Configure(ctx, ACMEConfig{DirectoryURL: dir, Email: "admin@example.de", HTTPClient: acmeHTTP})

	// An Edge with a route below the CNAME-delegated wildcard.
	web := backend(t, "web")
	tlsPort := freePort(t, "127.0.0.1")
	s := New(Options{HTTPAddr: "127.0.0.1:" + strconv.Itoa(freePort(t, "127.0.0.1")), HTTPSAddr: "127.0.0.1:" + strconv.Itoa(tlsPort),
		Dialer: fakeDialer{map[string]string{"web": web.Listener.Addr().String()}}, Certs: cm, Log: log})
	host := "shop.kunde.test"
	s.Apply(ctx, Config{Routes: []Route{{ID: "r1", TenantID: "default", Kind: KindHTTP, Hostname: host, TLS: true,
		Target: Target{Kind: TargetLocal, Service: "web", Port: 1}}}})
	defer s.Stop()
	cm.SetWildcards(ctx, []Wildcard{
		{Domain: "apps.c10.test", Solver: direct},
		{Domain: "extern.test", Solver: update(good)},
		{Domain: "kunde.test", Solver: delegated},
		{Domain: "anbieter.test", Solver: byAPI},
		{Domain: "falsch.test", Solver: delegated},
		{Domain: "kaputt.test", Solver: update(rfc2136.Config{Server: custAddr, KeyName: "acme.extern.test", Secret: bad.Secret,
			Zone: "kaputt.test"})},
	})
	go cm.Run(ctx)

	wait := func(name string, ok func(CertStatus) bool) CertStatus {
		t.Helper()
		deadline := time.Now().Add(2 * time.Minute)
		for time.Now().Before(deadline) {
			mu.Lock()
			st, found := last[name]
			mu.Unlock()
			if found && ok(st) {
				return st
			}
			time.Sleep(200 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("%s: last state %+v", name, last[name])
		return CertStatus{}
	}
	valid := func(s CertStatus) bool { return s.Status == CertValid }
	for _, d := range []string{"apps.c10.test", "extern.test", "kunde.test", "anbieter.test"} {
		wait(WildcardName(d), valid)
		c := cm.Get("irgendwas." + d)
		if c == nil || !slices.Contains(c.Leaf.DNSNames, "*."+d) || !slices.Contains(c.Leaf.DNSNames, d) ||
			!strings.Contains(strings.ToLower(c.Leaf.Issuer.CommonName), "pebble") {
			t.Fatalf("%s: certificate %v", d, c)
		}
		if cm.Get("a.b."+d) != nil {
			t.Fatalf("%s: two labels below must not match", d)
		}
	}
	// The challenge records are gone afterwards.
	if v := cust.TXT("_acme-challenge.extern.test"); len(v) != 0 {
		t.Fatalf("RFC 2136 records left: %v", v)
	}

	if v := prov.Stored("anbieter.test", "_acme-challenge", "TXT"); both != 2 || !slices.Equal(v, []string{"somebody-else"}) {
		t.Fatalf("records at the provider: %d at once, left %v", both, v)
	}

	// Failures: a wrong CNAME stays "not ready" without an order; a wrong
	// TSIG secret is an error with a clear message.
	st := wait("*.falsch.test", func(s CertStatus) bool { return s.Error != "" })
	if st.Status != CertPending || !strings.Contains(st.Error, "CNAME") {
		t.Fatalf("wrong CNAME: %+v", st)
	}
	st = wait("*.kaputt.test", func(s CertStatus) bool { return s.Status == CertError })
	if !strings.Contains(st.Error, "TSIG") {
		t.Fatalf("wrong TSIG: %+v", st)
	}

	// The route below the wildcard needs no certificate of its own and is
	// served with the wildcard over HTTPS.
	for _, cs := range cm.Status() {
		if cs.Name == host {
			t.Fatalf("own certificate for %s: %+v", host, cs)
		}
	}
	cl := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", "127.0.0.1:"+strconv.Itoa(tlsPort))
		},
		TLSClientConfig: &tls.Config{ServerName: host, InsecureSkipVerify: true}}} // the names are checked below
	res2, err := cl.Get("https://" + host + "/x")
	if err != nil {
		t.Fatal(err)
	}
	_ = res2.Body.Close()
	if names := res2.TLS.PeerCertificates[0].DNSNames; !slices.Contains(names, "*.kunde.test") {
		t.Fatalf("served %v", names)
	}

	// Less than 30 days left: renewed.
	first := cm.Get("x.extern.test").Leaf
	cm.mu.Lock()
	cm.now = func() time.Time { return first.NotAfter.Add(-29 * 24 * time.Hour) }
	cm.mu.Unlock()
	cm.Retry("*.extern.test")
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if c := cm.Get("x.extern.test"); c != nil && c.Leaf.SerialNumber.Cmp(first.SerialNumber) != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("wildcard not renewed")
		}
		time.Sleep(300 * time.Millisecond)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("cancelled")
	}
}

// serveTXT is a name server that answers TXT questions from f.
func serveTXT(t *testing.T, f func(name string) []string) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
		r := new(dns.Msg)
		r.SetReply(m)
		r.Authoritative = true
		q := m.Question[0]
		if q.Qtype == dns.TypeTXT {
			for _, v := range f(strings.ToLower(q.Name)) {
				r.Answer = append(r.Answer, &dns.TXT{Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 60}, Txt: []string{v}})
			}
		}
		_ = w.WriteMsg(r)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return pc.LocalAddr().String()
}
