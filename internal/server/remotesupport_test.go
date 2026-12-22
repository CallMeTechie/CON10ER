package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/relay"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/supportlink"
)

const relayDomain = "support.test"

// remoteFixture is an installation with two tenants and an in-process relay.
// The installation reaches the relay only by dialing out; the vendor's
// browser reaches only the relay.
type remoteFixture struct {
	*tenantFixture
	relay    *relay.Relay
	relaySrv *httptest.Server
	key      ed25519.PrivateKey
}

func newRemoteFixture(t *testing.T, mods ...func(*Options)) *remoteFixture {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keys := supportlink.Keys{supportlink.KeyID(pub): pub}
	r, err := relay.New(relay.Config{Domain: relayDomain, Scheme: "http", Keys: keys})
	if err != nil {
		t.Fatal(err)
	}
	rs := httptest.NewServer(r)
	t.Cleanup(func() {
		r.Close()
		rs.Close()
	})
	f := &remoteFixture{relay: r, relaySrv: rs, key: key}
	f.tenantFixture = newTenantFixtureWith(t, func(o *Options) {
		o.RemoteSupport = RemoteSupportOptions{RelayURL: "http://" + relayDomain, VendorKeys: keys, NoLoop: true,
			Dial: f.dialRelay}
		for _, mod := range mods {
			mod(o)
		}
	})
	return f
}

// dialRelay connects any host name to the relay (the DNS of the test).
func (f *remoteFixture) dialRelay(ctx context.Context, network, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, f.relaySrv.Listener.Addr().String())
}

func (f *remoteFixture) token(t *testing.T, mod func(*supportlink.Claims)) string {
	t.Helper()
	jti := make([]byte, 16)
	_, _ = rand.Read(jti)
	now := time.Now()
	c := supportlink.Claims{Iss: supportlink.Issuer, Aud: relayDomain, Sub: "marc@con10er.com", Name: "Marc Backes",
		Scope: supportlink.ScopeConnect, Customer: "Bäckerei Lutz", Ticket: "#2318", Iat: now.Unix(), Exp: now.Add(2 * time.Minute).Unix(),
		Jti: hex.EncodeToString(jti)}
	if mod != nil {
		mod(&c)
	}
	tok, err := supportlink.Sign(f.key, c)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// vendor is the support person's browser: it only knows the relay.
type vendor struct {
	t    *testing.T
	h    *http.Client
	base string // http://<session host>
}

func (f *remoteFixture) browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Transport: &http.Transport{DialContext: f.dialRelay}}
}

// connect posts the token like the shop's form and follows the redirects.
func (f *remoteFixture) connect(t *testing.T, tok string) (*vendor, int, string) {
	t.Helper()
	return f.connectForm(t, url.Values{"token": {tok}})
}

// connectForm posts the shop's form (token and, since 0.8.0, assist).
func (f *remoteFixture) connectForm(t *testing.T, form url.Values) (*vendor, int, string) {
	t.Helper()
	b := f.browser()
	res, err := b.PostForm("http://"+relayDomain+supportlink.VendorConnectPath, form)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(res.Body)
	final := res.Request.URL
	if final.Host == relayDomain {
		return nil, res.StatusCode, string(body)
	}
	return &vendor{t: t, h: b, base: "http://" + final.Host}, res.StatusCode, string(body)
}

func (v *vendor) do(method, path string, body any, out any) int {
	v.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, v.base+"/api/v1"+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := v.h.Do(req)
	if err != nil {
		v.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(res.Body)
	if out != nil && len(data) > 0 && strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		_ = json.Unmarshal(data, out)
	}
	return res.StatusCode
}

func (f *remoteFixture) grant(t *testing.T, mode api.RemoteSupportGrantRequestMode, tenants ...string) api.RemoteSupportGrant {
	t.Helper()
	var g api.RemoteSupportGrant
	if code := f.admin.do("POST", "/remote-support/grants", api.RemoteSupportGrantRequest{Minutes: 60, Mode: mode, TenantIds: tenants}, &g); code != 201 {
		t.Fatalf("grant: %d", code)
	}
	if g.Code == nil || g.Status != api.RemoteSupportGrantStatusWaiting {
		t.Fatalf("no code after granting: %+v", g)
	}
	return g
}

func (f *remoteFixture) state(t *testing.T) api.RemoteSupportState {
	t.Helper()
	var s api.RemoteSupportState
	if code := f.admin.do("GET", "/remote-support", nil, &s); code != 200 {
		t.Fatalf("state: %d", code)
	}
	return s
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestRemoteSupportEndToEnd: grant → code → the vendor connects through the
// relay (the installation's own listener is gone by then) → read-only and
// tenant-scoped → live log and audit → "Sofort trennen" → gone.
func TestRemoteSupportEndToEnd(t *testing.T) {
	f := newRemoteFixture(t)
	s := f.state(t)
	if !s.Available || !s.Enabled || !s.CanGrant || s.RelayHost != relayDomain || len(s.Tenants) < 2 {
		t.Fatalf("state: %+v", s)
	}
	// Tenant administrators may not grant by default.
	if code := f.adminA.do("POST", "/remote-support/grants", api.RemoteSupportGrantRequest{Minutes: 60, Mode: "read",
		TenantIds: []string{f.a.Id}}, nil); code != 403 {
		t.Fatalf("tenant admin grants: %d", code)
	}
	if code := f.admin.do("POST", "/remote-support/grants", api.RemoteSupportGrantRequest{Minutes: 30, Mode: "read",
		TenantIds: []string{f.a.Id}}, nil); code != 400 {
		t.Fatalf("30 minutes: %d", code)
	}
	g := f.grant(t, api.RemoteSupportGrantRequestModeRead, f.a.Id)
	if code, ok := supportlink.NormalizeCode(*g.Code); !ok || code != *g.Code {
		t.Fatalf("code: %q", *g.Code)
	}
	if st := f.relay.Stats(); st.Installations != 1 {
		t.Fatalf("relay: %+v", st)
	}

	// From here on the installation has no listener at all: everything the vendor
	// does arrives over the connection it opened itself.
	_ = f.e.srv.Listener.Close()
	adminDo := func(method, path string) int {
		req := httptest.NewRequest(method, "http://installation/api/v1"+path, nil)
		u, _ := url.Parse(f.e.srv.URL)
		for _, c := range f.admin.h.Jar.Cookies(u) {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		f.e.h.root.ServeHTTP(rec, req)
		return rec.Code
	}

	v, code, body := f.connect(t, f.token(t, func(c *supportlink.Claims) { c.Code = strings.ToLower(*g.Code) }))
	if v == nil {
		t.Fatalf("connect: %d %s", code, body)
	}
	if !strings.HasSuffix(strings.Split(strings.TrimPrefix(v.base, "http://"), ":")[0], "."+relayDomain) {
		t.Fatalf("session host: %s", v.base)
	}
	var me api.Me
	if code := v.do("GET", "/auth/me", nil, &me); code != 200 {
		t.Fatalf("me: %d", code)
	}
	if me.View == nil || me.View.Kind != api.ViewSessionKindVendor || me.View.Mode != api.ViewSessionModeRead || me.View.Remote == nil ||
		me.View.Remote.VendorName != "Marc Backes" || me.View.Remote.Customer != "Bäckerei Lutz" || me.Tenant == nil ||
		me.Tenant.ActiveId != f.a.Id || me.Tenant.PlatformAdmin {
		t.Fatalf("vendor me: %+v %+v", me.View, me.Tenant)
	}
	for _, p := range me.Permissions {
		if !slices.Contains(vendorPermissions, p) && !slices.Contains(vendorVaultPermissions(store.ViewModeRead), p) {
			t.Fatalf("vendor holds %s", p)
		}
	}
	// "Nur ansehen": the Tresor's metadata, never vault:manage (0.8.0).
	if !slices.Contains(me.Permissions, "vault:read") || slices.Contains(me.Permissions, "vault:manage") ||
		slices.Contains(me.Permissions, "user:manage") {
		t.Fatalf("permissions: %v", me.Permissions)
	}
	// Only the granted tenant's host exists.
	var envs []api.Environment
	if code := v.do("GET", "/environments", nil, &envs); code != 200 || len(envs) != 1 || envs[0].Id != f.hostA {
		t.Fatalf("environments: %d %+v", code, envs)
	}
	if code := v.do("PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: f.b.Id}, nil); code != 403 {
		t.Fatalf("switch to a tenant not granted: %d", code)
	}
	// Nur ansehen: nothing changes; the server's support tools stay closed.
	for _, c := range []struct{ method, path string }{
		{"POST", "/environments/" + f.hostA + "/containers/kasse-db/restart"},
		{"POST", "/support/bundle"},
		{"GET", "/remote-support"},
		{"GET", "/support-access"},
		{"POST", "/view-sessions/current/extend"},
		{"GET", "/tenants/" + f.b.Id},
		{"GET", "/environments/" + f.hostA + "/containers/kasse-db/exec"},
	} {
		if code := v.do(c.method, c.path, nil, nil); code != 403 {
			t.Fatalf("%s %s in the vendor view: %d", c.method, c.path, code)
		}
	}
	if code := v.do("GET", "/support/status", nil, nil); code != 200 {
		t.Fatalf("status & diagnose: %d", code)
	}
	if code := v.do("POST", "/view-sessions/current/events", api.ViewEvent{Kind: "page", Path: "/help/status", Title: ptr("Status & Diagnose")}, nil); code != 204 {
		t.Fatalf("page event: %d", code)
	}
	if code := v.do("POST", "/view-sessions/current/note", api.VendorNote{Text: "Speicher auf bl-server ist voll."}, nil); code != 204 {
		t.Fatalf("note: %d", code)
	}
	// A header from the browser cannot pose as another session.
	req, _ := http.NewRequest("GET", v.base+"/api/v1/auth/me", nil)
	req.Header.Set(supportlink.HeaderSession, "forged")
	res, err := v.h.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("forged header: %d", res.StatusCode)
	}

	// The customer's page shows the connection and what the support did (and the audit log has it).
	if code := adminDo("GET", "/remote-support"); code != 200 {
		t.Fatalf("customer state without listener: %d", code)
	}
	st := f.stateVia(t)
	if len(st.Active) != 1 || st.Active[0].Status != api.RemoteSupportGrantStatusConnected || st.Active[0].VendorName == nil ||
		*st.Active[0].VendorName != "Marc Backes" {
		t.Fatalf("active: %+v", st.Active)
	}
	kinds := []string{}
	for _, e := range st.Active[0].Events {
		kinds = append(kinds, string(e.Kind))
	}
	for _, k := range []string{"connect", "blocked", "page", "note"} {
		if !slices.Contains(kinds, k) {
			t.Fatalf("live log %v lacks %s", kinds, k)
		}
	}
	audit, err := f.e.db.ListAudit(store.Unscoped(context.Background()), store.AuditFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var blocked, connected bool
	for _, e := range audit {
		if e.Action == "viewas.blocked" && e.ActorName == "Hersteller-Support (Marc Backes)" && e.TenantID == f.a.Id {
			blocked = true
		}
		if e.Action == "support.remote.connect" && e.Outcome == outcomeSuccess {
			connected = true
		}
	}
	if !blocked || !connected {
		t.Fatalf("audit: blocked %v connected %v", blocked, connected)
	}

	// "Sofort trennen": the grant ends, the vendor's session and the relay registration are gone.
	// The installation itself is asked past the relay, with the secret of the open session.
	c := f.e.h.remoteConn(g.Id)
	var vl *vendorLink
	c.mu.Lock()
	for _, x := range c.vendors {
		vl = x
	}
	c.mu.Unlock()
	ask := func(h http.Handler, ctx context.Context) int {
		req := httptest.NewRequest("GET", "http://"+vl.host+"/api/v1/auth/me", nil).WithContext(ctx)
		req.Header.Set(supportlink.HeaderSession, vl.secret)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	tunnel, inside := f.e.h.tunnelHandler(c), context.WithValue(context.Background(), ctxVendorKey{}, vl)
	if a, b := ask(tunnel, context.Background()), ask(f.e.h.root, inside); a != 200 || b != 200 {
		t.Fatalf("installation before disconnect: %d %d", a, b)
	}
	if code := adminDo("DELETE", "/remote-support/grants/"+g.Id); code != 204 {
		t.Fatalf("disconnect: %d", code)
	}
	// The permission is gone with the answer to the customer, whatever the tunnel does: for new
	// requests and for one that had already passed the check of the tunnel.
	if a, b := ask(tunnel, context.Background()), ask(f.e.h.root, inside); a != 401 || b != 401 {
		t.Fatalf("installation after disconnect: %d %d", a, b)
	}
	// Through the relay the vendor gets nothing from the first request on. Until the relay has
	// noticed that the tunnel is gone it answers 502 by itself, then 401.
	waitUntil(t, "relay to end the vendor's session", func() bool {
		res, err := v.h.Get(v.base + "/api/v1/auth/me")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != 401 && (res.StatusCode != 502 || strings.TrimSpace(string(body)) != "the installation is not reachable") {
			t.Fatalf("vendor after disconnect: %d %s", res.StatusCode, body)
		}
		return res.StatusCode == 401
	})
	waitUntil(t, "relay to drop the installation", func() bool { return f.relay.Stats().Installations == 0 })
	if _, code, _ := f.connect(t, f.token(t, func(c *supportlink.Claims) { c.Code = *g.Code })); code != 404 {
		t.Fatalf("reconnect after disconnect: %d", code)
	}
	gr, err := f.e.db.GetSupportGrant(context.Background(), g.Id)
	if err != nil || gr.EndedAt == nil || gr.EndReason != "revoked" || gr.VendorEmail != "marc@con10er.com" {
		t.Fatalf("grant: %+v %v", gr, err)
	}
}

// stateVia reads the customer's state through the handler (the listener may be closed).
func (f *remoteFixture) stateVia(t *testing.T) api.RemoteSupportState {
	t.Helper()
	req := httptest.NewRequest("GET", "http://installation/api/v1/remote-support", nil)
	u, _ := url.Parse(f.e.srv.URL)
	for _, c := range f.admin.h.Jar.Cookies(u) {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	f.e.h.root.ServeHTTP(rec, req)
	var s api.RemoteSupportState
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatalf("state: %d %s", rec.Code, rec.Body.String())
	}
	return s
}

// TestRemoteSupportTokens: bad, expired, foreign, replayed and mismatched tokens never get in.
func TestRemoteSupportTokens(t *testing.T) {
	f := newRemoteFixture(t)
	g := f.grant(t, api.RemoteSupportGrantRequestModeWrite, f.a.Id, f.b.Id)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	foreign := func() string {
		tok, _ := supportlink.Sign(other, supportlink.Claims{Iss: supportlink.Issuer, Aud: relayDomain, Sub: "x@example.com", Name: "X",
			Scope: supportlink.ScopeConnect, Code: *g.Code, Iat: time.Now().Unix(), Exp: time.Now().Add(time.Minute).Unix(),
			Jti: "0123456789abcdef0123"})
		return tok
	}
	for name, tok := range map[string]string{
		"foreign key": foreign(),
		"expired": f.token(t, func(c *supportlink.Claims) {
			c.Code, c.Iat, c.Exp = *g.Code, time.Now().Add(-4*time.Minute).Unix(), time.Now().Add(-2*time.Minute).Unix()
		}),
		"too long":       f.token(t, func(c *supportlink.Claims) { c.Code, c.Exp = *g.Code, time.Now().Add(time.Hour).Unix() }),
		"other audience": f.token(t, func(c *supportlink.Claims) { c.Code, c.Aud = *g.Code, "support.example.com" }),
		"list scope":     f.token(t, func(c *supportlink.Claims) { c.Scope = supportlink.ScopeList }),
		"garbage":        "a.b.c",
	} {
		if v, code, _ := f.connect(t, tok); v != nil || code != 403 {
			t.Fatalf("%s: %d", name, code)
		}
	}
	// Unknown code.
	if v, code, _ := f.connect(t, f.token(t, func(c *supportlink.Claims) { c.Code = "C10-0000-AA" })); v != nil || code != 404 {
		t.Fatalf("unknown code: %d", code)
	}
	// A valid token works once.
	tok := f.token(t, func(c *supportlink.Claims) { c.Code = *g.Code })
	v, code, body := f.connect(t, tok)
	if v == nil {
		t.Fatalf("connect: %d %s", code, body)
	}
	if v2, code, _ := f.connect(t, tok); v2 != nil || code != 403 {
		t.Fatalf("replayed: %d", code)
	}
	// Ändern erlaubt: the vendor moves between the granted tenants.
	var me api.Me
	if code := v.do("PUT", "/auth/me/tenant", api.SwitchTenantRequest{TenantId: f.b.Id}, &me); code != 200 || me.Tenant.ActiveId != f.b.Id {
		t.Fatalf("switch: %d %+v", code, me.Tenant)
	}
	// The installation verifies on its own: replayed IDs, wrong codes and another person are refused
	// even when they come from the relay.
	c := f.e.h.remoteConn(g.Id)
	if c == nil {
		t.Fatal("no connection")
	}
	ctx := context.Background()
	if m := f.e.h.vendorConnect(ctx, c, supportlink.Message{Token: tok, Origin: "http://x." + relayDomain}); m.Reason != "replay" {
		t.Fatalf("installation replay: %+v", m)
	}
	if m := f.e.h.vendorConnect(ctx, c, supportlink.Message{Token: f.token(t, func(c *supportlink.Claims) { c.Code = "C10-1111-BB" }),
		Origin: "http://x." + relayDomain}); m.Reason != "code" {
		t.Fatalf("installation code: %+v", m)
	}
	if m := f.e.h.vendorConnect(ctx, c, supportlink.Message{Token: f.token(t, func(cl *supportlink.Claims) {
		cl.Code, cl.Sub, cl.Name = *g.Code, "eve@example.com", "Eve"
	}), Origin: "http://x." + relayDomain}); m.Reason != "other_person" {
		t.Fatalf("installation other person: %+v", m)
	}
	// The same person may come back (e.g. after closing the tab): the old session ends.
	v2, code, body := f.connect(t, f.token(t, func(c *supportlink.Claims) { c.Code = *g.Code }))
	if v2 == nil {
		t.Fatalf("reconnect: %d %s", code, body)
	}
	if code := v.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("old session after reconnect: %d", code)
	}
	if code := v2.do("GET", "/auth/me", nil, nil); code != 200 {
		t.Fatalf("new session: %d", code)
	}
	// The vendor ends the session himself ("Trennen"): the grant stays for a new connection.
	if code := v2.do("DELETE", "/view-sessions/current", nil, nil); code != 204 {
		t.Fatalf("vendor disconnect: %d", code)
	}
	if code := v2.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("after vendor disconnect: %d", code)
	}
	if s := f.state(t); len(s.Active) != 1 || s.Active[0].Status != api.RemoteSupportGrantStatusWaiting || s.Active[0].ConnectedSeconds < 0 {
		t.Fatalf("after vendor disconnect: %+v", s.Active)
	}
}

// TestRemoteSupportExpiry: an expired grant ends everything; switching
// Fernsupport off on the server disconnects at once.
func TestRemoteSupportExpiry(t *testing.T) {
	f := newRemoteFixture(t)
	g := f.grant(t, api.RemoteSupportGrantRequestModeRead, f.a.Id)
	v, code, body := f.connect(t, f.token(t, func(c *supportlink.Claims) { c.Code = *g.Code }))
	if v == nil {
		t.Fatalf("connect: %d %s", code, body)
	}
	ctx := context.Background()
	past := time.Now().Add(-time.Second).UnixMicro()
	if _, err := f.e.db.ExecContext(ctx, `UPDATE support_grants SET expires_at = ? WHERE id = ?`, past, g.Id); err != nil {
		t.Fatal(err)
	}
	// The vendor's next request already finds the grant over.
	if code := v.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("after expiry: %d", code)
	}
	f.e.h.sweepGrants(ctx, false)
	waitUntil(t, "relay to drop the expired grant", func() bool { return f.relay.Stats().Installations == 0 })
	gr, _ := f.e.db.GetSupportGrant(ctx, g.Id)
	if gr.EndedAt == nil || gr.EndReason != "expired" {
		t.Fatalf("grant: %+v", gr)
	}

	g2 := f.grant(t, api.RemoteSupportGrantRequestModeRead, f.a.Id)
	v2, _, _ := f.connect(t, f.token(t, func(c *supportlink.Claims) { c.Code = *g2.Code }))
	if v2 == nil {
		t.Fatal("connect 2")
	}
	rules := f.e.h.supportRules(ctx)
	rules.VendorEnabled = false
	if code := f.admin.do("PUT", "/support-access", rules, nil); code != 200 {
		t.Fatalf("rules: %d", code)
	}
	if code := v2.do("GET", "/auth/me", nil, nil); code != 401 {
		t.Fatalf("after switching off: %d", code)
	}
	if code := f.admin.do("POST", "/remote-support/grants", api.RemoteSupportGrantRequest{Minutes: 60, Mode: "read",
		TenantIds: []string{f.a.Id}}, nil); code != 403 {
		t.Fatalf("grant while off: %d", code)
	}
}

// TestRemoteSupportCodeLimits: guessing codes is cut off per address, even with valid tokens.
func TestRemoteSupportCodeLimits(t *testing.T) {
	f := newRemoteFixture(t)
	g := f.grant(t, api.RemoteSupportGrantRequestModeRead, f.a.Id)
	blocked := false
	for i := range 12 {
		code := "C10-" + strings.Repeat(string(rune('0'+i%10)), 4) + "-ZZ"
		if _, status, _ := f.connect(t, f.token(t, func(c *supportlink.Claims) { c.Code = code })); status == 429 {
			blocked = true
			break
		}
	}
	if !blocked {
		t.Fatal("guessing was not limited")
	}
	// Now even the right code is refused from that address for a while.
	if v, status, _ := f.connect(t, f.token(t, func(c *supportlink.Claims) { c.Code = *g.Code })); v != nil || status != 429 {
		t.Fatalf("right code while blocked: %d", status)
	}
}

// TestViewConnsClosedWithView: a WebSocket opened in a view is closed when the view ends.
func TestViewConnsClosedWithView(t *testing.T) {
	e := newEnv(t)
	v := store.ViewSession{ID: "view-ws", OperatorID: "op", OperatorSessionID: "s", Kind: store.ViewAsTenant, TenantID: store.DefaultTenantID,
		Mode: store.ViewModeRead, StartedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Hour).UTC()}
	if err := e.db.CreateViewSession(context.Background(), v); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(e.h.trackViewConn(w, r, v), r, nil)
		if err != nil {
			return
		}
		// A handler that never looks at the view.
		_, _, _ = c.Read(context.Background())
	}))
	defer srv.Close()
	c, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil) //nolint:bodyclose // websocket.Dial closes it
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the connection to be tracked", func() bool { return countViewConns(v.ID) == 1 })
	if !e.h.finishView(context.Background(), v, nil, "ended") {
		t.Fatal("finishView")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := c.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("read after the view ended: %v (ctx %v)", err, ctx.Err())
	}
	if n := countViewConns(v.ID); n != 0 {
		t.Fatalf("still tracked: %d", n)
	}
}
