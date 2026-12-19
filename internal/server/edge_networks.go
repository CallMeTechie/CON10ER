package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/edge"
)

// Project networks of CON10ER Edge (0.8.0). When CON10ER runs in a
// container, Edge reaches the containers of a local stack through the
// stack's network, so the own container has to be attached to it. Until
// 0.7.2 that happened on the first request into a stack: right after a
// start the routes failed until then, and attaching a network to a
// container with published ports makes Docker restart the proxies of those
// ports, which refused connections for a moment in the middle of traffic.
//
// Now every round of Edge attaches the networks its local routes need
// before Edge applies them (and, in the first round, before it listens at
// all); only missing networks are connected, nothing is ever disconnected.
// /readyz answers "ok" only after the first round, so an update waits for
// the networks instead of sending traffic into routes that cannot work yet.

// Defaults of the start of Edge.
const (
	// edgeReadyTimeout bounds how long /readyz waits for the first round of
	// Edge: a broken stack must not keep the server unready forever.
	edgeReadyTimeout = 60 * time.Second
	// edgeJoinTimeout bounds one network connect.
	edgeJoinTimeout = 15 * time.Second
	// edgeReadyRetry is the pause before the next try while the first round
	// of Edge is incomplete (e.g. the engine does not answer yet).
	edgeReadyRetry = 400 * time.Millisecond
)

// readiness is the gate of /readyz besides the database: closed once the
// first round of Edge has finished (or after its timeout).
type readiness struct {
	once sync.Once
	ch   chan struct{}
}

func newReadiness() *readiness { return &readiness{ch: make(chan struct{})} }

// done marks the server ready (idempotent).
func (r *readiness) done() { r.once.Do(func() { close(r.ch) }) }

// ok reports whether the server is ready.
func (r *readiness) ok() bool {
	select {
	case <-r.ch:
		return true
	default:
		return false
	}
}

// readyWithin marks the server ready after d at the latest, unless ctx ends first.
func (h *handlers) readyWithin(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-h.ready.ch:
	case <-ctx.Done():
	case <-t.C:
		if !h.ready.ok() {
			h.log.Warn("edge: first sync not finished in time, ready anyway", "timeout", d, "pendingNetworks", h.edgePendingNetworks())
			h.ready.done()
		}
	}
}

// edgeSelf returns the own container ID on c ("" when CON10ER does not
// run in a container there). known is false while that cannot be said yet
// (the engine does not answer): the caller tries again. The answer is
// remembered once known.
func (h *handlers) edgeSelf(ctx context.Context, c *client.Client) (id string, known bool) {
	st := h.edge
	if id := h.opts.Edge.SelfContainer; id != "" {
		return id, true
	}
	st.mu.Lock()
	id, known = st.self, st.selfKnown
	st.mu.Unlock()
	if known {
		return id, true
	}
	if !selfInContainer() {
		st.mu.Lock()
		st.selfKnown = true
		st.mu.Unlock()
		return "", true
	}
	self := h.detectInstall(ctx)
	if self.containerID == "" {
		return "", false // try again next time (the engine may not answer yet)
	}
	if c != nil {
		// The container must be on this engine.
		ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := c.ContainerInspect(ictx, self.containerID, client.ContainerInspectOptions{})
		cancel()
		if err != nil {
			return "", false
		}
	}
	st.mu.Lock()
	st.self, st.selfKnown = self.containerID, true
	st.mu.Unlock()
	return self.containerID, true
}

// edgeLocalNetworks returns the project networks the local routes of cfg
// need, by host.
func edgeLocalNetworks(cfg edge.Config) map[string][]string {
	out := map[string][]string{}
	for _, r := range cfg.Routes {
		t := r.Target
		if t.Kind != edge.TargetLocal || t.Network == "" || t.EnvID == "" {
			continue
		}
		if !slices.Contains(out[t.EnvID], t.Network) {
			out[t.EnvID] = append(out[t.EnvID], t.Network)
		}
	}
	for _, l := range out {
		sort.Strings(l)
	}
	return out
}

// edgeJoinNetworks attaches the own container to every network the local
// routes of cfg need that it is not attached to yet. It returns the
// networks that could not be attached, with the reason, and why attaching
// is not finished (nil: every network is attached or cannot be attached
// for good, such as a network that is gone). A network that fails is
// logged when it starts failing or its reason changes, not every round.
func (h *handlers) edgeJoinNetworks(ctx context.Context, cfg edge.Config) (failed map[string]string, pending error) {
	failed = map[string]string{}
	for envID, want := range edgeLocalNetworks(cfg) {
		c, err := h.opts.Docker.Get(envID)
		if err != nil {
			continue // the host is offline; the dial reports it
		}
		self, known := h.edgeSelf(ctx, c)
		if !known {
			pending = errors.Join(pending, errors.New("own container not identified yet"))
			continue
		}
		if self == "" {
			continue // not in a container: Edge reaches the networks directly
		}
		ictx, cancel := context.WithTimeout(ctx, edgeJoinTimeout)
		res, err := c.ContainerInspect(ictx, self, client.ContainerInspectOptions{})
		cancel()
		h.edge.mu.Lock()
		logIt := err != nil && h.edge.selfErr != err.Error()
		h.edge.selfErr = ""
		if err != nil {
			h.edge.selfErr = err.Error()
		}
		h.edge.mu.Unlock()
		if logIt {
			h.log.Warn("edge: own container not found, project networks not attached", "container", self, "error", err)
		}
		if err != nil {
			pending = errors.Join(pending, fmt.Errorf("inspecting own container: %w", err))
			continue
		}
		have := map[string]bool{}
		if ns := res.Container.NetworkSettings; ns != nil {
			for n := range ns.Networks {
				have[n] = true
			}
		}
		for _, n := range want {
			if have[n] {
				h.edgeJoined(n, "")
				continue
			}
			start := time.Now()
			cctx, cancel := context.WithTimeout(ctx, edgeJoinTimeout)
			_, err := c.NetworkConnect(cctx, n, client.NetworkConnectOptions{Container: self})
			cancel()
			if err != nil && !alreadyAttached(err) {
				failed[n] = err.Error()
				h.edgeJoined(n, err.Error())
				if !joinFailedForGood(err) {
					pending = errors.Join(pending, fmt.Errorf("attaching %s: %w", n, err))
				}
				continue
			}
			h.log.Info("edge: project network attached", "network", n, "took", time.Since(start).Round(time.Millisecond))
			h.edgeJoined(n, "")
		}
	}
	return failed, pending
}

// joinFailedForGood reports whether attaching a network failed for a reason
// that another try does not change (the network is gone, the engine refuses
// it), unlike a timeout or an engine that does not answer yet.
func joinFailedForGood(err error) bool {
	return cerrdefs.IsNotFound(err) || cerrdefs.IsInvalidArgument(err) || cerrdefs.IsPermissionDenied(err) ||
		cerrdefs.IsNotImplemented(err)
}

// alreadyAttached reports whether a connect failed only because the
// container is already in the network.
func alreadyAttached(err error) bool {
	return cerrdefs.IsConflict(err) || strings.Contains(err.Error(), "already exists in network")
}

// edgeJoined records the outcome of attaching network (problem "": attached).
func (h *handlers) edgeJoined(network, problem string) {
	st := h.edge
	st.mu.Lock()
	defer st.mu.Unlock()
	if problem == "" {
		st.joined[network] = true
		delete(st.joinErr, network)
		return
	}
	st.joined[network] = false
	if st.joinErr[network] != problem {
		h.log.Warn("edge: attaching project network failed", "network", network, "error", problem)
	}
	st.joinErr[network] = problem
}

// edgePendingNetworks lists the networks that could not be attached yet.
func (h *handlers) edgePendingNetworks() []string {
	if h.edge == nil {
		return nil
	}
	h.edge.mu.Lock()
	defer h.edge.mu.Unlock()
	out := make([]string, 0, len(h.edge.joinErr))
	for n := range h.edge.joinErr {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// errEdgeStarting is the answer of /readyz before the first round of Edge.
var errEdgeStarting = errors.New("edge starting")

// readyCheck is the part of /readyz after the database.
func (h *handlers) readyCheck() (int, error) {
	if h != nil && h.ready != nil && !h.ready.ok() {
		return http.StatusServiceUnavailable, errEdgeStarting
	}
	return http.StatusOK, nil
}
