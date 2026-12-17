package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/routes"
	"github.com/callmetechie/con10er/internal/store"
)

// Steps for people (M24, "DU" in the plan): some things only a person may
// do – compare a host key fingerprint with the provider's, type in a token,
// run the enrollment command on a host. A plan pauses at such a step
// (status waiting) until the person marks it done or CON10ER sees it done,
// and then continues with the next step.

const (
	toolHumanStep = "human_step"
	stepWaiting   = "waiting"

	humanManual  = "manual"
	humanHostKey = "host_key"
	humanSecret  = "secret"

	autoHuman = "human"

	humanSecretAAD = "assistant-human-secret:"
)

// humanCheck lets CON10ER complete a step by itself when it sees the
// action done. "{id}" in its fields is the ID in the result of the step
// the human step belongs to (e.g. a host created just before).
type humanCheck struct {
	Kind          string `json:"kind"` // environment_connected, stack_secret, backup_host_key, dns_delegation, wildcard_cname
	EnvironmentID string `json:"environmentId,omitempty"`
	ZoneID        string `json:"zoneId,omitempty"`
	StackID       string `json:"stackId,omitempty"`
	Name          string `json:"name,omitempty"`
	RepositoryID  string `json:"repositoryId,omitempty"`
	// Records of a dns_records check: done when all of them resolve.
	Records []humanDNSRecord `json:"records,omitempty"`
	// Provider of the domain of a dns_records check, from its name servers.
	Provider string `json:"provider,omitempty"`
}

type humanArgs struct {
	Kind          string      `json:"kind"`
	Instruction   string      `json:"instruction"`
	Detail        string      `json:"detail,omitempty"`
	Link          string      `json:"link,omitempty"`
	LinkLabel     string      `json:"linkLabel,omitempty"`
	Host          string      `json:"host,omitempty"`
	Port          int         `json:"port,omitempty"`
	EnvironmentID string      `json:"environmentId,omitempty"`
	Label         string      `json:"label,omitempty"`
	Check         *humanCheck `json:"check,omitempty"`
	Reason        string      `json:"reason,omitempty"`
	// Ref identifies the secret of a secret step (set by the server).
	Ref string `json:"ref,omitempty"`
	// Perms the person needs besides approval:decide (set by tools that
	// insert the step).
	Perms []string `json:"perms,omitempty"`
}

// humanResult is what a person (or the automatic check) recorded.
type humanResult struct {
	CompletedBy string    `json:"completedBy"`
	CompletedAt time.Time `json:"completedAt"`
	Automatic   bool      `json:"automatic,omitempty"`
	Comment     string    `json:"comment,omitempty"`
	HostKey     string    `json:"hostKey,omitempty"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Sealed      string    `json:"sealed,omitempty"`
}

var humanKinds = map[string]bool{humanManual: true, humanHostKey: true, humanSecret: true}

// validUILink accepts relative paths of the web interface only.
func validUILink(l string) bool {
	return l == "" || (strings.HasPrefix(l, "/") && !strings.HasPrefix(l, "//") && !strings.ContainsAny(l, "\\ \t\r\n\"'<>") &&
		len(l) <= 300)
}

func (h *handlers) prepareHuman(ctx context.Context, a *humanArgs) (toolPrep, error) {
	if _, err := require(ctx, ""); err != nil {
		return toolPrep{}, err
	}
	if a.Kind == "" {
		a.Kind = humanManual
	}
	if !humanKinds[a.Kind] {
		return toolPrep{}, badRequest("kind: manual, host_key oder secret")
	}
	a.Instruction = strings.TrimSpace(a.Instruction)
	a.Detail = strings.TrimSpace(a.Detail)
	if a.Kind == humanHostKey {
		a.Host = strings.TrimSpace(a.Host)
		if a.Host == "" || strings.ContainsAny(a.Host, " /@") {
			return toolPrep{}, badRequest("host: Name oder Adresse des SSH-Servers")
		}
		if a.Port == 0 {
			a.Port = 22
		}
		if a.Port < 1 || a.Port > 65535 {
			return toolPrep{}, badRequest("port: 1 bis 65535")
		}
		if a.Instruction == "" {
			a.Instruction = fmt.Sprintf("Host-Schlüssel von %s:%d abrufen und Fingerprint bestätigen", a.Host, a.Port)
		}
		if a.Detail == "" {
			a.Detail = "Du vergleichst den Fingerprint selbst, der Assistent darf ihn nicht bestätigen."
		}
		if a.EnvironmentID != "" {
			if _, err := h.opts.Store.GetEnvironment(ctx, a.EnvironmentID); err != nil {
				return toolPrep{}, envNotFound(err)
			}
		}
		if ps := planStateFrom(ctx); ps != nil {
			ps.hostKeys[fmt.Sprintf("%s:%d", a.Host, a.Port)] = true
		}
		a.Perms = appendUnique(a.Perms, auth.PermBackupManage)
	}
	if a.Kind == humanSecret {
		a.Label = strings.TrimSpace(a.Label)
		if a.Label == "" || utf8.RuneCountInString(a.Label) > 100 {
			return toolPrep{}, badRequest("label: Name des Werts (1 bis 100 Zeichen)")
		}
		if a.Instruction == "" {
			a.Instruction = a.Label + " im Formular eintragen"
		}
		if a.Detail == "" {
			a.Detail = "Der Wert wird verschlüsselt gespeichert und nur dem Schritt übergeben, der ihn braucht – nie dem Assistenten."
		}
		if _, err := uuid.Parse(a.Ref); err != nil {
			a.Ref = uuid.NewString()
		}
		if ps := planStateFrom(ctx); ps != nil && ps.pos > 0 {
			ps.secretRefs[ps.pos] = a.Ref
		}
	}
	if a.Instruction == "" || utf8.RuneCountInString(a.Instruction) > 300 || utf8.RuneCountInString(a.Detail) > 500 {
		return toolPrep{}, badRequest("instruction: 1 bis 300 Zeichen, detail höchstens 500")
	}
	if !validUILink(a.Link) {
		return toolPrep{}, badRequest("link: Pfad in der Weboberfläche, z. B. /backups?tab=targets")
	}
	if a.LinkLabel = strings.TrimSpace(a.LinkLabel); utf8.RuneCountInString(a.LinkLabel) > 60 {
		return toolPrep{}, badRequest("linkLabel: höchstens 60 Zeichen")
	}
	if c := a.Check; c != nil {
		switch c.Kind {
		case "environment_connected", "stack_secret", "backup_host_key", "dns_delegation":
		case humanCheckWildcardCNAME:
			if dnsserver.ValidZoneName(c.Name) != nil || c.ZoneID == "" {
				return toolPrep{}, badRequest("check: wildcard_cname braucht name (Domain) und zoneId (Zone im CON10ER-DNS)")
			}
		case humanCheckDNS:
			if len(c.Records) == 0 || len(c.Records) > 20 {
				return toolPrep{}, badRequest("check.records: 1 bis 20 DNS-Einträge")
			}
			for _, r := range c.Records {
				if (r.Type != "A" && r.Type != "AAAA") || !routes.ValidHostname(strings.TrimPrefix(r.Name, "*.")) || r.Value == "" {
					return toolPrep{}, badRequest("check.records: Name, Typ A oder AAAA und Wert")
				}
			}
		default:
			return toolPrep{}, badRequest("check.kind: environment_connected, stack_secret, backup_host_key, dns_delegation oder wildcard_cname")
		}
	}
	return toolPrep{envID: a.EnvironmentID, summary: a.Instruction, perms: a.Perms}, nil
}

func humanStepTool() toolDef {
	t := tool(toolDef{name: toolHumanStep, title: "Schritt für einen Menschen", category: catChange, perm: "", risk: api.PlanStepRiskHuman,
		description: "Ein Schritt, den nur ein Mensch erledigt (im Plan „DU“): z. B. einen Fingerprint vergleichen, ein Token beim " +
			"Anbieter anlegen und eintragen, den Agent-Befehl auf einem Host ausführen. Nur innerhalb von propose_plan sinnvoll: " +
			"der Plan hält dort an, bis die Person den Schritt erledigt, und läuft dann weiter. kind manual: Anweisung und Link " +
			"(Pfad in der Weboberfläche); host_key: host und port eines SSH-Servers – die Person ruft den Host-Schlüssel ab und " +
			"bestätigt den Fingerprint; secret: label – die Person trägt einen geheimen Wert ein, den ein späterer Schritt über " +
			"\"$step:N\" (N = Position dieses Schritts im Plan) bekommt. Zählt nicht gegen das Tageslimit.",
		schema: objSchema(withReason(map[string]any{
			"kind":          map[string]any{"type": "string", "enum": []string{humanManual, humanHostKey, humanSecret}},
			"instruction":   strProp("Was die Person tun soll, kurz und konkret (z. B. \"Token im Formular eintragen\")"),
			"detail":        strProp("Optionaler Hinweis darunter"),
			"link":          strProp("Pfad in der Weboberfläche, wo die Person es erledigt (z. B. /backups?tab=targets)"),
			"linkLabel":     strProp("Beschriftung des Links"),
			"host":          strProp("host_key: SSH-Server"),
			"port":          intProp("host_key: Port (Standard 22)", 1, 65535),
			"environmentId": strProp("host_key: Host, von dem aus der Schlüssel abgerufen wird (Standard: wie das Backup)"),
			"label":         strProp("secret: Name des Werts, z. B. \"restic-Passwort\""),
			"check": objSchema(map[string]any{
				"kind": map[string]any{"type": "string", "enum": []string{"environment_connected", "stack_secret", "backup_host_key", "dns_delegation",
					humanCheckWildcardCNAME}, "description": "Woran CON10ER erkennt, dass der Schritt erledigt ist"},
				"environmentId": strProp("environment_connected"), "stackId": strProp("stack_secret"),
				"name":         strProp("stack_secret: Name; wildcard_cname: Domain des Wildcard-Zertifikats"),
				"repositoryId": strProp("backup_host_key"),
				"zoneId":       strProp("dns_delegation: Zone, deren Delegation sichtbar sein muss; wildcard_cname: Zone im CON10ER-DNS, auf die der CNAME zeigt")}, "kind"),
		}), "instruction")},
		func(ctx context.Context, h *handlers, a *humanArgs) (toolPrep, error) { return h.prepareHuman(ctx, a) },
		func(context.Context, *handlers, *humanArgs) (any, error) {
			return nil, errStatus(http.StatusConflict, "human_step", "Diesen Schritt erledigt ein Mensch")
		})
	return t
}

func appendUnique(list []string, v ...string) []string {
	for _, x := range v {
		if !containsString(list, x) {
			list = append(list, x)
		}
	}
	return list
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func decodeHuman(s planStep) humanArgs {
	var a humanArgs
	_ = json.Unmarshal(s.Arguments, &a)
	return a
}

func decodeHumanResult(s planStep) humanResult {
	var r humanResult
	_ = json.Unmarshal(s.Result, &r)
	return r
}

// resolveHuman fills "{id}" in the link and check of step i with the ID in
// the result of the step it belongs to.
func resolveHuman(steps []planStep, i int) {
	a := decodeHuman(steps[i])
	if steps[i].Bound == 0 || !strings.Contains(a.Link+fmt.Sprint(a.Check), "{id}") {
		return
	}
	var id string
	for _, s := range steps {
		if s.Number == steps[i].Bound && len(s.Result) > 0 {
			var r struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(s.Result, &r)
			id = r.ID
		}
	}
	if id == "" {
		return
	}
	rep := func(v string) string { return strings.ReplaceAll(v, "{id}", url0(id)) }
	a.Link = rep(a.Link)
	if a.Check != nil {
		a.Check.EnvironmentID, a.Check.StackID, a.Check.RepositoryID = rep(a.Check.EnvironmentID), rep(a.Check.StackID), rep(a.Check.RepositoryID)
		a.Check.ZoneID = rep(a.Check.ZoneID)
	}
	steps[i].Arguments, _ = json.Marshal(a)
}

// url0 keeps IDs safe inside links.
func url0(id string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return -1
	}, id)
}

// humanDone tells whether CON10ER sees the action of a human step done.
func (h *handlers) humanDone(ctx context.Context, s planStep) bool {
	a := decodeHuman(s)
	c := a.Check
	if c == nil || strings.Contains(c.EnvironmentID+c.StackID+c.RepositoryID+c.ZoneID, "{id}") {
		return false
	}
	switch c.Kind {
	case "environment_connected":
		res, err := h.GetEnvironment(ctx, api.GetEnvironmentRequestObject{EnvId: c.EnvironmentID})
		if err != nil {
			return false
		}
		e, ok := res.(api.GetEnvironment200JSONResponse)
		return ok && e.Status == api.EnvironmentStatusOnline
	case "stack_secret":
		if _, err := h.stackEnv(ctx, auth.PermStackRead, c.StackID); err != nil {
			return false
		}
		list, err := h.opts.Store.ListStackSecrets(ctx, c.StackID)
		if err != nil {
			return false
		}
		for _, sec := range list {
			if sec.Name == c.Name {
				return true
			}
		}
	case humanCheckDNS:
		return h.dnsRecordsDone(ctx, c)
	case "backup_host_key":
		r, err := h.opts.Store.GetBackupRepository(ctx, c.RepositoryID)
		if err != nil {
			return false
		}
		var cfg struct {
			HostKey string `json:"hostKey"`
		}
		_ = json.Unmarshal([]byte(r.Config), &cfg)
		return cfg.HostKey != "" && r.HostKeyChangedAt == nil
	case humanCheckWildcardCNAME:
		z, err := h.loadDNSZone(ctx, auth.PermDNSRead, c.ZoneID)
		if err != nil || z.Mode != store.DNSModeAuthoritative {
			return false
		}
		return h.checkCNAME(ctx, c.Name, wildcardTarget(c.Name, z.Name)) == nil
	case "dns_delegation":
		z, err := h.loadDNSZone(ctx, auth.PermDNSRead, c.ZoneID)
		if err != nil || z.Mode != store.DNSModeAuthoritative {
			return false
		}
		maxAge := h.opts.DNS.DelegationCache
		if maxAge <= 0 {
			maxAge = 25 * time.Second
		}
		return h.delegationVisible(ctx, z, maxAge)
	}
	return false
}

// pauseForHuman stops a running plan at step i until a person is done.
func (h *handlers) pauseForHuman(ctx context.Context, r store.ApprovalRequest, steps []planStep, i int) {
	ok, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalApproved, store.ApprovalWaiting, time.Now().UTC(), "")
	if err != nil || !ok {
		h.log.ErrorContext(ctx, "pause plan for a person", "error", err, "approval", r.ID)
		return
	}
	a := decodeHuman(steps[i])
	h.audit(ctx, auditEntry{Action: "approval.wait", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: first(stepEnvs(steps)), Outcome: outcomeSuccess, Details: map[string]any{"step": i + 1, "kind": a.Kind}})
	h.notify(ctx, first(stepEnvs(steps)), message{event: eventApprovalRequested, severity: sevWarning,
		title: "Dein Schritt im Plan: " + r.Title, body: fmt.Sprintf("Schritt %d: %s", i+1, plainText(steps[i].Summary)),
		link: "/approvals/" + r.ID})
}

// canCompleteHuman tells whether p may mark step s of r as done: people
// with a session – the requester or anyone who could decide the plan.
func canCompleteHuman(ctx context.Context, p *principal, r store.ApprovalRequest, s planStep) bool {
	if p.User.Kind == store.UserKindService || p.Token != nil {
		return false
	}
	if a, ok := assistantFrom(ctx); ok && a.Assistant {
		return false
	}
	if r.RequestedByID == p.User.ID {
		for _, perm := range s.Permissions {
			held := p.Grants.Has(perm)
			if s.EnvironmentID != "" {
				held = p.Grants.HasEnv(perm, s.EnvironmentID)
			}
			if perm != "" && !held {
				return false
			}
		}
		return true
	}
	return holdsStepPerms(p, []planStep{s})
}

// waitingStep returns the index of the step a waiting plan waits for.
func waitingStep(steps []planStep) int {
	for i, s := range steps {
		if s.Status == stepWaiting {
			return i
		}
	}
	return -1
}

func (h *handlers) CompleteApprovalStep(ctx context.Context, req api.CompleteApprovalStepRequestObject) (api.CompleteApprovalStepResponseObject, error) {
	p, r, err := h.loadApproval(ctx, req.ApprovalId)
	if err != nil {
		return nil, err
	}
	h.approvalMu.Lock()
	defer h.approvalMu.Unlock()
	if r, err = h.opts.Store.GetApproval(ctx, r.ID); err != nil {
		return nil, err
	}
	steps := decodePlan(r)
	i := req.StepNumber - 1
	if r.Status != store.ApprovalWaiting || i < 0 || i >= len(steps) || i != waitingStep(steps) {
		return nil, errStatus(http.StatusConflict, "not_waiting", "Dieser Schritt wartet gerade nicht auf dich")
	}
	s := steps[i]
	if !canCompleteHuman(ctx, p, r, s) {
		h.audit(ctx, auditEntry{Action: "approval.step.complete", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
			Outcome: outcomeDenied, Details: map[string]any{"step": i + 1}})
		return nil, errStatus(http.StatusForbidden, "forbidden",
			"Den Schritt erledigt ein Mensch mit Anmeldesitzung: wer den Plan beantragt hat oder ihn freigeben dürfte")
	}
	var b api.ApprovalStepCompletion
	if req.Body != nil {
		b = *req.Body
	}
	a := decodeHuman(s)
	res := humanResult{CompletedBy: p.User.Username, CompletedAt: time.Now().UTC(), Comment: truncate(strings.TrimSpace(deref(b.Comment)), 500)}
	details := map[string]any{"step": i + 1, "kind": a.Kind}
	switch a.Kind {
	case humanHostKey:
		k, err := backup.ParseHostKey(strings.TrimSpace(deref(b.HostKey)))
		if err != nil {
			return nil, badRequest("hostKey: den abgerufenen und bestätigten Host-Schlüssel angeben")
		}
		res.HostKey, res.Fingerprint = k.Key, k.Fingerprint
		details["fingerprint"], details["host"] = k.Fingerprint, fmt.Sprintf("%s:%d", a.Host, a.Port)
	case humanSecret:
		v := deref(b.Secret)
		if strings.TrimSpace(v) == "" {
			return nil, badRequest("secret: Wert fehlt")
		}
		if h.opts.Secrets == nil {
			return nil, errSecretsMissing
		}
		res.Sealed = base64.StdEncoding.EncodeToString(h.opts.Secrets.Seal([]byte(v), humanSecretAAD+a.Ref))
	}
	steps[i].Result, _ = json.Marshal(res)
	steps[i].Status = stepSucceeded
	plan, _ := json.Marshal(steps)
	if err := h.opts.Store.SetApprovalPlan(ctx, r.ID, string(plan)); err != nil {
		return nil, err
	}
	if ok, err := h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalWaiting, store.ApprovalApproved, time.Now().UTC(), ""); err != nil {
		return nil, err
	} else if !ok {
		return nil, errStatus(http.StatusConflict, "not_waiting", "Der Plan wartet nicht mehr")
	}
	h.audit(ctx, auditEntry{Action: "approval.step.complete", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
		EnvironmentID: first(stepEnvs(steps)), Outcome: outcomeSuccess, Details: details})
	h.resumePlan(r.ID)
	r, err = h.opts.Store.GetApproval(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	out, err := h.toAPIApproval(ctx, p, r)
	if err != nil {
		return nil, err
	}
	return api.CompleteApprovalStep200JSONResponse(out), nil
}

// resumePlan continues a plan in the background.
func (h *handlers) resumePlan(id string) {
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		h.executePlan(id, false)
	}()
}

// pollWaiting completes waiting human steps whose action CON10ER sees done
// (e.g. the agent of a new host connected).
func (h *handlers) pollWaiting(ctx context.Context) {
	list, err := h.opts.Store.ListApprovals(ctx, store.ApprovalFilter{Statuses: []string{store.ApprovalWaiting}, Limit: 200})
	if err != nil {
		return
	}
	for _, r := range list {
		steps := decodePlan(r)
		i := waitingStep(steps)
		if i < 0 || decodeHuman(steps[i]).Check == nil {
			continue
		}
		p, err := h.requesterPrincipal(ctx, r)
		if err != nil {
			continue
		}
		if !h.humanDone(context.WithValue(ctx, ctxPrincipal, p), steps[i]) {
			continue
		}
		h.approvalMu.Lock()
		cur, err := h.opts.Store.GetApproval(ctx, r.ID)
		if err != nil || cur.Status != store.ApprovalWaiting || cur.Plan != r.Plan {
			h.approvalMu.Unlock()
			continue
		}
		steps[i].Status = stepSucceeded
		steps[i].Result, _ = json.Marshal(humanResult{CompletedBy: "CON10ER", CompletedAt: time.Now().UTC(), Automatic: true})
		plan, _ := json.Marshal(steps)
		ok := h.opts.Store.SetApprovalPlan(ctx, r.ID, string(plan)) == nil
		if ok {
			ok, _ = h.opts.Store.TransitionApproval(ctx, r.ID, store.ApprovalWaiting, store.ApprovalApproved, time.Now().UTC(), "")
		}
		h.approvalMu.Unlock()
		if ok {
			h.audit(ctx, auditEntry{Action: "approval.step.complete", ResourceType: "approval", ResourceID: r.ID, ResourceName: r.Title,
				Outcome: outcomeSuccess, Details: map[string]any{"step": i + 1, "automatic": true}})
			h.resumePlan(r.ID)
		}
	}
}

// humanSecret returns the value a person entered in the secret step ref of
// the running plan (or of the part it was split off from).
func (h *handlers) humanSecret(ctx context.Context, ref string) (string, error) {
	a, ok := assistantFrom(ctx)
	if !ok || a.ApprovalID == "" {
		return "", badRequest("Verweis auf einen Schritt nur in Plänen")
	}
	id := a.ApprovalID
	for range 25 {
		r, err := h.opts.Store.GetApproval(ctx, id)
		if err != nil {
			break
		}
		for _, s := range decodePlan(r) {
			if s.Tool != toolHumanStep || decodeHuman(s).Ref != ref || s.Status != stepSucceeded {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(decodeHumanResult(s).Sealed)
			if err != nil || h.opts.Secrets == nil {
				break
			}
			v, err := h.opts.Secrets.Open(raw, humanSecretAAD+ref)
			if err != nil {
				break
			}
			return string(v), nil
		}
		if r.ParentID == "" {
			break
		}
		id = r.ParentID
	}
	return "", errStatus(http.StatusConflict, "secret_missing", "Der Wert aus dem Schritt für den Menschen fehlt")
}

// hostKeyFromPlan returns the host key a person confirmed for host:port in
// the running plan (or the part it was split off from).
func (h *handlers) hostKeyFromPlan(ctx context.Context, host string, port int) string {
	a, ok := assistantFrom(ctx)
	if !ok || a.ApprovalID == "" {
		return ""
	}
	id := a.ApprovalID
	for range 25 {
		r, err := h.opts.Store.GetApproval(ctx, id)
		if err != nil {
			return ""
		}
		for _, s := range decodePlan(r) {
			if s.Tool != toolHumanStep || s.Status != stepSucceeded {
				continue
			}
			ha := decodeHuman(s)
			if ha.Kind == humanHostKey && strings.EqualFold(ha.Host, host) && ha.Port == port {
				if k := decodeHumanResult(s).HostKey; k != "" {
					return k
				}
			}
		}
		if r.ParentID == "" {
			return ""
		}
		id = r.ParentID
	}
	return ""
}

// toAPIHuman describes a human step for the API (never the sealed value).
func toAPIHuman(ctx context.Context, p *principal, r store.ApprovalRequest, s planStep) *api.PlanStepHuman {
	a := decodeHuman(s)
	out := &api.PlanStepHuman{Kind: api.PlanStepHumanKind(a.Kind), Instruction: a.Instruction, Detail: nonEmpty(a.Detail),
		Link: nonEmpty(a.Link), LinkLabel: nonEmpty(a.LinkLabel), Host: nonEmpty(a.Host), Label: nonEmpty(a.Label),
		EnvironmentId: nonEmpty(a.EnvironmentID)}
	if a.Port > 0 {
		out.Port = ptr(a.Port)
	}
	if a.Check != nil {
		out.AutoCheck = ptr(a.Check.Kind)
		out.DnsProvider = nonEmpty(a.Check.Provider)
	}
	if s.Status == stepWaiting && r.Status == store.ApprovalWaiting {
		out.CanComplete = ptr(canCompleteHuman(ctx, p, r, s))
	}
	if s.Status == stepSucceeded {
		res := decodeHumanResult(s)
		out.CompletedBy, out.Fingerprint = nonEmpty(res.CompletedBy), nonEmpty(res.Fingerprint)
		if !res.CompletedAt.IsZero() {
			out.CompletedAt = ptr(res.CompletedAt)
		}
	}
	return out
}
