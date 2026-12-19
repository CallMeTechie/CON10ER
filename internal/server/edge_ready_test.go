package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/docker"
)

// connectWatch records when Docker attached a container to a network.
type connectWatch struct {
	mu sync.Mutex
	at map[string]time.Time
}

// watchConnects starts recording the network connects of container (from
// now on).
func watchConnects(t *testing.T, dc *client.Client, container string) *connectWatch {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w := &connectWatch{at: map[string]time.Time{}}
	// The filter "container" does not match network events: compare below.
	f := client.Filters{}.Add("type", "network").Add("event", "connect")
	res := dc.Events(ctx, client.EventsListOptions{Filters: f})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case err := <-res.Err:
				_ = err // the stream ended (the test is over)
				return
			case m := <-res.Messages:
				if m.Actor.Attributes["container"] != container {
					continue
				}
				w.mu.Lock()
				if _, ok := w.at[m.Actor.Attributes["name"]]; !ok {
					w.at[m.Actor.Attributes["name"]] = time.Unix(0, m.TimeNano)
				}
				w.mu.Unlock()
			}
		}
	}()
	return w
}

// when returns when the container was attached to network, waiting up to
// wait for the event.
func (w *connectWatch) when(network string, wait time.Duration) (time.Time, bool) {
	deadline := time.Now().Add(wait)
	for {
		w.mu.Lock()
		at, ok := w.at[network]
		w.mu.Unlock()
		if ok || time.Now().After(deadline) {
			return at, ok
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// pollReady polls /readyz of the server at base until it says ok and the
// container self is in every network of want. It fails when /readyz said ok
// before Docker had attached self to all of them: a network seen before the
// request counts as attached, any other needs a connect event older than
// the answer (reading the networks after the answer would hide a server
// that says ok just before it attaches).
func pollReady(t *testing.T, base string, dc *client.Client, self string, w *connectWatch, start time.Time, limit time.Duration,
	logs *syncBuffer, want ...string) (attachedAt, readyAt time.Duration) {
	t.Helper()
	seenMissing := map[string]bool{}
	for attachedAt == 0 || readyAt == 0 {
		if time.Since(start) > limit {
			t.Fatalf("not ready: attached after %v, ready after %v; log:\n%s", attachedAt, readyAt, logs.String())
		}
		nets := selfNetworks(t, dc, self)
		var missing []string
		for _, n := range want {
			if _, ok := nets[n]; !ok {
				missing = append(missing, n)
				seenMissing[n] = true
			}
		}
		res, err := http.Get(base + "/readyz")
		if err != nil {
			t.Fatal(err)
		}
		answered := time.Now()
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode == 200 {
			for _, n := range missing {
				if at, ok := w.when(n, 3*time.Second); !ok || !at.Before(answered) {
					t.Fatalf("/readyz ok before network %s was attached (attached: %v at %v, answer at %v): %v\nlog:\n%s",
						n, ok, at.Format(time.StampMicro), answered.Format(time.StampMicro), nets, logs.String())
				}
			}
			if readyAt == 0 {
				readyAt = time.Since(start)
			}
		} else if !strings.Contains(string(body), "edge starting") {
			t.Fatalf("/readyz: %d %s", res.StatusCode, body)
		}
		if len(missing) == 0 && attachedAt == 0 {
			attachedAt = time.Since(start)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The watch itself works: every network attached meanwhile has its event.
	for n := range seenMissing {
		if _, ok := w.when(n, 3*time.Second); !ok {
			t.Fatalf("no connect event for %s", n)
		}
	}
	return attachedAt, readyAt
}

// faultyDocker is a Docker socket in front of the real one that answers
// requests with 500 while fail says so: an engine that does not answer
// yet, right after a restart.
func faultyDocker(t *testing.T, fail func(r *http.Request) bool) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	p := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "docker"})
	p.FlushInterval = -1
	p.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", dockerSock)
	}}
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail(r) {
			http.Error(w, `{"message":"engine busy (test)"}`, http.StatusInternalServerError)
			return
		}
		p.ServeHTTP(w, r)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "unix://" + sock
}

// edgeReadyScenario is TestEdgeNetworksAtStart in short: services in
// project networks, routes to them stored with the entrance Edge, and a
// restart of the server in "the container" self, through the Docker
// address dockerHost.
type edgeReadyScenario struct {
	dc    *client.Client
	self  string
	hs    *handlers
	url   string
	logs  *syncBuffer
	watch *connectWatch
	start time.Time
}

// edgeTestServiceIn is edgeTestService with the service in network nw only
// (not the default network of its project).
func edgeTestServiceIn(t *testing.T, c *client.Client, project, nw, body string) {
	t.Helper()
	ctx := context.Background()
	if _, err := c.NetworkCreate(ctx, nw, client.NetworkCreateOptions{Labels: map[string]string{"com.docker.compose.project": project}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.NetworkRemove(context.Background(), nw, client.NetworkRemoveOptions{}) })
	res, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: project + "-web-1",
		Config: &container.Config{Image: "busybox:1.37", Labels: map[string]string{"com.docker.compose.project": project,
			"com.docker.compose.service": "web"},
			Cmd: []string{"sh", "-c", "mkdir -p /www && echo " + body + " > /www/index.html && exec httpd -f -p 8080 -h /www"}},
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{nw: {}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = c.ContainerRemove(context.Background(), res.ID, client.ContainerRemoveOptions{Force: true})
	})
	if _, err := c.ContainerStart(ctx, res.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
}

// startEdgeReadyScenario stores routes (hostname → project) on a first
// server, then starts the second one with the Docker address dockerHost
// ("" for the real socket) in a new container named selfName.
func startEdgeReadyScenario(t *testing.T, dc *client.Client, selfName string, routesTo map[string]string,
	dockerHost func(self string) string) *edgeReadyScenario {
	t.Helper()
	ctx := context.Background()
	res, err := dc.ContainerCreate(ctx, client.ContainerCreateOptions{Name: selfName,
		Config: &container.Config{Image: "busybox:1.37", Cmd: []string{"sleep", "3600"}}})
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
	for host, project := range routesTo {
		route := map[string]any{"environmentId": "env-local", "kind": "http", "hostname": host, "tls": "none",
			"target": map[string]any{"kind": "service", "project": project, "service": "web", "port": 8080}}
		if code := admin.do("POST", "/proxy/routes", route, nil); code != 201 {
			t.Fatalf("route %s: %d", host, code)
		}
	}

	s := &edgeReadyScenario{dc: dc, self: self, logs: &syncBuffer{}}
	o := e1.h.opts
	reg := docker.NewRegistry()
	t.Cleanup(reg.Close)
	if err := reg.AddLocal("env-local", dockerHost(self)); err != nil {
		t.Fatal(err)
	}
	o.Docker = reg
	bg, cancel := context.WithCancel(context.Background())
	o.Background = bg
	o.Logger = slog.New(slog.NewTextHandler(s.logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	o.Edge.SelfContainer = self
	o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:"+strconv.Itoa(edgeFreePort(t)), "127.0.0.1:"+strconv.Itoa(edgeFreePort(t))
	o.Edge.ReadyTimeout = 30 * time.Second
	s.watch = watchConnects(t, dc, self)
	s.start = time.Now()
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
	s.hs, s.url = hs, srv.URL
	return s
}

// busyFor returns a fault of faultyDocker: requests that match answer 500
// during d after the first matching one.
func busyFor(d time.Duration, match func(r *http.Request) bool) func(r *http.Request) bool {
	var mu sync.Mutex
	var until time.Time
	return func(r *http.Request) bool {
		if !match(r) {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		if until.IsZero() {
			until = time.Now().Add(d)
		}
		return time.Now().Before(until)
	}
}

// TestEdgeReadyWaitsForOwnContainer: when the engine does not answer about
// the own container yet, the first round of Edge cannot attach the
// networks. It must not make the server ready, and it must be tried again
// soon, not only after the interval (an hour here).
func TestEdgeReadyWaitsForOwnContainer(t *testing.T) {
	dc := dockerClient(t)
	relay, nwRelay := edgeTestService(t, dc, "c10nr-relay", "relay-ok")
	const busy = 1500 * time.Millisecond
	s := startEdgeReadyScenario(t, dc, "c10nr-self", map[string]string{"relay.nr.test": relay}, func(self string) string {
		return faultyDocker(t, busyFor(busy, func(r *http.Request) bool {
			return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/"+self+"/json")
		}))
	})
	attachedAt, readyAt := pollReady(t, s.url, dc, s.self, s.watch, s.start, 20*time.Second, s.logs, nwRelay)
	t.Logf("network attached after %v, /readyz ok after %v", attachedAt, readyAt)
	if readyAt < busy {
		t.Fatalf("ready after %v, while the engine was busy", readyAt)
	}
	if readyAt > busy+5*time.Second {
		t.Fatalf("ready only after %v: the incomplete round was not tried again soon", readyAt)
	}
	if lg := s.logs.String(); !strings.Contains(lg, "first round incomplete, retrying") || !strings.Contains(lg, "first round done, ready") {
		t.Fatalf("log:\n%s", lg)
	}
}

// TestEdgeReadyWaitsForTargets: when the engine cannot list the containers
// yet, the network of a target is only guessed (<project>_default). A
// service in another network then looks like a gone network; the round
// must count as incomplete and be tried again until the real network is
// known and attached.
func TestEdgeReadyWaitsForTargets(t *testing.T) {
	dc := dockerClient(t)
	const project, nw = "c10nr-api", "c10nr-api_backend"
	edgeTestServiceIn(t, dc, project, nw, "api-ok")
	const busy = 1500 * time.Millisecond
	s := startEdgeReadyScenario(t, dc, "c10nr-self2", map[string]string{"api.nr.test": project}, func(string) string {
		return faultyDocker(t, busyFor(busy, func(r *http.Request) bool {
			return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/json")
		}))
	})
	attachedAt, readyAt := pollReady(t, s.url, dc, s.self, s.watch, s.start, 20*time.Second, s.logs, nw)
	t.Logf("network attached after %v, /readyz ok after %v", attachedAt, readyAt)
	if readyAt > busy+5*time.Second {
		t.Fatalf("ready only after %v: the incomplete round was not tried again soon", readyAt)
	}
	// The route works right after ready.
	port := portOf(s.hs.opts.Edge.HTTPAddr)
	ec := newEdgeClient(t, "127.0.0.1", port, nil)
	if code, body, err := ec.tryGet("http://api.nr.test/"); err != nil || code != 200 || !strings.Contains(body, "api-ok") {
		t.Fatalf("route right after ready: %d %q %v", code, body, err)
	}
}

// TestEdgeRoundWithoutDatabase: a round that cannot read the database is
// incomplete and changes nothing; before, the entrance read as "none" and
// the round stopped Edge.
func TestEdgeRoundWithoutDatabase(t *testing.T) {
	e := newEnvWith(t, func(o *Options) {
		o.Gateway.Interval, o.Edge.Interval = -1, time.Hour
		o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:"+strconv.Itoa(edgeFreePort(t)), "127.0.0.1:"+strconv.Itoa(edgeFreePort(t))
		o.Edge.ServerIPs = []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	})
	h := e.h
	ctx := withActor(context.Background(), actor{Type: "system", Name: "edge"})
	waitFor(t, h.ready.ok)
	// The entrance is set directly (no kick): the loop of Edge stays idle.
	if err := h.opts.Store.SetSetting(ctx, settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}
	if err := h.edgeRound(ctx); err != nil {
		t.Fatalf("round: %v", err)
	}
	active := func() bool {
		h.edge.mu.Lock()
		defer h.edge.mu.Unlock()
		return h.edge.active
	}
	if !active() {
		t.Fatal("edge not active")
	}
	_ = h.opts.Store.Close()
	if err := h.edgeRound(ctx); err == nil {
		t.Fatal("round without database counted as complete")
	}
	if !active() {
		t.Fatal("a round without database stopped Edge")
	}
	if hp, _ := h.edge.srv.Ports(); hp == 0 {
		t.Fatal("edge no longer listening")
	}
}

// TestJoinFailedForGood: only failures that another try does not change
// leave a network out of the first round; the rest keep it incomplete.
func TestJoinFailedForGood(t *testing.T) {
	for _, c := range []struct {
		err  error
		good bool
	}{
		{fmt.Errorf("network x not found: %w", cerrdefs.ErrNotFound), true},
		{cerrdefs.ErrInvalidArgument, true},
		{cerrdefs.ErrPermissionDenied, true},
		{cerrdefs.ErrUnavailable, false},
		{cerrdefs.ErrInternal, false},
		{context.DeadlineExceeded, false},
		{errors.New("connection refused"), false},
	} {
		if got := joinFailedForGood(c.err); got != c.good {
			t.Errorf("%v: %v, want %v", c.err, got, c.good)
		}
	}
}
