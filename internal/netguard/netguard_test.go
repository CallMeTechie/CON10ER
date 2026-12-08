package netguard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeResolver maps host names to addresses without touching DNS.
type fakeResolver map[string][]string

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	ips, ok := f[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, s := range ips {
		out = append(out, netip.MustParseAddr(s))
	}
	return out, nil
}

func TestClassify(t *testing.T) {
	tests := []struct {
		addr         string
		allowPrivate bool
		blocked      bool
		reason       string
	}{
		{"8.8.8.8", false, false, ""},
		{"1.1.1.1", false, false, ""},
		{"2606:4700:4700::1111", false, false, ""},
		{"127.0.0.1", false, true, "loopback"},
		{"127.0.0.1", true, false, "loopback"},
		{"127.255.0.9", false, true, "loopback"},
		{"::1", false, true, "loopback"},
		{"10.1.2.3", false, true, "private"},
		{"172.16.0.1", false, true, "private"},
		{"172.31.255.255", false, true, "private"},
		{"172.32.0.1", false, false, ""},
		{"192.168.1.1", false, true, "private"},
		{"192.168.1.1", true, false, "private"},
		{"100.64.0.1", false, true, "shared (CGNAT)"},
		{"100.127.255.254", true, false, "shared (CGNAT)"},
		{"169.254.1.1", false, true, "link-local"},
		{"169.254.169.254", false, true, "metadata"},
		{"169.254.169.254", true, true, "metadata"},
		{"fd00:ec2::254", true, true, "metadata"},
		{"100.100.100.200", true, true, "metadata"},
		{"0.0.0.0", true, true, "unspecified"},
		{"::", true, true, "unspecified"},
		{"224.0.0.1", true, true, "multicast"},
		{"ff02::1", true, true, "multicast"},
		{"255.255.255.255", true, true, "reserved"},
		{"240.0.0.1", true, true, "reserved"},
		{"fc00::1", false, true, "private"},
		{"fd12:3456::1", true, false, "private"},
		{"fe80::1", false, true, "link-local"},
		{"fe80::1%eth0", false, true, "link-local"},
		{"192.0.2.10", true, true, "documentation"},
		{"2001:db8::1", true, true, "documentation"},
		{"2001::1", true, true, "reserved"},
		// IPv4-mapped and embedding IPv6 forms are judged by the IPv4 part.
		{"::ffff:127.0.0.1", false, true, "loopback"},
		{"::ffff:169.254.169.254", true, true, "metadata"},
		{"::ffff:8.8.8.8", false, false, ""},
		{"64:ff9b::a00:1", false, true, "private"},    // NAT64 10.0.0.1
		{"64:ff9b::808:808", false, false, ""},        // NAT64 8.8.8.8
		{"2002:7f00:1::1", false, true, "loopback"},   // 6to4 127.0.0.1
		{"2002:a9fe:a9fe::1", true, true, "metadata"}, // 6to4 169.254.169.254
		{"::127.0.0.1", true, true, "reserved"},       // IPv4-compatible
		{"198.18.0.1", false, true, "benchmarking"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s/%v", tt.addr, tt.allowPrivate), func(t *testing.T) {
			blocked, reason := Classify(netip.MustParseAddr(tt.addr), tt.allowPrivate)
			if blocked != tt.blocked || reason != tt.reason {
				t.Fatalf("Classify(%s, %v) = %v, %q; want %v, %q", tt.addr, tt.allowPrivate, blocked, reason, tt.blocked, tt.reason)
			}
		})
	}
}

func TestCheckAddrAllowHosts(t *testing.T) {
	p := Policy{AllowHosts: []string{"NAS.lan.", "*.internal.example", "10.9.9.9", "192.168.50.0/24", " ::1 "}}
	tests := []struct {
		host string
		addr string
		ok   bool
	}{
		{"nas.lan", "192.168.1.5", true},
		{"other.lan", "192.168.1.5", false},
		{"a.internal.example", "10.0.0.1", true},
		{"internal.example", "10.0.0.1", false},
		{"x", "10.9.9.9", true},
		{"x", "10.9.9.10", false},
		{"x", "192.168.50.77", true},
		{"x", "::ffff:192.168.50.77", true},
		{"x", "192.168.51.1", false},
		{"x", "::1", true},
		{"metadata", "169.254.169.254", false},
		{"public", "8.8.4.4", true},
	}
	for _, tt := range tests {
		err := p.CheckAddr(tt.host, netip.MustParseAddr(tt.addr))
		if (err == nil) != tt.ok {
			t.Errorf("CheckAddr(%s, %s) = %v, want ok=%v", tt.host, tt.addr, err, tt.ok)
		}
		if err != nil && !errors.Is(err, ErrBlocked) {
			t.Errorf("error %v does not match ErrBlocked", err)
		}
	}
}

// recordingDial records the dialed address instead of connecting.
type recordingDial struct {
	mu   sync.Mutex
	got  []string
	fail map[string]bool
}

func (r *recordingDial) dial(_ context.Context, _, address string) (net.Conn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, address)
	if r.fail[address] {
		return nil, errors.New("connection refused")
	}
	c1, c2 := net.Pipe()
	_ = c2.Close()
	return c1, nil
}

func TestDialContext(t *testing.T) {
	res := fakeResolver{
		"public.test": {"93.184.216.34"},
		"rebind.test": {"127.0.0.1"},
		"mixed.test":  {"10.0.0.1", "93.184.216.34"},
		"meta.test":   {"169.254.169.254"},
		"v6.test":     {"2606:4700::6810:84e5"},
		"twopub.test": {"93.184.216.1", "93.184.216.2"},
		"localhost":   {"127.0.0.1", "::1"},
		"nas.home":    {"192.168.1.10"},
	}
	tests := []struct {
		name     string
		policy   Policy
		addr     string
		fail     []string
		wantErr  error
		wantDial []string
	}{
		{name: "public name dials resolved IP", addr: "public.test:443", wantDial: []string{"93.184.216.34:443"}},
		{name: "public IP literal", addr: "8.8.8.8:53", wantDial: []string{"8.8.8.8:53"}},
		{name: "IPv6 public", addr: "v6.test:443", wantDial: []string{"[2606:4700::6810:84e5]:443"}},
		{name: "name resolving to loopback", addr: "rebind.test:80", wantErr: ErrBlocked},
		{name: "localhost", addr: "localhost:80", wantErr: ErrBlocked},
		{name: "loopback literal", addr: "127.0.0.1:80", wantErr: ErrBlocked},
		{name: "mapped loopback literal", addr: "[::ffff:127.0.0.1]:80", wantErr: ErrBlocked},
		{name: "metadata literal", addr: "169.254.169.254:80", wantErr: ErrBlocked},
		{name: "metadata with AllowPrivate", policy: Policy{AllowPrivate: true}, addr: "meta.test:80", wantErr: ErrBlocked},
		{name: "metadata explicitly allowed", policy: Policy{AllowHosts: []string{"169.254.169.254"}}, addr: "meta.test:80", wantDial: []string{"169.254.169.254:80"}},
		{name: "mixed answer only dials public", addr: "mixed.test:443", wantDial: []string{"93.184.216.34:443"}},
		{name: "private allowed", policy: Policy{AllowPrivate: true}, addr: "nas.home:5000", wantDial: []string{"192.168.1.10:5000"}},
		{name: "private host allowed by name", policy: Policy{AllowHosts: []string{"nas.home"}}, addr: "nas.home:5000", wantDial: []string{"192.168.1.10:5000"}},
		{name: "private host not listed", policy: Policy{AllowHosts: []string{"other.home"}}, addr: "nas.home:5000", wantErr: ErrBlocked},
		{name: "fallback to second address", addr: "twopub.test:443", fail: []string{"93.184.216.1:443"}, wantDial: []string{"93.184.216.1:443", "93.184.216.2:443"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &recordingDial{fail: map[string]bool{}}
			for _, f := range tt.fail {
				rec.fail[f] = true
			}
			d := &Dialer{Policy: tt.policy, Resolver: res, dial: rec.dial}
			conn, err := d.DialContext(context.Background(), "tcp", tt.addr)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				if len(rec.got) != 0 {
					t.Fatalf("dialed %v although blocked", rec.got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			_ = conn.Close()
			if strings.Join(rec.got, ",") != strings.Join(tt.wantDial, ",") {
				t.Fatalf("dialed %v, want %v", rec.got, tt.wantDial)
			}
		})
	}
}

func TestDialContextErrors(t *testing.T) {
	d := &Dialer{Resolver: fakeResolver{}}
	if _, err := d.DialContext(context.Background(), "udp", "8.8.8.8:53"); err == nil {
		t.Fatal("udp should be refused")
	}
	if _, err := d.DialContext(context.Background(), "tcp", "nohost"); err == nil {
		t.Fatal("missing port should fail")
	}
	var dnsErr *net.DNSError
	if _, err := d.DialContext(context.Background(), "tcp", "unknown.test:80"); !errors.As(err, &dnsErr) {
		t.Fatalf("want DNS error, got %v", err)
	}
}

func TestHTTPClientBlocksLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	c := HTTPClient(Policy{}, 5*time.Second)
	resp, err := c.Get(srv.URL)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("request to loopback should be blocked")
	}
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("err = %v, want ErrBlocked", err)
	}

	c = HTTPClient(Policy{AllowPrivate: true}, 5*time.Second)
	resp, err = c.Get(srv.URL)
	if err != nil {
		t.Fatalf("allowed request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "ok" {
		t.Fatalf("body = %q", body)
	}
}

func TestHTTPClientNameAllowedThroughResolver(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Host)
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))

	res := fakeResolver{"hooks.lan": {"127.0.0.1"}, "evil.test": {"127.0.0.1"}}
	d := &Dialer{Policy: Policy{AllowHosts: []string{"hooks.lan"}}, Resolver: res}
	c := d.Client(5 * time.Second)

	resp, err := c.Get("http://hooks.lan:" + port + "/x")
	if err != nil {
		t.Fatalf("allowed host failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "hooks.lan:"+port {
		t.Fatalf("Host header = %q", body)
	}

	resp, err = c.Get("http://evil.test:" + port + "/x")
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("evil.test should be blocked")
	}
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPClientRedirects(t *testing.T) {
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loop":
			http.Redirect(w, r, srvURL+"/loop", http.StatusFound)
		case "/meta":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		case "/file":
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		case "/hop":
			http.Redirect(w, r, srvURL+"/done", http.StatusFound)
		default:
			_, _ = io.WriteString(w, "done")
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	c := HTTPClient(Policy{AllowPrivate: true}, 5*time.Second)
	tests := []struct {
		path    string
		wantErr string
		blocked bool
	}{
		{"/hop", "", false},
		{"/loop", "redirects", false},
		{"/meta", "", true},
		{"/file", "scheme", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			resp, err := c.Get(srv.URL + tt.path)
			if resp != nil {
				_ = resp.Body.Close()
			}
			switch {
			case tt.blocked:
				if !errors.Is(err, ErrBlocked) {
					t.Fatalf("err = %v, want ErrBlocked", err)
				}
			case tt.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
			default:
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			}
		})
	}
}

func TestHTTPClientIgnoresProxyEnv(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	c := HTTPClient(Policy{}, time.Second)
	tr, ok := c.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatal("transport must not use a proxy")
	}
}

func TestValidateURL(t *testing.T) {
	tests := []struct {
		raw     string
		schemes []string
		ok      bool
	}{
		{"https://hooks.example.com/abc", nil, true},
		{"http://10.0.0.1:8080/x?y=1", nil, true},
		{"HTTPS://example.com", nil, true},
		{"https://[2001:db8::1]:443/", nil, true},
		{"ftp://example.com", nil, false},
		{"file:///etc/passwd", nil, false},
		{"javascript:alert(1)", nil, false},
		{"https://", nil, false},
		{"https:///path", nil, false},
		{"/relative", nil, false},
		{"", nil, false},
		{" https://example.com", nil, false},
		{"https://exa mple.com", nil, false},
		{"https://example.com/\n", nil, false},
		{"https://example.com:0/", nil, false},
		{"https://example.com:70000/", nil, false},
		{"https://example.com:abc/", nil, false},
		{"smtp://mail.example.com:25", []string{"smtp", "smtps"}, true},
		{"https://example.com", []string{"smtp"}, false},
	}
	for _, tt := range tests {
		_, err := ValidateURL(tt.raw, tt.schemes...)
		if (err == nil) != tt.ok {
			t.Errorf("ValidateURL(%q, %v) = %v, want ok=%v", tt.raw, tt.schemes, err, tt.ok)
		}
	}
}

func TestBlockedErrorMessage(t *testing.T) {
	e := &BlockedError{Host: "x.test", Addr: netip.MustParseAddr("10.0.0.1"), Reason: "private"}
	if !strings.Contains(e.Error(), "x.test resolves to private address 10.0.0.1") {
		t.Fatal(e.Error())
	}
	e = &BlockedError{Host: "10.0.0.1", Addr: netip.MustParseAddr("10.0.0.1"), Reason: "private"}
	if !strings.Contains(e.Error(), "10.0.0.1 is a private address") {
		t.Fatal(e.Error())
	}
}
