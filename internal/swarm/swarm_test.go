package swarm

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/swarm"
)

func u64(n uint64) *uint64 { return &n }

func svc(id, image string, replicas uint64, running uint64) swarm.Service {
	return swarm.Service{ID: id, Spec: swarm.ServiceSpec{
		Annotations:  swarm.Annotations{Name: id},
		TaskTemplate: swarm.TaskSpec{ContainerSpec: &swarm.ContainerSpec{Image: image}},
		Mode:         swarm.ServiceMode{Replicated: &swarm.ReplicatedService{Replicas: u64(replicas)}},
	}, ServiceStatus: &swarm.ServiceStatus{RunningTasks: running, DesiredTasks: replicas}}
}

func task(service string, slot int, image string, desired, state swarm.TaskState, at time.Time) swarm.Task {
	return swarm.Task{ID: service + "-" + string(state) + "-" + string(rune('0'+slot)), ServiceID: service, Slot: slot, NodeID: "n1",
		DesiredState: desired, Status: swarm.TaskStatus{State: state, Timestamp: at, Err: "boom"},
		Spec: swarm.TaskSpec{ContainerSpec: &swarm.ContainerSpec{Image: image}}}
}

func TestUpdate(t *testing.T) {
	now := time.Now()
	newImg, oldImg := "web:3.2.1@sha256:aa", "web:3.2.0@sha256:bb"
	s := svc("api", newImg, 3, 3)
	s.UpdateStatus = &swarm.UpdateStatus{State: swarm.UpdateStateUpdating}
	tasks := []swarm.Task{
		task("api", 1, newImg, swarm.TaskStateRunning, swarm.TaskStateRunning, now),
		task("api", 2, newImg, swarm.TaskStateRunning, swarm.TaskStateRunning, now),
		task("api", 3, oldImg, swarm.TaskStateRunning, swarm.TaskStateRunning, now),
		task("other", 1, newImg, swarm.TaskStateRunning, swarm.TaskStateRunning, now),
	}
	u := Update(s, tasks, now)
	if u.State != StateUpdating || u.Done != 2 || u.Total != 3 {
		t.Fatalf("updating: %+v", u)
	}
	// A forced update keeps the image: tasks created since its start count.
	started := now.Add(-time.Minute)
	s.UpdateStatus = &swarm.UpdateStatus{State: swarm.UpdateStateUpdating, StartedAt: &started}
	tasks[0].CreatedAt = now
	tasks[1].CreatedAt = now.Add(-time.Hour)
	tasks[2].CreatedAt = now.Add(-time.Hour)
	if u := Update(s, tasks, now); u.Done != 1 || u.Total != 3 {
		t.Fatalf("forced update: %+v", u)
	}

	done := time.Date(2026, 12, 10, 12, 40, 0, 0, time.UTC)
	s.UpdateStatus = &swarm.UpdateStatus{State: swarm.UpdateStateRollbackCompleted, CompletedAt: &done}
	if u := Update(s, tasks, now); u.State != StateRolledBack || u.CompletedAt == nil || u.Done != 0 {
		t.Fatalf("rolled back: %+v", u)
	}
	s.UpdateStatus = &swarm.UpdateStatus{State: swarm.UpdateStateCompleted}
	if u := Update(s, tasks, now); u.State != StateCurrent {
		t.Fatalf("completed: %+v", u)
	}

	g := svc("grafana", "grafana:11", 1, 0)
	failed := []swarm.Task{task("grafana", 1, "grafana:11", swarm.TaskStateRunning, swarm.TaskStateRejected, now.Add(-time.Minute))}
	if u := Update(g, failed, now); u.State != StateFailing || u.Message != "boom" {
		t.Fatalf("failing: %+v", u)
	}
	// An old failure does not count, and neither does one when all tasks run.
	old := []swarm.Task{task("grafana", 1, "grafana:11", swarm.TaskStateRunning, swarm.TaskStateFailed, now.Add(-time.Hour))}
	if u := Update(g, old, now); u.State != StateCurrent {
		t.Fatalf("old failure: %+v", u)
	}
	g.ServiceStatus.RunningTasks = 1
	if u := Update(g, failed, now); u.State != StateCurrent {
		t.Fatalf("recovered: %+v", u)
	}
}

func TestNamesAndImages(t *testing.T) {
	if StripDigest("nginx:1.27@sha256:abc") != "nginx:1.27" || Tag("ghcr.io/acme/web-api:3.2.0@sha256:x") != "3.2.0" ||
		Tag("localhost:5000/app") != "latest" || Tag("redis:7.4") != "7.4" {
		t.Fatal("image helpers")
	}
	if TaskName("web_api", swarm.Task{Slot: 2}, "") != "web_api.2" || TaskName("exp", swarm.Task{NodeID: "abcdefghijklmnop"}, "") != "exp.abcdefghijkl" ||
		TaskName("exp", swarm.Task{NodeID: "x"}, "fsn-wrk-1") != "exp.fsn-wrk-1" {
		t.Fatal("task names")
	}
	if Mode(swarm.ServiceSpec{Mode: swarm.ServiceMode{Global: &swarm.GlobalService{}}}) != "global" || Mode(swarm.ServiceSpec{}) != "replicated" {
		t.Fatal("modes")
	}
}

func TestCurrentTasks(t *testing.T) {
	now := time.Now()
	ts := []swarm.Task{
		task("api", 2, "a", swarm.TaskStateRunning, swarm.TaskStateRunning, now),
		task("api", 1, "a", swarm.TaskStateShutdown, swarm.TaskStateShutdown, now.Add(-time.Minute)),
		task("api", 1, "a", swarm.TaskStateRunning, swarm.TaskStatePreparing, now),
		task("api", 3, "a", swarm.TaskStateShutdown, swarm.TaskStateFailed, now),
		task("db", 1, "a", swarm.TaskStateRunning, swarm.TaskStateRunning, now),
	}
	got := CurrentTasks(ts, "api", 1)
	if len(got) != 3 || got[0].Slot != 1 || got[0].Status.State != swarm.TaskStatePreparing || got[1].Slot != 2 || got[2].Status.State != swarm.TaskStateFailed {
		t.Fatalf("order: %+v", got)
	}
}

func TestParseLogLine(t *testing.T) {
	l := ParseLogLine("2026-12-10T21:06:12.123456789Z com.docker.swarm.node.id=n1,com.docker.swarm.service.id=s1,com.docker.swarm.task.id=t1 starting web-api 3.2.1", true)
	if l.TaskID != "t1" || l.NodeID != "n1" || l.Text != "starting web-api 3.2.1" || !strings.HasPrefix(l.Time, "2026-12-10T21:06:12") {
		t.Fatalf("with timestamp: %+v", l)
	}
	l = ParseLogLine("com.docker.swarm.node.id=n1,com.docker.swarm.task.id=t2 hello world", false)
	if l.TaskID != "t2" || l.Text != "hello world" {
		t.Fatalf("without timestamp: %+v", l)
	}
	if l := ParseLogLine("plain text line", false); l.Text != "plain text line" || l.TaskID != "" {
		t.Fatalf("plain: %+v", l)
	}
}

func TestReservations(t *testing.T) {
	now := time.Now()
	a := task("api", 1, "a", swarm.TaskStateRunning, swarm.TaskStateRunning, now)
	a.Spec.Resources = &swarm.ResourceRequirements{Reservations: &swarm.Resources{NanoCPUs: 5e8, MemoryBytes: 256 << 20}}
	b := task("api", 2, "a", swarm.TaskStateRunning, swarm.TaskStateRunning, now)
	c := task("api", 3, "a", swarm.TaskStateShutdown, swarm.TaskStateShutdown, now)
	c.Spec.Resources = a.Spec.Resources
	cpu, mem, n := Reservations([]swarm.Task{a, b, c}, "n1")
	if cpu != 5e8 || mem != 256<<20 || n != 2 {
		t.Fatalf("reservations: %d %d %d", cpu, mem, n)
	}
}

func TestParseEnv(t *testing.T) {
	env, bad := ParseEnv("# c\nTAG=3.2.1\nexport NAME='web'\n\nQ=\"a b\"\n")
	if bad != 0 || env["TAG"] != "3.2.1" || env["NAME"] != "web" || env["Q"] != "a b" {
		t.Fatalf("env: %v %d", env, bad)
	}
	if _, bad := ParseEnv("OK=1\nnot a var\n"); bad != 2 {
		t.Fatalf("bad line: %d", bad)
	}
	if !ValidStackName("web") || ValidStackName("Web") || ValidStackName("-x") {
		t.Fatal("stack names")
	}
}

func TestCommandEnv(t *testing.T) {
	c := &CLI{Binary: "docker"}
	cmd := c.Command(context.Background(), "unix:///run/x.sock", t.TempDir(), map[string]string{"TAG": "1", "DOCKER_HOST": "tcp://evil:2375"}, "stack", "ls")
	if !slices.Contains(cmd.Env, "TAG=1") || !slices.Contains(cmd.Env, "DOCKER_HOST=unix:///run/x.sock") || slices.Contains(cmd.Env, "DOCKER_HOST=tcp://evil:2375") {
		t.Fatalf("env: %v", cmd.Env)
	}
}
