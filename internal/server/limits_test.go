package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/extscan"
	"github.com/callmetechie/con10er/internal/pki"
	"github.com/callmetechie/con10er/internal/store"
)

func testHub(t *testing.T) (*Hub, *store.DB) {
	t.Helper()
	ctx, log := context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(ctx, config.DriverSQLite, filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	ca, err := pki.LoadOrCreateCA(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg := docker.NewRegistry()
	t.Cleanup(reg.Close)
	return NewHub(db, ca, reg, log), db
}

// Somebody who guesses tokens blocks only the own address.
func TestEnrollFailuresPerAddress(t *testing.T) {
	hub, _ := testHub(t)
	try := func(addr string) int {
		r := httptest.NewRequest("POST", "/agent/v1/enroll", bytes.NewReader([]byte(`{"token":"c10e_invalid","csr":"x"}`)))
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		hub.HandleEnroll(w, r)
		return w.Code
	}
	for range enrollFailureBurst + 5 {
		try("198.51.100.7:4000")
		try("[2001:db8::1]:4000")
	}
	for addr, want := range map[string]int{
		"198.51.100.7:4001":    http.StatusTooManyRequests,
		"[2001:db8::2]:4000":   http.StatusTooManyRequests, // same /64
		"198.51.100.8:4000":    http.StatusUnauthorized,
		"[2001:db8:1::1]:4000": http.StatusUnauthorized,
	} {
		if code := try(addr); code != want {
			t.Errorf("%s: %d, want %d", addr, code, want)
		}
	}
}

// A host cannot fill the audit log with renewals of its certificate.
func TestCertificateRenewalsAreBounded(t *testing.T) {
	hub, db := testHub(t)
	ctx := context.Background()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "x"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(agent.RenewRequest{CSR: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))})
	renew := func(id string) int {
		w := httptest.NewRecorder()
		hub.renewHandler(ctx, store.Environment{ID: id, Name: id})(w, httptest.NewRequest("POST", agent.RenewPath, bytes.NewReader(body)))
		return w.Code
	}
	for _, id := range []string{"e1", "e2"} {
		if err := db.CreateEnvironment(ctx, store.Environment{ID: id, Name: id, Kind: store.EnvironmentAgent, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 20 {
		want := http.StatusOK
		if i >= renewBurst {
			want = http.StatusTooManyRequests
		}
		if code := renew("e1"); code != want {
			t.Fatalf("renewal %d: %d, want %d", i, code, want)
		}
	}
	if code := renew("e2"); code != http.StatusOK {
		t.Errorf("another host: %d", code)
	}
}

// Second name servers of a tenant are on the internet; only the operator
// has some in the network of the server.
func TestSecondaryNameServersOfTenants(t *testing.T) {
	f := newTenantFixture(t)
	ctx := context.Background()
	in := func(name, ip string) api.DnsZoneInput {
		return api.DnsZoneInput{Name: name, Mode: "authoritative", TargetIpv4: ptr("198.51.100.1"), SecondaryName: ptr("ns2." + name), SecondaryIps: &[]string{ip}}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "169.254.169.254", "192.168.1.1", "::1", "fd00::1"} {
		if code := f.adminA.do("POST", "/dns/zones", in("a.example.org", ip), nil); code != 400 {
			t.Errorf("tenant with %s: %d", ip, code)
		}
	}
	var z api.DnsZone
	if code := f.adminA.do("POST", "/dns/zones", in("a.example.org", "9.9.9.9"), &z); code != 201 {
		t.Fatalf("tenant with a public address: %d", code)
	}
	if code := f.adminA.do("PATCH", "/dns/zones/"+z.Id, api.DnsZonePatch{SecondaryIps: &[]string{"10.0.0.5"}}, nil); code != 400 {
		t.Errorf("change to a private address: %d", code)
	}
	var own api.DnsZone
	if code := f.admin.do("POST", "/dns/zones", in("home.example.org", "192.168.1.53"), &own); code != 201 {
		t.Fatalf("operator with a private address: %d", code)
	}

	// Addresses stored before are not contacted either.
	notify := func(id string, ips ...string) []string {
		zone, err := f.e.db.GetDNSZone(store.Unscoped(ctx), id)
		if err != nil {
			t.Fatal(err)
		}
		if len(ips) > 0 {
			zone.SecondaryIPs = ips
		}
		out, _ := f.e.h.zoneData(store.Unscoped(ctx), zone, nil, nil)
		return out.Notify
	}
	if got := notify(z.Id, "10.0.0.5", "127.0.0.1", "9.9.9.9"); !slices.Equal(got, []string{"9.9.9.9"}) {
		t.Errorf("tenant notifies %v", got)
	}
	if got := notify(own.Id); !slices.Equal(got, []string{"192.168.1.53"}) {
		t.Errorf("operator notifies %v", got)
	}
}

// Checks from this server do not reach into its network for a tenant.
func TestLocalExternalScanIsGuarded(t *testing.T) {
	e := newEnv(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	port := netip.MustParseAddrPort(ln.Addr().String()).Port()
	for tenant, open := range map[string]bool{store.DefaultTenantID: true, "tenant-a": false} {
		r, err := e.h.externalRunner(context.Background(), tenant, extscan.ModeLocal)
		if err != nil {
			t.Fatal(err)
		}
		c, err := r.(extscan.Local).Checker.Dial(context.Background(), "tcp", net.JoinHostPort("localhost", strconv.Itoa(int(port))))
		if err == nil {
			_ = c.Close()
		}
		if (err == nil) != open {
			t.Errorf("%s reaches the network of the server: %v, want %v (%v)", tenant, err == nil, open, err)
		}
	}
}

// "Already taken" tells that another tenant has a name: not often.
func TestTakenNamesAreNotEnumerable(t *testing.T) {
	f := newTenantFixture(t)
	create := func(c *cl, name string) int {
		return c.do("POST", "/users", api.CreateUserRequest{Username: ptr(name), Password: ptr("user password 12"), Role: auth.RoleViewer}, nil)
	}
	for i := range takenBurst {
		if code := create(f.adminA, "tobias"); code != 409 {
			t.Fatalf("try %d: %d", i, code)
		}
	}
	if code := create(f.adminA, "tobias"); code != 429 {
		t.Errorf("taken name: %d", code)
	}
	if code := create(f.adminA, "free-name"); code != 429 {
		t.Errorf("a free name must get the same answer: %d", code)
	}
	if code := f.adminA.do("GET", "/users", nil, nil); code != 200 {
		t.Errorf("reading: %d", code)
	}
	if code := create(f.adminB, "free-name"); code != 201 {
		t.Errorf("another tenant: %d", code)
	}
	for range takenBurst + 2 {
		if code := create(f.admin, "tobias"); code != 409 {
			t.Fatalf("operator: %d", code)
		}
	}
}
