package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/callmetechie/con10er/catalog"
	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/appcatalog"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/gitsync"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// App templates (M33): the official catalog is embedded and signed; it
// can be replaced by a newer signed version from CON10ER_APP_CATALOG_URL.
// Tenants add catalogs from Git (Pro). An installation is a normal stack.

// AppOptions configures the app catalogs.
type AppOptions struct {
	// CatalogURL serves a newer official catalog as JSON bundle
	// (scripts/sign-catalog bundle); empty uses the embedded one only.
	CatalogURL string
	HTTP       *http.Client
	// Keys replace the official keys (tests).
	Keys []ed25519.PublicKey
	// Files replace the embedded catalog (tests).
	Files map[string][]byte
	// Interval of the background refresh (default 6 h; negative disables).
	Interval time.Duration
}

// officialSource is the id of the official catalog.
const officialSource = "official"

const settingOfficialCatalog = "apps.official_catalog"

type appState struct {
	mu sync.Mutex
	// official is the catalog in use (embedded or from the URL).
	official    *appcatalog.Catalog
	officialErr error
	remote      bool
	checkedAt   *time.Time
	remoteErr   string
	// verifiedAt is when the signature of the catalog in use was checked.
	verifiedAt time.Time
	// parsed caches Git catalogs by source id.
	parsed map[string]parsedSource
}

type parsedSource struct {
	key string // fetched_at + commit: reparse when it changes
	cat *appcatalog.Catalog
	err error
}

// loadedCatalog is a catalog a tenant can install from.
type loadedCatalog struct {
	id     string
	name   string
	cat    *appcatalog.Catalog
	signed bool
	src    *store.AppCatalogSource
}

func (h *handlers) appKeys() []ed25519.PublicKey {
	if len(h.opts.Apps.Keys) > 0 {
		return h.opts.Apps.Keys
	}
	return appcatalog.Official()
}

// initApps loads the embedded catalog and, if one was stored, the newer
// one from the URL.
func (h *handlers) initApps() {
	h.apps = &appState{parsed: map[string]parsedSource{}, verifiedAt: time.Now().UTC()}
	files := h.opts.Apps.Files
	if files == nil {
		var err error
		if files, err = appcatalog.ReadFS(catalog.Files, "."); err != nil {
			h.apps.officialErr = err
			return
		}
	}
	c, err := appcatalog.Load(files, appcatalog.Options{Keys: h.appKeys(), RequireSignature: true})
	h.apps.official, h.apps.officialErr = c, err
	if err != nil {
		h.log.Error("official app catalog", "err", err)
	}
	if h.opts.Store == nil || h.opts.Apps.CatalogURL == "" {
		return
	}
	if raw, err := h.opts.Store.GetSetting(context.Background(), settingOfficialCatalog); err == nil && raw != "" {
		var b appcatalog.Bundle
		if json.Unmarshal([]byte(raw), &b) == nil {
			if rc, err := appcatalog.Load(appcatalog.ByteFiles(b.Files), appcatalog.Options{Keys: h.appKeys(), RequireSignature: true}); err == nil &&
				(c == nil || appcatalog.CompareVersions(rc.Version, c.Version) > 0) {
				h.apps.official, h.apps.officialErr, h.apps.remote = rc, nil, true
			}
		}
	}
}

// startApps refreshes the official catalog from its URL and the Git
// catalogs in the background.
func (h *handlers) startApps() {
	iv := h.opts.Apps.Interval
	if iv == 0 {
		iv = 6 * time.Hour
	}
	if iv < 0 || h.opts.Store == nil || h.opts.JobsDisabled {
		return
	}
	ctx := withActor(h.bg, actor{Type: "system", Name: "apps"})
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		t := time.NewTimer(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if h.opts.Apps.CatalogURL != "" {
				if err := h.refreshOfficial(ctx); err != nil {
					h.log.Warn("official app catalog refresh", "err", err)
				}
			}
			if srcs, err := h.opts.Store.ListAppCatalogSources(store.Unscoped(ctx)); err == nil {
				for _, s := range srcs {
					if s.Enabled {
						_, _ = h.fetchSource(store.WithTenant(ctx, s.TenantID), s)
					}
				}
			}
			t.Reset(iv)
		}
	}()
}

// refreshOfficial fetches the bundle from the URL; a valid, newer catalog
// replaces the one in use.
func (h *handlers) refreshOfficial(ctx context.Context) error {
	now := time.Now().UTC()
	err := func() error {
		cl := h.opts.Apps.HTTP
		if cl == nil {
			cl = &http.Client{Timeout: 30 * time.Second}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.opts.Apps.CatalogURL, nil)
		if err != nil {
			return err
		}
		res, err := cl.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("der Server antwortet mit HTTP %d", res.StatusCode)
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, appcatalog.MaxTotalSize*2))
		if err != nil {
			return err
		}
		var b appcatalog.Bundle
		if err := json.Unmarshal(raw, &b); err != nil {
			return fmt.Errorf("kein Katalog-Bündel: %w", err)
		}
		c, err := appcatalog.Load(appcatalog.ByteFiles(b.Files), appcatalog.Options{Keys: h.appKeys(), RequireSignature: true})
		if err != nil {
			return err
		}
		h.apps.mu.Lock()
		cur := h.apps.official
		newer := cur == nil || appcatalog.CompareVersions(c.Version, cur.Version) > 0
		if newer {
			h.apps.official, h.apps.officialErr, h.apps.remote = c, nil, true
			h.apps.verifiedAt = time.Now().UTC()
		}
		h.apps.mu.Unlock()
		if newer && h.opts.Store != nil {
			return h.opts.Store.SetSetting(ctx, settingOfficialCatalog, string(raw))
		}
		return nil
	}()
	h.apps.mu.Lock()
	h.apps.checkedAt = &now
	h.apps.remoteErr = ""
	if err != nil {
		h.apps.remoteErr = truncate(err.Error(), 500)
	}
	h.apps.mu.Unlock()
	return err
}

// parseSource returns the parsed catalog of a Git source (cached).
func (h *handlers) parseSource(s store.AppCatalogSource) (*appcatalog.Catalog, error) {
	key := s.CommitID
	if s.FetchedAt != nil {
		key += s.FetchedAt.String()
	}
	h.apps.mu.Lock()
	p, ok := h.apps.parsed[s.ID]
	h.apps.mu.Unlock()
	if ok && p.key == key {
		return p.cat, p.err
	}
	var c *appcatalog.Catalog
	var err error
	if s.Files == "" {
		err = errors.New("noch nicht gelesen")
	} else {
		var files map[string]string
		if err = json.Unmarshal([]byte(s.Files), &files); err == nil {
			c, err = appcatalog.Load(appcatalog.ByteFiles(files), sourceOptions(s))
		}
	}
	h.apps.mu.Lock()
	h.apps.parsed[s.ID] = parsedSource{key: key, cat: c, err: err}
	h.apps.mu.Unlock()
	return c, err
}

func sourceOptions(s store.AppCatalogSource) appcatalog.Options {
	o := appcatalog.Options{}
	if s.PublicKey != "" {
		if k, err := appcatalog.ParsePublicKey(s.PublicKey); err == nil {
			o.Keys, o.RequireSignature = []ed25519.PublicKey{k}, true
		}
	}
	return o
}

// appCatalogs returns the catalogs of the tenant of ctx, official first.
func (h *handlers) appCatalogs(ctx context.Context) []loadedCatalog {
	var out []loadedCatalog
	h.apps.mu.Lock()
	off := h.apps.official
	h.apps.mu.Unlock()
	if off != nil {
		out = append(out, loadedCatalog{id: officialSource, name: off.Name, cat: off, signed: off.Verification.State == appcatalog.Signed})
	}
	if h.opts.Store == nil {
		return out
	}
	srcs, err := h.opts.Store.ListAppCatalogSources(ctx)
	if err != nil {
		return out
	}
	for i := range srcs {
		s := srcs[i]
		if !s.Enabled {
			continue
		}
		c, err := h.parseSource(s)
		if err != nil || c == nil {
			continue
		}
		out = append(out, loadedCatalog{id: s.ID, name: s.Name, cat: c, signed: c.Verification.State == appcatalog.Signed, src: &s})
	}
	return out
}

// findApp returns a template of a catalog of the tenant.
func (h *handlers) findApp(ctx context.Context, sourceID, appID string) (loadedCatalog, *appcatalog.Template, error) {
	if sourceID == "" {
		sourceID = officialSource
	}
	for _, c := range h.appCatalogs(ctx) {
		if c.id != sourceID {
			continue
		}
		if t, ok := c.cat.App(appID); ok {
			return c, t, nil
		}
	}
	return loadedCatalog{}, nil, errStatus(http.StatusNotFound, "not_found", "App-Vorlage nicht gefunden")
}

func appText(t appcatalog.Text) api.AppText { return api.AppText{De: t.DE, En: t.EN} }

func optText(t appcatalog.Text) *api.AppText {
	if t.DE == "" && t.EN == "" {
		return nil
	}
	return ptr(appText(t))
}

func (h *handlers) appSummary(c loadedCatalog, t *appcatalog.Template, installed int) api.AppSummary {
	s := api.AppSummary{Id: t.ID, SourceId: c.id, SourceName: c.name, Name: t.Name, Description: appText(t.Description),
		Category: api.AppCategory(t.Category), Icon: appIcon(c.id, t), AppVersion: t.AppVersion,
		TemplateVersion: t.Version, Homepage: nonEmpty(t.Homepage), License: nonEmpty(t.License), Installed: installed, Signed: c.signed}
	if len(t.Keywords) > 0 {
		s.Keywords = ptr(slices.Clone(t.Keywords))
	}
	return s
}

// appIcon is the icon of a template; with a checked logo it carries the
// URL of GET /apps/{appId}/logo (versioned by the hash of the logo, so the
// browser may cache it).
func appIcon(sourceID string, t *appcatalog.Template) api.AppIcon {
	icon := api.AppIcon{Text: t.Icon.Text, Color: t.Icon.Color}
	if len(t.Logo) > 0 {
		sum := sha256.Sum256(t.Logo)
		u := "/api/v1/apps/" + url.PathEscape(t.ID) + "/logo?v=" + hex.EncodeToString(sum[:6])
		if sourceID != officialSource {
			u += "&sourceId=" + url.QueryEscape(sourceID)
		}
		icon.LogoUrl = &u
	}
	return icon
}

// GetAppLogo returns the checked logo of a template. Logos are shown as
// <img> only; the API's CSP (default-src 'none') applies as well.
func (h *handlers) GetAppLogo(ctx context.Context, req api.GetAppLogoRequestObject) (api.GetAppLogoResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	_, t, err := h.findApp(ctx, deref(req.Params.SourceId), req.AppId)
	if err != nil {
		return nil, err
	}
	if len(t.Logo) == 0 {
		return nil, errStatus(http.StatusNotFound, "not_found", "Die Vorlage hat kein Logo")
	}
	return api.GetAppLogo200ImagesvgXmlResponse{Body: bytes.NewReader(t.Logo), ContentLength: int64(len(t.Logo)),
		Headers: api.GetAppLogo200ResponseHeaders{CacheControl: ptr("private, max-age=86400")}}, nil
}

// installCounts counts the stacks of the tenant per source/app.
func (h *handlers) installCounts(ctx context.Context) map[string]int {
	out := map[string]int{}
	if h.opts.Store == nil {
		return out
	}
	list, err := h.opts.Store.ListAppInstalls(ctx)
	if err != nil {
		return out
	}
	for _, a := range list {
		out[a.SourceID+"/"+a.AppID]++
	}
	return out
}

func (h *handlers) ListApps(ctx context.Context, req api.ListAppsRequestObject) (api.ListAppsResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(deref(req.Params.Q)))
	counts := h.installCounts(ctx)
	out := api.AppList{Apps: []api.AppSummary{}, Categories: []string{}}
	seen := map[string]bool{}
	customer, ownHosts, err := h.cloudCustomer(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range h.appCatalogs(ctx) {
		if src := deref(req.Params.SourceId); src != "" && src != c.id {
			continue
		}
		for _, t := range c.cat.Apps {
			if cat := deref(req.Params.Category); cat != "" && cat != t.Category {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(t.Name+" "+t.Description.DE+" "+t.Description.EN+" "+t.ID+" "+strings.Join(t.Keywords, " ")), q) {
				continue
			}
			if _, no := t.CloudReason(); no && customer && !ownHosts {
				continue
			}
			seen[t.Category] = true
			s := h.appSummary(c, t, counts[c.id+"/"+t.ID])
			if customer {
				s.Cloud = appCloud(t)
			}
			out.Apps = append(out.Apps, s)
		}
	}
	for _, cat := range appcatalog.Categories {
		if seen[cat] {
			out.Categories = append(out.Categories, cat)
		}
	}
	return api.ListApps200JSONResponse(out), nil
}

// cloudCustomer reports whether the active tenant is a customer of CON10ER
// Cloud, and whether it has hosts of its own or may connect some.
func (h *handlers) cloudCustomer(ctx context.Context) (customer, ownHosts bool, err error) {
	c, ok := h.activeCloud(ctx)
	if !ok || !h.opts.Cloud.Enabled {
		return false, true, nil
	}
	if cloudFeatures(c.Plan).OwnHosts {
		return true, true, nil
	}
	u, err := h.opts.Store.CloudUsageOf(store.Unscoped(ctx), c.TenantID)
	return true, u.Hosts > 0, err
}

func appCloud(t *appcatalog.Template) *api.AppCloud {
	reason, no := t.CloudReason()
	return &api.AppCloud{Supported: !no, Reason: optText(reason)}
}

// compatible reports whether this version of CON10ER is at least
// minVersion; pre-releases of a version (0.4.0-dev) count as that version.
func compatible(minVersion string) bool {
	v := strings.TrimPrefix(version.Version, "v")
	// Builds without release metadata (go run, tests) carry the version of
	// the last release in the source.
	if minVersion == "" || v == "" || version.Commit == "unknown" || !strings.ContainsAny(v[:1], "0123456789") {
		return true
	}
	core, _, _ := strings.Cut(v, "-")
	return appcatalog.CompareVersions(core, minVersion) >= 0
}

func toAPIHooks(hs []appcatalog.Hook) []api.AppHook {
	out := make([]api.AppHook, 0, len(hs))
	for _, hk := range hs {
		out = append(out, api.AppHook{Service: hk.Service, When: api.AppHookWhen(hk.When), Command: hk.Command, Note: optText(hk.Note)})
	}
	return out
}

func (h *handlers) GetApp(ctx context.Context, req api.GetAppRequestObject) (api.GetAppResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	c, t, err := h.findApp(ctx, deref(req.Params.SourceId), req.AppId)
	if err != nil {
		return nil, err
	}
	s := h.appSummary(c, t, h.installCounts(ctx)[c.id+"/"+t.ID])
	out := api.AppDetail{Id: s.Id, SourceId: s.SourceId, SourceName: s.SourceName, Name: s.Name, Description: s.Description,
		Category: s.Category, Icon: s.Icon, AppVersion: s.AppVersion, TemplateVersion: s.TemplateVersion, Homepage: s.Homepage,
		License: s.License, Installed: s.Installed, Signed: s.Signed, Keywords: s.Keywords, Details: optText(t.Details), StackName: t.StackName,
		Parameters: []api.AppParameter{}, Services: t.Services(), Compose: t.Compose, DomainRoutes: []api.AppDomainRoute{},
		InternalServices: append([]string{}, t.Domain.Internal...), TcpServices: append([]string{}, t.Domain.TCP...),
		BackupVolumes: append([]string{}, t.Backup.Volumes...), BackupHooks: toAPIHooks(t.Backup.Hooks),
		BackupRetention: api.AppRetention{Daily: t.Backup.Retention.Daily, Weekly: t.Backup.Retention.Weekly, Monthly: t.Backup.Retention.Monthly},
		BackupSchedule:  backupSchedule(t), BackupNote: optText(t.Backup.Note),
		Resources: api.AppResources{MemoryMB: t.Resources.MemoryMB, Cpus: t.Resources.CPUs, DiskGB: t.Resources.DiskGB,
			Note: optText(t.Resources.Note)}, MinCon10er: nonEmpty(t.MinCon10er), Compatible: compatible(t.MinCon10er)}
	customer, _, err := h.cloudCustomer(ctx)
	if err != nil {
		return nil, err
	}
	if customer {
		out.Cloud = appCloud(t)
	}
	for _, p := range t.Parameters {
		if !p.Visible() {
			continue
		}
		ap := api.AppParameter{Name: p.Name, Type: api.AppParameterType(p.Type), Label: appText(p.Label), Description: optText(p.Description),
			Group: api.AppParameterGroup(p.Group), Default: nonEmpty(p.Default), Required: p.Required, Pattern: nonEmpty(p.Pattern),
			Min: p.Min, Max: p.Max, ShowOnce: p.ShowOnce, Service: nonEmpty(p.Service), Port: ptrIf(p.Port)}
		if p.Type == appcatalog.TypeHostPort {
			ap.Protocol = ptr(api.AppParameterProtocol(p.Protocol))
		}
		if p.Optional {
			ap.Optional = ptr(true)
		} else if p.Type == appcatalog.TypePassword {
			ap.Length = ptr(p.Generate.Length)
		}
		if customer {
			ap.CloudHidden = ptr(p.CloudHidden())
		}
		if len(p.Options) > 0 {
			opts := make([]api.AppOption, 0, len(p.Options))
			for _, o := range p.Options {
				opts = append(opts, api.AppOption{Value: o.Value, Label: appText(o.Label)})
			}
			ap.Options = &opts
		}
		out.Parameters = append(out.Parameters, ap)
	}
	if len(t.Notes) > 0 {
		notes := make([]api.AppNote, 0, len(t.Notes))
		for _, n := range t.Notes {
			notes = append(notes, api.AppNote{Level: api.AppNoteLevel(n.Level), Text: appText(n.Text), Handbook: nonEmpty(n.Handbook)})
		}
		out.Notes = &notes
	}
	for _, r := range t.Domain.Routes {
		out.DomainRoutes = append(out.DomainRoutes, api.AppDomainRoute{Service: r.Service, Port: r.Port, Path: nonEmpty(r.Path),
			Login: api.AppDomainRouteLogin(loginOf(r)), Note: optText(r.Note)})
	}
	return api.GetApp200JSONResponse(out), nil
}

func loginOf(r appcatalog.DomainRoute) string {
	if r.Login == "" {
		return appcatalog.LoginOptional
	}
	return r.Login
}

func backupSchedule(t *appcatalog.Template) string {
	if t.Backup.Schedule != "" {
		return t.Backup.Schedule
	}
	return "0 2 * * *"
}

func composeHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// requireGitCatalogs refuses changes to catalogs from Git without the licence.
func (h *handlers) requireGitCatalogs() error { return h.requireFeature(license.AppCatalogGit) }

// requireAppSources checks the permission for catalog sources.
func requireAppSources(ctx context.Context) (*principal, error) {
	return require(ctx, auth.PermGitManage)
}

// sourceUsable refuses installing from a Git catalog without the licence
// (existing catalogs stay visible).
func (h *handlers) sourceUsable(c loadedCatalog) error {
	if c.id == officialSource {
		return nil
	}
	return h.requireGitCatalogs()
}

// sortedKeysOf returns the keys of a map in order.
func sortedKeysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// newGitSource builds what gitsync needs for a catalog source.
func (h *handlers) catalogGitSource(ctx context.Context, s store.AppCatalogSource) (gitsync.Source, error) {
	return h.gitSource(ctx, store.StackGit{RepoURL: s.URL, Ref: s.Ref, CredentialID: s.CredentialID})
}

// appInstallSecrets marks entered passwords of app_install as secret
// (values.<NAME> of password parameters; entered values only).
func appInstallSecrets(args map[string]any) []string {
	vals, _ := args["values"].(map[string]any)
	if len(vals) == 0 {
		return nil
	}
	appID, _ := args["appId"].(string)
	sourceID, _ := args["sourceId"].(string)
	var t *appcatalog.Template
	if sourceID == "" || sourceID == officialSource {
		if files, err := appcatalog.ReadFS(catalog.Files, "."); err == nil {
			if c, err := appcatalog.Load(files, appcatalog.Options{}); err == nil {
				t, _ = c.App(appID)
			}
		}
	}
	var out []string
	for k := range vals {
		// Without the template every value could be a password: hide all.
		if t == nil {
			out = append(out, "values."+k)
			continue
		}
		if p, ok := t.Param(k); ok && p.Secret() {
			out = append(out, "values."+k)
		}
	}
	slices.Sort(out)
	return out
}
