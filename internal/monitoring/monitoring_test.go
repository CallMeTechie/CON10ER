package monitoring

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestResolutionAndRanges(t *testing.T) {
	now := at("2026-12-17 12:00")
	cases := map[time.Duration]int{time.Hour: Res1m, 47 * time.Hour: Res1m, 72 * time.Hour: Res15m,
		29 * 24 * time.Hour: Res15m, 60 * 24 * time.Hour: Res1h, 400 * 24 * time.Hour: Res1h}
	for ago, want := range cases {
		if got := ResolutionFor(now.Add(-ago), now); got != want {
			t.Errorf("%v ago: %d, want %d", ago, got, want)
		}
	}
	for name, r := range Ranges {
		from, to := r.Window(now)
		if from.Unix()%int64(r.Step) != 0 || !to.Equal(now) {
			t.Errorf("%s: window %v–%v not aligned", name, from, to)
		}
		if r.Step%ResolutionFor(from, now) != 0 {
			t.Errorf("%s: step %d no multiple of the resolution %d", name, r.Step, ResolutionFor(from, now))
		}
	}
	if Bucket(at("2026-12-17 12:14"), Res15m) != at("2026-12-17 12:00").Unix() {
		t.Error("bucket")
	}
	if Coarser(Res1m) != Res15m || Coarser(Res15m) != Res1h || Coarser(Res1h) != 0 {
		t.Error("coarser")
	}
}

func TestDaysUntilFull(t *testing.T) {
	t0 := at("2026-12-01 00:00")
	var ts []time.Time
	var used []float64
	for i := range 10 {
		ts = append(ts, t0.Add(time.Duration(i)*24*time.Hour))
		used = append(used, 100+float64(i)*10) // 10 per day
	}
	if d := DaysUntilFull(ts, used, 290); d < 9.9 || d > 10.1 {
		t.Fatalf("days = %v, want 10", d)
	}
	if d := DaysUntilFull(ts, []float64{5, 5, 5, 5, 5, 5, 5, 5, 5, 5}, 100); d != -1 {
		t.Fatalf("flat: %v", d)
	}
}

func TestQuietHours(t *testing.T) {
	// Monday to Friday 22:00–06:00 and all weekend.
	q := Quiet{Weekdays: []int{1, 2, 3, 4, 5}, From: "22:00", To: "06:00", Weekend: true}
	cases := map[string]bool{
		"2026-12-14 21:59": false, // Monday evening
		"2026-12-14 22:00": true,
		"2026-12-15 05:59": true, // Tuesday morning, window of Monday
		"2026-12-15 06:00": false,
		"2026-12-15 12:00": false,
		"2026-12-19 12:00": true,  // Saturday
		"2026-12-20 23:00": true,  // Sunday
		"2026-12-21 05:00": false, // Monday morning: window of Sunday is not configured
	}
	for s, want := range cases {
		if got := q.Active(at(s)); got != want {
			t.Errorf("%s (%s): %v, want %v", s, at(s).Weekday(), got, want)
		}
	}
	day := Quiet{Weekdays: []int{3}, From: "12:00", To: "13:00"}
	if !day.Active(at("2026-12-16 12:30")) || day.Active(at("2026-12-17 12:30")) {
		t.Error("window within one day")
	}
	if (Quiet{From: "25:00", To: "06:00"}).Validate() == nil || (Quiet{Weekdays: []int{8}}).Validate() == nil {
		t.Error("validation")
	}
}

func TestAlertStateMachine(t *testing.T) {
	r := Rule{Operator: OpGreater, Threshold: 85, Duration: 5 * time.Minute,
		Steps: []Step{{0, "mail"}, {15, "push"}, {30, "sms"}}}
	t0 := at("2026-12-15 10:00") // Tuesday
	var s State
	step := func(minute int, v float64) []Action {
		var acts []Action
		s, acts = Evaluate(r, s, v, true, t0.Add(time.Duration(minute)*time.Minute))
		return acts
	}
	// Below the threshold: nothing.
	if a := step(0, 50); a != nil || s.Phase != PhaseOK {
		t.Fatalf("ok: %v %+v", a, s)
	}
	// A short spike stays pending and goes away.
	if a := step(1, 90); a != nil || s.Phase != PhasePending {
		t.Fatalf("pending: %v %+v", a, s)
	}
	if a := step(3, 60); a != nil || s.Phase != PhaseOK {
		t.Fatalf("spike over: %v %+v", a, s)
	}
	// Above for the whole duration: fires to step 1.
	step(10, 95)
	if a := step(14, 95); a != nil || s.Phase != PhasePending {
		t.Fatalf("still pending: %v %+v", a, s)
	}
	a := step(15, 95)
	if s.Phase != PhaseFiring || len(a) != 1 || a[0].Kind != ActionFire || len(a[0].Steps) != 1 || a[0].Steps[0] != 0 {
		t.Fatalf("fire: %v %+v", a, s)
	}
	if a := step(20, 95); a != nil {
		t.Fatalf("no repeat: %v", a)
	}
	// Escalation after 15 minutes of firing.
	if a := step(30, 95); len(a) != 1 || a[0].Kind != ActionEscalate || a[0].Steps[0] != 1 || s.Level != 2 {
		t.Fatalf("escalate: %v %+v", a, s)
	}
	// No value (host offline): state is kept.
	s, _ = Evaluate(r, s, 0, false, t0.Add(36*time.Minute))
	if s.Phase != PhaseFiring || s.Level != 2 {
		t.Fatalf("no data: %+v", s)
	}
	// Resolution goes to every step that was notified.
	a = step(40, 70)
	if s.Phase != PhaseOK || len(a) != 1 || a[0].Kind != ActionResolve || len(a[0].Steps) != 2 {
		t.Fatalf("resolve: %v %+v", a, s)
	}
}

func TestAlertAcknowledgeStopsEscalation(t *testing.T) {
	r := Rule{Operator: OpGreater, Threshold: 1, Steps: []Step{{0, "a"}, {5, "b"}}}
	t0 := at("2026-12-15 10:00")
	s, a := Evaluate(r, State{}, 2, true, t0)
	if s.Phase != PhaseFiring || len(a) != 1 {
		t.Fatalf("zero duration fires at once: %+v %v", s, a)
	}
	s.Acknowledged = true
	if s, a = Evaluate(r, s, 2, true, t0.Add(10*time.Minute)); a != nil || s.Level != 1 {
		t.Fatalf("acknowledged: %+v %v", s, a)
	}
}

func TestAlertQuietHours(t *testing.T) {
	q := &Quiet{Weekdays: []int{1, 2, 3, 4, 5}, From: "22:00", To: "06:00", UptimeAlways: true}
	r := Rule{Operator: OpLess, Threshold: 1, Steps: []Step{{0, "mail"}}, Quiet: q}
	night := at("2026-12-15 23:00")
	s, a := Evaluate(r, State{}, 0, true, night)
	if s.Phase != PhaseFiring || a != nil || s.Notified != 0 {
		t.Fatalf("held back: %+v %v", s, a)
	}
	// Ends in the quiet hours: no resolution message for what was never sent.
	if s2, a := Evaluate(r, s, 5, true, night.Add(time.Hour)); a != nil || s2.Phase != PhaseOK {
		t.Fatalf("silent end: %+v %v", s2, a)
	}
	// Still firing in the morning: sent then.
	if s, a = Evaluate(r, s, 0, true, at("2026-12-16 06:01")); len(a) != 1 || a[0].Kind != ActionFire || s.Notified != 1 {
		t.Fatalf("morning: %+v %v", s, a)
	}
	// Outages of uptime checks are reported anyway.
	r.Uptime = true
	if _, a := Evaluate(r, State{}, 0, true, night); len(a) != 1 {
		t.Fatalf("uptime in quiet hours: %v", a)
	}
}

func TestStatusMatches(t *testing.T) {
	cases := []struct {
		expect string
		code   int
		want   bool
	}{{"", 200, true}, {"", 302, true}, {"", 404, false}, {"200", 200, true}, {"200", 204, false},
		{"200-299,401", 401, true}, {"200-299", 500, false}}
	for _, c := range cases {
		if StatusMatches(c.expect, c.code) != c.want {
			t.Errorf("%q %d", c.expect, c.code)
		}
	}
	if !ValidStatusExpectation("200-299, 301") || ValidStatusExpectation("abc") || ValidStatusExpectation("300-200") {
		t.Error("validation")
	}
}

func TestParseTarget(t *testing.T) {
	if h, p, err := ParseTarget(KindHTTP, "https://akten.example.de/health"); err != nil || h != "akten.example.de" || p != "443" {
		t.Fatal(h, p, err)
	}
	if _, _, err := ParseTarget(KindHTTP, "ftp://x"); err == nil {
		t.Fatal("ftp")
	}
	if _, _, err := ParseTarget(KindHTTP, "https://u:p@x.de"); err == nil {
		t.Fatal("credentials")
	}
	if h, p, err := ParseTarget(KindTLS, "vpn.example.de"); err != nil || h != "vpn.example.de" || p != "443" {
		t.Fatal(h, p, err)
	}
	if _, _, err := ParseTarget(KindTCP, "mail.example.de"); err == nil {
		t.Fatal("tcp without port")
	}
	for _, h := range []string{"127.0.0.1", "10.0.0.5", "169.254.169.254", "::1", "localhost", "fd00::1"} {
		if !InternalLiteral(h) {
			t.Errorf("%s not internal", h)
		}
	}
	if InternalLiteral("203.0.113.99") && InternalLiteral("8.8.8.8") {
		t.Error("public address internal")
	}
}

// fakeResolver answers every name with one address.
type fakeResolver struct{ addr string }

func (f fakeResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr(f.addr)}, nil
}

// TestProbeSSRF: checks cannot reach loopback, private or metadata
// addresses, neither directly nor through a name that resolves there,
// unless the check allows internal targets.
func TestProbeSSRF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("geheim: interne Daten"))
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	ctx := context.Background()
	p := Prober{Resolver: fakeResolver{"127.0.0.1"}}
	for _, req := range []ProbeRequest{
		{Kind: KindHTTP, Target: srv.URL},
		{Kind: KindHTTP, Target: "http://rebind.example.com:" + port},
		{Kind: KindTCP, Target: "127.0.0.1:" + port},
		{Kind: KindTLS, Target: "169.254.169.254:443"},
		{Kind: KindHTTP, Target: "http://10.0.0.1/"},
	} {
		res := p.Probe(ctx, req)
		if res.OK || !res.Blocked || strings.Contains(res.Error, "geheim") {
			t.Errorf("%s %s: %+v", req.Kind, req.Target, res)
		}
	}
	// Allowed by a platform administrator for this check.
	res := p.Probe(ctx, ProbeRequest{Kind: KindHTTP, Target: srv.URL, AllowInternal: true, ExpectBody: "interne"})
	if !res.OK || res.StatusCode != 200 {
		t.Fatalf("allowed: %+v", res)
	}
	res = p.Probe(ctx, ProbeRequest{Kind: KindHTTP, Target: srv.URL, AllowInternal: true, ExpectBody: "fehlt"})
	if res.OK || !strings.Contains(res.Error, "Inhalt") {
		t.Fatalf("body: %+v", res)
	}
	res = p.Probe(ctx, ProbeRequest{Kind: KindTCP, Target: "127.0.0.1:" + port, AllowInternal: true})
	if !res.OK {
		t.Fatalf("tcp: %+v", res)
	}
}

func TestProbeTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "https://")
	cert := srv.Certificate()
	pool := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	p := Prober{RootCAs: pool}
	res := p.Probe(context.Background(), ProbeRequest{Kind: KindTLS, Target: host, AllowInternal: true})
	// The test certificate is for example.com, not 127.0.0.1: reported as
	// invalid, with its expiry date.
	if res.TLSExpires == nil || !res.TLSExpires.Equal(cert.NotAfter.UTC()) {
		t.Fatalf("expiry: %+v", res)
	}
	p.Now = func() time.Time { return cert.NotAfter.Add(time.Hour) }
	res = p.Probe(context.Background(), ProbeRequest{Kind: KindTLS, Target: host, AllowInternal: true})
	if res.OK || !strings.Contains(res.Error, "abgelaufen") {
		t.Fatalf("expired: %+v", res)
	}
}
