package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/gitsync"
	"github.com/callmetechie/con10er/internal/webhook"
)

// bareTestRepo is a bare repository (pushes go to the checked-out branch of
// a normal repository would be refused) with a helper that commits to a branch.
type bareTestRepo struct {
	t   *testing.T
	dir string
}

func newBareTestRepo(t *testing.T, files map[string]string) (*bareTestRepo, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "origin.git")
	if _, err := git.PlainInitWithOptions(dir, &git.PlainInitOptions{Bare: true,
		InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}}); err != nil {
		t.Fatal(err)
	}
	r := &bareTestRepo{t: t, dir: dir}
	return r, r.commitTo("", "first", files)
}

func (r *bareTestRepo) url() string { return "file://" + r.dir }

// commitTo commits files onto main ("" for the first commit) and pushes.
func (r *bareTestRepo) commitTo(branch, msg string, files map[string]string) string {
	r.t.Helper()
	work := r.t.TempDir()
	var (
		repo *git.Repository
		err  error
	)
	if branch == "" {
		repo, err = git.PlainInitWithOptions(work, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}})
		if err == nil {
			_, err = repo.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{r.dir}})
		}
		branch = "main"
	} else {
		repo, err = git.PlainClone(work, false, &git.CloneOptions{URL: r.dir, ReferenceName: plumbing.NewBranchReferenceName(branch)})
	}
	if err != nil {
		r.t.Fatal(err)
	}
	wt, _ := repo.Worktree()
	for p, c := range files {
		full := filepath.Join(work, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	if _, err := wt.Add("."); err != nil {
		r.t.Fatal(err)
	}
	h, err := wt.Commit(msg, &git.CommitOptions{Author: &object.Signature{Name: "Tester", Email: "t@example.invalid", When: time.Now()}})
	if err != nil {
		r.t.Fatal(err)
	}
	ref := "refs/heads/" + branch
	if err := repo.Push(&git.PushOptions{RemoteName: "origin", RefSpecs: []gitconfig.RefSpec{gitconfig.RefSpec(ref + ":" + ref)}}); err != nil {
		r.t.Fatal(err)
	}
	return h.String()
}

func (r *bareTestRepo) read(ref, p string) gitsync.Result {
	r.t.Helper()
	res, err := gitsync.Fetch(context.Background(), gitsync.Source{URL: r.url(), Ref: ref, Path: p})
	if err != nil {
		r.t.Fatalf("read %s@%s: %v", p, ref, err)
	}
	return res
}

func TestStackLayout(t *testing.T) {
	e := newGitEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "layoutviewer", auth.RoleViewer)
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: uniqueName("c10layout"),
		Compose: "services:\n  app:\n    image: busybox:1.37\n"}, &st); code != 201 {
		t.Fatalf("create: %d", code)
	}
	id := *st.Id
	var l api.StackLayout
	if code := admin.do("GET", "/stacks/"+id+"/layout", nil, &l); code != 200 || len(l.Positions) != 0 {
		t.Fatalf("empty layout: %d %+v", code, l)
	}
	in := api.StackLayout{Positions: map[string]api.StackLayoutPosition{"service:app": {X: 40, Y: 48}, "volume:db-data": {X: 288, Y: 528}}}
	if code := admin.do("PUT", "/stacks/"+id+"/layout", in, &l); code != 200 || len(l.Positions) != 2 {
		t.Fatalf("put: %d %+v", code, l)
	}
	if code := viewer.do("GET", "/stacks/"+id+"/layout", nil, &l); code != 200 || l.Positions["service:app"].X != 40 {
		t.Fatalf("viewer get: %d %+v", code, l)
	}
	if code := viewer.do("PUT", "/stacks/"+id+"/layout", in, nil); code != 403 {
		t.Fatalf("viewer put: %d", code)
	}
	bad := api.StackLayout{Positions: map[string]api.StackLayoutPosition{"evil key": {X: 1, Y: 1}}}
	if code := admin.do("PUT", "/stacks/"+id+"/layout", bad, nil); code != 400 {
		t.Fatalf("bad key: %d", code)
	}
}

func TestGitWriteback(t *testing.T) {
	dc := dockerClient(t)
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	e := newGitEnv(t)
	admin := e.admin()
	name := uniqueName("c10writeback")
	t.Cleanup(func() {
		var list []api.StackSummary
		admin.do("GET", "/environments/"+e.envID+"/stacks", nil, &list)
		for _, s := range list {
			if s.Id != nil && s.Name == name {
				admin.do("DELETE", "/stacks/"+*s.Id+"?down=true&volumes=true", nil, nil)
			}
		}
		if res, err := dc.ContainerList(context.Background(), client.ContainerListOptions{All: true,
			Filters: client.Filters{}.Add("label", docker.ComposeProjectLabel+"="+name)}); err == nil {
			for _, c := range res.Items {
				_, _ = dc.ContainerRemove(context.Background(), c.ID, client.ContainerRemoveOptions{Force: true})
			}
		}
	})
	path := "stacks/shop/compose.yaml"
	compose1 := "# Shop\nservices:\n  app:\n    image: busybox:1.37\n    command: [\"sh\", \"-c\", \"sleep 300\"]\n"
	repo, c1 := newBareTestRepo(t, map[string]string{path: compose1})

	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: name, Compose: "services: {}\n"}, &st); code != 201 {
		t.Fatalf("create: %d", code)
	}
	id := *st.Id
	if code := admin.do("GET", "/stacks/"+id+"/git/writeback", nil, nil); code != 404 {
		t.Fatalf("not connected: %d", code)
	}
	if code := admin.do("PUT", "/stacks/"+id+"/git", api.PutStackGitRequest{RepoUrl: repo.url(), Ref: ptr("main"), ComposePath: ptr(path)}, nil); code != 200 {
		t.Fatalf("connect: %d", code)
	}
	if code := admin.do("POST", "/stacks/"+id+"/git/sync", nil, nil); code != 200 {
		t.Fatalf("sync: %d", code)
	}

	var info api.GitWritebackInfo
	if code := admin.do("GET", "/stacks/"+id+"/git/writeback", nil, &info); code != 200 {
		t.Fatalf("info: %d", code)
	}
	if info.BaseBranch != "main" || info.BaseCommit != c1 || !info.UpToDate || info.RemoteChanged || info.RepoCompose != compose1 ||
		info.ApiAvailable || info.Provider != nil || len(info.Requests) != 0 || !strings.HasPrefix(info.Author, "admin <admin@") ||
		info.Committer != "CON10ER" || !strings.HasPrefix(info.SuggestedBranch, "con10er/c10writeback") {
		t.Fatalf("info: %+v", info)
	}

	// Permissions: viewers may neither look nor write.
	viewer := e.userWithRole(admin, "wbviewer", auth.RoleViewer)
	if code := viewer.do("GET", "/stacks/"+id+"/git/writeback", nil, nil); code != 403 {
		t.Fatalf("viewer info: %d", code)
	}

	// Direct commit of the saved draft.
	st = getStack(t, admin, id)
	compose2 := compose1 + "    restart: always\n"
	var d api.StackDraft
	if code := admin.do("PUT", "/stacks/"+id+"/draft", api.SaveDraftRequest{Compose: compose2, Version: st.Draft.Version}, &d); code != 200 {
		t.Fatalf("save: %d", code)
	}
	req := api.GitWritebackRequest{Mode: api.GitWritebackRequestModeDirect, DraftVersion: d.Version, BaseCommit: c1, Message: "app: restart always\n\n- app: restart always"}
	if code := viewer.do("POST", "/stacks/"+id+"/git/writeback", req, nil); code != 403 {
		t.Fatalf("viewer write: %d", code)
	}
	stale := req
	stale.DraftVersion--
	if code := admin.do("POST", "/stacks/"+id+"/git/writeback", stale, nil); code != 409 {
		t.Fatalf("stale draft: %d", code)
	}
	moved := req
	moved.BaseCommit = strings.Repeat("0", 40)
	if code := admin.do("POST", "/stacks/"+id+"/git/writeback", moved, nil); code != 409 {
		t.Fatalf("head moved: %d", code)
	}
	empty := req
	empty.Message = "  \n"
	if code := admin.do("POST", "/stacks/"+id+"/git/writeback", empty, nil); code != 400 {
		t.Fatalf("empty message: %d", code)
	}
	var res api.GitWritebackResult
	if code := admin.do("POST", "/stacks/"+id+"/git/writeback", req, &res); code != 200 || !res.Synced || res.Branch != "main" || res.Commit == "" {
		t.Fatalf("direct: %d %+v", code, res)
	}
	got := repo.read("main", path)
	if got.Compose != compose2 || got.Commit != res.Commit || got.Message != "app: restart always" || got.Author != "admin" {
		t.Fatalf("repository after direct commit: %+v", got)
	}
	g := getGit(t, admin, id)
	if g.LocalChanges || deref(g.SyncedCommit) != res.Commit || deref(g.LastCommit) != res.Commit {
		t.Fatalf("git state after direct commit: %+v", g)
	}
	if code := admin.do("POST", "/stacks/"+id+"/git/writeback", api.GitWritebackRequest{Mode: api.GitWritebackRequestModeDirect,
		DraftVersion: d.Version, BaseCommit: res.Commit, Message: "again"}, nil); code != 409 {
		t.Fatalf("no changes: %d", code)
	}

	// Someone else changes the file; the draft has local changes.
	compose3 := compose2 + "    labels:\n      team: ops\n"
	c3 := repo.commitTo("main", "label", map[string]string{path: compose3})
	compose4 := compose2 + "    stop_grace_period: 5s\n"
	if code := admin.do("PUT", "/stacks/"+id+"/draft", api.SaveDraftRequest{Compose: compose4, Version: d.Version}, &d); code != 200 {
		t.Fatalf("save 2: %d", code)
	}
	admin.do("GET", "/stacks/"+id+"/git/writeback", nil, &info)
	if info.UpToDate || !info.RemoteChanged || info.BaseCommit != c3 || info.RepoCompose != compose3 {
		t.Fatalf("info after remote change: %+v", info)
	}
	req = api.GitWritebackRequest{Mode: api.GitWritebackRequestModeRequest, DraftVersion: d.Version, BaseCommit: c3,
		Message: "app: stop grace period", Branch: ptr("con10er/grace"), DeployAfterMerge: ptr(true), Draft: ptr(true)}
	if code := admin.do("POST", "/stacks/"+id+"/git/writeback", req, nil); code != 409 {
		t.Fatalf("remote changed: %d", code)
	}
	for _, b := range []string{"main", "bad branch", "../x", "-x"} {
		bad := req
		bad.Branch = ptr(b)
		if code := admin.do("POST", "/stacks/"+id+"/git/writeback", bad, nil); code != 400 {
			t.Fatalf("branch %q: %d", b, code)
		}
	}
	req.Force = ptr(true)
	if code := admin.do("POST", "/stacks/"+id+"/git/writeback", req, &res); code != 200 || res.Synced || res.Branch != "con10er/grace" ||
		res.Request == nil || res.RequestError == nil || res.Request.State != api.GitRequestStateOpen || !res.Request.DeployAfterMerge {
		t.Fatalf("request: %d %+v", code, res)
	}
	if got := repo.read("con10er/grace", path); got.Compose != compose4 {
		t.Fatalf("branch content: %q", got.Compose)
	}
	if got := repo.read("main", path); got.Compose != compose3 {
		t.Fatal("main changed by a request")
	}
	if code := admin.do("POST", "/stacks/"+id+"/git/writeback", req, nil); code != 409 {
		t.Fatalf("branch exists: %d", code)
	}

	// The merge arrives through a webhook: the request counts as merged and
	// is deployed although the Git source does not deploy automatically.
	var sec api.GitWebhookSecret
	admin.do("POST", "/stacks/"+id+"/git/webhook-secret", nil, &sec)
	merged := repo.commitTo("main", "Merge con10er/grace", map[string]string{path: compose4})
	body := []byte(`{"ref":"refs/heads/main"}`)
	gh := http.Header{}
	gh.Set("X-Hub-Signature-256", webhook.SignHub([]byte(sec.Secret), body))
	gh.Set("X-GitHub-Event", "push")
	gh.Set("X-GitHub-Delivery", uniqueName("gh-"))
	if code, out := e.hook(id, body, gh); code != 202 {
		t.Fatalf("webhook: %d %v", code, out)
	}
	g = waitGit(t, admin, id, func(g api.StackGit) bool { return deref(g.DeployedCommit) == merged })
	if g.LocalChanges || deref(g.SyncedCommit) != merged || g.AutoDeploy {
		t.Fatalf("after merge: %+v", g)
	}
	admin.do("GET", "/stacks/"+id+"/git/writeback", nil, &info)
	if len(info.Requests) != 1 || info.Requests[0].State != api.GitRequestStateMerged || deref(info.Requests[0].MergedCommit) != merged {
		t.Fatalf("requests: %+v", info.Requests)
	}

	var page api.AuditPage
	admin.do("GET", "/audit?action=git.&limit=100", nil, &page)
	seen := map[string]int{}
	for _, ev := range page.Items {
		seen[ev.Action+"/"+string(ev.Outcome)]++
	}
	if seen["git.writeback/success"] != 2 || seen["git.writeback/failure"] < 3 || seen["git.request.merged/success"] != 1 {
		t.Fatalf("audit: %v", seen)
	}
}
