// Package swarm holds the Docker Swarm logic of CON10ER (M21) that does not
// need a server: the update state of a service, task names, the parsing of
// service log lines and the docker CLI runner for docker stack deploy.
//
// Swarm environments reach a manager node through the same connections as
// Docker (agent, socket, TCP with TLS); the Docker Engine API of the manager
// answers for the whole swarm.
package swarm

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/swarm"
)

// StackLabel is the label docker stack deploy puts on every object of a stack.
const StackLabel = "com.docker.stack.namespace"

// Update states reported to the UI.
const (
	StateCurrent         = "current"
	StateUpdating        = "updating"
	StatePaused          = "paused"
	StateRollbackStarted = "rollback_started"
	StateRollbackPaused  = "rollback_paused"
	StateRolledBack      = "rolled_back"
	StateFailing         = "failing"
)

// failingWindow is how far back failed tasks make a service "failing".
const failingWindow = 10 * time.Minute

// UpdateInfo is the update state of a service.
type UpdateInfo struct {
	State       string
	StartedAt   *time.Time
	CompletedAt *time.Time
	Message     string
	// Done and Total are set while an update runs: running tasks with the
	// image of the current spec and the tasks the update replaces.
	Done, Total int
}

// Image returns the image of a task spec without the digest the swarm pins.
func Image(spec swarm.TaskSpec) string {
	if spec.ContainerSpec == nil {
		return ""
	}
	return StripDigest(spec.ContainerSpec.Image)
}

// StripDigest removes "@sha256:…" from an image reference.
func StripDigest(ref string) string {
	if i := strings.Index(ref, "@"); i >= 0 {
		return ref[:i]
	}
	return ref
}

// Tag returns the tag of an image reference ("3.2.1" of "ghcr.io/acme/web:3.2.1").
func Tag(ref string) string {
	ref = StripDigest(ref)
	slash := strings.LastIndex(ref, "/")
	if i := strings.LastIndex(ref, ":"); i > slash {
		return ref[i+1:]
	}
	return "latest"
}

// Desired returns how many tasks a service wants (replicas, or the running
// count of a global service as reported by the list status).
func Desired(s swarm.Service) int {
	if s.ServiceStatus != nil {
		return int(s.ServiceStatus.DesiredTasks) //nolint:gosec // task counts are small
	}
	if s.Spec.Mode.Replicated != nil && s.Spec.Mode.Replicated.Replicas != nil {
		return int(*s.Spec.Mode.Replicated.Replicas) //nolint:gosec // replica counts are small
	}
	return 0
}

// Mode names the service mode.
func Mode(s swarm.ServiceSpec) string {
	switch {
	case s.Mode.Global != nil:
		return "global"
	case s.Mode.ReplicatedJob != nil:
		return "replicated-job"
	case s.Mode.GlobalJob != nil:
		return "global-job"
	}
	return "replicated"
}

// Update computes the update state of a service from its update status and
// its tasks (all tasks of the swarm may be passed; others are ignored).
//
//   - A running update reports how many running tasks were created by it (or,
//     without a start time, carry the image of the new spec).
//   - A finished rollback is "rolled_back" with its time.
//   - Without an update, a service whose tasks failed recently and that runs
//     fewer tasks than it wants is "failing" with the newest error.
func Update(s swarm.Service, tasks []swarm.Task, now time.Time) UpdateInfo {
	var u UpdateInfo
	if st := s.UpdateStatus; st != nil {
		u.StartedAt, u.CompletedAt, u.Message = st.StartedAt, st.CompletedAt, st.Message
		switch st.State {
		case swarm.UpdateStateUpdating:
			u.State = StateUpdating
		case swarm.UpdateStatePaused:
			u.State = StatePaused
		case swarm.UpdateStateRollbackStarted:
			u.State = StateRollbackStarted
		case swarm.UpdateStateRollbackPaused:
			u.State = StateRollbackPaused
		case swarm.UpdateStateRollbackCompleted:
			u.State = StateRolledBack
		}
	}
	running, desired := 0, Desired(s)
	var lastFail *swarm.Task
	want := ""
	if s.Spec.TaskTemplate.ContainerSpec != nil {
		want = s.Spec.TaskTemplate.ContainerSpec.Image
	}
	for i := range tasks {
		t := &tasks[i]
		if t.ServiceID != s.ID {
			continue
		}
		if t.DesiredState == swarm.TaskStateRunning && t.Status.State == swarm.TaskStateRunning {
			running++
			if updatedTask(*t, want, u.StartedAt) {
				u.Done++
			}
		}
		if (t.Status.State == swarm.TaskStateFailed || t.Status.State == swarm.TaskStateRejected) &&
			now.Sub(t.Status.Timestamp) < failingWindow && (lastFail == nil || t.Status.Timestamp.After(lastFail.Status.Timestamp)) {
			lastFail = t
		}
	}
	if s.ServiceStatus != nil {
		running = int(s.ServiceStatus.RunningTasks) //nolint:gosec // task counts are small
	}
	if u.State == StateUpdating || u.State == StateRollbackStarted {
		u.Total = desired
		u.Done = min(u.Done, desired)
		return u
	}
	u.Done = 0
	if u.State == "" {
		u.State = StateCurrent
		if lastFail != nil && running < desired {
			u.State = StateFailing
			u.Message = taskError(*lastFail)
		}
	}
	return u
}

// updatedTask reports whether a running task belongs to the update that
// started at started: it was created since then (this also covers forced
// updates with the same image), or, without a start time, it runs the image
// of the current spec.
func updatedTask(t swarm.Task, want string, started *time.Time) bool {
	if started != nil {
		return !t.CreatedAt.Before(*started)
	}
	return t.Spec.ContainerSpec != nil && t.Spec.ContainerSpec.Image == want
}

func taskError(t swarm.Task) string {
	if t.Status.Err != "" {
		return t.Status.Err
	}
	return t.Status.Message
}

// TaskName is the name docker service ps shows: service.slot for replicated
// services, service.node for global ones.
func TaskName(service string, t swarm.Task, nodeName string) string {
	if t.Slot > 0 {
		return service + "." + strconv.Itoa(t.Slot)
	}
	if nodeName != "" {
		return service + "." + nodeName
	}
	if len(t.NodeID) > 12 {
		return service + "." + t.NodeID[:12]
	}
	return service + "." + t.NodeID
}

// CurrentTasks orders the tasks of one service for display: those the swarm
// wants running first (by slot), then at most history of the newest finished
// ones (a failed start, the tasks an update just replaced).
func CurrentTasks(tasks []swarm.Task, serviceID string, history int) []swarm.Task {
	var cur, old []swarm.Task
	for _, t := range tasks {
		if t.ServiceID != serviceID {
			continue
		}
		if t.DesiredState == swarm.TaskStateRunning || t.DesiredState == swarm.TaskStateReady || t.DesiredState == swarm.TaskStateComplete && t.Status.State != swarm.TaskStateComplete {
			cur = append(cur, t)
		} else {
			old = append(old, t)
		}
	}
	slices.SortFunc(cur, func(a, b swarm.Task) int {
		if a.Slot != b.Slot {
			return a.Slot - b.Slot
		}
		return strings.Compare(a.NodeID, b.NodeID)
	})
	slices.SortFunc(old, func(a, b swarm.Task) int { return b.Status.Timestamp.Compare(a.Status.Timestamp) })
	if len(old) > history {
		old = old[:history]
	}
	return append(cur, old...)
}

// LogLine is one line of service logs requested with details.
type LogLine struct {
	TaskID, NodeID string
	Time           string // RFC 3339 timestamp when requested
	Text           string
}

// ParseLogLine splits a line of the service logs API called with details
// (and optionally timestamps): "[<time> ]com.docker.swarm.node.id=…,
// com.docker.swarm.service.id=…,com.docker.swarm.task.id=… <text>".
func ParseLogLine(line string, timestamps bool) LogLine {
	var l LogLine
	rest := line
	if timestamps {
		if ts, after, ok := strings.Cut(rest, " "); ok {
			if _, err := time.Parse(time.RFC3339Nano, ts); err == nil {
				l.Time, rest = ts, after
			}
		}
	}
	attrs, text, ok := strings.Cut(rest, " ")
	if !ok {
		attrs, text = rest, ""
	}
	if !strings.Contains(attrs, "com.docker.swarm.") {
		l.Text = rest
		return l
	}
	for _, kv := range strings.Split(attrs, ",") {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "com.docker.swarm.task.id":
			l.TaskID = v
		case "com.docker.swarm.node.id":
			l.NodeID = v
		}
	}
	l.Text = text
	return l
}

// Reservations sums the reserved CPUs (nano) and memory of the tasks that run
// on a node.
func Reservations(tasks []swarm.Task, nodeID string) (nanoCPUs, memory int64, running int) {
	for _, t := range tasks {
		if t.NodeID != nodeID || t.DesiredState != swarm.TaskStateRunning || t.Status.State != swarm.TaskStateRunning {
			continue
		}
		running++
		if r := t.Spec.Resources; r != nil && r.Reservations != nil {
			nanoCPUs += r.Reservations.NanoCPUs
			memory += r.Reservations.MemoryBytes
		}
	}
	return nanoCPUs, memory, running
}
