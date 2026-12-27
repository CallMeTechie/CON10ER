package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v3"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/appcatalog"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/compose"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/schedule"
	"github.com/callmetechie/con10er/internal/store"
)

// appPlan is a rendered installation.
type appPlan struct {
	cat       loadedCatalog
	tpl       *appcatalog.Template
	env       store.Environment
	stackName string
	domain    string
	rendered  appcatalog.Rendered
	choices   []savedChoice
	repo      *store.BackupRepository
	preview   api.AppInstallPreview
	// auto is the automatic address the stack gets in CON10ER Cloud.
	auto string
	// portProblem is the first busy host port ("" when none).
	portProblem string
}

// templateChoices turns the domain hints into decisions for the domain
// engine: the first route is the main domain, further ones subdomains
// (or the path of the hint); internal services stay internal. Hints for
// services the rendered compose.yaml does not have (an optional service
// dropped by an @if block) are left out.
//
// setup puts the login before every address, whatever the template or the
// request say: the first visitor could take the app over.
func templateChoices(t *appcatalog.Template, login *bool, setup bool, svcs []domains.Service) []savedChoice {
	present := func(name string) bool {
		return slices.ContainsFunc(svcs, func(s domains.Service) bool { return s.Name == name })
	}
	var out []savedChoice
	for i, r := range t.Domain.Routes {
		if !present(r.Service) {
			continue
		}
		c := savedChoice{Service: r.Service, Mode: api.StackDomainChoiceMode(domains.ModeMain), Port: ptr(r.Port)}
		switch {
		case r.Path != "" && r.Path != "/":
			c.Mode, c.Path = api.StackDomainChoiceMode(domains.ModePath), ptr(r.Path)
		case i > 0:
			c.Mode = api.StackDomainChoiceMode(domains.ModeSubdomain)
		}
		rl := loginOf(r) == appcatalog.LoginRecommended
		if login != nil && loginOf(r) != appcatalog.LoginNone {
			rl = *login
		}
		rl = rl || setup
		c.RouteLogin = ptr(rl)
		out = append(out, c)
	}
	for _, s := range t.Domain.Internal {
		if !present(s) {
			continue
		}
		out = append(out, savedChoice{Service: s, Mode: api.StackDomainChoiceMode(domains.ModeInternal)})
	}
	return out
}

// mainOnly keeps the main domain: further services would need names below the
// automatic address, which the certificate of the app domain does not cover.
func mainOnly(cs []savedChoice) []savedChoice {
	out := slices.Clone(cs)
	for i, c := range out {
		if c.Mode != api.StackDomainChoiceMode(domains.ModeMain) {
			out[i] = savedChoice{Service: c.Service, Mode: api.StackDomainChoiceMode(domains.ModeInternal)}
		}
	}
	return out
}

// appAddress gives an app in CON10ER Cloud its automatic address, with the
// port and the login its template asks for.
func (h *handlers) appAddress(ctx context.Context, p *appPlan, s store.Stack) error {
	dc, err := h.loadDomainContext(ctx, s, p.env)
	if err != nil {
		return err
	}
	if dc.parseErr != "" {
		return badRequest(dc.parseErr)
	}
	cs, err := effectiveChoices(domains.Propose(dc.services, domains.Options{}), nil, p.choices)
	if err != nil {
		return err
	}
	for i := range cs {
		if cs[i].Mode != domains.ModeMain {
			cs[i].Mode = domains.ModeInternal
		}
	}
	if _, err := h.applyDomainRoutes(ctx, dc, domainInput{domain: p.auto}, cs); err != nil {
		return err
	}
	h.audit(ctx, auditEntry{Action: "stack.domain.apply", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: p.env.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"domain": p.auto, "automatic": true}})
	return nil
}

var previewVarRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)[^}]*\}`)

// previewServices summarises the rendered compose.yaml (values filled in,
// secrets hidden) for the preview.
func previewServices(r appcatalog.Rendered) []api.AppPreviewService {
	fill := func(s string) string {
		return previewVarRe.ReplaceAllStringFunc(s, func(m string) string {
			name := previewVarRe.FindStringSubmatch(m)[1]
			if v, ok := r.Values[name]; ok {
				return v
			}
			return "••••"
		})
	}
	type svc struct {
		Image     string    `yaml:"image"`
		DependsOn yaml.Node `yaml:"depends_on"`
		Volumes   []any     `yaml:"volumes"`
		MemLimit  string    `yaml:"mem_limit"`
	}
	var doc struct {
		Services yaml.Node `yaml:"services"`
	}
	out := []api.AppPreviewService{}
	if yaml.Unmarshal([]byte(r.Compose), &doc) != nil || doc.Services.Kind != yaml.MappingNode {
		return out
	}
	// In the order of compose.yaml.
	for i := 0; i+1 < len(doc.Services.Content); i += 2 {
		name := doc.Services.Content[i].Value
		var s svc
		if doc.Services.Content[i+1].Decode(&s) != nil {
			continue
		}
		ps := api.AppPreviewService{Name: name, Image: s.Image, DependsOn: []string{}, Volumes: []string{}}
		switch s.DependsOn.Kind {
		case yaml.SequenceNode:
			_ = s.DependsOn.Decode(&ps.DependsOn)
		case yaml.MappingNode:
			for j := 0; j+1 < len(s.DependsOn.Content); j += 2 {
				ps.DependsOn = append(ps.DependsOn, s.DependsOn.Content[j].Value)
			}
		}
		for _, v := range s.Volumes {
			if str, ok := v.(string); ok {
				src, _, _ := strings.Cut(fill(str), ":")
				ps.Volumes = append(ps.Volumes, src)
			}
		}
		if s.MemLimit != "" {
			ps.MemLimit = ptr(fill(s.MemLimit))
		}
		out = append(out, ps)
	}
	return out
}

// suggestDomain proposes <stack>.<zone> from the DNS zones of the tenant
// or the domains already used by stacks.
func (h *handlers) suggestDomain(ctx context.Context, stack string) string {
	if zones, err := h.opts.Store.ListDNSZones(ctx); err == nil {
		for _, z := range zones {
			if z.Name != "" {
				return stack + "." + strings.TrimSuffix(z.Name, ".")
			}
		}
	}
	if list, err := h.opts.Store.ListStackDomains(ctx); err == nil {
		stacks := map[string]bool{}
		if all, err := h.opts.Store.ListAppInstalls(ctx); err == nil {
			for _, a := range all {
				stacks[a.StackID] = true
			}
		}
		for _, d := range list {
			if _, err := h.opts.Store.GetStack(ctx, d.StackID); err != nil {
				continue
			}
			if i := strings.IndexByte(d.Domain, '.'); i > 0 && strings.Count(d.Domain[i+1:], ".") >= 1 {
				return stack + "." + d.Domain[i+1:]
			}
		}
	}
	return ""
}

func (h *handlers) backupRepoFor(ctx context.Context, envID, id string) (*store.BackupRepository, error) {
	if id == "" {
		if r, ok := h.domainBackupRepo(ctx, envID); ok {
			return &r, nil
		}
		return nil, nil
	}
	r, err := h.getBackupRepo(ctx, id)
	if err != nil {
		return nil, badRequest("Backup-Ziel nicht gefunden")
	}
	if err := h.repoUsableFrom(ctx, r.ID, envID); err != nil {
		return nil, badRequest("Das Backup-Ziel " + r.Name + " erreicht diesen Host nicht")
	}
	return &r, nil
}

// planApp renders an installation and fills the preview. Problems with
// values end up in preview.problems.
func (h *handlers) planApp(ctx context.Context, sourceID, appID string, b api.AppInstallInput, perm string) (*appPlan, error) {
	c, t, err := h.findApp(ctx, sourceID, appID)
	if err != nil {
		return nil, err
	}
	env, err := h.targetEnv(ctx, perm, b.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if reason, no := t.CloudReason(); no && isSlot(env) {
		return nil, errStatus(http.StatusUnprocessableEntity, "cloud_app_unsupported", t.Name+" läuft nur auf eigenen Hosts. "+reason.In(lang[string](ctx, nil)))
	}
	p := &appPlan{cat: c, tpl: t, env: env, stackName: strings.TrimSpace(b.StackName), domain: normDomain(deref(b.Domain))}
	pv := api.AppInstallPreview{StackName: p.stackName, EnvironmentId: env.ID, EnvironmentName: env.Name, Runtime: nonEmpty(env.Runtime),
		SourceName: c.name, Signed: c.signed, Services: []api.AppPreviewService{}, Volumes: []api.AppPreviewVolume{},
		Secrets: []api.AppPreviewSecret{}, Problems: []api.AppProblem{}}
	problem := func(param, msg string) {
		ap := api.AppProblem{Message: msg}
		if param != "" {
			ap.Param = ptr(param)
		}
		pv.Problems = append(pv.Problems, ap)
	}
	var warnings []string
	if !compatible(t.MinCon10er) {
		problem("", "Die Vorlage braucht CON10ER "+t.MinCon10er+" oder neuer")
	}
	if !compose.ValidName(p.stackName) {
		problem("stackName", "Stack-Name: Kleinbuchstaben, Ziffern, - und _ (max. 63 Zeichen)")
	} else if list, err := h.stacksBeside(ctx, env); err == nil &&
		slices.ContainsFunc(list, func(s store.Stack) bool { return s.Name == p.stackName }) {
		pv.StackNameTaken = true
		problem("stackName", "Ein Stack mit diesem Namen existiert bereits auf "+env.Name)
	}
	if p.domain != "" && (!routes.ValidHostname(p.domain) || strings.HasPrefix(p.domain, "*.")) {
		problem("domain", "Ungültige Domain: "+p.domain)
		p.domain = ""
	}
	values := map[string]string{}
	if b.Values != nil {
		values = *b.Values
	}
	address := p.domain
	if isSlot(env) && b.Domain == nil {
		// Not a suggestion: without another wish the stack gets it, and the
		// app has to know it.
		if p.auto, err = h.cloudAppAddress(ctx, env, p.stackName); err != nil {
			return nil, err
		}
		address = p.auto
	}
	p.rendered, err = t.Render(appcatalog.Input{Values: values, Domain: address, Stack: p.stackName, Cloud: isSlot(env)})
	var fe *appcatalog.FieldError
	switch {
	case errors.As(err, &fe):
		label := fe.Param
		if prm, ok := t.Param(fe.Param); ok {
			label = prm.Label.DE
		}
		problem(fe.Param, label+": "+fe.Message)
	case err != nil:
		return nil, err
	}
	for _, prm := range t.Parameters {
		switch prm.Type {
		case appcatalog.TypeVolume:
			v := p.rendered.Values[prm.Name]
			if v == "" {
				v = prm.Default
			}
			pv.Volumes = append(pv.Volumes, api.AppPreviewVolume{Param: prm.Name, Label: prm.Label.DE, Value: v,
				BindMount: appcatalog.IsHostPath(v), Description: optText(prm.Description)})
		case appcatalog.TypePassword:
			if prm.Optional && values[prm.Name] == "" {
				continue
			}
			s := api.AppPreviewSecret{Name: prm.Name, ShowOnce: prm.ShowOnce, Description: optText(prm.Description)}
			if values[prm.Name] == "" {
				s.Length = prm.Generate.Length
			}
			pv.Secrets = append(pv.Secrets, s)
		}
	}
	if err == nil {
		pv.Compose, pv.Env = p.rendered.Compose, p.rendered.Env
		pv.Services = previewServices(p.rendered)
		if h.opts.Compose != nil {
			sec := placeholderSecrets(t)
			v, verr := h.opts.Compose.Validate(ctx, h.project(ctx, env.ID, compose.Project{Name: safeProject(p.stackName), Compose: p.rendered.Compose,
				Env: p.rendered.Env, Secrets: sec}))
			if verr == nil {
				av := toAPIValidation(v, compose.Variables(p.rendered.Compose, p.rendered.Env, slices.Sorted(maps.Keys(sec))))
				pv.Validation = &av
				if !v.Valid {
					msg := "Die Compose-Datei ist ungültig"
					if len(v.Issues) > 0 {
						msg += ": " + v.Issues[0].Message
					}
					problem("", msg)
				}
				for _, is := range v.Issues {
					// tcp and udp of one port give the same warning twice.
					if is.Severity == "warning" && !slices.Contains(warnings, is.Message) {
						warnings = append(warnings, is.Message)
					}
				}
			}
		}
		// Port check: busy host ports block the installation, the rest
		// are hints.
		bs := h.composeBindings(ctx, h.project(ctx, env.ID, compose.Project{Name: safeProject(p.stackName), Compose: p.rendered.Compose,
			Env: p.rendered.Env, Secrets: placeholderSecrets(t)}))
		tagParams(bs, t, p.rendered.Values)
		if isSlot(env) {
			bs = nil // ports are internal in CON10ER Cloud
		}
		pc := h.checkPorts(ctx, env, bs, "", true)
		pv.Ports = &pc
		for _, e := range pc.Ports {
			if e.State != api.PortCheckEntryStateBusy {
				continue
			}
			msg := portProblem(e, env.Name)
			if p.portProblem == "" {
				p.portProblem = msg
			}
			problem(deref(e.Param), msg)
		}
	}

	// Domain: the hints of the template steer the domain engine.
	dom := api.AppPreviewDomain{Supported: domainsSupported(env), Domain: p.domain, Routes: []api.StackDomainChoice{}, Internal: []string{}}
	if !dom.Supported {
		dom.Reason = ptr("Domains pro Projekt gibt es für Compose-Stacks auf Docker und Podman mit Gateway")
	}
	if dom.Domain == "" && b.Domain == nil && dom.Supported {
		if isSlot(env) {
			dom.Domain = p.auto
		} else {
			dom.Domain = h.suggestDomain(ctx, p.stackName)
		}
	}
	if p.domain != "" {
		if oerr := h.askRouteOwner(ctx, env.TenantID, p.domain); oerr != nil {
			problem("domain", errMessage(oerr))
		}
	}
	if len(t.Domain.Routes) > 0 && err == nil {
		_, setup := appcatalog.SetupNeeded(t.ID, p.rendered.Values)
		dom.SetupPending = ptr(setup)
		svcs, perr := domains.ParseServices(p.rendered.Compose, p.rendered.Env)
		if perr == nil {
			choices := templateChoices(t, b.RouteLogin, setup, svcs)
			if p.auto != "" {
				choices = mainOnly(choices)
			}
			proposal := domains.Propose(svcs, domains.Options{ClientIP: clientAddr(ctx)})
			cs, cerr := effectiveChoices(proposal, nil, choices)
			if cerr == nil {
				for _, sc := range toSavedChoices(cs) {
					if sc.Mode == api.StackDomainChoiceMode(domains.ModeInternal) {
						dom.Internal = append(dom.Internal, sc.Service)
						continue
					}
					dom.Routes = append(dom.Routes, sc)
					if sc.RouteLogin != nil && *sc.RouteLogin {
						dom.RouteLogin = ptr(true)
					}
				}
				p.choices = choices
			}
		}
		if dom.RouteLogin == nil {
			dom.RouteLogin = ptr(false)
		}
		if dom.Domain != "" && ctx.Value(ctxNoDNSLookup) == nil {
			var tg domains.Targets
			tg.IPv4, tg.IPv6, _ = h.gcTargets(ctx)
			st := h.dnsStatus(ctx, dom.Domain, tg, false)
			dom.Dns = &st
			if tg.IPv4 != "" {
				dom.Target = ptr(tg.IPv4)
			} else if tg.IPv6 != "" {
				dom.Target = ptr(tg.IPv6)
			}
		}
		if dom.Domain != "" {
			pv.Routes = len(dom.Routes)
		}
		if p.domain != "" && !dom.Supported {
			problem("domain", *dom.Reason)
		}
	}
	pv.Domain = &dom

	// Backup: the policy the hints propose.
	bk := api.AppPreviewBackup{Volumes: []string{}, Hooks: toAPIHooks(t.Backup.Hooks), Schedule: backupSchedule(t),
		Retention: api.AppRetention{Daily: t.Backup.Retention.Daily, Weekly: t.Backup.Retention.Weekly, Monthly: t.Backup.Retention.Monthly},
		Note:      optText(t.Backup.Note)}
	bk.ScheduleText = ptr(schedule.Describe(bk.Schedule, lang[string](ctx, nil)))
	for _, v := range t.Backup.Volumes {
		if prm, ok := t.Param(v); ok {
			bk.Volumes = append(bk.Volumes, prm.Label.DE)
		} else {
			bk.Volumes = append(bk.Volumes, v)
		}
	}
	repo, rerr := h.backupRepoFor(ctx, env.ID, deref(b.BackupRepositoryId))
	if rerr != nil {
		problem("backupRepositoryId", errMessage(rerr))
	} else if repo != nil {
		bk.Available, bk.RepositoryId, bk.RepositoryName = true, ptr(repo.ID), ptr(repo.Name)
		if deref(b.BackupRepositoryId) != "" {
			p.repo = repo
		}
	}
	pv.Backup = &bk
	if len(warnings) > 0 {
		pv.Warnings = &warnings
	}
	pv.Valid = len(pv.Problems) == 0
	p.preview = pv
	return p, nil
}

// safeProject keeps the validation working while the name is still invalid.
func safeProject(name string) string {
	if compose.ValidName(name) {
		return name
	}
	return "preview"
}

// placeholderSecrets lets the validation see every secret as set.
func placeholderSecrets(t *appcatalog.Template) map[string]string {
	out := map[string]string{}
	for _, p := range t.Parameters {
		if p.Secret() {
			out[p.Name] = "preview-secret-value"
		}
	}
	return out
}

func (h *handlers) PreviewAppInstall(ctx context.Context, req api.PreviewAppInstallRequestObject) (api.PreviewAppInstallResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	p, err := h.planApp(ctx, deref(req.Params.SourceId), req.AppId, *req.Body, auth.PermStackRead)
	if err != nil {
		return nil, err
	}
	return api.PreviewAppInstall200JSONResponse(p.preview), nil
}

// deployOrFile deploys the draft of a stack, or files a four-eyes request
// when a rule guards deploys on its host.
func (h *handlers) deployOrFile(ctx context.Context, s store.Stack, e store.Environment, comment string) (*api.StackOperation, string, error) {
	if _, on := h.fourEyesRule(ctx, store.RuleDeploy, e.ID); on && !approvedByFourEyes(ctx) {
		p, err := require(ctx, "")
		if err != nil {
			return nil, "", err
		}
		raw, err := json.Marshal(fourEyesDeployArgs{StackID: s.ID, Comment: comment})
		if err != nil {
			return nil, "", err
		}
		a, err := h.proposePlan(ctx, p, planInput{title: "Deploy " + s.Name + " auf " + e.Name, connection: connAPI,
			steps: []stepInput{{tool: toolFourEyesDeploy, args: raw}}})
		if err != nil {
			return nil, "", err
		}
		return nil, a.Id, nil
	}
	op, _, err := h.deploy(ctx, s, e, deployment{kind: "deploy", compose: s.DraftCompose, env: s.DraftEnv, comment: comment})
	if err != nil {
		return nil, "", err
	}
	return &op, "", nil
}

func (h *handlers) InstallApp(ctx context.Context, req api.InstallAppRequestObject) (api.InstallAppResponseObject, error) {
	pr, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	b := *req.Body
	deploy := b.Deploy == nil || *b.Deploy
	p, err := h.planApp(ctx, deref(req.Params.SourceId), req.AppId, b, auth.PermStackWrite)
	if err != nil {
		return nil, err
	}
	if deploy {
		if _, err := h.targetEnv(ctx, auth.PermStackDeploy, p.env.ID); err != nil {
			return nil, err
		}
	}
	if err := h.sourceUsable(p.cat); err != nil {
		return nil, err
	}
	if p.portProblem != "" {
		return nil, errStatus(http.StatusConflict, "port_in_use", p.portProblem)
	}
	if !p.preview.Valid {
		pb := p.preview.Problems[0]
		if pb.Param != nil && *pb.Param == "stackName" && p.preview.StackNameTaken {
			return nil, errStatus(http.StatusConflict, "conflict", pb.Message)
		}
		return nil, errStatus(http.StatusUnprocessableEntity, "invalid_values", pb.Message)
	}
	if len(p.rendered.Secrets) > 0 && h.opts.Secrets == nil {
		return nil, errStatus(http.StatusNotImplemented, "secrets_unavailable", "Kein Schlüssel für Secrets konfiguriert")
	}
	if p.domain != "" {
		if _, err := h.targetEnv(ctx, auth.PermProxyManage, p.env.ID); err != nil {
			return nil, err
		}
		if err := h.askRouteOwner(ctx, p.env.TenantID, p.domain); err != nil {
			return nil, err
		}
	}
	if p.repo != nil && isSlot(p.env) {
		return nil, errNotInCloud("Ein eigenes Backup-Ziel")
	}
	if p.repo != nil {
		if _, err := requireEnv(ctx, auth.PermBackupManage, p.env.ID); err != nil {
			return nil, err
		}
		if _, err := requireEnv(ctx, auth.PermJobManage, p.env.ID); err != nil {
			return nil, err
		}
	}
	if err := h.checkStackQuota(ctx, p.env.ID); err != nil {
		return nil, err
	}
	if err := h.checkStackPlan(ctx, p.env.TenantID, 1); err != nil {
		return nil, err
	}
	if cs, err := h.projectContainers(ctx, p.env.ID, p.stackName); err == nil && len(cs) > 0 {
		if isSlot(p.env) {
			return nil, errStackExists(p.env)
		}
		return nil, errStatus(http.StatusConflict, "project_exists", "Auf dem Host läuft bereits ein Compose-Projekt mit diesem Namen")
	}

	now := time.Now()
	s := store.Stack{ID: uuid.NewString(), Name: p.stackName, CreatedAt: now, CreatedBy: pr.User.Username,
		DraftCompose: p.rendered.Compose, DraftEnv: p.rendered.Env}
	if p.env, err = h.createStack(ctx, &s, p.env); err != nil {
		return nil, err
	}
	rollback := func() { h.dropStack(ctx, s) }
	for _, name := range sortedKeysOf(p.rendered.Secrets) {
		if err := h.opts.Store.SetStackSecret(ctx, store.StackSecret{StackID: s.ID, Name: name,
			Value: h.opts.Secrets.Seal([]byte(p.rendered.Secrets[name]), s.ID+"/"+name), UpdatedAt: now, UpdatedBy: pr.User.Username}); err != nil {
			rollback()
			return nil, err
		}
	}
	params, _ := json.Marshal(p.rendered.Values)
	setup := ""
	if _, ok := appcatalog.SetupNeeded(p.tpl.ID, p.rendered.Values); ok {
		setup = store.AppSetupPending
	}
	if err := h.opts.Store.PutAppInstall(ctx, store.AppInstall{Setup: setup, SetupAt: now, StackID: s.ID, SourceID: p.cat.id, AppID: p.tpl.ID,
		TemplateVersion: p.tpl.Version, AppVersion: p.tpl.AppVersion, Params: string(params), ComposeHash: composeHash(p.rendered.Compose),
		Domain: cmp.Or(p.domain, p.auto), InstalledBy: pr.User.Username, InstalledAt: now, UpdatedBy: pr.User.Username, UpdatedAt: now}); err != nil {
		rollback()
		return nil, err
	}
	if setup != "" {
		// A route for a stack of this name may be there already.
		if err := h.protectApp(ctx, s); err != nil {
			rollback()
			return nil, err
		}
	}
	out := api.AppInstallResult{StackId: s.ID, StackName: s.Name, EnvironmentId: p.env.ID, ShownSecrets: []api.AppShownSecret{},
		Warnings: []string{}}
	for _, name := range p.rendered.ShowOnce {
		out.ShownSecrets = append(out.ShownSecrets, api.AppShownSecret{Name: name, Value: p.rendered.Secrets[name]})
	}
	if p.domain != "" {
		if _, _, err := h.applyDomainNow(ctx, s.ID, domainInput{domain: p.domain, choices: p.choices, clientIP: clientAddr(ctx)}); err != nil {
			rollback()
			return nil, err
		}
		out.Domain = ptr(p.domain)
	} else if isSlot(p.env) {
		var err error
		if b.Domain != nil {
			err = h.opts.Store.SetCloudNoAddress(ctx, s.ID)
		} else if p.auto != "" {
			err = h.appAddress(ctx, p, s)
		}
		if err != nil {
			rollback()
			return nil, err
		}
		out.Domain = nonEmpty(p.auto)
	}
	h.audit(ctx, auditEntry{Action: "app.install", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: p.env.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"source": p.cat.id, "app": p.tpl.ID, "templateVersion": p.tpl.Version,
			"appVersion": p.tpl.AppVersion, "domain": deref(out.Domain), "secrets": sortedKeysOf(p.rendered.Secrets), "deploy": deploy}})
	if p.repo != nil {
		id, err := h.appBackupPolicy(ctx, p, s)
		if err != nil {
			out.Warnings = append(out.Warnings, "Backup-Richtlinie nicht angelegt: "+errMessage(err))
		} else {
			out.BackupPolicyId = ptr(id)
		}
	}
	if !deploy {
		return api.InstallApp201JSONResponse(out), nil
	}
	cur, err := h.opts.Store.GetStack(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	comment := strings.TrimSpace(deref(b.Comment))
	if comment == "" {
		comment = fmt.Sprintf("Installation aus der Vorlage %s %s (%s)", p.tpl.Name, p.tpl.AppVersion, p.cat.name)
	}
	op, approval, err := h.deployOrFile(ctx, cur, p.env, comment)
	if err != nil {
		out.Warnings = append(out.Warnings, "Deploy nicht gestartet: "+errMessage(err))
		return api.InstallApp201JSONResponse(out), nil
	}
	out.Operation = op
	if approval != "" {
		out.ApprovalId = ptr(approval)
	}
	return api.InstallApp201JSONResponse(out), nil
}

// appBackupPolicy creates the backup policy the hints propose (the stack
// with its volumes, the hooks, the retention) and its schedule.
func (h *handlers) appBackupPolicy(ctx context.Context, p *appPlan, s store.Stack) (string, error) {
	t := p.tpl
	hooks := []api.BackupHook{}
	for _, hk := range t.Backup.Hooks {
		cmd := append([]string{}, hk.Command...)
		bh := api.BackupHook{When: api.BackupHookWhen(hk.When), Kind: api.BackupHookKind("exec"), Container: s.Name + "-" + hk.Service + "-1",
			Command: &cmd}
		if hk.Timeout > 0 {
			bh.TimeoutSeconds = ptr(hk.Timeout)
		}
		hooks = append(hooks, bh)
	}
	ret := &api.BackupRetention{}
	if t.Backup.Retention.Daily > 0 {
		ret.KeepDaily = ptr(t.Backup.Retention.Daily)
	}
	if t.Backup.Retention.Weekly > 0 {
		ret.KeepWeekly = ptr(t.Backup.Retention.Weekly)
	}
	if t.Backup.Retention.Monthly > 0 {
		ret.KeepMonthly = ptr(t.Backup.Retention.Monthly)
	}
	body := api.BackupPolicyRequest{Name: "App " + s.Name, EnvironmentId: p.env.ID, RepositoryId: p.repo.ID,
		Sources: []api.BackupSource{{Type: api.BackupSourceTypeStack, StackId: ptr(s.ID)}}, Hooks: &hooks, Retention: ret, Prune: ptr(true)}
	res, err := h.CreateBackupPolicy(ctx, api.CreateBackupPolicyRequestObject{Body: &body})
	if err != nil {
		return "", err
	}
	pol, ok := res.(api.CreateBackupPolicy201JSONResponse)
	if !ok {
		return "", errors.New("unerwartete Antwort")
	}
	target := map[string]any{"policyId": pol.Id}
	_, err = h.CreateSchedule(ctx, api.CreateScheduleRequestObject{Body: &api.CreateScheduleRequest{Name: "Backup " + s.Name,
		JobType: jobBackup, EnvironmentId: p.env.ID, Cron: backupSchedule(t), Target: &target, Timezone: ptr("Europe/Berlin")}})
	if err != nil {
		return pol.Id, fmt.Errorf("der Zeitplan fehlt: %w", err)
	}
	return pol.Id, nil
}
