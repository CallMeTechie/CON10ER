package domains

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const shopCompose = `# Shop
services:
  web:
    image: nginx:1.27-alpine
    ports:
      - "443:8443"
    depends_on: [api]
  api:
    image: ghcr.io/acme/shop-api
    depends_on:
      db:
        condition: service_healthy
      redis:
        condition: service_started
  adminer:
    image: adminer:4.8
    ports:
      - 8081:8080
  mqtt:
    image: eclipse-mosquitto:2
    ports:
      - "8883:8883"
      - "1883:1883"
  db:
    image: postgres:16.6
    ports:
      - target: 5432
        published: 5432
  redis:
    image: redis:7.4
    ports: ["127.0.0.1:6379:6379"]
  worker:
    image: ghcr.io/acme/shop-worker
    depends_on: [db]
`

func choiceOf(t *testing.T, cs []Choice, svc string) Choice {
	t.Helper()
	for _, c := range cs {
		if c.Service == svc {
			return c
		}
	}
	t.Fatalf("no choice for %s", svc)
	return Choice{}
}

func TestProposeShop(t *testing.T) {
	svcs, err := ParseServices(shopCompose, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(svcs) != 7 {
		t.Fatalf("services %d", len(svcs))
	}
	// The image of api declares 8080 (EXPOSE).
	for i := range svcs {
		if svcs[i].Name == "api" {
			svcs[i].ImageExpose = []int{8080}
		}
	}
	cs := Propose(svcs, Options{ClientIP: "198.51.100.7"})
	want := map[string]struct {
		mode  Mode
		port  int
		label string
		code  string
	}{
		"web":     {ModeMain, 8443, "", "main_public_port"},
		"api":     {ModeSubdomain, 8080, "api", "api"},
		"adminer": {ModeSubdomain, 8080, "admin", "admin_tool"},
		"mqtt":    {ModeTCP, 1883, "mqtt", "mqtt_tls"},
		"db":      {ModeInternal, 5432, "", "database"},
		"redis":   {ModeInternal, 6379, "", "cache"},
		"worker":  {ModeInternal, 0, "", "worker"},
	}
	for svc, w := range want {
		c := choiceOf(t, cs, svc)
		if c.Mode != w.mode || c.Port != w.port || c.Label != w.label || c.Reason.Code != w.code {
			t.Errorf("%s: got %s %d %q %s (%s), want %+v", svc, c.Mode, c.Port, c.Label, c.Reason.Code, c.Reason.Text, w)
		}
	}
	web := choiceOf(t, cs, "web")
	if !web.BackendHTTPS || !strings.Contains(web.Reason.Text, "Port 443") {
		t.Errorf("web: %+v", web)
	}
	ad := choiceOf(t, cs, "adminer")
	if !ad.RouteLogin || len(ad.IPAllow) != 1 || ad.IPAllow[0] != "198.51.100.7/32" {
		t.Errorf("adminer protection: %+v", ad)
	}
	api := choiceOf(t, cs, "api")
	if api.Alternative != ModePath || api.Path != "/api" || !strings.Contains(api.Reason.Text, "EXPOSE im Image") {
		t.Errorf("api: %+v", api)
	}
	if r := choiceOf(t, cs, "redis").Reason.Text; r != "Cache, wird nur von api genutzt" {
		t.Errorf("redis reason %q", r)
	}
	mq := choiceOf(t, cs, "mqtt")
	if mq.EntryPort != 8883 || !mq.TLS {
		t.Errorf("mqtt: %+v", mq)
	}
	if err := Check("shop.example.de", cs); err != nil {
		t.Fatal(err)
	}
	if got := Address("shop.example.de", api); got != "https://api.shop.example.de" {
		t.Errorf("address %s", got)
	}
	if got := Address("shop.example.de", mq); got != "mqtt.shop.example.de:8883" {
		t.Errorf("address %s", got)
	}
}

func TestProposeOthers(t *testing.T) {
	cases := []struct {
		name, compose string
		want          map[string]Mode
		main          string
	}{
		{"nextcloud", `services:
  app:
    image: nextcloud:29-apache
    depends_on: [db, redis]
  db:
    image: mariadb:11
  redis:
    image: valkey/valkey:8
  cron:
    image: nextcloud:29-apache
    entrypoint: /cron.sh
`, map[string]Mode{"db": ModeInternal, "redis": ModeInternal}, "app"},
		{"two web apps, root wins", `services:
  frontend:
    image: ghcr.io/x/frontend
    expose: ["3000"]
    depends_on: [backend]
  backend:
    image: ghcr.io/x/backend
    expose: ["8000"]
`, map[string]Mode{"backend": ModeSubdomain}, "frontend"},
		{"grafana and prometheus", `services:
  grafana:
    image: grafana/grafana:11
    ports: ["3000:3000"]
  prometheus:
    image: prom/prometheus
    ports: ["9090:9090"]
`, map[string]Mode{"grafana": ModeSubdomain, "prometheus": ModeSubdomain}, ""},
		{"rabbitmq management", `services:
  mq:
    image: rabbitmq:3-management
  plain:
    image: rabbitmq:3
`, map[string]Mode{"mq": ModeSubdomain, "plain": ModeInternal}, ""},
		{"minecraft and udp", `services:
  mc:
    image: itzg/minecraft-server
    ports: ["25565:25565"]
  wg:
    image: linuxserver/wireguard
    ports: ["51820:51820/udp"]
  smtp:
    image: ghcr.io/x/mail
    ports: ["587:587"]
`, map[string]Mode{"mc": ModeTCP, "wg": ModeInternal, "smtp": ModeTCP}, ""},
		{"compose expose beats image", `services:
  web:
    image: nginx
    ports: ["80:80"]
  api:
    image: ghcr.io/x/api
    expose: ["8080"]
`, map[string]Mode{"api": ModeSubdomain}, "web"},
		{"label wins", `services:
  a:
    image: nginx
    ports: ["80:80"]
  b:
    image: ghcr.io/x/b
    expose: ["8080"]
    labels:
      con10er.domain: main
`, map[string]Mode{"a": ModeSubdomain}, "b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svcs, err := ParseServices(tc.compose, "")
			if err != nil {
				t.Fatal(err)
			}
			cs := Propose(svcs, Options{ClientIP: "10.0.0.1"})
			for svc, m := range tc.want {
				if c := choiceOf(t, cs, svc); c.Mode != m {
					t.Errorf("%s: %s (%s), want %s", svc, c.Mode, c.Reason.Text, m)
				}
			}
			if tc.main != "" {
				if c := choiceOf(t, cs, tc.main); c.Mode != ModeMain {
					t.Errorf("main %s: %s", tc.main, c.Mode)
				}
			}
			for _, c := range cs {
				if c.RouteLogin && len(c.IPAllow) != 0 {
					t.Errorf("%s: private client address must not become an allow list: %v", c.Service, c.IPAllow)
				}
				if c.Reason.Text == "" || c.Reason.Code == "" {
					t.Errorf("%s: no reason", c.Service)
				}
			}
			if err := Check("x.example.de", cs); err != nil {
				t.Errorf("check: %v", err)
			}
		})
	}
	// expose in the Compose file beats EXPOSE of the image.
	svcs, _ := ParseServices("services:\n  api:\n    image: x/api\n    expose: [\"8080\"]\n", "")
	svcs[0].ImageExpose = []int{80}
	if c := Propose(svcs, Options{})[0]; c.Port != 8080 {
		t.Errorf("api port %d", c.Port)
	}
	// The cron service of Nextcloud uses the web image but has no port of its own.
	svcs, _ = ParseServices(cases[0].compose, "")
	if c := choiceOf(t, Propose(svcs, Options{}), "cron"); c.Mode != ModeInternal || c.Reason.Code != "worker" {
		t.Errorf("cron: %+v", c)
	}
}

func TestCheck(t *testing.T) {
	base := []Choice{{Service: "a", Mode: ModeMain, Port: 80}, {Service: "b", Mode: ModeSubdomain, Port: 80, Label: "api"}}
	if err := Check("d.de", base); err != nil {
		t.Fatal(err)
	}
	bad := [][]Choice{
		append(base, Choice{Service: "c", Mode: ModeMain, Port: 80}),
		append(base, Choice{Service: "c", Mode: ModeSubdomain, Port: 80, Label: "api"}),
		append(base, Choice{Service: "c", Mode: ModeSubdomain, Port: 80, Label: "Bad_Label"}),
		append(base, Choice{Service: "c", Mode: ModePath, Port: 80, Path: "api"}),
		append(base, Choice{Service: "c", Mode: ModeSubdomain, Label: "x"}),
		append(base, Choice{Service: "c", Mode: ModeTCP, Port: 5432, Label: "db", EntryPort: 5432},
			Choice{Service: "d", Mode: ModeTCP, Port: 5432, Label: "db2", EntryPort: 5432}),
		append(base, Choice{Service: "c", Mode: "public"}),
	}
	for i, cs := range bad {
		if err := Check("d.de", cs); err == nil {
			t.Errorf("case %d: no error", i)
		}
	}
	shared := append(base, Choice{Service: "c", Mode: ModeTCP, Port: 1883, Label: "m1", EntryPort: 8883},
		Choice{Service: "d", Mode: ModeTCP, Port: 1883, Label: "m2", EntryPort: 8884})
	shared[len(shared)-1].EntryPort = 8883
	if err := Check("d.de", shared); err == nil {
		t.Error("shared TCP entry port accepted")
	}
	if err := Check("d.de", append(base, Choice{Service: "c", Mode: ModeTCP, Port: 22, Label: "git", EntryPort: 22})); err == nil {
		t.Error("reserved TCP entry port accepted")
	}
	ok := append(base, Choice{Service: "c", Mode: ModeTCP, Port: 1883, Label: "m1", EntryPort: 8883},
		Choice{Service: "d", Mode: ModeTCP, Port: 1883, Label: "m2", EntryPort: 1883},
		Choice{Service: "e", Mode: ModePath, Port: 8080, Path: "/api"})
	if err := Check("d.de", ok); err != nil {
		t.Fatal(err)
	}
}

func TestParsePort(t *testing.T) {
	cases := map[string]Port{
		"80":                  {Target: 80, Protocol: "tcp"},
		"8080:80":             {Target: 80, Published: 8080, Protocol: "tcp"},
		"127.0.0.1:5432:5432": {Target: 5432, Published: 5432, HostIP: "127.0.0.1", Protocol: "tcp"},
		"[::1]:8080:80":       {Target: 80, Published: 8080, HostIP: "::1", Protocol: "tcp"},
		"53:53/udp":           {Target: 53, Published: 53, Protocol: "udp"},
		"8000-8001:8000-8001": {Target: 8000, Published: 8000, Protocol: "tcp"},
		":80":                 {Target: 80, Protocol: "tcp"},
	}
	for in, want := range cases {
		got, err := ParsePort(in)
		got.Raw = ""
		if err != nil || got != want {
			t.Errorf("%s: %+v %v", in, got, err)
		}
	}
	for _, in := range []string{"x", "1:2:3:4", "70000"} {
		if _, err := ParsePort(in); err == nil {
			t.Errorf("%s: no error", in)
		}
	}
	if p, _ := ParsePort("127.0.0.1:5432:5432"); !p.Local() {
		t.Error("local")
	}
}

func TestInterpolate(t *testing.T) {
	env := ParseEnv("WEB_PORT=8443\nexport EMPTY=\n# c\nQ=\"x y\"")
	for in, want := range map[string]string{
		"${WEB_PORT}:8443": "8443:8443", "${MISSING:-80}:80": "80:80", "${EMPTY:-9}": "9", "${EMPTY-9}": "",
		"$WEB_PORT": "8443", "$$HOME": "$HOME", "${Q}": "x y",
	} {
		if got := interpolate(in, env); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
	svcs, err := ParseServices("x-base: &base\n  image: nginx\n  ports: [\"${WEB_PORT}:80\"]\nservices:\n  web:\n    <<: *base\n", "WEB_PORT=8081")
	if err != nil || len(svcs) != 1 || svcs[0].Image != "nginx" || len(svcs[0].Ports) != 1 || svcs[0].Ports[0].Published != 8081 {
		t.Fatalf("merge keys: %+v %v", svcs, err)
	}
	if _, err := ParseServices("version: '3'\n", ""); err == nil {
		t.Error("no services: no error")
	}
	if _, err := ParseServices("services: [", ""); err == nil {
		t.Error("invalid yaml: no error")
	}
}

func TestRemovePorts(t *testing.T) {
	out, removed, err := RemovePorts(shopCompose, "", func(svc string, p Port) bool {
		return (svc == "web" || svc == "adminer" || svc == "db" || svc == "redis") && !p.Local()
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(removed["web"]) != 1 || removed["web"][0].Raw != "443:8443" || len(removed["db"]) != 1 || len(removed["redis"]) != 0 {
		t.Fatalf("removed %+v", removed)
	}
	svcs, err := ParseServices(out, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range svcs {
		switch s.Name {
		case "web", "adminer", "db":
			if len(s.Ports) != 0 {
				t.Errorf("%s still has ports: %+v", s.Name, s.Ports)
			}
		case "redis", "mqtt":
			if len(s.Ports) == 0 {
				t.Errorf("%s lost its ports", s.Name)
			}
		}
	}
	if !strings.HasPrefix(out, "# Shop\n") || !strings.Contains(out, "condition: service_healthy") {
		t.Errorf("comments or content lost:\n%s", out)
	}
	if strings.Contains(out, "8081:8080") || strings.Contains(out, "published: 5432") {
		t.Errorf("ports not removed:\n%s", out)
	}
	same, removed, err := RemovePorts(shopCompose, "", func(string, Port) bool { return false })
	if err != nil || same != shopCompose || len(removed) != 0 {
		t.Error("nothing to remove must keep the file as it is")
	}
	if got := detectIndent("services:\n    web:\n"); got != 4 {
		t.Errorf("indent %d", got)
	}
}

type fakeResolver map[string]Answer

func (f fakeResolver) Via() string { return "test" }
func (f fakeResolver) Lookup(_ context.Context, host string) (Answer, error) {
	if host == "broken.example.de" {
		return Answer{}, errors.New("timeout")
	}
	if a, ok := f[host]; ok {
		return a, nil
	}
	if strings.HasPrefix(host, "c10-") {
		if a, ok := f["*"+host[strings.Index(host, "."):]]; ok {
			return a, nil
		}
	}
	return Answer{NotFound: true}, nil
}

func TestDNS(t *testing.T) {
	tg := Targets{IPv4: "203.0.113.10", IPv6: "2001:db8:10::10"}
	cases := []struct {
		a    Answer
		t    Targets
		want string
	}{
		{Answer{IPv4: []string{"203.0.113.10"}, IPv6: []string{"2001:db8:10::10"}}, tg, DNSOK},
		{Answer{IPv4: []string{"203.0.113.10"}}, tg, DNSPartial},
		{Answer{IPv4: []string{"93.184.216.20"}}, tg, DNSMismatch},
		{Answer{IPv4: []string{"203.0.113.10"}, IPv6: []string{"2001:db8::1"}}, tg, DNSMismatch},
		{Answer{NotFound: true}, tg, DNSMissing},
		{Answer{IPv4: []string{"1.2.3.4"}}, Targets{}, DNSUnknown},
		{Answer{IPv4: []string{"203.0.113.10"}}, Targets{IPv4: "203.0.113.10"}, DNSOK},
	}
	for i, c := range cases {
		if got := Compare(c.a, c.t); got != c.want {
			t.Errorf("case %d: %s, want %s", i, got, c.want)
		}
	}
	r := fakeResolver{
		"shop.example.de":   {IPv4: []string{"203.0.113.10"}, IPv6: []string{"2001:db8:10::10"}},
		"*.shop.example.de": {IPv4: []string{"203.0.113.10"}},
	}
	c := NewChecker(r)
	ctx := context.Background()
	if st := c.Check(ctx, "shop.example.de", tg, false); st.Status != DNSOK {
		t.Errorf("check %+v", st)
	}
	if st := c.Check(ctx, "broken.example.de", tg, false); st.Status != DNSUnknown || st.Error == "" {
		t.Errorf("broken %+v", st)
	}
	if st := c.CheckWildcard(ctx, "shop.example.de", tg, false); !st.Wildcard || st.Status != DNSPartial || st.Host != "*.shop.example.de" {
		t.Errorf("wildcard %+v", st)
	}
	recs := NeededRecords(ctx, c, "shop.example.de", []string{"shop.example.de", "api.shop.example.de", "admin.shop.example.de"}, tg, false)
	got := map[string]string{}
	for _, rec := range recs {
		got[rec.Name+" "+rec.Type] = rec.Status
	}
	want := map[string]string{"shop.example.de A": DNSOK, "shop.example.de AAAA": DNSOK, "*.shop.example.de A": DNSOK,
		"*.shop.example.de AAAA": DNSMissing}
	if len(got) != len(want) {
		t.Fatalf("records %+v", recs)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s, want %s", k, got[k], v)
		}
	}
	single := NeededRecords(ctx, nil, "nextshop.de", []string{"nextshop.de", "mqtt.nextshop.de"}, Targets{IPv4: "203.0.113.10"}, false)
	if len(single) != 2 || single[1].Name != "mqtt.nextshop.de" || single[0].Status != DNSUnknown {
		t.Errorf("single %+v", single)
	}
	// Aliases outside the domain need records of their own, also next to a wildcard.
	alias := NeededRecords(ctx, nil, "shop.de", []string{"shop.de", "a.shop.de", "b.shop.de", "shop.com"}, Targets{IPv4: "203.0.113.10"}, false)
	if len(alias) != 3 || alias[1].Name != "*.shop.de" || alias[2].Name != "shop.com" {
		t.Errorf("alias %+v", alias)
	}
	if v := (NetResolver{Servers: []string{"1.1.1.1:53", "9.9.9.9"}}).Via(); v != "1.1.1.1, 9.9.9.9" {
		t.Errorf("via %q", v)
	}
}

func TestCheckAliases(t *testing.T) {
	web := Choice{Service: "web", Mode: ModeMain, Port: 80, Aliases: []string{"www.shop.de", "shop.com"}}
	api := Choice{Service: "api", Mode: ModeSubdomain, Label: "api", Port: 8080}
	if err := Check("shop.de", []Choice{web, api}); err != nil {
		t.Fatal(err)
	}
	web.Aliases = []string{"api.shop.de"}
	if err := Check("shop.de", []Choice{web, api}); err == nil {
		t.Fatal("alias equal to a subdomain accepted")
	}
	web.Aliases = []string{"Bad_Name"}
	if err := Check("shop.de", []Choice{web}); err == nil {
		t.Fatal("invalid alias accepted")
	}
	tcp := Choice{Service: "mqtt", Mode: ModeTCP, Label: "mqtt", Port: 1883, EntryPort: 1883, Aliases: []string{"x.shop.de"}}
	if err := Check("shop.de", []Choice{tcp}); err == nil {
		t.Fatal("alias on a TCP route accepted")
	}
}

// TURN, DNS and SIP need UDP and TCP on the host; HTTP/3 stays a web route.
func TestProposeUDPAndTCP(t *testing.T) {
	svcs, err := ParseServices(`services:
  relay:
    image: coturn/coturn:4.6.2
    ports: ["203.0.113.7:3478:3478/udp", "203.0.113.7:3478:3478/tcp", "203.0.113.7:49160-49200:49160-49200/udp"]
  turn-tcp:
    image: coturn/coturn:4.6.2
    ports: ["3479:3478/tcp"]
  web:
    image: ghcr.io/x/web
    ports: ["443:443/tcp", "443:443/udp"]
`, "")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{"relay": {string(ModeInternal), "udp_tcp"}, "turn-tcp": {string(ModeTCP), "tcp_port"}, "web": {string(ModeMain), "main_public_port"}}
	for _, c := range Propose(svcs, Options{}) {
		if got := [2]string{string(c.Mode), c.Reason.Code}; got != want[c.Service] {
			t.Errorf("%s: %v, want %v", c.Service, got, want[c.Service])
		}
	}
}
