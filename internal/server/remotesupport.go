package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/hashicorp/yamux"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/supportlink"
	"github.com/callmetechie/con10er/internal/version"
)

// Fernsupport (0.6.0): an administrator grants the vendor's support access
// for a limited time. This installation never opens a port for it: it
// dials out to the relay (CON10ER_SUPPORT_RELAY_URL), registers the grant
// and gets a support code. A support person who brings the code and a
// token signed by the shop (verified here again, with the shop's public
// key) gets a "vendor" view: like "Ansicht übernehmen", in the granted
// tenants only, never with anything of the server, read-only unless the
// grant allows changes, and with a fixed set of permissions on top
// (vendorPermissions). Every request of that view arrives over the
// outbound connection (tunnelHandler) and is attributed to
// "Hersteller-Support (<Name>)" in the audit log and in the live log of the
// grant. "Sofort trennen", the end of the grant or switching Fernsupport off
// closes the connection at once. See docs/fernsupport.md.

// RemoteSupportOptions configures the relay connection.
type RemoteSupportOptions struct {
	// RelayURL is the relay (default https://support.con10er.com).
	RelayURL string
	// VendorKeys are the shop's public keys; without them Fernsupport is not available.
	VendorKeys supportlink.Keys
	// Dial replaces how the relay is reached (tests).
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// NoLoop disables resuming open grants at start (tests).
	NoLoop bool
}

// DefaultRelayURL is the vendor's relay.
const DefaultRelayURL = "https://support.con10er.com"

// Grant durations in minutes: 1 hour, 24 hours, 7 days.
var remoteDurations = []int{60, 1440, 10080}

// vendorPermissions are all a vendor view can ever hold, intersected with
// the administrators' permissions of the tenant (the Tresor is added by
// vendorVaultPermissions). Missing on purpose: users,
// roles, tokens, settings, secret values, the customer's audit
// log and notification channels, the assistant,
// approvals, restores, Git and registry credentials, domains and DNS,
// host terminals and everything of the platform.
var vendorPermissions = []string{
	auth.PermEnvironmentRead, auth.PermContainerRead, auth.PermContainerLogs, auth.PermContainerStart, auth.PermContainerStop,
	auth.PermContainerRestart, auth.PermContainerKill, auth.PermContainerPause, auth.PermContainerRemove, auth.PermContainerExec,
	auth.PermStackRead, auth.PermStackWrite, auth.PermStackDeploy, auth.PermImageRead, auth.PermImageManage, auth.PermNetworkRead,
	auth.PermNetworkManage, auth.PermVolumeRead, auth.PermVolumeManage, auth.PermGitRead, auth.PermJobRead,
	auth.PermJobManage, auth.PermScanRead, auth.PermScanRun, auth.PermFileRead, auth.PermFileWrite,
	auth.PermBackupRead, auth.PermBackupRun, auth.PermSwarmRead, auth.PermProxyRead, auth.PermDNSRead, auth.PermMonitoringRead,
	auth.PermMonitoringManage,
}

// vendorVaultPermissions is the Tresor of a vendor view (0.8.0, the owner's
// rule): "Nur ansehen" reads the entries' metadata (names, purpose, where
// they are used; values never), "Ändern erlauben" also stores values
// (create entries, set values, link stack secrets). Nobody deletes a Tresor
// entry in remote support, and clear text never leaves the server
// (vendorVaultWrite, errRemoteVaultDelete).
func vendorVaultPermissions(mode string) []string {
	if mode == store.ViewModeWrite {
		return []string{auth.PermVaultRead, auth.PermVaultManage}
	}
	return []string{auth.PermVaultRead}
}

type rsState struct {
	mu    sync.Mutex
	conns map[string]*rsConn // open relay connections by grant ID
	// closed are the grants ended in this run; unsaved those whose end the database has not stored.
	closed  map[string]bool
	unsaved map[string]unsavedEnd

	reachMu sync.Mutex
	reachAt time.Time
	reachOK bool
}

// rsConn is the outbound connection of one grant.
type rsConn struct {
	grantID string
	grant   store.SupportGrant // as it was when the connection started
	cancel  context.CancelFunc
	done    chan struct{}

	mu      sync.Mutex
	code    string
	status  string // connecting, waiting, error
	err     string
	wmu     sync.Mutex
	w       *supportlink.Writer
	ctrl    net.Conn
	vendors map[string]*vendorLink // by session secret
}

// vendorLink is one connected support person.
type vendorLink struct {
	conn     *rsConn
	grantID  string
	viewID   string
	secret   string
	host     string // the session host at the relay (requests must carry it)
	ip       string
	name     string
	email    string
	customer string
	since    time.Time

	// The vendor's assistant (0.8.0): the assist token the shop signed for
	// this support person (empty: the shop sent none), why it is missing
	// or refused, and the conversations of the assistant panel, which live
	// only in memory for this connection.
	assist    string
	assistExp time.Time
	assistErr string
	chats     *vendorChats
}

type ctxVendorKey struct{}

func vendorLinkFrom(ctx context.Context) *vendorLink {
	vl, _ := ctx.Value(ctxVendorKey{}).(*vendorLink)
	return vl
}

func (c *rsConn) send(m supportlink.Message) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.w == nil {
		return errors.New("not connected")
	}
	_ = c.ctrl.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.w.Write(m)
}

func (c *rsConn) snapshot() (code, status, errText string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.code, c.status, c.err
}

func (h *handlers) remoteOpts() RemoteSupportOptions {
	o := h.opts.RemoteSupport
	if o.RelayURL == "" {
		o.RelayURL = DefaultRelayURL
	}
	return o
}

// relayHost is the relay's host name, which is also the audience of vendor tokens.
func (h *handlers) relayHost() string {
	u, err := url.Parse(h.remoteOpts().RelayURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// remoteAvailable reports whether the relay and the shop's keys are configured.
func (h *handlers) remoteAvailable() bool {
	return len(h.remoteOpts().VendorKeys) > 0 && h.relayHost() != "" && h.opts.Store != nil
}

func (h *handlers) startRemoteSupport() {
	h.rs = &rsState{conns: map[string]*rsConn{}, closed: map[string]bool{}, unsaved: map[string]unsavedEnd{}}
	if h.opts.Store == nil || h.opts.RemoteSupport.NoLoop {
		return
	}
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		ctx := h.bg
		// Vendor views of the last run lost their connection with it.
		h.endStaleVendorViews(ctx)
		h.sweepGrants(ctx, true)
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				h.rs.mu.Lock()
				for _, c := range h.rs.conns {
					c.cancel()
				}
				h.rs.mu.Unlock()
				return
			case <-t.C:
			}
			h.sweepGrants(ctx, true)
		}
	}()
}

// endStaleVendorViews ends vendor views without a live link (after a restart).
func (h *handlers) endStaleVendorViews(ctx context.Context) {
	open, err := h.opts.Store.OpenViewSessions(store.Unscoped(ctx))
	if err != nil {
		return
	}
	for _, v := range open {
		if v.Kind == store.ViewAsVendor && h.vendorLinkByView(v.ID) == nil {
			h.finishView(ctx, v, nil, "disconnected")
		}
	}
}

// sweepGrants stores ends that failed before, ends expired grants and
// (re)connects open ones without a connection.
func (h *handlers) sweepGrants(ctx context.Context, connect bool) {
	h.retryEnds(ctx)
	uctx := store.Unscoped(ctx)
	open, err := h.opts.Store.OpenSupportGrants(uctx)
	if err != nil {
		h.log.WarnContext(ctx, "reading the support grants failed", "error", err)
		return
	}
	unsaved := h.unsavedEnds()
	now := time.Now()
	for _, g := range open {
		if slices.ContainsFunc(unsaved, func(u unsavedEnd) bool { return u.grant.ID == g.ID }) {
			continue // tried above
		}
		if h.grantClosed(g.ID) {
			// Ended before a restart, but not stored then.
			ender, reason := h.storedEnd(ctx, g.ID)
			_ = h.endGrant(ctx, g, ender, reason)
			continue
		}
		if !g.Open(now) {
			_ = h.endGrant(ctx, g, nil, "expired") // logged, tried again
			continue
		}
		if !h.supportRules(ctx).VendorEnabled || !h.remoteAvailable() {
			_ = h.endGrant(ctx, g, nil, "disabled")
			continue
		}
		if connect {
			h.connectGrant(g)
		}
	}
}

// ---- API ----

var errRemoteInView = errStatus(http.StatusForbidden, "view_blocked", "In einer übernommenen Ansicht nicht möglich")

// remoteTenants returns the tenants p may grant remote support for (nil: none).
func (h *handlers) remoteTenants(ctx context.Context, p *principal) ([]store.Tenant, error) {
	uctx := store.Unscoped(ctx)
	if p.Grants.PlatformAdmin() {
		return h.opts.Store.ListTenants(uctx)
	}
	if !h.supportRules(ctx).VendorTenantAdmins {
		return nil, nil
	}
	tenant := p.Grants.Tenant()
	if tenant == "" {
		return nil, nil
	}
	admins, err := h.tenantAdminUsers(ctx, tenant)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(admins, func(u store.User) bool { return u.ID == p.User.ID }) {
		return nil, nil
	}
	t, err := h.opts.Store.GetTenant(uctx, tenant)
	if err != nil {
		return nil, err
	}
	return []store.Tenant{t}, nil
}

func (h *handlers) GetRemoteSupport(ctx context.Context, _ api.GetRemoteSupportRequestObject) (api.GetRemoteSupportResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View != nil {
		return nil, errRemoteInView
	}
	rules := h.supportRules(ctx)
	tenants, err := h.remoteTenants(ctx, p)
	if err != nil {
		return nil, err
	}
	if len(tenants) == 0 && !p.Grants.PlatformAdmin() {
		return nil, errForbidden
	}
	h.sweepGrants(ctx, false)
	out := api.RemoteSupportState{Available: h.remoteAvailable(), Enabled: rules.VendorEnabled, AllowChanges: rules.AllowChanges,
		RelayHost: h.relayHost(), Tenants: []api.ViewExplainEnv{}, Active: []api.RemoteSupportGrant{}, History: []api.RemoteSupportGrant{}}
	out.CanGrant = out.Available && out.Enabled && len(tenants) > 0
	mine := map[string]bool{}
	for _, t := range tenants {
		out.Tenants = append(out.Tenants, api.ViewExplainEnv{Id: t.ID, Name: t.Name})
		mine[t.ID] = true
	}
	list, err := h.opts.Store.ListSupportGrants(store.Unscoped(ctx), 50)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for _, g := range list {
		if !p.Grants.PlatformAdmin() && !slices.ContainsFunc(g.TenantIDs, func(id string) bool { return mine[id] }) {
			continue
		}
		if g.Open(now) {
			out.Active = append(out.Active, h.toAPIGrant(ctx, g, true))
		} else if len(out.History) < 20 {
			out.History = append(out.History, h.toAPIGrant(ctx, g, false))
		}
	}
	return api.GetRemoteSupport200JSONResponse(out), nil
}

func (h *handlers) toAPIGrant(ctx context.Context, g store.SupportGrant, open bool) api.RemoteSupportGrant {
	uctx := store.Unscoped(ctx)
	out := api.RemoteSupportGrant{Id: g.ID, Mode: api.RemoteSupportGrantMode(g.Mode), Minutes: g.Minutes, CreatedByName: g.CreatedByName,
		CreatedAt: g.CreatedAt, ExpiresAt: g.ExpiresAt, EndedAt: g.EndedAt, EndReason: nonEmpty(g.EndReason),
		VendorName: nonEmpty(g.VendorName), VendorEmail: nonEmpty(g.VendorEmail), ConnectedSeconds: g.ConnectedSeconds,
		Tenants: []api.ViewExplainEnv{}, Events: []api.RemoteSupportEvent{}, Status: api.RemoteSupportGrantStatusEnded}
	for _, id := range g.TenantIDs {
		name := id
		if t, err := h.opts.Store.GetTenant(uctx, id); err == nil {
			name = t.Name
		}
		out.Tenants = append(out.Tenants, api.ViewExplainEnv{Id: id, Name: name})
	}
	if g.EndedBy != "" && g.EndedBy != "system" {
		if u, err := h.opts.Store.GetUser(uctx, g.EndedBy); err == nil {
			out.EndedByName = ptr(displayName(u))
		}
	}
	if !open {
		return out
	}
	out.Status = api.RemoteSupportGrantStatusConnecting
	if h.grantClosed(g.ID) {
		out.Status, out.EndUnsaved = api.RemoteSupportGrantStatusError, ptr(true)
	} else if c := h.remoteConn(g.ID); c != nil {
		code, status, errText := c.snapshot()
		out.Status = api.RemoteSupportGrantStatus(status)
		out.Code = nonEmpty(code)
		out.RelayError = nonEmpty(errText)
		c.mu.Lock()
		for _, vl := range c.vendors {
			out.Status = api.RemoteSupportGrantStatusConnected
			since := vl.since
			out.ConnectedSince = &since
		}
		c.mu.Unlock()
	}
	events, err := h.opts.Store.ListSupportEvents(uctx, g.ID, 200)
	if err == nil {
		for _, e := range events {
			out.Events = append(out.Events, toAPISupportEvent(e))
		}
	}
	return out
}

func toAPISupportEvent(e store.SupportEvent) api.RemoteSupportEvent {
	var d map[string]string
	_ = json.Unmarshal([]byte(e.Data), &d)
	return api.RemoteSupportEvent{At: e.At, Kind: api.RemoteSupportEventKind(e.Kind), VendorName: nonEmpty(d["vendor"]),
		Path: nonEmpty(d["path"]), Title: nonEmpty(d["title"]), Action: nonEmpty(d["action"]), Resource: nonEmpty(d["resource"]),
		Outcome: nonEmpty(d["outcome"]), Text: nonEmpty(d["text"])}
}

func (h *handlers) CreateRemoteSupportGrant(ctx context.Context, req api.CreateRemoteSupportGrantRequestObject) (api.CreateRemoteSupportGrantResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View != nil {
		return nil, errRemoteInView
	}
	if p.Grants.MFASetupRequired {
		return nil, errMFASetupRequired
	}
	if !h.remoteAvailable() {
		return nil, errStatus(http.StatusConflict, "remote_unavailable", "Fernsupport ist auf diesem Server nicht eingerichtet")
	}
	rules := h.supportRules(ctx)
	if !rules.VendorEnabled {
		return nil, errStatus(http.StatusForbidden, "remote_disabled", "Fernsupport ist unter Server › Support-Zugänge ausgeschaltet")
	}
	allowed, err := h.remoteTenants(ctx, p)
	if err != nil {
		return nil, err
	}
	if len(allowed) == 0 {
		return nil, errForbidden
	}
	b := req.Body
	if !slices.Contains(remoteDurations, b.Minutes) {
		return nil, badRequest("Dauer: 1 Stunde, 24 Stunden oder 7 Tage")
	}
	mode := string(b.Mode)
	if mode != store.ViewModeRead && mode != store.ViewModeWrite {
		return nil, badRequest("Umfang: read oder write")
	}
	if mode == store.ViewModeWrite && !rules.AllowChanges {
		return nil, errStatus(http.StatusForbidden, "view_changes_off", "„Ändern erlauben“ ist unter Server › Support-Zugänge ausgeschaltet")
	}
	var tenantIDs, names []string
	for _, id := range b.TenantIds {
		i := slices.IndexFunc(allowed, func(t store.Tenant) bool { return t.ID == id })
		if i < 0 {
			return nil, errStatus(http.StatusForbidden, "forbidden", "Für diesen Mandanten darfst du keinen Fernsupport freigeben")
		}
		if !slices.Contains(tenantIDs, id) {
			tenantIDs, names = append(tenantIDs, id), append(names, allowed[i].Name)
		}
	}
	if len(tenantIDs) == 0 {
		return nil, badRequest("Wähle mindestens einen Mandanten")
	}
	uctx := store.Unscoped(ctx)
	open, err := h.opts.Store.OpenSupportGrants(uctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for _, g := range open {
		if g.Open(now) && slices.ContainsFunc(g.TenantIDs, func(id string) bool { return slices.Contains(tenantIDs, id) }) {
			return nil, errStatus(http.StatusConflict, "remote_active", "Für diesen Mandanten gibt es schon eine Freigabe. Zieh sie zuerst zurück.")
		}
	}
	g := store.SupportGrant{ID: uuid.NewString(), TenantIDs: tenantIDs, Mode: mode, Minutes: b.Minutes, CreatedBy: p.User.ID,
		CreatedByName: displayName(p.User), CreatedAt: now, ExpiresAt: now.Add(time.Duration(b.Minutes) * time.Minute)}
	if err := h.opts.Store.CreateSupportGrant(uctx, g); err != nil {
		return nil, err
	}
	for _, id := range tenantIDs {
		h.audit(ctx, auditEntry{Action: "support.remote.grant", ResourceType: "support_grant", ResourceID: g.ID, ResourceName: "Fernsupport",
			Outcome: outcomeSuccess, TenantID: id, Details: map[string]any{"mode": mode, "minutes": b.Minutes, "tenants": names,
				"expiresAt": g.ExpiresAt, "relay": h.relayHost()}})
	}
	c := h.connectGrant(g)
	if c == nil { // withdrawn in the same moment
		return nil, errStatus(http.StatusConflict, "conflict", "Die Freigabe ist schon beendet")
	}
	// The code usually arrives within a moment; the page asks again otherwise.
	select {
	case <-c.registered():
	case <-time.After(5 * time.Second):
	case <-ctx.Done():
	}
	return api.CreateRemoteSupportGrant201JSONResponse(h.toAPIGrant(ctx, g, true)), nil
}

func (h *handlers) EndRemoteSupportGrant(ctx context.Context, req api.EndRemoteSupportGrantRequestObject) (api.EndRemoteSupportGrantResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View != nil {
		return nil, errRemoteInView
	}
	g, err := h.opts.Store.GetSupportGrant(store.Unscoped(ctx), req.GrantId)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Freigabe nicht gefunden")
	}
	if err != nil {
		// The connection knows its grant, so the support is out all the same.
		c := h.remoteConn(req.GrantId)
		if c == nil {
			return nil, err
		}
		g = c.grant
	}
	if !p.Grants.PlatformAdmin() {
		// Tenant administrators end the grants of their tenant, even when they may no longer grant.
		tenant := p.Grants.Tenant()
		admins, err := h.tenantAdminUsers(ctx, tenant)
		if err != nil {
			return nil, err
		}
		if tenant == "" || !slices.Contains(g.TenantIDs, tenant) || !slices.ContainsFunc(admins, func(u store.User) bool { return u.ID == p.User.ID }) {
			return nil, errStatus(http.StatusNotFound, "not_found", "Freigabe nicht gefunden")
		}
	}
	if err := h.endGrant(ctx, g, &p.User, "revoked"); err != nil {
		return nil, errRemoteEndFailed
	}
	return api.EndRemoteSupportGrant204Response{}, nil
}

func (h *handlers) SendVendorNote(ctx context.Context, req api.SendVendorNoteRequestObject) (api.SendVendorNoteResponseObject, error) {
	p, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if p.View == nil || p.View.S.Kind != store.ViewAsVendor {
		return nil, errStatus(http.StatusForbidden, "forbidden", "Nur der Hersteller-Support schreibt Notizen an den Kunden")
	}
	text := strings.TrimSpace(req.Body.Text)
	if text == "" || len([]rune(text)) > 500 {
		return nil, badRequest("Notiz: 1 bis 500 Zeichen")
	}
	grantID := strings.TrimPrefix(p.View.S.OperatorSessionID, store.VendorSessionPrefix)
	g, err := h.opts.Store.GetSupportGrant(store.Unscoped(ctx), grantID)
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "support.remote.note", ResourceType: "support_grant", ResourceID: g.ID, ResourceName: "Fernsupport",
		Outcome: outcomeSuccess, Details: map[string]any{"text": text}})
	h.remoteEvent(ctx, g.ID, "note", map[string]string{"vendor": p.View.S.OperatorName, "text": text})
	h.remoteNotice(ctx, g, "note", p.View.S.OperatorName, text)
	return api.SendVendorNote204Response{}, nil
}

// ---- grants and connections ----

func (h *handlers) remoteConn(grantID string) *rsConn {
	h.rs.mu.Lock()
	defer h.rs.mu.Unlock()
	return h.rs.conns[grantID]
}

func (h *handlers) vendorLinkByView(viewID string) *vendorLink {
	h.rs.mu.Lock()
	conns := make([]*rsConn, 0, len(h.rs.conns))
	for _, c := range h.rs.conns {
		conns = append(conns, c)
	}
	h.rs.mu.Unlock()
	for _, c := range conns {
		c.mu.Lock()
		for _, vl := range c.vendors {
			if vl.viewID == viewID {
				c.mu.Unlock()
				return vl
			}
		}
		c.mu.Unlock()
	}
	return nil
}

// registered returns a channel that is closed once the relay gave a code (or the connection failed).
func (c *rsConn) registered() <-chan struct{} {
	ch := make(chan struct{})
	go func() {
		defer close(ch)
		for range 100 {
			if code, status, _ := c.snapshot(); code != "" || status == "error" {
				return
			}
			select {
			case <-c.done:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	return ch
}

// connectGrant starts the outbound connection of a grant (once); nil when
// the grant has ended.
func (h *handlers) connectGrant(g store.SupportGrant) *rsConn {
	h.rs.mu.Lock()
	defer h.rs.mu.Unlock()
	if h.grantClosedLocked(g.ID) {
		return nil
	}
	if c := h.rs.conns[g.ID]; c != nil {
		return c
	}
	ctx, cancel := context.WithDeadline(h.bg, g.ExpiresAt)
	c := &rsConn{grantID: g.ID, grant: g, cancel: cancel, done: make(chan struct{}), status: "connecting", vendors: map[string]*vendorLink{}}
	h.rs.conns[g.ID] = c
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		defer close(c.done)
		h.runGrant(ctx, c, g)
		h.rs.mu.Lock()
		if h.rs.conns[g.ID] == c {
			delete(h.rs.conns, g.ID)
		}
		h.rs.mu.Unlock()
		// Expiry ends the grant; a cancel came from endGrant.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cur, err := h.opts.Store.GetSupportGrant(store.Unscoped(h.bg), g.ID)
			if err != nil {
				cur = g
			}
			if cur.EndedAt == nil {
				_ = h.endGrant(h.bg, cur, nil, "expired") // logged, tried again
			}
		}
	}()
	return c
}

// runGrant keeps the relay connection of a grant until ctx ends, reconnecting after failures.
func (h *handlers) runGrant(ctx context.Context, c *rsConn, g store.SupportGrant) {
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		err := h.relaySession(ctx, c, g)
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		c.status, c.code = "error", ""
		if err != nil {
			c.err = truncate(err.Error(), 200)
		}
		c.mu.Unlock()
		c.wmu.Lock()
		c.w, c.ctrl = nil, nil
		c.wmu.Unlock()
		h.dropVendors(ctx, c, "disconnected")
		h.log.WarnContext(ctx, "relay connection lost", "grant", g.ID, "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
		if cur, err := h.opts.Store.GetSupportGrant(store.Unscoped(ctx), g.ID); err == nil {
			g = cur
		}
	}
}

// relaySession dials the relay, registers the grant and serves the vendor's requests.
func (h *handlers) relaySession(ctx context.Context, c *rsConn, g store.SupportGrant) error {
	o := h.remoteOpts()
	u, err := url.Parse(strings.TrimRight(o.RelayURL, "/") + supportlink.InstallPath)
	if err != nil {
		return err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if o.Dial != nil {
		tr.DialContext = o.Dial
		tr.Proxy = nil
	}
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	ws, _, err := websocket.Dial(dctx, u.String(), &websocket.DialOptions{HTTPClient: &http.Client{Transport: tr}, //nolint:bodyclose // websocket.Dial closes it
		HTTPHeader: http.Header{supportlink.HeaderProtocol: []string{fmt.Sprint(supportlink.ProtocolVersion)},
			"User-Agent": []string{"con10er/" + version.Version}}})
	cancel()
	if err != nil {
		return fmt.Errorf("relay nicht erreichbar: %w", err)
	}
	ws.SetReadLimit(4 << 20)
	nc := websocket.NetConn(context.WithoutCancel(ctx), ws, websocket.MessageBinary)
	mux, err := yamux.Client(nc, relayYamux())
	if err != nil {
		_ = nc.Close()
		return err
	}
	defer func() { _ = mux.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = mux.Close() })
	defer stop()
	ctrl, err := mux.Open()
	if err != nil {
		return err
	}
	info, err := h.grantInfo(ctx, g)
	if err != nil {
		return err
	}
	w := supportlink.NewWriter(ctrl)
	rd := supportlink.NewReader(ctrl)
	c.wmu.Lock()
	c.w, c.ctrl = w, ctrl
	c.wmu.Unlock()
	if err := c.send(supportlink.Message{Type: supportlink.MsgHello, Protocol: supportlink.ProtocolVersion, Grant: &info}); err != nil {
		return err
	}
	_ = ctrl.SetReadDeadline(time.Now().Add(20 * time.Second))
	m, err := rd.Read()
	if err != nil {
		return err
	}
	_ = ctrl.SetReadDeadline(time.Time{})
	if m.Type != supportlink.MsgRegistered {
		return fmt.Errorf("relay lehnt ab: %s", m.Error)
	}
	code, ok := supportlink.NormalizeCode(m.Code)
	if !ok {
		return errors.New("relay sent an invalid code")
	}
	c.mu.Lock()
	c.code, c.status, c.err = code, "waiting", ""
	c.mu.Unlock()
	if err := h.opts.Store.SetSupportGrantCode(store.Unscoped(ctx), g.ID, code); err != nil {
		h.log.WarnContext(ctx, "storing the support code failed", "error", err)
	}
	h.log.InfoContext(ctx, "remote support registered at the relay", "grant", g.ID, "relay", h.relayHost())
	// Requests of the vendor's browser arrive as streams the relay opens.
	srv := &http.Server{Handler: h.tunnelHandler(c), ReadHeaderTimeout: 30 * time.Second, ErrorLog: nil}
	go func() { _ = srv.Serve(mux) }()
	defer func() { _ = srv.Close() }()
	for {
		m, err := rd.Read()
		if err != nil {
			return err
		}
		if m.Type == supportlink.MsgVendorConnect {
			reply := h.vendorConnect(ctx, c, m)
			reply.ID = m.ID
			if err := c.send(reply); err != nil {
				return err
			}
		}
	}
}

func relayYamux() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.KeepAliveInterval = 20 * time.Second
	cfg.ConnectionWriteTimeout = 30 * time.Second
	cfg.LogOutput = io.Discard
	return cfg
}

func (h *handlers) grantInfo(ctx context.Context, g store.SupportGrant) (supportlink.GrantInfo, error) {
	uctx := store.Unscoped(ctx)
	id, err := h.installationID(uctx)
	if err != nil {
		return supportlink.GrantInfo{}, err
	}
	info := supportlink.GrantInfo{InstallationID: id, Name: h.deviceName(), Version: version.Version, Mode: g.Mode,
		ExpiresAt: g.ExpiresAt, GrantedBy: g.CreatedByName, Vendor: g.VendorName}
	if h.lic != nil {
		s := h.lic.Status(ctx)
		info.Edition, info.Plan = s.Edition, s.Plan
	}
	for _, t := range g.TenantIDs {
		name := t
		if tn, err := h.opts.Store.GetTenant(uctx, t); err == nil {
			name = tn.Name
		}
		info.Tenants = append(info.Tenants, name)
	}
	return info, nil
}

func randomSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func reject(code, msg string) supportlink.Message {
	return supportlink.Message{Type: supportlink.MsgVendorReject, Reason: code, Error: msg}
}

// vendorConnect checks a support person's token and opens their vendor view.
func (h *handlers) vendorConnect(ctx context.Context, c *rsConn, m supportlink.Message) supportlink.Message {
	now := time.Now()
	uctx := store.Unscoped(ctx)
	actx := withActor(ctx, actor{Type: "system", Name: "relay"})
	cl, err := supportlink.Verify(m.Token, h.remoteOpts().VendorKeys, h.relayHost(), supportlink.ScopeConnect, now)
	if err != nil {
		h.log.WarnContext(ctx, "vendor token refused", "grant", c.grantID, "error", err)
		return reject("token", "Die Anmeldung des Supports ist ungültig")
	}
	code, _, _ := c.snapshot()
	if subtle.ConstantTimeCompare([]byte(cl.Code), []byte(code)) != 1 {
		return reject("code", "Der Code passt nicht zu dieser Freigabe")
	}
	g, err := h.opts.Store.GetSupportGrant(uctx, c.grantID)
	if err != nil || !g.Open(now) || h.grantClosed(g.ID) || !h.supportRules(ctx).VendorEnabled {
		return reject("grant", "Die Freigabe ist beendet")
	}
	if err := h.opts.Store.UseSupportToken(uctx, cl.Jti, time.Unix(cl.Exp, 0), now); err != nil {
		if errors.Is(err, store.ErrConflict) {
			h.audit(actx, auditEntry{Action: "support.remote.connect", ResourceType: "support_grant", ResourceID: g.ID,
				ResourceName: "Fernsupport", Outcome: outcomeDenied, TenantID: g.TenantIDs[0],
				Details: map[string]any{"vendor": cl.Sub, "reason": "token_replayed"}})
			return reject("replay", "Diese Anmeldung wurde schon benutzt")
		}
		return reject("internal", "Interner Fehler")
	}
	origin, err := url.Parse(m.Origin)
	if err != nil || origin.Host == "" || (origin.Scheme != "https" && origin.Scheme != "http") {
		return reject("origin", "Ungültige Sitzungsadresse")
	}
	if err := h.opts.Store.BindSupportVendor(uctx, g.ID, cl.Sub, cl.Name, now.UTC()); err != nil {
		if errors.Is(err, store.ErrConflict) {
			h.audit(actx, auditEntry{Action: "support.remote.connect", ResourceType: "support_grant", ResourceID: g.ID,
				ResourceName: "Fernsupport", Outcome: outcomeDenied, TenantID: g.TenantIDs[0],
				Details: map[string]any{"vendor": cl.Sub, "boundTo": g.VendorEmail, "reason": "other_person"}})
			return reject("other_person", "Diese Freigabe gilt für "+g.VendorName+" vom Support")
		}
		return reject("grant", "Die Freigabe ist beendet")
	}
	// One support connection per grant: a new one (e.g. after closing the tab) replaces the old one.
	if open, err := h.opts.Store.VendorViews(uctx, g.ID); err == nil {
		for _, v := range open {
			if v.EndedAt == nil {
				h.finishView(ctx, v, nil, "replaced")
			}
		}
	}
	customer := strings.TrimSpace(cl.Customer)
	if customer == "" {
		customer = h.deviceName()
	}
	reason := "Fernsupport · " + code
	if cl.Ticket != "" {
		reason += " · Ticket " + cl.Ticket
	}
	v := store.ViewSession{ID: uuid.NewString(), OperatorID: "vendor:" + cl.Sub, OperatorName: cl.Name,
		OperatorSessionID: store.VendorSessionPrefix + g.ID, Kind: store.ViewAsVendor, TenantID: g.TenantIDs[0], TargetName: customer,
		Mode: g.Mode, Reason: reason, StartedAt: now.UTC(), ExpiresAt: g.ExpiresAt}
	if err := h.opts.Store.CreateViewSession(uctx, v); err != nil {
		h.log.ErrorContext(ctx, "creating the vendor view failed", "error", err)
		return reject("internal", "Interner Fehler")
	}
	vl := &vendorLink{conn: c, grantID: g.ID, viewID: v.ID, secret: randomSecret(), host: strings.ToLower(origin.Host), ip: m.IP,
		name: cl.Name, email: cl.Sub, customer: customer, since: now.UTC(), chats: newVendorChats()}
	vl.assist, vl.assistExp, vl.assistErr = h.checkAssistToken(ctx, m.Assist, cl, g, now)
	c.mu.Lock()
	c.vendors[vl.secret] = vl
	c.mu.Unlock()
	if h.grantClosed(g.ID) {
		return h.refuseClosed(ctx, vl, v)
	}
	for _, t := range g.TenantIDs {
		h.audit(actx, auditEntry{Action: "support.remote.connect", ResourceType: "support_grant", ResourceID: g.ID,
			ResourceName: "Fernsupport", Outcome: outcomeSuccess, TenantID: t, Details: map[string]any{"viewId": v.ID,
				"vendor": cl.Sub, "vendorName": cl.Name, "mode": g.Mode, "ip": m.IP, "ticket": cl.Ticket, "relay": h.relayHost()}})
	}
	h.remoteEvent(ctx, g.ID, "connect", map[string]string{"vendor": cl.Name, "text": code})
	h.remoteNotice(ctx, g, "connect", cl.Name, "")
	h.log.InfoContext(ctx, "vendor support connected", "grant", g.ID, "vendor", cl.Sub)
	return supportlink.Message{Type: supportlink.MsgVendorAccept, Session: vl.secret}
}

// dropVendors ends the vendor views of a connection that went away.
func (h *handlers) dropVendors(ctx context.Context, c *rsConn, reason string) {
	c.mu.Lock()
	links := make([]*vendorLink, 0, len(c.vendors))
	for _, vl := range c.vendors {
		links = append(links, vl)
	}
	c.mu.Unlock()
	for _, vl := range links {
		if v, err := h.opts.Store.GetViewSession(store.Unscoped(ctx), vl.viewID); err == nil && v.EndedAt == nil {
			h.finishView(ctx, v, nil, reason)
		}
	}
}

// vendorViewEnded is called once a vendor view has ended: the relay drops
// the browser session and the live log records it.
func (h *handlers) vendorViewEnded(ctx context.Context, v store.ViewSession, reason string) {
	grantID := strings.TrimPrefix(v.OperatorSessionID, store.VendorSessionPrefix)
	if h.rs == nil {
		return
	}
	if c := h.remoteConn(grantID); c != nil {
		var hit *vendorLink
		c.mu.Lock()
		for s, vl := range c.vendors {
			if vl.viewID == v.ID {
				hit = vl
				delete(c.vendors, s)
			}
		}
		c.mu.Unlock()
		if hit != nil {
			_ = c.send(supportlink.Message{Type: supportlink.MsgVendorEnd, Session: hit.secret, Reason: reason})
			h.endVendorAssist(hit)
		}
	}
	end := time.Now()
	if v.EndedAt != nil {
		end = *v.EndedAt
	}
	uctx := store.Unscoped(ctx)
	if err := h.opts.Store.AddSupportConnected(uctx, grantID, int(end.Sub(v.StartedAt).Seconds())); err != nil {
		h.log.WarnContext(ctx, "recording the support time failed", "error", err)
	}
	h.remoteEvent(ctx, grantID, "disconnect", map[string]string{"vendor": v.OperatorName, "text": reason})
}

// remoteEvent adds an entry to the live log of a grant.
func (h *handlers) remoteEvent(ctx context.Context, grantID, kind string, data map[string]string) {
	b, _ := json.Marshal(data)
	wctx, cancel := context.WithTimeout(context.WithoutCancel(store.Unscoped(ctx)), storeWriteTimeout)
	defer cancel()
	if err := h.opts.Store.AddSupportEvent(wctx, store.SupportEvent{ID: uuid.NewString(), GrantID: grantID, At: time.Now().UTC(),
		Kind: kind, Data: string(b)}); err != nil {
		h.log.WarnContext(ctx, "recording a support event failed", "error", err)
	}
}

// remoteNotice tells the person who granted the access (Eingang).
func (h *handlers) remoteNotice(ctx context.Context, g store.SupportGrant, event, vendor, text string) {
	data, _ := json.Marshal(map[string]any{"grantId": g.ID, "event": event, "vendor": vendor, "text": text, "mode": g.Mode})
	wctx, cancel := context.WithTimeout(context.WithoutCancel(store.Unscoped(ctx)), storeWriteTimeout)
	defer cancel()
	tenant := ""
	if len(g.TenantIDs) > 0 {
		tenant = g.TenantIDs[0]
	}
	if err := h.opts.Store.CreateUserNotice(wctx, store.UserNotice{ID: uuid.NewString(), UserID: g.CreatedBy, TenantID: tenant,
		Kind: store.NoticeRemoteSupport, RefID: g.ID, Data: string(data), CreatedAt: time.Now().UTC()}); err != nil {
		h.log.WarnContext(ctx, "storing a remote support notice failed", "error", err)
	}
}

// recordVendorAudit mirrors an audit event of a vendor view into the live log
// of its grant; in "Ändern erlauben" every change also reaches the person
// who granted the access.
func (h *handlers) recordVendorAudit(ctx context.Context, v store.ViewSession, e auditEntry) {
	grantID := strings.TrimPrefix(v.OperatorSessionID, store.VendorSessionPrefix)
	// The live log is no second place for the names the audit log hides.
	resource := store.MaskedAuditName(e.Action, e.ResourceName)
	data := map[string]string{"vendor": v.OperatorName, "action": e.Action, "resource": resource, "outcome": e.Outcome}
	kind := "action"
	switch {
	case e.Action == "viewas.page" || e.Action == "viewas.tool":
		kind = "page"
		data["path"], _ = e.Details["path"].(string)
		data["title"], _ = e.Details["title"].(string)
		data["resource"] = ""
	case e.Action == "viewas.blocked":
		kind = "blocked"
		data["path"], _ = e.Details["path"].(string)
	case e.Action == "viewas.end", e.Action == "support.remote.note", strings.HasPrefix(e.Action, "tenant.switch"):
		return
	}
	h.remoteEvent(ctx, grantID, kind, data)
	if kind == "action" && v.Mode == store.ViewModeWrite && e.Outcome == outcomeSuccess {
		if g, err := h.opts.Store.GetSupportGrant(store.Unscoped(ctx), grantID); err == nil {
			h.remoteNotice(ctx, g, "change", v.OperatorName, e.Action+" "+resource)
		}
	}
}

// ---- requests over the relay ----

// tunnelHandler serves the requests the relay forwards for the vendor's
// browser. Only requests carrying the secret of a connected support person
// pass; they reach the normal routes as that person's vendor view (see
// authenticate). Endpoints outside the web interface are not reachable.
func (h *handlers) tunnelHandler(c *rsConn) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secret := r.Header.Get(supportlink.HeaderSession)
		c.mu.Lock()
		vl := c.vendors[secret]
		c.mu.Unlock()
		if secret == "" || vl == nil || subtle.ConstantTimeCompare([]byte(vl.secret), []byte(secret)) != 1 {
			writeError(w, r, http.StatusUnauthorized, "remote_ended", "Diese Fernsupport-Sitzung ist beendet")
			return
		}
		if strings.ToLower(r.Host) != vl.host {
			writeError(w, r, http.StatusBadRequest, "bad_host", "unexpected host")
			return
		}
		for _, prefix := range []string{"/agent/", "/hooks/", "/mcp", "/oauth/", "/.well-known/", "/metrics", "/edge/", "/status/"} {
			if strings.HasPrefix(r.URL.Path, prefix) {
				writeError(w, r, http.StatusNotFound, "not_found", "not available in remote support")
				return
			}
		}
		r.Header.Del(supportlink.HeaderSession)
		r.Header.Del(supportlink.HeaderVendorIP)
		r.Header.Del("Authorization")
		r.Header.Del("X-Forwarded-For")
		r.Header.Del("X-Forwarded-Proto")
		if cs := r.Cookies(); len(cs) > 0 {
			r.Header.Del("Cookie")
			for _, ck := range cs {
				if ck.Name != SessionCookie && !strings.HasPrefix(strings.TrimPrefix(ck.Name, hostPrefix), "con10er_") {
					r.AddCookie(ck)
				}
			}
		}
		if vl.ip != "" {
			r.RemoteAddr = net.JoinHostPort(vl.ip, "0")
		}
		r = r.WithContext(context.WithValue(r.Context(), ctxVendorKey{}, vl))
		h.root.ServeHTTP(w, r)
	})
}

// serveVendor continues a request that came over the relay as the support person's vendor view.
func (h *handlers) serveVendor(w http.ResponseWriter, r *http.Request, next http.Handler, vl *vendorLink) {
	ctx := r.Context()
	uctx := store.Unscoped(ctx)
	v, err := h.opts.Store.GetViewSession(uctx, vl.viewID)
	if err != nil || v.EndedAt != nil {
		writeError(w, r, http.StatusUnauthorized, "remote_ended", "Diese Fernsupport-Sitzung ist beendet")
		return
	}
	if !v.Active(time.Now()) {
		h.finishView(ctx, v, nil, "expired")
		writeError(w, r, http.StatusUnauthorized, "remote_ended", "Diese Fernsupport-Sitzung ist abgelaufen")
		return
	}
	g, vu, err := h.vendorViewGrants(ctx, v)
	if err != nil {
		h.finishView(ctx, v, nil, "invalid")
		writeError(w, r, http.StatusUnauthorized, "remote_ended", "Diese Fernsupport-Sitzung ist beendet")
		return
	}
	op := vendorOperator(v)
	p := &principal{User: vu, Session: store.Session{ID: v.OperatorSessionID, UserID: vu.ID, TenantID: v.WorkTenant()}, Grants: g,
		View: &viewCtx{S: v, Operator: op}}
	vctx := store.WithTenant(context.WithValue(ctx, ctxPrincipal, p), g.Tenant())
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	if code, msg := viewRefusal(v, r.Method, path); code != "" {
		if code == "view_read_only" || (r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions) {
			h.audit(vctx, auditEntry{Action: "viewas.blocked", ResourceType: "request", ResourceName: r.Method + " " + path,
				Outcome: outcomeDenied, Details: map[string]any{"method": r.Method, "path": path, "code": code}})
		}
		writeError(w, r, http.StatusForbidden, code, msg)
		return
	}
	next.ServeHTTP(h.trackViewConn(w, r, v), r.WithContext(vctx))
}

// vendorOperator is the acting person of a vendor view, as the audit log names them.
func vendorOperator(v store.ViewSession) store.User {
	return store.User{ID: v.OperatorID, Username: "Hersteller-Support (" + v.OperatorName + ")", DisplayName: v.OperatorName,
		Kind: store.UserKindUser}
}

// vendorViewGrants: the administrators' permissions of the tenant, nothing
// of the platform, at most vendorPermissions; the grant must still cover the tenant.
func (h *handlers) vendorViewGrants(ctx context.Context, v store.ViewSession) (*auth.Grants, store.User, error) {
	uctx := store.Unscoped(ctx)
	work := v.WorkTenant()
	grant, err := h.opts.Store.GetSupportGrant(uctx, strings.TrimPrefix(v.OperatorSessionID, store.VendorSessionPrefix))
	if err != nil {
		return nil, store.User{}, err
	}
	if !grant.Open(time.Now()) || h.grantClosed(grant.ID) || !slices.Contains(grant.TenantIDs, work) {
		return nil, store.User{}, errors.New("grant no longer covers the tenant")
	}
	t, err := h.opts.Store.GetTenant(uctx, work)
	if err != nil {
		return nil, store.User{}, err
	}
	if t.Status == store.TenantSuspended {
		return nil, store.User{}, errors.New("tenant suspended")
	}
	tg, err := h.opts.Auth.RoleGrantsIn(uctx, auth.RoleAdministrator, work)
	if err != nil {
		return nil, store.User{}, err
	}
	tg = tg.ForView()
	tg.Restrict(append(slices.Clone(vendorPermissions), vendorVaultPermissions(v.Mode)...))
	vu := vendorOperator(v)
	vu.TenantID, vu.Role = work, auth.RoleAdministrator
	return tg, vu, nil
}

// grantTenants returns the tenants of the grant behind a vendor view.
func (h *handlers) grantTenants(ctx context.Context, v store.ViewSession) []store.Tenant {
	uctx := store.Unscoped(ctx)
	g, err := h.opts.Store.GetSupportGrant(uctx, strings.TrimPrefix(v.OperatorSessionID, store.VendorSessionPrefix))
	if err != nil {
		return nil
	}
	var out []store.Tenant
	for _, id := range g.TenantIDs {
		if t, err := h.opts.Store.GetTenant(uctx, id); err == nil {
			out = append(out, t)
		}
	}
	return out
}

// ---- status ----

// remoteStatus is the row "Support-Verbindung" of Status & Diagnose; the
// relay is asked at most once a minute.
type remoteStatus = struct {
	Configured bool                                    `json:"configured"`
	Connected  bool                                    `json:"connected"`
	Reachable  api.SupportStatusRemoteSupportReachable `json:"reachable"`
	RelayHost  string                                  `json:"relayHost"`
}

func (h *handlers) remoteStatus(ctx context.Context) *remoteStatus {
	out := &remoteStatus{Configured: h.remoteAvailable(), RelayHost: h.relayHost(),
		Reachable: api.SupportStatusRemoteSupportReachableUnknown}
	if h.rs == nil {
		return out
	}
	h.rs.mu.Lock()
	for _, c := range h.rs.conns {
		if _, status, _ := c.snapshot(); status == "waiting" {
			out.Connected = true
		}
	}
	h.rs.mu.Unlock()
	if !out.Configured {
		return out
	}
	h.rs.reachMu.Lock()
	defer h.rs.reachMu.Unlock()
	if time.Since(h.rs.reachAt) > time.Minute {
		h.rs.reachOK = h.pingRelay(ctx) == nil
		h.rs.reachAt = time.Now()
	}
	out.Reachable = api.SupportStatusRemoteSupportReachableError
	if h.rs.reachOK {
		out.Reachable = api.SupportStatusRemoteSupportReachableOk
	}
	return out
}

func (h *handlers) pingRelay(ctx context.Context) error {
	o := h.remoteOpts()
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if o.Dial != nil {
		tr.DialContext, tr.Proxy = o.Dial, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, strings.TrimRight(o.RelayURL, "/")+"/healthz", nil)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("relay answered %d", res.StatusCode)
	}
	return nil
}
