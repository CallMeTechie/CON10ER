package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/netguard"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/supportlink"
)

// fakeAssistShop is the shop's assistant endpoint: it checks the assist token and
// answers like the scripted provider (the same body shape).
type fakeAssistShop struct {
	mu       sync.Mutex
	token    string
	inst     []string
	calls    int
	ended    int
	provider *scriptProvider
	off      bool
}

func (s *fakeAssistShop) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	tok, off := s.token, s.off
	s.mu.Unlock()
	if off {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+tok {
		http.Error(w, `{"error":{"code":"token"}}`, http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	s.inst = append(s.inst, r.Header.Get(supportlink.HeaderInstallation))
	s.mu.Unlock()
	switch r.URL.Path {
	case supportlink.AssistEndPath:
		s.mu.Lock()
		s.ended++
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case supportlink.AssistMessagesPath:
		var req supportlink.AssistRequest
		body, _ := io.ReadAll(r.Body)
		if json.Unmarshal(body, &req) != nil || len(req.Messages) == 0 || len(req.Tools) == 0 {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.calls++
		s.mu.Unlock()
		pr := r.Clone(r.Context())
		pr.URL.Path = "/v1/messages"
		pr.Body = io.NopCloser(strings.NewReader(string(body)))
		s.provider.ServeHTTP(w, pr)
	default:
		http.NotFound(w, r)
	}
}

func (f *remoteFixture) assistToken(t *testing.T, code string, exp time.Time, mod func(*supportlink.Claims)) string {
	t.Helper()
	jti := make([]byte, 16)
	_, _ = rand.Read(jti)
	now := time.Now()
	c := supportlink.Claims{Iss: supportlink.Issuer, Aud: relayDomain, Sub: "marc@con10er.com", Name: "Marc Backes",
		Scope: supportlink.ScopeAssist, Code: code, Iat: now.Unix(), Exp: exp.Unix(), Jti: hex.EncodeToString(jti)}
	if mod != nil {
		mod(&c)
	}
	tok, err := supportlink.Sign(f.key, c)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func vendorSay(t *testing.T, v *vendor, conv, text string) []api.ChatMessage {
	t.Helper()
	var added []api.ChatMessage
	if code := v.do("POST", "/assistant/conversations/"+conv+"/messages", api.SendChatMessageJSONRequestBody{Text: text}, &added); code != 200 {
		t.Fatalf("vendor says %q: %d", text, code)
	}
	return added
}

func toolOutputs(msgs []api.ChatMessage) string {
	var b strings.Builder
	for _, m := range msgs {
		for _, bl := range m.Blocks {
			if bl.Output != nil {
				b.WriteString(*bl.Output)
			}
		}
	}
	return b.String()
}

// TestVendorAssistant: the support person's own assistant in remote support
// (0.8.0). Model rounds go to the shop with the assist token, tools run here
// with the grant's rights, plans are decided by the support person, and the
// customer sees only the changes, recorded like every remote-support change.
func TestVendorAssistant(t *testing.T) {
	fp := &scriptProvider{script: func(text string) (string, map[string]any) {
		switch {
		case strings.Contains(text, "Uptime anlegen"):
			return "uptime_create", map[string]any{"name": "www-check", "kind": "http", "target": "https://www.kanzlei-weber.example/"}
		case strings.Contains(text, "Plan"):
			return "propose_plan", map[string]any{"title": "Überwachung einrichten", "steps": []map[string]any{
				{"tool": "uptime_create", "arguments": map[string]any{"name": "plan-check", "kind": "http",
					"target": "https://cloud.kanzlei-weber.example/"}}}}
		}
		return "", nil
	}}
	shop := &fakeAssistShop{provider: fp}
	shopSrv := httptest.NewServer(shop)
	t.Cleanup(shopSrv.Close)
	f := newRemoteFixture(t, func(o *Options) {
		o.VendorSupport = VendorSupportOptions{URL: shopSrv.URL, NoLoop: true}
	})
	// The customer's own provider must never be used for the vendor.
	key, model := "sk-customer-secret", "assist-standard"
	custProv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the customer's provider was called for the vendor")
		http.Error(w, "no", http.StatusTeapot)
	}))
	t.Cleanup(custProv.Close)
	if code := f.admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key, ProviderUrl: &custProv.URL, Model: &model}, nil); code != 200 {
		t.Fatalf("customer provider: %d", code)
	}

	g := f.grant(t, api.RemoteSupportGrantRequestModeWrite, f.a.Id)
	assist := f.assistToken(t, *g.Code, g.ExpiresAt, nil)
	shop.mu.Lock()
	shop.token = assist
	shop.mu.Unlock()
	v, code, body := f.connectForm(t, url.Values{"token": {f.token(t, func(c *supportlink.Claims) { c.Code = *g.Code })},
		supportlink.FormAssist: {assist}})
	if v == nil {
		t.Fatalf("connect: %d %s", code, body)
	}
	var st api.AssistantStatus
	if code := v.do("GET", "/assistant/status", nil, &st); code != 200 || st.Vendor == nil || !st.Vendor.Available || !st.ChatConfigured ||
		st.Vendor.Mode != api.AssistantVendorModeWrite || st.Vendor.Name != "Marc Backes" || st.Model != nil {
		t.Fatalf("vendor status: %d %+v %+v", code, st, st.Vendor)
	}
	var conv api.Conversation
	if code := v.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv); code != 201 {
		t.Fatalf("vendor conversation: %d", code)
	}
	// The vendor's conversations live in memory only, never in the customer's database.
	if list, err := f.e.db.ListConversations(context.Background(), "vendor:marc@con10er.com", 10); err != nil || len(list) != 0 {
		t.Fatalf("stored vendor conversations: %v %v", list, err)
	}
	var convs []api.Conversation
	if code := v.do("GET", "/assistant/conversations", nil, &convs); code != 200 || len(convs) != 0 {
		t.Fatalf("a conversation without messages is not history: %d %+v", code, convs)
	}

	// A plan: the support person decides it, without four eyes.
	id := approvalIn(vendorSay(t, v, conv.Id, "Plan bitte"))
	if code := v.do("GET", "/assistant/conversations", nil, &convs); code != 200 || len(convs) != 1 {
		t.Fatalf("vendor conversations: %d %+v", code, convs)
	}
	if id == "" {
		t.Fatalf("no plan: %s", fp.lastResult())
	}
	var a api.ApprovalRequest
	if code := v.do("GET", "/approvals/"+id, nil, &a); code != 200 || !a.CanDecide || deref(a.FourEyes) || a.RequiredApprovals != 1 {
		t.Fatalf("vendor plan: %d %+v", code, a)
	}
	// The customer's people neither see nor decide it.
	for _, c := range []*cl{f.admin, f.adminA} {
		if code := c.do("GET", "/approvals/"+id, nil, nil); code != 404 {
			t.Fatalf("customer sees the vendor plan: %d", code)
		}
		var list []api.ApprovalRequest
		c.do("GET", "/approvals", nil, &list)
		for _, x := range list {
			if x.Id == id {
				t.Fatal("vendor plan in the customer's list")
			}
		}
		var sum api.ApprovalSummary
		c.do("GET", "/approvals/summary", nil, &sum)
		if sum.MyPending != 0 {
			t.Fatalf("customer summary counts the vendor plan: %+v", sum)
		}
	}
	if code := v.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, &a); code != 200 {
		t.Fatalf("vendor approves: %d", code)
	}
	waitUntil(t, "vendor plan to run", func() bool {
		v.do("GET", "/approvals/"+id, nil, &a)
		return a.Status == api.ApprovalStatusExecuted || a.Status == api.ApprovalStatusFailed
	})
	if a.Status != api.ApprovalStatusExecuted {
		t.Fatalf("vendor plan: %s %v", a.Status, a.Error)
	}
	var checks []api.UptimeCheck
	if code := f.adminA.do("GET", "/monitoring/uptime-checks", nil, &checks); code != 200 || len(checks) != 1 || checks[0].Name != "plan-check" {
		t.Fatalf("uptime checks of tenant A: %d %+v", code, checks)
	}

	// The customer's audit log has the change like every remote-support change;
	// the chat, the tools and the approval stay out of it.
	audit, err := f.e.db.ListAudit(store.Unscoped(context.Background()), store.AuditFilter{Limit: 500, TenantID: f.a.Id})
	if err != nil {
		t.Fatal(err)
	}
	var change bool
	for _, e := range audit {
		if strings.HasPrefix(e.Action, "assistant.") || strings.HasPrefix(e.Action, "approval.") {
			t.Fatalf("assistant event in the customer's audit log: %s %s", e.Action, e.ActorName)
		}
		if e.ResourceName == "plan-check" && e.Outcome == outcomeSuccess {
			change = true
			var d map[string]any
			_ = json.Unmarshal([]byte(e.Details), &d)
			if e.ActorType != "user" || e.ActorName != "Hersteller-Support (Marc Backes)" || d["assistant"] != true ||
				d["actingFor"] != actingRemoteSupport || d["remoteSupport"] == nil || d["connection"] != nil {
				t.Fatalf("change entry: %+v %v", e, d)
			}
		}
	}
	if !change {
		t.Fatal("no audit entry of the change")
	}
	events, err := f.e.db.ListSupportEvents(store.Unscoped(context.Background()), g.Id, 200)
	if err != nil {
		t.Fatal(err)
	}
	var live bool
	for _, e := range events {
		if strings.Contains(e.Data, "assistant.") || strings.Contains(e.Data, "approval.") {
			t.Fatalf("assistant in the live log: %s", e.Data)
		}
		if e.Kind == "action" && strings.Contains(e.Data, "plan-check") {
			live = true
		}
	}
	if !live {
		t.Fatalf("change not in the live log: %+v", events)
	}
	shop.mu.Lock()
	calls, inst := shop.calls, shop.inst
	shop.mu.Unlock()
	if calls < 2 || len(inst) == 0 || inst[0] == "" {
		t.Fatalf("shop calls: %d %v", calls, inst)
	}

	// The shop ends the session: the vendor learns it, the customer nothing.
	shop.mu.Lock()
	shop.token = "other"
	shop.mu.Unlock()
	if code := v.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Hallo"}, nil); code != 409 {
		t.Fatalf("after the shop refused: %d", code)
	}
	v.do("GET", "/assistant/status", nil, &st)
	if st.Vendor == nil || st.Vendor.Available || deref((*string)(st.Vendor.Reason)) != assistRejected {
		t.Fatalf("status after refusal: %+v", st.Vendor)
	}
	if code := f.admin.do("DELETE", "/remote-support/grants/"+g.Id, nil, nil); code != 204 {
		t.Fatalf("end grant: %d", code)
	}

	// "Nur ansehen": plans become suggestions nobody can run.
	g2 := f.grant(t, api.RemoteSupportGrantRequestModeRead, f.b.Id)
	assist2 := f.assistToken(t, *g2.Code, g2.ExpiresAt, nil)
	shop.mu.Lock()
	shop.token, shop.ended = assist2, 0
	shop.mu.Unlock()
	v2, code, body := f.connectForm(t, url.Values{"token": {f.token(t, func(c *supportlink.Claims) { c.Code = *g2.Code })},
		supportlink.FormAssist: {assist2}})
	if v2 == nil {
		t.Fatalf("connect read: %d %s", code, body)
	}
	if code := v2.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv); code != 201 {
		t.Fatalf("read conversation: %d", code)
	}
	added := vendorSay(t, v2, conv.Id, "Uptime anlegen")
	if approvalIn(added) != "" || !strings.Contains(toolOutputs(added), `"suggestion"`) || !strings.Contains(toolOutputs(added), "Nur ansehen") {
		t.Fatalf("read-only plan: %s", toolOutputs(added))
	}
	if list, _ := f.e.db.ListApprovals(store.Unscoped(context.Background()), store.ApprovalFilter{Limit: 50}); len(list) != 1 {
		t.Fatalf("approvals after a suggestion: %d", len(list))
	}
	if code := v2.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, nil); code != 403 {
		t.Fatalf("decide in Nur ansehen: %d", code)
	}
	if code := f.admin.do("DELETE", "/remote-support/grants/"+g2.Id, nil, nil); code != 204 {
		t.Fatalf("end grant 2: %d", code)
	}
	waitUntil(t, "shop to hear the end", func() bool {
		shop.mu.Lock()
		defer shop.mu.Unlock()
		return shop.ended == 1
	})

	// Without an assist token (the shop has no provider) or with one of
	// another grant: the panel says so to the support person only.
	g3 := f.grant(t, api.RemoteSupportGrantRequestModeWrite, f.a.Id)
	for _, x := range []struct {
		form   url.Values
		reason string
	}{
		{url.Values{"token": {f.token(t, func(c *supportlink.Claims) { c.Code = *g3.Code })}}, assistMissing},
		{url.Values{"token": {f.token(t, func(c *supportlink.Claims) { c.Code = *g3.Code })},
			supportlink.FormAssist: {f.assistToken(t, *g2.Code, g3.ExpiresAt, nil)}}, assistInvalid},
		{url.Values{"token": {f.token(t, func(c *supportlink.Claims) { c.Code = *g3.Code })},
			supportlink.FormAssist: {f.assistToken(t, *g3.Code, g3.ExpiresAt.Add(time.Hour), nil)}}, assistInvalid},
	} {
		v3, code, body := f.connectForm(t, x.form)
		if v3 == nil {
			t.Fatalf("connect without assistant: %d %s", code, body)
		}
		v3.do("GET", "/assistant/status", nil, &st)
		if st.Vendor == nil || st.Vendor.Available || st.ChatConfigured || deref((*string)(st.Vendor.Reason)) != x.reason {
			t.Fatalf("status (%s): %+v", x.reason, st.Vendor)
		}
		if code := v3.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv); code != 201 {
			t.Fatalf("conversation: %d", code)
		}
		if code := v3.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Hallo"}, nil); code != 409 {
			t.Fatalf("send without assistant: %d", code)
		}
	}
}

// usageProvider answers every request with text and 1000 input and output tokens.
type usageProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *usageProvider) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"id":"m","type":"message","role":"assistant","model":"assist-standard","stop_reason":"end_turn",
		"content":[{"type":"text","text":"Ok."}],"usage":{"input_tokens":1000,"output_tokens":1000}}`)
}

// TestAssistantSharing: the operator shares the provider key with tenants,
// with monthly limits; usage is counted from the provider's answers and the
// assistant pauses at the limit. A tenant's own key wins (0.8.0).
func TestAssistantSharing(t *testing.T) {
	f := newTenantFixtureWith(t, func(o *Options) { o.AssistantPolicy = netguard.Policy{AllowPrivate: true} })
	prov := &usageProvider{}
	ps := httptest.NewServer(prov)
	t.Cleanup(ps.Close)
	key, model := "sk-operator-1234-3f9a", "assist-standard"
	if code := f.admin.do("PUT", "/assistant/settings", api.AssistantSettingsUpdate{ApiKey: &key, ProviderUrl: &ps.URL, Model: &model}, nil); code != 200 {
		t.Fatalf("operator provider: %d", code)
	}
	var sh api.AssistantSharing
	if code := f.admin.do("GET", "/assistant/sharing", nil, &sh); code != 200 || !sh.Provider.ApiKeySet || deref(sh.Provider.ApiKeyHint) != "…3f9a" ||
		len(sh.Tenants) < 3 {
		t.Fatalf("sharing: %d %+v", code, sh)
	}
	if code := f.adminA.do("GET", "/assistant/sharing", nil, nil); code != 403 {
		t.Fatalf("tenant admin reads sharing: %d", code)
	}
	// Prices 0,003 / 0,015 € per 1000 tokens: one request costs 0,018 €.
	upd := api.AssistantSharingUpdate{Prices: &api.AssistantPrices{InputPer1k: 0.003, OutputPer1k: 0.015},
		Tenants: &[]struct {
			Id    string  `json:"id"` //nolint:revive // generated name
			Limit float64 `json:"limit"`
			Share bool    `json:"share"`
		}{{Id: f.a.Id, Share: true, Limit: 0.03}, {Id: f.b.Id, Share: false}}}
	if code := f.admin.do("PUT", "/assistant/sharing", upd, &sh); code != 200 {
		t.Fatalf("update sharing: %d", code)
	}
	var tp api.AssistantTenantProvider
	if code := f.adminA.do("GET", "/assistant/provider", nil, &tp); code != 200 || !tp.Configured || tp.Own.ProviderUrl != "" || tp.Own.ApiKeySet {
		t.Fatalf("tenant A provider: %d %+v", code, tp)
	}
	raw, _ := json.Marshal(tp)
	if strings.Contains(string(raw), ps.URL) || strings.Contains(string(raw), "operator") {
		t.Fatalf("tenant view shows the operator's connection: %s", raw)
	}
	if code := f.adminB.do("GET", "/assistant/provider", nil, &tp); code != 200 || tp.Configured {
		t.Fatalf("tenant B (not shared): %d %+v", code, tp)
	}

	var conv api.Conversation
	if code := f.adminA.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv); code != 200 && code != 201 {
		t.Fatalf("conversation: %d", code)
	}
	for i := range 2 {
		if code := f.adminA.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Hallo"}, nil); code != 200 {
			t.Fatalf("message %d: %d", i, code)
		}
	}
	u, err := f.e.db.GetProviderUsage(context.Background(), f.a.Id, usageMonth(time.Now()), store.UsageSourceOperator)
	if err != nil || u.Requests != 2 || u.InputTokens != 2000 || u.OutputTokens != 2000 || u.CostMicros != 36000 || u.Notified != 100 {
		t.Fatalf("usage: %+v %v", u, err)
	}
	// At the limit the assistant pauses for the tenant, without naming who pays.
	var errBody struct {
		Code, Message string
	}
	if code := f.adminA.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Noch mal"}, &errBody); code != 409 ||
		errBody.Code != "assistant_paused" || strings.Contains(errBody.Message, "Betreiber") {
		t.Fatalf("paused: %d %+v", code, errBody)
	}
	var st api.AssistantStatus
	f.adminA.do("GET", "/assistant/status", nil, &st)
	if !deref(st.Paused) || st.ChatConfigured {
		t.Fatalf("status at the limit: %+v", st)
	}
	f.admin.do("GET", "/assistant/sharing", nil, &sh)
	for _, row := range sh.Tenants {
		if row.Id == f.a.Id && (!row.Paused || row.Used != 0.04 || row.Limit != 0.03) {
			t.Fatalf("operator's row of A: %+v", row)
		}
		if row.Operator && (row.Id != store.DefaultTenantID || !row.Share) {
			t.Fatalf("operator's tenant: %+v", row)
		}
	}
	events, _ := f.e.db.ListAudit(store.Unscoped(context.Background()), store.AuditFilter{Limit: 100, ActionPrefix: "assistant.share.limit"})
	if len(events) != 1 {
		t.Fatalf("limit events: %d", len(events))
	}

	// An own key has precedence and is counted apart.
	own, ownURL := "sk-tenant-own", ps.URL
	if code := f.adminA.do("PUT", "/assistant/provider", api.AssistantOwnProviderUpdate{ApiKey: &own, ProviderUrl: &ownURL, Model: &model}, &tp); code != 200 ||
		!tp.Configured || tp.Paused || !tp.Own.ApiKeySet {
		t.Fatalf("own key: %d %+v", code, tp)
	}
	if code := f.adminA.do("POST", "/assistant/conversations/"+conv.Id+"/messages", api.SendChatMessageJSONRequestBody{Text: "Mit eigenem"}, nil); code != 200 {
		t.Fatalf("own key message: %d", code)
	}
	if u, _ := f.e.db.GetProviderUsage(context.Background(), f.a.Id, usageMonth(time.Now()), store.UsageSourceTenant); u.Requests != 1 {
		t.Fatalf("tenant usage: %+v", u)
	}
	var test api.AssistantProviderTestResult
	if code := f.adminA.do("POST", "/assistant/provider/test", map[string]any{}, &test); code != 200 && code != 502 {
		t.Fatalf("test: %d", code)
	}

	// Defaults for new tenants.
	if code := f.admin.do("PUT", "/assistant/sharing", api.AssistantSharingUpdate{Defaults: &api.AssistantShareDefaults{Share: false, Limit: 25}}, nil); code != 200 {
		t.Fatalf("defaults: %d", code)
	}
	var nt api.Tenant
	if code := f.admin.do("POST", "/tenants", api.TenantInput{Name: "Praxis Lind"}, &nt); code != 201 {
		t.Fatalf("new tenant: %d", code)
	}
	if shared, limit := f.e.h.tenantShare(context.Background(), nt.Id); shared || limit != 25_000_000 {
		t.Fatalf("defaults of a new tenant: %v %d", shared, limit)
	}
}

// vendorFixture connects a support person with the vendor's assistant to a
// new grant in mode for tenant.
func (f *remoteFixture) vendorWithAssistant(t *testing.T, shop *fakeAssistShop, mode api.RemoteSupportGrantRequestMode,
	tenant string) (*vendor, api.RemoteSupportGrant, string) {
	t.Helper()
	g := f.grant(t, mode, tenant)
	assist := f.assistToken(t, *g.Code, g.ExpiresAt, nil)
	shop.mu.Lock()
	shop.token = assist
	shop.mu.Unlock()
	v, code, body := f.connectForm(t, url.Values{"token": {f.token(t, func(c *supportlink.Claims) { c.Code = *g.Code })},
		supportlink.FormAssist: {assist}})
	if v == nil {
		t.Fatalf("connect: %d %s", code, body)
	}
	var conv api.Conversation
	if code := v.do("POST", "/assistant/conversations", api.CreateConversationJSONRequestBody{}, &conv); code != 201 {
		t.Fatalf("vendor conversation: %d", code)
	}
	return v, g, conv.Id
}

// TestVendorVault: the Tresor in remote support (0.8.0, the owner's rule).
// With "Ändern erlauben" the support person and the vendor's assistant read
// the entries (values never), create entries, store values and link stack
// secrets; nobody deletes. With "Nur ansehen" they only read metadata. The
// changes are in the customer's audit log like every remote-support change.
func TestVendorVault(t *testing.T) {
	var stackID, smtpID string
	fp := &scriptProvider{script: func(text string) (string, map[string]any) {
		switch {
		case strings.Contains(text, "Tresor lesen"):
			return "vault_read", map[string]any{"entry": "smtp/kanzlei"}
		case strings.Contains(text, "Tresor anlegen"):
			return "vault_entry_create", map[string]any{"name": "app/support-token", "kind": "token", "value": "$generate",
				"reason": "Token für den Webhook"}
		case strings.Contains(text, "Tresor Wert"):
			return "vault_entry_set_value", map[string]any{"entryId": "smtp/kanzlei", "value": "$generate"}
		case strings.Contains(text, "Tresor Registry"):
			return "vault_entry_set_value", map[string]any{"entryId": "registry/ghcr", "value": "$generate"}
		case strings.Contains(text, "Tresor löschen"):
			return "vault_entry_delete", map[string]any{"entryId": smtpID}
		case strings.Contains(text, "Löschplan"):
			return "propose_plan", map[string]any{"title": "Aufräumen", "steps": []map[string]any{
				{"tool": "vault_entry_delete", "arguments": map[string]any{"entryId": smtpID}}}}
		case strings.Contains(text, "Secret verknüpfen"):
			return "propose_plan", map[string]any{"title": "Mailversand", "steps": []map[string]any{
				{"tool": "stack_secret_set", "arguments": map[string]any{"stackId": stackID, "name": "SMTP_PASSWORD", "vaultEntryId": smtpID}}}}
		}
		return "", nil
	}}
	shop := &fakeAssistShop{provider: fp}
	shopSrv := httptest.NewServer(shop)
	t.Cleanup(shopSrv.Close)
	f := newRemoteFixture(t, func(o *Options) {
		o.VendorSupport = VendorSupportOptions{URL: shopSrv.URL, NoLoop: true}
	})
	secret, registry := api.VaultKindSecret, api.VaultKindRegistry
	var smtp, reg api.VaultEntry
	if code := f.adminA.do("POST", "/vault", api.VaultEntryInput{Name: ptr("smtp/kanzlei"), Kind: &secret, Value: ptr("smtp-geheim-1"),
		AiAccess: ptr(api.VaultAIAccess(store.VaultAIRead)), AiForBuiltin: ptr(true)}, &smtp); code != 201 {
		t.Fatalf("vault entry: %d", code)
	}
	smtpID = smtp.Id
	if code := f.adminA.do("POST", "/vault", api.VaultEntryInput{Name: ptr("registry/ghcr"), Kind: &registry, Value: ptr("ghcr-geheim-1"),
		Username: ptr("bot"), Host: ptr("ghcr.io"), AiAccess: ptr(api.VaultAIAccess(store.VaultAIRead)), AiForBuiltin: ptr(true)}, &reg); code != 201 {
		t.Fatalf("registry entry: %d", code)
	}
	var st api.StackDetail
	if code := f.adminA.do("POST", "/environments/"+f.hostA+"/stacks", api.CreateStackRequest{Name: uniqueName("c10vv"),
		Compose: "services:\n  app:\n    image: busybox:1.37\n"}, &st); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	stackID = *st.Id

	v, _, conv := f.vendorWithAssistant(t, shop, api.RemoteSupportGrantRequestModeWrite, f.a.Id)
	finished := func(a api.ApprovalRequest) bool {
		return a.Status == api.ApprovalStatusExecuted || a.Status == api.ApprovalStatusFailed
	}
	run := func(text string) api.ApprovalRequest {
		t.Helper()
		id := approvalIn(vendorSay(t, v, conv, text))
		if id == "" {
			t.Fatalf("%s: no plan: %s", text, fp.lastResult())
		}
		var a api.ApprovalRequest
		if code := v.do("POST", "/approvals/"+id+"/approve", api.ApprovalDecisionRequest{}, &a); code != 200 {
			t.Fatalf("%s: approve: %d", text, code)
		}
		waitUntil(t, text, func() bool {
			v.do("GET", "/approvals/"+id, nil, &a)
			return finished(a)
		})
		return a
	}
	value := func(id string) string {
		t.Helper()
		e, err := f.e.db.GetVaultEntry(store.WithTenant(context.Background(), f.a.Id), id)
		if err != nil {
			t.Fatal(err)
		}
		b, err := f.e.h.openVault(e)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// ---- the support person's interface ----
	var list api.VaultOverview
	raw := &json.RawMessage{}
	if code := v.do("GET", "/vault", nil, raw); code != 200 || strings.Contains(string(*raw), "smtp-geheim-1") {
		t.Fatalf("vendor lists the Tresor: %d", code)
	}
	_ = json.Unmarshal(*raw, &list)
	if len(list.Entries) != 2 {
		t.Fatalf("vendor Tresor: %+v", list.Entries)
	}
	if code := v.do("GET", "/vault/"+smtpID+"/references", nil, nil); code != 200 {
		t.Fatalf("vendor references: %d", code)
	}
	var created api.VaultEntry
	if code := v.do("POST", "/vault", api.VaultEntryInput{Name: ptr("support/mail"), Kind: &secret, Value: ptr("vom-support-1")},
		&created); code != 201 {
		t.Fatalf("vendor creates an entry: %d", code)
	}
	if code := v.do("PATCH", "/vault/"+created.Id, api.VaultEntryInput{Value: ptr("vom-support-2"), Description: ptr("Mailversand")},
		nil); code != 200 || value(created.Id) != "vom-support-2" {
		t.Fatalf("vendor sets a value: %d", code)
	}
	for name, in := range map[string]api.VaultEntryInput{
		"ai access": {AiAccess: ptr(api.VaultAIAccess(store.VaultAIWrite))},
		"targets":   {Targets: &[]string{"example.org"}},
	} {
		if code := v.do("PATCH", "/vault/"+smtpID, in, nil); code != 403 {
			t.Fatalf("vendor changes %s: %d", name, code)
		}
	}
	if code := v.do("PATCH", "/vault/"+reg.Id, api.VaultEntryInput{Value: ptr("x")}, nil); code != 403 {
		t.Fatalf("vendor changes a registry entry: %d", code)
	}
	if code := v.do("POST", "/vault", api.VaultEntryInput{Name: ptr("registry/x"), Kind: &registry, Value: ptr("x"), Username: ptr("u"),
		Host: ptr("registry.example.org")}, nil); code != 403 {
		t.Fatalf("vendor creates a registry entry: %d", code)
	}
	if code := v.do("POST", "/vault", api.VaultEntryInput{Name: ptr("ai/x"), Kind: &secret, Value: ptr("x"),
		AiAccess: ptr(api.VaultAIAccess(store.VaultAIWrite))}, nil); code != 403 {
		t.Fatalf("vendor creates an AI-write entry: %d", code)
	}
	for _, id := range []string{created.Id, smtpID} {
		var er api.Error
		if code := v.do("DELETE", "/vault/"+id, nil, &er); code != 403 || er.Code != "remote_vault_delete" {
			t.Fatalf("vendor deletes a Tresor entry: %d %+v", code, er)
		}
	}
	if code := v.do("PUT", "/stacks/"+stackID+"/secrets/MAIL_PASSWORD", api.SetSecretRequest{VaultEntryId: &created.Id}, nil); code != 200 {
		t.Fatalf("vendor links a stack secret: %d", code)
	}
	if code := v.do("PUT", "/stacks/"+stackID+"/secrets/REG_PASSWORD", api.SetSecretRequest{VaultEntryId: &reg.Id}, nil); code != 403 {
		t.Fatalf("vendor links a registry entry: %d", code)
	}

	// ---- the vendor's assistant ----
	vendorSay(t, v, conv, "Tresor lesen")
	if r := fp.lastResult(); !strings.Contains(r, vaultMasked) || strings.Contains(r, "smtp-geheim") || strings.Contains(r, `"is_error":true`) {
		t.Fatalf("vault_read of the vendor's assistant: %s", r)
	}
	if a := run("Tresor anlegen"); a.Status != api.ApprovalStatusExecuted {
		t.Fatalf("vendor assistant creates: %s %v", a.Status, a.Error)
	}
	before := value(smtpID)
	if a := run("Tresor Wert"); a.Status != api.ApprovalStatusExecuted || value(smtpID) == before || len(value(smtpID)) != generatedSecretLen {
		t.Fatalf("vendor assistant sets a value: %s %v", a.Status, a.Error)
	}
	if a := run("Secret verknüpfen"); a.Status != api.ApprovalStatusExecuted {
		t.Fatalf("vendor assistant links a stack secret: %s %v", a.Status, a.Error)
	}
	var secrets []api.StackSecret
	f.adminA.do("GET", "/stacks/"+stackID+"/secrets", nil, &secrets)
	linked := 0
	for _, s := range secrets {
		if s.VaultEntryId != nil && (*s.VaultEntryId == smtpID || *s.VaultEntryId == created.Id) {
			linked++
		}
	}
	if linked != 2 {
		t.Fatalf("stack secrets: %+v", secrets)
	}
	if id := approvalIn(vendorSay(t, v, conv, "Tresor Registry")); id != "" || !strings.Contains(fp.lastResult(), "remote_vault_kind") {
		t.Fatalf("vendor assistant writes a registry entry: %s %s", id, fp.lastResult())
	}
	vendorSay(t, v, conv, "Tresor löschen")
	if r := fp.lastResult(); !strings.Contains(r, "remote_vault_delete") || !strings.Contains(r, `"is_error":true`) {
		t.Fatalf("vault delete via the vendor's tool: %s", r)
	}
	if id := approvalIn(vendorSay(t, v, conv, "Löschplan")); id != "" || !strings.Contains(fp.lastResult(), "remote_vault_delete") {
		t.Fatalf("vault delete via a vendor plan: %s %s", id, fp.lastResult())
	}
	// The handler refuses the vendor's assistant too, whatever reaches it.
	vs := f.openVendorView(t)
	vg, vu, err := f.e.h.vendorViewGrants(context.Background(), vs)
	if err != nil {
		t.Fatal(err)
	}
	actx := withAssistant(store.WithTenant(context.WithValue(context.Background(), ctxPrincipal, &principal{User: vu, Grants: vg,
		View: &viewCtx{S: vs, Operator: vendorOperator(vs)}}), f.a.Id), assistantCtx{Assistant: true, Connection: connChat,
		Acting: actingRemoteSupport})
	if _, err := f.e.h.DeleteVaultEntry(actx, api.DeleteVaultEntryRequestObject{EntryId: smtpID}); !errors.Is(err, errRemoteVaultDelete) {
		t.Fatalf("handler delete as the vendor's assistant: %v", err)
	}
	if code := f.adminA.do("GET", "/vault/"+smtpID, nil, nil); code != 200 {
		t.Fatalf("entry gone: %d", code)
	}

	// The customer's audit log: the changes as remote-support changes, the
	// refused deletes too; no value anywhere.
	audit, err := f.e.db.ListAudit(store.Unscoped(context.Background()), store.AuditFilter{Limit: 500, TenantID: f.a.Id})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, e := range audit {
		if strings.Contains(e.Details, "geheim") || strings.Contains(e.Details, "vom-support") {
			t.Fatalf("value in the audit log: %+v", e)
		}
		if strings.HasPrefix(e.Action, "vault.") && e.ActorName == "Hersteller-Support (Marc Backes)" {
			seen[e.Action+"/"+e.Outcome]++
		}
	}
	if seen["vault.entry.create/"+outcomeSuccess] != 2 || seen["vault.entry.update/"+outcomeSuccess] < 2 ||
		seen["vault.entry.delete/"+outcomeDenied] < 3 {
		t.Fatalf("vault audit of the remote support: %v", seen)
	}

	// ---- "Nur ansehen": metadata only ----
	var bEntry api.VaultEntry
	if code := f.adminB.do("POST", "/vault", api.VaultEntryInput{Name: ptr("db/lutz"), Kind: &secret, Value: ptr("lutz-geheim-1"),
		AiAccess: ptr(api.VaultAIAccess(store.VaultAIRead)), AiForBuiltin: ptr(true)}, &bEntry); code != 201 {
		t.Fatalf("vault entry B: %d", code)
	}
	v2, _, conv2 := f.vendorWithAssistant(t, shop, api.RemoteSupportGrantRequestModeRead, f.b.Id)
	raw = &json.RawMessage{}
	if code := v2.do("GET", "/vault", nil, raw); code != 200 || !strings.Contains(string(*raw), "db/lutz") ||
		strings.Contains(string(*raw), "lutz-geheim") {
		t.Fatalf("read-only vendor lists the Tresor: %d %s", code, *raw)
	}
	if code := v2.do("GET", "/vault/"+bEntry.Id+"/usage", nil, nil); code != 200 {
		t.Fatalf("read-only vendor usage: %d", code)
	}
	if code := v2.do("POST", "/vault", api.VaultEntryInput{Name: ptr("x/y"), Kind: &secret, Value: ptr("x")}, nil); code != 403 {
		t.Fatalf("read-only vendor creates: %d", code)
	}
	if code := v2.do("PATCH", "/vault/"+bEntry.Id, api.VaultEntryInput{Value: ptr("x")}, nil); code != 403 {
		t.Fatalf("read-only vendor sets a value: %d", code)
	}
	if code := v2.do("DELETE", "/vault/"+bEntry.Id, nil, nil); code != 403 {
		t.Fatalf("read-only vendor deletes: %d", code)
	}
	vendorSay(t, v2, conv2, "Tresor lesen")
	if r := fp.lastResult(); !strings.Contains(r, "not_found") && !strings.Contains(r, "nicht gefunden") {
		// smtp/kanzlei is tenant A's: tenant B's support never sees it.
		t.Fatalf("read-only vault_read across tenants: %s", r)
	}
	added := vendorSay(t, v2, conv2, "Tresor anlegen")
	if approvalIn(added) != "" {
		t.Fatalf("read-only vendor assistant planned a Tresor write")
	}
	var bl api.VaultOverview
	f.adminB.do("GET", "/vault", nil, &bl)
	if len(bl.Entries) != 1 {
		t.Fatalf("read-only vendor changed the Tresor: %+v", bl.Entries)
	}
}

// openVendorView returns the open vendor view of tenant A (one per test).
func (f *remoteFixture) openVendorView(t *testing.T) store.ViewSession {
	t.Helper()
	list, err := f.e.db.OpenViewSessions(store.Unscoped(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range list {
		if v.Kind == store.ViewAsVendor && v.WorkTenant() == f.a.Id {
			return v
		}
	}
	t.Fatal("no open vendor view")
	return store.ViewSession{}
}
