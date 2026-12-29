package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/files"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// The operator's side of CON10ER Cloud: hosts for the stacks of customers,
// limits, app domain and backup target. Platform administrators only; the
// shop token (cloud:manage) does not reach it.

const (
	cloudHostStacks    = 50 // places of a new cloud host
	cloudHostMaxStacks = 5000
	cloudFullPercent   = 80 // utilisation that brings a warning
	cloudMinFreeDisk   = 20 << 30
	cloudMinNetworks   = 256
)

// requireCloudOperator admits platform administrators while CON10ER Cloud is on.
func (h *handlers) requireCloudOperator(ctx context.Context) (*principal, error) {
	if !h.opts.Cloud.Enabled {
		return nil, errCloudDisabled
	}
	return requirePlatform(ctx)
}

const releaseURL = "https://github.com/CallMeTechie/CON10ER/releases"

// cloudHostScriptURL is scripts/cloud-host.sh of the release this server is.
func cloudHostScriptURL(v string) string {
	v = strings.TrimPrefix(v, "v")
	if v == "" || v[0] < '0' || v[0] > '9' {
		return releaseURL + "/latest/download/cloud-host.sh"
	}
	return releaseURL + "/download/v" + v + "/cloud-host.sh"
}

// cloudHostCommand sets an empty Linux server up as a cloud host. The token
// goes ahead of the script on its standard input: that way neither the list
// of processes nor the log of sudo shows it.
func cloudHostCommand(serverURL, token, fingerprint, image string) string {
	return fmt.Sprintf(`{ echo CON10ER_ENROLL_TOKEN=%s
  curl -fsSL %s
} | sh -s -- --server %s \
  --fingerprint %s \
  --image %s`, token, cloudHostScriptURL(version.Version), serverURL, fingerprint, image)
}

// cloudCheck is the outcome of the check of a host.
type cloudCheck struct {
	isolation       string
	problems, hints []api.CloudMessage
}

// checkCloudHost looks at everything that can be seen from here.
func (h *handlers) checkCloudHost(ctx context.Context, e store.Environment) cloudCheck {
	out := cloudCheck{problems: []api.CloudMessage{}, hints: []api.CloudMessage{}}
	problem := func(m api.CloudMessage) { out.problems = append(out.problems, m) }
	hint := func(m api.CloudMessage) { out.hints = append(out.hints, m) }
	if e.Kind != store.EnvironmentAgent {
		problem(cloudMessage("check_no_agent", "Nur Hosts mit CON10ER-Agent kommen infrage, nie der Server von CON10ER selbst. Installiere den Agent auf einem eigenen Host."))
		return out
	}
	if e.TenantID != store.DefaultTenantID {
		problem(cloudMessage("check_tenant", "Der Host gehört einem Mandanten. Ordne ihn zuerst dem Betreiber zu."))
		return out
	}
	if !h.cloudHostOnline(e.ID) {
		problem(cloudMessage("check_offline", "Der Agent ist nicht verbunden."))
		return out
	}
	c, err := h.opts.Docker.Get(e.ID)
	if err != nil {
		problem(cloudMessage("check_offline", "Der Agent ist nicht verbunden."))
		return out
	}
	ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := c.Info(ictx, client.InfoOptions{})
	if err != nil {
		problem(cloudMessage("check_docker", "Docker auf dem Host antwortet nicht."))
		return out
	}
	i := res.Info
	if i.OSType != "linux" || strings.Contains(strings.ToLower(i.OperatingSystem), "podman") || e.Runtime == "podman" {
		problem(cloudMessage("check_runtime", "Der Host braucht Docker unter Linux (kein Podman, kein Windows)."))
	}
	if i.Swarm.LocalNodeState != "" && i.Swarm.LocalNodeState != swarm.LocalNodeStateInactive {
		problem(cloudMessage("check_swarm", "Der Host gehört zu einem Swarm. Verlasse ihn mit „docker swarm leave“."))
	}
	switch _, runsc := i.Runtimes[store.CloudIsolationRunsc]; {
	case runsc:
		out.isolation = store.CloudIsolationRunsc
	case slices.ContainsFunc(i.SecurityOptions, func(s string) bool { return strings.HasPrefix(s, "name=userns") }):
		out.isolation = store.CloudIsolationUserns
		hint(cloudMessage("check_userns", "Die Kunden sind über userns-remap vom Host getrennt. Stärker ist gVisor (runsc), siehe docs/cloud-hosts.md."))
	default:
		problem(cloudMessage("check_isolation", "Kunden sind auf diesem Host nicht vom Host getrennt. Installiere gVisor (Runtime runsc) oder trage in /etc/docker/daemon.json "+
			"„\"userns-remap\": \"default\"“ ein und starte Docker neu. Anleitung: docs/cloud-hosts.md"))
	}
	if n := networkCapacity(i.DefaultAddressPools); n < cloudMinNetworks {
		problem(cloudMessage("check_networks", fmt.Sprintf("Docker kann hier nur etwa %d Netze anlegen, ein einziger Kunde könnte sie alle belegen. Trage in /etc/docker/daemon.json "+
			"default-address-pools mit mindestens %d Netzen ein und starte Docker neu, siehe docs/cloud-hosts.md.", n, cloudMinNetworks), "count", strconv.Itoa(n), "min", strconv.Itoa(cloudMinNetworks)))
	}
	if h.opts.Hub != nil && h.opts.Hub.Online(e.ID) {
		if st, err := h.opts.Hub.HostStats(ctx, e.ID); err == nil && st.DiskTotalBytes > 0 && st.DiskTotalBytes-min(st.DiskUsedBytes, st.DiskTotalBytes) < cloudMinFreeDisk {
			hint(cloudMessage("check_disk", "Auf dem Host sind weniger als 20 GB Speicherplatz frei."))
		}
	}
	if len(out.problems) == 0 {
		problems, hints := h.probeCloudHost(ctx, e.ID, c, out.isolation)
		out.problems, out.hints = append(out.problems, problems...), append(out.hints, hints...)
	}
	hint(cloudMessage("check_manual", "Nicht von hier prüfbar: Sperre ausgehende E-Mails (Port 25) und Verbindungen des Docker-Dienstes in dein internes Netz, siehe docs/cloud-hosts.md."))
	return out
}

// networkCapacity is how many networks Docker can create with its address
// pools; without a setting it has 31.
func networkCapacity(pools []system.NetworkAddressPool) int {
	if len(pools) == 0 {
		return 31
	}
	n := 0
	for _, p := range pools {
		if bits := p.Size - p.Base.Bits(); p.Base.Addr().Is4() && bits >= 0 && bits < 24 {
			n += 1 << bits
		}
	}
	return n
}

const cloudProbeLabel = "cloud-probe"

// probeCloudHost starts a small container like the ones of customers: does
// the isolation work, and what of the host can it reach?
func (h *handlers) probeCloudHost(ctx context.Context, envID string, c *client.Client, isolation string) (problems, hints []api.CloudMessage) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	skipped := []api.CloudMessage{cloudMessage("check_skipped", "Die Firewall ließ sich nicht prüfen: das Hilfs-Image "+h.opts.Files.HelperImage+" fehlt auf dem Host.",
		"image", h.opts.Files.HelperImage)}
	if err := h.ensureHelperImage(ctx, envID, c); err != nil {
		return nil, skipped
	}
	hc := &container.HostConfig{ReadonlyRootfs: true, CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges"}}
	if isolation == store.CloudIsolationRunsc {
		hc.Runtime = store.CloudIsolationRunsc
	}
	const script = `gw=$(ip route 2>/dev/null | awk '/^default/ {print $3; exit}')
try() { nc -z -w 2 "$2" "$3" >/dev/null 2>&1 && echo "open $1"; }
try metadata 169.254.169.254 80
[ -n "$gw" ] && { try host "$gw" 22; try docker "$gw" 2375; try docker "$gw" 2376; }
[ -e /proc/net/if_inet6 ] && echo ipv6
[ "$({ printf '\043'; head -c 47 /dev/zero; } | timeout 5 nc -u -w 3 ` + cloudProbeNTP + ` 123 2>/dev/null | head -c 48 | wc -c)" -eq 48 ] && echo ntp
echo done`
	res, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{Image: h.opts.Files.HelperImage, Cmd: []string{"sh", "-c", script},
			Labels: map[string]string{files.HelperLabel: cloudProbeLabel}},
		HostConfig: hc,
	})
	if err != nil {
		msg := cleanDockerMessage(err)
		return []api.CloudMessage{cloudMessage("check_create", "Ein Test-Container ließ sich nicht anlegen: "+msg, "error", msg)}, nil
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = c.ContainerRemove(rctx, res.ID, client.ContainerRemoveOptions{Force: true})
	}()
	if _, err := c.ContainerStart(ctx, res.ID, client.ContainerStartOptions{}); err != nil {
		msg := cleanDockerMessage(err)
		return []api.CloudMessage{cloudMessage("check_start", "Ein Test-Container startet nicht: "+msg, "error", msg)}, nil
	}
	wait := c.ContainerWait(ctx, res.ID, client.ContainerWaitOptions{})
	select {
	case <-wait.Result:
	case err := <-wait.Error:
		h.log.WarnContext(ctx, "cloud host probe", "host", envID, "error", err)
		return nil, skipped
	}
	logs, err := c.ContainerLogs(ctx, res.ID, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		return nil, skipped
	}
	defer func() { _ = logs.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(logs, 64<<10))
	text := string(raw)
	if !strings.Contains(text, "done") {
		return nil, skipped
	}
	problems, hints = cloudProbeFindings(text)
	return problems, hints
}

// cloudProbeNTP is the time server apps like Joplin ask at their start.
const cloudProbeNTP = "pool.ntp.org"

// cloudProbeFindings reads what the probe printed.
func cloudProbeFindings(text string) (problems, hints []api.CloudMessage) {
	if strings.Contains(text, "open docker") {
		problems = append(problems, cloudMessage("check_docker_api", "Container erreichen die Docker-Schnittstelle dieses Hosts über das Netz (Port 2375 oder 2376). Schalte sie ab."))
	}
	if strings.Contains(text, "open metadata") {
		problems = append(problems, cloudMessage("check_metadata", "Container erreichen die Metadaten-Adresse deines Anbieters (169.254.169.254) und damit womöglich Zugangsdaten. "+
			"Sperre sie in der Kette DOCKER-USER, siehe docs/cloud-hosts.md."))
	}
	if strings.Contains(text, "open host") {
		hints = append(hints, cloudMessage("check_ssh", "Container erreichen den SSH-Port dieses Hosts. Sperre den Weg von Containern zum Host in der Kette INPUT."))
	}
	if !strings.Contains(text, "ipv6\n") {
		hints = append(hints, cloudMessage("check_ipv6", "Container haben hier kein IPv6. Manche Apps starten so nicht, zum Beispiel BookStack und Paperless-ngx. "+
			"Schalte IPv6 im Kernel des Hosts ein, siehe docs/cloud-hosts.md."))
	}
	if !strings.Contains(text, "ntp\n") {
		hints = append(hints, cloudMessage("check_ntp", "Container erreichen keinen Zeitserver ("+cloudProbeNTP+", UDP-Port 123). Manche Apps starten so nicht, zum Beispiel Joplin. "+
			"Erlaube ausgehend UDP 123, siehe docs/cloud-hosts.md.", "server", cloudProbeNTP))
	}
	return problems, hints
}

func (h *handlers) operatorHost(ctx context.Context, envID string) (store.Environment, error) {
	e, err := h.opts.Store.GetEnvironment(store.Unscoped(ctx), envID)
	if err != nil {
		return e, envNotFound(err)
	}
	if isSlot(e) {
		return e, envNotFound(store.ErrNotFound)
	}
	return e, nil
}

func (h *handlers) CheckCloudHost(ctx context.Context, req api.CheckCloudHostRequestObject) (api.CheckCloudHostResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	e, err := h.operatorHost(ctx, req.Params.EnvironmentId)
	if err != nil {
		return nil, err
	}
	chk := h.checkCloudHost(ctx, e)
	out := api.CheckCloudHost200JSONResponse{EnvironmentId: e.ID, Ok: len(chk.problems) == 0, Problems: cloudTexts(chk.problems),
		Hints: cloudTexts(chk.hints), ProblemDetails: &chk.problems, HintDetails: &chk.hints}
	if chk.isolation != "" {
		out.Isolation = ptr(api.CloudHostCheckIsolation(chk.isolation))
	}
	return out, nil
}

func checkMaxStacks(n int) error {
	if n < 1 || n > cloudHostMaxStacks {
		return badRequest(fmt.Sprintf("Plätze: 1 bis %d", cloudHostMaxStacks))
	}
	return nil
}

func (h *handlers) AddCloudHost(ctx context.Context, req api.AddCloudHostRequestObject) (api.AddCloudHostResponseObject, error) {
	p, err := h.requireCloudOperator(ctx)
	if err != nil {
		return nil, err
	}
	e, err := h.operatorHost(ctx, req.Body.EnvironmentId)
	if err != nil {
		return nil, err
	}
	places := cloudHostStacks
	if req.Body.MaxStacks != nil {
		places = *req.Body.MaxStacks
	}
	if err := checkMaxStacks(places); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	exists := errStatus(http.StatusConflict, "conflict", "Der Host gehört schon zur CON10ER Cloud")
	if is, err := h.opts.Store.IsCloudHost(uctx, e.ID); err != nil {
		return nil, err
	} else if is {
		return nil, exists
	}
	chk := h.checkCloudHost(ctx, e)
	if len(chk.problems) > 0 {
		return nil, errStatus(http.StatusUnprocessableEntity, "cloud_host_unfit", strings.Join(cloudTexts(chk.problems), "\n"))
	}
	err = h.opts.Store.AddCloudHost(uctx, store.CloudHost{EnvID: e.ID, MaxStacks: places, Isolation: chk.isolation, CreatedAt: time.Now(), CreatedBy: p.User.Username})
	if errors.Is(err, store.ErrConflict) {
		return nil, exists
	}
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "cloud.host.add", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name, EnvironmentID: e.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"maxStacks": places, "isolation": chk.isolation}})
	c, err := h.opts.Store.GetCloudHost(uctx, e.ID)
	if err != nil {
		return nil, err
	}
	return api.AddCloudHost201JSONResponse(h.toAPICloudHost(ctx, c)), nil
}

func (h *handlers) UpdateCloudHost(ctx context.Context, req api.UpdateCloudHostRequestObject) (api.UpdateCloudHostResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	c, err := h.opts.Store.GetCloudHost(uctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	details := map[string]any{}
	if n := req.Body.MaxStacks; n != nil && *n != c.MaxStacks {
		if err := checkMaxStacks(*n); err != nil {
			return nil, err
		}
		details["maxStacks"], details["oldMaxStacks"] = *n, c.MaxStacks
		c.MaxStacks = *n
	}
	if d := req.Body.Drain; d != nil && *d != c.Drain {
		details["drain"] = *d
		c.Drain = *d
	}
	if len(details) > 0 {
		if err := h.opts.Store.UpdateCloudHost(uctx, c.EnvID, c.MaxStacks, c.Drain); err != nil {
			return nil, envNotFound(err)
		}
		h.audit(ctx, auditEntry{Action: "cloud.host.update", ResourceType: "environment", ResourceID: c.EnvID, ResourceName: c.Name,
			EnvironmentID: c.EnvID, Outcome: outcomeSuccess, Details: details})
	}
	return api.UpdateCloudHost200JSONResponse(h.toAPICloudHost(ctx, c)), nil
}

var errCloudHostInUse = errStatus(http.StatusConflict, "cloud_host_in_use",
	"Auf dem Host liegen noch Stacks oder Daten von Kunden oder Reste, die noch entfernt werden. Leere ihn zuerst.")

func (h *handlers) RemoveCloudHost(ctx context.Context, req api.RemoveCloudHostRequestObject) (api.RemoveCloudHostResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	c, err := h.opts.Store.GetCloudHost(uctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	online := h.cloudHostOnline(c.EnvID)
	if online {
		// Volumes may outlive their stack; with the place they would be lost.
		units, err := h.planMove(uctx, c, false)
		if err != nil {
			return nil, err
		}
		if len(units) > 0 {
			return nil, errCloudHostInUse
		}
	}
	slots, err := h.opts.Store.RemoveCloudHost(uctx, c.EnvID, !online)
	if errors.Is(err, store.ErrCloudHostInUse) {
		return nil, errCloudHostInUse
	}
	if err != nil {
		return nil, envNotFound(err)
	}
	for _, id := range slots {
		h.closeSlot(id)
	}
	h.audit(ctx, auditEntry{Action: "cloud.host.remove", ResourceType: "environment", ResourceID: c.EnvID, ResourceName: c.Name,
		EnvironmentID: c.EnvID, Outcome: outcomeSuccess})
	return api.RemoveCloudHost204Response{}, nil
}

// cloudKeepsHost refuses to give away or delete a host that carries CON10ER
// Cloud, and the places on it.
func (h *handlers) cloudKeepsHost(ctx context.Context, e store.Environment) error {
	if isSlot(e) {
		return errNotInCloud("Das")
	}
	is, err := h.opts.Store.IsCloudHost(store.Unscoped(ctx), e.ID)
	if err != nil {
		return err
	}
	if is {
		return errStatus(http.StatusConflict, "cloud_host_in_use", "Der Host gehört zur CON10ER Cloud. Nimm ihn zuerst dort heraus.")
	}
	return nil
}

func percent(used, total float64) int {
	if total <= 0 {
		return 0
	}
	return int(math.Round(used / total * 100))
}

func (h *handlers) toAPICloudHost(ctx context.Context, c store.CloudHost) api.CloudHost {
	out := api.CloudHost{EnvironmentId: c.EnvID, Name: c.Name, MaxStacks: c.MaxStacks, Drain: c.Drain, Stacks: c.Stacks, Customers: c.Tenants,
		Isolation: api.CloudHostIsolation(c.Isolation), Status: api.CloudHostStatusOffline, UsedPercent: percent(float64(c.Stacks), float64(c.MaxStacks))}
	warn := func(m api.CloudMessage) { out.Warning, out.WarningDetail = &m.Text, &m }
	if !h.cloudHostOnline(c.EnvID) {
		warn(cloudMessage("host_offline", "Der Agent ist nicht verbunden. Stacks von Kunden auf diesem Host lassen sich gerade nicht bedienen."))
		return out
	}
	out.Status = api.CloudHostStatusOnline
	if h.opts.Hub != nil {
		sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if st, err := h.opts.Hub.HostStats(sctx, c.EnvID); err == nil {
			out.MemoryPercent = ptr(percent(float64(st.MemoryUsedBytes), float64(st.MemoryTotalBytes)))
			out.DiskPercent = ptr(percent(float64(st.DiskUsedBytes), float64(st.DiskTotalBytes)))
		}
	}
	switch {
	case deref(out.DiskPercent) >= 85:
		warn(cloudMessage("host_disk", fmt.Sprintf("Der Speicherplatz ist zu %d %% belegt.", *out.DiskPercent), "percent", strconv.Itoa(*out.DiskPercent)))
	case deref(out.MemoryPercent) >= 90:
		warn(cloudMessage("host_memory", fmt.Sprintf("Der Arbeitsspeicher ist zu %d %% belegt.", *out.MemoryPercent), "percent", strconv.Itoa(*out.MemoryPercent)))
	case h.measureFails(c.EnvID):
		warn(cloudMessage("measure_failed", "Der Speicherplatz der Kunden lässt sich hier zurzeit nicht messen. Ihre Speichergrenzen beruhen auf älteren Werten."))
	case out.UsedPercent >= 100:
		warn(cloudMessage("host_no_place", "Alle Plätze sind belegt."))
	}
	return out
}

func (h *handlers) ListCloudHosts(ctx context.Context, _ api.ListCloudHostsRequestObject) (api.ListCloudHostsResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	hosts, err := h.opts.Store.ListCloudHosts(uctx)
	if err != nil {
		return nil, err
	}
	out := api.CloudHostOverview{Hosts: make([]api.CloudHost, len(hosts)), Candidates: []api.CloudHostCandidate{}, CustomersByPlan: map[string]int{},
		Notices: []api.CloudOperatorNotice{}, PendingCleanups: []api.CloudCleanup{}, Warnings: []string{}}
	names, used := map[string]string{}, map[string]bool{}
	done := make(chan struct{})
	for i, c := range hosts {
		names[c.EnvID], used[c.EnvID] = c.Name, true
		go func() {
			out.Hosts[i] = h.toAPICloudHost(ctx, c)
			done <- struct{}{}
		}()
	}
	for range hosts {
		<-done
	}
	open := 0
	for i, c := range hosts {
		out.Stacks += c.Stacks
		out.MaxStacks += c.MaxStacks
		if out.Hosts[i].Status == api.CloudHostStatusOnline {
			out.HostsOnline++
			if !c.Drain {
				open += max(0, c.MaxStacks-c.Stacks)
			}
		}
	}
	out.UsedPercent = percent(float64(out.Stacks), float64(out.MaxStacks))
	envs, err := h.opts.Store.ListHosts(store.WithTenant(uctx, store.DefaultTenantID))
	if err != nil {
		return nil, err
	}
	for _, e := range envs {
		if e.Kind != store.EnvironmentAgent || used[e.ID] {
			continue
		}
		st := api.CloudHostCandidateStatusOffline
		if h.cloudHostOnline(e.ID) {
			st = api.CloudHostCandidateStatusOnline
		}
		out.Candidates = append(out.Candidates, api.CloudHostCandidate{EnvironmentId: e.ID, Name: e.Name, Status: st})
	}
	tenants, err := h.opts.Store.ListCloudTenants(uctx, store.CloudTenantFilter{})
	if err != nil {
		return nil, err
	}
	for _, t := range tenants {
		if t.State != store.CloudDeleted {
			out.Customers++
			out.CustomersByPlan[t.Plan]++
		}
	}
	notices, err := h.opts.Store.ListCloudNotices(uctx, "")
	if err != nil {
		return nil, err
	}
	slots, err := h.opts.Store.ListCloudSlots(uctx, "")
	if err != nil {
		return nil, err
	}
	hostOf := map[string]string{}
	for _, s := range slots {
		hostOf[s.EnvID] = names[s.HostEnvID]
	}
	for _, n := range notices {
		out.Notices = append(out.Notices, api.CloudOperatorNotice{TenantName: n.TenantName, StackName: n.StackName, HostName: hostOf[n.EnvID],
			Kind: api.CloudOperatorNoticeKind(n.Kind), Value: n.Value, Limit: n.Limit, Since: n.Since})
	}
	cleanups, err := h.opts.Store.ListCloudCleanups(uctx)
	if err != nil {
		return nil, err
	}
	left := []api.CloudLeftover{}
	for _, c := range cleanups {
		host := names[c.HostEnvID]
		if host == "" && c.HostEnvID != "" { // no cloud host any more
			host = h.envName(uctx, c.HostEnvID)
		}
		if c.Kind == store.CloudCleanupLeft {
			d := c.Objects()
			left = append(left, api.CloudLeftover{Id: c.ID, What: c.Label, HostName: host, Since: c.CreatedAt, Volumes: len(d.Volumes), BackupAt: d.BackupAt})
			continue
		}
		out.PendingCleanups = append(out.PendingCleanups, api.CloudCleanup{What: c.Label, HostName: host, Since: c.CreatedAt,
			Attempts: c.Attempts, LastError: nonEmpty(c.LastError)})
	}
	out.Leftovers = &left
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return nil, err
	}
	details := []api.CloudMessage{}
	warn := func(m api.CloudMessage) {
		out.Warnings, details = append(out.Warnings, m.Text), append(details, m)
	}
	switch {
	case len(hosts) == 0:
		warn(cloudMessage("no_host", "Es gibt noch keinen Host für die CON10ER Cloud. Kunden können keine Stacks anlegen."))
	case open == 0:
		warn(cloudMessage("no_place", "Kein Platz frei: Kunden können gerade keine neuen Stacks in der CON10ER Cloud anlegen."))
	case out.UsedPercent >= cloudFullPercent:
		warn(cloudMessage("nearly_full", fmt.Sprintf("%d %% der Plätze sind belegt. Plane einen weiteren Host ein.", out.UsedPercent), "percent", strconv.Itoa(out.UsedPercent)))
	}
	if d := set.AppDomain; d != "" && !slices.ContainsFunc(h.edgeWildcards(store.Unscoped(ctx)), func(w edge.Wildcard) bool { return w.Domain == d }) {
		warn(cloudMessage("no_wildcard", "Für *."+d+" gibt es kein Wildcard-Zertifikat. Jede Kunden-Adresse braucht dann ein eigenes, "+
			"und Let's Encrypt stellt je Domain nur 50 pro Woche aus. Richte es unter DNS & Zertifikate ein.", "domain", d))
	}
	if w := h.cloudBackupWarning(ctx, set); w != nil {
		warn(*w)
	}
	out.WarningDetails = &details
	return api.ListCloudHosts200JSONResponse(out), nil
}

// ---- settings ----

// cloudMessage is a note for the operator with a code. params are pairs of
// name and value.
func cloudMessage(code, text string, params ...string) api.CloudMessage {
	return api.CloudMessage{Code: code, Text: text, Params: pairs(params)}
}

func cloudTexts(ms []api.CloudMessage) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Text)
	}
	return out
}

func pairs(kv []string) map[string]string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

func (h *handlers) toAPICloudSettings(ctx context.Context, c cloudConfig) api.CloudSettings {
	grants := []api.CloudDomainGrant{}
	for _, g := range c.DomainGrants {
		grants = append(grants, api.CloudDomainGrant{Domain: g.Domain, TenantId: g.TenantID})
	}
	var backup *string
	detail := h.cloudBackupWarning(ctx, c)
	if detail != nil {
		backup = &detail.Text
	}
	return api.CloudSettings{MemoryMb: c.MemoryMb, Cpus: c.Cpus, Pids: c.Pids, MaxContainers: c.MaxContainers, DiskMb: c.DiskMb, TenantDiskMb: ptr(c.TenantDiskMb), AppDomain: c.AppDomain,
		BackupRepositoryId: c.BackupRepositoryID, BackupTime: c.BackupTime, BackupKeepDays: c.BackupKeepDays,
		BackupWarning: backup, BackupWarningDetail: detail, DomainGrants: &grants}
}

func (h *handlers) GetCloudSettings(ctx context.Context, _ api.GetCloudSettingsRequestObject) (api.GetCloudSettingsResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	c, err := h.cloudSettings(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetCloudSettings200JSONResponse(h.toAPICloudSettings(ctx, c)), nil
}

var clockRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (h *handlers) UpdateCloudSettings(ctx context.Context, req api.UpdateCloudSettingsRequestObject) (api.UpdateCloudSettingsResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	invalid := func(msg string) error { return errStatus(http.StatusUnprocessableEntity, "invalid_settings", msg) }
	b := req.Body
	c := cloudConfig{MemoryMb: b.MemoryMb, Cpus: b.Cpus, Pids: b.Pids, MaxContainers: b.MaxContainers, DiskMb: b.DiskMb,
		AppDomain: normDomain(b.AppDomain), BackupRepositoryID: strings.TrimSpace(b.BackupRepositoryId), BackupTime: b.BackupTime, BackupKeepDays: b.BackupKeepDays}
	switch {
	case c.MemoryMb != 0 && (c.MemoryMb < 64 || c.MemoryMb > 1<<20):
		return nil, invalid("Arbeitsspeicher: mindestens 64 MB, 0 = keine Grenze")
	case math.IsNaN(c.Cpus) || c.Cpus < 0 || c.Cpus > 1024 || c.Cpus != 0 && c.Cpus < 0.05:
		return nil, invalid("CPU-Kerne: 0,05 bis 1024, 0 = keine Grenze")
	case c.Pids != 0 && (c.Pids < 32 || c.Pids > 1<<20):
		return nil, invalid("Prozesse: mindestens 32, 0 = keine Grenze")
	case c.MaxContainers < 0 || c.MaxContainers > 1000:
		return nil, invalid("Container je Stack: 0 bis 1000, 0 = keine Grenze")
	case c.DiskMb < 0 || c.DiskMb > 1<<30:
		return nil, invalid("Speicherplatz je Stack: 0 = keine Grenze")
	case b.TenantDiskMb != nil && (*b.TenantDiskMb < 0 || *b.TenantDiskMb > 1<<30):
		return nil, invalid("Speicherplatz je Kunde: 0 = keine Grenze")
	case !clockRE.MatchString(c.BackupTime):
		return nil, invalid("Uhrzeit der Sicherung: HH:MM")
	case c.BackupKeepDays < 1 || c.BackupKeepDays > 365:
		return nil, invalid("Sicherungen aufbewahren: 1 bis 365 Tage")
	case c.AppDomain != "" && (!routes.ValidHostname(c.AppDomain) || strings.HasPrefix(c.AppDomain, "*.") || !strings.Contains(c.AppDomain, ".") || len(c.AppDomain) > 150):
		return nil, errStatus(http.StatusUnprocessableEntity, "invalid_app_domain", "Ungültige App-Domain, zum Beispiel con10er.cloud")
	}
	old, err := h.cloudSettings(ctx)
	if err != nil {
		return nil, err
	}
	c.DomainGrants, c.TenantDiskMb = old.DomainGrants, old.TenantDiskMb
	if b.TenantDiskMb != nil {
		c.TenantDiskMb = *b.TenantDiskMb
	}
	if b.DomainGrants != nil {
		in := make([]domainGrant, 0, len(*b.DomainGrants))
		for _, g := range *b.DomainGrants {
			in = append(in, domainGrant{Domain: g.Domain, TenantID: g.TenantId})
		}
		if c.DomainGrants, err = h.cleanGrants(ctx, in); err != nil {
			return nil, invalid("Freigegebene Domains: " + err.Error())
		}
	}
	if c.BackupRepositoryID != "" && c.BackupRepositoryID != old.BackupRepositoryID {
		r, err := h.opts.Store.GetBackupRepository(store.WithTenant(store.Unscoped(ctx), store.DefaultTenantID), c.BackupRepositoryID)
		if err != nil {
			return nil, invalid("Backup-Ziel nicht gefunden")
		}
		if r.EnvironmentID != "" || r.Kind == "local" {
			return nil, invalid("Das Backup-Ziel muss über das Netz erreichbar sein (S3, SFTP oder REST), kein Ordner auf einem Host")
		}
	}
	if err := h.saveCloudSettings(ctx, c); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "cloud.settings.update", ResourceType: "settings", ResourceName: "CON10ER Cloud", Outcome: outcomeSuccess,
		Details: map[string]any{"memoryMb": c.MemoryMb, "cpus": c.Cpus, "pids": c.Pids, "maxContainers": c.MaxContainers, "diskMb": c.DiskMb, "tenantDiskMb": c.TenantDiskMb,
			"appDomain": c.AppDomain, "backupRepositoryId": c.BackupRepositoryID, "backupTime": c.BackupTime, "backupKeepDays": c.BackupKeepDays, "domainGrants": c.DomainGrants}})
	return api.UpdateCloudSettings200JSONResponse(h.toAPICloudSettings(ctx, c)), nil
}
