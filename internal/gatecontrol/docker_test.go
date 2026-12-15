package gatecontrol_test

import (
	"archive/tar"
	"context"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/gatecontrol/gctest"
)

const placeholderImage = "mirror.gcr.io/library/busybox:1.37"

// The gateway container with a placeholder image: paired against the fake
// GateControl, gateway.env written into the volume (not into the
// environment), least rights for mode direct, recreated on a mode change
// and removed with its volume.
func TestEngineLifecycle(t *testing.T) {
	if _, err := os.Stat("/var/run/docker.sock"); err != nil {
		t.Skip("no Docker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c, err := client.New(client.WithHost("unix:///var/run/docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Ping(ctx, client.PingOptions{}); err != nil {
		t.Skip("Docker not reachable: ", err)
	}
	suffix := strings.ReplaceAll(t.Name(), "/", "-") + "-" + time.Now().Format("150405")
	eng := gatecontrol.Engine{C: c, Container: "c10test-gw-" + suffix, Volume: "c10test-gwv-" + suffix}
	t.Cleanup(func() { _ = eng.Remove(context.Background(), true) })

	// A free host port: the shared dockerd may already publish fixed test ports.
	port := freePort(t)
	f := gctest.New("gc_t")
	defer f.Close()
	gc := &gatecontrol.Client{BaseURL: f.URL, Token: "gc_t", InstallationID: "inst"}
	if err := gc.Register(ctx, "t", "dev"); err != nil {
		t.Fatal(err)
	}
	_, p, err := gc.CreateGateway(ctx, gatecontrol.GatewayInput{ExternalRef: "env-1", Name: "t", Transport: gatecontrol.ModeDirect,
		Endpoint: &gatecontrol.Endpoint{Host: "198.51.100.44", Port: port}})
	if err != nil {
		t.Fatal(err)
	}
	envFile, err := gc.Pair(ctx, p.Code)
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.EnsureImage(ctx, placeholderImage, ""); err != nil {
		t.Skip("placeholder image not available: ", err)
	}
	sp := gatecontrol.Spec{Image: placeholderImage, Mode: gatecontrol.ModeDirect, DirectPort: port, Version: "test", EnvGeneration: "g1",
		Cmd: []string{"sleep", "600"}}
	st, err := eng.Apply(ctx, sp, envFile)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "running" || st.Mode != gatecontrol.ModeDirect {
		t.Fatalf("status %+v", st)
	}
	in, err := c.ContainerInspect(ctx, st.ContainerID, client.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hc, cfg := in.Container.HostConfig, in.Container.Config
	for _, e := range cfg.Env {
		if strings.Contains(e, "GC_GATEWAY_TOKEN") {
			t.Fatalf("gateway.env in the environment: %v", cfg.Env)
		}
	}
	if !hc.ReadonlyRootfs || len(hc.CapDrop) != 1 || hc.CapDrop[0] != "ALL" || len(hc.CapAdd) != 0 || hc.Privileged ||
		hc.NetworkMode == "host" || len(hc.PortBindings) != 1 {
		t.Fatalf("rights %+v", hc)
	}
	for _, m := range in.Container.Mounts {
		if strings.Contains(m.Source, "docker.sock") {
			t.Fatal("Docker socket mounted")
		}
	}
	res, err := c.CopyFromContainer(ctx, st.ContainerID, client.CopyFromContainerOptions{SourcePath: gatecontrol.ConfigDir + "/" + gatecontrol.EnvFile})
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(res.Content)
	hdr, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(tr)
	_ = res.Content.Close()
	if string(data) != string(envFile) || hdr.Mode&0o777 != 0o600 || hdr.Uid != 1000 {
		t.Fatalf("env file %o %q", hdr.Mode, data)
	}

	// Same spec: nothing changes; tunnel: recreated with NET_ADMIN and no port.
	again, err := eng.Apply(ctx, sp, envFile)
	if err != nil || again.ContainerID != st.ContainerID {
		t.Fatalf("second apply recreated: %v", err)
	}
	sp.Mode = gatecontrol.ModeTunnel
	if _, err := os.Stat("/dev/net/tun"); err == nil {
		tun, err := eng.Apply(ctx, sp, envFile)
		if err != nil {
			t.Fatal(err)
		}
		if tun.ContainerID == st.ContainerID || tun.Mode != gatecontrol.ModeTunnel {
			t.Fatalf("not recreated: %+v", tun)
		}
		in, _ := c.ContainerInspect(ctx, tun.ContainerID, client.ContainerInspectOptions{})
		if len(in.Container.HostConfig.PortBindings) != 0 || len(in.Container.HostConfig.CapAdd) != 1 || !strings.HasSuffix(in.Container.HostConfig.CapAdd[0], "NET_ADMIN") ||
			in.Container.Config.User != "0:0" {
			t.Fatalf("tunnel rights %+v user %q", in.Container.HostConfig, in.Container.Config.User)
		}
	}
	if err := eng.Remove(ctx, true); err != nil {
		t.Fatal(err)
	}
	if st, _ := eng.Inspect(ctx); st.State != "missing" {
		t.Fatalf("still there: %+v", st)
	}
	if _, err := c.VolumeInspect(ctx, eng.Volume, client.VolumeInspectOptions{}); err == nil {
		t.Fatal("volume left")
	}
}

// TestEngineGatewayImage starts the real container gateway (local build,
// when present) with gateway.env from the fake GateControl: the container
// must keep running with a read-only root file system and read its
// gateway.env (owner 1000, 0600).
func TestEngineGatewayImage(t *testing.T) {
	const image = "gatecontrol-gateway-container:local"
	if _, err := os.Stat("/var/run/docker.sock"); err != nil {
		t.Skip("no Docker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := client.New(client.WithHost("unix:///var/run/docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.ImageInspect(ctx, image); err != nil {
		t.Skip("gateway image not built locally")
	}
	suffix := time.Now().Format("150405")
	eng := gatecontrol.Engine{C: c, Container: "c10test-gwimg-" + suffix, Volume: "c10test-gwimgv-" + suffix}
	if os.Getenv("C10_KEEP") == "" {
		t.Cleanup(func() { _ = eng.Remove(context.Background(), true) })
	}
	f := gctest.New("gc_t")
	defer f.Close()
	gc := &gatecontrol.Client{BaseURL: f.URL, Token: "gc_t", InstallationID: "inst"}
	if err := gc.Register(ctx, "t", "dev"); err != nil {
		t.Fatal(err)
	}
	_, p, err := gc.CreateGateway(ctx, gatecontrol.GatewayInput{ExternalRef: "env-1", Name: "t", Transport: gatecontrol.ModeDirect,
		Endpoint: &gatecontrol.Endpoint{Host: "198.51.100.44", Port: 18444}})
	if err != nil {
		t.Fatal(err)
	}
	envFile, err := gc.Pair(ctx, p.Code)
	if err != nil {
		t.Fatal(err)
	}
	st, err := eng.Apply(ctx, gatecontrol.Spec{Image: image, Mode: gatecontrol.ModeDirect, DirectPort: 18444, Version: "test",
		EnvGeneration: "g1", Env: []string{"NODE_ENV=test"}}, envFile)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Second)
	st, err = eng.Inspect(ctx)
	if err != nil || st.State != "running" {
		logs, _ := c.ContainerLogs(ctx, eng.Container, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
		var out strings.Builder
		if logs != nil {
			b, _ := io.ReadAll(logs)
			out.Write(b)
			_ = logs.Close()
		}
		t.Fatalf("gateway not running: %+v %v\n%s", st, err, out.String())
	}
	logs, err := c.ContainerLogs(ctx, eng.Container, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err == nil {
		b, _ := io.ReadAll(logs)
		_ = logs.Close()
		if strings.Contains(string(b), "EACCES") || strings.Contains(string(b), "EROFS") {
			t.Fatalf("permission problem in the gateway:\n%s", b)
		}
		t.Logf("gateway log:\n%s", b)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}
