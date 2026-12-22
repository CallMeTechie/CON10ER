package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/appcatalog"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// appUpdate is a new template version rendered for an installed stack.
type appUpdate struct {
	tpl      *appcatalog.Template
	rendered appcatalog.Rendered
	preview  api.StackAppUpdatePreview
	ok       bool
}

// renderUpdate renders the template version of the catalog with the
// stored values; existing secrets stay.
func (h *handlers) renderUpdate(ctx context.Context, s store.Stack, e store.Environment, inst store.AppInstall, t *appcatalog.Template) (appUpdate, error) {
	u := appUpdate{tpl: t}
	stored := map[string]string{}
	_ = json.Unmarshal([]byte(inst.Params), &stored)
	values := map[string]string{}
	for k, v := range stored {
		if p, ok := t.Param(k); ok && p.Visible() && !p.Secret() {
			values[k] = v
		}
	}
	keep := map[string]bool{}
	secrets, err := h.opts.Store.ListStackSecrets(ctx, s.ID)
	if err != nil {
		return u, err
	}
	for _, sec := range secrets {
		keep[sec.Name] = true
	}
	u.preview = api.StackAppUpdatePreview{ToVersion: t.AppVersion, ToTemplate: t.Version, CurrentCompose: s.DraftCompose, CurrentEnv: s.DraftEnv,
		Edited: composeHash(s.DraftCompose) != inst.ComposeHash, NewSecrets: []string{}}
	u.rendered, err = t.Render(appcatalog.Input{Values: values, Keep: keep, Domain: inst.Domain, Stack: s.Name, Cloud: isSlot(e)})
	if err != nil {
		var fe *appcatalog.FieldError
		msg := err.Error()
		ap := api.AppProblem{Message: msg}
		if errors.As(err, &fe) {
			ap.Param, ap.Message = ptr(fe.Param), fe.Param+": "+fe.Message
		}
		u.preview.Problems = &[]api.AppProblem{ap}
		return u, nil
	}
	u.preview.NewCompose, u.preview.NewEnv = u.rendered.Compose, u.rendered.Env
	u.preview.NewSecrets = sortedKeysOf(u.rendered.Secrets)
	u.ok = true
	return u, nil
}

func (h *handlers) GetStackApp(ctx context.Context, req api.GetStackAppRequestObject) (api.GetStackAppResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, e, err := h.loadStack(ctx, auth.PermStackRead, req.StackId)
	if err != nil {
		return nil, err
	}
	inst, err := h.opts.Store.GetAppInstall(ctx, s.ID)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Dieser Stack wurde nicht aus einer App-Vorlage installiert")
		}
		return nil, err
	}
	out := api.StackApp{StackId: s.ID, SourceId: inst.SourceID, SourceName: inst.SourceID, AppId: inst.AppID, AppName: inst.AppID,
		Icon: api.AppIcon{Text: strings.ToUpper(inst.AppID[:min(2, len(inst.AppID))]), Color: "gray"}, TemplateVersion: inst.TemplateVersion,
		AppVersion: inst.AppVersion, Domain: nonEmpty(inst.Domain), InstalledAt: inst.InstalledAt, InstalledBy: inst.InstalledBy,
		Available: ptr(false)}
	c, t, err := h.findApp(ctx, inst.SourceID, inst.AppID)
	if err != nil {
		return api.GetStackApp200JSONResponse(out), nil //nolint:nilerr // the template left its catalog: no update
	}
	out.SourceName, out.AppName, out.Available = c.name, t.Name, ptr(true)
	out.Icon = appIcon(c.id, t)
	if t.Version > inst.TemplateVersion {
		u, err := h.renderUpdate(ctx, s, e, inst, t)
		if err != nil {
			return nil, err
		}
		out.Update = &u.preview
	}
	return api.GetStackApp200JSONResponse(out), nil
}

func (h *handlers) UpdateStackApp(ctx context.Context, req api.UpdateStackAppRequestObject) (api.UpdateStackAppResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	s, e, err := h.loadStack(ctx, auth.PermStackWrite, req.StackId)
	if err != nil {
		return nil, err
	}
	deploy := req.Body == nil || req.Body.Deploy == nil || *req.Body.Deploy
	if deploy {
		if _, err := requireEnv(ctx, auth.PermStackDeploy, e.ID); err != nil {
			return nil, err
		}
	}
	inst, err := h.opts.Store.GetAppInstall(ctx, s.ID)
	if err != nil {
		return nil, errStatus(http.StatusNotFound, "not_found", "Dieser Stack wurde nicht aus einer App-Vorlage installiert")
	}
	c, t, err := h.findApp(ctx, inst.SourceID, inst.AppID)
	if err != nil {
		return nil, err
	}
	if err := h.sourceUsable(c); err != nil {
		return nil, err
	}
	if t.Version <= inst.TemplateVersion {
		return nil, errStatus(http.StatusConflict, "up_to_date", "Der Stack nutzt bereits die neueste Version der Vorlage")
	}
	u, err := h.renderUpdate(ctx, s, e, inst, t)
	if err != nil {
		return nil, err
	}
	if !u.ok {
		return nil, errStatus(http.StatusUnprocessableEntity, "invalid_values", (*u.preview.Problems)[0].Message)
	}
	if len(u.rendered.Secrets) > 0 && h.opts.Secrets == nil {
		return nil, errStatus(http.StatusNotImplemented, "secrets_unavailable", "Kein Schlüssel für Secrets konfiguriert")
	}
	now := time.Now()
	v, err := h.opts.Store.SaveStackDraft(ctx, s.ID, u.rendered.Compose, u.rendered.Env, s.DraftVersion, p.User.Username, now)
	if errors.Is(err, store.ErrVersionConflict) {
		return nil, errStatus(http.StatusConflict, "draft_conflict", "Der Entwurf wurde gerade geändert – bitte neu laden")
	}
	if err != nil {
		return nil, err
	}
	for _, name := range sortedKeysOf(u.rendered.Secrets) {
		if err := h.opts.Store.SetStackSecret(ctx, store.StackSecret{StackID: s.ID, Name: name,
			Value: h.opts.Secrets.Seal([]byte(u.rendered.Secrets[name]), s.ID+"/"+name), UpdatedAt: now, UpdatedBy: p.User.Username}); err != nil {
			return nil, err
		}
	}
	params, _ := json.Marshal(u.rendered.Values)
	from := inst.AppVersion
	inst.TemplateVersion, inst.AppVersion, inst.Params, inst.ComposeHash = t.Version, t.AppVersion, string(params), composeHash(u.rendered.Compose)
	inst.UpdatedBy, inst.UpdatedAt = p.User.Username, now
	if err := h.opts.Store.PutAppInstall(ctx, inst); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "app.update", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: e.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"app": t.ID, "from": from, "to": t.AppVersion, "templateVersion": t.Version,
			"edited": u.preview.Edited, "newSecrets": u.preview.NewSecrets, "deploy": deploy}})
	out := api.StackAppUpdateResult{StackId: s.ID, DraftVersion: int(v), TemplateVersion: t.Version}
	if !deploy {
		return api.UpdateStackApp200JSONResponse(out), nil
	}
	cur, err := h.opts.Store.GetStack(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	comment := strings.TrimSpace(deref(req.Body.Comment))
	if comment == "" {
		comment = fmt.Sprintf("Vorlage %s: %s → %s", t.Name, from, t.AppVersion)
	}
	op, approval, err := h.deployOrFile(ctx, cur, e, comment)
	if err != nil {
		return nil, err
	}
	out.Operation = op
	if approval != "" {
		out.ApprovalId = ptr(approval)
	}
	return api.UpdateStackApp200JSONResponse(out), nil
}

func (h *handlers) ListAppUpdates(ctx context.Context, _ api.ListAppUpdatesRequestObject) (api.ListAppUpdatesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	out := api.AppUpdateList{Updates: []api.AppUpdate{}}
	list, err := h.opts.Store.ListAppInstalls(ctx)
	if err != nil {
		return nil, err
	}
	for _, inst := range list {
		s, err := h.opts.Store.GetStack(ctx, inst.StackID)
		if err != nil || !p.Grants.AllowsEnv(s.EnvironmentID) || !p.Grants.HasEnv(auth.PermStackRead, s.EnvironmentID) {
			continue
		}
		_, t, err := h.findApp(ctx, inst.SourceID, inst.AppID)
		if err != nil || t.Version <= inst.TemplateVersion {
			continue
		}
		out.Updates = append(out.Updates, api.AppUpdate{StackId: s.ID, StackName: s.Name, EnvironmentId: s.EnvironmentID,
			EnvironmentName: h.envName(ctx, s.EnvironmentID), SourceId: inst.SourceID, AppId: t.ID, AppName: t.Name, FromVersion: inst.AppVersion,
			ToVersion: t.AppVersion, FromTemplate: inst.TemplateVersion, ToTemplate: t.Version})
	}
	return api.ListAppUpdates200JSONResponse(out), nil
}
