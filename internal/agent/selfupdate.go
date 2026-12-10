package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/distribution/reference"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/selfupdate"
	"github.com/callmetechie/con10er/internal/version"
)

// UpdatePath starts the self-update of the agent (POST, JSON UpdateRequest).
const UpdatePath = "/_agent/update"

// AgentBinary is the path of the agent in its image.
const AgentBinary = "/usr/local/bin/con10er-agent"

// UpdateRequest asks the agent to replace its own container.
type UpdateRequest struct {
	// Image is repository@sha256:… of the same repository the agent runs;
	// the server verified its signature.
	Image string `json:"image"`
	// RunID labels the helper container.
	RunID string `json:"runId"`
}

// UpdateResponse answers UpdateRequest.
type UpdateResponse struct {
	Helper string `json:"helper"`
}

var digestRefRE = regexp.MustCompile(`@sha256:[a-f0-9]{64}$`)

// serveUpdate pulls the new image and starts the helper container that
// recreates the agent's container. Only images of the agent's own
// repository, pinned by digest, are accepted.
func (a *Agent) serveUpdate(w http.ResponseWriter, r *http.Request) {
	var req UpdateRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil || req.Image == "" || req.RunID == "" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	id, err := a.selfUpdate(r.Context(), req)
	if err != nil {
		a.log.Warn("self-update refused", "image", req.Image, "error", err)
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	a.log.Info("self-update started", "image", req.Image, "helper", id, "from", version.Version)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(UpdateResponse{Helper: id})
}

func (a *Agent) selfUpdate(ctx context.Context, req UpdateRequest) (string, error) {
	if !digestRefRE.MatchString(req.Image) {
		return "", errors.New("das Image muss per Digest angegeben sein")
	}
	dc, err := client.New(client.WithHost(a.cfg.DockerHost))
	if err != nil {
		return "", err
	}
	defer func() { _ = dc.Close() }()
	host, err := os.Hostname()
	if err != nil {
		return "", err
	}
	ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := dc.ContainerInspect(ictx, host, client.ContainerInspectOptions{})
	if err != nil || res.Container.Config == nil || !strings.HasPrefix(res.Container.ID, host) {
		// Host network: the hostname is the host's; use the ID from the mount table.
		id := selfupdate.OwnContainerID()
		if id == "" {
			return "", errors.New("der Agent läuft nicht als Container; bitte von Hand aktualisieren")
		}
		if res, err = dc.ContainerInspect(ictx, id, client.ContainerInspectOptions{}); err != nil || res.Container.Config == nil {
			return "", errors.New("der eigene Container ist nicht lesbar; bitte von Hand aktualisieren")
		}
	}
	same, err := sameRepository(res.Container.Config.Image, req.Image)
	if err != nil {
		return "", err
	}
	if !same {
		return "", fmt.Errorf("das Image gehört nicht zum Repository des Agenten (%s)", res.Container.Config.Image)
	}
	pctx, pcancel := context.WithTimeout(ctx, 10*time.Minute)
	defer pcancel()
	rc, err := dc.ImagePull(pctx, req.Image, client.ImagePullOptions{})
	if err != nil {
		return "", fmt.Errorf("beim Laden des Images: %w", err)
	}
	for msg, err := range rc.JSONMessages(pctx) {
		if err != nil {
			_ = rc.Close()
			return "", fmt.Errorf("beim Laden des Images: %w", err)
		}
		if msg.Error != nil {
			_ = rc.Close()
			return "", fmt.Errorf("beim Laden des Images: %s", msg.Error.Message)
		}
	}
	_ = rc.Close()
	return selfupdate.StartHelper(ctx, dc, selfupdate.HelperSpec{Old: res.Container, Image: req.Image, Binary: AgentBinary,
		DockerHost: a.cfg.DockerHost, RunID: req.RunID, FromVersion: version.Version})
}

// sameRepository reports whether two image references name the same
// repository.
func sameRepository(current, next string) (bool, error) {
	a, err := reference.ParseNormalizedNamed(current)
	if err != nil {
		// The agent was started from an image ID: accept only the official
		// repository.
		a, _ = reference.ParseNormalizedNamed("ghcr.io/callmetechie/con10er-agent")
	}
	b, err := reference.ParseNormalizedNamed(next)
	if err != nil {
		return false, fmt.Errorf("ungültiges Image: %w", err)
	}
	return a.Name() == b.Name(), nil
}

// CleanupUpdateHelpers removes the helper container of a finished
// self-update; after an update it is still waiting for the new agent to be
// stable, so it is checked a few times.
func CleanupUpdateHelpers(ctx context.Context, dockerHost string) {
	dc, err := client.New(client.WithHost(dockerHost))
	if err != nil {
		return
	}
	defer func() { _ = dc.Close() }()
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
