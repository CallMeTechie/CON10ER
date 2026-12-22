package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/appcatalog"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/gitsync"
	"github.com/callmetechie/con10er/internal/store"
)

// officialAPISource describes the official catalog.
func (h *handlers) officialAPISource() api.AppCatalogSource {
	h.apps.mu.Lock()
	defer h.apps.mu.Unlock()
	out := api.AppCatalogSource{Id: officialSource, Name: "Offizieller Katalog", Kind: api.AppCatalogSourceKindOfficial, Enabled: true,
		Signature: api.AppCatalogSourceSignatureInvalid, Remote: ptr(h.apps.remote), Editable: false}
	if c := h.apps.official; c != nil {
		out.Name, out.Version, out.AppCount = c.Name, nonEmpty(c.Version), len(c.Apps)
		out.Signature, out.KeyId = api.AppCatalogSourceSignature(c.Verification.State), nonEmpty(c.Verification.KeyID)
		if len(c.Problems) > 0 {
			out.Problems = ptr(append([]string{}, c.Problems...))
		}
		out.FetchedAt = ptr(h.apps.verifiedAt)
	}
	if h.apps.officialErr != nil {
		out.LastError = ptr(h.apps.officialErr.Error())
	}
	if h.opts.Apps.CatalogURL != "" {
		out.Url = ptr(h.opts.Apps.CatalogURL)
		if h.apps.checkedAt != nil {
			out.FetchedAt = h.apps.checkedAt
		}
		if h.apps.remoteErr != "" {
			out.LastError = ptr(h.apps.remoteErr)
		}
	}
	return out
}

func (h *handlers) toAPISource(s store.AppCatalogSource) api.AppCatalogSource {
	out := api.AppCatalogSource{Id: s.ID, Name: s.Name, Kind: api.AppCatalogSourceKindGit, Url: ptr(s.URL), Ref: nonEmpty(s.Ref),
		Path: nonEmpty(s.Path), CredentialId: nonEmpty(s.CredentialID), PublicKey: nonEmpty(s.PublicKey), Enabled: s.Enabled,
		Signature: api.AppCatalogSourceSignatureNone, KeyId: nonEmpty(s.KeyID), Commit: nonEmpty(s.CommitID), FetchedAt: s.FetchedAt,
		LastError: nonEmpty(s.LastError), Editable: true}
	if s.Signature != "" {
		out.Signature = api.AppCatalogSourceSignature(s.Signature)
	}
	if c, err := h.parseSource(s); err == nil && c != nil {
		out.AppCount, out.Version = len(c.Apps), nonEmpty(c.Version)
		if len(c.Problems) > 0 {
			out.Problems = ptr(append([]string{}, c.Problems...))
		}
	}
	return out
}

func (h *handlers) ListAppCatalogSources(ctx context.Context, _ api.ListAppCatalogSourcesRequestObject) (api.ListAppCatalogSourcesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	out := api.AppCatalogSourceList{Sources: []api.AppCatalogSource{h.officialAPISource()},
		GitAllowed: h.requireGitCatalogs() == nil}
	srcs, err := h.opts.Store.ListAppCatalogSources(ctx)
	if err != nil {
		return nil, err
	}
	canEdit := p.Grants.Has(auth.PermGitManage)
	for _, s := range srcs {
		as := h.toAPISource(s)
		as.Editable = canEdit
		out.Sources = append(out.Sources, as)
	}
	return api.ListAppCatalogSources200JSONResponse(out), nil
}

// applySourceInput validates the input into s.
func (h *handlers) applySourceInput(ctx context.Context, s *store.AppCatalogSource, b api.AppCatalogSourceInput) error {
	s.Name = strings.TrimSpace(b.Name)
	if s.Name == "" || len(s.Name) > 80 {
		return badRequest("Name: 1 bis 80 Zeichen")
	}
	s.URL = strings.TrimSpace(b.Url)
	if err := gitsync.ValidateURL(s.URL, h.opts.GitAllowFile); err != nil {
		return badRequest("Repository-URL: " + err.Error())
	}
	s.Ref = strings.TrimSpace(deref(b.Ref))
	if s.Ref != "" && !validBranch(s.Ref) {
		return badRequest("Ungültiger Branch oder Tag")
	}
	s.Path = strings.Trim(strings.TrimSpace(deref(b.Path)), "/")
	if s.Path != "" {
		clean, err := gitsync.CleanPath(s.Path)
		if err != nil {
			return badRequest("Pfad: " + err.Error())
		}
		s.Path = clean
	}
	s.CredentialID = strings.TrimSpace(deref(b.CredentialId))
	if s.CredentialID != "" {
		// Only credentials of the tenant exist for the caller.
		if _, err := h.opts.Store.GetGitCredential(ctx, s.CredentialID); err != nil {
			return badRequest("Git-Zugangsdaten nicht gefunden")
		}
	}
	s.PublicKey = strings.TrimSpace(deref(b.PublicKey))
	if s.PublicKey != "" {
		k, err := appcatalog.ParsePublicKey(s.PublicKey)
		if err != nil {
			return badRequest(err.Error())
		}
		s.PublicKey = appcatalog.FormatPublicKey(k)
	}
	s.Enabled = b.Enabled == nil || *b.Enabled
	return nil
}

// fetchSource reads a Git catalog and records the result. A catalog that
// does not load (e.g. a wrong signature) is not used; the last good files
// stay.
func (h *handlers) fetchSource(ctx context.Context, s store.AppCatalogSource) (store.AppCatalogSource, error) {
	now := time.Now().UTC()
	rec := store.AppCatalogSource{FetchedAt: &now}
	err := func() error {
		src, err := h.catalogGitSource(ctx, s)
		if err != nil {
			return err
		}
		src.Group = s.TenantID
		res, files, err := gitsync.FetchTree(ctx, src, s.Path, gitsync.TreeLimits{MaxFiles: appcatalog.MaxFiles, MaxTotal: appcatalog.MaxTotalSize},
			appcatalog.IsCatalogFile)
		if err != nil {
			return err
		}
		c, err := appcatalog.Load(files, sourceOptions(s))
		if err != nil {
			if errors.Is(err, appcatalog.ErrSignatureInvalid) || errors.Is(err, appcatalog.ErrUnknownKey) || errors.Is(err, appcatalog.ErrManifest) ||
				errors.Is(err, appcatalog.ErrSignatureMissing) {
				rec.Signature = string(api.AppCatalogSourceSignatureInvalid)
			}
			return err
		}
		raw, err := json.Marshal(appcatalog.StringFiles(files))
		if err != nil {
			return err
		}
		rec.Files, rec.CommitID, rec.Signature, rec.KeyID = string(raw), res.Commit, c.Verification.State, c.Verification.KeyID
		return nil
	}()
	if err != nil {
		rec.Files = ""
		rec.LastError = truncate(errMessage(gitError(err)), 1000)
	}
	if rerr := h.opts.Store.RecordAppCatalogFetch(ctx, s.ID, rec); rerr != nil {
		return s, rerr
	}
	cur, gerr := h.opts.Store.GetAppCatalogSource(ctx, s.ID)
	if gerr != nil {
		return s, gerr
	}
	return cur, err
}

func (h *handlers) CreateAppCatalogSource(ctx context.Context, req api.CreateAppCatalogSourceRequestObject) (api.CreateAppCatalogSourceResponseObject, error) {
	p, err := requireAppSources(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.requireGitCatalogs(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	s := store.AppCatalogSource{ID: uuid.NewString(), CreatedBy: p.User.Username, CreatedAt: now, UpdatedBy: p.User.Username, UpdatedAt: now}
	if err := h.applySourceInput(ctx, &s, *req.Body); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateAppCatalogSource(ctx, s); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Ein Katalog mit diesem Namen existiert bereits")
		}
		return nil, err
	}
	cur, ferr := h.fetchSource(ctx, s)
	h.audit(ctx, auditEntry{Action: "app.catalog.create", ResourceType: "app_catalog", ResourceID: s.ID, ResourceName: s.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"url": s.URL, "ref": s.Ref, "path": s.Path, "signed": s.PublicKey != "",
			"read": ferr == nil}})
	return api.CreateAppCatalogSource201JSONResponse(h.toAPISource(cur)), nil
}

func (h *handlers) UpdateAppCatalogSource(ctx context.Context, req api.UpdateAppCatalogSourceRequestObject) (api.UpdateAppCatalogSourceResponseObject, error) {
	p, err := requireAppSources(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.requireGitCatalogs(); err != nil {
		return nil, err
	}
	s, err := h.opts.Store.GetAppCatalogSource(ctx, req.SourceId)
	if err != nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Katalog nicht gefunden")
	}
	if err := h.applySourceInput(ctx, &s, *req.Body); err != nil {
		return nil, err
	}
	s.UpdatedBy, s.UpdatedAt = p.User.Username, time.Now().UTC()
	if err := h.opts.Store.UpdateAppCatalogSource(ctx, s); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Ein Katalog mit diesem Namen existiert bereits")
		}
		return nil, err
	}
	cur := s
	if s.Enabled {
		cur, _ = h.fetchSource(ctx, s)
	}
	h.audit(ctx, auditEntry{Action: "app.catalog.update", ResourceType: "app_catalog", ResourceID: s.ID, ResourceName: s.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"url": s.URL, "ref": s.Ref, "path": s.Path, "signed": s.PublicKey != "",
			"enabled": s.Enabled}})
	return api.UpdateAppCatalogSource200JSONResponse(h.toAPISource(cur)), nil
}

func (h *handlers) DeleteAppCatalogSource(ctx context.Context, req api.DeleteAppCatalogSourceRequestObject) (api.DeleteAppCatalogSourceResponseObject, error) {
	if _, err := requireAppSources(ctx); err != nil {
		return nil, err
	}
	s, err := h.opts.Store.GetAppCatalogSource(ctx, req.SourceId)
	if err != nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Katalog nicht gefunden")
	}
	if err := h.opts.Store.DeleteAppCatalogSource(ctx, s.ID); err != nil {
		return nil, err
	}
	h.apps.mu.Lock()
	delete(h.apps.parsed, s.ID)
	h.apps.mu.Unlock()
	h.audit(ctx, auditEntry{Action: "app.catalog.delete", ResourceType: "app_catalog", ResourceID: s.ID, ResourceName: s.Name,
		Outcome: outcomeSuccess})
	return api.DeleteAppCatalogSource204Response{}, nil
}

func (h *handlers) RefreshAppCatalogSource(ctx context.Context, req api.RefreshAppCatalogSourceRequestObject) (api.RefreshAppCatalogSourceResponseObject, error) {
	if req.SourceId == officialSource {
		p, err := require(ctx, auth.PermSettingsManage)
		if err != nil {
			return nil, err
		}
		if !p.Grants.PlatformAdmin() {
			return nil, errStatus(http.StatusForbidden, "forbidden", "Den offiziellen Katalog aktualisieren nur Plattform-Admins")
		}
		if h.opts.Apps.CatalogURL == "" {
			return nil, errStatus(http.StatusConflict, "no_catalog_url",
				"Der offizielle Katalog kommt mit CON10ER; für Aktualisierungen dazwischen CON10ER_APP_CATALOG_URL setzen")
		}
		err = h.refreshOfficial(ctx)
		h.audit(ctx, auditEntry{Action: "app.catalog.refresh", ResourceType: "app_catalog", ResourceID: officialSource,
			ResourceName: "Offizieller Katalog", Outcome: outcomeOf(err)})
		return api.RefreshAppCatalogSource200JSONResponse(h.officialAPISource()), nil
	}
	if _, err := requireAppSources(ctx); err != nil {
		return nil, err
	}
	if err := h.requireGitCatalogs(); err != nil {
		return nil, err
	}
	s, err := h.opts.Store.GetAppCatalogSource(ctx, req.SourceId)
	if err != nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Katalog nicht gefunden")
	}
	cur, ferr := h.fetchSource(ctx, s)
	h.audit(ctx, auditEntry{Action: "app.catalog.refresh", ResourceType: "app_catalog", ResourceID: s.ID, ResourceName: s.Name,
		Outcome: outcomeOf(ferr)})
	return api.RefreshAppCatalogSource200JSONResponse(h.toAPISource(cur)), nil
}

func outcomeOf(err error) string {
	if err != nil {
		return "failure"
	}
	return outcomeSuccess
}
