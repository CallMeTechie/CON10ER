package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/monitoring"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// Uptime checks (M32): HTTP, TCP and TLS expiry, run by the server and
// optionally by the agent of a second host. Statuses: ok, slow, partial
// (one probe fails), down (every probe fails), expiring (certificate).

const (
	statusUnknown  = "unknown"
	statusOK       = "ok"
	statusSlow     = "slow"
	statusPartial  = "partial"
	statusDown     = "down"
	statusExpiring = "expiring"
	probeServer    = "server"
)

// probeRecord is the last result of one probe (uptime_checks.probes).
type probeRecord struct {
	Name      string    `json:"name"`
	OK        bool      `json:"ok"`
	LatencyMs int64     `json:"latencyMs"`
	Error     string    `json:"error,omitempty"`
	At        time.Time `json:"at"`
	// Unavailable: the probe could not run (agent offline); it does not count.
	Unavailable bool `json:"unavailable,omitempty"`
}

func errInternalTarget() error {
	return errStatus(http.StatusBadRequest, "internal_target", "Das Ziel ist eine "+monitoring.ErrInternalTarget.Error())
}

func checkNotFound(err error) error {
	if isStoreNotFound(err) {
		return errStatus(http.StatusNotFound, "not_found", "Uptime-Check nicht gefunden")
	}
	return err
}

// runDueChecks starts the checks whose interval has passed.
func (h *handlers) runDueChecks(ctx context.Context, now time.Time) {
	ctx = store.Unscoped(ctx)
	checks, err := h.opts.Store.ListUptimeChecks(ctx)
	if err != nil {
		return
	}
	sem := make(chan struct{}, 8)
	for _, c := range checks {
		if !c.Enabled || (c.LastCheckedAt != nil && now.Sub(*c.LastCheckedAt) < time.Duration(c.IntervalSeconds)*time.Second-time.Second) {
			continue
		}
		if h.moves().address(c.Target) {
			continue // CON10ER stopped the stack for a moment
		}
		h.mon.mu.Lock()
		busy := h.mon.running[c.ID]
		h.mon.running[c.ID] = true
		h.mon.mu.Unlock()
		if busy {
			continue
		}
		h.loops.Add(1)
		go func() {
			defer h.loops.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			h.runCheck(ctx, c, time.Now().UTC())
		}()
	}
}

// runCheck runs a check from every probe, stores the result, opens or
// ends incidents and returns the check afterwards.
func (h *handlers) runCheck(ctx context.Context, c store.UptimeCheck, now time.Time) store.UptimeCheck {
	defer func() {
		h.mon.mu.Lock()
		delete(h.mon.running, c.ID)
		h.mon.mu.Unlock()
	}()
	req := monitoring.ProbeRequest{Kind: c.Kind, Target: c.Target, ExpectStatus: c.ExpectStatus, ExpectBody: c.ExpectBody,
		TimeoutMs: c.TimeoutSeconds * 1000, AllowInternal: c.AllowInternal}
	probes := map[string]probeRecord{}
	main := h.mon.prober.Probe(ctx, req)
	probes[probeServer] = probeRecord{Name: "CON10ER", OK: main.OK, LatencyMs: main.LatencyMs, Error: main.Error, At: now}
	if c.SecondEnvironmentID != "" {
		name := c.SecondEnvironmentID
		if e, err := h.opts.Store.GetEnvironment(ctx, c.SecondEnvironmentID); err == nil {
			name = e.Name
		}
		rec := probeRecord{Name: name, At: now}
		if h.opts.Hub == nil {
			rec.Unavailable, rec.Error = true, "Agent nicht verbunden"
		} else if r, err := h.opts.Hub.Probe(ctx, c.SecondEnvironmentID, req); err != nil {
			rec.Unavailable, rec.Error = true, "Prüfpunkt nicht verfügbar: "+err.Error()
		} else {
			rec.OK, rec.LatencyMs, rec.Error = r.OK, r.LatencyMs, r.Error
		}
		probes[c.SecondEnvironmentID] = rec
	}
	status, detail := uptimeStatus(c, main, probes, now)
	prev := c.Status
	if status != prev || c.StatusSince == nil {
		c.StatusSince = &now
	}
	c.Status, c.LastCheckedAt, c.LastLatencyMs, c.LastError = status, &now, &main.LatencyMs, truncate(main.Error, 500)
	if main.TLSExpires != nil {
		c.TLSExpiresAt = main.TLSExpires
	}
	b, _ := json.Marshal(probes)
	c.Probes = string(b)
	if err := h.opts.Store.SetUptimeStatus(ctx, c); err != nil {
		h.log.WarnContext(ctx, "monitoring: store check", "check", c.Name, "error", err)
		return c
	}
	up := status != statusDown
	_ = h.opts.Store.RecordUptimeResult(ctx, c.ID, store.UptimeResult{At: now, OK: up, LatencyMs: main.LatencyMs},
		status == statusSlow)
	if status != prev {
		h.checkIncident(ctx, c, status, detail, now)
	}
	return c
}

// uptimeStatus combines the probes into the status of a check.
func uptimeStatus(c store.UptimeCheck, main monitoring.ProbeResult, probes map[string]probeRecord, now time.Time) (string, string) {
	failed, counted := 0, 0
	var failedNames []string
	for _, k := range sortedKeys(probes) {
		p := probes[k]
		if p.Unavailable {
			continue
		}
		counted++
		if !p.OK {
			failed++
			failedNames = append(failedNames, p.Name)
		}
	}
	switch {
	case counted > 0 && failed == counted:
		if counted > 1 {
			return statusDown, "beide Prüfpunkte"
		}
		return statusDown, main.Error
	case failed > 0:
		return statusPartial, "nicht erreichbar von " + strings.Join(failedNames, ", ")
	}
	if c.Kind == monitoring.KindTLS && main.TLSExpires != nil {
		if days := main.TLSExpires.Sub(now).Hours() / 24; days < float64(c.TLSWarnDays) {
			return statusExpiring, fmt.Sprintf("läuft ab in %d Tagen", int(days))
		}
	}
	if c.Kind != monitoring.KindTLS && c.SlowMs > 0 && main.LatencyMs > int64(c.SlowMs) {
		return statusSlow, fmt.Sprintf("Antwortzeit über %s", formatMs(c.SlowMs))
	}
	return statusOK, ""
}

func formatMs(ms int) string {
	if ms >= 1000 {
		s := fmt.Sprintf("%.1f", float64(ms)/1000)
		s = strings.TrimSuffix(s, ".0")
		return strings.ReplaceAll(s, ".", ",") + " s"
	}
	return fmt.Sprintf("%d ms", ms)
}

func incidentTitle(name, status string) string {
	switch status {
	case statusDown:
		return name + " nicht erreichbar"
	case statusPartial:
		return name + " teilweise nicht erreichbar"
	case statusSlow:
		return name + " langsam"
	case statusExpiring:
		return "Zertifikat " + name + " läuft bald ab"
	}
	return name
}

// checkIncident ends the incident of the previous status and opens one
// for a new problem.
func (h *handlers) checkIncident(ctx context.Context, c store.UptimeCheck, status, detail string, now time.Time) {
	open, err := h.opts.Store.ListIncidents(store.WithTenant(ctx, c.TenantID), store.IncidentFilter{OpenOnly: true, CheckIDs: []string{c.ID}})
	if err != nil {
		return
	}
	for _, i := range open {
		_ = h.opts.Store.EndIncident(ctx, i.ID, now)
	}
	if status == statusOK || status == statusUnknown {
		return
	}
	_ = h.opts.Store.CreateIncident(ctx, store.Incident{ID: uuid.NewString(), TenantID: c.TenantID, CheckID: c.ID,
		Subject: subjectCheck(c.ID), Kind: status, Title: incidentTitle(c.Name, status), Detail: detail, StartedAt: now})
}

// ---- API ----

// checkView collects what the list of checks shows.
type checkView struct {
	days      map[string][]store.UptimeDay
	incidents map[string]store.Incident
	envNames  map[string]string
}

func (h *handlers) loadCheckView(ctx context.Context, checks []store.UptimeCheck, now time.Time) (checkView, error) {
	v := checkView{days: map[string][]store.UptimeDay{}, incidents: map[string]store.Incident{}, envNames: map[string]string{}}
	ids := make([]string, 0, len(checks))
	for _, c := range checks {
		ids = append(ids, c.ID)
	}
	days, err := h.opts.Store.UptimeDays(ctx, ids, now.Add(-30*24*time.Hour))
	if err != nil {
		return v, err
	}
	for _, d := range days {
		v.days[d.CheckID] = append(v.days[d.CheckID], d)
	}
	if len(ids) > 0 {
		incs, err := h.opts.Store.ListIncidents(ctx, store.IncidentFilter{CheckIDs: ids, Limit: 500})
		if err != nil {
			return v, err
		}
		for _, i := range incs {
			if _, ok := v.incidents[i.CheckID]; !ok {
				v.incidents[i.CheckID] = i
			}
		}
	}
	envs, err := h.opts.Store.ListEnvironments(store.Unscoped(ctx))
	if err != nil {
		return v, err
	}
	for _, e := range envs {
		v.envNames[e.ID] = e.Name
	}
	return v, nil
}

func toAPIIncident(i store.Incident) api.MonitoringIncident {
	return api.MonitoringIncident{Id: i.ID, CheckId: nonEmpty(i.CheckID), RuleId: nonEmpty(i.RuleID), Subject: nonEmpty(i.Subject),
		Kind: api.MonitoringIncidentKind(i.Kind), Title: i.Title, Detail: i.Detail, StartedAt: i.StartedAt, EndedAt: i.EndedAt,
		AcknowledgedBy: nonEmpty(i.AcknowledgedBy), AcknowledgedAt: i.AcknowledgedAt}
}

func (h *handlers) toAPIUptimeCheck(ctx context.Context, c store.UptimeCheck, v checkView, now time.Time) api.UptimeCheck {
	out := api.UptimeCheck{Id: c.ID, Name: c.Name, Kind: api.UptimeCheckKind(c.Kind), Target: c.Target, ExpectStatus: c.ExpectStatus,
		ExpectBody: c.ExpectBody, IntervalSeconds: c.IntervalSeconds, TimeoutSeconds: c.TimeoutSeconds, SlowMs: c.SlowMs,
		TlsWarnDays: c.TLSWarnDays, SecondEnvironmentId: c.SecondEnvironmentID, AllowInternal: c.AllowInternal, Enabled: c.Enabled,
		Status: api.UptimeCheckStatus(c.Status), StatusSince: c.StatusSince, LastCheckedAt: c.LastCheckedAt,
		LastLatencyMs: c.LastLatencyMs, LastError: nonEmpty(c.LastError), TlsExpiresAt: c.TLSExpiresAt,
		Latency24h: []int{}, Probes: []api.UptimeProbe{}}
	if c.SecondEnvironmentID != "" {
		out.SecondEnvironmentName = nonEmpty(v.envNames[c.SecondEnvironmentID])
	}
	if c.TLSExpiresAt != nil {
		out.TlsDaysLeft = ptr(int(c.TLSExpiresAt.Sub(now).Hours() / 24))
	}
	var total, up int64
	for _, d := range v.days[c.ID] {
		total, up = total+d.Total, up+d.Up
	}
	if total > 0 {
		out.Availability30d = ptr(float32(float64(up) * 100 / float64(total)))
	}
	if res, err := h.opts.Store.UptimeResults(ctx, c.ID, now.Add(-24*time.Hour)); err == nil {
		out.Latency24h = latencyBuckets(res, now, 48)
	}
	var probes map[string]probeRecord
	_ = json.Unmarshal([]byte(c.Probes), &probes)
	for _, k := range append([]string{probeServer}, slices.DeleteFunc(sortedKeys(probes), func(s string) bool { return s == probeServer })...) {
		p, ok := probes[k]
		if !ok {
			continue
		}
		at := p.At
		out.Probes = append(out.Probes, api.UptimeProbe{Probe: k, Name: p.Name, Ok: p.OK && !p.Unavailable, LatencyMs: &p.LatencyMs,
			Error: nonEmpty(p.Error), At: &at})
	}
	if i, ok := v.incidents[c.ID]; ok {
		out.LastIncident = ptr(toAPIIncident(i))
	}
	return out
}

// latencyBuckets averages the response times of successful runs into n
// steps over the last 24 hours (0 for steps without such a run).
func latencyBuckets(res []store.UptimeResult, now time.Time, n int) []int {
	out := make([]int, n)
	cnt := make([]int, n)
	start := now.Add(-24 * time.Hour)
	width := 24 * time.Hour / time.Duration(n)
	for _, r := range res {
		if !r.OK {
			continue
		}
		i := int(r.At.Sub(start) / width)
		if i < 0 || i >= n {
			continue
		}
		out[i] += int(r.LatencyMs)
		cnt[i]++
	}
	for i := range out {
		if cnt[i] > 0 {
			out[i] /= cnt[i]
		}
	}
	return out
}

func (h *handlers) ListUptimeChecks(ctx context.Context, _ api.ListUptimeChecksRequestObject) (api.ListUptimeChecksResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringRead); err != nil {
		return nil, err
	}
	checks, err := h.opts.Store.ListUptimeChecks(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	v, err := h.loadCheckView(ctx, checks, now)
	if err != nil {
		return nil, err
	}
	out := api.ListUptimeChecks200JSONResponse{}
	for _, c := range checks {
		out = append(out, h.toAPIUptimeCheck(ctx, c, v, now))
	}
	return out, nil
}

func (h *handlers) apiCheck(ctx context.Context, c store.UptimeCheck) (api.UptimeCheck, error) {
	now := time.Now().UTC()
	v, err := h.loadCheckView(ctx, []store.UptimeCheck{c}, now)
	if err != nil {
		return api.UptimeCheck{}, err
	}
	return h.toAPIUptimeCheck(ctx, c, v, now), nil
}

func (h *handlers) GetUptimeCheck(ctx context.Context, req api.GetUptimeCheckRequestObject) (api.GetUptimeCheckResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringRead); err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetUptimeCheck(ctx, req.CheckId)
	if err != nil {
		return nil, checkNotFound(err)
	}
	out, err := h.apiCheck(ctx, c)
	return api.GetUptimeCheck200JSONResponse(out), err
}

// validateCheck checks and normalises a check. allowChange says whether the
// caller may set allowInternal (platform administrators).
func (h *handlers) validateCheck(ctx context.Context, c *store.UptimeCheck, platform bool) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || utf8.RuneCountInString(c.Name) > 100 {
		return badRequest("Name fehlt oder ist zu lang")
	}
	c.Target = strings.TrimSpace(c.Target)
	host, _, err := monitoring.ParseTarget(c.Kind, c.Target)
	if err != nil {
		return badRequest("Ziel: " + err.Error())
	}
	if c.AllowInternal && !platform {
		return errStatus(http.StatusForbidden, "forbidden", "Interne Ziele erlaubt nur ein Plattform-Administrator")
	}
	if !c.AllowInternal && monitoring.InternalLiteral(host) {
		return errInternalTarget()
	}
	if c.Kind != monitoring.KindHTTP {
		c.ExpectStatus, c.ExpectBody = "", ""
	}
	if !monitoring.ValidStatusExpectation(c.ExpectStatus) {
		return badRequest("Erwarteter Status: z. B. 200 oder 200-299,401")
	}
	switch {
	case c.IntervalSeconds == 0:
		c.IntervalSeconds = 60
	case c.IntervalSeconds < 30 || c.IntervalSeconds > 3600:
		return badRequest("Intervall: 30 bis 3600 Sekunden")
	}
	if c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = 10
	}
	if c.SlowMs == 0 {
		c.SlowMs = 1000
	}
	if c.TLSWarnDays == 0 {
		c.TLSWarnDays = 14
	}
	if c.SecondEnvironmentID != "" {
		e, err := h.opts.Store.GetEnvironment(ctx, c.SecondEnvironmentID)
		if err != nil {
			return badRequest("Zweiter Prüfpunkt: Host nicht gefunden")
		}
		if e.Kind != store.EnvironmentAgent {
			return badRequest("Zweiter Prüfpunkt: nur Hosts mit Agent können Checks ausführen")
		}
		if _, err := requireEnv(ctx, auth.PermEnvironmentRead, e.ID); err != nil {
			return err
		}
	}
	return nil
}

func (h *handlers) CreateUptimeCheck(ctx context.Context, req api.CreateUptimeCheckRequestObject) (api.CreateUptimeCheckResponseObject, error) {
	p, err := require(ctx, auth.PermMonitoringManage)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if b == nil {
		return nil, badRequest("Angaben fehlen")
	}
	now := time.Now().UTC()
	c := store.UptimeCheck{ID: uuid.NewString(), Name: b.Name, Kind: string(b.Kind), Target: b.Target, ExpectStatus: deref(b.ExpectStatus),
		ExpectBody: deref(b.ExpectBody), IntervalSeconds: deref(b.IntervalSeconds), TimeoutSeconds: deref(b.TimeoutSeconds),
		SlowMs: deref(b.SlowMs), TLSWarnDays: deref(b.TlsWarnDays), SecondEnvironmentID: deref(b.SecondEnvironmentId),
		AllowInternal: deref(b.AllowInternal), Enabled: b.Enabled == nil || *b.Enabled, Status: statusUnknown,
		CreatedBy: actorName(ctx), CreatedAt: now, UpdatedBy: actorName(ctx), UpdatedAt: now}
	if err := h.validateCheck(ctx, &c, p.Grants.PlatformAdmin()); err != nil {
		if he := (*httpError)(nil); errors.As(err, &he) && he.Code == "internal_target" {
			h.audit(ctx, auditEntry{Action: "uptime_check.create", ResourceType: "uptime_check", ResourceName: c.Name, Outcome: outcomeDenied,
				Details: map[string]any{"reason": "internal_target", "target": c.Target}})
		}
		return nil, err
	}
	if err := h.opts.Store.CreateUptimeCheck(ctx, c); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "uptime_check.create", ResourceType: "uptime_check", ResourceID: c.ID, ResourceName: c.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"kind": c.Kind, "target": c.Target, "allowInternal": c.AllowInternal}})
	c, _ = h.opts.Store.GetUptimeCheck(ctx, c.ID)
	out, err := h.apiCheck(ctx, c)
	return api.CreateUptimeCheck201JSONResponse(out), err
}

func (h *handlers) UpdateUptimeCheck(ctx context.Context, req api.UpdateUptimeCheckRequestObject) (api.UpdateUptimeCheckResponseObject, error) {
	p, err := require(ctx, auth.PermMonitoringManage)
	if err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetUptimeCheck(ctx, req.CheckId)
	if err != nil {
		return nil, checkNotFound(err)
	}
	b := req.Body
	if b == nil {
		return nil, badRequest("Angaben fehlen")
	}
	before := c
	if b.Name != nil {
		c.Name = *b.Name
	}
	if b.Kind != nil {
		c.Kind = string(*b.Kind)
	}
	if b.Target != nil {
		c.Target = *b.Target
	}
	if b.ExpectStatus != nil {
		c.ExpectStatus = *b.ExpectStatus
	}
	if b.ExpectBody != nil {
		c.ExpectBody = *b.ExpectBody
	}
	if b.IntervalSeconds != nil {
		c.IntervalSeconds = *b.IntervalSeconds
	}
	if b.TimeoutSeconds != nil {
		c.TimeoutSeconds = *b.TimeoutSeconds
	}
	if b.SlowMs != nil {
		c.SlowMs = *b.SlowMs
	}
	if b.TlsWarnDays != nil {
		c.TLSWarnDays = *b.TlsWarnDays
	}
	if b.SecondEnvironmentId != nil {
		c.SecondEnvironmentID = *b.SecondEnvironmentId
	}
	if b.Enabled != nil {
		c.Enabled = *b.Enabled
	}
	platform := p.Grants.PlatformAdmin()
	switch {
	case b.AllowInternal != nil && *b.AllowInternal != c.AllowInternal:
		c.AllowInternal = *b.AllowInternal
	case !platform && c.AllowInternal && (c.Target != before.Target || c.Kind != before.Kind):
		// The permission of a platform administrator was for the old target.
		c.AllowInternal = false
	}
	// Keeping an allowance someone else gave is fine; giving one is not.
	allowed := platform || (c.AllowInternal && before.AllowInternal)
	if err := h.validateCheck(ctx, &c, allowed); err != nil {
		return nil, err
	}
	c.UpdatedBy, c.UpdatedAt = actorName(ctx), time.Now().UTC()
	if err := h.opts.Store.UpdateUptimeCheck(ctx, c); err != nil {
		return nil, checkNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "uptime_check.update", ResourceType: "uptime_check", ResourceID: c.ID, ResourceName: c.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"target": c.Target, "allowInternal": c.AllowInternal, "enabled": c.Enabled}})
	out, err := h.apiCheck(ctx, c)
	return api.UpdateUptimeCheck200JSONResponse(out), err
}

func (h *handlers) DeleteUptimeCheck(ctx context.Context, req api.DeleteUptimeCheckRequestObject) (api.DeleteUptimeCheckResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringManage); err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetUptimeCheck(ctx, req.CheckId)
	if err != nil {
		return nil, checkNotFound(err)
	}
	if err := h.opts.Store.DeleteUptimeCheck(ctx, c.ID); err != nil {
		return nil, checkNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "uptime_check.delete", ResourceType: "uptime_check", ResourceID: c.ID, ResourceName: c.Name,
		Outcome: outcomeSuccess})
	return api.DeleteUptimeCheck204Response{}, nil
}

func (h *handlers) RunUptimeCheck(ctx context.Context, req api.RunUptimeCheckRequestObject) (api.RunUptimeCheckResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringRead); err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetUptimeCheck(ctx, req.CheckId)
	if err != nil {
		return nil, checkNotFound(err)
	}
	h.mon.mu.Lock()
	busy := h.mon.running[c.ID]
	h.mon.running[c.ID] = true
	h.mon.mu.Unlock()
	if busy {
		return nil, errStatus(http.StatusConflict, "check_running", "Der Check läuft gerade")
	}
	c = h.runCheck(store.Unscoped(ctx), c, time.Now().UTC())
	out, err := h.apiCheck(ctx, c)
	return api.RunUptimeCheck200JSONResponse(out), err
}

func (h *handlers) ListUptimeSuggestions(ctx context.Context, _ api.ListUptimeSuggestionsRequestObject) (api.ListUptimeSuggestionsResponseObject, error) {
	p, err := require(ctx, auth.PermMonitoringRead)
	if err != nil {
		return nil, err
	}
	checks, err := h.opts.Store.ListUptimeChecks(ctx)
	if err != nil {
		return nil, err
	}
	covered := map[string]bool{}
	for _, c := range checks {
		if host, _, err := monitoring.ParseTarget(c.Kind, c.Target); err == nil {
			covered[c.Kind+"\x00"+strings.ToLower(host)] = true
		}
	}
	rts, err := h.opts.Store.ListProxyRoutes(ctx, "")
	if err != nil {
		return nil, err
	}
	out := api.ListUptimeSuggestions200JSONResponse{}
	seen := map[string]bool{}
	add := func(s api.UptimeSuggestion) {
		key := string(s.Kind) + "\x00" + strings.ToLower(s.Hostname)
		if covered[key] || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, s)
	}
	for _, r := range rts {
		if !r.Enabled || r.Hostname == "" || !p.Grants.HasEnv(auth.PermProxyRead, r.EnvironmentID) {
			continue
		}
		name := r.Hostname
		if r.TargetProject != "" {
			name = r.TargetProject
			if r.TargetService != "" {
				name += " " + r.TargetService
			}
		}
		project := nonEmpty(r.TargetProject)
		env := nonEmpty(r.EnvironmentID)
		switch r.Kind {
		case routes.KindHTTP:
			scheme := "https://"
			if r.TLSMode == routes.TLSNone {
				scheme = "http://"
			}
			add(api.UptimeSuggestion{Name: name, Kind: api.UptimeSuggestionKindHttp, Target: scheme + r.Hostname + r.PathPrefix,
				Hostname: r.Hostname, StackName: project, EnvironmentId: env})
			if r.TLSMode != routes.TLSNone {
				add(api.UptimeSuggestion{Name: "Zertifikat " + r.Hostname, Kind: api.UptimeSuggestionKindTls, Target: r.Hostname + ":443",
					Hostname: r.Hostname, StackName: project, EnvironmentId: env})
			}
		case routes.KindTCP:
			add(api.UptimeSuggestion{Name: name, Kind: api.UptimeSuggestionKindTcp, Target: fmt.Sprintf("%s:%d", r.Hostname, r.EntryPort),
				Hostname: r.Hostname, StackName: project, EnvironmentId: env})
		}
	}
	return out, nil
}

func (h *handlers) ListMonitoringIncidents(ctx context.Context, req api.ListMonitoringIncidentsRequestObject) (api.ListMonitoringIncidentsResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringRead); err != nil {
		return nil, err
	}
	limit := 50
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	incs, err := h.opts.Store.ListIncidents(ctx, store.IncidentFilter{OpenOnly: deref(req.Params.Open), Limit: limit})
	if err != nil {
		return nil, err
	}
	out := api.ListMonitoringIncidents200JSONResponse{}
	for _, i := range incs {
		out = append(out, toAPIIncident(i))
	}
	return out, nil
}

func (h *handlers) AcknowledgeMonitoringIncident(ctx context.Context, req api.AcknowledgeMonitoringIncidentRequestObject) (api.AcknowledgeMonitoringIncidentResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringManage); err != nil {
		return nil, err
	}
	i, err := h.opts.Store.AcknowledgeIncident(ctx, req.IncidentId, actorName(ctx), time.Now().UTC())
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Vorfall nicht gefunden")
		}
		return nil, err
	}
	if err := h.opts.Store.AcknowledgeAlertStates(ctx, i.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "incident.acknowledge", ResourceType: "incident", ResourceID: i.ID, ResourceName: i.Title,
		Outcome: outcomeSuccess})
	return api.AcknowledgeMonitoringIncident200JSONResponse(toAPIIncident(i)), nil
}
