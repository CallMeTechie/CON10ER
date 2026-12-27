package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/store"
)

// Every table a Komplettsicherung contains has a rule, and every column a
// class: whoever adds a table or column decides here what an import may do.
func TestFullBackupEveryTableHasARule(t *testing.T) {
	e := newEnv(t)
	for i := range fbTenantTables {
		ft := &fbTenantTables[i]
		rule, ok := fbRules[ft.name]
		if !ok {
			t.Errorf("table %s has no rule in fbRules", ft.name)
			continue
		}
		if ft.parent == "" && (rule.perm == nil || rule.check == nil) {
			t.Errorf("table %s needs a permission and a check", ft.name)
		}
		classes := fbColClasses(ft.name)
		cols, err := e.db.Columns(context.Background(), ft.name)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cols {
			class, ok := classes[c.Name]
			if !ok {
				t.Errorf("column %s.%s has no class", ft.name, c.Name)
			}
			delete(classes, c.Name)
			if !strings.ContainsRune("kcfso", class) {
				t.Errorf("column %s.%s: unknown class %q", ft.name, c.Name, class)
			}
			if (class == fbColStatus || class == fbColOperator) && c.NotNull && !c.Default {
				t.Errorf("column %s.%s is left out on import but has no default", ft.name, c.Name)
			}
			if class == fbColChecked && ft.parent != "" && rule.check == nil && ft.name != "role_permissions" && ft.name != "user_group_members" {
				t.Errorf("column %s.%s is marked as checked, but its table has no check", ft.name, c.Name)
			}
		}
		for c := range classes {
			t.Errorf("rule of %s names the unknown column %s", ft.name, c)
		}
	}
	for name := range fbRules {
		if fbTableByName(name) == nil {
			t.Errorf("rule for the unknown table %s", name)
		}
	}
}

// fbOwnFile exports the caller's tenant and opens the file again. The
// content of the session can be changed like someone would who writes a file
// of their own.
func fbOwnFile(t *testing.T, e *env, c *cl) (string, *fbImport) {
	t.Helper()
	c.do("PUT", "/full-backups/key", api.FullBackupKeySetupRequest{Passphrase: fbPass}, nil)
	var rec api.FullBackupFile
	if code := c.do("POST", "/full-backups", api.FullBackupCreateRequest{Kind: "tenant", Encryption: "key", Destination: "download"}, &rec); code != 202 {
		t.Fatalf("export: %d", code)
	}
	rec = fbWaitFile(t, c, rec.Id)
	code, data := c.fbRaw("GET", "/full-backups/files/"+rec.Id+"/download", nil, nil)
	if code != 200 {
		t.Fatalf("download: %d", code)
	}
	return fbOpenFile(t, e, c, data)
}

func fbOpenFile(t *testing.T, e *env, c *cl, data []byte) (string, *fbImport) {
	t.Helper()
	up := fbUpload(t, c, data, "")
	var imp api.FullBackupImport
	if code := c.do("POST", "/full-backups/imports", api.FullBackupImportRequest{UploadId: &up}, &imp); code != 201 {
		t.Fatalf("open: %d", code)
	}
	if code := c.do("POST", "/full-backups/imports/"+imp.Id+"/unlock", api.FullBackupSecretRequest{Secret: fbPass}, nil); code != 200 {
		t.Fatalf("unlock: %d", code)
	}
	e.h.fb.mu.Lock()
	defer e.h.fb.mu.Unlock()
	return imp.Id, e.h.fb.sessions[imp.Id]
}

// put adds a row to the file.
func (c *fbContent) put(table string, r store.Row) {
	sec, cat := c.Sections[0], fbTableByName(table).cat
	if sec.Cats[cat] == nil {
		sec.Cats[cat] = &fbCategory{}
	}
	if sec.Cats[cat].Tables == nil {
		sec.Cats[cat].Tables = map[string][]store.Row{}
	}
	rows := sec.Cats[cat].Tables[table]
	if table == "tenant_settings" {
		rows = slices.DeleteFunc(rows, func(o store.Row) bool { return o.Str("key") == r.Str("key") })
	}
	sec.Cats[cat].Tables[table] = append(rows, r)
}

func fbApply(t *testing.T, c *cl, id string) api.FullBackupImport {
	t.Helper()
	if code, b := c.fbRaw("POST", "/full-backups/imports/"+id+"/apply", nil, nil); code != 202 {
		t.Fatalf("apply: %d %s", code, b)
	}
	imp := fbWaitImport(t, c, id)
	if imp.Status != api.FullBackupImportStatusDone {
		t.Fatalf("import: %s %s\n%s", imp.Status, deref(imp.Error), imp.Log)
	}
	return imp
}

// refusals of an import: "table kind label: reason".
func fbRefusals(imp *fbImport) []string {
	var out []string
	for _, r := range imp.report.Result.Refused {
		out = append(out, r.Kind+" "+r.Label+": "+r.Reason)
	}
	return out
}

func fbRows(t *testing.T, e *env, table, where string, args ...any) int {
	t.Helper()
	rows, err := e.db.SelectRows(context.Background(), nil, table, where, args...)
	if err != nil {
		t.Fatal(err)
	}
	return len(rows)
}

// An import stays in its own tenant and takes only what the API would.
func TestFullBackupImportStaysInTenant(t *testing.T) {
	f := newTenantFixtureWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	e, ctx, now := f.e, context.Background(), time.Now().UTC().UnixMicro()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// What belongs to others: a target, a Tresor entry and a user of tenant B.
	bctx := store.WithTenant(ctx, f.b.Id)
	repoB := store.BackupRepository{ID: newUUID(), Name: "fremdes-ziel", Kind: "s3", Config: `{"endpoint":"https://s3.example.org","bucket":"b"}`,
		CreatedBy: "x", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	repoB.Password = e.h.opts.Secrets.Seal([]byte("pw"), backupPasswordAAD(repoB.ID))
	must(e.db.CreateBackupRepository(bctx, repoB))
	var vb api.VaultEntry
	if code := f.adminB.do("POST", "/vault", api.VaultEntryInput{Name: ptr("fremd"), Kind: ptr(api.VaultKindSecret), Value: ptr("x")}, &vb); code != 201 {
		t.Fatalf("vault B: %d", code)
	}

	// The operator does not share the AI key with tenant A.
	must(e.db.SetTenantSetting(ctx, f.a.Id, settingAssistantShareOperator, "false"))
	must(e.db.SetTenantSetting(ctx, f.a.Id, settingAssistantShareLimit, "5000000"))

	id, imp := fbOwnFile(t, e, f.adminA)
	c := imp.content
	// A: a reference to a target by name or ID.
	c.Index.Snapshots = append(c.Index.Snapshots, fbSnapshotRef{RepositoryID: newUUID(), RepositoryName: repoB.Name, SnapshotID: "0123456789abcdef",
		EnvID: f.hostA, Volumes: []string{"data"}})
	c.Index.Snapshots = append(c.Index.Snapshots, fbSnapshotRef{RepositoryID: repoB.ID, RepositoryName: "x", SnapshotID: "0123456789abcdef",
		EnvID: f.hostA, Volumes: []string{"data2"}})
	imp.mu.Lock()
	s := e.h.fbDefaultSettings(ctx, imp)
	imp.settings = s
	imp.mu.Unlock()
	for from, to := range s.DataFrom {
		if to != "" {
			t.Errorf("foreign target proposed for %s", from)
		}
	}
	// B: settings and rules of other tenants.
	c.put("tenant_settings", store.Row{"tenant_id": "default", "key": settingAssistantEnabled, "value": "false"})
	c.put("tenant_settings", store.Row{"tenant_id": f.b.Id, "key": settingAssistantShareOperator, "value": "true"})
	c.put("tenant_settings", store.Row{"tenant_id": f.b.Id, "key": settingAssistantShareLimit, "value": "0"})
	c.put("tenant_settings", store.Row{"tenant_id": f.b.Id, "key": "erfunden", "value": "1"})
	c.put("approval_rules", store.Row{"tenant_id": f.b.Id, "rule": store.RuleDeploy, "enabled": false, "hosts": "[]", "tags": "[]",
		"expiry_minutes": int64(60), "updated_at": now})
	// C: values the API refuses.
	up := func(name, target string, internal bool) store.Row {
		return store.Row{"id": newUUID(), "tenant_id": f.b.Id, "name": name, "kind": "http", "target": target, "interval_seconds": int64(60),
			"timeout_seconds": int64(10), "slow_ms": int64(1000), "tls_warn_days": int64(14), "allow_internal": internal, "enabled": true,
			"status": "up", "created_at": now, "updated_at": now}
	}
	c.put("uptime_checks", up("intern", "http://127.0.0.1:1/", true))
	c.put("uptime_checks", up("aussen", "https://example.org/", true))
	c.put("schedules", store.Row{"id": newUUID(), "name": "fremd", "job_type": jobBackupPrune, "environment_id": f.hostA,
		"target": `{"repositoryId":"` + repoB.ID + `"}`, "cron": "0 3 * * *", "timezone": "UTC", "enabled": true, "created_by": "x",
		"created_at": now, "updated_at": now})
	c.put("backup_policies", store.Row{"id": newUUID(), "name": "fremdes ziel nutzen", "environment_id": f.hostA, "repository_id": repoB.ID,
		"sources": `[{"type":"volume","name":"data"}]`, "created_by": "x", "created_at": now, "updated_at": now})
	stackID := newUUID()
	c.put("stacks", store.Row{"id": stackID, "environment_id": f.hostA, "name": "app", "created_at": now, "created_by": "x",
		"draft_compose": "services:\n  a:\n    image: busybox\n", "draft_updated_at": now, "draft_updated_by": "chef"})
	c.put("stack_secrets", store.Row{"stack_id": stackID, "name": "GEKLAUT", "value": []byte{}, "updated_at": now, "updated_by": "x",
		"vault_entry_id": vb.Id, "vault_field": "value"})
	// Accounts: another hash cost, an operator binding, the operator's account.
	c.put("users", store.Row{"id": newUUID(), "username": "teuer", "password_hash": "$argon2id$v=19$m=4194304,t=200,p=1$c2FsdHNhbHQ$c3Vtc3Vtc3Vtc3Vtc3Vt",
		"role": auth.RoleViewer, "kind": "user", "auth_source": "local", "created_at": now, "updated_at": now})
	c.put("role_bindings", store.Row{"id": newUUID(), "tenant_id": "", "subject_type": "user", "subject_id": f.userBID, "role": auth.RoleAdministrator,
		"environment_id": "", "created_at": now})
	// Audit events: marked as imported.
	c.Sections[0].Cats[fbCatAudit] = &fbCategory{Tables: map[string][]store.Row{"audit_events": {{"id": newUUID(), "at": now - 1000,
		"actor_type": "user", "actor_id": f.userBID, "actor_name": "tobias", "action": "stack.deploy", "outcome": "success", "details": `{"a":1}`}}}}
	imp.settings.Categories = nil

	before := map[string]int{}
	for i := range fbTenantTables {
		if fbTenantTables[i].sel != "" {
			before[fbTenantTables[i].name] = fbRows(t, e, fbTenantTables[i].name, "tenant_id <> ?", f.a.Id)
		}
	}
	fbApply(t, f.adminA, id)
	for table, n := range before {
		if got := fbRows(t, e, table, "tenant_id <> ?", f.a.Id); got != n {
			t.Errorf("%s: %d rows of other tenants before, %d after", table, n, got)
		}
	}
	got := strings.Join(fbRefusals(imp), "\n")
	for _, want := range []string{settingAssistantShareOperator, settingAssistantShareLimit, "erfunden", "intern", "schedule fremd", "teuer", "binding administrator"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q was not refused:\n%s", want, got)
		}
	}
	rows, _ := e.db.SelectRows(ctx, nil, "uptime_checks", "tenant_id = ?", f.a.Id)
	if len(rows) != 1 || rows[0].Str("name") != "aussen" || fbBool(rows[0], "allow_internal") || rows[0].Str("status") != "unknown" {
		t.Errorf("uptime checks: %+v", rows)
	}
	if n := fbRows(t, e, "backup_policies", "tenant_id = ?", f.a.Id); n != 0 {
		t.Errorf("policy with a foreign target imported")
	}
	if n := fbRows(t, e, "stack_secrets", "vault_entry_id = ?", vb.Id); n != 0 {
		t.Errorf("secret linked to a foreign Tresor entry")
	}
	if share, limit := e.h.tenantShare(ctx, f.a.Id); share || limit != 5000000 {
		t.Errorf("the file changed what the operator shares: %v %d", share, limit)
	}
	if v, ok, _ := e.db.LookupTenantSetting(ctx, f.a.Id, settingAssistantEnabled); !ok || v != "false" {
		t.Errorf("own setting not imported: %q %v", v, ok)
	}
	rows, _ = e.db.SelectRows(ctx, nil, "stacks", "id = ?", stackID)
	if len(rows) != 1 || rows[0].Str("draft_updated_by") != "anna" {
		t.Errorf("stack: %+v", rows)
	}
	rows, _ = e.db.AuditBackupRows(ctx, f.a.Id)
	rows = slices.DeleteFunc(rows, func(r store.Row) bool { return r.Str("action") != "stack.deploy" || r.Str("actor_name") != "tobias" })
	if len(rows) != 1 || rows[0].Str("tenant_id") != f.a.Id || rows[0].Str("actor_id") != "" || !strings.Contains(rows[0].Str("details"), auditImportedKey) {
		t.Errorf("imported audit event: %+v", rows)
	}
	var out api.FullBackupImport
	f.adminA.do("GET", "/full-backups/imports/"+id, nil, &out)
	if raw, _ := json.Marshal(out.Report); !strings.Contains(string(raw), "import_refused") {
		t.Errorf("report does not name what was left out: %s", raw)
	}
}

// backup:full-import alone creates nothing the person could not create.
func TestFullBackupImportNeedsTheRights(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	admin := e.admin()
	fbFill(t, e, admin)
	id0, imp0 := fbOwnFile(t, e, admin)
	data := func() []byte {
		_, b := admin.fbRaw("GET", "/full-backups", nil, nil)
		var l struct {
			Items []api.FullBackupFile `json:"files"`
		}
		if json.Unmarshal(b, &l) != nil || len(l.Items) == 0 {
			t.Fatalf("files: %s", b)
		}
		_, d := admin.fbRaw("GET", "/full-backups/files/"+l.Items[0].Id+"/download", nil, nil)
		return d
	}()
	_, _ = id0, imp0
	now := time.Now().UTC().UnixMicro()
	e.newRole(admin, "einspieler", auth.PermBackupFullImport)
	weak := e.userWithRole(admin, "ina", "einspieler")
	id, imp := fbOpenFile(t, e, weak, data)
	evil := newUUID()
	hash, _ := auth.HashPassword("user password 12", auth.Argon2Params{Memory: 1024, Time: 1, Threads: 1})
	imp.content.put("users", store.Row{"id": evil, "username": "neuer-admin", "password_hash": hash, "role": auth.RoleAdministrator, "kind": "user",
		"auth_source": "local", "created_at": now, "updated_at": now})
	imp.content.put("role_bindings", store.Row{"id": newUUID(), "subject_type": "user", "subject_id": evil, "role": auth.RoleAdministrator,
		"environment_id": "", "created_at": now})
	imp.content.put("roles", store.Row{"name": "alles", "description": "", "created_at": now, "updated_at": now})
	for _, p := range []string{auth.PermUserManage, auth.PermRoleManage} {
		imp.content.put("role_permissions", store.Row{"role": "alles", "permission": p})
	}
	imp.content.put("vault_entries", store.Row{"id": newUUID(), "name": "neu", "kind": "secret", "secret": []byte("x"), "created_by": "x",
		"value_changed_at": now, "created_at": now, "updated_at": now})
	imp.content.put("stacks", store.Row{"id": newUUID(), "environment_id": e.envID, "name": "neu", "created_at": now, "created_by": "x",
		"draft_compose": "services: {}\n", "draft_updated_at": now, "draft_updated_by": "x"})
	fbApply(t, weak, id)
	for table, where := range map[string]string{"users": "username = 'neuer-admin'", "roles": "name = 'alles'", "vault_entries": "name = 'neu'",
		"stacks": "name = 'neu'", "role_bindings": "subject_id = '" + evil + "'"} {
		if n := fbRows(t, e, table, where); n != 0 {
			t.Errorf("%s: imported without the permission", table)
		}
	}

	// user:manage and role:manage hand out only what the person holds.
	e.newRole(admin, "personal", auth.PermBackupFullImport, auth.PermUserManage, auth.PermRoleManage)
	hr := e.userWithRole(admin, "hr", "personal")
	id, imp = fbOpenFile(t, e, hr, data)
	ok, group := newUUID(), newUUID()
	for _, u := range []struct{ id, name, role string }{{evil, "neuer-admin", auth.RoleAdministrator}, {ok, "kollegin", "personal"}, {newUUID(), "mitglied", "personal"}} {
		imp.content.put("users", store.Row{"id": u.id, "username": u.name, "password_hash": hash, "role": u.role, "kind": "user",
			"auth_source": "local", "created_at": now, "updated_at": now})
	}
	imp.content.put("user_groups", store.Row{"id": group, "name": "starke", "description": "", "created_at": now, "updated_at": now})
	imp.content.put("user_group_members", store.Row{"group_id": group, "user_id": evil, "added_at": now})
	imp.content.put("role_bindings", store.Row{"id": newUUID(), "subject_type": "group", "subject_id": group, "role": auth.RoleAdministrator,
		"environment_id": "", "created_at": now})
	imp.content.put("roles", store.Row{"name": "alles", "description": "", "created_at": now, "updated_at": now})
	imp.content.put("role_permissions", store.Row{"role": "alles", "permission": auth.PermVaultManage})
	fbApply(t, hr, id)
	if fbRows(t, e, "users", "id = ?", evil) != 0 || fbRows(t, e, "roles", "name = 'alles'") != 0 ||
		fbRows(t, e, "role_bindings", "subject_id = ?", group) != 0 {
		t.Errorf("import handed out more than the person holds")
	}
	if fbRows(t, e, "users", "id = ?", ok) != 1 {
		t.Errorf("an account with equal rights was refused: %v", fbRefusals(imp))
	}
}

// Without stack:deploy, or where deployments need four eyes, an import
// brings the draft of a stack but neither starts nor replaces what runs.
func TestFullBackupImportRespectsFourEyes(t *testing.T) {
	e := newEnvWith(t, func(o *Options) {
		o.DataDir = t.TempDir()
		o.License = LicenseOptions{Limits: fakeLicense{has: map[string]bool{licFourEyes: true}}, NoLoop: true}
	})
	admin := e.admin()
	if err := e.db.PutApprovalRule(context.Background(), store.ApprovalRule{TenantID: "default", Rule: store.RuleDeploy, Enabled: true,
		Hosts: []string{}, Tags: []string{}, ExpiryMinutes: 60, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	id, imp := fbOwnFile(t, e, admin)
	now, sid := time.Now().UTC().UnixMicro(), newUUID()
	compose := "services:\n  a:\n    image: busybox:1.37\n"
	imp.content.put("stacks", store.Row{"id": sid, "environment_id": e.envID, "name": "vieraugen", "created_at": now, "created_by": "x",
		"draft_compose": compose, "draft_updated_at": now, "draft_updated_by": "x", "active_revision": int64(1)})
	imp.content.put("stack_revisions", store.Row{"stack_id": sid, "revision": int64(1), "compose": compose, "created_at": now, "created_by": "x"})
	out := fbApply(t, admin, id)
	rows, _ := e.db.SelectRows(context.Background(), nil, "stacks", "id = ?", sid)
	if len(rows) != 1 || rows[0]["active_revision"] != nil || fbRows(t, e, "stack_revisions", "stack_id = ?", sid) != 0 {
		t.Fatalf("stack: %+v", rows)
	}
	if raw, _ := json.Marshal(out.Report); !strings.Contains(string(raw), "import_draft_only") {
		t.Errorf("no note: %s", raw)
	}
}

// Everything created through the API comes back complete: the checks of the
// import are those of the API, no stricter.
func TestFullBackupImportTakesEverythingOfTheAPI(t *testing.T) {
	all := map[string]bool{}
	for _, k := range []string{licFourEyes, licMonitoringAlerts, license.WildcardCerts, license.AppCatalogGit, license.SSO} {
		all[k] = true
	}
	e := newEnvWith(t, func(o *Options) {
		o.DataDir = t.TempDir()
		o.License = LicenseOptions{Limits: fakeLicense{has: all}, NoLoop: true}
		o.BackupPolicy.AllowPrivate = true
	})
	admin := e.admin()
	fx := fbFill(t, e, admin)
	post := func(path string, body string) map[string]any {
		t.Helper()
		code, b := admin.fbRaw("POST", path, strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if code != 200 && code != 201 {
			t.Fatalf("%s: %d %s", path, code, b)
		}
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return m
	}
	put := func(path string, body string) {
		t.Helper()
		if code, b := admin.fbRaw("PUT", path, strings.NewReader(body), map[string]string{"Content-Type": "application/json"}); code/100 != 2 {
			t.Fatalf("%s: %d %s", path, code, b)
		}
	}
	id := func(m map[string]any) string { return fmt.Sprint(m["id"]) }
	git := post("/vault", `{"name":"git","kind":"git","authMode":"https","username":"u","value":"token"}`)
	post("/vault", `{"name":"reg","kind":"registry","host":"ghcr.io","username":"u","value":"token","targets":["ghcr.io"],"remindDays":7}`)
	post("/vault", `{"name":"ssh","kind":"ssh","generateKey":true,"username":"root"}`)
	link := post("/vault", `{"name":"up","kind":"userpass","username":"db","value":"pw"}`)
	put("/stacks/"+fx.stackID+"/secrets/DB_USER", `{"vaultEntryId":"`+id(link)+`","vaultField":"username"}`)
	if _, err := e.db.ExecContext(context.Background(), sqlFor(e.db, `INSERT INTO stack_git (stack_id, repo_url, credential_id, created_at, created_by, updated_at)
		VALUES (?, 'https://git.example.org/a.git', ?, 1, 'admin', 1)`), fx.stackID, id(git)); err != nil {
		t.Fatal(err)
	}
	e.newRole(admin, "leser-plus", auth.PermStackRead, auth.PermVaultRead)
	group := post("/groups", `{"name":"team"}`)
	e.bind(admin, api.SubjectTypeGroup, id(group), "leser-plus", e.envID)
	rows, _ := e.db.SelectRows(context.Background(), nil, "users", "username = ?", fx.userName)
	put("/groups/"+id(group)+"/members/"+rows[0].Str("id"), "")
	post("/service-accounts", `{"name":"bot","role":"viewer"}`)
	ch := post("/notification-channels", `{"name":"hook","kind":"webhook","config":{"url":"https://hooks.example.org/x"}}`)
	post("/notification-rules", `{"channelId":"`+id(ch)+`","events":["*"],"environments":["`+e.envID+`"]}`)
	uc := post("/monitoring/uptime-checks", `{"name":"seite","kind":"http","target":"http://10.1.2.3/","allowInternal":true}`)
	post("/monitoring/alert-rules", `{"name":"cpu","metric":"host_cpu","threshold":90,"environmentIds":["`+e.envID+`"],"quiet":{"from":"22:00","to":"06:00"},
		"steps":[{"afterMinutes":0,"channelId":"`+id(ch)+`"}]}`)
	post("/monitoring/status-pages", `{"title":"Status","entries":[{"checkId":"`+id(uc)+`","label":"Seite"}]}`)
	repo := post("/backup-repositories", `{"name":"ziel","kind":"local","config":{"path":"/srv/backup","password":"geheimes passwort"}}`)
	post("/backup-policies", `{"name":"nachts","environmentId":"`+e.envID+`","repositoryId":"`+id(repo)+`","sources":[{"type":"volume","name":"data"}],
		"retention":{"keepDaily":7},"tags":["a"],"excludes":["*.tmp"],"hooks":[{"when":"before","kind":"stop","container":"db"}]}`)
	zone := post("/dns/zones", `{"name":"zone.example.org","mode":"authoritative","targetIpv4":"203.0.113.9","assistantNames":true}`)
	post("/dns/zones/"+id(zone)+"/records", `{"name":"mail","type":"A","value":"203.0.113.9"}`)
	post("/edge/wildcards", `{"domain":"zone.example.org","method":"con10er_dns","enabled":true}`)
	post("/dns/zones", `{"name":"provider.example.org","mode":"provider","provider":"ovh","assistantNames":true,"token":"eu:0123456789abcdef:0123456789abcdef0123456789abcdef:fedcba9876543210fedcba9876543210"}`)
	post("/edge/wildcards", `{"domain":"apps.provider.example.org","method":"provider_api"}`)
	post("/edge/route-users", `{"username":"gast","password":"ein langes passwort","routeIds":["`+fx.routeID+`"]}`)
	post("/schedules", `{"name":"prüfen","jobType":"scan","environmentId":"`+e.envID+`","target":{"allImages":true},"cron":"0 3 * * *"}`)
	post("/assistant/windows", `{"name":"nachts","start":"22:00","end":"04:00","weekdays":["sat","sun"],"labels":["a=b"]}`)
	put("/approval-rules/backup_restore", `{"enabled":false,"expiryMinutes":60}`)

	post("/app-catalogs", `{"name":"eigene","url":"https://git.example.org/apps.git"}`)
	put("/assistant/rules", `{"dailyLimit":50}`)
	jan := rows[0].Str("id")
	for q, args := range map[string][]any{
		`INSERT INTO stack_revisions (stack_id, revision, compose, created_at, created_by) VALUES (?, 1, 'services: {}', 1, 'admin')`:                                                   {fx.stackID},
		`INSERT INTO stack_domains (stack_id, domain, choices, created_at, updated_at) VALUES (?, 'example.org', '[{"service":"app","port":3000,"hostname":"git.example.org"}]', 1, 1)`: {fx.stackID},
		`INSERT INTO app_installs (stack_id, source_id, app_id, template_version, params, installed_at, updated_at) VALUES (?, 'con10er', 'gitea', 1, '{"a":"b"}', 1, 1)`:               {fx.stackID},
		`INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, 'abc')`:                                                                                                             {jan},
		`INSERT INTO user_avatars (user_id, content_type, data, updated_at) VALUES (?, 'image/png', ?, 1)`:                                                                              {jan, []byte("\x89PNG\r\n\x1a\nx")},
		`INSERT INTO webauthn_credentials (id, user_id, credential_id, name, data, created_at) VALUES ('pk1', ?, 'cred', 'YubiKey', '{}', 1)`:                                           {jan},
	} {
		if _, err := e.db.ExecContext(context.Background(), sqlFor(e.db, q), args...); err != nil {
			t.Fatal(err)
		}
	}

	impID, imp := fbOwnFile(t, e, admin)
	have := map[string]int{}
	for i := range fbTenantTables {
		ft := &fbTenantTables[i]
		n := 0
		for _, c := range imp.content.Sections[0].Cats {
			n += len(c.rows(ft.name))
		}
		have[ft.name] = n
	}
	for name, n := range have {
		if n == 0 {
			t.Errorf("the file has no row of %s: add one above", name)
		}
	}
	// All gone, except the account that imports.
	for _, ft := range slices.Backward(fbTenantTables) {
		where := ""
		switch ft.name {
		case "users":
			where = "username <> 'admin'"
		case "roles", "role_permissions":
			where = map[string]string{"roles": "builtin = FALSE", "role_permissions": "role = 'leser-plus'"}[ft.name]
		case "role_bindings":
			where = "subject_id NOT IN (SELECT id FROM users WHERE username = 'admin')"
		}
		if where == "" {
			where = "1 = 1"
		}
		if _, err := e.db.ExecContext(context.Background(), "DELETE FROM "+ft.name+" WHERE "+where); err != nil { //nolint:gosec // table names of the test
			t.Fatalf("%s: %v", ft.name, err)
		}
	}
	fbApply(t, admin, impID)
	if r := fbRefusals(imp); len(r) > 0 {
		t.Fatalf("refused:\n%s", strings.Join(r, "\n"))
	}
	for name, n := range have {
		if got := fbRows(t, e, name, ""); got < n {
			t.Errorf("%s: %d rows in the file, %d after the import", name, n, got)
		}
	}
	if rows, _ := e.db.SelectRows(context.Background(), nil, "schedules", ""); len(rows) != 1 || rows[0]["next_run_at"] == nil {
		t.Errorf("schedule has no next run: %+v", rows)
	}
	if rows, _ := e.db.SelectRows(context.Background(), nil, "uptime_checks", ""); len(rows) != 1 || !fbBool(rows[0], "allow_internal") {
		t.Errorf("the operator's exception is gone: %+v", rows)
	}
	if rows, _ := e.db.SelectRows(context.Background(), nil, "dns_zones", "assistant_names = TRUE"); len(rows) != 0 {
		t.Errorf("a file lets the assistant create names: %+v", rows)
	}
	// The certificate finds its zone at the provider and the access still opens.
	wcs, _ := e.db.SelectRows(context.Background(), nil, "edge_wildcards", "method = 'provider_api'")
	zones, _ := e.db.SelectRows(context.Background(), nil, "dns_zones", "name = 'provider.example.org'")
	if len(wcs) != 1 || len(zones) != 1 || wcs[0].Str("zone_id") != zones[0].Str("id") {
		t.Fatalf("wildcard at the provider: %+v %+v", wcs, zones)
	}
	w, err := e.db.GetEdgeWildcard(store.Unscoped(context.Background()), wcs[0].Str("id"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.h.challengeProvider(context.Background(), w); err != nil {
		t.Errorf("access after the import: %v", err)
	}
}

// The access data of a backup target reach only hosts of its tenant.
func TestBackupTargetStaysWithTenantHosts(t *testing.T) {
	f := newTenantFixture(t)
	ctx := context.Background()
	repo := store.BackupRepository{ID: newUUID(), Name: "betreiber", Kind: "s3", Config: `{"endpoint":"https://s3.example.org","bucket":"b"}`,
		CreatedBy: "x", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := f.e.db.CreateBackupRepository(store.WithTenant(ctx, "default"), repo); err != nil {
		t.Fatal(err)
	}
	if err := f.e.h.repoUsableFrom(ctx, repo.ID, f.hostA); err == nil {
		t.Error("target usable from a host of another tenant")
	}
	if err := f.e.h.repoUsableFrom(ctx, repo.ID, f.e.envID); err != nil {
		t.Errorf("own host: %v", err)
	}
	if err := f.e.h.checkRepoTenant(ctx, repo.ID, f.a.Id, "s3"); !errors.Is(err, errRepoOtherTenant) || !jobs.IsPermanent(err) {
		t.Errorf("execution on a host of another tenant: %v", err)
	}
}

// A policy from before keeps its foreign target: its backups fail at once
// and say why, instead of being tried again and again.
func TestBackupToForeignTargetFailsAtOnce(t *testing.T) {
	e := newBackupEnv(t)
	admin := e.admin()
	repo := e.createRepo(admin, localRepoReq("main", "/srv/backup/main", "pw"))
	vol := "appdata"
	e.host.volumes[vol] = true
	var p api.BackupPolicy
	if code := admin.do("POST", "/backup-policies", api.BackupPolicyRequest{Name: "nightly", EnvironmentId: "env-local", RepositoryId: repo.Id,
		Sources: []api.BackupSource{{Type: api.BackupSourceTypeVolume, Name: &vol}}}, &p); code != 201 {
		t.Fatalf("policy: %d", code)
	}
	if _, err := e.db.ExecContext(context.Background(), "UPDATE backup_repositories SET tenant_id = 'other' WHERE id = '"+repo.Id+"'"); err != nil {
		t.Fatal(err)
	}
	var j api.Job
	if code := admin.do("POST", "/backup-policies/"+p.Id+"/run", nil, &j); code != 202 {
		t.Fatalf("run: %d", code)
	}
	d := admin.waitJob(j.Id)
	if d.Job.Status != api.JobStatusFailed || d.Job.Attempts != 1 || !strings.Contains(deref(d.Job.Error), "anderen Mandanten") {
		t.Fatalf("job: %+v %s", d.Job, deref(d.Job.Error))
	}
	if n := len(e.restic.op("backup")); n != 0 {
		t.Errorf("restic ran %d times", n)
	}
}

// A check whose statement fails leaves out its item, not those after it.
func TestFullBackupCheckKeepsTheTransaction(t *testing.T) {
	e := newEnv(t)
	g := e.h.fbNewGuard(&principal{}, false)
	g.ctxs[store.DefaultTenantID] = context.WithValue(context.Background(), ctxPrincipal, g.p)
	item := func(id string) *fbItem {
		return &fbItem{t: fbTableByName("stacks"), Action: fbActNew, targetTenant: store.DefaultTenantID, written: store.Row{"id": id}}
	}
	broken, missing := item("a\x00b"), item("nicht-da") // PostgreSQL knows no text with a zero byte
	var bad map[*fbItem]error
	if err := e.db.InTx(context.Background(), func(tx *sql.Tx) (err error) {
		bad, err = g.check(context.Background(), tx, []*fbItem{broken, missing})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if bad[broken] == nil || !errors.Is(bad[missing], errNotFound) {
		t.Fatalf("left out: %v, %v", bad[broken], bad[missing])
	}
}
