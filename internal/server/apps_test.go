package server

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/catalog"
	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/appcatalog"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/domains"
	"github.com/callmetechie/con10er/internal/license"
	"github.com/callmetechie/con10er/internal/store"
)

// testCatalogKey is the test key of internal/appcatalog/testdata (never
// trusted outside tests).
func testCatalogKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	raw, err := os.ReadFile("../appcatalog/testdata/test-catalog.key")
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return k.(ed25519.PrivateKey)
}

const echoTemplate = `id: echo
name: Echo
description: {de: Testdienst, en: Test service}
category: web
icon: {text: EC, color: blue}
version: %VERSION%
appVersion: "%APP%"
stackName: echo
parameters:
  - name: GREETING
    type: string
    label: {de: Gruß, en: Greeting}
    default: hallo
    required: true
  - name: TOKEN
    type: password
    showOnce: true
  - name: WEB_PORT
    type: hostport
    service: app
    port: 8080
  - name: APP_DOMAIN
    type: string
    from: domain
%EXTRA%domain:
  routes: [{service: app, port: 8080, login: recommended}]
backup:
  volumes: [DATA]
  hooks: [{service: app, when: before, command: [sh, -c, "echo dump"]}]
  retention: {daily: 7, weekly: 4}
`

const echoCompose = `services:
  app:
    image: busybox:1.37
    command: ["sh", "-c", "sleep 3600"]
# @if WEB_PORT
    ports:
      - "127.0.0.1:${WEB_PORT}:8080"
# @endif
    volumes:
      - ${DATA}:/data
    environment:
      GREETING: ${GREETING}
      TOKEN: ${TOKEN}
%EXTRAENV%volumes:
  data:
`

// echoCatalog builds a signed test catalog with the Echo app in a version.
func echoCatalog(t *testing.T, version, app string, extra bool) map[string][]byte {
	t.Helper()
	tpl := strings.NewReplacer("%VERSION%", version, "%APP%", app).Replace(echoTemplate)
	comp := echoCompose
	params := `  - name: DATA
    type: volume
    default: data
`
	if extra {
		params += `  - name: NEW_KEY
    type: password
    generate: {length: 16}
`
		comp = strings.Replace(comp, "%EXTRAENV%", "      NEW_KEY: ${NEW_KEY}\n      MODE: \"v2\"\n", 1)
	} else {
		comp = strings.Replace(comp, "%EXTRAENV%", "", 1)
	}
	// The extra parameters close the parameter list.
	tpl = strings.Replace(tpl, "%EXTRA%", params, 1)
	files := map[string][]byte{
		"catalog.yaml":            []byte("name: Test-Katalog\nversion: \"" + version + "\"\n"),
		"apps/echo/template.yaml": []byte(tpl),
		"apps/echo/compose.yaml":  []byte(comp),
	}
	m := appcatalog.BuildManifest(files)
	files[appcatalog.ManifestFile] = m
	files[appcatalog.SignatureFile] = appcatalog.Sign(testCatalogKey(t), m)
	return files
}

func newAppsEnv(t *testing.T, files map[string][]byte, mod func(*Options)) *env {
	pub := testCatalogKey(t).Public().(ed25519.PublicKey)
	return newEnvWith(t, func(o *Options) {
		o.Apps = AppOptions{Files: files, Keys: []ed25519.PublicKey{pub}, Interval: -1}
		o.GitAllowFile = true
		if mod != nil {
			mod(o)
		}
	})
}

// officialFiles is the embedded catalog signed again with the test key:
// the official signature is checked in internal/appcatalog
// (TestOfficialCatalogSignature), these tests check the server.
func officialFiles(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := appcatalog.ReadFS(catalog.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	delete(files, appcatalog.ManifestFile)
	delete(files, appcatalog.SignatureFile)
	m := appcatalog.BuildManifest(files)
	files[appcatalog.ManifestFile] = m
	files[appcatalog.SignatureFile] = appcatalog.Sign(testCatalogKey(t), m)
	return files
}

// TestAppsOfficialCatalog: the embedded catalog lists its 40 apps with
// logos, a preview renders and refuses values that try to change the file.
func TestAppsOfficialCatalog(t *testing.T) {
	e := newAppsEnv(t, officialFiles(t), nil)
	admin := e.admin()
	var list api.AppList
	if code := admin.do("GET", "/apps", nil, &list); code != 200 || len(list.Apps) != 40 || list.Apps[0].Id != "nextcloud" || !list.Apps[0].Signed {
		t.Fatalf("apps: %d %+v", code, list)
	}
	if !slices.Contains(list.Categories, "communication") {
		t.Fatalf("categories: %v", list.Categories)
	}
	logo := list.Apps[0].Icon.LogoUrl
	if logo == nil || !strings.HasPrefix(*logo, "/api/v1/apps/nextcloud/logo?v=") {
		t.Fatalf("logo url: %v", logo)
	}
	code, hdr, body := admin.raw("GET", strings.TrimPrefix(*logo, "/api/v1"), "", nil, nil)
	if code != 200 || hdr.Get("Content-Type") != "image/svg+xml" || !strings.Contains(hdr.Get("Cache-Control"), "max-age") ||
		!strings.Contains(hdr.Get("Content-Security-Policy"), "default-src 'none'") || appcatalog.CheckSVG(body) != nil {
		t.Fatalf("logo: %d %v %.80s", code, hdr, body)
	}
	if code, _, _ := e.client().raw("GET", strings.TrimPrefix(*logo, "/api/v1"), "", nil, nil); code != 401 {
		t.Fatalf("logo without login: %d", code)
	}
	if code := admin.do("GET", "/apps/nope/logo", nil, nil); code != 404 {
		t.Fatalf("logo of unknown app: %d", code)
	}
	if code := admin.do("GET", "/apps?category=databases", nil, &list); code != 200 || len(list.Apps) != 3 {
		t.Fatalf("databases: %+v", list.Apps)
	}
	if code := admin.do("GET", "/apps?q=Fotos", nil, &list); code != 200 || len(list.Apps) != 1 || list.Apps[0].Id != "immich" {
		t.Fatalf("search: %+v", list.Apps)
	}
	// Keywords are searched as well.
	if code := admin.do("GET", "/apps?q=werbeblocker", nil, &list); code != 200 || len(list.Apps) != 2 {
		t.Fatalf("keyword search: %+v", list.Apps)
	}
	var d api.AppDetail
	if code := admin.do("GET", "/apps/paperless-ngx", nil, &d); code != 200 || d.StackName != "paperless" || len(d.BackupHooks) != 1 {
		t.Fatalf("detail: %d %+v", code, d)
	}
	for _, p := range d.Parameters {
		if p.Name == "PAPERLESS_URL" {
			t.Fatal("computed parameter in the form")
		}
	}
	var srcs api.AppCatalogSourceList
	if code := admin.do("GET", "/app-catalogs", nil, &srcs); code != 200 || len(srcs.Sources) != 1 ||
		srcs.Sources[0].Signature != api.AppCatalogSourceSignatureSigned || srcs.Sources[0].AppCount != 40 {
		t.Fatalf("sources: %d %+v", code, srcs)
	}
	if testCompose(t) == nil {
		return
	}
	var pv api.AppInstallPreview
	in := api.AppInstallInput{EnvironmentId: e.envID, StackName: "akten", Values: &map[string]string{"PAPERLESS_ADMIN_MAIL": "it@example.de"}}
	if code := admin.do("POST", "/apps/paperless-ngx/preview", in, &pv); code != 200 || !pv.Valid || len(pv.Services) != 3 ||
		len(pv.Secrets) != 3 || len(pv.Volumes) != 4 || pv.Validation == nil || !pv.Validation.Valid {
		t.Fatalf("preview: %d %+v", code, pv)
	}
	if !strings.Contains(pv.Env, "PAPERLESS_ADMIN_MAIL='it@example.de'") || strings.Contains(pv.Env, "PAPERLESS_SECRET_KEY") {
		t.Fatalf("env: %s", pv.Env)
	}
	for _, bad := range []map[string]string{
		{"PAPERLESS_TIME_ZONE": "Europe/Berlin'\nEVIL='1"},
		{"PAPERLESS_CONSUME": "/:/host"},
		{"WEB_PORT": "80:80\n    privileged: true"},
		{"NOPE": "x"},
	} {
		in.Values = &bad
		pv = api.AppInstallPreview{}
		if code := admin.do("POST", "/apps/paperless-ngx/preview", in, &pv); code != 200 || pv.Valid || len(pv.Problems) == 0 {
			t.Fatalf("bad values %v: %d %+v", bad, code, pv.Problems)
		}
		if code := admin.do("POST", "/apps/paperless-ngx/install", in, nil); code != 422 {
			t.Fatalf("install with bad values %v: %d", bad, code)
		}
	}
}

// TestAppsSignature: an official catalog that does not verify is not used.
func TestAppsSignature(t *testing.T) {
	files := echoCatalog(t, "1", "1.0.0", false)
	files["apps/echo/compose.yaml"] = []byte(strings.Replace(string(files["apps/echo/compose.yaml"]), "busybox", "evil", 1))
	e := newAppsEnv(t, files, nil)
	admin := e.admin()
	var list api.AppList
	if code := admin.do("GET", "/apps", nil, &list); code != 200 || len(list.Apps) != 0 {
		t.Fatalf("tampered catalog used: %+v", list)
	}
	var srcs api.AppCatalogSourceList
	admin.do("GET", "/app-catalogs", nil, &srcs)
	if s := srcs.Sources[0]; s.LastError == nil || s.AppCount != 0 {
		t.Fatalf("official: %+v", s)
	}
}

// TestAppInstallAndUpdate installs an app as a stack (secrets, revision,
// backup policy), offers the next template version and applies it.
func TestAppInstallAndUpdate(t *testing.T) {
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	dockerClient(t)
	e := newAppsEnv(t, echoCatalog(t, "1", "1.0.0", false), nil)
	admin := e.admin()
	viewer := e.userWithRole(admin, "appviewer", auth.RoleViewer)
	name := "c10apptest"
	t.Cleanup(func() {
		var list []api.StackSummary
		admin.do("GET", "/environments/"+e.envID+"/stacks", nil, &list)
		for _, s := range list {
			if s.Id != nil && s.Name == name {
				admin.do("DELETE", "/stacks/"+*s.Id+"?down=true&volumes=true", nil, nil)
			}
		}
	})
	now := time.Now().UTC()
	repo := store.BackupRepository{ID: "repo-apps", Name: "lokal", Kind: "local", Config: `{"path":"/srv/backup"}`, EnvironmentID: e.envID,
		InitializedAt: &now, CreatedAt: now, UpdatedAt: now}
	if err := e.db.CreateBackupRepository(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	in := api.AppInstallInput{EnvironmentId: e.envID, StackName: name, Values: &map[string]string{"GREETING": "moin"},
		BackupRepositoryId: ptr(repo.ID)}
	if code := viewer.do("POST", "/apps/echo/install", in, nil); code != 403 {
		t.Fatalf("viewer installs: %d", code)
	}
	var res api.AppInstallResult
	if code := admin.do("POST", "/apps/echo/install", in, &res); code != 201 || res.Operation == nil || len(res.ShownSecrets) != 1 ||
		res.ShownSecrets[0].Name != "TOKEN" || len(res.ShownSecrets[0].Value) != 32 || res.BackupPolicyId == nil {
		t.Fatalf("install: %d %+v", code, res)
	}
	if op := waitOp(t, admin, res.StackId, *res.Operation); op.Status != api.StackOperationStatusSucceeded {
		t.Fatalf("deploy: %+v", op)
	}
	if code := admin.do("POST", "/apps/echo/install", in, nil); code != 409 {
		t.Fatalf("second install with the same name: %d", code)
	}
	var st api.StackDetail
	admin.do("GET", "/stacks/"+res.StackId, nil, &st)
	if st.ActiveRevision == nil || *st.ActiveRevision != 1 || !strings.Contains(st.Draft.Env, "GREETING='moin'") ||
		strings.Contains(st.Draft.Env, "TOKEN") || !slices.Contains(st.SecretNames, "TOKEN") {
		t.Fatalf("stack: %+v", st)
	}
	var pol api.BackupPolicy
	if code := admin.do("GET", "/backup-policies/"+*res.BackupPolicyId, nil, &pol); code != 200 || len(pol.Hooks) != 1 ||
		pol.Hooks[0].Container != name+"-app-1" || pol.Schedules == nil || len(*pol.Schedules) != 1 {
		t.Fatalf("policy: %d %+v", code, pol)
	}
	var sa api.StackApp
	if code := admin.do("GET", "/stacks/"+res.StackId+"/app", nil, &sa); code != 200 || sa.AppId != "echo" || sa.Update != nil {
		t.Fatalf("stack app: %d %+v", code, sa)
	}
	var list api.AppList
	admin.do("GET", "/apps", nil, &list)
	if len(list.Apps) != 1 || list.Apps[0].Installed != 1 {
		t.Fatalf("installed count: %+v", list)
	}

	// Version 2 of the template: an update with a new secret.
	c2, err := appcatalog.Load(echoCatalog(t, "2", "1.1.0", true), appcatalog.Options{Keys: e.h.appKeys(), RequireSignature: true})
	if err != nil {
		t.Fatal(err)
	}
	e.h.apps.mu.Lock()
	e.h.apps.official = c2
	e.h.apps.mu.Unlock()
	var ups api.AppUpdateList
	if code := admin.do("GET", "/app-updates", nil, &ups); code != 200 || len(ups.Updates) != 1 || ups.Updates[0].ToVersion != "1.1.0" ||
		ups.Updates[0].FromVersion != "1.0.0" {
		t.Fatalf("updates: %d %+v", code, ups)
	}
	sa = api.StackApp{}
	admin.do("GET", "/stacks/"+res.StackId+"/app", nil, &sa)
	if sa.Update == nil || !strings.Contains(sa.Update.NewCompose, "NEW_KEY") || strings.Contains(sa.Update.CurrentCompose, "NEW_KEY") ||
		sa.Update.Edited || !slices.Equal(sa.Update.NewSecrets, []string{"NEW_KEY"}) || !strings.Contains(sa.Update.NewEnv, "GREETING='moin'") {
		t.Fatalf("update preview: %+v", sa.Update)
	}
	var ur api.StackAppUpdateResult
	if code := admin.do("POST", "/stacks/"+res.StackId+"/app/update", api.StackAppUpdateInput{}, &ur); code != 200 || ur.Operation == nil {
		t.Fatalf("update: %d %+v", code, ur)
	}
	if op := waitOp(t, admin, res.StackId, *ur.Operation); op.Status != api.StackOperationStatusSucceeded {
		t.Fatalf("update deploy: %+v", op)
	}
	st = api.StackDetail{}
	admin.do("GET", "/stacks/"+res.StackId, nil, &st)
	if *st.ActiveRevision != 2 || !slices.Contains(st.SecretNames, "NEW_KEY") || !slices.Contains(st.SecretNames, "TOKEN") {
		t.Fatalf("after update: %+v", st)
	}
	ups = api.AppUpdateList{}
	admin.do("GET", "/app-updates", nil, &ups)
	if len(ups.Updates) != 0 {
		t.Fatalf("still an update: %+v", ups)
	}
}

// TestAppInstallFourEyes: with the deploy rule on, the installation
// creates the stack and files the deploy for approval.
func TestAppInstallFourEyes(t *testing.T) {
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	e := newAppsEnv(t, echoCatalog(t, "1", "1.0.0", false), nil)
	admin := e.admin()
	if code := admin.do("PUT", "/approval-rules/deploy", api.ApprovalRuleInput{Enabled: true}, nil); code != 200 {
		t.Fatalf("rule: %d", code)
	}
	var res api.AppInstallResult
	in := api.AppInstallInput{EnvironmentId: e.envID, StackName: "c10fourapp"}
	if code := admin.do("POST", "/apps/echo/install", in, &res); code != 201 || res.Operation != nil || res.ApprovalId == nil {
		t.Fatalf("install: %d %+v", code, res)
	}
	var a api.ApprovalRequest
	if code := admin.do("GET", "/approvals/"+*res.ApprovalId, nil, &a); code != 200 || a.Steps[0].Tool != toolFourEyesDeploy {
		t.Fatalf("approval: %d %+v", code, a)
	}
	// Without deploy the stack stays a draft and nothing is filed.
	in.StackName, in.Deploy = "c10draftapp", ptr(false)
	res = api.AppInstallResult{}
	if code := admin.do("POST", "/apps/echo/install", in, &res); code != 201 || res.Operation != nil || res.ApprovalId != nil {
		t.Fatalf("draft: %d %+v", code, res)
	}
}

// TestAppCatalogSources: catalogs from Git belong to one tenant, need the
// licence and show whether they are signed.
func TestAppCatalogSources(t *testing.T) {
	f := newTenantFixture(t)
	f.e.h.opts.GitAllowFile = true
	f.e.h.opts.Apps.Keys = nil
	repo := newTestRepo(t)
	unsigned := echoCatalog(t, "1", "1.0.0", false)
	delete(unsigned, appcatalog.SignatureFile)
	delete(unsigned, appcatalog.ManifestFile)
	files := map[string]string{}
	for p, b := range unsigned {
		files["apps-catalog/"+p] = string(b)
	}
	repo.commit("Katalog", files)

	var src api.AppCatalogSource
	in := api.AppCatalogSourceInput{Name: "Kanzlei-Katalog", Url: repo.url(), Path: ptr("apps-catalog")}
	if code := f.adminA.do("POST", "/app-catalogs", in, &src); code != 201 || src.Signature != api.AppCatalogSourceSignatureUnsigned ||
		src.AppCount != 1 || src.LastError != nil {
		t.Fatalf("create: %d %+v", code, src)
	}
	var list api.AppList
	f.adminA.do("GET", "/apps?sourceId="+src.Id, nil, &list)
	if len(list.Apps) != 1 || list.Apps[0].Signed || list.Apps[0].SourceName != "Kanzlei-Katalog" {
		t.Fatalf("A apps: %+v", list)
	}
	// Tenant B sees neither the source nor its apps.
	var srcs api.AppCatalogSourceList
	f.adminB.do("GET", "/app-catalogs", nil, &srcs)
	if len(srcs.Sources) != 1 || srcs.Sources[0].Id != officialSource {
		t.Fatalf("B sources: %+v", srcs.Sources)
	}
	list = api.AppList{}
	f.adminB.do("GET", "/apps?sourceId="+src.Id, nil, &list)
	if len(list.Apps) != 0 {
		t.Fatalf("B sees A's apps: %+v", list)
	}
	if code := f.adminB.do("GET", "/apps/echo?sourceId="+src.Id, nil, nil); code != 404 {
		t.Fatalf("B gets A's app: %d", code)
	}
	for _, m := range []string{"POST /refresh", "DELETE ", "PUT "} {
		method, suffix, _ := strings.Cut(m, " ")
		if code := f.adminB.do(method, "/app-catalogs/"+src.Id+suffix, in, nil); code != 404 {
			t.Fatalf("B %s A's source: %d", m, code)
		}
	}
	var cred api.GitCredential
	if code := f.adminA.do("POST", "/git-credentials", api.CreateGitCredentialRequest{Name: "a", Kind: api.GitCredentialKindHttps,
		Secret: ptr("token-of-a")}, &cred); code != 201 {
		t.Fatalf("credential: %d", code)
	}
	if code := f.adminB.do("POST", "/app-catalogs", api.AppCatalogSourceInput{Name: "x", Url: repo.url(), CredentialId: ptr(cred.Id)}, nil); code != 400 {
		t.Fatalf("B uses A's credential: %d", code)
	}

	// With a key the catalog must be signed with it.
	pub := testCatalogKey(t).Public().(ed25519.PublicKey)
	in.PublicKey = ptr(appcatalog.FormatPublicKey(pub))
	if code := f.adminA.do("PUT", "/app-catalogs/"+src.Id, in, &src); code != 200 || src.Signature != api.AppCatalogSourceSignatureInvalid ||
		src.LastError == nil {
		t.Fatalf("unsigned with key: %d %+v", code, src)
	}
	signed := echoCatalog(t, "1", "1.0.0", false)
	files = map[string]string{}
	for p, b := range signed {
		files["apps-catalog/"+p] = string(b)
	}
	repo.commit("signiert", files)
	srcID := src.Id
	src = api.AppCatalogSource{}
	if code := f.adminA.do("POST", "/app-catalogs/"+srcID+"/refresh", nil, &src); code != 200 ||
		src.Signature != api.AppCatalogSourceSignatureSigned || src.LastError != nil || src.KeyId == nil {
		t.Fatalf("signed: %d %+v %s", code, src, deref(src.LastError))
	}
	repo.commit("manipuliert", map[string]string{"apps-catalog/apps/echo/compose.yaml": "services: {app: {image: evil}}\n"})
	src = api.AppCatalogSource{}
	if code := f.adminA.do("POST", "/app-catalogs/"+srcID+"/refresh", nil, &src); code != 200 ||
		src.Signature != api.AppCatalogSourceSignatureInvalid || src.LastError == nil {
		t.Fatalf("tampered: %d %+v", code, src)
	}
	// The last good version stays usable.
	var d api.AppDetail
	if code := f.adminA.do("GET", "/apps/echo?sourceId="+src.Id, nil, &d); code != 200 || strings.Contains(d.Compose, "evil") || !d.Signed {
		t.Fatalf("after tampering: %d %+v", code, d)
	}
	if code := f.adminA.do("DELETE", "/app-catalogs/"+src.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if _, err := f.e.db.GetAppCatalogSource(store.Unscoped(t.Context()), src.Id); err == nil {
		t.Fatal("source still there")
	}
}

// TestAppCatalogSourcesLicence: Community has no catalogs from Git.
func TestAppCatalogSourcesLicence(t *testing.T) {
	e := newEnvWith(t, func(o *Options) {
		o.License = LicenseOptions{Limits: license.Community(), NoLoop: true}
		o.Apps.Interval = -1
	})
	admin := e.admin()
	var er api.Error
	if code := admin.do("POST", "/app-catalogs", api.AppCatalogSourceInput{Name: "x", Url: "https://git.example.de/apps.git"}, &er); code != 403 ||
		er.Code != "license_required" {
		t.Fatalf("community: %d %+v", code, er)
	}
	var srcs api.AppCatalogSourceList
	if code := admin.do("GET", "/app-catalogs", nil, &srcs); code != 200 || srcs.GitAllowed {
		t.Fatalf("git allowed on community: %+v", srcs)
	}
	viewer := e.userWithRole(admin, "v", auth.RoleViewer)
	if code := viewer.do("POST", "/app-catalogs/official/refresh", nil, nil); code != 403 {
		t.Fatalf("viewer refreshes: %d", code)
	}
}

// TestTemplateChoicesOptionalService: a route to a service that an @if
// block dropped (Element of the Matrix template) is left out.
func TestTemplateChoicesOptionalService(t *testing.T) {
	files, err := appcatalog.ReadFS(catalog.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	c, err := appcatalog.Load(files, appcatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	tpl, ok := c.App("matrix-synapse")
	if !ok {
		t.Fatal("matrix-synapse missing")
	}
	for _, element := range []string{"true", "false"} {
		out, err := tpl.Render(appcatalog.Input{Stack: "matrix", Domain: "matrix.example.de", Values: map[string]string{"ELEMENT": element}})
		if err != nil {
			t.Fatal(err)
		}
		svcs, err := domains.ParseServices(out.Compose, out.Env)
		if err != nil {
			t.Fatal(err)
		}
		cs := templateChoices(tpl, nil, false, svcs)
		has := slices.ContainsFunc(cs, func(c savedChoice) bool { return c.Service == "element" })
		if has != (element == "true") {
			t.Errorf("ELEMENT=%s: choices %+v", element, cs)
		}
		if _, err := effectiveChoices(domains.Propose(svcs, domains.Options{}), nil, cs); err != nil {
			t.Errorf("ELEMENT=%s: %v", element, err)
		}
	}
}
