package server

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/hoststats"
	"github.com/callmetechie/con10er/internal/store"
)

// HostLoadRetention is how long host load samples are kept.
const HostLoadRetention = 30 * 24 * time.Hour

// hostLoadRanges maps the ranges of the dashboard chart to their length and
// bucket width.
var hostLoadRanges = map[api.GetHostLoadHistoryParamsRange]struct{ span, bucket time.Duration }{
	api.GetHostLoadHistoryParamsRangeN24h: {24 * time.Hour, 10 * time.Minute},
	api.GetHostLoadHistoryParamsRangeN7d:  {7 * 24 * time.Hour, time.Hour},
	api.GetHostLoadHistoryParamsRangeN30d: {30 * 24 * time.Hour, 4 * time.Hour},
}

// startHostLoadSampler records the CPU and memory usage of every online
// host every interval and removes samples older than HostLoadRetention.
func (h *handlers) startHostLoadSampler() {
	interval := h.opts.HostLoadInterval
	if h.opts.Store == nil || interval < 0 {
		return
	}
	if interval == 0 {
		interval = time.Minute
	}
	ctx := h.bg
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		t := time.NewTicker(interval)
		defer t.Stop()
		var lastCleanup time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			now := time.Now().UTC()
			if err := h.sampleHostLoad(ctx, now); err != nil && ctx.Err() == nil {
				h.log.WarnContext(ctx, "record host load", "error", err)
			}
			if now.Sub(lastCleanup) >= time.Hour {
				lastCleanup = now
				if _, err := h.opts.Store.DeleteHostLoadBefore(ctx, now.Add(-HostLoadRetention)); err != nil && ctx.Err() == nil {
					h.log.WarnContext(ctx, "clean up host load", "error", err)
				}
			}
		}
	}()
}

// sampleHostLoad stores one sample of every host that answers.
func (h *handlers) sampleHostLoad(ctx context.Context, now time.Time) error {
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return err
	}
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		samples []store.HostLoadSample
	)
	for _, e := range envs {
		wg.Go(func() {
			st, ok := h.currentHostStats(ctx, e)
			if !ok || st.MemoryTotalBytes == 0 {
				return
			}
			mu.Lock()
			samples = append(samples, store.HostLoadSample{EnvironmentID: e.ID, At: now, CPUPercent: st.CPUPercent,
				MemoryUsed: st.MemoryUsedBytes, MemoryTotal: st.MemoryTotalBytes})
			mu.Unlock()
		})
	}
	wg.Wait()
	return h.opts.Store.AddHostLoadSamples(ctx, samples)
}

// currentHostStats returns the latest statistics of a host if it is reachable.
func (h *handlers) currentHostStats(ctx context.Context, e store.Environment) (hoststats.Stats, bool) {
	switch {
	case e.Kind == store.EnvironmentLocal && h.opts.LocalStats != nil:
		st, ok := h.opts.LocalStats.Latest()
		// A sampler that stopped long ago does not describe the host any more.
		return st, ok && time.Since(st.SampledAt) < 5*time.Minute
	case e.Kind == store.EnvironmentAgent && h.opts.Hub != nil && h.opts.Hub.Online(e.ID):
		sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		st, err := h.opts.Hub.HostStats(sctx, e.ID)
		return st, err == nil
	}
	return hoststats.Stats{}, false
}

func (h *handlers) GetHostLoadHistory(ctx context.Context, req api.GetHostLoadHistoryRequestObject) (api.GetHostLoadHistoryResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	rng := api.GetHostLoadHistoryParamsRangeN24h
	if req.Params.Range != nil {
		rng = *req.Params.Range
	}
	spec, ok := hostLoadRanges[rng]
	if !ok {
		return nil, badRequest("range muss 24h, 7d oder 30d sein")
	}
	var ids []string
	if id := deref(req.Params.EnvironmentId); id != "" {
		if _, err := requireEnv(ctx, auth.PermEnvironmentRead, id); err != nil {
			return nil, err
		}
		ids = []string{id}
	} else {
		envs, err := h.opts.Store.ListEnvironments(ctx)
		if err != nil {
			return nil, err
		}
		for _, e := range envs {
			if p.Grants.HasEnv(auth.PermEnvironmentRead, e.ID) {
				ids = append(ids, e.ID)
			}
		}
	}
	to := time.Now().UTC()
	from := to.Add(-spec.span).Truncate(spec.bucket)
	pts, err := h.opts.Store.HostLoadHistory(ctx, ids, from, to, spec.bucket)
	if err != nil {
		return nil, err
	}
	out := api.GetHostLoadHistory200JSONResponse{Range: api.HostLoadHistoryRange(rng), BucketSeconds: int(spec.bucket / time.Second),
		From: from, To: to, Hosts: len(ids), Points: make([]api.HostLoadPoint, 0, len(pts))}
	for _, pt := range pts {
		out.Points = append(out.Points, api.HostLoadPoint{At: pt.At, CpuPercent: float32(pt.CPUPercent),
			MemoryPercent: float32(pt.MemoryPercent), Hosts: pt.Hosts})
	}
	return out, nil
}

func (h *handlers) ListStackGitUpdates(ctx context.Context, _ api.ListStackGitUpdatesRequestObject) (api.ListStackGitUpdatesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListStackGitSources(ctx)
	if err != nil {
		return nil, err
	}
	out := api.ListStackGitUpdates200JSONResponse{}
	for _, g := range list {
		if g.LastCommit == "" || g.LastCommit == g.DeployedCommit {
			continue
		}
		s, err := h.opts.Store.GetStack(ctx, g.StackID)
		if err != nil {
			if isStoreNotFound(err) {
				continue
			}
			return nil, err
		}
		if !p.Grants.HasEnv(auth.PermStackRead, s.EnvironmentID) {
			continue
		}
		out = append(out, api.StackGitUpdate{StackId: s.ID, StackName: s.Name, EnvironmentId: s.EnvironmentID, Ref: nonEmpty(g.Ref),
			Commit: g.LastCommit, CommitMessage: nonEmpty(g.LastCommitMessage), DeployedCommit: nonEmpty(g.DeployedCommit),
			AutoDeploy: g.AutoDeploy, CheckedAt: g.LastCheckedAt})
	}
	slices.SortFunc(out, func(a, b api.StackGitUpdate) int {
		return deref(b.CheckedAt).Compare(deref(a.CheckedAt))
	})
	return out, nil
}
