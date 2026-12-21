package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/monitoring"
	"github.com/callmetechie/con10er/internal/notify"
	"github.com/callmetechie/con10er/internal/store"
)

// Alert rules (M32): evaluated after every sample with the state machine
// of internal/monitoring; deliveries use the notification channels of the
// rule's tenant. Quiet hours and escalation beyond the first step are Pro
// functions (licence value monitoring_alerts): without the licence they
// are kept but not applied.

const eventMonitoringAlert = "monitoring.alert"

// metricInfo describes a metric of alert rules.
type metricInfo struct {
	subject string // host, container, check
	op      string // default operator
	unit    string
	label   string
}

var alertMetrics = map[string]metricInfo{
	"host_cpu":           {"host", monitoring.OpGreater, "%", "CPU"},
	"host_memory":        {"host", monitoring.OpGreater, "%", "RAM"},
	"host_disk":          {"host", monitoring.OpGreater, "%", "Disk"},
	"host_disk_days":     {"host", monitoring.OpLess, " Tage", "Disk voll in"},
	"host_network":       {"host", monitoring.OpGreater, " Mbit/s", "Netz"},
	"container_cpu":      {"container", monitoring.OpGreater, "%", "CPU"},
	"container_memory":   {"container", monitoring.OpGreater, "%", "RAM"},
	"container_restarts": {"container", monitoring.OpGreater, " Neustarts", "Neustarts in 1 h"},
	"uptime_down":        {"check", monitoring.OpGreater, "", "nicht erreichbar"},
	"uptime_slow":        {"check", monitoring.OpGreater, " ms", "Antwortzeit"},
	"tls_expiry":         {"check", monitoring.OpLess, " Tage", "TLS-Ablauf"},
}

func subjectHost(envID string) string            { return "host:" + envID }
func subjectContainer(envID, name string) string { return "ctr:" + envID + "/" + name }
func subjectCheck(id string) string              { return "check:" + id }

// ruleWatches reports whether a rule on host or container metrics covers a
// host (ctr "") or a container.
func ruleWatches(r store.AlertRule, envID, ctr, stack string) bool {
	info, ok := alertMetrics[r.Metric]
	if !ok || (ctr == "" && info.subject != "host") || (ctr != "" && info.subject != "container") {
		return false
	}
	if len(r.Environments) > 0 && !slices.Contains(r.Environments, envID) {
		return false
	}
	return ctr == "" || len(r.Stacks) == 0 || slices.Contains(r.Stacks, stack)
}

func formatValue(v float64, unit string) string {
	s := strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
	s = strings.ReplaceAll(s, ".", ",")
	if unit == "%" {
		return s + " %"
	}
	return s + unit
}

// ---- evaluation ----

// alertSubject is one thing a rule watches, with its current value.
type alertSubject struct {
	key, name, tenant string
	value             float64
	ok                bool
}

// alertData is what one evaluation reads once for every rule.
type alertData struct {
	envs     []store.Environment
	series   map[int64]store.MetricSeries
	latest   map[int64]store.MetricAgg
	restarts map[int64]int64
	diskDays map[int64]float64
	checks   []store.UptimeCheck
	hostOf   map[string]int64 // env → host series
	envByID  map[string]store.Environment
}

func (h *handlers) loadAlertData(ctx context.Context, now time.Time) (alertData, error) {
	d := alertData{series: map[int64]store.MetricSeries{}, latest: map[int64]store.MetricAgg{}, restarts: map[int64]int64{},
		diskDays: map[int64]float64{}, hostOf: map[string]int64{}, envByID: map[string]store.Environment{}}
	var err error
	if d.envs, err = h.opts.Store.ListEnvironments(ctx); err != nil {
		return d, err
	}
	var ids, ctrIDs, hostIDs []int64
	for _, e := range d.envs {
		d.envByID[e.ID] = e
		list, err := h.opts.Store.ListMetricSeries(ctx, e.ID)
		if err != nil {
			return d, err
		}
		for _, s := range list {
			d.series[s.ID] = s
			ids = append(ids, s.ID)
			if s.Container == "" {
				d.hostOf[e.ID] = s.ID
				hostIDs = append(hostIDs, s.ID)
			} else {
				ctrIDs = append(ctrIDs, s.ID)
			}
		}
	}
	// The newest minute of each series, if it is at most three minutes old.
	aggs, err := h.opts.Store.QueryMetrics(ctx, ids, monitoring.Res1m, now.Add(-3*time.Minute).Unix(), now.Unix()+1, monitoring.Res1m)
	if err != nil {
		return d, err
	}
	for _, a := range aggs {
		d.latest[a.SeriesID] = a
	}
	hour, err := h.opts.Store.QueryMetrics(ctx, ctrIDs, monitoring.Res1m, now.Add(-time.Hour).Unix(), now.Unix()+1, monitoring.Res1h)
	if err != nil {
		return d, err
	}
	for _, a := range hour {
		d.restarts[a.SeriesID] += a.Restarts
	}
	day, err := h.opts.Store.QueryMetrics(ctx, hostIDs, monitoring.Res1m, now.Add(-24*time.Hour).Unix(), now.Unix()+1, monitoring.Res15m)
	if err != nil {
		return d, err
	}
	ts, used, total := map[int64][]time.Time{}, map[int64][]float64{}, map[int64]float64{}
	for _, a := range day {
		if a.DiskTotal <= 0 {
			continue
		}
		ts[a.SeriesID] = append(ts[a.SeriesID], time.Unix(a.TS, 0))
		used[a.SeriesID] = append(used[a.SeriesID], a.Disk)
		total[a.SeriesID] = a.DiskTotal
	}
	for id := range ts {
		if t := ts[id]; t[len(t)-1].Sub(t[0]) < monitoring.MinTrendSpan {
			continue // too little history: no value
		}
		days := monitoring.DaysUntilFull(ts[id], used[id], total[id])
		if days < 0 {
			days = 9999 // does not grow
		}
		d.diskDays[id] = days
	}
	d.checks, err = h.opts.Store.ListUptimeChecks(ctx)
	return d, err
}

// subjects returns what a rule watches with the current values.
func (d alertData) subjects(r store.AlertRule, now time.Time) []alertSubject {
	info := alertMetrics[r.Metric]
	var out []alertSubject
	switch info.subject {
	case "host":
		for _, e := range d.envs {
			if e.TenantID != r.TenantID || (len(r.Environments) > 0 && !slices.Contains(r.Environments, e.ID)) {
				continue
			}
			s := alertSubject{key: subjectHost(e.ID), name: e.Name, tenant: e.TenantID}
			id, has := d.hostOf[e.ID]
			a, fresh := d.latest[id]
			if has && fresh {
				s.ok = true
				switch r.Metric {
				case "host_cpu":
					s.value = a.CPU
				case "host_memory":
					s.value, s.ok = pct(a.Mem, a.MemLimit)
				case "host_disk":
					s.value, s.ok = pct(a.Disk, a.DiskTotal)
				case "host_disk_days":
					s.value, s.ok = d.diskDays[id] // missing with too little history
				case "host_network":
					s.value = (a.Rx + a.Tx) * 8 / 1e6
				}
			}
			out = append(out, s)
		}
	case "container":
		for id, sr := range d.series {
			e := d.envByID[sr.EnvironmentID]
			if sr.Container == "" || e.TenantID != r.TenantID || !ruleWatches(r, e.ID, sr.Container, sr.Stack) {
				continue
			}
			a, fresh := d.latest[id]
			if !fresh {
				continue // not running: no subject
			}
			s := alertSubject{key: subjectContainer(e.ID, sr.Container), name: sr.Container + " (" + e.Name + ")", tenant: e.TenantID, ok: true}
			switch r.Metric {
			case "container_cpu":
				s.value = a.CPU
			case "container_memory":
				s.value, s.ok = pct(a.Mem, a.MemLimit)
			case "container_restarts":
				s.value = float64(d.restarts[id])
			}
			out = append(out, s)
		}
		slices.SortFunc(out, func(a, b alertSubject) int { return strings.Compare(a.key, b.key) })
	case "check":
		for _, c := range d.checks {
			if c.TenantID != r.TenantID || !c.Enabled || (len(r.Checks) > 0 && !slices.Contains(r.Checks, c.ID)) {
				continue
			}
			s := alertSubject{key: subjectCheck(c.ID), name: c.Name, tenant: c.TenantID}
			switch r.Metric {
			case "uptime_down":
				s.ok = c.Status != statusUnknown
				if c.Status == statusDown {
					s.value = 1
				}
			case "uptime_slow":
				s.ok = c.LastLatencyMs != nil && c.Status != statusDown && c.Status != statusUnknown
				if s.ok {
					s.value = float64(*c.LastLatencyMs)
				}
			case "tls_expiry":
				if c.TLSExpiresAt == nil {
					continue
				}
				s.ok, s.value = true, c.TLSExpiresAt.Sub(now).Hours()/24
			}
			out = append(out, s)
		}
	}
	return out
}

func pct(v, total float64) (float64, bool) {
	if total <= 0 {
		return 0, false
	}
	return 100 * v / total, true
}

// monRule turns a stored rule into the rule of the state machine. Without
// the licence only the first step counts and quiet hours are ignored.
func (h *handlers) monRule(r store.AlertRule) monitoring.Rule {
	mr := monitoring.Rule{Operator: r.Operator, Threshold: r.Threshold, Duration: time.Duration(r.DurationSeconds) * time.Second,
		Uptime: alertMetrics[r.Metric].subject == "check"}
	for _, s := range r.Steps {
		mr.Steps = append(mr.Steps, monitoring.Step{AfterMinutes: s.AfterMinutes, ChannelID: s.ChannelID})
	}
	pro := h.tenantFeature(store.WithTenant(context.Background(), r.TenantID), licMonitoringAlerts)
	if !pro && len(mr.Steps) > 1 {
		mr.Steps = mr.Steps[:1]
	}
	if r.Quiet != "" && pro {
		var q monitoring.Quiet
		if json.Unmarshal([]byte(r.Quiet), &q) == nil {
			mr.Quiet = &q
		}
	}
	return mr
}

func fromStoreState(s store.AlertState) monitoring.State {
	out := monitoring.State{Phase: s.Phase, Level: s.Level, Notified: s.Notified, Acknowledged: s.Acknowledged, Value: s.Value}
	if s.PendingSince != nil {
		out.PendingSince = *s.PendingSince
	}
	if s.FiringSince != nil {
		out.FiringSince = *s.FiringSince
	}
	return out
}

func toStoreState(ruleID, subject string, s monitoring.State, incident string, now time.Time) store.AlertState {
	out := store.AlertState{RuleID: ruleID, Subject: subject, Phase: s.Phase, Level: s.Level, Notified: s.Notified,
		Acknowledged: s.Acknowledged, Value: s.Value, IncidentID: incident, UpdatedAt: now}
	if !s.PendingSince.IsZero() {
		out.PendingSince = ptr(s.PendingSince)
	}
	if !s.FiringSince.IsZero() {
		out.FiringSince = ptr(s.FiringSince)
	}
	return out
}

// evaluateAlerts runs every enabled rule once.
func (h *handlers) evaluateAlerts(ctx context.Context, now time.Time) {
	ctx = store.Unscoped(ctx)
	rules, err := h.opts.Store.ListAlertRules(ctx)
	if err != nil || len(rules) == 0 {
		return
	}
	data, err := h.loadAlertData(ctx, now)
	if err != nil {
		h.log.WarnContext(ctx, "monitoring: alert data", "error", err)
		return
	}
	states, err := h.opts.Store.ListAlertStates(ctx, "")
	if err != nil {
		return
	}
	byRule := map[string]map[string]store.AlertState{}
	for _, s := range states {
		if byRule[s.RuleID] == nil {
			byRule[s.RuleID] = map[string]store.AlertState{}
		}
		byRule[s.RuleID][s.Subject] = s
	}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		h.evaluateRule(ctx, r, data, byRule[r.ID], now)
	}
}

func (h *handlers) evaluateRule(ctx context.Context, r store.AlertRule, data alertData, prev map[string]store.AlertState, now time.Time) {
	mr := h.monRule(r)
	info := alertMetrics[r.Metric]
	tctx := store.WithTenant(ctx, r.TenantID)
	quiet := mr.QuietAt(now.In(h.monitoringLocation()))
	h.quietDigest(tctx, r, mr, quiet, now)
	for _, s := range data.subjects(r, now) {
		old, had := prev[s.key]
		st := fromStoreState(old)
		next, acts := monitoring.Evaluate(mr, st, s.value, s.ok, now.In(h.monitoringLocation()))
		next.FiringSince, next.PendingSince = next.FiringSince.UTC(), next.PendingSince.UTC()
		incident := old.IncidentID
		valueText := info.label + " " + formatValue(s.value, info.unit)
		if r.Metric == "uptime_down" {
			valueText = "nicht erreichbar"
		}
		if next.Phase == monitoring.PhaseFiring && st.Phase != monitoring.PhaseFiring {
			incident = uuid.NewString()
			cond := opText(r.Operator) + " " + formatValue(r.Threshold, info.unit)
			if r.Metric == "uptime_down" {
				cond = "an allen Prüfpunkten"
			}
			_ = h.opts.Store.CreateIncident(tctx, store.Incident{ID: incident, TenantID: r.TenantID, RuleID: r.ID, Subject: s.key,
				Kind: "alert", Title: r.Name + ": " + s.name, Detail: valueText + " (" + cond + ")", StartedAt: next.FiringSince})
		}
		if next.Phase != monitoring.PhaseFiring && st.Phase == monitoring.PhaseFiring && incident != "" {
			_ = h.opts.Store.EndIncident(ctx, incident, now)
			incident = ""
		}
		for _, a := range acts {
			h.sendAlert(tctx, r, s, a, valueText, now)
		}
		if had || next.Phase != monitoring.PhaseOK {
			if !had || next != st || incident != old.IncidentID {
				_ = h.opts.Store.PutAlertState(ctx, toStoreState(r.ID, s.key, next, incident, now))
			}
		}
	}
}

func opText(op string) string {
	if op == monitoring.OpLess {
		return "unter"
	}
	return "über"
}

func (h *handlers) monitoringLocation() *time.Location {
	if h.opts.MonitoringLocation != nil {
		return h.opts.MonitoringLocation
	}
	return time.Local
}

// sendAlert delivers an action of the state machine to the channels of
// its steps.
func (h *handlers) sendAlert(ctx context.Context, r store.AlertRule, s alertSubject, a monitoring.Action, valueText string, now time.Time) {
	msg := notify.Message{Event: eventMonitoringAlert, Time: now, Link: h.monitoringLink()}
	switch a.Kind {
	case monitoring.ActionResolve:
		msg.Severity, msg.Title = sevInfo, "Behoben: "+r.Name+" – "+s.name
		msg.Body = fmt.Sprintf("Der Alarm „%s“ für %s ist vorbei (%s).", r.Name, s.name, valueText)
	case monitoring.ActionEscalate:
		msg.Severity, msg.Title = sevCritical, "Alarm (Eskalation): "+r.Name+" – "+s.name
		msg.Body = fmt.Sprintf("%s für %s, noch nicht bestätigt.", valueText, s.name)
	default:
		msg.Severity, msg.Title = sevError, "Alarm: "+r.Name+" – "+s.name
		msg.Body = fmt.Sprintf("%s für %s.", valueText, s.name)
	}
	h.deliverSteps(ctx, r, a.Steps, msg)
}

func (h *handlers) monitoringLink() string {
	if h.opts.PublicURL == "" {
		return ""
	}
	return strings.TrimRight(h.opts.PublicURL, "/") + "/monitoring/alerts"
}

// deliverSteps sends a message to the channels of the given steps of a
// rule (each channel once) and returns the failures.
func (h *handlers) deliverSteps(ctx context.Context, r store.AlertRule, steps []int, msg notify.Message) (sent int, failed []string) {
	done := map[string]bool{}
	for _, i := range steps {
		if i < 0 || i >= len(r.Steps) || done[r.Steps[i].ChannelID] {
			continue
		}
		done[r.Steps[i].ChannelID] = true
		c, err := h.opts.Store.GetNotificationChannel(ctx, r.Steps[i].ChannelID)
		if err != nil || !c.Enabled {
			failed = append(failed, r.Steps[i].ChannelID+": Kanal fehlt oder ist aus")
			continue
		}
		if h.notifier != nil {
			h.notifier.sem <- struct{}{}
		}
		err = h.deliver(ctx, c, msg)
		if h.notifier != nil {
			<-h.notifier.sem
		}
		if err != nil {
			failed = append(failed, c.Name+": "+truncate(err.Error(), 200))
			continue
		}
		sent++
	}
	return sent, failed
}

// quietDigest sends one summary when the quiet hours of a rule end, for
// alerts that started and ended within them (they were never sent).
func (h *handlers) quietDigest(ctx context.Context, r store.AlertRule, mr monitoring.Rule, quiet bool, now time.Time) {
	h.mon.mu.Lock()
	was, known := h.mon.quiet[r.ID]
	h.mon.quiet[r.ID] = quiet
	since := h.mon.quietSince[r.ID]
	if quiet && !was {
		h.mon.quietSince[r.ID] = now
	}
	h.mon.mu.Unlock()
	if !known || quiet || !was || since.IsZero() || len(mr.Steps) == 0 {
		return
	}
	incs, err := h.opts.Store.ListIncidents(ctx, store.IncidentFilter{RuleID: r.ID, Since: since, Limit: 100})
	if err != nil {
		return
	}
	var names []string
	for _, i := range incs {
		if i.EndedAt != nil && !i.StartedAt.Before(since) {
			names = append(names, i.Title+" ("+humanDuration(i.EndedAt.Sub(i.StartedAt))+")")
		}
	}
	if len(names) == 0 {
		return
	}
	slices.Reverse(names)
	msg := notify.Message{Event: eventMonitoringAlert, Severity: sevWarning, Time: now, Link: h.monitoringLink(),
		Title: fmt.Sprintf("Ruhezeit vorbei: %d Alarme von „%s“", len(names), r.Name),
		Body:  "Während der Ruhezeit ausgelöst und von selbst beendet: " + strings.Join(names, "; ")}
	h.deliverSteps(ctx, r, []int{0}, msg)
}

// ---- API ----

func ruleNotFound(err error) error {
	if isStoreNotFound(err) {
		return errStatus(http.StatusNotFound, "not_found", "Alarmregel nicht gefunden")
	}
	return err
}

func quietToAPI(raw string) *api.AlertQuiet {
	if raw == "" {
		return nil
	}
	var q monitoring.Quiet
	if json.Unmarshal([]byte(raw), &q) != nil {
		return nil
	}
	out := api.AlertQuiet{Weekdays: &q.Weekdays, From: nonEmpty(q.From), To: nonEmpty(q.To), Weekend: &q.Weekend,
		UptimeAlways: &q.UptimeAlways}
	return &out
}

func (h *handlers) toAPIRule(r store.AlertRule, states []store.AlertState, triggered int, channels map[string]store.NotificationChannel) api.AlertRule {
	out := api.AlertRule{Id: r.ID, Name: r.Name, Metric: api.AlertMetric(r.Metric), Operator: api.AlertRuleOperator(r.Operator),
		Threshold: float32(r.Threshold), DurationSeconds: r.DurationSeconds, Environments: nonNil(r.Environments), Stacks: nonNil(r.Stacks),
		Checks: nonNil(r.Checks), Quiet: quietToAPI(r.Quiet), Steps: []api.AlertStep{}, Enabled: r.Enabled,
		Status: api.AlertRuleStatusOk, Triggered30d: triggered, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	for _, s := range r.Steps {
		st := api.AlertStep{AfterMinutes: s.AfterMinutes, ChannelId: s.ChannelID}
		if c, ok := channels[s.ChannelID]; ok {
			st.ChannelName, st.ChannelKind = nonEmpty(c.Name), nonEmpty(c.Kind)
		}
		out.Steps = append(out.Steps, st)
	}
	pending := false
	for _, s := range states {
		switch s.Phase {
		case monitoring.PhaseFiring:
			out.Firing++
			if s.FiringSince != nil && (out.FiringSince == nil || s.FiringSince.Before(*out.FiringSince)) {
				out.FiringSince = s.FiringSince
			}
		case monitoring.PhasePending:
			pending = true
		}
	}
	switch {
	case !r.Enabled:
		out.Status = api.AlertRuleStatusDisabled
	case out.Firing > 0:
		out.Status = api.AlertRuleStatusFiring
	case pending:
		out.Status = api.AlertRuleStatusPending
	}
	return out
}

func (h *handlers) channelMap(ctx context.Context) (map[string]store.NotificationChannel, error) {
	list, err := h.opts.Store.ListNotificationChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]store.NotificationChannel{}
	for _, c := range list {
		out[c.ID] = c
	}
	return out, nil
}

func (h *handlers) apiRule(ctx context.Context, r store.AlertRule) (api.AlertRule, error) {
	states, err := h.opts.Store.ListAlertStates(ctx, r.ID)
	if err != nil {
		return api.AlertRule{}, err
	}
	channels, err := h.channelMap(ctx)
	if err != nil {
		return api.AlertRule{}, err
	}
	return h.toAPIRule(r, states, h.triggered30d(ctx, r.ID), channels), nil
}

func (h *handlers) triggered30d(ctx context.Context, ruleID string) int {
	since := time.Now().Add(-30 * 24 * time.Hour)
	incs, err := h.opts.Store.ListIncidents(ctx, store.IncidentFilter{RuleID: ruleID, Since: since, Limit: 500})
	if err != nil {
		return 0
	}
	n := 0
	for _, i := range incs {
		if !i.StartedAt.Before(since) {
			n++
		}
	}
	return n
}

func (h *handlers) ListAlertRules(ctx context.Context, _ api.ListAlertRulesRequestObject) (api.ListAlertRulesResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringRead); err != nil {
		return nil, err
	}
	rules, err := h.opts.Store.ListAlertRules(ctx)
	if err != nil {
		return nil, err
	}
	out := api.ListAlertRules200JSONResponse{}
	for _, r := range rules {
		a, err := h.apiRule(ctx, r)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// alertInput is the union of create and patch bodies.
type alertInput struct {
	name                 *string
	metric               *api.AlertMetric
	operator             *string
	threshold            *float32
	duration             *int
	envs, stacks, checks *[]string
	quiet                *api.AlertQuiet
	clearQuiet           bool
	steps                *[]api.AlertStep
	enabled              *bool
}

// applyRule applies and validates input on r.
func (h *handlers) applyRule(ctx context.Context, r *store.AlertRule, in alertInput) error {
	if in.name != nil {
		r.Name = strings.TrimSpace(*in.name)
	}
	if r.Name == "" || utf8.RuneCountInString(r.Name) > 100 {
		return badRequest("Name fehlt oder ist zu lang")
	}
	metricChanged := false
	if in.metric != nil {
		metricChanged = r.Metric != string(*in.metric)
		r.Metric = string(*in.metric)
	}
	info, ok := alertMetrics[r.Metric]
	if !ok {
		return badRequest("Unbekannte Metrik")
	}
	switch {
	case in.operator != nil:
		r.Operator = *in.operator
	case r.Operator == "" || metricChanged:
		r.Operator = info.op
	}
	if r.Operator != monitoring.OpGreater && r.Operator != monitoring.OpLess {
		return badRequest("Bedingung: gt oder lt")
	}
	if in.threshold != nil {
		r.Threshold = float64(*in.threshold)
	}
	if r.Metric == "uptime_down" {
		r.Operator, r.Threshold = monitoring.OpGreater, 0.5
	}
	if in.duration != nil {
		r.DurationSeconds = *in.duration
	}
	if r.DurationSeconds < 0 || r.DurationSeconds > 86400 {
		return badRequest("Dauer: 0 bis 86400 Sekunden")
	}
	if in.envs != nil {
		r.Environments = slices.Compact(slices.Sorted(slices.Values(*in.envs)))
	}
	for _, id := range r.Environments {
		if _, err := h.opts.Store.GetEnvironment(ctx, id); err != nil {
			return badRequest("Host nicht gefunden: " + id)
		}
	}
	if in.stacks != nil {
		r.Stacks = slices.Compact(slices.Sorted(slices.Values(*in.stacks)))
	}
	if in.checks != nil {
		r.Checks = slices.Compact(slices.Sorted(slices.Values(*in.checks)))
	}
	for _, id := range r.Checks {
		if _, err := h.opts.Store.GetUptimeCheck(ctx, id); err != nil {
			return badRequest("Uptime-Check nicht gefunden: " + id)
		}
	}
	switch {
	case in.clearQuiet:
		r.Quiet = ""
	case in.quiet != nil:
		q := monitoring.Quiet{From: deref(in.quiet.From), To: deref(in.quiet.To), Weekend: deref(in.quiet.Weekend),
			UptimeAlways: deref(in.quiet.UptimeAlways)}
		if in.quiet.Weekdays != nil {
			q.Weekdays = *in.quiet.Weekdays
		}
		if err := q.Validate(); err != nil {
			return badRequest("Ruhezeiten: " + err.Error())
		}
		b, _ := json.Marshal(q)
		r.Quiet = string(b)
	}
	if in.steps != nil {
		r.Steps = nil
		for i, s := range *in.steps {
			if i == 0 {
				s.AfterMinutes = 0
			} else if s.AfterMinutes <= r.Steps[i-1].AfterMinutes {
				return badRequest("Eskalation: jede Stufe braucht mehr Minuten als die vorige")
			}
			if _, err := h.opts.Store.GetNotificationChannel(ctx, s.ChannelId); err != nil {
				return badRequest("Benachrichtigungskanal nicht gefunden")
			}
			r.Steps = append(r.Steps, store.AlertStep{AfterMinutes: s.AfterMinutes, ChannelID: s.ChannelId})
		}
	}
	if in.enabled != nil {
		r.Enabled = *in.enabled
	}
	// Pro: quiet hours and more than one step.
	if r.Quiet != "" || len(r.Steps) > 1 {
		if err := h.requireTenantFeature(ctx, licMonitoringAlerts); err != nil {
			return err
		}
	}
	return nil
}

func (h *handlers) CreateAlertRule(ctx context.Context, req api.CreateAlertRuleRequestObject) (api.CreateAlertRuleResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringManage); err != nil {
		return nil, err
	}
	b := req.Body
	if b == nil {
		return nil, badRequest("Angaben fehlen")
	}
	now := time.Now().UTC()
	r := store.AlertRule{ID: uuid.NewString(), DurationSeconds: 300, Enabled: true, CreatedBy: actorName(ctx), CreatedAt: now,
		UpdatedBy: actorName(ctx), UpdatedAt: now}
	if b.DurationSeconds != nil {
		r.DurationSeconds = *b.DurationSeconds
	}
	th := b.Threshold
	var op *string
	if b.Operator != nil {
		op = ptr(string(*b.Operator))
	}
	in := alertInput{name: &b.Name, metric: &b.Metric, operator: op, threshold: &th, envs: b.Environments, stacks: b.Stacks,
		checks: b.Checks, quiet: b.Quiet, steps: b.Steps, enabled: b.Enabled}
	if err := h.applyRule(ctx, &r, in); err != nil {
		h.auditLicenseDenied(ctx, err, "alert_rule.create", r.Name)
		return nil, err
	}
	if err := h.opts.Store.CreateAlertRule(ctx, r); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "alert_rule.create", ResourceType: "alert_rule", ResourceID: r.ID, ResourceName: r.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"metric": r.Metric, "threshold": r.Threshold, "steps": len(r.Steps)}})
	out, err := h.apiRule(ctx, r)
	return api.CreateAlertRule201JSONResponse(out), err
}

func (h *handlers) auditLicenseDenied(ctx context.Context, err error, action, name string) {
	if he := (*httpError)(nil); errors.As(err, &he) && he.Code == "license_required" {
		h.audit(ctx, auditEntry{Action: action, ResourceType: "alert_rule", ResourceName: name, Outcome: outcomeDenied,
			Details: map[string]any{"reason": "license_required", "feature": licMonitoringAlerts}})
	}
}

func (h *handlers) UpdateAlertRule(ctx context.Context, req api.UpdateAlertRuleRequestObject) (api.UpdateAlertRuleResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringManage); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetAlertRule(ctx, req.RuleId)
	if err != nil {
		return nil, ruleNotFound(err)
	}
	b := req.Body
	if b == nil {
		return nil, badRequest("Angaben fehlen")
	}
	var op *string
	if b.Operator != nil {
		op = ptr(string(*b.Operator))
	}
	in := alertInput{name: b.Name, metric: b.Metric, operator: op, threshold: b.Threshold, duration: b.DurationSeconds, envs: b.Environments,
		stacks: b.Stacks, checks: b.Checks, quiet: b.Quiet, clearQuiet: deref(b.ClearQuiet), steps: b.Steps, enabled: b.Enabled}
	if err := h.applyRule(ctx, &r, in); err != nil {
		h.auditLicenseDenied(ctx, err, "alert_rule.update", r.Name)
		return nil, err
	}
	r.UpdatedBy, r.UpdatedAt = actorName(ctx), time.Now().UTC()
	if err := h.opts.Store.UpdateAlertRule(ctx, r); err != nil {
		return nil, ruleNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "alert_rule.update", ResourceType: "alert_rule", ResourceID: r.ID, ResourceName: r.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"metric": r.Metric, "threshold": r.Threshold, "enabled": r.Enabled}})
	out, err := h.apiRule(ctx, r)
	return api.UpdateAlertRule200JSONResponse(out), err
}

func (h *handlers) DeleteAlertRule(ctx context.Context, req api.DeleteAlertRuleRequestObject) (api.DeleteAlertRuleResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringManage); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetAlertRule(ctx, req.RuleId)
	if err != nil {
		return nil, ruleNotFound(err)
	}
	// Open incidents of the rule end with it.
	if incs, err := h.opts.Store.ListIncidents(ctx, store.IncidentFilter{RuleID: r.ID, OpenOnly: true}); err == nil {
		for _, i := range incs {
			_ = h.opts.Store.EndIncident(ctx, i.ID, time.Now().UTC())
		}
	}
	if err := h.opts.Store.DeleteAlertRule(ctx, r.ID); err != nil {
		return nil, ruleNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "alert_rule.delete", ResourceType: "alert_rule", ResourceID: r.ID, ResourceName: r.Name,
		Outcome: outcomeSuccess})
	return api.DeleteAlertRule204Response{}, nil
}

func (h *handlers) TestAlertRule(ctx context.Context, req api.TestAlertRuleRequestObject) (api.TestAlertRuleResponseObject, error) {
	if _, err := require(ctx, auth.PermMonitoringManage); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetAlertRule(ctx, req.RuleId)
	if err != nil {
		return nil, ruleNotFound(err)
	}
	if len(r.Steps) == 0 {
		return nil, badRequest("Die Regel hat keinen Benachrichtigungskanal")
	}
	steps := make([]int, len(r.Steps))
	for i := range steps {
		steps[i] = i
	}
	msg := notify.Message{Event: eventTest, Severity: sevWarning, Time: time.Now().UTC(), Link: h.monitoringLink(),
		Title: "Testalarm: " + r.Name, Body: "Testalarm der Regel „" + r.Name + "“ aus CON10ER. Kein Handlungsbedarf."}
	sent, failed := h.deliverSteps(ctx, r, steps, msg)
	h.audit(ctx, auditEntry{Action: "alert_rule.test", ResourceType: "alert_rule", ResourceID: r.ID, ResourceName: r.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"sent": sent, "failed": len(failed)}})
	if failed == nil {
		failed = []string{}
	}
	return api.TestAlertRule200JSONResponse{Sent: sent, Failed: failed}, nil
}
