package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/schedule"
	"github.com/callmetechie/con10er/internal/store"
)

// jobKind is a job type as the API sees it: the runner's type plus input
// validation, the permissions needed to start it and its lock.
type jobKind struct {
	name        string
	description string
	// perms are the environment permissions needed besides job:manage.
	perms func(target json.RawMessage) []string
	// prepare validates and normalises the target and returns the lock key.
	prepare func(ctx context.Context, envID string, target json.RawMessage) (json.RawMessage, string, error)
	run     jobs.Handler
	// targetSchema is the JSON schema of the target for generic forms
	// (nil when the target has no fixed schema).
	targetSchema map[string]any
	// mutating jobs are audited when they finish.
	mutating    bool
	timeout     time.Duration
	maxAttempts int
	backoff     time.Duration
}

// registerJobKind adds a job type to the runner and the API. Later modules
// (e.g. backups) register their kinds the same way.
func (h *handlers) registerJobKind(k jobKind) {
	if h.kinds == nil {
		h.kinds = map[string]jobKind{}
	}
	h.kinds[k.name] = k
	run := k.run
	// CON10ER Cloud: hosts of read-only or suspended tenants take no more jobs.
	handler := func(ctx context.Context, r *jobs.Run) (any, error) {
		if err := h.cloudJobAllowed(ctx, r.Job.EnvironmentID); err != nil {
			return nil, jobs.Permanent(err)
		}
		if h.moves().job(r.Job.EnvironmentID, r.Job.Target) {
			return nil, jobs.Later(errCloudUpkeep, cloudUpkeepLater)
		}
		return run(ctx, r)
	}
	h.runner.Register(jobs.Type{Name: k.name, Handler: handler, Timeout: k.timeout, MaxAttempts: k.maxAttempts, Backoff: k.backoff})
}

func staticPerms(p ...string) func(json.RawMessage) []string {
	return func(json.RawMessage) []string { return p }
}

// jobActor is the actor of work done by a job: the scheduler, or the user
// who started it.
func jobActor(j store.Job) actor {
	if j.ScheduleID != "" && j.CreatedBy == "scheduler" {
		return actor{Type: "system", Name: "scheduler"}
	}
	if j.ActorType == "system" {
		return actor{Type: "system", Name: j.CreatedBy}
	}
	return actor{Type: "system", Name: "job:" + j.CreatedBy}
}

// startJobSystem creates the runner and scheduler and starts them on bg.
func (h *handlers) startJobSystem() {
	o := h.opts
	h.runner = jobs.New(jobs.Options{DB: o.Store, Logger: o.Logger, Workers: o.JobWorkers, PollInterval: o.JobPollInterval,
		OnFinish: h.jobFinished})
	h.registerBuiltinJobKinds()
	h.scheduler = &jobs.Scheduler{DB: o.Store, Runner: h.runner, Logger: o.Logger, Tick: o.ScheduleTick, Spec: h.scheduleSpec,
		OnFire: h.scheduleFired}
	if o.Store == nil || o.JobsDisabled {
		return
	}
	ctx := h.bg
	if n, err := h.runner.Recover(ctx); err != nil {
		h.log.Error("recover jobs", "error", err)
	} else if n > 0 {
		h.log.Warn("jobs interrupted by restart marked as failed", "count", n)
	}
	if err := o.Store.FailRunningScans(ctx, time.Now()); err != nil {
		h.log.Error("recover scans", "error", err)
	}
	h.loops.Add(3)
	go func() { defer h.loops.Done(); h.runner.Run(ctx) }()
	go func() { defer h.loops.Done(); h.scheduler.Run(ctx) }()
	go func() { defer h.loops.Done(); h.cleanupLoop(ctx) }()
	h.loops.Add(1)
	go func() { defer h.loops.Done(); h.backupUsageLoop(ctx) }()
}

func (h *handlers) registerBuiltinJobKinds() {
	h.registerScanJob()
	h.registerModuleScanJob()
	h.registerImageUpdateJob()
	h.registerPruneJob()
	h.registerGitSyncJob()
	h.registerStackUpdateJob()
	h.registerExecJob()
	h.registerBackupJobKinds()
	h.registerAssistantJobKinds()
	h.registerMonitoringRollupJob()
}

// cleanupLoop applies the retention of jobs and scans once a day.
func (h *handlers) cleanupLoop(ctx context.Context) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		h.cleanupOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (h *handlers) cleanupOnce(ctx context.Context) {
	now := time.Now()
	if d := h.opts.JobRetention; d > 0 {
		if n, err := h.opts.Store.DeleteFinishedJobs(ctx, now.Add(-d)); err != nil && ctx.Err() == nil {
			h.log.Error("delete old jobs", "error", err)
		} else if n > 0 {
			h.log.Info("deleted old jobs", "count", n)
		}
	}
	if d := h.opts.ScanRetention; d > 0 {
		if n, err := h.opts.Store.DeleteOldScanRuns(ctx, now.Add(-d)); err != nil && ctx.Err() == nil {
			h.log.Error("delete old scans", "error", err)
		} else if n > 0 {
			h.log.Info("deleted old scans", "count", n)
		}
	}
}

// jobFinished audits mutating jobs and failures and sends job.failed.
func (h *handlers) jobFinished(ctx context.Context, j store.Job) {
	k := h.kinds[j.Type]
	ctx = withActor(ctx, jobActor(j))
	if k.mutating || j.Status == store.JobFailed {
		outcome := outcomeSuccess
		if j.Status != store.JobSucceeded {
			outcome = outcomeFailure
		}
		details := map[string]any{"job": j.ID, "type": j.Type, "status": j.Status, "attempts": j.Attempts}
		if j.Error != "" {
			details["error"] = j.Error
		}
		if j.ScheduleID != "" {
			details["schedule"] = j.ScheduleID
		}
		h.audit(ctx, auditEntry{Action: "job.finish", ResourceType: "job", ResourceID: j.ID, ResourceName: j.Type,
			EnvironmentID: j.EnvironmentID, Outcome: outcome, Details: details})
	}
	if j.Status == store.JobFailed {
		h.notify(ctx, j.EnvironmentID, message{event: eventJobFailed, severity: sevError,
			title: fmt.Sprintf("Job %s fehlgeschlagen", j.Type), body: truncate(j.Error, 1000), link: "/jobs/" + j.ID})
	}
	h.backupJobFinished(ctx, j)
}

// scheduleSpec turns a due schedule into a job.
func (h *handlers) scheduleSpec(ctx context.Context, s store.Schedule) (jobs.Spec, error) {
	k, ok := h.kinds[s.JobType]
	if !ok {
		return jobs.Spec{}, fmt.Errorf("unbekannter Job-Typ %q", s.JobType)
	}
	ctx = withActor(ctx, actor{Type: "system", Name: "scheduler"})
	target, lock, err := k.prepare(ctx, s.EnvironmentID, json.RawMessage(s.Target))
	if err != nil {
		return jobs.Spec{}, err
	}
	return jobs.Spec{Type: s.JobType, EnvironmentID: s.EnvironmentID, Target: target, LockKey: lock, CreatedBy: "scheduler",
		ActorType: "system"}, nil
}

func (h *handlers) scheduleFired(ctx context.Context, s store.Schedule, j store.Job, err error) {
	ctx = withActor(ctx, actor{Type: "system", Name: "scheduler"})
	e := auditEntry{Action: "schedule.fire", ResourceType: "schedule", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"type": s.JobType, "job": j.ID}}
	if err != nil {
		e.Outcome, e.Details["error"] = outcomeFailure, errMessage(err)
		h.notify(ctx, s.EnvironmentID, message{event: eventJobFailed, severity: sevError,
			title: fmt.Sprintf("Zeitplan „%s“ konnte keinen Job starten", s.Name), body: errMessage(err), link: "/schedules/" + s.ID})
	}
	h.audit(ctx, e)
}

func errMessage(err error) string {
	var he *httpError
	if errors.As(err, &he) {
		return he.Message
	}
	return err.Error()
}

func toAPIJob(j store.Job) api.Job {
	out := api.Job{Id: j.ID, Type: j.Type, EnvironmentId: j.EnvironmentID, Status: api.JobStatus(j.Status), Attempts: j.Attempts,
		MaxAttempts: j.MaxAttempts, RunAfter: j.RunAfter, CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
		CreatedBy: j.CreatedBy, ActorType: j.ActorType, ScheduleId: nonEmpty(j.ScheduleID), LockKey: nonEmpty(j.LockKey),
		CancelRequested: j.CancelRequested, Error: nonEmpty(j.Error), Target: map[string]any{}}
	_ = json.Unmarshal([]byte(j.Target), &out.Target)
	if j.Result != "" {
		var v any
		if json.Unmarshal([]byte(j.Result), &v) == nil {
			out.Result = v
		}
	}
	return out
}

// envsWith returns the environments where p holds perm; nil means all
// (the permission is global).
func (h *handlers) envsWith(ctx context.Context, p *principal, perm string) ([]string, error) {
	if p.Grants.Has(perm) {
		return nil, nil
	}
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, e := range envs {
		if p.Grants.HasEnv(perm, e.ID) {
			out = append(out, e.ID)
		}
	}
	return out, nil
}

// envFilter limits a list to one environment (checked) or to all the
// caller may see with perm.
func (h *handlers) envFilter(ctx context.Context, perm string, envID *string) ([]string, error) {
	if envID != nil && *envID != "" {
		if _, err := requireEnv(ctx, perm, *envID); err != nil {
			return nil, err
		}
		return []string{*envID}, nil
	}
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	return h.envsWith(ctx, p, perm)
}

func (h *handlers) ListJobTypes(ctx context.Context, _ api.ListJobTypesRequestObject) (api.ListJobTypesResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	out := api.ListJobTypes200JSONResponse{}
	for _, name := range h.runner.Types() {
		k := h.kinds[name]
		perms := []string{}
		if k.perms != nil {
			perms = append(perms, k.perms(nil)...)
		}
		info := api.JobTypeInfo{Name: name, Description: k.description, Permissions: perms}
		if k.targetSchema != nil {
			info.TargetSchema = ptr(k.targetSchema)
		}
		out = append(out, info)
	}
	return out, nil
}

func (h *handlers) ListJobs(ctx context.Context, req api.ListJobsRequestObject) (api.ListJobsResponseObject, error) {
	envs, err := h.envFilter(ctx, auth.PermJobRead, req.Params.EnvironmentId)
	if err != nil {
		return nil, err
	}
	limit := deref(req.Params.Limit)
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	f := store.JobFilter{EnvironmentIDs: envs, Type: deref(req.Params.Type), ScheduleID: deref(req.Params.ScheduleId),
		Before: req.Params.Before, Limit: limit}
	if req.Params.Status != nil {
		f.Status = string(*req.Params.Status)
	}
	list, err := h.opts.Store.ListJobs(ctx, f)
	if err != nil {
		return nil, err
	}
	page := api.JobPage{Items: make([]api.Job, 0, len(list))}
	for _, j := range list {
		page.Items = append(page.Items, toAPIJob(j))
	}
	if len(list) == limit {
		page.NextBefore = ptr(list[len(list)-1].CreatedAt)
	}
	return api.ListJobs200JSONResponse(page), nil
}

// checkJobPerms checks job:manage and the kind's permissions for envID.
func (h *handlers) checkJobPerms(ctx context.Context, k jobKind, envID string, target json.RawMessage) (*principal, error) {
	p, err := requireEnv(ctx, auth.PermJobManage, envID)
	if err != nil {
		return nil, err
	}
	if k.perms != nil {
		for _, perm := range k.perms(target) {
			if _, err := requireEnv(ctx, perm, envID); err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}

func actorTypeOf(p *principal) string {
	switch {
	case p.Token == nil:
		return "user"
	case p.User.Kind == store.UserKindService:
		return "service"
	}
	return "token"
}

// actorTypeFor is actorTypeOf, with "assistant" for work of the assistant.
func actorTypeFor(ctx context.Context, p *principal) string {
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return "assistant"
	}
	return actorTypeOf(p)
}

func rawTarget(m *map[string]any) json.RawMessage {
	if m == nil {
		return json.RawMessage("{}")
	}
	b, _ := json.Marshal(*m)
	return b
}

// enqueueJob validates a request for a job and queues it.
func (h *handlers) enqueueJob(ctx context.Context, typ, envID string, target json.RawMessage, maxAttempts int, scheduleID string) (store.Job, error) {
	k, ok := h.kinds[typ]
	if !ok {
		return store.Job{}, badRequest("Unbekannter Job-Typ: " + typ)
	}
	p, err := h.checkJobPerms(ctx, k, envID, target)
	if err != nil {
		return store.Job{}, err
	}
	return h.enqueueAs(ctx, p, typ, envID, target, maxAttempts, scheduleID)
}

// enqueueAs queues a job for p after the caller checked the permissions.
func (h *handlers) enqueueAs(ctx context.Context, p *principal, typ, envID string, target json.RawMessage, maxAttempts int,
	scheduleID string,
) (store.Job, error) {
	k, ok := h.kinds[typ]
	if !ok {
		return store.Job{}, badRequest("Unbekannter Job-Typ: " + typ)
	}
	if h.opts.JobsDisabled {
		return store.Job{}, errStatus(http.StatusNotImplemented, "jobs_disabled", "Jobs sind auf diesem Server abgeschaltet")
	}
	e, err := h.opts.Store.GetEnvironment(ctx, envID)
	if err != nil {
		return store.Job{}, envNotFound(err)
	}
	if err := h.cloudJobAllowed(ctx, envID); err != nil {
		return store.Job{}, err
	}
	if isSlot(e) && !slotJobs[typ] {
		return store.Job{}, errNotInCloud("Diese Aufgabe")
	}
	norm, lock, err := k.prepare(ctx, envID, target)
	if err != nil {
		return store.Job{}, err
	}
	if maxAttempts < 0 || maxAttempts > 10 {
		return store.Job{}, badRequest("maxAttempts: 1 bis 10")
	}
	j, err := h.runner.Enqueue(ctx, jobs.Spec{Type: typ, EnvironmentID: envID, Target: norm, LockKey: lock, MaxAttempts: maxAttempts,
		ScheduleID: scheduleID, CreatedBy: p.User.Username, ActorType: actorTypeFor(ctx, p)})
	if err != nil {
		return store.Job{}, err
	}
	details := map[string]any{"type": typ, "target": json.RawMessage(j.Target)}
	if scheduleID != "" {
		details["schedule"] = scheduleID
	}
	h.audit(ctx, auditEntry{Action: "job.create", ResourceType: "job", ResourceID: j.ID, ResourceName: typ, EnvironmentID: e.ID,
		Outcome: outcomeSuccess, Details: details})
	return j, nil
}

func (h *handlers) CreateJob(ctx context.Context, req api.CreateJobRequestObject) (api.CreateJobResponseObject, error) {
	j, err := h.enqueueJob(ctx, req.Body.Type, req.Body.EnvironmentId, rawTarget(req.Body.Target), deref(req.Body.MaxAttempts), "")
	if err != nil {
		return nil, err
	}
	return api.CreateJob202JSONResponse(toAPIJob(j)), nil
}

func (h *handlers) loadJob(ctx context.Context, perm, id string) (store.Job, error) {
	if _, err := require(ctx, ""); err != nil {
		return store.Job{}, err
	}
	j, err := h.opts.Store.GetJob(ctx, id)
	if err != nil {
		if isStoreNotFound(err) {
			return j, errStatus(http.StatusNotFound, "not_found", "Job nicht gefunden")
		}
		return j, err
	}
	if _, err := requireEnv(ctx, perm, j.EnvironmentID); err != nil {
		return j, err
	}
	return j, nil
}

func (h *handlers) GetJob(ctx context.Context, req api.GetJobRequestObject) (api.GetJobResponseObject, error) {
	j, err := h.loadJob(ctx, auth.PermJobRead, req.JobId)
	if err != nil {
		return nil, err
	}
	runs, err := h.opts.Store.ListJobRuns(ctx, j.ID)
	if err != nil {
		return nil, err
	}
	out := api.JobDetail{Job: toAPIJob(j), Runs: make([]api.JobRun, 0, len(runs))}
	for _, r := range runs {
		ar := api.JobRun{Attempt: r.Attempt, Status: api.JobStatus(r.Status), StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
			Log: r.Log, Error: nonEmpty(r.Error)}
		if r.Status == store.JobRunning && r.Attempt == j.Attempts {
			if live, ok := h.runner.LiveLog(j.ID); ok {
				ar.Log = live
			}
		}
		out.Runs = append(out.Runs, ar)
	}
	return api.GetJob200JSONResponse(out), nil
}

func (h *handlers) CancelJob(ctx context.Context, req api.CancelJobRequestObject) (api.CancelJobResponseObject, error) {
	j, err := h.loadJob(ctx, auth.PermJobManage, req.JobId)
	if err != nil {
		return nil, err
	}
	j, err = h.runner.Cancel(ctx, j.ID)
	if errors.Is(err, jobs.ErrNotCancelable) {
		return nil, errStatus(http.StatusConflict, "not_cancelable", "Der Job ist bereits beendet")
	}
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "job.cancel", ResourceType: "job", ResourceID: j.ID, ResourceName: j.Type,
		EnvironmentID: j.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"status": j.Status}})
	return api.CancelJob200JSONResponse(toAPIJob(j)), nil
}

// ---- schedules ----

// lang picks "de" or "en" from the lang parameter or Accept-Language.
func lang[T ~string](ctx context.Context, param *T) string {
	if param != nil && *param != "" {
		return string(*param)
	}
	if ri := reqFrom(ctx); ri.r != nil {
		for _, part := range strings.Split(ri.r.Header.Get("Accept-Language"), ",") {
			tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
			switch {
			case strings.HasPrefix(tag, "de"):
				return "de"
			case strings.HasPrefix(tag, "en"):
				return "en"
			}
		}
	}
	return "de"
}

func (h *handlers) toAPISchedule(ctx context.Context, s store.Schedule, language string) api.Schedule {
	out := api.Schedule{Id: s.ID, Name: s.Name, JobType: s.JobType, EnvironmentId: s.EnvironmentID, Cron: s.Cron, Timezone: s.Timezone,
		JitterSeconds: s.JitterSeconds, Enabled: s.Enabled, Description: schedule.Describe(s.Cron, language), LastRunAt: s.LastRunAt,
		NextRunAt: s.NextRunAt, LastJobId: nonEmpty(s.LastJobID), CreatedAt: s.CreatedAt, CreatedBy: s.CreatedBy, UpdatedAt: s.UpdatedAt,
		UpdatedBy: nonEmpty(s.UpdatedBy), Target: map[string]any{}}
	_ = json.Unmarshal([]byte(s.Target), &out.Target)
	if !s.Enabled {
		out.NextRunAt = nil
	}
	if s.LastJobID != "" {
		if j, err := h.opts.Store.GetJob(ctx, s.LastJobID); err == nil {
			out.LastJobStatus = ptr(api.JobStatus(j.Status))
		}
	}
	return out
}

var errScheduleNotFound = errStatus(http.StatusNotFound, "not_found", "Zeitplan nicht gefunden")

func (h *handlers) loadSchedule(ctx context.Context, perm, id string) (store.Schedule, error) {
	if _, err := require(ctx, ""); err != nil {
		return store.Schedule{}, err
	}
	s, err := h.opts.Store.GetSchedule(ctx, id)
	if err != nil {
		if isStoreNotFound(err) {
			return s, errScheduleNotFound
		}
		return s, err
	}
	if _, err := requireEnv(ctx, perm, s.EnvironmentID); err != nil {
		return s, err
	}
	return s, nil
}

// checkScheduleTiming validates cron, time zone and jitter and computes the
// next run.
func checkScheduleTiming(s *store.Schedule, now time.Time) error {
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	if _, err := schedule.Parse(s.Cron, s.Timezone); err != nil {
		return errStatus(http.StatusBadRequest, "invalid_cron", "Ungültiger Zeitplan: "+err.Error())
	}
	if s.JitterSeconds < 0 || s.JitterSeconds > 86400 {
		return badRequest("jitterSeconds: 0 bis 86400")
	}
	s.NextRunAt = nil
	if s.Enabled {
		next, err := jobs.NextRun(*s, now)
		if err != nil {
			return badRequest(err.Error())
		}
		s.NextRunAt = next
	}
	return nil
}

func validScheduleName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || len(n) > 100 {
		return "", badRequest("Name: 1 bis 100 Zeichen")
	}
	return n, nil
}

func (h *handlers) ListSchedules(ctx context.Context, req api.ListSchedulesRequestObject) (api.ListSchedulesResponseObject, error) {
	envs, err := h.envFilter(ctx, auth.PermJobRead, req.Params.EnvironmentId)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListSchedules(ctx)
	if err != nil {
		return nil, err
	}
	language := lang(ctx, req.Params.Lang)
	out := api.ListSchedules200JSONResponse{}
	for _, s := range list {
		if envs != nil && !slices.Contains(envs, s.EnvironmentID) {
			continue
		}
		out = append(out, h.toAPISchedule(ctx, s, language))
	}
	return out, nil
}

func (h *handlers) CreateSchedule(ctx context.Context, req api.CreateScheduleRequestObject) (api.CreateScheduleResponseObject, error) {
	b := req.Body
	k, ok := h.kinds[b.JobType]
	if !ok {
		return nil, badRequest("Unbekannter Job-Typ: " + b.JobType)
	}
	target := rawTarget(b.Target)
	p, err := h.checkJobPerms(ctx, k, b.EnvironmentId, target)
	if err != nil {
		return nil, err
	}
	if _, err := h.opts.Store.GetEnvironment(ctx, b.EnvironmentId); err != nil {
		return nil, envNotFound(err)
	}
	name, err := validScheduleName(b.Name)
	if err != nil {
		return nil, err
	}
	norm, _, err := k.prepare(ctx, b.EnvironmentId, target)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	s := store.Schedule{ID: uuid.NewString(), Name: name, JobType: b.JobType, EnvironmentID: b.EnvironmentId, Target: string(norm),
		Cron: strings.TrimSpace(b.Cron), Timezone: deref(b.Timezone), JitterSeconds: deref(b.JitterSeconds), Enabled: b.Enabled == nil || *b.Enabled,
		CreatedBy: p.User.Username, CreatedAt: now, UpdatedBy: p.User.Username, UpdatedAt: now}
	if err := checkScheduleTiming(&s, now); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateSchedule(ctx, s); err != nil {
		return nil, err
	}
	h.scheduler.Wake()
	h.audit(ctx, auditEntry{Action: "schedule.create", ResourceType: "schedule", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"type": s.JobType, "cron": s.Cron,
			"timezone": s.Timezone, "target": json.RawMessage(s.Target), "enabled": s.Enabled}})
	return api.CreateSchedule201JSONResponse(h.toAPISchedule(ctx, s, lang(ctx, req.Params.Lang))), nil
}

func (h *handlers) GetSchedule(ctx context.Context, req api.GetScheduleRequestObject) (api.GetScheduleResponseObject, error) {
	s, err := h.loadSchedule(ctx, auth.PermJobRead, req.ScheduleId)
	if err != nil {
		return nil, err
	}
	return api.GetSchedule200JSONResponse(h.toAPISchedule(ctx, s, lang(ctx, req.Params.Lang))), nil
}

func (h *handlers) UpdateSchedule(ctx context.Context, req api.UpdateScheduleRequestObject) (api.UpdateScheduleResponseObject, error) {
	s, err := h.loadSchedule(ctx, auth.PermJobManage, req.ScheduleId)
	if err != nil {
		return nil, err
	}
	k, ok := h.kinds[s.JobType]
	if !ok {
		return nil, errStatus(http.StatusConflict, "conflict", "Der Job-Typ dieses Zeitplans ist nicht mehr verfügbar")
	}
	b := req.Body
	target := json.RawMessage(s.Target)
	if b.Target != nil {
		target = rawTarget(b.Target)
	}
	p, err := h.checkJobPerms(ctx, k, s.EnvironmentID, target)
	if err != nil {
		return nil, err
	}
	if b.Target != nil {
		norm, _, err := k.prepare(ctx, s.EnvironmentID, target)
		if err != nil {
			return nil, err
		}
		s.Target = string(norm)
	}
	if b.Name != nil {
		if s.Name, err = validScheduleName(*b.Name); err != nil {
			return nil, err
		}
	}
	if b.Cron != nil {
		s.Cron = strings.TrimSpace(*b.Cron)
	}
	if b.Timezone != nil {
		s.Timezone = *b.Timezone
	}
	if b.JitterSeconds != nil {
		s.JitterSeconds = *b.JitterSeconds
	}
	if b.Enabled != nil {
		s.Enabled = *b.Enabled
	}
	now := time.Now().UTC()
	if err := checkScheduleTiming(&s, now); err != nil {
		return nil, err
	}
	s.UpdatedBy, s.UpdatedAt = p.User.Username, now
	if err := h.opts.Store.UpdateSchedule(ctx, s); err != nil {
		if isStoreNotFound(err) {
			return nil, errScheduleNotFound
		}
		return nil, err
	}
	h.scheduler.Wake()
	h.audit(ctx, auditEntry{Action: "schedule.update", ResourceType: "schedule", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"cron": s.Cron, "timezone": s.Timezone,
			"target": json.RawMessage(s.Target), "enabled": s.Enabled, "jitterSeconds": s.JitterSeconds}})
	return api.UpdateSchedule200JSONResponse(h.toAPISchedule(ctx, s, lang(ctx, req.Params.Lang))), nil
}

func (h *handlers) DeleteSchedule(ctx context.Context, req api.DeleteScheduleRequestObject) (api.DeleteScheduleResponseObject, error) {
	s, err := h.loadSchedule(ctx, auth.PermJobManage, req.ScheduleId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteSchedule(ctx, s.ID); err != nil {
		if isStoreNotFound(err) {
			return nil, errScheduleNotFound
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "schedule.delete", ResourceType: "schedule", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"type": s.JobType}})
	return api.DeleteSchedule204Response{}, nil
}

func (h *handlers) RunSchedule(ctx context.Context, req api.RunScheduleRequestObject) (api.RunScheduleResponseObject, error) {
	s, err := h.loadSchedule(ctx, auth.PermJobManage, req.ScheduleId)
	if err != nil {
		return nil, err
	}
	j, err := h.enqueueJob(ctx, s.JobType, s.EnvironmentID, json.RawMessage(s.Target), 0, s.ID)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.MarkScheduleRun(ctx, s.ID, j.CreatedAt, j.ID, s.NextRunAt); err != nil {
		h.log.WarnContext(ctx, "mark schedule run", "schedule", s.ID, "error", err)
	}
	return api.RunSchedule202JSONResponse(toAPIJob(j)), nil
}

func (h *handlers) PreviewCron(ctx context.Context, req api.PreviewCronRequestObject) (api.PreviewCronResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	out := api.CronPreview{Next: []time.Time{}}
	sc, err := schedule.Parse(req.Params.Cron, deref(req.Params.Timezone))
	if err != nil {
		out.Error = ptr(err.Error())
		return api.PreviewCron200JSONResponse(out), nil
	}
	n := deref(req.Params.Count)
	if n <= 0 || n > 20 {
		n = 5
	}
	out.Valid = true
	out.Description = ptr(schedule.Describe(sc.Expr(), lang(ctx, req.Params.Lang)))
	for _, t := range sc.NextN(time.Now(), n) {
		out.Next = append(out.Next, t.UTC())
	}
	return api.PreviewCron200JSONResponse(out), nil
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
