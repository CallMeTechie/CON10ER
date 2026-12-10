package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// Labels of the helper container that replaces a container.
const (
	LabelPurpose    = "io.con10er.purpose"
	PurposeUpdate   = "self-update"
	LabelUpdateRun  = "io.con10er.update-run"
	LabelOldVersion = "io.con10er.update-from"
	HelperCommand   = "update-helper"
)

// RecreateOptions configures Recreate.
type RecreateOptions struct {
	// Container is the ID or name of the container to replace.
	Container string
	// Image is the new image (repository@digest).
	Image string
	// Wait delays the start, so the caller can still answer its request.
	Wait time.Duration
	// HealthTimeout bounds the wait for the new container (default 3 min).
	HealthTimeout time.Duration
	// StableFor is how long a container without healthcheck must keep
	// running to count as started (default 15 s).
	StableFor time.Duration
	Logger    *slog.Logger
}

// Recreate replaces a container with one of a new image and otherwise the
// same configuration (name, environment, mounts, anonymous volumes, ports,
// networks, restart policy, labels). When the new container does not become
// healthy, it is removed and the old one started again.
func Recreate(ctx context.Context, dc client.APIClient, o RecreateOptions) error {
	log := o.Logger
	if log == nil {
		log = slog.Default()
	}
	if o.HealthTimeout <= 0 {
		o.HealthTimeout = 3 * time.Minute
	}
	if o.StableFor <= 0 {
		o.StableFor = 15 * time.Second
	}
	if o.Wait > 0 {
		select {
		case <-time.After(o.Wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	res, err := dc.ContainerInspect(ctx, o.Container, client.ContainerInspectOptions{})
	if err != nil {
		return fmt.Errorf("alten Container lesen: %w", err)
	}
	old := res.Container
	name := strings.TrimPrefix(old.Name, "/")
	create := NewContainerConfig(old, o.Image)
	backupName := fmt.Sprintf("%s-c10old-%d", name, time.Now().Unix())

	log.Info("stopping old container", "container", name, "id", short(old.ID))
	if _, err := dc.ContainerRename(ctx, old.ID, client.ContainerRenameOptions{NewName: backupName}); err != nil {
		return fmt.Errorf("alten Container umbenennen: %w", err)
	}
	timeout := 30
	if _, err := dc.ContainerStop(ctx, old.ID, client.ContainerStopOptions{Timeout: &timeout}); err != nil {
		_, _ = dc.ContainerRename(context.WithoutCancel(ctx), old.ID, client.ContainerRenameOptions{NewName: name})
		return fmt.Errorf("alten Container stoppen: %w", err)
	}

	rollback := func(cause error, newID string) error {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		log.Warn("update failed, rolling back", "error", cause)
		if newID != "" {
			_, _ = dc.ContainerRemove(rctx, newID, client.ContainerRemoveOptions{Force: true})
		}
		var errs []error
		if _, err := dc.ContainerRename(rctx, old.ID, client.ContainerRenameOptions{NewName: name}); err != nil {
			errs = append(errs, fmt.Errorf("zurückbenennen: %w", err))
		}
		if _, err := dc.ContainerStart(rctx, old.ID, client.ContainerStartOptions{}); err != nil {
			errs = append(errs, fmt.Errorf("alten Container starten: %w", err))
		}
		if len(errs) > 0 {
			return fmt.Errorf("%w; Zurückrollen fehlgeschlagen: %w", cause, errors.Join(errs...))
		}
		return fmt.Errorf("%w (zurückgerollt)", cause)
	}

	create.Name = name
	created, err := dc.ContainerCreate(ctx, create)
	if err != nil {
		return rollback(fmt.Errorf("neuen Container anlegen: %w", err), "")
	}
	log.Info("starting new container", "container", name, "id", short(created.ID), "image", o.Image)
	if _, err := dc.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		return rollback(fmt.Errorf("neuen Container starten: %w", err), created.ID)
	}
	if err := WaitHealthy(ctx, dc, created.ID, o.HealthTimeout, o.StableFor); err != nil {
		return rollback(err, created.ID)
	}
	log.Info("new container is healthy, removing the old one", "container", name)
	if _, err := dc.ContainerRemove(ctx, old.ID, client.ContainerRemoveOptions{Force: true}); err != nil && !errdefs.IsNotFound(err) {
		log.Warn("removing old container failed", "error", err)
	}
	return nil
}

// NewContainerConfig derives the create request of the replacement from the
// inspected old container.
func NewContainerConfig(old container.InspectResponse, image string) client.ContainerCreateOptions {
	cfg := container.Config{}
	if old.Config != nil {
		cfg = *old.Config
	}
	cfg.Image = image
	// Docker sets the hostname to the short container ID unless one was
	// given; keep only an explicit one.
	if cfg.Hostname != "" && strings.HasPrefix(old.ID, cfg.Hostname) {
		cfg.Hostname = ""
	}
	cfg.Labels = maps.Clone(cfg.Labels)

	hc := container.HostConfig{}
	if old.HostConfig != nil {
		hc = *old.HostConfig
	}
	hc.Mounts = slices.Clone(hc.Mounts)
	// Anonymous volumes are not part of the host config: mount them again
	// by name so the data stays.
	covered := map[string]bool{}
	for _, b := range hc.Binds {
		parts := strings.Split(b, ":")
		if len(parts) >= 2 {
			covered[path.Clean(parts[1])] = true
		}
	}
	for _, m := range hc.Mounts {
		covered[path.Clean(m.Target)] = true
	}
	for _, m := range old.Mounts {
		if m.Type == mount.TypeVolume && m.Name != "" && !covered[path.Clean(m.Destination)] {
			hc.Mounts = append(hc.Mounts, mount.Mount{Type: mount.TypeVolume, Source: m.Name, Target: m.Destination, ReadOnly: !m.RW})
		}
	}

	var nc *network.NetworkingConfig
	mode := string(hc.NetworkMode)
	if old.NetworkSettings != nil && len(old.NetworkSettings.Networks) > 0 && mode != "host" && mode != "none" && !strings.HasPrefix(mode, "container:") {
		nc = &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{}}
		for netName, ep := range old.NetworkSettings.Networks {
			if ep == nil {
				continue
			}
			aliases := slices.DeleteFunc(slices.Clone(ep.Aliases), func(a string) bool { return strings.HasPrefix(old.ID, a) })
			nc.EndpointsConfig[netName] = &network.EndpointSettings{IPAMConfig: ep.IPAMConfig, Links: ep.Links, Aliases: aliases,
				DriverOpts: ep.DriverOpts, GwPriority: ep.GwPriority}
		}
	}
	return client.ContainerCreateOptions{Config: &cfg, HostConfig: &hc, NetworkingConfig: nc}
}

// WaitHealthy waits until a container is healthy (with healthcheck) or has
// been running for stable (without). It fails when the container stops or
// becomes unhealthy.
func WaitHealthy(ctx context.Context, dc client.APIClient, id string, timeout, stable time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var runningSince time.Time
	for {
		res, err := dc.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		if err != nil {
			return fmt.Errorf("neuen Container prüfen: %w", err)
		}
		st := res.Container.State
		switch {
		case st == nil:
		case !st.Running:
			return fmt.Errorf("neuer Container läuft nicht (Exit-Code %d)%s", st.ExitCode, tailLogs(ctx, dc, id))
		case st.Health != nil && st.Health.Status == container.Healthy:
			return nil
		case st.Health != nil && st.Health.Status == container.Unhealthy:
			return fmt.Errorf("neuer Container meldet Healthcheck „unhealthy“%s", tailLogs(ctx, dc, id))
		case st.Health == nil || st.Health.Status == container.NoHealthcheck:
			if runningSince.IsZero() {
				runningSince = time.Now()
			} else if time.Since(runningSince) >= stable {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("neuer Container wurde nicht rechtzeitig bereit")
		case <-time.After(time.Second):
		}
	}
}

func tailLogs(ctx context.Context, dc client.APIClient, id string) string {
	lines := tailLines(ctx, dc, id)
	if len(lines) == 0 {
		return ""
	}
	return ": " + strings.Join(lines, " | ")
}

// tailLines returns the last log lines of a container.
func tailLines(ctx context.Context, dc client.APIClient, id string) []string {
	lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	rc, err := dc.ContainerLogs(lctx, id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Tail: "5"})
	if err != nil {
		return nil
	}
	defer func() { _ = rc.Close() }()
	b, _ := io.ReadAll(io.LimitReader(rc, 4096))
	// Strip the 8-byte stream headers of non-TTY logs.
	var lines []string
	for len(b) >= 8 && (b[0] == 1 || b[0] == 2) {
		n := int(b[4])<<24 | int(b[5])<<16 | int(b[6])<<8 | int(b[7])
		if 8+n > len(b) {
			break
		}
		lines = append(lines, strings.TrimSpace(string(b[8:8+n])))
		b = b[8+n:]
	}
	return lines
}

func short(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// HelperSpec describes the short-lived helper container that replaces a
// container of the same host.
type HelperSpec struct {
	// Old is the inspected container to replace.
	Old container.InspectResponse
	// Image is the new image (repository@digest); the helper runs it too.
	Image string
	// Binary is the path of the program in the image, e.g.
	// /usr/local/bin/con10er-server.
	Binary string
	// DockerHost is the Docker address inside the old container
	// (unix:///var/run/docker.sock); its socket mount is reused.
	DockerHost string
	// RunID labels the helper for later clean-up.
	RunID string
	// FromVersion is recorded as label.
	FromVersion string
}

// StartHelper creates and starts the helper container. It runs the new
// image's binary with "update-helper", which calls Recreate.
func StartHelper(ctx context.Context, dc client.APIClient, s HelperSpec) (string, error) {
	sock := strings.TrimPrefix(s.DockerHost, "unix://")
	var binds []string
	if strings.HasPrefix(s.DockerHost, "unix://") {
		found := false
		for _, m := range s.Old.Mounts {
			if m.Type == mount.TypeBind && path.Clean(m.Destination) == path.Clean(sock) {
				binds = append(binds, m.Source+":"+sock)
				found = true
			}
		}
		if !found {
			return "", errors.New("der Docker-Socket ist nicht in den Container eingebunden")
		}
	}
	user, groups := "", []string(nil)
	if s.Old.Config != nil {
		user = s.Old.Config.User
	}
	if s.Old.HostConfig != nil {
		groups = s.Old.HostConfig.GroupAdd
	}
	netMode := container.NetworkMode("none")
	if !strings.HasPrefix(s.DockerHost, "unix://") && s.Old.HostConfig != nil {
		netMode = s.Old.HostConfig.NetworkMode // TCP Docker host: same network as before
	}
	name := strings.TrimPrefix(s.Old.Name, "/") + "-c10update-" + s.RunID[:min(8, len(s.RunID))]
	created, err := dc.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image:      s.Image,
			User:       user,
			Entrypoint: []string{s.Binary},
			Cmd:        []string{HelperCommand, "--container", s.Old.ID, "--image", s.Image},
			Env:        []string{"CON10ER_DOCKER_HOST=" + s.DockerHost, "CON10ER_LOG_FORMAT=json"},
			Labels: map[string]string{LabelPurpose: PurposeUpdate, LabelUpdateRun: s.RunID, LabelOldVersion: s.FromVersion,
				"io.con10er.role": "update-helper"},
			// The image's healthcheck is for the server, not the helper.
			Healthcheck: &container.HealthConfig{Test: []string{"NONE"}},
		},
		HostConfig: &container.HostConfig{
			Binds:          binds,
			GroupAdd:       groups,
			NetworkMode:    netMode,
			SecurityOpt:    []string{"no-new-privileges:true"},
			CapDrop:        []string{"ALL"},
			ReadonlyRootfs: true,
		},
	})
	if err != nil {
		return "", fmt.Errorf("beim Anlegen des Hilfscontainers: %w", err)
	}
	if _, err := dc.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		_, _ = dc.ContainerRemove(context.WithoutCancel(ctx), created.ID, client.ContainerRemoveOptions{Force: true})
		return "", fmt.Errorf("beim Start des Hilfscontainers: %w", err)
	}
	return created.ID, nil
}

// HelperResult reads the outcome of a finished helper container of a run:
// its exit code and last log lines. ok is false when none was found.
func HelperResult(ctx context.Context, dc client.APIClient, runID string) (exit int, logs string, ok bool) {
	list, err := dc.ContainerList(ctx, client.ContainerListOptions{All: true,
		Filters: make(client.Filters).Add("label", LabelUpdateRun+"="+runID)})
	if err != nil || len(list.Items) == 0 {
		return 0, "", false
	}
	id := list.Items[0].ID
	res, err := dc.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil || res.Container.State == nil || res.Container.State.Running {
		return 0, "", false
	}
	return res.Container.State.ExitCode, helperError(tailLines(ctx, dc, id)), true
}

// helperError picks the error of the helper's last JSON log line that has
// one; other output is returned as is.
func helperError(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		var line struct {
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(lines[i]), &line) == nil && line.Error != "" {
			return line.Error
		}
	}
	return strings.Join(lines, " | ")
}

// RemoveHelpers removes finished helper containers. It returns how many
// are still running.
func RemoveHelpers(ctx context.Context, dc client.APIClient) int {
	list, err := dc.ContainerList(ctx, client.ContainerListOptions{All: true,
		Filters: make(client.Filters).Add("label", LabelPurpose+"="+PurposeUpdate)})
	if err != nil {
		return 0
	}
	running := 0
	for _, c := range list.Items {
		if c.State == container.StateRunning {
			running++
			continue
		}
		_, _ = dc.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true})
	}
	return running
}

var mountIDRE = regexp.MustCompile(`/containers/([0-9a-f]{64})/(hostname|hosts|resolv\.conf)`)

// OwnContainerID returns the ID of the Docker container this process runs
// in, read from the bind mounts Docker adds (/etc/hostname and friends), or
// "" outside containers.
func OwnContainerID() string {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	if m := mountIDRE.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}
