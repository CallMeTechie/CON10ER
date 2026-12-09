package backup

import (
	"context"
	"sort"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// Host is what backup jobs need from a Docker host besides running restic:
// container operations for hooks and volume handling. DockerHost
// implements it; tests use fakes.
type Host interface {
	ContainerOps
	// VolumeExists reports whether a named volume exists.
	VolumeExists(ctx context.Context, name string) (bool, error)
	// CreateVolume creates a named volume.
	CreateVolume(ctx context.Context, name string, labels map[string]string) error
	// RemoveVolume removes a named volume.
	RemoveVolume(ctx context.Context, name string) error
	// ProjectVolumes returns the named volumes of a compose project.
	ProjectVolumes(ctx context.Context, project string) ([]string, error)
	// ContainersUsing returns the names of the running containers that
	// mount a volume (CON10ER's helper containers left out).
	ContainersUsing(ctx context.Context, volume string) ([]string, error)
}

// ComposeProjectLabel is the label Docker Compose puts on project objects.
const ComposeProjectLabel = "com.docker.compose.project"

// DockerHost implements Host with the Docker client.
type DockerHost struct {
	DockerOps
}

// NewDockerHost wraps a Docker client.
func NewDockerHost(c *client.Client) DockerHost { return DockerHost{DockerOps{Client: c}} }

var _ Host = DockerHost{}

// VolumeExists implements Host.
func (d DockerHost) VolumeExists(ctx context.Context, name string) (bool, error) {
	_, err := d.Client.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// CreateVolume implements Host.
func (d DockerHost) CreateVolume(ctx context.Context, name string, labels map[string]string) error {
	_, err := d.Client.VolumeCreate(ctx, client.VolumeCreateOptions{Name: name, Labels: labels})
	return err
}

// RemoveVolume implements Host.
func (d DockerHost) RemoveVolume(ctx context.Context, name string) error {
	_, err := d.Client.VolumeRemove(ctx, name, client.VolumeRemoveOptions{})
	return err
}

// ProjectVolumes implements Host.
func (d DockerHost) ProjectVolumes(ctx context.Context, project string) ([]string, error) {
	res, err := d.Client.VolumeList(ctx, client.VolumeListOptions{Filters: client.Filters{}.Add("label", ComposeProjectLabel+"="+project)})
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, v := range res.Items {
		out = append(out, v.Name)
	}
	sort.Strings(out)
	return out, nil
}

// ContainersUsing implements Host.
func (d DockerHost) ContainersUsing(ctx context.Context, volume string) ([]string, error) {
	res, err := d.Client.ContainerList(ctx, client.ContainerListOptions{Filters: client.Filters{}.Add("volume", volume)})
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, c := range res.Items {
		if c.Labels[HelperLabel] != "" {
			continue
		}
		name := c.ID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}
