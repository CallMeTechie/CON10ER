package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
	"golang.org/x/time/rate"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/gitsync"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/vault"
	"github.com/callmetechie/con10er/internal/webhook"
)

const (
	gitMinPoll      = 60
	gitMaxPoll      = 7 * 24 * 3600
	gitPollParallel = 4
)

// gitState coordinates Git work per stack.
type gitState struct {
	mu      sync.Mutex
	locks   map[string]*sync.Mutex // serialises syncs of a stack
	running map[string]bool        // automatic job (webhook/poll) running
	again   map[string]bool        // a webhook arrived while the job ran
	limits  map[string]*rate.Limiter
	all     *rate.Limiter
	replay  webhook.ReplayGuard
	dummy   []byte // verifies deliveries for unknown stacks (timing)
	pollSem chan struct{}
}

func newGitState() *gitState {
	d := make([]byte, 32)
	_, _ = rand.Read(d)
	return &gitState{locks: map[string]*sync.Mutex{}, running: map[string]bool{}, again: map[string]bool{},
		limits: map[string]*rate.Limiter{}, all: rate.NewLimiter(20, 100), replay: webhook.ReplayGuard{TTL: 24 * time.Hour},
		dummy: d, pollSem: make(chan struct{}, gitPollParallel)}
}

func (g *gitState) lock(stackID string) *sync.Mutex {
	g.mu.Lock()
	defer g.mu.Unlock()
	l := g.locks[stackID]
	if l == nil {
		l = &sync.Mutex{}
		g.locks[stackID] = l
	}
	return l
}

// limiter allows 10 deliveries at once and one every 2 seconds per stack.
func (g *gitState) limiter(stackID string) *rate.Limiter {
	g.mu.Lock()
	defer g.mu.Unlock()
	l := g.limits[stackID]
	if l == nil {
		l = rate.NewLimiter(rate.Every(2*time.Second), 10)
		g.limits[stackID] = l
	}
	return l
}

// runJob runs fn in the background unless a job for the stack is running.
// With coalesce, a busy stack runs fn once more after the current job.
func (g *gitState) runJob(stackID string, coalesce bool, fn func()) {
	g.mu.Lock()
	if g.running[stackID] {
		if coalesce {
			g.again[stackID] = true
		}
		g.mu.Unlock()
		return
	}
	g.running[stackID] = true
	g.mu.Unlock()
	go func() {
		for {
			fn()
			g.mu.Lock()
			if !g.again[stackID] {
				delete(g.running, stackID)
				g.mu.Unlock()
				return
			}
			delete(g.again, stackID)
			g.mu.Unlock()
		}
	}()
}

func contentHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// localChanges reports whether the draft was edited since the last sync.
// The .env only counts when it comes from the repository.
func localChanges(s store.Stack, g store.StackGit) bool {
	if g.SyncedCommit == "" {
		return false
	}
	return contentHash(s.DraftCompose) != g.SyncedComposeHash || (g.EnvPath != "" && contentHash(s.DraftEnv) != g.SyncedEnvHash)
}

func shortSHA(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

var (
	errGitNotConnected = errStatus(http.StatusNotFound, "not_connected", "Der Stack ist nicht mit Git verbunden")
	errLocalChanges    = errStatus(http.StatusConflict, "local_changes",
		"Der Entwurf wurde seit dem letzten Git-Abgleich bearbeitet; zum Überschreiben „force“ verwenden")
	errSecretsMissing = errStatus(http.StatusNotImplemented, "secrets_unavailable", "Kein Schlüssel für Secrets konfiguriert")
	refRE             = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,255}$`)
)

func webhookAAD(stackID string) string { return "git-webhook/" + stackID }

// loadStackGit returns stack, environment and Git source if the caller holds perm.
func (h *handlers) loadStackGit(ctx context.Context, perm, stackID string) (store.Stack, store.Environment, store.StackGit, error) {
	s, e, err := h.loadStack(ctx, perm, stackID)
	if err != nil {
		return s, e, store.StackGit{}, err
	}
	g, err := h.opts.Store.GetStackGit(ctx, s.ID)
	if isStoreNotFound(err) {
		return s, e, g, errGitNotConnected
	}
	return s, e, g, err
}

// gitError turns a Git failure into an API error.
func gitError(err error) error {
	var he *httpError
	switch {
	case errors.As(err, &he):
		return err
	case errors.Is(err, gitsync.ErrPrivateHost):
		return errStatus(http.StatusBadRequest, "private_host",
			"Das Repository liegt in einem privaten Netz; erlauben mit CON10ER_GIT_ALLOW_PRIVATE=true")
	case errors.Is(err, gitsync.ErrNotFound):
		return errStatus(http.StatusUnprocessableEntity, "git_file_not_found", "Git: "+err.Error())
	}
	return errStatus(http.StatusBadGateway, "git_failed", "Git: "+err.Error())
}

// gitSource builds what gitsync needs, decrypting the credential.
func (h *handlers) gitSource(ctx context.Context, g store.StackGit) (gitsync.Source, error) {
	if err := gitsync.CheckURL(ctx, g.RepoURL, h.opts.GitAllowFile, h.opts.GitAllowPrivate); err != nil {
		return gitsync.Source{}, err
	}
	src := gitsync.Source{URL: g.RepoURL, Ref: g.Ref, Path: g.ComposePath, EnvPath: g.EnvPath, AllowPrivate: h.opts.GitAllowPrivate,
		Group: h.stackTenant(ctx, g.StackID)}
	if g.CredentialID != "" {
		c, err := h.opts.Store.GetGitCredential(ctx, g.CredentialID)
		if err != nil {
			return src, fmt.Errorf("credential: %w", err)
		}
		if h.opts.Secrets == nil {
			return src, errors.New("secret key not configured")
		}
		// Through the vault: checks the rules and writes the usage log.
		m, release, err := h.vaultService().Use(ctx, c.ID, h.gitPurpose(ctx, g))
		if err != nil {
			return src, err
		}
		src.Credential = &gitsync.Credential{Kind: m.AuthMode, Username: m.Username, Secret: string(m.Secret), KnownHostKey: m.KnownHosts}
		release()
	}
	return src, nil
}

// stackTenant returns the tenant of a stack ("" if unknown).
func (h *handlers) stackTenant(ctx context.Context, stackID string) string {
	uctx := store.Unscoped(ctx)
	s, err := h.opts.Store.GetStack(uctx, stackID)
	if err != nil {
		return ""
	}
	e, err := h.opts.Store.GetEnvironment(uctx, s.EnvironmentID)
	if err != nil {
		return ""
	}
	return e.TenantID
}

// recordGitError stores a failed check; a new error is audited.
func (h *handlers) recordGitError(ctx context.Context, s store.Stack, g store.StackGit, trigger string, err error) {
	msg := err.Error()
	var he *httpError
	if errors.As(err, &he) {
		msg = he.Message
	}
	msg = truncate(msg, 1000)
	if rerr := h.opts.Store.RecordStackGitCheck(ctx, s.ID, store.GitCheck{Error: msg, At: time.Now()}); rerr != nil {
		h.log.ErrorContext(ctx, "record git check", "error", rerr)
	}
	if msg != g.LastError || trigger == "manual" {
		h.audit(ctx, auditEntry{Action: "git.sync", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
			EnvironmentID: s.EnvironmentID, Outcome: outcomeFailure, Details: map[string]any{"trigger": trigger, "error": msg}})
	}
	if msg != g.LastError {
		h.notify(ctx, s.EnvironmentID, message{event: eventGitSyncFailed, severity: sevError,
			title: fmt.Sprintf("Git-Abgleich von Stack %s fehlgeschlagen", s.Name), body: msg, link: "/stacks/" + s.ID})
	}
}

type syncOpts struct {
	force, dryRun bool
	trigger       string // manual, webhook, poll
}

type syncOutcome struct {
	res              gitsync.Result
	changed, updated bool
	local            bool
	prevCompose      string
	prevEnv          string
	newEnv           string
	version          int64
	envFromRepo      bool
	// deployMerged: the sync brought a request from the editor that asked
	// for a deploy after its merge.
	deployMerged bool
}

// gitSync fetches the repository and writes compose file (and .env) into
// the draft unless the draft has local changes.
func (h *handlers) gitSync(ctx context.Context, stackID string, o syncOpts) (syncOutcome, error) {
	l := h.git.lock(stackID)
	l.Lock()
	defer l.Unlock()
	var out syncOutcome
	s, err := h.opts.Store.GetStack(ctx, stackID)
	if err != nil {
		return out, err
	}
	g, err := h.opts.Store.GetStackGit(ctx, stackID)
	if isStoreNotFound(err) {
		return out, errGitNotConnected
	}
	if err != nil {
		return out, err
	}
	src, err := h.gitSource(ctx, g)
	if err == nil {
		out.res, err = gitsync.Fetch(ctx, src)
	}
	if err != nil {
		err = gitError(err)
		h.recordGitError(ctx, s, g, o.trigger, err)
		return out, err
	}
	// The draft may have changed while fetching.
	if s, err = h.opts.Store.GetStack(ctx, stackID); err != nil {
		return out, err
	}
	out.prevCompose, out.prevEnv, out.version, out.envFromRepo = s.DraftCompose, s.DraftEnv, s.DraftVersion, g.EnvPath != ""
	out.newEnv = s.DraftEnv
	if out.envFromRepo {
		out.newEnv = out.res.Env
	}
	out.changed = out.res.Compose != s.DraftCompose || out.newEnv != s.DraftEnv
	out.local = localChanges(s, g)
	check := store.GitCheck{Commit: out.res.Commit, Message: truncate(out.res.Message, 500), At: time.Now()}
	if o.dryRun {
		check.Error = g.LastError
		return out, h.opts.Store.RecordStackGitCheck(ctx, s.ID, check)
	}
	audit := auditEntry{Action: "git.sync", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: s.EnvironmentID,
		Details: map[string]any{"trigger": o.trigger, "commit": out.res.Commit}}
	if out.changed && out.local && !o.force {
		check.PendingCommit, check.Error = &out.res.Commit, "Lokale Änderungen im Entwurf – Git-Stand nicht übernommen"
		if err := h.opts.Store.RecordStackGitCheck(ctx, s.ID, check); err != nil {
			return out, err
		}
		if g.PendingCommit != out.res.Commit || o.trigger == "manual" {
			audit.Outcome, audit.Details["error"] = outcomeFailure, "local_changes"
			h.audit(ctx, audit)
		}
		return out, errLocalChanges
	}
	if out.changed {
		if err := checkStackContent(out.res.Compose, out.newEnv); err != nil {
			h.recordGitError(ctx, s, g, o.trigger, err)
			return out, err
		}
		v, err := h.opts.Store.SaveStackDraft(ctx, s.ID, out.res.Compose, out.newEnv, s.DraftVersion, actorName(ctx), time.Now())
		if errors.Is(err, store.ErrVersionConflict) {
			return out, errStatus(http.StatusConflict, "draft_conflict", "Der Entwurf wurde gerade geändert; bitte erneut versuchen")
		}
		if err != nil {
			return out, err
		}
		out.updated, out.version = true, v
	}
	if err := h.opts.Store.MarkStackGitSynced(ctx, s.ID, out.res.Commit, contentHash(out.res.Compose), contentHash(out.newEnv)); err != nil {
		return out, err
	}
	none := ""
	check.PendingCommit = &none
	if err := h.opts.Store.RecordStackGitCheck(ctx, s.ID, check); err != nil {
		return out, err
	}
	out.deployMerged = h.closeMergedRequests(ctx, s, g, out.res, out.newEnv)

	if out.updated || o.trigger == "manual" || g.LastError != "" {
		audit.Outcome = outcomeSuccess
		audit.Details["changed"], audit.Details["updated"] = out.changed, out.updated
		if out.updated && out.local {
			audit.Details["overwroteLocalChanges"] = true
		}
		h.audit(ctx, audit)
	}
	return out, nil
}

func toAPISync(o syncOutcome) api.GitSyncResult {
	r := api.GitSyncResult{Commit: o.res.Commit, Message: nonEmpty(o.res.Message), Author: nonEmpty(o.res.Author),
		Changed: o.changed, Updated: o.updated, LocalChanges: o.local, Compose: o.res.Compose, PreviousCompose: o.prevCompose,
		PreviousEnv: ptr(o.prevEnv), DraftVersion: int(o.version)}
	if !o.res.When.IsZero() {
		r.CommittedAt = ptr(o.res.When.UTC())
	}
	if o.envFromRepo {
		r.Env = ptr(o.res.Env)
	}
	return r
}

func (h *handlers) webhookURL(ctx context.Context, stackID string) string {
	return h.publicURL(ctx) + "/hooks/git/" + stackID
}

func (h *handlers) toAPIStackGit(ctx context.Context, s store.Stack, g store.StackGit) api.StackGit {
	out := api.StackGit{RepoUrl: g.RepoURL, Ref: nonEmpty(g.Ref), ComposePath: g.ComposePath, EnvPath: nonEmpty(g.EnvPath),
		CredentialId: nonEmpty(g.CredentialID), AutoDeploy: g.AutoDeploy, PollIntervalSeconds: g.PollIntervalSeconds,
		WebhookConfigured: g.WebhookSecret != nil, WebhookUrl: h.webhookURL(ctx, s.ID), LastCommit: nonEmpty(g.LastCommit),
		LastCommitMessage: nonEmpty(g.LastCommitMessage), LastCheckedAt: g.LastCheckedAt, LastError: nonEmpty(g.LastError),
		PendingCommit: nonEmpty(g.PendingCommit), SyncedCommit: nonEmpty(g.SyncedCommit), DeployedCommit: nonEmpty(g.DeployedCommit),
		LocalChanges: localChanges(s, g), UpdatedAt: g.UpdatedAt, UpdatedBy: nonEmpty(g.UpdatedBy)}
	if g.CredentialID != "" {
		if c, err := h.opts.Store.GetGitCredential(ctx, g.CredentialID); err == nil {
			out.CredentialName = ptr(c.Name)
		}
	}
	return out
}

func (h *handlers) GetStackGit(ctx context.Context, req api.GetStackGitRequestObject) (api.GetStackGitResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, g, err := h.loadStackGit(ctx, auth.PermGitRead, req.StackId)
	if err != nil {
		return nil, err
	}
	return api.GetStackGit200JSONResponse(h.toAPIStackGit(ctx, s, g)), nil
}

// redactURL removes user information from a repository URL.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}

func checkRepoURL(raw string) error {
	if len(raw) > 2048 {
		return badRequest("Die Repository-URL ist zu lang")
	}
	if u, err := url.Parse(raw); err == nil && u.User != nil {
		if _, hasPw := u.User.Password(); hasPw {
			return badRequest("Zugangsdaten gehören nicht in die URL, sondern in die Git-Zugangsdaten")
		}
	}
	return nil
}

func (h *handlers) PutStackGit(ctx context.Context, req api.PutStackGitRequestObject) (api.PutStackGitResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	s, _, err := h.loadStack(ctx, auth.PermGitManage, req.StackId)
	if err != nil {
		return nil, err
	}
	old, err := h.opts.Store.GetStackGit(ctx, s.ID)
	isNew := isStoreNotFound(err)
	if err != nil && !isNew {
		return nil, err
	}
	b := req.Body
	g := store.StackGit{StackID: s.ID, RepoURL: strings.TrimSpace(b.RepoUrl), Ref: strings.TrimSpace(deref(b.Ref)),
		ComposePath: strings.TrimSpace(deref(b.ComposePath)), EnvPath: strings.TrimSpace(deref(b.EnvPath)),
		CredentialID: strings.TrimSpace(deref(b.CredentialId)), AutoDeploy: deref(b.AutoDeploy), PollIntervalSeconds: deref(b.PollIntervalSeconds),
		UpdatedAt: time.Now(), UpdatedBy: p.User.Username}
	if err := checkRepoURL(g.RepoURL); err != nil {
		return nil, err
	}
	if err := gitsync.ValidateURL(g.RepoURL, h.opts.GitAllowFile); err != nil {
		return nil, badRequest("Ungültige Repository-URL: " + err.Error())
	}
	if g.CredentialID != "" && strings.HasPrefix(strings.ToLower(g.RepoURL), "http://") {
		return nil, errStatus(http.StatusBadRequest, "insecure_url", "Zugangsdaten werden nicht über unverschlüsseltes HTTP gesendet – bitte https:// verwenden")
	}
	if g.Ref != "" && (!refRE.MatchString(g.Ref) || strings.Contains(g.Ref, "..") || strings.HasPrefix(g.Ref, "-") ||
		strings.HasPrefix(g.Ref, "/") || strings.HasSuffix(g.Ref, "/")) {
		return nil, badRequest("Ungültiger Branch- oder Tag-Name")
	}
	if g.ComposePath == "" {
		g.ComposePath = "compose.yaml"
	}
	if g.ComposePath, err = gitsync.CleanPath(g.ComposePath); err != nil {
		return nil, badRequest("Pfad der Compose-Datei: " + err.Error())
	}
	if g.EnvPath != "" {
		if g.EnvPath, err = gitsync.CleanPath(g.EnvPath); err != nil {
			return nil, badRequest("Pfad der .env-Datei: " + err.Error())
		}
	}
	if g.PollIntervalSeconds != 0 && (g.PollIntervalSeconds < gitMinPoll || g.PollIntervalSeconds > gitMaxPoll) {
		return nil, badRequest(fmt.Sprintf("Abfrageintervall: 0 (aus) oder %d bis %d Sekunden", gitMinPoll, gitMaxPoll))
	}
	credName := ""
	if g.CredentialID != "" {
		c, err := h.opts.Store.GetGitCredential(ctx, g.CredentialID)
		if isStoreNotFound(err) {
			return nil, badRequest("Unbekannte Git-Zugangsdaten")
		}
		if err != nil {
			return nil, err
		}
		credName = c.Name
		// A credential sent to a new place could leak; only global Git managers may do that.
		if (isNew || g.CredentialID != old.CredentialID || g.RepoURL != old.RepoURL) && !p.Grants.Has(auth.PermGitManage) {
			return nil, errStatus(http.StatusForbidden, "forbidden",
				"Git-Zugangsdaten zuweisen oder die URL eines Stacks mit Zugangsdaten ändern erfordert git:manage global")
		}
	}
	if err := gitsync.CheckURL(ctx, g.RepoURL, h.opts.GitAllowFile, h.opts.GitAllowPrivate); err != nil {
		if errors.Is(err, gitsync.ErrPrivateHost) {
			return nil, gitError(err)
		}
		return nil, badRequest("Repository-Host: " + err.Error())
	}
	reset := isNew || g.RepoURL != old.RepoURL || g.Ref != old.Ref || g.ComposePath != old.ComposePath || g.EnvPath != old.EnvPath
	if err := h.opts.Store.PutStackGit(ctx, g, reset); err != nil {
		return nil, err
	}
	action := "git.configure"
	if isNew {
		action = "git.connect"
	}
	h.audit(ctx, auditEntry{Action: action, ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: s.EnvironmentID,
		Outcome: outcomeSuccess, Details: map[string]any{"repoUrl": redactURL(g.RepoURL), "ref": g.Ref, "composePath": g.ComposePath,
			"envPath": g.EnvPath, "credential": credName, "autoDeploy": g.AutoDeploy, "pollIntervalSeconds": g.PollIntervalSeconds}})
	g, err = h.opts.Store.GetStackGit(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	return api.PutStackGit200JSONResponse(h.toAPIStackGit(ctx, s, g)), nil
}

func (h *handlers) DeleteStackGit(ctx context.Context, req api.DeleteStackGitRequestObject) (api.DeleteStackGitResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, g, err := h.loadStackGit(ctx, auth.PermGitManage, req.StackId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteStackGit(ctx, s.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "git.disconnect", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"repoUrl": redactURL(g.RepoURL)}})
	return api.DeleteStackGit204Response{}, nil
}

func (h *handlers) SyncStackGit(ctx context.Context, req api.SyncStackGitRequestObject) (api.SyncStackGitResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, _, _, err := h.loadStackGit(ctx, auth.PermGitManage, req.StackId)
	if err != nil {
		return nil, err
	}
	o := syncOpts{trigger: "manual"}
	if req.Body != nil {
		o.force, o.dryRun = deref(req.Body.Force), deref(req.Body.DryRun)
	}
	out, err := h.gitSync(ctx, s.ID, o)
	if err != nil {
		return nil, err
	}
	return api.SyncStackGit200JSONResponse(toAPISync(out)), nil
}

func (h *handlers) ApplyStackGit(ctx context.Context, req api.ApplyStackGitRequestObject) (api.ApplyStackGitResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	s, e, _, err := h.loadStackGit(ctx, auth.PermGitManage, req.StackId)
	if err != nil {
		return nil, err
	}
	if _, err := requireEnv(ctx, auth.PermStackDeploy, s.EnvironmentID); err != nil {
		return nil, err
	}
	if h.opts.Compose == nil {
		return nil, errComposeMissing
	}
	if _, err := h.dockerHostFor(e); err != nil {
		return nil, err
	}
	if h.ops.get(s.ID) != nil {
		return nil, errStatus(http.StatusConflict, "busy", "Für diesen Stack läuft bereits ein Vorgang")
	}
	o := syncOpts{trigger: "manual"}
	pull := false
	if req.Body != nil {
		o.force, pull = deref(req.Body.Force), deref(req.Body.Pull)
	}
	out, err := h.gitSync(ctx, s.ID, o)
	if err != nil {
		return nil, err
	}
	// The synced draft waits for four eyes when the deploy rule covers the host.
	if _, on := h.fourEyesRule(ctx, store.RuleDeploy, e.ID); on && !approvedByFourEyes(ctx) {
		cur, err := h.opts.Store.GetStack(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		return nil, h.fileFourEyes(ctx, fmt.Sprintf("Git-Deploy %s (%s) auf %s", s.Name, shortSHA(out.res.Commit), e.Name), toolFourEyesDeploy,
			fourEyesDeployArgs{StackID: s.ID, Pull: pull, GitCommit: out.res.Commit, DraftVersion: cur.DraftVersion})
	}
	op, err := h.gitDeploy(ctx, s.ID, out.res.Commit, pull, o.trigger)
	if err != nil {
		return nil, err
	}
	return api.ApplyStackGit202JSONResponse{Sync: toAPISync(out), Operation: op}, nil
}

// gitDeploy deploys the draft (just synced from commit) and records the commit.
func (h *handlers) gitDeploy(ctx context.Context, stackID, commit string, pull bool, trigger string) (api.StackOperation, error) {
	op, _, err := h.gitDeployWait(ctx, stackID, commit, pull, trigger)
	return op, err
}

// gitDeployWait is gitDeploy returning the running operation.
func (h *handlers) gitDeployWait(ctx context.Context, stackID, commit string, pull bool, trigger string) (api.StackOperation, *liveOp, error) {
	s, err := h.opts.Store.GetStack(ctx, stackID)
	if err != nil {
		return api.StackOperation{}, nil, err
	}
	e, err := h.opts.Store.GetEnvironment(ctx, s.EnvironmentID)
	if err != nil {
		return api.StackOperation{}, nil, err
	}
	audit := auditEntry{Action: "git.deploy", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name, EnvironmentID: s.EnvironmentID,
		Details: map[string]any{"commit": commit, "trigger": trigger}}
	op, live, err := h.deploy(ctx, s, e, deployment{kind: "deploy", compose: s.DraftCompose, env: s.DraftEnv, pull: pull,
		comment: "Git " + shortSHA(commit)})
	if err != nil {
		// Automatic runs record the error (audited when it changes) instead.
		if trigger == "manual" {
			audit.Outcome, audit.Details["error"] = outcomeFailure, err.Error()
			h.audit(ctx, audit)
		}
		return op, nil, err
	}
	if err := h.opts.Store.SetStackGitDeployed(ctx, s.ID, commit); err != nil {
		h.log.ErrorContext(ctx, "record git deploy", "error", err)
	}
	audit.Outcome, audit.Details["operation"] = outcomeSuccess, op.Id
	h.audit(ctx, audit)
	return op, live, nil
}

// gitAutomatic syncs after a webhook or a new commit found by polling and
// deploys when the stack deploys automatically.
func (h *handlers) gitAutomatic(ctx context.Context, stackID, trigger string) {
	out, err := h.gitSync(ctx, stackID, syncOpts{trigger: trigger})
	if err != nil {
		if !errors.Is(err, errLocalChanges) && !errors.Is(err, errGitNotConnected) && ctx.Err() == nil {
			h.log.WarnContext(ctx, "git sync failed", "stack", stackID, "trigger", trigger, "error", err)
		}
		return
	}
	g, err := h.opts.Store.GetStackGit(ctx, stackID)
	if err != nil || (!g.AutoDeploy && !out.deployMerged) || out.res.Commit == g.DeployedCommit {
		return
	}
	s, err := h.opts.Store.GetStack(ctx, stackID)
	if err != nil {
		return
	}
	// Nothing to do if the active revision already has this content.
	if s.ActiveRevision != nil {
		if r, err := h.opts.Store.GetStackRevision(ctx, s.ID, *s.ActiveRevision); err == nil && r.Compose == s.DraftCompose && r.Env == s.DraftEnv {
			_ = h.opts.Store.SetStackGitDeployed(ctx, s.ID, out.res.Commit)
			return
		}
	}
	// With the deploy rule of four eyes the commit becomes a request for the
	// person who set up the Git connection; nothing is deployed directly.
	if _, on := h.fourEyesRule(ctx, store.RuleDeploy, s.EnvironmentID); on {
		by := g.UpdatedBy
		if by == "" {
			by = g.CreatedBy
		}
		title := fmt.Sprintf("Git-Deploy %s (%s)", s.Name, shortSHA(out.res.Commit))
		if err := h.fileAutoDeploy(ctx, s, by, title, fourEyesDeployArgs{StackID: s.ID, GitCommit: out.res.Commit,
			DraftVersion: s.DraftVersion, Comment: "Git " + shortSHA(out.res.Commit)}); err != nil {
			h.recordGitError(ctx, s, g, trigger, fmt.Errorf("Auto-Deploy (Vier-Augen): %w", err))
		}
		return
	}
	if _, err := h.gitDeploy(ctx, stackID, out.res.Commit, false, trigger); err != nil {
		h.recordGitError(ctx, s, g, trigger, fmt.Errorf("Auto-Deploy: %w", err))
	}
}

func (h *handlers) RotateStackGitWebhookSecret(ctx context.Context, req api.RotateStackGitWebhookSecretRequestObject) (api.RotateStackGitWebhookSecretResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if h.opts.Secrets == nil {
		return nil, errSecretsMissing
	}
	s, _, _, err := h.loadStackGit(ctx, auth.PermGitManage, req.StackId)
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	secret := "c10wh_" + base64.RawURLEncoding.EncodeToString(raw)
	if err := h.opts.Store.SetStackGitWebhookSecret(ctx, s.ID, h.opts.Secrets.Seal([]byte(secret), webhookAAD(s.ID)), time.Now(), p.User.Username); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "git.webhook.rotate", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess})
	return api.RotateStackGitWebhookSecret200JSONResponse{Secret: secret, Url: h.webhookURL(ctx, s.ID)}, nil
}

func (h *handlers) DeleteStackGitWebhookSecret(ctx context.Context, req api.DeleteStackGitWebhookSecretRequestObject) (api.DeleteStackGitWebhookSecretResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	s, _, _, err := h.loadStackGit(ctx, auth.PermGitManage, req.StackId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.SetStackGitWebhookSecret(ctx, s.ID, nil, time.Now(), p.User.Username); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "git.webhook.delete", ResourceType: "stack", ResourceID: s.ID, ResourceName: s.Name,
		EnvironmentID: s.EnvironmentID, Outcome: outcomeSuccess})
	return api.DeleteStackGitWebhookSecret204Response{}, nil
}

// --- credentials ---

func toAPIGitCredential(c store.GitCredential, usedBy int) api.GitCredential {
	out := api.GitCredential{Id: c.ID, Name: c.Name, Kind: api.GitCredentialKind(c.Kind), Username: nonEmpty(c.Username),
		HasSecret: len(c.Secret) > 0, PublicKey: nonEmpty(c.PublicKey), KnownHosts: nonEmpty(c.KnownHosts), UsedBy: usedBy,
		CreatedBy: c.CreatedBy, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
	if c.PublicKey != "" {
		if pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(c.PublicKey)); err == nil {
			out.Fingerprint = ptr(ssh.FingerprintSHA256(pk))
		}
	}
	return out
}

func canListCredentials(p *principal) bool {
	if p.Grants.Has(auth.PermGitRead) || p.Grants.Has(auth.PermGitManage) {
		return true
	}
	for _, perms := range p.Grants.Environments() {
		for _, perm := range perms {
			if perm == auth.PermGitManage {
				return true
			}
		}
	}
	return false
}

func (h *handlers) ListGitCredentials(ctx context.Context, _ api.ListGitCredentialsRequestObject) (api.ListGitCredentialsResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !canListCredentials(p) {
		return nil, errForbidden
	}
	list, err := h.opts.Store.ListGitCredentials(ctx)
	if err != nil {
		return nil, err
	}
	use, err := h.opts.Store.GitCredentialUsage(ctx)
	if err != nil {
		return nil, err
	}
	out := make(api.ListGitCredentials200JSONResponse, 0, len(list))
	for _, c := range list {
		out = append(out, toAPIGitCredential(c, use[c.ID]))
	}
	return out, nil
}

// setCredentialSecret checks and stores the secret part of a credential.
func (h *handlers) setCredentialSecret(c *store.GitCredential, secret string, generate bool) error {
	switch c.Kind {
	case store.GitCredentialHTTPS:
		if generate {
			return badRequest("Schlüssel erzeugen gibt es nur für SSH")
		}
		if secret == "" {
			return badRequest("Token oder Passwort fehlt")
		}
		c.PublicKey = ""
	case store.GitCredentialSSH:
		var pub string
		if generate {
			priv, p, _, err := gitsync.GenerateKey("con10er-" + c.Name)
			if err != nil {
				return err
			}
			secret, pub = priv, p
		} else {
			if secret == "" {
				return badRequest("Privater Schlüssel fehlt (oder „generateKey“ verwenden)")
			}
			p, _, err := gitsync.PublicKey(secret)
			if err != nil {
				return badRequest(err.Error())
			}
			pub = p
		}
		c.PublicKey = pub
	}
	if len(secret) > 65536 {
		return badRequest("Secret ist zu lang")
	}
	c.Secret, c.AAD = h.opts.Secrets.Seal([]byte(secret), store.VaultAAD(c.ID)), store.VaultAAD(c.ID)
	return nil
}

func checkCredentialFields(c store.GitCredential) error {
	if c.Name == "" || len(c.Name) > 100 {
		return badRequest("Name: 1 bis 100 Zeichen")
	}
	if len(c.Username) > 255 {
		return badRequest("Benutzername ist zu lang")
	}
	if c.KnownHosts != "" {
		if c.Kind != store.GitCredentialSSH {
			return badRequest("Host-Schlüssel gibt es nur für SSH")
		}
		if len(c.KnownHosts) > 65536 {
			return badRequest("Host-Schlüssel sind zu lang")
		}
		if _, err := gitsync.ParseHostKeys(c.KnownHosts); err != nil {
			return badRequest(err.Error())
		}
	}
	return nil
}

func (h *handlers) CreateGitCredential(ctx context.Context, req api.CreateGitCredentialRequestObject) (api.CreateGitCredentialResponseObject, error) {
	p, err := require(ctx, auth.PermGitManage)
	if err != nil {
		return nil, err
	}
	if h.opts.Secrets == nil {
		return nil, errSecretsMissing
	}
	b := req.Body
	now := time.Now()
	c := store.GitCredential{ID: uuid.NewString(), Name: strings.TrimSpace(b.Name), Kind: string(b.Kind),
		Username: strings.TrimSpace(deref(b.Username)), KnownHosts: strings.TrimSpace(deref(b.KnownHosts)),
		CreatedBy: p.User.Username, CreatedAt: now, UpdatedAt: now}
	if c.Kind != store.GitCredentialHTTPS && c.Kind != store.GitCredentialSSH {
		return nil, badRequest("Art: https oder ssh")
	}
	if err := checkCredentialFields(c); err != nil {
		return nil, err
	}
	if err := h.setCredentialSecret(&c, deref(b.Secret), deref(b.GenerateKey)); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateGitCredential(ctx, c); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Git-Zugangsdaten mit diesem Namen gibt es bereits")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "git.credential.create", ResourceType: "git_credential", ResourceID: c.ID, ResourceName: c.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"kind": c.Kind, "generatedKey": deref(b.GenerateKey)}})
	return api.CreateGitCredential201JSONResponse(toAPIGitCredential(c, 0)), nil
}

func (h *handlers) UpdateGitCredential(ctx context.Context, req api.UpdateGitCredentialRequestObject) (api.UpdateGitCredentialResponseObject, error) {
	if _, err := require(ctx, auth.PermGitManage); err != nil {
		return nil, err
	}
	if h.opts.Secrets == nil {
		return nil, errSecretsMissing
	}
	c, err := h.opts.Store.GetGitCredential(ctx, req.GitCredentialId)
	if isStoreNotFound(err) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Git-Zugangsdaten nicht gefunden")
	}
	if err != nil {
		return nil, err
	}
	b := req.Body
	var changed []string
	if b.Name != nil {
		c.Name, changed = strings.TrimSpace(*b.Name), append(changed, "name")
	}
	if b.Username != nil {
		c.Username, changed = strings.TrimSpace(*b.Username), append(changed, "username")
	}
	if b.KnownHosts != nil {
		c.KnownHosts, changed = strings.TrimSpace(*b.KnownHosts), append(changed, "knownHosts")
	}
	if err := checkCredentialFields(c); err != nil {
		return nil, err
	}
	if b.Secret != nil || deref(b.GenerateKey) {
		if err := h.setCredentialSecret(&c, deref(b.Secret), deref(b.GenerateKey)); err != nil {
			return nil, err
		}
		changed = append(changed, "secret")
	}
	c.UpdatedAt = time.Now()
	if err := h.opts.Store.UpdateGitCredential(ctx, c); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Git-Zugangsdaten mit diesem Namen gibt es bereits")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "git.credential.update", ResourceType: "git_credential", ResourceID: c.ID, ResourceName: c.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"fields": changed}})
	use, _ := h.opts.Store.GitCredentialUsage(ctx)
	return api.UpdateGitCredential200JSONResponse(toAPIGitCredential(c, use[c.ID])), nil
}

func (h *handlers) DeleteGitCredential(ctx context.Context, req api.DeleteGitCredentialRequestObject) (api.DeleteGitCredentialResponseObject, error) {
	if _, err := require(ctx, auth.PermGitManage); err != nil {
		return nil, err
	}
	c, err := h.opts.Store.GetGitCredential(ctx, req.GitCredentialId)
	if isStoreNotFound(err) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Git-Zugangsdaten nicht gefunden")
	}
	if err != nil {
		return nil, err
	}
	use, err := h.opts.Store.GitCredentialUsage(ctx)
	if err != nil {
		return nil, err
	}
	if use[c.ID] > 0 && !deref(req.Params.Force) {
		return nil, errStatus(http.StatusConflict, "in_use", fmt.Sprintf("Die Zugangsdaten werden von %d Stack(s) verwendet", use[c.ID]))
	}
	if err := h.opts.Store.DeleteGitCredential(ctx, c.ID); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "git.credential.delete", ResourceType: "git_credential", ResourceID: c.ID, ResourceName: c.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"usedBy": use[c.ID]}})
	return api.DeleteGitCredential204Response{}, nil
}

// gitPurpose describes a fetch of a Git source for the vault (logged at
// most hourly per stack or catalog).
func (h *handlers) gitPurpose(ctx context.Context, g store.StackGit) vault.Purpose {
	p := vault.Purpose{Actor: vault.Actor{Kind: vault.ActorStack, Name: "Stack", Detail: "Git-Abruf"}, Target: g.RepoURL,
		Action: "Für Git-Abruf eingesetzt", Dedupe: vaultPollDedupe}
	if g.StackID == "" {
		p.Actor = vault.Actor{Kind: vault.ActorSystem, Name: "App-Katalog", Detail: "Git-Abruf"}
		return p
	}
	p.Resource = vault.Resource{Type: "stack", ID: g.StackID}
	if s, err := h.opts.Store.GetStack(store.Unscoped(ctx), g.StackID); err == nil {
		p.Actor.Name, p.Resource.Name = "Stack "+s.Name, s.Name
	}
	return p
}
