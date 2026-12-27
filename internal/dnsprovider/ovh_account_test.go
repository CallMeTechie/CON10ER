package dnsprovider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/dnsprovider/ovhfake"
)

func TestOVHServiceAccount(t *testing.T) {
	ctx := context.Background()
	a := ovhfake.New("example.de")
	defer a.Close()
	a.Zones = []string{"example.de", "Another.example"}
	p := ovhClient(t, a, a.AccountToken())
	info, err := p.Verify(ctx)
	if err != nil || info != "Zugriff auf Zone example.de, alle Rechte vorhanden" {
		t.Fatalf("verify: %q %v", info, err)
	}
	for _, c := range a.Log() {
		if !strings.HasPrefix(c, "GET ") {
			t.Errorf("checking writes: %s", c)
		}
	}
	// Without an answer of IAM only the first record proves the right.
	a.HideIAM = true
	if info, err := p.Verify(ctx); err != nil || !strings.Contains(info, "zeigt erst der erste Eintrag") {
		t.Fatalf("verify without IAM: %q %v", info, err)
	}
	zones, err := p.(ZoneLister).Zones(ctx)
	if err != nil || !slices.Equal(zones, []string{"another.example", "example.de"}) {
		t.Fatalf("zones: %v %v", zones, err)
	}
	if err := p.Set(ctx, "app", "A", []string{"203.0.113.10"}, 300); err != nil {
		t.Fatal(err)
	}
	if got := a.Published("example.de", "app", "A"); !slices.Equal(got, []string{"203.0.113.10"}) {
		t.Fatalf("published: %v", got)
	}
	testChallenges(t, p)
	if err := p.Delete(ctx, "app", "A"); err != nil || len(a.Published("example.de", "app", "A")) != 0 {
		t.Fatalf("delete: %v", err)
	}
	if n := a.Logins(); n != 1 {
		t.Errorf("%d access tokens for one account", n)
	}
}

func TestOVHAccountTokenCache(t *testing.T) {
	ctx := context.Background()
	a := ovhfake.New("example.de")
	defer a.Close()
	list := func() {
		t.Helper()
		// A new client each time, as for every request of the server.
		if _, err := ovhClient(t, a, a.AccountToken()).(ZoneLister).Zones(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { _, _ = ovhClient(t, a, a.AccountToken()).Get(ctx, "x", "A") })
	}
	wg.Wait()
	list()
	if n := a.Logins(); n != 1 {
		t.Fatalf("%d logins, want one shared token", n)
	}
	// Refused before its time: one new token and the request goes through.
	a.Revoke()
	list()
	if n := a.Logins(); n != 2 {
		t.Fatalf("%d logins after a 401", n)
	}
	// Renewed shortly before the end.
	acc := ovhClient(t, a, a.AccountToken()).(*ovh).account
	if left := time.Until(acc.token.until); left > 3540*time.Second || left < 3500*time.Second {
		t.Errorf("token used for %s", left)
	}
	acc.token.until = time.Now().Add(-time.Second)
	list()
	if n := a.Logins(); n != 3 {
		t.Fatalf("%d logins after the token expired", n)
	}
	// Another secret never gets the token of this one.
	if _, err := ovhClient(t, a, "eu:"+a.ClientID+":wrongsecret").(ZoneLister).Zones(ctx); ReasonOf(err) != ReasonAccess {
		t.Fatalf("wrong secret: %v", err)
	}
	for k := range ovhAccesses.m {
		if strings.Contains(string(k[:]), a.ClientSecret) {
			t.Fatal("the secret is a key of the cache")
		}
	}
}

// An API that never accepts the token ends after one more try; the secret
// does not follow a redirect.
func TestOVHAccountRefusedToken(t *testing.T) {
	var logins, calls, stolen int
	thief := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { stolen++ }))
	defer thief.Close()
	redirect := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if redirect {
			http.Redirect(w, r, thief.URL, http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path == "/auth/oauth2/token" {
			logins++
			_, _ = w.Write([]byte(`{"access_token":"secrettoken","token_type":"Bearer","expires_in":3599}`))
			return
		}
		calls++
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"message":"bad secrettoken"}`))
	}))
	defer srv.Close()
	p, err := New(OVH, "eu:EU.0123456789abcdef:somesecret", "example.de", Options{BaseURL: srv.URL + "/1.0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Verify(context.Background()); ReasonOf(err) != ReasonAccess || strings.Contains(err.Error(), "secrettoken") || logins != 2 || calls != 2 {
		t.Fatalf("%v, %d logins, %d calls", err, logins, calls)
	}
	redirect = true
	p.(*ovh).account.token.until = time.Time{}
	if _, err = p.Verify(context.Background()); err == nil || stolen != 0 {
		t.Fatalf("redirect: %v, followed %d times", err, stolen)
	}
}

func TestOVHAccountRefusals(t *testing.T) {
	ctx := context.Background()
	without := func(actions ...string) func(a *ovhfake.API) {
		return func(a *ovhfake.API) {
			a.Actions = slices.DeleteFunc(a.Actions, func(x string) bool { return slices.Contains(actions, x) })
		}
	}
	for _, c := range []struct {
		name   string
		edit   func(a *ovhfake.API)
		token  func(a *ovhfake.API) string
		reason Reason
		text   string
	}{
		{"client id", nil, func(a *ovhfake.API) string { return "eu:EU.ffffffffffffffff:" + a.ClientSecret }, ReasonAccess, "Client-ID oder Client-Secret ist falsch"},
		{"client secret", nil, func(a *ovhfake.API) string { return "eu:" + a.ClientID + ":wrongsecret" }, ReasonAccess, "anderen Region"},
		{"zone not in the account", func(a *ovhfake.API) { a.Zones = []string{"other.de"} }, nil, ReasonZone, "example.de"},
		{"no policy", func(a *ovhfake.API) { a.Actions = nil }, nil, ReasonRight, "dnsZone:apiovh:get"},
		{"write missing", without("dnsZone:apiovh:record/create", "dnsZone:apiovh:refresh"), nil, ReasonRight,
			"fehlen die Rechte dnsZone:apiovh:record/create, dnsZone:apiovh:refresh für die Zone example.de"},
		{"read missing", func(a *ovhfake.API) { a.HideIAM = true; without("dnsZone:apiovh:record/get")(a) }, nil, ReasonRight,
			"fehlt das Recht dnsZone:apiovh:record/get für die Zone example.de"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := ovhfake.New("example.de")
			defer a.Close()
			if c.edit != nil {
				c.edit(a)
			}
			token := a.AccountToken()
			if c.token != nil {
				token = c.token(a)
			}
			_, err := ovhClient(t, a, token).Verify(ctx)
			if err == nil || ReasonOf(err) != c.reason || !strings.Contains(err.Error(), c.text) {
				t.Fatalf("reason %q: %v", ReasonOf(err), err)
			}
			for _, secret := range strings.Split(token, ":")[1:] {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("a secret in the message: %v", err)
				}
			}
		})
	}
	// Writing names the action that is missing.
	for action, call := range map[string]func(p Provider) error{
		"dnsZone:apiovh:record/create": func(p Provider) error { return p.Add(ctx, "x", "TXT", "v", 60) },
		"dnsZone:apiovh:refresh":       func(p Provider) error { return p.Add(ctx, "x", "TXT", "v", 60) },
		"dnsZone:apiovh:record/delete": func(p Provider) error { return p.Remove(ctx, "old", "TXT", "v") },
	} {
		a := ovhfake.New("example.de")
		without(action)(a)
		a.Seed("example.de", "old", "TXT", `"v"`)
		if err := call(ovhClient(t, a, a.AccountToken())); ReasonOf(err) != ReasonRight || !strings.Contains(err.Error(), action+" für die Zone example.de") {
			t.Errorf("%s: %v", action, err)
		}
		a.Close()
	}
}

// Both kinds of access, told apart by the number of parts.
func TestOVHKinds(t *testing.T) {
	for token, account := range map[string]bool{
		"eu:EU.0123456789abcdef:0123456789abcdef0123456789abcdef":               true,
		" US : US.0123456789abcdef : 0123456789abcdef ":                         true,
		"eu:0123456789abcdef:0123456789abcdef0123456789abcdef:fedcba9876543210": false,
	} {
		p, err := New(OVH, token, "example.de", Options{})
		if err != nil {
			t.Fatalf("%q: %v", token, err)
		}
		if o := p.(*ovh); (o.account != nil) != account {
			t.Errorf("%q: service account %v", token, o.account != nil)
		}
	}
	p, _ := New(OVH, "ca:CA.0123456789abcdef:0123456789abcdef", "", Options{})
	if o := p.(*ovh); o.account.tokenURL != "https://ca.ovh.com/auth/oauth2/token" || o.url != "https://api.ca.ovhcloud.com/1.0" ||
		o.account.iamURL != "https://api.ca.ovhcloud.com/v2" {
		t.Errorf("endpoints: %s %s %s", o.account.tokenURL, o.url, o.account.iamURL)
	}
	for _, bad := range []string{"eu:EU.0123456789abcdef", "eu::0123456789abcdef", "eu:EU.0123456789abcdef:", "xx:EU.0123456789abcdef:0123456789abcdef",
		"eu:EU.0123 456:0123456789abcdef", "eu:a:b:c:d"} {
		if _, err := New(OVH, bad, "example.de", Options{}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// Keys for a single zone cannot list the zones and say so.
	a := ovhfake.New("example.de")
	defer a.Close()
	keys, err := New(OVH, a.Token(), "", Options{BaseURL: a.URL()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := keys.(ZoneLister).Zones(context.Background()); ReasonOf(err) != ReasonRight || !strings.Contains(err.Error(), "Dienstkonto") {
		t.Errorf("zones with keys: %v", err)
	}
	a.Rules = append(a.Rules, ovhfake.Rule{Method: "GET", Path: "/domain/zone"})
	if z, err := keys.(ZoneLister).Zones(context.Background()); err != nil || !slices.Equal(z, []string{"example.de"}) {
		t.Errorf("zones with keys: %v %v", z, err)
	}
}
