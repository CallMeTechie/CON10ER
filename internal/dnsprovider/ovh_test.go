package dnsprovider

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/dnsprovider/ovhfake"
)

func TestOVHSign(t *testing.T) {
	// Keys and scheme of the OVH guide "First steps with the API"; the
	// expected value comes from sha1sum.
	got := ovhSign("EXEgWIz07P0HYwtQDs7cNIqCiQaWSuHF", "MtSwSrPpNjqfVSmJhLbPyr2i45lSwPU1", "GET",
		"https://eu.api.ovh.com/1.0/domains/", "", 1366560945)
	if got != "$1$d3705e8afb27a0d2970a322b96550abfc67bb798" {
		t.Fatal(got)
	}
}

func ovhClient(t *testing.T, a *ovhfake.API, token string) Provider {
	t.Helper()
	p, err := New(OVH, token, "example.de", Options{BaseURL: a.URL()})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOVH(t *testing.T) {
	ctx := context.Background()
	a := ovhfake.New("example.de")
	defer a.Close()
	p := ovhClient(t, a, a.Token())
	info, err := p.Verify(ctx)
	if err != nil || info != "Zugriff auf Zone example.de, gültig bis 24.12.2027" {
		t.Fatalf("verify: %q %v", info, err)
	}
	a.HideCredential = true // the description of the key is optional
	if info, err := p.Verify(ctx); err != nil || info != "Zugriff auf Zone example.de" {
		t.Fatalf("verify: %q %v", info, err)
	}

	// Wildcard records; the apex is asked with an empty filter that
	// returns everything and must not be mixed up.
	a.Seed("example.de", "", "A", "198.51.100.1")
	a.Seed("example.de", "mail", "A", "198.51.100.2")
	if err := p.Set(ctx, "*", "A", []string{"203.0.113.10"}, 300); err != nil {
		t.Fatal(err)
	}
	if err := p.Set(ctx, "*", "AAAA", []string{"2001:db8::10"}, 300); err != nil {
		t.Fatal(err)
	}
	if err := p.Set(ctx, "@", "A", []string{"203.0.113.10"}, 300); err != nil {
		t.Fatal(err)
	}
	if err := p.Set(ctx, "*", "A", []string{"203.0.113.11"}, 300); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ sub, typ, want string }{{"*", "A", "203.0.113.11"}, {"*", "AAAA", "2001:db8::10"}, {"", "A", "203.0.113.10"},
		{"mail", "A", "198.51.100.2"}} {
		if got := a.Published("example.de", c.sub, c.typ); !slices.Equal(got, []string{c.want}) {
			t.Errorf("%s %s: %v", c.sub, c.typ, got)
		}
	}
	if err := p.Set(ctx, "www", "CNAME", []string{"example.net"}, 300); err != nil {
		t.Fatal(err)
	}
	if got := a.Published("example.de", "www", "CNAME"); !slices.Equal(got, []string{"example.net."}) {
		t.Errorf("host names are absolute: %v", got)
	}
	if vals, _ := p.Get(ctx, "www", "CNAME"); !slices.Equal(vals, []string{"example.net"}) {
		t.Errorf("get cname: %v", vals)
	}
	testChallenges(t, p)
	if got := a.Published("example.de", "_acme-challenge.shop", "TXT"); !slices.Equal(got, []string{"a-foreign"}) {
		t.Errorf("published after cleanup: %v", got)
	}
	for _, c := range a.Log() {
		if !strings.Contains(c, "/domain/zone/example.de/") {
			t.Errorf("call outside the zone: %s", c)
		}
	}
}

// Changes that were stored but not published are published by the next try.
func TestOVHRefresh(t *testing.T) {
	old := ovhRefreshPause
	ovhRefreshPause = time.Millisecond
	defer func() { ovhRefreshPause = old }()
	ctx := context.Background()
	a := ovhfake.New("example.de")
	defer a.Close()
	p := ovhClient(t, a, a.Token())
	a.FailRefresh = 2
	if err := p.Set(ctx, "*", "A", []string{"203.0.113.10"}, 300); err != nil {
		t.Fatal(err)
	}
	a.FailRefresh = 3
	if err := p.Add(ctx, "_acme-challenge", "TXT", "v", 60); err == nil || !strings.Contains(err.Error(), "nicht veröffentlicht") {
		t.Fatalf("failed refresh: %v", err)
	}
	if err := p.Add(ctx, "_acme-challenge", "TXT", "v", 60); err != nil {
		t.Fatal(err)
	}
	if got := a.Published("example.de", "_acme-challenge", "TXT"); !slices.Equal(got, []string{"v"}) {
		t.Fatalf("published: %v", got)
	}
}

func TestOVHRefusals(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name   string
		edit   func(a *ovhfake.API)
		token  func(a *ovhfake.API) string
		reason Reason
		text   string
	}{
		{"application key", nil, func(a *ovhfake.API) string { return strings.Replace(a.Token(), a.AppKey, "wrongkey00000000", 1) }, ReasonAccess, "Application Key"},
		{"application secret", nil, func(a *ovhfake.API) string { return strings.Replace(a.Token(), a.AppSecret, "wrongsecret", 1) }, ReasonAccess, "Application Secret"},
		{"consumer key", nil, func(a *ovhfake.API) string { return strings.Replace(a.Token(), a.ConsumerKey, "wrongconsumer", 1) }, ReasonAccess, "Consumer Key"},
		{"expired", func(a *ovhfake.API) { a.Status = "expired" }, nil, ReasonAccess, "abgelaufen"},
		{"zone not in the account", func(a *ovhfake.API) { a.Zones = []string{"other.de"} }, nil, ReasonZone, "example.de"},
		{"key for another zone", func(a *ovhfake.API) { a.Rules = ovhfake.ZoneRules("other.de") }, nil, ReasonRight, "GET /domain/zone/example.de/record,"},
		{"right missing", func(a *ovhfake.API) { a.Rules = a.Rules[:4] }, nil, ReasonRight, "POST /domain/zone/example.de/refresh"},
		{"no right, no description", func(a *ovhfake.API) { a.Rules, a.HideCredential = nil, true }, nil, ReasonRight, "fehlt ein Recht"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := ovhfake.New("example.de")
			defer a.Close()
			if c.edit != nil {
				c.edit(a)
			}
			token := a.Token()
			if c.token != nil {
				token = c.token(a)
			}
			_, err := ovhClient(t, a, token).Verify(ctx)
			if err == nil || ReasonOf(err) != c.reason || !strings.Contains(err.Error(), c.text) {
				t.Fatalf("reason %q: %v", ReasonOf(err), err)
			}
			for _, secret := range strings.Split(token, ":")[1:] {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("a key in the message: %v", err)
				}
			}
		})
	}
	// Writing without the right says so although reading works.
	a := ovhfake.New("example.de")
	defer a.Close()
	a.Rules = a.Rules[:2]
	if err := ovhClient(t, a, a.Token()).Add(ctx, "x", "TXT", "v", 60); ReasonOf(err) != ReasonRight {
		t.Fatalf("write: %v", err)
	}
	for _, bad := range []string{"eu:a:b", "xx:aaaa:bbbb:cccc", "eu:aaaa::cccc", "eu:aaaa:bb bb:cccc"} {
		if _, err := New(OVH, bad, "example.de", Options{}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestReasons(t *testing.T) {
	for status, want := range map[int]Reason{401: ReasonAccess, 403: ReasonRight, 404: "", 500: ""} {
		if got := ReasonOf(&APIError{Status: status}); got != want {
			t.Errorf("%d: %q", status, got)
		}
	}
}
