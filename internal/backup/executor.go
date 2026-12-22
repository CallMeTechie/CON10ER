// Package backup runs restic on Docker hosts and executes backup hooks.
//
// restic is started as a short-lived helper container on the host whose
// data is backed up (ContainerExecutor), through the same Docker connection
// as everything else; for agent hosts that is the agent's Docker proxy. The
// data therefore only travels from the host to the backup target, never
// through the server. Secrets reach the container only through its
// environment.
package backup

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/restic"
)

// Labels and names of the helper containers and volumes.
const (
	// HelperLabel marks containers and volumes created for restic.
	HelperLabel = "io.con10er.helper"
	// HelperValue is the value of HelperLabel.
	HelperValue = "restic"
	// CacheVolume keeps restic's cache between runs on a host.
	CacheVolume = "con10er-restic-cache"
	// CacheDir is where CacheVolume is mounted in the helper container.
	CacheDir = "/cache"
	// DataDir is where volumes to back up are mounted (/data/<volume>).
	DataDir = "/data"
	// RestoreDir is where the target volume of a restore is mounted.
	RestoreDir = "/restore"
	// DefaultImage is the restic image used when none is configured.
	DefaultImage = "restic/restic:0.18.1"
)

// Capabilities of the helper container. All others are dropped; the
// container is never privileged and gets no Docker socket.
var (
	// ReadCaps let restic read files of every owner.
	ReadCaps = []string{"DAC_READ_SEARCH", "DAC_OVERRIDE"}
	// RestoreCaps additionally let restic restore owners and modes.
	RestoreCaps = []string{"DAC_READ_SEARCH", "DAC_OVERRIDE", "CHOWN", "FOWNER", "FSETID"}
)

// Mount is a volume or host directory mounted into the helper container.
type Mount struct {
	// Volume is a named volume; otherwise Source is a host path.
	Volume   bool
	Source   string
	Target   string
	ReadOnly bool
}

// File is written into the helper container before it starts (e.g. a
// stack's compose file that is backed up with the volumes, or a database
// dump). The content is Data, or the local file Source when set (streamed,
// so it may be large).
type File struct {
	Path   string // absolute
	Data   []byte
	Source string
	// Mode defaults to 0600; UID and GID to 0 (root).
	Mode     int64
	UID, GID int
	// ParentsFromDisk takes owner and mode of the parent directories from
	// the same directories on the local disk (for a file that is restored
	// to where it came from, e.g. the server's database).
	ParentsFromDisk bool
}

// ContainerExecutor runs restic in a helper container. It implements
// restic.Executor; one executor describes the mounts of one job.
type ContainerExecutor struct {
	Client *client.Client
	// Image is a restic image whose entrypoint is restic.
	Image  string
	Mounts []Mount
	Files  []File
	// CapAdd defaults to ReadCaps.
	CapAdd []string
	// Labels are added to HelperLabel.
	Labels map[string]string
	// Cache mounts CacheVolume at CacheDir (creating the volume if needed);
	// the runner should then use CacheDir as its cache directory.
	Cache bool
	// Grace is how long restic gets after SIGINT (default restic.CancelGrace).
	Grace time.Duration
	// Entrypoint replaces the image's entrypoint (restic), e.g. for df or
	// sftp in the same image.
	Entrypoint []string
	// NetworkMode is the container's network ("" for the default bridge).
	NetworkMode string
}

var _ restic.Executor = (*ContainerExecutor)(nil)

func (e *ContainerExecutor) image() string {
	if e.Image == "" {
		return DefaultImage
	}
	return e.Image
}

// EnsureImage pulls the image if it is missing.
func EnsureImage(ctx context.Context, c *client.Client, ref string) error {
	if _, err := c.ImageInspect(ctx, ref); err == nil {
		return nil
	} else if !cerrdefs.IsNotFound(err) {
		return err
	}
	resp, err := c.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	defer func() { _ = resp.Close() }()
	if err := docker.WaitPull(ctx, resp); err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	return nil
}

// EnsureCacheVolume creates the cache volume (a no-op if it exists).
func EnsureCacheVolume(ctx context.Context, c *client.Client) error {
	_, err := c.VolumeCreate(ctx, client.VolumeCreateOptions{Name: CacheVolume, Labels: map[string]string{HelperLabel: HelperValue}})
	return err
}

// tarFiles writes files as a tar archive to w.
func tarFiles(w io.Writer, files []File) error {
	tw := tar.NewWriter(w)
	dirs := map[string]bool{}
	now := time.Now()
	for _, f := range files {
		p := path.Clean(f.Path)
		if !strings.HasPrefix(p, "/") || p == "/" {
			return fmt.Errorf("invalid file path %q", f.Path)
		}
		var parents []string
		for d := path.Dir(p); d != "/" && !dirs[d]; d = path.Dir(d) {
			parents = append([]string{d}, parents...)
			dirs[d] = true
		}
		for _, d := range parents {
			hdr := &tar.Header{Typeflag: tar.TypeDir, Name: strings.TrimPrefix(d, "/") + "/", Mode: 0o755, ModTime: now}
			if f.ParentsFromDisk {
				diskOwner(d, hdr)
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
		}
		mode := f.Mode
		if mode == 0 {
			mode = 0o600
		}
		hdr := &tar.Header{Typeflag: tar.TypeReg, Name: strings.TrimPrefix(p, "/"), Mode: mode, Size: int64(len(f.Data)), ModTime: now,
			Uid: f.UID, Gid: f.GID}
		if f.Source == "" {
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if _, err := tw.Write(f.Data); err != nil {
				return err
			}
			continue
		}
		if err := copyFileInto(tw, hdr, f.Source); err != nil {
			return err
		}
	}
	return tw.Close()
}

// copyFileInto adds the local file src to tw under hdr.
func copyFileInto(tw *tar.Writer, hdr *tar.Header, src string) error {
	fh, err := os.Open(src) //nolint:gosec // src is a file the server wrote itself
	if err != nil {
		return err
	}
	defer func() { _ = fh.Close() }()
	st, err := fh.Stat()
	if err != nil {
		return err
	}
	hdr.Size, hdr.ModTime = st.Size(), st.ModTime()
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if _, err := io.CopyN(tw, fh, st.Size()); err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	return nil
}

// Execute implements restic.Executor: it creates the helper container,
// copies Files into it, attaches to its output, starts it, waits for it and
// removes it again (also when ctx ends; restic then gets SIGINT and Grace
// to release its locks).
func (e *ContainerExecutor) Execute(ctx context.Context, cmd restic.Command) (int, error) {
	if e.Client == nil {
		return -1, errors.New("no Docker client")
	}
	// Calls after cancellation (kill, wait, remove) use bg.
	bg := context.WithoutCancel(ctx)
	if err := EnsureImage(ctx, e.Client, e.image()); err != nil {
		return -1, fmt.Errorf("restic image %s: %w", e.image(), err)
	}
	mounts := make([]mount.Mount, 0, len(e.Mounts)+1)
	if e.Cache {
		if err := EnsureCacheVolume(ctx, e.Client); err != nil {
			return -1, fmt.Errorf("cache volume: %w", err)
		}
		mounts = append(mounts, mount.Mount{Type: mount.TypeVolume, Source: CacheVolume, Target: CacheDir})
	}
	for _, m := range e.Mounts {
		mm := mount.Mount{Type: mount.TypeBind, Source: m.Source, Target: m.Target, ReadOnly: m.ReadOnly}
		if m.Volume {
			mm.Type = mount.TypeVolume
		} else if !m.ReadOnly {
			mm.BindOptions = &mount.BindOptions{CreateMountpoint: true}
		}
		mounts = append(mounts, mm)
	}
	labels := map[string]string{HelperLabel: HelperValue}
	for k, v := range e.Labels {
		labels[k] = v
	}
	caps := e.CapAdd
	if caps == nil {
		caps = ReadCaps
	}
	created, err := e.Client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image:        e.image(),
			Entrypoint:   e.Entrypoint,
			Cmd:          cmd.Args,
			Env:          cmd.Env,
			Labels:       labels,
			AttachStdin:  cmd.Stdin != nil,
			OpenStdin:    cmd.Stdin != nil,
			StdinOnce:    cmd.Stdin != nil,
			AttachStdout: true,
			AttachStderr: true,
		},
		HostConfig: &container.HostConfig{
			Mounts:      mounts,
			LogConfig:   container.LogConfig{Type: "none"},
			CapDrop:     []string{"ALL"},
			CapAdd:      caps,
			SecurityOpt: []string{"no-new-privileges"},
			NetworkMode: container.NetworkMode(e.NetworkMode),
		},
	})
	if err != nil {
		return -1, fmt.Errorf("create restic container: %w", err)
	}
	id := created.ID
	defer func() {
		rctx, cancel := context.WithTimeout(bg, 30*time.Second)
		defer cancel()
		// RemoveVolumes drops anonymous volumes the image declares (e.g. the
		// data volume of the postgres image used for pg_dump); named volumes stay.
		_, _ = e.Client.ContainerRemove(rctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	}()
	if len(e.Files) > 0 {
		pr, pw := io.Pipe()
		go func() { _ = pw.CloseWithError(tarFiles(pw, e.Files)) }()
		_, err := e.Client.CopyToContainer(ctx, id, client.CopyToContainerOptions{DestinationPath: "/", Content: pr})
		_ = pr.CloseWithError(errors.New("copy aborted"))
		if err != nil {
			return -1, fmt.Errorf("copy files into restic container: %w", err)
		}
	}
	att, err := e.Client.ContainerAttach(ctx, id, client.ContainerAttachOptions{Stream: true, Stdin: cmd.Stdin != nil, Stdout: true, Stderr: true})
	if err != nil {
		return -1, fmt.Errorf("attach: %w", err)
	}
	defer att.Close()
	wait := e.Client.ContainerWait(bg, id, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := e.Client.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return -1, fmt.Errorf("start restic container: %w", err)
	}
	// Copy errors only mean that the attach stream ended early; the exit
	// code decides.
	copied := make(chan struct{})
	go func() {
		stdout, stderr := cmd.Stdout, cmd.Stderr
		if stdout == nil {
			stdout = io.Discard
		}
		if stderr == nil {
			stderr = io.Discard
		}
		_, _ = docker.StdCopy(stdout, stderr, att.Reader)
		close(copied)
	}()
	if cmd.Stdin != nil {
		go func() {
			// A failed write means that restic ended; its exit code decides.
			if _, err := io.Copy(att.Conn, cmd.Stdin); err == nil {
				_ = att.CloseWrite()
			}
		}()
	}
	// drain waits until all output was passed on, so nothing is written
	// after Execute returns.
	drain := func() {
		select {
		case <-copied:
		case <-time.After(10 * time.Second):
			att.Close()
			<-copied
		}
	}
	select {
	case res := <-wait.Result:
		drain()
		if res.Error != nil && res.Error.Message != "" {
			return -1, fmt.Errorf("wait: %s", res.Error.Message)
		}
		return int(res.StatusCode), nil
	case err := <-wait.Error:
		att.Close()
		<-copied
		return -1, fmt.Errorf("wait: %w", err)
	case <-ctx.Done():
	}
	// Interrupted: SIGINT lets restic remove its lock, then kill.
	grace := e.Grace
	if grace <= 0 {
		grace = restic.CancelGrace
	}
	kctx, cancel := context.WithTimeout(bg, grace+10*time.Second)
	defer cancel()
	_, _ = e.Client.ContainerKill(kctx, id, client.ContainerKillOptions{Signal: "SIGINT"})
	select {
	case <-wait.Result:
	case werr := <-wait.Error:
		// The wait failed: make sure the container is gone.
		if werr != nil {
			_, _ = e.Client.ContainerKill(kctx, id, client.ContainerKillOptions{Signal: "SIGKILL"})
		}
	case <-time.After(grace):
		_, _ = e.Client.ContainerKill(kctx, id, client.ContainerKillOptions{Signal: "SIGKILL"})
	}
	att.Close()
	<-copied
	return -1, ctx.Err()
}
