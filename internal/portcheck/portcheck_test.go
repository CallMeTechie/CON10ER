package portcheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func keys(bs []Binding) []string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = fmt.Sprintf("%s|%d-%d/%s>%d", b.HostIP, b.Port, b.PortEnd, b.Protocol, b.Target)
	}
	return out
}

func TestParseShort(t *testing.T) {
	cases := []struct {
		in   string
		want []string
		err  bool
	}{
		{"8080:80", []string{"|8080-0/tcp>80"}, false},
		{"53:53/udp", []string{"|53-0/udp>53"}, false},
		{"53:53/UDP", []string{"|53-0/udp>53"}, false},
		{"127.0.0.1:5432:5432", []string{"127.0.0.1|5432-0/tcp>5432"}, false},
		{"[::1]:8443:443/tcp", []string{"::1|8443-0/tcp>443"}, false},
		{"::1:8443:443", []string{"::1|8443-0/tcp>443"}, false},
		{"0.0.0.0:9000-9002:9000-9002/udp", []string{"0.0.0.0|9000-0/udp>9000", "0.0.0.0|9001-0/udp>9001", "0.0.0.0|9002-0/udp>9002"}, false},
		{"8000-8010:80", []string{"|8000-8010/tcp>80"}, false},
		{"80", nil, false},
		{"127.0.0.1::80", nil, false},
		{"8000-8001:80-82", nil, true},
		{"x:80", nil, true},
		{"999.1.1.1:80:80", nil, true},
		{"70000:80", nil, true},
		{"1-65535:1-65535", nil, true},
		{"80:80/sctp", nil, true},
	}
	for _, c := range cases {
		got, err := ParseShort("web", c.in)
		if (err != nil) != c.err {
			t.Errorf("%q: err = %v, want error %v", c.in, err, c.err)
			continue
		}
		if !slices.Equal(keys(got), c.want) {
			t.Errorf("%q: got %v, want %v", c.in, keys(got), c.want)
		}
		for _, b := range got {
			if b.Service != "web" {
				t.Errorf("%q: service %q", c.in, b.Service)
			}
		}
	}
}

func TestFromCompose(t *testing.T) {
	src := `x-ports: &ports
  ports:
    - "${WEB_PORT:-8080}:80"
services:
  web:
    <<: *ports
    image: nginx
  dns:
    image: pihole
    ports:
      - "${DNS_PORT}:53/tcp"
      - "${DNS_PORT}:53/udp"
      - target: 51820
        published: "${WG}"
        protocol: udp
        host_ip: 192.168.1.5
      - "9090"
  host:
    image: x
    network_mode: host
    ports: ["1234:1234"]
`
	got, err := FromCompose(src, "DNS_PORT=5353\nWG='51821'\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"|8080-0/tcp>80", "|5353-0/tcp>53", "|5353-0/udp>53", "192.168.1.5|51821-0/udp>51820"}
	if !slices.Equal(keys(got), want) {
		t.Fatalf("got %v, want %v", keys(got), want)
	}
	if got[1].Service != "dns" {
		t.Errorf("service %q", got[1].Service)
	}
	// An empty variable publishes no fixed host port.
	got, err = FromCompose(src, "")
	if err != nil || !slices.Equal(keys(got), []string{"|8080-0/tcp>80"}) {
		t.Errorf("empty values: %v %v", keys(got), err)
	}
}

func TestFromConfig(t *testing.T) {
	raw := map[string]json.RawMessage{
		"a": json.RawMessage(`{"ports":[{"mode":"ingress","target":80,"published":"8000","protocol":"tcp"},
			{"mode":"ingress","host_ip":"127.0.0.1","target":90,"published":"9000-9005","protocol":"udp"},
			{"mode":"ingress","host_ip":"::1","target":70,"published":"7000","protocol":"tcp"},
			{"mode":"ingress","target":6000,"protocol":"tcp"}]}`),
		"b": json.RawMessage(`{"network_mode":"host","ports":[{"target":1,"published":"1"}]}`),
	}
	got, err := FromConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"|8000-0/tcp>80", "127.0.0.1|9000-9005/udp>90", "::1|7000-0/tcp>70"}
	if !slices.Equal(keys(got), want) {
		t.Fatalf("got %v, want %v", keys(got), want)
	}
}

func TestOverlap(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"", "127.0.0.1", true}, {"0.0.0.0", "::1", true}, {"::", "10.0.0.1", true},
		{"127.0.0.1", "127.0.0.1", true}, {"127.0.0.1", "10.0.0.1", false}, {"[::1]", "::1", true},
		{"::ffff:10.0.0.1", "10.0.0.1", true},
	} {
		if got := Overlap(c.a, c.b); got != c.want {
			t.Errorf("Overlap(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestParseBindError(t *testing.T) {
	cases := []struct {
		msg        string
		ok         bool
		kind       string
		port       int
		proto, cut string
	}{
		{"Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint x (fb62): failed to bind host port 0.0.0.0:18555/tcp: address already in use",
			true, HolderProcess, 18555, "tcp", "failed to bind host port 0.0.0.0:18555/tcp: address already in use"},
		{"failed to bind host port [::]:53/udp: address already in use", true, HolderProcess, 53, "udp", ""},
		{"failed to bind host port for 0.0.0.0:53:172.17.0.2:53/tcp: address already in use", true, HolderProcess, 53, "tcp", ""},
		{"driver failed programming external connectivity on endpoint x (abc): Error starting userland proxy: listen tcp4 0.0.0.0:8080: bind: address already in use",
			true, HolderProcess, 8080, "tcp", "Error starting userland proxy: listen tcp4 0.0.0.0:8080: bind: address already in use"},
		{"driver failed programming external connectivity on endpoint x (abc): Bind for 0.0.0.0:8080 failed: port is already allocated",
			true, HolderContainer, 8080, "", ""},
		{"rootlessport listen udp 0.0.0.0:51820: bind: address already in use", true, HolderProcess, 51820, "udp", ""},
		{"cannot expose privileged port 53, you can add 'net.ipv4.ip_unprivileged_port_start=53' to /etc/sysctl.conf", true, HolderDenied, 53, "", ""},
		{"No such image: busybox:1.37", false, "", 0, "", ""},
	}
	for _, c := range cases {
		be, ok := ParseBindError(c.msg)
		if ok != c.ok || be.Kind != c.kind || be.Port != c.port || be.Protocol != c.proto {
			t.Errorf("%q: got %+v ok=%v", c.msg, be, ok)
		}
		if c.cut != "" && be.Message != c.cut {
			t.Errorf("%q: message %q", c.msg, be.Message)
		}
	}
}

// fakeEngine holds ports of containers and of programs outside Docker.
type fakeEngine struct {
	containers []Container
	process    map[string]bool // "53/udp"
	style      string          // "named" (default), "anon" (no port in message), "broken"
	probes     int
	down       bool
}

func (f *fakeEngine) Containers(context.Context) ([]Container, error) {
	if f.down {
		return nil, errors.New("Docker ist nicht erreichbar")
	}
	return f.containers, nil
}

func (f *fakeEngine) Probe(_ context.Context, bs []Binding) error {
	f.probes++
	if f.style == "broken" {
		return errors.New("No such image: busybox:1.37")
	}
	for _, b := range bs {
		if f.process[fmt.Sprintf("%d/%s", b.Port, b.Protocol)] {
			if f.style == "anon" {
				return errors.New("driver failed programming external connectivity: bind: address already in use")
			}
			return fmt.Errorf("failed to bind host port 0.0.0.0:%d/%s: address already in use", b.Port, b.Protocol)
		}
		if b.Port < 1024 && f.process["denied"] {
			return fmt.Errorf("cannot expose privileged port %d", b.Port)
		}
	}
	return nil
}

func state(r Result) string {
	var parts []string
	for _, e := range r.Entries {
		s := fmt.Sprintf("%d/%s=%s", e.Port, e.Protocol, e.State)
		if e.Holder != nil {
			s += ":" + e.Holder.Kind
			if e.Holder.What != "" {
				s += "(" + e.Holder.What + ")"
			}
			if e.Holder.Container != nil {
				s += "(" + e.Holder.Container.Name + ")"
			}
		}
		if e.Suggestion > 0 {
			s += fmt.Sprintf(">%d", e.Suggestion)
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

func TestCheck(t *testing.T) {
	ctx := context.Background()
	eng := &fakeEngine{
		containers: []Container{
			{ID: "c1", Name: "gitea-web-1", Project: "gitea", Ports: []Published{{HostIP: "0.0.0.0", Port: 3000, Protocol: TCP}, {HostIP: "::", Port: 3000, Protocol: TCP}}},
			{ID: "c2", Name: "con10er", Role: "server", Ports: []Published{{HostIP: "0.0.0.0", Port: 8080, Protocol: TCP}, {Port: 443, Protocol: TCP}}},
			{ID: "c3", Name: "db", Project: "app", Ports: []Published{{HostIP: "127.0.0.1", Port: 5432, Protocol: TCP}}},
			{ID: "c4", Name: "pihole-pihole-1", Project: "pihole", Ports: []Published{{Port: 5380, Protocol: TCP}}},
		},
		process: map[string]bool{"53/udp": true, "53/tcp": true, "3001/tcp": true},
	}
	bs := []Binding{
		{Service: "web", Port: 3000, Protocol: TCP, Param: "HTTP_PORT"},
		{Service: "dns", Port: 53, Protocol: TCP, Param: "DNS_PORT"},
		{Service: "dns", Port: 53, Protocol: UDP, Param: "DNS_PORT"},
		{Service: "db", HostIP: "10.0.0.2", Port: 5432, Protocol: TCP},
		{Service: "ui", Port: 8080, Protocol: TCP},
		{Service: "wg", Port: 51820, Protocol: UDP},
		{Service: "web2", Port: 51820, Protocol: UDP},
		{Service: "own", Port: 5380, Protocol: TCP},
		{Service: "edge", Port: 443, Protocol: TCP},
	}
	res := Check(ctx, eng, bs, Options{Project: "pihole", Probe: true, Suggest: true,
		Reserved: []Reserved{{Port: 8080, Protocol: TCP, What: "server"}, {Port: 443, Protocol: TCP, What: "edge"}}})
	want := "3000/tcp=busy:container(gitea-web-1)>3002 53/tcp=busy:process>54 53/udp=busy:process>54 " +
		"5432/tcp=free 8080/tcp=busy:con10er(server)(con10er)>8081 51820/udp=free 51820/udp=busy:file(wg)>51821 " +
		"5380/tcp=own:container(pihole-pihole-1) 443/tcp=busy:con10er(edge)(con10er)>444"
	if got := state(res); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if !res.Blocking() || res.Probe != ProbeDone || !res.Containers {
		t.Errorf("blocking %v probe %s", res.Blocking(), res.Probe)
	}
	if h := res.Entries[1].Hints; !slices.Equal(h, []string{HintPort53}) {
		t.Errorf("hints 53/tcp: %v", h)
	}
	if h := res.Entries[2].Hints; !slices.Equal(h, []string{HintPort53, HintUDP}) {
		t.Errorf("hints 53/udp: %v", h)
	}
	if h := res.Entries[8].Hints; !slices.Equal(h, []string{HintPrivileged, HintEdge}) {
		t.Errorf("hints 443: %v", h)
	}
	if res.Entries[1].Detail != "failed to bind host port 0.0.0.0:53/tcp: address already in use" {
		t.Errorf("detail %q", res.Entries[1].Detail)
	}

	// Without a port in the message the set is split until it is found.
	eng.style, eng.probes = "anon", 0
	res = Check(ctx, eng, []Binding{{Port: 7000, Protocol: TCP}, {Port: 7001, Protocol: TCP}, {Port: 3001, Protocol: TCP}, {Port: 7002, Protocol: TCP}}, Options{Probe: true})
	if got := state(res); got != "7000/tcp=free 7001/tcp=free 3001/tcp=busy:process 7002/tcp=free" {
		t.Errorf("anon: %s", got)
	}
	if eng.probes > 5 {
		t.Errorf("anon: %d probes", eng.probes)
	}

	// The probe cannot run: unknown, never busy.
	eng.style = "broken"
	res = Check(ctx, eng, []Binding{{Port: 7000, Protocol: TCP}}, Options{Probe: true})
	if got := state(res); got != "7000/tcp=unknown" || res.Probe != ProbeFailed || res.Blocking() {
		t.Errorf("broken: %s %s", got, res.Probe)
	}

	// Probe switched off: containers still count.
	eng.style = ""
	res = Check(ctx, eng, []Binding{{Port: 3000, Protocol: TCP}, {Port: 53, Protocol: UDP}}, Options{ProbeState: ProbeOff})
	if got := state(res); got != "3000/tcp=busy:container(gitea-web-1) 53/udp=unknown" || res.Probe != ProbeOff {
		t.Errorf("off: %s %s", got, res.Probe)
	}

	// Host down: unknown with hints.
	res = Check(ctx, &fakeEngine{down: true}, []Binding{{Port: 53, Protocol: UDP}}, Options{Probe: true})
	if got := state(res); got != "53/udp=unknown" || res.Probe != ProbeFailed || res.Error == "" || len(res.Entries[0].Hints) != 2 {
		t.Errorf("down: %s %s %v", got, res.Probe, res.Entries[0].Hints)
	}
	res = Check(ctx, nil, []Binding{{Port: 80, Protocol: TCP}}, Options{})
	if got := state(res); got != "80/tcp=unknown" || res.Probe != ProbeFailed {
		t.Errorf("nil engine: %s", got)
	}

	// Rootless engine below 1024.
	res = Check(ctx, &fakeEngine{process: map[string]bool{"denied": true}}, []Binding{{Port: 80, Protocol: TCP}}, Options{Probe: true})
	if got := state(res); got != "80/tcp=busy:denied" {
		t.Errorf("denied: %s", got)
	}

	// A host range is busy only when every port is taken.
	cs := []Container{{Name: "a", Ports: []Published{{Port: 9000, Protocol: TCP}}}, {Name: "b", Ports: []Published{{Port: 9001, Protocol: TCP}}}}
	res = Check(ctx, &fakeEngine{containers: cs}, []Binding{{Port: 9000, PortEnd: 9001, Protocol: TCP}, {Port: 9000, PortEnd: 9002, Protocol: TCP}}, Options{Probe: true})
	if got := state(res); got != "9000/tcp=busy:container(a) 9000/tcp=free" {
		t.Errorf("range: %s", got)
	}
}

func TestSuggestSkipsTaken(t *testing.T) {
	eng := &fakeEngine{
		containers: []Container{{Name: "x", Ports: []Published{{Port: 8081, Protocol: TCP}}}},
		process:    map[string]bool{"8080/tcp": true, "8082/tcp": true},
	}
	res := Check(context.Background(), eng, []Binding{{Port: 8080, Protocol: TCP, Param: "P"}, {Port: 8083, Protocol: TCP}},
		Options{Probe: true, Suggest: true})
	if got := state(res); got != "8080/tcp=busy:process>8084 8083/tcp=free" {
		t.Errorf("got %s", got)
	}
	// Without probe the first port no container and no entry takes.
	res = Check(context.Background(), eng, []Binding{{Port: 8081, Protocol: TCP}}, Options{Suggest: true})
	if got := state(res); got != "8081/tcp=busy:container(x)>8082" {
		t.Errorf("no probe: %s", got)
	}
}

func TestMaxPorts(t *testing.T) {
	var bs []Binding
	for i := range MaxPorts + 10 {
		bs = append(bs, Binding{Port: 20000 + i, Protocol: TCP})
	}
	res := Check(context.Background(), &fakeEngine{}, bs, Options{Probe: true})
	if len(res.Entries) != MaxPorts {
		t.Errorf("entries %d", len(res.Entries))
	}
}
