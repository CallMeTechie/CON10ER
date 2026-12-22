package scan

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/docker"
)

// Output limits of a scanner container.
const (
	maxStdout = 256 << 20 // JSON reports of large images reach tens of MB
	maxStderr = 64 << 10
)

// DockerEngine implements Engine with the official Docker client.
type DockerEngine struct {
	c *client.Client
}

// NewDockerEngine wraps a Docker client (e.g. from docker.Registry).
func NewDockerEngine(c *client.Client) *DockerEngine { return &DockerEngine{c: c} }

// EnsureImage pulls ref if it is missing.
func (e *DockerEngine) EnsureImage(ctx context.Context, ref string) error {
	if _, err := e.c.ImageInspect(ctx, ref); err == nil {
		return nil
	} else if !cerrdefs.IsNotFound(err) {
		return err
	}
	resp, err := e.c.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = resp.Close() }()
	return docker.WaitPull(ctx, resp)
}

// EnsureVolume creates the volume; creating an existing volume is a no-op
// in the Docker API.
func (e *DockerEngine) EnsureVolume(ctx context.Context, name string, labels map[string]string) error {
	_, err := e.c.VolumeCreate(ctx, client.VolumeCreateOptions{Name: name, Labels: labels})
	return err
}

// ImageDigest returns the first repo digest of an image, or its ID.
func (e *DockerEngine) ImageDigest(ctx context.Context, ref string) (string, error) {
	res, err := e.c.ImageInspect(ctx, ref)
	if err != nil {
		return "", err
	}
	if len(res.RepoDigests) > 0 {
		return res.RepoDigests[0], nil
	}
	return res.ID, nil
}

// cappedBuffer fails writes beyond its limit.
type cappedBuffer struct {
	bytes.Buffer
	limit int
	tail  bool // keep the last bytes instead of failing
}

var errOutputTooLarge = errors.New("scanner output too large")

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) <= b.limit {
		return b.Buffer.Write(p)
	}
	if !b.tail {
		return 0, errOutputTooLarge
	}
	_, _ = b.Buffer.Write(p)
	keep := b.Bytes()[b.Len()-b.limit:]
	cp := append([]byte(nil), keep...)
	b.Reset()
	_, _ = b.Buffer.Write(cp)
	return len(p), nil
}

// Run creates the container, attaches to its output, starts it, waits for
// it and removes it. Output is read through attach rather than the log
// endpoint, so it works with every log driver and is not cut by log
// rotation; logging is disabled for the container.
func (e *DockerEngine) Run(ctx context.Context, spec ContainerSpec) (RunResult, error) {
	var mounts []mount.Mount
	for _, m := range spec.Mounts {
		t := mount.TypeBind
		if m.Volume {
			t = mount.TypeVolume
		}
		mounts = append(mounts, mount.Mount{Type: t, Source: m.Source, Target: m.Target, ReadOnly: m.ReadOnly})
	}
	created, err := e.c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image:        spec.Image,
			Cmd:          spec.Cmd,
			Env:          spec.Env,
			Labels:       spec.Labels,
			AttachStdout: true,
			AttachStderr: true,
		},
		HostConfig: &container.HostConfig{
			PidMode:     pidMode(spec.HostPID),
			Mounts:      mounts,
			LogConfig:   container.LogConfig{Type: "none"},
			CapDrop:     []string{"ALL"},
			SecurityOpt: []string{"no-new-privileges"},
		},
	})
	if err != nil {
		return RunResult{}, fmt.Errorf("create container: %w", err)
	}
	id := created.ID
	defer func() {
		// Remove even if ctx was cancelled.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = e.c.ContainerRemove(rctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	}()

	att, err := e.c.ContainerAttach(ctx, id, client.ContainerAttachOptions{Stream: true, Stdout: true, Stderr: true})
	if err != nil {
		return RunResult{}, fmt.Errorf("attach: %w", err)
	}
	defer att.Close()
	stop := context.AfterFunc(ctx, func() { att.Close() })
	defer stop()

	wait := e.c.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := e.c.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return RunResult{}, fmt.Errorf("start container: %w", err)
	}

	stdout := &cappedBuffer{limit: maxStdout}
	stderr := &cappedBuffer{limit: maxStderr, tail: true}
	if _, err := docker.StdCopy(stdout, stderr, att.Reader); err != nil && ctx.Err() == nil {
		return RunResult{}, fmt.Errorf("read output: %w", err)
	}

	select {
	case res := <-wait.Result:
		if res.Error != nil && res.Error.Message != "" {
			return RunResult{}, fmt.Errorf("wait: %s", res.Error.Message)
		}
		return RunResult{ExitCode: int(res.StatusCode), Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}, nil
	case err := <-wait.Error:
		if ctx.Err() != nil {
			return RunResult{}, ctx.Err()
		}
		return RunResult{}, fmt.Errorf("wait: %w", err)
	case <-ctx.Done():
		return RunResult{}, ctx.Err()
	}
}

func pidMode(host bool) container.PidMode {
	if host {
		return "host"
	}
	return ""
}

// ensure the interface is satisfied.
var _ Engine = (*DockerEngine)(nil)
