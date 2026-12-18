package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// Support-Anfragen (0.6.0): everybody can ask for help inside the
// installation (Hilfe & Support › Anfragen). A request goes up level by
// level: Mandanten-Admin → Provider (for sub-tenants of a provider) →
// Betreiber → Hersteller. Levels without people, and levels whose people
// all sit on a lower level already (the provider who also runs the server),
// are skipped. Every message carries the level it was written on and who
// may read it: answers reach everybody on the request, what goes along with
// a hand-over stays with the receiving level and above, internal notes stay
// on their level. Only the operator (licence holder) hands a request to the
// vendor (tickets_vendor.go). See docs/handbuch/de/hilfe/support-anfragen.md.

const (
	ticketMaxFile      = 10 << 20 // attachments
	ticketRetention    = 2 * 365 * 24 * time.Hour
	ticketFileKeep     = 90 * 24 * time.Hour
	ticketBundleKeep   = 30 * 24 * time.Hour
	ticketFileAADPrefx = "support-file:"
)

// ticketStep is one level above the person who asks.
type ticketStep struct {
	level    string
	name     string // tenant or provider name; "" for the server
	tenantID string
	people   []store.User
}

// ticketLevels describes who helps on a request of a tenant.
type ticketLevels struct {
	tenant   store.Tenant
	provider *store.Tenant
	// members are the people of every level (before skipping).
	members map[string][]store.User
	// steps are the levels a request travels through, lowest first.
	steps []ticketStep
}

func hasUser(list []store.User, id string) bool {
	return slices.ContainsFunc(list, func(u store.User) bool { return u.ID == id })
}

// platformAdminUsers returns the operators (platform administrators).
func (h *handlers) platformAdminUsers(ctx context.Context) ([]store.User, error) {
	uctx := store.Unscoped(ctx)
	users, err := h.opts.Store.ListUsers(uctx, store.UserKindUser)
	if err != nil {
		return nil, err
	}
	var out []store.User
	for _, u := range users {
		if u.Disabled {
			continue
		}
		g, err := h.opts.Auth.Grants(uctx, u, nil)
		if err == nil && g.PlatformAdmin() {
			out = append(out, u)
		}
	}
	return out, nil
}

// ticketLevelsFor computes the levels of requests of a tenant.
func (h *handlers) ticketLevelsFor(ctx context.Context, tenantID string) (*ticketLevels, error) {
	uctx := store.Unscoped(ctx)
	t, err := h.opts.Store.GetTenant(uctx, tenantID)
	if err != nil {
		return nil, err
	}
	l := &ticketLevels{tenant: t, members: map[string][]store.User{}}
	switch {
	case t.Provider:
		l.provider = &t
	case t.ParentID != "":
		if p, err := h.opts.Store.GetTenant(uctx, t.ParentID); err == nil && p.Provider {
			l.provider = &p
		}
	}
	// The default tenant ("Standard") is the operator's own: its requests go to the operator.
	if !t.Provider && t.ID != store.DefaultTenantID {
		if l.members[store.TicketLevelTenant], err = h.tenantAdminUsers(ctx, t.ID); err != nil {
			return nil, err
		}
	}
	if l.provider != nil {
		if l.members[store.TicketLevelProvider], err = h.tenantAdminUsers(ctx, l.provider.ID); err != nil {
			return nil, err
		}
	}
	if l.members[store.TicketLevelServer], err = h.platformAdminUsers(ctx); err != nil {
		return nil, err
	}
	var below []store.User
	for _, lv := range []string{store.TicketLevelTenant, store.TicketLevelProvider, store.TicketLevelServer} {
		people := l.members[lv]
		if len(people) == 0 {
			continue
		}
		if !slices.ContainsFunc(people, func(u store.User) bool { return !hasUser(below, u.ID) }) {
			continue // everybody of this level helps on a lower one already
		}
		s := ticketStep{level: lv, people: people}
		switch lv {
		case store.TicketLevelTenant:
			s.name, s.tenantID = t.Name, t.ID
		case store.TicketLevelProvider:
			s.name, s.tenantID = l.provider.Name, l.provider.ID
		}
		l.steps = append(l.steps, s)
		below = append(below, people...)
	}
	return l, nil
}

// levelsOf returns the levels a person has on requests of this tenant.
func (l *ticketLevels) levelsOf(userID string) []string {
	var out []string
	for _, lv := range []string{store.TicketLevelTenant, store.TicketLevelProvider, store.TicketLevelServer} {
		if hasUser(l.members[lv], userID) {
			out = append(out, lv)
		}
	}
	return out
}

func (l *ticketLevels) step(level string) *ticketStep {
	for i := range l.steps {
		if l.steps[i].level == level {
			return &l.steps[i]
		}
	}
	return nil
}

// startLevel is where a new request of the person goes first: the first
// level the person does not belong to.
func (l *ticketLevels) startLevel(userID string) string {
	for _, s := range l.steps {
		if !hasUser(s.people, userID) {
			return s.level
		}
	}
	if len(l.steps) > 0 {
		return l.steps[len(l.steps)-1].level
	}
	return store.TicketLevelServer
}

// next returns the step above (up) or below (down) a level.
func (l *ticketLevels) next(level string, up bool) *ticketStep {
	r := store.TicketLevelRank(level)
	if up {
		for i := range l.steps {
			if store.TicketLevelRank(l.steps[i].level) > r {
				return &l.steps[i]
			}
		}
		return nil
	}
	for i := len(l.steps) - 1; i >= 0; i-- {
		if store.TicketLevelRank(l.steps[i].level) < r {
			return &l.steps[i]
		}
	}
	return nil
}

func maxRank(levels []string) int {
	r := -1
	for _, l := range levels {
		r = max(r, store.TicketLevelRank(l))
	}
	return r
}

// canRead decides whether a viewer with these levels may read a message.
func canRead(m store.TicketMessage, levels []string) bool {
	switch m.Audience {
	case store.AudienceAll:
		return true
	case store.AudienceUp:
		return maxRank(levels) >= store.TicketLevelRank(m.Level)
	case store.AudienceLevel:
		return slices.Contains(levels, m.Level)
	}
	return false
}

// ticketAccess is what the caller may do on one request.
type ticketAccess struct {
	p      *principal
	t      store.Ticket
	lv     *ticketLevels
	levels []string // the caller's levels, "user" for the person who asked
	admin  []string // the caller's admin levels
}

func (a *ticketAccess) isAdmin() bool { return len(a.admin) > 0 }

func (a *ticketAccess) platform() bool { return slices.Contains(a.admin, store.TicketLevelServer) }

// acting is the level the caller writes on: the current one if it is
// theirs, otherwise their highest.
func (a *ticketAccess) acting() string {
	cur := a.t.Level
	if cur == store.TicketLevelVendor {
		cur = store.TicketLevelServer
	}
	if slices.Contains(a.admin, cur) {
		return cur
	}
	if len(a.admin) > 0 {
		best := a.admin[0]
		for _, l := range a.admin {
			if store.TicketLevelRank(l) > store.TicketLevelRank(best) {
				best = l
			}
		}
		return best
	}
	return store.TicketLevelUser
}

var errTicketNotFound = errStatus(http.StatusNotFound, "not_found", "Anfrage nicht gefunden")

// ticketPrincipal is the signed-in person; vendor views and API tokens do
// not work with requests.
func ticketPrincipal(ctx context.Context) (*principal, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.Grants.MFASetupRequired {
		return nil, errMFASetupRequired
	}
	if p.View != nil && p.View.S.Kind == store.ViewAsVendor {
		return nil, errStatus(http.StatusForbidden, "view_blocked", "Anfragen gibt es in der Fernsupport-Ansicht nicht")
	}
	return p, nil
}

// ticketWriter is ticketPrincipal for changes: never in a borrowed view, so
// nobody writes in somebody else's name.
func ticketWriter(ctx context.Context) (*principal, error) {
	p, err := ticketPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	if p.View != nil {
		return nil, errStatus(http.StatusForbidden, "view_blocked", "In einer übernommenen Ansicht werden keine Anfragen geschrieben")
	}
	return p, nil
}

// ticketFor loads a request and what the caller may do; requests the
// caller may not see do not exist for them.
func (h *handlers) ticketFor(ctx context.Context, p *principal, ref string) (*ticketAccess, error) {
	t, err := h.opts.Store.GetTicket(store.Unscoped(ctx), ref)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errTicketNotFound
	}
	if err != nil {
		return nil, err
	}
	return h.accessFor(ctx, p, t)
}

func (h *handlers) accessFor(ctx context.Context, p *principal, t store.Ticket) (*ticketAccess, error) {
	lv, err := h.ticketLevelsFor(ctx, t.TenantID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errTicketNotFound
		}
		return nil, err
	}
	a := &ticketAccess{p: p, t: t, lv: lv, admin: lv.levelsOf(p.User.ID)}
	if p.View != nil {
		// A borrowed view sees what the person (or the administrators) of the view see, nothing of the operator.
		a.admin = nil
		if p.View.S.Kind != store.ViewAsUser && p.View.S.TenantID == t.TenantID {
			a.admin = []string{store.TicketLevelTenant}
		}
	}
	if t.RequesterID == p.User.ID {
		a.levels = append(a.levels, store.TicketLevelUser)
	}
	a.levels = append(a.levels, a.admin...)
	if len(a.levels) == 0 {
		return nil, errTicketNotFound
	}
	return a, nil
}

// ---- reading ----

type ticketData struct {
	Event       string           `json:"event,omitempty"`
	Target      string           `json:"target,omitempty"`
	TargetLevel string           `json:"targetLevel,omitempty"`
	Org         string           `json:"org,omitempty"`
	Messages    int              `json:"messages,omitempty"`
	Bundle      bool             `json:"bundle,omitempty"`
	VendorID    int64            `json:"vendorId,omitempty"`
	Files       []vendorFileInfo `json:"files,omitempty"`
	Mode        string           `json:"mode,omitempty"`
	Minutes     int              `json:"minutes,omitempty"`
	Tenants     []string         `json:"tenants,omitempty"`
	// AuthorLevel is the level of the author when it differs from the
	// level the message is filed under (an answer handed back down).
	AuthorLevel string `json:"authorLevel,omitempty"`
}

type vendorFileInfo struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType,omitempty"`
	Size        int64  `json:"size"`
}

func parseTicketData(s string) ticketData {
	var d ticketData
	_ = json.Unmarshal([]byte(s), &d)
	return d
}

func (d ticketData) String() string {
	b, _ := json.Marshal(d)
	return string(b)
}

func toAPITicketFile(f store.TicketFile) api.SupportRequestFile {
	return api.SupportRequestFile{Id: f.ID, MessageId: nonEmpty(f.MessageID), Name: f.Name, ContentType: nonEmpty(f.ContentType),
		Size: f.Size, Kind: api.SupportRequestFileKind(f.Kind), CreatedAt: f.CreatedAt, Purged: f.PurgedAt != nil}
}

func (h *handlers) ticketNames(ctx context.Context, t store.Ticket) (tenant, provider string) {
	uctx := store.Unscoped(ctx)
	if tn, err := h.opts.Store.GetTenant(uctx, t.TenantID); err == nil {
		tenant = tn.Name
	}
	if t.ProviderID != "" {
		if pv, err := h.opts.Store.GetTenant(uctx, t.ProviderID); err == nil {
			provider = pv.Name
		}
	}
	return tenant, provider
}

// visibleMessages returns the thread as the caller may read it.
func (h *handlers) visibleMessages(ctx context.Context, a *ticketAccess) ([]store.TicketMessage, error) {
	all, err := h.opts.Store.TicketMessages(store.Unscoped(ctx), a.t.ID)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, m := range all {
		if canRead(m, a.levels) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (h *handlers) ticketSummary(ctx context.Context, a *ticketAccess, msgs []store.TicketMessage) api.SupportRequestSummary {
	t := a.t
	tenant, provider := h.ticketNames(ctx, t)
	out := api.SupportRequestSummary{Id: t.ID, Number: t.Number, Subject: t.Subject, Topic: api.SupportRequestSummaryTopic(t.Topic),
		Urgency: api.SupportRequestSummaryUrgency(t.Urgency), Status: api.SupportRequestStatus(t.Status),
		Level: api.SupportRequestLevel(t.Level), TenantId: t.TenantID, TenantName: tenant, ProviderName: nonEmpty(provider),
		RequesterName: t.RequesterName, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, ClosedAt: t.ClosedAt,
		ViewerLevel: api.SupportRequestLevel(viewerLevel(a.levels)), Mine: t.RequesterID == a.p.User.ID}
	if len(msgs) > 0 {
		// What the caller can see changed last (internal notes of other levels do not count).
		out.UpdatedAt = msgs[len(msgs)-1].CreatedAt
	}
	for _, m := range msgs {
		d := parseTicketData(m.Data)
		switch {
		case m.Kind == store.MsgEvent && (d.Event == "forwarded" || d.Event == "returned"):
			out.ForwardedBy, out.ForwardedAt = ptr(m.AuthorName), ptr(m.CreatedAt)
		case (m.Kind == store.MsgMessage && m.Level != store.TicketLevelUser) || m.Kind == store.MsgVendor:
			out.LastAnswerBy = ptr(m.AuthorName)
		}
	}
	if a.platform() {
		if e, err := h.opts.Store.GetEscalation(store.Unscoped(ctx), t.ID); err == nil && e.VendorNumber != "" {
			out.VendorNumber = ptr(e.VendorNumber)
		}
	}
	return out
}

func viewerLevel(levels []string) string {
	best := store.TicketLevelUser
	for _, l := range levels {
		if store.TicketLevelRank(l) > store.TicketLevelRank(best) {
			best = l
		}
	}
	return best
}

func (h *handlers) ticketDetail(ctx context.Context, a *ticketAccess) (api.SupportRequest, error) {
	uctx := store.Unscoped(ctx)
	msgs, err := h.visibleMessages(ctx, a)
	if err != nil {
		return api.SupportRequest{}, err
	}
	files, err := h.opts.Store.TicketFiles(uctx, a.t.ID)
	if err != nil {
		return api.SupportRequest{}, err
	}
	sum := h.ticketSummary(ctx, a, msgs)
	t := a.t
	out := api.SupportRequest{Id: t.ID, Number: t.Number, Subject: t.Subject, Topic: api.SupportRequestTopic(t.Topic),
		Urgency: api.SupportRequestUrgency(t.Urgency), Status: sum.Status, Level: sum.Level, TenantId: t.TenantID,
		TenantName: sum.TenantName, ProviderName: sum.ProviderName, RequesterName: t.RequesterName, CreatedAt: t.CreatedAt,
		UpdatedAt: t.UpdatedAt, ClosedAt: t.ClosedAt, ViewerLevel: sum.ViewerLevel, Mine: sum.Mine,
		Refs: []api.SupportRequestRef{}, Messages: []api.SupportRequestMessage{}, Path: []api.SupportPathStep{}}
	for _, l := range a.levels {
		out.ViewerLevels = append(out.ViewerLevels, api.SupportRequestLevel(l))
	}
	_ = json.Unmarshal([]byte(t.Refs), &out.Refs)
	if a.isAdmin() || sum.Mine {
		var c api.SupportRequestContext
		if json.Unmarshal([]byte(t.Context), &c) == nil && (c.Page != nil || c.Version != nil || c.Errors != nil) {
			out.Context = &c
		}
	}
	readable := map[string]bool{}
	for _, m := range msgs {
		readable[m.ID] = true
	}
	for _, m := range msgs {
		d := parseTicketData(m.Data)
		shown := m.Level
		if d.AuthorLevel != "" {
			shown = d.AuthorLevel
		}
		am := api.SupportRequestMessage{Id: m.ID, Kind: api.SupportRequestMessageKind(m.Kind), Level: api.SupportRequestLevel(shown),
			Audience: api.SupportRequestMessageAudience(m.Audience), AuthorName: m.AuthorName, Text: m.Body, CreatedAt: m.CreatedAt,
			Files: []api.SupportRequestFile{}, Mine: ptr(m.AuthorID != "" && m.AuthorID == a.p.User.ID)}
		if d.Event != "" {
			am.Event = ptr(api.SupportRequestMessageEvent(d.Event))
			am.Target = nonEmpty(d.Target)
			if d.TargetLevel != "" {
				am.TargetLevel = ptr(api.SupportRequestLevel(d.TargetLevel))
			}
			if d.Event == "escalated" {
				if d.Org != "" {
					out.EscalatedBy = ptr(d.Org)
				}
				if a.platform() {
					am.WithMessages, am.WithBundle = ptr(d.Messages), ptr(d.Bundle)
				}
			}
			if d.Org != "" && !a.platform() && d.Event == "escalated" {
				// Lower levels see the organisation, not the person at the operator.
				am.AuthorName = d.Org
			}
		}
		if m.Kind == store.MsgRemoteRequest {
			mode := api.SupportRemoteRequestMode(d.Mode)
			if mode != api.SupportRemoteRequestModeWrite {
				mode = api.SupportRemoteRequestModeRead
			}
			ids := d.Tenants
			if ids == nil {
				ids = []string{}
			}
			am.Remote = &api.SupportRemoteRequest{Minutes: max(d.Minutes, 60), Mode: mode, TenantIds: ids}
		}
		if len(d.Files) > 0 && a.platform() {
			vf := make([]api.SupportVendorFile, 0, len(d.Files))
			for _, f := range d.Files {
				vf = append(vf, api.SupportVendorFile{Id: f.ID, Name: f.Name, ContentType: nonEmpty(f.ContentType), Size: f.Size})
			}
			am.VendorFiles = &vf
		}
		for _, f := range files {
			if f.MessageID == m.ID {
				am.Files = append(am.Files, toAPITicketFile(f))
			}
		}
		out.Messages = append(out.Messages, am)
	}
	out.Path = h.ticketPath(a, msgs)
	out.Actions = h.ticketActions(ctx, a)
	if a.platform() {
		if e, err := h.opts.Store.GetEscalation(uctx, t.ID); err == nil {
			out.Escalation = toAPIEscalation(e)
		}
	}
	return out, nil
}

func toAPIEscalation(e store.Escalation) *api.SupportEscalationState {
	s := &api.SupportEscalationState{State: api.SupportEscalationStateState(e.State), Priority: api.SupportEscalationStatePriority(e.Priority),
		EscalatedAt: e.EscalatedAt, EscalatedBy: e.EscalatedName, ResponseDueAt: e.ResponseDueAt, LastPollAt: e.LastPollAt,
		VendorNumber: nonEmpty(e.VendorNumber), ErrorCode: nonEmpty(e.ErrorCode), Error: nonEmpty(e.LastError)}
	if e.VendorStatus != "" {
		s.VendorStatus = ptr(api.SupportEscalationStateVendorStatus(e.VendorStatus))
	}
	return s
}

func userNames(list []store.User) []string {
	out := make([]string, 0, len(list))
	for _, u := range list {
		out = append(out, displayName(u))
	}
	slices.Sort(out)
	return out
}

// ticketPath is the way of the request: the person, the levels (with the
// person who handed it on, once passed) and the vendor.
func (h *handlers) ticketPath(a *ticketAccess, msgs []store.TicketMessage) []api.SupportPathStep {
	cur := store.TicketLevelRank(a.t.Level)
	handled := map[string]string{}
	escalated := false
	for _, m := range msgs {
		d := parseTicketData(m.Data)
		if m.Kind == store.MsgEvent && (d.Event == "forwarded" || d.Event == "escalated") && m.AuthorName != "" {
			handled[m.Level] = m.AuthorName
		}
		if d.Event == "escalated" {
			escalated = true
		}
	}
	out := []api.SupportPathStep{{Level: api.SupportRequestLevelUser, Name: a.t.RequesterName, People: []string{a.t.RequesterName},
		Passed: ptr(true), You: ptr(a.t.RequesterID == a.p.User.ID)}}
	for _, s := range a.lv.steps {
		r := store.TicketLevelRank(s.level)
		st := api.SupportPathStep{Level: api.SupportRequestLevel(s.level), Name: s.name, People: userNames(s.people),
			Current: ptr(r == cur), Passed: ptr(r < cur), You: ptr(slices.Contains(a.admin, s.level))}
		if n, ok := handled[s.level]; ok && r < cur {
			st.People = []string{n}
		}
		out = append(out, st)
	}
	out = append(out, api.SupportPathStep{Level: api.SupportRequestLevelVendor, Name: "CON10ER", People: []string{},
		Current: ptr(a.t.Level == store.TicketLevelVendor), Passed: ptr(escalated && a.t.Level != store.TicketLevelVendor)})
	return out
}

func (h *handlers) ticketActions(ctx context.Context, a *ticketAccess) api.SupportRequestActions {
	out := api.SupportRequestActions{}
	if a.p.View != nil {
		return out
	}
	t := a.t
	open := t.Status != store.TicketDone
	out.Reply = open && (a.isAdmin() || t.RequesterID == a.p.User.ID)
	out.Note = open && a.isAdmin()
	out.Close = open && (a.isAdmin() || t.RequesterID == a.p.User.ID)
	out.Reopen = !open && (a.isAdmin() || t.RequesterID == a.p.User.ID)
	if open && slices.Contains(a.admin, t.Level) {
		if s := a.lv.next(t.Level, true); s != nil && !slices.Contains(a.admin, s.level) {
			out.ForwardTo = &api.SupportPathStep{Level: api.SupportRequestLevel(s.level), Name: s.name, People: userNames(s.people)}
		}
		if s := a.lv.next(t.Level, false); s != nil {
			out.ReturnTo = &api.SupportPathStep{Level: api.SupportRequestLevel(s.level), Name: s.name, People: userNames(s.people)}
		}
	}
	if a.platform() && open {
		e, err := h.opts.Store.GetEscalation(store.Unscoped(ctx), t.ID)
		switch {
		case errors.Is(err, store.ErrNotFound) || (err == nil && e.State == store.EscalationFailed):
			out.Escalate = true
		case err == nil && e.State == store.EscalationSent:
			out.FollowUp = ptr(true)
		}
	}
	if a.isAdmin() && t.RequesterID != a.p.User.ID {
		if u, err := h.opts.Store.GetUser(store.Unscoped(ctx), t.RequesterID); err == nil && !u.Disabled {
			tenant, _ := h.ticketNames(ctx, t)
			out.TakeOver = &api.SupportTakeOver{TenantId: t.TenantID, TenantName: tenant, UserId: u.ID, UserName: displayName(u)}
		}
	}
	return out
}

func (h *handlers) ListSupportRequests(ctx context.Context, req api.ListSupportRequestsRequestObject) (api.ListSupportRequestsResponseObject, error) {
	p, err := ticketPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	inbox := req.Params.Scope != nil && *req.Params.Scope == api.ListSupportRequestsParamsScopeInbox
	all, err := h.opts.Store.ListTickets(store.Unscoped(ctx))
	if err != nil {
		return nil, err
	}
	out := api.ListSupportRequests200JSONResponse{}
	levelsByTenant := map[string]*ticketLevels{}
	for _, t := range all {
		if !inbox && t.RequesterID != p.User.ID {
			continue
		}
		lv, ok := levelsByTenant[t.TenantID]
		if !ok {
			if lv, err = h.ticketLevelsFor(ctx, t.TenantID); err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			levelsByTenant[t.TenantID] = lv
		}
		if lv == nil {
			continue
		}
		a, err := h.accessFor(ctx, p, t)
		if err != nil {
			continue
		}
		if inbox {
			// The inbox holds what reached one of the caller's levels.
			if !a.isAdmin() {
				continue
			}
			lowest := 99
			for _, l := range a.admin {
				lowest = min(lowest, store.TicketLevelRank(l))
			}
			if store.TicketLevelRank(t.Level) < lowest {
				continue
			}
		}
		msgs, err := h.visibleMessages(ctx, a)
		if err != nil {
			return nil, err
		}
		out = append(out, h.ticketSummary(ctx, a, msgs))
	}
	return out, nil
}

func (h *handlers) GetSupportRequest(ctx context.Context, req api.GetSupportRequestRequestObject) (api.GetSupportRequestResponseObject, error) {
	p, err := ticketPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	a, err := h.ticketFor(ctx, p, req.Number)
	if err != nil {
		return nil, err
	}
	d, err := h.ticketDetail(ctx, a)
	if err != nil {
		return nil, err
	}
	return api.GetSupportRequest200JSONResponse(d), nil
}

func (h *handlers) GetSupportRoute(ctx context.Context, _ api.GetSupportRouteRequestObject) (api.GetSupportRouteResponseObject, error) {
	p, err := ticketPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	lv, err := h.ticketLevelsFor(ctx, homeTenant(p.User))
	if err != nil {
		return nil, err
	}
	out := api.SupportRoute{TenantName: lv.tenant.Name, Levels: []api.SupportPathStep{{Level: api.SupportRequestLevelUser,
		Name: displayName(p.User), People: []string{displayName(p.User)}, You: ptr(true)}}}
	start := store.TicketLevelRank(lv.startLevel(p.User.ID))
	for _, s := range lv.steps {
		if store.TicketLevelRank(s.level) < start {
			continue
		}
		out.Levels = append(out.Levels, api.SupportPathStep{Level: api.SupportRequestLevel(s.level), Name: s.name, People: userNames(s.people),
			Current: ptr(store.TicketLevelRank(s.level) == start)})
	}
	out.Levels = append(out.Levels, api.SupportPathStep{Level: api.SupportRequestLevelVendor, Name: "CON10ER", People: []string{}})
	return api.GetSupportRoute200JSONResponse(out), nil
}

// ---- writing ----

func cleanText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, s))
}

func ticketRef(t store.Ticket) string { return "#" + strconv.FormatInt(t.Number, 10) }

func (h *handlers) ticketAudit(ctx context.Context, t store.Ticket, action string, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	details["number"] = t.Number
	details["subject"] = truncate(t.Subject, 200)
	h.audit(ctx, auditEntry{Action: action, ResourceType: "support_request", ResourceID: t.ID, ResourceName: ticketRef(t),
		Outcome: outcomeSuccess, TenantID: t.TenantID, Details: details})
}

func (h *handlers) CreateSupportRequest(ctx context.Context, req api.CreateSupportRequestRequestObject) (api.CreateSupportRequestResponseObject, error) {
	p, err := ticketWriter(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, badRequest("body required")
	}
	b := *req.Body
	subject, text := cleanText(b.Subject), cleanText(b.Text)
	if subject == "" || text == "" || len(subject) > 200 || len(text) > 20000 {
		return nil, badRequest("Betreff und Nachricht sind nötig (Betreff höchstens 200 Zeichen)")
	}
	tenantID := homeTenant(p.User)
	lv, err := h.ticketLevelsFor(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	topic, urgency := "other", "normal"
	if b.Topic != nil {
		topic = string(*b.Topic)
	}
	if b.Urgency != nil {
		urgency = string(*b.Urgency)
	}
	refs := []api.SupportRequestRef{}
	if b.Refs != nil {
		for _, r := range *b.Refs {
			r.Name = cleanText(r.Name)
			if r.Name != "" {
				refs = append(refs, r)
			}
		}
	}
	rawRefs, _ := json.Marshal(refs)
	c := api.SupportRequestContext{}
	if b.Context != nil {
		c = *b.Context
		if c.Errors != nil {
			errs := []string{}
			for _, e := range *c.Errors {
				if e = redactSupport(cleanText(e)); e != "" {
					errs = append(errs, truncate(e, 500))
				}
			}
			c.Errors = &errs
		}
		c.Version = ptr(version.Version)
	}
	rawCtx, _ := json.Marshal(c)
	now := time.Now().UTC()
	level := lv.startLevel(p.User.ID)
	t := store.Ticket{ID: uuid.NewString(), TenantID: tenantID, RequesterID: p.User.ID, RequesterName: displayName(p.User),
		Subject: subject, Topic: topic, Urgency: urgency, Refs: string(rawRefs), Context: string(rawCtx), Level: level,
		Status: store.TicketNew, CreatedAt: now, UpdatedAt: now}
	if lv.provider != nil {
		t.ProviderID = lv.provider.ID
	}
	first := store.TicketMessage{ID: uuid.NewString(), TicketID: t.ID, Kind: store.MsgMessage, Level: store.TicketLevelUser,
		Audience: store.AudienceAll, AuthorID: p.User.ID, AuthorName: displayName(p.User), Body: text, CreatedAt: now}
	if t.Number, err = h.opts.Store.CreateTicket(store.Unscoped(ctx), t, first); err != nil {
		return nil, err
	}
	h.ticketAudit(ctx, t, "support.ticket.create", map[string]any{"level": level, "topic": topic, "urgency": urgency})
	h.ticketNotify(ctx, t, lv, ticketEvent{kind: "created", actor: p.User, text: text, level: level})
	a, err := h.accessFor(ctx, p, t)
	if err != nil {
		return nil, err
	}
	d, err := h.ticketDetail(ctx, a)
	if err != nil {
		return nil, err
	}
	return api.CreateSupportRequest201JSONResponse(d), nil
}

func (h *handlers) reloadTicket(ctx context.Context, a *ticketAccess) (*ticketAccess, error) {
	return h.ticketFor(ctx, a.p, a.t.ID)
}

func (h *handlers) detailResponse(ctx context.Context, a *ticketAccess) (api.SupportRequest, error) {
	a, err := h.reloadTicket(ctx, a)
	if err != nil {
		return api.SupportRequest{}, err
	}
	return h.ticketDetail(ctx, a)
}

func (h *handlers) AddSupportRequestMessage(ctx context.Context, req api.AddSupportRequestMessageRequestObject) (api.AddSupportRequestMessageResponseObject, error) {
	p, err := ticketWriter(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, badRequest("body required")
	}
	a, err := h.ticketFor(ctx, p, req.Number)
	if err != nil {
		return nil, err
	}
	text := cleanText(req.Body.Text)
	if text == "" || len(text) > 20000 {
		return nil, badRequest("Die Nachricht ist leer oder zu lang")
	}
	t := a.t
	now := time.Now().UTC()
	m := store.TicketMessage{ID: uuid.NewString(), TicketID: t.ID, AuthorID: p.User.ID, AuthorName: displayName(p.User), Body: text,
		CreatedAt: now}
	switch req.Body.Kind {
	case api.SupportRequestMessageInputKindReply:
		if t.Status == store.TicketDone && !a.isAdmin() && t.RequesterID != p.User.ID {
			return nil, errForbidden
		}
		if !a.isAdmin() && t.RequesterID != p.User.ID {
			return nil, errForbidden
		}
		m.Kind, m.Audience, m.Level = store.MsgMessage, store.AudienceAll, a.acting()
		if !a.isAdmin() {
			m.Level = store.TicketLevelUser
		}
		if err := h.opts.Store.AddTicketMessage(store.Unscoped(ctx), m); err != nil {
			return nil, err
		}
		status := t.Status
		switch {
		case m.Level == store.TicketLevelUser && t.Status != store.TicketVendor:
			status = store.TicketOpen
		case m.Level == t.Level && t.Status != store.TicketVendor:
			// Answered on the level that has the request: it waits for the person.
			status = store.TicketWaiting
		}
		if status != t.Status {
			if err := h.opts.Store.UpdateTicketState(store.Unscoped(ctx), t.ID, t.Level, status, now); err != nil {
				return nil, err
			}
		}
		h.ticketAudit(ctx, t, "support.ticket.reply", map[string]any{"level": m.Level})
		h.ticketNotify(ctx, t, a.lv, ticketEvent{kind: "reply", actor: p.User, text: text, level: m.Level})
	case api.SupportRequestMessageInputKindNote:
		if !a.isAdmin() {
			return nil, errForbidden
		}
		m.Kind, m.Audience, m.Level = store.MsgNote, store.AudienceLevel, a.acting()
		if err := h.opts.Store.AddTicketMessage(store.Unscoped(ctx), m); err != nil {
			return nil, err
		}
		if t.Status == store.TicketNew {
			if err := h.opts.Store.UpdateTicketState(store.Unscoped(ctx), t.ID, t.Level, store.TicketOpen, now); err != nil {
				return nil, err
			}
		}
		h.ticketAudit(ctx, t, "support.ticket.note", map[string]any{"level": m.Level})
	case api.SupportRequestMessageInputKindVendor:
		if !a.platform() {
			return nil, errForbidden
		}
		if err := h.vendorFollowUp(ctx, a, m); err != nil {
			return nil, err
		}
	default:
		return nil, badRequest("kind: reply, note oder vendor")
	}
	d, err := h.detailResponse(ctx, a)
	if err != nil {
		return nil, err
	}
	return api.AddSupportRequestMessage200JSONResponse(d), nil
}

func (h *handlers) ForwardSupportRequest(ctx context.Context, req api.ForwardSupportRequestRequestObject) (api.ForwardSupportRequestResponseObject, error) {
	p, err := ticketWriter(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, badRequest("body required")
	}
	a, err := h.ticketFor(ctx, p, req.Number)
	if err != nil {
		return nil, err
	}
	t := a.t
	if t.Status == store.TicketDone || !slices.Contains(a.admin, t.Level) {
		return nil, errStatus(http.StatusConflict, "not_your_level", "Die Anfrage liegt gerade nicht auf deiner Ebene")
	}
	up := req.Body.Direction == api.SupportRequestForwardDirectionUp
	next := a.lv.next(t.Level, up)
	if next == nil || (up && slices.Contains(a.admin, next.level)) {
		return nil, errStatus(http.StatusConflict, "no_level", "Darüber oder darunter gibt es keine Ebene, an die die Anfrage gehen kann")
	}
	text := cleanText(req.Body.Text)
	if text == "" || len(text) > 20000 {
		return nil, badRequest("Die Nachricht ist leer oder zu lang")
	}
	uctx := store.Unscoped(ctx)
	now := time.Now().UTC()
	acting := t.Level
	shared := 0
	if req.Body.NoteIds != nil && up {
		for _, id := range *req.Body.NoteIds {
			m, err := h.opts.Store.GetTicketMessage(uctx, id)
			if err != nil || m.TicketID != t.ID || m.Kind != store.MsgNote || m.Level != acting {
				return nil, badRequest("Nur interne Notizen deiner Ebene können mitgehen")
			}
			if err := h.opts.Store.SetTicketMessageAudience(uctx, m.ID, store.AudienceUp); err != nil {
				return nil, err
			}
			shared++
		}
	}
	event := "forwarded"
	if !up {
		event = "returned"
	}
	targetName := next.name
	ev := store.TicketMessage{ID: uuid.NewString(), TicketID: t.ID, Kind: store.MsgEvent, Level: acting, Audience: store.AudienceAll,
		AuthorID: p.User.ID, AuthorName: displayName(p.User), CreatedAt: now,
		Data: ticketData{Event: event, Target: targetName, TargetLevel: next.level}.String()}
	if err := h.opts.Store.AddTicketMessage(uctx, ev); err != nil {
		return nil, err
	}
	// What goes along: up, only the receiving level and above read it; down, it is an answer for the level below.
	msg := store.TicketMessage{ID: uuid.NewString(), TicketID: t.ID, Kind: store.MsgMessage, Level: acting, Audience: store.AudienceUp,
		AuthorID: p.User.ID, AuthorName: displayName(p.User), Body: text, CreatedAt: now.Add(time.Microsecond),
		Data: ticketData{Event: event, Target: targetName, TargetLevel: next.level}.String()}
	if !up {
		msg.Level, msg.Data = next.level, ticketData{Event: event, Target: targetName, TargetLevel: next.level, AuthorLevel: acting}.String()
	}
	if err := h.opts.Store.AddTicketMessage(uctx, msg); err != nil {
		return nil, err
	}
	status := store.TicketNew
	if !up {
		status = store.TicketOpen
	}
	if err := h.opts.Store.UpdateTicketState(uctx, t.ID, next.level, status, now); err != nil {
		return nil, err
	}
	h.ticketAudit(ctx, t, "support.ticket.forward", map[string]any{"from": acting, "to": next.level, "direction": req.Body.Direction,
		"notes": shared})
	t.Level = next.level
	h.ticketNotify(ctx, t, a.lv, ticketEvent{kind: event, actor: p.User, text: text, level: next.level,
		notifyRequester: req.Body.Notify != nil && *req.Body.Notify, target: targetName})
	d, err := h.detailResponse(ctx, a)
	if err != nil {
		return nil, err
	}
	return api.ForwardSupportRequest200JSONResponse(d), nil
}

func (h *handlers) SetSupportRequestStatus(ctx context.Context, req api.SetSupportRequestStatusRequestObject) (api.SetSupportRequestStatusResponseObject, error) {
	p, err := ticketWriter(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, badRequest("body required")
	}
	a, err := h.ticketFor(ctx, p, req.Number)
	if err != nil {
		return nil, err
	}
	t := a.t
	if !a.isAdmin() && t.RequesterID != p.User.ID {
		return nil, errForbidden
	}
	uctx := store.Unscoped(ctx)
	now := time.Now().UTC()
	var status, event string
	switch req.Body.Status {
	case api.SupportRequestStatusInputStatusDone:
		if t.Status == store.TicketDone {
			return nil, errStatus(http.StatusConflict, "already_done", "Die Anfrage ist schon erledigt")
		}
		status, event = store.TicketDone, "closed"
	case api.SupportRequestStatusInputStatusOpen:
		if t.Status != store.TicketDone {
			return nil, errStatus(http.StatusConflict, "not_done", "Die Anfrage ist noch offen")
		}
		status, event = store.TicketOpen, "reopened"
		if e, err := h.opts.Store.GetEscalation(uctx, t.ID); err == nil && e.State != store.EscalationFailed && e.VendorStatus != "closed" {
			status = store.TicketVendor
		}
	default:
		return nil, badRequest("status: done oder open")
	}
	level := store.TicketLevelUser
	if a.isAdmin() {
		level = a.acting()
	}
	ev := store.TicketMessage{ID: uuid.NewString(), TicketID: t.ID, Kind: store.MsgEvent, Level: level, Audience: store.AudienceAll,
		AuthorID: p.User.ID, AuthorName: displayName(p.User), CreatedAt: now, Data: ticketData{Event: event}.String()}
	if err := h.opts.Store.AddTicketMessage(uctx, ev); err != nil {
		return nil, err
	}
	if err := h.opts.Store.UpdateTicketState(uctx, t.ID, t.Level, status, now); err != nil {
		return nil, err
	}
	h.ticketAudit(ctx, t, "support.ticket.status", map[string]any{"status": status})
	h.ticketNotify(ctx, t, a.lv, ticketEvent{kind: event, actor: p.User, level: level})
	a, err = h.reloadTicket(ctx, a)
	if err != nil {
		return nil, err
	}
	msgs, err := h.visibleMessages(ctx, a)
	if err != nil {
		return nil, err
	}
	return api.SetSupportRequestStatus200JSONResponse(h.ticketSummary(ctx, a, msgs)), nil
}

func (h *handlers) ReleaseSupportRequestMessage(ctx context.Context, req api.ReleaseSupportRequestMessageRequestObject) (api.ReleaseSupportRequestMessageResponseObject, error) {
	p, err := ticketWriter(ctx)
	if err != nil {
		return nil, err
	}
	a, err := h.ticketFor(ctx, p, req.Number)
	if err != nil {
		return nil, err
	}
	if !a.platform() {
		return nil, errForbidden
	}
	uctx := store.Unscoped(ctx)
	m, err := h.opts.Store.GetTicketMessage(uctx, req.MessageId)
	if err != nil || m.TicketID != a.t.ID || m.Kind != store.MsgVendor {
		return nil, errStatus(http.StatusNotFound, "not_found", "Antwort des Herstellers nicht gefunden")
	}
	if m.Audience != store.AudienceAll {
		if err := h.opts.Store.SetTicketMessageAudience(uctx, m.ID, store.AudienceAll); err != nil {
			return nil, err
		}
		h.ticketAudit(ctx, a.t, "support.ticket.release", map[string]any{"message": m.ID})
		h.ticketNotify(ctx, a.t, a.lv, ticketEvent{kind: "reply", actor: store.User{DisplayName: m.AuthorName}, text: m.Body,
			level: store.TicketLevelServer, vendor: true})
	}
	d, err := h.detailResponse(ctx, a)
	if err != nil {
		return nil, err
	}
	return api.ReleaseSupportRequestMessage200JSONResponse(d), nil
}

// ---- files ----

func cleanFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '"' || r == '/' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		name = "datei"
	}
	return truncate(name, 200)
}

func (h *handlers) sealTicketFile(f *store.TicketFile, data []byte) error {
	if h.opts.Secrets == nil {
		return errStatus(http.StatusServiceUnavailable, "no_secret_key", "Ohne Schlüssel für Geheimnisse werden keine Anhänge gespeichert")
	}
	f.Data = h.opts.Secrets.Seal(data, ticketFileAADPrefx+f.ID)
	f.Size = int64(len(data))
	return nil
}

func (h *handlers) openTicketFile(f store.TicketFile) ([]byte, error) {
	if f.PurgedAt != nil || f.Data == nil {
		return nil, errStatus(http.StatusGone, "gone", "Die Datei wurde nach Ablauf der Aufbewahrung gelöscht")
	}
	if h.opts.Secrets == nil {
		return nil, errStatus(http.StatusServiceUnavailable, "no_secret_key", "Die Datei ist nicht lesbar")
	}
	return h.opts.Secrets.Open(f.Data, ticketFileAADPrefx+f.ID)
}

func (h *handlers) UploadSupportRequestFile(ctx context.Context, req api.UploadSupportRequestFileRequestObject) (api.UploadSupportRequestFileResponseObject, error) {
	p, err := ticketWriter(ctx)
	if err != nil {
		return nil, err
	}
	a, err := h.ticketFor(ctx, p, req.Number)
	if err != nil {
		return nil, err
	}
	if !a.isAdmin() && a.t.RequesterID != p.User.ID {
		return nil, errForbidden
	}
	data, err := io.ReadAll(io.LimitReader(req.Body, ticketMaxFile+1))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, errStatus(http.StatusRequestEntityTooLarge, "too_large", "Anhänge dürfen höchstens 10 MB groß sein")
		}
		return nil, err
	}
	if len(data) > ticketMaxFile {
		return nil, errStatus(http.StatusRequestEntityTooLarge, "too_large", "Anhänge dürfen höchstens 10 MB groß sein")
	}
	if len(data) == 0 {
		return nil, badRequest("Die Datei ist leer")
	}
	f := store.TicketFile{ID: uuid.NewString(), TicketID: a.t.ID, Kind: store.TicketFileUpload, Name: cleanFileName(req.Params.Name),
		ContentType: http.DetectContentType(data), CreatedBy: p.User.ID, CreatedAt: time.Now().UTC()}
	if req.Params.MessageId != nil && *req.Params.MessageId != "" {
		m, err := h.opts.Store.GetTicketMessage(store.Unscoped(ctx), *req.Params.MessageId)
		if err != nil || m.TicketID != a.t.ID || m.AuthorID != p.User.ID {
			return nil, badRequest("Die Nachricht gehört nicht dir oder nicht zu dieser Anfrage")
		}
		f.MessageID = m.ID
	}
	if err := h.sealTicketFile(&f, data); err != nil {
		return nil, err
	}
	if err := h.opts.Store.AddTicketFile(store.Unscoped(ctx), f); err != nil {
		return nil, err
	}
	h.ticketAudit(ctx, a.t, "support.ticket.file", map[string]any{"file": f.Name, "size": f.Size})
	f.Data = nil
	return api.UploadSupportRequestFile201JSONResponse(toAPITicketFile(f)), nil
}

// fileReadable: files of readable messages; files without a message only for their author.
func (h *handlers) fileReadable(ctx context.Context, a *ticketAccess, f store.TicketFile) bool {
	if f.MessageID == "" {
		return f.CreatedBy == a.p.User.ID
	}
	m, err := h.opts.Store.GetTicketMessage(store.Unscoped(ctx), f.MessageID)
	return err == nil && canRead(m, a.levels)
}

func attachmentHeader(name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r > 126 || r < 32 || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, urlPathEscape(name))
}

func urlPathEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (h *handlers) DownloadSupportRequestFile(ctx context.Context, req api.DownloadSupportRequestFileRequestObject) (api.DownloadSupportRequestFileResponseObject, error) {
	p, err := ticketPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	a, err := h.ticketFor(ctx, p, req.Number)
	if err != nil {
		return nil, err
	}
	f, err := h.opts.Store.GetTicketFile(store.Unscoped(ctx), req.FileId)
	if err != nil || f.TicketID != a.t.ID || !h.fileReadable(ctx, a, f) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Datei nicht gefunden")
	}
	data, err := h.openTicketFile(f)
	if err != nil {
		return nil, err
	}
	h.ticketAudit(ctx, a.t, "support.ticket.download", map[string]any{"file": f.Name, "kind": f.Kind})
	return api.DownloadSupportRequestFile200ApplicationoctetStreamResponse{Body: bytes.NewReader(data), ContentLength: int64(len(data)),
		Headers: api.DownloadSupportRequestFile200ResponseHeaders{ContentDisposition: ptr(attachmentHeader(f.Name))}}, nil
}

// ---- retention ----

// cleanupTickets deletes old requests and the content of old files.
func (h *handlers) cleanupTickets(ctx context.Context, now time.Time) {
	uctx := store.Unscoped(ctx)
	ctx = withActor(ctx, actor{Type: "system", Name: "support"})
	files, err := h.opts.Store.PurgeTicketFiles(uctx, store.TicketFileUpload, now.Add(-ticketFileKeep), now)
	if err != nil {
		h.log.WarnContext(ctx, "purging support attachments failed", "error", err)
	}
	bundles, err := h.opts.Store.PurgeTicketFiles(uctx, store.TicketFileBundle, now.Add(-ticketBundleKeep), now)
	if err != nil {
		h.log.WarnContext(ctx, "purging support bundles failed", "error", err)
	}
	numbers, err := h.opts.Store.DeleteOldTickets(uctx, now.Add(-ticketRetention))
	if err != nil {
		h.log.WarnContext(ctx, "deleting old support requests failed", "error", err)
	}
	if files+bundles > 0 || len(numbers) > 0 {
		h.audit(ctx, auditEntry{Action: "support.ticket.cleanup", ResourceType: "support_request", ResourceName: "support-requests",
			Outcome: outcomeSuccess, Details: map[string]any{"files": files, "bundles": bundles, "requests": numbers}})
	}
}
