package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/distribution/reference"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/selfupdate"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// Settings keys of the self-update.
const (
	updateSettingsKey = "update.settings"
	updateCheckKey    = "update.check"
)

// ServerImageRepo is the server image updated when the own container's
// image cannot be read.
const ServerImageRepo = "ghcr.io/callmetechie/con10er"

// ServerBinary is the path of the server in its image.
const ServerBinary = "/usr/local/bin/con10er-server"

const eventUpdateAvailable = "system.update_available"

// UpdateOptions configures the self-update (M19).
type UpdateOptions struct {
	// CheckDisabled switches the release check off (CON10ER_UPDATE_CHECK=false).
	CheckDisabled bool
	// GitHub reads releases (nil: api.github.com through the default client).
	GitHub *selfupdate.GitHub
	// Verifier checks Sigstore bundles (nil: public-good Sigstore with the
	// TUF cache in <DataDir>/sigstore).
	Verifier selfupdate.Verifier
	// HTTPClient downloads release assets (nil: default client).
	HTTPClient *http.Client
	// Registry resolves and reads images (nil: the registry client of the
	// update checks).
	Registry selfupdate.Registry
	// DockerHost is the address of the local Docker Engine inside the
	// server's container; the helper container uses the same socket.
	DockerHost string
	// Restart is called after the binary was replaced (re-exec).
	Restart func()
	// CheckHour is the local hour of the daily check (default 4).
	CheckHour int
	// NoLoop disables the background check (tests).
	NoLoop bool
	// AgentWait bounds the wait for an updated agent to reconnect
	// (default 5 minutes).
	AgentWait time.Duration
}

type updateSettings struct {
	Channel   string `json:"channel"`
	AutoCheck bool   `json:"autoCheck"`
	Notify    bool   `json:"notify"`
}

type updateCheck struct {
	CheckedAt    time.Time           `json:"checkedAt"`
	Error        string              `json:"error,omitempty"`
	Latest       *selfupdate.Release `json:"latest,omitempty"`
	Notes        []string            `json:"notes,omitempty"`
	Verification *updateVerification `json:"verification,omitempty"`
	// Notified is the version a notification was sent for.
	Notified string `json:"notified,omitempty"`
}

type updateVerification struct {
	Verified  bool      `json:"verified"`
	Artifact  string    `json:"artifact"`
	Message   string    `json:"message"`
	CheckedAt time.Time `json:"checkedAt"`
	Version   string    `json:"version"`
	Digest    string    `json:"digest,omitempty"`
	Skipped   bool      `json:"skipped,omitempty"`
}

// updateState holds the self-update machinery.
type updateState struct {
	mu       sync.Mutex
	checking bool
	verifier selfupdate.Verifier
	github   *selfupdate.GitHub
	runtimes map[string]runtimeInfo // per environment
	agentMu  sync.Mutex
	agentRun map[string]bool // environments with an active agent update
}

type runtimeInfo struct {
	runtime string
	at      time.Time
}

func (h *handlers) startUpdates() {
	o := h.opts.Updates
	h.upd = &updateState{runtimes: map[string]runtimeInfo{}, agentRun: map[string]bool{}}
	h.upd.verifier = o.Verifier
	if h.upd.verifier == nil {
		h.upd.verifier = &selfupdate.SigstoreVerifier{CacheDir: h.dataPath("sigstore")}
	}
	h.upd.github = o.GitHub
	if h.upd.github == nil {
		h.upd.github = &selfupdate.GitHub{Client: &http.Client{Timeout: 30 * time.Second}}
	}
	if h.opts.Store == nil {
		return
	}
	go h.reconcileUpdateRuns(h.bg)
	if !o.NoLoop && !o.CheckDisabled {
		go h.updateLoop(h.bg)
	}
}

func (h *handlers) dataPath(name string) string {
	if h.opts.DataDir == "" {
		return ""
	}
	return h.opts.DataDir + string(os.PathSeparator) + name
}

func (h *handlers) loadUpdateSettings(ctx context.Context) updateSettings {
	s := updateSettings{Channel: selfupdate.ChannelStable, AutoCheck: true, Notify: true}
	if raw, err := h.opts.Store.GetSetting(ctx, updateSettingsKey); err == nil {
		_ = json.Unmarshal([]byte(raw), &s)
	}
	if s.Channel != selfupdate.ChannelPrerelease {
		s.Channel = selfupdate.ChannelStable
	}
	return s
}

func (h *handlers) loadUpdateCheck(ctx context.Context) updateCheck {
	var c updateCheck
	if raw, err := h.opts.Store.GetSetting(ctx, updateCheckKey); err == nil {
		_ = json.Unmarshal([]byte(raw), &c)
	}
	return c
}

func (h *handlers) saveUpdateCheck(ctx context.Context, c updateCheck) {
	raw, err := json.Marshal(c)
	if err == nil {
		err = h.opts.Store.SetSetting(context.WithoutCancel(ctx), updateCheckKey, string(raw))
	}
	if err != nil {
		h.log.Warn("storing update check failed", "error", err)
	}
}

func (h *handlers) checkHour() int {
	if hr := h.opts.Updates.CheckHour; hr > 0 && hr < 24 {
		return hr
	}
	return 4
}

// updateLoop checks once a day at the check hour, and shortly after the
// start when the last check is older than a day.
func (h *handlers) updateLoop(ctx context.Context) {
	ctx = withActor(ctx, actor{Type: "system", Name: "update"})
	first := time.NewTimer(2 * time.Minute)
	defer first.Stop()
	for {
		now := time.Now()
		next := time.Date(now.Year(), now.Month(), now.Day(), h.checkHour(), 0, 0, 0, now.Location())
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		daily := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			daily.Stop()
			return
		case <-first.C:
			daily.Stop()
			if c := h.loadUpdateCheck(ctx); time.Since(c.CheckedAt) < 24*time.Hour {
				continue
			}
		case <-daily.C:
		}
		if s := h.loadUpdateSettings(ctx); s.AutoCheck {
			if err := h.runUpdateCheck(ctx); err != nil {
				h.log.Warn("update check failed", "error", err)
			}
		}
	}
}

// selfImage returns the image repository the server runs from (container
// installs), else ServerImageRepo.
func (h *handlers) selfImageRepo(ctx context.Context) string {
	self := h.detectInstall(ctx)
	if self.containerID == "" || h.opts.Docker == nil {
		return ServerImageRepo
	}
	c, err := h.localDocker(ctx)
	if err != nil {
		return ServerImageRepo
	}
	ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := c.ContainerInspect(ictx, self.containerID, client.ContainerInspectOptions{})
	if err != nil || res.Container.Config == nil {
		return ServerImageRepo
	}
	named, err := reference.ParseNormalizedNamed(res.Container.Config.Image)
	if err != nil {
		return ServerImageRepo
	}
	return named.Name()
}

func (h *handlers) localDocker(ctx context.Context) (*client.Client, error) {
	local, err := h.opts.Store.GetLocalEnvironment(ctx)
	if err != nil {
		return nil, errors.New("kein lokaler Docker-Host eingerichtet")
	}
	return h.opts.Docker.Get(local.ID)
}

func (h *handlers) updateRegistry() selfupdate.Registry {
	if r := h.opts.Updates.Registry; r != nil {
		return r
	}
	return h.registryChecker()
}

// runUpdateCheck looks for the newest release of the channel, reads its
// changelog and verifies its signature for this installation.
func (h *handlers) runUpdateCheck(ctx context.Context) error {
	if h.opts.Updates.CheckDisabled {
		return errors.New("die Update-Prüfung ist abgeschaltet (CON10ER_UPDATE_CHECK=false)")
	}
	h.upd.mu.Lock()
	if h.upd.checking {
		h.upd.mu.Unlock()
		return nil
	}
	h.upd.checking = true
	h.upd.mu.Unlock()
	defer func() {
		h.upd.mu.Lock()
		h.upd.checking = false
		h.upd.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	prev := h.loadUpdateCheck(ctx)
	settings := h.loadUpdateSettings(ctx)
	c := updateCheck{CheckedAt: time.Now().UTC(), Notified: prev.Notified}
	releases, err := h.upd.github.Releases(ctx)
	if err != nil {
		c.Error = "GitHub nicht erreichbar: " + err.Error()
		c.Latest, c.Notes, c.Verification = prev.Latest, prev.Notes, prev.Verification
		h.saveUpdateCheck(ctx, c)
		return errors.New(c.Error)
	}
	rel, ok := selfupdate.Latest(releases, settings.Channel)
	if !ok {
		h.saveUpdateCheck(ctx, c)
		return nil
	}
	c.Latest = &rel
	if notes, err := h.upd.github.Changelog(ctx, rel.Tag, rel.Version(), 6); err == nil {
		c.Notes = notes
	} else if prev.Latest != nil && prev.Latest.Tag == rel.Tag {
		c.Notes = prev.Notes
	}
	if selfupdate.Newer(rel.Version(), version.Version) {
		v := h.verifyRelease(ctx, rel)
		c.Verification = &v
		if settings.Notify && v.Verified && c.Notified != rel.Version() {
			c.Notified = rel.Version()
			h.notify(ctx, "", message{event: eventUpdateAvailable, severity: sevInfo,
				title: "CON10ER " + rel.Version() + " verfügbar",
				body:  fmt.Sprintf("Für CON10ER ist Version %s verfügbar (installiert: %s). Die Signatur ist geprüft.", rel.Version(), version.Version),
				link:  "/settings/server/updates"})
		}
	}
	h.saveUpdateCheck(ctx, c)
	return nil
}

// verifyRelease checks the signature of what an update would install: the
// image for container installs, SHA256SUMS (and later the binary) else.
func (h *handlers) verifyRelease(ctx context.Context, rel selfupdate.Release) (v updateVerification) {
	v = updateVerification{CheckedAt: time.Now().UTC(), Version: rel.Version(), Skipped: selfupdate.Skipped(h.upd.verifier)}
	defer func() {
		if v.Skipped && v.Verified {
			v.Message = "Signaturprüfung abgeschaltet (Test-Build)"
		}
	}()
	self := h.detectInstall(ctx)
	if self.kind == "container" {
		ref := h.selfImageRepo(ctx) + ":" + rel.Version()
		v.Artifact = ref
		digest, err := selfupdate.VerifyImage(ctx, h.updateRegistry(), h.upd.verifier, ref, rel.Version())
		if err != nil {
			v.Message = err.Error()
			return v
		}
		v.Verified, v.Digest, v.Message = true, digest, "Image-Signatur gültig"
		return v
	}
	v.Artifact = "SHA256SUMS"
	sums, okS := rel.Asset("SHA256SUMS")
	bundle, okB := rel.Asset("SHA256SUMS.sigstore.json")
	if !okS || !okB {
		v.Message = "Release ohne SHA256SUMS oder Signatur-Bundle"
		return v
	}
	if err := verifySums(ctx, h.opts.Updates.HTTPClient, h.upd.verifier, rel, sums, bundle); err != nil {
		v.Message = err.Error()
		return v
	}
	v.Verified, v.Message = true, "Signatur von SHA256SUMS gültig"
	return v
}

func verifySums(ctx context.Context, hc *http.Client, ver selfupdate.Verifier, rel selfupdate.Release, sums, bundle selfupdate.Asset) error {
	// The full check (binary + checksum) runs at install time; here only
	// the signed checksum list is fetched.
	_, err := selfupdate.FetchVerifiedSums(ctx, hc, ver, selfupdate.Release{Tag: rel.Tag, Assets: []selfupdate.Asset{sums, bundle}})
	return err
}

func (h *handlers) updateRunToAPI(_ context.Context, r store.UpdateRun, names map[string]string) api.UpdateRun {
	out := api.UpdateRun{Id: r.ID, Kind: api.UpdateRunKind(r.Kind), BatchId: r.BatchID, EnvironmentId: r.EnvironmentID,
		FromVersion: r.FromVersion, ToVersion: r.ToVersion, Status: api.UpdateRunStatus(r.Status), Step: r.Step, Steps: r.Steps,
		Message: r.Message, Actor: r.Actor, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt}
	if n, ok := names[r.EnvironmentID]; ok {
		out.EnvironmentName = ptr(n)
	}
	return out
}

func (h *handlers) updateStatus(ctx context.Context) (api.UpdateStatus, error) {
	s := h.loadUpdateSettings(ctx)
	c := h.loadUpdateCheck(ctx)
	self := h.detectInstall(ctx)
	out := api.UpdateStatus{
		CurrentVersion: version.Version,
		Settings:       api.UpdateSettings{Channel: api.UpdateSettingsChannel(s.Channel), AutoCheck: s.AutoCheck, Notify: s.Notify},
		CheckEnabled:   !h.opts.Updates.CheckDisabled,
		CheckHour:      ptr(h.checkHour()),
		InstallType:    api.UpdateStatusInstallType(self.kind),
		AgentTarget:    version.Version,
		Agents:         []api.UpdateAgent{},
		History:        []api.UpdateHistoryEntry{},
	}
	if !c.CheckedAt.IsZero() {
		out.LastCheckAt = ptr(c.CheckedAt)
	}
	if c.Error != "" {
		out.LastCheckError = ptr(c.Error)
	}
	if rel := c.Latest; rel != nil {
		out.Latest = &api.UpdateRelease{Version: rel.Version(), Tag: rel.Tag, PublishedAt: rel.PublishedAt, Prerelease: rel.Prerelease,
			Url: rel.HTMLURL, Notes: nonNil(c.Notes)}
		out.UpdateAvailable = selfupdate.Newer(rel.Version(), version.Version)
	}
	if v := c.Verification; v != nil && out.Latest != nil && v.Version == out.Latest.Version {
		out.Verification = &api.UpdateVerification{Verified: v.Verified, Identity: selfupdate.Identity(v.Version), Issuer: selfupdate.Issuer,
			Artifact: v.Artifact, Message: v.Message, CheckedAt: v.CheckedAt}
		if v.Skipped {
			out.Verification.Skipped = ptr(true)
		}
	}
	target := ""
	if out.Latest != nil {
		target = out.Latest.Version
	}
	switch self.kind {
	case "container":
		repo := h.selfImageRepo(ctx)
		if target == "" {
			target = version.Version
		}
		out.InstallDetail = repo + ":" + target
		if self.containerID == "" {
			out.CannotUpdateReason = ptr("Der eigene Container ist über den lokalen Docker-Host nicht zu finden (Docker-Socket eingebunden?)")
		}
	default:
		exe, err := selfupdate.WritableExecutable()
		out.InstallDetail = exe
		if err != nil {
			out.CannotUpdateReason = ptr(err.Error() + "; bitte von Hand aktualisieren")
		}
	}
	if out.CannotUpdateReason == nil && !out.UpdateAvailable {
		out.CannotUpdateReason = ptr("Kein neueres Release")
	}
	if out.CannotUpdateReason == nil && (out.Verification == nil || !out.Verification.Verified) {
		out.CannotUpdateReason = ptr("Signatur nicht geprüft")
	}
	out.CanUpdate = out.CannotUpdateReason == nil
	out.BackupConfigured = h.databaseBackupConfigured(ctx)

	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return out, err
	}
	names := map[string]string{}
	for _, e := range envs {
		names[e.ID] = e.Name
	}
	runs, err := h.opts.Store.ListUpdateRuns(ctx, 200)
	if err != nil {
		return out, err
	}
	lastAgentRun := map[string]store.UpdateRun{}
	for _, r := range runs {
		if r.Kind == store.UpdateKindServer && (r.Status == store.UpdateRunning || r.Status == store.UpdateQueued) && out.Run == nil {
			ar := h.updateRunToAPI(ctx, r, names)
			out.Run = &ar
		}
		if r.Kind == store.UpdateKindAgent {
			if _, ok := lastAgentRun[r.EnvironmentID]; !ok {
				lastAgentRun[r.EnvironmentID] = r
			}
		}
	}
	out.History = updateHistory(runs, 6)
	for _, e := range envs {
		if e.Kind != store.EnvironmentAgent || e.EnrollPending && e.AgentCertSerial == "" {
			continue
		}
		online := h.opts.Hub != nil && h.opts.Hub.Online(e.ID)
		ver := e.AgentVersion
		if online {
			if info, ok := h.opts.Hub.Info(e.ID); ok && info.AgentVersion != "" {
				ver = info.AgentVersion
			}
		}
		rt := agentRuntime(e.Runtime, h.envRuntime(ctx, e.ID, online))
		a := api.UpdateAgent{EnvironmentId: e.ID, Name: e.Name, Version: ver, Target: version.Version, Online: online,
			Runtime: api.UpdateAgentRuntime(rt)}
		switch {
		case selfupdate.Newer(version.Version, ver):
			a.State = api.UpdateAgentStateUpdate
		case ver == "":
			a.State = api.UpdateAgentStateUnknown
		default:
			a.State = api.UpdateAgentStateCurrent
		}
		if r, ok := lastAgentRun[e.ID]; ok {
			switch r.Status {
			case store.UpdateRunning:
				a.State = api.UpdateAgentStateRunning
			case store.UpdateQueued:
				a.State = api.UpdateAgentStateQueued
			case store.UpdateFailed, store.UpdateRolledBack:
				if a.State == api.UpdateAgentStateUpdate && r.ToVersion == version.Version {
					a.State = api.UpdateAgentStateFailed
				}
			}
			if r.Status == store.UpdateRunning || r.Status == store.UpdateQueued || a.State == api.UpdateAgentStateFailed {
				ar := h.updateRunToAPI(ctx, r, names)
				a.Run = &ar
			}
		}
		if !online && (a.State == api.UpdateAgentStateUpdate || a.State == api.UpdateAgentStateFailed) {
			a.State = api.UpdateAgentStateOffline
		}
		out.Agents = append(out.Agents, a)
	}
	return out, nil
}

// updateHistory folds agent runs of one batch into one entry.
func updateHistory(runs []store.UpdateRun, limit int) []api.UpdateHistoryEntry {
	out := []api.UpdateHistoryEntry{}
	batches := map[string]int{}
	for _, r := range runs {
		if r.Status == store.UpdateQueued || r.Status == store.UpdateRunning {
			continue
		}
		at := r.StartedAt
		if r.FinishedAt != nil {
			at = *r.FinishedAt
		}
		if r.Kind == store.UpdateKindAgent && r.BatchID != "" {
			if i, ok := batches[r.BatchID]; ok {
				e := &out[i]
				switch {
				case r.Status == store.UpdateSucceeded && e.Status != api.UpdateHistoryEntryStatusSucceeded:
					// Hosts counts the successful updates once one succeeded.
					e.Status, e.Hosts = api.UpdateHistoryEntryStatusSucceeded, 1
				case r.Status == store.UpdateSucceeded || e.Status != api.UpdateHistoryEntryStatusSucceeded:
					e.Hosts++
				}
				if r.FromVersion != "" && selfupdate.Newer(e.FromVersion, r.FromVersion) {
					e.FromVersion = r.FromVersion
				}
				continue
			}
		}
		if len(out) >= limit {
			continue
		}
		e := api.UpdateHistoryEntry{Kind: api.UpdateHistoryEntryKind(r.Kind), FromVersion: r.FromVersion, ToVersion: r.ToVersion,
			Status: api.UpdateHistoryEntryStatus(r.Status), Actor: r.Actor, At: at}
		if r.Message != "" {
			e.Message = ptr(r.Message)
		}
		if r.Kind == store.UpdateKindAgent {
			e.Hosts = 1
		}
		if r.Kind == store.UpdateKindAgent && r.BatchID != "" {
			batches[r.BatchID] = len(out)
		}
		out = append(out, e)
	}
	return out
}

// agentRuntime picks the runtime shown for an agent: the runtime chosen for
// the host wins over the guess from the Docker info (a Podman socket with its
// own storage root looks like Docker there) and stands in while the agent is
// offline.
func agentRuntime(stored, detected string) string {
	if stored == string(runtimes.Podman) || stored == string(runtimes.Swarm) || detected == "unknown" && stored != "" {
		return stored
	}
	return detected
}

// envRuntime reports docker, swarm or podman for online agents (cached for
// ten minutes).
func (h *handlers) envRuntime(ctx context.Context, envID string, online bool) string {
	h.upd.mu.Lock()
	ri, ok := h.upd.runtimes[envID]
	h.upd.mu.Unlock()
	if ok && time.Since(ri.at) < 10*time.Minute {
		return ri.runtime
	}
	if !online || h.opts.Docker == nil {
		if ok {
			return ri.runtime
		}
		return "unknown"
	}
	c, err := h.opts.Docker.Get(envID)
	if err != nil {
		return "unknown"
	}
	ictx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := c.Info(ictx, client.InfoOptions{})
	rt := "docker"
	switch {
	case err != nil:
		rt = "unknown"
	case strings.Contains(strings.ToLower(res.Info.DockerRootDir), "containers/storage") ||
		strings.Contains(strings.ToLower(res.Info.InitBinary), "podman"):
		rt = "podman"
	case string(res.Info.Swarm.LocalNodeState) == "active":
		rt = "swarm"
	}
	h.upd.mu.Lock()
	h.upd.runtimes[envID] = runtimeInfo{runtime: rt, at: time.Now()}
	h.upd.mu.Unlock()
	return rt
}

func (h *handlers) databaseBackupConfigured(ctx context.Context) bool {
	policies, err := h.opts.Store.ListBackupPolicies(ctx, "")
	if err != nil {
		return false
	}
	for _, p := range policies {
		sources, _, _ := decodePolicyParts(p)
		if isDatabasePolicy(sources) && sources[0].BeforeUpdate {
			return true
		}
	}
	return false
}

// ---- API ----

func (h *handlers) GetUpdates(ctx context.Context, _ api.GetUpdatesRequestObject) (api.GetUpdatesResponseObject, error) {
	if _, err := require(ctx, auth.PermSystemUpdate); err != nil {
		return nil, err
	}
	out, err := h.updateStatus(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetUpdates200JSONResponse(out), nil
}

func (h *handlers) UpdateUpdateSettings(ctx context.Context, req api.UpdateUpdateSettingsRequestObject) (api.UpdateUpdateSettingsResponseObject, error) {
	if _, err := require(ctx, auth.PermSystemUpdate); err != nil {
		return nil, err
	}
	b := req.Body
	s := updateSettings{Channel: string(b.Channel), AutoCheck: b.AutoCheck, Notify: b.Notify}
	if s.Channel != selfupdate.ChannelStable && s.Channel != selfupdate.ChannelPrerelease {
		return nil, badRequest("Unbekannter Kanal")
	}
	prev := h.loadUpdateSettings(ctx)
	raw, _ := json.Marshal(s)
	if err := h.opts.Store.SetSetting(ctx, updateSettingsKey, string(raw)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "update.settings", ResourceType: "server", ResourceName: "updates", Outcome: outcomeSuccess,
		Details: map[string]any{"channel": s.Channel, "autoCheck": s.AutoCheck, "notify": s.Notify}})
	if prev.Channel != s.Channel && !h.opts.Updates.CheckDisabled {
		// The newest release depends on the channel.
		if err := h.runUpdateCheck(ctx); err != nil {
			h.log.Warn("update check failed", "error", err)
		}
	}
	out, err := h.updateStatus(ctx)
	if err != nil {
		return nil, err
	}
	return api.UpdateUpdateSettings200JSONResponse(out), nil
}

func (h *handlers) CheckUpdates(ctx context.Context, _ api.CheckUpdatesRequestObject) (api.CheckUpdatesResponseObject, error) {
	if _, err := require(ctx, auth.PermSystemUpdate); err != nil {
		return nil, err
	}
	err := h.runUpdateCheck(ctx)
	details := map[string]any{}
	outcome := outcomeSuccess
	if err != nil {
		details["error"], outcome = err.Error(), outcomeFailure
	}
	h.audit(ctx, auditEntry{Action: "update.check", ResourceType: "server", ResourceName: "updates", Outcome: outcome, Details: details})
	out, serr := h.updateStatus(ctx)
	if serr != nil {
		return nil, serr
	}
	return api.CheckUpdates200JSONResponse(out), nil
}
