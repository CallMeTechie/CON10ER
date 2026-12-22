package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

var errBuiltinLocked = errStatus(http.StatusConflict, "builtin_locked", "Die Berechtigungen der Rolle Administrator können nicht geändert werden")

func (h *handlers) ListPermissions(ctx context.Context, _ api.ListPermissionsRequestObject) (api.ListPermissionsResponseObject, error) {
	if _, err := requireAccount(ctx); err != nil {
		return nil, err
	}
	out := make(api.ListPermissions200JSONResponse, 0, len(auth.Catalog))
	for _, p := range auth.Catalog {
		out = append(out, api.PermissionInfo{Name: p.Name, Description: p.Description, Scope: api.PermissionInfoScope(p.Scope)})
	}
	return out, nil
}

func toAPIRole(r store.RoleDef) api.RoleDefinition {
	perms := slices.Clone(r.Permissions)
	slices.Sort(perms)
	if perms == nil {
		perms = []string{}
	}
	return api.RoleDefinition{Name: r.Name, Description: r.Description, Builtin: r.Builtin, RequireMfa: r.RequireMFA,
		Permissions: perms, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, TenantId: nonEmpty(r.TenantID)}
}

func (h *handlers) ListRoles(ctx context.Context, _ api.ListRolesRequestObject) (api.ListRolesResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	roles, err := h.opts.Store.ListRoles(ctx)
	if err != nil {
		return nil, err
	}
	out := make(api.ListRoles200JSONResponse, 0, len(roles))
	for _, r := range roles {
		out = append(out, toAPIRole(r))
	}
	return out, nil
}

func (h *handlers) GetRole(ctx context.Context, req api.GetRoleRequestObject) (api.GetRoleResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetRole(ctx, req.RoleName)
	if err != nil {
		return nil, roleNotFound(err)
	}
	return api.GetRole200JSONResponse(toAPIRole(r)), nil
}

func roleNotFound(err error) error {
	if isStoreNotFound(err) {
		return errStatus(http.StatusNotFound, "not_found", "Rolle nicht gefunden")
	}
	return err
}

// checkPermissions validates a permission list and makes sure the caller does
// not hand out global rights they do not hold themselves.
func checkPermissions(p *principal, perms []string) ([]string, error) {
	out := make([]string, 0, len(perms))
	for _, perm := range perms {
		perm = strings.TrimSpace(perm)
		if !auth.KnownPermission(perm) {
			return nil, badRequest("Unbekannte Berechtigung: " + truncate(perm, 64))
		}
		if !slices.Contains(out, perm) {
			out = append(out, perm)
		}
	}
	if !p.Grants.CoversIn(out, p.Grants.PlatformAdmin()) {
		return nil, errStatus(http.StatusForbidden, "escalation", "Du kannst keine Berechtigungen vergeben, die du selbst nicht hast")
	}
	slices.Sort(out)
	return out, nil
}

func (h *handlers) CreateRole(ctx context.Context, req api.CreateRoleRequestObject) (api.CreateRoleResponseObject, error) {
	p, err := require(ctx, auth.PermRoleManage)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if !auth.ValidRoleName(b.Name) {
		return nil, badRequest("Der Rollenname darf 1–64 Zeichen haben: Kleinbuchstaben, Ziffern, Punkt, Bindestrich oder Unterstrich")
	}
	perms, err := checkPermissions(p, b.Permissions)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	r := store.RoleDef{Name: b.Name, Description: strings.TrimSpace(deref(b.Description)), RequireMFA: deref(b.RequireMfa),
		Permissions: perms, CreatedAt: now, UpdatedAt: now}
	if err := h.opts.Store.CreateRole(ctx, r); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Eine Rolle mit diesem Namen existiert bereits")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "role.create", ResourceType: "role", ResourceID: r.Name, ResourceName: r.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"permissions": perms, "requireMfa": r.RequireMFA}})
	return api.CreateRole201JSONResponse(toAPIRole(r)), nil
}

func (h *handlers) UpdateRole(ctx context.Context, req api.UpdateRoleRequestObject) (api.UpdateRoleResponseObject, error) {
	p, err := require(ctx, auth.PermRoleManage)
	if err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetRole(ctx, req.RoleName)
	if err != nil {
		return nil, roleNotFound(err)
	}
	if r.TenantID == "" {
		// Built-in roles are shared by every tenant (M35): only platform
		// administrators change them.
		if !p.Grants.PlatformAdmin() {
			return nil, errStatus(http.StatusForbidden, "builtin_platform", "Vordefinierte Rollen gelten in allen Mandanten: nur Plattform-Admins ändern sie")
		}
		ctx = store.Unscoped(ctx)
	}
	b := req.Body
	changes := map[string]any{}
	if b.Description != nil {
		r.Description = strings.TrimSpace(*b.Description)
		changes["description"] = r.Description
	}
	if b.RequireMfa != nil && *b.RequireMfa != r.RequireMFA {
		r.RequireMFA = *b.RequireMfa
		changes["requireMfa"] = r.RequireMFA
	}
	if b.Permissions != nil {
		perms, err := checkPermissions(p, *b.Permissions)
		if err != nil {
			return nil, err
		}
		before := slices.Clone(r.Permissions)
		slices.Sort(before)
		if !slices.Equal(before, perms) {
			if r.Name == auth.RoleAdministrator {
				return nil, errBuiltinLocked
			}
			changes["permissions"] = map[string]any{"from": before, "to": perms}
			r.Permissions = perms
		}
	}
	r.UpdatedAt = time.Now().UTC()
	if err := h.opts.Store.UpdateRole(ctx, r); err != nil {
		return nil, roleNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "role.update", ResourceType: "role", ResourceID: r.Name, ResourceName: r.Name, Outcome: outcomeSuccess, Details: changes})
	return api.UpdateRole200JSONResponse(toAPIRole(r)), nil
}

func (h *handlers) DeleteRole(ctx context.Context, req api.DeleteRoleRequestObject) (api.DeleteRoleResponseObject, error) {
	if _, err := require(ctx, auth.PermRoleManage); err != nil {
		return nil, err
	}
	if auth.IsBuiltinRole(req.RoleName) {
		return nil, errStatus(http.StatusConflict, "builtin_locked", "Vordefinierte Rollen können nicht gelöscht werden")
	}
	if err := h.opts.Store.DeleteRole(ctx, req.RoleName); err != nil {
		if errors.Is(err, store.ErrInUse) {
			return nil, errStatus(http.StatusConflict, "in_use", "Die Rolle ist noch Benutzern oder Bindungen zugewiesen")
		}
		return nil, roleNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "role.delete", ResourceType: "role", ResourceID: req.RoleName, ResourceName: req.RoleName, Outcome: outcomeSuccess})
	return api.DeleteRole204Response{}, nil
}

// Groups.

func validName(n string, what string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || len(n) > 64 || strings.ContainsAny(n, "\x00\n\r\t") {
		return "", badRequest(what + " muss 1–64 Zeichen lang sein")
	}
	return n, nil
}

func (h *handlers) groupDTO(ctx context.Context, g store.Group) (api.Group, error) {
	members, err := h.opts.Store.ListGroupMembers(ctx, g.ID)
	if err != nil {
		return api.Group{}, err
	}
	out := api.Group{Id: g.ID, Name: g.Name, Description: g.Description, CreatedAt: g.CreatedAt, UpdatedAt: g.UpdatedAt,
		Members: make([]api.GroupMember, 0, len(members))}
	for _, m := range members {
		out.Members = append(out.Members, api.GroupMember{UserId: m.UserID, Username: m.Username, DisplayName: m.DisplayName,
			Kind: api.UserKind(m.Kind), AddedAt: m.AddedAt, Source: sourceOrLocal(m.Source)})
	}
	return out, nil
}

func groupNotFound(err error) error {
	if isStoreNotFound(err) {
		return errStatus(http.StatusNotFound, "not_found", "Gruppe nicht gefunden")
	}
	return err
}

func groupConflict(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return errStatus(http.StatusConflict, "conflict", "Eine Gruppe mit diesem Namen existiert bereits")
	}
	return groupNotFound(err)
}

func (h *handlers) ListGroups(ctx context.Context, _ api.ListGroupsRequestObject) (api.ListGroupsResponseObject, error) {
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	groups, err := h.opts.Store.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := make(api.ListGroups200JSONResponse, 0, len(groups))
	for _, g := range groups {
		d, err := h.groupDTO(ctx, g)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func (h *handlers) CreateGroup(ctx context.Context, req api.CreateGroupRequestObject) (api.CreateGroupResponseObject, error) {
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	name, err := validName(req.Body.Name, "Der Gruppenname")
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	g := store.Group{ID: uuid.NewString(), Name: name, Description: strings.TrimSpace(deref(req.Body.Description)), CreatedAt: now, UpdatedAt: now}
	if err := h.opts.Store.CreateGroup(ctx, g); err != nil {
		return nil, groupConflict(err)
	}
	h.audit(ctx, auditEntry{Action: "group.create", ResourceType: "group", ResourceID: g.ID, ResourceName: g.Name, Outcome: outcomeSuccess})
	d, err := h.groupDTO(ctx, g)
	return api.CreateGroup201JSONResponse(d), err
}

func (h *handlers) GetGroup(ctx context.Context, req api.GetGroupRequestObject) (api.GetGroupResponseObject, error) {
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	g, err := h.opts.Store.GetGroup(ctx, req.GroupId)
	if err != nil {
		return nil, groupNotFound(err)
	}
	d, err := h.groupDTO(ctx, g)
	return api.GetGroup200JSONResponse(d), err
}

func (h *handlers) UpdateGroup(ctx context.Context, req api.UpdateGroupRequestObject) (api.UpdateGroupResponseObject, error) {
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	g, err := h.opts.Store.GetGroup(ctx, req.GroupId)
	if err != nil {
		return nil, groupNotFound(err)
	}
	changes := map[string]any{}
	if req.Body.Name != nil {
		name, err := validName(*req.Body.Name, "Der Gruppenname")
		if err != nil {
			return nil, err
		}
		if name != g.Name {
			changes["name"] = map[string]string{"from": g.Name, "to": name}
			g.Name = name
		}
	}
	if req.Body.Description != nil {
		g.Description = strings.TrimSpace(*req.Body.Description)
		changes["description"] = g.Description
	}
	g.UpdatedAt = time.Now().UTC()
	if err := h.opts.Store.UpdateGroup(ctx, g); err != nil {
		return nil, groupConflict(err)
	}
	h.audit(ctx, auditEntry{Action: "group.update", ResourceType: "group", ResourceID: g.ID, ResourceName: g.Name, Outcome: outcomeSuccess, Details: changes})
	d, err := h.groupDTO(ctx, g)
	return api.UpdateGroup200JSONResponse(d), err
}

func (h *handlers) DeleteGroup(ctx context.Context, req api.DeleteGroupRequestObject) (api.DeleteGroupResponseObject, error) {
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	g, err := h.opts.Store.GetGroup(ctx, req.GroupId)
	if err != nil {
		return nil, groupNotFound(err)
	}
	if err := h.opts.Store.DeleteGroup(ctx, g.ID); err != nil {
		return nil, groupNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "group.delete", ResourceType: "group", ResourceID: g.ID, ResourceName: g.Name, Outcome: outcomeSuccess})
	return api.DeleteGroup204Response{}, nil
}

func (h *handlers) AddGroupMember(ctx context.Context, req api.AddGroupMemberRequestObject) (api.AddGroupMemberResponseObject, error) {
	p, err := require(ctx, auth.PermUserManage)
	if err != nil {
		return nil, err
	}
	g, err := h.opts.Store.GetGroup(ctx, req.GroupId)
	if err != nil {
		return nil, groupNotFound(err)
	}
	if err := h.checkGroupCovered(ctx, p.Grants, g.ID); err != nil {
		return nil, err
	}
	u, err := h.opts.Store.GetUser(ctx, req.UserId)
	if isStoreNotFound(err) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Benutzer nicht gefunden")
	}
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.AddGroupMember(ctx, g.ID, u.ID, time.Now().UTC()); err != nil {
		return nil, groupNotFound(err)
	}
	h.audit(ctx, auditEntry{Action: "group.member.add", ResourceType: "group", ResourceID: g.ID, ResourceName: g.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"userId": u.ID, "username": u.Username}})
	d, err := h.groupDTO(ctx, g)
	return api.AddGroupMember200JSONResponse(d), err
}

func (h *handlers) RemoveGroupMember(ctx context.Context, req api.RemoveGroupMemberRequestObject) (api.RemoveGroupMemberResponseObject, error) {
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	g, err := h.opts.Store.GetGroup(ctx, req.GroupId)
	if err != nil {
		return nil, groupNotFound(err)
	}
	if err := h.opts.Store.RemoveGroupMember(ctx, g.ID, req.UserId); err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Benutzer ist kein Mitglied dieser Gruppe")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "group.member.remove", ResourceType: "group", ResourceID: g.ID, ResourceName: g.Name, Outcome: outcomeSuccess,
		Details: map[string]any{"userId": req.UserId}})
	return api.RemoveGroupMember204Response{}, nil
}

// Role bindings.

func sourceOrLocal(s string) api.AssignmentSource {
	if s == "" {
		return store.SourceLocal
	}
	return s
}

// bindingNames resolves subject and environment names for API output.
type bindingNames struct {
	users  map[string]string
	groups map[string]string
	envs   map[string]string
}

func (h *handlers) loadBindingNames(ctx context.Context) (bindingNames, error) {
	n := bindingNames{users: map[string]string{}, groups: map[string]string{}, envs: map[string]string{}}
	users, err := h.opts.Store.ListUsers(ctx, "")
	if err != nil {
		return n, err
	}
	for _, u := range users {
		n.users[u.ID] = u.Username
	}
	groups, err := h.opts.Store.ListGroups(ctx)
	if err != nil {
		return n, err
	}
	for _, g := range groups {
		n.groups[g.ID] = g.Name
	}
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return n, err
	}
	for _, e := range envs {
		n.envs[e.ID] = e.Name
	}
	return n, nil
}

func (n bindingNames) toAPI(b store.RoleBinding) api.RoleBinding {
	out := api.RoleBinding{Id: b.ID, SubjectType: api.SubjectType(b.SubjectType), SubjectId: b.SubjectID, Role: b.Role,
		CreatedAt: b.CreatedAt, CreatedBy: b.CreatedBy, Source: sourceOrLocal(b.Source)}
	if b.SubjectType == store.SubjectGroup {
		out.SubjectName = n.groups[b.SubjectID]
	} else {
		out.SubjectName = n.users[b.SubjectID]
	}
	scope := api.RoleBindingScopeTenant
	switch {
	case b.EnvironmentID != "":
		out.EnvironmentId = ptr(b.EnvironmentID)
		out.EnvironmentName = nonEmpty(n.envs[b.EnvironmentID])
		scope = api.RoleBindingScopeEnvironment
	case b.Global:
		scope = api.RoleBindingScopeGlobal
	}
	out.Scope, out.TenantId = ptr(scope), nonEmpty(b.TenantID)
	return out
}

func (h *handlers) ListRoleBindings(ctx context.Context, req api.ListRoleBindingsRequestObject) (api.ListRoleBindingsResponseObject, error) {
	if _, err := require(ctx, auth.PermRoleManage); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListBindings(ctx, store.BindingFilter{SubjectType: string(deref(req.Params.SubjectType)),
		SubjectID: deref(req.Params.SubjectId), EnvironmentID: deref(req.Params.EnvironmentId)})
	if err != nil {
		return nil, err
	}
	names, err := h.loadBindingNames(ctx)
	if err != nil {
		return nil, err
	}
	out := make(api.ListRoleBindings200JSONResponse, 0, len(list))
	for _, b := range list {
		out = append(out, names.toAPI(b))
	}
	return out, nil
}

func (h *handlers) CreateRoleBinding(ctx context.Context, req api.CreateRoleBindingRequestObject) (api.CreateRoleBindingResponseObject, error) {
	p, err := require(ctx, auth.PermRoleManage)
	if err != nil {
		return nil, err
	}
	b := req.Body
	rb := store.RoleBinding{ID: uuid.NewString(), SubjectType: string(b.SubjectType), SubjectID: b.SubjectId, Role: b.Role,
		EnvironmentID: deref(b.EnvironmentId), CreatedAt: time.Now().UTC(), CreatedBy: p.User.Username}
	// Scope (M35): an environment, the active tenant, or – only for platform
	// administrators – global (every tenant).
	if b.Scope != nil && *b.Scope == api.CreateRoleBindingRequestScopeGlobal && rb.EnvironmentID == "" {
		if !p.Grants.PlatformAdmin() {
			return nil, errStatus(http.StatusForbidden, "forbidden", "Globale Bindungen (alle Mandanten) vergeben nur Plattform-Admins")
		}
		rb.Global = true
	} else if rb.EnvironmentID == "" {
		rb.TenantID = p.Grants.Tenant()
		if rb.TenantID == "" {
			return nil, badRequest("In der Plattform-Ansicht: einen Mandanten wählen oder scope global angeben")
		}
	}
	var subjectName string
	switch b.SubjectType {
	case api.SubjectTypeUser:
		u, err := h.opts.Store.GetUser(ctx, b.SubjectId)
		if err != nil {
			if isStoreNotFound(err) {
				return nil, badRequest("Benutzer nicht gefunden")
			}
			return nil, err
		}
		subjectName = u.Username
	case api.SubjectTypeGroup:
		g, err := h.opts.Store.GetGroup(ctx, b.SubjectId)
		if err != nil {
			if isStoreNotFound(err) {
				return nil, badRequest("Gruppe nicht gefunden")
			}
			return nil, err
		}
		subjectName = g.Name
	default:
		return nil, badRequest("subjectType muss user oder group sein")
	}
	role, err := h.opts.Store.GetRole(ctx, b.Role)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, badRequest("Unbekannte Rolle")
		}
		return nil, err
	}
	if rb.EnvironmentID != "" {
		if _, err := h.opts.Store.GetEnvironment(ctx, rb.EnvironmentID); err != nil {
			if isStoreNotFound(err) {
				return nil, badRequest("Umgebung nicht gefunden")
			}
			return nil, err
		}
		for _, perm := range role.Permissions {
			if auth.PermissionScope(perm) == auth.ScopeEnvironment && !p.Grants.HasEnv(perm, rb.EnvironmentID) {
				return nil, errStatus(http.StatusForbidden, "escalation", "Du kannst keine Berechtigungen vergeben, die du selbst nicht hast")
			}
		}
	} else {
		if slices.ContainsFunc(role.Permissions, func(perm string) bool { return auth.PermissionScope(perm) == auth.ScopeEnvironmentOnly }) {
			return nil, errStatus(http.StatusBadRequest, "global_not_allowed",
				"Rollen mit host:shell können nur für einzelne Umgebungen gebunden werden")
		}
		if !p.Grants.CoversIn(role.Permissions, rb.Global) {
			return nil, errStatus(http.StatusForbidden, "escalation", "Du kannst keine Berechtigungen vergeben, die du selbst nicht hast")
		}
	}
	if err := h.opts.Store.CreateBinding(ctx, rb); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Diese Bindung existiert bereits")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "role.binding.create", ResourceType: "role_binding", ResourceID: rb.ID, ResourceName: rb.Role,
		EnvironmentID: rb.EnvironmentID, Outcome: outcomeSuccess,
		Details: map[string]any{"subjectType": rb.SubjectType, "subjectId": rb.SubjectID, "subject": subjectName, "role": rb.Role}})
	names, err := h.loadBindingNames(ctx)
	if err != nil {
		return nil, err
	}
	return api.CreateRoleBinding201JSONResponse(names.toAPI(rb)), nil
}

func (h *handlers) DeleteRoleBinding(ctx context.Context, req api.DeleteRoleBindingRequestObject) (api.DeleteRoleBindingResponseObject, error) {
	if _, err := require(ctx, auth.PermRoleManage); err != nil {
		return nil, err
	}
	b, err := h.opts.Store.GetBinding(ctx, req.BindingId)
	if err == nil {
		err = h.opts.Store.DeleteBinding(ctx, b.ID)
	}
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Bindung nicht gefunden")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "role.binding.delete", ResourceType: "role_binding", ResourceID: b.ID, ResourceName: b.Role,
		EnvironmentID: b.EnvironmentID, Outcome: outcomeSuccess,
		Details: map[string]any{"subjectType": b.SubjectType, "subjectId": b.SubjectID, "role": b.Role}})
	return api.DeleteRoleBinding204Response{}, nil
}
