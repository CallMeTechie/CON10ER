package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// Stack groups (0.8.1) bundle stacks and unmanaged Compose projects of a
// tenant for display, e.g. "CON10ER-Plattform" for con10er, con10er-relay
// and con10er-shop. They are only visual: nothing about the stacks changes.
// Scope: a group belongs to the tenant; its members are (host, Compose
// project) pairs of hosts of that tenant, so one group may span hosts.
// Reading needs stack:read (members only on hosts the caller reads),
// changing a membership stack:write on its host, renaming or dissolving a
// group stack:write on every host with a member.

var composeProjectRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

var errStackGroupNotFound = errStatus(http.StatusNotFound, "not_found", "Gruppe nicht gefunden")

// stackGroupName normalises and checks the name of a group.
func stackGroupName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", badRequest("Name der Gruppe fehlt")
	}
	if utf8.RuneCountInString(name) > 64 {
		return "", badRequest("Name der Gruppe: höchstens 64 Zeichen")
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", badRequest("Name der Gruppe enthält Steuerzeichen")
	}
	return name, nil
}

// toAPIStackGroup converts a group with the members the caller may read.
func (h *handlers) toAPIStackGroup(ctx context.Context, p *principal, g store.StackGroup, envNames map[string]string,
	stackIDs map[string]map[string]string) api.StackGroup {
	out := api.StackGroup{Id: g.ID, Name: g.Name, Members: []api.StackGroupMember{}, CreatedBy: nonEmpty(g.CreatedBy)}
	if !g.CreatedAt.IsZero() {
		out.CreatedAt = ptr(g.CreatedAt)
	}
	for _, m := range g.Members {
		if !p.Grants.AllowsEnv(m.EnvironmentID) || !p.Grants.HasEnv(auth.PermStackRead, m.EnvironmentID) {
			continue
		}
		name, ok := envNames[m.EnvironmentID]
		if !ok {
			name = h.envName(ctx, m.EnvironmentID)
			envNames[m.EnvironmentID] = name
		}
		ids, ok := stackIDs[m.EnvironmentID]
		if !ok {
			ids = map[string]string{}
			if list, err := h.opts.Store.ListStacks(ctx, m.EnvironmentID); err == nil {
				for _, s := range list {
					ids[s.Name] = s.ID
				}
			}
			stackIDs[m.EnvironmentID] = ids
		}
		out.Members = append(out.Members, api.StackGroupMember{EnvironmentId: m.EnvironmentID, EnvironmentName: name,
			Project: m.Project, StackId: nonEmpty(ids[m.Project])})
	}
	return out
}

func (h *handlers) ListStackGroups(ctx context.Context, _ api.ListStackGroupsRequestObject) (api.ListStackGroupsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !p.Grants.HasAnyEnv(auth.PermStackRead) {
		return nil, errForbidden
	}
	list, err := h.opts.Store.ListStackGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := api.ListStackGroups200JSONResponse{}
	envNames, stackIDs := map[string]string{}, map[string]map[string]string{}
	for _, g := range list {
		ag := h.toAPIStackGroup(ctx, p, g, envNames, stackIDs)
		// A group whose members are all on hosts the caller cannot read
		// stays hidden.
		if len(ag.Members) == 0 && len(g.Members) > 0 {
			continue
		}
		out = append(out, ag)
	}
	return out, nil
}

// composeProjectExists reports whether the host has a stack or containers
// of the Compose project.
func (h *handlers) composeProjectExists(ctx context.Context, envID, project string) bool {
	if list, err := h.opts.Store.ListStacks(ctx, envID); err == nil {
		for _, s := range list {
			if s.Name == project {
				return true
			}
		}
	}
	cs, err := h.projectContainers(ctx, envID, project)
	return err == nil && len(cs) > 0
}

func (h *handlers) SetStackGroup(ctx context.Context, req api.SetStackGroupRequestObject) (api.SetStackGroupResponseObject, error) {
	p, err := requireEnv(ctx, auth.PermStackWrite, req.EnvId)
	if err != nil {
		return nil, err
	}
	env, err := h.opts.Store.GetEnvironment(ctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	if req.Body == nil {
		return nil, badRequest("Name der Gruppe fehlt")
	}
	name, err := stackGroupName(req.Body.Name)
	if err != nil {
		return nil, err
	}
	if !composeProjectRE.MatchString(req.Project) || !h.composeProjectExists(ctx, env.ID, req.Project) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Stack oder Compose-Projekt nicht gefunden")
	}
	g, prev, err := h.opts.Store.SetStackGroup(ctx, env.TenantID, env.ID, req.Project, name, actorName(ctx), time.Now().UTC())
	if errors.Is(err, store.ErrConflict) {
		return nil, errStatus(http.StatusConflict, "conflict", "Die Gruppe wurde gerade angelegt – bitte noch einmal versuchen")
	}
	if err != nil {
		return nil, err
	}
	details := map[string]any{"group": g.Name, "project": req.Project}
	if prev.ID != "" && prev.ID != g.ID {
		details["previous"] = prev.Name
	}
	if prev.ID != g.ID {
		h.audit(ctx, auditEntry{Action: "stack.group.set", ResourceType: "stack-group", ResourceID: g.ID, ResourceName: g.Name,
			EnvironmentID: env.ID, Outcome: outcomeSuccess, Details: details})
	}
	full, err := h.opts.Store.GetStackGroup(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	return api.SetStackGroup200JSONResponse(h.toAPIStackGroup(ctx, p, full, map[string]string{}, map[string]map[string]string{})), nil
}

func (h *handlers) ClearStackGroup(ctx context.Context, req api.ClearStackGroupRequestObject) (api.ClearStackGroupResponseObject, error) {
	if _, err := requireEnv(ctx, auth.PermStackWrite, req.EnvId); err != nil {
		return nil, err
	}
	if _, err := h.opts.Store.GetEnvironment(ctx, req.EnvId); err != nil {
		return nil, envNotFound(err)
	}
	g, err := h.opts.Store.ClearStackGroup(ctx, req.EnvId, req.Project)
	if isStoreNotFound(err) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Das Projekt ist in keiner Gruppe")
	}
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "stack.group.clear", ResourceType: "stack-group", ResourceID: g.ID, ResourceName: g.Name,
		EnvironmentID: req.EnvId, Outcome: outcomeSuccess, Details: map[string]any{"group": g.Name, "project": req.Project}})
	return api.ClearStackGroup204Response{}, nil
}

// loadStackGroupForChange returns a group if the caller may write stacks on
// every host with a member (and somewhere, for an empty group).
func (h *handlers) loadStackGroupForChange(ctx context.Context, id string) (*principal, store.StackGroup, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, store.StackGroup{}, err
	}
	if !p.Grants.HasAnyEnv(auth.PermStackRead) {
		return nil, store.StackGroup{}, errForbidden
	}
	g, err := h.opts.Store.GetStackGroup(ctx, id)
	if isStoreNotFound(err) {
		return nil, g, errStackGroupNotFound
	}
	if err != nil {
		return nil, g, err
	}
	visible := len(g.Members) == 0
	for _, m := range g.Members {
		if p.Grants.AllowsEnv(m.EnvironmentID) && p.Grants.HasEnv(auth.PermStackRead, m.EnvironmentID) {
			visible = true
		}
	}
	if !visible {
		return nil, g, errStackGroupNotFound
	}
	if !p.Grants.HasAnyEnv(auth.PermStackWrite) {
		return nil, g, errForbidden
	}
	for _, m := range g.Members {
		if !p.Grants.AllowsEnv(m.EnvironmentID) || !p.Grants.HasEnv(auth.PermStackWrite, m.EnvironmentID) {
			return nil, g, errStatus(http.StatusForbidden, "forbidden",
				"Die Gruppe enthält Stacks auf Hosts, auf denen du keine Stacks bearbeiten darfst")
		}
	}
	return p, g, nil
}

func (h *handlers) RenameStackGroup(ctx context.Context, req api.RenameStackGroupRequestObject) (api.RenameStackGroupResponseObject, error) {
	p, g, err := h.loadStackGroupForChange(ctx, req.GroupId)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, badRequest("Name der Gruppe fehlt")
	}
	name, err := stackGroupName(req.Body.Name)
	if err != nil {
		return nil, err
	}
	if name != g.Name {
		if err := h.opts.Store.RenameStackGroup(ctx, g.ID, name); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return nil, errStatus(http.StatusConflict, "conflict", "Eine Gruppe mit diesem Namen gibt es schon")
			}
			if isStoreNotFound(err) {
				return nil, errStackGroupNotFound
			}
			return nil, err
		}
		h.audit(ctx, auditEntry{Action: "stack.group.rename", ResourceType: "stack-group", ResourceID: g.ID, ResourceName: name,
			Outcome: outcomeSuccess, Details: map[string]any{"from": g.Name, "to": name}})
		g.Name = name
	}
	return api.RenameStackGroup200JSONResponse(h.toAPIStackGroup(ctx, p, g, map[string]string{}, map[string]map[string]string{})), nil
}

func (h *handlers) DeleteStackGroup(ctx context.Context, req api.DeleteStackGroupRequestObject) (api.DeleteStackGroupResponseObject, error) {
	_, g, err := h.loadStackGroupForChange(ctx, req.GroupId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteStackGroup(ctx, g.ID); err != nil {
		if isStoreNotFound(err) {
			return nil, errStackGroupNotFound
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "stack.group.delete", ResourceType: "stack-group", ResourceID: g.ID, ResourceName: g.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"members": len(g.Members)}})
	return api.DeleteStackGroup204Response{}, nil
}

// stackGroupRefs maps the Compose projects of a host to their group.
func (h *handlers) stackGroupRefs(ctx context.Context, envID string) map[string]*api.StackGroupRef {
	out := map[string]*api.StackGroupRef{}
	m, err := h.opts.Store.StackGroupsOf(ctx, envID)
	if err != nil {
		return out
	}
	for project, g := range m {
		out[project] = &api.StackGroupRef{Id: g.ID, Name: g.Name}
	}
	return out
}
