package cloudproxy

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/compose"
)

// The integration test needs a Docker daemon of its own:
//
//	CON10ER_TEST_CLOUDPROXY_SOCKET  its Unix socket
//	CON10ER_TEST_CLOUDPROXY_IMAGE   a small image with a shell
//	                                (default docker.io/library/alpine:3.22)
//
// It creates containers, networks and volumes with the prefixes below and
// removes them again. Without the socket it is skipped.
func realDocker(t *testing.T) (dial func(context.Context) (net.Conn, error), image, composeBinary string) {
	t.Helper()
	sock := os.Getenv("CON10ER_TEST_CLOUDPROXY_SOCKET")
	if sock == "" {
		t.Skip("CON10ER_TEST_CLOUDPROXY_SOCKET not set")
	}
	bin, err := compose.Find("")
	if err != nil {
		t.Skip(err)
	}
	image = os.Getenv("CON10ER_TEST_CLOUDPROXY_IMAGE")
	if image == "" {
		image = "docker.io/library/alpine:3.22"
	}
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}, image, bin
}

// customer is one tenant with a filter, a Docker client and a socket for compose.
type customer struct {
	t      *testing.T
	pol    Policy
	images *memImages
	docker *client.Client
	host   string
	bin    string
}

func newClient(t *testing.T, p *Proxy) *client.Client {
	t.Helper()
	c, err := client.New(client.WithHost("tcp://cloud.invalid:2375"),
		client.WithDialContext(func(ctx context.Context, _, _ string) (net.Conn, error) { return p.Dial(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func newCustomer(t *testing.T, prefix string, dial func(context.Context) (net.Conn, error), bin string) *customer {
	t.Helper()
	cu := &customer{t: t, bin: bin, images: &memImages{}, pol: Policy{TenantID: prefix, Prefix: prefix,
		MemoryBytes: 64 << 20, NanoCPUs: 5e8, Pids: 50, MaxContainers: 4}}
	p := New(func(context.Context) (Policy, error) { return cu.pol, nil }, cu.images, dial, nil)
	cu.docker = newClient(t, p)
	sock := filepath.Join(t.TempDir(), "d.sock")
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go joinConns(p, c)
		}
	}()
	cu.host = "unix://" + sock
	return cu
}

// joinConns joins a connection of compose with the filter. Unlike hub.pipe it
// passes on when only the input ends, which "compose exec" needs.
func joinConns(p *Proxy, c net.Conn) {
	defer func() { _ = c.Close() }()
	up, err := p.Dial(context.Background())
	if err != nil {
		return
	}
	defer func() { _ = up.Close() }()
	go func() { _, _ = io.Copy(up, c); closeWrite(up) }()
	_, _ = io.Copy(c, up)
}

func (cu *customer) compose(file string, sub ...string) (string, error) {
	cu.t.Helper()
	r := compose.Runner{Binary: cu.bin, WorkDir: filepath.Join(cu.t.TempDir(), "w"), Timeout: 3 * time.Minute}
	var out bytes.Buffer
	err := r.Run(cu.t.Context(), cu.host, compose.Project{Name: cu.pol.Prefix + "web", Compose: file}, &out, sub...)
	return out.String(), err
}

func (cu *customer) mustCompose(file string, sub ...string) string {
	cu.t.Helper()
	out, err := cu.compose(file, sub...)
	if err != nil {
		cu.t.Fatalf("compose %v: %v\n%s", sub, err, out)
	}
	return out
}

const stackFile = `
services:
  web:
    image: IMAGE
    command: ["sh", "-c", "echo hello-$$WHO; cat /etc/motd2; exec sleep 600"]
    environment: {WHO: "NAME"}
    volumes: ["data:/data", "/anon"]
    tmpfs: ["/cache:size=1m"]
    configs: [{source: motd, target: /etc/motd2}]
    healthcheck: {test: ["CMD", "true"], interval: 1s}
    extra_hosts: ["other.example:192.0.2.9"]
    init: true
    stop_grace_period: 1s
  side:
    image: IMAGE
    command: ["sleep", "600"]
    network_mode: "service:web"
    volumes_from: ["web:ro"]
    depends_on: {web: {condition: service_healthy}}
    stop_grace_period: 1s
  peer:
    image: IMAGE
    command: ["sleep", "600"]
    links: ["web:alias"]
    cap_drop: [ALL]
    cap_add: [CHOWN]
    security_opt: ["no-new-privileges:true"]
    deploy: {resources: {limits: {memory: 1g, cpus: "8"}}}
    networks: {default: {aliases: [p]}, inner: {}}
    stop_grace_period: 1s
volumes: {data: {}}
networks: {inner: {internal: true}}
configs: {motd: {content: "config-NAME\n"}}
`

func TestComposeTwoCustomers(t *testing.T) {
	dial, image, bin := realDocker(t)
	a := newCustomer(t, "caaaaaaaaaa-", dial, bin)
	b := newCustomer(t, "cbbbbbbbbbb-", dial, bin)
	file := func(name string) string { return strings.NewReplacer("IMAGE", image, "NAME", name).Replace(stackFile) }
	for _, cu := range []*customer{a, b} {
		t.Cleanup(func() {
			r := compose.Runner{Binary: bin, WorkDir: filepath.Join(t.TempDir(), "w")}
			_ = r.Run(context.Background(), cu.host, compose.Project{Name: cu.pol.Prefix + "web", Compose: file("x")}, io.Discard, "down", "-v")
		})
	}
	ctx := t.Context()

	a.mustCompose(file("a"), "up", "-d", "--wait")
	if len(b.images.refs) != 0 {
		t.Error("B got images of A")
	}
	b.mustCompose(file("b"), "up", "-d", "--wait")
	for _, cu := range []*customer{a, b} {
		name := map[*customer]string{a: "a", b: "b"}[cu]
		if out := cu.mustCompose(file(name), "logs", "web"); !strings.Contains(out, "hello-"+name) || !strings.Contains(out, "config-"+name) {
			t.Errorf("logs of %s: %s", name, out)
		}
		if out := cu.mustCompose(file(name), "ps", "--format", "{{.Name}}"); strings.Count(out, cu.pol.Prefix) != 3 || strings.Count(out, "\n") != 3 {
			t.Errorf("ps of %s: %s", name, out)
		}
		if out := cu.mustCompose(file(name), "exec", "-T", "web", "sh", "-c", "echo in-$WHO > /data/f; cat /data/f"); !strings.Contains(out, "in-"+name) {
			t.Errorf("exec of %s: %s", name, out)
		}
	}

	// Recreating keeps the anonymous volume and passes the temporary name.
	a.mustCompose(file("a"), "exec", "-T", "web", "sh", "-c", "echo kept > /anon/f")
	a.mustCompose(file("a2"), "up", "-d", "--wait")
	if out := a.mustCompose(file("a2"), "exec", "-T", "web", "cat", "/anon/f", "/data/f"); !strings.Contains(out, "kept") || !strings.Contains(out, "in-a") {
		t.Errorf("after recreating: %s", out)
	}
	a.mustCompose(file("a2"), "restart")

	// What Docker made of it.
	insp, err := a.docker.ContainerInspect(ctx, a.pol.Prefix+"web-peer-1", client.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hc := insp.Container.HostConfig
	if hc.Memory != 64<<20 || hc.NanoCPUs != 5e8 || *hc.PidsLimit != 50 || !slices.Contains(hc.CapDrop, "ALL") || hc.LogConfig.Config["max-size"] != "10m" {
		t.Errorf("host config: %+v", hc)
	}
	aWeb, err := a.docker.ContainerInspect(ctx, a.pol.Prefix+"web-web-1", client.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	attached(t, a.docker, aWeb.Container.ID)

	// B finds nothing of A, by name, ID, short ID or list.
	id := aWeb.Container.ID
	for _, ref := range []string{id, id[:12], a.pol.Prefix + "web-web-1"} {
		if _, err := b.docker.ContainerInspect(ctx, ref, client.ContainerInspectOptions{}); !isStatus(err, "No such container") {
			t.Errorf("B inspects %s: %v", ref, err)
		}
		if _, err := b.docker.ContainerStop(ctx, ref, client.ContainerStopOptions{}); !isStatus(err, "No such container") {
			t.Errorf("B stops %s: %v", ref, err)
		}
		if _, err := b.docker.ExecCreate(ctx, ref, client.ExecCreateOptions{Cmd: []string{"id"}}); !isStatus(err, "No such container") {
			t.Errorf("B execs in %s: %v", ref, err)
		}
	}
	ex, err := a.docker.ExecCreate(ctx, id, client.ExecCreateOptions{Cmd: []string{"id"}, AttachStdout: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.docker.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{}); err == nil {
		t.Error("B attaches to an exec session of A")
	}
	cs, err := b.docker.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil || len(cs.Items) != 3 {
		t.Errorf("B lists %d containers: %v", len(cs.Items), err)
	}
	vs, err := b.docker.VolumeList(ctx, client.VolumeListOptions{})
	if err != nil || len(vs.Items) != 1 || vs.Items[0].Name != b.pol.Prefix+"web_data" || vs.Items[0].Mountpoint != "" {
		t.Errorf("B lists volumes %+v: %v", vs.Items, err)
	}
	ns, err := b.docker.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil || len(ns.Items) != 2 {
		t.Errorf("B lists networks %+v: %v", ns.Items, err)
	}
	if _, err := b.docker.VolumeRemove(ctx, a.pol.Prefix+"web_data", client.VolumeRemoveOptions{Force: true}); !isStatus(err, "No such volume") {
		t.Errorf("B removes a volume of A: %v", err)
	}
	if _, err := b.docker.NetworkConnect(ctx, a.pol.Prefix+"web_default", client.NetworkConnectOptions{Container: cs.Items[0].ID}); !isStatus(err, "No such network") {
		t.Errorf("B joins a network of A: %v", err)
	}
	evil := strings.ReplaceAll(file("b"), "volumes: {data: {}}", "volumes: {data: {external: true, name: "+a.pol.Prefix+"web_data}}")
	if out, err := b.compose(evil, "up", "-d"); err == nil {
		t.Errorf("B mounted a volume of A: %s", out)
	}
	du, err := b.docker.DiskUsage(ctx, client.DiskUsageOptions{Volumes: true, Containers: true, Images: true, Verbose: true})
	if err != nil || len(du.Volumes.Items) != 1 || len(du.Containers.Items) > 4 || len(du.Images.Items) != 1 {
		t.Errorf("B's disk usage: %+v %v", du, err)
	}

	systemHelper(t, a, b, dial, image)

	b.mustCompose(file("b"), "down", "-v")
	if cs, err := a.docker.ContainerList(ctx, client.ContainerListOptions{}); err != nil || len(cs.Items) != 3 {
		t.Errorf("A after B is gone: %d containers, %v", len(cs.Items), err)
	}
	a.mustCompose(file("a2"), "down", "-v")
	if cs, _ := a.docker.ContainerList(ctx, client.ContainerListOptions{All: true}); len(cs.Items) != 0 {
		t.Errorf("left over: %+v", cs.Items)
	}
}

func isStatus(err error, text string) bool { return err != nil && strings.Contains(err.Error(), text) }

// attached checks a session with input that ends (half closed connection).
func attached(t *testing.T, c *client.Client, id string) {
	t.Helper()
	ex, err := c.ExecCreate(t.Context(), id, client.ExecCreateOptions{Cmd: []string{"sh", "-c", "wc -c; echo end"},
		AttachStdin: true, AttachStdout: true, AttachStderr: true})
	if err != nil {
		t.Fatal(err)
	}
	att, err := c.ExecAttach(t.Context(), ex.ID, client.ExecAttachOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer att.Close()
	_ = att.Conn.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := io.WriteString(att.Conn, strings.Repeat("x", 100000)); err != nil {
		t.Fatal(err)
	}
	if err := att.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &out, att.Reader); err != nil {
		t.Fatal(err)
	}
	if out.String() != "100000\nend\n" {
		t.Errorf("exec with input: %q", out.String())
	}
}

// systemHelper runs a helper like the backup does, for a volume of A.
func systemHelper(t *testing.T, a, b *customer, dial func(context.Context) (net.Conn, error), image string) {
	t.Helper()
	pol := a.pol
	pol.System = true
	sys := newClient(t, New(func(context.Context) (Policy, error) { return pol, nil }, a.images, dial, nil))
	opts := func(volume string) client.ContainerCreateOptions {
		return client.ContainerCreateOptions{
			Config: &container.Config{Image: image, Cmd: []string{"cat", "/v/f"}, AttachStdout: true, Labels: map[string]string{"io.con10er.helper": "backup"}},
			HostConfig: &container.HostConfig{LogConfig: container.LogConfig{Type: "none"}, CapDrop: []string{"ALL"}, CapAdd: []string{"DAC_READ_SEARCH"},
				Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: volume, Target: "/v", ReadOnly: true}}},
		}
	}
	ctx := t.Context()
	if _, err := sys.ContainerCreate(ctx, opts(b.pol.Prefix+"web_data")); err == nil {
		t.Error("a helper of A mounted a volume of B")
	}
	ct, err := sys.ContainerCreate(ctx, opts(a.pol.Prefix+"web_data"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := sys.ContainerRemove(context.WithoutCancel(ctx), ct.ID, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true}); err != nil {
			t.Error(err)
		}
	}()
	if _, err := a.docker.ContainerInspect(ctx, ct.ID, client.ContainerInspectOptions{}); err == nil {
		t.Error("the customer sees the helper")
	}
	att, err := sys.ContainerAttach(ctx, ct.ID, client.ContainerAttachOptions{Stream: true, Stdout: true})
	if err != nil {
		t.Fatal(err)
	}
	defer att.Close()
	wait := sys.ContainerWait(ctx, ct.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := sys.ContainerStart(ctx, ct.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, _ = stdcopy.StdCopy(&out, io.Discard, att.Reader)
	select {
	case res := <-wait.Result:
		if res.StatusCode != 0 || !strings.Contains(out.String(), "in-a") {
			t.Errorf("helper: %+v %q", res, out.String())
		}
	case err := <-wait.Error:
		t.Error(err)
	}
}
