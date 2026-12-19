package server

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
)

// syncBuffer is a log sink for a test that reads it while the server writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// selfNetworks returns the networks of a container with their endpoint IDs.
func selfNetworks(t *testing.T, c *client.Client, id string) map[string]string {
	t.Helper()
	res, err := c.ContainerInspect(context.Background(), id, client.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for n, ep := range res.Container.NetworkSettings.Networks {
		out[n] = ep.EndpointID
	}
	return out
}

// TestEdgeNetworksAtStart: after a restart, the CON10ER container is in
// every project network of its local routes before Edge serves them, /readyz
// says "ok" only then, a network that is already attached is left alone,
// later rounds connect and disconnect nothing, and a route whose network is
// gone neither blocks readiness nor stays silent in the log.
func TestEdgeNetworksAtStart(t *testing.T) {
	dc := dockerClient(t)
	ctx := context.Background()
	shop, nwShop := edgeTestService(t, dc, "c10nj-shop", "shop-ok")
	relay, nwRelay := edgeTestService(t, dc, "c10nj-relay", "relay-ok")

	// The stand-in for the CON10ER container: its own network, a published
	// (high) port, and already in the shop's network.
	selfNet := "c10nj-self_default"
	if _, err := dc.NetworkCreate(ctx, selfNet, client.NetworkCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = dc.NetworkRemove(context.Background(), selfNet, client.NetworkRemoveOptions{}) })
	pubPort := edgeFreePort(t)
	port, _ := network.ParsePort("8080/tcp")
	res, err := dc.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: "c10nj-self",
		Config: &container.Config{Image: "busybox:1.37", ExposedPorts: network.PortSet{port: {}},
			Cmd: []string{"sh", "-c", "mkdir -p /www && echo self > /www/index.html && exec httpd -f -p 8080 -h /www"}},
		HostConfig: &container.HostConfig{PortBindings: network.PortMap{port: {{HostIP: netip.MustParseAddr("127.0.0.1"),
			HostPort: strconv.Itoa(pubPort)}}}},
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{selfNet: {}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	self := res.ID
	t.Cleanup(func() {
		_, _ = dc.ContainerRemove(context.Background(), self, client.ContainerRemoveOptions{Force: true})
	})
	if _, err := dc.ContainerStart(ctx, self, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := dc.NetworkConnect(ctx, nwShop, client.NetworkConnectOptions{Container: self}); err != nil {
		t.Fatal(err)
	}
	before := selfNetworks(t, dc, self)

	// The first run of the server stores the routes with the entrance Edge.
	e1 := newEnvWith(t, func(o *Options) {
		o.Gateway.Interval, o.Edge.Interval = -1, time.Hour
		o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:"+strconv.Itoa(edgeFreePort(t)), "127.0.0.1:"+strconv.Itoa(edgeFreePort(t))
		o.PublicURL = "http://con10er.test"
		o.Edge.ServerIPs = []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	})
	admin := e1.admin()
	if code := admin.do("PUT", "/ingress", api.IngressInput{Mode: "edge"}, nil); code != 200 {
		t.Fatalf("ingress: %d", code)
	}
	for host, project := range map[string]string{"shop.nj.test": shop, "relay.nj.test": relay, "gone.nj.test": "c10nj-gone"} {
		route := map[string]any{"environmentId": "env-local", "kind": "http", "hostname": host, "tls": "none",
			"target": map[string]any{"kind": "service", "project": project, "service": "web", "port": 8080}}
		if code := admin.do("POST", "/proxy/routes", route, nil); code != 201 {
			t.Fatalf("route %s: %d", host, code)
		}
	}

	// The restart: a new server on the same database, in "the container".
	logs := &syncBuffer{}
	o := e1.h.opts
	bg, cancel := context.WithCancel(context.Background())
	httpPort := edgeFreePort(t)
	o.Background = bg
	o.Logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	o.Edge.SelfContainer = self
	o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:"+strconv.Itoa(httpPort), "127.0.0.1:"+strconv.Itoa(edgeFreePort(t))
	o.Edge.ReadyTimeout = 30 * time.Second
	start := time.Now()
	hs, h := newServer(o)
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		hs.loops.Wait()
		hs.gc.wg.Wait()
		if hs.notifier != nil {
			hs.notifier.close()
		}
	})

	var attachedAt, readyAt time.Duration
	refusedAfterReady := 0
	for attachedAt == 0 || readyAt == 0 {
		if time.Since(start) > 20*time.Second {
			t.Fatalf("not ready: attached after %v, ready after %v; log:\n%s", attachedAt, readyAt, logs.String())
		}
		nets := selfNetworks(t, dc, self)
		_, okShop := nets[nwShop]
		_, okRelay := nets[nwRelay]
		res, err := http.Get(srv.URL + "/readyz")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode == 200 {
			// The networks were read before the request: attaching may have
			// finished in between, so read them again once /readyz says ok.
			nets = selfNetworks(t, dc, self)
			_, okShop = nets[nwShop]
			_, okRelay = nets[nwRelay]
			if !okShop || !okRelay {
				t.Fatalf("/readyz ok before the networks were attached: %v", nets)
			}
			if readyAt == 0 {
				readyAt = time.Since(start)
			}
		} else if !strings.Contains(string(body), "edge starting") {
			t.Fatalf("/readyz: %d %s", res.StatusCode, body)
		}
		if okShop && okRelay && attachedAt == 0 {
			attachedAt = time.Since(start)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Logf("project networks attached after %v, /readyz ok after %v", attachedAt, readyAt)
	if readyAt > 10*time.Second {
		t.Fatalf("ready only after %v", readyAt)
	}
	// The network that was already attached kept its endpoint (no reconnect).
	after := selfNetworks(t, dc, self)
	if after[nwShop] != before[nwShop] {
		t.Fatalf("shop network reconnected: %s → %s", before[nwShop], after[nwShop])
	}
	// The missing network is named in the log and on its route.
	if lg := logs.String(); !strings.Contains(lg, "c10nj-gone_default") || !strings.Contains(lg, "attaching project network failed") {
		t.Fatalf("missing network not logged:\n%s", lg)
	}
	// Right after ready: every route answers on the first request, and the
	// published port of "the container" accepts connections.
	ec := newEdgeClient(t, "127.0.0.1", httpPort, nil)
	for host, want := range map[string]string{"shop.nj.test": "shop-ok", "relay.nj.test": "relay-ok"} {
		code, body, err := ec.tryGet("http://" + host + "/")
		if err != nil || code != 200 || !strings.Contains(body, want) {
			t.Fatalf("%s right after ready: %d %q %v", host, code, body, err)
		}
	}
	for range 20 {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(pubPort), time.Second)
		if err != nil {
			refusedAfterReady++
			continue
		}
		_ = c.Close()
	}
	if refusedAfterReady > 0 {
		t.Fatalf("published port refused %d times after ready", refusedAfterReady)
	}
	var problems map[string]string
	hs.edge.mu.Lock()
	problems = hs.edge.problems
	hs.edge.mu.Unlock()
	var goneProblem bool
	for _, p := range problems {
		goneProblem = goneProblem || strings.Contains(p, "c10nj-gone_default")
	}
	if !goneProblem {
		t.Fatalf("problems: %v", problems)
	}

	// Later rounds leave the networks as they are.
	for range 3 {
		hs.kickEdge()
		time.Sleep(150 * time.Millisecond)
	}
	if again := selfNetworks(t, dc, self); again[nwShop] != after[nwShop] || again[nwRelay] != after[nwRelay] || len(again) != len(after) {
		t.Fatalf("networks changed in later rounds: %v → %v", after, again)
	}
	if n := strings.Count(logs.String(), "project network attached"); n != 1 {
		t.Fatalf("attached %d times, want once (relay):\n%s", n, logs.String())
	}
	if n := strings.Count(logs.String(), "attaching project network failed"); n != 1 {
		t.Fatalf("failure logged %d times, want once:\n%s", n, logs.String())
	}
}

// TestReadiness: /readyz waits for the first round of Edge, at most for the timeout.
func TestReadiness(t *testing.T) {
	h := &handlers{ready: newReadiness(), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if code, err := h.readyCheck(); code != http.StatusServiceUnavailable || err == nil {
		t.Fatalf("before: %d %v", code, err)
	}
	start := time.Now()
	h.readyWithin(context.Background(), 50*time.Millisecond)
	if code, err := h.readyCheck(); code != http.StatusOK || err != nil || time.Since(start) < 50*time.Millisecond {
		t.Fatalf("after the timeout: %d %v", code, err)
	}
	h.ready.done() // idempotent
	var nilH *handlers
	if code, _ := nilH.readyCheck(); code != http.StatusOK {
		t.Fatalf("without handlers: %d", code)
	}
}
