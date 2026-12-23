package server

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/fullbackup"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// API of the Komplettsicherung (0.7.0).

// jsonConvert copies src into dst through JSON (internal structs carry the
// JSON names of the API).
func jsonConvert(src, dst any) {
	b, err := json.Marshal(src)
	if err == nil {
		_ = json.Unmarshal(b, dst)
	}
}

// fbCaller is who asks and for which scope.
type fbCaller struct {
	p      *principal
	scope  string
	tenant string
	server bool
}

const fbPermRead = "read"

// isServerScope reports whether a scope parameter asks for the server.
func isServerScope[T ~string](s *T) bool { return s != nil && string(*s) == "server" }

// fbCallerFor checks the permission for a scope (server: platform
// administrators only).
func (h *handlers) fbCallerFor(ctx context.Context, server bool, perm string) (fbCaller, error) {
	p, err := require(ctx, "")
	if err != nil {
		return fbCaller{}, err
	}
	if server {
		if _, err := requirePlatform(ctx); err != nil {
			return fbCaller{}, err
		}
		if perm != fbPermRead && perm != "" && !p.Grants.Has(perm) {
			return fbCaller{}, errForbidden
		}
		return fbCaller{p: p, scope: store.FullBackupServerScope, server: true}, nil
	}
	switch perm {
	case fbPermRead:
		if !canReadBackups(p) && !p.Grants.Has(auth.PermBackupFullExport) && !p.Grants.Has(auth.PermBackupFullImport) {
			return fbCaller{}, errForbidden
		}
	case "":
	default:
		if !p.Grants.Has(perm) {
			return fbCaller{}, errForbidden
		}
	}
	t := settingsTenant(ctx)
	return fbCaller{p: p, scope: store.FullBackupTenantScope(t), tenant: t}, nil
}

func (h *handlers) fbRepoNames(ctx context.Context) map[string]string {
	out := map[string]string{}
	repos, _ := h.opts.Store.ListBackupRepositories(store.Unscoped(ctx))
	for _, r := range repos {
		out[r.ID] = r.Name
	}
	return out
}

func toAPIFullBackupFile(f store.FullBackupFile, repos map[string]string, tenants map[string]string) api.FullBackupFile {
	out := api.FullBackupFile{Id: f.ID, Scope: f.Scope, Kind: api.FullBackupFileKind(f.Kind), Origin: api.FullBackupFileOrigin(f.Origin),
		Name: f.Name, Status: api.FullBackupFileStatus(f.Status), WithData: f.WithData, Size: f.Size, Sha256: f.SHA256, CreatedAt: f.CreatedAt,
		CreatedBy: f.CreatedBy, FinishedAt: f.FinishedAt, Error: nonEmpty(f.Error), KeyId: nonEmpty(f.KeyID), TenantId: nonEmpty(f.TenantID),
		RepositoryId: nonEmpty(f.RepositoryID), Location: nonEmpty(f.Location), SnapshotId: nonEmpty(f.SnapshotID),
		OnTarget: f.SnapshotID != "", Downloadable: f.LocalPath != "" || f.SnapshotID != "", LocalExpiresAt: f.LocalExpiresAt,
		CheckAt: f.CheckAt, CheckDetail: nonEmpty(f.CheckDetail)}
	if f.DurationMS > 0 {
		out.DurationMs = ptr(f.DurationMS)
	}
	if f.WrapMode != "" {
		out.WrapMode = ptr(api.FullBackupFileWrapMode(f.WrapMode))
	}
	if f.CheckStatus != "" {
		out.CheckStatus = ptr(api.FullBackupFileCheckStatus(f.CheckStatus))
	}
	if n := repos[f.RepositoryID]; n != "" {
		out.RepositoryName = &n
	}
	if n := tenants[f.TenantID]; n != "" {
		out.TenantName = &n
	}
	var sum fbFileSummary
	_ = json.Unmarshal([]byte(f.Summary), &sum)
	if sum.Counts == nil {
		sum.Counts = map[string]int{}
	}
	jsonConvert(sum, &out.Summary)
	return out
}

func (h *handlers) fbKeyStatus(ctx context.Context, scope string) api.FullBackupKey {
	k, err := h.opts.Store.GetFullBackupKey(store.Unscoped(ctx), scope)
	if err != nil {
		return api.FullBackupKey{Configured: false}
	}
	return api.FullBackupKey{Configured: true, Fingerprint: &k.Fingerprint, PassphraseSetAt: &k.PassphraseSetAt,
		PassphraseSetBy: nonEmpty(k.PassphraseSetBy), RecoverySetAt: &k.RecoverySetAt, RecoveryMask: nonEmpty(k.RecoveryMask)}
}

// fbDefaultTimezone is the zone new schedules start with.
func (h *handlers) fbDefaultTimezone() string {
	if loc := h.opts.MonitoringLocation; loc != nil && loc.String() != "Local" {
		return loc.String()
	}
	if tz := os.Getenv("TZ"); tz != "" {
		return tz
	}
	return "Europe/Berlin"
}

func (h *handlers) fbSchedule(ctx context.Context, c fbCaller) store.FullBackupSchedule {
	s, err := h.opts.Store.GetFullBackupSchedule(store.Unscoped(ctx), c.scope)
	if err != nil {
		minute := 180
		if c.server {
			minute = 150
		}
		s = store.FullBackupSchedule{Scope: c.scope, TenantID: c.tenant, Frequency: "daily", MinuteOfDay: minute, Timezone: h.fbDefaultTimezone(),
			KeepLast: 14, KeepMonthly: 6, RunPoliciesFirst: true, CheckWeekday: 0}
		if c.server {
			s.KeepLast, s.KeepMonthly, s.Folder = 30, 12, "server/komplett"
		}
	}
	return s
}

func (h *handlers) toAPIFullBackupSchedule(ctx context.Context, s store.FullBackupSchedule) api.FullBackupSchedule {
	out := api.FullBackupSchedule{Enabled: s.Enabled, Frequency: api.FullBackupScheduleFrequency(s.Frequency),
		Time: fmt.Sprintf("%02d:%02d", s.MinuteOfDay/60, s.MinuteOfDay%60), Weekday: s.Weekday, Timezone: s.Timezone, KeepLast: s.KeepLast,
		KeepMonthly: s.KeepMonthly, WithData: s.WithData, RunPoliciesFirst: s.RunPoliciesFirst, IncludeAudit: s.IncludeAudit,
		IncludeSubtenants: s.IncludeSubtenants, CheckWeekday: s.CheckWeekday, Folder: s.Folder, SkipWindowId: nonEmpty(s.SkipWindowID),
		RepositoryId: nonEmpty(s.RepositoryID), SecondRepositoryId: nonEmpty(s.SecondRepositoryID), NotifyChannelId: nonEmpty(s.NotifyChannelID),
		LastRunAt: s.LastRunAt, NextRunAt: s.NextRunAt, LastCheckAt: s.LastCheckAt, UpdatedBy: nonEmpty(s.UpdatedBy)}
	if !s.UpdatedAt.IsZero() {
		out.UpdatedAt = ptr(s.UpdatedAt)
	}
	// The last 30 days of automatic runs.
	files, _ := h.opts.Store.ListFullBackupFiles(store.Unscoped(ctx), s.Scope, 200)
	loc := fbLocation(s.Timezone)
	days := map[string]api.FullBackupDay{}
	for _, f := range files {
		if f.Origin != "auto" {
			continue
		}
		d := f.CreatedAt.In(loc).Format("2006-01-02")
		cur, ok := days[d]
		st := api.FullBackupDayStatusOk
		if f.Status == store.FullBackupFailed {
			st = api.FullBackupDayStatusFailed
		}
		if f.Status == store.FullBackupRunning {
			continue
		}
		if !ok || cur.Status != api.FullBackupDayStatusOk {
			day := api.FullBackupDay{Status: st}
			if st == api.FullBackupDayStatusFailed {
				day.Error = nonEmpty(f.Error)
			}
			days[d] = day
		}
	}
	hist := make([]api.FullBackupDay, 0, 30)
	now := time.Now().In(loc)
	for i := 29; i >= 0; i-- {
		t := now.AddDate(0, 0, -i)
		d := t.Format("2006-01-02")
		day, ok := days[d]
		if !ok {
			day = api.FullBackupDay{Status: api.FullBackupDayStatusNone}
		}
		day.Date.Time = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		hist = append(hist, day)
	}
	out.History = &hist
	return out
}

// fbContentCounts counts what a tenant file would hold now.
func (h *handlers) fbContentCounts(ctx context.Context, tenant string) map[string]int {
	out := map[string]int{}
	ctx = store.Unscoped(ctx)
	for _, t := range fbTenantTables {
		if t.parent != "" {
			continue
		}
		rows, err := h.opts.Store.SelectRows(ctx, nil, t.name, t.sel, tenant)
		if err != nil {
			continue
		}
		if t.name == "users" {
			rows = slices.DeleteFunc(rows, func(r store.Row) bool { return r.Str("kind") == store.UserKindService })
		}
		out[t.cat+"."+t.name] = len(rows)
	}
	if rows, err := h.opts.Store.SelectRows(ctx, nil, "notification_rules", "tenant_id = ?", tenant); err == nil {
		out[fbCatNotifications+".notification_rules"] = len(rows)
	}
	return out
}

func (h *handlers) GetFullBackupOverview(ctx context.Context, req api.GetFullBackupOverviewRequestObject) (api.GetFullBackupOverviewResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), fbPermRead)
	if err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	out := api.FullBackupOverview{Scope: c.scope, Key: h.fbKeyStatus(ctx, c.scope), Contents: map[string]int{}}
	out.Permissions.Export = c.p.Grants.Has(auth.PermBackupFullExport)
	out.Permissions.Import = c.p.Grants.Has(auth.PermBackupFullImport)
	sched := h.toAPIFullBackupSchedule(ctx, h.fbSchedule(ctx, c))
	out.Schedule = &sched
	repos := h.fbRepoNames(ctx)
	tenants := map[string]string{}
	if all, err := h.opts.Store.ListTenants(uctx); err == nil {
		for _, t := range all {
			tenants[t.ID] = t.Name
		}
	}
	files, err := h.opts.Store.ListFullBackupFiles(uctx, c.scope, 200)
	if err != nil {
		return nil, err
	}
	out.Files = []api.FullBackupFile{}
	for _, f := range files {
		if f.Kind != "checkpoint" {
			out.Files = append(out.Files, toAPIFullBackupFile(f, repos, tenants))
		}
	}
	runs, err := h.opts.Store.ListFullBackupRuns(uctx, c.scope, 20)
	if err != nil {
		return nil, err
	}
	out.Imports = []api.FullBackupImport{}
	for _, r := range runs {
		ai := h.fbRunToAPI(ctx, r, nil)
		ai.Log, ai.Report, ai.Steps = "", nil, nil
		if r.Kind == "test" && out.LastTestRestore == nil {
			full := h.fbRunToAPI(ctx, r, nil)
			out.LastTestRestore = &full
		}
		if ai.Steps == nil {
			jsonConvert(map[string]any{"steps": []any{}}, &ai)
		}
		out.Imports = append(out.Imports, ai)
	}
	jsonConvert(map[string]any{"targets": []any{}, "windows": []any{}}, &out)
	addTarget := func(r store.BackupRepository) {
		var one api.FullBackupOverview
		jsonConvert(map[string]any{"targets": []any{map[string]string{"id": r.ID, "name": r.Name, "kind": r.Kind}}}, &one)
		out.Targets = append(out.Targets, one.Targets...)
	}
	if c.server {
		if list, err := h.opts.Store.ListBackupRepositories(uctx); err == nil {
			for _, r := range list {
				addTarget(r)
			}
		}
		envs, _ := h.opts.Store.ListEnvironments(uctx)
		srv, err := h.fbGatherServer(ctx, envs)
		if err == nil {
			m := map[string]any{}
			jsonConvert(srv.Info, &m)
			counts := map[string]int{}
			for k, v := range srv.Tables {
				counts[k] = len(v)
			}
			m["counts"] = counts
			out.Server = &m
		}
		for id := range tenants {
			for k, v := range h.fbContentCounts(ctx, id) {
				out.Contents[k] += v
			}
		}
		return api.GetFullBackupOverview200JSONResponse(out), nil
	}
	t, err := h.opts.Store.GetTenant(uctx, c.tenant)
	if err != nil {
		return nil, err
	}
	tinfo := map[string]any{"id": t.ID, "name": t.Name, "slug": t.Slug, "provider": t.Provider}
	if t.ParentID != "" {
		tinfo["parentName"] = tenants[t.ParentID]
	}
	jsonConvert(map[string]any{"tenant": tinfo}, &out)
	tctx := store.WithTenant(ctx, c.tenant)
	if list, err := h.opts.Store.ListBackupRepositories(tctx); err == nil {
		for _, r := range list {
			addTarget(r)
		}
	}
	if wins, err := h.opts.Store.ListMaintenanceWindows(tctx); err == nil {
		for _, w := range wins {
			var one api.FullBackupOverview
			jsonConvert(map[string]any{"windows": []any{map[string]string{"id": w.ID, "name": w.Name}}}, &one)
			out.Windows = append(out.Windows, one.Windows...)
		}
	}
	out.Contents = h.fbContentCounts(ctx, c.tenant)
	return api.GetFullBackupOverview200JSONResponse(out), nil
}

// fbExportFromRequest validates a create request.
func (h *handlers) fbExportFromRequest(ctx context.Context, c fbCaller, b api.FullBackupCreateRequest) (fbExportRequest, error) {
	req := fbExportRequest{Scope: c.scope, TenantID: c.tenant, Kind: string(b.Kind), Origin: "manual", WithData: deref(b.WithData),
		Audit: deref(b.IncludeAudit), Subtenants: deref(b.IncludeSubtenants), Wrap: string(b.Encryption), Hint: deref(b.Hint),
		Destination: string(b.Destination), RepositoryID: deref(b.RepositoryId), Folder: deref(b.Folder), CreatedBy: c.p.User.Username,
		CreatedByID: c.p.User.ID}
	if b.Volumes != nil {
		req.Volumes = *b.Volumes
	}
	switch b.Kind {
	case api.FullBackupCreateRequestKindServer:
		if !c.server {
			return req, badRequest("Server-Sicherungen gibt es unter Einstellungen › Server")
		}
		req.TenantID = ""
	case api.FullBackupCreateRequestKindTenant, api.FullBackupCreateRequestKindPartial:
		if c.server {
			// The operator exports one tenant from the server page.
			if b.TenantId == nil || *b.TenantId == "" {
				return req, badRequest("tenantId fehlt")
			}
		}
	default:
		return req, badRequest("kind: tenant, partial oder server")
	}
	if b.TenantId != nil && *b.TenantId != "" && *b.TenantId != c.tenant {
		if !c.p.Grants.PlatformAdmin() {
			return req, errForbidden
		}
		if _, err := h.opts.Store.GetTenant(store.Unscoped(ctx), *b.TenantId); err != nil {
			return req, tenantNotFound(err)
		}
		req.TenantID, req.Scope, req.NotifyTenant = *b.TenantId, store.FullBackupTenantScope(*b.TenantId), true
	}
	if b.Kind == api.FullBackupCreateRequestKindPartial {
		if b.Stacks == nil || len(*b.Stacks) == 0 {
			return req, badRequest("Für eine Teilsicherung mindestens einen Stack wählen")
		}
		for _, id := range *b.Stacks {
			rows, err := h.opts.Store.SelectRows(store.Unscoped(ctx), nil, "stacks", "id = ? AND tenant_id = ?", id, req.TenantID)
			if err != nil || len(rows) == 0 {
				return req, badRequest("Stack nicht gefunden: " + id)
			}
		}
		req.Selection = &fbSelectionRequest{Stacks: *b.Stacks}
	}
	switch req.Wrap {
	case fullbackup.WrapKey:
		if _, err := h.fbKey(ctx, req.Scope); err != nil {
			return req, err
		}
	case fullbackup.WrapPassphrase:
		if err := fullbackup.CheckPassphrase(deref(b.Passphrase)); err != nil {
			return req, badRequest(errMessage(err))
		}
		req.Passphrase = *b.Passphrase
	default:
		return req, badRequest("encryption: key oder passphrase")
	}
	if len(req.Hint) > 200 {
		return req, badRequest("Die Merkhilfe ist zu lang")
	}
	switch req.Destination {
	case "download":
		req.RepositoryID = ""
	case "target", "both":
		if req.RepositoryID == "" {
			return req, badRequest("Backup-Ziel wählen")
		}
		if err := h.fbCheckRepo(ctx, c, req.TenantID, req.RepositoryID); err != nil {
			return req, err
		}
	default:
		return req, badRequest("destination: download, target oder both")
	}
	return req, nil
}

// fbCheckRepo allows only the tenant's own targets (the server: any).
func (h *handlers) fbCheckRepo(ctx context.Context, c fbCaller, tenant, repoID string) error {
	rctx := store.Unscoped(ctx)
	if !c.server || tenant != "" {
		rctx = store.WithTenant(ctx, tenant)
	}
	if _, err := h.opts.Store.GetBackupRepository(rctx, repoID); err != nil {
		return badRequest("Backup-Ziel nicht gefunden – nur eigene Ziele sind erlaubt")
	}
	return nil
}

func (h *handlers) CreateFullBackup(ctx context.Context, req api.CreateFullBackupRequestObject) (api.CreateFullBackupResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullExport)
	if err != nil {
		return nil, err
	}
	if err := h.requireAuditInBackup(ctx, deref(req.Body.IncludeAudit)); err != nil {
		return nil, err
	}
	er, err := h.fbExportFromRequest(ctx, c, *req.Body)
	if err != nil {
		return nil, err
	}
	rec, err := h.fbStartExport(ctx, er)
	if err != nil {
		return nil, err
	}
	return api.CreateFullBackup202JSONResponse(toAPIFullBackupFile(rec, h.fbRepoNames(ctx), nil)), nil
}

func (h *handlers) EstimateFullBackup(ctx context.Context, req api.EstimateFullBackupRequestObject) (api.EstimateFullBackupResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullExport)
	if err != nil {
		return nil, err
	}
	b := *req.Body
	if b.Encryption == "" {
		b.Encryption = api.FullBackupCreateRequestEncryptionKey
	}
	er := fbExportRequest{Scope: c.scope, TenantID: c.tenant, Kind: string(b.Kind), Audit: deref(b.IncludeAudit),
		Subtenants: deref(b.IncludeSubtenants)}
	if b.TenantId != nil && *b.TenantId != "" && c.p.Grants.PlatformAdmin() {
		er.TenantID = *b.TenantId
	}
	if b.Kind == api.FullBackupCreateRequestKindServer {
		er.TenantID = ""
	}
	if b.Stacks != nil && b.Kind == api.FullBackupCreateRequestKindPartial {
		er.Selection = &fbSelectionRequest{Stacks: *b.Stacks}
	}
	content, _, err := h.fbGather(store.Unscoped(ctx), er)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(content)
	out := api.FullBackupEstimate{RefBytes: int64(len(raw)) / 3, Volumes: []api.FullBackupVolumeInfo{}}
	vols := h.fbVolumeInfos(ctx, content)
	want := map[string]bool{}
	if b.Volumes != nil {
		for _, v := range *b.Volumes {
			want[v] = true
		}
	}
	var data int64
	for _, v := range vols {
		if deref(b.WithData) && (len(want) == 0 || want[v.Key]) && v.Size != nil {
			data += *v.Size
		}
		out.Volumes = append(out.Volumes, v)
	}
	out.Bytes = out.RefBytes + data
	out.Seconds = int(5 + out.Bytes/(40<<20))
	prefix := "con10er-server"
	if er.TenantID != "" {
		if t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), er.TenantID); err == nil {
			prefix = t.Slug
		}
	}
	suffix := map[bool]string{true: "teil"}[b.Kind == api.FullBackupCreateRequestKindPartial]
	out.FileName = fbFileName(prefix, h.fbLocalTime(ctx, time.Now()), suffix)
	if b.RepositoryId != nil && *b.RepositoryId != "" {
		if r, err := h.opts.Store.GetBackupRepository(store.Unscoped(ctx), *b.RepositoryId); err == nil && r.Usage.Free != nil {
			out.FreeOnTarget = r.Usage.Free
		}
	}
	scope := c.scope
	if er.TenantID != "" && er.TenantID != c.tenant {
		scope = store.FullBackupTenantScope(er.TenantID)
	}
	if k := h.fbKeyStatus(ctx, scope); k.Configured {
		out.KeyFingerprint = k.Fingerprint
	}
	return api.EstimateFullBackup200JSONResponse(out), nil
}

// fbVolumeInfos lists the volumes and bind mounts of the stacks of a
// content with their sizes (as far as Docker knows them).
func (h *handlers) fbVolumeInfos(ctx context.Context, content *fbContent) []api.FullBackupVolumeInfo {
	ctx = store.Unscoped(ctx)
	out := []api.FullBackupVolumeInfo{}
	envNames := map[string]string{}
	if envs, err := h.opts.Store.ListEnvironments(ctx); err == nil {
		for _, e := range envs {
			envNames[e.ID] = e.Name
		}
	}
	sizes := map[string]map[string]int64{}
	for _, sec := range content.Sections {
		vols, err := h.fbDataVolumes(ctx, sec, nil)
		if err != nil {
			continue
		}
		for _, v := range vols {
			info := api.FullBackupVolumeInfo{Key: v.EnvID + "/" + v.Name, EnvId: v.EnvID, EnvName: envNames[v.EnvID], Name: v.Name,
				Stack: nonEmpty(v.Stack), StackId: nonEmpty(v.StackID), Bind: v.Bind}
			if strings.Contains(strings.ToLower(v.Name), "cache") {
				info.Cache = ptr(true)
			}
			if !v.Bind {
				if _, ok := sizes[v.EnvID]; !ok {
					sizes[v.EnvID] = h.fbVolumeSizes(ctx, v.EnvID)
				}
				if s, ok := sizes[v.EnvID][v.Name]; ok {
					info.Size = ptr(s)
				}
			}
			out = append(out, info)
		}
	}
	return out
}

// fbVolumeSizes asks Docker for the sizes of the volumes of a host.
func (h *handlers) fbVolumeSizes(ctx context.Context, envID string) map[string]int64 {
	out := map[string]int64{}
	c, _, err := h.engine(ctx, envID)
	if err != nil {
		return out
	}
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	du, err := c.DiskUsage(dctx, client.DiskUsageOptions{Volumes: true})
	if err != nil {
		return out
	}
	for _, v := range du.Volumes.Items {
		if v.UsageData != nil && v.UsageData.Size >= 0 {
			out[v.Name] = v.UsageData.Size
		}
	}
	return out
}

func (h *handlers) GetFullBackupSelection(ctx context.Context, req api.GetFullBackupSelectionRequestObject) (api.GetFullBackupSelectionResponseObject, error) {
	c, err := h.fbCallerFor(ctx, false, auth.PermBackupFullExport)
	if err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	out := api.FullBackupSelection{}
	jsonConvert(map[string]any{"stacks": []any{}, "networks": []any{}, "dependencies": []any{}}, &out)
	sec := &fbSection{ID: "t0", Cats: map[string]*fbCategory{}}
	stacks, err := h.opts.Store.SelectRows(uctx, nil, "stacks", "tenant_id = ?", c.tenant)
	if err != nil {
		return nil, err
	}
	sec.Cats[fbCatStacks] = &fbCategory{Tables: map[string][]store.Row{"stacks": stacks}}
	vols := h.fbVolumeInfos(ctx, &fbContent{Sections: []*fbSection{sec}})
	routes, _ := h.opts.Store.SelectRows(uctx, nil, "proxy_routes", "tenant_id = ?", c.tenant)
	envNames := map[string]string{}
	if envs, err := h.opts.Store.ListEnvironments(uctx); err == nil {
		for _, e := range envs {
			envNames[e.ID] = e.Name
		}
	}
	networks := map[string]int{}
	for _, st := range stacks {
		item := map[string]any{"id": st.Str("id"), "name": st.Str("name"), "envId": st.Str("environment_id"),
			"envName": envNames[st.Str("environment_id")], "containers": []any{}, "volumes": []any{}, "domains": []string{}}
		doms := []string{}
		for _, r := range routes {
			if r.Str("target_project") == st.Str("name") && r.Str("environment_id") == st.Str("environment_id") && r.Str("hostname") != "" {
				doms = append(doms, r.Str("hostname"))
			}
		}
		item["domains"] = doms
		cs := []map[string]string{}
		if list, err := h.projectContainers(uctx, st.Str("environment_id"), st.Str("name")); err == nil {
			for _, ct := range list {
				name := ""
				if len(ct.Names) > 0 {
					name = strings.TrimPrefix(ct.Names[0], "/")
				}
				cs = append(cs, map[string]string{"name": name, "image": ct.Image})
			}
		}
		item["containers"] = cs
		vs := []api.FullBackupVolumeInfo{}
		for _, v := range vols {
			if deref(v.StackId) == st.Str("id") {
				vs = append(vs, v)
			}
		}
		item["volumes"] = vs
		var one api.FullBackupSelection
		jsonConvert(map[string]any{"stacks": []any{item}, "networks": []any{}, "dependencies": []any{}}, &one)
		out.Stacks = append(out.Stacks, one.Stacks...)
		for _, n := range fbExternalNetworks(st.Str("draft_compose")) {
			networks[st.Str("environment_id")+"/"+n]++
		}
	}
	for k, n := range networks {
		env, name, _ := strings.Cut(k, "/")
		var one api.FullBackupSelection
		jsonConvert(map[string]any{"stacks": []any{}, "dependencies": []any{},
			"networks": []any{map[string]any{"name": name, "envId": env, "usedBy": n}}}, &one)
		out.Networks = append(out.Networks, one.Networks...)
	}
	if req.Params.Stacks != nil && len(*req.Params.Stacks) > 0 {
		deps, err := h.fbDependencyPreview(ctx, c.tenant, *req.Params.Stacks)
		if err != nil {
			return nil, err
		}
		jsonConvert(deps, &out.Dependencies)
	}
	if out.Dependencies == nil {
		out.Dependencies = []api.FullBackupDependency{}
	}
	return api.GetFullBackupSelection200JSONResponse(out), nil
}

// fbFileFor returns a file record of the caller's scope.
func (h *handlers) fbFileFor(ctx context.Context, c fbCaller, id string) (store.FullBackupFile, error) {
	f, err := h.opts.Store.GetFullBackupFile(store.Unscoped(ctx), id)
	if err != nil {
		return f, errStatus(404, "not_found", "Sicherungsdatei nicht gefunden")
	}
	if f.Scope == c.scope || (c.p.Grants.PlatformAdmin() && (c.server || f.Scope == store.FullBackupServerScope)) {
		return f, nil
	}
	// Platform administrators see the status of tenant files.
	if c.p.Grants.PlatformAdmin() {
		return f, nil
	}
	return f, errStatus(404, "not_found", "Sicherungsdatei nicht gefunden")
}

func (h *handlers) GetFullBackupFile(ctx context.Context, req api.GetFullBackupFileRequestObject) (api.GetFullBackupFileResponseObject, error) {
	c, err := h.fbCallerFor(ctx, false, fbPermRead)
	if err != nil {
		return nil, err
	}
	f, err := h.fbFileFor(ctx, c, req.FileId)
	if err != nil {
		return nil, err
	}
	return api.GetFullBackupFile200JSONResponse(toAPIFullBackupFile(f, h.fbRepoNames(ctx), nil)), nil
}

func (h *handlers) DeleteFullBackupFile(ctx context.Context, req api.DeleteFullBackupFileRequestObject) (api.DeleteFullBackupFileResponseObject, error) {
	c, err := h.fbCallerFor(ctx, false, auth.PermBackupFullExport)
	if err != nil {
		return nil, err
	}
	f, err := h.fbFileFor(ctx, c, req.FileId)
	if err != nil {
		return nil, err
	}
	if f.Status == store.FullBackupRunning {
		return nil, errStatus(409, "busy", "Die Datei wird gerade geschrieben")
	}
	if f.SnapshotID != "" && f.RepositoryID != "" {
		if err := h.fbForget(store.Unscoped(ctx), f); err != nil {
			return nil, errStatus(502, "backup_failed", "Die Datei auf dem Backup-Ziel ließ sich nicht löschen: "+errMessage(err))
		}
	}
	if f.LocalPath != "" {
		_ = os.Remove(f.LocalPath)
	}
	if err := h.opts.Store.DeleteFullBackupFile(store.Unscoped(ctx), f.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "fullbackup.delete", ResourceType: "fullbackup", ResourceID: f.ID, ResourceName: f.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"kind": f.Kind}, TenantID: f.TenantID})
	return api.DeleteFullBackupFile204Response{}, nil
}

func (h *handlers) CheckFullBackupFile(ctx context.Context, req api.CheckFullBackupFileRequestObject) (api.CheckFullBackupFileResponseObject, error) {
	c, err := h.fbCallerFor(ctx, false, fbPermRead)
	if err != nil {
		return nil, err
	}
	f, err := h.fbFileFor(ctx, c, req.FileId)
	if err != nil {
		return nil, err
	}
	res, cerr := h.fbCheckStored(store.Unscoped(ctx), f)
	h.fbRecordCheck(ctx, &f, res, cerr, "manual")
	if cerr != nil {
		return nil, errStatus(502, "check_failed", "Prüfung fehlgeschlagen: "+errMessage(cerr))
	}
	var out api.FullBackupCheck
	jsonConvert(res, &out)
	return api.CheckFullBackupFile200JSONResponse(out), nil
}

// fbOpenStored opens a stored file as an import session (fetched from
// its target into a temporary file when no copy is here).
func (h *handlers) fbOpenStored(ctx context.Context, c fbCaller, f store.FullBackupFile) (*fbImport, error) {
	p, temp := f.LocalPath, false
	if p == "" || !fileExists(p) {
		if f.SnapshotID == "" {
			return nil, errStatus(410, "gone", "Die Datei liegt weder hier noch auf einem Backup-Ziel")
		}
		dir, err := h.fbDir("work")
		if err != nil {
			return nil, err
		}
		p, temp = filepath.Join(dir, uuid.NewString()+fullbackup.Extension), true
		if err := h.fbFetchTemp(store.Unscoped(ctx), c.scope, c.fbOperator(), f, p); err != nil {
			var he *httpError
			if errors.As(err, &he) {
				return nil, he
			}
			return nil, errStatus(502, "fetch_failed", "Die Datei ließ sich nicht vom Backup-Ziel holen: "+errMessage(err))
		}
	}
	imp, err := h.fbOpenImport(ctx, c.p, c.scope, c.tenant, p, f.Name, temp, f.ID)
	if err != nil {
		if temp {
			_ = os.Remove(p)
		}
		return nil, err
	}
	imp.ownFile = f.SHA256 != "" && f.SHA256 == imp.file.End.SHA256 && imp.verify.OK()
	return imp, nil
}

func (h *handlers) TestRestoreFullBackup(ctx context.Context, req api.TestRestoreFullBackupRequestObject) (api.TestRestoreFullBackupResponseObject, error) {
	c, err := h.fbCallerFor(ctx, false, auth.PermBackupFullImport)
	if err != nil {
		return nil, err
	}
	f, err := h.fbFileFor(ctx, c, req.FileId)
	if err != nil {
		return nil, err
	}
	if f.Scope == store.FullBackupServerScope {
		c.scope, c.server = store.FullBackupServerScope, true
	}
	start := time.Now()
	imp, err := h.fbOpenStored(ctx, c, f)
	if err != nil {
		return nil, err
	}
	imp.server = c.server
	imp.run.Kind = "test"
	defer func() {
		h.fb.mu.Lock()
		delete(h.fb.sessions, imp.run.ID)
		h.fb.mu.Unlock()
		imp.close()
	}()
	out := api.FullBackupTestRestore{}
	if err := h.fbUnlock(ctx, imp, req.Body.Secret, false); err != nil {
		var he *httpError
		if errors.As(err, &he) && he.Code == "wrong_secret" {
			h.audit(ctx, auditEntry{Action: "fullbackup.test_restore", ResourceType: "fullbackup", ResourceID: f.ID, ResourceName: f.Name,
				Outcome: outcomeDenied, Details: map[string]any{"reason": "wrong secret"}, TenantID: f.TenantID})
		}
		return nil, err
	}
	if c.server {
		imp.settings = h.fbServerSettings(ctx, imp)
	}
	if err := h.fbPreview(ctx, imp); err != nil {
		return nil, err
	}
	jsonConvert(imp.plan.Summary, &out.Summary)
	out.Ok = true
	out.Snapshots = len(imp.content.Index.Snapshots)
	out.DurationMs = time.Since(start).Milliseconds()
	imp.run.Status, imp.run.Mode = fbRunDone, imp.settings.Mode
	fin := time.Now().UTC()
	imp.run.FinishedAt = &fin
	imp.report.Summary = imp.plan.Summary
	h.fbSaveRun(ctx, imp)
	h.audit(ctx, auditEntry{Action: "fullbackup.test_restore", ResourceType: "fullbackup", ResourceID: f.ID, ResourceName: f.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"items": imp.plan.Summary.Total, "snapshots": out.Snapshots}, TenantID: f.TenantID})
	return api.TestRestoreFullBackup200JSONResponse(out), nil
}

func (h *handlers) GetFullBackupKey(ctx context.Context, req api.GetFullBackupKeyRequestObject) (api.GetFullBackupKeyResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), fbPermRead)
	if err != nil {
		return nil, err
	}
	return api.GetFullBackupKey200JSONResponse(h.fbKeyStatus(ctx, c.scope)), nil
}

func (h *handlers) SetupFullBackupKey(ctx context.Context, req api.SetupFullBackupKeyRequestObject) (api.SetupFullBackupKeyResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullExport)
	if err != nil {
		return nil, err
	}
	if _, err := requireSession(ctx); err != nil {
		return nil, err
	}
	_, code, err := h.fbSetupKey(ctx, c.scope, req.Body.Passphrase, c.p.User.Username, deref(req.Body.Replace))
	if err != nil {
		return nil, err
	}
	k := h.fbKeyStatus(ctx, c.scope)
	h.audit(ctx, auditEntry{Action: "fullbackup.key.setup", ResourceType: "fullbackup_key", ResourceID: c.scope, ResourceName: deref(k.Fingerprint),
		Outcome: outcomeSuccess, Details: map[string]any{"replace": deref(req.Body.Replace)}, TenantID: c.tenant})
	return api.SetupFullBackupKey200JSONResponse{Key: k, RecoveryCode: code}, nil
}

func (h *handlers) ChangeFullBackupPassphrase(ctx context.Context, req api.ChangeFullBackupPassphraseRequestObject) (api.ChangeFullBackupPassphraseResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullExport)
	if err != nil {
		return nil, err
	}
	if _, err := requireSession(ctx); err != nil {
		return nil, err
	}
	if _, _, err := h.fbRewrapKey(ctx, c.scope, req.Body.Secret, fullbackup.SlotPassphrase, req.Body.NewPassphrase, c.p.User.Username); err != nil {
		var he *httpError
		if errors.As(err, &he) && he.Code == "wrong_secret" {
			h.audit(ctx, auditEntry{Action: "fullbackup.key.passphrase", ResourceType: "fullbackup_key", ResourceID: c.scope, Outcome: outcomeDenied,
				TenantID: c.tenant})
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "fullbackup.key.passphrase", ResourceType: "fullbackup_key", ResourceID: c.scope, Outcome: outcomeSuccess,
		TenantID: c.tenant})
	return api.ChangeFullBackupPassphrase200JSONResponse(h.fbKeyStatus(ctx, c.scope)), nil
}

func (h *handlers) RenewFullBackupRecoveryCode(ctx context.Context, req api.RenewFullBackupRecoveryCodeRequestObject) (api.RenewFullBackupRecoveryCodeResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullExport)
	if err != nil {
		return nil, err
	}
	if _, err := requireSession(ctx); err != nil {
		return nil, err
	}
	_, code, err := h.fbRewrapKey(ctx, c.scope, req.Body.Secret, fullbackup.SlotRecovery, "", c.p.User.Username)
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "fullbackup.key.recovery", ResourceType: "fullbackup_key", ResourceID: c.scope, Outcome: outcomeSuccess,
		TenantID: c.tenant})
	return api.RenewFullBackupRecoveryCode200JSONResponse{Key: h.fbKeyStatus(ctx, c.scope), RecoveryCode: code}, nil
}

func (h *handlers) GetFullBackupSchedule(ctx context.Context, req api.GetFullBackupScheduleRequestObject) (api.GetFullBackupScheduleResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), fbPermRead)
	if err != nil {
		return nil, err
	}
	return api.GetFullBackupSchedule200JSONResponse(h.toAPIFullBackupSchedule(ctx, h.fbSchedule(ctx, c))), nil
}

var hhmmRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)

func (h *handlers) UpdateFullBackupSchedule(ctx context.Context, req api.UpdateFullBackupScheduleRequestObject) (api.UpdateFullBackupScheduleResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullExport)
	if err != nil {
		return nil, err
	}
	b := req.Body
	s := h.fbSchedule(ctx, c)
	m := hhmmRE.FindStringSubmatch(b.Time)
	if m == nil {
		return nil, badRequest("Uhrzeit als HH:MM angeben")
	}
	var hh, mm int
	_, _ = fmt.Sscanf(m[1]+" "+m[2], "%d %d", &hh, &mm)
	if _, err := time.LoadLocation(b.Timezone); err != nil || b.Timezone == "" {
		return nil, badRequest("Unbekannte Zeitzone")
	}
	if b.KeepLast < 1 || b.KeepLast > 365 || b.KeepMonthly < 0 || b.KeepMonthly > 120 {
		return nil, badRequest("Aufbewahrung: 1–365 letzte und 0–120 Monatsdateien")
	}
	s.Enabled, s.Frequency, s.MinuteOfDay, s.Timezone = b.Enabled, string(b.Frequency), hh*60+mm, b.Timezone
	if s.Frequency != "weekly" {
		s.Frequency = "daily"
	}
	s.Weekday = deref(b.Weekday) % 7
	s.KeepLast, s.KeepMonthly = b.KeepLast, b.KeepMonthly
	s.RepositoryID, s.SecondRepositoryID = deref(b.RepositoryId), deref(b.SecondRepositoryId)
	s.Folder = strings.Trim(strings.TrimSpace(deref(b.Folder)), "/")
	s.WithData, s.RunPoliciesFirst = deref(b.WithData), b.RunPoliciesFirst == nil || *b.RunPoliciesFirst
	// Turning it on needs the permission, changing the rest of a schedule not.
	if err := h.requireAuditInBackup(ctx, deref(b.IncludeAudit) && !s.IncludeAudit); err != nil {
		return nil, err
	}
	s.IncludeAudit, s.IncludeSubtenants = deref(b.IncludeAudit), deref(b.IncludeSubtenants)
	s.CheckWeekday = 0
	if b.CheckWeekday != nil {
		s.CheckWeekday = max(-1, *b.CheckWeekday%7)
	}
	s.SkipWindowID, s.NotifyChannelID = deref(b.SkipWindowId), deref(b.NotifyChannelId)
	for _, r := range []string{s.RepositoryID, s.SecondRepositoryID} {
		if r != "" {
			if err := h.fbCheckRepo(ctx, c, c.tenant, r); err != nil {
				return nil, err
			}
		}
	}
	if s.Enabled && s.RepositoryID == "" {
		return nil, badRequest("Für die automatische Sicherung ein Backup-Ziel wählen")
	}
	if s.Enabled {
		if _, err := h.fbKey(ctx, c.scope); err != nil {
			return nil, err
		}
	}
	if s.SkipWindowID != "" {
		if _, err := h.opts.Store.GetMaintenanceWindow(store.WithTenant(ctx, c.tenant), s.SkipWindowID); err != nil {
			return nil, badRequest("Wartungsfenster nicht gefunden")
		}
	}
	s.UpdatedBy, s.UpdatedAt = c.p.User.Username, time.Now().UTC()
	next := fbNextRun(s, time.Now(), h.fbScheduleWindow(ctx, s))
	s.NextRunAt = &next
	if err := h.opts.Store.PutFullBackupSchedule(store.Unscoped(ctx), s); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "fullbackup.schedule.update", ResourceType: "fullbackup_schedule", ResourceID: c.scope, Outcome: outcomeSuccess,
		Details: map[string]any{"enabled": s.Enabled, "time": b.Time, "frequency": s.Frequency, "keepLast": s.KeepLast, "keepMonthly": s.KeepMonthly,
			"repositoryId": s.RepositoryID, "withData": s.WithData}, TenantID: c.tenant})
	return api.UpdateFullBackupSchedule200JSONResponse(h.toAPIFullBackupSchedule(ctx, s)), nil
}

func (h *handlers) RunFullBackupSchedule(ctx context.Context, req api.RunFullBackupScheduleRequestObject) (api.RunFullBackupScheduleResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullExport)
	if err != nil {
		return nil, err
	}
	s := h.fbSchedule(ctx, c)
	if _, err := h.fbKey(ctx, c.scope); err != nil {
		return nil, err
	}
	er := fbExportRequest{Scope: s.Scope, TenantID: c.tenant, Kind: fullbackup.KindTenant, Origin: "auto", WithData: s.WithData,
		Audit: s.IncludeAudit, Subtenants: s.IncludeSubtenants, Wrap: fullbackup.WrapKey, Destination: "target", RepositoryID: s.RepositoryID,
		SecondRepoID: s.SecondRepositoryID, Folder: s.Folder, CreatedBy: c.p.User.Username, CreatedByID: c.p.User.ID}
	if c.server {
		er.Kind = fullbackup.KindServer
	}
	if er.RepositoryID == "" {
		er.Destination = "download"
	}
	rec, err := h.fbStartExport(ctx, er)
	if err != nil {
		return nil, err
	}
	return api.RunFullBackupSchedule202JSONResponse(toAPIFullBackupFile(rec, h.fbRepoNames(ctx), nil)), nil
}

func (h *handlers) ListFullBackupTenants(ctx context.Context, _ api.ListFullBackupTenantsRequestObject) (api.ListFullBackupTenantsResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	tenants, err := h.opts.Store.ListTenants(uctx)
	if err != nil {
		return nil, err
	}
	repos, _ := h.opts.Store.ListBackupRepositories(uctx)
	repoOf := map[string]store.BackupRepository{}
	for _, r := range repos {
		repoOf[r.ID] = r
	}
	repoTenant := h.fbRepoTenants(ctx)
	out := api.ListFullBackupTenants200JSONResponse{}
	for _, t := range tenants {
		scope := store.FullBackupTenantScope(t.ID)
		st := api.FullBackupTenantStatus{TenantId: t.ID, TenantName: t.Name, Slug: t.Slug, Provider: ptr(t.Provider), ParentId: nonEmpty(t.ParentID)}
		_, kerr := h.opts.Store.GetFullBackupKey(uctx, scope)
		st.KeyConfigured = kerr == nil
		if s, err := h.opts.Store.GetFullBackupSchedule(uctx, scope); err == nil {
			st.Enabled, st.Subtenants = s.Enabled, s.IncludeSubtenants
			st.Frequency = ptr(s.Frequency)
			st.Time = ptr(fmt.Sprintf("%02d:%02d", s.MinuteOfDay/60, s.MinuteOfDay%60))
			if r, ok := repoOf[s.RepositoryID]; ok {
				st.RepositoryName = ptr(r.Name)
				st.OwnTarget = ptr(repoTenant[r.ID] == t.ID)
			}
		}
		if files, err := h.opts.Store.ListFullBackupFiles(uctx, scope, 5); err == nil {
			for _, f := range files {
				if f.Kind == "checkpoint" || f.Status == store.FullBackupRunning {
					continue
				}
				st.LastStatus, st.LastAt = ptr(f.Status), ptr(f.CreatedAt)
				break
			}
		}
		out = append(out, st)
	}
	return out, nil
}

func (h *handlers) RemindFullBackupTenant(ctx context.Context, req api.RemindFullBackupTenantRequestObject) (api.RemindFullBackupTenantResponseObject, error) {
	p, err := requirePlatform(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), req.TenantId)
	if err != nil {
		return nil, tenantNotFound(err)
	}
	n, err := h.fbRemindTenant(ctx, t.ID, p.User.Username)
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "fullbackup.tenant.remind", ResourceType: "tenant", ResourceID: t.ID, ResourceName: t.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"notified": n}, TenantID: t.ID})
	return api.RemindFullBackupTenant200JSONResponse{Notified: n}, nil
}

// fbRunToAPI converts a run (and its live session, if any).
func (h *handlers) fbRunToAPI(ctx context.Context, r store.FullBackupRun, imp *fbImport) api.FullBackupImport {
	out := api.FullBackupImport{Id: r.ID, Scope: r.Scope, Kind: api.FullBackupImportKind(r.Kind), Status: api.FullBackupImportStatus(r.Status),
		FileName: r.FileName, FileSha256: nonEmpty(r.FileSHA256), Mode: nonEmpty(r.Mode), CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy,
		FinishedAt: r.FinishedAt, Error: nonEmpty(r.Error), CheckpointId: nonEmpty(r.CheckpointID), UndoUntil: r.UndoUntil, UndoneAt: r.UndoneAt,
		Log: r.Log}
	jsonConvert(json.RawMessage(nonEmptyJSON(r.Steps, "[]")), &out.Steps)
	if out.Steps == nil {
		jsonConvert([]any{}, &out.Steps)
	}
	rep := map[string]any{}
	_ = json.Unmarshal([]byte(nonEmptyJSON(r.Report, "{}")), &rep)
	out.Report = &rep
	undoable := r.Status == fbRunDone && r.CheckpointID != "" && r.UndoneAt == nil && r.UndoUntil != nil && time.Now().Before(*r.UndoUntil)
	out.Undoable = &undoable
	if imp == nil {
		return out
	}
	out.Head = h.fbHeadToAPI(ctx, imp)
	unlocked := imp.content != nil
	out.Unlocked = &unlocked
	if unlocked {
		out.Content = fbContentToAPI(imp.content)
		var s api.FullBackupPlanSettings
		jsonConvert(imp.settings, &s)
		out.Settings = &s
		out.Options = h.fbImportOptions(ctx, imp)
	}
	if imp.plan != nil {
		var p api.FullBackupPlan
		jsonConvert(imp.plan, &p)
		out.Plan = &p
	}
	return out
}

func nonEmptyJSON(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func (h *handlers) fbHeadToAPI(ctx context.Context, imp *fbImport) *api.FullBackupHead {
	hd := imp.file.Header
	v := imp.verify
	out := &api.FullBackupHead{Format: hd.Format, Con10er: hd.Con10er, CreatedAt: hd.CreatedAt, Kind: hd.Kind, Trigger: hd.Trigger, Data: hd.Data,
		Parts: len(hd.Parts), WrapMode: hd.Wrap.Mode, KeyId: nonEmpty(hd.Wrap.KeyID), Hint: nonEmpty(hd.Hint), Sha256: imp.file.End.SHA256,
		Size: imp.file.Size(), ChecksumOk: v.ChecksumOK, SignatureOk: v.SignatureOK, Signed: v.Signed, Complete: v.Complete, Compatible: true}
	if len(v.Problems) > 0 {
		out.Problems = ptr(v.Problems)
	}
	if key, err := h.fbSigningKey(ctx); err == nil && v.SigningKey != nil {
		out.OwnSigner = string(key.Public().(ed25519.PublicKey)) == string(v.SigningKey)
	}
	if k, err := h.fbKey(ctx, imp.run.Scope); err == nil && k.Fingerprint() == hd.Wrap.KeyID {
		out.KeyIsOurs = ptr(true)
	} else {
		out.KeyIsOurs = ptr(false)
	}
	if err := imp.file.CheckCompatible(version.Version, fbSchemaOf); err != nil {
		out.Compatible, out.Compatibility = false, ptr("needs_update")
	}
	return out
}

func fbContentToAPI(c *fbContent) *api.FullBackupContent {
	m := map[string]any{"environments": c.Index.Environments, "snapshots": c.Index.Snapshots, "volumes": len(c.Index.Volumes)}
	var secs []map[string]any
	for _, s := range c.Index.Sections {
		secs = append(secs, map[string]any{"id": s.ID, "tenantId": s.Tenant.ID, "tenantName": s.Tenant.Name, "tenantSlug": s.Tenant.Slug,
			"counts": s.Counts})
	}
	if secs == nil {
		secs = []map[string]any{}
	}
	m["sections"] = secs
	if c.Environments() == nil {
		m["environments"] = []any{}
	}
	if c.Index.Snapshots == nil {
		m["snapshots"] = []any{}
	}
	if c.Index.Server != nil {
		m["server"] = c.Index.Server
	}
	out := &api.FullBackupContent{}
	jsonConvert(m, out)
	return out
}

// Environments of the index.
func (c *fbContent) Environments() []fbEnvRef { return c.Index.Environments }

func (h *handlers) fbImportOptions(ctx context.Context, imp *fbImport) *api.FullBackupImportOptions {
	uctx := store.Unscoped(ctx)
	out := &api.FullBackupImportOptions{}
	jsonConvert(map[string]any{"environments": []any{}, "repositories": []any{}, "tenants": []any{}}, out)
	targets := map[string]bool{}
	for _, t := range imp.settings.Tenants {
		targets[t] = true
	}
	envs, _ := h.opts.Store.ListEnvironments(uctx)
	for _, e := range envs {
		if imp.server || targets[e.TenantID] {
			var one api.FullBackupImportOptions
			jsonConvert(map[string]any{"environments": []any{map[string]any{"id": e.ID, "name": e.Name, "tenantId": e.TenantID}}}, &one)
			out.Environments = append(out.Environments, one.Environments...)
		}
	}
	for t := range targets {
		// Without a place that has room one is made on import.
		if _, ok := h.cloudOf(ctx, t); ok && !imp.server && h.fbCloudEnv(ctx, t) == cloudTarget {
			var one api.FullBackupImportOptions
			jsonConvert(map[string]any{"environments": []any{map[string]any{"id": cloudTarget, "name": store.CloudSlotName, "tenantId": t}}}, &one)
			out.Environments = append(out.Environments, one.Environments...)
		}
	}
	repos, _ := h.opts.Store.ListBackupRepositories(uctx)
	repoTenant := h.fbRepoTenants(ctx)
	for _, r := range repos {
		if imp.server || targets[repoTenant[r.ID]] {
			var one api.FullBackupImportOptions
			jsonConvert(map[string]any{"repositories": []any{map[string]any{"id": r.ID, "name": r.Name}}}, &one)
			out.Repositories = append(out.Repositories, one.Repositories...)
		}
	}
	tenants, _ := h.opts.Store.ListTenants(uctx)
	for _, t := range tenants {
		if imp.platform || t.ID == imp.tenant || t.ParentID == imp.tenant {
			var one api.FullBackupImportOptions
			jsonConvert(map[string]any{"tenants": []any{map[string]any{"id": t.ID, "name": t.Name}}}, &one)
			out.Tenants = append(out.Tenants, one.Tenants...)
		}
	}
	return out
}

func (h *handlers) ListFullBackupImports(ctx context.Context, req api.ListFullBackupImportsRequestObject) (api.ListFullBackupImportsResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), fbPermRead)
	if err != nil {
		return nil, err
	}
	runs, err := h.opts.Store.ListFullBackupRuns(store.Unscoped(ctx), c.scope, 50)
	if err != nil {
		return nil, err
	}
	out := api.ListFullBackupImports200JSONResponse{}
	for _, r := range runs {
		ai := h.fbRunToAPI(ctx, r, nil)
		ai.Log = ""
		out = append(out, ai)
	}
	return out, nil
}

var uploadIDRE = regexp.MustCompile(`^[0-9a-f-]{36}$`)

func (h *handlers) CreateFullBackupImport(ctx context.Context, req api.CreateFullBackupImportRequestObject) (api.CreateFullBackupImportResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullImport)
	if err != nil {
		return nil, err
	}
	b := req.Body
	var imp *fbImport
	switch {
	case deref(b.UploadId) != "":
		id := *b.UploadId
		if !uploadIDRE.MatchString(id) {
			return nil, badRequest("uploadId ungültig")
		}
		dir, err := h.fbDir("uploads")
		if err != nil {
			return nil, err
		}
		p := filepath.Join(dir, id+fullbackup.Extension)
		name := id + fullbackup.Extension
		if raw, err := os.ReadFile(p + ".name"); err == nil { //nolint:gosec // path built by the server
			name = string(raw)
			_ = os.Remove(p + ".name")
		}
		if !fileExists(p) {
			return nil, errStatus(404, "not_found", "Hochgeladene Datei nicht gefunden")
		}
		imp, err = h.fbOpenImport(ctx, c.p, c.scope, c.tenant, p, name, true, "")
		if err != nil {
			_ = os.Remove(p)
			return nil, err
		}
	case deref(b.FileId) != "":
		f, err := h.fbFileFor(ctx, c, *b.FileId)
		if err != nil {
			return nil, err
		}
		if f.Scope != c.scope {
			return nil, errStatus(404, "not_found", "Sicherungsdatei nicht gefunden")
		}
		imp, err = h.fbOpenStored(ctx, c, f)
		if err != nil {
			return nil, err
		}
	case deref(b.RepositoryId) != "" && deref(b.SnapshotId) != "":
		if err := h.fbCheckRepo(ctx, c, c.tenant, *b.RepositoryId); err != nil {
			return nil, err
		}
		snap, err := h.opts.Store.GetBackupSnapshot(store.Unscoped(ctx), *b.RepositoryId, *b.SnapshotId)
		if err != nil || len(snap.Paths) != 1 || !strings.HasSuffix(snap.Paths[0], fullbackup.Extension) {
			return nil, badRequest("Snapshot nicht gefunden oder keine .c10backup-Datei")
		}
		f := store.FullBackupFile{Name: filepath.Base(snap.Paths[0]), RepositoryID: *b.RepositoryId, SnapshotID: snap.ID, Location: snap.Paths[0]}
		imp, err = h.fbOpenStored(ctx, c, f)
		if err != nil {
			return nil, err
		}
	default:
		return nil, badRequest("uploadId, fileId oder repositoryId und snapshotId angeben")
	}
	imp.server = c.server
	if c.server {
		imp.platform = true
	}
	return api.CreateFullBackupImport201JSONResponse(h.fbRunToAPI(ctx, imp.run, imp)), nil
}

// fbRunFor returns a run of the scope and its live session, if any.
func (h *handlers) fbRunFor(ctx context.Context, c fbCaller, id string) (store.FullBackupRun, *fbImport, error) {
	h.fb.mu.Lock()
	imp := h.fb.sessions[id]
	h.fb.mu.Unlock()
	if imp != nil && imp.scope == c.scope {
		// While Einspielen runs it holds mu and writes run: then the stored
		// state is used.
		if imp.mu.TryLock() {
			r := imp.run
			imp.mu.Unlock()
			return r, imp, nil
		}
		r, err := h.opts.Store.GetFullBackupRun(store.Unscoped(ctx), id)
		if err != nil {
			return r, nil, errStatus(404, "not_found", "Import nicht gefunden")
		}
		return r, imp, nil
	}
	r, err := h.opts.Store.GetFullBackupRun(store.Unscoped(ctx), id)
	if err != nil || r.Scope != c.scope {
		return r, nil, errStatus(404, "not_found", "Import nicht gefunden")
	}
	return r, nil, nil
}

func (h *handlers) GetFullBackupImport(ctx context.Context, req api.GetFullBackupImportRequestObject) (api.GetFullBackupImportResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), fbPermRead)
	if err != nil {
		return nil, err
	}
	r, imp, err := h.fbRunFor(ctx, c, req.ImportId)
	if err != nil {
		return nil, err
	}
	if imp != nil && imp.mu.TryLock() {
		defer imp.mu.Unlock()
		return api.GetFullBackupImport200JSONResponse(h.fbRunToAPI(ctx, imp.run, imp)), nil
	}
	if imp != nil {
		// Einspielen runs: the stored state is fresh enough.
		if cur, err := h.opts.Store.GetFullBackupRun(store.Unscoped(ctx), req.ImportId); err == nil {
			r = cur
		}
	}
	return api.GetFullBackupImport200JSONResponse(h.fbRunToAPI(ctx, r, nil)), nil
}

func (h *handlers) CancelFullBackupImport(ctx context.Context, req api.CancelFullBackupImportRequestObject) (api.CancelFullBackupImportResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullImport)
	if err != nil {
		return nil, err
	}
	_, imp, err := h.fbRunFor(ctx, c, req.ImportId)
	if err != nil {
		return nil, err
	}
	if imp == nil {
		return api.CancelFullBackupImport204Response{}, nil
	}
	if !imp.mu.TryLock() {
		return nil, errStatus(409, "busy", "Das Einspielen läuft – es lässt sich nicht mehr abbrechen")
	}
	defer imp.mu.Unlock()
	if imp.run.Status == fbRunFile || imp.run.Status == fbRunPreview {
		imp.run.Status = fbRunCanceled
		h.fbSaveRun(ctx, imp)
	}
	h.fb.mu.Lock()
	delete(h.fb.sessions, imp.run.ID)
	h.fb.mu.Unlock()
	imp.close()
	return api.CancelFullBackupImport204Response{}, nil
}

func (h *handlers) fbLockedSession(ctx context.Context, c fbCaller, id string) (*fbImport, error) {
	_, imp, err := h.fbRunFor(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if imp == nil {
		return nil, errStatus(409, "expired", "Der Import ist abgelaufen oder abgeschlossen – bitte die Datei neu öffnen")
	}
	if !imp.mu.TryLock() {
		return nil, errStatus(409, "busy", "Das Einspielen läuft gerade")
	}
	return imp, nil
}

func (h *handlers) UnlockFullBackupImport(ctx context.Context, req api.UnlockFullBackupImportRequestObject) (api.UnlockFullBackupImportResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullImport)
	if err != nil {
		return nil, err
	}
	imp, err := h.fbLockedSession(ctx, c, req.ImportId)
	if err != nil {
		return nil, err
	}
	defer imp.mu.Unlock()
	if err := h.fbUnlock(ctx, imp, req.Body.Secret, false); err != nil {
		var he *httpError
		if errors.As(err, &he) && he.Code == "wrong_secret" {
			h.audit(ctx, auditEntry{Action: "fullbackup.import.unlock", ResourceType: "fullbackup", ResourceID: imp.run.ID,
				ResourceName: imp.run.FileName, Outcome: outcomeDenied, TenantID: c.tenant})
		}
		return nil, err
	}
	if imp.server {
		imp.settings = h.fbServerSettings(ctx, imp)
	}
	if err := h.fbPreview(ctx, imp); err != nil {
		return nil, err
	}
	h.fbSaveRun(ctx, imp)
	return api.UnlockFullBackupImport200JSONResponse(h.fbRunToAPI(ctx, imp.run, imp)), nil
}

// fbValidateSettings keeps the mapping within what the caller may use.
func (h *handlers) fbValidateSettings(ctx context.Context, imp *fbImport, s fbPlanSettings) (fbPlanSettings, error) {
	uctx := store.Unscoped(ctx)
	switch s.Mode {
	case fbModeMissing, fbModeReplace, fbModeCopy:
	default:
		return s, badRequest("mode: missing, replace oder copy")
	}
	if s.Mode != fbModeReplace {
		s.DeleteMissing = false
	}
	cur := imp.settings
	if s.Tenants == nil || imp.server {
		s.Tenants = cur.Tenants
	}
	for sec, t := range s.Tenants {
		if t == "" {
			continue
		}
		if sec == "t0" && !imp.platform && t != imp.tenant {
			return s, errForbidden
		}
		tt, err := h.opts.Store.GetTenant(uctx, t)
		if err != nil {
			return s, badRequest("Mandant nicht gefunden")
		}
		if !imp.platform && tt.ID != imp.tenant && tt.ParentID != imp.tenant {
			return s, errForbidden
		}
	}
	if s.Environments == nil {
		s.Environments = cur.Environments
	}
	envs, _ := h.opts.Store.ListEnvironments(uctx)
	envTenant := map[string]string{}
	for _, e := range envs {
		envTenant[e.ID] = e.TenantID
	}
	allowed := map[string]bool{}
	for _, t := range s.Tenants {
		allowed[t] = true
	}
	for from, to := range s.Environments {
		if to == "" {
			continue
		}
		if to == cloudTarget && !imp.server {
			sec := "t0"
			for _, ref := range imp.content.Index.Environments {
				if ref.ID == from {
					sec = fbSectionOfTenant(imp.content, ref.TenantID)
				}
			}
			if _, ok := h.cloudOf(ctx, s.Tenants[sec]); ok {
				continue
			}
		}
		t, ok := envTenant[to]
		if !ok || (!imp.server && !allowed[t]) {
			return s, badRequest("Host gehört nicht zum Ziel-Mandanten: " + from)
		}
	}
	if s.DataFrom == nil {
		s.DataFrom = cur.DataFrom
	}
	for _, to := range s.DataFrom {
		if to == "" {
			continue
		}
		r, err := h.opts.Store.GetBackupRepository(uctx, to)
		if err != nil || (!imp.server && !allowed[h.fbRepoTenants(ctx)[r.ID]]) {
			return s, badRequest("Backup-Ziel nicht erlaubt")
		}
	}
	if s.Resolutions == nil {
		s.Resolutions = map[string]fbResolution{}
	}
	if s.NotifyUsers == nil {
		s.NotifyUsers = map[string]bool{}
	}
	return s, nil
}

func (h *handlers) PlanFullBackupImport(ctx context.Context, req api.PlanFullBackupImportRequestObject) (api.PlanFullBackupImportResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullImport)
	if err != nil {
		return nil, err
	}
	imp, err := h.fbLockedSession(ctx, c, req.ImportId)
	if err != nil {
		return nil, err
	}
	defer imp.mu.Unlock()
	if imp.content == nil {
		return nil, errStatus(409, "not_unlocked", "Die Datei ist noch nicht entsperrt")
	}
	if imp.run.Status != fbRunPreview {
		return nil, errStatus(409, "wrong_state", "Der Import läuft schon oder ist abgeschlossen")
	}
	var s fbPlanSettings
	jsonConvert(req.Body, &s)
	if req.Body.RestoreData == nil {
		s.RestoreData = imp.settings.RestoreData
	}
	if req.Body.StartStacks == nil {
		s.StartStacks = imp.settings.StartStacks
	}
	s, err = h.fbValidateSettings(ctx, imp, s)
	if err != nil {
		return nil, err
	}
	imp.settings = s
	if err := h.fbPreview(ctx, imp); err != nil {
		return nil, err
	}
	return api.PlanFullBackupImport200JSONResponse(h.fbRunToAPI(ctx, imp.run, imp)), nil
}

func (h *handlers) ApplyFullBackupImport(ctx context.Context, req api.ApplyFullBackupImportRequestObject) (api.ApplyFullBackupImportResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullImport)
	if err != nil {
		return nil, err
	}
	imp, err := h.fbLockedSession(ctx, c, req.ImportId)
	if err != nil {
		return nil, err
	}
	if imp.server && !h.fbFresh(ctx) {
		imp.mu.Unlock()
		return nil, errStatus(409, "not_fresh", "Eine Server-Sicherung wird auf einem laufenden Server pro Mandant eingespielt – "+
			"Server-Einstellungen und Hosts nur auf einem leeren Server (Ersteinrichtung)")
	}
	err = h.fbStartApply(ctx, imp, true)
	out := h.fbRunToAPI(ctx, imp.run, imp)
	imp.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return api.ApplyFullBackupImport202JSONResponse(out), nil
}

func (h *handlers) UndoFullBackupImport(ctx context.Context, req api.UndoFullBackupImportRequestObject) (api.UndoFullBackupImportResponseObject, error) {
	c, err := h.fbCallerFor(ctx, isServerScope(req.Params.Scope), auth.PermBackupFullImport)
	if err != nil {
		return nil, err
	}
	r, _, err := h.fbRunFor(ctx, c, req.ImportId)
	if err != nil {
		return nil, err
	}
	imp, err := h.fbUndo(ctx, c, r)
	if err != nil {
		return nil, err
	}
	return api.UndoFullBackupImport202JSONResponse(h.fbRunToAPI(ctx, imp.run, nil)), nil
}

// fbUndo restores the checkpoint of an import.
func (h *handlers) fbUndo(ctx context.Context, c fbCaller, r store.FullBackupRun) (*fbImport, error) {
	if r.Status != fbRunDone || r.CheckpointID == "" || r.UndoneAt != nil {
		return nil, errStatus(409, "not_undoable", "Dieser Import lässt sich nicht (mehr) rückgängig machen")
	}
	if r.UndoUntil == nil || time.Now().After(*r.UndoUntil) {
		return nil, errStatus(409, "undo_expired", "Rückgängig ging nur 7 Tage lang")
	}
	cp, err := h.opts.Store.GetFullBackupFile(store.Unscoped(ctx), r.CheckpointID)
	if err != nil || cp.LocalPath == "" || !fileExists(cp.LocalPath) {
		return nil, errStatus(410, "gone", "Der Sicherungspunkt ist nicht mehr da")
	}
	imp, err := h.fbOpenImport(ctx, c.p, c.scope, r.TenantID, cp.LocalPath, cp.Name, false, cp.ID)
	if err != nil {
		return nil, err
	}
	imp.mu.Lock()
	defer imp.mu.Unlock()
	imp.run.Kind, imp.undoOf, imp.platform = "undo", r.ID, true
	if err := h.fbUnlock(ctx, imp, "", true); err != nil {
		return nil, err
	}
	s := imp.settings
	s.Mode, s.DeleteMissing, s.RestoreData, s.StartStacks = fbModeReplace, true, false, true
	hosts, err := h.opts.Store.EnvironmentTenants(store.Unscoped(ctx))
	if err != nil {
		return nil, err
	}
	for _, e := range imp.content.Index.Environments {
		if hosts[e.ID] == r.TenantID {
			s.Environments[e.ID] = e.ID
		} else {
			s.Environments[e.ID] = "" // gone or moved since
		}
	}
	s.Tenants = map[string]string{"t0": r.TenantID}
	for _, sec := range imp.content.Sections {
		for cat := range sec.Cats {
			if !slices.Contains(s.Categories, cat) {
				s.Categories = append(s.Categories, cat)
			}
		}
	}
	imp.settings = s
	if err := h.fbPreview(ctx, imp); err != nil {
		return nil, err
	}
	// Whatever the import decided is set back: conflicts take the state of
	// the checkpoint.
	for _, it := range imp.plan.Items {
		if it.Conflict != nil && it.Action == fbActConflict {
			choice := fbChoiceFile
			if it.Conflict.Type == fbConflictTaken {
				choice = fbChoiceSkip
			}
			imp.settings.Resolutions[it.ID] = fbResolution{Choice: choice}
		}
	}
	if err := h.fbPreview(ctx, imp); err != nil {
		return nil, err
	}
	if err := h.fbStartApply(ctx, imp, false); err != nil {
		return nil, err
	}
	return imp, nil
}

// fbFresh reports whether this server is still empty (no user).
func (h *handlers) fbFresh(ctx context.Context) bool {
	if h.opts.Auth == nil {
		return false
	}
	required, err := h.opts.Auth.SetupRequired(ctx)
	return err == nil && required
}

// fbRepoTenants maps backup targets to their tenants.
func (h *handlers) fbRepoTenants(ctx context.Context) map[string]string {
	out := map[string]string{}
	rows, err := h.opts.Store.SelectRows(store.Unscoped(ctx), nil, "backup_repositories", "")
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[r.Str("id")] = r.Str("tenant_id")
	}
	return out
}
