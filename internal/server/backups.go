package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

// Timeouts of restic commands run while a request waits.
const (
	backupSyncTimeout = 5 * time.Minute
	backupLockPrefix  = "backup-repo:"
)

var (
	errBackupRepoNotFound   = errStatus(http.StatusNotFound, "not_found", "Backup-Ziel nicht gefunden")
	errBackupPolicyNotFound = errStatus(http.StatusNotFound, "not_found", "Backup-Richtlinie nicht gefunden")
	errSnapshotNotFound     = errStatus(http.StatusNotFound, "not_found",
		"Snapshot nicht gefunden – bitte die Snapshot-Liste aktualisieren")
)

// forbiddenRepoDirs are host directories a local repository must not live
// in: the repository directory is bound writable into the restic container.
var forbiddenRepoDirs = []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/proc", "/run", "/sbin", "/sys",
	"/usr", "/var/run", "/var/lib/docker"}

func backupRepoAAD(id string) string     { return "backup-repo/" + id }
func backupPasswordAAD(id string) string { return "backup-repo/" + id + "/password" }

func (h *handlers) backupImage() string {
	if h.opts.BackupImage != "" {
		return h.opts.BackupImage
	}
	return backup.DefaultImage
}

func (h *handlers) backupHost(c *client.Client) backup.Host {
	if h.opts.BackupHost != nil {
		return h.opts.BackupHost(c)
	}
	return backup.NewDockerHost(c)
}

// openBackupRepo decrypts a stored repository into restic's form.
func (h *handlers) openBackupRepo(r store.BackupRepository) (restic.Repository, error) {
	var repo restic.Repository
	if err := json.Unmarshal([]byte(r.Config), &repo); err != nil {
		return repo, fmt.Errorf("repository config: %w", err)
	}
	repo.Kind = restic.Kind(r.Kind)
	secrets, err := h.backupRepoSecrets(r)
	if err != nil {
		return repo, err
	}
	b, _ := json.Marshal(secrets)
	if err := json.Unmarshal(b, &repo); err != nil {
		return repo, err
	}
	return repo, nil
}

// backupRepoSecrets returns the stored secret fields including password.
func (h *handlers) backupRepoSecrets(r store.BackupRepository) (map[string]string, error) {
	out := map[string]string{}
	if len(r.Secrets) == 0 && len(r.Password) == 0 {
		return out, nil
	}
	if h.opts.Secrets == nil {
		return nil, errSecretsMissing
	}
	if len(r.Secrets) > 0 {
		b, err := h.opts.Secrets.Open(r.Secrets, backupRepoAAD(r.ID))
		if err != nil {
			return nil, fmt.Errorf("backup secrets cannot be decrypted (wrong CON10ER_SECRET_KEY?): %w", err)
		}
		if err := json.Unmarshal(b, &out); err != nil {
			return nil, err
		}
	}
	if len(r.Password) > 0 {
		b, err := h.opts.Secrets.Open(r.Password, backupPasswordAAD(r.ID))
		if err != nil {
			return nil, fmt.Errorf("backup password cannot be decrypted (wrong CON10ER_SECRET_KEY?): %w", err)
		}
		out["password"] = string(b)
	}
	return out, nil
}

// repoFields returns the JSON fields of a repository as strings.
func repoFields(repo restic.Repository) map[string]any {
	b, _ := json.Marshal(repo) //nolint:gosec // the secrets are removed by the callers
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	delete(m, "kind")
	return m
}

// applyBackupRepoConfig merges the submitted configuration with the stored
// secrets (empty secret fields keep their value), validates it and seals
// the secrets into r.
func (h *handlers) applyBackupRepoConfig(ctx context.Context, r *store.BackupRepository, cfg api.BackupRepositoryConfig, clearFields []string) error {
	if h.opts.Secrets == nil {
		return errSecretsMissing
	}
	var in restic.Repository
	b, _ := json.Marshal(cfg) //nolint:gosec // converts the request into restic.Repository, nothing is output
	if err := json.Unmarshal(b, &in); err != nil {
		return badRequest("config: " + err.Error())
	}
	in.Kind = restic.Kind(r.Kind)
	in.SSHPublicKey = "" // derived from the private key below
	if in.QuotaBytes < 0 {
		return badRequest("quotaBytes: darf nicht negativ sein")
	}
	if in.Kind == restic.KindSFTP {
		if err := h.prepareSFTPConfig(r, cfg, &in); err != nil {
			return err
		}
	}
	stored, err := h.backupRepoSecrets(*r)
	if err != nil {
		return err
	}
	secretNames := in.SecretFields()
	for _, f := range clearFields {
		if f == "password" || !slices.Contains(secretNames, f) {
			return badRequest("clearSecrets: kein löschbares Secret-Feld: " + f)
		}
		delete(stored, f)
	}
	fields := repoFields(in)
	for _, f := range secretNames {
		if v, ok := fields[f].(string); ok && v != "" {
			stored[f] = v
		}
		delete(fields, f)
	}
	for k := range stored {
		if !slices.Contains(secretNames, k) {
			delete(stored, k)
		}
	}
	// Validate the merged repository.
	merged := in
	sb, _ := json.Marshal(stored)
	_ = json.Unmarshal(sb, &merged)
	if merged.Kind == restic.KindSFTP {
		if merged.SSHPrivateKey == "" {
			return errStatus(http.StatusBadRequest, "invalid_config", "Für ein SFTP-Ziel ist ein SSH-Schlüssel nötig")
		}
		if merged.HostKey == "" {
			return errStatus(http.StatusBadRequest, "invalid_config", "Bitte den Host-Schlüssel abrufen und bestätigen")
		}
		pub, err := backup.PublicSSHKey(merged.SSHPrivateKey, sshKeyComment(r.Name))
		if err != nil {
			return errStatus(http.StatusBadRequest, "invalid_config", "Der gespeicherte SSH-Schlüssel ist ungültig")
		}
		fields["sshPublicKey"] = pub
	}
	if err := merged.Validate(); err != nil {
		return errStatus(http.StatusBadRequest, "invalid_config", err.Error())
	}
	if err := h.checkBackupTarget(ctx, merged); err != nil {
		return err
	}
	var old restic.Repository
	_ = json.Unmarshal([]byte(r.Config), &old)
	public, _ := json.Marshal(fields)
	r.Config = string(public)
	if old.HostKey != merged.HostKey {
		// A new pinned key ends a reported host key change.
		r.HostKeySeen, r.HostKeyChangedAt = "", nil
	}
	password := stored["password"]
	delete(stored, "password")
	r.SecretFields = append(sortedKeys(stored), "password")
	slices.Sort(r.SecretFields)
	r.Secrets = nil
	if len(stored) > 0 {
		sealed, _ := json.Marshal(stored)
		r.Secrets = h.opts.Secrets.Seal(sealed, backupRepoAAD(r.ID))
	}
	r.Password = h.opts.Secrets.Seal([]byte(password), backupPasswordAAD(r.ID))
	return nil
}

// checkBackupTarget refuses local paths in system directories and S3/REST
// hosts in private networks (unless allowed). The host check is best
// effort: restic connects from the Docker host, whose DNS and network may
// differ from the server's.
func (h *handlers) checkBackupTarget(ctx context.Context, repo restic.Repository) error {
	if ctx.Value(fbTargetCheckedKey{}) != nil {
		return nil
	}
	var raw string
	switch repo.Kind {
	case restic.KindLocal:
		p := path.Clean(repo.Path)
		if p == "/" {
			return errStatus(http.StatusBadRequest, "invalid_config", "Das Wurzelverzeichnis ist als Ziel nicht erlaubt")
		}
		for _, d := range forbiddenRepoDirs {
			if p == d || strings.HasPrefix(p, d+"/") {
				return errStatus(http.StatusBadRequest, "invalid_config", "Systemverzeichnis "+d+" ist als Ziel nicht erlaubt")
			}
		}
		return nil
	case restic.KindS3:
		raw = repo.Endpoint
	case restic.KindREST:
		raw = repo.RESTURL
	default:
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return errStatus(http.StatusBadRequest, "invalid_config", "Ungültige URL")
	}
	host := u.Hostname()
	pol := h.opts.BackupPolicy
	blocked := func(err error) error {
		return errStatus(http.StatusBadRequest, "destination_blocked", fmt.Sprintf(
			"Ziel %s liegt in einem privaten oder reservierten Netz (%v) – freigeben mit CON10ER_BACKUP_ALLOW_PRIVATE oder CON10ER_BACKUP_ALLOW_HOSTS",
			host, err))
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if err := pol.CheckAddr(host, ip); err != nil {
			return blocked(err)
		}
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var addrs []netip.Addr
	if h.opts.BackupResolver != nil {
		addrs, err = h.opts.BackupResolver.LookupNetIP(rctx, "ip", host)
	} else {
		addrs, err = net.DefaultResolver.LookupNetIP(rctx, "ip", host)
	}
	if err != nil || len(addrs) == 0 {
		// The name may only resolve on the Docker host (internal DNS):
		// allowed if private targets are allowed or the name is listed.
		if pol.AllowPrivate || pol.CheckAddr(host, netip.IPv4Unspecified()) == nil {
			return nil
		}
		return errStatus(http.StatusBadRequest, "destination_blocked", fmt.Sprintf(
			"Host %s lässt sich auf dem Server nicht auflösen – freigeben mit CON10ER_BACKUP_ALLOW_HOSTS oder CON10ER_BACKUP_ALLOW_PRIVATE", host))
	}
	for _, a := range addrs {
		if err := pol.CheckAddr(host, a); err != nil {
			return blocked(err)
		}
	}
	return nil
}

func toAPIBackupRepo(r store.BackupRepository, snapshots, policies int) api.BackupRepository {
	out := api.BackupRepository{Id: r.ID, Name: r.Name, Kind: api.BackupRepositoryKind(r.Kind), SecretFields: map[string]bool{},
		EnvironmentId: nonEmpty(r.EnvironmentID), ResticId: nonEmpty(r.ResticID), InitializedAt: r.InitializedAt, LastCheckAt: r.LastCheckAt,
		LastCheckError: nonEmpty(r.LastCheckError), SnapshotsRefreshedAt: r.SnapshotsRefreshedAt, SnapshotCount: snapshots, PolicyCount: policies,
		CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, UpdatedAt: r.UpdatedAt, UpdatedBy: nonEmpty(r.UpdatedBy)}
	_ = json.Unmarshal([]byte(r.Config), &out.Config)
	// Never return a secret, even if one slipped into the public config.
	out.Config.Password, out.Config.SecretAccessKey, out.Config.AccountKey, out.Config.RestPassword = nil, nil, nil, nil
	out.Config.SshPrivateKey, out.Config.SshKeyPassphrase, out.Config.SshKeySealed = nil, nil, nil
	if hk := deref(out.Config.HostKey); hk != "" {
		if k, err := backup.ParseHostKey(hk); err == nil {
			out.HostKey = &api.BackupHostKey{Type: k.Type, Key: k.Key, Fingerprint: k.Fingerprint}
		}
	}
	if r.HostKeyChangedAt != nil {
		ch := &api.BackupHostKeyChange{ChangedAt: *r.HostKeyChangedAt}
		if k, err := backup.ParseHostKey(r.HostKeySeen); err == nil {
			ch.Seen = &api.BackupHostKey{Type: k.Type, Key: k.Key, Fingerprint: k.Fingerprint}
		}
		out.HostKeyChanged = ch
	}
	out.Usage = toAPIUsage(r, deref(out.Config.QuotaBytes))
	if r.LastCheckStatus != "" {
		out.LastCheckStatus = ptr(api.BackupRepositoryLastCheckStatus(r.LastCheckStatus))
	}
	for _, f := range (restic.Repository{Kind: restic.Kind(r.Kind)}).SecretFields() {
		out.SecretFields[f] = slices.Contains(r.SecretFields, f)
	}
	return out
}

// canReadBackups reports whether p holds backup:read globally or for any
// environment (repositories are global objects).
func canReadBackups(p *principal) bool {
	if p.Grants.Has(auth.PermBackupRead) {
		return true
	}
	for _, perms := range p.Grants.Environments() {
		if slices.Contains(perms, auth.PermBackupRead) {
			return true
		}
	}
	return false
}

func requireBackupRead(ctx context.Context) (*principal, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	if !canReadBackups(p) {
		return nil, errForbidden
	}
	return p, nil
}

func (h *handlers) getBackupRepo(ctx context.Context, id string) (store.BackupRepository, error) {
	r, err := h.opts.Store.GetBackupRepository(ctx, id)
	if err != nil {
		if isStoreNotFound(err) {
			return r, errBackupRepoNotFound
		}
		return r, err
	}
	return r, nil
}

func (h *handlers) backupRepoCounts(ctx context.Context, r store.BackupRepository) (int, int) {
	snaps, _ := h.opts.Store.ListBackupSnapshots(ctx, store.BackupSnapshotFilter{RepositoryID: r.ID})
	pols, _ := h.opts.Store.ListBackupPolicies(ctx, r.ID)
	return len(snaps), len(pols)
}

func (h *handlers) ListBackupRepositories(ctx context.Context, _ api.ListBackupRepositoriesRequestObject) (api.ListBackupRepositoriesResponseObject, error) {
	if _, err := requireBackupRead(ctx); err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListBackupRepositories(ctx)
	if err != nil {
		return nil, err
	}
	out := api.ListBackupRepositories200JSONResponse{}
	for _, r := range list {
		s, p := h.backupRepoCounts(ctx, r)
		out = append(out, toAPIBackupRepo(r, s, p))
	}
	return out, nil
}

func (h *handlers) GetBackupRepository(ctx context.Context, req api.GetBackupRepositoryRequestObject) (api.GetBackupRepositoryResponseObject, error) {
	if _, err := requireBackupRead(ctx); err != nil {
		return nil, err
	}
	r, err := h.getBackupRepo(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	s, p := h.backupRepoCounts(ctx, r)
	return api.GetBackupRepository200JSONResponse(toAPIBackupRepo(r, s, p)), nil
}

func validBackupName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || len(n) > 100 {
		return "", badRequest("Name: 1 bis 100 Zeichen")
	}
	return n, nil
}

func (h *handlers) checkRepoEnv(ctx context.Context, envID *string) (string, error) {
	id := strings.TrimSpace(deref(envID))
	if id == "" {
		return "", nil
	}
	e, err := h.opts.Store.GetEnvironment(ctx, id)
	if err != nil {
		return "", envNotFound(err)
	}
	if isSlot(e) {
		return "", errTargetInCloud
	}
	return id, nil
}

func validRepoKind(k api.BackupRepositoryKind) error {
	switch k {
	case api.BackupRepositoryKindLocal, api.BackupRepositoryKindSftp, api.BackupRepositoryKindS3, api.BackupRepositoryKindB2,
		api.BackupRepositoryKindRest:
		return nil
	}
	return badRequest("Unbekannte Art: " + string(k))
}

func (h *handlers) CreateBackupRepository(ctx context.Context, req api.CreateBackupRepositoryRequestObject) (api.CreateBackupRepositoryResponseObject, error) {
	p, err := require(ctx, auth.PermBackupManage)
	if err != nil {
		return nil, err
	}
	b := req.Body
	name, err := validBackupName(b.Name)
	if err != nil {
		return nil, err
	}
	if err := validRepoKind(b.Kind); err != nil {
		return nil, err
	}
	envID, err := h.checkRepoEnv(ctx, b.EnvironmentId)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	r := store.BackupRepository{ID: uuid.NewString(), Name: name, Kind: string(b.Kind), EnvironmentID: envID, CreatedBy: p.User.Username,
		CreatedAt: now, UpdatedBy: p.User.Username, UpdatedAt: now}
	if err := h.applyBackupRepoConfig(ctx, &r, b.Config, nil); err != nil {
		return nil, err
	}
	if err := h.opts.Store.CreateBackupRepository(ctx, r); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Ein Backup-Ziel mit diesem Namen existiert bereits")
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "backup.repository.create", ResourceType: "backup_repository", ResourceID: r.ID, ResourceName: r.Name,
		EnvironmentID: r.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"kind": r.Kind, "config": json.RawMessage(r.Config),
			"secretFields": r.SecretFields}})
	return api.CreateBackupRepository201JSONResponse(toAPIBackupRepo(r, 0, 0)), nil
}

func (h *handlers) UpdateBackupRepository(ctx context.Context, req api.UpdateBackupRepositoryRequestObject) (api.UpdateBackupRepositoryResponseObject, error) {
	p, err := require(ctx, auth.PermBackupManage)
	if err != nil {
		return nil, err
	}
	r, err := h.getBackupRepo(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if string(b.Kind) != r.Kind {
		return nil, badRequest("Die Art eines Backup-Ziels lässt sich nicht ändern")
	}
	if r.Name, err = validBackupName(b.Name); err != nil {
		return nil, err
	}
	if b.EnvironmentId != nil {
		if r.EnvironmentID, err = h.checkRepoEnv(ctx, b.EnvironmentId); err != nil {
			return nil, err
		}
	}
	if err := h.applyBackupRepoConfig(ctx, &r, b.Config, deref(b.ClearSecrets)); err != nil {
		return nil, err
	}
	r.UpdatedBy, r.UpdatedAt = p.User.Username, time.Now().UTC()
	if err := h.opts.Store.UpdateBackupRepository(ctx, r); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "conflict", "Ein Backup-Ziel mit diesem Namen existiert bereits")
		}
		if isStoreNotFound(err) {
			return nil, errBackupRepoNotFound
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "backup.repository.update", ResourceType: "backup_repository", ResourceID: r.ID, ResourceName: r.Name,
		EnvironmentID: r.EnvironmentID, Outcome: outcomeSuccess, Details: map[string]any{"config": json.RawMessage(r.Config),
			"secretFields": r.SecretFields, "environmentId": r.EnvironmentID}})
	s, n := h.backupRepoCounts(ctx, r)
	return api.UpdateBackupRepository200JSONResponse(toAPIBackupRepo(r, s, n)), nil
}

func (h *handlers) DeleteBackupRepository(ctx context.Context, req api.DeleteBackupRepositoryRequestObject) (api.DeleteBackupRepositoryResponseObject, error) {
	if _, err := require(ctx, auth.PermBackupManage); err != nil {
		return nil, err
	}
	r, err := h.getBackupRepo(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	if err := h.opts.Store.DeleteBackupRepository(ctx, r.ID); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errStatus(http.StatusConflict, "in_use", "Das Backup-Ziel wird noch von Richtlinien verwendet")
		}
		if isStoreNotFound(err) {
			return nil, errBackupRepoNotFound
		}
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "backup.repository.delete", ResourceType: "backup_repository", ResourceID: r.ID, ResourceName: r.Name,
		Outcome: outcomeSuccess})
	return api.DeleteBackupRepository204Response{}, nil
}

// backupRunEnv picks the host that runs restic for a repository.
func backupRunEnv(r store.BackupRepository, requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		requested = r.EnvironmentID
	}
	if requested == "" {
		return "", badRequest("Bitte einen Host wählen, auf dem restic laufen soll")
	}
	if r.EnvironmentID != "" && requested != r.EnvironmentID {
		return "", badRequest("Dieses Backup-Ziel ist an einen anderen Host gebunden")
	}
	return requested, nil
}

// defaultRunEnv picks a host for init and test of a target that is not
// bound to one when none was requested (the local host or any connected).
func (h *handlers) defaultRunEnv(ctx context.Context, r store.BackupRepository, requested string) string {
	if requested != "" || r.EnvironmentID != "" {
		return requested
	}
	id, _ := h.helperEnv(ctx, "", "")
	return id
}

// resticRun is restic prepared for one repository on one host.
type resticRun struct {
	runner *restic.Runner
	repo   restic.Repository
	env    store.Environment
	client *client.Client
	host   backup.Host
}

// resticOn prepares restic for repository r on host envID with additional
// mounts, files and capabilities.
func (h *handlers) resticOn(ctx context.Context, envID string, r store.BackupRepository, mounts []backup.Mount, files []backup.File,
	caps []string,
) (*resticRun, error) {
	if _, _, err := h.engine(ctx, envID); err != nil {
		return nil, err
	}
	repo, err := h.openBackupRepo(r)
	if err != nil {
		return nil, err
	}
	return h.resticFor(ctx, envID, r.ID, repo, mounts, files, caps)
}

// resticFor is resticOn for a repository that is open already; repoID is the
// target it belongs to.
func (h *handlers) resticFor(ctx context.Context, envID, repoID string, repo restic.Repository, mounts []backup.Mount, files []backup.File,
	caps []string,
) (*resticRun, error) {
	c, e, err := h.engine(ctx, envID)
	if err != nil {
		return nil, err
	}
	if isSlot(e) {
		return nil, errTargetInCloud
	}
	// The access data of a target only ever reach hosts of its own tenant.
	// The backups of CON10ER Cloud run on a host of the operator, who also
	// owns the target; the repository in it is of one customer.
	if err := h.checkRepoTenant(ctx, repoID, e.TenantID, repo.Kind); err != nil {
		return nil, err
	}
	if err := h.checkBackupTarget(ctx, repo); err != nil {
		return nil, err
	}
	if repo.Kind == restic.KindLocal {
		mounts = append([]backup.Mount{{Source: repo.Path, Target: repo.Path}}, mounts...)
	}
	files = append(slices.Clone(files), backup.SFTPFiles(repo)...)
	ex := &backup.ContainerExecutor{Client: c, Image: h.backupImage(), Mounts: mounts, Files: files, CapAdd: caps, Cache: true,
		Labels: map[string]string{"io.con10er.backup-repository": repoID, "io.con10er.environment": envID}}
	var exec restic.Executor = ex
	if h.opts.BackupExecutor != nil {
		exec = h.opts.BackupExecutor(c, ex)
	}
	return &resticRun{runner: &restic.Runner{Executor: exec, CacheDir: backup.CacheDir}, repo: repo, env: e, client: c, host: h.backupHost(c)}, nil
}

// resticAPIError maps restic errors of synchronous calls to API errors.
func resticAPIError(err error, repo restic.Repository) error {
	var he *httpError
	if errors.As(err, &he) {
		return err
	}
	msg := truncate(repo.Redactor().Redact(err.Error()), 1000)
	switch {
	case errors.Is(err, restic.ErrRepoNotFound):
		return errStatus(http.StatusConflict, "repository_not_initialized", "Das Repository ist noch nicht initialisiert: "+msg)
	case errors.Is(err, restic.ErrWrongPassword):
		return errStatus(http.StatusConflict, "wrong_password", "Falsches Repository-Passwort")
	case errors.Is(err, restic.ErrLocked):
		return errStatus(http.StatusConflict, "locked", "Das Repository ist gerade gesperrt: "+msg)
	}
	return errStatus(http.StatusBadGateway, "backup_failed", msg)
}

func snapshotToStore(repoID string, s restic.Snapshot) store.BackupSnapshot {
	info := backup.ParseTags(s.Tags)
	out := store.BackupSnapshot{RepositoryID: repoID, ID: s.ID, ShortID: s.ShortID, Time: s.Time.UTC(), Hostname: s.Hostname, Paths: s.Paths,
		Tags: s.Tags, PolicyID: info.PolicyID, EnvironmentID: info.EnvironmentID}
	if s.Summary != nil {
		b, _ := json.Marshal(s.Summary)
		out.Summary = string(b)
	}
	return out
}

func toAPISnapshot(s store.BackupSnapshot) api.BackupSnapshot {
	info := backup.ParseTags(s.Tags)
	out := api.BackupSnapshot{Id: s.ID, ShortId: s.ShortID, Time: s.Time, Hostname: s.Hostname, Paths: s.Paths, Tags: s.Tags,
		PolicyId: nonEmpty(s.PolicyID), EnvironmentId: nonEmpty(s.EnvironmentID), Volumes: info.Volumes, Stacks: info.Stacks}
	for _, l := range []*[]string{&out.Paths, &out.Tags, &out.Volumes, &out.Stacks} {
		if *l == nil {
			*l = []string{}
		}
	}
	out.Size = snapshotSize(s)
	if info.Database != "" {
		out.Database = ptr(api.BackupSnapshotDatabase(info.Database))
		if info.Schema > 0 {
			out.SchemaVersion = ptr(info.Schema)
		}
	}
	if info.Reason != "" {
		out.Reason = ptr(api.BackupSnapshotReason(info.Reason))
	}
	out.UpdateTo = nonEmpty(info.UpdateTo)
	if len(info.Binds) > 0 {
		binds := []string{}
		for _, p := range s.Paths {
			if strings.HasPrefix(p, "/bind/") {
				binds = append(binds, p)
			}
		}
		out.BindMounts = &binds
	}
	if s.Summary != "" {
		var sum restic.SnapshotSummary
		if json.Unmarshal([]byte(s.Summary), &sum) == nil {
			out.Summary = &api.BackupSnapshotSummary{FilesNew: &sum.FilesNew, FilesChanged: &sum.FilesChanged, FilesUnmodified: &sum.FilesUnmodified,
				DataAdded: &sum.DataAdded, TotalFilesProcessed: &sum.TotalFilesProcessed, TotalBytesProcessed: &sum.TotalBytesProcessed,
				BackupStart: &sum.BackupStart, BackupEnd: &sum.BackupEnd}
		}
	}
	return out
}

// refreshSnapshots reads all snapshots and replaces the cache.
func (h *handlers) refreshSnapshots(ctx context.Context, rr *resticRun, repoID string) ([]store.BackupSnapshot, error) {
	snaps, err := rr.runner.Snapshots(ctx, rr.repo, restic.SnapshotFilter{})
	if err != nil {
		return nil, err
	}
	list := make([]store.BackupSnapshot, 0, len(snaps))
	for _, s := range snaps {
		list = append(list, snapshotToStore(repoID, s))
	}
	if err := h.opts.Store.ReplaceBackupSnapshots(ctx, repoID, list, time.Now().UTC()); err != nil {
		return nil, err
	}
	return list, nil
}

func (h *handlers) InitBackupRepository(ctx context.Context, req api.InitBackupRepositoryRequestObject) (api.InitBackupRepositoryResponseObject, error) {
	if _, err := require(ctx, auth.PermBackupManage); err != nil {
		return nil, err
	}
	r, err := h.getBackupRepo(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	envID, err := backupRunEnv(r, h.defaultRunEnv(ctx, r, hostOf(req.Body)))
	if err != nil {
		return nil, err
	}
	rr, err := h.resticOn(ctx, envID, r, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, backupSyncTimeout)
	defer cancel()
	out := api.BackupRepositoryTestResult{EnvironmentId: ptr(envID)}
	id, err := rr.runner.Init(sctx, rr.repo)
	switch {
	case err == nil:
		out.Ok, out.Initialized, out.ResticId = true, true, nonEmpty(id)
	case errors.Is(err, restic.ErrRepoExists):
		out.Ok, out.Initialized, out.AlreadyInitialized = true, true, ptr(true)
	default:
		out.Error = ptr(truncate(rr.repo.Redactor().Redact(err.Error()), 1000))
	}
	now := time.Now().UTC()
	if out.Ok {
		if err := h.opts.Store.MarkBackupRepositoryInitialized(ctx, r.ID, id, now); err != nil {
			return nil, err
		}
		if list, err := h.refreshSnapshots(sctx, rr, r.ID); err == nil {
			out.SnapshotCount = ptr(len(list))
		}
		h.enqueueUsageRefresh(context.WithoutCancel(ctx), r.ID, envID)
	}
	h.recordRepoCheck(ctx, r.ID, now, out.Ok, deref(out.Error))
	outcome, details := outcomeSuccess, map[string]any{"environment": envID, "alreadyInitialized": deref(out.AlreadyInitialized)}
	if !out.Ok {
		outcome, details["error"] = outcomeFailure, *out.Error
	}
	h.audit(ctx, auditEntry{Action: "backup.repository.init", ResourceType: "backup_repository", ResourceID: r.ID, ResourceName: r.Name,
		EnvironmentID: envID, Outcome: outcome, Details: details})
	return api.InitBackupRepository200JSONResponse(out), nil
}

func (h *handlers) recordRepoCheck(ctx context.Context, id string, at time.Time, ok bool, errMsg string) {
	status := "ok"
	if !ok {
		status = "error"
	}
	if err := h.opts.Store.RecordBackupRepositoryCheck(context.WithoutCancel(ctx), id, at, status, truncate(errMsg, 1000)); err != nil {
		h.log.WarnContext(ctx, "record backup repository check", "error", err)
	}
}

func hostOf(b *api.BackupHostRequest) string {
	if b == nil {
		return ""
	}
	return deref(b.EnvironmentId)
}

func (h *handlers) TestBackupRepository(ctx context.Context, req api.TestBackupRepositoryRequestObject) (api.TestBackupRepositoryResponseObject, error) {
	if _, err := require(ctx, auth.PermBackupManage); err != nil {
		return nil, err
	}
	r, err := h.getBackupRepo(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	envID, err := backupRunEnv(r, h.defaultRunEnv(ctx, r, hostOf(req.Body)))
	if err != nil {
		return nil, err
	}
	rr, err := h.resticOn(ctx, envID, r, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, backupSyncTimeout)
	defer cancel()
	out := api.BackupRepositoryTestResult{EnvironmentId: ptr(envID)}
	list, err := h.refreshSnapshots(sctx, rr, r.ID)
	switch {
	case err == nil:
		out.Ok, out.Initialized, out.SnapshotCount = true, true, ptr(len(list))
		if r.InitializedAt == nil {
			_ = h.opts.Store.MarkBackupRepositoryInitialized(ctx, r.ID, r.ResticID, time.Now().UTC())
		}
	case errors.Is(err, restic.ErrRepoNotFound):
		out.Error = ptr("Am Ziel gibt es noch kein restic-Repository – bitte initialisieren")
	case errors.Is(err, restic.ErrWrongPassword):
		out.Initialized, out.Error = true, ptr("Falsches Repository-Passwort")
	case rr.repo.Kind == restic.KindSFTP && errors.Is(err, restic.ErrHostKeyChanged):
		out.Error, out.HostKeyMismatch = ptr("Der Host-Schlüssel des SFTP-Servers hat sich geändert"), ptr(true)
		h.noteHostKeyChange(ctx, r, rr.repo, envID)
	default:
		out.Error = ptr(truncate(rr.repo.Redactor().Redact(err.Error()), 1000))
	}
	h.recordRepoCheck(ctx, r.ID, time.Now().UTC(), out.Ok, deref(out.Error))
	return api.TestBackupRepository200JSONResponse(out), nil
}

func (h *handlers) GetBackupRepositoryStats(ctx context.Context, req api.GetBackupRepositoryStatsRequestObject) (api.GetBackupRepositoryStatsResponseObject, error) {
	r, err := h.getBackupRepoFor(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	envID, err := backupRunEnv(r, deref(req.Params.EnvironmentId))
	if err != nil {
		return nil, err
	}
	if _, err := requireEnv(ctx, auth.PermBackupRead, envID); err != nil {
		return nil, err
	}
	rr, err := h.resticOn(ctx, envID, r, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, backupSyncTimeout)
	defer cancel()
	mode := restic.StatsRawData
	if req.Params.Mode != nil {
		mode = restic.StatsMode(*req.Params.Mode)
	}
	st, err := rr.runner.Stats(sctx, rr.repo, mode)
	if err != nil {
		return nil, resticAPIError(err, rr.repo)
	}
	i64 := func(v uint64) *int64 { n := int64(v); return &n } //nolint:gosec // sizes fit into int64
	out := api.BackupRepositoryStats{TotalSize: *i64(st.TotalSize), SnapshotsCount: *i64(st.SnapshotsCount),
		TotalUncompressedSize: i64(st.TotalUncompressedSize), TotalFileCount: i64(st.TotalFileCount), TotalBlobCount: i64(st.TotalBlobCount)}
	if st.CompressionRatio > 0 {
		out.CompressionRatio = ptr(float32(st.CompressionRatio))
	}
	return api.GetBackupRepositoryStats200JSONResponse(out), nil
}

// getBackupRepoFor loads a repository for a caller with backup:read
// somewhere.
func (h *handlers) getBackupRepoFor(ctx context.Context, id string) (store.BackupRepository, error) {
	if _, err := requireBackupRead(ctx); err != nil {
		return store.BackupRepository{}, err
	}
	return h.getBackupRepo(ctx, id)
}

// visibleSnapshotEnvs returns the environments whose snapshots p may see;
// nil means all (global backup:read).
func (h *handlers) visibleSnapshotEnvs(ctx context.Context, p *principal) ([]string, error) {
	return h.envsWith(ctx, p, auth.PermBackupRead)
}

func (h *handlers) ListBackupSnapshots(ctx context.Context, req api.ListBackupSnapshotsRequestObject) (api.ListBackupSnapshotsResponseObject, error) {
	p, err := requireBackupRead(ctx)
	if err != nil {
		return nil, err
	}
	r, err := h.getBackupRepo(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	envs, err := h.visibleSnapshotEnvs(ctx, p)
	if err != nil {
		return nil, err
	}
	if e := deref(req.Params.EnvironmentId); e != "" {
		if envs != nil && !slices.Contains(envs, e) {
			return nil, errForbidden
		}
		envs = []string{e}
	}
	limit := deref(req.Params.Limit)
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	list, err := h.opts.Store.ListBackupSnapshots(ctx, store.BackupSnapshotFilter{RepositoryID: r.ID, PolicyID: deref(req.Params.PolicyId),
		EnvironmentIDs: envs, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := api.BackupSnapshotList{RefreshedAt: r.SnapshotsRefreshedAt, Items: make([]api.BackupSnapshot, 0, len(list))}
	for _, s := range list {
		out.Items = append(out.Items, toAPISnapshot(s))
	}
	return api.ListBackupSnapshots200JSONResponse(out), nil
}

func (h *handlers) RefreshBackupSnapshots(ctx context.Context, req api.RefreshBackupSnapshotsRequestObject) (api.RefreshBackupSnapshotsResponseObject, error) {
	r, err := h.getBackupRepoFor(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	envID, err := backupRunEnv(r, hostOf(req.Body))
	if err != nil {
		return nil, err
	}
	p, err := requireEnv(ctx, auth.PermBackupRead, envID)
	if err != nil {
		return nil, err
	}
	rr, err := h.resticOn(ctx, envID, r, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, backupSyncTimeout)
	defer cancel()
	if _, err := h.refreshSnapshots(sctx, rr, r.ID); err != nil {
		return nil, resticAPIError(err, rr.repo)
	}
	envs, err := h.visibleSnapshotEnvs(ctx, p)
	if err != nil {
		return nil, err
	}
	list, err := h.opts.Store.ListBackupSnapshots(ctx, store.BackupSnapshotFilter{RepositoryID: r.ID, EnvironmentIDs: envs, Limit: 500})
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	out := api.BackupSnapshotList{RefreshedAt: &now, Items: make([]api.BackupSnapshot, 0, len(list))}
	for _, s := range list {
		out.Items = append(out.Items, toAPISnapshot(s))
	}
	return api.RefreshBackupSnapshots200JSONResponse(out), nil
}

// visibleSnapshot loads a cached snapshot and checks that p may see it.
func (h *handlers) visibleSnapshot(ctx context.Context, p *principal, repoID, snapID string) (store.BackupSnapshot, error) {
	s, err := h.opts.Store.GetBackupSnapshot(ctx, repoID, snapID)
	if err != nil {
		if isStoreNotFound(err) {
			return s, errSnapshotNotFound
		}
		return s, err
	}
	if s.EnvironmentID == "" {
		if !p.Grants.Has(auth.PermBackupRead) {
			return s, errSnapshotNotFound
		}
	} else if !p.Grants.HasEnv(auth.PermBackupRead, s.EnvironmentID) {
		return s, errSnapshotNotFound
	}
	return s, nil
}

func (h *handlers) BrowseBackupSnapshot(ctx context.Context, req api.BrowseBackupSnapshotRequestObject) (api.BrowseBackupSnapshotResponseObject, error) {
	p, err := requireBackupRead(ctx)
	if err != nil {
		return nil, err
	}
	r, err := h.getBackupRepo(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	snap, err := h.visibleSnapshot(ctx, p, r.ID, req.SnapshotId)
	if err != nil {
		return nil, err
	}
	requested := deref(req.Params.EnvironmentId)
	if requested == "" && r.EnvironmentID == "" {
		requested = snap.EnvironmentID
	}
	envID, err := backupRunEnv(r, requested)
	if err != nil {
		return nil, err
	}
	if _, err := requireEnv(ctx, auth.PermBackupRead, envID); err != nil {
		return nil, err
	}
	dir := deref(req.Params.Path)
	if dir == "" {
		dir = "/"
	}
	if !strings.HasPrefix(dir, "/") || strings.Contains(dir, "\x00") || slices.Contains(strings.Split(dir, "/"), "..") {
		return nil, badRequest("path: absoluter Pfad ohne '..' erwartet")
	}
	dir = path.Clean(dir)
	rr, err := h.resticOn(ctx, envID, r, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, backupSyncTimeout)
	defer cancel()
	_, nodes, err := rr.runner.Ls(sctx, rr.repo, snap.ID, dir)
	if err != nil {
		return nil, resticAPIError(err, rr.repo)
	}
	out := api.BackupSnapshotListing{Snapshot: toAPISnapshot(snap), Path: dir, Entries: make([]api.BackupSnapshotEntry, 0, len(nodes))}
	for _, n := range nodes {
		e := api.BackupSnapshotEntry{Name: n.Name, Type: n.Type, Path: n.Path, Permissions: nonEmpty(n.Permissions),
			Uid: ptr(int64(n.UID)), Gid: ptr(int64(n.GID))}
		if n.Type == "file" {
			e.Size = ptr(int64(n.Size)) //nolint:gosec // file sizes fit into int64
		}
		if !n.MTime.IsZero() {
			e.Mtime = ptr(n.MTime.UTC())
		}
		out.Entries = append(out.Entries, e)
	}
	slices.SortStableFunc(out.Entries, func(a, b api.BackupSnapshotEntry) int {
		if (a.Type == "dir") != (b.Type == "dir") {
			if a.Type == "dir" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return api.BrowseBackupSnapshot200JSONResponse(out), nil
}

var snapshotHexRe = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

func (h *handlers) RestoreBackupSnapshot(ctx context.Context, req api.RestoreBackupSnapshotRequestObject) (api.RestoreBackupSnapshotResponseObject, error) {
	p, err := requireBackupRead(ctx)
	if err != nil {
		return nil, err
	}
	r, err := h.getBackupRepo(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	snap, err := h.visibleSnapshot(ctx, p, r.ID, req.SnapshotId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	requested := deref(b.EnvironmentId)
	if requested == "" && r.EnvironmentID == "" {
		requested = snap.EnvironmentID
	}
	envID, err := backupRunEnv(r, requested)
	if err != nil {
		return nil, err
	}
	p, err = requireEnv(ctx, auth.PermBackupRestore, envID)
	if err != nil {
		return nil, err
	}
	if _, on := h.fourEyesRule(ctx, store.RuleBackupRestore, envID); on && !approvedByFourEyes(ctx) {
		return nil, h.fileFourEyes(ctx, "Wiederherstellung aus Snapshot "+truncate(snap.ID, 12)+" auf "+h.envName(ctx, envID),
			toolFourEyesRestore, fourEyesRestoreArgs{RepositoryID: r.ID, SnapshotID: snap.ID, Body: *b, EnvironmentID: envID})
	}
	t := restoreTarget{RepositoryID: r.ID, SnapshotID: snap.ID, SourcePath: b.SourcePath, TargetVolume: strings.TrimSpace(deref(b.TargetVolume)),
		InPlace: deref(b.InPlace), Confirm: deref(b.Confirm), StopContainers: deref(b.StopContainers), Includes: deref(b.Includes)}
	j, err := h.enqueueAs(ctx, p, jobBackupRestore, envID, marshalTarget(t), 1, "")
	if err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "backup.restore", ResourceType: "backup_repository", ResourceID: r.ID, ResourceName: r.Name,
		EnvironmentID: envID, Outcome: outcomeSuccess, Details: map[string]any{"job": j.ID, "snapshot": snap.ID, "target": json.RawMessage(j.Target)}})
	return api.RestoreBackupSnapshot202JSONResponse(toAPIJob(j)), nil
}

func (h *handlers) CheckBackupRepository(ctx context.Context, req api.CheckBackupRepositoryRequestObject) (api.CheckBackupRepositoryResponseObject, error) {
	r, err := h.getBackupRepoFor(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	var host, subset string
	if req.Body != nil {
		host, subset = deref(req.Body.EnvironmentId), deref(req.Body.ReadDataSubset)
	}
	envID, err := backupRunEnv(r, host)
	if err != nil {
		return nil, err
	}
	p, err := requireEnv(ctx, auth.PermBackupRun, envID)
	if err != nil {
		return nil, err
	}
	j, err := h.enqueueAs(ctx, p, jobBackupCheck, envID, marshalTarget(checkTarget{RepositoryID: r.ID, ReadDataSubset: subset}), 0, "")
	if err != nil {
		return nil, err
	}
	return api.CheckBackupRepository202JSONResponse(toAPIJob(j)), nil
}

func (h *handlers) PruneBackupRepository(ctx context.Context, req api.PruneBackupRepositoryRequestObject) (api.PruneBackupRepositoryResponseObject, error) {
	r, err := h.getBackupRepoFor(ctx, req.RepositoryId)
	if err != nil {
		return nil, err
	}
	envID, err := backupRunEnv(r, hostOf(req.Body))
	if err != nil {
		return nil, err
	}
	p, err := requireEnv(ctx, auth.PermBackupRun, envID)
	if err != nil {
		return nil, err
	}
	j, err := h.enqueueAs(ctx, p, jobBackupPrune, envID, marshalTarget(pruneRepoTarget{RepositoryID: r.ID}), 0, "")
	if err != nil {
		return nil, err
	}
	return api.PruneBackupRepository202JSONResponse(toAPIJob(j)), nil
}
