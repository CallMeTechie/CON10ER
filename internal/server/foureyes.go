package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// Four-eyes approvals (0.4.0): off by default everywhere. An administrator
// of a tenant switches rules on (Freigaben → Vier-Augen-Regeln); then a person
// allowed to grant four-eyes approvals (users.can_approve, set in the user
// profile) has to approve, never the requester. The feature is part of the
// Pro edition (licence value four_eyes): without it the rules stay off.

// Internal tools of four-eyes requests: a person asked for something a rule
// guards; the tool does it after the approval.
const (
	toolFourEyesDeploy  = "four_eyes_deploy"
	toolFourEyesRestore = "four_eyes_restore"
	toolHostTerminal    = "host_terminal_unlock"
	toolFourEyesAction  = "four_eyes_stack_action"
)

// hostTerminalGrant is how long an approved host terminal may be opened.
const hostTerminalGrant = time.Hour

// fourEyesRule returns the rule of area in the tenant of ctx (or of the
// host) when it is on and covers the host.
func (h *handlers) fourEyesRule(ctx context.Context, area, envID string) (store.ApprovalRule, bool) {
	// Rules that are on keep applying when the licence lapses (a safety
	// control never switches itself off); the licence only gates switching on.
	if h.opts.Store == nil {
		return store.ApprovalRule{}, false
	}
	tenant, ok := store.TenantFrom(ctx)
	if envID != "" {
		if e, err := h.opts.Store.GetEnvironment(store.Unscoped(ctx), envID); err == nil {
			tenant, ok = e.TenantID, true
		}
	}
	if !ok {
		tenant = store.DefaultTenantID
	}
	r, err := h.opts.Store.GetApprovalRule(ctx, tenant, area)
	if err != nil || !r.Enabled {
		return r, false
	}
	if area != store.RuleDeploy || (len(r.Hosts) == 0 && len(r.Tags) == 0) {
		return r, true
	}
	if slices.Contains(r.Hosts, envID) {
		return r, true
	}
	if len(r.Tags) > 0 && envID != "" {
		hl, err := h.opts.Store.GetHostLabels(store.Unscoped(ctx), envID)
		if err == nil && slices.ContainsFunc(hl.Labels, func(l string) bool { return slices.Contains(r.Tags, l) }) {
			return r, true
		}
	}
	return r, false
}

// fourEyesRuleAny returns the rule of area for the tenant of ctx or the
// host when it is on, whatever hosts it covers.
func (h *handlers) fourEyesRuleAny(ctx context.Context, area, envID string) (store.ApprovalRule, bool) {
	tenant, ok := store.TenantFrom(ctx)
	if envID != "" {
		if e, err := h.opts.Store.GetEnvironment(store.Unscoped(ctx), envID); err == nil {
			tenant, ok = e.TenantID, true
		}
	}
	if !ok {
		tenant = store.DefaultTenantID
	}
	r, err := h.opts.Store.GetApprovalRule(ctx, tenant, area)
	return r, err == nil && r.Enabled
}

// approvedByFourEyes reports whether ctx runs a plan that four eyes approved.
func approvedByFourEyes(ctx context.Context) bool {
	a, ok := assistantFrom(ctx)
	return ok && a.ApprovalID != "" && a.FourEyes
}

// errFourEyes answers a direct request that a rule guards: the request was
// filed for approval instead.
func errFourEyes(approvalID string) error {
	return errStatus(http.StatusConflict, "four_eyes_required",
		"Vier-Augen-Freigabe nötig: Dein Antrag wartet jetzt unter Freigaben auf eine zweite Person (/approvals/"+approvalID+").")
}

// fileFourEyes turns a guarded request into a four-eyes request with one
// step and returns the error that tells the caller.
func (h *handlers) fileFourEyes(ctx context.Context, title, toolName string, args any) error {
	a, err := h.fourEyesRequest(ctx, title, toolName, args)
	if err != nil {
		return err
	}
	return errFourEyes(a.Id)
}

// fourEyesRequest files a four-eyes request with one step in the name of
// the principal of ctx.
func (h *handlers) fourEyesRequest(ctx context.Context, title, toolName string, args any) (api.ApprovalRequest, error) {
	p, err := require(ctx, "")
	if err != nil {
		return api.ApprovalRequest{}, err
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return api.ApprovalRequest{}, err
	}
	return h.proposePlan(ctx, p, planInput{title: title, connection: connAPI, steps: []stepInput{{tool: toolName, args: raw}}})
}

// planFourEyes decides whether a new plan needs four eyes and under which rule.
func (h *handlers) planFourEyes(ctx context.Context, kind, level string, cfg assistantConfig, steps []planStep) (bool, string) {
	for _, s := range steps {
		switch s.Tool {
		case toolHostTerminal:
			return true, store.RuleHostTerminal
		case toolFourEyesDeploy, toolFourEyesAction, "stack_deploy", "stack_redeploy", toolDomainsApply, toolDomainsCompose, toolDomainsVerify:
			if !stepDeploys(s) {
				continue
			}
			if _, on := h.fourEyesRule(ctx, store.RuleDeploy, s.EnvironmentID); on {
				return true, store.RuleDeploy
			}
		case toolFourEyesRestore, "backup_restore":
			if _, on := h.fourEyesRule(ctx, store.RuleBackupRestore, s.EnvironmentID); on {
				return true, store.RuleBackupRestore
			}
		}
	}
	for _, s := range steps {
		if h.vaultFourEyes(ctx, s) {
			return true, store.RuleVaultWrite
		}
	}
	if kind == "assistant" && cfg.Levels[level] == modeFourEyes {
		return true, store.RuleAssistantCritical
	}
	return false, ""
}

// stepDeploys reports whether a step of the deploy rule deploys a stack:
// domains_apply unless "deploy": false, domains_verify only when it rolls
// back on a failed test.
func stepDeploys(s planStep) bool {
	var a struct {
		Deploy           *bool `json:"deploy"`
		RollbackRevision int64 `json:"rollbackRevision"`
	}
	switch s.Tool {
	case toolDomainsApply:
		_ = json.Unmarshal(s.Arguments, &a)
		return a.Deploy == nil || *a.Deploy
	case toolDomainsVerify:
		_ = json.Unmarshal(s.Arguments, &a)
		return a.RollbackRevision > 0
	}
	return true
}

// fourEyesRequired is the number of approvals a four-eyes request needs:
// one other person when a person asked (directly or in the chat), two
// people when the assistant asked on its own (MCP, API), as before 0.4.0.
func fourEyesRequired(kind, connection string) int {
	if kind == "assistant" && connection != connChat {
		return 2
	}
	return 1
}

// ListApprovalRules returns the four-eyes rules of the active tenant.
func (h *handlers) ListApprovalRules(ctx context.Context, _ api.ListApprovalRulesRequestObject) (api.ListApprovalRulesResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	tenant := p.Grants.Tenant()
	if tenant == "" {
		tenant = store.DefaultTenantID
	}
	rules, err := h.opts.Store.ListApprovalRules(ctx, tenant)
	if err != nil {
		return nil, err
	}
	approvers, err := h.opts.Store.ListApprovers(store.Unscoped(ctx), tenant)
	if err != nil {
		return nil, err
	}
	out := api.ApprovalRuleList{Rules: make([]api.ApprovalRule, 0, len(rules)), Approvers: make([]api.TenantUser, 0, len(approvers)),
		Licensed: h.tenantFeature(store.WithTenant(ctx, tenant), licFourEyes), TenantId: tenant}
	if t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), tenant); err == nil {
		out.TenantName = t.Name
	}
	for _, r := range rules {
		out.Rules = append(out.Rules, toAPIApprovalRule(r))
	}
	bindings, err := h.opts.Store.ListBindings(store.Unscoped(ctx), store.BindingFilter{SubjectType: store.SubjectUser, Role: auth.RoleAdministrator})
	if err != nil {
		return nil, err
	}
	for _, u := range approvers {
		out.Approvers = append(out.Approvers, toTenantUser(u, tenantAdmin(u, tenant, bindings)))
	}
	return api.ListApprovalRules200JSONResponse(out), nil
}

func toAPIApprovalRule(r store.ApprovalRule) api.ApprovalRule {
	out := api.ApprovalRule{Rule: api.ApprovalRuleName(r.Rule), Enabled: r.Enabled, Hosts: r.Hosts, Tags: r.Tags, ExpiryMinutes: r.ExpiryMinutes}
	if r.UpdatedBy != "" {
		out.UpdatedBy, out.UpdatedAt = ptr(r.UpdatedBy), ptr(r.UpdatedAt)
	}
	return out
}

// UpdateApprovalRule switches a rule of the active tenant.
func (h *handlers) UpdateApprovalRule(ctx context.Context, req api.UpdateApprovalRuleRequestObject) (api.UpdateApprovalRuleResponseObject, error) {
	p, err := require(ctx, auth.PermApprovalManage)
	if err != nil {
		return nil, err
	}
	rule := string(req.Rule)
	if !slices.Contains(store.ApprovalRuleNames, rule) {
		return nil, badRequest("Unbekannte Regel")
	}
	if req.Body.Enabled && !h.tenantFeature(ctx, licFourEyes) {
		if c, ok := h.activeCloud(ctx); ok {
			return nil, errPlanFeature(c.Plan, licenseFeatureName(licFourEyes))
		}
		return nil, errStatus(http.StatusForbidden, "four_eyes_not_licensed",
			"Vier-Augen-Freigaben gehören zur Edition Pro. Mit einer Pro-Lizenz lassen sich die Regeln einschalten.")
	}
	tenant := p.Grants.Tenant()
	if tenant == "" {
		tenant = store.DefaultTenantID
	}
	cur, err := h.opts.Store.GetApprovalRule(ctx, tenant, rule)
	if err != nil {
		return nil, err
	}
	b := req.Body
	next := cur
	next.Enabled = b.Enabled
	if b.Hosts != nil {
		hosts := []string{}
		for _, id := range *b.Hosts {
			id = strings.TrimSpace(id)
			if id == "" || slices.Contains(hosts, id) {
				continue
			}
			if !p.Grants.AllowsEnv(id) {
				return nil, badRequest("Unbekannter Host: " + truncate(id, 64))
			}
			if _, err := h.opts.Store.GetEnvironment(ctx, id); err != nil {
				return nil, badRequest("Unbekannter Host: " + truncate(id, 64))
			}
			hosts = append(hosts, id)
		}
		next.Hosts = hosts
	}
	if b.Tags != nil {
		tags := []string{}
		for _, t := range *b.Tags {
			t = strings.TrimSpace(t)
			if t == "" || slices.Contains(tags, t) {
				continue
			}
			if len(t) > 128 {
				return nil, badRequest("Tag zu lang")
			}
			tags = append(tags, t)
		}
		next.Tags = tags
	}
	if rule != store.RuleDeploy {
		next.Hosts, next.Tags = []string{}, []string{}
	}
	if b.ExpiryMinutes != nil {
		if *b.ExpiryMinutes < 5 || *b.ExpiryMinutes > 10080 {
			return nil, badRequest("Ablauf: 5 Minuten bis 7 Tage")
		}
		next.ExpiryMinutes = *b.ExpiryMinutes
	}
	next.UpdatedBy, next.UpdatedAt = p.User.Username, time.Now().UTC()
	if err := h.opts.Store.PutApprovalRule(ctx, next); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "approval.rule.update", ResourceType: "approval_rule", ResourceID: rule, ResourceName: rule,
		TenantID: tenant, Outcome: outcomeSuccess, Details: map[string]any{"enabled": next.Enabled, "hosts": next.Hosts, "tags": next.Tags,
			"expiryMinutes": next.ExpiryMinutes, "before": map[string]any{"enabled": cur.Enabled, "hosts": cur.Hosts, "tags": cur.Tags}}})
	return api.UpdateApprovalRule200JSONResponse(toAPIApprovalRule(next)), nil
}

// ListUserApprovalDecisions lists what a person approved or rejected lately.
func (h *handlers) ListUserApprovalDecisions(ctx context.Context, req api.ListUserApprovalDecisionsRequestObject) (api.ListUserApprovalDecisionsResponseObject, error) {
	if _, err := require(ctx, auth.PermUserManage); err != nil {
		return nil, err
	}
	u, err := h.opts.Store.GetUser(ctx, req.UserId)
	if err != nil {
		return nil, userNotFound(err)
	}
	list, err := h.opts.Store.ListDecisionsByUser(ctx, u.ID, 10)
	if err != nil {
		return nil, err
	}
	out := make(api.ListUserApprovalDecisions200JSONResponse, 0, len(list))
	for _, d := range list {
		out = append(out, api.UserApprovalDecision{ApprovalId: d.ApprovalID, Title: d.Title, RequestedBy: d.RequestedBy,
			ActorKind: nonEmpty(d.ActorKind), Decision: api.UserApprovalDecisionDecision(d.Decision), At: d.At})
	}
	return out, nil
}

func userNotFound(err error) error {
	if isStoreNotFound(err) {
		return errStatus(http.StatusNotFound, "not_found", "Benutzer nicht gefunden")
	}
	return err
}

// Internal tools of four-eyes requests.

type fourEyesDeployArgs struct {
	StackID      string `json:"stackId"`
	Pull         bool   `json:"pull,omitempty"`
	Comment      string `json:"comment,omitempty"`
	Revision     int    `json:"revision,omitempty"`
	DraftVersion int64  `json:"draftVersion,omitempty"`
	// GitCommit marks a deploy of a Git commit (synced draft); it is
	// recorded as deployed commit.
	GitCommit string `json:"gitCommit,omitempty"`
	// Domain marks the deploy of a domain change (routes and revision are
	// prepared); Backup backs the stack up first.
	Domain string `json:"domain,omitempty"`
	Backup bool   `json:"backup,omitempty"`
}

type fourEyesActionArgs struct {
	StackID  string   `json:"stackId"`
	Action   string   `json:"action"`
	Services []string `json:"services,omitempty"`
	Volumes  bool     `json:"volumes,omitempty"`
	Pull     bool     `json:"pull,omitempty"`
}

type fourEyesRestoreArgs struct {
	RepositoryID  string                   `json:"repositoryId"`
	SnapshotID    string                   `json:"snapshotId"`
	Body          api.BackupRestoreRequest `json:"body"`
	EnvironmentID string                   `json:"environmentId"`
	// StackID is set for a daily backup in CON10ER Cloud (SnapshotID is then
	// the ID of that backup).
	StackID string `json:"stackId,omitempty"`
}

type hostTerminalArgs struct {
	EnvironmentID string `json:"environmentId"`
	Reason        string `json:"reason,omitempty"`
}

func fourEyesTools() []toolDef {
	return []toolDef{
		tool(toolDef{name: toolFourEyesDeploy, title: "Deploy nach Vier-Augen-Freigabe", category: catChange, perm: auth.PermStackDeploy,
			description: "Deploy oder Rollback, den eine Vier-Augen-Regel zurückgehalten hat (auch nach einer Domain-Änderung); läuft nach der Freigabe.",
			schema:      objSchema(map[string]any{"stackId": strProp("ID des Stacks")}, "stackId")},
			func(ctx context.Context, h *handlers, a *fourEyesDeployArgs) (toolPrep, error) {
				s, err := h.stackEnv(ctx, auth.PermStackDeploy, a.StackID)
				if err != nil {
					return toolPrep{}, err
				}
				sum := fmt.Sprintf("Deploy **%s** auf %s (Entwurf Version %d)", s.Name, h.envName(ctx, s.EnvironmentID), s.DraftVersion)
				if a.GitCommit != "" {
					sum = fmt.Sprintf("Deploy **%s** auf %s (Git %s)", s.Name, h.envName(ctx, s.EnvironmentID), shortSHA(a.GitCommit))
				}
				if a.Domain != "" {
					sum = fmt.Sprintf("Deploy **%s** auf %s nach Domain %s (Entwurf Version %d)", s.Name, h.envName(ctx, s.EnvironmentID),
						a.Domain, s.DraftVersion)
					if a.Backup {
						sum += ", vorher Backup"
					}
				}
				if a.Revision > 0 {
					sum = fmt.Sprintf("Deploy **%s** Revision %d auf %s (Rollback)", s.Name, a.Revision, h.envName(ctx, s.EnvironmentID))
				} else {
					a.DraftVersion = s.DraftVersion
				}
				return toolPrep{envID: s.EnvironmentID, stackID: s.ID, summary: sum}, nil
			},
			func(ctx context.Context, h *handlers, a *fourEyesDeployArgs) (any, error) {
				if a.Revision == 0 {
					s, err := h.stackEnv(ctx, auth.PermStackDeploy, a.StackID)
					if err != nil {
						return nil, err
					}
					if s.DraftVersion != a.DraftVersion {
						return nil, errStatus(http.StatusConflict, "draft_changed",
							fmt.Sprintf("Der Entwurf wurde nach dem Antrag geändert (Version %d statt %d) – bitte neu beantragen", s.DraftVersion, a.DraftVersion))
					}
				}
				if a.GitCommit != "" {
					return h.gitDeploy(ctx, a.StackID, a.GitCommit, a.Pull, "four_eyes")
				}
				if a.Domain != "" {
					return h.deployDomainApproved(ctx, a)
				}
				body := &api.DeployStackJSONRequestBody{Pull: ptr(a.Pull), Comment: nonEmpty(a.Comment)}
				if a.Revision > 0 {
					body.Revision = ptr(a.Revision)
				}
				return h.DeployStack(ctx, api.DeployStackRequestObject{StackId: a.StackID, Body: body})
			}),
		tool(toolDef{name: toolFourEyesRestore, title: "Wiederherstellung nach Vier-Augen-Freigabe", category: catCritical,
			perm: auth.PermBackupRestore, risk: api.PlanStepRiskCritical,
			description: "Wiederherstellung aus einem Snapshot, die eine Vier-Augen-Regel zurückgehalten hat; läuft nach der Freigabe.",
			schema:      objSchema(map[string]any{"repositoryId": strProp("Backup-Ziel"), "snapshotId": strProp("Snapshot")}, "repositoryId", "snapshotId")},
			func(ctx context.Context, h *handlers, a *fourEyesRestoreArgs) (toolPrep, error) {
				if _, err := requireEnv(ctx, auth.PermBackupRestore, a.EnvironmentID); err != nil {
					return toolPrep{}, err
				}
				if a.StackID != "" {
					s, err := h.stackEnv(ctx, auth.PermStackDeploy, a.StackID)
					if err != nil {
						return toolPrep{}, err
					}
					return toolPrep{envID: s.EnvironmentID, stackID: s.ID, summary: "Daten des Stacks **" + s.Name + "** aus einer Sicherung zurücksetzen"}, nil
				}
				target := "an den ursprünglichen Ort"
				if v := strings.TrimSpace(deref(a.Body.TargetVolume)); v != "" {
					target = "in Volume **" + v + "**"
				}
				return toolPrep{envID: a.EnvironmentID, summary: fmt.Sprintf("Snapshot %s (%s) auf %s %s wiederherstellen",
					truncate(a.SnapshotID, 12), a.Body.SourcePath, h.envName(ctx, a.EnvironmentID), target)}, nil
			},
			func(ctx context.Context, h *handlers, a *fourEyesRestoreArgs) (any, error) {
				if a.StackID != "" {
					return h.RestoreCloudStackBackup(ctx, api.RestoreCloudStackBackupRequestObject{StackId: a.StackID, BackupId: a.SnapshotID})
				}
				body := a.Body
				return h.RestoreBackupSnapshot(ctx, api.RestoreBackupSnapshotRequestObject{RepositoryId: a.RepositoryID,
					SnapshotId: a.SnapshotID, Body: &body})
			}),
		tool(toolDef{name: toolFourEyesAction, title: "Stack-Aktion nach Vier-Augen-Freigabe", category: catChange, perm: auth.PermStackDeploy,
			description: "Neustart, Stopp, Start oder Entfernen eines Stacks, den eine Vier-Augen-Regel zurückgehalten hat.",
			schema:      objSchema(map[string]any{"stackId": strProp("ID des Stacks"), "action": strProp("Aktion")}, "stackId", "action")},
			func(ctx context.Context, h *handlers, a *fourEyesActionArgs) (toolPrep, error) {
				s, err := h.stackEnv(ctx, auth.PermStackDeploy, a.StackID)
				if err != nil {
					return toolPrep{}, err
				}
				return toolPrep{envID: s.EnvironmentID, stackID: s.ID,
					summary: fmt.Sprintf("Stack **%s** auf %s: %s", s.Name, h.envName(ctx, s.EnvironmentID), a.Action)}, nil
			},
			func(ctx context.Context, h *handlers, a *fourEyesActionArgs) (any, error) {
				body := &api.StackActionJSONRequestBody{Pull: ptr(a.Pull), Volumes: ptr(a.Volumes)}
				if len(a.Services) > 0 {
					body.Services = &a.Services
				}
				return h.StackAction(ctx, api.StackActionRequestObject{StackId: a.StackID, Action: api.StackAction(a.Action), Body: body})
			}),
		tool(toolDef{name: toolHostTerminal, title: "Host-Terminal freigeben", category: catChange, perm: auth.PermHostShell,
			description: "Erlaubt dem Antragsteller nach der Vier-Augen-Freigabe eine Stunde lang, das Terminal des Hosts zu öffnen.",
			schema:      objSchema(map[string]any{"environmentId": strProp("ID des Hosts"), "reason": strProp("Begründung")}, "environmentId")},
			func(ctx context.Context, h *handlers, a *hostTerminalArgs) (toolPrep, error) {
				if _, err := requireEnv(ctx, auth.PermHostShell, a.EnvironmentID); err != nil {
					return toolPrep{}, err
				}
				p, _ := principalFrom(ctx)
				who := ""
				if p != nil {
					who = " für " + p.User.LoginName()
				}
				return toolPrep{envID: a.EnvironmentID, summary: fmt.Sprintf("Host-Terminal auf **%s** eine Stunde lang öffnen%s",
					h.envName(ctx, a.EnvironmentID), who)}, nil
			},
			func(ctx context.Context, h *handlers, a *hostTerminalArgs) (any, error) {
				p, err := requireEnv(ctx, auth.PermHostShell, a.EnvironmentID)
				if err != nil {
					return nil, err
				}
				if !approvedByFourEyes(ctx) {
					return nil, errStatus(http.StatusForbidden, "four_eyes_required", "Nur nach einer Vier-Augen-Freigabe")
				}
				ac, _ := assistantFrom(ctx)
				now := time.Now().UTC()
				g := store.ApprovalGrant{ID: uuid.NewString(), UserID: p.User.ID, Area: store.RuleHostTerminal, EnvironmentID: a.EnvironmentID,
					ApprovalID: ac.ApprovalID, CreatedAt: now, ExpiresAt: now.Add(hostTerminalGrant)}
				if err := h.opts.Store.CreateApprovalGrant(ctx, g); err != nil {
					return nil, err
				}
				h.audit(ctx, auditEntry{Action: "host.shell.grant", ResourceType: "environment", ResourceID: a.EnvironmentID,
					ResourceName: h.envName(ctx, a.EnvironmentID), EnvironmentID: a.EnvironmentID, Outcome: outcomeSuccess,
					Details: map[string]any{"user": p.User.LoginName(), "expiresAt": g.ExpiresAt}})
				return map[string]any{"environmentId": a.EnvironmentID, "until": g.ExpiresAt}, nil
			}),
	}
}

// fileAutoDeploy turns an automatic deploy (Git webhook or polling, image
// auto-update) on a host under the deploy rule into a four-eyes request in
// the name of the person responsible (who set up Git or the job). The
// request is announced like any other (bell, notifications). A pending
// request with the same title is not filed twice.
func (h *handlers) fileAutoDeploy(ctx context.Context, s store.Stack, username, title string, args fourEyesDeployArgs) error {
	uctx := store.Unscoped(ctx)
	e, err := h.opts.Store.GetEnvironment(uctx, s.EnvironmentID)
	if err != nil {
		return err
	}
	tctx := store.WithTenant(uctx, e.TenantID)
	pending, err := h.opts.Store.ListApprovals(tctx, store.ApprovalFilter{Statuses: []string{store.ApprovalPending}, Limit: 200})
	if err != nil {
		return err
	}
	for _, r := range pending {
		if r.Title == title {
			return nil
		}
	}
	u, err := h.opts.Store.GetUserByUsername(uctx, username)
	if err != nil || u.Disabled {
		return fmt.Errorf("niemand, der den Antrag stellen kann (%s)", username)
	}
	g, err := h.opts.Auth.GrantsIn(uctx, u, nil, e.TenantID)
	if err != nil {
		return err
	}
	pctx := context.WithValue(tctx, ctxPrincipal, &principal{User: u, Grants: g})
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	_, err = h.proposePlan(pctx, &principal{User: u, Grants: g},
		planInput{title: title, reason: "Automatisches Deploy: die Vier-Augen-Regel des Hosts verlangt eine Freigabe", connection: connAPI,
			steps: []stepInput{{tool: toolFourEyesDeploy, args: raw}}})
	return err
}

// hostTerminalAllowed checks the four-eyes rule of the host terminal: with
// the rule on, the person needs an approved, unexpired grant for the host.
func (h *handlers) hostTerminalAllowed(ctx context.Context, p *principal, envID string) error {
	if _, on := h.fourEyesRule(ctx, store.RuleHostTerminal, envID); !on {
		return nil
	}
	if _, err := h.opts.Store.ActiveApprovalGrant(ctx, p.User.ID, store.RuleHostTerminal, envID, time.Now()); err == nil {
		return nil
	}
	return errStatus(http.StatusForbidden, "four_eyes_required",
		"Für das Host-Terminal gilt Vier-Augen: beantrage es unter Freigaben (Werkzeug host_terminal_unlock); nach der Freigabe kannst du es eine Stunde lang öffnen.")
}
