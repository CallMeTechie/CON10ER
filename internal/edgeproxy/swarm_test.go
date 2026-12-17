package edgeproxy_test

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/edgeproxy"
	"github.com/callmetechie/con10er/internal/gatecontrol"
	"github.com/callmetechie/con10er/internal/routes"
)

func TestSwarmServiceName(t *testing.T) {
	for in, want := range map[[2]string]string{{"kasse", "web"}: "kasse_web", {"kasse", "kasse_web"}: "kasse_web", {"", "web"}: "web"} {
		if got := edgeproxy.SwarmServiceName(in[0], in[1]); got != want {
			t.Errorf("%v: %q", in, got)
		}
	}
	nets := []edgeproxy.SwarmNetwork{{Name: "a", Attachable: false}, {Name: "b", Attachable: true}}
	if n, err := edgeproxy.PickSwarmNetwork(nets); err != nil || n.Name != "b" {
		t.Errorf("pick = %v, %v", n, err)
	}
	if n, err := edgeproxy.PickSwarmNetwork(nets[:1]); !errors.Is(err, edgeproxy.ErrNotAttachable) || n.Name != "a" {
		t.Errorf("pick not attachable = %v, %v", n, err)
	}
}

// TestSwarm runs against the Docker API of a swarm manager when
// CON10ER_TEST_SWARM_HOST is set (e.g. tcp://127.0.0.1:12375 of a
// docker:dind container after docker swarm init; never the shared engine).
// CON10ER_TEST_SWARM_IMAGE is an image with an HTTP server on port 80 that
// the engine has (default mirror.gcr.io/library/nginx:alpine), and
// CON10ER_TEST_SWARM_CLIENT an image with wget (default
// mirror.gcr.io/library/alpine:3.22).
func TestSwarm(t *testing.T) {
	host := os.Getenv("CON10ER_TEST_SWARM_HOST")
	if host == "" {
		t.Skip("no swarm configured")
	}
	img, cli := os.Getenv("CON10ER_TEST_SWARM_IMAGE"), os.Getenv("CON10ER_TEST_SWARM_CLIENT")
	if img == "" {
		img = "mirror.gcr.io/library/nginx:alpine"
	}
	if cli == "" {
		cli = "mirror.gcr.io/library/alpine:3.22"
	}
	c, err := client.New(client.WithHost(host))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	stack := "c10t" + strconv.FormatInt(time.Now().UnixNano()%100000, 10)
	att, noatt := stack+"_default", stack+"_closed"
	for name, attachable := range map[string]bool{att: true, noatt: false} {
		if _, err := c.NetworkCreate(ctx, name, client.NetworkCreateOptions{Driver: "overlay", Attachable: attachable,
			Labels: map[string]string{edgeproxy.StackLabel: stack}}); err != nil {
			t.Fatal(err)
		}
	}
	replicas := uint64(2)
	spec := func(name string, nets ...string) swarm.ServiceSpec {
		s := swarm.ServiceSpec{Annotations: swarm.Annotations{Name: stack + "_" + name, Labels: map[string]string{edgeproxy.StackLabel: stack}},
			TaskTemplate: swarm.TaskSpec{ContainerSpec: &swarm.ContainerSpec{Image: img}},
			Mode:         swarm.ServiceMode{Replicated: &swarm.ReplicatedService{Replicas: &replicas}}}
		for _, n := range nets {
			s.TaskTemplate.Networks = append(s.TaskTemplate.Networks, swarm.NetworkAttachmentConfig{Target: n})
		}
		return s
	}
	for name, nets := range map[string][]string{"web": {noatt, att}, "kasse": {noatt}} {
		if _, err := c.ServiceCreate(ctx, client.ServiceCreateOptions{Spec: spec(name, nets...)}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
		defer ccancel()
		for _, s := range []string{"web", "kasse"} {
			_, _ = c.ServiceRemove(cctx, stack+"_"+s, client.ServiceRemoveOptions{})
		}
		_, _ = c.ContainerRemove(cctx, stack+"-probe", client.ContainerRemoveOptions{Force: true})
		for range 20 {
			_, e1 := c.NetworkRemove(cctx, att, client.NetworkRemoveOptions{})
			_, e2 := c.NetworkRemove(cctx, noatt, client.NetworkRemoveOptions{})
			if e1 != nil && e2 != nil && strings.Contains(e1.Error()+e2.Error(), "not found") || e1 == nil && e2 == nil {
				break
			}
			time.Sleep(time.Second)
		}
	})

	nets, err := edgeproxy.ServiceNetworks(ctx, c, stack, "web")
	if err != nil || len(nets) != 2 || nets[0].Name != att || !nets[0].Attachable || nets[1].Attachable {
		t.Fatalf("networks %+v, %v", nets, err)
	}
	rs := []routes.Route{{ID: "r1", TargetKind: routes.TargetService, Project: stack, Service: "web", Port: 80},
		{ID: "r2", TargetKind: routes.TargetService, Project: stack, Service: "kasse", Port: 80},
		{ID: "r3", TargetKind: routes.TargetService, Project: stack, Service: "missing", Port: 80}}
	targets, problems := gatecontrol.ResolveSwarmTargets(ctx, c, rs)
	if targets["r1"].Host != stack+"_web."+att || problems["r2"].Network != noatt || problems["r3"].Message == "" {
		t.Fatalf("targets %+v problems %+v", targets, problems)
	}

	// Tasks: wait until both replicas run.
	var ip netip.Addr
	for ctx.Err() == nil {
		if ip, err = edgeproxy.ResolveSwarmTask(ctx, c, stack, "web", att); err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := edgeproxy.ResolveSwarmTask(ctx, c, stack, "kasse", noatt); !errors.Is(err, edgeproxy.ErrNotAttachable) {
		t.Fatalf("not attachable: %v", err)
	}
	// A plain container (like the agent) joins the attachable network and
	// reaches the task address it resolved.
	created, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{Name: stack + "-probe",
		Config:     &container.Config{Image: cli, Cmd: []string{"sleep", "120"}},
		HostConfig: &container.HostConfig{}, NetworkingConfig: &network.NetworkingConfig{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := edgeproxy.JoinNetwork(ctx, c, created.ID, att); err != nil {
			t.Fatal(err)
		}
	}
	if err := edgeproxy.JoinNetwork(ctx, c, created.ID, noatt); err == nil {
		t.Fatal("joined a network that is not attachable")
	}
	ex, err := c.ExecCreate(ctx, created.ID, client.ExecCreateOptions{Cmd: []string{"wget", "-qO-", "-T5", "http://" + ip.String() + "/"},
		AttachStdout: true, AttachStderr: true})
	if err != nil {
		t.Fatal(err)
	}
	att2, err := c.ExecAttach(ctx, ex.ID, client.ExecAttachOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(att2.Reader)
	att2.Close()
	if !strings.Contains(string(out), "nginx") && !strings.Contains(strings.ToLower(string(out)), "<html") {
		t.Fatalf("task %s not reachable from the joined container: %q", ip, out)
	}
}
