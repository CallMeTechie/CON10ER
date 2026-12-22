// Package docker manages the Docker Engine clients of all environments.
//
// Every environment is reached through the official Docker client. The local
// environment talks to the socket directly; remote environments (from M2) use
// the same client with a dialer that runs over the agent tunnel, so the code
// above this package does not care where a host is.
package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/version"
)

// ErrUnknownEnvironment is returned for environment IDs without a client.
var ErrUnknownEnvironment = errors.New("unknown environment")

// Registry maps environment IDs to Docker clients.
type Registry struct {
	mu      sync.RWMutex
	clients map[string]*client.Client
	dialers map[string]func(ctx context.Context) (net.Conn, error)
	socks   map[string]net.Listener
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{clients: map[string]*client.Client{}, dialers: map[string]func(ctx context.Context) (net.Conn, error){},
		socks: map[string]net.Listener{}}
}

// AddLocal connects an environment to a Docker host address such as
// unix:///var/run/docker.sock. The connection is established lazily.
func (r *Registry) AddLocal(envID, host string) error {
	c, err := client.New(
		client.WithHost(host),
		client.WithUserAgent("con10er/"+version.Version),
	)
	if err != nil {
		return fmt.Errorf("docker client for %s: %w", host, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.clients[envID]; ok {
		_ = old.Close()
	}
	r.clients[envID] = c
	return nil
}

// AddRemote registers an environment whose Docker API is reached through
// dial (an agent tunnel or a TLS connection). dial is called per connection,
// so a reconnecting agent is picked up without re-registering.
func (r *Registry) AddRemote(envID string, dial func(ctx context.Context) (net.Conn, error)) error {
	c, err := NewDialed(dial)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.clients[envID]; ok {
		_ = old.Close()
	}
	r.clients[envID] = c
	r.dialers[envID] = dial
	return nil
}

// NewDialed returns a client whose connections come from dial.
func NewDialed(dial func(ctx context.Context) (net.Conn, error)) (*client.Client, error) {
	return client.New(
		client.WithHost("tcp://agent.con10er.invalid:2375"),
		client.WithDialContext(func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }),
		client.WithUserAgent("con10er/"+version.Version),
	)
}

// AddShared registers an environment whose Docker API is reached through dial,
// while tools such as docker compose use socket (see SocketFor).
func (r *Registry) AddShared(envID string, dial, socket func(ctx context.Context) (net.Conn, error)) error {
	if err := r.AddRemote(envID, dial); err != nil {
		return err
	}
	r.mu.Lock()
	r.dialers[envID] = socket
	r.mu.Unlock()
	return nil
}

// Remove drops the client of an environment.
func (r *Registry) Remove(envID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.clients[envID]; ok {
		_ = c.Close()
		delete(r.clients, envID)
	}
	delete(r.dialers, envID)
	if l, ok := r.socks[envID]; ok {
		_ = l.Close()
		delete(r.socks, envID)
	}
}

// Get returns the client of an environment.
func (r *Registry) Get(envID string) (*client.Client, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.clients[envID]
	if !ok {
		return nil, ErrUnknownEnvironment
	}
	return c, nil
}

// Close closes all clients and proxy sockets.
func (r *Registry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, c := range r.clients {
		_ = c.Close()
		delete(r.clients, id)
	}
	for id, l := range r.socks {
		_ = l.Close()
		delete(r.socks, id)
	}
}

// SocketFor returns a DOCKER_HOST value for tools such as docker compose that
// cannot use the registry's dialer: a private Unix socket in dir that forwards
// every connection through the environment's dial function (TLS material stays
// in memory). ErrUnknownEnvironment for environments without a dialer.
func (r *Registry) SocketFor(envID, dir string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l, ok := r.socks[envID]; ok {
		return "unix://" + l.Addr().String(), nil
	}
	dial, ok := r.dialers[envID]
	if !ok {
		return "", ErrUnknownEnvironment
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "direct-"+envID+".sock")
	_ = os.Remove(path)
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "unix", path)
	if err != nil {
		return "", err
	}
	_ = os.Chmod(path, 0o600)
	r.socks[envID] = l
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go pipe(c, dial)
		}
	}()
	return "unix://" + path, nil
}

func pipe(c net.Conn, dial func(ctx context.Context) (net.Conn, error)) {
	defer func() { _ = c.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	up, err := dial(ctx)
	cancel()
	if err != nil {
		return
	}
	defer func() { _ = up.Close() }()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, c); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
	<-done
}

// Ping checks reachability with a short timeout.
func Ping(ctx context.Context, c *client.Client) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := c.Ping(ctx, client.PingOptions{})
	return err
}

// IsNotFound reports whether err means the object does not exist.
func IsNotFound(err error) bool { return cerrdefs.IsNotFound(err) }

// IsConflict reports whether err is a state conflict (e.g. removing a running container).
func IsConflict(err error) bool { return cerrdefs.IsConflict(err) || cerrdefs.IsNotModified(err) }

// IsUnavailable reports whether the daemon could not be reached.
func IsUnavailable(err error) bool {
	return client.IsErrConnectionFailed(err) || cerrdefs.IsUnavailable(err) || errors.Is(err, context.DeadlineExceeded)
}

// ProtectedLabel marks containers that belong to CON10ER itself.
const ProtectedLabel = "io.con10er.role"

// ComposeProjectLabel is set by Docker Compose on every container of a project.
const ComposeProjectLabel = "com.docker.compose.project"

// ContainerName returns the primary name without the leading slash.
func ContainerName(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return strings.TrimPrefix(names[0], "/")
}
