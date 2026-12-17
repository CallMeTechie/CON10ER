package agent

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/edgeproxy"
)

// KubeProxyCommand runs the agent as the proxy of CON10ER Edge inside a
// Kubernetes cluster (M31): `con10er-agent kube-proxy`. CON10ER deploys it
// as Deployment con10er-agent in the namespace con10er-system and reaches it
// through a port forward of the Kubernetes API; it needs neither Docker nor
// an enrollment and serves nothing but the proxy stream.
const KubeProxyCommand = "kube-proxy"

// KubeProxyPort is the port of the proxy in its pod.
const KubeProxyPort = 8443

// KubeProxyTokenFile is where the shared token is mounted (Secret
// con10er-agent).
const KubeProxyTokenFile = "/var/run/secrets/con10er/token" //nolint:gosec // a path, not a credential

// KubeProxy serves the proxy stream to Services of the cluster.
type KubeProxy struct {
	// TokenFile holds the shared token; it is read on every request so that
	// a new token (a changed Secret) works without a restart.
	TokenFile string
	// Token replaces TokenFile (tests).
	Token    string
	Resolver *net.Resolver
	// Lookup replaces the cluster DNS (tests).
	Lookup func(ctx context.Context, namespace, service string) (netip.Addr, error)
	// Dial replaces the dialer (tests).
	Dial func(ctx context.Context, addr string) (net.Conn, error)
	Log  *slog.Logger
}

func (p *KubeProxy) token() string {
	if p.Token != "" {
		return p.Token
	}
	b, err := os.ReadFile(p.TokenFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// ServeHTTP answers the proxy stream (and /healthz).
func (p *KubeProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	log := p.Log
	if log == nil {
		log = slog.Default()
	}
	if r.URL.Path == "/healthz" {
		_, _ = w.Write([]byte("ok\n"))
		return
	}
	if r.Method != http.MethodGet || r.URL.Path != edgeproxy.Path {
		http.NotFound(w, r)
		return
	}
	want := p.token()
	if want == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get(edgeproxy.HeaderToken)), []byte(want)) != 1 {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}
	if r.Header.Get(edgeproxy.HeaderProtocol) != strconv.Itoa(edgeproxy.ProtocolVersion) || r.Header.Get("Upgrade") != edgeproxy.Upgrade {
		http.Error(w, "proxy stream protocol "+strconv.Itoa(edgeproxy.ProtocolVersion)+" required", http.StatusUpgradeRequired)
		return
	}
	req, err := edgeproxy.ParseRequest(r.URL.Query())
	if err == nil && req.Mode != edgeproxy.ModeKubernetes {
		err = errors.New("only Kubernetes services are served here")
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	lookup := p.Lookup
	if lookup == nil {
		lookup = func(ctx context.Context, ns, svc string) (netip.Addr, error) {
			return edgeproxy.ResolveKubeService(ctx, p.Resolver, ns, svc)
		}
	}
	ip, err := lookup(ctx, req.Project, req.Service)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, edgeproxy.ErrTargetBlocked) {
			status = http.StatusForbidden
		}
		log.Warn("edge proxy target", "service", req.Service, "namespace", req.Project, "error", err)
		http.Error(w, err.Error(), status)
		return
	}
	addr := netip.AddrPortFrom(ip, uint16(req.Port)).String() //nolint:gosec // port checked in ParseRequest
	dial := p.Dial
	if dial == nil {
		var d net.Dialer
		dial = func(ctx context.Context, addr string) (net.Conn, error) { return d.DialContext(ctx, "tcp", addr) }
	}
	up, err := dial(ctx, addr)
	if err != nil {
		http.Error(w, "connect: "+err.Error(), http.StatusBadGateway)
		return
	}
	pipeUpgraded(w, up)
}

// RunKubeProxy listens on addr until ctx ends. The pod listens on
// 127.0.0.1 only: a port forward of the Kubernetes API reaches it there,
// other pods of the cluster do not.
func RunKubeProxy(ctx context.Context, addr string, p *KubeProxy) error {
	srv := &http.Server{Addr: addr, Handler: p, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
