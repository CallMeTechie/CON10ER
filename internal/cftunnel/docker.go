package cftunnel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/proxy"
)

// Spec describes the cloudflared container of one host.
type Spec struct {
	Image string
	// Token is the tunnel token (passed as TUNNEL_TOKEN, never as argument,
	// so that it does not show up in process lists).
	Token    string
	TunnelID string
	// Version is the CON10ER version that manages the tunnel (label).
	Version string
	// Swarm makes the shared network an attachable overlay network, so
	// that the proxy service and the cloudflared container meet on it.
	Swarm bool
}

// Args returns the command line of the container.
func (s Spec) Args() []string {
	return []string{"tunnel", "--no-autoupdate", "--output", "json", "run"}
}

// Env returns the environment of the container.
func (s Spec) Env() []string { return []string{"TUNNEL_TOKEN=" + s.Token} }

// Hash identifies the configuration; a change recreates the container. The
// token enters only as a hash.
func (s Spec) Hash() string {
	h := sha256.New()
	_, _ = fmt.Fprintln(h, s.Image, s.Version, s.TunnelID, s.Token)
	for _, a := range s.Args() {
		_, _ = fmt.Fprintln(h, a)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Engine runs the tunnel on one Docker Engine (Docker, Podman or a Swarm
// manager, where cloudflared runs as a plain container).
type Engine struct {
	C *client.Client
}

// Status is what the engine reports about the cloudflared container.
type Status struct {
	// State: missing, created, running, restarting, exited, …
	State        string
	ContainerID  string
	Image        string
	Hash         string
	Version      string
	StartedAt    time.Time
	RestartCount int
	ExitCode     int
}

func isNotFound(err error) bool { return cerrdefs.IsNotFound(err) }

// Inspect returns the state of the container (State "missing" without one).
func (e Engine) Inspect(ctx context.Context) (Status, error) {
	res, err := e.C.ContainerInspect(ctx, ContainerName, client.ContainerInspectOptions{})
	if isNotFound(err) {
		return Status{State: "missing"}, nil
	}
	if err != nil {
		return Status{}, err
	}
	ct := res.Container
	st := Status{ContainerID: ct.ID, RestartCount: ct.RestartCount}
	if ct.State != nil {
		st.State, st.ExitCode = string(ct.State.Status), ct.State.ExitCode
		if t, err := time.Parse(time.RFC3339Nano, ct.State.StartedAt); err == nil {
			st.StartedAt = t
		}
	}
	if ct.Config != nil {
		st.Image = ct.Config.Image
		st.Hash = ct.Config.Labels[LabelHash]
		st.Version = ct.Config.Labels[LabelVersion]
	}
	return st, nil
}

// EnsureNetwork creates the network shared by cloudflared and the proxy.
func (e Engine) EnsureNetwork(ctx context.Context, swarmMode bool) error {
	if _, err := e.C.NetworkInspect(ctx, NetworkName, client.NetworkInspectOptions{}); err == nil {
		return nil
	} else if !isNotFound(err) {
		return err
	}
	opts := client.NetworkCreateOptions{Driver: "bridge", Labels: map[string]string{proxy.LabelRole: RoleTunnel}}
	if swarmMode {
		opts.Driver, opts.Attachable = "overlay", true
	}
	if _, err := e.C.NetworkCreate(ctx, NetworkName, opts); err != nil && !cerrdefs.IsConflict(err) {
		return fmt.Errorf("netz %s anlegen: %w", NetworkName, err)
	}
	return nil
}

// Apply creates or recreates the container when its configuration changed
// and starts it. The network must exist (EnsureNetwork).
func (e Engine) Apply(ctx context.Context, sp Spec) (Status, error) {
	hash := sp.Hash()
	cur, err := e.Inspect(ctx)
	if err != nil {
		return Status{}, err
	}
	if cur.State != "missing" && (cur.Hash != hash || cur.Image != sp.Image) {
		if _, err := e.C.ContainerRemove(ctx, ContainerName, client.ContainerRemoveOptions{Force: true}); err != nil && !isNotFound(err) {
			return Status{}, fmt.Errorf("alten Tunnel entfernen: %w", err)
		}
		cur = Status{State: "missing"}
	}
	if cur.State == "missing" {
		cfg := &container.Config{Image: sp.Image, Cmd: sp.Args(), Env: sp.Env(),
			Labels: map[string]string{proxy.LabelRole: RoleTunnel, LabelHash: hash, LabelVersion: sp.Version, LabelTunnel: sp.TunnelID}}
		hc := &container.HostConfig{
			RestartPolicy:  container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
			LogConfig:      container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "10m", "max-file": "3"}},
			SecurityOpt:    []string{"no-new-privileges:true"},
			CapDrop:        []string{"ALL"},
			ReadonlyRootfs: true,
		}
		nc := &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{NetworkName: {}}}
		created, err := e.C.ContainerCreate(ctx, client.ContainerCreateOptions{Name: ContainerName, Config: cfg, HostConfig: hc,
			NetworkingConfig: nc})
		if err != nil {
			return Status{}, fmt.Errorf("tunnel anlegen: %w", err)
		}
		cur.ContainerID = created.ID
	}
	if cur.State != "running" && cur.State != "restarting" {
		if _, err := e.C.ContainerStart(ctx, cur.ContainerID, client.ContainerStartOptions{}); err != nil {
			return Status{}, fmt.Errorf("tunnel starten: %w", err)
		}
	}
	return e.Inspect(ctx)
}

// Remove deletes the container. The network stays until RemoveNetwork
// (the proxy may still be connected).
func (e Engine) Remove(ctx context.Context) error {
	if _, err := e.C.ContainerRemove(ctx, ContainerName, client.ContainerRemoveOptions{Force: true}); err != nil && !isNotFound(err) {
		return err
	}
	return nil
}

// RemoveNetwork deletes the shared network; a network still in use stays.
func (e Engine) RemoveNetwork(ctx context.Context) error {
	if _, err := e.C.NetworkRemove(ctx, NetworkName, client.NetworkRemoveOptions{}); err != nil && !isNotFound(err) {
		return err
	}
	return nil
}

// Logs returns the output of the container since its last start (at most
// tail lines).
func (e Engine) Logs(ctx context.Context, id string, since time.Time, tail int) ([]byte, error) {
	opts := client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true}
	if !since.IsZero() {
		opts.Since = strconv.FormatInt(since.Unix(), 10)
	}
	if tail > 0 {
		opts.Tail = strconv.Itoa(tail)
	}
	rc, err := e.C.ContainerLogs(ctx, id, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	var out bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &out, io.LimitReader(rc, 16<<20)); err != nil && !errors.Is(err, io.EOF) {
		return out.Bytes(), err
	}
	return out.Bytes(), nil
}
