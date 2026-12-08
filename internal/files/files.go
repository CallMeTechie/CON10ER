// Package files browses, reads and writes files inside containers and
// Docker volumes using nothing but the Docker Engine archive API.
//
// # Transport
//
// All operations go through the Engine API endpoints
//
//	HEAD /containers/{id}/archive   stat a path (X-Docker-Container-Path-Stat)
//	GET  /containers/{id}/archive   tar stream of a file or directory subtree
//	PUT  /containers/{id}/archive   extract a tar into a directory
//
// plus container create/start/wait/delete/list and volume inspect for the
// volume helper. These are exactly the calls the con10er-agent allowlist
// forwards, so a [Browser] works unchanged for the local socket and for
// remote hosts behind an agent. Nothing is executed inside user containers:
// there is no exec-based listing, because parsing the output of tools in an
// untrusted container is fragile and running processes there has side
// effects.
//
// # Containers and volumes
//
// A [Target] is either a container (by ID or name) or a volume. Volumes are
// not addressable by the archive API, so the browser creates a short-lived
// helper container from [Options.HelperImage] with the volume mounted at
// /v. For stat, list, read, download, write, mkdir and upload the helper
// is only created, never started: the daemon mounts the volume for archive
// operations on a stopped container. Read operations mount the volume
// read-only. The helper has no network, a read-only root filesystem and the
// label [HelperLabel]=files; it is removed when the operation ends and
// [Browser.CleanupStale] removes leftovers (e.g. after a crash).
//
// Delete and rename cannot be expressed with the archive API. For volume
// targets they run the helper once with "rm -rf -- PATH" or
// "mv -- FROM TO" (plain argv, no shell); for container targets they return
// [ErrUnsupported].
//
// # Cost of listing
//
// The archive API has no "list directory" call. GET archive of a directory
// streams a tar of the WHOLE subtree including file contents. [Browser.List]
// only parses tar headers and keeps the depth-1 entries, but the daemon
// still reads and sends every byte below the directory. The listing stops
// after [Options.ListByteBudget] bytes of stream or after the requested
// entry limit and then reports Truncated. Listing "/" of a large container
// or a big data directory is therefore expensive and often truncated.
//
// # Path safety
//
// Paths are cleaned by [CleanPath]: absolute, no NUL, no ".." that would
// climb above the root. For volume targets every path is confined below the
// /v mount of the helper. Symlinks are listed but never followed for
// writes: a write whose target is a symlink is refused, and for volumes
// every ancestor directory is checked (one stat per component) and a
// symlinked ancestor is refused as well. Docker itself resolves symlinks in
// archive paths scoped to the container's root filesystem, so a container
// target can never reach the host; in a volume helper a symlink could only
// point into the helper's read-only busybox root.
package files

import (
	"context"
	"errors"
	"time"

	"github.com/moby/moby/client"
)

// Errors returned by the browser. Docker errors are wrapped, so callers can
// still inspect them with errors.As.
var (
	ErrInvalidPath    = errors.New("invalid path")
	ErrNotFound       = errors.New("no such file or directory")
	ErrExists         = errors.New("file exists")
	ErrIsDir          = errors.New("is a directory")
	ErrNotDir         = errors.New("not a directory")
	ErrNotRegular     = errors.New("not a regular file")
	ErrSymlink        = errors.New("refusing to write through a symlink")
	ErrTooLarge       = errors.New("file too large")
	ErrReadOnly       = errors.New("file browser is read-only")
	ErrUnsupported    = errors.New("operation not supported for this target")
	ErrHelperImage    = errors.New("helper image not available on host")
	ErrCommandFailed  = errors.New("helper command failed")
	ErrVolumeNotFound = errors.New("no such volume")
	ErrSizeMismatch   = errors.New("upload size mismatch")
)

// HelperLabel marks helper containers created by this package. Its value
// is "files".
const HelperLabel = "io.con10er.helper"

// HelperVolumeLabel carries the volume name a helper container mounts.
const HelperVolumeLabel = "io.con10er.helper.volume"

// DefaultHelperImage is used when Options.HelperImage is empty. The image
// must be present on the host; the browser never pulls.
const DefaultHelperImage = "busybox:1.37"

// DefaultListByteBudget limits how many bytes of archive stream one List
// call reads.
const DefaultListByteBudget = 64 << 20

// DefaultListLimit is used when List is called with limit <= 0.
const DefaultListLimit = 1000

const volumeRoot = "/v"

// Docker is the subset of the Docker client the browser uses.
// *client.Client implements it.
type Docker interface {
	ContainerStatPath(ctx context.Context, containerID string, options client.ContainerStatPathOptions) (client.ContainerStatPathResult, error)
	CopyFromContainer(ctx context.Context, containerID string, options client.CopyFromContainerOptions) (client.CopyFromContainerResult, error)
	CopyToContainer(ctx context.Context, containerID string, options client.CopyToContainerOptions) (client.CopyToContainerResult, error)
	ContainerCreate(ctx context.Context, options client.ContainerCreateOptions) (client.ContainerCreateResult, error)
	ContainerStart(ctx context.Context, containerID string, options client.ContainerStartOptions) (client.ContainerStartResult, error)
	ContainerWait(ctx context.Context, containerID string, options client.ContainerWaitOptions) client.ContainerWaitResult
	ContainerRemove(ctx context.Context, containerID string, options client.ContainerRemoveOptions) (client.ContainerRemoveResult, error)
	ContainerList(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error)
	VolumeInspect(ctx context.Context, volumeID string, options client.VolumeInspectOptions) (client.VolumeInspectResult, error)
}

var _ Docker = (*client.Client)(nil)

// TargetKind says what a Target addresses.
type TargetKind string

// Target kinds.
const (
	KindContainer TargetKind = "container"
	KindVolume    TargetKind = "volume"
)

// Target is a container or a volume.
type Target struct {
	Kind TargetKind
	// ID is the container ID or name, or the volume name.
	ID string
}

// Container returns a container target.
func Container(id string) Target { return Target{Kind: KindContainer, ID: id} }

// Volume returns a volume target.
func Volume(name string) Target { return Target{Kind: KindVolume, ID: name} }

// Options configure a Browser.
type Options struct {
	// HelperImage is the image of volume helper containers
	// (default DefaultHelperImage). It must exist on the host and provide
	// rm and mv for Delete and Rename.
	HelperImage string
	// ReadOnly forbids every modifying operation with ErrReadOnly.
	ReadOnly bool
	// ListByteBudget caps the archive bytes one List reads
	// (default DefaultListByteBudget).
	ListByteBudget int64
	// SpoolDir holds temporary upload files (default os.TempDir()).
	SpoolDir string
	// CommandTimeout caps how long a running helper (Delete, Rename) may
	// take (default 5 minutes).
	CommandTimeout time.Duration
}

// Browser performs file operations on containers and volumes of one Docker
// host. It is safe for concurrent use.
type Browser struct {
	docker         Docker
	helperImage    string
	readOnly       bool
	listByteBudget int64
	commandTimeout time.Duration
	spoolDir       string
	now            func() time.Time
}

// New returns a browser for the Docker host reached by d.
func New(d Docker, opts Options) *Browser {
	b := &Browser{
		docker:         d,
		helperImage:    opts.HelperImage,
		readOnly:       opts.ReadOnly,
		listByteBudget: opts.ListByteBudget,
		commandTimeout: opts.CommandTimeout,
		spoolDir:       opts.SpoolDir,
		now:            time.Now,
	}
	if b.helperImage == "" {
		b.helperImage = DefaultHelperImage
	}
	if b.listByteBudget <= 0 {
		b.listByteBudget = DefaultListByteBudget
	}
	if b.commandTimeout <= 0 {
		b.commandTimeout = 5 * time.Minute
	}
	return b
}

// ReadOnly reports whether the browser refuses modifications.
func (b *Browser) ReadOnly() bool { return b.readOnly }
