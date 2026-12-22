package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/secrets"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// Direct connections (M20): further Unix sockets on this server and Docker
// TCP with TLS. Both end in a Docker client in docker.Registry, so every
// feature above it (containers, stacks, files, backups, scans, the assistant
// and MCP tools) works on them through the same code paths as on agents.

func tlsAAD(envID string) string { return "environment-tls/" + envID }

func sealTLS(box *secrets.Box, envID string, b runtimes.TLSBundle) ([]byte, error) {
	if box == nil {
		return nil, errors.New("secret key not configured")
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	return box.Seal(raw, tlsAAD(envID)), nil
}

func openTLS(box *secrets.Box, envID string, sealed []byte) (runtimes.TLSBundle, error) {
	var b runtimes.TLSBundle
	if box == nil {
		return b, errors.New("secret key not configured")
	}
	if len(sealed) == 0 {
		return b, errors.New("no TLS material stored")
	}
	raw, err := box.Open(sealed, tlsAAD(envID))
	if err != nil {
		return b, fmt.Errorf("TLS material cannot be decrypted (wrong CON10ER_SECRET_KEY?): %w", err)
	}
	err = json.Unmarshal(raw, &b)
	return b, err
}

// tcpDialer returns the TLS dial function for a "tcp://host:port" address.
func tcpDialer(dockerHost string, b runtimes.TLSBundle) (func(ctx context.Context) (net.Conn, error), error) {
	addr := strings.TrimPrefix(dockerHost, "tcp://")
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	cfg, err := b.Config(host)
	if err != nil {
		return nil, err
	}
	return runtimes.TLSDialer(addr, cfg), nil
}

// connectDirect registers the Docker client of a socket or TCP environment.
func connectDirect(reg *docker.Registry, box *secrets.Box, e store.Environment) error {
	switch e.Kind {
	case store.EnvironmentSocket:
		return reg.AddLocal(e.ID, e.DockerHost)
	case store.EnvironmentTCP:
		b, err := openTLS(box, e.ID, e.TLS)
		if err != nil {
			return err
		}
		dial, err := tcpDialer(e.DockerHost, b)
		if err != nil {
			return err
		}
		return reg.AddRemote(e.ID, dial)
	}
	return nil
}

// RegisterDirectEnvironments creates the Docker clients of all socket and TCP
// environments at start. A broken one is logged and stays offline.
func RegisterDirectEnvironments(ctx context.Context, db *store.DB, reg *docker.Registry, box *secrets.Box, log *slog.Logger) error {
	envs, err := db.ListEnvironments(ctx)
	if err != nil {
		return err
	}
	for _, e := range envs {
		if e.Kind != store.EnvironmentSocket && e.Kind != store.EnvironmentTCP {
			continue
		}
		if err := connectDirect(reg, box, e); err != nil {
			log.WarnContext(ctx, "environment not connected", "env", e.ID, "name", e.Name, "error", err)
		}
	}
	return nil
}

// probeClient asks an engine who it is.
func probeClient(ctx context.Context, c *client.Client) (runtimes.Probe, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	v, err := c.ServerVersion(ctx, client.ServerVersionOptions{})
	if err != nil {
		return runtimes.Probe{}, err
	}
	comps := make([]runtimes.Component, 0, len(v.Components))
	for _, cp := range v.Components {
		comps = append(comps, runtimes.Component{Name: cp.Name, Version: cp.Version})
	}
	rt, ver := runtimes.DetectFromVersion(v.Platform.Name, v.Version, comps)
	p := runtimes.Probe{Runtime: rt, Version: ver, APIVersion: v.APIVersion, OS: v.Os, Architecture: v.Arch}
	if info, err := c.Info(ctx, client.InfoOptions{}); err == nil {
		i := info.Info
		p.Hostname, p.Containers, p.RunningCount = i.Name, i.Containers, i.ContainersRunning
		p.SwarmManager = i.Swarm.ControlAvailable
		if p.SwarmManager {
			p.SwarmNodes = i.Swarm.Nodes
		}
		if i.OperatingSystem != "" {
			p.OS = i.OperatingSystem
		}
	}
	if rt == runtimes.Podman && runtimes.OlderThan(ver, runtimes.MinPodmanVersion) {
		p.ComposeWarning = fmt.Sprintf("Podman %s ist älter als %s: docker compose und einige Hilfscontainer funktionieren damit nicht zuverlässig", ver, runtimes.MinPodmanVersion)
	}
	return p, nil
}

// sentence capitalises the first letter of an error message for the UI.
func sentence(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// probeMessage turns a connection error into a German hint.
func probeMessage(err error, conn runtimes.Connection, target string) string {
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case errors.Is(err, runtimes.ErrTLSMaterial):
		return strings.TrimPrefix(msg, runtimes.ErrTLSMaterial.Error()+": ")
	case errors.Is(err, os.ErrNotExist) || strings.Contains(low, "no such file"):
		return "Socket " + target + " nicht gefunden. Läuft der Dienst (z. B. systemctl enable --now podman.socket) und ist der Socket in den CON10ER-Container eingebunden?"
	case errors.Is(err, os.ErrPermission) || strings.Contains(low, "permission denied"):
		return "Keine Berechtigung für " + target + ". Der CON10ER-Prozess braucht Lese- und Schreibrechte auf den Socket."
	case strings.Contains(low, "unknown authority") || strings.Contains(low, "certificate signed by unknown"):
		return "Das Zertifikat des Daemons ist nicht von der angegebenen CA signiert."
	case strings.Contains(low, "certificate is valid for") || strings.Contains(low, "doesn't contain any ip sans") || strings.Contains(low, "not valid for any names"):
		return "Das Zertifikat des Daemons passt nicht zum Host " + target + ". Nutze den Namen oder die IP-Adresse aus dem Zertifikat."
	case strings.Contains(low, "certificate has expired") || strings.Contains(low, "expired certificate"):
		return "Ein Zertifikat ist abgelaufen."
	case strings.Contains(low, "bad certificate") || strings.Contains(low, "certificate required") || strings.Contains(low, "unknown certificate"):
		return "Der Daemon lehnt das Client-Zertifikat ab. Ist es von der CA signiert, der dockerd vertraut (--tlscacert)?"
	case strings.Contains(low, "first record does not look like a tls handshake") || strings.Contains(low, "malformed http response"):
		return "Auf " + target + " antwortet kein TLS-Dienst. Läuft dockerd mit --tlsverify?"
	case errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(low, "connection refused"):
		if conn == runtimes.TCPTLS {
			return "Verbindung zu " + target + " abgelehnt. Läuft dockerd mit -H tcp://0.0.0.0:2376 --tlsverify und ist der Port erreichbar?"
		}
		return "Verbindung zu " + target + " abgelehnt. Läuft der Dienst?"
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(low, "timeout") || strings.Contains(low, "i/o timeout"):
		return "Keine Antwort von " + target + " (Zeitüberschreitung). Firewall oder Adresse prüfen."
	case strings.Contains(low, "no such host"):
		return "Der Host " + target + " ist nicht auflösbar."
	}
	return msg
}

// directSpec is a validated socket or TCP connection.
type directSpec struct {
	conn       runtimes.Connection
	dockerHost string // unix:///… or tcp://host:port
	target     string // for messages
	bundle     runtimes.TLSBundle
	dial       func(ctx context.Context) (net.Conn, error)
}

// parseDirect validates connection parameters. stored is used for a TCP
// environment whose TLS material is not sent again.
func (h *handlers) parseDirect(conn string, socket, host *string, port *int, tlsIn *api.EnvironmentTLS, stored *store.Environment) (directSpec, error) {
	switch runtimes.Connection(conn) {
	case runtimes.Socket:
		if socket == nil {
			return directSpec{}, badRequest("socket fehlt")
		}
		p, err := runtimes.SocketPath(*socket)
		if err != nil {
			return directSpec{}, badRequest(sentence(err.Error()))
		}
		return directSpec{conn: runtimes.Socket, dockerHost: p, target: strings.TrimPrefix(p, "unix://")}, nil
	case runtimes.TCPTLS:
		if host == nil {
			return directSpec{}, badRequest("host fehlt")
		}
		pt := 0
		if port != nil {
			pt = *port
		}
		addr, err := runtimes.TCPAddress(*host, pt)
		if err != nil {
			return directSpec{}, badRequest(sentence(err.Error()))
		}
		var b runtimes.TLSBundle
		switch {
		case tlsIn != nil:
			b = runtimes.TLSBundle{CA: tlsIn.Ca, Cert: tlsIn.Cert, Key: tlsIn.Key}
		case stored != nil && stored.Kind == store.EnvironmentTCP:
			if b, err = openTLS(h.opts.Secrets, stored.ID, stored.TLS); err != nil {
				return directSpec{}, err
			}
		default:
			return directSpec{}, badRequest("CA, Zertifikat und Schlüssel fehlen")
		}
		if len(b.CA)+len(b.Cert)+len(b.Key) > 64<<10 {
			return directSpec{}, badRequest("TLS-Material ist zu groß")
		}
		dial, err := tcpDialer("tcp://"+addr, b)
		if err != nil {
			return directSpec{}, badRequest(probeMessage(err, runtimes.TCPTLS, addr))
		}
		return directSpec{conn: runtimes.TCPTLS, dockerHost: "tcp://" + addr, target: addr, bundle: b, dial: dial}, nil
	}
	return directSpec{}, badRequest("Verbindung muss socket oder tcp-tls sein")
}

// probe opens a temporary client for spec and asks the engine who it is.
func (spec directSpec) probe(ctx context.Context) (runtimes.Probe, error) {
	opts := []client.Opt{client.WithUserAgent("con10er/" + version.Version)}
	if spec.dial != nil {
		dial := spec.dial
		opts = append(opts, client.WithHost("tcp://direct.con10er.invalid:2376"),
			client.WithDialContext(func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }))
	} else {
		opts = append(opts, client.WithHost(spec.dockerHost))
	}
	c, err := client.New(opts...)
	if err != nil {
		return runtimes.Probe{}, err
	}
	defer func() { _ = c.Close() }()
	return probeClient(ctx, c)
}

// probeWarnings lists what works differently on the probed engine.
func probeWarnings(spec directSpec, p runtimes.Probe) []string {
	var out []string
	if p.ComposeWarning != "" {
		out = append(out, p.ComposeWarning)
	}
	if p.SwarmManager && p.Runtime == runtimes.Docker {
		out = append(out, fmt.Sprintf("Dieser Host ist Manager eines Swarms mit %d Nodes. Füge ihn als Docker Swarm hinzu, um Services, Nodes und Stacks des Swarms zu verwalten.", p.SwarmNodes))
	}
	if p.Runtime == runtimes.Podman && spec.conn == runtimes.Socket && strings.Contains(spec.dockerHost, "/run/user/") {
		out = append(out, "Rootless Podman: Container laufen mit den Rechten dieses Benutzers; Ports unter 1024 und manche Bind-Mounts gehen nur mit passender Freigabe.")
	}
	return out
}

func (h *handlers) TestEnvironmentConnection(ctx context.Context, req api.TestEnvironmentConnectionRequestObject) (api.TestEnvironmentConnectionResponseObject, error) {
	if _, err := require(ctx, auth.PermEnvironmentManage); err != nil {
		return nil, err
	}
	if err := h.cloudAgentOnly(ctx); err != nil {
		return nil, err
	}
	b := req.Body
	var stored *store.Environment
	if b.EnvironmentId != nil && b.Tls == nil {
		e, err := h.opts.Store.GetEnvironment(ctx, *b.EnvironmentId)
		if err != nil {
			return nil, envNotFound(err)
		}
		stored = &e
	}
	spec, err := h.parseDirect(string(b.Connection), b.Socket, b.Host, b.Port, b.Tls, stored)
	if err != nil {
		var he *httpError
		if errors.As(err, &he) && he.Status == http.StatusBadRequest {
			return api.TestEnvironmentConnection200JSONResponse{Ok: false, Message: ptr(he.Message)}, nil
		}
		return nil, err
	}
	out := api.TestEnvironmentConnection200JSONResponse{}
	if spec.conn == runtimes.TCPTLS {
		if ci, err := spec.bundle.ClientCert(); err == nil {
			out.ClientCertExpiresAt = ptr(ci.NotAfter)
		}
		if ci, err := spec.bundle.CACert(); err == nil {
			out.CaFingerprint = ptr(ci.Fingerprint)
		}
	}
	p, err := spec.probe(ctx)
	if err != nil {
		h.log.DebugContext(ctx, "connection test failed", "target", spec.target, "error", err)
		out.Message = ptr(probeMessage(err, spec.conn, spec.target))
		return out, nil
	}
	out.Ok = true
	out.Runtime = ptr(api.EnvironmentRuntime(p.Runtime))
	out.Version, out.ApiVersion, out.Os, out.Architecture = ptr(p.Version), ptr(p.APIVersion), ptr(p.OS), ptr(p.Architecture)
	out.Hostname, out.Containers, out.Running = ptr(p.Hostname), ptr(p.Containers), ptr(p.RunningCount)
	out.SwarmManager = ptr(p.SwarmManager)
	if p.SwarmManager {
		out.SwarmNodes = ptr(p.SwarmNodes)
	}
	if w := probeWarnings(spec, p); len(w) > 0 {
		out.Warnings = &w
	}
	return out, nil
}

// createDirect stores a tested socket or TCP environment and connects it.
func (h *handlers) createDirect(ctx context.Context, name string, body *api.CreateEnvironmentRequest) (store.Environment, error) {
	spec, err := h.parseDirect(string(*body.Connection), body.Socket, body.Host, body.Port, body.Tls, nil)
	if err != nil {
		return store.Environment{}, err
	}
	p, err := spec.probe(ctx)
	if err != nil {
		return store.Environment{}, errStatus(http.StatusBadGateway, "connection_failed", probeMessage(err, spec.conn, spec.target))
	}
	rt := p.Runtime
	if body.Runtime != nil && *body.Runtime == api.CreateEnvironmentRequestRuntimeSwarm {
		if err := swarmProbeError(p); err != nil {
			return store.Environment{}, err
		}
		rt = runtimes.Swarm
	}
	e := store.Environment{ID: uuid.NewString(), Name: name, DockerHost: spec.dockerHost, CreatedAt: time.Now(),
		Runtime: string(rt), Connection: string(spec.conn), RuntimeVersion: p.Version}
	switch spec.conn {
	case runtimes.Socket:
		e.Kind = store.EnvironmentSocket
	default:
		e.Kind = store.EnvironmentTCP
		if e.TLS, err = sealTLS(h.opts.Secrets, e.ID, spec.bundle); err != nil {
			return store.Environment{}, err
		}
	}
	if err := h.opts.Store.CreateEnvironment(ctx, e); err != nil {
		return store.Environment{}, err
	}
	if err := connectDirect(h.opts.Docker, h.opts.Secrets, e); err != nil {
		return e, err
	}
	return e, nil
}

// updateDirect changes the address or TLS material of a socket or TCP
// environment after testing the new connection.
func (h *handlers) updateDirect(ctx context.Context, e store.Environment, b *api.UpdateEnvironmentRequest) (store.Environment, error) {
	var conn string
	switch e.Kind {
	case store.EnvironmentTCP:
		if b.Socket != nil {
			return e, badRequest("socket gilt nur für Socket-Umgebungen")
		}
		conn = string(runtimes.TCPTLS)
		// Keep the stored host and port unless they are sent.
		host, port, err := net.SplitHostPort(strings.TrimPrefix(e.DockerHost, "tcp://"))
		if err != nil {
			return e, err
		}
		pn := 0
		_, _ = fmt.Sscan(port, &pn)
		if b.Host == nil {
			b.Host = &host
		}
		if b.Port == nil {
			b.Port = &pn
		}
	case store.EnvironmentSocket:
		if b.Host != nil || b.Port != nil || b.Tls != nil {
			return e, badRequest("host, port und tls gelten nur für TCP-Umgebungen")
		}
		conn = string(runtimes.Socket)
	default:
		return e, errStatus(http.StatusConflict, "conflict", "Die Verbindung dieser Umgebung lässt sich hier nicht ändern")
	}
	spec, err := h.parseDirect(conn, b.Socket, b.Host, b.Port, b.Tls, &e)
	if err != nil {
		return e, err
	}
	p, err := spec.probe(ctx)
	if err != nil {
		return e, errStatus(http.StatusBadGateway, "connection_failed", probeMessage(err, spec.conn, spec.target))
	}
	sealed := e.TLS
	if spec.conn == runtimes.TCPTLS {
		if sealed, err = sealTLS(h.opts.Secrets, e.ID, spec.bundle); err != nil {
			return e, err
		}
	}
	if err := h.opts.Store.UpdateEnvironmentConnection(ctx, e.ID, spec.dockerHost, sealed); err != nil {
		return e, envNotFound(err)
	}
	rt := p.Runtime
	if e.Runtime == string(runtimes.Swarm) {
		if err := swarmProbeError(p); err != nil {
			return e, err
		}
		rt = runtimes.Swarm
	}
	if err := h.opts.Store.SetEnvironmentRuntime(ctx, e.ID, string(rt), p.Version); err != nil {
		return e, err
	}
	old := e.DockerHost
	e.DockerHost, e.TLS, e.Runtime, e.RuntimeVersion = spec.dockerHost, sealed, string(rt), p.Version
	h.opts.Docker.Remove(e.ID)
	if err := connectDirect(h.opts.Docker, h.opts.Secrets, e); err != nil {
		return e, err
	}
	h.audit(ctx, auditEntry{Action: "environment.connection.update", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
		EnvironmentID: e.ID, Outcome: outcomeSuccess, Details: map[string]any{"endpoint": spec.target, "oldEndpoint": strings.TrimPrefix(strings.TrimPrefix(old, "tcp://"), "unix://"),
			"tlsChanged": b.Tls != nil}})
	return e, nil
}

// swarmProbeError explains why an engine cannot serve a Swarm environment.
func swarmProbeError(p runtimes.Probe) error {
	if p.Runtime != runtimes.Docker {
		return errStatus(http.StatusUnprocessableEntity, "not_swarm_manager", "Swarm braucht Docker; "+string(p.Runtime)+" kann keinen Swarm verwalten")
	}
	if !p.SwarmManager {
		return errStatus(http.StatusUnprocessableEntity, "not_swarm_manager",
			"Dieser Docker-Host ist kein Swarm-Manager. Verbinde einen Manager-Node oder richte den Swarm mit docker swarm init ein.")
	}
	return nil
}

// detectRuntime refreshes the stored runtime when the engine version changed
// (an upgrade, or Podman behind an agent that was registered as Docker).
// A Swarm environment keeps its runtime (the user chose it; the pages warn
// when the engine is no longer a manager) and only records the new version.
// Kubernetes is set by its own milestone and kept here.
func (h *handlers) detectRuntime(ctx context.Context, e *store.Environment, c *client.Client, serverVersion string) {
	if serverVersion == "" || serverVersion == e.RuntimeVersion {
		return
	}
	if e.Runtime == string(runtimes.Swarm) {
		if err := h.opts.Store.SetEnvironmentRuntime(context.WithoutCancel(ctx), e.ID, e.Runtime, serverVersion); err == nil {
			e.RuntimeVersion = serverVersion
		}
		return
	}
	if e.Runtime != "" && e.Runtime != string(runtimes.Docker) && e.Runtime != string(runtimes.Podman) {
		return
	}
	p, err := probeClient(ctx, c)
	if err != nil {
		return
	}
	if err := h.opts.Store.SetEnvironmentRuntime(context.WithoutCancel(ctx), e.ID, string(p.Runtime), p.Version); err != nil {
		h.log.WarnContext(ctx, "store runtime", "env", e.ID, "error", err)
		return
	}
	if string(p.Runtime) != e.Runtime && e.Runtime != "" {
		h.log.InfoContext(ctx, "environment runtime detected", "env", e.ID, "runtime", p.Runtime, "version", p.Version)
	}
	e.Runtime, e.RuntimeVersion = string(p.Runtime), p.Version
}

// envFeatures lists the features of an environment.
func envFeatures(e store.Environment) []api.EnvironmentFeature {
	if isSlot(e) {
		return []api.EnvironmentFeature{api.EnvironmentFeatureContainers, api.EnvironmentFeatureStacks, api.EnvironmentFeatureFiles}
	}
	rt := runtimes.Runtime(e.Runtime)
	if rt == "" {
		rt = runtimes.Docker
	}
	conn := runtimes.Connection(e.Connection)
	if conn == "" {
		conn = map[string]runtimes.Connection{store.EnvironmentLocal: runtimes.Socket, store.EnvironmentSocket: runtimes.Socket,
			store.EnvironmentAgent: runtimes.Agent, store.EnvironmentTCP: runtimes.TCPTLS}[e.Kind]
	}
	fs := runtimes.Capabilities(rt, conn)
	out := make([]api.EnvironmentFeature, len(fs))
	for i, f := range fs {
		out[i] = api.EnvironmentFeature(f)
	}
	return out
}

// onThisMachine reports whether the environment's engine runs on the server's
// own machine (its host statistics are the server's).
func onThisMachine(e store.Environment) bool {
	return e.Kind == store.EnvironmentLocal || e.Kind == store.EnvironmentSocket
}

// scanSocketPath is the engine socket on the target machine that scanners
// mount. Podman serves its API on its own socket.
func scanSocketPath(e store.Environment) string {
	if e.Runtime != string(runtimes.Podman) {
		return ""
	}
	if onThisMachine(e) && strings.HasPrefix(e.DockerHost, "unix://") {
		return strings.TrimPrefix(e.DockerHost, "unix://")
	}
	return runtimes.PodmanSockets("")[0]
}
