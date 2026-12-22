package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/backup"
	"github.com/callmetechie/con10er/internal/restic"
	"github.com/callmetechie/con10er/internal/store"
)

// The way of the data of a cloud backup. A cloud host runs programs of
// customers, so nothing that opens a backup may ever be there: a helper
// without network, limited like any container of the customer, only reads the
// volumes and sends them as tar through the Docker connection. restic runs on
// the operator's side and never sees a file system of a customer; archives
// are only unpacked in such a helper again. Every customer has a repository
// and password of their own.

const (
	cloudArchive = "/volumes.tar" // the only file in a snapshot
	cloudDataDir = "/data"        // /data/<volume> in the helper
	// cloudUnpack empties the volumes and fills them again from an archive of
	// $1 bytes. It counts because the end of the input does not get through
	// to an agent.
	cloudUnpack = "find " + cloudDataDir + " -mindepth 2 -delete && head -c \"$1\" | tar -xf - -C " + cloudDataDir
)

// Limits of helper containers on a cloud host.
const (
	cloudHelperMemory = 512 << 20
	cloudHelperCPUs   = 1e9
	cloudHelperPids   = 128
)

var errNoBackupHost = errStatus(http.StatusServiceUnavailable, "environment_unavailable",
	"Für die Sicherung der CON10ER Cloud braucht CON10ER Docker auf dem eigenen Server oder einem anderen Host, der kein Cloud-Host ist")

// cloudBackupEnv is where restic runs: on this server, else on another host
// of the operator, never on a cloud host.
func (h *handlers) cloudBackupEnv(ctx context.Context) (string, error) {
	octx := store.WithTenant(ctx, store.DefaultTenantID)
	envs, err := h.opts.Store.ListHosts(octx)
	if err != nil {
		return "", err
	}
	hosts, err := h.opts.Store.ListCloudHosts(store.Unscoped(ctx))
	if err != nil {
		return "", err
	}
	cloud := map[string]bool{}
	for _, c := range hosts {
		cloud[c.EnvID] = true
	}
	other := ""
	for _, e := range envs {
		if cloud[e.ID] || isSlot(e) {
			continue
		}
		if _, _, err := h.engine(octx, e.ID); err != nil {
			continue
		}
		if e.Kind == store.EnvironmentLocal {
			return e.ID, nil
		}
		if other == "" && h.cloudHostOnline(e.ID) {
			other = e.ID
		}
	}
	if other == "" {
		return "", errNoBackupHost
	}
	return other, nil
}

func cloudRepoAAD(tenantID, repoID string) string { return "cloud-repo:" + tenantID + ":" + repoID }

// cloudRepo opens the repository of a customer in the operator's target. With
// create it is made when there is none; else that is store.ErrNotFound.
func (h *handlers) cloudRepo(ctx context.Context, tenantID string, r store.BackupRepository, create bool) (*resticRun, error) {
	uctx := store.Unscoped(ctx)
	row, err := h.opts.Store.GetCloudRepo(uctx, tenantID, r.ID)
	if isStoreNotFound(err) && create {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		if err := h.opts.Store.AddCloudRepo(uctx, store.CloudRepo{TenantID: tenantID, RepositoryID: r.ID, CreatedAt: time.Now(),
			Password: h.opts.Secrets.Seal([]byte(hex.EncodeToString(raw)), cloudRepoAAD(tenantID, r.ID))}); err != nil {
			return nil, err
		}
		row, err = h.opts.Store.GetCloudRepo(uctx, tenantID, r.ID)
	}
	if err != nil {
		return nil, err
	}
	pw, err := h.opts.Secrets.Open(row.Password, cloudRepoAAD(tenantID, r.ID))
	if err != nil {
		return nil, fmt.Errorf("password of a customer's backups: %w", err)
	}
	repo, err := h.openBackupRepo(r)
	if err != nil {
		return nil, err
	}
	if repo.Kind == restic.KindLocal {
		return nil, errors.New("das Backup-Ziel ist ein Ordner auf einem Host")
	}
	repo = repo.Sub("con10er-cloud-" + tenantID)
	repo.Password = string(pw)
	envID, err := h.cloudBackupEnv(ctx)
	if err != nil {
		return nil, err
	}
	rr, err := h.resticFor(store.WithTenant(ctx, store.DefaultTenantID), envID, r.ID, repo, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	rr.runner.Timeout = cloudBackupTimeout
	if row.InitializedAt == nil && create {
		if _, err := rr.runner.Init(ctx, repo); err != nil && !errors.Is(err, restic.ErrRepoExists) {
			return nil, rr.redact(err)
		}
		if err := h.opts.Store.MarkCloudRepoInitialized(uctx, tenantID, r.ID, time.Now()); err != nil {
			return nil, err
		}
	}
	return rr, nil
}

// redact takes the secrets of the repository out of an error.
func (rr *resticRun) redact(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(rr.repo.Redactor().Redact(err.Error()))
}

// unlocked runs fn once more when a lock was in the way that a stopped
// server left behind.
func (rr *resticRun) unlocked(ctx context.Context, fn func() error) error {
	err := fn()
	if errors.Is(err, restic.ErrLocked) && rr.runner.Unlock(ctx, rr.repo, false) == nil {
		err = fn()
	}
	return err
}

// cloudHelper runs a command on the volumes of a customer, without network
// and without anything of CON10ER's. The policy of the slot adds the limits
// and the runtime.
func (h *handlers) cloudHelper(ctx context.Context, sl store.CloudSlot, vols []string, write bool, command []string, in io.Reader, out io.Writer) error {
	c, err := h.helperEngine(sl.EnvID)
	if err != nil {
		return err
	}
	ex := &backup.ContainerExecutor{Client: c, Image: h.backupImage(), Entrypoint: command, NetworkMode: "none", CapAdd: backup.ReadCaps,
		Labels: map[string]string{"io.con10er.purpose": "cloud-backup"}}
	if write {
		ex.CapAdd = backup.RestoreCaps
	}
	for _, v := range vols {
		ex.Mounts = append(ex.Mounts, backup.Mount{Volume: true, Source: v, Target: cloudDataDir + "/" + v, ReadOnly: !write})
	}
	var exec restic.Executor = ex
	if h.opts.BackupExecutor != nil {
		exec = h.opts.BackupExecutor(c, ex)
	}
	var stderr strings.Builder
	code, err := exec.Execute(ctx, restic.Command{Stdin: in, Stdout: out, Stderr: &stderr})
	if err != nil {
		return err
	}
	if code != 0 {
		return &helperError{code: code, text: lastLines(stderr.String(), 5)}
	}
	return nil
}

type helperError struct {
	code int
	text string
}

func (e *helperError) Error() string {
	return fmt.Sprintf("helper ended with code %d: %s", e.code, e.text)
}

// saveVolumes stores the volumes as one archive. live allows files to go
// while tar reads: their programs are running.
func (h *handlers) saveVolumes(ctx context.Context, sl store.CloudSlot, rr *resticRun, vols []string, opts restic.BackupOptions, live bool) (string, error) {
	var sum restic.BackupSummary
	err := rr.unlocked(ctx, func() error {
		tctx, cancel := context.WithCancel(ctx)
		defer cancel()
		pr, pw := io.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			err := h.cloudHelper(tctx, sl, vols, false, []string{"tar", "-C", cloudDataDir, "-cf", "-", "."}, nil, pw)
			var he *helperError
			if live && errors.As(err, &he) && strings.Contains(he.text, "delayed from previous errors") {
				err = nil // the archive is whole but for files that are gone
			}
			_ = pw.CloseWithError(err)
		}()
		var err error
		sum, err = rr.runner.BackupStdin(ctx, rr.repo, cloudArchive, pr, opts)
		_ = pr.Close()
		cancel()
		<-done
		return err
	})
	if err != nil {
		return "", rr.redact(err)
	}
	return sum.SnapshotID, nil
}

// loadVolumes replaces the content of the volumes by that of a snapshot. They
// stay as they are until the archive has begun to arrive.
func (h *handlers) loadVolumes(ctx context.Context, sl store.CloudSlot, rr *resticRun, snapshot string, vols []string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, nodes, err := rr.runner.Ls(ctx, rr.repo, snapshot, "/")
	if err != nil {
		return rr.redact(err)
	}
	i := slices.IndexFunc(nodes, func(n restic.Node) bool { return n.Path == cloudArchive })
	if i < 0 {
		return errors.New("no archive in the snapshot")
	}
	pr, pw := io.Pipe()
	dumped := make(chan error, 1)
	go func() {
		err := rr.runner.Dump(ctx, rr.repo, snapshot, cloudArchive, pw)
		if err != nil {
			cancel() // not the end of the archive
		}
		_ = pw.CloseWithError(err)
		dumped <- err
	}()
	first := make([]byte, 1)
	_, err = io.ReadFull(pr, first)
	if err == nil {
		err = h.cloudHelper(ctx, sl, vols, true, []string{"sh", "-c", cloudUnpack, "sh", strconv.FormatUint(nodes[i].Size, 10)},
			io.MultiReader(bytes.NewReader(first), pr), io.Discard)
	}
	if err == nil {
		_, err = io.Copy(io.Discard, pr) // the end, or what broke the archive
	}
	_ = pr.CloseWithError(errors.New("unpacking ended"))
	if derr := <-dumped; derr != nil {
		err = errors.Join(err, derr)
	}
	return rr.redact(err)
}
