package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/dnsprovider/ovhfake"
	"github.com/callmetechie/con10er/internal/store"
)

// publishEnv is a chat of an administrator with a zone at a provider.
type publishEnv struct {
	*env
	admin *cl
	fp    *scriptProvider
	conv  string
	ovh   *ovhfake.API
	zone  string
	args  map[string]any
}

func newPublishEnv(t *testing.T) *publishEnv {
	t.Helper()
	if testCompose(t) == nil {
		t.Skip("docker compose is missing")
	}
	p := &publishEnv{ovh: ovhfake.New("example.net")}
	t.Cleanup(p.ovh.Close)
	p.env = newAppsEnv(t, echoCatalog(t, "1", "1.0.0", false), func(o *Options) {
		o.AssistantPolicy.AllowPrivate = true
		ovhOptions(o, p.ovh, "example.net")
	})
	p.admin = p.env.admin()
	if err := p.db.SetSetting(context.Background(), settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}
	p.fp = &scriptProvider{script: func(string) (string, map[string]any) { return toolAppPublish, p.args }}
	p.conv = dockChat(t, p.admin, p.admin, p.fp)
	return p
}

func (p *publishEnv) addZone() {
	p.t.Helper()
	var z api.DnsZone
	if code := p.admin.do("POST", "/dns/zones", api.DnsZoneInput{Name: "example.net", Mode: api.DnsZoneModeProvider, Provider: ptr(api.DnsProviderOvh),
		Token: ptr(p.ovh.AccountToken())}, &z); code != 201 {
		p.t.Fatalf("zone: %d", code)
	}
	p.zone = z.Id
}

func (p *publishEnv) allow(on bool) {
	p.t.Helper()
	ctx := context.Background()
	z, err := p.db.GetDNSZone(ctx, p.zone)
	if err != nil {
		p.t.Fatal(err)
	}
	z.AssistantNames = on
	if err := p.db.UpdateDNSZone(ctx, z); err != nil {
		p.t.Fatal(err)
	}
}

func (p *publishEnv) level(l api.AutonomyLevel) {
	p.t.Helper()
	if code := p.admin.do("PUT", "/assistant/autonomy", api.AssistantAutonomyUpdate{Level: &l}, nil); code != 200 {
		p.t.Fatalf("level: %d", code)
	}
}

// ask lets the person say text and the model call app_publish.
func (p *publishEnv) ask(text string, args map[string]any) (*api.ApprovalRequest, string) {
	p.t.Helper()
	p.args = args
	id := approvalIn(say(p.t, p.admin, p.conv, text, nil))
	if id == "" {
		return nil, p.fp.lastResult()
	}
	var r api.ApprovalRequest
	if code := p.admin.do("GET", "/approvals/"+id, nil, &r); code != 200 {
		p.t.Fatalf("approval: %d", code)
	}
	return &r, p.fp.lastResult()
}

func stepTools(r *api.ApprovalRequest) []string {
	var out []string
	for _, s := range r.Steps {
		out = append(out, s.Tool)
	}
	return out
}

// waits wants the plan to wait for approval, with nothing changed at the
// provider, and withdraws it.
func (p *publishEnv) waits(why, text string, args map[string]any) *api.ApprovalRequest {
	p.t.Helper()
	before := len(p.ovh.Stored("example.net", "echo", "A"))
	r, res := p.ask(text, args)
	if r == nil || r.Status != api.ApprovalStatusPending || deref(r.Autonomous) {
		p.t.Fatalf("%s: %+v %s", why, r, res)
	}
	if n := len(p.ovh.Stored("example.net", "echo", "A")); n != before {
		p.t.Fatalf("%s: records changed", why)
	}
	return r
}

func (p *publishEnv) ended(id string) api.ApprovalRequest {
	p.t.Helper()
	for range 600 {
		var r api.ApprovalRequest
		p.admin.do("GET", "/approvals/"+id, nil, &r)
		if r.Status == api.ApprovalStatusExecuted || r.Status == api.ApprovalStatusFailed {
			return r
		}
		time.Sleep(100 * time.Millisecond)
	}
	p.t.Fatal("the plan does not end")
	return api.ApprovalRequest{}
}

// "App X under address Y": everything in one go, without a question only
// when a person allowed it for the zone and named the address themself.
func TestAppPublish(t *testing.T) {
	p := newPublishEnv(t)
	args := func(kv ...any) map[string]any {
		m := map[string]any{"appId": "echo", "domain": "echo.example.net"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	const wish = "Ich möchte Echo unter https://echo.example.net/ erreichen."

	// Without access to the provider a person sets the records.
	p.level("ask")
	r := p.waits("no access", wish, args())
	if got := stepTools(r); !slices.Equal(got, []string{toolHumanStep, toolAppInstall, toolAppPublishVerify}) {
		t.Fatalf("steps: %v", got)
	}
	if raw := asJSON(r); !strings.Contains(raw, "203.0.113.10") || !strings.Contains(raw, "2001:db8::10") {
		t.Fatalf("records are not named: %s", raw)
	}

	p.level("auto")
	p.addZone()
	three := []string{toolAppPublishDNS, toolAppInstall, toolAppPublishVerify}
	if got := stepTools(p.waits("zone not allowed", wish, args())); !slices.Equal(got, three) {
		t.Fatalf("steps: %v", got)
	}
	p.allow(true)
	for _, c := range []struct {
		why, text string
		args      map[string]any
	}{
		{"address the person did not type", "Und jetzt?", args("domain", "andere.example.net")},
		{"part of what the person typed", "Nimm xecho2.example.net", args("domain", "echo2.example.net")},
		{"folder of the host nobody named", wish, args("values", map[string]any{"DATA": "/srv/geheim"})},
	} {
		p.waits(c.why, c.text, c.args)
	}
	// A record of somebody else stays unless the person wants it replaced.
	p.ovh.Seed("example.net", "alt", "A", "198.51.100.7")
	if r, res := p.ask("Nimm alt.example.net", args("domain", "alt.example.net")); r != nil || !strings.Contains(res, "198.51.100.7") {
		t.Fatalf("foreign record: %+v %s", r, res)
	}
	r = p.waits("replacing", "Nimm alt.example.net", args("domain", "alt.example.net", "replaceDns", true))
	if !strings.Contains(r.Steps[0].Summary, "ersetzt alt.example.net A 198.51.100.7") {
		t.Fatalf("summary: %s", r.Steps[0].Summary)
	}
	// Mistakes come back at once, as an answer and not as a plan.
	if r, res := p.ask(wish, args("appId", "gibtsnicht")); r != nil {
		t.Fatalf("unknown app: %+v %s", r, res)
	}
	if n := len(p.ovh.Stored("example.net", "echo", "A")); n != 0 {
		t.Fatal("a record without approval")
	}

	// All conditions met: it runs on its own.
	r, res := p.ask("Ich möchte Echo unter echo.example.net erreichen.", args())
	if r == nil || !deref(r.Autonomous) || !slices.Equal(stepTools(r), three) {
		t.Fatalf("did not run: %+v %s", r, res)
	}
	end := p.ended(r.Id)
	if a, b := p.ovh.Published("example.net", "echo", "A"), p.ovh.Published("example.net", "echo", "AAAA"); !slices.Equal(a, []string{"203.0.113.10"}) ||
		!slices.Equal(b, []string{"2001:db8::10"}) {
		t.Fatalf("records: %v %v", a, b)
	}
	if end.Steps[0].Status != api.PlanStepStatusSucceeded || end.Steps[1].Status != api.PlanStepStatusSucceeded {
		t.Fatalf("steps: %s", asJSON(end.Steps))
	}
	// There is no CA in this test: the last step must say so and not
	// claim that the app answers.
	if end.Steps[2].Status != api.PlanStepStatusFailed || end.Status != api.ApprovalStatusFailed {
		t.Fatalf("verify: %s", asJSON(end.Steps[2]))
	}
	stacks, err := p.db.ListStacks(context.Background(), p.envID)
	if err != nil || len(stacks) != 1 || stacks[0].Name != "echo" {
		t.Fatalf("stacks: %+v %v", stacks, err)
	}
	t.Cleanup(func() { p.admin.do("DELETE", "/stacks/"+stacks[0].ID+"?down=true&volumes=true", nil, nil) })
	rows, _ := p.db.ListProxyRoutes(context.Background(), p.envID)
	if len(rows) != 1 || rows[0].Hostname != "echo.example.net" || !rows[0].RouteLogin {
		t.Fatalf("routes: %+v", rows)
	}

	// The generated password is neither in the plan nor in the chat.
	var sec struct {
		Value string `json:"value"`
	}
	if code := p.admin.do("POST", "/stacks/"+stacks[0].ID+"/secrets/TOKEN/reveal", nil, &sec); code != 200 || sec.Value == "" {
		t.Fatalf("secret: %d", code)
	}
	raw, _ := p.db.GetApproval(context.Background(), r.Id)
	msgs, _ := p.db.ListChatMessages(context.Background(), p.conv)
	if strings.Contains(raw.Plan+asJSON(raw)+asJSON(msgs), sec.Value) {
		t.Fatal("the generated password is in the plan or the chat")
	}

	// The same app again, under an address of the model.
	p.waits("second address, nobody typed it", "noch eine", args("domain", "echo3.example.net"))
	if r, res := p.ask(wish, args()); r != nil {
		t.Fatalf("address in use: %+v %s", r, res)
	}
}

func TestTypedWords(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.admin()
	fp := &scriptProvider{script: func(string) (string, map[string]any) { return "", nil }}
	conv := dockChat(t, admin, admin, fp)
	add := func(role string, blocks any, context string) {
		t.Helper()
		raw, _ := json.Marshal(blocks)
		if _, err := e.db.AppendChatMessage(ctx, store.ChatMessage{ConversationID: conv, Role: role, Content: string(raw), Context: context,
			CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	text := func(s string) []map[string]any { return []map[string]any{{"type": "text", "text": s}} }
	add("user", text("„Cloud.Example.de“, bitte. Oder (https://b.example.de/x)?"), "")
	add("assistant", text("vom-modell.example.de"), "")
	add("user", []map[string]any{{"type": "tool_result", "tool_use_id": "x", "content": "log.example.de"}}, "")
	add("user", text("plan.example.de"), `[{"kind":"`+contextPlanResult+`","label":"x"}]`)
	w := e.h.typedWords(ctx, conv)
	if !w["cloud.example.de"] || !w["b.example.de"] || w["vom-modell.example.de"] || w["log.example.de"] || w["plan.example.de"] || w["example.de"] {
		t.Fatalf("words: %v", w)
	}
}

// The last step names the address and what is left to do for the person,
// never a password.
func TestPublishVerify(t *testing.T) {
	host := &autonomyHost{project: "echo"}
	e := newAppsEnv(t, echoCatalog(t, "1", "1.0.0", false), nil)
	admin, ctx, now := e.admin(), context.Background(), time.Now()
	sock, conn := host.socket(t), api.CreateEnvironmentRequestConnectionSocket
	var env api.Environment
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "fake", Connection: &conn, Socket: &sock}, &env); code != 201 {
		t.Fatalf("environment: %d", code)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.db.CreateStack(ctx, store.Stack{ID: "s1", EnvironmentID: env.Id, Name: "echo", CreatedAt: now, DraftUpdatedAt: now}))
	must(e.db.PutAppInstall(ctx, store.AppInstall{StackID: "s1", SourceID: officialSource, AppID: "echo", TemplateVersion: 1, Params: `{"WEB_PORT":"8081"}`,
		Setup: store.AppSetupPending, InstalledAt: now, UpdatedAt: now}))
	must(e.db.CreateProxyRoute(ctx, store.ProxyRoute{ID: "r1", EnvironmentID: env.Id, Kind: "http", Hostname: "echo.example.net", TLSMode: "none",
		TargetKind: "service", TargetProject: "echo", TargetService: "app", TargetPort: 8080, RouteLogin: true, Enabled: true, CreatedAt: now, UpdatedAt: now}))
	run := func() (map[string]any, error) {
		u, err := e.db.GetUserByUsername(ctx, "admin")
		must(err)
		g, err := e.auth.Grants(ctx, u, nil)
		must(err)
		pctx := store.WithTenant(context.WithValue(ctx, ctxPrincipal, &principal{User: u, Grants: g}), store.DefaultTenantID)
		out, err := e.h.runPublishVerify(pctx, &publishVerifyArgs{StackID: "s1", Domain: "echo.example.net"})
		m, _ := out.(map[string]any)
		return m, err
	}
	if _, err := run(); err == nil || !strings.Contains(errMessage(err), "nicht gestartet") {
		t.Fatalf("no deploy: %v", err)
	}
	op := store.StackOperation{ID: "o1", StackID: "s1", Kind: "deploy", Status: "succeeded", StartedAt: now, FinishedAt: &now}
	must(e.db.CreateStackOperation(ctx, op))
	m, err := run()
	must(err)
	raw := asJSON(m)
	if m["state"] != "ready" || m["url"] != "http://echo.example.net" || m["setupPending"] != true || !slices.Equal(m["passwords"].([]string), []string{"TOKEN"}) ||
		len(m["forTheUser"].([]string)) != 2 || !strings.Contains(raw, "8081") {
		t.Fatalf("result: %s", raw)
	}
}

// Only a plan the assistant left running reports its end to the chat.
func TestLeftRunning(t *testing.T) {
	msg := func(role, content string) []store.ChatMessage {
		return []store.ChatMessage{{Role: role, Content: content}}
	}
	still := `[{"type":"tool_result","content":"{\"approvalId\":\"p1\",\"message\":\"Ohne Nachfrage gestartet und ` + stillRunning + `\"}"}]`
	if !leftRunning(msg("user", still), "p1") || leftRunning(msg("user", still), "p2") || leftRunning(msg("assistant", still), "p1") ||
		leftRunning(msg("user", strings.ReplaceAll(still, stillRunning, "fertig")), "p1") {
		t.Fatal("wrong plan reported")
	}
}

// An installation on its own, not through app_publish: the check CON10ER adds
// refers to the last step of the plan.
func TestInstallAlone(t *testing.T) {
	p := newPublishEnv(t)
	p.fp.script = func(string) (string, map[string]any) { return toolAppInstall, p.args }
	e, err := p.db.GetLocalEnvironment(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r, res := p.ask("Installiere bitte Echo", map[string]any{"appId": "echo", "environmentId": e.ID, "stackName": "echo"})
	if r == nil {
		t.Fatalf("no plan: %s", res)
	}
	if got := stepTools(r); !slices.Equal(got, []string{toolAppInstall, toolAppPublishVerify}) {
		t.Fatalf("steps: %v", got)
	}
}

// The plan names the entrance that is in use.
func TestRoutesPlanText(t *testing.T) {
	e := newEnv(t)
	ctx, dc := t.Context(), &domainContext{}
	if got := e.h.routesPlanText(ctx, dc, "a.example.de", nil); !strings.Contains(got, "nur intern erreichbar") {
		t.Errorf("without an entrance: %q", got)
	}
	if err := e.db.SetSetting(ctx, settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}
	if got := e.h.routesPlanText(ctx, dc, "a.example.de", nil); !strings.Contains(got, "CON10ER Edge") || strings.Contains(got, "nur intern") {
		t.Errorf("with CON10ER Edge: %q", got)
	}
}
