package server

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/gatecontrol"
)

// TestGatewayDocker sets up the gateway of the local host against the fake
// GateControl with a placeholder image: paired, container started in mode
// local with the network con10er-gc, joined to the project network of a
// route target, routes synced with the target <service>.<network>; then
// removed with its volume.
func TestGatewayDocker(t *testing.T) {
	if _, err := os.Stat(dockerSock); err != nil {
		t.Skip("no Docker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c, err := client.New(client.WithHost("unix://" + dockerSock))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	const image = "mirror.gcr.io/library/busybox:1.37"
	if err := (gatecontrol.Engine{C: c}).EnsureImage(ctx, image, ""); err != nil {
		t.Skip("placeholder image not available: ", err)
	}
	if st, _ := (gatecontrol.Engine{C: c}).Inspect(ctx); st.State != "missing" {
		t.Skip("a gateway container exists already on this engine")
	}
	// A project container as route target.
	const project, nw = "c10gwtest", "c10gwtest_default"
	if _, err := c.NetworkCreate(ctx, nw, client.NetworkCreateOptions{Driver: "bridge"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.NetworkRemove(context.Background(), nw, client.NetworkRemoveOptions{}) })
	ct, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{Name: project + "-web-1",
		Config: &container.Config{Image: image, Cmd: []string{"sleep", "600"},
			Labels: map[string]string{"com.docker.compose.project": project, "com.docker.compose.service": "web"}},
		HostConfig:       &container.HostConfig{},
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{nw: {}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = c.ContainerRemove(context.Background(), ct.ID, client.ContainerRemoveOptions{Force: true})
	})
	if _, err := c.ContainerStart(ctx, ct.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}

	e := newEnvWith(t, func(o *Options) {
		o.Gateway = GatewayOptions{Interval: -1, Image: image, Cmd: []string{"sleep", "600"}}
	})
	t.Cleanup(func() {
		eng := gatecontrol.Engine{C: c}
		_ = eng.Remove(context.Background(), true)
		eng.RemoveLocalNetwork(context.Background())
	})
	admin := e.admin()
	f := connectFakeGC(t, admin)
	e.h.gc.wg.Wait()
	route := map[string]any{"environmentId": "env-local", "kind": "http", "hostname": "web.c10gwtest.example.de",
		"target": map[string]any{"kind": "service", "project": project, "service": "web", "port": 80}}
	if code := admin.do("POST", "/proxy/routes", route, nil); code != 201 {
		t.Fatalf("route: %d", code)
	}
	var gd api.GatewayDetail
	if code := admin.do("PUT", "/environments/env-local/gateway", map[string]any{"mode": "local"}, &gd); code != 200 {
		t.Fatalf("setup: %d", code)
	}
	e.h.gc.wg.Wait()
	g, err := e.db.GetGatewayHost(ctx, "env-local")
	if err != nil || g.State != "running" || g.GCGatewayID == 0 {
		t.Fatalf("gateway %+v %v", g, err)
	}
	st, err := (gatecontrol.Engine{C: c}).Inspect(ctx)
	if err != nil || st.State != "running" || st.Mode != "local" {
		t.Fatalf("container %+v %v", st, err)
	}
	if !strings.Contains(strings.Join(st.Networks, ","), nw) || !strings.Contains(strings.Join(st.Networks, ","), gatecontrol.LocalNetwork) {
		t.Fatalf("networks %v", st.Networks)
	}
	if err := e.h.syncRoutes(ctx, true); err != nil {
		t.Fatal(err)
	}
	specs := f.Routes()
	if len(specs) != 1 {
		t.Fatalf("specs %+v", specs)
	}
	for _, s := range specs {
		if s.GatewayID != g.GCGatewayID || s.HTTP.Target.Host != "web."+nw || s.HTTP.Target.Port != 80 {
			t.Fatalf("spec %+v", s.HTTP)
		}
	}
	if code := admin.do("GET", "/environments/env-local/gateway", nil, &gd); code != 200 {
		t.Fatal(code)
	}
	for _, s := range gd.Steps {
		if s.State != "done" && s.State != "skipped" {
			t.Fatalf("step %s %s %s", s.Id, s.State, deref(s.Detail))
		}
	}
	if code := admin.do("DELETE", "/environments/env-local/gateway", nil, nil); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	e.h.gc.wg.Wait()
	if st, _ := (gatecontrol.Engine{C: c}).Inspect(ctx); st.State != "missing" {
		t.Fatalf("container left %+v", st)
	}
	if _, err := c.VolumeInspect(ctx, gatecontrol.VolumeName, client.VolumeInspectOptions{}); err == nil {
		t.Fatal("volume left")
	}
	if len(f.Gateways()) != 0 {
		t.Fatal("gateway left in GateControl")
	}
}
