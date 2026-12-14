package cftunnel

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func testToken(t *testing.T, tunnelID string) string {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"a": "0123456789abcdef0123456789abcdef", "t": tunnelID,
		"s": base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))})
	return base64.StdEncoding.EncodeToString(b)
}

func TestParseToken(t *testing.T) {
	tok := testToken(t, "11111111-2222-3333-4444-555555555555")
	for _, in := range []string{
		tok,
		"  " + tok + "\n",
		"sudo cloudflared service install " + tok,
		"docker run cloudflare/cloudflared:latest tunnel --no-autoupdate run --token " + tok,
	} {
		got, err := ParseToken(in)
		if err != nil || got.TunnelID != "11111111-2222-3333-4444-555555555555" || got.Raw != tok ||
			got.AccountTag != "0123456789abcdef0123456789abcdef" {
			t.Fatalf("%q: %+v %v", in, got, err)
		}
	}
	bad := []string{"", "geheim", "eyJhbGciOiJIUzI1NiJ9xxxxxxxxxxxxxxxxxxxxxxxx", testToken(t, "keine-uuid"),
		base64.StdEncoding.EncodeToString([]byte(`{"a":"","t":"11111111-2222-3333-4444-555555555555","s":"x"}`))}
	for _, in := range bad {
		if _, err := ParseToken(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestCovers(t *testing.T) {
	cases := []struct {
		rule, host string
		want       bool
	}{
		{"app.example.de", "app.example.de", true},
		{"*.example.de", "app.example.de", true},
		{"*.example.de", "a.b.example.de", true},
		{"*.example.de", "example.de", false},
		{"*.example.de", "badexample.de", false},
		{"app.example.de", "api.example.de", false},
	}
	for _, c := range cases {
		if got := Covers(c.rule, c.host); got != c.want {
			t.Errorf("Covers(%q, %q) = %v", c.rule, c.host, got)
		}
	}
	if OriginService() != "http://con10er-proxy:8880" || RouteTarget("abc") != "abc.cfargotunnel.com" {
		t.Fatal(OriginService(), RouteTarget("abc"))
	}
}

// Output of cloudflared 2026.12 with --output json, shortened.
const sampleLogs = `{"level":"info","message":"Starting tunnel","time":"2026-12-14T10:00:00Z","tunnelID":"11111111-2222-3333-4444-555555555555"}
{"level":"info","message":"Version 2026.12.0","time":"2026-12-14T10:00:00Z"}
{"error":"lookup cfd-features.argotunnel.com: i/o timeout","level":"error","message":"Failed to fetch features, default to disable","time":"2026-12-14T10:00:01Z"}
{"level":"info","message":"Updated to new configuration","config":"{\"ingress\":[{\"hostname\":\"shop.example.de\",\"service\":\"http://con10er-proxy:8880\"},{\"hostname\":\"*.home.example.de\",\"service\":\"http://con10er-proxy:8880\"},{\"service\":\"http_status:404\"}],\"warp-routing\":{\"enabled\":false}}","version":3,"time":"2026-12-14T10:00:02Z"}
{"connIndex":0,"connection":"aaaa","event":0,"ip":"198.41.200.13","level":"info","location":"fra06","message":"Registered tunnel connection","protocol":"quic","time":"2026-12-14T10:00:03Z"}
{"connIndex":1,"connection":"bbbb","event":0,"ip":"198.41.192.7","level":"info","location":"ams02","message":"Registered tunnel connection","protocol":"quic","time":"2026-12-14T10:00:03Z"}
{"connIndex":2,"connection":"cccc","event":0,"ip":"198.41.200.23","level":"info","location":"fra06","message":"Registered tunnel connection","protocol":"quic","time":"2026-12-14T10:00:04Z"}
{"connIndex":2,"level":"error","message":"Connection terminated","error":"timeout: no recent network activity","time":"2026-12-14T10:05:00Z"}
`

func TestParseLogs(t *testing.T) {
	rep := ParseLogs(strings.NewReader(sampleLogs))
	if rep.TunnelID != "11111111-2222-3333-4444-555555555555" || len(rep.Connections) != 2 || rep.Connections[1].Location != "ams02" {
		t.Fatalf("report %+v", rep)
	}
	if l := rep.Locations(); len(l) != 2 || l[0] != "fra06" || l[1] != "ams02" {
		t.Fatalf("locations %v", l)
	}
	if !rep.HasConfig || rep.ConfigVersion != 3 || len(rep.Ingress) != 2 {
		t.Fatalf("ingress %+v", rep.Ingress)
	}
	if r := rep.Routed("app.home.example.de"); r == nil || r.Service != "http://con10er-proxy:8880" {
		t.Fatalf("wildcard %+v", r)
	}
	if rep.Routed("blog.example.de") != nil {
		t.Fatal("blog routed")
	}
	// The lost connection after the registrations is the last error.
	if !strings.Contains(rep.LastError, "Connection terminated: timeout") {
		t.Fatalf("error %q", rep.LastError)
	}

	// A restart forgets the connections; the old feature error is history
	// once a connection registers.
	more := sampleLogs + `{"level":"info","message":"Starting tunnel","time":"2026-12-14T11:00:00Z"}
{"connIndex":0,"connection":"dddd","ip":"198.41.200.13","level":"info","location":"fra08","message":"Registered tunnel connection","protocol":"http2","time":"2026-12-14T11:00:02Z"}
`
	rep = ParseLogs(strings.NewReader(more))
	if len(rep.Connections) != 1 || rep.Connections[0].Protocol != "http2" || rep.LastError != "" {
		t.Fatalf("after restart %+v", rep)
	}

	// Without network (the dummy-token run on a machine without access to
	// Cloudflare) and with a bad token.
	offline := `{"level":"info","message":"Starting tunnel","time":"2026-12-14T19:30:16Z","tunnelID":"11111111-2222-3333-4444-555555555555"}
{"error":"lookup _v2-origintunneld._tcp.argotunnel.com on 203.0.113.53:53: no such host","event":0,"level":"error","message":"edge discovery: error looking up Cloudflare edge IPs: the DNS query failed","time":"2026-12-14T19:30:16Z"}
{"event":0,"level":"error","message":"Please try the following things to diagnose this issue:","time":"2026-12-14T19:30:16Z"}
{"event":0,"level":"error","message":"  1. ensure that argotunnel.com is returning \"origintunneld\" service records.","time":"2026-12-14T19:30:16Z"}
{"level":"info","message":"Tunnel server stopped","time":"2026-12-14T19:30:16Z"}
`
	rep = ParseLogs(strings.NewReader(offline))
	if len(rep.Connections) != 0 || !strings.HasPrefix(rep.LastError, "edge discovery: error looking up Cloudflare edge IPs") || rep.HasConfig {
		t.Fatalf("offline %+v", rep)
	}
	rep = ParseLogs(strings.NewReader("Provided Tunnel token is not valid.\nSee 'cloudflared tunnel run --help'.\n"))
	if rep.LastError != "Provided Tunnel token is not valid." {
		t.Fatalf("bad token %q", rep.LastError)
	}
}
