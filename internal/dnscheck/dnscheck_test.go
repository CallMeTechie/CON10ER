package dnscheck

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// fake answers from a table: addr -> "name type" -> records (zone file lines).
type fake map[string]map[string][]string

func (f fake) Exchange(_ context.Context, m *dns.Msg, addr, _ string) (*dns.Msg, time.Duration, error) {
	tab, ok := f[addr]
	if !ok {
		return nil, 0, errors.New("i/o timeout")
	}
	q := m.Question[0]
	r := new(dns.Msg)
	r.SetReply(m)
	key := strings.ToLower(q.Name) + " " + dns.TypeToString[q.Qtype]
	lines, ok := tab[key]
	if !ok {
		r.Rcode = dns.RcodeNameError
		lines = tab["negative"]
	}
	for _, l := range lines {
		sec := &r.Answer
		switch {
		case strings.HasPrefix(l, "ns:"):
			sec, l = &r.Ns, l[3:]
		case strings.HasPrefix(l, "ar:"):
			sec, l = &r.Extra, l[3:]
		}
		rr, err := dns.NewRR(l)
		if err != nil {
			panic(err)
		}
		*sec = append(*sec, rr)
	}
	return r, 7 * time.Millisecond, nil
}

func TestDelegationCheck(t *testing.T) {
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	nsOK := []string{"apps.example.de. 300 IN NS ns1.apps.example.de."}
	glue := []string{"ns1.apps.example.de. 300 IN A 203.0.113.10"}
	f := fake{
		"1.1.1.1:53": {"apps.example.de. NS": nsOK, "ns1.apps.example.de. A": glue},
		"8.8.8.8:53": {"apps.example.de. NS": nsOK, "ns1.apps.example.de. A": glue},
		// stale: still the old answer with TTL 3600
		"9.9.9.9:53": {"apps.example.de. NS": {"apps.example.de. 3600 IN NS old.example.net."}, "ns1.apps.example.de. A": glue},
		// not visible yet (negative, SOA minimum 600)
		"208.67.222.222:53": {"ns1.apps.example.de. A": glue, "negative": {"ns:example.de. 3600 IN SOA a.example.de. h.example.de. 1 2 3 4 600"}},
		// the parent answers with a referral and glue
		"213.133.100.98:53": {
			"apps.example.de. NS":    {"ns:apps.example.de. 300 IN NS ns1.apps.example.de.", "ar:ns1.apps.example.de. 300 IN A 203.0.113.10"},
			"ns1.apps.example.de. A": {"ns:apps.example.de. 300 IN NS ns1.apps.example.de.", "ar:ns1.apps.example.de. 300 IN A 203.0.113.10"},
		},
	}
	c := &Checker{Ex: f, Resolvers: PublicResolvers, Now: func() time.Time { return now }}
	servers := append(PublicResolvers, Server{Label: "Hetzner", Addr: "213.133.100.98:53"})
	rows := c.Check(context.Background(), []Expect{
		{Name: "apps.example.de", Type: "NS", Values: []string{"ns1.apps.example.de"}},
		{Name: "ns1.apps.example.de", Type: "A", Values: []string{"203.0.113.10"}},
	}, servers)
	if rows[0].Visible != 3 || rows[0].Total != 5 {
		t.Errorf("NS visible %d of %d: %+v", rows[0].Visible, rows[0].Total, rows[0].Cells)
	}
	if rows[0].Cells[2].State != StateDifferent || rows[0].Cells[3].State != StateMissing {
		t.Errorf("states: %+v", rows[0].Cells)
	}
	if want := now.Add(3600 * time.Second); !rows[0].StaleUntil.Equal(want) {
		t.Errorf("stale until %v, want %v", rows[0].StaleUntil, want)
	}
	if rows[1].Visible != 5 || !rows[1].StaleUntil.IsZero() {
		t.Errorf("glue: %+v", rows[1])
	}
}

func TestErrorsAndNormalize(t *testing.T) {
	c := &Checker{Ex: fake{}, Resolvers: PublicResolvers}
	rows := c.Check(context.Background(), []Expect{{Name: "x.example.de", Type: "A", Values: []string{"203.0.113.1"}}}, PublicResolvers)
	for _, cell := range rows[0].Cells {
		if cell.State != StateError || cell.Error != "i/o timeout" {
			t.Errorf("cell %+v", cell)
		}
	}
	if Normalize("AAAA", "2001:DB8::0:1") != "2001:db8::1" || Normalize("NS", "NS1.Example.de") != "ns1.example.de." {
		t.Error("normalize")
	}
}

func TestParentServers(t *testing.T) {
	f := fake{"1.1.1.1:53": {
		"example.de. NS":             {"example.de. 86400 IN NS hydrogen.ns.hetzner.com.", "example.de. 86400 IN NS oxygen.ns.hetzner.com."},
		"hydrogen.ns.hetzner.com. A": {"hydrogen.ns.hetzner.com. 300 IN A 213.133.100.98"},
		"oxygen.ns.hetzner.com. A":   {"oxygen.ns.hetzner.com. 300 IN A 88.198.229.192"},
	}}
	c := &Checker{Ex: f, Resolvers: PublicResolvers}
	parent, servers, err := c.ParentServers(context.Background(), "apps.example.de")
	if err != nil || parent != "example.de" || len(servers) != 2 || servers[0].Label != "Hetzner" || servers[0].Recursive {
		t.Fatalf("%s %+v %v", parent, servers, err)
	}
	// One level more: shop.apps.example.de has no NS of its own at apps.
	_, servers, err = c.ParentServers(context.Background(), "x.shop.example.de")
	if err != nil || len(servers) != 2 {
		t.Errorf("deeper: %+v %v", servers, err)
	}
}

func TestPublicIPsAndProbe(t *testing.T) {
	f := fake{
		"1.1.1.1:53":                {"whoami.cloudflare. TXT": {`whoami.cloudflare. 0 CH TXT "203.0.113.10"`}},
		"[2606:4700:4700::1111]:53": {"whoami.cloudflare. TXT": {`whoami.cloudflare. 0 CH TXT "2001:db8:10::10"`}},
		"203.0.113.10:53":           {"apps.example.de. SOA": {"apps.example.de. 300 IN SOA ns1.apps.example.de. hostmaster.apps.example.de. 2026121401 3600 600 1209600 60"}},
	}
	c := &Checker{Ex: f}
	v4, v6 := c.PublicIPs(context.Background())
	if v4.String() != "203.0.113.10" || v6.String() != "2001:db8:10::10" {
		t.Errorf("%v %v", v4, v6)
	}
	serial, _, err := c.Probe(context.Background(), "203.0.113.10:53", "apps.example.de", "udp")
	if err != nil || serial != 2026121401 {
		t.Errorf("probe %d %v", serial, err)
	}
	if _, _, err := c.Probe(context.Background(), "198.51.100.1:53", "apps.example.de", "tcp"); err == nil {
		t.Error("probe of an unreachable server succeeded")
	}
	if ProviderLabel("ns1045.ui-dns.de") != "IONOS" || ProviderLabel("ns.example.org.") != "example.org" {
		t.Error("ProviderLabel")
	}
}

func TestProvider(t *testing.T) {
	f := fake{"1.1.1.1:53": {
		"nextshop.de. NS": {"nextshop.de. 300 IN NS ns2.inwx.de.", "nextshop.de. 300 IN NS ns.inwx.de."},
		"example.net. NS": {"example.net. 300 IN NS ns1.example-hosting.net."},
	}}
	c := &Checker{Ex: f, Resolvers: PublicResolvers}
	ctx := context.Background()
	if got := c.Provider(ctx, "nextshop.de"); got != "INWX" {
		t.Errorf("apex: %q", got)
	}
	if got := c.Provider(ctx, "shop.nextshop.de"); got != "INWX" {
		t.Errorf("below the zone: %q", got)
	}
	if got := c.Provider(ctx, "example.net"); got != "" {
		t.Errorf("unknown provider: %q", got)
	}
	if got := c.Provider(ctx, "nowhere.test"); got != "" {
		t.Errorf("no zone: %q", got)
	}
}
