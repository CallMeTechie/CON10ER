package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// personalLog has a few people in the log: marlene (deleted), otto (auditor).
type personalLog struct {
	*env
	adm, auditor *cl
	marlene      string // ID
}

func newPersonalLog(t *testing.T) *personalLog {
	t.Helper()
	e := newEnv(t)
	admin := e.admin()
	p := &personalLog{env: e, adm: admin, auditor: e.userWithRole(admin, "ottokar", auth.RoleAuditor)}
	e.userWithRole(admin, "marlene", auth.RoleViewer)
	p.marlene = userID(t, admin, "marlene")
	if code := e.client().do("POST", "/auth/login", api.LoginRequest{Username: ptr("marlene"), Password: "wrong password 1"}, nil); code != 401 {
		t.Fatalf("failed sign-in: %d", code)
	}
	return p
}

func bodyOf(t *testing.T, c *cl, method, path string, body any) (int, string) {
	t.Helper()
	var raw json.RawMessage
	if strings.HasPrefix(path, "/audit/export") {
		code, _, b := c.raw(method, path, "", nil, nil)
		return code, string(b)
	}
	code := c.do(method, path, body, &raw)
	return code, string(raw)
}

func (p *personalLog) reveals(t *testing.T) []store.AuditEvent {
	t.Helper()
	list, err := p.db.ListAudit(context.Background(), store.AuditFilter{ActionPrefix: "audit.reveal", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// Nothing leaves the server in full until someone with the right reveals it.
func TestAuditMaskedAndRevealed(t *testing.T) {
	p := newPersonalLog(t)
	for name, c := range map[string]*cl{"administrator": p.adm, "auditor": p.auditor} {
		for _, path := range []string{"/audit?limit=200", "/audit/export"} {
			code, b := bodyOf(t, c, "GET", path, nil)
			if code != 200 || !strings.Contains(b, "ma***") {
				t.Fatalf("%s %s: %d %s", name, path, code, b)
			}
			for _, s := range []string{"marlene", "ottokar", `"admin"`, "127.0.0.1", "Go-http-client/"} {
				if strings.Contains(b, s) {
					t.Errorf("%s sees %q in %s", name, s, path)
				}
			}
		}
	}
	var page api.AuditPage
	p.adm.do("GET", "/audit?action=user.create&limit=50", nil, &page)
	if len(page.Items) != 2 || page.Items[0].Personal != (api.AuditDataStates{Actor: "masked", Resource: "masked"}) {
		t.Fatalf("user.create: %+v", page.Items)
	}
	if n := len(p.reveals(t)); n != 0 {
		t.Fatalf("%d reveals recorded for reading alone", n)
	}
	seqs := []int64{page.Items[0].Seq, page.Items[1].Seq}

	// Only with the permission.
	if st, code := errCode(t, p.auditor, "POST", "/audit/reveal", api.AuditRevealRequest{Seqs: &seqs}); st != 403 || code != "forbidden" {
		t.Errorf("auditor reveals: %d %s", st, code)
	}
	if code, b := bodyOf(t, p.auditor, "GET", "/audit/export?reveal=true", nil); code != 403 {
		t.Errorf("auditor exports in full: %d %s", code, b)
	}
	for _, r := range [][2]string{{"GET", "/audit/personal"}, {"POST", "/audit/personal/erase"}, {"PUT", "/audit/personal/retention"}} {
		if code, _ := bodyOf(t, p.auditor, r[0], r[1], map[string]any{"userId": p.marlene, "days": 1}); code != 403 {
			t.Errorf("auditor %v: %d", r, code)
		}
	}
	if n := len(p.reveals(t)); n != 0 {
		t.Errorf("%d refused reveals look like reveals", n)
	}

	var res api.AuditRevealResult
	if code := p.adm.do("POST", "/audit/reveal", api.AuditRevealRequest{Seqs: &seqs}, &res); code != 200 || len(res.Items) != 2 ||
		res.Items[0].ActorName != "admin" || deref(res.Items[0].ResourceName) != "marlene" || deref(res.Items[0].SourceIp) != "127.0.0.1" ||
		res.Items[0].Personal.Resource != "shown" {
		t.Fatalf("reveal: %d %+v", code, res)
	}
	ev := p.reveals(t)
	if len(ev) != 1 || ev[0].ActorName != "admin" || strings.Contains(ev[0].Details, "marlene") {
		t.Fatalf("recorded: %+v", ev)
	}
	var d struct {
		Count  int     `json:"count"`
		Events []int64 `json:"events"`
	}
	if json.Unmarshal([]byte(ev[0].Details), &d) != nil || d.Count != 2 || !slices.Contains(d.Events, seqs[0]) || !slices.Contains(d.Events, seqs[1]) {
		t.Errorf("recorded details: %s", ev[0].Details)
	}
	if code, b := bodyOf(t, p.adm, "GET", "/audit/export?reveal=true", nil); code != 200 || !strings.Contains(b, "marlene") {
		t.Errorf("export in full: %d", code)
	}
	if ev = p.reveals(t); len(ev) != 2 || !strings.Contains(ev[0].Details, `"export":true`) {
		t.Errorf("export recorded: %+v", ev)
	}
	for _, bad := range []any{api.AuditRevealRequest{}, api.AuditRevealRequest{Seqs: ptr(make([]int64, 501))}} {
		if code := p.adm.do("POST", "/audit/reveal", bad, nil); code != 400 {
			t.Errorf("bad request: %d", code)
		}
	}
}

// Without the record nothing is shown.
func TestAuditRevealNeedsItsEntry(t *testing.T) {
	p := newPersonalLog(t)
	if _, err := p.db.ExecContext(context.Background(), `CREATE TRIGGER no_reveal BEFORE INSERT ON audit_events WHEN NEW.action = 'audit.reveal'
		BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Skip("needs SQLite:", err)
	}
	if code, b := bodyOf(t, p.adm, "POST", "/audit/reveal", api.AuditRevealRequest{Seqs: &[]int64{1, 2, 3}}); code != 500 || strings.Contains(b, "marlene") {
		t.Errorf("reveal: %d %s", code, b)
	}
	if code, b := bodyOf(t, p.adm, "GET", "/audit/export?reveal=true", nil); code != 500 || strings.Contains(b, "marlene") {
		t.Errorf("export: %d %s", code, b)
	}
}

// The filter must not confirm guesses.
func TestAuditActorFilterNoOracle(t *testing.T) {
	p := newPersonalLog(t)
	count := func(c *cl, q string) int { return len(auditActions(t, c, q)) }
	for _, q := range []string{"&actor=admin", "&actor=marlene", "&actor=ma***"} {
		if n := count(p.auditor, q); n != 0 {
			t.Errorf("auditor %s: %d entries", q, n)
		}
	}
	if count(p.auditor, "&actor=ottokar") == 0 || count(p.adm, "&actor=admin") == 0 || count(p.auditor, "&actorId="+userID(t, p.adm, "admin")) == 0 {
		t.Error("own name, permission or account ID find nothing")
	}
}

func TestAuditEraseUser(t *testing.T) {
	p := newPersonalLog(t)
	erase := func(c *cl) (int, string) {
		return errCode(t, c, "POST", "/audit/personal/erase", api.AuditEraseRequest{UserId: p.marlene})
	}
	if st, code := erase(p.adm); st != 409 || code != "user_exists" {
		t.Fatalf("existing user: %d %s", st, code)
	}
	if code := p.adm.do("DELETE", "/users/"+p.marlene, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	var o api.AuditPersonalOverview
	if code := p.adm.do("GET", "/audit/personal", nil, &o); code != 200 || len(o.People) != 1 || o.People[0].Id != p.marlene || o.People[0].Name != "ma***" ||
		o.RetentionDays != 0 || !o.CanSetRetention || o.Converting {
		t.Fatalf("overview: %d %+v", code, o)
	}
	var res api.AuditRevealResult
	if code := p.adm.do("POST", "/audit/reveal", api.AuditRevealRequest{People: &[]string{p.marlene}}, &res); code != 200 || len(res.People) != 1 ||
		res.People[0].Name != "marlene" || len(p.reveals(t)) != 1 {
		t.Fatalf("revealing people: %d %+v", code, res)
	}
	if code, _ := erase(p.adm); code != 200 {
		t.Fatalf("erase: %d", code)
	}
	if code, _ := erase(p.adm); code != 404 {
		t.Errorf("again: %d", code)
	}
	list, _ := p.db.ListAudit(context.Background(), store.AuditFilter{Limit: 500})
	for _, e := range list {
		if strings.Contains(e.ActorName+e.ResourceName+e.Details, "marlene") {
			t.Errorf("still there: %+v", e)
		}
	}
	ev := hasAction(auditActions(t, p.adm, ""), "user.delete")
	if ev == nil || ev.Personal.Resource != "deleted" || ev.ResourceName != nil || deref(ev.ResourceId) != p.marlene || ev.ActorName != "ad***" {
		t.Errorf("entry about the deletion: %+v", ev)
	}
	if hasAction(auditActions(t, p.adm, ""), "audit.personal.erase") == nil {
		t.Error("the deletion is not recorded")
	}
	var v api.AuditVerification
	if code := p.adm.do("GET", "/audit/verify", nil, &v); code != 200 || !v.Ok || deref(v.Erased) == 0 {
		t.Errorf("verify: %d %+v", code, v)
	}
	// Leftovers in the file go in the background.
	for i := 0; ; i++ {
		if _, err := p.db.GetSetting(context.Background(), "audit.scrubDue"); err != nil {
			break
		}
		if i > 200 {
			t.Fatal("leftovers were not removed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAuditRetention(t *testing.T) {
	p := newPersonalLog(t)
	ctx := context.Background()
	if _, err := p.db.AppendAudit(ctx, store.AuditEvent{ID: "old", At: time.Now().AddDate(0, 0, -40), ActorType: "user", ActorName: "berthold", Action: "stack.deploy",
		Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if err := p.h.careForAudit(ctx, &auditExpiry{}); err != nil {
		t.Fatal(err)
	}
	named := func() bool {
		l, err := p.db.ListAudit(ctx, store.AuditFilter{Actor: "berthold"})
		return err == nil && len(l) == 1
	}
	if !named() {
		t.Fatal("deleted although the time limit is off")
	}
	if code := p.adm.do("PUT", "/audit/personal/retention", api.AuditRetention{Days: -1}, nil); code != 400 {
		t.Errorf("negative: %d", code)
	}
	var r api.AuditRetention
	if code := p.adm.do("PUT", "/audit/personal/retention", api.AuditRetention{Days: 30}, &r); code != 200 || r.Days != 30 {
		t.Fatalf("set: %d %+v", code, r)
	}
	for i := 0; named(); i++ {
		if i > 200 {
			t.Fatal("not deleted")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if l, _ := p.db.ListAudit(ctx, store.AuditFilter{Actor: "admin"}); len(l) == 0 {
		t.Error("recent names are gone, too")
	}
}

// Tenants: administrators reveal in their own; the time limit and the server
// log are the operator's; no revealing in a borrowed view.
func TestAuditRevealTenants(t *testing.T) {
	f := newViewFixture(t)
	own := auditActions(t, f.adminA, "")
	if len(own) == 0 {
		t.Fatal("empty log")
	}
	all, err := f.e.db.ListAudit(store.Unscoped(context.Background()), store.AuditFilter{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	var seqs, inA []int64
	for _, e := range all {
		seqs = append(seqs, e.Seq)
		if e.TenantID == f.a.Id {
			inA = append(inA, e.Seq)
		}
	}
	if len(inA) == 0 || len(inA) == len(seqs) {
		t.Fatalf("%d of %d entries in the tenant", len(inA), len(seqs))
	}
	var res api.AuditRevealResult
	if code := f.adminA.do("POST", "/audit/reveal", api.AuditRevealRequest{Seqs: &seqs}, &res); code != 200 || len(res.Items) == 0 {
		t.Fatalf("own tenant: %d", code)
	}
	for _, e := range res.Items {
		if !slices.Contains(inA, e.Seq) {
			t.Errorf("entry of another tenant revealed: %+v", e)
		}
	}
	server := ptr(api.AuditScopeServer)
	if code := f.adminA.do("POST", "/audit/reveal", api.AuditRevealRequest{Seqs: &seqs, Scope: server}, nil); code != 403 {
		t.Errorf("server log for a tenant: %d", code)
	}
	if code := f.adminA.do("PUT", "/audit/personal/retention", api.AuditRetention{Days: 1}, nil); code != 403 {
		t.Errorf("time limit set by a tenant: %d", code)
	}
	if code := f.adminA.do("GET", "/audit/personal?scope=server", nil, nil); code != 403 {
		t.Errorf("people of the server for a tenant: %d", code)
	}
	// The operator reveals in the server log: the tenant sees that.
	if code := f.admin.do("POST", "/audit/reveal", api.AuditRevealRequest{Seqs: &inA, Scope: server}, &res); code != 200 || len(res.Items) == 0 {
		t.Fatalf("operator: %d", code)
	}
	if l := auditActions(t, f.adminA, "&action=audit.reveal"); len(l) != 2 || (*l[0].Details)["platform"] != true {
		t.Errorf("reveals in the tenant's log: %+v", l)
	}
	f.startUserView(t, api.ViewSessionStartModeRead, "")
	if code := f.admin.do("POST", "/audit/reveal", api.AuditRevealRequest{Seqs: &inA}, nil); code != 403 {
		t.Errorf("in a view: %d", code)
	}
	if code, _ := bodyOf(t, f.admin, "GET", "/audit/export?reveal=true", nil); code != 403 {
		t.Errorf("export in a view: %d", code)
	}
}

func TestAuditMaskedForAssistant(t *testing.T) {
	p := newPersonalLog(t)
	p.newRole(p.adm, "robot", auth.PermAuditRead, auth.PermAuditReveal, auth.PermAssistantUse)
	_, token := p.assistantBot(p.adm, "helper", "robot")
	out := p.mcpTool(token, "list_audit_events", map[string]any{"limit": 200})
	if txt := out.Content[0].Text; !strings.Contains(txt, "ma***") || strings.Contains(txt, "marlene") || strings.Contains(txt, "127.0.0.1") {
		t.Errorf("the assistant reads: %.600s", txt)
	}
	_, r := p.mcpCall(token, "tools/list", nil, 3)
	for _, n := range []string{"reveal_audit", "audit_personal"} {
		if strings.Contains(string(r.Result), n) {
			t.Errorf("tool %s exists", n)
		}
	}
}

// A deleted customer leaves no name in any log, whoever acted.
func TestCloudDeleteErasesAudit(t *testing.T) {
	e := newCloudTest(t, nil)
	order := cloudOrder("mueller")
	order.ExternalRef = "sub_4711" // the reference of the shop stays
	ct, _ := e.order(t, order)
	e.client().do("POST", "/auth/login", api.LoginRequest{Username: ptr("it@mueller.example"), Password: "wrong password 1"}, nil)
	if code := e.shop.do("DELETE", "/cloud/tenants/"+ct.TenantId, nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	list, err := e.db.ListAudit(store.Unscoped(context.Background()), store.AuditFilter{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range list {
		if s := strings.ToLower(ev.ActorName + " " + ev.ResourceName + " " + ev.Details); strings.Contains(s, "mueller") || strings.Contains(s, "jana") {
			t.Errorf("%s: %s", ev.Action, s)
		}
	}
	if v, err := e.db.VerifyAudit(context.Background()); err != nil || !v.OK || v.Erased == 0 {
		t.Errorf("verify: %+v %v", v, err)
	}
}

// Komplettsicherungen hold the log in full: only who may reveal it adds it.
func TestAuditInFullBackupNeedsReveal(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	admin := e.admin()
	e.newRole(admin, "sicherer", auth.PermBackupFullExport, auth.PermBackupRead, auth.PermAuditRead)
	c := e.userWithRole(admin, "sigrid", "sicherer")
	st, code := errCode(t, c, "POST", "/full-backups", api.FullBackupCreateRequest{Kind: api.FullBackupCreateRequestKindTenant, IncludeAudit: ptr(true),
		Destination: api.FullBackupCreateRequestDestinationDownload, Encryption: api.FullBackupCreateRequestEncryptionKey})
	if st != 403 || code != "audit_reveal_required" {
		t.Errorf("without the permission: %d %s", st, code)
	}
	rows, err := e.db.AuditBackupRows(context.Background(), store.DefaultTenantID)
	if err != nil || !slices.ContainsFunc(rows, func(r store.Row) bool { return r.Str("resource_name") == "sigrid" }) {
		t.Errorf("the file would not hold names: %v", err)
	}
}
