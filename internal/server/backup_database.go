package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/config"
	"github.com/callmetechie/con10er/internal/jobs"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/selfupdate"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// Backup of CON10ER's own database (M12).
//
// A policy whose only source is "database" backs up the server's database
// with restic like any other policy (target, schedule, retention). The
// server writes a consistent copy first: SQLite with VACUUM INTO while it
// keeps running, PostgreSQL with pg_dump --format=custom in a helper
// container (image postgres:<server major>-alpine, or PGDumpImage) on the
// policy's host. The copy is streamed into the restic helper container and
// stored at the database's own path (SQLite) or <DATA_DIR>/con10er.dump
// (PostgreSQL), so a restore puts it back where it belongs. The server
// never replaces its own running database: GetBackupDatabaseRestore returns
// the steps for the detected installation type.

// Reasons of a database backup (snapshot tag reason:<…>).
const (
	DatabaseBackupSchedule = "schedule"
	DatabaseBackupManual   = "manual"
	DatabaseBackupUpdate   = "update"
)

// ErrNoDatabaseBackupPolicy is returned by BackupDatabase when no backup
// policy has CON10ER's database as source.
var ErrNoDatabaseBackupPolicy = errors.New("keine Backup-Richtlinie für die CON10ER-Datenbank")

// DatabaseBackupRequest describes an automatic database backup.
type DatabaseBackupRequest struct {
	// Reason is DatabaseBackupUpdate or DatabaseBackupManual.
	Reason string
	// UpdateTo is the version CON10ER is about to be updated to (reason
	// update), stored as snapshot tag update-to:<version>.
	UpdateTo string
	// Wait waits until the backups finished and returns an error if one
	// failed; otherwise BackupDatabase returns after queueing.
	Wait bool
}

// BackupDatabase backs up CON10ER's own database now, with every policy that
// has it as source (for reason update only those with beforeUpdate). It is
// the hook for the self-update (M19), which calls it "vor Update":
//
//	jobs, err := h.BackupDatabase(ctx, DatabaseBackupRequest{Reason: DatabaseBackupUpdate, UpdateTo: "0.2.1", Wait: true})
//
// ErrNoDatabaseBackupPolicy means there is nothing to run (the caller
// decides whether to update without backup). The jobs run as the system
// actor "update" and are audited like other jobs.
func (h *handlers) BackupDatabase(ctx context.Context, req DatabaseBackupRequest) ([]store.Job, error) {
	if req.Reason == "" {
		req.Reason = DatabaseBackupManual
	}
	if req.Reason != DatabaseBackupUpdate && req.Reason != DatabaseBackupManual {
		return nil, fmt.Errorf("unbekannter Anlass %q", req.Reason)
	}
	if req.UpdateTo != "" && restic.ValidateTags([]string{"update-to:" + req.UpdateTo}) != nil {
		return nil, fmt.Errorf("ungültige Version %q", req.UpdateTo)
	}
	pols, err := h.opts.Store.ListBackupPolicies(ctx, "")
	if err != nil {
		return nil, err
	}
	actor := withActor(ctx, actor{Type: "system", Name: "update"})
	var out []store.Job
	for _, p := range pols {
		sources, _, _ := decodePolicyParts(p)
		if !isDatabasePolicy(sources) || (req.Reason == DatabaseBackupUpdate && !sources[0].BeforeUpdate) {
			continue
		}
		target := marshalTarget(backupTarget{PolicyID: p.ID, Reason: req.Reason, UpdateTo: req.UpdateTo})
		norm, lock, err := h.kinds[jobBackup].prepare(actor, p.EnvironmentID, target)
		if err != nil {
			return out, err
		}
		j, err := h.runner.Enqueue(actor, jobs.Spec{Type: jobBackup, EnvironmentID: p.EnvironmentID, Target: norm, LockKey: lock, MaxAttempts: 1,
			CreatedBy: "update", ActorType: "system"})
		if err != nil {
			return out, err
		}
		h.audit(actor, auditEntry{Action: "job.create", ResourceType: "job", ResourceID: j.ID, ResourceName: jobBackup, EnvironmentID: p.EnvironmentID,
			Outcome: outcomeSuccess, Details: map[string]any{"type": jobBackup, "reason": req.Reason, "updateTo": req.UpdateTo}})
		out = append(out, j)
	}
	if len(out) == 0 {
		return nil, ErrNoDatabaseBackupPolicy
	}
	if !req.Wait {
		return out, nil
	}
	for i, j := range out {
		for !jobDone(j.Status) {
			select {
			case <-ctx.Done():
				return out, ctx.Err()
			case <-time.After(time.Second):
			}
			if j, err = h.opts.Store.GetJob(ctx, j.ID); err != nil {
				return out, err
			}
		}
		out[i] = j
		if j.Status != store.JobSucceeded {
			return out, fmt.Errorf("datenbank-Sicherung %s fehlgeschlagen: %s", j.ID, j.Error)
		}
	}
	return out, nil
}

func jobDone(status string) bool {
	return status == store.JobSucceeded || status == store.JobFailed || status == store.JobCancelled
}

// databaseFile is where the database copy lives in snapshots.
func (h *handlers) databaseFile() (string, error) {
	if h.opts.DBDriver == config.DriverPostgres {
		dir, err := filepath.Abs(h.dataDir())
		if err != nil {
			return "", err
		}
		return filepath.ToSlash(filepath.Join(dir, "con10er.dump")), nil
	}
	p, err := store.SQLiteFile(h.opts.DBDSN)
	return filepath.ToSlash(p), err
}

func (h *handlers) dataDir() string {
	if h.opts.DataDir == "" {
		return "./data"
	}
	return h.opts.DataDir
}

// databaseInfo describes the database for the Backups page.
func (h *handlers) databaseInfo(ctx context.Context) api.BackupDatabaseInfo {
	out := api.BackupDatabaseInfo{Driver: api.BackupDatabaseInfoDriverSqlite, Method: api.BackupDatabaseInfoMethodOnlineBackup}
	if h.opts.DBDriver == config.DriverPostgres {
		out.Driver, out.Method = api.BackupDatabaseInfoDriverPostgres, api.BackupDatabaseInfoMethodPgDump
	} else if f, err := h.databaseFile(); err == nil {
		out.File = &f
	}
	if h.opts.Store != nil {
		out.Version, _ = h.opts.Store.EngineVersion(ctx)
		out.SchemaVersion, _ = h.opts.Store.SchemaVersion(ctx)
	}
	return out
}

// dumpDatabase writes a consistent copy of the database to a new file in
// the data directory and returns its path; the caller removes it.
func (h *handlers) dumpDatabase(ctx context.Context, run *jobs.Run, c *client.Client, env store.Environment) (string, error) {
	dir := filepath.Join(h.dataDir(), "work", "db-backup")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	file := filepath.Join(dir, run.Job.ID+".tmp")
	_ = os.Remove(file)
	if h.opts.DBDriver != config.DriverPostgres {
		run.Logf("Online-Sicherung der SQLite-Datenbank (VACUUM INTO), der Server läuft weiter")
		if err := h.opts.Store.BackupSQLite(ctx, file); err != nil {
			return "", err
		}
		return file, nil
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // path built by the server
	if err != nil {
		return "", err
	}
	err = h.pgDump(ctx, run, c, env, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(file)
		return "", err
	}
	return file, nil
}

// pgDumpImage returns the pg_dump image for the server's major version.
func (h *handlers) pgDumpImage(ctx context.Context) (string, error) {
	if h.opts.PGDumpImage != "" {
		return h.opts.PGDumpImage, nil
	}
	major, err := h.opts.Store.PostgresMajorVersion(ctx)
	if err != nil {
		return "", err
	}
	return "postgres:" + strconv.Itoa(max(major, 13)) + "-alpine", nil
}

// pgDump runs pg_dump --format=custom in a helper container on the policy's
// host and writes the dump to out. The DSN reaches the container only
// through its environment. On the local host the helper shares the server
// container's network (or the host network for a binary installation), so
// the DSN resolves as it does for the server.
func (h *handlers) pgDump(ctx context.Context, run *jobs.Run, c *client.Client, env store.Environment, out io.Writer) error {
	image, err := h.pgDumpImage(ctx)
	if err != nil {
		return err
	}
	network := ""
	if env.Kind == store.EnvironmentLocal {
		if self := h.detectInstall(ctx); self.containerID != "" {
			network = "container:" + self.containerID
		} else if self.kind != "container" {
			network = "host"
		}
	}
	run.Logf("pg_dump --format=custom mit %s auf %s%s", image, env.Name, map[bool]string{true: " (Netz " + network + ")", false: ""}[network != ""])
	ex := &backup.ContainerExecutor{Client: c, Image: image, CapAdd: []string{}, NetworkMode: network,
		Entrypoint: []string{"sh", "-c", `exec pg_dump --format=custom --no-password --dbname="$CON10ER_DB_DSN"`},
		Labels:     map[string]string{"io.con10er.environment": env.ID, "io.con10er.purpose": "pg_dump"}}
	var exec restic.Executor = ex
	if h.opts.BackupExecutor != nil {
		exec = h.opts.BackupExecutor(c, ex)
	}
	red := restic.NewRedactor(h.opts.DBDSN)
	var stderr strings.Builder
	code, err := exec.Execute(ctx, restic.Command{Env: []string{"CON10ER_DB_DSN=" + h.opts.DBDSN}, Stdout: out, Stderr: &stderr})
	if err != nil {
		return fmt.Errorf("pg_dump: %s", red.Redact(err.Error()))
	}
	if code != 0 {
		return fmt.Errorf("pg_dump endete mit Code %d: %s", code, red.Redact(lastLines(stderr.String(), 3)))
	}
	return nil
}

// selfInstall is how this server runs.
type selfInstall struct {
	kind        string // container, binary, systemd
	containerID string // when the local Docker host runs this server
	name        string // container name
	dataVolume  string // volume (or host path) mounted at the data directory
}

// detectInstall finds out whether the server runs in a container (and
// which, via the local Docker host), under systemd or as a plain binary.
func (h *handlers) detectInstall(ctx context.Context) selfInstall {
	out := selfInstall{kind: "binary"}
	if os.Getenv("INVOCATION_ID") != "" {
		out.kind = "systemd"
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		out.kind = "container"
	} else if _, err := os.Stat("/run/.containerenv"); err == nil {
		out.kind = "container"
	}
	if out.kind != "container" || h.opts.Store == nil || h.opts.Docker == nil {
		return out
	}
	local, err := h.opts.Store.GetLocalEnvironment(ctx)
	if err != nil {
		return out
	}
	c, err := h.opts.Docker.Get(local.ID)
	if err != nil {
		return out
	}
	hostname, err := os.Hostname()
	if err != nil {
		return out
	}
	ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := c.ContainerInspect(ictx, hostname, client.ContainerInspectOptions{})
	if err != nil || res.Container.Config == nil || res.Container.Config.Hostname != hostname {
		// With the host network the hostname is the host's: find the own
		// container ID in the mount table instead (/var/lib/docker/containers/<id>/…).
		id := selfupdate.OwnContainerID()
		if id == "" {
			return out
		}
		if res, err = c.ContainerInspect(ictx, id, client.ContainerInspectOptions{}); err != nil || res.Container.Config == nil {
			return out
		}
	}
	out.containerID, out.name = res.Container.ID, strings.TrimPrefix(res.Container.Name, "/")
	dataDir, _ := filepath.Abs(h.dataDir())
	for _, m := range res.Container.Mounts {
		if m.Destination == dataDir {
			out.dataVolume = m.Name
			if m.Type == "bind" {
				out.dataVolume = m.Source
			}
		}
	}
	return out
}

func (h *handlers) GetBackupDatabaseRestore(ctx context.Context, req api.GetBackupDatabaseRestoreRequestObject) (api.GetBackupDatabaseRestoreResponseObject, error) {
	p, err := requirePlatform(ctx)
	if err == nil {
		p, err = require(ctx, auth.PermBackupRestore)
	}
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
	info := backup.ParseTags(snap.Tags)
	if info.Database == "" {
		return nil, badRequest("Der Snapshot enthält nicht die CON10ER-Datenbank")
	}
	repo, err := h.openBackupRepo(r)
	if err != nil {
		return nil, err
	}
	file := ""
	if len(snap.Paths) > 0 {
		file = snap.Paths[0]
	}
	current, _ := h.opts.Store.LatestSchemaVersion()
	self := h.detectInstall(ctx)
	out := api.BackupDatabaseRestore{SnapshotId: snap.ID, ShortId: snap.ShortID, Driver: api.BackupDatabaseRestoreDriver(info.Database),
		Detected: api.BackupDatabaseRestoreDetected(self.kind), CurrentSchemaVersion: current, NeedsSshAccess: repo.Kind == restic.KindSFTP}
	if info.Schema > 0 {
		out.SchemaVersion = ptr(info.Schema)
	}
	in := restoreInput{repo: repo, image: h.backupImage(), snapshot: snap.ShortID, file: file, postgres: info.Database == "postgres",
		container: self.name, volume: self.dataVolume, dataDir: filepath.ToSlash(h.dataDir())}
	if in.container == "" {
		in.container = "con10er"
	}
	if in.volume == "" {
		in.volume = "con10er_data"
	}
	if d, err := filepath.Abs(h.dataDir()); err == nil {
		in.dataDir = filepath.ToSlash(d)
	}
	for _, kind := range []string{"container", "binary", "systemd"} {
		out.Variants = append(out.Variants, restoreVariant(kind, in))
	}
	h.audit(ctx, auditEntry{Action: "backup.database_restore_instructions", ResourceType: "backup_repository", ResourceID: r.ID,
		ResourceName: r.Name, Outcome: outcomeSuccess, Details: map[string]any{"snapshot": snap.ID}})
	return api.GetBackupDatabaseRestore200JSONResponse(out), nil
}

// restoreInput is what the restore commands are built from.
type restoreInput struct {
	repo      restic.Repository
	image     string
	snapshot  string
	file      string
	postgres  bool
	container string
	volume    string
	dataDir   string
}

// shellQuote quotes s for sh if needed.
func shellQuote(s string) string {
	safe := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@%+=:,./_-", r)
	}
	if s != "" && !strings.ContainsFunc(s, func(r rune) bool { return !safe(r) }) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// repoEnvFlags returns the -e flags for docker run (values of secrets come
// from the caller's environment) and the variables to export.
func repoEnvFlags(repo restic.Repository) (flags []string, exports []string) {
	flags = []string{"-e RESTIC_REPOSITORY=" + shellQuote(repo.URL()), "-e RESTIC_PASSWORD"}
	exports = []string{"export RESTIC_REPOSITORY=" + shellQuote(repo.URL()), "export RESTIC_PASSWORD='…'  # Passwort des Backup-Ziels"}
	switch repo.Kind {
	case restic.KindS3:
		flags = append(flags, "-e AWS_ACCESS_KEY_ID", "-e AWS_SECRET_ACCESS_KEY")
		exports = append(exports, "export AWS_ACCESS_KEY_ID="+shellQuote(repo.AccessKeyID), "export AWS_SECRET_ACCESS_KEY='…'")
		if repo.Region != "" {
			flags = append(flags, "-e AWS_DEFAULT_REGION="+shellQuote(repo.Region))
		}
	case restic.KindB2:
		flags = append(flags, "-e B2_ACCOUNT_ID", "-e B2_ACCOUNT_KEY")
		exports = append(exports, "export B2_ACCOUNT_ID="+shellQuote(repo.AccountID), "export B2_ACCOUNT_KEY='…'")
	case restic.KindREST:
		if repo.RESTPassword != "" {
			flags = append(flags, "-e RESTIC_REST_USERNAME", "-e RESTIC_REST_PASSWORD")
			exports = append(exports, "export RESTIC_REST_USERNAME=…", "export RESTIC_REST_PASSWORD='…'")
		}
	case restic.KindSFTP:
		flags = append(flags, `-v "$HOME/.ssh:/root/.ssh:ro"`)
	case restic.KindLocal:
		flags = append(flags, "-v "+shellQuote(repo.Path)+":"+shellQuote(repo.Path))
	}
	return flags, exports
}

// restoreVariant builds the commands for one installation type.
func restoreVariant(kind string, in restoreInput) api.BackupDatabaseRestoreVariant {
	flags, exports := repoEnvFlags(in.repo)
	v := api.BackupDatabaseRestoreVariant{Type: api.BackupDatabaseRestoreVariantType(kind)}
	dir := shellQuote(in.dataDir)
	switch kind {
	case "container":
		v.StopCommand, v.StartCommand = "docker stop "+shellQuote(in.container), "docker start "+shellQuote(in.container)
	case "systemd":
		v.StopCommand, v.StartCommand = "sudo systemctl stop con10er", "sudo systemctl start con10er"
	default:
		v.StopCommand, v.StartCommand = "kill -INT $(pidof con10er-server)", "con10er-server"
	}
	var restore []string
	if kind == "container" {
		run := "docker run --rm"
		if !in.postgres {
			run += " -v " + shellQuote(in.volume) + ":" + dir
		}
		run += " \\\n  " + strings.Join(flags, " ") + " \\\n  " + in.image
		if in.postgres {
			restore = append(restore, run+" dump "+in.snapshot+" "+shellQuote(in.file)+" > con10er.dump")
		} else {
			restore = append(restore, run+" restore "+in.snapshot+" --target / --include "+shellQuote(in.file))
		}
	} else {
		sudo := map[bool]string{true: "sudo -E ", false: ""}[kind == "systemd"]
		if in.postgres {
			restore = append(restore, sudo+"restic dump "+in.snapshot+" "+shellQuote(in.file)+" > con10er.dump")
		} else {
			restore = append(restore, sudo+"restic restore "+in.snapshot+" --target / --include "+shellQuote(in.file))
		}
	}
	if in.postgres {
		restore = append(restore, `pg_restore --clean --if-exists --no-owner --dbname "$CON10ER_DB_DSN" con10er.dump`)
	} else {
		wal := shellQuote(in.file+"-wal") + " " + shellQuote(in.file+"-shm")
		if kind == "container" {
			restore = append(restore, "docker run --rm -v "+shellQuote(in.volume)+":"+dir+" --entrypoint rm "+in.image+" -f "+wal)
		} else {
			restore = append(restore, map[bool]string{true: "sudo ", false: ""}[kind == "systemd"]+"rm -f "+wal)
		}
	}
	v.RestoreCommand = ptr(strings.Join(restore, "\n"))
	lines := []string{"#!/bin/sh", "# CON10ER-Datenbank aus Snapshot " + in.snapshot + " wiederherstellen (" + kind + ")", "set -e"}
	if kind != "container" {
		lines = append(lines, exports...)
	} else {
		lines = append(lines, exports[1:]...)
	}
	lines = append(lines, v.StopCommand)
	lines = append(lines, restore...)
	lines = append(lines, v.StartCommand)
	v.Script = strings.Join(lines, "\n") + "\n"
	return v
}

// dbBackupParts prepares the database copy of a policy run: the file to
// stream into the restic container, its path in the snapshot and the tags.
func (h *handlers) dbBackupParts(ctx context.Context, run *jobs.Run, c *client.Client, env store.Environment, t backupTarget) (backup.File,
	[]string, error,
) {
	target, err := h.databaseFile()
	if err != nil {
		return backup.File{}, nil, jobs.Permanent(err)
	}
	tmp, err := h.dumpDatabase(ctx, run, c, env)
	if err != nil {
		return backup.File{}, nil, fmt.Errorf("datenbank-Kopie: %w", err)
	}
	st, err := os.Stat(tmp)
	if err != nil {
		return backup.File{}, nil, err
	}
	run.Logf("Kopie der Datenbank: %d Bytes", st.Size())
	driver := "sqlite"
	if h.opts.DBDriver == config.DriverPostgres {
		driver = "postgres"
	}
	schema, _ := h.opts.Store.SchemaVersion(ctx)
	reason := t.Reason
	if reason == "" {
		reason = DatabaseBackupManual
		if run.Job.ScheduleID != "" {
			reason = DatabaseBackupSchedule
		}
	}
	tags := []string{backup.DatabaseTag(driver), backup.SchemaTag(schema), backup.ReasonTag(reason), "version:" + versionTag()}
	if t.UpdateTo != "" {
		tags = append(tags, backup.UpdateToTag(t.UpdateTo))
	}
	return backup.File{Path: target, Source: tmp, Mode: 0o600, UID: os.Getuid(), GID: os.Getgid()}, tags, nil
}

// versionTag is the server version as a restic tag.
func versionTag() string {
	v := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_.:=@+-", r) {
			return r
		}
		return '-'
	}, version.Version)
	if v == "" {
		return "unknown"
	}
	return v
}
