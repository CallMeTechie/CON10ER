package store

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Personal data of the audit log. An event is split when it is written:
// audit_events keeps what happened (time, action, IDs, outcome), and
// audit_personal keeps what names or describes a person. The hash chain
// covers a digest of each personal part with a random salt that is stored
// next to it. Deleting a part removes text and salt together: the digest
// stays, the chain still verifies, and nobody can test guesses against it.

// Parts of the personal data of an event. Each has its own salt and can be
// deleted on its own: deleting what an event says about one person keeps
// who did it.
const (
	// AuditPartActor is who acted: name, IP address, user agent.
	AuditPartActor = 1
	// AuditPartSubject is whom or what the event describes, where that is
	// a person or a customer.
	AuditPartSubject = 2
	// auditPartContext is every other text of an event in a cloud tenant
	// (names of stacks, domains, files). It is shown as it is, but goes
	// with the tenant: names there often contain the customer's name.
	auditPartContext = 3
)

var auditParts = [...]int{AuditPartActor, AuditPartSubject, auditPartContext}

// auditPart is the content of one part.
type auditPart struct {
	salt string
	name string // actor name or resource name
	auditPartData
}

type auditPartData struct {
	IP         string         `json:"ip,omitempty"`
	UserAgent  string         `json:"ua,omitempty"`
	ResourceID string         `json:"id,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

func (p *auditPart) empty() bool {
	return p.name == "" && p.IP == "" && p.UserAgent == "" && p.ResourceID == "" && len(p.Details) == 0
}

func (p *auditPart) encode() string {
	b, _ := json.Marshal(p.auditPartData) // cannot fail: the details came from JSON
	return string(b)
}

func newAuditSalt() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// auditDigest is what the hash chain covers instead of the text.
func auditDigest(part int, salt, name, data string) string {
	key, _ := hex.DecodeString(salt)
	m := hmac.New(sha256.New, key)
	b, _ := json.Marshal([]any{part, name, data})
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil))
}

// encodeDigests and decodeDigests convert the digests of an event to the
// column audit_events.personal: "1:<hex>,2:<hex>".
func encodeDigests(d map[int]string) string {
	var out []string
	for _, p := range auditParts {
		if d[p] != "" {
			out = append(out, strconv.Itoa(p)+":"+d[p])
		}
	}
	return strings.Join(out, ",")
}

func decodeDigests(s string) map[int]string {
	out := map[int]string{}
	for _, f := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(f, ":"); ok && len(k) == 1 {
			out[int(k[0]-'0')] = v
		}
	}
	return out
}

// ---- what is personal ----

// auditRule says what is personal in the events of an action, besides the
// actor, the keys in auditPersonalKeys and every text with an e-mail address.
type auditRule struct {
	// name: the resource name is a person or a customer.
	name bool
	// keys are details that describe a person, at any depth.
	keys []string
	// all: everything (actions this release does not know).
	all bool
}

// auditPersonalKeys are details that are personal in every action.
var auditPersonalKeys = []string{
	"approvedBy", "onBehalfOf", "requestedBy", "operator", "email", "pendingEmail", "ip", "remote", "username", "vendorName", "contactEmail",
	"externalId", "tokenName",
}

// auditActorKeys are details about who acted; they belong to that part.
var auditActorKeys = []string{"tokenName", "operator"}

// auditKeepKeys always stay in the event: they mark what kind of access it was.
var auditKeepKeys = []string{"platform", "tokenId", "importedBy", "importedId", "importedActorId"}

var emailInText = regexp.MustCompile(`([^\s@<>"'(),;:/\[\]]+)@[^\s@<>"'(),;:/\[\]]+\.[A-Za-z]{2,}`)

// namesAddress reports whether s contains an e-mail address. "git@host" is
// the usual form of a repository.
func namesAddress(s string) bool {
	if !strings.Contains(s, "@") {
		return false
	}
	return slices.ContainsFunc(emailInText.FindAllStringSubmatch(s, -1), func(m []string) bool { return m[1] != "git" })
}

// auditPersonal and auditPlain name every action exactly once;
// TestAuditActions fails for a new action until it is in one of them.
// Service accounts, system jobs, stacks, hosts and domains are no persons.
var auditPersonal = map[string]auditRule{
	"approval.approve": {keys: []string{"comment"}}, "approval.approved": {keys: []string{"comment"}},
	"approval.cancel": {keys: []string{"comment"}}, "approval.reject": {keys: []string{"comment"}},
	"approval.expire":           {keys: []string{"comment"}},
	"assistant.autonomy.update": {name: true},
	// The title of a chat is taken from what the person wrote.
	"assistant.chat":           {name: true},
	"assistant.share.limit":    {name: true},
	"assistant.sharing.update": {keys: []string{"tenants"}},

	"auth.login": {name: true}, "auth.logout": {name: true}, "auth.setup": {name: true},
	"auth.mfa.recovery.regenerate": {name: true}, "auth.mfa.totp.disable": {name: true}, "auth.mfa.totp.enable": {name: true},
	"auth.mfa.verify": {name: true}, "auth.password.forgot": {name: true}, "auth.password.reset": {name: true},
	"auth.session.revoke": {name: true}, "auth.webauthn.delete": {name: true}, "auth.webauthn.register": {name: true},

	"cloud.cleanup":       {name: true},
	"cloud.tenant.create": {name: true, keys: []string{"slug", "admin"}},
	// Older entries hold file names with the short name of the customer.
	"cloud.tenant.delete": {keys: []string{"fullBackupsRemoteFailed"}},
	"cloud.tenant.invite": {name: true}, "cloud.tenant.state": {name: true, keys: []string{"reason"}},
	"cloud.tenant.update": {name: true, keys: []string{"name", "slug", "reason"}},

	// The addresses of a home connection.
	"dns.dyndns":             {keys: []string{"ipv4", "ipv6", "old"}},
	"edge.route_user.create": {name: true}, "edge.route_user.delete": {name: true}, "edge.route_user.update": {name: true},

	"fullbackup.tenant.export": {name: true}, "fullbackup.tenant.remind": {name: true},
	"groupsync.apply": {name: true}, "host.shell.grant": {keys: []string{"user"}},
	"idp.create": {keys: []string{"bindDn"}}, "idp.update": {keys: []string{"bindDn"}},
	"role.binding.create": {keys: []string{"subject"}},

	"scan.exception.create": {keys: []string{"reason"}}, "scan.exception.delete": {keys: []string{"reason"}},
	"scan.exception.update": {keys: []string{"reason", "oldReason"}}, "scan.policy.override": {keys: []string{"reason"}},
	"scan.module.offer":            {name: true},
	"settings.system_email.update": {keys: []string{"from"}}, "settings.system_email.test": {keys: []string{"to"}},

	"support.remote.connect": {keys: []string{"vendor", "boundTo"}}, "support.remote.end": {keys: []string{"vendor"}},
	"support.remote.grant": {keys: []string{"tenants"}}, "support.remote.note": {keys: []string{"text"}},
	"support.ticket.create": ticketRule, "support.ticket.download": ticketRule, "support.ticket.escalate": ticketRule,
	"support.ticket.file": ticketRule, "support.ticket.followup": ticketRule, "support.ticket.forward": ticketRule,
	"support.ticket.note": ticketRule, "support.ticket.release": ticketRule, "support.ticket.reply": ticketRule,
	"support.ticket.status": ticketRule, "support.ticket.vendor": ticketRule,

	"tenant.address.assign": {keys: []string{"tenant"}}, "tenant.address.create": {keys: []string{"tenant"}},
	"tenant.host.assign": {keys: []string{"tenant"}}, "tenant.host.unassign": {keys: []string{"tenant"}},
	"tenant.create": tenantRule, "tenant.delete": tenantRule, "tenant.suspend": tenantRule, "tenant.switch": tenantRule,
	"tenant.update": tenantRule,

	"token.create": {name: true, keys: []string{"owner"}}, "token.revoke": {name: true, keys: []string{"owner"}},

	"user.avatar.delete": userRule, "user.avatar.update": userRule, "user.create": userRule, "user.delete": userRule,
	"user.email.change": userRule, "user.email.confirm": userRule, "user.email.revert": userRule, "user.identity.link": userRule,
	"user.identity.unlink": userRule, "user.invite.accept": userRule, "user.invite.resend": userRule, "user.password.change": userRule,
	"user.profile.update": userRule, "user.update": userRule,

	"vault.entry.use": {keys: []string{"actor"}},

	"viewas.blocked": {keys: []string{"title"}}, "viewas.confirm": {name: true}, "viewas.end": {name: true}, "viewas.extend": {name: true},
	"viewas.page": {keys: []string{"title"}}, "viewas.start": {name: true, keys: []string{"reason", "tenant"}},
	"viewas.tool": {keys: []string{"title"}},
}

var (
	userRule   = auditRule{name: true, keys: []string{"displayName"}}
	tenantRule = auditRule{name: true, keys: []string{"name", "slug", "provider"}}
	ticketRule = auditRule{keys: []string{"subject", "file"}}
)

// auditPlain are the actions without personal data of their own.
var auditPlain = map[string]bool{}

func init() {
	for _, a := range strings.Fields(auditPlainActions) {
		auditPlain[a] = true
	}
}

const auditPlainActions = `
	agent.certificate.renew agent.connect agent.disconnect agent.enroll alert_rule.create alert_rule.delete alert_rule.test alert_rule.update
	app.catalog.create app.catalog.delete app.catalog.refresh app.catalog.update app.install app.setup.keep app.setup.open app.setup.protect app.update
	approval.execute approval.hold approval.pause approval.request approval.reschedule approval.rule.update approval.secret.choose approval.secret.reveal
	approval.split approval.step.complete approval.stopped approval.undo approval.wait assistant.access.cleanup assistant.disable assistant.enable
	assistant.mcp.connect assistant.provider.update assistant.rules.update assistant.settings.update assistant.tool.call assistant.window.create
	assistant.window.delete assistant.window.update audit.anchor audit.convert audit.export audit.personal.erase audit.personal.expire
	audit.personal.settings audit.reveal audit.verify backup.database_restore_instructions backup.policy.create backup.policy.delete backup.policy.update
	backup.repository.create backup.repository.delete backup.repository.host_key_changed backup.repository.init backup.repository.update backup.restore
	cloud.host.add cloud.host.remove cloud.host.update cloud.leftover.delete cloud.move.cancel cloud.move.start cloud.settings.update cloud.shop.confirm cloud.shop.connect cloud.shop.disconnect cloud.shop.rotate
	container.exec container.kill container.logs.download container.pause container.remove container.restart container.start container.stop
	container.unpause dns.delegation.apply dns.record.create dns.record.delete dns.records.set dns.token.check dns.tsig.reveal dns.wildcard.apply
	dns.zone.create dns.zone.delete dns.zone.update edge.kubernetes.apply edge.login edge.wildcard.create edge.wildcard.delete edge.wildcard.issue
	edge.wildcard.update environment.connection.update environment.create environment.delete environment.enrollment.create environment.host_shell.disable
	environment.host_shell.enable environment.labels environment.scan_settings environment.update file.delete file.download file.helper.pull file.mkdir
	file.read file.rename file.upload file.write fullbackup.check fullbackup.create fullbackup.delete fullbackup.download fullbackup.import
	fullbackup.import.unlock fullbackup.key.passphrase fullbackup.key.recovery fullbackup.key.setup fullbackup.schedule.update fullbackup.server.create
	fullbackup.server.restore fullbackup.test_restore fullbackup.undo gatecontrol.connect gatecontrol.disconnect gatecontrol.sync gateway.pair
	gateway.remove gateway.setup gateway.update git.configure git.connect git.credential.create git.credential.delete git.credential.update git.deploy
	git.disconnect git.request.merged git.sync git.webhook.delete git.webhook.rotate git.writeback group.create group.delete group.member.add
	group.member.remove group.update handbook.feedback host.shell.end host.shell.start idp.delete idp.mappings.update idp.test image.pull image.remove
	incident.acknowledge ingress.update job.cancel job.create job.finish kubernetes.manifest.apply kubernetes.pod.exec kubernetes.workload.restart
	kubernetes.workload.scale license.activate license.addon.add license.addon.remove license.check license.eol_import license.import license.keys_import
	license.remove monitoring.prometheus.update network.remove notification.channel.create notification.channel.delete notification.channel.test
	notification.channel.update notification.rule.create notification.rule.delete notification.rule.update oauth.consent oauth.code_reuse oauth.deny oauth.refresh_reuse
	oauth.revoke oauth.token.issue proxy.certificate.retry proxy.route.create proxy.route.delete proxy.route.update proxy.settings.update registry.create
	registry.delete registry.test registry.update resources.prune role.binding.delete role.create role.delete role.update scan.assess scan.delete scan.export
	scan.external.domain.add scan.external.domain.delete scan.external.domain.update scan.external.domain.verify scan.kubernetes.settings
	scan.module.billing.export scan.module.book scan.module.cancel scan.module.cap scan.module.export scan.module.run.delete scan.module.secret.move
	scan.policy.block scan.policy.create scan.policy.delete scan.policy.update schedule.create schedule.delete schedule.fire schedule.update
	service_account.create service_account.delete service_account.update settings.auth.update settings.scan_modules.update settings.scanning.update
	settings.system_email.delete stack.create stack.delete stack.deploy stack.domain.adopt stack.domain.apply stack.domain.deploy_held stack.domain.remove
	stack.down stack.draft.save stack.group.clear stack.group.delete stack.group.rename stack.group.set stack.pull stack.recreate stack.restart
	stack.rollback stack.secret.delete stack.secret.move_to_vault stack.secret.reveal stack.secret.set stack.start stack.stop status_page.create
	status_page.delete status_page.update support.access.update support.bundle support.ticket.cleanup swarm.config.create swarm.config.remove
	swarm.network.create swarm.node.availability swarm.secret.create swarm.secret.remove swarm.service.create swarm.service.image swarm.service.remove
	swarm.service.restart swarm.service.resume swarm.service.rollback swarm.service.scale swarm.stack.deploy swarm.stack.remove system.start
	tenant.address.delete tenant.scanning.assessment tenant.scanning.update terminal.recording.download tls.renew tls.update update.agent update.check update.server update.settings
	uptime_check.create uptime_check.delete uptime_check.update vault.entry.create vault.entry.delete vault.entry.rotate vault.entry.test
	vault.entry.update volume.remove`

// AuditActionClassified reports whether it is decided what is personal in
// the events of an action.
func AuditActionClassified(action string) bool {
	_, ok := auditPersonal[action]
	return ok != auditPlain[action]
}

func auditRuleOf(action string) auditRule {
	if r, ok := auditPersonal[action]; ok {
		return r
	}
	return auditRule{all: !auditPlain[action]}
}

// ---- splitting ----

// technicalID matches the IDs CON10ER makes up itself.
var technicalID = regexp.MustCompile(`^[0-9a-fA-F-]{8,}$`)

// split takes the personal data out of e. serviceActor means that the actor
// is a service account, cloud that the tenant of the event is a customer of
// CON10ER Cloud. e keeps what is not personal.
func (e *AuditEvent) split(serviceActor, cloud bool) map[int]*auditPart {
	parts := map[int]*auditPart{AuditPartActor: {}, AuditPartSubject: {}, auditPartContext: {}}
	act, sub, rest := parts[AuditPartActor], parts[AuditPartSubject], parts[auditPartContext]
	rule := auditRuleOf(e.Action)
	person := personalActor(e.ActorType, e.ActorName, serviceActor)
	if person {
		act.name, e.ActorName = e.ActorName, ""
	}
	act.IP, act.UserAgent, e.SourceIP, e.UserAgent = e.SourceIP, e.UserAgent, "", ""
	if e.ResourceName != "" && (rule.name || rule.all || namesAddress(e.ResourceName)) {
		sub.name, e.ResourceName = e.ResourceName, ""
	}
	if e.Details != "" && e.Details != "{}" {
		d, ok := decodeDetails(e.Details)
		if !ok {
			// No JSON object: only possible in events from a backup file.
			sub.Details, d = map[string]any{"raw": e.Details}, map[string]any{}
		} else {
			moved := false
			d, moved = splitDetails(d, "", rule, person, act, sub)
			if !moved && !cloud {
				d = nil // unchanged: keep the text as it is
			}
		}
		if cloud && len(d) > 0 {
			rest.Details = map[string]any{}
			for k, v := range d {
				if !slices.Contains(auditKeepKeys, k) {
					rest.Details[k] = v
					delete(d, k)
				}
			}
		}
		if d != nil {
			e.Details = encodeDetails(d)
		}
	}
	if cloud {
		rest.name, e.ResourceName = e.ResourceName, ""
		if e.ResourceID != "" && !technicalID.MatchString(e.ResourceID) {
			rest.ResourceID, e.ResourceID = e.ResourceID, ""
		}
	}
	for k, p := range parts {
		if p.empty() {
			delete(parts, k)
		}
	}
	return parts
}

// personalActor reports whether the actor name names a person. System and
// service accounts do not; "job:<name>" is work a person started.
func personalActor(typ, name string, service bool) bool {
	if name == "" {
		return false
	}
	switch typ {
	case "system", "webhook":
		return strings.HasPrefix(name, "job:") || namesAddress(name)
	case "service":
		return false
	case "assistant":
		return !service
	}
	return true
}

func decodeDetails(s string) (map[string]any, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var d map[string]any
	if dec.Decode(&d) != nil || d == nil {
		return nil, false
	}
	return d, true
}

func encodeDetails(d map[string]any) string {
	if len(d) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(d)
	return string(b)
}

// splitDetails moves the personal values of d into the parts, at the same
// place in an object of the same shape, so that mergeDetails restores it.
func splitDetails(d map[string]any, parent string, rule auditRule, personActs bool, act, sub *auditPart) (map[string]any, bool) {
	keep, moved := make(map[string]any, len(d)), false
	for k, v := range d {
		if parent == "" && slices.Contains(auditKeepKeys, k) {
			keep[k] = v
			continue
		}
		if personalDetail(parent, k, v, rule, personActs) {
			moved = true
			p := sub
			if parent == "remoteSupport" || slices.Contains(auditActorKeys, k) {
				p = act
			}
			if p.Details == nil {
				p.Details = map[string]any{}
			}
			p.Details[k] = v
			continue
		}
		child, ok := v.(map[string]any)
		if !ok {
			keep[k] = v
			continue
		}
		a, s := &auditPart{}, &auditPart{}
		c, m := splitDetails(child, k, rule, personActs, a, s)
		if !m {
			keep[k] = v
			continue
		}
		moved = true
		for from, to := range map[*auditPart]*auditPart{a: act, s: sub} {
			if len(from.Details) > 0 {
				if to.Details == nil {
					to.Details = map[string]any{}
				}
				to.Details[k] = from.Details
			}
		}
		if len(c) > 0 {
			keep[k] = c
		}
	}
	return keep, moved
}

func personalDetail(parent, key string, v any, rule auditRule, personActs bool) bool {
	switch {
	case rule.all:
		return true
	case key == "tokenName":
		return personActs // the token of a service account is no person's
	case parent == "viewAs" && key == "for", parent == "remoteSupport" && key == "vendor":
		return true
	case slices.Contains(auditPersonalKeys, key), slices.Contains(rule.keys, key):
		return !emptyValue(v)
	}
	return mentionsAddress(v)
}

func emptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	}
	return false
}

// mentionsAddress looks for e-mail addresses in a text or a list; objects
// are searched key by key.
func mentionsAddress(v any) bool {
	switch x := v.(type) {
	case string:
		return namesAddress(x)
	case []any:
		return slices.ContainsFunc(x, func(i any) bool {
			if m, ok := i.(map[string]any); ok {
				for _, e := range m {
					if mentionsAddress(e) {
						return true
					}
				}
				return false
			}
			return mentionsAddress(i)
		})
	}
	return false
}

// mergeDetails puts the values of add back into d.
func mergeDetails(d, add map[string]any) {
	for k, v := range add {
		have, ok1 := d[k].(map[string]any)
		more, ok2 := v.(map[string]any)
		if ok1 && ok2 {
			mergeDetails(have, more)
			continue
		}
		d[k] = v
	}
}

// ---- masking ----

// AuditDataState tells what an event shows of a kind of personal data.
type AuditDataState string

// States of personal data.
const (
	AuditDataNone    AuditDataState = "none"    // the event has none
	AuditDataMasked  AuditDataState = "masked"  // partly hidden
	AuditDataShown   AuditDataState = "shown"   // revealed
	AuditDataDeleted AuditDataState = "deleted" // was deleted
)

// AuditDataStates are the states of who acted and of whom or what the
// event describes.
type AuditDataStates struct{ Actor, Resource AuditDataState }

// Data returns the states of e as it is (not masked).
func (e *AuditEvent) Data() AuditDataStates { return e.dataStates(AuditDataShown) }

func (e *AuditEvent) dataStates(present AuditDataState) AuditDataStates {
	of := func(p int) AuditDataState {
		switch {
		case e.parts[p] != nil:
			return present
		case e.digests[p] != "":
			return AuditDataDeleted
		}
		return AuditDataNone
	}
	s := AuditDataStates{of(AuditPartActor), of(AuditPartSubject)}
	if s.Resource == AuditDataNone && of(auditPartContext) == AuditDataDeleted {
		s.Resource = AuditDataDeleted
	}
	// An event of a person without a name came from a backup that was made
	// after the deletion.
	if s.Actor == AuditDataNone && e.ActorName == "" && (e.ActorType == "user" || e.ActorType == "token" || e.ActorType == "assistant") {
		s.Actor = AuditDataDeleted
	}
	return s
}

// Masked returns a copy of e with its personal data partly hidden: the only
// form that leaves the server unless someone reveals an event.
func (e AuditEvent) Masked() (AuditEvent, AuditDataStates) {
	states := e.dataStates(AuditDataMasked)
	masked := map[int]*auditPart{}
	for k, p := range e.parts {
		c := *p
		if k != auditPartContext {
			c.name, c.UserAgent = MaskText(p.name), maskUserAgent(p.UserAgent)
			if p.IP != "" {
				c.IP = maskIP(p.IP)
			}
			c.Details = maskDetails(p.Details)
		}
		masked[k] = &c
	}
	e.parts = masked
	e.restore()
	return e, states
}

// MaskedAuditName returns the resource name of an event as the log shows it.
func MaskedAuditName(action, name string) string {
	if r := auditRuleOf(action); r.name || r.all || namesAddress(name) {
		return MaskText(name)
	}
	return name
}

// restore fills the fields of e from its plain values and its parts.
func (e *AuditEvent) restore() {
	e.ActorName, e.SourceIP, e.UserAgent, e.ResourceID, e.ResourceName, e.Details = e.plain.actorName, e.plain.sourceIP, e.plain.userAgent,
		e.plain.resourceID, e.plain.resourceName, e.plain.details
	var d map[string]any
	for _, k := range auditParts {
		p := e.parts[k]
		if p == nil {
			continue
		}
		if k == AuditPartActor {
			if p.name != "" {
				e.ActorName = p.name
			}
			e.SourceIP, e.UserAgent = p.IP, p.UserAgent
		} else {
			if p.name != "" {
				e.ResourceName = p.name
			}
			if p.ResourceID != "" {
				e.ResourceID = p.ResourceID
			}
		}
		if len(p.Details) > 0 {
			if d == nil {
				if d, _ = decodeDetails(e.plain.details); d == nil {
					d = map[string]any{}
				}
			}
			mergeDetails(d, cloneDetails(p.Details))
		}
	}
	if d != nil {
		e.Details = encodeDetails(d)
	}
}

func cloneDetails(d map[string]any) map[string]any {
	out := make(map[string]any, len(d))
	for k, v := range d {
		if m, ok := v.(map[string]any); ok {
			v = cloneDetails(m)
		}
		out[k] = v
	}
	return out
}

func maskDetails(d map[string]any) map[string]any {
	if d == nil {
		return nil
	}
	out := make(map[string]any, len(d))
	for k, v := range d {
		out[k] = maskValue(v)
	}
	return out
}

func maskValue(v any) any {
	switch x := v.(type) {
	case string:
		return MaskText(x)
	case map[string]any:
		return maskDetails(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = maskValue(e)
		}
		return out
	case nil:
		return nil
	}
	return maskStars
}

const maskStars = "***"

// MaskText hides most of a text that names a person: "ma***",
// "m***@e***.de", "203.0.***.***".
func MaskText(s string) string {
	if s == "" {
		return ""
	}
	for _, p := range []string{"assistant:", "job:"} {
		if rest, ok := strings.CutPrefix(s, p); ok {
			return p + MaskText(rest)
		}
	}
	// "anna für bert" and "Hersteller-Support (Marc Backes)"
	if a, b, ok := strings.Cut(s, " für "); ok && a != "" && b != "" && !strings.Contains(a, " ") {
		return MaskText(a) + " für " + MaskText(b)
	}
	if rest, ok := strings.CutPrefix(s, "Hersteller-Support ("); ok && strings.HasSuffix(rest, ")") {
		return "Hersteller-Support (" + MaskText(strings.TrimSuffix(rest, ")")) + ")"
	}
	if local, domain, ok := strings.Cut(s, "@"); ok && local != "" && domain != "" && !strings.ContainsAny(s, " \t\n") {
		out := firstRunes(local, 1) + maskStars + "@" + firstRunes(domain, 1) + maskStars
		if i := strings.LastIndexByte(domain, '.'); i > 0 {
			out += domain[i:]
		}
		return out
	}
	if m := maskIP(s); m != maskStars {
		return m
	}
	if utf8.RuneCountInString(s) <= 3 {
		return firstRunes(s, 1) + maskStars
	}
	return firstRunes(s, 2) + maskStars
}

func firstRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// maskIP keeps the start of an address (with or without a port); "***" for
// anything else.
func maskIP(s string) string {
	host := s
	if h, _, err := net.SplitHostPort(s); err == nil {
		host = h
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return maskStars
	}
	a = a.Unmap()
	b := a.AsSlice()
	if a.Is4() {
		return strconv.Itoa(int(b[0])) + "." + strconv.Itoa(int(b[1])) + "." + maskStars + "." + maskStars
	}
	hx := func(i int) string {
		s := strings.TrimLeft(hex.EncodeToString(b[i:i+2]), "0")
		if s == "" {
			return "0"
		}
		return s
	}
	return hx(0) + ":" + hx(2) + ":" + maskStars
}

// maskUserAgent reduces a user agent to browser and system.
func maskUserAgent(ua string) string {
	if ua == "" {
		return ""
	}
	pick := func(pairs [][2]string) string {
		for _, p := range pairs {
			if strings.Contains(ua, p[0]) {
				return p[1]
			}
		}
		return ""
	}
	system := pick([][2]string{{"Android", "Android"}, {"iPhone", "iOS"}, {"iPad", "iOS"}, {"Windows", "Windows"}, {"Mac OS", "macOS"}, {"CrOS", "ChromeOS"}, {"Linux", "Linux"}})
	program := pick([][2]string{{"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"}, {"Edg", "Edge"}, {"OPR/", "Opera"}, {"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}})
	if program == "" {
		// curl/8.5.0, Go-http-client/1.1: the product without its version.
		program, _, _ = strings.Cut(ua, "/")
		if !plainProduct.MatchString(program) {
			program = maskStars
		}
	}
	if system == "" {
		return program
	}
	return program + " / " + system
}

var plainProduct = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 ._-]{0,31}$`)

// decodePart reads a stored part.
func decodePart(salt, name, data string) (*auditPart, error) {
	p := &auditPart{salt: salt, name: name}
	dec := json.NewDecoder(bytes.NewReader([]byte(data)))
	dec.UseNumber()
	return p, dec.Decode(&p.auditPartData)
}
