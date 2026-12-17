package server

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/edgeproxy"
	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/store"
)

// TestPlatformsSwarm runs against a swarm manager in a docker:dind
// container (CON10ER_TEST_SWARM_HOST, e.g. tcp://127.0.0.1:12375; never the
// shared engine) that has mirror.gcr.io/library/busybox:1.37: the
// GateControl gateway becomes a container on the manager in the attachable
// overlay network of the stack, its routes target
// <stack>_<service>.<network>, a service in a network that is not
// attachable gets a problem, and the host list shows the hint.
func TestPlatformsSwarm(t *testing.T) {
	host := os.Getenv("CON10ER_TEST_SWARM_HOST")
	if host == "" {
		t.Skip("no swarm configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dc, err := client.New(client.WithHost(host))
	if err != nil {
		t.Fatal(err)
	}
	const image = "mirror.gcr.io/library/busybox:1.37"
	stack := "c10s" + strconv.FormatInt(time.Now().UnixNano()%100000, 10)
	att, closed := stack+"_default", stack+"_kasse"
	for name, a := range map[string]bool{att: true, closed: false} {
		if _, err := dc.NetworkCreate(ctx, name, client.NetworkCreateOptions{Driver: "overlay", Attachable: a,
			Labels: map[string]string{edgeproxy.StackLabel: stack}}); err != nil {
			t.Fatal(err)
		}
	}
	for svc, nw := range map[string]string{"web": att, "pos": closed} {
		spec := swarm.ServiceSpec{Annotations: swarm.Annotations{Name: stack + "_" + svc, Labels: map[string]string{edgeproxy.StackLabel: stack}},
			TaskTemplate: swarm.TaskSpec{ContainerSpec: &swarm.ContainerSpec{Image: image, Command: []string{"sleep", "600"}},
				Networks: []swarm.NetworkAttachmentConfig{{Target: nw}}}}
		if _, err := dc.ServiceCreate(ctx, client.ServiceCreateOptions{Spec: spec}); err != nil {
			t.Fatal(err)
		}
	}
	eng := gatecontrol.Engine{C: dc}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
		defer ccancel()
		_ = eng.Remove(cctx, true)
		for _, s := range []string{"web", "pos"} {
			_, _ = dc.ServiceRemove(cctx, stack+"_"+s, client.ServiceRemoveOptions{})
		}
		for range 20 {
			_, e1 := dc.NetworkRemove(cctx, att, client.NetworkRemoveOptions{})
			_, e2 := dc.NetworkRemove(cctx, closed, client.NetworkRemoveOptions{})
			if (e1 == nil || strings.Contains(e1.Error(), "not found")) && (e2 == nil || strings.Contains(e2.Error(), "not found")) {
				break
			}
			time.Sleep(time.Second)
		}
	})

	e := newEnvWith(t, func(o *Options) {
		o.Gateway = GatewayOptions{Interval: -1, Image: image, Cmd: []string{"sleep", "600"}}
	})
	env := store.Environment{ID: "env-swarm", Name: "bl-pos", Kind: store.EnvironmentSocket, Runtime: "swarm", DockerHost: host, CreatedAt: time.Now()}
	if err := e.db.CreateEnvironment(ctx, env); err != nil {
		t.Fatal(err)
	}
	if err := e.h.opts.Docker.AddLocal(env.ID, host); err != nil {
		t.Fatal(err)
	}
	admin := e.admin()
	f := connectFakeGC(t, admin)
	e.h.gc.wg.Wait()
	for svc, name := range map[string]string{"web": "web", "pos": "kasse"} {
		route := map[string]any{"environmentId": env.ID, "kind": "http", "hostname": name + ".bl.example.de",
			"target": map[string]any{"kind": "service", "project": stack, "service": svc, "port": 80}}
		if code := admin.do("POST", "/proxy/routes", route, nil); code != 201 {
			t.Fatalf("route %s: %d", svc, code)
		}
	}
	var gd api.GatewayDetail
	if code := admin.do("PUT", "/environments/"+env.ID+"/gateway", map[string]any{"mode": "tunnel"}, &gd); code != 200 {
		t.Fatalf("setup: %d", code)
	}
	e.h.gc.wg.Wait()
	if err := e.h.applyGateway(ctx, env.ID); err != nil {
		t.Fatal(err)
	}
	st, err := eng.Inspect(ctx)
	if err != nil || st.State != "running" || !slices.Contains(st.Networks, att) || slices.Contains(st.Networks, closed) {
		t.Fatalf("gateway container %+v %v", st, err)
	}
	if err := e.h.syncRoutes(ctx, true); err != nil {
		t.Fatal(err)
	}
	var hosts []string
	for _, s := range f.Routes() {
		if s.HTTP != nil {
			hosts = append(hosts, s.HTTP.Target.Host)
		}
	}
	if !slices.Contains(hosts, stack+"_web."+att) {
		t.Fatalf("targets %v", hosts)
	}
	var list []api.ProxyRoute
	if code := admin.do("GET", "/proxy/routes?environmentId="+env.ID, nil, &list); code != 200 {
		t.Fatal(code)
	}
	found := false
	for _, r := range list {
		if r.Hostname == "kasse.bl.example.de" && r.Problem != nil && strings.Contains(*r.Problem, "nicht attachable") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no problem for the route into %s: %+v", closed, list)
	}

	var ing api.Ingress
	if code := admin.do("GET", "/ingress", nil, &ing); code != 200 {
		t.Fatal(code)
	}
	for _, h := range ing.Hosts {
		if h.EnvironmentId != env.ID {
			continue
		}
		// Other stacks on the swarm may add hints of their own.
		if h.State != "gatecontrol" || h.Nodes == nil || *h.Nodes < 1 || h.Networks == nil ||
			!slices.ContainsFunc(*h.Networks, func(n api.IngressNetworkHint) bool { return n.Network == closed && n.ComposeName == "kasse" }) ||
			slices.ContainsFunc(*h.Networks, func(n api.IngressNetworkHint) bool { return n.Network == att }) {
			t.Fatalf("host %+v", h)
		}
		return
	}
	t.Fatal("swarm host missing in /ingress")
}
