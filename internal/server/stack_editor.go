package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/gitsync"
	"github.com/callmetechie/con10er/internal/store"
)

// Stack editor (M16): node positions of the graphical view and writing the
// draft back into the stack's Git repository.

const (
	maxLayoutNodes = 500
	maxLayoutBytes = 64 << 10
	maxCommitMsg   = 8000
	committerName  = "CON10ER"
)

var layoutKeyRE = regexp.MustCompile(`^(service|volume):[A-Za-z0-9._-]{1,128}$`)

func (h *handlers) GetStackLayout(ctx context.Context, req api.GetStackLayoutRequestObject) (api.GetStackLayoutResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackRead, req.StackId)
	if err != nil {
		return nil, err
	}
	raw, err := h.opts.Store.GetStackLayout(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	out := api.StackLayout{Positions: map[string]api.StackLayoutPosition{}}
	if raw != "" {
		// A broken value is treated as no layout; the view arranges itself.
		_ = json.Unmarshal([]byte(raw), &out.Positions)
	}
	return api.GetStackLayout200JSONResponse(out), nil
}

func (h *handlers) PutStackLayout(ctx context.Context, req api.PutStackLayoutRequestObject) (api.PutStackLayoutResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermStackWrite, req.StackId)
	if err != nil {
		return nil, err
	}
	pos := req.Body.Positions
	if pos == nil {
		pos = map[string]api.StackLayoutPosition{}
	}
	if len(pos) > maxLayoutNodes {
		return nil, badRequest(fmt.Sprintf("Höchstens %d Knoten", maxLayoutNodes))
	}
	for k, p := range pos {
		if !layoutKeyRE.MatchString(k) {
			return nil, badRequest("Ungültiger Knoten: " + truncate(k, 80))
		}
		x, y := float64(p.X), float64(p.Y)
		if math.IsNaN(x) || math.IsNaN(y) || math.Abs(x) > 1e6 || math.Abs(y) > 1e6 {
			return nil, badRequest("Ungültige Position für " + k)
		}
	}
	b, err := json.Marshal(pos)
	if err != nil {
		return nil, err
	}
	if len(b) > maxLayoutBytes {
		return nil, badRequest("Layout ist zu groß")
	}
	if err := h.opts.Store.SetStackLayout(ctx, s.ID, string(b)); err != nil {
		return nil, err
	}
	// Moving boxes around is not audited: it changes nothing that runs.
	return api.PutStackLayout200JSONResponse{Positions: pos}, nil
}

// --- write-back ---

func toAPIGitRequest(r store.GitRequest) api.GitRequest {
	out := api.GitRequest{Id: r.ID, Branch: r.Branch, TargetBranch: r.TargetBranch, Commit: r.Commit, Draft: r.Draft,
		DeployAfterMerge: r.DeployAfterMerge, State: api.GitRequestState(r.State), MergedCommit: nonEmpty(r.MergedCommit),
		CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, Url: nonEmpty(r.URL)}
	if r.Provider != "" {
		out.Provider = ptr(api.GitProvider(r.Provider))
	}
	if r.Number > 0 {
		out.Number = ptr(r.Number)
	}
	return out
}

// authorOf returns the commit author for the signed-in user: the display
// name and the e-mail of a linked identity, or user@host of the server.
func (h *handlers) authorOf(ctx context.Context, u store.User) gitsync.Signature {
	name := strings.TrimSpace(u.DisplayName)
	if name == "" {
		name = u.Username
	}
	email := ""
	if ids, err := h.opts.Store.ListIdentities(ctx, u.ID); err == nil {
		for _, i := range ids {
			if strings.Contains(i.Email, "@") {
				email = i.Email
				break
			}
		}
	}
	if email == "" {
		host := "localhost"
		if pu, err := url.Parse(h.publicURL(ctx)); err == nil && pu.Hostname() != "" {
			host = pu.Hostname()
		}
		email = u.Username + "@" + host
	}
	return gitsync.Signature{Name: name, Email: email}
}

func (h *handlers) committer(ctx context.Context) gitsync.Signature {
	host := "localhost"
	if pu, err := url.Parse(h.publicURL(ctx)); err == nil && pu.Hostname() != "" {
		host = pu.Hostname()
	}
	return gitsync.Signature{Name: committerName, Email: "con10er@" + host}
}

var branchSlugRE = regexp.MustCompile(`[^a-z0-9._-]+`)

func suggestedBranch(stackName string, now time.Time) string {
	slug := strings.Trim(branchSlugRE.ReplaceAllString(strings.ToLower(stackName), "-"), "-.")
	if slug == "" {
		slug = "stack"
	}
	return "con10er/" + truncate(slug, 60) + "-" + now.UTC().Format("20060102-1504")
}

func validBranch(b string) bool {
	return refRE.MatchString(b) && !strings.Contains(b, "..") && !strings.HasPrefix(b, "-") && !strings.HasPrefix(b, "/") &&
		!strings.HasSuffix(b, "/") && !strings.HasSuffix(b, ".lock") && !strings.Contains(b, "//") && !strings.HasSuffix(b, ".")
}

// providerFor resolves the provider of a repository: the requested one or
// the one detected from the URL. ok is false for URLs without web host.
func providerFor(repoURL string, requested *api.GitProvider) (gitsync.Provider, gitsync.RepoRef, bool, bool) {
	ref, err := gitsync.ParseRepo(repoURL)
	if err != nil {
		return "", ref, false, false
	}
	detected := gitsync.DetectProvider(ref.Host)
	p := detected
	if requested != nil && gitsync.ValidProvider(gitsync.Provider(*requested)) {
		p = gitsync.Provider(*requested)
	}
	return p, ref, detected != "" && p == detected, true
}

func (h *handlers) GetStackGitWriteback(ctx context.Context, req api.GetStackGitWritebackRequestObject) (api.GetStackGitWritebackResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	s, _, g, err := h.loadStackGit(ctx, auth.PermGitManage, req.StackId)
	if err != nil {
		return nil, err
	}
	src, err := h.gitSource(ctx, g)
	if err != nil {
		return nil, gitError(err)
	}
	branch, head, err := gitsync.Branch(ctx, src)
	if err != nil {
		if errors.Is(err, gitsync.ErrNotBranch) {
			return nil, errStatus(http.StatusUnprocessableEntity, "not_a_branch",
				"Die Git-Quelle zeigt auf einen Tag; Änderungen lassen sich nur auf einen Branch schreiben")
		}
		return nil, gitError(err)
	}
	src.Ref = branch
	res, err := gitsync.Fetch(ctx, src)
	if err != nil && !errors.Is(err, gitsync.ErrNotFound) {
		return nil, gitError(err)
	}
	if err == nil {
		head = res.Commit
	}
	author := h.authorOf(ctx, p.User)
	out := api.GitWritebackInfo{RepoUrl: redactURL(g.RepoURL), Repository: redactURL(g.RepoURL), ComposePath: g.ComposePath,
		EnvPath: nonEmpty(g.EnvPath), BaseBranch: branch, BaseCommit: head, SyncedCommit: nonEmpty(g.SyncedCommit),
		UpToDate: g.SyncedCommit != "" && g.SyncedCommit == head, RepoCompose: res.Compose,
		WebhookConfigured: g.WebhookSecret != nil, PollIntervalSeconds: g.PollIntervalSeconds, AutoDeploy: g.AutoDeploy,
		Author: fmt.Sprintf("%s <%s>", author.Name, author.Email), Committer: committerName,
		SuggestedBranch: suggestedBranch(s.Name, time.Now()), DraftVersion: int(s.DraftVersion), Requests: []api.GitRequest{}}
	if g.EnvPath != "" {
		out.RepoEnv = ptr(res.Env)
	}
	out.RemoteChanged = g.SyncedCommit != "" && (contentHash(res.Compose) != g.SyncedComposeHash ||
		(g.EnvPath != "" && contentHash(res.Env) != g.SyncedEnvHash))

	if req.Params.Provider != nil && !gitsync.ValidProvider(gitsync.Provider(*req.Params.Provider)) {
		return nil, badRequest("Unbekannter Anbieter")
	}
	provider, ref, detected, ok := providerFor(g.RepoURL, req.Params.Provider)
	if ok {
		out.Repository = ref.Display()
		out.ProviderDetected = ptr(detected)
		if provider != "" {
			out.Provider = ptr(api.GitProvider(provider))
		}
	}
	token := ""
	if src.Credential != nil {
		out.CredentialKind = ptr(api.GitCredentialKind(src.Credential.Kind))
		if c, err := h.opts.Store.GetGitCredential(ctx, g.CredentialID); err == nil {
			out.CredentialName = ptr(c.Name)
		}
		if src.Credential.Kind == store.GitCredentialHTTPS {
			token = src.Credential.Secret
		}
	}
	out.ApiAvailable = ok && provider != "" && token != ""
	if out.ApiAvailable {
		actx, cancel := context.WithTimeout(ctx, 10*time.Second)
		acc, err := gitsync.NewProviderClient(provider, ref, token, h.opts.GitAllowPrivate).Access(actx, branch)
		cancel()
		if err != nil {
			out.AccessError = ptr(truncate(err.Error(), 300))
		} else {
			out.CanPush, out.BranchProtected = acc.CanPush, acc.Protected
		}
	}
	reqs, err := h.opts.Store.ListGitRequests(ctx, s.ID, false)
	if err != nil {
		return nil, err
	}
	for _, r := range reqs {
		out.Requests = append(out.Requests, toAPIGitRequest(r))
	}
	return api.GetStackGitWriteback200JSONResponse(out), nil
}

var (
	errRemoteChanged = errStatus(http.StatusConflict, "remote_changed",
		"Die Datei wurde im Repository seit dem letzten Abgleich geändert; zum Überschreiben „force“ verwenden")
	errHeadMoved = errStatus(http.StatusConflict, "head_moved",
		"Der Branch hat inzwischen neuere Commits; bitte den Dialog neu öffnen")
)

// writebackError turns a push failure into an API error.
func writebackError(err error) error {
	var he *httpError
	switch {
	case errors.As(err, &he):
		return err
	case errors.Is(err, gitsync.ErrHeadMoved):
		return errHeadMoved
	case errors.Is(err, gitsync.ErrBranchExists):
		return errStatus(http.StatusConflict, "branch_exists", "Diesen Branch gibt es im Repository bereits")
	case errors.Is(err, gitsync.ErrNoChanges):
		return errStatus(http.StatusConflict, "no_changes", "Das Repository hat bereits diesen Stand")
	case errors.Is(err, gitsync.ErrRejected):
		return errStatus(http.StatusConflict, "push_rejected", "Git: "+err.Error())
	}
	return gitError(err)
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(l)
}

func (h *handlers) WriteStackGitBack(ctx context.Context, req api.WriteStackGitBackRequestObject) (api.WriteStackGitBackResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	s, _, _, err := h.loadStackGit(ctx, auth.PermGitManage, req.StackId)
	if err != nil {
		return nil, err
	}
	if _, err := requireEnv(ctx, auth.PermStackWrite, s.EnvironmentID); err != nil {
		return nil, err
	}
	b := req.Body
	msg := strings.TrimSpace(strings.ReplaceAll(b.Message, "\r\n", "\n"))
	if firstLine(msg) == "" || len(msg) > maxCommitMsg {
		return nil, badRequest(fmt.Sprintf("Commit-Nachricht: 1 bis %d Zeichen, erste Zeile nicht leer", maxCommitMsg))
	}
	if !b.Mode.Valid() {
		return nil, badRequest("Modus: direct oder request")
	}
	if b.Provider != nil && !gitsync.ValidProvider(gitsync.Provider(*b.Provider)) {
		return nil, badRequest("Unbekannter Anbieter")
	}
	newBranch := strings.TrimSpace(deref(b.Branch))
	if b.Mode == api.GitWritebackRequestModeRequest && !validBranch(newBranch) {
		return nil, badRequest("Ungültiger Name für den neuen Branch")
	}
	if strings.TrimSpace(b.BaseCommit) == "" {
		return nil, badRequest("baseCommit fehlt")
	}

	l := h.git.lock(s.ID)
	l.Lock()
	defer l.Unlock()
	// Read again under the lock: a sync may just have changed the draft.
	if s, err = h.opts.Store.GetStack(ctx, s.ID); err != nil {
		return nil, err
	}
	g, err := h.opts.Store.GetStackGit(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	if int64(b.DraftVersion) != s.DraftVersion {
		return nil, errStatus(http.StatusConflict, "draft_conflict",
			fmt.Sprintf("Der Entwurf wurde inzwischen geändert (Version %d); bitte den Dialog neu öffnen", s.DraftVersion))
	}
	if err := checkStackContent(s.DraftCompose, s.DraftEnv); err != nil {
		return nil, err
	}
	src, err := h.gitSource(ctx, g)
	if err != nil {
		return nil, gitError(err)
	}
	branch, _, err := gitsync.Branch(ctx, src)
	if err != nil {
		if errors.Is(err, gitsync.ErrNotBranch) {
			return nil, errStatus(http.StatusUnprocessableEntity, "not_a_branch",
				"Die Git-Quelle zeigt auf einen Tag; Änderungen lassen sich nur auf einen Branch schreiben")
		}
		return nil, gitError(err)
	}
	if newBranch == branch {
		return nil, badRequest("Der neue Branch muss sich vom Ziel-Branch unterscheiden")
	}
	src.Ref = branch
	files := map[string]string{g.ComposePath: s.DraftCompose}
	if g.EnvPath != "" {
		files[g.EnvPath] = s.DraftEnv
	}
	spec := gitsync.PushSpec{Source: src, Files: files, Message: msg + "\n", Author: h.authorOf(ctx, p.User),
		Committer: h.committer(ctx), ExpectHead: strings.TrimSpace(b.BaseCommit)}
	if !deref(b.Force) && g.SyncedCommit != "" {
		spec.Check = func(prev map[string]string) error {
			if contentHash(prev[g.ComposePath]) != g.SyncedComposeHash || (g.EnvPath != "" && contentHash(prev[g.EnvPath]) != g.SyncedEnvHash) {
				return errRemoteChanged
			}
			return nil
		}
	}
	if b.Mode == api.GitWritebackRequestModeRequest {
		spec.Branch = newBranch
	}

	audit := auditEntry{Action: "git.writeback", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: s.EnvironmentID,
		Details: map[string]any{"mode": string(b.Mode), "repoUrl": redactURL(g.RepoURL), "baseBranch": branch, "draftVersion": s.DraftVersion,
			"force": deref(b.Force)}}
	if spec.Branch != "" {
		audit.Details["branch"] = spec.Branch
	}
	res, err := gitsync.Push(ctx, spec)
	if err != nil {
		err = writebackError(err)
		audit.Outcome, audit.Details["error"] = outcomeFailure, truncate(err.Error(), 500)
		var he *httpError
		if errors.As(err, &he) {
			audit.Details["error"] = he.Code
		}
		h.audit(ctx, audit)
		return nil, err
	}
	audit.Details["commit"] = res.Commit
	out := api.GitWritebackResult{Mode: api.GitWritebackResultMode(b.Mode), Commit: res.Commit, Branch: res.Branch, BaseBranch: res.BaseBranch}

	if b.Mode == api.GitWritebackRequestModeDirect {
		// The draft is what the branch holds now: no local changes, and the
		// new commit is not news for the next webhook or poll.
		if err := h.opts.Store.MarkStackGitSynced(ctx, s.ID, res.Commit, contentHash(s.DraftCompose), contentHash(s.DraftEnv)); err != nil {
			return nil, err
		}
		none := ""
		if err := h.opts.Store.RecordStackGitCheck(ctx, s.ID, store.GitCheck{Commit: res.Commit, Message: truncate(firstLine(msg), 500),
			PendingCommit: &none, At: time.Now()}); err != nil {
			return nil, err
		}
		out.Synced = true
		audit.Outcome = outcomeSuccess
		h.audit(ctx, audit)
		return api.WriteStackGitBack200JSONResponse(out), nil
	}

	// New branch: open the pull/merge request through the provider API.
	provider, ref, _, ok := providerFor(g.RepoURL, b.Provider)
	r := store.GitRequest{ID: uuid.NewString(), StackID: s.ID, Provider: string(provider), Branch: res.Branch, TargetBranch: branch,
		Commit: res.Commit, Draft: deref(b.Draft), DeployAfterMerge: deref(b.DeployAfterMerge), ComposeHash: contentHash(s.DraftCompose),
		EnvHash: contentHash(s.DraftEnv), State: store.GitRequestOpen, CreatedAt: time.Now(), CreatedBy: p.User.Username}
	token := ""
	if src.Credential != nil && src.Credential.Kind == store.GitCredentialHTTPS {
		token = src.Credential.Secret
	}
	switch {
	case !ok || provider == "":
		out.RequestError = ptr("Anbieter unbekannt: der Branch wurde gepusht, den Pull Request bitte im Repository öffnen")
	case token == "":
		out.RequestError = ptr("Ohne HTTPS-Token kein Zugriff auf die API des Anbieters: den Request bitte im Browser öffnen")
		r.URL = gitsync.CompareURL(provider, ref, res.Branch, branch)
	default:
		title := firstLine(msg)
		body := strings.TrimSpace(strings.TrimPrefix(msg, title))
		if body != "" {
			body += "\n\n"
		}
		body += fmt.Sprintf("Geschrieben mit CON10ER aus dem Stack %s.", s.Name)
		rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		pr, err := gitsync.NewProviderClient(provider, ref, token, h.opts.GitAllowPrivate).OpenRequest(rctx, gitsync.RequestSpec{Title: title, Body: body,
			Head: res.Branch, Base: branch, Draft: r.Draft})
		cancel()
		if err != nil {
			out.RequestError = ptr(truncate(err.Error(), 300))
			r.URL = gitsync.CompareURL(provider, ref, res.Branch, branch)
		} else {
			r.Number, r.URL = pr.Number, pr.URL
		}
	}
	if err := h.opts.Store.CreateGitRequest(ctx, r); err != nil {
		return nil, err
	}
	out.Request = ptr(toAPIGitRequest(r))
	audit.Outcome = outcomeSuccess
	audit.Details["provider"], audit.Details["requestUrl"], audit.Details["deployAfterMerge"] = r.Provider, r.URL, r.DeployAfterMerge
	if out.RequestError != nil {
		audit.Details["requestError"] = *out.RequestError
	}
	h.audit(ctx, audit)
	return api.WriteStackGitBack200JSONResponse(out), nil
}

// closeMergedRequests marks open requests whose content arrived with a sync
// as merged. It reports whether one of them asked for a deploy.
func (h *handlers) closeMergedRequests(ctx context.Context, s store.Stack, g store.StackGit, res gitsync.Result, env string) bool {
	open, err := h.opts.Store.ListGitRequests(ctx, s.ID, true)
	if err != nil || len(open) == 0 {
		return false
	}
	ch, eh := contentHash(res.Compose), contentHash(env)
	deploy := false
	for _, r := range open {
		if r.ComposeHash != ch || (g.EnvPath != "" && r.EnvHash != eh) {
			continue
		}
		closed, err := h.opts.Store.CloseGitRequest(ctx, r.ID, store.GitRequestMerged, res.Commit, time.Now())
		if err != nil || !closed {
			continue
		}
		deploy = deploy || r.DeployAfterMerge
		h.audit(ctx, auditEntry{Action: "git.request.merged", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
			EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"branch": r.Branch, "url": r.URL,
				"commit": res.Commit, "deployAfterMerge": r.DeployAfterMerge}})
	}
	return deploy
}
