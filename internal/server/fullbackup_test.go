package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/fullbackup"
	"github.com/callmetechie/con10er/internal/store"
)

func init() {
	// Fast key derivation in tests; production uses 256 MiB.
	fullbackup.DefaultKDF = fullbackup.KDFParams{Alg: "argon2id", Memory: 64, Time: 1, Threads: 1}
}

const fbPass = "korrekt pferd batterie heftklammer"

// fbFixture fills the default tenant with a bit of everything.
type fbFixture struct {
	stackID, stackName string
	vaultID            string
	routeID            string
	userName           string
}

func fbFill(t *testing.T, e *env, admin *cl) fbFixture {
	t.Helper()
	ctx := context.Background()
	f := fbFixture{stackName: "gitea", userName: "jan"}
	var v api.VaultEntry
	if code := admin.do("POST", "/vault", api.VaultEntryInput{Name: ptr("smtp-pass"), Kind: ptr(api.VaultKindSecret),
		Value: ptr("wert-alt-1")}, &v); code != 201 {
		t.Fatalf("vault: %d", code)
	}
	f.vaultID = v.Id
	compose := "services:\n  app:\n    image: busybox:1.37\n    command: [\"sleep\", \"300\"]\n    environment:\n      PASSWORD: ${DB_PASSWORD}\n"
	env := "GREETING=hallo\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: f.stackName, Compose: compose, Env: &env},
		&st); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	f.stackID = *st.Id
	if code := admin.do("PUT", "/stacks/"+f.stackID+"/secrets/DB_PASSWORD", api.SetSecretRequest{Value: ptr("geheim-stack-1")}, nil); code != 200 {
		t.Fatalf("secret: %d", code)
	}
	now := time.Now().UTC()
	f.routeID = newUUID()
	if err := e.db.CreateProxyRoute(ctx, store.ProxyRoute{ID: f.routeID, EnvironmentID: e.envID, Kind: "http", Hostname: "git.kanzlei-weber.test",
		TargetKind: "service", TargetProject: f.stackName, TargetService: "app", TargetPort: 3000, TLSMode: "auto", Options: "{}",
		Enabled: true, Source: "manual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if code := admin.do("POST", "/users", api.CreateUserRequest{Username: ptr(f.userName), Password: ptr("jans altes passwort 1"), Role: "viewer"},
		nil); code != 201 {
		t.Fatalf("user: %d", code)
	}
	return f
}

func fbWaitFile(t *testing.T, c *cl, id string) api.FullBackupFile {
	t.Helper()
	var f api.FullBackupFile
	for range 200 {
		if code := c.do("GET", "/full-backups/files/"+id, nil, &f); code != 200 {
			t.Fatalf("get file: %d", code)
		}
		if f.Status != api.FullBackupFileStatusRunning {
			return f
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("backup did not finish")
	return f
}

func fbWaitImport(t *testing.T, c *cl, id string) api.FullBackupImport {
	t.Helper()
	var imp api.FullBackupImport
	for range 600 {
		if code := c.do("GET", "/full-backups/imports/"+id, nil, &imp); code != 200 {
			t.Fatalf("get import: %d", code)
		}
		if imp.Status != api.FullBackupImportStatusRunning && imp.Status != api.FullBackupImportStatusPreview {
			return imp
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("import did not finish: %+v", imp.Steps)
	return imp
}

// raw sends a plain HTTP request with the client's cookies.
func (c *cl) fbRaw(method, path string, body io.Reader, header map[string]string) (int, []byte) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.e.srv.URL+"/api/v1"+path, body)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := c.h.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func fbUpload(t *testing.T, c *cl, data []byte, query string) string {
	t.Helper()
	code, b := c.fbRaw("POST", "/full-backups/uploads"+query, bytes.NewReader(data), map[string]string{"Content-Type": "application/octet-stream",
		"X-File-Name": "kanzlei.c10backup"})
	if code != 201 {
		t.Fatalf("upload: %d %s", code, b)
	}
	var up struct {
		UploadID string `json:"uploadId"`
	}
	_ = json.Unmarshal(b, &up)
	return up.UploadID
}

func planItem(p *api.FullBackupPlan, table, label string) *api.FullBackupPlanItem {
	for i := range p.Items {
		if p.Items[i].Table == table && strings.EqualFold(p.Items[i].Label, label) {
			return &p.Items[i]
		}
	}
	return nil
}

func (h *handlers) fbVaultValue(t *testing.T, id string) string {
	t.Helper()
	rows, err := h.opts.Store.SelectRows(context.Background(), nil, "vault_entries", "id = ?", id)
	if err != nil || len(rows) != 1 {
		t.Fatalf("vault row %s: %v %d", id, err, len(rows))
	}
	v, err := h.opts.Secrets.Open(rows[0].Bytes("secret"), store.VaultAAD(id))
	if err != nil {
		t.Fatalf("open vault value: %v", err)
	}
	return string(v)
}

func TestFullBackupExportImportUndo(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	admin := e.admin()
	fx := fbFill(t, e, admin)
	ctx := context.Background()

	// Without a backup key, encryption "key" is refused.
	if code := admin.do("POST", "/full-backups", api.FullBackupCreateRequest{Kind: "tenant", Encryption: "key", Destination: "download"},
		nil); code != 409 {
		t.Fatalf("no key: %d", code)
	}
	var setup api.FullBackupKeySetup
	if code := admin.do("PUT", "/full-backups/key", api.FullBackupKeySetupRequest{Passphrase: fbPass}, &setup); code != 200 ||
		setup.RecoveryCode == "" || !setup.Key.Configured || !strings.HasPrefix(deref(setup.Key.Fingerprint), "c10k1-") {
		t.Fatalf("key setup: %d %+v", code, setup)
	}
	if code := admin.do("PUT", "/full-backups/key", api.FullBackupKeySetupRequest{Passphrase: fbPass}, nil); code != 409 {
		t.Fatalf("second setup: %d", code)
	}

	// Export.
	var rec api.FullBackupFile
	if code := admin.do("POST", "/full-backups", api.FullBackupCreateRequest{Kind: "tenant", Encryption: "key", Destination: "download",
		Hint: ptr("Umzug Dezember")}, &rec); code != 202 {
		t.Fatalf("create: %d", code)
	}
	rec = fbWaitFile(t, admin, rec.Id)
	if rec.Status != api.FullBackupFileStatusOk || !rec.Downloadable || rec.Size == 0 || deref(rec.CheckStatus) != api.FullBackupFileCheckStatusOk {
		t.Fatalf("file: %+v", rec)
	}
	code, data := admin.fbRaw("GET", "/full-backups/files/"+rec.Id+"/download", nil, nil)
	if code != 200 || int64(len(data)) != rec.Size {
		t.Fatalf("download: %d %d", code, len(data))
	}
	bf, err := fullbackup.Open(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	head := string(bf.HeadRaw())
	for _, secret := range []string{"gitea", "kanzlei", "smtp-pass", "jan", "geheim", "Standard"} {
		if strings.Contains(head, secret) {
			t.Fatalf("head names %q: %s", secret, head)
		}
	}
	if !strings.Contains(head, "Umzug Dezember") {
		t.Fatal("hint missing in head")
	}
	if bytes.Contains(data, []byte("geheim-stack-1")) || bytes.Contains(data, []byte("wert-alt-1")) {
		t.Fatal("secret in plain text in the file")
	}
	var check api.FullBackupCheck
	if code := admin.do("POST", "/full-backups/files/"+rec.Id+"/check", nil, &check); code != 200 || !check.Ok || !check.OwnSigner {
		t.Fatalf("check: %d %+v", code, check)
	}
	// Test restore without changes.
	var tr api.FullBackupTestRestore
	if code := admin.do("POST", "/full-backups/files/"+rec.Id+"/test-restore", api.FullBackupSecretRequest{Secret: fbPass}, &tr); code != 200 ||
		!tr.Ok || tr.Summary.Same == 0 || tr.Summary.New != 0 || tr.Summary.Replace != 0 {
		t.Fatalf("test restore: %d %+v", code, tr.Summary)
	}

	// Change things here: the stack goes, the Tresor value changes, the
	// domain moves to another stack, the user is deleted, a new stack
	// exists only here.
	if code := admin.do("DELETE", "/stacks/"+fx.stackID+"?down=false", nil, nil); code != 204 {
		t.Fatalf("delete stack: %d", code)
	}
	if code := admin.do("PATCH", "/vault/"+fx.vaultID, api.VaultEntryInput{Value: ptr("wert-neu-2")}, nil); code != 200 {
		t.Fatalf("vault change: %d", code)
	}
	if got := e.h.fbVaultValue(t, fx.vaultID); got != "wert-neu-2" {
		t.Fatalf("vault value here: %q", got)
	}
	var other api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: "gitea-neu",
		Compose: "services:\n  app:\n    image: busybox:1.37\n"}, &other); code != 201 {
		t.Fatalf("other stack: %d", code)
	}
	if _, err := e.db.ExecContext(ctx, sqlFor(e.db, `UPDATE proxy_routes SET target_project = 'gitea-neu' WHERE id = ?`), fx.routeID); err != nil {
		t.Fatal(err)
	}
	var users []api.User
	admin.do("GET", "/users", nil, &users)
	for _, u := range users {
		if u.Username == fx.userName {
			if code := admin.do("DELETE", "/users/"+u.Id, nil, nil); code != 204 {
				t.Fatalf("delete user: %d", code)
			}
		}
	}

	// Import with preview.
	up := fbUpload(t, admin, data, "")
	var imp api.FullBackupImport
	if code := admin.do("POST", "/full-backups/imports", api.FullBackupImportRequest{UploadId: &up}, &imp); code != 201 {
		t.Fatalf("open: %d", code)
	}
	if imp.Head == nil || !imp.Head.ChecksumOk || !imp.Head.Complete || !imp.Head.Compatible || !deref(imp.Head.KeyIsOurs) || deref(imp.Unlocked) {
		t.Fatalf("head: %+v", imp.Head)
	}
	if code := admin.do("POST", "/full-backups/imports/"+imp.Id+"/unlock", api.FullBackupSecretRequest{Secret: "falsche passphrase!!"}, nil); code != 403 {
		t.Fatalf("wrong passphrase: %d", code)
	}
	if code := admin.do("POST", "/full-backups/imports/"+imp.Id+"/unlock", api.FullBackupSecretRequest{Secret: setup.RecoveryCode}, &imp); code != 200 {
		t.Fatalf("unlock with recovery code: %d", code)
	}
	p := imp.Plan
	if p == nil {
		t.Fatal("no plan")
	}
	if it := planItem(p, "stacks", fx.stackName); it == nil || it.Action != "new" {
		t.Fatalf("stack: %+v", it)
	}
	vi := planItem(p, "vault_entries", "smtp-pass")
	if vi == nil || vi.Action != "replace" || vi.Detail["secretsDiffer"] != true {
		t.Fatalf("vault item: %+v", vi)
	}
	raw, _ := json.Marshal(imp)
	if bytes.Contains(raw, []byte("wert-alt-1")) || bytes.Contains(raw, []byte("geheim-stack-1")) {
		t.Fatal("preview shows a secret value")
	}
	ri := planItem(p, "proxy_routes", "git.kanzlei-weber.test")
	if ri == nil || ri.Action != "conflict" || ri.Conflict == nil || deref(ri.Conflict.Owner) != "gitea-neu" {
		t.Fatalf("route: %+v", ri)
	}
	ui := planItem(p, "users", fx.userName)
	if ui == nil || ui.Action != "new" || !deref(ui.Notify) {
		t.Fatalf("user: %+v", ui)
	}
	if own := planItem(p, "users", "admin"); own == nil || own.Action != "skip" || deref(own.Reason) != "own_account" {
		t.Fatalf("own account: %+v", own)
	}
	if planItem(&api.FullBackupPlan{Items: p.OnlyHere}, "stacks", "gitea-neu") == nil {
		t.Fatalf("only here: %+v", p.OnlyHere)
	}
	if p.Summary.Open != 1 {
		t.Fatalf("open conflicts: %+v", p.Summary)
	}
	// Einspielen is refused while a conflict is open.
	if code := admin.do("POST", "/full-backups/imports/"+imp.Id+"/apply", nil, nil); code != 409 {
		t.Fatalf("apply with open conflict: %d", code)
	}
	// Mode copy previews copies.
	var cp api.FullBackupImport
	if code := admin.do("PUT", "/full-backups/imports/"+imp.Id+"/plan", api.FullBackupPlanSettings{Mode: "copy"}, &cp); code != 200 {
		t.Fatalf("plan copy: %d", code)
	}
	if it := planItem(cp.Plan, "vault_entries", "smtp-pass"); it == nil || it.Action != "copy" || deref(it.NewName) != "smtp-pass-kopie" {
		t.Fatalf("copy: %+v", it)
	}
	// Decide: the domain goes back to the stack of the file.
	res := map[string]struct {
		Choice api.FullBackupPlanSettingsResolutionsChoice `json:"choice"`
		Value  *string                                     `json:"value,omitempty"`
	}{ri.Id: {Choice: "file"}}
	settings := api.FullBackupPlanSettings{Mode: "replace", Resolutions: &res}
	if code := admin.do("PUT", "/full-backups/imports/"+imp.Id+"/plan", settings, &imp); code != 200 || imp.Plan.Summary.Open != 0 {
		t.Fatalf("plan: %d %+v", code, imp.Plan.Summary)
	}
	if code := admin.do("POST", "/full-backups/imports/"+imp.Id+"/apply", nil, &imp); code != 202 {
		t.Fatalf("apply: %d", code)
	}
	imp = fbWaitImport(t, admin, imp.Id)
	if imp.Status != api.FullBackupImportStatusDone || !deref(imp.Undoable) || imp.CheckpointId == nil {
		t.Fatalf("import: %s %s %+v\n%s", imp.Status, deref(imp.Error), imp.Steps, imp.Log)
	}
	if strings.Contains(imp.Log, "wert-alt-1") || strings.Contains(imp.Log, "geheim") {
		t.Fatal("secret in the protocol")
	}

	// The state of the file is back.
	stacks, _ := e.db.SelectRows(ctx, nil, "stacks", "name = ?", fx.stackName)
	if len(stacks) != 1 {
		t.Fatalf("stack back: %d", len(stacks))
	}
	var sv api.SecretValue
	if code := admin.do("POST", "/stacks/"+stacks[0].Str("id")+"/secrets/DB_PASSWORD/reveal", nil, &sv); code != 200 || sv.Value != "geheim-stack-1" {
		t.Fatalf("stack secret: %d %q", code, sv.Value)
	}
	if got := e.h.fbVaultValue(t, fx.vaultID); got != "wert-alt-1" {
		t.Fatalf("vault value after import: %q", got)
	}
	routes, _ := e.db.SelectRows(ctx, nil, "proxy_routes", "id = ?", fx.routeID)
	if len(routes) != 1 || routes[0].Str("target_project") != fx.stackName {
		t.Fatalf("route after import: %+v", routes)
	}
	jan := e.client()
	if code := jan.do("POST", "/auth/login", api.LoginRequest{Username: ptr(fx.userName), Password: "jans altes passwort 1"}, nil); code != 200 {
		t.Fatalf("restored user cannot sign in: %d", code)
	}
	if rows, _ := e.db.SelectRows(ctx, nil, "stacks", "name = ?", "gitea-neu"); len(rows) != 1 {
		t.Fatal("stack that exists only here was deleted")
	}
	// Audit log and notices.
	var events api.AuditPage
	admin.do("GET", "/audit?action=fullbackup.", nil, &events)
	seen := map[string]bool{}
	for _, ev := range events.Items {
		seen[ev.Action] = true
	}
	for _, a := range []string{"fullbackup.key.setup", "fullbackup.create", "fullbackup.check", "fullbackup.test_restore", "fullbackup.import",
		"fullbackup.download"} {
		if !seen[a] {
			t.Errorf("audit %s missing (%v)", a, seen)
		}
	}

	// Undo with one click.
	origID := imp.Id
	var undo api.FullBackupImport
	if code := admin.do("POST", "/full-backups/imports/"+origID+"/undo", nil, &undo); code != 202 || undo.Kind != api.FullBackupImportKindUndo {
		t.Fatalf("undo: %d", code)
	}
	undo = fbWaitImport(t, admin, undo.Id)
	if undo.Status != api.FullBackupImportStatusDone {
		t.Fatalf("undo: %s %s %+v\n%s", undo.Status, deref(undo.Error), undo.Steps, undo.Log)
	}
	if rows, _ := e.db.SelectRows(ctx, nil, "stacks", "name = ?", fx.stackName); len(rows) != 0 {
		t.Fatal("undo kept the imported stack")
	}
	if got := e.h.fbVaultValue(t, fx.vaultID); got != "wert-neu-2" {
		t.Fatalf("vault value after undo: %q", got)
	}
	routes, _ = e.db.SelectRows(ctx, nil, "proxy_routes", "id = ?", fx.routeID)
	if len(routes) != 1 || routes[0].Str("target_project") != "gitea-neu" {
		t.Fatalf("route after undo: %+v", routes)
	}
	if rows, _ := e.db.SelectRows(ctx, nil, "users", "username = ?", fx.userName); len(rows) != 0 {
		t.Fatal("undo kept the imported user")
	}
	var orig api.FullBackupImport
	admin.do("GET", "/full-backups/imports/"+origID, nil, &orig)
	if orig.Status != api.FullBackupImportStatusUndone || deref(orig.Undoable) {
		t.Fatalf("original import after undo: %s", orig.Status)
	}
	if code := admin.do("POST", "/full-backups/imports/"+origID+"/undo", nil, nil); code != 409 {
		t.Fatalf("second undo: %d", code)
	}

	// The same file on another server: secrets are sealed with its key.
	e2 := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	admin2 := e2.admin()
	up2 := fbUpload(t, admin2, data, "")
	var imp2 api.FullBackupImport
	if code := admin2.do("POST", "/full-backups/imports", api.FullBackupImportRequest{UploadId: &up2}, &imp2); code != 201 ||
		deref(imp2.Head.KeyIsOurs) {
		t.Fatalf("open on second server: %d", code)
	}
	if code := admin2.do("POST", "/full-backups/imports/"+imp2.Id+"/unlock", api.FullBackupSecretRequest{Secret: fbPass}, &imp2); code != 200 {
		t.Fatalf("unlock on second server: %d", code)
	}
	if code := admin2.do("POST", "/full-backups/imports/"+imp2.Id+"/apply", nil, &imp2); code != 202 {
		t.Fatalf("apply on second server: %d %+v", code, imp2.Plan.Summary)
	}
	imp2 = fbWaitImport(t, admin2, imp2.Id)
	if imp2.Status != api.FullBackupImportStatusDone {
		t.Fatalf("second server: %s %s\n%s", imp2.Status, deref(imp2.Error), imp2.Log)
	}
	if got := e2.h.fbVaultValue(t, fx.vaultID); got != "wert-alt-1" {
		t.Fatalf("vault on second server: %q", got)
	}
	stacks2, _ := e2.db.SelectRows(ctx, nil, "stacks", "name = ?", fx.stackName)
	if len(stacks2) != 1 {
		t.Fatal("stack missing on the second server")
	}
	if code := admin2.do("POST", "/stacks/"+stacks2[0].Str("id")+"/secrets/DB_PASSWORD/reveal", nil, &sv); code != 200 || sv.Value != "geheim-stack-1" {
		t.Fatalf("stack secret on second server: %d %q", code, sv.Value)
	}
}

func TestFullBackupRefusals(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	admin := e.admin()
	viewer := e.userWithRole(admin, "leser", "viewer")
	if code := viewer.do("POST", "/full-backups", api.FullBackupCreateRequest{Kind: "tenant", Encryption: "passphrase",
		Passphrase: ptr(fbPass), Destination: "download"}, nil); code != 403 {
		t.Fatalf("viewer export: %d", code)
	}
	if code := viewer.do("GET", "/full-backups?scope=server", nil, nil); code != 403 {
		t.Fatalf("viewer server scope: %d", code)
	}
	// A file with an own passphrase.
	var rec api.FullBackupFile
	if code := admin.do("POST", "/full-backups", api.FullBackupCreateRequest{Kind: "tenant", Encryption: "passphrase", Passphrase: ptr(fbPass),
		Destination: "download"}, &rec); code != 202 {
		t.Fatalf("create: %d", code)
	}
	rec = fbWaitFile(t, admin, rec.Id)
	_, data := admin.fbRaw("GET", "/full-backups/files/"+rec.Id+"/download", nil, nil)

	// A changed byte is noticed before anything is decrypted.
	bad := bytes.Clone(data)
	bad[len(bad)/2] ^= 0x01
	up := fbUpload(t, admin, bad, "")
	var imp api.FullBackupImport
	if code := admin.do("POST", "/full-backups/imports", api.FullBackupImportRequest{UploadId: &up}, &imp); code != 201 {
		t.Fatalf("open damaged: %d", code)
	}
	if imp.Head.ChecksumOk && imp.Head.Complete {
		t.Fatalf("damage not noticed: %+v", imp.Head)
	}
	if code := admin.do("POST", "/full-backups/imports/"+imp.Id+"/unlock", api.FullBackupSecretRequest{Secret: fbPass}, nil); code != 422 {
		t.Fatalf("unlock damaged: %d", code)
	}

	// A file from a newer CON10ER is refused with "update first".
	newer := fbRewriteVersion(t, data, "9.9.9")
	up = fbUpload(t, admin, newer, "")
	if code := admin.do("POST", "/full-backups/imports", api.FullBackupImportRequest{UploadId: &up}, &imp); code != 201 {
		t.Fatalf("open newer: %d", code)
	}
	if imp.Head.Compatible {
		t.Fatal("newer file marked compatible")
	}
	var er api.Error
	if code := admin.do("POST", "/full-backups/imports/"+imp.Id+"/unlock", api.FullBackupSecretRequest{Secret: fbPass}, &er); code != 409 ||
		er.Code != "needs_update" || !strings.Contains(er.Message, "Bitte zuerst CON10ER aktualisieren") {
		t.Fatalf("newer file: %d %+v", code, er)
	}

	// Tenant admins of another tenant may not import this tenant's file.
	if code := admin.do("POST", "/full-backups/imports", map[string]any{}, nil); code != 400 {
		t.Fatalf("empty import: %d", code)
	}
}

// fbRewriteVersion writes a copy of a file whose head names another
// CON10ER version (re-signing is not needed for the version check).
func fbRewriteVersion(t *testing.T, data []byte, v string) []byte {
	t.Helper()
	f, err := fullbackup.Open(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	head := f.HeadRaw()
	var m map[string]any
	_ = json.Unmarshal(head, &m)
	m["con10er"] = v
	nh, _ := json.Marshal(m)
	out := append([]byte("C10BACKUP\n"), byte(len(nh)>>24), byte(len(nh)>>16), byte(len(nh)>>8), byte(len(nh)))
	out = append(out, nh...)
	return append(out, data[len("C10BACKUP\n")+4+len(head):]...)
}

// TestFullBackupWithData puts a volume's data into the file and brings it
// back over the changed volume.
func TestFullBackupWithData(t *testing.T) {
	const helper = "nginx:alpine" // has tar and sh; avoids pulling the restic image in tests
	dc := dockerClient(t)
	if _, err := dc.ImageInspect(context.Background(), helper); err != nil {
		t.Skip("helper image " + helper + " not available")
	}
	e := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir(); o.BackupImage = helper })
	admin := e.admin()
	ctx := context.Background()
	project := "c10fbdata" + strings.ToLower(newShortID())
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: project,
		Compose: "services:\n  app:\n    image: busybox:1.37\n"}, &st); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	vol := project + "_data"
	if _, err := dc.VolumeCreate(ctx, client.VolumeCreateOptions{Name: vol, Labels: map[string]string{"com.docker.compose.project": project}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = dc.VolumeRemove(context.Background(), vol, client.VolumeRemoveOptions{Force: true}) })
	write := func(content string) {
		t.Helper()
		if err := e.h.fbHelper(ctx, e.envID, []backup.Mount{{Volume: true, Source: vol, Target: "/v"}}, nil, backup.RestoreCaps,
			[]string{"sh", "-c", "rm -rf /v/* && mkdir -p /v/sub && printf '" + content + "' > /v/sub/datei.txt"}, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		var b bytes.Buffer
		if err := e.h.fbHelper(ctx, e.envID, []backup.Mount{{Volume: true, Source: vol, Target: "/v", ReadOnly: true}}, nil, backup.ReadCaps,
			[]string{"sh", "-c", "cat /v/sub/datei.txt 2>/dev/null; ls /v"}, &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	write("original inhalt")

	var est api.FullBackupEstimate
	if code := admin.do("POST", "/full-backups/estimate", api.FullBackupCreateRequest{Kind: "partial", Stacks: &[]string{*st.Id}, WithData: ptr(true),
		Encryption: "passphrase", Destination: "download"}, &est); code != 200 || len(est.Volumes) != 1 || est.Volumes[0].Name != vol {
		t.Fatalf("estimate: %d %+v", code, est)
	}
	var rec api.FullBackupFile
	if code := admin.do("POST", "/full-backups", api.FullBackupCreateRequest{Kind: "partial", Stacks: &[]string{*st.Id}, WithData: ptr(true),
		Encryption: "passphrase", Passphrase: ptr("eigene passphrase umzug"), Destination: "download"}, &rec); code != 202 {
		t.Fatalf("create: %d", code)
	}
	rec = fbWaitFile(t, admin, rec.Id)
	if rec.Status != api.FullBackupFileStatusOk || !rec.WithData || rec.Summary.Volumes != 1 || !strings.Contains(rec.Summary.Description, project) {
		t.Fatalf("file: %+v", rec)
	}
	_, data := admin.fbRaw("GET", "/full-backups/files/"+rec.Id+"/download", nil, nil)
	if bytes.Contains(data, []byte("original inhalt")) {
		t.Fatal("volume data readable in the file")
	}
	write("kaputt")

	up := fbUpload(t, admin, data, "")
	var imp api.FullBackupImport
	admin.do("POST", "/full-backups/imports", api.FullBackupImportRequest{UploadId: &up}, &imp)
	if code := admin.do("POST", "/full-backups/imports/"+imp.Id+"/unlock", api.FullBackupSecretRequest{Secret: "eigene passphrase umzug"},
		&imp); code != 200 {
		t.Fatalf("unlock: %d", code)
	}
	if len(imp.Plan.Volumes) != 1 || imp.Plan.Volumes[0].Action != "conflict" || !imp.Plan.Volumes[0].Exists {
		t.Fatalf("volume plan: %+v", imp.Plan.Volumes)
	}
	res := map[string]struct {
		Choice api.FullBackupPlanSettingsResolutionsChoice `json:"choice"`
		Value  *string                                     `json:"value,omitempty"`
	}{imp.Plan.Volumes[0].Id: {Choice: "overwrite"}}
	if code := admin.do("PUT", "/full-backups/imports/"+imp.Id+"/plan", api.FullBackupPlanSettings{Mode: "replace", Resolutions: &res,
		StartStacks: ptr(false)}, &imp); code != 200 || imp.Plan.Summary.Open != 0 {
		t.Fatalf("plan: %d %+v", code, imp.Plan.Summary)
	}
	if code := admin.do("POST", "/full-backups/imports/"+imp.Id+"/apply", nil, &imp); code != 202 {
		t.Fatalf("apply: %d", code)
	}
	imp = fbWaitImport(t, admin, imp.Id)
	if imp.Status != api.FullBackupImportStatusDone {
		t.Fatalf("import: %s %s\n%s", imp.Status, deref(imp.Error), imp.Log)
	}
	if got := read(); !strings.Contains(got, "original inhalt") || strings.Contains(got, "kaputt") {
		t.Fatalf("volume after import: %q\n%s", got, imp.Log)
	}
}

// TestFullBackupServerRestore moves a whole server: server backup, fresh
// server, restore with the setup token, sign in with the old account.
func TestFullBackupServerRestore(t *testing.T) {
	e := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	admin := e.admin()
	fx := fbFill(t, e, admin)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := e.db.CreateTenant(ctx, store.Tenant{ID: "t-kanzlei", Name: "Kanzlei Weber", Slug: "kanzlei-weber", CreatedAt: now,
		UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	// Sign-in providers of the server and of a tenant with their links.
	for _, id := range []string{"", "t-kanzlei"} {
		idp := store.IdentityProvider{ID: "idp-" + id, TenantID: id, Name: "Firma", Kind: "oidc", Enabled: true, Config: `{"issuer":"https://idp.example.com","clientId":"c"}`,
			CreatedAt: now, UpdatedAt: now, SecretFields: []string{idpSecretField}}
		idp.Secrets = e.h.opts.Secrets.Seal([]byte(`{"secret":"client-secret"}`), idpAAD(idp.ID))
		if err := e.db.CreateIdentityProvider(ctx, idp); err != nil {
			t.Fatal(err)
		}
		u := store.User{ID: "ext-" + id, Username: "ext" + id, DisplayName: "x", Role: "viewer", AuthSource: store.AuthSourceExternal, TenantID: id, CreatedAt: now, UpdatedAt: now}
		if err := e.db.CreateExternalUser(ctx, u, store.UserIdentity{ID: "link-" + id, UserID: u.ID, ProviderID: idp.ID, ExternalID: "x|1", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.db.ExecContext(ctx, `UPDATE scan_policies SET rescan_hours = 72 WHERE id = 'default'`); err != nil {
		t.Fatal(err)
	}
	if code := admin.do("PUT", "/full-backups/key?scope=server", api.FullBackupKeySetupRequest{Passphrase: fbPass}, nil); code != 200 {
		t.Fatalf("server key: %d", code)
	}
	var ov api.FullBackupOverview
	if code := admin.do("GET", "/full-backups?scope=server", nil, &ov); code != 200 || !ov.Key.Configured || ov.Server == nil {
		t.Fatalf("server overview: %d", code)
	}
	var rec api.FullBackupFile
	if code := admin.do("POST", "/full-backups?scope=server", api.FullBackupCreateRequest{Kind: "server", Encryption: "key",
		Destination: "download"}, &rec); code != 202 {
		t.Fatalf("server backup: %d", code)
	}
	rec = fbWaitFile(t, admin, rec.Id)
	if rec.Status != api.FullBackupFileStatusOk || deref(rec.Summary.Tenants) != 2 {
		t.Fatalf("server file: %+v", rec)
	}
	_, data := admin.fbRaw("GET", "/full-backups/files/"+rec.Id+"/download", nil, nil)
	var tenants []api.FullBackupTenantStatus
	if code := admin.do("GET", "/full-backups/tenants", nil, &tenants); code != 200 || len(tenants) != 2 {
		t.Fatalf("tenant status: %d %d", code, len(tenants))
	}

	// A fresh server.
	e2 := newEnvWith(t, func(o *Options) { o.DataDir = t.TempDir() })
	c := e2.client()
	hdr := map[string]string{"X-Setup-Token": e2.token, "Content-Type": "application/octet-stream"}
	if code, _ := c.fbRaw("POST", "/setup/restore/upload", bytes.NewReader(data), map[string]string{"X-Setup-Token": "falsch"}); code != 403 {
		t.Fatalf("upload with wrong token: %d", code)
	}
	code, b := c.fbRaw("POST", "/setup/restore/upload", bytes.NewReader(data), hdr)
	if code != 201 {
		t.Fatalf("setup upload: %d %s", code, b)
	}
	var upl struct {
		UploadID string `json:"uploadId"`
	}
	_ = json.Unmarshal(b, &upl)
	call := func(method, path string, body any, out any) int {
		t.Helper()
		var rd io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		}
		code, b := c.fbRaw(method, path, rd, map[string]string{"X-Setup-Token": e2.token, "Content-Type": "application/json"})
		if out != nil && len(b) > 0 {
			_ = json.Unmarshal(b, out)
		}
		return code
	}
	var imp api.FullBackupImport
	if code := call("POST", "/setup/restore", map[string]string{"uploadId": upl.UploadID}, &imp); code != 201 || imp.Head == nil ||
		imp.Head.Kind != "server" {
		t.Fatalf("open: %d %+v", code, imp.Head)
	}
	if code := call("POST", "/setup/restore/"+imp.Id+"/unlock", map[string]string{"secret": fbPass}, &imp); code != 200 || imp.Content == nil ||
		len(imp.Content.Sections) != 2 {
		t.Fatalf("unlock: %d", code)
	}
	if code := call("POST", "/setup/restore/"+imp.Id+"/apply", map[string]any{"restoreData": false}, &imp); code != 202 {
		t.Fatalf("apply: %d", code)
	}
	for range 300 {
		call("GET", "/setup/restore/"+imp.Id, nil, &imp)
		if imp.Status != api.FullBackupImportStatusRunning && imp.Status != api.FullBackupImportStatusPreview {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if imp.Status != api.FullBackupImportStatusDone {
		t.Fatalf("restore: %s %s\n%s", imp.Status, deref(imp.Error), imp.Log)
	}
	// The old accounts sign in; the setup is over.
	if code := c.do("POST", "/auth/login", api.LoginRequest{Username: ptr("admin"), Password: "admin password 1"}, nil); code != 200 {
		t.Fatalf("admin of the old server: %d", code)
	}
	if code := c.do("POST", "/auth/login", api.LoginRequest{Username: ptr(fx.userName), Password: "jans altes passwort 1"}, nil); code != 200 {
		t.Fatalf("user of the old server: %d", code)
	}
	var st api.AuthStatus
	e2.client().do("GET", "/auth/status", nil, &st)
	if st.SetupRequired {
		t.Fatal("setup still required")
	}
	for _, id := range []string{"", "t-kanzlei"} {
		idp, err := e2.db.GetTenantIdentityProvider(ctx, id, "idp-"+id)
		if err != nil {
			t.Fatalf("provider of tenant %q after restore: %v", id, err)
		}
		if sec, err := e2.h.idpSecret(idp); err != nil || sec != "client-secret" {
			t.Errorf("secret of tenant %q after restore: %q %v", id, sec, err)
		}
		if l, err := e2.db.GetIdentityByExternal(ctx, idp.ID, "x|1"); err != nil || l.UserID != "ext-"+id {
			t.Errorf("link of tenant %q after restore: %+v %v", id, l, err)
		}
	}
	// It exists on every server; the one of the file wins.
	if rows, err := e2.db.SelectRows(ctx, nil, "scan_policies", "id = 'default'"); err != nil || len(rows) != 1 || rows[0]["rescan_hours"] != int64(72) {
		t.Errorf("default scan policy after restore: %+v %v", rows, err)
	}
	if _, err := e2.db.GetTenant(ctx, "t-kanzlei"); err != nil {
		t.Fatalf("tenant missing: %v", err)
	}
	if rows, _ := e2.db.SelectRows(ctx, nil, "stacks", "name = ?", fx.stackName); len(rows) != 1 {
		t.Fatal("stack missing after restore")
	}
	if got := e2.h.fbVaultValue(t, fx.vaultID); got != "wert-alt-1" {
		t.Fatalf("vault after restore: %q", got)
	}
	rep := deref(imp.Report)
	if _, ok := rep["dns"]; !ok {
		t.Fatalf("report without DNS list: %v", rep)
	}
	// A second restore is refused.
	if code := call("POST", "/setup/restore", map[string]string{"uploadId": upl.UploadID}, nil); code != 403 && code != 409 {
		t.Fatalf("second restore: %d", code)
	}
}
