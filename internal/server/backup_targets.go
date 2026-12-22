package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

// Backup targets (M15): SFTP with own SSH keys and pinned host keys, and
// the storage usage of targets.

const (
	jobBackupUsage = "backup_usage"
	// sealedKeyAAD binds generated SSH keys handed to the browser.
	sealedKeyAAD = "backup-ssh-key"
	// sealedKeyTTL limits how long a generated key can be used.
	sealedKeyTTL = 24 * time.Hour
	// usageMaxAge is how old a usage measurement may get before the
	// background loop refreshes it.
	usageMaxAge = 12 * time.Hour
	// helperTimeout bounds ssh-keyscan, sftp and df helpers.
	helperTimeout = 2 * time.Minute
)

func sshKeyComment(name string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(name) {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '.', c == '_':
			b.WriteRune(c)
		case c == ' ':
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return "con10er"
	}
	return "con10er@" + b.String()
}

type sealedKey struct {
	Key string `json:"k"`
	At  int64  `json:"t"`
}

// prepareSFTPConfig turns the SSH key fields of a request into the private
// key of in and normalizes the host key.
func (h *handlers) prepareSFTPConfig(r *store.BackupRepository, cfg api.BackupRepositoryConfig, in *restic.Repository) error {
	switch {
	case deref(cfg.SshKeySealed) != "":
		raw, err := base64.StdEncoding.DecodeString(*cfg.SshKeySealed)
		if err != nil {
			return badRequest("sshKeySealed: ungültig")
		}
		b, err := h.opts.Secrets.Open(raw, sealedKeyAAD)
		if err != nil {
			return badRequest("sshKeySealed: ungültig")
		}
		var sk sealedKey
		if json.Unmarshal(b, &sk) != nil || time.Since(time.Unix(sk.At, 0)) > sealedKeyTTL {
			return badRequest("Der erzeugte Schlüssel ist abgelaufen – bitte neu erzeugen")
		}
		in.SSHPrivateKey = sk.Key
	case strings.TrimSpace(in.SSHPrivateKey) != "":
		priv, _, err := backup.NormalizeSSHKey(in.SSHPrivateKey, deref(cfg.SshKeyPassphrase), sshKeyComment(r.Name))
		if err != nil {
			return errStatus(http.StatusBadRequest, "invalid_config", err.Error())
		}
		in.SSHPrivateKey = priv
	default:
		in.SSHPrivateKey = ""
	}
	if strings.TrimSpace(in.HostKey) != "" {
		k, err := backup.ParseHostKey(in.HostKey)
		if err != nil {
			return errStatus(http.StatusBadRequest, "invalid_config", err.Error())
		}
		in.HostKey = k.Key
	}
	return nil
}

// toAPIUsage returns the cached usage with a quota set on the target.
func toAPIUsage(r store.BackupRepository, quota int64) *api.BackupUsage {
	u := r.Usage
	if u.RefreshedAt == nil && quota <= 0 {
		return nil
	}
	out := &api.BackupUsage{UsedBytes: u.Used, TotalBytes: u.Total, FreeBytes: u.Free, RepositorySize: u.RepoSize, RefreshedAt: u.RefreshedAt,
		Error: nonEmpty(u.Error)}
	if out.UsedBytes == nil && u.RepoSize != nil {
		out.UsedBytes = u.RepoSize
	}
	if quota > 0 {
		out.TotalBytes, out.TotalIsQuota = ptr(quota), ptr(true)
		if out.UsedBytes != nil {
			out.FreeBytes = ptr(max(quota-*out.UsedBytes, 0))
		}
	}
	return out
}

func (h *handlers) GenerateBackupSSHKey(ctx context.Context, req api.GenerateBackupSSHKeyRequestObject) (api.GenerateBackupSSHKeyResponseObject, error) {
	if _, err := require(ctx, auth.PermBackupManage); err != nil {
		return nil, err
	}
	if h.opts.Secrets == nil {
		return nil, errSecretsMissing
	}
	comment := "con10er"
	if req.Body != nil && req.Body.Comment != nil {
		comment = strings.TrimSpace(*req.Body.Comment)
		if len(comment) > 100 || strings.ContainsFunc(comment, func(r rune) bool { return r < 0x21 || r == 0x7f }) {
			return nil, badRequest("comment: höchstens 100 Zeichen ohne Leer- und Steuerzeichen")
		}
	}
	priv, pub, err := backup.GenerateSSHKey(comment)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(sealedKey{Key: priv, At: time.Now().Unix()})
	sealed := base64.StdEncoding.EncodeToString(h.opts.Secrets.Seal(b, sealedKeyAAD))
	return api.GenerateBackupSSHKey200JSONResponse{Type: "ssh-ed25519", PublicKey: pub, SealedKey: sealed}, nil
}

// helperEnv picks the host that runs a helper for a target: the requested
// one, the target's own, the local host or any connected host.
func (h *handlers) helperEnv(ctx context.Context, requested, repoEnv string) (string, error) {
	for _, id := range []string{requested, repoEnv} {
		if id != "" {
			_, e, err := h.engine(ctx, id)
			if err != nil {
				return "", err
			}
			if isSlot(e) {
				return "", errTargetInCloud
			}
			return id, nil
		}
	}
	envs, err := h.opts.Store.ListHosts(ctx)
	if err != nil {
		return "", err
	}
	slices.SortStableFunc(envs, func(a, b store.Environment) int {
		if (a.Kind == store.EnvironmentLocal) != (b.Kind == store.EnvironmentLocal) {
			if a.Kind == store.EnvironmentLocal {
				return -1
			}
			return 1
		}
		return 0
	})
	shared, err := h.cloudHostIDs(ctx)
	if err != nil {
		return "", err
	}
	for _, e := range envs {
		// Access data of a target never go to a host with the stacks of others.
		if shared[e.ID] {
			continue
		}
		if _, err := h.opts.Docker.Get(e.ID); err == nil {
			return e.ID, nil
		}
	}
	return "", errStatus(http.StatusServiceUnavailable, "environment_unavailable", "Kein verbundener Host, auf dem der Test laufen kann")
}

// helperResult is the output of a helper command.
type helperResult struct {
	stdout, stderr string
	code           int
}

// runHelper runs a command of the restic image (ssh-keyscan, sftp, df) on
// envID with the given files and mounts. No capabilities are granted.
func (h *handlers) runHelper(ctx context.Context, envID string, args []string, files []backup.File, mounts []backup.Mount,
	red *restic.Redactor,
) (helperResult, error) {
	c, _, err := h.engine(ctx, envID)
	if err != nil {
		return helperResult{}, err
	}
	ex := &backup.ContainerExecutor{Client: c, Image: h.backupImage(), Entrypoint: args[:1], Files: files, Mounts: mounts, CapAdd: []string{},
		Labels: map[string]string{"io.con10er.environment": envID}, Grace: 5 * time.Second}
	var exec restic.Executor = ex
	if h.opts.BackupExecutor != nil {
		exec = h.opts.BackupExecutor(c, ex)
	}
	hctx, cancel := context.WithTimeout(ctx, helperTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	code, err := exec.Execute(hctx, restic.Command{Args: args[1:], Stdout: &stdout, Stderr: &stderr})
	res := helperResult{stdout: red.Redact(stdout.String()), stderr: red.Redact(stderr.String()), code: code}
	if err != nil {
		return res, fmt.Errorf("%s: %s", args[0], red.Redact(err.Error()))
	}
	return res, nil
}

// scanHostKeys runs ssh-keyscan on envID.
func (h *handlers) scanHostKeys(ctx context.Context, envID, host string, port int) ([]backup.HostKey, error) {
	if port == 0 {
		port = 22
	}
	probe := restic.Repository{Kind: restic.KindSFTP, Host: host, Port: port, Path: "/", Password: "x"}
	if err := probe.Validate(); err != nil || port < 1 || port > 65535 {
		return nil, badRequest("Ungültiger Host oder Port")
	}
	res, err := h.runHelper(ctx, envID, []string{"ssh-keyscan", "-T", "15", "-p", fmt.Sprint(port), host}, nil, nil, nil)
	if err != nil {
		return nil, errStatus(http.StatusBadGateway, "backup_failed", err.Error())
	}
	keys := backup.ParseKeyscan(res.stdout)
	if len(keys) == 0 {
		msg := strings.TrimSpace(res.stderr)
		if i := strings.LastIndex(msg, "\n"); i >= 0 {
			msg = msg[i+1:]
		}
		if msg == "" || strings.HasPrefix(msg, "#") {
			msg = "keine Antwort"
		}
		return nil, errStatus(http.StatusBadGateway, "unreachable", fmt.Sprintf("Kein Host-Schlüssel von %s:%d erhalten (%s)", host, port,
			truncate(msg, 300)))
	}
	return keys, nil
}

func (h *handlers) ScanBackupHostKey(ctx context.Context, req api.ScanBackupHostKeyRequestObject) (api.ScanBackupHostKeyResponseObject, error) {
	if _, err := require(ctx, auth.PermBackupManage); err != nil {
		return nil, err
	}
	b := req.Body
	envID, err := h.helperEnv(ctx, deref(b.EnvironmentId), "")
	if err != nil {
		return nil, err
	}
	host, port := strings.TrimSpace(b.Host), deref(b.Port)
	if port == 0 {
		port = 22
	}
	keys, err := h.scanHostKeys(ctx, envID, host, port)
	if err != nil {
		return nil, err
	}
	e, _ := h.opts.Store.GetEnvironment(ctx, envID)
	out := api.BackupHostKeyScan{Host: host, Port: port, EnvironmentId: envID, EnvironmentName: e.Name, FetchedAt: time.Now().UTC(),
		Keys: []api.BackupHostKey{}}
	for _, k := range keys {
		out.Keys = append(out.Keys, api.BackupHostKey{Type: k.Type, Key: k.Key, Fingerprint: k.Fingerprint})
	}
	return api.ScanBackupHostKey200JSONResponse(out), nil
}

// probeSFTP connects to an SFTP target with its key and pinned host key and
// reports space and the state of the repository path.
func (h *handlers) probeSFTP(ctx context.Context, envID string, repo restic.Repository) (backup.SFTPProbe, bool, error) {
	args, batch := backup.SFTPProbeCommand(repo)
	files := append(backup.SFTPFiles(repo), batch)
	res, err := h.runHelper(ctx, envID, args, files, nil, repo.Redactor())
	if err != nil {
		return backup.SFTPProbe{}, false, err
	}
	if backup.IsHostKeyMismatch(res.stderr) {
		return backup.SFTPProbe{}, true, errors.New("der Host-Schlüssel des Servers hat sich geändert")
	}
	if res.code != 0 {
		return backup.SFTPProbe{}, false, errors.New(lastLines(res.stderr, 2))
	}
	return backup.ParseSFTPProbe(res.stdout), false, nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := strings.TrimSpace(strings.Join(lines, " "))
	if out == "" {
		out = "Verbindung fehlgeschlagen"
	}
	return truncate(out, 500)
}

// noteHostKeyChange records that an SFTP server presented a different host
// key (fetching the new key for comparison).
func (h *handlers) noteHostKeyChange(ctx context.Context, r store.BackupRepository, repo restic.Repository, envID string) {
	seen := ""
	if keys, err := h.scanHostKeys(ctx, envID, repo.Host, repo.SFTPPort()); err == nil && len(keys) > 0 {
		seen = keys[0].Key
		for _, k := range keys {
			if strings.HasPrefix(repo.HostKey, k.Type+" ") {
				seen = k.Key
			}
		}
	}
	if seen == "" {
		seen = "unknown"
	}
	if err := h.opts.Store.RecordBackupHostKeyChange(context.WithoutCancel(ctx), r.ID, seen, time.Now().UTC()); err != nil {
		h.log.WarnContext(ctx, "record host key change", "error", err)
	}
	h.audit(ctx, auditEntry{Action: "backup.repository.host_key_changed", ResourceType: "backup_repository", ResourceID: r.ID,
		ResourceName: r.Name, EnvironmentID: envID, Outcome: outcomeFailure, Details: map[string]any{"seen": seen}})
}

func (h *handlers) TestBackupRepositoryConfig(ctx context.Context, req api.TestBackupRepositoryConfigRequestObject) (api.TestBackupRepositoryConfigResponseObject, error) {
	if _, err := require(ctx, auth.PermBackupManage); err != nil {
		return nil, err
	}
	b := req.Body
	if err := validRepoKind(b.Kind); err != nil {
		return nil, err
	}
	r := store.BackupRepository{ID: "test", Name: deref(b.Name), Kind: string(b.Kind)}
	if id := deref(b.RepositoryId); id != "" {
		stored, err := h.getBackupRepo(ctx, id)
		if err != nil {
			return nil, err
		}
		if stored.Kind != string(b.Kind) {
			return nil, badRequest("Die Art eines Backup-Ziels lässt sich nicht ändern")
		}
		r = stored
	}
	envReq, err := h.checkRepoEnv(ctx, b.EnvironmentId)
	if err != nil {
		return nil, err
	}
	saved := r
	if err := h.applyBackupRepoConfig(ctx, &r, b.Config, nil); err != nil {
		return nil, err
	}
	envID, err := h.helperEnv(ctx, envReq, r.EnvironmentID)
	if err != nil {
		return nil, err
	}
	out := api.BackupRepositoryTestResult{EnvironmentId: ptr(envID)}
	repo, err := h.openBackupRepo(r)
	if err != nil {
		return nil, err
	}
	if repo.Kind == restic.KindSFTP {
		probe, mismatch, perr := h.probeSFTP(ctx, envID, repo)
		if perr != nil {
			out.Error, out.HostKeyMismatch = ptr(perr.Error()), ptr(mismatch)
			if mismatch && saved.ID != "test" {
				h.noteHostKeyChange(ctx, saved, repo, envID)
			}
			return api.TestBackupRepositoryConfig200JSONResponse(out), nil
		}
		out.PathExists, out.PathEntries, out.PathIsRepository = ptr(probe.PathExists), ptr(probe.Entries), ptr(probe.Repository)
		if probe.HasSpace {
			out.TotalBytes, out.UsedBytes, out.FreeBytes = ptr(probe.TotalBytes), ptr(probe.UsedBytes), ptr(probe.FreeBytes)
		}
		if !probe.Repository {
			// Reachable but no repository yet: that is what "create and
			// initialize" expects.
			out.Ok = true
			return api.TestBackupRepositoryConfig200JSONResponse(out), nil
		}
	}
	rr, err := h.resticOn(ctx, envID, r, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, backupSyncTimeout)
	defer cancel()
	snaps, err := rr.runner.Snapshots(sctx, rr.repo, restic.SnapshotFilter{})
	switch {
	case err == nil:
		out.Ok, out.Initialized, out.SnapshotCount = true, true, ptr(len(snaps))
	case errors.Is(err, restic.ErrRepoNotFound):
		out.Ok = true
	case errors.Is(err, restic.ErrWrongPassword):
		out.Initialized, out.Error = true, ptr("Falsches Repository-Passwort")
	default:
		out.Error = ptr(truncate(rr.repo.Redactor().Redact(err.Error()), 1000))
	}
	return api.TestBackupRepositoryConfig200JSONResponse(out), nil
}

// usageTarget is the job target of backup_usage.
type usageTarget struct {
	RepositoryID string `json:"repositoryId"`
}

func (h *handlers) registerBackupUsageJob() {
	h.registerJobKind(jobKind{
		name:        jobBackupUsage,
		description: "Misst die Belegung eines Backup-Ziels (Speicherplatz, Kontingent, Größe des Repositorys)",
		perms:       staticPerms(auth.PermBackupRun),
		targetSchema: objectSchema(map[string]any{
			"repositoryId": map[string]any{"type": "string", "description": "Backup-Ziel"},
		}, "repositoryId"),
		prepare: func(ctx context.Context, envID string, raw json.RawMessage) (json.RawMessage, string, error) {
			var t usageTarget
			if err := decodeTarget(raw, &t); err != nil {
				return nil, "", err
			}
			if err := h.repoUsableFrom(ctx, t.RepositoryID, envID); err != nil {
				return nil, "", err
			}
			return marshalTarget(t), backupLockPrefix + t.RepositoryID, nil
		},
		run:         h.runBackupUsageJob,
		timeout:     30 * time.Minute,
		maxAttempts: 1,
	})
}

func (h *handlers) RefreshBackupUsage(ctx context.Context, req api.RefreshBackupUsageRequestObject) (api.RefreshBackupUsageResponseObject, error) {
	r, err := h.getBackupRepoFor(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	envID := hostOf(req.Body)
	if envID == "" {
		envID = h.usageEnv(ctx, r)
	}
	envID, err = backupRunEnv(r, envID)
	if err != nil {
		return nil, err
	}
	p, err := requireEnv(ctx, auth.PermBackupRun, envID)
	if err != nil {
		return nil, err
	}
	j, err := h.enqueueAs(ctx, p, jobBackupUsage, envID, marshalTarget(usageTarget{RepositoryID: r.ID}), 0, "")
	if err != nil {
		return nil, err
	}
	return api.RefreshBackupUsage202JSONResponse(toAPIJob(j)), nil
}

// usageEnv picks a host to measure a target from: its own host, the host of
// a policy using it, else the local host ("" if none).
func (h *handlers) usageEnv(ctx context.Context, r store.BackupRepository) string {
	if r.EnvironmentID != "" {
		return r.EnvironmentID
	}
	pols, _ := h.opts.Store.ListBackupPolicies(ctx, r.ID)
	for _, p := range pols {
		if _, err := h.opts.Docker.Get(p.EnvironmentID); err == nil {
			return p.EnvironmentID
		}
	}
	if e, err := h.opts.Store.GetLocalEnvironment(ctx); err == nil {
		return e.ID
	}
	if len(pols) > 0 {
		return pols[0].EnvironmentID
	}
	return ""
}

func (h *handlers) runBackupUsageJob(ctx context.Context, run *jobs.Run) (any, error) {
	var t usageTarget
	if err := run.Target(&t); err != nil {
		return nil, err
	}
	r, err := h.opts.Store.GetBackupRepository(ctx, t.RepositoryID)
	if err != nil {
		return nil, jobs.Permanent(fmt.Errorf("backup-Ziel nicht gefunden: %w", err))
	}
	u, err := h.measureUsage(ctx, run, r)
	now := time.Now().UTC()
	u.RefreshedAt = &now
	if err != nil {
		u.Error = truncate(errMessage(err), 500)
	}
	if rerr := h.opts.Store.RecordBackupUsage(context.WithoutCancel(ctx), r.ID, u); rerr != nil {
		return nil, rerr
	}
	if err != nil {
		return nil, jobs.Permanent(err)
	}
	return map[string]any{"used": u.Used, "total": u.Total, "free": u.Free, "repositorySize": u.RepoSize}, nil
}

// measureUsage measures a target from the job's host.
func (h *handlers) measureUsage(ctx context.Context, run *jobs.Run, r store.BackupRepository) (store.BackupUsage, error) {
	envID := run.Job.EnvironmentID
	repo, err := h.openBackupRepo(r)
	if err != nil {
		return store.BackupUsage{}, err
	}
	run.Redact(repo.Secrets()...)
	var u store.BackupUsage
	switch repo.Kind {
	case restic.KindSFTP:
		probe, mismatch, perr := h.probeSFTP(ctx, envID, repo)
		if perr != nil {
			if mismatch {
				h.noteHostKeyChange(ctx, r, repo, envID)
			}
			return u, perr
		}
		if probe.HasSpace {
			run.Logf("SFTP-Ziel: %d von %d Bytes belegt, %d frei", probe.UsedBytes, probe.TotalBytes, probe.FreeBytes)
			u.Used, u.Total, u.Free = ptr(probe.UsedBytes), ptr(probe.TotalBytes), ptr(probe.FreeBytes)
			return u, nil
		}
		run.Logf("Der SFTP-Server meldet keinen Speicherplatz; messe die Größe des Repositorys")
	case restic.KindLocal:
		// Free space of the file system; the used space is the repository
		// itself (other data may share the disk).
		res, err := h.runHelper(ctx, envID, []string{"df", "-kP", repo.Path}, nil,
			[]backup.Mount{{Source: repo.Path, Target: repo.Path, ReadOnly: true}}, repo.Redactor())
		if err != nil {
			return u, err
		}
		_, _, free, ok := backup.ParseDf(res.stdout)
		if !ok || res.code != 0 {
			return u, fmt.Errorf("df: %s", lastLines(res.stderr, 2))
		}
		run.Logf("Verzeichnis: %d Bytes frei", free)
		u.Free = ptr(free)
	}
	rr, err := h.resticOn(ctx, envID, r, nil, nil, nil)
	if err != nil {
		return u, err
	}
	st, err := rr.runner.Stats(ctx, rr.repo, restic.StatsRawData)
	if err != nil {
		return u, resticJobError(err, rr.repo)
	}
	size := int64(st.TotalSize) //nolint:gosec // sizes fit into int64
	run.Logf("Repository: %d Bytes", size)
	u.RepoSize, u.Used = ptr(size), ptr(size)
	return u, nil
}

// enqueueUsageRefresh queues a usage measurement for a target (system
// actor, no audit entry: it only reads).
func (h *handlers) enqueueUsageRefresh(ctx context.Context, repoID, envID string) {
	if h.opts.JobsDisabled || envID == "" {
		return
	}
	k := h.kinds[jobBackupUsage]
	target, lock, err := k.prepare(ctx, envID, marshalTarget(usageTarget{RepositoryID: repoID}))
	if err != nil {
		return
	}
	if active, _ := h.opts.Store.ListJobs(ctx, store.JobFilter{Type: jobBackupUsage, Status: store.JobQueued, Limit: 100}); slices.ContainsFunc(active,
		func(j store.Job) bool { return j.Target == string(target) }) {
		return
	}
	if _, err := h.runner.Enqueue(ctx, jobs.Spec{Type: jobBackupUsage, EnvironmentID: envID, Target: target, LockKey: lock,
		CreatedBy: "backup-usage", ActorType: "system"}); err != nil {
		h.log.WarnContext(ctx, "enqueue backup usage", "repository", repoID, "error", err)
	}
}

// backupUsageLoop refreshes stale usage measurements: first shortly after
// the start, then every hour.
func (h *handlers) backupUsageLoop(ctx context.Context) {
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if repos, err := h.opts.Store.ListBackupRepositories(ctx); err == nil {
			for _, r := range repos {
				if r.InitializedAt == nil || (r.Usage.RefreshedAt != nil && time.Since(*r.Usage.RefreshedAt) < usageMaxAge) {
					continue
				}
				h.enqueueUsageRefresh(ctx, r.ID, h.usageEnv(ctx, r))
			}
		}
		timer.Reset(time.Hour)
	}
}
