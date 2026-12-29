package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/hoststats"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// EnrollTokenTTL is how long an enrollment token is valid.
const EnrollTokenTTL = 15 * time.Minute

// enrollTokenTTL is how long a token for a host of the tenant is valid: in
// CON10ER Cloud a day, customers set their server up when they get to it.
func (h *handlers) enrollTokenTTL(ctx context.Context, tenantID string) time.Duration {
	if _, ok := h.cloudOf(ctx, tenantID); ok {
		return 24 * time.Hour
	}
	return EnrollTokenTTL
}

// AgentImageRepo is the agent image shown in enrollment commands when
// CON10ER_AGENT_IMAGE is not set; the tag is the server's own version.
const AgentImageRepo = "ghcr.io/callmetechie/con10er-agent"

// DefaultAgentImage returns the agent image matching this server's version
// (":latest" only for development builds without a release version).
func DefaultAgentImage() string {
	v := strings.TrimPrefix(version.Version, "v")
	if v == "" || v == "dev" {
		v = "latest"
	}
	return AgentImageRepo + ":" + v
}

func (h *handlers) ListEnvironments(ctx context.Context, req api.ListEnvironmentsRequestObject) (api.ListEnvironmentsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	lctx, other := ctx, false
	if t := deref(req.Params.Tenant); t != "" && p.Grants.PlatformAdmin() {
		// Platform administrators look across tenants (assigning hosts, M35).
		lctx, other = store.WithTenant(ctx, t), true
		if t == "all" {
			lctx = store.Unscoped(ctx)
		}
	}
	all, err := h.opts.Store.ListEnvironments(lctx)
	if err != nil {
		return nil, err
	}
	// Only environments the caller may read.
	envs := slices.DeleteFunc(all, func(e store.Environment) bool {
		if other {
			return !p.Grants.Has(auth.PermEnvironmentRead)
		}
		return !p.Grants.HasEnv(auth.PermEnvironmentRead, e.ID)
	})
	out := make(api.ListEnvironments200JSONResponse, len(envs))
	done := make(chan struct{})
	for i, e := range envs {
		go func() {
			out[i] = h.describeEnvironment(lctx, e)
			done <- struct{}{}
		}()
	}
	for range envs {
		<-done
	}
	return out, nil
}

func (h *handlers) GetEnvironment(ctx context.Context, req api.GetEnvironmentRequestObject) (api.GetEnvironmentResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermEnvironmentRead, req.EnvId); err != nil {
		return nil, err
	}
	e, err := h.opts.Store.GetEnvironment(ctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	return api.GetEnvironment200JSONResponse(h.describeEnvironment(ctx, e)), nil
}

func envNotFound(err error) error {
	if isStoreNotFound(err) {
		return errStatus(http.StatusNotFound, "not_found", "Umgebung nicht gefunden")
	}
	return err
}

func (h *handlers) describeEnvironment(ctx context.Context, e store.Environment) (out api.Environment) {
	if isSlot(e) {
		return h.describeSlot(ctx, e)
	}
	out = api.Environment{Id: e.ID, Name: e.Name, Kind: api.EnvironmentKind(e.Kind), Status: api.EnvironmentStatusOffline,
		LastSeenAt: e.LastSeenAt, CertificateExpiresAt: e.AgentCertExpiry,
		Scanner: ptr(api.EnvironmentScanner(h.scannerFor(ctx, "", e))), ScanAfterDeploy: ptr(e.ScanAfterDeploy),
		Primary: ptr(e.Kind == store.EnvironmentLocal), TenantId: nonEmpty(e.TenantID)}
	if e.TenantID != "" && h.opts.Store != nil {
		if t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), e.TenantID); err == nil {
			out.TenantName = ptr(t.Name)
		}
	}
	defer func() {
		// Runtime fields last: detection below may update them.
		rt := e.Runtime
		if rt == "" {
			rt = string(runtimes.Docker)
		}
		out.Runtime = ptr(api.EnvironmentRuntime(rt))
		out.Connection = ptr(api.EnvironmentConnection(envFeaturesConnection(e)))
		out.Features = ptr(envFeatures(e))
		if e.RuntimeVersion != "" {
			out.RuntimeVersion = ptr(e.RuntimeVersion)
		}
	}()
	switch e.Kind {
	case store.EnvironmentSocket, store.EnvironmentLocal:
		out.Endpoint = ptr(strings.TrimPrefix(e.DockerHost, "unix://"))
	case store.EnvironmentTCP:
		out.Endpoint = ptr(strings.TrimPrefix(e.DockerHost, "tcp://"))
		if b, err := openTLS(h.opts.Secrets, e.ID, e.TLS); err == nil {
			if ci, err := b.ClientCert(); err == nil {
				out.CertificateExpiresAt = ptr(ci.NotAfter)
			}
		}
	}
	if e.Kind == store.EnvironmentAgent {
		out.HostShellEnabled = ptr(e.HostShellEnabled)
	}
	h.describeHostLabels(ctx, e.ID, &out)
	if e.Kind == environmentKubernetes {
		h.describeKubernetes(ctx, e, &out)
		return out
	}
	if e.Hostname != "" {
		out.Hostname = ptr(e.Hostname)
	}
	if e.AgentVersion != "" {
		out.AgentVersion = ptr(e.AgentVersion)
	}
	if e.Kind == store.EnvironmentAgent {
		if e.AgentCertSerial == "" {
			out.Status = api.EnvironmentStatusPending
			out.StatusMessage, out.StatusCode = ptr("wartet auf Agent-Registrierung"), ptr(api.EnvironmentStatusCodeAwaitingEnrollment)
			return out
		}
		if h.opts.Hub == nil || !h.opts.Hub.Online(e.ID) {
			out.StatusMessage, out.StatusCode = ptr("Agent nicht verbunden"), ptr(api.EnvironmentStatusCodeAgentDisconnected)
			return out
		}
		if info, ok := h.opts.Hub.Info(e.ID); ok {
			out.HostShellAvailable = ptr(info.HostShell)
			if info.Hostname != "" {
				out.Hostname = ptr(info.Hostname)
			}
		}
	}
	c, err := h.opts.Docker.Get(e.ID)
	if err != nil {
		out.StatusMessage, out.StatusCode = ptr("nicht verbunden"), ptr(api.EnvironmentStatusCodeNotConnected)
		return out
	}
	ictx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := c.Info(ictx, client.InfoOptions{})
	if err != nil {
		out.StatusMessage, out.StatusCode = ptr("Docker ist nicht erreichbar"), ptr(api.EnvironmentStatusCodeDockerUnreachable)
		h.log.DebugContext(ctx, "environment unreachable", "env", e.ID, "error", err)
		return out
	}
	i := res.Info
	h.detectRuntime(ctx, &e, c, i.ServerVersion)
	out.Status = api.EnvironmentStatusOnline
	if e.Runtime == string(runtimes.Swarm) || i.Swarm.ControlAvailable {
		out.Swarm = ptr(swarmInfo(i.Name, i.ServerVersion, i.Swarm))
	}
	out.DockerVersion, out.Os, out.Architecture = ptr(i.ServerVersion), ptr(i.OperatingSystem), ptr(i.Architecture)
	out.ApiVersion = ptr(c.ClientVersion())
	out.Cpus, out.MemoryBytes = ptr(i.NCPU), ptr(i.MemTotal)
	out.Rootless = ptr(rootlessInfo(i.SecurityOptions))
	h.plat.setRootless(e.ID, *out.Rootless)
	if out.Hostname == nil && i.Name != "" {
		out.Hostname = ptr(i.Name)
	}
	out.Containers = &api.ContainerCounts{
		Total:   i.ContainersRunning + i.ContainersPaused + i.ContainersStopped,
		Running: i.ContainersRunning, Paused: i.ContainersPaused, Stopped: i.ContainersStopped,
	}
	return out
}

func validEnvName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || len(n) > 64 || strings.ContainsAny(n, "\x00\n\r\t") {
		return "", badRequest("Name muss 1–64 Zeichen lang sein")
	}
	return n, nil
}

func (h *handlers) CreateEnvironment(ctx context.Context, req api.CreateEnvironmentRequestObject) (api.CreateEnvironmentResponseObject, error) {
	if _, err := require(ctx, auth.PermEnvironmentManage); err != nil {
		return nil, err
	}
	if h.opts.Hub == nil {
		return nil, errStatus(http.StatusNotImplemented, "agents_disabled", "Remote-Hosts sind deaktiviert")
	}
	name, err := validEnvName(req.Body.Name)
	if err != nil {
		return nil, err
	}
	if err := h.checkHostLimit(ctx); err != nil {
		return nil, err
	}
	// A new host belongs to the active tenant, or to the one named (M35).
	if t := strings.TrimSpace(deref(req.Body.TenantId)); t != "" {
		p, _ := principalFrom(ctx)
		if t != p.Grants.Tenant() && !p.Grants.PlatformAdmin() {
			return nil, errForbidden
		}
		tn, err := h.opts.Store.GetTenant(store.Unscoped(ctx), t)
		if err != nil {
			return nil, tenantNotFound(err)
		}
		if err := h.checkHostQuota(ctx, tn, 1); err != nil {
			return nil, err
		}
		ctx = store.WithTenant(ctx, t)
	} else if t, ok := store.TenantFrom(ctx); ok {
		if tn, err := h.opts.Store.GetTenant(store.Unscoped(ctx), t); err == nil {
			if err := h.checkHostQuota(ctx, tn, 1); err != nil {
				return nil, err
			}
		}
	}
	conn := api.CreateEnvironmentRequestConnectionAgent
	if req.Body.Connection != nil {
		conn = *req.Body.Connection
	}
	// CON10ER Cloud: own hosts come through the agent and need a plan with them.
	if conn != api.CreateEnvironmentRequestConnectionAgent {
		if err := h.cloudAgentOnly(ctx); err != nil {
			return nil, err
		}
	}
	if err := h.cloudCheckOwnHosts(ctx, tenantOfCtx(ctx)); err != nil {
		return nil, err
	}
	if req.Body.Location != nil || req.Body.Labels != nil {
		// Validate before anything is created.
		if err := validateHostLabelInput(req.Body.Location, req.Body.Labels); err != nil {
			return nil, err
		}
	}
	var e store.Environment
	switch conn {
	case api.CreateEnvironmentRequestConnectionAgent:
		if h.opts.Hub == nil {
			return nil, errStatus(http.StatusNotImplemented, "agents_disabled", "Remote-Hosts sind deaktiviert")
		}
		e = store.Environment{ID: uuid.NewString(), Name: name, Kind: store.EnvironmentAgent, CreatedAt: time.Now(),
			Runtime: string(runtimes.Docker), Connection: string(runtimes.Agent)}
		// The expected runtime shows on the card until the agent reports the
		// real one. Swarm stays: the agent must run on a manager node.
		if req.Body.Runtime != nil && *req.Body.Runtime == api.CreateEnvironmentRequestRuntimePodman {
			e.Runtime = string(runtimes.Podman)
		}
		if req.Body.Runtime != nil && *req.Body.Runtime == api.CreateEnvironmentRequestRuntimeSwarm {
			e.Runtime = string(runtimes.Swarm)
		}
		if err := h.opts.Store.CreateEnvironment(ctx, e); err != nil {
			return nil, envConflict(err)
		}
		if err := h.opts.Hub.Register(e.ID); err != nil {
			return nil, err
		}
	case api.CreateEnvironmentRequestConnectionSocket, api.CreateEnvironmentRequestConnectionTcpTls:
		if e, err = h.createDirect(ctx, name, req.Body); err != nil {
			return nil, envConflict(err)
		}
	default:
		return nil, badRequest("Verbindung muss agent, socket oder tcp-tls sein")
	}
	h.audit(ctx, auditEntry{Action: "environment.create", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name, EnvironmentID: e.ID, Outcome: "success",
		Details: map[string]any{"connection": e.Connection, "runtime": e.Runtime, "endpoint": strings.TrimPrefix(strings.TrimPrefix(e.DockerHost, "tcp://"), "unix://")}})
	if req.Body.Location != nil || req.Body.Labels != nil {
		if err := h.updateHostLabels(ctx, e, req.Body.Location, req.Body.Labels); err != nil {
			return nil, err
		}
	}
	e, _ = h.opts.Store.GetEnvironment(ctx, e.ID)
	return api.CreateEnvironment201JSONResponse(h.describeEnvironment(ctx, e)), nil
}

func envConflict(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return errStatus(http.StatusConflict, "conflict", "Eine Umgebung mit diesem Namen existiert bereits")
	}
	return err
}

// envFeaturesConnection returns the connection of an environment, derived
// from its kind for rows written before M20.
func envFeaturesConnection(e store.Environment) string {
	if e.Connection != "" {
		return e.Connection
	}
	return map[string]string{store.EnvironmentLocal: string(runtimes.Socket), store.EnvironmentSocket: string(runtimes.Socket),
		store.EnvironmentAgent: string(runtimes.Agent), store.EnvironmentTCP: string(runtimes.TCPTLS)}[e.Kind]
}

func (h *handlers) UpdateEnvironment(ctx context.Context, req api.UpdateEnvironmentRequestObject) (api.UpdateEnvironmentResponseObject, error) {
	scanChange := req.Body.Scanner != nil || req.Body.ScanAfterDeploy != nil
	labelChange := req.Body.Location != nil || req.Body.Labels != nil
	connChange := req.Body.Host != nil || req.Body.Port != nil || req.Body.Tls != nil || req.Body.Socket != nil
	if connChange {
		if err := h.cloudAgentOnly(ctx); err != nil {
			return nil, err
		}
	}
	if req.Body.Name != nil || scanChange || labelChange || connChange || req.Body.HostShellEnabled == nil {
		if _, err := require(ctx, auth.PermEnvironmentManage); err != nil {
			return nil, err
		}
	}
	// The host terminal switch is an administrator setting.
	if req.Body.HostShellEnabled != nil {
		if _, err := require(ctx, auth.PermSettingsManage); err != nil {
			return nil, err
		}
	}
	e, err := h.opts.Store.GetEnvironment(ctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	if err := refuseSlot(e); err != nil {
		return nil, err
	}
	if on := req.Body.HostShellEnabled; on != nil && *on != e.HostShellEnabled {
		if e.Kind != store.EnvironmentAgent {
			return nil, errStatus(http.StatusConflict, "host_shell_unavailable", "Das Host-Terminal gibt es nur auf Hosts mit Agent")
		}
		if err := h.opts.Store.SetHostShellEnabled(ctx, e.ID, *on); err != nil {
			return nil, envNotFound(err)
		}
		action := "environment.host_shell.disable"
		if *on {
			action = "environment.host_shell.enable"
		}
		h.audit(ctx, auditEntry{Action: action, ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
			EnvironmentID: e.ID, Outcome: outcomeSuccess})
		e.HostShellEnabled = *on
	}
	if req.Body.Name != nil {
		name, err := validEnvName(*req.Body.Name)
		if err != nil {
			return nil, err
		}
		if err := h.opts.Store.RenameEnvironment(ctx, e.ID, name); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return nil, errStatus(http.StatusConflict, "conflict", "Eine Umgebung mit diesem Namen existiert bereits")
			}
			return nil, err
		}
		h.audit(ctx, auditEntry{Action: "environment.update", ResourceType: "environment", ResourceID: e.ID, ResourceName: name,
			EnvironmentID: e.ID, Outcome: "success", Details: map[string]any{"oldName": e.Name}})
		e.Name = name
	}
	if scanChange {
		scanner, after := e.Scanner, e.ScanAfterDeploy
		if req.Body.Scanner != nil {
			scanner = string(*req.Body.Scanner)
			if scanner != "" && scanner != scan.Grype && scanner != scan.Trivy {
				return nil, badRequest("scanner muss grype, trivy oder leer sein")
			}
		}
		if req.Body.ScanAfterDeploy != nil {
			after = *req.Body.ScanAfterDeploy
		}
		if scanner != e.Scanner || after != e.ScanAfterDeploy {
			if err := h.opts.Store.SetScanSettings(ctx, e.ID, scanner, after); err != nil {
				return nil, envNotFound(err)
			}
			h.audit(ctx, auditEntry{Action: "environment.scan_settings", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
				EnvironmentID: e.ID, Outcome: outcomeSuccess, Details: map[string]any{"scanner": scanner, "scanAfterDeploy": after,
					"oldScanner": e.Scanner, "oldScanAfterDeploy": e.ScanAfterDeploy}})
			e.Scanner, e.ScanAfterDeploy = scanner, after
		}
	}
	if connChange {
		if e, err = h.updateDirect(ctx, e, req.Body); err != nil {
			return nil, err
		}
	}
	if labelChange {
		if err := h.updateHostLabels(ctx, e, req.Body.Location, req.Body.Labels); err != nil {
			return nil, err
		}
	}
	return api.UpdateEnvironment200JSONResponse(h.describeEnvironment(ctx, e)), nil
}

func (h *handlers) DeleteEnvironment(ctx context.Context, req api.DeleteEnvironmentRequestObject) (api.DeleteEnvironmentResponseObject, error) {
	if _, err := require(ctx, auth.PermEnvironmentManage); err != nil {
		return nil, err
	}
	e, err := h.opts.Store.GetEnvironment(ctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	if err := refuseSlot(e); err != nil {
		return nil, err
	}
	if err := h.cloudKeepsHost(ctx, e); err != nil {
		return nil, err
	}
	if e.Kind == store.EnvironmentLocal {
		return nil, errStatus(http.StatusConflict, "conflict", "Die eingebaute Umgebung dieses Servers wird über CON10ER_LOCAL_DOCKER gesteuert")
	}
	if err := h.opts.Store.DeleteEnvironment(ctx, e.ID); err != nil {
		return nil, envNotFound(err)
	}
	// Nobody reaches the host any more.
	if err := h.opts.Store.DropCloudCleanupsOf(store.Unscoped(ctx), e.ID); err != nil {
		h.log.WarnContext(ctx, "cloud cleanups of a deleted host", "error", err)
	}
	if h.opts.Hub != nil {
		h.opts.Hub.Disconnect(e.ID)
	}
	h.opts.Docker.Remove(e.ID)
	h.kubeForget(e.ID)
	h.audit(ctx, auditEntry{Action: "environment.delete", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name, EnvironmentID: e.ID, Outcome: "success"})
	return api.DeleteEnvironment204Response{}, nil
}

func (h *handlers) CreateEnrollment(ctx context.Context, req api.CreateEnrollmentRequestObject) (api.CreateEnrollmentResponseObject, error) {
	if _, err := require(ctx, auth.PermEnvironmentManage); err != nil {
		return nil, err
	}
	if h.opts.Hub == nil {
		return nil, errStatus(http.StatusNotImplemented, "agents_disabled", "Remote-Hosts sind deaktiviert")
	}
	e, err := h.opts.Store.GetEnvironment(ctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	if e.Kind != store.EnvironmentAgent {
		return nil, errStatus(http.StatusConflict, "conflict", "Nur Agent-Umgebungen werden registriert")
	}
	podman := req.Params.Runtime != nil && *req.Params.Runtime == api.CreateEnrollmentParamsRuntimePodman
	token, exp, cmd, err := h.agentJoinCommand(ctx, e, podman)
	if err != nil {
		return nil, err
	}
	serverURL, fp := h.publicURL(ctx), h.opts.Hub.ca.Fingerprint()
	h.audit(ctx, auditEntry{Action: "environment.enrollment.create", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
		EnvironmentID: e.ID, Outcome: "success", Details: map[string]any{"expiresAt": exp}})
	out := api.CreateEnrollment201JSONResponse{Token: token, ExpiresAt: exp, ServerUrl: serverURL, CaFingerprint: fp, Command: cmd}
	if _, err := h.requireCloudOperator(ctx); err == nil && !podman && e.TenantID == store.DefaultTenantID {
		out.CloudHostCommand = ptr(cloudHostCommand(serverURL, token, fp, h.agentImage()))
	}
	return out, nil
}

// agentJoinCommand issues an enrollment token for an agent host and
// returns the command that starts the agent with it.
func (h *handlers) agentJoinCommand(ctx context.Context, e store.Environment, podman bool) (string, time.Time, string, error) {
	raw := make([]byte, 24)
	_, _ = rand.Read(raw)
	token := "c10e_" + base64.RawURLEncoding.EncodeToString(raw)
	exp := time.Now().Add(h.enrollTokenTTL(ctx, e.TenantID)).UTC().Truncate(time.Second)
	if err := h.opts.Store.SetEnrollToken(ctx, e.ID, HashEnrollToken(token), exp); err != nil {
		return "", time.Time{}, "", err
	}
	serverURL := h.publicURL(ctx)
	fp := h.opts.Hub.ca.Fingerprint()
	image := h.agentImage()
	cmd := fmt.Sprintf(`docker run -d --name con10er-agent --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v con10er-agent:/var/lib/con10er-agent \
  --read-only --security-opt no-new-privileges:true \
  -e CON10ER_SERVER_URL=%s \
  -e CON10ER_ENROLL_TOKEN=%s \
  -e CON10ER_CA_FINGERPRINT=%s \
  %s`, serverURL, token, fp, image)
	if podman {
		// Podman: its Docker-compatible socket stands in for docker.sock; SELinux
		// labels would keep the agent from the socket. Rootless Podman uses
		// $XDG_RUNTIME_DIR/podman/podman.sock instead (see the hint in the UI).
		// The agent joins the bridge network "podman": rootless Podman would
		// otherwise give it its own slirp4netns namespace, from which CON10ER
		// Edge cannot reach the project networks (M31).
		cmd = fmt.Sprintf(`podman run -d --name con10er-agent --restart unless-stopped --network podman \
  -v /run/podman/podman.sock:/var/run/docker.sock \
  -v con10er-agent:/var/lib/con10er-agent \
  --read-only --security-opt no-new-privileges:true --security-opt label=disable \
  -e CON10ER_SERVER_URL=%s \
  -e CON10ER_ENROLL_TOKEN=%s \
  -e CON10ER_CA_FINGERPRINT=%s \
  %s`, serverURL, token, fp, image)
	}
	return token, exp, cmd, nil
}

// agentImage is the image for new agents.
func (h *handlers) agentImage() string {
	if h.opts.AgentImage != "" {
		return h.opts.AgentImage
	}
	return DefaultAgentImage()
}

func (h *handlers) publicURL(ctx context.Context) string {
	if h.opts.PublicURL != "" {
		return strings.TrimRight(h.opts.PublicURL, "/")
	}
	ri := reqFrom(ctx)
	scheme := "http"
	if ri.secure {
		scheme = "https"
	}
	if ri.r != nil {
		return scheme + "://" + ri.r.Host
	}
	return scheme + "://localhost"
}

func (h *handlers) GetHostStats(ctx context.Context, req api.GetHostStatsRequestObject) (api.GetHostStatsResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermEnvironmentRead, req.EnvId); err != nil {
		return nil, err
	}
	e, err := h.opts.Store.GetEnvironment(ctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	if isSlot(e) {
		return nil, errNotInCloud("Die Auslastung eines Hosts")
	}
	var st hoststats.Stats
	switch {
	case onThisMachine(e) && h.opts.LocalStats != nil:
		var ok bool
		if st, ok = h.opts.LocalStats.Latest(); !ok {
			if err := h.opts.LocalStats.Sample(); err != nil {
				return nil, errStatus(http.StatusServiceUnavailable, "stats_unavailable", "Host-Statistiken nicht verfügbar")
			}
			st, _ = h.opts.LocalStats.Latest()
		}
	case e.Kind == store.EnvironmentAgent && h.opts.Hub != nil:
		if st, err = h.opts.Hub.HostStats(ctx, e.ID); err != nil {
			return nil, errStatus(http.StatusServiceUnavailable, "environment_unavailable", "Agent nicht verbunden")
		}
	default:
		return nil, errStatus(http.StatusServiceUnavailable, "stats_unavailable", "Host-Statistiken nicht verfügbar")
	}
	return api.GetHostStats200JSONResponse{
		CpuPercent: float32(st.CPUPercent), MemoryTotalBytes: int64(st.MemoryTotalBytes), MemoryUsedBytes: int64(st.MemoryUsedBytes), //nolint:gosec // byte counts fit
		DiskTotalBytes: int64(st.DiskTotalBytes), DiskUsedBytes: int64(st.DiskUsedBytes), Load1: float32(st.Load1), //nolint:gosec // byte counts fit
		UptimeSeconds: int64(st.UptimeSeconds), SampledAt: st.SampledAt, //nolint:gosec // seconds fit
	}, nil
}
