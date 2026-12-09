package files

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/docker"
)

// session is the container that archive calls go to: the target container
// itself, or a helper with the volume mounted at /v.
type session struct {
	id     string
	root   string // "" for containers, volumeRoot for volume helpers
	volume bool
	close  func()
}

// path maps a cleaned user path to the path inside the session container.
func (s *session) path(p string) string {
	if s.root == "" {
		return p
	}
	if p == "/" {
		return s.root
	}
	return s.root + p
}

// open prepares a session. For volumes it creates (but does not start) a
// helper container; write decides whether the volume is mounted rw.
// The caller must call s.close().
func (b *Browser) open(ctx context.Context, t Target, write bool) (*session, error) {
	switch t.Kind {
	case KindContainer:
		if t.ID == "" {
			return nil, fmt.Errorf("%w: empty container id", ErrInvalidPath)
		}
		return &session{id: t.ID, close: func() {}}, nil
	case KindVolume:
		id, err := b.createHelper(ctx, t.ID, write, nil)
		if err != nil {
			return nil, err
		}
		return &session{id: id, root: volumeRoot, volume: true, close: func() { b.removeHelper(ctx, id) }}, nil
	default:
		return nil, fmt.Errorf("unknown target kind %q", t.Kind)
	}
}

// createHelper creates a helper container for volume with the given
// command (nil: image default, the container is never started then).
func (b *Browser) createHelper(ctx context.Context, volume string, write bool, cmd []string) (string, error) {
	if volume == "" {
		return "", fmt.Errorf("%w: empty volume name", ErrInvalidPath)
	}
	// Mounting a missing volume would silently create it.
	if _, err := b.docker.VolumeInspect(ctx, volume, client.VolumeInspectOptions{}); err != nil {
		if docker.IsNotFound(err) {
			return "", fmt.Errorf("%w: %s", ErrVolumeNotFound, volume)
		}
		return "", fmt.Errorf("inspect volume %s: %w", volume, err)
	}
	caps := []string{}
	if cmd != nil {
		// rm/mv as root on files of arbitrary owners.
		caps = []string{"DAC_OVERRIDE", "FOWNER"}
	}
	res, err := b.docker.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image:           b.helperImage,
			Cmd:             cmd,
			User:            "0:0",
			WorkingDir:      "/",
			NetworkDisabled: true,
			Labels: map[string]string{
				HelperLabel:       "files",
				HelperVolumeLabel: volume,
			},
		},
		HostConfig: &container.HostConfig{
			NetworkMode:    "none",
			ReadonlyRootfs: true,
			CapDrop:        []string{"ALL"},
			CapAdd:         caps,
			SecurityOpt:    []string{"no-new-privileges"},
			Mounts: []mount.Mount{{
				Type:          mount.TypeVolume,
				Source:        volume,
				Target:        volumeRoot,
				ReadOnly:      !write,
				VolumeOptions: &mount.VolumeOptions{NoCopy: true},
			}},
		},
	})
	if err != nil {
		if docker.IsNotFound(err) {
			return "", fmt.Errorf("%w: %s: %w", ErrHelperImage, b.helperImage, err)
		}
		return "", fmt.Errorf("create helper container: %w", err)
	}
	return res.ID, nil
}

// removeHelper force-removes a helper; it ignores cancellation of ctx so
// cleanup also happens when the request was aborted.
func (b *Browser) removeHelper(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, _ = b.docker.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: false})
}

// runHelper creates a rw helper for volume with cmd, calls pre (checks via
// the archive API while the helper is still stopped), then runs the helper
// and checks the exit code.
func (b *Browser) runHelper(ctx context.Context, volume string, cmd []string, pre func(*session) error) error {
	ctx, cancel := context.WithTimeout(ctx, b.commandTimeout)
	defer cancel()
	id, err := b.createHelper(ctx, volume, true, cmd)
	if err != nil {
		return err
	}
	defer b.removeHelper(ctx, id)
	if pre != nil {
		if err := pre(&session{id: id, root: volumeRoot, volume: true, close: func() {}}); err != nil {
			return err
		}
	}
	wait := b.docker.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := b.docker.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start helper: %w", err)
	}
	select {
	case res := <-wait.Result:
		if res.Error != nil && res.Error.Message != "" {
			return fmt.Errorf("%w: %s", ErrCommandFailed, res.Error.Message)
		}
		if res.StatusCode != 0 {
			return fmt.Errorf("%w: %s exited with %d", ErrCommandFailed, cmd[0], res.StatusCode)
		}
		return nil
	case err := <-wait.Error:
		return fmt.Errorf("wait for helper: %w", err)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// CleanupStale removes helper containers (label HelperLabel=files) created
// more than olderThan ago, e.g. leftovers of a crashed server. It returns
// the number of removed containers.
func (b *Browser) CleanupStale(ctx context.Context, olderThan time.Duration) (int, error) {
	res, err := b.docker.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: make(client.Filters).Add("label", HelperLabel+"=files"),
	})
	if err != nil {
		return 0, fmt.Errorf("list helper containers: %w", err)
	}
	cutoff := b.now().Add(-olderThan).Unix()
	n := 0
	var errs []error
	for _, c := range res.Items {
		if c.Labels[HelperLabel] != "files" || c.Created > cutoff {
			continue
		}
		if _, err := b.docker.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true}); err != nil && !docker.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("remove helper %s: %w", c.ID, err))
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}
