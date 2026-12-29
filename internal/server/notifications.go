package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/notify"
	"github.com/callmetechie/con10er/internal/store"
)

// Notification events.
const (
	eventJobFailed            = "job.failed"
	eventScanCompleted        = "scan.completed"
	eventImageUpdateAvailable = "image.update_available"
	eventStackDeploySucceeded = "stack.deploy.succeeded"
	eventStackDeployFailed    = "stack.deploy.failed"
	eventGitSyncFailed        = "git.sync.failed"
	eventAgentConnected       = "agent.connected"
	eventAgentDisconnected    = "agent.disconnected"
	eventAuthLockout          = "auth.lockout"
	eventTest                 = "notification.test"
)

const (
	sevInfo     = notify.SeverityInfo
	sevWarning  = notify.SeverityWarning
	sevError    = notify.SeverityError
	sevCritical = notify.SeverityCritical
)

type eventInfo struct {
	name, description string
	severity          notify.Severity
}

var notificationEvents = []eventInfo{
	{eventJobFailed, "Ein Job ist endgültig fehlgeschlagen (nach allen Versuchen) oder ein Zeitplan konnte keinen Job starten", sevError},
	{eventScanCompleted, "Ein Schwachstellen-Scan ist fertig; Schweregrad nach dem schwersten Befund (kritisch → critical, hoch → error, mittel → warning)", sevWarning},
	{eventScanModuleQuota, "Ein Kontingent der Scanner-Module ist zu 80 % oder 100 % verbraucht", sevWarning},
	{eventScanModuleUnchecked, "Ein Deploy lief ohne Prüfung eines Scanner-Moduls, weil das Kontingent aufgebraucht ist", sevWarning},
	{eventExternalCertificate, "Der Externe Scan sieht ein Zertifikat, das in weniger als 14 Tagen abläuft oder abgelaufen ist", sevWarning},
	{eventExternalGrade, "Der Externe Scan bewertet eine Domain schlechter als bei der letzten Prüfung", sevWarning},
	{eventImageUpdateAvailable, "Für ein verwendetes Image ist ein neuerer Stand in der Registry verfügbar", sevInfo},
	{eventStackDeploySucceeded, "Ein Stack wurde erfolgreich deployt", sevInfo},
	{eventStackDeployFailed, "Ein Stack-Deploy ist fehlgeschlagen", sevError},
	{eventGitSyncFailed, "Der Git-Abgleich eines Stacks ist fehlgeschlagen (neuer Fehler)", sevError},
	{eventAgentConnected, "Ein Agent hat sich verbunden", sevInfo},
	{eventAgentDisconnected, "Die Verbindung zu einem Agenten ist abgerissen", sevWarning},
	{eventBackupSucceeded, "Eine Sicherung (Backup-Richtlinie) ist erfolgreich durchgelaufen", sevInfo},
	{eventBackupFailed, "Eine Sicherung oder die Prüfung eines Backup-Ziels ist endgültig fehlgeschlagen", sevError},
	{eventFullBackupFailed, "Eine Komplettsicherung ist fehlgeschlagen (z. B. Backup-Ziel nicht erreichbar)", sevError},
	{eventFullBackupCheckFailed, "Die wöchentliche Prüfung einer Komplettsicherung hat einen Fehler gefunden", sevError},
	{eventFullBackupImported, "Eine Sicherung wurde in den Mandanten eingespielt oder rückgängig gemacht", sevInfo},
	{eventApprovalRequested, "Eine Freigabe-Anfrage (Plan des KI-Assistenten oder eines Kontos) wartet auf Entscheidung", sevWarning},
	{eventApprovalDecided, "Eine Freigabe-Anfrage wurde freigegeben oder abgelehnt", sevInfo},
	{eventApprovalExecuted, "Ein freigegebener Plan wurde ausgeführt", sevInfo},
	{eventApprovalFailed, "Ein freigegebener Plan ist fehlgeschlagen oder wurde abgebrochen", sevError},
	{eventAssistantLimit, "Der KI-Assistent hat sein Tageslimit für Aktionen erreicht", sevWarning},
	{eventAssistantShareLimit, "Ein Mandant hat 80 % oder 100 % seines Monatslimits für den KI-Anbieter des Betreibers erreicht", sevWarning},
	{eventAuthLockout, "Ein Benutzerkonto wurde wegen zu vieler Fehlversuche vorübergehend gesperrt", sevWarning},
	{eventUpdateAvailable, "Eine neue, signaturgeprüfte Version von CON10ER ist verfügbar", sevInfo},
}

// message is an event before it is routed to channels.
type message struct {
	event    string
	severity notify.Severity
	title    string
	body     string
	link     string // path in the web UI, e.g. /jobs/<id>
}

// notifier delivers messages to channels.
type notifier struct {
	opts notify.Options
	sem  chan struct{}
	wg   sync.WaitGroup

	mu      sync.Mutex
	lockout map[string]time.Time // user → lock end already notified
	closed  bool                 // no new deliveries after close
}

// close stops accepting deliveries and waits for running ones.
func (n *notifier) close() {
	n.mu.Lock()
	n.closed = true
	n.mu.Unlock()
	n.wg.Wait()
}

func newNotifier(o Options) *notifier {
	d := &netguard.Dialer{Policy: o.NotifyPolicy}
	return &notifier{opts: notify.Options{HTTPClient: d.Client(15 * time.Second), DialContext: d.DialContext, UserAgent: "con10er"},
		sem: make(chan struct{}, 8), lockout: map[string]time.Time{}}
}

// notify routes a message to the channels whose rules match and delivers it
// in the background. envID may be empty for events without environment.
func (h *handlers) notify(ctx context.Context, envID string, m message) {
	if h.opts.Store == nil || h.notifier == nil || quietForCustomer(ctx, m.event) {
		return
	}
	n := h.notifier
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	n.wg.Add(1)
	n.mu.Unlock()
	go func() {
		defer n.wg.Done()
		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		h.dispatch(bctx, envID, m)
		h.mailUsers(bctx, envID, m)
	}()
}

func ruleMatches(r store.NotificationRule, event, envID string, sev notify.Severity) bool {
	if !r.Enabled {
		return false
	}
	if len(r.Events) > 0 && !slices.ContainsFunc(r.Events, func(p string) bool { return notify.MatchEvent(p, event) }) {
		return false
	}
	if len(r.Environments) > 0 && !slices.Contains(r.Environments, envID) {
		return false
	}
	return r.MinSeverity == "" || sev.Rank() >= notify.Severity(r.MinSeverity).Rank()
}

func (h *handlers) dispatch(ctx context.Context, envID string, m message) {
	// Only channels of the tenant the event belongs to are notified (M35):
	// the tenant of the host, else of the request, else the default tenant.
	tenant, ok := store.TenantFrom(ctx)
	if envID != "" {
		if e, err := h.opts.Store.GetEnvironment(store.Unscoped(ctx), envID); err == nil {
			tenant, ok = e.TenantID, true
		}
	}
	if !ok {
		tenant = store.DefaultTenantID
	}
	ctx = store.WithTenant(ctx, tenant)
	rules, err := h.opts.Store.ListNotificationRules(ctx, "")
	if err != nil {
		h.log.ErrorContext(ctx, "load notification rules", "error", err)
		return
	}
	targets := map[string]bool{}
	for _, r := range rules {
		if ruleMatches(r, m.event, envID, m.severity) {
			targets[r.ChannelID] = true
		}
	}
	if len(targets) == 0 {
		return
	}
	msg := notify.Message{Title: m.title, Body: m.body, Severity: m.severity, Event: m.event, Time: time.Now().UTC()}
	if envID != "" {
		if e, err := h.opts.Store.GetEnvironment(ctx, envID); err == nil {
			msg.Environment = e.Name
		}
	}
	if m.link != "" && h.opts.PublicURL != "" {
		msg.Link = strings.TrimRight(h.opts.PublicURL, "/") + m.link
	}
	for _, id := range sortedKeys(targets) {
		c, err := h.opts.Store.GetNotificationChannel(ctx, id)
		if err != nil || !c.Enabled {
			continue
		}
		h.notifier.sem <- struct{}{}
		err = h.deliver(ctx, c, msg)
		<-h.notifier.sem
		if err != nil {
			h.log.WarnContext(ctx, "notification delivery failed", "channel", c.Name, "event", m.event, "error", err)
		}
	}
}

// deliver sends one message through a channel and records the outcome.
func (h *handlers) deliver(ctx context.Context, c store.NotificationChannel, msg notify.Message) error {
	err := h.sendTo(ctx, c, msg)
	errMsg := ""
	if err != nil {
		errMsg = truncate(err.Error(), 1000)
	}
	if rerr := h.opts.Store.RecordNotificationDelivery(context.WithoutCancel(ctx), c.ID, time.Now(), errMsg); rerr != nil {
		h.log.ErrorContext(ctx, "record notification delivery", "error", rerr)
	}
	return err
}

func (h *handlers) sendTo(ctx context.Context, c store.NotificationChannel, msg notify.Message) error {
	if c.Kind == notify.KindUserEmail {
		return h.sendUserEmail(ctx, c, msg)
	}
	if use, to := notify.UsesSystemMail(c.Kind, []byte(c.Config)); use {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return h.sendThroughSystemMail(sctx, to, msg)
	}
	secrets, err := h.channelSecrets(c)
	if err != nil {
		return err
	}
	s, err := notify.New(c.Kind, []byte(c.Config), secrets, h.notifier.opts)
	if err != nil {
		return err
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return s.Send(sctx, msg)
}

var errSystemMailMissing = badRequest("Der Server-E-Mail-Versand ist nicht eingerichtet: richte ihn unter Einstellungen › Server › E-Mail-Versand ein oder trag einen eigenen SMTP-Server ein")

var errSystemMailPlatformOnly = errStatus(http.StatusForbidden, "forbidden",
	"Nur Server-Administratoren können den Server-E-Mail-Versand für Kanäle freigeben; trag einen eigenen SMTP-Server ein")

// allowSystemMailChannel checks that a channel may be switched to the
// server's system mail: only platform administrators may (the SMTP account
// belongs to the whole installation), and only while it is set up.
// Channels that already use it keep working for everyone.
func (h *handlers) allowSystemMailChannel(ctx context.Context, p *principal) error {
	if !p.Grants.PlatformAdmin() {
		return errSystemMailPlatformOnly
	}
	if !h.mailAvailable(ctx) {
		return errSystemMailMissing
	}
	return nil
}

func channelAAD(id string) string { return "notification-channel/" + id }

func (h *handlers) channelSecrets(c store.NotificationChannel) (map[string]string, error) {
	out := map[string]string{}
	if len(c.Secrets) == 0 {
		return out, nil
	}
	if h.opts.Secrets == nil {
		return nil, errors.New("secret key not configured")
	}
	b, err := h.opts.Secrets.Open(c.Secrets, channelAAD(c.ID))
	if err != nil {
		return nil, fmt.Errorf("channel secrets cannot be decrypted (wrong CON10ER_SECRET_KEY?): %w", err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// agentEvent is called by the hub when an agent connects or disconnects.
func (h *handlers) agentEvent(envID, name string, connected bool) {
	ctx := withActor(h.bg, actor{Type: "system", Name: "hub"})
	if connected {
		h.kickCloudCleanups() // of a cloud host that was given up
		h.kickCloudHolds()
		h.agentConnectedForUpdates(envID)
		h.notify(ctx, envID, message{event: eventAgentConnected, severity: sevInfo, title: "Agent verbunden: " + name,
			body: fmt.Sprintf("Der Agent der Umgebung %s ist verbunden.", name), link: "/hosts"})
		return
	}
	h.notify(ctx, envID, message{event: eventAgentDisconnected, severity: sevWarning, title: "Agent getrennt: " + name,
		body: fmt.Sprintf("Die Verbindung zum Agenten der Umgebung %s ist abgerissen.", name), link: "/hosts"})
}

// lockoutEvent notifies once per account lock.
func (h *handlers) lockoutEvent(ctx context.Context, user string, until time.Time) {
	if h.notifier == nil {
		return
	}
	n := h.notifier
	n.mu.Lock()
	if prev, ok := n.lockout[user]; ok && prev.Equal(until) {
		n.mu.Unlock()
		return
	}
	n.lockout[user] = until
	for u, t := range n.lockout {
		if time.Now().After(t) {
			delete(n.lockout, u)
		}
	}
	n.mu.Unlock()
	h.notify(ctx, "", message{event: eventAuthLockout, severity: sevWarning, title: "Konto gesperrt: " + user,
		body: fmt.Sprintf("Das Konto %s ist nach zu vielen Fehlversuchen bis %s gesperrt.", user, until.UTC().Format(time.RFC3339))})
}

// ---- API ----

func (h *handlers) ListNotificationEvents(ctx context.Context, _ api.ListNotificationEventsRequestObject) (api.ListNotificationEventsResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	out := api.ListNotificationEvents200JSONResponse{}
	for _, e := range notificationEvents {
		out = append(out, api.NotificationEventInfo{Name: e.name, Description: e.description, Severity: api.NotificationSeverity(e.severity)})
	}
	return out, nil
}

func toAPIChannel(c store.NotificationChannel) api.NotificationChannel {
	out := api.NotificationChannel{Id: c.ID, Name: c.Name, Kind: api.NotificationChannelKind(c.Kind), Enabled: c.Enabled,
		LastDeliveryAt: c.LastDeliveryAt, LastError: nonEmpty(c.LastError), CreatedAt: c.CreatedAt, CreatedBy: c.CreatedBy,
		UpdatedAt: c.UpdatedAt, UpdatedBy: nonEmpty(c.UpdatedBy), Config: map[string]any{}, SecretFields: map[string]bool{}}
	_ = json.Unmarshal([]byte(c.Config), &out.Config)
	for _, f := range notify.SecretFields(c.Kind) {
		out.SecretFields[f] = slices.Contains(c.SecretFields, f)
	}
	return out
}

var errChannelNotFound = errStatus(http.StatusNotFound, "not_found", "Benachrichtigungskanal nicht gefunden")

func (h *handlers) ListNotificationChannels(ctx context.Context, _ api.ListNotificationChannelsRequestObject) (api.ListNotificationChannelsResponseObject, error) {
	if _, err := require(ctx, auth.PermNotificationRead); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListNotificationChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := api.ListNotificationChannels200JSONResponse{}
	for _, c := range list {
		out = append(out, toAPIChannel(c))
	}
	return out, nil
}

func (h *handlers) GetNotificationChannel(ctx context.Context, req api.GetNotificationChannelRequestObject) (api.GetNotificationChannelResponseObject, error) {
	if _, err := require(ctx, auth.PermNotificationRead); err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetNotificationChannel(ctx, req.ChannelId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errChannelNotFound
		}
		return nil, err
	}
	return api.GetNotificationChannel200JSONResponse(toAPIChannel(c)), nil
}

func validChannelName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || len(n) > 100 {
		return "", badRequest("Name: 1 bis 100 Zeichen")
	}
	return n, nil
}

// applyChannelConfig splits the submitted configuration, merges it with the
// stored secrets (empty fields keep their value), validates it and seals
// the secrets into c.
func (h *handlers) applyChannelConfig(c *store.NotificationChannel, config map[string]any, clearFields []string) error {
	if h.opts.Secrets == nil {
		return errSecretsMissing
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return badRequest("config: " + err.Error())
	}
	public, secrets, err := notify.SplitSecrets(c.Kind, raw)
	if err != nil {
		if errors.Is(err, notify.ErrUnknownKind) {
			return badRequest("Unbekannte Art: " + c.Kind)
		}
		return badRequest("config: " + err.Error())
	}
	stored, err := h.channelSecrets(*c)
	if err != nil {
		return err
	}
	for _, f := range clearFields {
		if !slices.Contains(notify.SecretFields(c.Kind), f) {
			return badRequest("clearSecrets: kein Secret-Feld: " + f)
		}
		delete(stored, f)
	}
	for k, v := range secrets {
		stored[k] = v
	}
	if err := notify.Validate(c.Kind, public, stored); err != nil {
		return errStatus(http.StatusBadRequest, "invalid_config", err.Error())
	}
	c.Config = string(public)
	c.SecretFields = sortedKeys(stored)
	c.Secrets = nil
	if len(stored) > 0 {
		b, _ := json.Marshal(stored)
		c.Secrets = h.opts.Secrets.Seal(b, channelAAD(c.ID))
	}
	return nil
}

func (h *handlers) CreateNotificationChannel(ctx context.Context, req api.CreateNotificationChannelRequestObject) (api.CreateNotificationChannelResponseObject, error) {
	p, err := require(ctx, auth.PermNotificationManage)
	if err != nil {
		return nil, err
	}
	b := req.Body
	name, err := validChannelName(b.Name)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	c := store.NotificationChannel{ID: uuid.NewString(), Name: name, Kind: string(b.Kind), Enabled: b.Enabled == nil || *b.Enabled,
		CreatedBy: p.User.Username, CreatedAt: now, UpdatedBy: p.User.Username, UpdatedAt: now}
	if err := h.applyChannelConfig(&c, b.Config, nil); err != nil {
		return nil, err
	}
	if use, _ := notify.UsesSystemMail(c.Kind, []byte(c.Config)); use {
		if err := h.allowSystemMailChannel(ctx, p); err != nil {
			return nil, err
		}
	}
	if err := h.opts.Store.CreateNotificationChannel(ctx, c); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Ein Kanal mit diesem Namen existiert bereits")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "notification.channel.create", ResourceType: "notification_channel", ResourceID: c.ID,
		ResourceName: c.Name, Outcome: outcomeSuccess, Details: map[string]any{"kind": c.Kind, "secretFields": c.SecretFields}})
	return api.CreateNotificationChannel201JSONResponse(toAPIChannel(c)), nil
}

func (h *handlers) UpdateNotificationChannel(ctx context.Context, req api.UpdateNotificationChannelRequestObject) (api.UpdateNotificationChannelResponseObject, error) {
	p, err := require(ctx, auth.PermNotificationManage)
	if err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetNotificationChannel(ctx, req.ChannelId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errChannelNotFound
		}
		return nil, err
	}
	b := req.Body
	if string(b.Kind) != c.Kind {
		return nil, badRequest("Die Art eines Kanals lässt sich nicht ändern")
	}
	usedBefore, _ := notify.UsesSystemMail(c.Kind, []byte(c.Config))
	if c.Name, err = validChannelName(b.Name); err != nil {
		return nil, err
	}
	if b.Enabled != nil {
		c.Enabled = *b.Enabled
	}
	if err := h.applyChannelConfig(&c, b.Config, deref(b.ClearSecrets)); err != nil {
		return nil, err
	}
	if use, _ := notify.UsesSystemMail(c.Kind, []byte(c.Config)); use && !usedBefore {
		if err := h.allowSystemMailChannel(ctx, p); err != nil {
			return nil, err
		}
	}
	c.UpdatedBy, c.UpdatedAt = p.User.Username, time.Now().UTC()
	if err := h.opts.Store.UpdateNotificationChannel(ctx, c); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Ein Kanal mit diesem Namen existiert bereits")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "notification.channel.update", ResourceType: "notification_channel", ResourceID: c.ID,
		ResourceName: c.Name, Outcome: outcomeSuccess, Details: map[string]any{"enabled": c.Enabled, "secretFields": c.SecretFields}})
	return api.UpdateNotificationChannel200JSONResponse(toAPIChannel(c)), nil
}

func (h *handlers) DeleteNotificationChannel(ctx context.Context, req api.DeleteNotificationChannelRequestObject) (api.DeleteNotificationChannelResponseObject, error) {
	if _, err := require(ctx, auth.PermNotificationManage); err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetNotificationChannel(ctx, req.ChannelId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errChannelNotFound
		}
		return nil, err
	}
	if err := h.opts.Store.DeleteNotificationChannel(ctx, c.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "notification.channel.delete", ResourceType: "notification_channel", ResourceID: c.ID,
		ResourceName: c.Name, Outcome: outcomeSuccess})
	return api.DeleteNotificationChannel204Response{}, nil
}

func (h *handlers) TestNotificationChannel(ctx context.Context, req api.TestNotificationChannelRequestObject) (api.TestNotificationChannelResponseObject, error) {
	p, err := require(ctx, auth.PermNotificationManage)
	if err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetNotificationChannel(ctx, req.ChannelId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errChannelNotFound
		}
		return nil, err
	}
	msg := notify.Message{Title: "CON10ER: Testnachricht", Body: fmt.Sprintf("Testnachricht für den Kanal „%s“, ausgelöst von %s.",
		c.Name, p.User.Username), Severity: sevInfo, Event: eventTest, Time: time.Now().UTC()}
	if h.opts.PublicURL != "" {
		msg.Link = strings.TrimRight(h.opts.PublicURL, "/") + "/settings/tenant/notifications"
	}
	err = h.deliver(ctx, c, msg)
	out := api.NotificationTestResult{Ok: err == nil}
	outcome := outcomeSuccess
	details := map[string]any{}
	if err != nil {
		out.Error = ptr(truncate(err.Error(), 1000))
		outcome, details["error"] = outcomeFailure, *out.Error
	}
	h.audit(ctx, auditEntry{Action: "notification.channel.test", ResourceType: "notification_channel", ResourceID: c.ID,
		ResourceName: c.Name, Outcome: outcome, Details: details})
	return api.TestNotificationChannel200JSONResponse(out), nil
}

func toAPIRule(r store.NotificationRule) api.NotificationRule {
	out := api.NotificationRule{Id: r.ID, ChannelId: r.ChannelID, Events: r.Events, Environments: r.Environments, Enabled: r.Enabled,
		CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, UpdatedAt: r.UpdatedAt}
	if out.Events == nil {
		out.Events = []string{}
	}
	if out.Environments == nil {
		out.Environments = []string{}
	}
	if r.MinSeverity != "" {
		out.MinSeverity = ptr(api.NotificationSeverity(r.MinSeverity))
	}
	return out
}

var errRuleNotFound = errStatus(http.StatusNotFound, "not_found", "Regel nicht gefunden")

func (h *handlers) ListNotificationRules(ctx context.Context, req api.ListNotificationRulesRequestObject) (api.ListNotificationRulesResponseObject, error) {
	if _, err := require(ctx, auth.PermNotificationRead); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListNotificationRules(ctx, deref(req.Params.ChannelId))
	if err != nil {
		return nil, err
	}
	out := api.ListNotificationRules200JSONResponse{}
	for _, r := range list {
		out = append(out, toAPIRule(r))
	}
	return out, nil
}

// checkRule validates a rule request into r.
func (h *handlers) checkRule(ctx context.Context, r *store.NotificationRule, b api.NotificationRuleRequest) error {
	if _, err := h.opts.Store.GetNotificationChannel(ctx, b.ChannelId); err != nil {
		if isStoreNotFound(err) {
			return badRequest("Kanal nicht gefunden")
		}
		return err
	}
	if len(b.Events) == 0 || len(b.Events) > 50 {
		return badRequest("events: 1 bis 50 Einträge")
	}
	for _, ev := range b.Events {
		if !validEventPattern(ev) {
			return badRequest("Unbekanntes Ereignis: " + ev)
		}
	}
	envs := deref(b.Environments)
	for _, id := range envs {
		if _, err := h.opts.Store.GetEnvironment(ctx, id); err != nil {
			return badRequest("Unbekannte Umgebung: " + id)
		}
	}
	r.ChannelID, r.Events, r.Environments, r.MinSeverity = b.ChannelId, b.Events, envs, ""
	if b.MinSeverity != nil {
		if !notify.Severity(*b.MinSeverity).Valid() {
			return badRequest("Ungültiger Schweregrad")
		}
		r.MinSeverity = string(*b.MinSeverity)
	}
	if b.Enabled != nil {
		r.Enabled = *b.Enabled
	}
	return nil
}

// validEventPattern accepts "*", known events and prefixes ("stack.*") that
// match at least one known event.
func validEventPattern(p string) bool {
	return slices.ContainsFunc(notificationEvents, func(e eventInfo) bool { return notify.MatchEvent(p, e.name) })
}

func (h *handlers) CreateNotificationRule(ctx context.Context, req api.CreateNotificationRuleRequestObject) (api.CreateNotificationRuleResponseObject, error) {
	p, err := require(ctx, auth.PermNotificationManage)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	r := store.NotificationRule{ID: uuid.NewString(), Enabled: true, CreatedBy: p.User.Username, CreatedAt: now, UpdatedAt: now}
	if err := h.checkRule(ctx, &r, *req.Body); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateNotificationRule(ctx, r); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "notification.rule.create", ResourceType: "notification_rule", ResourceID: r.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"channel": r.ChannelID, "events": r.Events, "environments": r.Environments,
			"minSeverity": r.MinSeverity}})
	return api.CreateNotificationRule201JSONResponse(toAPIRule(r)), nil
}

func (h *handlers) UpdateNotificationRule(ctx context.Context, req api.UpdateNotificationRuleRequestObject) (api.UpdateNotificationRuleResponseObject, error) {
	if _, err := require(ctx, auth.PermNotificationManage); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetNotificationRule(ctx, req.RuleId)
	if err != nil {
		if isStoreNotFound(err) {
			return nil, errRuleNotFound
		}
		return nil, err
	}
	if err := h.checkRule(ctx, &r, *req.Body); err != nil {
		return nil, err
	}
	r.UpdatedAt = time.Now().UTC()
	if err := h.opts.Store.UpdateNotificationRule(ctx, r); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "notification.rule.update", ResourceType: "notification_rule", ResourceID: r.ID,
		Outcome: outcomeSuccess, Details: map[string]any{"channel": r.ChannelID, "events": r.Events, "environments": r.Environments,
			"minSeverity": r.MinSeverity, "enabled": r.Enabled}})
	return api.UpdateNotificationRule200JSONResponse(toAPIRule(r)), nil
}

func (h *handlers) DeleteNotificationRule(ctx context.Context, req api.DeleteNotificationRuleRequestObject) (api.DeleteNotificationRuleResponseObject, error) {
	if _, err := require(ctx, auth.PermNotificationManage); err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteNotificationRule(ctx, req.RuleId); err != nil {
		if isStoreNotFound(err) {
			return nil, errRuleNotFound
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "notification.rule.delete", ResourceType: "notification_rule", ResourceID: req.RuleId,
		Outcome: outcomeSuccess})
	return api.DeleteNotificationRule204Response{}, nil
}
