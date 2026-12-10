package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

type testPKI struct {
	caPEM, clientCert, clientKey string
	serverTLS                    *tls.Config
}

// newTestPKI creates a CA, a server certificate for 127.0.0.1 and a client
// certificate, as for dockerd --tlsverify.
func newTestPKI(t *testing.T) testPKI {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "docker-ca"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	issue := func(serial int64, cn string, server bool) (certPEM, keyPEM string) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour),
			NotAfter: time.Now().Add(24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		if server {
			tpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			tpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, caCert, &k.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		kb, _ := x509.MarshalECPrivateKey(k)
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
			string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
	}
	sc, sk := issue(2, "daemon", true)
	cc, ck := issue(3, "con10er", false)
	pair, err := tls.X509KeyPair([]byte(sc), []byte(sk))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return testPKI{
		caPEM:      string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})),
		clientCert: cc, clientKey: ck,
		serverTLS: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair},
			ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert},
	}
}

// fakeEngine answers the parts of the Docker API the connection test uses.
func fakeEngine(podman bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.41")
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		if i := strings.Index(p[1:], "/"); strings.HasPrefix(p, "/v1.") && i > 0 {
			p = p[i+1:]
		}
		switch p {
		case "/_ping":
			_, _ = w.Write([]byte("OK"))
		case "/version":
			v := map[string]any{"Version": "27.4.1", "ApiVersion": "1.47", "Os": "linux", "Arch": "amd64",
				"Platform": map[string]string{"Name": "Docker Engine - Community"}, "Components": []map[string]string{{"Name": "Engine", "Version": "27.4.1"}}}
			if podman {
				v = map[string]any{"Version": "5.3.1", "ApiVersion": "1.41", "Os": "linux", "Arch": "amd64",
					"Platform": map[string]string{"Name": "linux/amd64/fedora-41"}, "Components": []map[string]string{{"Name": "Podman Engine", "Version": "5.3.1"}}}
			}
			_ = json.NewEncoder(w).Encode(v)
		case "/info":
			ver := "27.4.1"
			if podman {
				ver = "5.3.1"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Name": "build-vm", "ServerVersion": ver, "Containers": 6, "ContainersRunning": 4,
				"ContainersStopped": 2, "OperatingSystem": "Debian GNU/Linux 12", "NCPU": 4, "MemTotal": 8 << 30, "Architecture": "x86_64"})
		default:
			http.NotFound(w, r)
		}
	})
}

func TestTCPEnvironment(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	pk := newTestPKI(t)
	srv := httptest.NewUnstartedServer(fakeEngine(true))
	srv.TLS = pk.serverTLS
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	host, portS, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	port, _ := strconv.Atoi(portS)
	good := &api.EnvironmentTLS{Ca: pk.caPEM, Cert: pk.clientCert, Key: pk.clientKey}

	// Connection test: Podman is detected through the Docker-compatible API.
	var res api.EnvironmentConnectionTestResult
	if code := admin.do("POST", "/environment-connection-tests", api.EnvironmentConnectionTest{Connection: "tcp-tls", Host: &host, Port: &port, Tls: good}, &res); code != 200 || !res.Ok {
		t.Fatalf("test: %d %+v", code, res)
	}
	if *res.Runtime != api.EnvironmentRuntimePodman || *res.Version != "5.3.1" || *res.Containers != 6 || res.ClientCertExpiresAt == nil {
		t.Fatalf("probe: %+v", res)
	}

	// A wrong CA fails with a readable message.
	other := newTestPKI(t)
	bad := &api.EnvironmentTLS{Ca: other.caPEM, Cert: pk.clientCert, Key: pk.clientKey}
	res = api.EnvironmentConnectionTestResult{}
	admin.do("POST", "/environment-connection-tests", api.EnvironmentConnectionTest{Connection: "tcp-tls", Host: &host, Port: &port, Tls: bad}, &res)
	if res.Ok || res.Message == nil || !strings.Contains(*res.Message, "CA") {
		t.Fatalf("wrong CA: %+v", res)
	}
	// Mismatching key is caught before dialing.
	res = api.EnvironmentConnectionTestResult{}
	admin.do("POST", "/environment-connection-tests", api.EnvironmentConnectionTest{Connection: "tcp-tls", Host: &host, Port: &port,
		Tls: &api.EnvironmentTLS{Ca: pk.caPEM, Cert: pk.clientCert, Key: other.clientKey}}, &res)
	if res.Ok || res.Message == nil {
		t.Fatalf("key mismatch: %+v", res)
	}

	// Creating fails when the engine is not reachable and stores nothing.
	conn := api.CreateEnvironmentRequestConnectionTcpTls
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "broken", Connection: &conn, Host: &host, Port: &port, Tls: bad}, nil); code != 502 {
		t.Fatalf("create broken: %d", code)
	}

	labels := []string{"env=ci"}
	var env api.Environment
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "build-vm", Connection: &conn, Host: &host, Port: &port,
		Tls: good, Location: ptr("Nürnberg"), Labels: &labels}, &env); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if env.Kind != api.EnvironmentKindTcp || env.Status != api.EnvironmentStatusOnline || *env.Runtime != api.EnvironmentRuntimePodman ||
		*env.Connection != api.EnvironmentConnectionTcpTls || *env.Endpoint != net.JoinHostPort(host, portS) || *env.Location != "Nürnberg" ||
		*env.Primary || env.CertificateExpiresAt == nil {
		t.Fatalf("env: %+v", env)
	}
	if slices.Contains(*env.Features, api.EnvironmentFeatureHostStats) || !slices.Contains(*env.Features, api.EnvironmentFeatureStacks) {
		t.Fatalf("features: %v", *env.Features)
	}
	// The TLS material is stored sealed.
	stored, err := e.db.GetEnvironment(context.Background(), env.Id)
	if err != nil || len(stored.TLS) == 0 || strings.Contains(string(stored.TLS), "PRIVATE KEY") || strings.Contains(string(stored.TLS), "BEGIN") {
		t.Fatalf("stored tls: %v %q", err, stored.TLS)
	}
	// Compose gets a private socket that forwards through TLS.
	dh, err := e.h.dockerHostFor(stored)
	if err != nil || !strings.HasPrefix(dh, "unix://") {
		t.Fatalf("docker host: %q %v", dh, err)
	}
	c, err := (&http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", strings.TrimPrefix(dh, "unix://"))
	}}}).Get("http://engine/_ping")
	if err != nil || c.StatusCode != 200 {
		t.Fatalf("proxy ping: %v", err)
	}
	_ = c.Body.Close()

	// Retesting with the stored material works without sending it again.
	res = api.EnvironmentConnectionTestResult{}
	if admin.do("POST", "/environment-connection-tests", api.EnvironmentConnectionTest{Connection: "tcp-tls", Host: &host, Port: &port, EnvironmentId: &env.Id}, &res); !res.Ok {
		t.Fatalf("retest: %+v", res)
	}
	// Changing the certificates is tested first.
	if code := admin.do("PATCH", "/environments/"+env.Id, api.UpdateEnvironmentRequest{Tls: bad}, nil); code != 502 {
		t.Fatalf("update bad: %d", code)
	}
	if code := admin.do("PATCH", "/environments/"+env.Id, api.UpdateEnvironmentRequest{Tls: good}, nil); code != 200 {
		t.Fatalf("update good: %d", code)
	}
	// The host terminal belongs to agents.
	if code := admin.do("PATCH", "/environments/"+env.Id, api.UpdateEnvironmentRequest{HostShellEnabled: ptr(true)}, nil); code != 409 {
		t.Fatalf("host shell: %d", code)
	}
	// Viewers cannot test connections.
	viewer := e.userWithRole(admin, "viewer", auth.RoleViewer)
	if code := viewer.do("POST", "/environment-connection-tests", api.EnvironmentConnectionTest{Connection: "tcp-tls", Host: &host, Port: &port, EnvironmentId: &env.Id}, nil); code != 403 {
		t.Fatalf("viewer test: %d", code)
	}
	if code := admin.do("DELETE", "/environments/"+env.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if _, err := e.h.opts.Docker.Get(env.Id); err == nil {
		t.Fatal("client still registered")
	}
}

func TestSocketEnvironment(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	dir, err := os.MkdirTemp("", "c10sock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "podman.sock")
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: fakeEngine(true), ReadHeaderTimeout: time.Second}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() { _ = hs.Close() })

	conn := api.CreateEnvironmentRequestConnectionSocket
	missing := filepath.Join(dir, "missing.sock")
	var res api.EnvironmentConnectionTestResult
	admin.do("POST", "/environment-connection-tests", api.EnvironmentConnectionTest{Connection: "socket", Socket: &missing}, &res)
	if res.Ok || res.Message == nil || !strings.Contains(*res.Message, "nicht gefunden") {
		t.Fatalf("missing socket: %+v", res)
	}
	var env api.Environment
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "podman-lab", Connection: &conn, Socket: &sock}, &env); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if env.Kind != api.EnvironmentKindSocket || *env.Runtime != api.EnvironmentRuntimePodman || *env.RuntimeVersion != "5.3.1" ||
		!slices.Contains(*env.Features, api.EnvironmentFeatureHostStats) || *env.Endpoint != sock {
		t.Fatalf("env: %+v", env)
	}
	stored, _ := e.db.GetEnvironment(context.Background(), env.Id)
	if dh, err := e.h.dockerHostFor(stored); err != nil || dh != "unix://"+sock {
		t.Fatalf("docker host: %q %v", dh, err)
	}
	if scanSocketPath(stored) != sock {
		t.Fatalf("scan socket: %q", scanSocketPath(stored))
	}
	// The built-in environment stays; added sockets can go.
	var list []api.Environment
	admin.do("GET", "/environments", nil, &list)
	for _, x := range list {
		if x.Id == e.envID && (!*x.Primary || *x.Connection != api.EnvironmentConnectionSocket) {
			t.Fatalf("local: %+v", x)
		}
	}
	if code := admin.do("DELETE", "/environments/"+e.envID, nil, nil); code != 409 {
		t.Fatalf("delete local: %d", code)
	}
	if code := admin.do("DELETE", "/environments/"+env.Id, nil, nil); code != 204 {
		t.Fatalf("delete socket: %d", code)
	}
}

func TestAgentEnvironmentRuntimeHint(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	rt := api.CreateEnvironmentRequestRuntimePodman
	var env api.Environment
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "podman-agent", Runtime: &rt}, &env); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if env.Kind != api.EnvironmentKindAgent || *env.Runtime != api.EnvironmentRuntimePodman || *env.Connection != api.EnvironmentConnectionAgent {
		t.Fatalf("env: %+v", env)
	}
	var en api.Enrollment
	if code := admin.do("POST", "/environments/"+env.Id+"/enrollment?runtime=podman", nil, &en); code != 201 {
		t.Fatalf("enroll: %d", code)
	}
	if !strings.HasPrefix(en.Command, "podman run") || !strings.Contains(en.Command, "/run/podman/podman.sock:/var/run/docker.sock") {
		t.Fatalf("command: %s", en.Command)
	}
}

// TestPodmanSocketReal runs against a real Podman API socket when one is there
// (podman system service). It checks that the server lists containers and
// detects the runtime through Podman's Docker-compatible API.
func TestPodmanSocketReal(t *testing.T) {
	sock := "/run/podman/podman.sock"
	if _, err := os.Stat(sock); err != nil {
		t.Skip("no Podman socket")
	}
	e := newEnv(t)
	admin := e.admin()
	conn := api.CreateEnvironmentRequestConnectionSocket
	var env api.Environment
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "podman", Connection: &conn, Socket: &sock}, &env); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if *env.Runtime != api.EnvironmentRuntimePodman || env.Status != api.EnvironmentStatusOnline {
		t.Fatalf("env: %+v", env)
	}
	var cs []api.ContainerSummary
	if code := admin.do("GET", "/environments/"+env.Id+"/containers", nil, &cs); code != 200 {
		t.Fatalf("containers: %d", code)
	}
	var st store.Environment
	if st, _ = e.db.GetEnvironment(context.Background(), env.Id); st.Runtime != "podman" {
		t.Fatalf("stored runtime: %q", st.Runtime)
	}
	// The assistant's tools go through the same handlers.
	_, token := e.assistantBot(admin, "bot", auth.RoleAssistant)
	envs := e.mcpTool(token, "list_environments", map[string]any{})
	if envs.IsError || !strings.Contains(envs.Content[0].Text, `"runtime":"podman"`) {
		t.Fatalf("list_environments: %+v", envs)
	}
	if r := e.mcpTool(token, "list_containers", map[string]any{"environmentId": env.Id}); r.IsError {
		t.Fatalf("list_containers: %+v", r)
	}
}
