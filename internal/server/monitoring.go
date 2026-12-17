package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/monitoring"
	"github.com/callmetechie/con10er/internal/runtimes"
	"github.com/callmetechie/con10er/internal/store"
)

// Monitoring (M32): the server samples every host and its containers once
// a minute into the database (store/monitoring.go), the job
// monitoring_rollup compacts the history by age, uptime checks run on
// their own schedule (monitoring_uptime.go) and alert rules are evaluated
// after every sample (monitoring_alerts.go).

const (
	jobMonitoringRollup = "monitoring_rollup"
	// retentionText describes the stored history (shown on the page).
	retentionText       = "1 min für 48 h, 15 min für 30 Tage, 1 h für 1 Jahr"
	licMonitoringAlerts = license.MonitoringAlerts
)

// monState is the memory of the collector between two samples.
type monState struct {
	mu         sync.Mutex
	series     map[string]seriesRef  // env + "\x00" + container → series
	counters   map[string]counterRef // previous counters per host or container ID
	since      map[string]time.Time  // last event poll per host
	pending    map[string]int64      // restarts not yet stored, per series key
	running    map[string]bool       // uptime checks running now
	prober     monitoring.Prober
	quiet      map[string]bool      // quiet hours active at the last evaluation, per rule
	quietSince map[string]time.Time // start of the current quiet hours, per rule
}

type seriesRef struct {
	id   int64
	seen time.Time
}

type counterRef struct {
	at                      time.Time
	cpu, sys                uint64
	rx, tx, ioRead, ioWrite uint64
}

func newMonState() *monState {
	return &monState{series: map[string]seriesRef{}, counters: map[string]counterRef{}, since: map[string]time.Time{},
		pending: map[string]int64{}, running: map[string]bool{}, quiet: map[string]bool{}, quietSince: map[string]time.Time{}}
}

// startMonitoring registers the rollup job and starts the loops.
func (h *handlers) startMonitoring() {
	h.mon = newMonState()
	h.mon.prober = monitoring.Prober{Resolver: h.opts.MonitoringResolver, RootCAs: h.opts.MonitoringRootCAs}
	interval := h.opts.MonitoringInterval
	if h.opts.Store == nil || interval < 0 {
		return
	}
	if interval == 0 {
		interval = time.Minute
	}
	ctx := h.bg
	h.loops.Add(3)
	go func() {
		defer h.loops.Done()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			now := time.Now().UTC()
			if err := h.collectMetrics(ctx, now); err != nil && ctx.Err() == nil {
				h.log.WarnContext(ctx, "monitoring: collect", "error", err)
			}
			h.evaluateAlerts(ctx, now)
		}
	}()
	go func() {
		defer h.loops.Done()
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			h.runDueChecks(ctx, time.Now().UTC())
		}
	}()
	go func() {
		defer h.loops.Done()
		timer := time.NewTimer(5 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			h.enqueueRollup(ctx)
			timer.Reset(time.Hour)
		}
	}()
}

// ---- collection ----

func seriesKey(envID, ctr string) string { return envID + "\x00" + ctr }

// seriesID returns the series of a host or container, creating it once.
func (h *handlers) seriesID(ctx context.Context, envID, ctr, stack string, now time.Time) (int64, error) {
	key := seriesKey(envID, ctr)
	h.mon.mu.Lock()
	ref, ok := h.mon.series[key]
	h.mon.mu.Unlock()
	if ok && now.Sub(ref.seen) < time.Hour {
		return ref.id, nil
	}
	id, err := h.opts.Store.EnsureMetricSeries(ctx, envID, ctr, stack, now)
	if err != nil {
		return 0, err
	}
	h.mon.mu.Lock()
	h.mon.series[key] = seriesRef{id: id, seen: now}
	h.mon.mu.Unlock()
	return id, nil
}

// delta returns the growth of a counter per second (0 after a reset).
func delta(cur, prev uint64, secs float64) int64 {
	if cur < prev || secs <= 0 {
		return 0
	}
	return int64(float64(cur-prev) / secs)
}

// collectMetrics stores one point of every reachable host and its
// containers.
func (h *handlers) collectMetrics(ctx context.Context, now time.Time) error {
	ctx = store.Unscoped(ctx)
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	for _, e := range envs {
		wg.Go(func() {
			if err := h.collectHost(ctx, e, now); err != nil && ctx.Err() == nil {
				h.log.DebugContext(ctx, "monitoring: host", "environment", e.Name, "error", err)
			}
		})
	}
	wg.Wait()
	// Forget the counters of containers that are gone.
	h.mon.mu.Lock()
	for k, c := range h.mon.counters {
		if now.Sub(c.at) > 10*time.Minute {
			delete(h.mon.counters, k)
		}
	}
	h.mon.mu.Unlock()
	return nil
}

func (h *handlers) collectHost(ctx context.Context, e store.Environment, now time.Time) error {
	ts := monitoring.Bucket(now, monitoring.Res1m)
	var pts []store.MetricPoint
	var hostMem uint64
	if st, ok := h.currentHostStats(ctx, e); ok && st.MemoryTotalBytes > 0 {
		hostMem = st.MemoryTotalBytes
		id, err := h.seriesID(ctx, e.ID, "", "", now)
		if err != nil {
			return err
		}
		key := "host\x00" + e.ID
		h.mon.mu.Lock()
		prev, had := h.mon.counters[key]
		h.mon.counters[key] = counterRef{at: now, rx: st.NetRxBytes, tx: st.NetTxBytes}
		h.mon.mu.Unlock()
		var rx, tx int64
		if had {
			secs := now.Sub(prev.at).Seconds()
			rx, tx = delta(st.NetRxBytes, prev.rx, secs), delta(st.NetTxBytes, prev.tx, secs)
		}
		cpu := int64(math.Round(st.CPUPercent * 10))
		pts = append(pts, store.MetricPoint{SeriesID: id, Res: monitoring.Res1m, TS: ts, Samples: 1, CPU: cpu, CPUMax: cpu,
			Mem: int64(st.MemoryUsedBytes), MemMax: int64(st.MemoryUsedBytes), MemLimit: int64(st.MemoryTotalBytes), //nolint:gosec // byte counts fit
			Disk: int64(st.DiskUsedBytes), DiskTotal: int64(st.DiskTotalBytes), Rx: rx, Tx: tx, NetMax: rx + tx}) //nolint:gosec // byte counts fit
	}
	if e.Runtime != string(runtimes.Kubernetes) && h.opts.Docker != nil {
		if c, err := h.opts.Docker.Get(e.ID); err == nil {
			cpts, err := h.collectContainers(ctx, c, e, now, hostMem)
			if err != nil {
				h.log.DebugContext(ctx, "monitoring: containers", "environment", e.Name, "error", err)
			}
			pts = append(pts, cpts...)
		}
	}
	return h.opts.Store.AddMetricPoints(ctx, pts)
}

// restartInfo is what the event poll learnt about restarts in a minute.
type restartInfo struct {
	count  int64
	reason string
}

// pollRestarts reads the container events of a host since the last poll
// and returns the restarts per container name: a start of a container that
// was not created in the same window (re-created containers of a deploy
// are no restarts). Kernel OOM kills are named as the reason.
func (h *handlers) pollRestarts(ctx context.Context, c *client.Client, e store.Environment, now time.Time) map[string]restartInfo {
	h.mon.mu.Lock()
	since, ok := h.mon.since[e.ID]
	h.mon.since[e.ID] = now
	h.mon.mu.Unlock()
	if !ok {
		return nil // first poll: only start counting from now
	}
	ectx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res := c.Events(ectx, client.EventsListOptions{Since: strconv.FormatInt(since.Unix(), 10), Until: strconv.FormatInt(now.Unix(), 10),
		Filters: make(client.Filters).Add("type", "container").Add("event", "create", "start", "die", "oom")})
	created, oom := map[string]bool{}, map[string]bool{}
	exit := map[string]string{}
	var starts []events.Message
	for done := false; !done; {
		select {
		case m, ok := <-res.Messages:
			if !ok {
				done = true
				break
			}
			switch m.Action {
			case events.ActionCreate:
				created[m.Actor.ID] = true
			case events.ActionOOM:
				oom[m.Actor.ID] = true
			case events.ActionDie:
				exit[m.Actor.ID] = m.Actor.Attributes["exitCode"]
			case events.ActionStart:
				starts = append(starts, m)
			}
		case err := <-res.Err:
			_ = err // end of the window (io.EOF) or an error: stop either way
			done = true
		case <-ectx.Done():
			done = true
		}
	}
	out := map[string]restartInfo{}
	for _, m := range starts {
		if created[m.Actor.ID] {
			continue
		}
		name := strings.TrimPrefix(m.Actor.Attributes["name"], "/")
		ri := out[name]
		ri.count++
		switch {
		case oom[m.Actor.ID]:
			ri.reason = "oom"
		case ri.reason == "" && exit[m.Actor.ID] != "":
			ri.reason = "exit " + exit[m.Actor.ID]
		}
		out[name] = ri
	}
	return out
}

func (h *handlers) collectContainers(ctx context.Context, c *client.Client, e store.Environment, now time.Time, hostMem uint64) ([]store.MetricPoint, error) {
	lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	list, err := c.ContainerList(lctx, client.ContainerListOptions{})
	if err != nil {
		return nil, err
	}
	restarts := h.pollRestarts(ctx, c, e, now)
	ts := monitoring.Bucket(now, monitoring.Res1m)
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out []store.MetricPoint
		sem = make(chan struct{}, 4)
	)
	for _, s := range list.Items {
		name := ""
		if len(s.Names) > 0 {
			name = strings.TrimPrefix(s.Names[0], "/")
		}
		if name == "" {
			continue
		}
		stack := s.Labels["com.docker.compose.project"]
		if stack == "" {
			stack = s.Labels["com.docker.stack.namespace"]
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			p, ok := h.containerPoint(lctx, c, s.ID, now, hostMem)
			if !ok {
				return
			}
			id, err := h.seriesID(ctx, e.ID, name, stack, now)
			if err != nil {
				return
			}
			key := seriesKey(e.ID, name)
			h.mon.mu.Lock()
			if ri, ok := restarts[name]; ok {
				h.mon.pending[key] += ri.count
			}
			p.Restarts, h.mon.pending[key] = h.mon.pending[key], 0
			h.mon.mu.Unlock()
			p.SeriesID, p.Res, p.TS, p.Samples = id, monitoring.Res1m, ts, 1
			mu.Lock()
			out = append(out, p)
			mu.Unlock()
		})
	}
	wg.Wait()
	// Restarts of containers that are not running right now wait for their
	// next point; the event is stored at once.
	for name, ri := range restarts {
		if !slices.ContainsFunc(list.Items, func(s container.Summary) bool {
			return len(s.Names) > 0 && strings.TrimPrefix(s.Names[0], "/") == name
		}) {
			h.mon.mu.Lock()
			h.mon.pending[seriesKey(e.ID, name)] += ri.count
			h.mon.mu.Unlock()
		}
		kind, msg := "restart", "Neustart"
		switch {
		case ri.reason == "oom":
			kind, msg = "oom", "Neustart: vom Kernel beendet (OOM)"
		case strings.HasPrefix(ri.reason, "exit "):
			msg = "Neustart nach Exit-Code " + strings.TrimPrefix(ri.reason, "exit ")
		}
		if ri.count > 1 {
			msg += fmt.Sprintf(" (%d×)", ri.count)
		}
		_ = h.opts.Store.AddMonitoringEvent(ctx, store.MonitoringEvent{ID: uuid.NewString(), EnvironmentID: e.ID, Container: name,
			Kind: kind, Message: msg, At: now})
	}
	return out, nil
}

// containerPoint reads one sample of a container. CPU and rates come from
// the difference to the previous sample.
func (h *handlers) containerPoint(ctx context.Context, c *client.Client, id string, now time.Time, hostMem uint64) (store.MetricPoint, bool) {
	res, err := c.ContainerStats(ctx, id, client.ContainerStatsOptions{})
	if err != nil {
		return store.MetricPoint{}, false
	}
	defer func() { _ = res.Body.Close() }()
	var s container.StatsResponse
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		return store.MetricPoint{}, false
	}
	cs := toContainerStats(&s)
	cur := counterRef{at: now, cpu: s.CPUStats.CPUUsage.TotalUsage, sys: s.CPUStats.SystemUsage, rx: cs.NetRx, tx: cs.NetTx,
		ioRead: cs.BlockRead, ioWrite: cs.BlockWrite}
	h.mon.mu.Lock()
	prev, had := h.mon.counters[id]
	h.mon.counters[id] = cur
	h.mon.mu.Unlock()
	p := store.MetricPoint{Mem: int64(cs.MemoryUsed), MemMax: int64(cs.MemoryUsed)} //nolint:gosec // byte counts fit
	// Without a limit Docker reports the memory of the host.
	if lim := cs.MemoryLimit; lim > 0 && (hostMem == 0 || float64(lim) < 0.99*float64(hostMem)) && lim < 1<<60 {
		p.MemLimit = int64(lim)
	}
	if had {
		secs := now.Sub(prev.at).Seconds()
		cpus := float64(s.CPUStats.OnlineCPUs)
		if cpus == 0 {
			cpus = float64(len(s.CPUStats.CPUUsage.PercpuUsage))
		}
		if cur.cpu >= prev.cpu && cur.sys > prev.sys && cpus > 0 {
			pct := float64(cur.cpu-prev.cpu) / float64(cur.sys-prev.sys) * cpus * 100
			p.CPU = int64(math.Round(pct * 10))
		}
		p.Rx, p.Tx = delta(cur.rx, prev.rx, secs), delta(cur.tx, prev.tx, secs)
		p.IORead, p.IOWrite = delta(cur.ioRead, prev.ioRead, secs), delta(cur.ioWrite, prev.ioWrite, secs)
	}
	p.CPUMax, p.NetMax = p.CPU, p.Rx+p.Tx
	return p, true
}

// ---- rollup job ----

func (h *handlers) registerMonitoringRollupJob() {
	h.registerJobKind(jobKind{
		name: jobMonitoringRollup,
		description: "Verdichtet den Monitoring-Verlauf (1 min → 15 min → 1 h) und löscht, was älter ist als " +
			"48 h, 30 Tage bzw. 1 Jahr",
		perms: staticPerms(),
		prepare: func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, string, error) {
			return json.RawMessage("{}"), "monitoring-rollup", nil
		},
		run:         h.runMonitoringRollup,
		timeout:     30 * time.Minute,
		maxAttempts: 1,
	})
}

// enqueueRollup queues the rollup unless one waits already.
func (h *handlers) enqueueRollup(ctx context.Context) {
	if h.opts.JobsDisabled || h.runner == nil {
		return
	}
	if q, _ := h.opts.Store.ListJobs(ctx, store.JobFilter{Type: jobMonitoringRollup, Status: store.JobQueued, Limit: 1}); len(q) > 0 {
		return
	}
	if _, err := h.runner.Enqueue(store.Unscoped(ctx), jobs.Spec{Type: jobMonitoringRollup, LockKey: "monitoring-rollup",
		CreatedBy: "monitoring", ActorType: "system"}); err != nil {
		h.log.WarnContext(ctx, "monitoring: enqueue rollup", "error", err)
	}
}

func (h *handlers) runMonitoringRollup(ctx context.Context, run *jobs.Run) (any, error) {
	ctx = store.Unscoped(ctx)
	return h.rollupMetrics(ctx, time.Now().UTC(), run.Logf)
}

// rollupResult is the result of the rollup job.
type rollupResult struct {
	Points15m int64 `json:"points15m"`
	Points1h  int64 `json:"points1h"`
	Deleted   int64 `json:"deleted"`
}

// rollupMetrics aggregates the last 47 hours again (idempotent) and
// removes what is past its retention.
func (h *handlers) rollupMetrics(ctx context.Context, now time.Time, logf func(string, ...any)) (rollupResult, error) {
	var out rollupResult
	from := now.Add(-47 * time.Hour)
	f15 := monitoring.Bucket(from, monitoring.Res15m) + monitoring.Res15m
	t15 := monitoring.Bucket(now, monitoring.Res15m)
	n, err := h.opts.Store.RollupMetrics(ctx, monitoring.Res1m, monitoring.Res15m, f15, t15)
	if err != nil {
		return out, err
	}
	out.Points15m = n
	f1h := monitoring.Bucket(from, monitoring.Res1h) + monitoring.Res1h
	t1h := monitoring.Bucket(now, monitoring.Res1h)
	if out.Points1h, err = h.opts.Store.RollupMetrics(ctx, monitoring.Res15m, monitoring.Res1h, f1h, t1h); err != nil {
		return out, err
	}
	logf("Verdichtet: %d Punkte zu 15 min, %d zu 1 h", out.Points15m, out.Points1h)
	for _, res := range monitoring.Resolutions {
		d, err := h.opts.Store.DeleteMetricPointsBefore(ctx, res, now.Add(-monitoring.Retention[res]).Unix())
		if err != nil {
			return out, err
		}
		out.Deleted += d
	}
	year := now.Add(-365 * 24 * time.Hour)
	if _, err := h.opts.Store.DeleteMonitoringEventsBefore(ctx, year); err != nil {
		return out, err
	}
	if _, err := h.opts.Store.DeleteStaleMetricSeries(ctx, year); err != nil {
		return out, err
	}
	if err := h.opts.Store.DeleteUptimeBefore(ctx, now.Add(-48*time.Hour), year); err != nil {
		return out, err
	}
	if err := h.opts.Store.DeleteIncidentsBefore(ctx, year); err != nil {
		return out, err
	}
	logf("Gelöscht: %d alte Punkte", out.Deleted)
	return out, nil
}

// ---- queries ----

func toAPIPoint(a store.MetricAgg) api.MonitoringPoint {
	return api.MonitoringPoint{At: time.Unix(a.TS, 0).UTC(), CpuPercent: float32(a.CPU), CpuMaxPercent: float32(a.CPUMax),
		MemoryBytes: float32(a.Mem), MemoryMaxBytes: float32(a.MemMax), MemoryLimitBytes: float32(a.MemLimit),
		DiskBytes: float32(a.Disk), DiskTotalBytes: float32(a.DiskTotal), NetRxBytesPerSecond: float32(a.Rx),
		NetTxBytesPerSecond: float32(a.Tx), IoReadBytesPerSecond: float32(a.IORead), IoWriteBytesPerSecond: float32(a.IOWrite),
		Restarts: int(a.Restarts)}
}

// summarize computes the head figures of a series.
func summarize(aggs []store.MetricAgg) api.MonitoringSummary {
	var s api.MonitoringSummary
	if len(aggs) == 0 {
		return s
	}
	var n, cpu, mem, rx, tx float64
	var ts []time.Time
	var disk []float64
	for _, a := range aggs {
		w := float64(a.Samples)
		n += w
		cpu, mem, rx, tx = cpu+a.CPU*w, mem+a.Mem*w, rx+a.Rx*w, tx+a.Tx*w
		if a.CPUMax >= float64(s.CpuMaxPercent) {
			s.CpuMaxPercent, s.CpuMaxAt = float32(a.CPUMax), ptr(time.Unix(a.TS, 0).UTC())
		}
		s.NetMaxBytesPerSecond = max(s.NetMaxBytesPerSecond, float32(a.NetMax))
		s.Restarts += int(a.Restarts)
		if a.DiskTotal > 0 {
			ts, disk = append(ts, time.Unix(a.TS, 0)), append(disk, a.Disk)
		}
	}
	last := aggs[len(aggs)-1]
	s.CpuAvgPercent, s.MemoryAvgBytes = float32(cpu/n), float32(mem/n)
	s.NetRxAvgBytesPerSecond, s.NetTxAvgBytesPerSecond = float32(rx/n), float32(tx/n)
	s.MemoryLimitBytes, s.DiskBytes, s.DiskTotalBytes = float32(last.MemLimit), float32(last.Disk), float32(last.DiskTotal)
	if slope, ok := monitoring.Trend(ts, disk); ok && ts[len(ts)-1].Sub(ts[0]) >= monitoring.MinTrendSpan {
		s.DiskGrowthBytesPerDay = ptr(float32(slope * 86400))
		if d := monitoring.DaysUntilFull(ts, disk, last.DiskTotal); d >= 0 {
			s.DiskFullInDays = ptr(float32(d))
		}
	}
	return s
}

// spark reduces values to at most n averaged steps.
func spark(vals []float64, n int) []float32 {
	out := []float32{}
	if len(vals) == 0 {
		return out
	}
	if len(vals) <= n {
		for _, v := range vals {
			out = append(out, float32(v))
		}
		return out
	}
	for i := range n {
		lo, hi := i*len(vals)/n, (i+1)*len(vals)/n
		var sum float64
		for _, v := range vals[lo:hi] {
			sum += v
		}
		out = append(out, float32(sum/float64(hi-lo)))
	}
	return out
}

func (h *handlers) QueryMonitoring(ctx context.Context, req api.QueryMonitoringRequestObject) (api.QueryMonitoringResponseObject, error) {
	envID, ctr := req.Params.EnvironmentId, strings.TrimSpace(deref(req.Params.Container))
	perm := auth.PermEnvironmentRead
	if ctr != "" {
		perm = auth.PermContainerRead
	}
	p, err := requireEnv(ctx, perm, envID)
	if err != nil {
		return nil, err
	}
	e, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return nil, envNotFound(err)
	}
	rng := "24h"
	if req.Params.Range != nil {
		rng = string(*req.Params.Range)
	}
	spec, ok := monitoring.Ranges[rng]
	if !ok {
		return nil, badRequest("range muss 1h, 24h, 7d, 30d oder 1y sein")
	}
	now := time.Now().UTC()
	from, to := spec.Window(now)
	res := monitoring.ResolutionFor(from, now)
	out := api.QueryMonitoring200JSONResponse{EnvironmentId: e.ID, EnvironmentName: e.Name, Range: api.MonitoringQueryResultRange(rng),
		From: from, To: to, StepSeconds: spec.Step, ResolutionSeconds: res, Points: []api.MonitoringPoint{},
		Containers: []api.MonitoringContainerRank{}, Events: []api.MonitoringEvent{}, Thresholds: []api.MonitoringThreshold{}}
	if ctr != "" {
		out.Container = &ctr
	}
	series, err := h.opts.Store.ListMetricSeries(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	var target *store.MetricSeries
	stacks := map[int64]store.MetricSeries{}
	var ids []int64
	ranking := ctr == "" && p.Grants.HasEnv(auth.PermContainerRead, e.ID)
	for i, s := range series {
		if s.Container == ctr {
			target = &series[i]
		}
		if s.Container == ctr || (ranking && s.Container != "") {
			ids = append(ids, s.ID)
			stacks[s.ID] = s
		}
	}
	if target != nil && target.Stack != "" {
		out.Stack = &target.Stack
	}
	aggs, err := h.opts.Store.QueryMetrics(ctx, ids, res, from.Unix(), to.Unix()+1, spec.Step)
	if err != nil {
		return nil, err
	}
	bySeries := map[int64][]store.MetricAgg{}
	for _, a := range aggs {
		bySeries[a.SeriesID] = append(bySeries[a.SeriesID], a)
	}
	if target != nil {
		for _, a := range bySeries[target.ID] {
			out.Points = append(out.Points, toAPIPoint(a))
		}
		out.Summary = summarize(bySeries[target.ID])
		if latest, err := h.opts.Store.QueryMetrics(ctx, []int64{target.ID}, monitoring.Res1m, now.Add(-5*time.Minute).Unix(),
			now.Unix()+1, monitoring.Res1m); err == nil && len(latest) > 0 {
			out.Current = ptr(toAPIPoint(latest[len(latest)-1]))
		}
	}
	if ranking {
		for id, list := range bySeries {
			s := stacks[id]
			if s.Container == "" {
				continue
			}
			sum := summarize(list)
			var cpus []float64
			for _, a := range list {
				cpus = append(cpus, a.CPU)
			}
			out.Containers = append(out.Containers, api.MonitoringContainerRank{Container: s.Container, Stack: s.Stack,
				CpuPercent: sum.CpuAvgPercent, MemoryBytes: sum.MemoryAvgBytes,
				NetBytesPerSecond: sum.NetRxAvgBytesPerSecond + sum.NetTxAvgBytesPerSecond, Restarts: sum.Restarts,
				CpuSpark: spark(cpus, 30)})
		}
		slices.SortFunc(out.Containers, func(a, b api.MonitoringContainerRank) int {
			if a.CpuPercent != b.CpuPercent {
				if a.CpuPercent > b.CpuPercent {
					return -1
				}
				return 1
			}
			return strings.Compare(a.Container, b.Container)
		})
	}
	if p.Grants.HasEnv(auth.PermContainerRead, e.ID) || ctr == "" {
		evs, err := h.opts.Store.ListMonitoringEvents(ctx, e.ID, ctr, from, to.Add(time.Second), 50)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			if ctr == "" && !p.Grants.HasEnv(auth.PermContainerRead, e.ID) {
				break
			}
			out.Events = append(out.Events, api.MonitoringEvent{At: ev.At, Kind: api.MonitoringEventKind(ev.Kind), Message: ev.Message,
				Container: nonEmpty(ev.Container)})
		}
	}
	if err := h.addAlertContext(ctx, e, ctr, target, from, &out); err != nil {
		return nil, err
	}
	slices.SortFunc(out.Events, func(a, b api.MonitoringEvent) int { return b.At.Compare(a.At) })
	return out, nil
}

// addAlertContext adds the thresholds of the rules that watch the host or
// container and the alerts that fired in the range.
func (h *handlers) addAlertContext(ctx context.Context, e store.Environment, ctr string, target *store.MetricSeries, from time.Time,
	out *api.QueryMonitoring200JSONResponse) error {
	if !hasMonitoringRead(ctx) {
		return nil
	}
	rules, err := h.opts.Store.ListAlertRules(ctx)
	if err != nil {
		return err
	}
	stack := ""
	if target != nil {
		stack = target.Stack
	}
	subject := subjectHost(e.ID)
	if ctr != "" {
		subject = subjectContainer(e.ID, ctr)
	}
	for _, r := range rules {
		if !r.Enabled || !ruleWatches(r, e.ID, ctr, stack) {
			continue
		}
		out.Thresholds = append(out.Thresholds, api.MonitoringThreshold{RuleId: r.ID, RuleName: r.Name, Metric: r.Metric,
			Operator: r.Operator, Threshold: float32(r.Threshold), DurationSeconds: r.DurationSeconds})
	}
	incs, err := h.opts.Store.ListIncidents(ctx, store.IncidentFilter{Since: from, Limit: 200})
	if err != nil {
		return err
	}
	for _, i := range incs {
		if i.RuleID == "" || i.Subject != subject {
			continue
		}
		msg := "Alarm „" + i.Title + "“"
		if i.EndedAt != nil {
			msg += " " + humanDuration(i.EndedAt.Sub(i.StartedAt)) + ", von selbst beendet"
		}
		out.Events = append(out.Events, api.MonitoringEvent{At: i.StartedAt, Kind: api.MonitoringEventKindAlert, Message: msg})
	}
	return nil
}

func hasMonitoringRead(ctx context.Context) bool {
	p, ok := principalFrom(ctx)
	return ok && p.Grants.Has(auth.PermMonitoringRead)
}

// humanDuration writes a duration as "6 min", "2 h 5 min" or "3 Tage".
func humanDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		hh, mm := int(d.Hours()), int(d.Minutes())%60
		if mm == 0 {
			return fmt.Sprintf("%d h", hh)
		}
		return fmt.Sprintf("%d h %d min", hh, mm)
	}
	return fmt.Sprintf("%d Tage", int(d.Hours()/24))
}

func (h *handlers) GetMonitoringOverview(ctx context.Context, _ api.GetMonitoringOverviewRequestObject) (api.GetMonitoringOverviewResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringRead); err != nil {
		return nil, err
	}
	out := api.GetMonitoringOverview200JSONResponse{Retention: retentionText}
	rules, err := h.opts.Store.ListAlertRules(ctx)
	if err != nil {
		return nil, err
	}
	states, err := h.opts.Store.ListAlertStates(ctx, "")
	if err != nil {
		return nil, err
	}
	firing := map[string]bool{}
	for _, s := range states {
		if s.Phase == monitoring.PhaseFiring {
			firing[s.RuleID] = true
		}
	}
	for _, r := range rules {
		if r.Enabled && firing[r.ID] {
			out.FiringAlerts++
		}
	}
	incs, err := h.opts.Store.ListIncidents(ctx, store.IncidentFilter{OpenOnly: true, Limit: 500})
	if err != nil {
		return nil, err
	}
	out.OpenIncidents = len(incs)
	checks, err := h.opts.Store.ListUptimeChecks(ctx)
	if err != nil {
		return nil, err
	}
	out.Checks = len(checks)
	for _, c := range checks {
		if c.Enabled && c.Status != "ok" && c.Status != "unknown" {
			out.ChecksFailing++
		}
	}
	ps, _ := h.prometheusSettings(ctx)
	out.PrometheusEnabled = ps.Enabled
	return out, nil
}
