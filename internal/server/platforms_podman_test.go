package server

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/edge"
	"github.com/callmetechie/con10er/internal/edgeproxy"
	"github.com/callmetechie/con10er/internal/store"
)

// podmanProject starts a busybox web server as service "web" of a Compose
// project on its own network of a Podman engine.
func podmanProject(t *testing.T, c *client.Client, project, body string) string {
	t.Helper()
	ctx := context.Background()
	nw := project + "_default"
	if _, err := c.NetworkCreate(ctx, nw, client.NetworkCreateOptions{Driver: "bridge"}); err != nil && !strings.Contains(err.Error(), "exists") {
		t.Fatal(err)
	}
	ct, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{Name: project + "-web-1",
		Config: &container.Config{Image: "mirror.gcr.io/library/busybox:1.37",
			Cmd:    []string{"sh", "-c", "echo " + body + " > /i.html; httpd -f -p 8080 -h /"},
			Labels: map[string]string{"com.docker.compose.project": project, "com.docker.compose.service": "web"}},
		HostConfig:       &container.HostConfig{},
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{nw: {}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = c.ContainerRemove(context.Background(), ct.ID, client.ContainerRemoveOptions{Force: true})
		_, _ = c.NetworkRemove(context.Background(), nw, client.NetworkRemoveOptions{})
	})
	if _, err := c.ContainerStart(ctx, ct.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
	return nw
}

// TestPlatformsPodman checks Podman over its Docker-compatible socket:
// CON10ER_TEST_PODMAN_SOCKET (rootful, e.g. podman system service) and
// CON10ER_TEST_PODMAN_ROOTLESS_SOCKET (podman system service of an
// unprivileged user); both engines need mirror.gcr.io/library/busybox:1.37.
// Rootful: detected as Podman, CON10ER Edge dials the container directly.
// Rootless: detected as rootless; Edge needs the agent (the container
// addresses are only reachable inside the user's network namespace, where
// a container such as the agent reaches them).
func TestPlatformsPodman(t *testing.T) {
	rootful, rootless := os.Getenv("CON10ER_TEST_PODMAN_SOCKET"), os.Getenv("CON10ER_TEST_PODMAN_ROOTLESS_SOCKET")
	if rootful == "" && rootless == "" {
		t.Skip("no Podman socket configured")
	}
	e := newEnvWith(t, func(o *Options) { o.Gateway.Interval, o.Edge.Interval = -1, time.Hour })
	admin := e.admin()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	add := func(id, sock string) (*client.Client, api.Environment) {
		host := "unix://" + sock
		env := store.Environment{ID: id, Name: id, Kind: store.EnvironmentSocket, Runtime: "podman", DockerHost: host, CreatedAt: time.Now()}
		if err := e.db.CreateEnvironment(ctx, env); err != nil {
			t.Fatal(err)
		}
		if err := e.h.opts.Docker.AddLocal(id, host); err != nil {
			t.Fatal(err)
		}
		c, err := e.h.opts.Docker.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		var out api.Environment
		if code := admin.do("GET", "/environments/"+id, nil, &out); code != 200 || out.Status != "online" || *out.Runtime != "podman" {
			t.Fatalf("%s: %d %+v", id, code, out)
		}
		return c, out
	}
	if rootful != "" {
		c, env := add("env-podman", rootful)
		if deref(env.Rootless) {
			t.Fatal("rootful engine reported rootless")
		}
		nw := podmanProject(t, c, "c10pm", "podman-ok")
		if st, msg := e.h.edgeTargetState(store.Environment{ID: env.Id, Kind: store.EnvironmentSocket, Runtime: "podman"}); st != "edge_direct" {
			t.Fatalf("state %s %s", st, msg)
		}
		var conn interface{ Close() error }
		var out string
		var err error
		for range 20 {
			c2, derr := (edgeDialer{e.h}).DialTarget(ctx, edge.Target{Kind: edge.TargetLocal, EnvID: env.Id, Project: "c10pm", Service: "web",
				Network: nw, Port: 8080})
			if derr == nil {
				conn = c2
				out, err = httpOver(c2, "x", "/i.html")
				if err == nil && strings.Contains(out, "podman-ok") {
					break
				}
			}
			err = derr
			time.Sleep(300 * time.Millisecond)
		}
		if conn != nil {
			_ = conn.Close()
		}
		if !strings.Contains(out, "podman-ok") {
			t.Fatalf("edge direct to podman: %v %q", err, out)
		}
	}
	if rootless != "" {
		c, env := add("env-podman-rootless", rootless)
		if !deref(env.Rootless) {
			t.Fatal("rootless engine not detected")
		}
		st, msg := e.h.edgeTargetState(store.Environment{ID: env.Id, Kind: store.EnvironmentSocket, Runtime: "podman"})
		if st != "needs_agent" || !strings.Contains(msg, "Rootless") {
			t.Fatalf("state %s %s", st, msg)
		}
		nw := podmanProject(t, c, "c10pr", "rootless-ok")
		ip, err := edgeproxy.ResolveContainer(ctx, c, "c10pr", "web", nw)
		if err != nil {
			t.Fatal(err)
		}
		// Like the agent: a container of the same user reaches the address.
		probe, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{Name: "c10pr-probe",
			Config:     &container.Config{Image: "mirror.gcr.io/library/busybox:1.37", Cmd: []string{"sleep", "60"}},
			HostConfig: &container.HostConfig{}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			_, _ = c.ContainerRemove(context.Background(), probe.ID, client.ContainerRemoveOptions{Force: true})
		}()
		if _, err := c.ContainerStart(ctx, probe.ID, client.ContainerStartOptions{}); err != nil {
			t.Fatal(err)
		}
		var got string
		for range 20 {
			ex, err := c.ExecCreate(ctx, probe.ID, client.ExecCreateOptions{Cmd: []string{"wget", "-qO-", "-T3", "http://" + ip.String() + ":8080/i.html"},
				AttachStdout: true, AttachStderr: true})
			if err != nil {
				t.Fatal(err)
			}
			at, err := c.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{})
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(at.Reader)
			at.Close()
			if got = string(b); strings.Contains(got, "rootless-ok") {
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		if !strings.Contains(got, "rootless-ok") {
			t.Fatalf("container in the rootless namespace: %q", got)
		}
	}
}
