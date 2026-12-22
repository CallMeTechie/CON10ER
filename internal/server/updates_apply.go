package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/selfupdate"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/tunnel"
	"github.com/callmetechie/con10er/internal/version"
)

// Steps of an agent update shown as "LÄUFT · n/3".
const agentUpdateSteps = 3

func (h *handlers) setRun(ctx context.Context, r *store.UpdateRun, status string, step int, msg string) {
	r.Status, r.Step, r.Message = status, step, msg
	if status != store.UpdateRunning && status != store.UpdateQueued {
		now := time.Now().UTC()
		r.FinishedAt = &now
	}
	if err := h.opts.Store.UpdateUpdateRun(context.WithoutCancel(ctx), *r); err != nil {
		h.log.Warn("storing update run failed", "run", r.ID, "error", err)
	}
}

func (h *handlers) ApplyServerUpdate(ctx context.Context, req api.ApplyServerUpdateRequestObject) (api.ApplyServerUpdateResponseObject, error) {
	p, err := require(ctx, auth.PermSystemUpdate)
	if err != nil {
		return nil, err
	}
	st, err := h.updateStatus(ctx)
	if err != nil {
		return nil, err
	}
	if st.Run != nil {
		return nil, errStatus(http.StatusConflict, "update_running", "Es läuft bereits ein Update")
	}
	if st.Latest == nil || st.Latest.Version != strings.TrimPrefix(req.Body.Version, "v") {
		return nil, errStatus(http.StatusConflict, "stale", "Die Version ist nicht mehr die neueste; bitte erneut prüfen")
	}
	if !st.CanUpdate {
		return nil, errStatus(http.StatusConflict, "cannot_update", deref(st.CannotUpdateReason))
	}
	c := h.loadUpdateCheck(ctx)
	rel := *c.Latest
	steps := 4
	run := store.UpdateRun{ID: uuid.NewString(), Kind: store.UpdateKindServer, FromVersion: version.Version, ToVersion: rel.Version(),
		Status: store.UpdateRunning, Step: 0, Steps: steps, Actor: p.User.Username, StartedAt: time.Now().UTC(), Message: "Wird vorbereitet"}
	if err := h.opts.Store.CreateUpdateRun(ctx, run); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "update.server", ResourceType: "server", ResourceID: run.ID, ResourceName: "con10er-server",
		Outcome: outcomeSuccess, Details: map[string]any{"from": version.Version, "to": rel.Version(), "install": string(st.InstallType),
			"backup": req.Body.Backup, "phase": "started"}})
	bctx := context.WithoutCancel(ctx)
	go h.runServerUpdate(bctx, &run, rel, string(st.InstallType), req.Body.Backup)
	return api.ApplyServerUpdate202JSONResponse(h.updateRunToAPI(ctx, run, nil)), nil
}

func (h *handlers) failServerUpdate(ctx context.Context, run *store.UpdateRun, err error) {
	h.log.Error("server update failed", "to", run.ToVersion, "error", err)
	h.setRun(ctx, run, store.UpdateFailed, run.Step, err.Error())
	h.audit(ctx, auditEntry{Action: "update.server", ResourceType: "server", ResourceID: run.ID, ResourceName: "con10er-server",
		Outcome: outcomeFailure, Details: map[string]any{"to": run.ToVersion, "error": err.Error()}})
}

func (h *handlers) runServerUpdate(ctx context.Context, run *store.UpdateRun, rel selfupdate.Release, kind string, withBackup bool) {
	if withBackup {
		h.setRun(ctx, run, store.UpdateRunning, 1, "Datenbank wird gesichert")
		if _, err := h.BackupDatabase(ctx, DatabaseBackupRequest{Reason: DatabaseBackupUpdate, UpdateTo: rel.Version(), Wait: true}); err != nil {
			if errors.Is(err, ErrNoDatabaseBackupPolicy) {
				err = errors.New("keine Backup-Richtlinie für die CON10ER-Datenbank mit „Vor Updates“ eingerichtet; ohne Backup aktualisieren oder Richtlinie anlegen")
			}
			h.failServerUpdate(ctx, run, fmt.Errorf("das Backup vor dem Update ist fehlgeschlagen: %w", err))
			return
		}
	}
	switch kind {
	case "container":
		h.updateContainer(ctx, run, rel)
	default:
		h.updateBinary(ctx, run, rel)
	}
}

func (h *handlers) updateContainer(ctx context.Context, run *store.UpdateRun, rel selfupdate.Release) {
	h.setRun(ctx, run, store.UpdateRunning, 2, "Signatur wird geprüft, Image wird geladen")
	self := h.detectInstall(ctx)
	if self.containerID == "" {
		h.failServerUpdate(ctx, run, errors.New("eigener Container nicht gefunden"))
		return
	}
	dc, err := h.localDocker(ctx)
	if err != nil {
		h.failServerUpdate(ctx, run, err)
		return
	}
	repo := h.selfImageRepo(ctx)
	digest, err := selfupdate.VerifyImage(ctx, h.updateRegistry(), h.upd.verifier, repo+":"+rel.Version(), rel.Version())
	if err != nil {
		h.failServerUpdate(ctx, run, err)
		return
	}
	image := repo + "@" + digest
	if err := pullImage(ctx, dc, image); err != nil {
		h.failServerUpdate(ctx, run, fmt.Errorf("beim Laden des Images: %w", err))
		return
	}
	ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
	res, err := dc.ContainerInspect(ictx, self.containerID, client.ContainerInspectOptions{})
	cancel()
	if err != nil {
		h.failServerUpdate(ctx, run, err)
		return
	}
	h.setRun(ctx, run, store.UpdateRunning, 3, "Container wird mit gleichen Einstellungen neu gestartet")
	dockerHost := h.opts.Updates.DockerHost
	if dockerHost == "" {
		dockerHost = "unix:///var/run/docker.sock"
	}
	helper, err := selfupdate.StartHelper(ctx, dc, selfupdate.HelperSpec{Old: res.Container, Image: image, Binary: ServerBinary,
		DockerHost: dockerHost, RunID: run.ID, FromVersion: version.Version})
	if err != nil {
		h.failServerUpdate(ctx, run, err)
		return
	}
	h.log.Info("update helper started; this container will be replaced", "helper", helper, "image", image)
}

func pullImage(ctx context.Context, dc *client.Client, image string) error {
	pctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	rc, err := dc.ImagePull(pctx, image, client.ImagePullOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	for msg, err := range docker.Progress(pctx, rc) {
		if err != nil {
			return err
		}
		if msg.Error != nil {
			return errors.New(msg.Error.Message)
		}
	}
	return nil
}

func (h *handlers) updateBinary(ctx context.Context, run *store.UpdateRun, rel selfupdate.Release) {
	h.setRun(ctx, run, store.UpdateRunning, 2, "Binary wird geladen und geprüft")
	exe, err := selfupdate.WritableExecutable()
	if err != nil {
		h.failServerUpdate(ctx, run, err)
		return
	}
	bin, err := selfupdate.FetchVerifiedBinary(ctx, h.opts.Updates.HTTPClient, h.upd.verifier, rel, "con10er-server")
	if err != nil {
		h.failServerUpdate(ctx, run, err)
		return
	}
	h.setRun(ctx, run, store.UpdateRunning, 3, "Binary wird ersetzt")
	if err := selfupdate.ReplaceExecutable(exe, bin); err != nil {
		h.failServerUpdate(ctx, run, fmt.Errorf("beim Ersetzen des Binarys: %w", err))
		return
	}
	h.setRun(ctx, run, store.UpdateRunning, 4, "Server wird neu gestartet")
	if h.opts.Updates.Restart == nil {
		h.failServerUpdate(ctx, run, errors.New("ein Neustart ist nicht möglich; bitte den Dienst neu starten"))
		return
	}
	h.log.Info("binary replaced, restarting", "path", exe, "to", rel.Version())
	h.opts.Updates.Restart()
}

// reconcileUpdateRuns finishes server runs left open by the previous
// process: succeeded when this process runs the target version, otherwise
// failed or rolled back (with the helper's last log lines).
func (h *handlers) reconcileUpdateRuns(ctx context.Context) {
	runs, err := h.opts.Store.OpenUpdateRuns(ctx)
	if err != nil {
		h.log.Warn("reading open update runs failed", "error", err)
		return
	}
	var dc *client.Client
	if h.opts.Docker != nil {
		dc, _ = h.localDocker(ctx)
	}
	for i := range runs {
		r := runs[i]
		switch {
		case r.Kind == store.UpdateKindServer && r.ToVersion == version.Version:
			h.setRun(ctx, &r, store.UpdateSucceeded, r.Steps, "Aktualisiert")
			h.auditSystem(ctx, "update.server", r.ID, outcomeSuccess, map[string]any{"from": r.FromVersion, "to": r.ToVersion, "phase": "finished"})
		case r.Kind == store.UpdateKindServer:
			msg, status := "Update abgebrochen (Server neu gestartet)", store.UpdateFailed
			if dc != nil {
				// Give a rolling-back helper time to exit.
				for range 30 {
					if code, logs, ok := selfupdate.HelperResult(ctx, dc, r.ID); ok {
						status = store.UpdateRolledBack
						msg = "Neuer Container nicht gesund, alte Version wieder gestartet"
						if code == 0 {
							status, msg = store.UpdateFailed, "Update nicht abgeschlossen"
						}
						if logs != "" {
							msg += ": " + logs
						}
						break
					}
					if time.Since(r.StartedAt) > 30*time.Minute {
						break
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(2 * time.Second):
					}
				}
			}
			h.setRun(ctx, &r, status, r.Step, msg)
			h.auditSystem(ctx, "update.server", r.ID, outcomeFailure, map[string]any{"to": r.ToVersion, "error": msg})
		case r.Kind == store.UpdateKindAgent && r.Status == store.UpdateRunning:
			h.setRun(ctx, &r, store.UpdateFailed, r.Step, "Unterbrochen durch Neustart des Servers")
		}
	}
	if dc == nil {
		return
	}
	// The helper of an update that just finished still waits for this
	// container to become healthy; remove it once it is done.
	for range 60 {
		if selfupdate.RemoveHelpers(ctx, dc) == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (h *handlers) auditSystem(ctx context.Context, action, id, outcome string, details map[string]any) {
	details["outcome"] = outcome
	if err := AuditSystem(ctx, h.opts.Store, action, "server", id, "con10er-server", details); err != nil {
		h.log.Warn("writing audit event failed", "error", err)
	}
}

// ---- agents ----

func (h *handlers) UpdateAgents(ctx context.Context, req api.UpdateAgentsRequestObject) (api.UpdateAgentsResponseObject, error) {
	p, err := require(ctx, auth.PermSystemUpdate)
	if err != nil {
		return nil, err
	}
	if h.opts.Hub == nil {
		return nil, errStatus(http.StatusConflict, "no_agents", "Agenten sind abgeschaltet (CON10ER_AGENTS=false)")
	}
	if _, ok := selfupdate.ParseVersion(version.Version); !ok {
		return nil, errStatus(http.StatusConflict, "dev_build", "Diese Server-Version hat keine Release-Version; Agenten lassen sich nicht passend aktualisieren")
	}
	st, err := h.updateStatus(ctx)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	if req.Body.EnvironmentIds != nil {
		for _, id := range *req.Body.EnvironmentIds {
			want[id] = true
		}
	}
	all := req.Body.All != nil && *req.Body.All
	batch := uuid.NewString()
	out := api.UpdateAgents202JSONResponse{}
	names := map[string]string{}
	for _, a := range st.Agents {
		names[a.EnvironmentId] = a.Name
	}
	for _, a := range st.Agents {
		if !all && !want[a.EnvironmentId] {
			continue
		}
		delete(want, a.EnvironmentId)
		if a.State == api.UpdateAgentStateRunning || a.State == api.UpdateAgentStateQueued || a.State == api.UpdateAgentStateCurrent {
			if !all {
				return nil, errStatus(http.StatusConflict, "not_needed", fmt.Sprintf("Der Agent %s ist aktuell oder wird schon aktualisiert", a.Name))
			}
			continue
		}
		if a.State == api.UpdateAgentStateUnknown {
			continue
		}
		run := store.UpdateRun{ID: uuid.NewString(), Kind: store.UpdateKindAgent, BatchID: batch, EnvironmentID: a.EnvironmentId,
			FromVersion: a.Version, ToVersion: version.Version, Status: store.UpdateQueued, Steps: agentUpdateSteps, Actor: p.User.Username,
			StartedAt: time.Now().UTC(), Message: "sobald online"}
		if a.Online {
			run.Status, run.Message = store.UpdateRunning, "Wird vorbereitet"
		}
		if err := h.opts.Store.CreateUpdateRun(ctx, run); err != nil {
			return nil, err
		}
		h.audit(ctx, auditEntry{Action: "update.agent", ResourceType: "environment", ResourceID: a.EnvironmentId, ResourceName: a.Name,
			EnvironmentID: a.EnvironmentId, Outcome: outcomeSuccess,
			Details: map[string]any{"from": a.Version, "to": version.Version, "phase": run.Status}})
		out = append(out, h.updateRunToAPI(ctx, run, names))
		if a.Online {
			go h.runAgentUpdate(context.WithoutCancel(ctx), run)
		}
	}
	if len(want) > 0 {
		return nil, errStatus(http.StatusNotFound, "not_found", "Unbekannter Agent")
	}
	return out, nil
}

// agentConnected starts queued agent updates of an environment.
func (h *handlers) agentConnectedForUpdates(envID string) {
	if h.upd == nil || h.opts.Store == nil {
		return
	}
	ctx := h.bg
	runs, err := h.opts.Store.OpenUpdateRuns(ctx)
	if err != nil {
		return
	}
	for _, r := range runs {
		if r.Kind == store.UpdateKindAgent && r.EnvironmentID == envID && r.Status == store.UpdateQueued {
			r.Status, r.Message = store.UpdateRunning, "Wird vorbereitet"
			if err := h.opts.Store.UpdateUpdateRun(ctx, r); err != nil {
				continue
			}
			go h.runAgentUpdate(ctx, r)
		}
	}
}

func (h *handlers) runAgentUpdate(ctx context.Context, run store.UpdateRun) {
	h.upd.agentMu.Lock()
	if h.upd.agentRun[run.EnvironmentID] {
		h.upd.agentMu.Unlock()
		return
	}
	h.upd.agentRun[run.EnvironmentID] = true
	h.upd.agentMu.Unlock()
	defer func() {
		h.upd.agentMu.Lock()
		delete(h.upd.agentRun, run.EnvironmentID)
		h.upd.agentMu.Unlock()
	}()
	fail := func(err error) {
		h.log.Warn("agent update failed", "env", run.EnvironmentID, "error", err)
		h.setRun(ctx, &run, store.UpdateFailed, run.Step, err.Error())
		_ = AuditSystem(ctx, h.opts.Store, "update.agent", "environment", run.EnvironmentID, "", map[string]any{"to": run.ToVersion, "error": err.Error()})
	}
	h.setRun(ctx, &run, store.UpdateRunning, 1, "Signatur wird geprüft")
	repo := h.agentImageRepo()
	digest, err := selfupdate.VerifyImage(ctx, h.updateRegistry(), h.upd.verifier, repo+":"+run.ToVersion, run.ToVersion)
	if err != nil {
		fail(err)
		return
	}
	h.setRun(ctx, &run, store.UpdateRunning, 2, "Image wird geladen")
	var resp agent.UpdateResponse
	if err := h.opts.Hub.agentPost(ctx, run.EnvironmentID, agent.UpdatePath, agent.UpdateRequest{Image: repo + "@" + digest, RunID: run.ID}, &resp); err != nil {
		fail(err)
		return
	}
	h.setRun(ctx, &run, store.UpdateRunning, 3, "Agent wird neu gestartet")
	wait := h.opts.Updates.AgentWait
	if wait <= 0 {
		wait = 5 * time.Minute
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
		if info, ok := h.opts.Hub.Info(run.EnvironmentID); ok && h.opts.Hub.Online(run.EnvironmentID) && info.AgentVersion == run.ToVersion {
			h.setRun(ctx, &run, store.UpdateSucceeded, agentUpdateSteps, "Aktualisiert")
			_ = AuditSystem(ctx, h.opts.Store, "update.agent", "environment", run.EnvironmentID, "", map[string]any{"to": run.ToVersion, "phase": "finished"})
			return
		}
	}
	fail(errors.New("der Agent hat sich nicht mit der neuen Version zurückgemeldet"))
}

func (h *handlers) agentImageRepo() string {
	img := h.opts.AgentImage
	if img == "" {
		return AgentImageRepo
	}
	if i := strings.LastIndex(img, "@"); i >= 0 {
		img = img[:i]
	}
	if i := strings.LastIndex(img, ":"); i > strings.LastIndex(img, "/") {
		img = img[:i]
	}
	return img
}

// agentPost sends a JSON request to an agent's own API through its tunnel.
func (h *Hub) agentPost(ctx context.Context, envID, path string, in, out any) error {
	h.mu.RLock()
	s := h.sessions[envID]
	h.mu.RUnlock()
	if s == nil || s.IsClosed() {
		return ErrAgentOffline
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+tunnel.AgentHost+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := tunnel.HTTPClient(s.Session).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed:
		return errors.New("der Agent kann sich nicht selbst aktualisieren (Version vor 0.2.0); bitte einmal von Hand aktualisieren")
	case res.StatusCode >= 300:
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return fmt.Errorf("der Agent meldet: %s", strings.TrimSpace(string(msg)))
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
	}
	return nil
}
