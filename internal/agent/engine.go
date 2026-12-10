package agent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/callmetechie/con10er/internal/runtimes"
)

// DefaultDockerHost picks the engine socket when CON10ER_DOCKER_HOST is not
// set: Docker's socket if it exists, otherwise Podman's rootful socket, then
// the rootless one of this user. The agent speaks the Docker API to all of
// them; Podman serves a Docker-compatible API on its socket.
func DefaultDockerHost(xdgRuntimeDir string) string {
	candidates := append([]string{"/var/run/docker.sock"}, runtimes.PodmanSockets(xdgRuntimeDir)...)
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && fi.Mode()&os.ModeSocket != 0 {
			return "unix://" + p
		}
	}
	return "unix:///var/run/docker.sock"
}

// engineInfo detects the runtime behind the agent's socket (cached).
type engineInfo struct {
	host string
	mu   sync.Mutex
	at   time.Time
	rt   runtimes.Runtime
	ver  string
}

func (e *engineInfo) get(ctx context.Context) (runtimes.Runtime, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.rt != "" && time.Since(e.at) < time.Minute {
		return e.rt, e.ver
	}
	rt, ver, err := detectEngine(ctx, e.host)
	if err != nil {
		return e.rt, e.ver
	}
	e.rt, e.ver, e.at = rt, ver, time.Now()
	return rt, ver
}

// detectEngine asks the engine's /version endpoint who it is.
func detectEngine(ctx context.Context, dockerHost string) (runtimes.Runtime, string, error) {
	u, err := url.Parse(dockerHost)
	if err != nil {
		return "", "", err
	}
	tr := &http.Transport{}
	base := "http://engine"
	switch u.Scheme {
	case "unix":
		p := u.Path
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", p)
		}
	default:
		base = "http://" + u.Host
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/version", nil)
	if err != nil {
		return "", "", err
	}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var v struct {
		Version    string
		Platform   struct{ Name string }
		Components []struct {
			Name    string
			Version string
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", "", err
	}
	comps := make([]runtimes.Component, 0, len(v.Components))
	for _, c := range v.Components {
		comps = append(comps, runtimes.Component{Name: strings.TrimSpace(c.Name), Version: c.Version})
	}
	rt, ver := runtimes.DetectFromVersion(v.Platform.Name, v.Version, comps)
	return rt, ver, nil
}
