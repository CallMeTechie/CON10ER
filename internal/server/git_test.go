package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/webhook"
)

// testRepo is a local repository served via file://.
type testRepo struct {
	t   *testing.T
	dir string
	wt  *git.Worktree
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	dir := t.TempDir()
	repo, err := git.PlainInitWithOptions(dir, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	return &testRepo{t: t, dir: dir, wt: wt}
}

func (r *testRepo) url() string { return "file://" + r.dir }

// commit writes files (path → content) and commits them.
func (r *testRepo) commit(msg string, files map[string]string) string {
	r.t.Helper()
	for p, c := range files {
		full := filepath.Join(r.dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	if _, err := r.wt.Add("."); err != nil {
		r.t.Fatal(err)
	}
	h, err := r.wt.Commit(msg, &git.CommitOptions{Author: &object.Signature{Name: "Tester", Email: "t@example.invalid", When: time.Now()}})
	if err != nil {
		r.t.Fatal(err)
	}
	return h.String()
}

func newGitEnv(t *testing.T) *env {
	return newEnvWith(t, func(o *Options) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		o.Background, o.GitPolling, o.GitPollTick, o.GitAllowFile = ctx, true, 100*time.Millisecond, true
	})
}

// waitStackIdle waits until no operation of the stack runs any more (an
// asynchronous deploy would otherwise create containers after the cleanup).
func waitStackIdle(c *cl, id string) {
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		var d struct {
			Busy bool `json:"busy"`
		}
		if c.do("GET", "/stacks/"+id, nil, &d) != 200 || !d.Busy {
			return
		}
	}
}

// removeComposeProject force-removes the containers of a test compose project.
// A deploy started asynchronously (webhook, poll, deploy after merge) may still
// create containers after the test's DELETE, so it keeps looking until none
// has appeared for a few seconds.
func removeComposeProject(dc *client.Client, name string) {
	quiet := 0
	for deadline := time.Now().Add(30 * time.Second); quiet < 3 && time.Now().Before(deadline); {
		res, err := dc.ContainerList(context.Background(), client.ContainerListOptions{All: true,
			Filters: client.Filters{}.Add("label", docker.ComposeProjectLabel+"="+name)})
		if err != nil {
			return
		}
		if len(res.Items) == 0 {
			quiet++
		} else {
			quiet = 0
			for _, c := range res.Items {
				_, _ = dc.ContainerRemove(context.Background(), c.ID, client.ContainerRemoveOptions{Force: true})
			}
		}
		time.Sleep(time.Second)
	}
}

func uniqueName(prefix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// hook posts a webhook delivery and returns the status and decoded body.
func (e *env) hook(stackID string, body []byte, hdr http.Header) (int, map[string]string) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+"/hooks/git/"+stackID, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header[k] = v
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := map[string]string{}
	data, _ := io.ReadAll(res.Body)
	_ = json.Unmarshal(data, &out)
	return res.StatusCode, out
}

func genericHeaders(secret string, body []byte, delivery string) http.Header {
	ts, sig := webhook.SignGeneric([]byte(secret), body, time.Now())
	h := http.Header{}
	h.Set("X-Con10er-Timestamp", ts)
	h.Set("X-Con10er-Signature", sig)
	if delivery != "" {
		h.Set("X-Con10er-Delivery", delivery)
	}
	return h
}

func getGit(t *testing.T, c *cl, stackID string) api.StackGit {
	t.Helper()
	var g api.StackGit
	if code := c.do("GET", "/stacks/"+stackID+"/git", nil, &g); code != 200 {
		t.Fatalf("get git: %d", code)
	}
	return g
}

func getStack(t *testing.T, c *cl, stackID string) api.StackDetail {
	t.Helper()
	var s api.StackDetail
	if code := c.do("GET", "/stacks/"+stackID, nil, &s); code != 200 {
		t.Fatalf("get stack: %d", code)
	}
	return s
}

func waitGit(t *testing.T, c *cl, stackID string, cond func(api.StackGit) bool) api.StackGit {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var g api.StackGit
		if code := c.do("GET", "/stacks/"+stackID+"/git", nil, &g); code != 200 {
			t.Fatalf("get git: %d", code)
		}
		if cond(g) {
			return g
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not reached: %+v", g)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestGitCredentials(t *testing.T) {
	e := newGitEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "gitviewer", auth.RoleViewer)

	var https api.GitCredential
	req := api.CreateGitCredentialRequest{Name: "token", Kind: api.GitCredentialKindHttps, Secret: ptr("very-secret-token"), Username: ptr("bot")}
	if code := admin.do("POST", "/git-credentials", req, &https); code != 201 || !https.HasSecret || https.PublicKey != nil {
		t.Fatalf("create https: %d %+v", code, https)
	}
	if code := admin.do("POST", "/git-credentials", req, nil); code != 409 {
		t.Fatalf("duplicate: %d", code)
	}
	if code := admin.do("POST", "/git-credentials", api.CreateGitCredentialRequest{Name: "x", Kind: api.GitCredentialKindHttps}, nil); code != 400 {
		t.Fatalf("missing secret: %d", code)
	}
	if code := admin.do("POST", "/git-credentials", api.CreateGitCredentialRequest{Name: "bad", Kind: api.GitCredentialKindSsh, Secret: ptr("nope")}, nil); code != 400 {
		t.Fatalf("bad key: %d", code)
	}
	var sshc api.GitCredential
	if code := admin.do("POST", "/git-credentials", api.CreateGitCredentialRequest{Name: "deploy-key", Kind: api.GitCredentialKindSsh,
		GenerateKey: ptr(true)}, &sshc); code != 201 || sshc.PublicKey == nil || sshc.Fingerprint == nil || !strings.HasPrefix(*sshc.Fingerprint, "SHA256:") {
		t.Fatalf("generate ssh: %d %+v", code, sshc)
	}
	if code := admin.do("PATCH", "/git-credentials/"+sshc.Id, api.UpdateGitCredentialRequest{KnownHosts: ptr("garbage")}, nil); code != 400 {
		t.Fatalf("bad known hosts: %d", code)
	}
	var upd api.GitCredential
	if code := admin.do("PATCH", "/git-credentials/"+sshc.Id, api.UpdateGitCredentialRequest{KnownHosts: ptr("example.com " + *sshc.PublicKey),
		GenerateKey: ptr(true)}, &upd); code != 200 || upd.KnownHosts == nil || *upd.Fingerprint == *sshc.Fingerprint {
		t.Fatalf("update: %d %+v", code, upd)
	}

	// Viewers see names, never secrets, and cannot change anything.
	var list []api.GitCredential
	if code := viewer.do("GET", "/git-credentials", nil, &list); code != 200 || len(list) != 2 {
		t.Fatalf("viewer list: %d %v", code, list)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "very-secret-token") || strings.Contains(string(raw), "PRIVATE KEY") {
		t.Fatal("secret returned")
	}
	if code := viewer.do("POST", "/git-credentials", req, nil); code != 403 {
		t.Fatalf("viewer create: %d", code)
	}
	if code := viewer.do("DELETE", "/git-credentials/"+https.Id, nil, nil); code != 403 {
		t.Fatalf("viewer delete: %d", code)
	}
	if code := admin.do("DELETE", "/git-credentials/"+https.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}

func TestGitSyncAndWebhook(t *testing.T) {
	e := newGitEnv(t)
	admin := e.admin()
	repo := newTestRepo(t)
	compose1 := "services:\n  app:\n    image: busybox:1.37\n"
	c1 := repo.commit("first", map[string]string{"deploy/compose.yaml": compose1, "deploy/.env": "A=1\n"})

	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: uniqueName("c10gitsync"),
		Compose: "services: {}\n", Env: ptr("LOCAL=1\n")}, &st); code != 201 {
		t.Fatalf("create stack: %d", code)
	}
	id := *st.Id
	if st.GitConnected {
		t.Fatal("new stack reports a Git source")
	}
	if code := admin.do("GET", "/stacks/"+id+"/git", nil, nil); code != 404 {
		t.Fatalf("not connected: %d", code)
	}
	if code := admin.do("POST", "/stacks/"+id+"/git/sync", nil, nil); code != 404 {
		t.Fatalf("sync unconnected: %d", code)
	}

	// Validation: private hosts, credentials in the URL, bad paths and intervals.
	for _, bad := range []api.PutStackGitRequest{
		{RepoUrl: "https://127.0.0.1/repo.git"},
		{RepoUrl: "https://user:pw@example.com/repo.git"},
		{RepoUrl: "ftp://example.com/repo"},
		{RepoUrl: repo.url(), ComposePath: ptr("../etc/passwd")},
		{RepoUrl: repo.url(), PollIntervalSeconds: ptr(10)},
		{RepoUrl: repo.url(), Ref: ptr("bad ref")},
		{RepoUrl: repo.url(), CredentialId: ptr("nope")},
	} {
		if code := admin.do("PUT", "/stacks/"+id+"/git", bad, nil); code != 400 {
			t.Fatalf("PUT %+v: %d", bad, code)
		}
	}
	var g api.StackGit
	if code := admin.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url(), Ref: ptr("main"),
		ComposePath: ptr("deploy/compose.yaml")}, &g); code != 200 || g.WebhookConfigured || g.ComposePath != "deploy/compose.yaml" ||
		!strings.HasSuffix(g.WebhookUrl, "/hooks/git/"+id) {
		t.Fatalf("connect: %d %+v", code, g)
	}

	if st = getStack(t, admin, id); !st.GitConnected {
		t.Fatal("connected stack does not report its Git source")
	}

	// Dry run returns the content, the first sync takes it over.
	var res api.GitSyncResult
	if code := admin.do("POST", "/stacks/"+id+"/git/sync", api.GitSyncRequest{DryRun: ptr(true)}, &res); code != 200 ||
		res.Updated || !res.Changed || res.Compose != compose1 || res.Commit != c1 {
		t.Fatalf("dry run: %d %+v", code, res)
	}
	if code := admin.do("POST", "/stacks/"+id+"/git/sync", nil, &res); code != 200 || !res.Updated || res.PreviousCompose != "services: {}\n" {
		t.Fatalf("sync: %d %+v", code, res)
	}
	st = getStack(t, admin, id)
	if st.Draft.Compose != compose1 || st.Draft.Env != "LOCAL=1\n" || deref(st.Draft.UpdatedBy) != "admin" {
		t.Fatalf("draft after sync (env stays local without envPath): %+v", st.Draft)
	}

	// The .env from the repository replaces the local one once envPath is set.
	admin.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url(), Ref: ptr("main"), ComposePath: ptr("deploy/compose.yaml"),
		EnvPath: ptr("deploy/.env")}, &g)
	if code := admin.do("POST", "/stacks/"+id+"/git/sync", nil, &res); code != 200 || !res.Updated || deref(res.Env) != "A=1\n" {
		t.Fatalf("sync env: %d %+v", code, res)
	}

	// A local edit blocks the next sync until forced.
	st = getStack(t, admin, id)
	edited := compose1 + "    command: [\"true\"]\n"
	if code := admin.do("PUT", "/stacks/"+id+"/draft", api.SaveDraftRequest{Compose: edited, Env: ptr("A=1\n"), Version: st.Draft.Version}, nil); code != 200 {
		t.Fatalf("edit draft: %d", code)
	}
	compose2 := "services:\n  app:\n    image: busybox:1.37\n    restart: \"no\"\n"
	c2 := repo.commit("second", map[string]string{"deploy/compose.yaml": compose2})
	if code := admin.do("POST", "/stacks/"+id+"/git/sync", nil, nil); code != 409 {
		t.Fatalf("local changes: %d", code)
	}
	g = getGit(t, admin, id)
	if !g.LocalChanges || deref(g.PendingCommit) != c2 || g.LastError == nil {
		t.Fatalf("state after conflict: %+v", g)
	}
	if code := admin.do("POST", "/stacks/"+id+"/git/sync", api.GitSyncRequest{Force: ptr(true)}, &res); code != 200 || !res.Updated || !res.LocalChanges {
		t.Fatalf("forced sync: %d %+v", code, res)
	}
	g = getGit(t, admin, id)
	if g.LocalChanges || g.PendingCommit != nil || g.LastError != nil || deref(g.SyncedCommit) != c2 || deref(g.LastCommitMessage) != "second" {
		t.Fatalf("state after forced sync: %+v err=%q pending=%q", g, deref(g.LastError), deref(g.PendingCommit))
	}

	// Webhooks: unknown stack and missing secret answer 404.
	body := []byte(`{"ref":"refs/heads/main","after":"` + strings.Repeat("a", 40) + `"}`)
	if code, _ := e.hook("nope", body, genericHeaders("x", body, "")); code != 404 {
		t.Fatalf("unknown stack: %d", code)
	}
	if code, _ := e.hook(id, body, genericHeaders("x", body, "")); code != 404 {
		t.Fatalf("no secret: %d", code)
	}
	var sec api.GitWebhookSecret
	if code := admin.do("POST", "/stacks/"+id+"/git/webhook-secret", nil, &sec); code != 200 || !strings.HasPrefix(sec.Secret, "c10wh_") {
		t.Fatalf("rotate: %d %+v", code, sec)
	}
	big := bytes.Repeat([]byte("x"), hookMaxBody+1)
	if code, _ := e.hook(id, big, genericHeaders(sec.Secret, big, "")); code != 413 {
		t.Fatalf("large body: %d", code)
	}
	if code, _ := e.hook(id, body, genericHeaders("wrong-secret", body, "")); code != 401 {
		t.Fatalf("bad signature: %d", code)
	}
	other := []byte(`{"ref":"refs/heads/feature","after":"` + strings.Repeat("b", 40) + `"}`)
	if code, out := e.hook(id, other, genericHeaders(sec.Secret, other, "d-other")); code != 202 || out["reason"] != "ref" {
		t.Fatalf("other branch: %d %v", code, out)
	}
	gh := http.Header{}
	gh.Set("X-Hub-Signature-256", webhook.SignHub([]byte(sec.Secret), []byte(`{"zen":"hi"}`)))
	gh.Set("X-GitHub-Event", "ping")
	gh.Set("X-GitHub-Delivery", "ping-1")
	if code, out := e.hook(id, []byte(`{"zen":"hi"}`), gh); code != 202 || out["reason"] != "ping" {
		t.Fatalf("ping: %d %v", code, out)
	}

	compose3 := "services:\n  app:\n    image: busybox:1.37\n    restart: always\n"
	c3 := repo.commit("third", map[string]string{"deploy/compose.yaml": compose3})
	hdr := genericHeaders(sec.Secret, body, "delivery-1")
	if code, out := e.hook(id, body, hdr); code != 202 || out["status"] != "accepted" {
		t.Fatalf("webhook: %d %v", code, out)
	}
	if code, _ := e.hook(id, body, hdr); code != 409 {
		t.Fatalf("replay: %d", code)
	}
	waitGit(t, admin, id, func(g api.StackGit) bool { return deref(g.SyncedCommit) == c3 })
	st = getStack(t, admin, id)
	if st.Draft.Compose != compose3 || deref(st.Draft.UpdatedBy) != "webhook" {
		t.Fatalf("draft after webhook: %+v", st.Draft)
	}

	// Polling picks up a new commit.
	admin.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url(), Ref: ptr("main"), ComposePath: ptr("deploy/compose.yaml"),
		EnvPath: ptr("deploy/.env"), PollIntervalSeconds: ptr(60)}, &g)
	waitGit(t, admin, id, func(g api.StackGit) bool { return g.LastCheckedAt != nil && deref(g.LastCommit) == c3 })
	c4 := repo.commit("fourth", map[string]string{"deploy/.env": "A=2\n"})
	if _, err := e.db.ExecContext(context.Background(), sqlFor(e.db, `UPDATE stack_git SET last_checked_at = 0 WHERE stack_id = ?`), id); err != nil {
		t.Fatal(err)
	}
	waitGit(t, admin, id, func(g api.StackGit) bool { return deref(g.SyncedCommit) == c4 })
	st = getStack(t, admin, id)
	if st.Draft.Env != "A=2\n" || deref(st.Draft.UpdatedBy) != "git-poll" {
		t.Fatalf("draft after poll: %+v", st.Draft)
	}

	// Audit trail.
	var page api.AuditPage
	admin.do("GET", "/audit?action=git.&limit=100", nil, &page)
	seen := map[string]string{}
	for _, ev := range page.Items {
		seen[ev.Action] = string(ev.ActorType)
	}
	for _, a := range []string{"git.connect", "git.configure", "git.sync", "git.webhook.rotate", "git.webhook.received", "git.webhook.rejected"} {
		if _, ok := seen[a]; !ok {
			t.Errorf("audit %s missing (%v)", a, seen)
		}
	}
	if seen["git.webhook.received"] != "webhook" {
		t.Errorf("webhook actor: %v", seen)
	}

	if code := admin.do("DELETE", "/stacks/"+id+"/git/webhook-secret", nil, nil); code != 204 {
		t.Fatalf("delete secret: %d", code)
	}
	if code, _ := e.hook(id, body, genericHeaders(sec.Secret, body, "delivery-2")); code != 404 {
		t.Fatalf("hook without secret: %d", code)
	}
	if code := admin.do("DELETE", "/stacks/"+id+"/git", nil, nil); code != 204 {
		t.Fatalf("disconnect: %d", code)
	}
	if code := admin.do("DELETE", "/stacks/"+id+"?down=false", nil, nil); code != 204 {
		t.Fatalf("delete stack: %d", code)
	}
}

func TestGitPermissions(t *testing.T) {
	e := newGitEnv(t)
	admin := e.admin()
	repo := newTestRepo(t)
	repo.commit("first", map[string]string{"compose.yaml": "services:\n  app:\n    image: busybox:1.37\n"})
	var st api.StackDetail
	admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: uniqueName("c10gitperm"), Compose: "services: {}\n"}, &st)
	id := *st.Id
	var cred api.GitCredential
	admin.do("POST", "/git-credentials", api.CreateGitCredentialRequest{Name: "tok", Kind: api.GitCredentialKindHttps, Secret: ptr("t0ken")}, &cred)

	viewer := e.userWithRole(admin, "gitview", auth.RoleViewer)
	// A viewer with deployer rights on this environment only.
	local := e.userWithRole(admin, "gitlocal", auth.RoleViewer)
	var me api.Me
	local.do("GET", "/auth/me", nil, &me)
	e.bind(admin, api.SubjectTypeUser, me.User.Id, auth.RoleDeployer, e.envID)

	if code := viewer.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url()}, nil); code != 403 {
		t.Fatalf("viewer connect: %d", code)
	}
	if code := local.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url(), CredentialId: &cred.Id}, nil); code != 403 {
		t.Fatalf("env-scoped manager attaches credential: %d", code)
	}
	if code := local.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url()}, nil); code != 200 {
		t.Fatalf("env-scoped connect: %d", code)
	}
	var list []api.GitCredential
	if code := local.do("GET", "/git-credentials", nil, &list); code != 200 || len(list) != 1 {
		t.Fatalf("env-scoped list: %d", code)
	}
	if code := local.do("POST", "/git-credentials", api.CreateGitCredentialRequest{Name: "x", Kind: api.GitCredentialKindHttps, Secret: ptr("y")}, nil); code != 403 {
		t.Fatalf("env-scoped create credential: %d", code)
	}
	if code := viewer.do("GET", "/stacks/"+id+"/git", nil, nil); code != 200 {
		t.Fatalf("viewer read: %d", code)
	}
	for _, p := range []string{"/git/sync", "/git/apply", "/git/webhook-secret"} {
		if code := viewer.do("POST", "/stacks/"+id+p, nil, nil); code != 403 {
			t.Fatalf("viewer %s: %d", p, code)
		}
	}
	// The admin attaches the credential; it is then in use.
	if code := admin.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url(), CredentialId: &cred.Id}, nil); code != 200 {
		t.Fatalf("admin attaches credential: %d", code)
	}
	if code := local.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url() + "/", CredentialId: &cred.Id}, nil); code != 403 {
		t.Fatalf("env-scoped manager moves credential: %d", code)
	}
	if code := local.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url(), CredentialId: &cred.Id, AutoDeploy: ptr(true)}, nil); code != 200 {
		t.Fatalf("env-scoped manager keeps credential: %d", code)
	}
	if code := admin.do("DELETE", "/git-credentials/"+cred.Id, nil, nil); code != 409 {
		t.Fatalf("delete in use: %d", code)
	}
	if code := admin.do("DELETE", "/git-credentials/"+cred.Id+"?force=true", nil, nil); code != 204 {
		t.Fatalf("force delete: %d", code)
	}
	var g api.StackGit
	if g = getGit(t, admin, id); g.CredentialId != nil {
		t.Fatalf("credential still referenced: %+v", g)
	}
}

func TestGitApply(t *testing.T) {
	dc := dockerClient(t)
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	e := newGitEnv(t)
	admin := e.admin()
	name := uniqueName("c10gitapply")
	t.Cleanup(func() {
		var list []api.StackSummary
		admin.do("GET", "/environments/"+e.envID+"/stacks", nil, &list)
		for _, s := range list {
			if s.Id != nil && s.Name == name {
				waitStackIdle(admin, *s.Id)
				admin.do("DELETE", "/stacks/"+*s.Id+"?down=true&volumes=true", nil, nil)
			}
		}
		removeComposeProject(dc, name)
	})
	compose := "services:\n  app:\n    image: busybox:1.37\n    command: [\"sh\", \"-c\", \"sleep 300\"]\n" +
		"    environment:\n      GREETING: ${GREETING}\n      PASSWORD: ${DB_PASSWORD}\n"
	repo := newTestRepo(t)
	c1 := repo.commit("first", map[string]string{"compose.yaml": compose, ".env": "GREETING=hallo\n"})

	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: name, Compose: "services: {}\n"}, &st); code != 201 {
		t.Fatalf("create: %d", code)
	}
	id := *st.Id
	if code := admin.do("PUT", "/stacks/"+id+"/secrets/DB_PASSWORD", api.SetSecretRequest{Value: ptr("geheim-git")}, nil); code != 200 {
		t.Fatalf("secret: %d", code)
	}
	if code := admin.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url(), EnvPath: ptr(".env")}, nil); code != 200 {
		t.Fatalf("connect: %d", code)
	}
	var ar api.GitApplyResult
	if code := admin.do("POST", "/stacks/"+id+"/git/apply", api.GitApplyRequest{}, &ar); code != 202 || ar.Sync.Commit != c1 {
		t.Fatalf("apply: %d %+v", code, ar)
	}
	o := waitOp(t, admin, id, ar.Operation)
	if o.Status != api.StackOperationStatusSucceeded || o.Revision == nil {
		t.Fatalf("apply result: %+v log=%s", o, deref(o.Log))
	}
	var rev api.StackRevision
	admin.do("GET", "/stacks/"+id+"/revisions/1", nil, &rev)
	if deref(rev.Comment) != "Git "+c1[:12] || deref(rev.Env) != "GREETING=hallo\n" {
		t.Fatalf("revision: %+v", rev)
	}
	cs, err := dc.ContainerList(context.Background(), client.ContainerListOptions{Filters: client.Filters{}.Add("label", docker.ComposeProjectLabel+"="+name)})
	if err != nil || len(cs.Items) != 1 {
		t.Fatalf("containers: %v %v", cs, err)
	}
	insp, err := dc.ContainerInspect(context.Background(), cs.Items[0].ID, client.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	envs := strings.Join(insp.Container.Config.Env, "\n")
	if !strings.Contains(envs, "GREETING=hallo") || !strings.Contains(envs, "PASSWORD=geheim-git") {
		t.Fatalf("env not merged: %s", envs)
	}

	// Auto-deploy through a webhook.
	admin.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url(), EnvPath: ptr(".env"), AutoDeploy: ptr(true)}, nil)
	var sec api.GitWebhookSecret
	admin.do("POST", "/stacks/"+id+"/git/webhook-secret", nil, &sec)
	c2 := repo.commit("second", map[string]string{".env": "GREETING=servus\n"})
	body := []byte(`{"ref":"refs/heads/main"}`)
	gh := http.Header{}
	gh.Set("X-Hub-Signature-256", webhook.SignHub([]byte(sec.Secret), body))
	gh.Set("X-GitHub-Event", "push")
	gh.Set("X-GitHub-Delivery", uniqueName("gh-"))
	if code, out := e.hook(id, body, gh); code != 202 || out["status"] != "accepted" {
		t.Fatalf("webhook: %d %v", code, out)
	}
	waitGit(t, admin, id, func(g api.StackGit) bool { return deref(g.DeployedCommit) == c2 })
	deadline := time.Now().Add(3 * time.Minute)
	for {
		var revs []api.StackRevision
		admin.do("GET", "/stacks/"+id+"/revisions", nil, &revs)
		if len(revs) == 2 {
			if deref(revs[0].Comment) != "Git "+c2[:12] {
				t.Fatalf("auto revision: %+v", revs[0])
			}
			break
		}
		if time.Now().After(deadline) {
			var ops []api.StackOperation
			admin.do("GET", "/stacks/"+id+"/operations", nil, &ops)
			t.Fatalf("auto-deploy did not finish: %+v", ops)
		}
		time.Sleep(100 * time.Millisecond)
	}
	var ops []api.StackOperation
	admin.do("GET", "/stacks/"+id+"/operations", nil, &ops)
	if len(ops) == 0 || ops[0].StartedBy != "webhook" {
		t.Fatalf("operation author: %+v", ops)
	}
}
