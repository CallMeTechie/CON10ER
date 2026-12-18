package edge

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/acme"
)

// testCertPEM returns key and certificate PEM (the format the manager
// stores) for names, valid from notBefore to notAfter.
func testCertPEM(t *testing.T, names []string, notBefore, notAfter time.Time) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: names[0]}, Issuer: pkix.Name{CommonName: "Test CA"},
		DNSNames: names, NotBefore: notBefore, NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, _ := x509.MarshalECPrivateKey(key)
	data := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})
	return append(data, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
}

// slowStore is a store whose reads take time, like the encrypted database
// of the server on a slow disk: it widens the window in which the issue
// loop could see a name before its stored certificate is loaded.
type slowStore struct {
	memStore
	delay time.Duration
}

func (s *slowStore) Get(ctx context.Context, k string) ([]byte, error) {
	time.Sleep(s.delay)
	return s.memStore.Get(ctx, k)
}

// fakeCA stands in for the ACME server: it counts orders per name and
// answers with a certificate or the error set for the name.
type fakeCA struct {
	t     *testing.T
	mu    sync.Mutex
	now   func() time.Time
	life  time.Duration
	err   map[string]error
	calls map[string]int
	store CertStore
	m     *CertManager
}

func (f *fakeCA) issue(ctx context.Context, host string) (*tls.Certificate, error) {
	f.mu.Lock()
	f.calls[host]++
	err := f.err[host]
	f.mu.Unlock()
	time.Sleep(5 * time.Millisecond)
	if err != nil {
		return nil, err
	}
	now := f.now()
	data := testCertPEM(f.t, []string{host}, now.Add(-time.Minute), now.Add(f.life))
	c, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, err
	}
	f.m.mu.Lock()
	prefix := f.m.prefix()
	f.m.mu.Unlock()
	if err := f.store.Put(ctx, prefix+"cert/"+host, data); err != nil {
		return nil, err
	}
	return &c, nil
}

func (f *fakeCA) count(host string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[host]
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

const testDir = "https://ca.test/directory"

// startManager starts a manager like the server does after a restart:
// configure, run the loop, then wildcards and hosts in quick succession.
func startManager(t *testing.T, store CertStore, ca *fakeCA, clk *clock, hosts ...string) (*CertManager, func()) {
	t.Helper()
	m := NewCertManager(store, slog.New(slog.NewTextHandler(io.Discard, nil)), NewHTTP01())
	m.now = clk.now
	ca.m, ca.store = m, store
	m.issueFn = ca.issue
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.Configure(ctx, ACMEConfig{DirectoryURL: testDir})
	go func() {
		defer close(done)
		m.Run(ctx)
	}()
	m.SetWildcards(ctx, nil)
	m.SetHosts(ctx, hosts)
	return m, func() {
		cancel()
		<-done
	}
}

func newCA(t *testing.T, clk *clock) *fakeCA {
	return &fakeCA{t: t, now: clk.now, life: 90 * 24 * time.Hour, err: map[string]error{}, calls: map[string]int{}}
}

// settle waits until the issue loop is idle.
func settle(m *CertManager) {
	for range 3 {
		m.Kick()
		time.Sleep(30 * time.Millisecond)
	}
}

// A stored certificate is used after every restart: no new order, even
// when reading the store is slow and the loop runs at the same time.
func TestCertReusedAfterRestart(t *testing.T) {
	clk := &clock{t: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	st := &slowStore{memStore: memStore{m: map[string][]byte{}}, delay: 20 * time.Millisecond}
	ca := newCA(t, clk)
	m, stop := startManager(t, st, ca, clk, "con10er.test")
	deadline := time.Now().Add(5 * time.Second)
	for m.Get("con10er.test") == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	settle(m)
	stop()
	if n := ca.count("con10er.test"); n != 1 {
		t.Fatalf("first start: %d orders, want 1", n)
	}
	serial := m.Get("con10er.test").Leaf.SerialNumber

	for i := range 5 {
		clk.set(clk.now().Add(24 * time.Hour))
		m, stop = startManager(t, st, ca, clk, "con10er.test")
		settle(m)
		c := m.Get("con10er.test")
		stop()
		if c == nil || c.Leaf.SerialNumber.Cmp(serial) != 0 {
			t.Fatalf("restart %d: stored certificate not served", i+1)
		}
	}
	if n := ca.count("con10er.test"); n != 1 {
		t.Fatalf("after restarts: %d orders, want 1", n)
	}
}

// Re-applying the hosts (route edits, stack redeploys, aliases added) and
// a name that is briefly gone never order a second certificate.
func TestNoDoubleIssuance(t *testing.T) {
	clk := &clock{t: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	st := &slowStore{memStore: memStore{m: map[string][]byte{}}, delay: 5 * time.Millisecond}
	ca := newCA(t, clk)
	m, stop := startManager(t, st, ca, clk, "con10er.test")
	defer stop()
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch i % 4 {
			case 0:
				m.SetHosts(ctx, []string{"con10er.test", "www.con10er.test"})
			case 1:
				m.SetHosts(ctx, nil) // target briefly gone
			case 2:
				m.SetWildcards(ctx, nil)
			default:
				m.Kick()
			}
		}()
	}
	wg.Wait()
	m.SetHosts(ctx, []string{"con10er.test", "www.con10er.test"})
	deadline := time.Now().Add(5 * time.Second)
	for (m.Get("con10er.test") == nil || m.Get("www.con10er.test") == nil) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	settle(m)
	for _, n := range []string{"con10er.test", "www.con10er.test"} {
		if c := ca.count(n); c != 1 {
			t.Errorf("%s: %d orders, want 1", n, c)
		}
	}
	if got := m.Counters()["con10er.test"].Issued; got != 1 {
		t.Errorf("counter %d", got)
	}
}

// A rate limit keeps the valid certificate in use, shows it as valid with
// the failed renewal and waits (across a restart) until the time the CA
// named.
func TestRateLimitKeepsCertificateAndWaits(t *testing.T) {
	start := time.Date(2026, 12, 18, 12, 44, 10, 0, time.UTC)
	clk := &clock{t: start}
	st := &memStore{m: map[string][]byte{}}
	// A stored certificate in its renewal window (20 days left).
	pemData := testCertPEM(t, []string{"con10er.test"}, start.Add(-70*24*time.Hour), start.Add(20*24*time.Hour))
	st.m["edge/"+prefixHash(testDir)+"/cert/con10er.test"] = pemData
	ca := newCA(t, clk)
	retry := time.Date(2026, 12, 19, 5, 25, 0, 0, time.UTC)
	ca.err["con10er.test"] = &acme.Error{StatusCode: http.StatusTooManyRequests, ProblemType: "urn:ietf:params:acme:error:rateLimited",
		Detail: "too many certificates (5) already issued for this exact set of identifiers in the last 168h0m0s, retry after " +
			"2026-12-19 05:25:00 UTC: see https://letsencrypt.org/docs/rate-limits/#new-certificates-per-exact-set-of-identifiers"}

	m, stop := startManager(t, st, ca, clk, "con10er.test")
	settle(m)
	if n := ca.count("con10er.test"); n != 1 {
		t.Fatalf("%d orders, want 1", n)
	}
	c := m.Get("con10er.test")
	if c == nil || !c.Leaf.NotAfter.Equal(start.Add(20*24*time.Hour)) {
		t.Fatal("the valid certificate is no longer served")
	}
	sts := m.Status()
	if len(sts) != 1 || sts[0].Status != CertValid || !sts[0].RateLimited || sts[0].NextAttempt == nil || !sts[0].NextAttempt.Equal(retry) ||
		!strings.Contains(sts[0].Error, "Let’s Encrypt") || !strings.Contains(sts[0].Detail, "too many certificates") {
		t.Fatalf("status %+v", sts)
	}
	// "Erneut versuchen" does not ask the CA while its limit holds.
	if until, limited := m.RateLimitedUntil("con10er.test"); !limited || !until.Equal(retry) {
		t.Fatalf("rate limit until %v %v", until, limited)
	}
	m.Retry("con10er.test")
	// More rounds before the time: no further order.
	clk.set(start.Add(2 * time.Hour))
	settle(m)
	stop()
	if n := ca.count("con10er.test"); n != 1 {
		t.Fatalf("%d orders before the retry time, want 1", n)
	}

	// Restart before the time: the waiting time was stored.
	clk.set(start.Add(3 * time.Hour))
	m, stop = startManager(t, st, ca, clk, "con10er.test")
	settle(m)
	sts = m.Status()
	if n := ca.count("con10er.test"); n != 1 {
		t.Fatalf("%d orders after a restart before the retry time, want 1", n)
	}
	if len(sts) != 1 || sts[0].Status != CertValid || sts[0].NextAttempt == nil || !sts[0].NextAttempt.Equal(retry) || !sts[0].RateLimited {
		t.Fatalf("status after restart %+v", sts)
	}
	// After the time the renewal is tried again and succeeds.
	delete(ca.err, "con10er.test")
	clk.set(retry.Add(time.Minute))
	m.Kick()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if c := m.Get("con10er.test"); c != nil && c.Leaf.NotAfter.After(start.Add(60*24*time.Hour)) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	if n := ca.count("con10er.test"); n != 2 {
		t.Fatalf("%d orders after the retry time, want 2", n)
	}
	if sts := m.Status(); sts[0].Error != "" || sts[0].NextAttempt != nil || sts[0].RateLimited {
		t.Fatalf("status after the renewal %+v", sts[0])
	}
	// A new start after the success does not wait any more.
	m, stop = startManager(t, st, ca, clk, "con10er.test")
	settle(m)
	stop()
	if sts := m.Status(); sts[0].NextAttempt != nil || ca.count("con10er.test") != 2 {
		t.Fatalf("after success: %+v, %d orders", sts[0], ca.count("con10er.test"))
	}
}

// A failed first order without a certificate is shown as failed with the
// next attempt; nothing valid is dropped by a failure.
func TestFailureWithoutCertificate(t *testing.T) {
	clk := &clock{t: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	ca := newCA(t, clk)
	ca.err["new.test"] = errors.New("connection refused")
	m, stop := startManager(t, &memStore{m: map[string][]byte{}}, ca, clk, "new.test")
	settle(m)
	stop()
	sts := m.Status()
	if len(sts) != 1 || sts[0].Status != CertError || sts[0].NextAttempt == nil || sts[0].RateLimited ||
		!sts[0].NextAttempt.Equal(clk.now().Add(10*time.Minute)) {
		t.Fatalf("status %+v", sts)
	}
}

func prefixHash(dir string) string {
	m := &CertManager{cfg: ACMEConfig{DirectoryURL: dir}}
	return strings.TrimSuffix(strings.TrimPrefix(m.prefix(), "edge/"), "/")
}

// Certificates are renewed 30 days before they end, short-lived ones when a
// third of their lifetime is left.
func TestRenewalWindow(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		from, to  time.Time
		wantRenew string
	}{
		{"90 days, 31 left", now.Add(-59 * 24 * time.Hour), now.Add(31 * 24 * time.Hour), ""},
		{"90 days, 29 left", now.Add(-61 * 24 * time.Hour), now.Add(29 * 24 * time.Hour), ReasonRenew},
		{"6 days, 3 left", now.Add(-3 * 24 * time.Hour), now.Add(3 * 24 * time.Hour), ""},
		{"6 days, 1 left", now.Add(-5 * 24 * time.Hour), now.Add(24 * time.Hour), ReasonRenew},
		{"expired", now.Add(-91 * 24 * time.Hour), now.Add(-time.Hour), ReasonExpired},
	}
	for _, tc := range cases {
		data := testCertPEM(t, []string{"a.test"}, tc.from, tc.to)
		c, err := tls.X509KeyPair(data, data)
		if err != nil {
			t.Fatal(err)
		}
		m := NewCertManager(&memStore{m: map[string][]byte{}}, nil)
		m.now = func() time.Time { return now }
		m.want["a.test"], m.loaded["a.test"], m.certs["a.test"] = true, true, &c
		m.mu.Lock()
		got := m.dueReasonLocked("a.test", now)
		m.mu.Unlock()
		if got != tc.wantRenew {
			t.Errorf("%s: reason %q, want %q", tc.name, got, tc.wantRenew)
		}
	}
	// A certificate that does not cover the name is replaced.
	data := testCertPEM(t, []string{"other.test"}, now.Add(-time.Hour), now.Add(80*24*time.Hour))
	c, _ := tls.X509KeyPair(data, data)
	m := NewCertManager(&memStore{m: map[string][]byte{}}, nil)
	m.want["a.test"], m.loaded["a.test"], m.certs["a.test"] = true, true, &c
	if got := m.dueReasonLocked("a.test", now); got != ReasonNames {
		t.Errorf("other names: %q", got)
	}
	// Not yet loaded: never due.
	m.loaded["a.test"] = false
	if got := m.dueReasonLocked("a.test", now); got != "" {
		t.Errorf("not loaded: %q", got)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 44, 10, 0, time.UTC)
	h := http.Header{}
	h.Set("Retry-After", "120")
	cases := []struct {
		err   error
		want  time.Time
		limit bool
	}{
		{&acme.Error{StatusCode: 429, Header: h}, now.Add(2 * time.Minute), true},
		{&acme.Error{StatusCode: 429, Detail: "too many certificates (5) already issued ..., retry after 2026-12-19 05:25:00 UTC: see https://letsencrypt.org"},
			time.Date(2026, 12, 19, 5, 25, 0, 0, time.UTC), true},
		{&acme.Error{StatusCode: 400, ProblemType: "urn:ietf:params:acme:error:rateLimited"}, now.Add(RateLimitWait), true},
		{&acme.Error{StatusCode: 400, ProblemType: "urn:ietf:params:acme:error:malformed"}, time.Time{}, false},
		{errors.New("timeout"), time.Time{}, false},
	}
	for i, tc := range cases {
		got, limited := RetryAfter(tc.err, now)
		if limited != tc.limit || !got.Equal(tc.want) {
			t.Errorf("%d: %v %v, want %v %v", i, got, limited, tc.want, tc.limit)
		}
	}
	// The ACME client does not hammer the CA after a 429.
	if d := acmeBackoff(1, nil, &http.Response{StatusCode: 429}); d != 0 {
		t.Errorf("backoff after 429: %v", d)
	}
	if d := acmeBackoff(1, nil, &http.Response{StatusCode: 503}); d <= 0 {
		t.Errorf("backoff after 503: %v", d)
	}
}

// A name the server's own HTTPS obtains is never ordered by Edge.
func TestExternalNamesHaveOneOwner(t *testing.T) {
	clk := &clock{t: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	ca := newCA(t, clk)
	m, stop := startManager(t, &memStore{m: map[string][]byte{}}, ca, clk)
	defer stop()
	ctx := context.Background()
	m.SetExternal(ctx, []string{"manage.con10er.test"})
	m.SetHosts(ctx, []string{"manage.con10er.test", "shop.test"})
	settle(m)
	if ca.count("manage.con10er.test") != 0 || ca.count("shop.test") != 1 || !m.External("MANAGE.con10er.test") {
		t.Fatalf("orders %v", ca.calls)
	}
}

// Saving a route unchanged (the route dialog), re-applying the stack's
// domain or changing the ACME e-mail address hands the same names to the
// manager again: no new order while the certificates are valid.
func TestSaveUnchangedRouteNoNewOrder(t *testing.T) {
	clk := &clock{t: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	st := &slowStore{memStore: memStore{m: map[string][]byte{}}, delay: 2 * time.Millisecond}
	ca := newCA(t, clk)
	names := []string{"con10er.test", "www.con10er.test", "con10er.example", "www.con10er.example"}
	m, stop := startManager(t, st, ca, clk, names...)
	defer stop()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(m.Counters()) == len(names) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	settle(m)
	ctx := context.Background()
	for i := range 10 {
		email := ""
		if i%3 == 2 {
			email = "neu@con10er.test" // Edge settings saved with another address
		}
		m.Configure(ctx, ACMEConfig{DirectoryURL: testDir, Email: email})
		m.SetWildcards(ctx, nil)
		m.SetHosts(ctx, names)
		m.Kick()
	}
	settle(m)
	for _, n := range names {
		if c := ca.count(n); c != 1 {
			t.Errorf("%s: %d orders, want 1", n, c)
		}
		if m.Get(n) == nil {
			t.Errorf("%s: no certificate served", n)
		}
	}
}
