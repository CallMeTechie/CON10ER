package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/labels"
	"github.com/callmetechie/con10er/internal/store"
)

// Execution rules of the assistant (M13): maintenance windows, the daily
// action limit and the safety nets. They apply to every plan the assistant
// proposes, through MCP, the chat or the API.

const settingAssistantRules = "assistant.rules" // JSON assistantRules

// Limit behaviour.
const (
	onLimitPause = "pause_notify"
	onLimitFail  = "fail_notify"
)

// eventAssistantLimit is sent when the assistant hits its daily limit.
const eventAssistantLimit = "assistant.limit"

type assistantRules struct {
	Timezone                string `json:"timezone"`
	DailyLimit              int    `json:"dailyLimit"`
	OnLimit                 string `json:"onLimit"`
	BackupBeforeChange      bool   `json:"backupBeforeChange"`
	BackupRepositoryID      string `json:"backupRepositoryId,omitempty"`
	BackupRetentionDays     int    `json:"backupRetentionDays"`
	RollbackOnFailure       bool   `json:"rollbackOnFailure"`
	OnlyInWindows           bool   `json:"onlyInWindows"`
	ImmediateSecondApproval bool   `json:"immediateSecondApproval"`
	// SelfApproveChat lets a person approve plans their own built-in chat proposed
	// (they run with that person's permissions anyway). Plans over MCP or the API
	// still need someone other than the requesting account.
	SelfApproveChat bool `json:"selfApproveChat"`
}

func defaultAssistantRules() assistantRules {
	return assistantRules{Timezone: serverZoneName(), DailyLimit: 200, OnLimit: onLimitPause, BackupRetentionDays: 14,
		RollbackOnFailure: true, SelfApproveChat: true}
}

// serverZoneName names the time zone of the server (TZ, /etc/timezone or
// the target of /etc/localtime), UTC if unknown.
func serverZoneName() string {
	if tz := strings.TrimPrefix(os.Getenv("TZ"), ":"); tz != "" {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		if tz := strings.TrimSpace(string(b)); tz != "" {
			if _, err := time.LoadLocation(tz); err == nil {
				return tz
			}
		}
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			tz := target[i+len("zoneinfo/"):]
			if _, err := time.LoadLocation(tz); err == nil {
				return tz
			}
		}
	}
	return "UTC"
}

// usageLocation is the time zone of the daily counter: the server's.
func usageLocation() *time.Location {
	if loc, err := time.LoadLocation(serverZoneName()); err == nil {
		return loc
	}
	return time.Local
}

func (h *handlers) assistantRules(ctx context.Context) (assistantRules, error) {
	r := defaultAssistantRules()
	if h.opts.Store == nil {
		return r, nil
	}
	v, ok, err := h.opts.Store.LookupSetting(ctx, settingAssistantRules)
	if err != nil || !ok {
		return r, err
	}
	if err := json.Unmarshal([]byte(v), &r); err != nil {
		return defaultAssistantRules(), nil
	}
	def := defaultAssistantRules()
	if _, err := time.LoadLocation(r.Timezone); err != nil || r.Timezone == "" {
		r.Timezone = def.Timezone
	}
	if r.DailyLimit <= 0 {
		r.DailyLimit = def.DailyLimit
	}
	if r.OnLimit != onLimitPause && r.OnLimit != onLimitFail {
		r.OnLimit = def.OnLimit
	}
	if r.BackupRetentionDays <= 0 {
		r.BackupRetentionDays = def.BackupRetentionDays
	}
	if r.BackupRepositoryID == "" {
		r.BackupBeforeChange = false
	}
	return r, nil
}

func (r assistantRules) location() *time.Location {
	if loc, err := time.LoadLocation(r.Timezone); err == nil {
		return loc
	}
	return time.UTC
}

func (h *handlers) toAPIRules(ctx context.Context, r assistantRules) api.AssistantRules {
	out := api.AssistantRules{Timezone: r.Timezone, DailyLimit: r.DailyLimit, OnLimit: api.AssistantRulesOnLimit(r.OnLimit),
		BackupBeforeChange: r.BackupBeforeChange, BackupRepositoryId: nonEmpty(r.BackupRepositoryID),
		BackupRetentionDays: r.BackupRetentionDays, RollbackOnFailure: r.RollbackOnFailure, OnlyInWindows: r.OnlyInWindows,
		ImmediateSecondApproval: r.ImmediateSecondApproval, SelfApproveChat: r.SelfApproveChat}
	if r.BackupRepositoryID != "" {
		if repo, err := h.opts.Store.GetBackupRepository(ctx, r.BackupRepositoryID); err == nil {
			out.BackupRepositoryName = ptr(repo.Name)
		}
	}
	return out
}

func (h *handlers) GetAssistantRules(ctx context.Context, _ api.GetAssistantRulesRequestObject) (api.GetAssistantRulesResponseObject, error) {
	if _, err := require(ctx, auth.PermAssistantManage); err != nil {
		return nil, err
	}
	r, err := h.assistantRules(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetAssistantRules200JSONResponse(h.toAPIRules(ctx, r)), nil
}

func (h *handlers) UpdateAssistantRules(ctx context.Context, req api.UpdateAssistantRulesRequestObject) (api.UpdateAssistantRulesResponseObject, error) {
	p, err := require(ctx, auth.PermAssistantManage)
	if err != nil {
		return nil, err
	}
	h.assistant.mu.Lock()
	defer h.assistant.mu.Unlock()
	r, err := h.assistantRules(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	changed := []string{}
	if b.Timezone != nil {
		tz := strings.TrimSpace(*b.Timezone)
		if _, err := time.LoadLocation(tz); err != nil || tz == "" || strings.EqualFold(tz, "local") {
			return nil, badRequest("Unbekannte Zeitzone: " + tz)
		}
		r.Timezone = tz
		changed = append(changed, "timezone")
	}
	if b.DailyLimit != nil {
		if *b.DailyLimit < 1 || *b.DailyLimit > 100000 {
			return nil, badRequest("Tageslimit: 1 bis 100000 Aktionen")
		}
		r.DailyLimit = *b.DailyLimit
		changed = append(changed, "dailyLimit")
	}
	if b.OnLimit != nil {
		if *b.OnLimit != onLimitPause && *b.OnLimit != onLimitFail {
			return nil, badRequest("onLimit: pause_notify oder fail_notify")
		}
		r.OnLimit = string(*b.OnLimit)
		changed = append(changed, "onLimit")
	}
	if b.BackupRepositoryId != nil {
		id := strings.TrimSpace(*b.BackupRepositoryId)
		if id != "" {
			if !p.Grants.HasAnyEnv(auth.PermBackupRead) {
				return nil, errForbidden
			}
			if _, err := h.opts.Store.GetBackupRepository(ctx, id); err != nil {
				if isStoreNotFound(err) {
					return nil, badRequest("Backup-Ziel nicht gefunden")
				}
				return nil, err
			}
		}
		r.BackupRepositoryID = id
		changed = append(changed, "backupRepositoryId")
	}
	if b.BackupRetentionDays != nil {
		if *b.BackupRetentionDays < 1 || *b.BackupRetentionDays > 3650 {
			return nil, badRequest("Aufbewahrung: 1 bis 3650 Tage")
		}
		r.BackupRetentionDays = *b.BackupRetentionDays
		changed = append(changed, "backupRetentionDays")
	}
	if b.BackupBeforeChange != nil {
		r.BackupBeforeChange = *b.BackupBeforeChange
		changed = append(changed, "backupBeforeChange")
	}
	if r.BackupBeforeChange && r.BackupRepositoryID == "" {
		return nil, badRequest("Für „Backup vor Änderungen“ ein Backup-Ziel wählen")
	}
	for _, f := range []struct {
		v    *bool
		dst  *bool
		name string
	}{{b.RollbackOnFailure, &r.RollbackOnFailure, "rollbackOnFailure"}, {b.OnlyInWindows, &r.OnlyInWindows, "onlyInWindows"},
		{b.ImmediateSecondApproval, &r.ImmediateSecondApproval, "immediateSecondApproval"},
		{b.SelfApproveChat, &r.SelfApproveChat, "selfApproveChat"}} {
		if f.v != nil {
			*f.dst = *f.v
			changed = append(changed, f.name)
		}
	}
	data, _ := json.Marshal(r)
	if err := h.opts.Store.SetSetting(ctx, settingAssistantRules, string(data)); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "assistant.rules.update", ResourceType: "settings", ResourceID: "assistant.rules",
		ResourceName: "Ausführungsregeln", Outcome: outcomeSuccess, Details: map[string]any{"changed": changed, "rules": r}})
	return api.UpdateAssistantRules200JSONResponse(h.toAPIRules(ctx, r)), nil
}

// ---- daily limit ----

// usageToday returns the actions counted today and the day key.
func (h *handlers) usageToday(ctx context.Context) (int, string, error) {
	day := assistant.DayKey(time.Now(), usageLocation())
	n, err := h.opts.Store.AssistantUsage(ctx, day)
	return n, day, err
}

// chargeActions counts n executed actions of the assistant.
func (h *handlers) chargeActions(ctx context.Context, n int) {
	if n <= 0 {
		return
	}
	loc := usageLocation()
	now := time.Now()
	if _, err := h.opts.Store.AddAssistantUsage(ctx, assistant.DayKey(now, loc), n); err != nil {
		h.log.ErrorContext(ctx, "count assistant actions", "error", err)
	}
	_ = h.opts.Store.DeleteAssistantUsageBefore(ctx, assistant.DayKey(now.AddDate(0, 0, -30), loc))
}

func (h *handlers) GetAssistantUsage(ctx context.Context, _ api.GetAssistantUsageRequestObject) (api.GetAssistantUsageResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	r, err := h.assistantRules(ctx)
	if err != nil {
		return nil, err
	}
	used, day, err := h.usageToday(ctx)
	if err != nil {
		return nil, err
	}
	out := api.AssistantUsage{Used: used, Limit: r.DailyLimit, Day: day, ResetsAt: assistant.NextMidnight(time.Now(), usageLocation()),
		Timezone: r.Timezone, BackupBeforeChange: r.BackupBeforeChange, BackupRetentionDays: ptr(r.BackupRetentionDays),
		RollbackOnFailure: r.RollbackOnFailure, OnlyInWindows: r.OnlyInWindows, ImmediateSecondApproval: r.ImmediateSecondApproval}
	if r.BackupBeforeChange {
		if repo, err := h.opts.Store.GetBackupRepository(ctx, r.BackupRepositoryID); err == nil {
			out.BackupRepositoryName = ptr(repo.Name)
		}
	}
	return api.GetAssistantUsage200JSONResponse(out), nil
}

// errDailyLimit refuses a new plan of the assistant.
func errDailyLimit(used, limit, need int) error {
	if used >= limit {
		return errStatus(http.StatusTooManyRequests, "daily_limit", fmt.Sprintf(
			"Tageslimit erreicht: %d von %d Aktionen heute verbraucht. Neue Änderungen sind ab 00:00 wieder möglich.", used, limit))
	}
	return errStatus(http.StatusTooManyRequests, "daily_limit", fmt.Sprintf(
		"Der Plan braucht %d Aktionen, heute sind nur noch %d von %d frei. Teile ihn auf oder warte bis 00:00.", need, limit-used, limit))
}

// ---- maintenance windows ----

var hhmmRe = regexp.MustCompile(`^([01]?\d|2[0-3]):([0-5]\d)$`)

func parseHHMM(s string) (int, error) {
	m := hhmmRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, fmt.Errorf("ungültige Uhrzeit %q (HH:MM)", s)
	}
	hh, _ := strconv.Atoi(m[1])
	mm, _ := strconv.Atoi(m[2])
	return hh*60 + mm, nil
}

func fmtHHMM(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

var weekdayNames = []api.MaintenanceWindowRequestWeekdays{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

var labelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-/]{0,62}=[A-Za-z0-9_.\-/:]{0,63}$`)

func windowOf(w store.MaintenanceWindow) assistant.Window {
	return assistant.Window{StartMinute: w.StartMinute, EndMinute: w.EndMinute, Weekdays: w.Weekdays, WeekOfMonth: w.WeekOfMonth}
}

// environmentLabels are the labels a maintenance window can select an
// environment by. Every environment carries name=<name> and kind=<kind>;
// host labels (M14) are added here once environments have them.
// environmentLabels are the labels a maintenance window can match: the built-in
// name= and kind= plus the host labels (M14).
func environmentLabels(e store.Environment) []string {
	return append([]string{"name=" + e.Name, "kind=" + e.Kind}, e.Labels...)
}

func windowMatches(w store.MaintenanceWindow, hostLabels []string) bool {
	// Same semantics as scan policies and registry credentials: key=value exact, plain word = tag or key.
	if sel, err := labels.ParseSelector(w.Labels); err == nil {
		return sel.Matches(hostLabels)
	}
	for _, l := range w.Labels {
		if !slices.Contains(hostLabels, l) {
			return false
		}
	}
	return true
}

// windowCovers reports whether w applies to all of envIDs.
func windowCovers(w store.MaintenanceWindow, envIDs []string, envs map[string]store.Environment) bool {
	for _, id := range envIDs {
		e, ok := envs[id]
		if !ok || !windowMatches(w, environmentLabels(e)) {
			return false
		}
	}
	return true
}

func (h *handlers) environmentMap(ctx context.Context) (map[string]store.Environment, []store.Environment, error) {
	list, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, nil, err
	}
	hl, err := h.opts.Store.AllHostLabels(ctx)
	if err != nil {
		return nil, nil, err
	}
	m := make(map[string]store.Environment, len(list))
	for i := range list {
		list[i].Labels = hl[list[i].ID].Labels
		m[list[i].ID] = list[i]
	}
	return m, list, nil
}

func (h *handlers) toAPIWindow(w store.MaintenanceWindow, now time.Time, loc *time.Location, envs []store.Environment) api.MaintenanceWindow {
	out := api.MaintenanceWindow{Id: w.ID, Name: w.Name, Start: fmtHHMM(w.StartMinute), End: fmtHHMM(w.EndMinute),
		WeekOfMonth: w.WeekOfMonth, Labels: w.Labels, Enabled: w.Enabled, CreatedBy: w.CreatedBy, UpdatedAt: w.UpdatedAt,
		Weekdays: []api.MaintenanceWindowWeekdays{}, Environments: []api.WindowEnvironment{}}
	for i, d := range weekdayNames {
		if w.Weekdays&(1<<i) != 0 {
			out.Weekdays = append(out.Weekdays, api.MaintenanceWindowWeekdays(d))
		}
	}
	aw := windowOf(w)
	if _, ok := aw.Current(now, loc); ok {
		out.Active = true
	}
	if o, ok := aw.Next(now, loc); ok {
		out.NextStart, out.NextEnd = &o.Start, &o.End
	}
	for _, e := range envs {
		if windowMatches(w, environmentLabels(e)) {
			out.Environments = append(out.Environments, api.WindowEnvironment{Id: e.ID, Name: e.Name})
		}
	}
	return out
}

func (h *handlers) ListMaintenanceWindows(ctx context.Context, _ api.ListMaintenanceWindowsRequestObject) (api.ListMaintenanceWindowsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	r, err := h.assistantRules(ctx)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListMaintenanceWindows(ctx)
	if err != nil {
		return nil, err
	}
	_, envs, err := h.environmentMap(ctx)
	if err != nil {
		return nil, err
	}
	// Only environments the caller may see are named.
	visible := envs[:0:0]
	for _, e := range envs {
		if p.Grants.HasEnv(auth.PermEnvironmentRead, e.ID) || p.Grants.Has(auth.PermAssistantManage) {
			visible = append(visible, e)
		}
	}
	now := time.Now()
	out := make(api.ListMaintenanceWindows200JSONResponse, 0, len(list))
	for _, w := range list {
		out = append(out, h.toAPIWindow(w, now, r.location(), visible))
	}
	// Soonest first, as in the time choice of a plan.
	slices.SortStableFunc(out, func(a, b api.MaintenanceWindow) int {
		switch {
		case a.NextStart == nil || b.NextStart == nil:
			return 0
		case a.Active != b.Active:
			if a.Active {
				return -1
			}
			return 1
		}
		return a.NextStart.Compare(*b.NextStart)
	})
	return out, nil
}

func (h *handlers) applyWindowRequest(w *store.MaintenanceWindow, b api.MaintenanceWindowRequest) error {
	name := strings.TrimSpace(b.Name)
	if name == "" || len([]rune(name)) > 60 {
		return badRequest("Name: 1 bis 60 Zeichen")
	}
	start, err := parseHHMM(b.Start)
	if err != nil {
		return badRequest("Beginn: " + err.Error())
	}
	end, err := parseHHMM(b.End)
	if err != nil {
		return badRequest("Ende: " + err.Error())
	}
	days := 0
	for _, d := range b.Weekdays {
		i := slices.Index(weekdayNames, d)
		if i < 0 {
			return badRequest("Unbekannter Wochentag: " + string(d))
		}
		days |= 1 << i
	}
	labels := []string{}
	for _, l := range deref(b.Labels) {
		l = strings.TrimSpace(l)
		if l == "" || slices.Contains(labels, l) {
			continue
		}
		if !labelRe.MatchString(l) {
			return badRequest(fmt.Sprintf("Label %q: Form schlüssel=wert", l))
		}
		labels = append(labels, l)
	}
	if len(labels) > 10 {
		return badRequest("Höchstens 10 Labels")
	}
	aw := assistant.Window{StartMinute: start, EndMinute: end, Weekdays: days, WeekOfMonth: deref(b.WeekOfMonth)}
	if err := aw.Validate(); err != nil {
		if days == 0 {
			return badRequest("Mindestens einen Tag wählen")
		}
		return badRequest(err.Error())
	}
	w.Name, w.StartMinute, w.EndMinute, w.Weekdays, w.WeekOfMonth, w.Labels = name, start, end, days, aw.WeekOfMonth, labels
	if b.Enabled != nil {
		w.Enabled = *b.Enabled
	}
	return nil
}

func windowAudit(w store.MaintenanceWindow) map[string]any {
	return map[string]any{"start": fmtHHMM(w.StartMinute), "end": fmtHHMM(w.EndMinute), "weekdays": w.Weekdays,
		"weekOfMonth": w.WeekOfMonth, "labels": w.Labels, "enabled": w.Enabled}
}

var errWindowName = errStatus(http.StatusConflict, "name_taken", "Ein Wartungsfenster mit diesem Namen gibt es schon")

func (h *handlers) windowResponse(ctx context.Context, w store.MaintenanceWindow) (api.MaintenanceWindow, error) {
	r, err := h.assistantRules(ctx)
	if err != nil {
		return api.MaintenanceWindow{}, err
	}
	_, envs, err := h.environmentMap(ctx)
	if err != nil {
		return api.MaintenanceWindow{}, err
	}
	return h.toAPIWindow(w, time.Now(), r.location(), envs), nil
}

func (h *handlers) CreateMaintenanceWindow(ctx context.Context, req api.CreateMaintenanceWindowRequestObject) (api.CreateMaintenanceWindowResponseObject, error) {
	p, err := require(ctx, auth.PermAssistantManage)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	w := store.MaintenanceWindow{ID: uuid.NewString(), Enabled: true, CreatedBy: p.User.Username, CreatedAt: now, UpdatedAt: now}
	if err := h.applyWindowRequest(&w, *req.Body); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateMaintenanceWindow(ctx, w); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errWindowName
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "assistant.window.create", ResourceType: "maintenance_window", ResourceID: w.ID, ResourceName: w.Name,
		Outcome: outcomeSuccess, Details: windowAudit(w)})
	out, err := h.windowResponse(ctx, w)
	if err != nil {
		return nil, err
	}
	return api.CreateMaintenanceWindow201JSONResponse(out), nil
}

func (h *handlers) loadWindow(ctx context.Context, id string) (store.MaintenanceWindow, error) {
	w, err := h.opts.Store.GetMaintenanceWindow(ctx, id)
	if isStoreNotFound(err) {
		return w, errStatus(http.StatusNotFound, "not_found", "Wartungsfenster nicht gefunden")
	}
	return w, err
}

func (h *handlers) UpdateMaintenanceWindow(ctx context.Context, req api.UpdateMaintenanceWindowRequestObject) (api.UpdateMaintenanceWindowResponseObject, error) {
	p, err := require(ctx, auth.PermAssistantManage)
	if err != nil {
		return nil, err
	}
	w, err := h.loadWindow(ctx, req.WindowId)
	if err != nil {
		return nil, err
	}
	if err := h.applyWindowRequest(&w, *req.Body); err != nil {
		return nil, err
	}
	w.UpdatedBy, w.UpdatedAt = p.User.Username, time.Now().UTC()
	if err := h.opts.Store.UpdateMaintenanceWindow(ctx, w); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errWindowName
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "assistant.window.update", ResourceType: "maintenance_window", ResourceID: w.ID, ResourceName: w.Name,
		Outcome: outcomeSuccess, Details: windowAudit(w)})
	out, err := h.windowResponse(ctx, w)
	if err != nil {
		return nil, err
	}
	return api.UpdateMaintenanceWindow200JSONResponse(out), nil
}

func (h *handlers) DeleteMaintenanceWindow(ctx context.Context, req api.DeleteMaintenanceWindowRequestObject) (api.DeleteMaintenanceWindowResponseObject, error) {
	if _, err := require(ctx, auth.PermAssistantManage); err != nil {
		return nil, err
	}
	w, err := h.loadWindow(ctx, req.WindowId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteMaintenanceWindow(ctx, w.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "assistant.window.delete", ResourceType: "maintenance_window", ResourceID: w.ID, ResourceName: w.Name,
		Outcome: outcomeSuccess})
	return api.DeleteMaintenanceWindow204Response{}, nil
}

// ---- scheduling ----

// scheduleContext is what the time choice of a plan depends on.
type scheduleContext struct {
	rules   assistantRules
	loc     *time.Location
	windows []store.MaintenanceWindow // enabled windows covering all environments of the plan
	now     time.Time
}

func (h *handlers) scheduleContextFor(ctx context.Context, envIDs []string) (scheduleContext, error) {
	r, err := h.assistantRules(ctx)
	if err != nil {
		return scheduleContext{}, err
	}
	sc := scheduleContext{rules: r, loc: r.location(), now: time.Now()}
	list, err := h.opts.Store.ListMaintenanceWindows(ctx)
	if err != nil {
		return sc, err
	}
	envs, _, err := h.environmentMap(ctx)
	if err != nil {
		return sc, err
	}
	for _, w := range list {
		if w.Enabled && windowCovers(w, envIDs, envs) {
			sc.windows = append(sc.windows, w)
		}
	}
	return sc, nil
}

// current returns the window occurrence that contains t.
func (sc scheduleContext) current(t time.Time) (store.MaintenanceWindow, assistant.Occurrence, bool) {
	for _, w := range sc.windows {
		if o, ok := windowOf(w).Current(t, sc.loc); ok {
			return w, o, true
		}
	}
	return store.MaintenanceWindow{}, assistant.Occurrence{}, false
}

// restricted reports whether changing steps must run inside a window.
func (sc scheduleContext) restricted(assistantPlan bool) bool {
	return assistantPlan && sc.rules.OnlyInWindows && len(sc.windows) > 0
}

func (sc scheduleContext) options(assistantPlan bool) api.ApprovalScheduleOptions {
	out := api.ApprovalScheduleOptions{Timezone: sc.rules.Timezone, Windows: []api.ScheduleOption{}, WindowsApply: len(sc.windows) > 0,
		OnlyInWindows: sc.restricted(assistantPlan)}
	if w, o, ok := sc.current(sc.now); ok {
		out.InWindow = true
		out.Current = &api.ScheduleOption{WindowId: w.ID, WindowName: w.Name, Start: o.Start, End: o.End}
	}
	for _, w := range sc.windows {
		if o, ok := windowOf(w).Next(sc.now, sc.loc); ok {
			out.Windows = append(out.Windows, api.ScheduleOption{WindowId: w.ID, WindowName: w.Name, Start: o.Start, End: o.End})
		}
	}
	slices.SortFunc(out.Windows, func(a, b api.ScheduleOption) int { return a.Start.Compare(b.Start) })
	switch {
	case !out.OnlyInWindows || out.InWindow:
		out.ImmediateAllowed = true
	case sc.rules.ImmediateSecondApproval:
		out.ImmediateAllowed, out.ImmediateNeedsSecond = true, true
	}
	return out
}

// resolvedSchedule is a validated time choice.
type resolvedSchedule struct {
	mode        string
	scheduledAt *time.Time
	runUntil    *time.Time
	windowID    string
	// needsSecond: the choice is only allowed with a second approval.
	needsSecond bool
}

// customGrace is how long a plan at a chosen time may start late.
const customGrace = time.Hour

var errInvalidSchedule = func(msg string) error { return errStatus(http.StatusBadRequest, "invalid_schedule", msg) }

func (sc scheduleContext) resolve(c *api.ApprovalScheduleChoice, assistantPlan bool) (resolvedSchedule, error) {
	mode := api.ApprovalScheduleChoiceModeImmediate
	if c != nil {
		mode = c.Mode
	}
	restricted := sc.restricted(assistantPlan)
	switch mode {
	case api.ApprovalScheduleChoiceModeImmediate:
		out := resolvedSchedule{mode: string(mode)}
		if restricted {
			if _, _, ok := sc.current(sc.now); !ok {
				if !sc.rules.ImmediateSecondApproval {
					return out, errInvalidSchedule("Ändernde Schritte laufen nur in Wartungsfenstern – wähle ein Fenster")
				}
				out.needsSecond = true
			}
		}
		return out, nil
	case api.ApprovalScheduleChoiceModeWindow:
		id := deref(c.WindowId)
		for _, w := range sc.windows {
			if w.ID != id {
				continue
			}
			aw := windowOf(w)
			o, ok := aw.Current(sc.now, sc.loc)
			if !ok {
				o, ok = aw.Next(sc.now, sc.loc)
			}
			if !ok {
				break
			}
			start := o.Start
			if start.Before(sc.now) {
				start = sc.now
			}
			start, end := start.UTC(), o.End.UTC()
			return resolvedSchedule{mode: string(mode), scheduledAt: &start, runUntil: &end, windowID: w.ID}, nil
		}
		return resolvedSchedule{}, errInvalidSchedule("Das Wartungsfenster gibt es nicht, es ist aus oder gilt nicht für die Umgebungen des Plans")
	case api.ApprovalScheduleChoiceModeAt:
		if c.At == nil {
			return resolvedSchedule{}, errInvalidSchedule("Zeitpunkt fehlt")
		}
		at := c.At.UTC()
		if at.Before(sc.now.Add(-time.Minute)) {
			return resolvedSchedule{}, errInvalidSchedule("Der Zeitpunkt liegt in der Vergangenheit")
		}
		if at.After(sc.now.AddDate(0, 0, 90)) {
			return resolvedSchedule{}, errInvalidSchedule("Höchstens 90 Tage im Voraus")
		}
		out := resolvedSchedule{mode: string(mode), scheduledAt: &at}
		if w, o, ok := sc.current(at); ok {
			end := o.End.UTC()
			out.runUntil, out.windowID = &end, w.ID
			return out, nil
		}
		if restricted {
			if !sc.rules.ImmediateSecondApproval {
				return out, errInvalidSchedule("Ändernde Schritte laufen nur in Wartungsfenstern – der Zeitpunkt liegt außerhalb")
			}
			out.needsSecond = true
		}
		end := at.Add(customGrace)
		out.runUntil = &end
		return out, nil
	}
	return resolvedSchedule{}, errInvalidSchedule("Unbekannte Art des Zeitpunkts")
}

// selfApproveChat reports whether own chat plans may be approved by their requester.
func (h *handlers) selfApproveChat(ctx context.Context) bool {
	r, err := h.assistantRules(ctx)
	if err != nil {
		return defaultAssistantRules().SelfApproveChat
	}
	return r.SelfApproveChat
}
