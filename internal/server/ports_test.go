package server

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
)

// freePort returns a TCP and UDP port on 127.0.0.1 nothing listens on.
func freePort(t *testing.T) int {
	t.Helper()
	for range 20 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		_ = l.Close()
		if u, err := net.ListenPacket("udp", "127.0.0.1:"+strconv.Itoa(port)); err == nil {
			_ = u.Close()
			return port
		}
	}
	t.Fatal("no free port")
	return 0
}

// publishBusybox runs a container that publishes 127.0.0.1:port.
func publishBusybox(t *testing.T, c *client.Client, name string, port int, labels map[string]string) string {
	t.Helper()
	ctx := context.Background()
	p, _ := network.PortFrom(80, network.TCP)
	res, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:   name,
		Config: &container.Config{Image: "busybox:1.37", Cmd: []string{"sleep", "300"}, Labels: labels, ExposedPorts: network.PortSet{p: {}}},
		HostConfig: &container.HostConfig{PortBindings: network.PortMap{p: {{HostIP: netip.MustParseAddr("127.0.0.1"),
			HostPort: strconv.Itoa(port)}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = c.ContainerRemove(context.Background(), res.ID, client.ContainerRemoveOptions{Force: true})
	})
	if _, err := c.ContainerStart(ctx, res.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
	return res.ID
}

func entryOf(pc api.PortCheck, port int, proto api.PortCheckEntryProtocol) *api.PortCheckEntry {
	for i := range pc.Ports {
		if pc.Ports[i].Port == port && pc.Ports[i].Protocol == proto {
			return &pc.Ports[i]
		}
	}
	return nil
}

// noProbeLeft fails when a probe container survived the check.
func noProbeLeft(t *testing.T, c *client.Client) {
	t.Helper()
	res, err := c.ContainerList(context.Background(), client.ContainerListOptions{All: true,
		Filters: make(client.Filters).Add("label", "io.con10er.helper=portprobe")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) > 0 {
		t.Errorf("probe containers left: %d", len(res.Items))
	}
}

// TestPortCheckAPI: a port of another container, of a program outside
// Docker (this test) and a free one, with the rights of the caller.
func TestPortCheckAPI(t *testing.T) {
	dc := dockerClient(t)
	e := newEnv(t)
	admin := e.admin()
	held, listened, free := freePort(t), freePort(t), freePort(t)
	name := "c10pc-holder-" + strconv.Itoa(held)
	id := publishBusybox(t, dc, name, held, map[string]string{docker.ComposeProjectLabel: "c10pc-other"})
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(listened))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()

	lo := ptr("127.0.0.1")
	body := api.PortCheckRequest{Ports: []api.PortCheckPort{
		{Port: held, Protocol: api.PortCheckPortProtocolTcp, HostIp: lo},
		{Port: listened, Protocol: api.PortCheckPortProtocolTcp, HostIp: lo},
		{Port: free, Protocol: api.PortCheckPortProtocolTcpUdp, HostIp: lo},
	}}
	var pc api.PortCheck
	if code := admin.do("POST", "/environments/"+e.envID+"/ports/check", body, &pc); code != 200 {
		t.Fatalf("check: %d", code)
	}
	if !pc.Checked || !pc.Blocking || pc.Probe != api.PortCheckProbeDone || len(pc.Ports) != 4 {
		t.Fatalf("result: %+v", pc)
	}
	c := entryOf(pc, held, "tcp")
	if c == nil || c.State != api.PortCheckEntryStateBusy || c.Holder == nil || c.Holder.Kind != api.PortHolderKindContainer ||
		deref(c.Holder.ContainerId) != id || deref(c.Holder.ContainerName) != name || c.Suggestion == nil || *c.Suggestion <= held {
		t.Errorf("container port: %+v %+v", c, c.Holder)
	}
	p := entryOf(pc, listened, "tcp")
	if p == nil || p.State != api.PortCheckEntryStateBusy || p.Holder == nil || p.Holder.Kind != api.PortHolderKindProcess ||
		!strings.Contains(deref(p.Detail), "address already in use") {
		t.Errorf("process port: %+v", p)
	}
	for _, proto := range []api.PortCheckEntryProtocol{"tcp", "udp"} {
		if f := entryOf(pc, free, proto); f == nil || f.State != api.PortCheckEntryStateFree || f.Holder != nil {
			t.Errorf("free %s: %+v", proto, f)
		}
	}
	if f := entryOf(pc, free, "udp"); f == nil || len(f.Hints) != 1 || f.Hints[0] != api.PortCheckEntryHintsUdp {
		t.Errorf("udp hint: %+v", f)
	}
	noProbeLeft(t, dc)

	// Without container:read the other container stays anonymous.
	e.newRole(admin, "portcheck", auth.PermStackRead)
	u := e.userWithRole(admin, "pcuser", api.Role("portcheck"))
	pc = api.PortCheck{}
	if code := u.do("POST", "/environments/"+e.envID+"/ports/check", body, &pc); code != 200 {
		t.Fatalf("check as stack reader: %d", code)
	}
	if c := entryOf(pc, held, "tcp"); c == nil || c.Holder == nil || c.Holder.ContainerName != nil || c.Holder.ContainerId != nil {
		t.Errorf("anonymous holder: %+v", c)
	}
	e.newRole(admin, "nothing")
	n := e.userWithRole(admin, "pcnone", api.Role("nothing"))
	if code := n.do("POST", "/environments/"+e.envID+"/ports/check", body, nil); code != 403 && code != 404 {
		t.Errorf("without stack:read: %d", code)
	}
	if code := admin.do("POST", "/environments/"+e.envID+"/ports/check", api.PortCheckRequest{}, nil); code != 400 {
		t.Errorf("no ports: %d", code)
	}

	// Probe switched off: the program outside Docker is unknown.
	e.h.opts.PortProbe.Disabled = true
	pc = api.PortCheck{}
	admin.do("POST", "/environments/"+e.envID+"/ports/check", body, &pc)
	if p := entryOf(pc, listened, "tcp"); pc.Probe != api.PortCheckProbeOff || p == nil || p.State != api.PortCheckEntryStateUnknown {
		t.Errorf("probe off: %s %+v", pc.Probe, p)
	}
	if c := entryOf(pc, held, "tcp"); c == nil || c.State != api.PortCheckEntryStateBusy {
		t.Errorf("probe off, container: %+v", c)
	}
}

// TestAppInstallPortCheck: a busy host port shows up in the preview and
// blocks the installation; a free one passes.
func TestAppInstallPortCheck(t *testing.T) {
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	dc := dockerClient(t)
	e := newAppsEnv(t, echoCatalog(t, "1", "1.0.0", false), nil)
	admin := e.admin()
	busy, free := freePort(t), freePort(t)
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(busy))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()

	in := api.AppInstallInput{EnvironmentId: e.envID, StackName: "c10pcecho", Values: &map[string]string{"WEB_PORT": strconv.Itoa(busy)},
		Deploy: ptr(false)}
	var pv api.AppInstallPreview
	if code := admin.do("POST", "/apps/echo/preview", in, &pv); code != 200 || pv.Valid || pv.Ports == nil || !pv.Ports.Blocking {
		t.Fatalf("preview busy: %d %+v", code, pv.Ports)
	}
	en := entryOf(*pv.Ports, busy, "tcp")
	if en == nil || deref(en.Param) != "WEB_PORT" || deref(en.Service) != "app" || deref(en.HostIp) != "127.0.0.1" ||
		en.Holder == nil || en.Holder.Kind != api.PortHolderKindProcess || en.Suggestion == nil {
		t.Fatalf("entry: %+v", en)
	}
	found := false
	for _, p := range pv.Problems {
		if deref(p.Param) == "WEB_PORT" && strings.Contains(p.Message, "außerhalb von Docker") {
			found = true
		}
	}
	if !found {
		t.Errorf("problems: %+v", pv.Problems)
	}
	var ae struct {
		Code string `json:"code"`
	}
	if code := admin.do("POST", "/apps/echo/install", in, &ae); code != 409 || ae.Code != "port_in_use" {
		t.Fatalf("install on a busy port: %d %+v", code, ae)
	}

	(*in.Values)["WEB_PORT"] = strconv.Itoa(free)
	pv = api.AppInstallPreview{}
	if code := admin.do("POST", "/apps/echo/preview", in, &pv); code != 200 || !pv.Valid || pv.Ports == nil || pv.Ports.Blocking {
		t.Fatalf("preview free: %d %+v %+v", code, pv.Problems, pv.Ports)
	}
	if en := entryOf(*pv.Ports, free, "tcp"); en == nil || en.State != api.PortCheckEntryStateFree {
		t.Fatalf("free entry: %+v", en)
	}
	// Without a host port nothing is checked.
	delete(*in.Values, "WEB_PORT")
	pv = api.AppInstallPreview{}
	admin.do("POST", "/apps/echo/preview", in, &pv)
	if pv.Ports == nil || len(pv.Ports.Ports) != 0 || pv.Ports.Probe != api.PortCheckProbeNone {
		t.Fatalf("no ports: %+v", pv.Ports)
	}
	noProbeLeft(t, dc)
}

// TestStackPlanPortCheck: the containers of the stack itself count as
// "own", another stack's as busy.
func TestStackPlanPortCheck(t *testing.T) {
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	dc := dockerClient(t)
	e := newEnv(t)
	admin := e.admin()
	own, other := freePort(t), freePort(t)
	comp := "services:\n  web:\n    image: busybox:1.37\n    ports:\n      - \"127.0.0.1:${A}:80\"\n      - \"127.0.0.1:${B}:81/udp\"\n" +
		"      - target: 82\n        published: \"${B}\"\n        host_ip: 127.0.0.1\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: "c10pcplan", Compose: comp,
		Env: ptr("A=" + strconv.Itoa(own) + "\nB=" + strconv.Itoa(other) + "\n")}, &st); code != 201 {
		t.Fatalf("create: %d", code)
	}
	// The stack's own container (as after a deploy) and one of another stack.
	publishBusybox(t, dc, "c10pc-plan-own", own, map[string]string{docker.ComposeProjectLabel: "c10pcplan"})
	publishBusybox(t, dc, "c10pc-plan-other", other, map[string]string{docker.ComposeProjectLabel: "c10pcelse"})
	var plan api.StackPlan
	if code := admin.do("POST", "/stacks/"+deref(st.Id)+"/plan", nil, &plan); code != 200 || plan.Ports == nil {
		t.Fatalf("plan: %d %+v", code, plan)
	}
	if en := entryOf(*plan.Ports, own, "tcp"); en == nil || en.State != api.PortCheckEntryStateOwn {
		t.Errorf("own: %+v", en)
	}
	if en := entryOf(*plan.Ports, other, "tcp"); en == nil || en.State != api.PortCheckEntryStateBusy || en.Holder == nil ||
		deref(en.Holder.ContainerName) != "c10pc-plan-other" {
		t.Errorf("other: %+v", en)
	}
	if en := entryOf(*plan.Ports, other, "udp"); en == nil || en.State != api.PortCheckEntryStateFree {
		t.Errorf("udp: %+v", en)
	}
	if !plan.Ports.Blocking {
		t.Errorf("blocking: %+v", plan.Ports)
	}
	noProbeLeft(t, dc)
}
