package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/supportlink"
	"github.com/callmetechie/con10er/internal/version"
)

// The vendor's assistant in remote support (0.8.0). In a vendor view with
// "Ändern erlauben" (and, reading only, with "Nur ansehen") the support
// person has the assistant panel too. It is the vendor's assistant:
//
//   - every model round goes to the shop (vendorBackend): the shop holds the
//     vendor's provider and key and pays for it; the key never reaches this
//     installation. The shop signs an assist token together with the connect
//     token; the relay hands it over with vendor_connect and this
//     installation checks it (checkAssistToken): same person and code as the
//     connection, never longer than the grant;
//   - the tools run here, for actingRemoteSupport: exactly the rights of the
//     grant (tenants, mode) ∩ what the assistant role may do. "Nur ansehen"
//     turns plans into suggestions that nobody can run;
//   - the support person decides the assistant's plans (no four eyes, the
//     customer's people neither see nor decide them); the changes are
//     recorded like every other change of the remote support, the assistant
//     only as a detail for forensics;
//   - the conversations live in memory for the connection only.
//
// The protocol is in supportlink/assist.go and docs/fernsupport.md.

// Why a support person has no assistant.
const (
	assistMissing  = "missing"  // the shop sent no assist token (no provider configured)
	assistInvalid  = "invalid"  // the token was refused
	assistExpired  = "expired"  // the token ran out
	assistRejected = "rejected" // the shop refused it later (session ended)
)

// checkAssistToken checks the assist token of a connecting support person:
// signed by the shop, scope assist, for the same person and code as the
// connect token and not longer than the grant. It returns the token and its
// end, or why it was not taken.
func (h *handlers) checkAssistToken(ctx context.Context, tok string, connect supportlink.Claims, g store.SupportGrant,
	now time.Time,
) (string, time.Time, string) {
	if tok == "" {
		return "", time.Time{}, assistMissing
	}
	cl, err := supportlink.Verify(tok, h.remoteOpts().VendorKeys, h.relayHost(), supportlink.ScopeAssist, now)
	if err != nil {
		h.log.WarnContext(ctx, "assist token refused", "grant", g.ID, "error", err)
		return "", time.Time{}, assistInvalid
	}
	exp := time.Unix(cl.Exp, 0)
	switch {
	case cl.Sub != connect.Sub, cl.Code != connect.Code:
		h.log.WarnContext(ctx, "assist token of another person or grant", "grant", g.ID)
		return "", time.Time{}, assistInvalid
	case exp.After(g.ExpiresAt.Add(supportlink.ClockSkew)):
		h.log.WarnContext(ctx, "assist token outlives the grant", "grant", g.ID)
		return "", time.Time{}, assistInvalid
	}
	return tok, exp, ""
}

// assistToken returns the support person's assist token while it is valid.
func (vl *vendorLink) assistToken(now time.Time) (string, string) {
	vl.conn.mu.Lock()
	defer vl.conn.mu.Unlock()
	switch {
	case vl.assist == "" && vl.assistErr != "":
		return "", vl.assistErr
	case vl.assist == "":
		return "", assistMissing
	case !now.Before(vl.assistExp):
		return "", assistExpired
	}
	return vl.assist, ""
}

func (vl *vendorLink) refuseAssist(reason string) {
	vl.conn.mu.Lock()
	vl.assist, vl.assistErr = "", reason
	vl.conn.mu.Unlock()
}

// Errors of the vendor's assistant; only the support person sees them.
var (
	errVendorAssistOff = errStatus(http.StatusConflict, "vendor_assist_unavailable",
		"Der Hersteller-Assistent ist für diese Sitzung nicht verfügbar: Im Shop ist kein KI-Anbieter eingerichtet "+
			"oder die Verbindung wurde ohne Assistent aufgebaut. Verbinde dich im Shop neu, sobald er eingerichtet ist.")
	errVendorAssistExpired = errStatus(http.StatusConflict, "vendor_assist_unavailable",
		"Die Anmeldung des Hersteller-Assistenten ist abgelaufen oder wurde vom Shop beendet. Verbinde dich im Shop neu.")
	errVendorAssistUnreachable = errStatus(http.StatusBadGateway, "vendor_assist_unreachable",
		"Der Shop ist für den Hersteller-Assistenten gerade nicht erreichbar.")
	errVendorAssistLimit = errStatus(http.StatusTooManyRequests, "vendor_assist_limit",
		"Der Shop lässt gerade keine weiteren Anfragen des Hersteller-Assistenten zu. Bitte kurz warten.")
	errVendorAssistLarge = errStatus(http.StatusRequestEntityTooLarge, "vendor_assist_too_large",
		"Die Unterhaltung ist für den Hersteller-Assistenten zu lang. Starte eine neue Unterhaltung.")
	errVendorAssistProvider = errStatus(http.StatusBadGateway, "provider_error",
		"Der KI-Anbieter des Herstellers hat nicht geantwortet.")
)

func assistUnavailable(reason string) error {
	if reason == assistExpired || reason == assistRejected {
		return errVendorAssistExpired
	}
	return errVendorAssistOff
}

// vendorBackend sends the model rounds of a support person's assistant to
// the shop.
type vendorBackend struct {
	h  *handlers
	vl *vendorLink
}

func (b *vendorBackend) Create(ctx context.Context, system string, msgs []assistant.Message, tools []assistant.Tool) (assistant.Response, error) {
	h := b.h
	tok, why := b.vl.assistToken(time.Now())
	if tok == "" {
		return assistant.Response{}, assistUnavailable(why)
	}
	body := supportlink.AssistRequest{System: system, Messages: make([]json.RawMessage, 0, len(msgs))}
	for _, m := range msgs {
		raw, err := json.Marshal(m)
		if err != nil {
			return assistant.Response{}, err
		}
		body.Messages = append(body.Messages, raw)
	}
	for _, t := range tools {
		raw, err := json.Marshal(t)
		if err != nil {
			return assistant.Response{}, err
		}
		body.Tools = append(body.Tools, raw)
	}
	data, err := json.Marshal(body)
	if err != nil {
		return assistant.Response{}, err
	}
	if len(data) > supportlink.MaxAssistRequest {
		return assistant.Response{}, errVendorAssistLarge
	}
	res, err := h.assistCall(ctx, supportlink.AssistMessagesPath, tok, data, 3*time.Minute)
	if err != nil {
		h.log.WarnContext(ctx, "vendor assistant: shop not reachable", "grant", b.vl.grantID, "error", err)
		return assistant.Response{}, errVendorAssistUnreachable
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return assistant.Response{}, errVendorAssistUnreachable
	}
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		b.vl.refuseAssist(assistRejected)
		return assistant.Response{}, errVendorAssistExpired
	case http.StatusNotFound:
		// The shop has no provider (any more): the panel says so.
		b.vl.refuseAssist(assistMissing)
		return assistant.Response{}, errVendorAssistOff
	case http.StatusTooManyRequests:
		return assistant.Response{}, errVendorAssistLimit
	case http.StatusRequestEntityTooLarge:
		return assistant.Response{}, errVendorAssistLarge
	case http.StatusBadGateway, http.StatusGatewayTimeout:
		return assistant.Response{}, errVendorAssistProvider
	default:
		h.log.WarnContext(ctx, "vendor assistant: shop answered", "grant", b.vl.grantID, "status", res.StatusCode)
		return assistant.Response{}, errVendorAssistUnreachable
	}
	var out supportlink.AssistResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return assistant.Response{}, errVendorAssistUnreachable
	}
	r := assistant.Response{Content: out.Content, StopReason: out.StopReason,
		Usage: assistant.Usage{InputTokens: out.Usage.InputTokens, OutputTokens: out.Usage.OutputTokens}}
	if len(r.Content) == 0 || string(r.Content) == "null" {
		r.Content = json.RawMessage("[]")
	}
	if err := json.Unmarshal(r.Content, &r.Blocks); err != nil {
		return assistant.Response{}, errVendorAssistUnreachable
	}
	return r, nil
}

// assistCall posts to the shop's assistant endpoint with the assist token.
func (h *handlers) assistCall(ctx context.Context, path, tok string, body []byte, timeout time.Duration) (*http.Response, error) {
	inst, err := h.installationID(store.Unscoped(ctx))
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, strings.TrimRight(h.vendorOpts().URL, "/")+path, bytes.NewReader(body))
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set(supportlink.HeaderInstallation, inst)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "con10er/"+version.Version)
	res, err := h.vendorHTTP(timeout).Do(req) //nolint:gosec // G704: the shop's URL comes from the configuration
	if err != nil {
		cancel()
		return nil, err
	}
	res.Body = cancelOnClose{ReadCloser: res.Body, cancel: cancel}
	return res, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// endVendorAssist tells the shop that the support person's view ended, so
// that it records the totals of the session (best effort).
func (h *handlers) endVendorAssist(vl *vendorLink) {
	tok, _ := vl.assistToken(time.Now())
	if tok == "" {
		return
	}
	vl.refuseAssist(assistExpired)
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		res, err := h.assistCall(h.bg, supportlink.AssistEndPath, tok, []byte("{}"), 10*time.Second)
		if err != nil {
			h.log.InfoContext(h.bg, "vendor assistant: end not delivered to the shop", "grant", vl.grantID, "error", err)
			return
		}
		_ = res.Body.Close()
	}()
}

// ---- conversations of the support person (memory only) ----

// maxVendorConversations bounds the conversations of one connection.
const maxVendorConversations = 20

type vendorChats struct {
	mu    sync.Mutex
	convs map[string]*vendorConv
	busy  map[string]bool
}

type vendorConv struct {
	c    store.Conversation
	msgs []store.ChatMessage
}

func newVendorChats() *vendorChats {
	return &vendorChats{convs: map[string]*vendorConv{}, busy: map[string]bool{}}
}

// vendorChat returns the support person of a vendor view and their
// connection; ok is false outside a vendor view.
func (h *handlers) vendorChat(ctx context.Context) (*principal, *vendorLink, bool) {
	p, ok := principalFrom(ctx)
	if !ok || p.View == nil || p.View.S.Kind != store.ViewAsVendor {
		return nil, nil, false
	}
	vl := vendorLinkFrom(ctx)
	if (vl == nil || vl.viewID != p.View.S.ID) && h.rs != nil {
		vl = h.vendorLinkByView(p.View.S.ID)
	}
	return p, vl, true
}

var errVendorGone = errStatus(http.StatusUnauthorized, "remote_ended", "Diese Fernsupport-Sitzung ist beendet")

func (vc *vendorChats) list() []api.Conversation {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	out := make([]api.Conversation, 0, len(vc.convs))
	for _, c := range vc.convs {
		if len(c.msgs) > 0 {
			out = append(out, toAPIConversation(c.c))
		}
	}
	slices.SortFunc(out, func(a, b api.Conversation) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out
}

func (vc *vendorChats) create(title string) (store.Conversation, error) {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	if len(vc.convs) >= maxVendorConversations {
		// The oldest idle conversation makes room.
		var oldest *vendorConv
		for id, c := range vc.convs {
			if !vc.busy[id] && (oldest == nil || c.c.UpdatedAt.Before(oldest.c.UpdatedAt)) {
				oldest = c
			}
		}
		if oldest == nil {
			return store.Conversation{}, errConversationBusy
		}
		delete(vc.convs, oldest.c.ID)
	}
	now := time.Now().UTC()
	c := store.Conversation{ID: uuid.NewString(), Title: truncRunes(title, 120), CreatedAt: now, UpdatedAt: now}
	vc.convs[c.ID] = &vendorConv{c: c}
	return c, nil
}

func (vc *vendorChats) get(id string) (store.Conversation, []store.ChatMessage, bool, error) {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	c, ok := vc.convs[id]
	if !ok {
		return store.Conversation{}, nil, false, errNotFound
	}
	return c.c, slices.Clone(c.msgs), vc.busy[id], nil
}

func (vc *vendorChats) remove(id string) error {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	if _, ok := vc.convs[id]; !ok {
		return errNotFound
	}
	if vc.busy[id] {
		return errConversationBusy
	}
	delete(vc.convs, id)
	return nil
}

func (vc *vendorChats) appendMsg(id, role string, content json.RawMessage, pc string) {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	c, ok := vc.convs[id]
	if !ok {
		return
	}
	now := time.Now().UTC()
	c.msgs = append(c.msgs, store.ChatMessage{ConversationID: id, Seq: int64(len(c.msgs) + 1), Role: role, Content: string(content),
		CreatedAt: now, Context: pc})
	c.c.UpdatedAt = now
}

func (vc *vendorChats) setTitle(id, title string) {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	if c, ok := vc.convs[id]; ok && c.c.Title == defaultConversationTitle {
		c.c.Title = truncRunes(title, 80)
	}
}

func (vc *vendorChats) lock(id string) bool {
	vc.mu.Lock()
	defer vc.mu.Unlock()
	if vc.busy[id] {
		return false
	}
	vc.busy[id] = true
	return true
}

func (vc *vendorChats) unlock(id string) {
	vc.mu.Lock()
	delete(vc.busy, id)
	vc.mu.Unlock()
}

// vendorSystemPrompt is the system prompt of the vendor's assistant.
func vendorSystemPrompt(p *principal, customer string) string {
	v := p.View.S
	mode := "„Ändern erlauben“: Änderungen schlägst du als Plan vor (propose_plan); der Support-Mitarbeiter gibt ihn frei, " +
		"der Kunde sieht jede Änderung live als Aktion des Fernsupports."
	if v.Mode != store.ViewModeWrite {
		mode = "„Nur ansehen“: Du darfst nur lesen und erklären. Ein Plan (propose_plan) wird nur als Vorschlag angezeigt, den " +
			"niemand ausführen kann. Sag das dazu: Ausführbar wird er erst, wenn der Kunde „Ändern erlauben“ freigibt."
	}
	return assistantInstructions + `
- Du bist der Assistent des Herstellers (CON10ER-Support) und arbeitest für ` + v.OperatorName + ` in einer
  Fernsupport-Sitzung bei ` + customer + `. Du hast genau die Rechte dieser Freigabe: ` + mode + `
- Antworte knapp und auf Deutsch, außer der Mensch schreibt in einer anderen Sprache. Nutze Werkzeuge, statt zu raten.
- Server-Einstellungen, andere Mandanten, Benutzer und Rollen sind im Fernsupport nicht erreichbar.
- ` + vendorVaultPrompt(v.Mode) + `
- Quellen aus dem Handbuch zitierst du als [hb:kapitel/artikel#abschnitt] direkt hinter der Aussage.
- Du läufst als Seitenleiste neben jeder Seite. Leg Änderungen als einen Plan an, ohne vorher zu fragen, und erkläre kurz, was sich ändert.
Heute ist ` + time.Now().UTC().Format("2006-01-02") + `.`
}

// vendorVaultPrompt tells the vendor's assistant what it may do with the Tresor.
func vendorVaultPrompt(mode string) string {
	if mode == store.ViewModeWrite {
		return "Tresor: Du liest Einträge (Werte bleiben verdeckt) und speicherst Werte (vault_entry_create, vault_entry_set_value, " +
			"Stack-Secrets mit vaultEntryId) – nur Arten secret, token und userpass. Löschen kann im Fernsupport niemand."
	}
	return "Tresor: Du siehst nur Namen, Zweck und Verwendung der Einträge, keine Werte, und änderst nichts."
}

// sendVendorChat is SendChatMessage for the support person of a vendor view.
func (h *handlers) sendVendorChat(ctx context.Context, p *principal, vl *vendorLink, req api.SendChatMessageRequestObject,
) (api.SendChatMessageResponseObject, error) {
	if vl == nil {
		return nil, errVendorGone
	}
	if req.Body == nil || strings.TrimSpace(req.Body.Text) == "" {
		return nil, badRequest("Nachricht fehlt")
	}
	text := strings.TrimSpace(req.Body.Text)
	if utf8.RuneCountInString(text) > maxChatText {
		return nil, badRequest("Nachricht ist zu lang")
	}
	c, history, _, err := vl.chats.get(req.ConversationId)
	if err != nil {
		return nil, err
	}
	if !h.assistantEnabled(ctx) {
		return nil, errAssistantDisabled
	}
	pageCtx, ctxJSON, err := cleanContext(req.Body.Context)
	if err != nil {
		return nil, err
	}
	if tok, why := vl.assistToken(time.Now()); tok == "" {
		return nil, assistUnavailable(why)
	}
	if !vl.chats.lock(c.ID) {
		return nil, errConversationBusy
	}
	defer vl.chats.unlock(c.ID)
	ts, err := h.newToolSession(ctx, actingPrincipal{p: p, kind: actingRemoteSupport}, connChat, c.ID)
	if err != nil {
		return nil, err
	}
	actx, cancel := context.WithTimeout(ts.ctx, 10*time.Minute)
	defer cancel()
	if len(history) == 0 {
		vl.chats.setTitle(c.ID, strings.Join(strings.Fields(text), " "))
	}
	firstSeq := int64(len(history) + 1)
	msgs := make([]assistant.Message, 0, len(history)+4)
	for _, m := range history {
		msgs = append(msgs, assistant.Message{Role: m.Role, Content: json.RawMessage(m.Content)})
	}
	addWith := func(role string, content json.RawMessage, pc string) error {
		vl.chats.appendMsg(c.ID, role, content, pc)
		msgs = append(msgs, assistant.Message{Role: role, Content: content})
		return nil
	}
	_ = addWith("user", assistant.TextBlock(text), ctxJSON)
	add := func(role string, content json.RawMessage) error { return addWith(role, content, "") }
	rounds, err := h.chatRounds(actx, ts, &vendorBackend{h: h, vl: vl}, vendorSystemPrompt(p, vl.customer)+contextPrompt(pageCtx), &msgs, add, c)
	if err != nil {
		return nil, err
	}
	h.log.InfoContext(ctx, "vendor assistant turn", "grant", vl.grantID, "view", vl.viewID, "rounds", rounds)
	_, all, _, err := vl.chats.get(c.ID)
	if err != nil {
		return nil, err
	}
	var prior, added []store.ChatMessage
	for _, m := range all {
		if m.Seq >= firstSeq {
			added = append(added, m)
		} else {
			prior = append(prior, m)
		}
	}
	return api.SendChatMessage200JSONResponse(toAPIChatMessages(added, toolNames(prior))), nil
}

// vendorAssistStatus describes the vendor's assistant for the panel.
func (h *handlers) vendorAssistStatus(p *principal, vl *vendorLink) *api.AssistantVendor {
	v := p.View.S
	out := &api.AssistantVendor{Name: v.OperatorName, Customer: v.TargetName, Mode: api.AssistantVendorMode(v.Mode),
		ExpiresAt: v.ExpiresAt, Available: false}
	if vl == nil {
		out.Reason = ptr(api.AssistantVendorReason(assistExpired))
		return out
	}
	if tok, why := vl.assistToken(time.Now()); tok == "" {
		out.Reason = ptr(api.AssistantVendorReason(why))
		return out
	}
	out.Available = true
	return out
}

// vendorView returns the vendor view p works in (nil outside one).
func vendorView(p *principal) *store.ViewSession {
	if p == nil || p.View == nil || p.View.S.Kind != store.ViewAsVendor {
		return nil
	}
	return &p.View.S
}

// vendorPlanPrincipal rebuilds the support person of a vendor plan: the
// view must still be open with "Ändern erlauben"; the rights are those of
// the grant ∩ the assistant role, limited like every assistant.
func (h *handlers) vendorPlanPrincipal(ctx context.Context, r store.ApprovalRequest) (*principal, error) {
	v, err := h.opts.Store.GetViewSession(store.Unscoped(ctx), r.ViewSessionID)
	if err != nil || !v.Active(time.Now()) {
		return nil, errStatus(http.StatusConflict, "requester_invalid", "Die Fernsupport-Sitzung ist beendet")
	}
	if v.Mode != store.ViewModeWrite {
		return nil, errStatus(http.StatusConflict, "requester_invalid", "Der Fernsupport darf nichts ändern („Nur ansehen“)")
	}
	g, vu, err := h.vendorViewGrants(ctx, v)
	if err != nil {
		return nil, errStatus(http.StatusConflict, "requester_invalid", "Die Freigabe des Fernsupports gilt nicht mehr")
	}
	ag, err := h.assistantRoleGrantsFor(ctx, connChat)
	if err != nil {
		return nil, err
	}
	if g, err = h.limitAssistant(ctx, g.Intersect(ag)); err != nil {
		return nil, err
	}
	return &principal{User: vu, Session: store.Session{ID: v.OperatorSessionID, UserID: vu.ID, TenantID: v.WorkTenant()}, Grants: g,
		View: &viewCtx{S: v, Operator: vendorOperator(v)}}, nil
}

// vendorViewOpen reports whether the view of a vendor plan is still open.
func (h *handlers) vendorViewOpen(ctx context.Context, viewID string) bool {
	v, err := h.opts.Store.GetViewSession(store.Unscoped(ctx), viewID)
	return err == nil && v.Active(time.Now())
}

// ---- quiet plans: what the customer's people never get about them ----

type ctxVendorPlanKey struct{}

// withVendorPlan marks work on a vendor plan (execution in the background).
func withVendorPlan(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxVendorPlanKey{}, true)
}

// vendorAssistWork reports whether ctx is work of the vendor's assistant:
// its tools, its plans, or the support person deciding them.
func vendorAssistWork(ctx context.Context) bool {
	if a, ok := assistantFrom(ctx); ok && a.Acting == actingRemoteSupport {
		return true
	}
	if v, _ := ctx.Value(ctxVendorPlanKey{}).(bool); v {
		return true
	}
	return false
}

// quietForCustomer reports whether an audit event or a notification about
// the vendor's assistant stays away from the customer: the chat, its tools
// and the approvals of its plans (which only the support person sees). The
// changes themselves are recorded like any change of the remote support.
func quietForCustomer(ctx context.Context, action string) bool {
	if !strings.HasPrefix(action, "assistant.") && !strings.HasPrefix(action, "approval.") {
		return false
	}
	if vendorAssistWork(ctx) {
		return true
	}
	// A support person only ever decides the plans of their own assistant.
	p, ok := principalFrom(ctx)
	return ok && vendorView(p) != nil && strings.HasPrefix(action, "approval.")
}

// planSuggestion is a plan of the vendor's assistant in "Nur ansehen": shown,
// never stored, never run.
type planSuggestion struct {
	Title  string           `json:"title"`
	Reason string           `json:"reason,omitempty"`
	Steps  []suggestionStep `json:"steps"`
}

type suggestionStep struct {
	Number  int    `json:"number"`
	Summary string `json:"summary"`
	Risk    string `json:"risk"`
}

func (h *handlers) suggestionOf(title, reason string, steps []planStep) planSuggestion {
	s := planSuggestion{Title: title, Reason: reason, Steps: make([]suggestionStep, 0, len(steps))}
	for _, st := range steps {
		s.Steps = append(s.Steps, suggestionStep{Number: st.Number, Summary: st.Summary, Risk: string(h.stepRisk(st.Tool, st.Category))})
	}
	return s
}

// suggestionMessage tells the model what happened to a suggestion.
const suggestionMessage = "Nicht ausführbar: Der Kunde hat für diesen Fernsupport nur „Nur ansehen“ freigegeben. Der Vorschlag " +
	"wird dem Support-Mitarbeiter angezeigt; ausführen lässt er sich erst mit „Ändern erlauben“. Erkläre ihn kurz."

func vendorSuggestionOut(s planSuggestion) map[string]any {
	return map[string]any{"suggestion": s, "message": suggestionMessage}
}

// grantCreator returns the person who granted the remote support behind v
// (the requester of record of its plans).
func (h *handlers) grantCreator(ctx context.Context, v store.ViewSession) (string, error) {
	g, err := h.opts.Store.GetSupportGrant(store.Unscoped(ctx), strings.TrimPrefix(v.OperatorSessionID, store.VendorSessionPrefix))
	if err != nil {
		return "", err
	}
	if g.CreatedBy == "" {
		return "", errors.New("grant without creator")
	}
	return g.CreatedBy, nil
}

// isVendorTurnError reports whether err of the vendor's backend is the
// answer of the chat as it is (its message is for the support person).
func isVendorTurnError(err error) bool {
	var he *httpError
	return (errors.As(err, &he) && strings.HasPrefix(he.Code, "vendor_assist")) || errors.Is(err, errVendorAssistProvider)
}
