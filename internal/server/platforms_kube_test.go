package server

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/streaming/pkg/httpstream"
	"k8s.io/streaming/pkg/httpstream/spdy"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/kube"
	"github.com/callmetechie/con10er/internal/store"
)

// fakeCluster is a small Kubernetes API: discovery, objects stored by
// server-side apply, a ready pod of the Edge agent once its Deployment
// exists, and the port forward of that pod, behind which runs the real
// kube-proxy of the agent (agent.KubeProxy) with a lookup instead of the
// cluster DNS.
type fakeCluster struct {
	mu      sync.Mutex
	objects map[string]map[string]any // API path → object
	proxy   *agent.KubeProxy
	applied int
}

func (f *fakeCluster) handler() http.Handler {
	resources := map[string]string{
		"/api/v1":                    `[{"name":"namespaces","namespaced":false,"kind":"Namespace"},{"name":"services","namespaced":true,"kind":"Service"},{"name":"secrets","namespaced":true,"kind":"Secret"},{"name":"serviceaccounts","namespaced":true,"kind":"ServiceAccount"},{"name":"pods","namespaced":true,"kind":"Pod"}]`,
		"/apis/apps/v1":              `[{"name":"deployments","namespaced":true,"kind":"Deployment"}]`,
		"/apis/networking.k8s.io/v1": `[{"name":"networkpolicies","namespaced":true,"kind":"NetworkPolicy"}]`,
	}
	notFound := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer kube-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		p := r.URL.Path
		if list, ok := resources[p]; ok {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"kind":"APIResourceList","groupVersion":"`+strings.TrimPrefix(strings.TrimPrefix(p, "/apis/"), "/api/")+`","resources":`+list+`}`)
			return
		}
		if p == "/api/v1/namespaces/con10er-system/pods" {
			w.Header().Set("Content-Type", "application/json")
			f.mu.Lock()
			_, deployed := f.objects["/apis/apps/v1/namespaces/con10er-system/deployments/con10er-agent"]
			f.mu.Unlock()
			items := ""
			if deployed {
				items = `{"metadata":{"name":"con10er-agent-abc","namespace":"con10er-system"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}}`
			}
			_, _ = io.WriteString(w, `{"kind":"PodList","apiVersion":"v1","metadata":{},"items":[`+items+`]}`)
			return
		}
		if p == "/api/v1/namespaces/con10er-system/pods/con10er-agent-abc/portforward" {
			f.portForward(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			f.mu.Lock()
			o, ok := f.objects[p]
			f.mu.Unlock()
			if !ok {
				notFound(w)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(o)
		case http.MethodPatch:
			var o map[string]any
			if err := json.NewDecoder(r.Body).Decode(&o); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.URL.Query().Get("dryRun") == "" {
				if strings.Contains(p, "/deployments/") {
					o["status"] = map[string]any{"readyReplicas": 1, "replicas": 1}
				}
				f.mu.Lock()
				f.objects[p] = o
				f.applied++
				f.mu.Unlock()
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(o)
		default:
			notFound(w)
		}
	})
}

// portForward answers like the kubelet: the data stream of port 8443 goes
// to the kube-proxy of the agent.
func (f *fakeCluster) portForward(w http.ResponseWriter, r *http.Request) {
	if _, err := httpstream.Handshake(r, w, []string{"portforward.k8s.io"}); err != nil {
		return
	}
	streams := make(chan httpstream.Stream, 4)
	conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(s httpstream.Stream, _ <-chan struct{}) error {
		streams <- s
		return nil
	})
	if conn == nil {
		return
	}
	defer func() { _ = conn.Close() }()
	for s := range streams {
		if s.Headers().Get(corev1.StreamType) != corev1.StreamTypeData {
			continue
		}
		// Serve the proxy stream of the agent on this stream.
		a, b := net.Pipe()
		srv := &http.Server{Handler: f.proxy, ReadHeaderTimeout: 5 * time.Second}
		l := &oneConnListener{c: a, done: make(chan struct{})}
		go func() { _ = srv.Serve(l) }()
		go func() { _, _ = io.Copy(b, s); _ = b.Close() }()
		_, _ = io.Copy(s, b)
		_ = s.Close()
		<-conn.CloseChan()
		return
	}
}

type oneConnListener struct {
	c    net.Conn
	once sync.Once
	done chan struct{}
}

func (l *oneConnListener) Accept() (net.Conn, error) {
	var c net.Conn
	l.once.Do(func() { c = l.c })
	if c != nil {
		return c, nil
	}
	<-l.done
	return nil, net.ErrClosed
}
func (l *oneConnListener) Close() error   { return nil }
func (l *oneConnListener) Addr() net.Addr { return &net.TCPAddr{} }

// TestPlatformsKubernetes: with CON10ER Edge as entrance a route to a
// Service of a cluster deploys the Edge agent (Namespace, Secret,
// Deployment, NetworkPolicy by server-side apply) and Edge answers the
// hostname through the port forward and the proxy stream; the host list
// shows the deployment, and the GateControl gateway is not offered.
func TestPlatformsKubernetes(t *testing.T) {
	// The "Service" dms.kanzlei.svc:8080 is a local HTTP server.
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "dms-ok")
	}))
	defer web.Close()
	webPort := web.Listener.Addr().(*net.TCPAddr).Port
	f := &fakeCluster{objects: map[string]map[string]any{
		"/api/v1/namespaces/kanzlei/services/dms": {"apiVersion": "v1", "kind": "Service", "metadata": map[string]any{"name": "dms", "namespace": "kanzlei"},
			"spec": map[string]any{"selector": map[string]any{"app": "dms"}, "ports": []any{map[string]any{"port": 8080, "targetPort": "http", "protocol": "TCP"}}}},
		"/api/v1/namespaces/kanzlei/services/headless": {"apiVersion": "v1", "kind": "Service", "metadata": map[string]any{"name": "headless", "namespace": "kanzlei"},
			"spec": map[string]any{"ports": []any{map[string]any{"port": 80}}}},
	}}
	var tokenSeen string
	f.proxy = &agent.KubeProxy{Lookup: func(_ context.Context, ns, svc string) (netip.Addr, error) {
		if ns == "kanzlei" && svc == "dms" {
			return netip.MustParseAddr("127.0.0.1"), nil
		}
		return netip.Addr{}, io.EOF
	}, Dial: func(ctx context.Context, addr string) (net.Conn, error) {
		if addr != "127.0.0.1:8080" {
			return nil, io.EOF
		}
		var d net.Dialer
		return d.DialContext(ctx, "tcp", "127.0.0.1:"+strconv.Itoa(webPort))
	}}
	srv := httptest.NewUnstartedServer(f.handler())
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()

	httpPort := edgeFreePort(t)
	e := newEnvWith(t, func(o *Options) {
		o.Gateway.Interval, o.Edge.Interval = -1, 200*time.Millisecond
		o.Edge.HTTPAddr, o.Edge.HTTPSAddr = "127.0.0.1:"+strconv.Itoa(httpPort), "127.0.0.1:"+strconv.Itoa(edgeFreePort(t))
		o.Edge.ServerIPs = []netip.Addr{netip.MustParseAddr("127.0.0.1")}
		o.Edge.KubeAgentImage = "ghcr.io/callmetechie/con10er-agent:test"
	})
	ctx := context.Background()
	creds := kube.Credentials{Server: srv.URL, Token: "kube-token", CA: pemCert(srv.Certificate().Raw)}
	sealed, err := sealKube(e.h.opts.Secrets, "env-k3s", creds)
	if err != nil {
		t.Fatal(err)
	}
	env := store.Environment{ID: "env-k3s", Name: "kw-k3s", Kind: environmentKubernetes, Runtime: "kubernetes", RuntimeVersion: "v1.31.4+k3s1",
		DockerHost: srv.URL, TLS: sealed, CreatedAt: time.Now()}
	if err := e.db.CreateEnvironment(ctx, env); err != nil {
		t.Fatal(err)
	}
	// The secret of the agent: the proxy reads it like from its volume.
	f.proxy.TokenFile = t.TempDir() + "/token"
	admin := e.admin()
	if code := admin.do("PUT", "/ingress", api.IngressInput{Mode: "edge"}, nil); code != 200 {
		t.Fatalf("switch: %d", code)
	}
	for _, svc := range []string{"dms", "headless"} {
		route := map[string]any{"environmentId": env.ID, "kind": "http", "hostname": svc + ".kanzlei.test", "tls": "none",
			"target": map[string]any{"kind": "service", "project": "kanzlei", "service": svc, "port": 8080}}
		if code := admin.do("POST", "/proxy/routes", route, nil); code != 201 {
			t.Fatalf("route %s: %d", svc, code)
		}
	}
	// Wait for the deployment, then hand the proxy the token of the Secret.
	waitFor(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		sec, ok := f.objects["/api/v1/namespaces/con10er-system/secrets/con10er-agent"]
		if _, np := f.objects["/apis/networking.k8s.io/v1/namespaces/con10er-system/networkpolicies/con10er-agent"]; !ok || !np {
			return false
		}
		tokenSeen, _ = sec["stringData"].(map[string]any)["token"].(string)
		return tokenSeen != ""
	})
	f.proxy.Token = tokenSeen
	f.mu.Lock()
	for _, want := range []string{"/api/v1/namespaces/con10er-system", "/apis/apps/v1/namespaces/con10er-system/deployments/con10er-agent",
		"/apis/networking.k8s.io/v1/namespaces/con10er-system/networkpolicies/con10er-agent"} {
		if _, ok := f.objects[want]; !ok {
			t.Errorf("%s not applied", want)
		}
	}
	dep, _ := json.Marshal(f.objects["/apis/apps/v1/namespaces/con10er-system/deployments/con10er-agent"])
	np, _ := json.Marshal(f.objects["/apis/networking.k8s.io/v1/namespaces/con10er-system/networkpolicies/con10er-agent"])
	f.mu.Unlock()
	if !strings.Contains(string(dep), "ghcr.io/callmetechie/con10er-agent:test") || strings.Contains(string(dep), tokenSeen) {
		t.Fatalf("deployment %s", dep)
	}
	if !strings.Contains(string(np), `"kubernetes.io/metadata.name":"kanzlei"`) || !strings.Contains(string(np), `"port":"http"`) {
		t.Fatalf("network policy %s", np)
	}

	ec := newEdgeClient(t, "127.0.0.1", httpPort, nil)
	deadline := time.Now().Add(15 * time.Second)
	for {
		// The Edge listener comes up asynchronously after the switch.
		code, body, err := ec.tryGet("http://dms.kanzlei.test/")
		if err == nil && code == 200 && body == "dms-ok" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("through the cluster: %d %q %v", code, body, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	// Further rounds do not apply again while nothing changed.
	f.mu.Lock()
	applied := f.applied
	f.mu.Unlock()
	time.Sleep(600 * time.Millisecond)
	f.mu.Lock()
	if f.applied != applied {
		t.Errorf("applied again: %d → %d", applied, f.applied)
	}
	f.mu.Unlock()

	var list []api.ProxyRoute
	if code := admin.do("GET", "/proxy/routes?environmentId="+env.ID, nil, &list); code != 200 {
		t.Fatal(code)
	}
	for _, r := range list {
		if r.Hostname == "headless.kanzlei.test" && (r.Problem == nil || !strings.Contains(*r.Problem, "Selector")) {
			t.Errorf("headless route problem: %v", r.Problem)
		}
	}
	var ing api.Ingress
	if code := admin.do("GET", "/ingress", nil, &ing); code != 200 {
		t.Fatal(code)
	}
	ok := false
	for _, h := range ing.Hosts {
		if h.EnvironmentId == env.ID {
			k := h.Kubernetes
			ok = h.State == "edge_kubernetes" && k != nil && k.Namespace == "con10er-system" && deref(k.Ready) == 1 && deref(k.NetworkPolicy) &&
				deref(k.PolicyTargets) == 1
			if !ok {
				t.Fatalf("host %+v %+v", h, k)
			}
		}
	}
	if !ok {
		t.Fatal("cluster missing in /ingress")
	}
	var gw api.GatewayDetail
	admin.do("GET", "/environments/"+env.ID+"/gateway", nil, &gw)
	if gw.Gateway.Supported {
		t.Error("GateControl gateway offered for Kubernetes")
	}
}
