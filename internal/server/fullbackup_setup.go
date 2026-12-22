package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/fullbackup"
	"github.com/callmetechie/con10er/internal/store"
)

// Plain HTTP endpoints (uploads up to 5 GB and downloads are streamed) and
// the restore of a fresh server from a server backup.

// fbMaxUpload is the largest file the browser may upload.
var fbMaxUpload int64 = 5 << 30

func (h *handlers) fullBackupRoutes(r chi.Router) {
	r.Post("/full-backups/uploads", h.fbUploadHandler)
	r.Get("/full-backups/files/{fileId}/download", h.fbDownloadHandler)
	r.Post("/setup/restore/upload", h.fbSetupUploadHandler)
}

// fbReceive streams a request body to a new file in uploads/.
func (h *handlers) fbReceive(w http.ResponseWriter, r *http.Request) {
	dir, err := h.fbDir("uploads")
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "Upload-Verzeichnis fehlt")
		return
	}
	if r.ContentLength > fbMaxUpload {
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large",
			"Im Browser gehen Dateien bis 5 GB. Größere Dateien auf ein Backup-Ziel legen und von dort einspielen.")
		return
	}
	id := uuid.NewString()
	p := filepath.Join(dir, id+fullbackup.Extension)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // path built by the server
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "Datei konnte nicht angelegt werden")
		return
	}
	n, err := io.Copy(f, io.LimitReader(r.Body, fbMaxUpload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || n > fbMaxUpload {
		_ = os.Remove(p)
		if n > fbMaxUpload {
			writeError(w, r, http.StatusRequestEntityTooLarge, "too_large",
				"Im Browser gehen Dateien bis 5 GB. Größere Dateien auf ein Backup-Ziel legen und von dort einspielen.")
			return
		}
		writeError(w, r, http.StatusBadRequest, "upload_failed", "Upload abgebrochen")
		return
	}
	name := strings.TrimSpace(filepath.Base(r.Header.Get("X-File-Name")))
	if name == "" || name == "." || len(name) > 200 || strings.ContainsAny(name, "\x00\r\n") {
		name = id + fullbackup.Extension
	}
	_ = os.WriteFile(p+".name", []byte(name), 0o600)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"uploadId": id, "name": name, "size": n})
}

func (h *handlers) fbUploadHandler(w http.ResponseWriter, r *http.Request) {
	if _, err := h.fbCallerFor(r.Context(), r.URL.Query().Get("scope") == "server", auth.PermBackupFullImport); err != nil {
		h.writeHTTPError(w, r, err)
		return
	}
	h.fbReceive(w, r)
}

func (h *handlers) fbSetupUploadHandler(w http.ResponseWriter, r *http.Request) {
	if !h.fbFresh(r.Context()) || !h.opts.Auth.CheckSetupToken(r.Header.Get("X-Setup-Token")) {
		writeError(w, r, http.StatusForbidden, "bad_setup_token", "Setup-Token ungültig oder der Server ist schon eingerichtet")
		return
	}
	h.fbReceive(w, r)
}

func (h *handlers) fbDownloadHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, err := h.fbCallerFor(ctx, false, auth.PermBackupFullExport)
	if err != nil {
		h.writeHTTPError(w, r, err)
		return
	}
	f, err := h.fbFileFor(ctx, c, chi.URLParam(r, "fileId"))
	if err != nil {
		h.writeHTTPError(w, r, err)
		return
	}
	if f.Status != store.FullBackupOK {
		writeError(w, r, http.StatusConflict, "not_ready", "Die Datei ist (noch) nicht fertig")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", contentDisposition(f.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if f.LocalPath != "" && fileExists(f.LocalPath) {
		fh, err := os.Open(f.LocalPath)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal", "Datei nicht lesbar")
			return
		}
		defer func() { _ = fh.Close() }()
		if st, err := fh.Stat(); err == nil {
			http.ServeContent(w, r, f.Name, st.ModTime(), fh)
		}
	} else if f.SnapshotID != "" {
		if err := h.fbFetch(store.Unscoped(ctx), f, w); err != nil {
			h.log.WarnContext(ctx, "streaming a full backup from its target failed", "error", err, "file", f.ID)
			return
		}
	} else {
		writeError(w, r, http.StatusGone, "gone", "Die Datei liegt nicht mehr hier")
		return
	}
	h.audit(ctx, auditEntry{Action: "fullbackup.download", ResourceType: "fullbackup", ResourceID: f.ID, ResourceName: f.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"kind": f.Kind, "size": f.Size}, TenantID: f.TenantID})
}

// writeHTTPError writes an error of a strict handler from a plain handler.
func (h *handlers) writeHTTPError(w http.ResponseWriter, r *http.Request, err error) {
	var he *httpError
	if errors.As(err, &he) {
		writeError(w, r, he.Status, he.Code, he.Message)
		return
	}
	h.log.ErrorContext(r.Context(), "request failed", "error", err)
	writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
}

// ---- fresh server ----

func (h *handlers) fbSetupGuard(token *string, needFresh bool) error {
	if h.opts.Auth == nil {
		return errForbidden
	}
	if needFresh && !h.fbFresh(context.Background()) {
		return errStatus(http.StatusConflict, "setup_done", "Der Server ist schon eingerichtet")
	}
	if !h.opts.Auth.CheckSetupToken(deref(token)) {
		return errStatus(http.StatusForbidden, "bad_setup_token", "Setup-Token ungültig")
	}
	return nil
}

func (h *handlers) OpenSetupRestore(ctx context.Context, req api.OpenSetupRestoreRequestObject) (api.OpenSetupRestoreResponseObject, error) {
	if err := h.fbSetupGuard(req.Params.XSetupToken, true); err != nil {
		return nil, err
	}
	id := req.Body.UploadId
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
		return nil, errStatus(http.StatusNotFound, "not_found", "Hochgeladene Datei nicht gefunden")
	}
	imp, err := h.fbOpenImport(ctx, nil, store.FullBackupServerScope, store.DefaultTenantID, p, name, true, "")
	if err != nil {
		_ = os.Remove(p)
		return nil, err
	}
	imp.server, imp.platform, imp.userName = true, true, "setup"
	imp.run.Kind, imp.run.CreatedBy = "server_import", "setup"
	if err := h.fbCheckFile(imp); err != nil {
		out := h.fbRunToAPI(ctx, imp.run, imp)
		return api.OpenSetupRestore201JSONResponse(out), nil
	}
	return api.OpenSetupRestore201JSONResponse(h.fbRunToAPI(ctx, imp.run, imp)), nil
}

func (h *handlers) fbSetupSession(id string) (*fbImport, error) {
	return h.fbSession(id, store.FullBackupServerScope)
}

func (h *handlers) GetSetupRestore(ctx context.Context, req api.GetSetupRestoreRequestObject) (api.GetSetupRestoreResponseObject, error) {
	// During and after the restore the setup token is gone: then a platform
	// administrator's session (the accounts of the backup) may look.
	if err := h.fbSetupGuard(req.Params.XSetupToken, false); err != nil {
		if _, perr := requirePlatform(ctx); perr != nil {
			h.fb.mu.Lock()
			tok, ok := h.fb.setupRuns[req.ImportId]
			h.fb.mu.Unlock()
			if !ok || tok == "" || tok != deref(req.Params.XSetupToken) {
				return nil, err
			}
		}
	}
	h.fb.mu.Lock()
	imp := h.fb.sessions[req.ImportId]
	h.fb.mu.Unlock()
	if imp == nil {
		r, err := h.opts.Store.GetFullBackupRun(store.Unscoped(ctx), req.ImportId)
		if err != nil || r.Scope != store.FullBackupServerScope {
			return nil, errStatus(http.StatusNotFound, "not_found", "Wiederherstellung nicht gefunden")
		}
		return api.GetSetupRestore200JSONResponse(h.fbRunToAPI(ctx, r, nil)), nil
	}
	if imp.mu.TryLock() {
		defer imp.mu.Unlock()
		return api.GetSetupRestore200JSONResponse(h.fbRunToAPI(ctx, imp.run, imp)), nil
	}
	r, err := h.opts.Store.GetFullBackupRun(store.Unscoped(ctx), req.ImportId)
	if err != nil {
		return nil, err
	}
	return api.GetSetupRestore200JSONResponse(h.fbRunToAPI(ctx, r, nil)), nil
}

func (h *handlers) UnlockSetupRestore(ctx context.Context, req api.UnlockSetupRestoreRequestObject) (api.UnlockSetupRestoreResponseObject, error) {
	if err := h.fbSetupGuard(req.Params.XSetupToken, true); err != nil {
		return nil, err
	}
	imp, err := h.fbSetupSession(req.ImportId)
	if err != nil {
		return nil, err
	}
	if !imp.mu.TryLock() {
		return nil, errStatus(http.StatusConflict, "busy", "Die Wiederherstellung läuft")
	}
	defer imp.mu.Unlock()
	if err := h.fbUnlock(ctx, imp, req.Body.Secret, false); err != nil {
		return nil, err
	}
	imp.settings = h.fbServerSettings(ctx, imp)
	if err := h.fbPreview(ctx, imp); err != nil {
		return nil, err
	}
	h.fbSaveRun(ctx, imp)
	return api.UnlockSetupRestore200JSONResponse(h.fbRunToAPI(ctx, imp.run, imp)), nil
}

func (h *handlers) ApplySetupRestore(ctx context.Context, req api.ApplySetupRestoreRequestObject) (api.ApplySetupRestoreResponseObject, error) {
	if err := h.fbSetupGuard(req.Params.XSetupToken, true); err != nil {
		return nil, err
	}
	imp, err := h.fbSetupSession(req.ImportId)
	if err != nil {
		return nil, err
	}
	if !imp.mu.TryLock() {
		return nil, errStatus(http.StatusConflict, "busy", "Die Wiederherstellung läuft")
	}
	if imp.content == nil {
		imp.mu.Unlock()
		return nil, errStatus(http.StatusConflict, "not_unlocked", "Die Datei ist noch nicht entsperrt")
	}
	imp.settings.RestoreData = req.Body.RestoreData == nil || *req.Body.RestoreData
	if deref(req.Body.DryRun) {
		err := h.fbPreview(ctx, imp)
		out := h.fbRunToAPI(ctx, imp.run, imp)
		imp.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return api.ApplySetupRestore202JSONResponse(out), nil
	}
	imp.setupToken = deref(req.Params.XSetupToken)
	h.fb.mu.Lock()
	h.fb.setupRuns[imp.run.ID] = imp.setupToken
	h.fb.mu.Unlock()
	err = h.fbStartApply(ctx, imp, false)
	out := h.fbRunToAPI(ctx, imp.run, imp)
	imp.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return api.ApplySetupRestore202JSONResponse(out), nil
}

// fbServerSettings maps a server backup 1:1: tenants and hosts keep their
// IDs; the local host of the file becomes this server's local host.
func (h *handlers) fbServerSettings(ctx context.Context, imp *fbImport) fbPlanSettings {
	s := imp.settings
	s.Mode, s.StartStacks = fbModeReplace, true
	s.Tenants, s.Environments, s.DataFrom = map[string]string{}, map[string]string{}, map[string]string{}
	for _, sec := range imp.content.Sections {
		s.Tenants[sec.ID] = sec.Tenant.ID
	}
	local := ""
	if envs, err := h.opts.Store.ListHosts(store.Unscoped(ctx)); err == nil {
		for _, e := range envs {
			if e.Kind == store.EnvironmentLocal {
				local = e.ID
			}
		}
	}
	for _, e := range imp.content.Index.Environments {
		s.Environments[e.ID] = e.ID
		if e.Kind == store.EnvironmentLocal && local != "" {
			s.Environments[e.ID] = local
		}
	}
	for _, r := range imp.content.Index.Snapshots {
		s.DataFrom[r.RepositoryID] = r.RepositoryID
	}
	if s.Resolutions == nil {
		s.Resolutions = map[string]fbResolution{}
	}
	if s.NotifyUsers == nil {
		s.NotifyUsers = map[string]bool{}
	}
	// Nobody needs a mail that their account moved with the server.
	for _, sec := range imp.content.Sections {
		for _, r := range sec.Cats[fbCatUsers].rows("users") {
			s.NotifyUsers[sec.ID+"/users/"+strings.ToLower(r.Str("username"))] = false
		}
	}
	return s
}

// fbServerBefore writes tenants, hosts and server settings (fresh server
// only; on a running server only the tenants missing here are created).
func (h *handlers) fbServerBefore(ctx context.Context, imp *fbImport, st *fbStep) error {
	srv := imp.content.Server
	if srv == nil {
		return errors.New("die Datei enthält keinen Server-Teil")
	}
	if !h.fbFresh(ctx) {
		// Running server: create missing tenants, leave the rest alone.
		for _, r := range srv.Tables["tenants"] {
			if _, err := h.opts.Store.GetTenant(store.Unscoped(ctx), r.Str("id")); err == nil {
				continue
			}
			if _, err := h.opts.Store.InsertRow(store.Unscoped(ctx), nil, "tenants", r); err != nil {
				return err
			}
		}
		imp.report.Notes = append(imp.report.Notes, fbNote{Level: "info", Code: "server_settings_skipped"})
		st.Status = "warn"
		return nil
	}
	if err := h.fbRestoreServerTables(ctx, srv, "early", imp.plan.remap); err != nil {
		return err
	}
	st.Detail = map[string]any{"tenants": len(srv.Tables["tenants"]), "hosts": len(srv.Tables["environments"]),
		"settings": len(srv.Tables["settings"])}
	imp.logf("ok      server  %d Mandanten · %d Hosts · %d Einstellungen", len(srv.Tables["tenants"]), len(srv.Tables["environments"]),
		len(srv.Tables["settings"]))
	return nil
}

// fbServerAfter writes what needs the users (platform bindings, group
// mappings) and ends the setup.
func (h *handlers) fbServerAfter(ctx context.Context, imp *fbImport) error {
	srv := imp.content.Server
	if srv == nil {
		return nil
	}
	if imp.setupToken == "" && !h.fbFresh(ctx) {
		return nil
	}
	if err := h.fbRestoreServerTables(ctx, srv, "late", imp.plan.remap); err != nil {
		return err
	}
	if h.opts.Auth != nil {
		if err := h.opts.Auth.EnsureRoles(ctx); err != nil {
			return err
		}
		h.opts.Auth.FinishSetup()
	}
	h.startCloudSlots()
	return nil
}

// fbServerReport adds what to do after the move: DNS of every domain,
// agents that join again, the licence.
func (h *handlers) fbServerReport(ctx context.Context, imp *fbImport) {
	srv := imp.content.Server
	if srv == nil {
		return
	}
	old := srv.Info
	newV4, newV6 := "", ""
	if h.dns != nil {
		v4, v6 := h.publicIPs(ctx, false)
		if v4.IsValid() {
			newV4 = v4.String()
		}
		if v6.IsValid() {
			newV6 = v6.String()
		}
	}
	var expected []string
	for _, a := range []string{newV4, newV6} {
		if a != "" {
			expected = append(expected, a)
		}
	}
	imp.report.DNS = fbCheckDNS(ctx, old.Domains, expected)
	pending := 0
	for _, c := range imp.report.DNS {
		if !c.OK {
			pending++
		}
	}
	if old.IPv4 != "" && newV4 != "" && old.IPv4 != newV4 {
		imp.report.Notes = append(imp.report.Notes, fbNote{Level: "warn", Code: "new_ip",
			Args: map[string]any{"old": old.IPv4, "new": newV4, "domains": len(old.Domains), "pending": pending}})
	}
	imp.report.Notes = append(imp.report.Notes, fbNote{Level: "info", Code: "certificates_reissued", Args: map[string]any{"domains": len(old.Domains)}})
	if old.Licensed {
		imp.report.Notes = append(imp.report.Notes, fbNote{Level: "warn", Code: "license_reactivate"})
	}
	for _, e := range old.Hosts {
		if e.Kind != store.EnvironmentAgent {
			continue
		}
		join := fbHostJoin{EnvID: e.ID, Name: e.Name}
		if h.opts.Hub != nil {
			if env, err := h.opts.Store.GetEnvironment(store.Unscoped(ctx), e.ID); err == nil {
				if _, _, cmd, err := h.agentJoinCommand(store.Unscoped(ctx), env, env.Runtime == "podman"); err == nil {
					join.Command = cmd
				}
			}
		}
		imp.report.Hosts = append(imp.report.Hosts, join)
	}
	if len(imp.report.Hosts) > 0 {
		imp.report.Notes = append(imp.report.Notes, fbNote{Level: "warn", Code: "agents_rejoin", Args: map[string]any{"hosts": len(imp.report.Hosts)}})
	}
	imp.logf("server  wiederhergestellt  %d Domains · %d Agenten verbinden neu", len(old.Domains), len(imp.report.Hosts))
	_ = time.Now
}
