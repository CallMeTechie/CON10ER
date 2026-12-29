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

	"github.com/moby/moby/client"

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

// cloudResticCall is the longest for commands that only read or write a few
// files of a repository; copies have the time of who starts them.
const cloudResticCall = 10 * time.Minute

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
	cloud, err := h.cloudHostIDs(ctx)
	if err != nil {
		return "", err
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

// cloudHostIDs are the hosts with stacks of customers of CON10ER Cloud.
func (h *handlers) cloudHostIDs(ctx context.Context) (map[string]bool, error) {
	hosts, err := h.opts.Store.ListCloudHosts(store.Unscoped(ctx))
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, c := range hosts {
		out[c.EnvID] = true
	}
	return out, nil
}

// cloudRepoName is the folder of a customer in the target.
func cloudRepoName(tenantID string) string { return "con10er-cloud-" + tenantID }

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
	if repo, err = repo.Sub(cloudRepoName(tenantID)); err != nil {
		return nil, err
	}
	repo.Password = string(pw)
	envID, err := h.cloudBackupEnv(ctx)
	if err != nil {
		return nil, err
	}
	rr, err := h.resticFor(store.WithTenant(ctx, store.DefaultTenantID), envID, r.ID, repo, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	rr = rr.within(cloudResticCall)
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

// within is rr with another limit for each command, 0 = that of the context.
func (rr *resticRun) within(d time.Duration) *resticRun {
	out, run := *rr, *rr.runner
	run.Timeout = d
	out.runner = &run
	return &out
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
	at := map[string]string{}
	for _, v := range vols {
		at[v] = v
	}
	return h.runCloudHelper(ctx, c, at, write, command, in, out)
}

// runCloudHelper is cloudHelper with a client of the caller; vols are the
// volumes and the folders below cloudDataDir where the command finds them.
func (h *handlers) runCloudHelper(ctx context.Context, c *client.Client, vols map[string]string, write bool, command []string, in io.Reader, out io.Writer) error {
	ex := &backup.ContainerExecutor{Client: c, Image: h.backupImage(), Entrypoint: command, NetworkMode: "none", CapAdd: backup.ReadCaps,
		Labels: map[string]string{"io.con10er.purpose": "cloud-backup"}}
	if write {
		ex.CapAdd = backup.RestoreCaps
	}
	for _, v := range sortedKeys(vols) {
		ex.Mounts = append(ex.Mounts, backup.Mount{Volume: true, Source: v, Target: cloudDataDir + "/" + vols[v], ReadOnly: !write})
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

var errBackupTooBig = errors.New("more data or files than a backup may have")

// cloudScan counts entries and apparent size: a sparse file is as long as it
// says, whatever it takes on the disk.
const cloudScan = "find " + cloudDataDir + ` -mindepth 2 -exec stat -c %s {} + 2>/dev/null | awk '{ s += $1 } END { printf "%d %.0f\n", NR, s }'`

// scanVolumes returns the apparent size of the volumes, or errBackupTooBig.
func (h *handlers) scanVolumes(ctx context.Context, sl store.CloudSlot, vols []string) (int64, error) {
	limit := int64(cloudBackupBytes)
	set, err := h.cloudSettings(ctx)
	if err != nil {
		return 0, err
	}
	if set.DiskMb > 0 {
		limit = min(limit, 2*int64(set.DiskMb)<<20)
	}
	sctx, cancel := context.WithTimeout(ctx, cloudScanBudget)
	defer cancel()
	var out strings.Builder
	if err := h.cloudHelper(sctx, sl, vols, false, []string{"sh", "-c", cloudScan}, nil, &out); err != nil {
		if ctx.Err() == nil && sctx.Err() != nil {
			return 0, fmt.Errorf("%w: counting them took too long", errBackupTooBig)
		}
		return 0, err
	}
	var files, size int64
	if _, err := fmt.Sscan(out.String(), &files, &size); err != nil {
		return 0, fmt.Errorf("size of the volumes: %w", err)
	}
	if files > cloudBackupFiles || size > limit || size < 0 {
		return 0, fmt.Errorf("%w: %d files, %d MB", errBackupTooBig, files, size>>20)
	}
	return size, nil
}

// capWriter ends with errBackupTooBig when more comes than left.
type capWriter struct {
	w    io.Writer
	left int64
}

func (l *capWriter) Write(p []byte) (int, error) {
	if l.left -= int64(len(p)); l.left < 0 {
		return 0, errBackupTooBig
	}
	return l.w.Write(p)
}

// saveVolumes stores the volumes, size bytes long, as one archive. live allows files to go
// while tar reads: their programs are running.
func (h *handlers) saveVolumes(ctx context.Context, sl store.CloudSlot, rr *resticRun, vols []string, size int64, opts restic.BackupOptions, live bool) (string, error) {
	rr = rr.within(0)
	// What is written meanwhile, and the headers of the archive.
	most := size + size/4 + 2048*cloudBackupFiles
	var sum restic.BackupSummary
	err := rr.unlocked(ctx, func() error {
		tctx, cancel := context.WithCancel(ctx)
		defer cancel()
		pr, pw := io.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			err := h.cloudHelper(tctx, sl, vols, false, []string{"tar", "-C", cloudDataDir, "-cf", "-", "."}, nil, &capWriter{pw, most})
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
	if errors.Is(err, errBackupTooBig) {
		return "", errBackupTooBig
	}
	if err != nil {
		return "", rr.redact(err)
	}
	return sum.SnapshotID, nil
}

// loadVolumes replaces the content of the volumes by that of a snapshot. They
// stay as they are until the archive has begun to arrive.
func (h *handlers) loadVolumes(ctx context.Context, sl store.CloudSlot, rr *resticRun, snapshot string, vols []string) error {
	c, err := h.helperEngine(sl.EnvID)
	if err != nil {
		return err
	}
	return h.loadVolumesOn(ctx, c, rr, snapshot, vols)
}

// loadVolumesOn is loadVolumes with a client of the caller.
func (h *handlers) loadVolumesOn(ctx context.Context, c *client.Client, rr *resticRun, snapshot string, vols []string) error {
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
	rr = rr.within(0)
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
		at := map[string]string{}
		for _, v := range vols {
			at[v] = v
		}
		err = h.runCloudHelper(ctx, c, at, true, []string{"sh", "-c", cloudUnpack, "sh", strconv.FormatUint(nodes[i].Size, 10)},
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
