package server

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/docker"
	"github.com/callmetechie/con10er/internal/files"
	"github.com/callmetechie/con10er/internal/store"
)

// File browser limits.
const (
	// maxEditBytes is the largest file the content endpoint returns.
	maxEditBytes = 1 << 20
	// maxWriteBytes is the largest content PUT …/files/content accepts.
	maxWriteBytes = 5 << 20
	// maxWriteBody bounds the JSON body of PUT …/files/content (base64 grows by 4/3).
	maxWriteBody = maxWriteBytes*4/3 + 64<<10
	// maxListLimit caps the limit parameter of a listing.
	maxListLimit = 5000
	// defaultMaxUpload applies when FilesOptions.MaxUpload is not set.
	defaultMaxUpload = 512 << 20
	// helperStaleAfter is how old a helper container must be before the
	// periodic cleanup removes it. Helpers normally live for one request;
	// the margin keeps long downloads alive.
	helperStaleAfter = 30 * time.Minute
)

// FilesOptions configure the file browser.
type FilesOptions struct {
	// ReadOnly forbids every change (CON10ER_FILES_READ_ONLY).
	ReadOnly bool
	// MaxUpload caps one upload request in bytes (default 512 MiB).
	MaxUpload int64
	// HelperImage opens volumes (default busybox:1.37). It is pulled on
	// first use when missing.
	HelperImage string
	// SpoolDir holds uploads while they arrive (default os.TempDir()).
	SpoolDir string
	// CleanupInterval removes stale helper containers of all online
	// environments at start and then periodically; 0 disables it.
	CleanupInterval time.Duration
}

func (o FilesOptions) withDefaults() FilesOptions {
	if o.MaxUpload <= 0 {
		o.MaxUpload = defaultMaxUpload
	}
	if o.HelperImage == "" {
		o.HelperImage = files.DefaultHelperImage
	}
	return o
}

// fileState remembers per environment that the helper image is present, so
// it is only inspected (and pulled) once.
type fileState struct {
	mu     sync.Mutex
	helper map[string]bool
	pulls  map[string]*sync.Mutex
}

func newFileState() *fileState {
	return &fileState{helper: map[string]bool{}, pulls: map[string]*sync.Mutex{}}
}

// fileTarget is a resolved container or volume of a file request.
type fileTarget struct {
	browser *files.Browser
	target  files.Target
	env     store.Environment
	docker  *client.Client
	// id and name identify the resource in audit events.
	id, name string
}

func (t *fileTarget) resourceType() string { return string(t.target.Kind) }

// fileTargetFor checks perm and resolves the target. Container targets are
// inspected first, because the archive API answers 404 for a missing
// container and a missing path alike. Volume targets make sure the helper
// image exists.
func (h *handlers) fileTargetFor(ctx context.Context, perm, envID string, kind files.TargetKind, id string) (*fileTarget, error) {
	if _, err := requireEnv(ctx, perm, envID); err != nil {
		return nil, err
	}
	if perm == auth.PermFileWrite && h.opts.Files.ReadOnly {
		return nil, fileError(files.ErrReadOnly)
	}
	c, env, err := h.engine(ctx, envID)
	if err != nil {
		return nil, err
	}
	o := h.opts.Files
	ft := &fileTarget{env: env, docker: c, browser: files.New(c, files.Options{
		HelperImage: o.HelperImage, ReadOnly: o.ReadOnly, SpoolDir: o.SpoolDir,
	})}
	switch kind {
	case files.KindContainer:
		insp, err := c.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		if err != nil {
			return nil, dockerError(err)
		}
		ft.target, ft.id, ft.name = files.Container(insp.Container.ID), insp.Container.ID, strings.TrimPrefix(insp.Container.Name, "/")
	case files.KindVolume:
		if strings.TrimSpace(id) == "" {
			return nil, errStatus(http.StatusBadRequest, "invalid_path", "Volume-Name fehlt")
		}
		ft.target, ft.id, ft.name = files.Volume(id), id, id
		if isSlot(env) {
			// Its helper containers belong to CON10ER, not to a stack.
			if c, err = h.helperEngine(env.ID); err != nil {
				return nil, errCloudOffline
			}
			ft.docker, ft.browser = c, files.New(c, files.Options{HelperImage: o.HelperImage, ReadOnly: o.ReadOnly, SpoolDir: o.SpoolDir})
		}
		if err := h.ensureHelperImage(ctx, env.ID, c); err != nil {
			return nil, err
		}
	}
	return ft, nil
}

// ensureHelperImage pulls the helper image on the first volume operation
// of an environment if it is missing. The pull is audited.
func (h *handlers) ensureHelperImage(ctx context.Context, envID string, c *client.Client) error {
	st := h.files
	st.mu.Lock()
	if st.helper[envID] {
		st.mu.Unlock()
		return nil
	}
	pull := st.pulls[envID]
	if pull == nil {
		pull = &sync.Mutex{}
		st.pulls[envID] = pull
	}
	st.mu.Unlock()

	// One check or pull per environment at a time.
	pull.Lock()
	defer pull.Unlock()
	st.mu.Lock()
	done := st.helper[envID]
	st.mu.Unlock()
	if done {
		return nil
	}
	img := h.opts.Files.HelperImage
	_, err := c.ImageInspect(ctx, img)
	if err != nil && !docker.IsNotFound(err) {
		return dockerError(err)
	}
	if err != nil {
		if perr := h.pullHelperImage(ctx, envID, c, img); perr != nil {
			return perr
		}
	}
	st.mu.Lock()
	st.helper[envID] = true
	st.mu.Unlock()
	return nil
}

func (h *handlers) pullHelperImage(ctx context.Context, envID string, c *client.Client, img string) error {
	h.log.InfoContext(ctx, "pulling file browser helper image", "image", img, "env", envID)
	entry := auditEntry{Action: "file.helper.pull", ResourceType: "image", ResourceName: img, EnvironmentID: envID}
	fail := func(msg string) error {
		entry.Outcome, entry.Details = outcomeFailure, map[string]any{"error": msg}
		if h.slotOf(envID) != nil {
			// The host is ours: the operator reads it in the log.
			h.log.ErrorContext(ctx, "pulling the helper image", "env", envID, "error", msg)
			return errCloudOffline
		}
		h.audit(ctx, entry)
		return errStatus(http.StatusServiceUnavailable, "helper_image_missing",
			fmt.Sprintf("Das Hilfs-Image %s für Volumes fehlt auf dem Host und konnte nicht geladen werden: %s", img, msg))
	}
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	rc, err := c.ImagePull(pctx, img, client.ImagePullOptions{})
	if err != nil {
		return fail(cleanDockerMessage(err))
	}
	defer func() { _ = rc.Close() }()
	for msg, err := range docker.Progress(pctx, rc) {
		if err != nil {
			return fail(err.Error())
		}
		if msg.Error != nil {
			return fail(msg.Error.Message)
		}
	}
	entry.Outcome = outcomeSuccess
	if h.slotOf(envID) == nil {
		h.audit(ctx, entry)
	}
	return nil
}

// forgetHelper makes the next volume operation check the helper image again.
func (h *handlers) forgetHelper(envID string) {
	h.files.mu.Lock()
	delete(h.files.helper, envID)
	h.files.mu.Unlock()
}

// fileError maps errors of the files package to API errors.
func fileError(err error) error {
	var he *httpError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &he):
		return err
	case errors.Is(err, files.ErrInvalidPath):
		return errStatus(http.StatusBadRequest, "invalid_path", "Ungültiger Pfad: "+detail(err))
	case errors.Is(err, files.ErrVolumeNotFound):
		return errStatus(http.StatusNotFound, "volume_not_found", "Volume nicht gefunden")
	case errors.Is(err, files.ErrNotFound):
		return errStatus(http.StatusNotFound, "not_found", "Datei oder Verzeichnis nicht gefunden: "+detail(err))
	case errors.Is(err, files.ErrExists):
		return errStatus(http.StatusConflict, "exists", "Existiert bereits: "+detail(err))
	case errors.Is(err, files.ErrIsDir):
		return errStatus(http.StatusConflict, "is_dir", "Ist ein Verzeichnis: "+detail(err))
	case errors.Is(err, files.ErrNotDir):
		return errStatus(http.StatusConflict, "not_dir", "Ist kein Verzeichnis: "+detail(err))
	case errors.Is(err, files.ErrNotRegular):
		return errStatus(http.StatusConflict, "not_regular", "Keine normale Datei: "+detail(err))
	case errors.Is(err, files.ErrSymlink):
		return errStatus(http.StatusConflict, "symlink", "Schreiben über symbolische Links ist nicht erlaubt: "+detail(err))
	case errors.Is(err, files.ErrTooLarge):
		return errStatus(http.StatusRequestEntityTooLarge, "too_large", "Datei ist zu groß")
	case errors.Is(err, files.ErrReadOnly):
		return errStatus(http.StatusForbidden, "read_only", "Der Datei-Browser ist schreibgeschützt (CON10ER_FILES_READ_ONLY)")
	case errors.Is(err, files.ErrUnsupported):
		return errStatus(http.StatusConflict, "unsupported",
			"In Containern können Dateien nur gelesen, geschrieben und angelegt werden. Löschen und Umbenennen gehen nur in Volumes, "+
				"weil die Docker-Archiv-API dafür keine Operation hat und nichts im Container ausgeführt wird.")
	case errors.Is(err, files.ErrHelperImage):
		return errStatus(http.StatusServiceUnavailable, "helper_image_missing",
			"Das Hilfs-Image für Volumes fehlt auf dem Host (Standard busybox:1.37, CON10ER_FILES_HELPER_IMAGE). Bitte erneut versuchen oder das Image laden.")
	case errors.Is(err, files.ErrSizeMismatch):
		return errStatus(http.StatusBadRequest, "bad_request", "Die Upload-Größe stimmt nicht: "+detail(err))
	case errors.Is(err, files.ErrCommandFailed):
		return errStatus(http.StatusBadGateway, "command_failed", "Der Hilfscontainer ist fehlgeschlagen: "+detail(err))
	case docker.IsNotFound(err):
		return errStatus(http.StatusNotFound, "not_found", "Nicht gefunden: "+cleanDockerMessage(err))
	case cerrdefs.IsInvalidArgument(err), cerrdefs.IsPermissionDenied(err), cerrdefs.IsConflict(err):
		// e.g. a read-only root file system or mount of the container.
		return errStatus(http.StatusConflict, "rejected", "Docker hat die Operation abgelehnt: "+cleanDockerMessage(err))
	}
	return dockerError(err)
}

// detail is the error text without the sentinel prefix, for messages.
func detail(err error) string {
	msg := err.Error()
	for _, s := range []error{files.ErrInvalidPath, files.ErrNotFound, files.ErrExists, files.ErrIsDir, files.ErrNotDir,
		files.ErrNotRegular, files.ErrSymlink, files.ErrSizeMismatch, files.ErrCommandFailed} {
		if rest, ok := strings.CutPrefix(msg, s.Error()+": "); ok {
			return rest
		}
	}
	return msg
}

// fileOpError maps an operation error and forgets a vanished helper image.
func (h *handlers) fileOpError(ft *fileTarget, err error) error {
	if errors.Is(err, files.ErrHelperImage) {
		h.forgetHelper(ft.env.ID)
	}
	return fileError(err)
}

func (h *handlers) auditFile(ctx context.Context, ft *fileTarget, action string, err error, details map[string]any) {
	e := auditEntry{Action: action, ResourceType: ft.resourceType(), ResourceID: ft.id, ResourceName: ft.name,
		EnvironmentID: ft.env.ID, Outcome: outcomeSuccess, Details: details}
	if err != nil {
		e.Outcome = outcomeFailure
		e.Details["error"] = truncate(detail(err), 300)
	}
	h.audit(ctx, e)
}

func toAPIEntry(e files.Entry) api.FileEntry {
	out := api.FileEntry{Name: e.Name, Path: e.Path, Type: api.FileEntryType(e.Type), Size: e.Size, Mode: e.Mode, ModTime: e.ModTime.UTC()}
	if e.LinkTarget != "" {
		out.LinkTarget = ptr(e.LinkTarget)
	}
	return out
}

// parseMode reads optional octal permissions such as "0644".
func parseMode(s *string) (fs.FileMode, error) {
	if s == nil || *s == "" {
		return 0, nil
	}
	v, err := strconv.ParseUint(*s, 8, 32)
	if err != nil || v > 0o7777 {
		return 0, errStatus(http.StatusBadRequest, "bad_request", "Ungültige Rechte, erwartet z. B. 0644")
	}
	m := fs.FileMode(v & 0o777)
	if v&0o4000 != 0 {
		m |= fs.ModeSetuid
	}
	if v&0o2000 != 0 {
		m |= fs.ModeSetgid
	}
	if v&0o1000 != 0 {
		m |= fs.ModeSticky
	}
	return m, nil
}

// --- operations shared by containers and volumes ---

func (h *handlers) listFiles(ctx context.Context, envID string, kind files.TargetKind, id string, p *string, limit *int) (api.FileListing, error) {
	ft, err := h.fileTargetFor(ctx, auth.PermFileRead, envID, kind, id)
	if err != nil {
		return api.FileListing{}, err
	}
	dir := "/"
	if p != nil && *p != "" {
		dir = *p
	}
	n := deref(limit)
	if n <= 0 {
		n = files.DefaultListLimit
	}
	if n > maxListLimit {
		n = maxListLimit
	}
	l, err := ft.browser.List(ctx, ft.target, dir, n)
	if err != nil {
		return api.FileListing{}, h.fileOpError(ft, err)
	}
	out := api.FileListing{Path: l.Path, Entries: make([]api.FileEntry, 0, len(l.Entries)), Truncated: l.Truncated,
		ReadOnly: h.opts.Files.ReadOnly, DeleteRenameSupported: kind == files.KindVolume,
		Limits: api.FileLimits{MaxEditBytes: maxEditBytes, MaxWriteBytes: maxWriteBytes, MaxUploadBytes: h.opts.Files.MaxUpload}}
	for _, e := range l.Entries {
		out.Entries = append(out.Entries, toAPIEntry(e))
	}
	return out, nil
}

func (h *handlers) statFile(ctx context.Context, envID string, kind files.TargetKind, id, p string) (api.FileEntry, error) {
	ft, err := h.fileTargetFor(ctx, auth.PermFileRead, envID, kind, id)
	if err != nil {
		return api.FileEntry{}, err
	}
	e, err := ft.browser.Stat(ctx, ft.target, p)
	if err != nil {
		return api.FileEntry{}, h.fileOpError(ft, err)
	}
	return toAPIEntry(e), nil
}

// readFile returns a file for the editor. Reading content is a security
// relevant read like a download and is audited (file.read).
func (h *handlers) readFile(ctx context.Context, envID string, kind files.TargetKind, id, p string) (api.FileContent, error) {
	ft, err := h.fileTargetFor(ctx, auth.PermFileRead, envID, kind, id)
	if err != nil {
		return api.FileContent{}, err
	}
	e, err := ft.browser.Stat(ctx, ft.target, p)
	if err != nil {
		return api.FileContent{}, h.fileOpError(ft, err)
	}
	data, err := ft.browser.Read(ctx, ft.target, e.Path, maxEditBytes)
	if errors.Is(err, files.ErrTooLarge) {
		return api.FileContent{}, errStatus(http.StatusUnprocessableEntity, "too_large",
			fmt.Sprintf("Die Datei ist größer als %d KiB und kann nur heruntergeladen werden", maxEditBytes>>10))
	}
	if err != nil {
		return api.FileContent{}, h.fileOpError(ft, err)
	}
	h.auditFile(ctx, ft, "file.read", nil, map[string]any{"path": e.Path, "size": len(data)})
	out := api.FileContent{Path: e.Path, Size: int64(len(data)), Mode: e.Mode, ModTime: e.ModTime.UTC()}
	if utf8.Valid(data) && !strings.ContainsRune(string(data), 0) {
		out.Encoding, out.Content = api.FileEncodingUtf8, string(data)
	} else {
		out.Binary, out.Encoding, out.Content = true, api.FileEncodingBase64, base64.StdEncoding.EncodeToString(data)
	}
	return out, nil
}

func (h *handlers) writeFile(ctx context.Context, envID string, kind files.TargetKind, id string, b *api.FileWriteRequest) (api.FileEntry, error) {
	if b == nil {
		return api.FileEntry{}, badRequest("Inhalt fehlt")
	}
	ft, err := h.fileTargetFor(ctx, auth.PermFileWrite, envID, kind, id)
	if err != nil {
		return api.FileEntry{}, err
	}
	mode, err := parseMode(b.Mode)
	if err != nil {
		return api.FileEntry{}, err
	}
	var data []byte
	switch deref(b.Encoding) {
	case "", api.FileEncodingUtf8:
		data = []byte(b.Content)
	case api.FileEncodingBase64:
		if data, err = base64.StdEncoding.DecodeString(b.Content); err != nil {
			return api.FileEntry{}, badRequest("Inhalt ist kein gültiges Base64")
		}
	default:
		return api.FileEntry{}, badRequest("Unbekannte Kodierung")
	}
	if len(data) > maxWriteBytes {
		return api.FileEntry{}, errStatus(http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("Höchstens %d MiB pro Datei; größere Dateien bitte hochladen", maxWriteBytes>>20))
	}
	p, err := files.CleanPath(b.Path)
	if err != nil {
		return api.FileEntry{}, fileError(err)
	}
	details := map[string]any{"path": p, "size": len(data)}
	if b.Mode != nil && *b.Mode != "" {
		details["mode"] = *b.Mode
	}
	err = ft.browser.Write(ctx, ft.target, p, data, mode)
	h.auditFile(ctx, ft, "file.write", err, details)
	if err != nil {
		return api.FileEntry{}, h.fileOpError(ft, err)
	}
	return h.statAfter(ctx, ft, p)
}

// statAfter describes p after a change; a failing stat is not an error of
// the change itself.
func (h *handlers) statAfter(ctx context.Context, ft *fileTarget, p string) (api.FileEntry, error) {
	e, err := ft.browser.Stat(ctx, ft.target, p)
	if err != nil {
		h.log.WarnContext(ctx, "stat after file change failed", "path", p, "error", err)
		return api.FileEntry{Name: p[strings.LastIndex(p, "/")+1:], Path: p, Type: api.FileEntryTypeOther, ModTime: time.Now().UTC()}, nil
	}
	return toAPIEntry(e), nil
}

func (h *handlers) mkdirFile(ctx context.Context, envID string, kind files.TargetKind, id string, b *api.FileMkdirRequest) (api.FileEntry, error) {
	if b == nil {
		return api.FileEntry{}, badRequest("Pfad fehlt")
	}
	ft, err := h.fileTargetFor(ctx, auth.PermFileWrite, envID, kind, id)
	if err != nil {
		return api.FileEntry{}, err
	}
	mode, err := parseMode(b.Mode)
	if err != nil {
		return api.FileEntry{}, err
	}
	p, err := files.CleanPath(b.Path)
	if err != nil {
		return api.FileEntry{}, fileError(err)
	}
	err = ft.browser.Mkdir(ctx, ft.target, p, mode)
	h.auditFile(ctx, ft, "file.mkdir", err, map[string]any{"path": p})
	if err != nil {
		return api.FileEntry{}, h.fileOpError(ft, err)
	}
	return h.statAfter(ctx, ft, p)
}

func (h *handlers) deleteFile(ctx context.Context, envID string, kind files.TargetKind, id, path string) error {
	ft, err := h.fileTargetFor(ctx, auth.PermFileWrite, envID, kind, id)
	if err != nil {
		return err
	}
	if kind != files.KindVolume {
		return fileError(files.ErrUnsupported)
	}
	p, err := files.CleanPath(path)
	if err != nil {
		return fileError(err)
	}
	err = ft.browser.Delete(ctx, ft.target, p)
	h.auditFile(ctx, ft, "file.delete", err, map[string]any{"path": p})
	if err != nil {
		return h.fileOpError(ft, err)
	}
	return nil
}

func (h *handlers) renameFile(ctx context.Context, envID string, kind files.TargetKind, id string, b *api.FileRenameRequest) (api.FileEntry, error) {
	if b == nil {
		return api.FileEntry{}, badRequest("Pfade fehlen")
	}
	ft, err := h.fileTargetFor(ctx, auth.PermFileWrite, envID, kind, id)
	if err != nil {
		return api.FileEntry{}, err
	}
	if kind != files.KindVolume {
		return api.FileEntry{}, fileError(files.ErrUnsupported)
	}
	from, err := files.CleanPath(b.From)
	if err != nil {
		return api.FileEntry{}, fileError(err)
	}
	to, err := files.CleanPath(b.To)
	if err != nil {
		return api.FileEntry{}, fileError(err)
	}
	err = ft.browser.Rename(ctx, ft.target, from, to)
	h.auditFile(ctx, ft, "file.rename", err, map[string]any{"from": from, "to": to})
	if err != nil {
		return api.FileEntry{}, h.fileOpError(ft, err)
	}
	return h.statAfter(ctx, ft, to)
}

// --- strict handlers ---

func (h *handlers) ListContainerFiles(ctx context.Context, req api.ListContainerFilesRequestObject) (api.ListContainerFilesResponseObject, error) {
	l, err := h.listFiles(ctx, req.EnvId, files.KindContainer, req.ContainerId, req.Params.Path, req.Params.Limit)
	if err != nil {
		return nil, err
	}
	return api.ListContainerFiles200JSONResponse(l), nil
}

func (h *handlers) ListVolumeFiles(ctx context.Context, req api.ListVolumeFilesRequestObject) (api.ListVolumeFilesResponseObject, error) {
	l, err := h.listFiles(ctx, req.EnvId, files.KindVolume, req.VolumeName, req.Params.Path, req.Params.Limit)
	if err != nil {
		return nil, err
	}
	return api.ListVolumeFiles200JSONResponse(l), nil
}

func (h *handlers) StatContainerFile(ctx context.Context, req api.StatContainerFileRequestObject) (api.StatContainerFileResponseObject, error) {
	e, err := h.statFile(ctx, req.EnvId, files.KindContainer, req.ContainerId, req.Params.Path)
	if err != nil {
		return nil, err
	}
	return api.StatContainerFile200JSONResponse(e), nil
}

func (h *handlers) StatVolumeFile(ctx context.Context, req api.StatVolumeFileRequestObject) (api.StatVolumeFileResponseObject, error) {
	e, err := h.statFile(ctx, req.EnvId, files.KindVolume, req.VolumeName, req.Params.Path)
	if err != nil {
		return nil, err
	}
	return api.StatVolumeFile200JSONResponse(e), nil
}

func (h *handlers) ReadContainerFile(ctx context.Context, req api.ReadContainerFileRequestObject) (api.ReadContainerFileResponseObject, error) {
	c, err := h.readFile(ctx, req.EnvId, files.KindContainer, req.ContainerId, req.Params.Path)
	if err != nil {
		return nil, err
	}
	return api.ReadContainerFile200JSONResponse(c), nil
}

func (h *handlers) ReadVolumeFile(ctx context.Context, req api.ReadVolumeFileRequestObject) (api.ReadVolumeFileResponseObject, error) {
	c, err := h.readFile(ctx, req.EnvId, files.KindVolume, req.VolumeName, req.Params.Path)
	if err != nil {
		return nil, err
	}
	return api.ReadVolumeFile200JSONResponse(c), nil
}

func (h *handlers) WriteContainerFile(ctx context.Context, req api.WriteContainerFileRequestObject) (api.WriteContainerFileResponseObject, error) {
	e, err := h.writeFile(ctx, req.EnvId, files.KindContainer, req.ContainerId, req.Body)
	if err != nil {
		return nil, err
	}
	return api.WriteContainerFile200JSONResponse(e), nil
}

func (h *handlers) WriteVolumeFile(ctx context.Context, req api.WriteVolumeFileRequestObject) (api.WriteVolumeFileResponseObject, error) {
	e, err := h.writeFile(ctx, req.EnvId, files.KindVolume, req.VolumeName, req.Body)
	if err != nil {
		return nil, err
	}
	return api.WriteVolumeFile200JSONResponse(e), nil
}

func (h *handlers) CreateContainerDirectory(ctx context.Context, req api.CreateContainerDirectoryRequestObject) (api.CreateContainerDirectoryResponseObject, error) {
	e, err := h.mkdirFile(ctx, req.EnvId, files.KindContainer, req.ContainerId, req.Body)
	if err != nil {
		return nil, err
	}
	return api.CreateContainerDirectory201JSONResponse(e), nil
}

func (h *handlers) CreateVolumeDirectory(ctx context.Context, req api.CreateVolumeDirectoryRequestObject) (api.CreateVolumeDirectoryResponseObject, error) {
	e, err := h.mkdirFile(ctx, req.EnvId, files.KindVolume, req.VolumeName, req.Body)
	if err != nil {
		return nil, err
	}
	return api.CreateVolumeDirectory201JSONResponse(e), nil
}

func (h *handlers) DeleteContainerFile(ctx context.Context, req api.DeleteContainerFileRequestObject) (api.DeleteContainerFileResponseObject, error) {
	if err := h.deleteFile(ctx, req.EnvId, files.KindContainer, req.ContainerId, req.Params.Path); err != nil {
		return nil, err
	}
	return api.DeleteContainerFile204Response{}, nil
}

func (h *handlers) DeleteVolumeFile(ctx context.Context, req api.DeleteVolumeFileRequestObject) (api.DeleteVolumeFileResponseObject, error) {
	if err := h.deleteFile(ctx, req.EnvId, files.KindVolume, req.VolumeName, req.Params.Path); err != nil {
		return nil, err
	}
	return api.DeleteVolumeFile204Response{}, nil
}

func (h *handlers) RenameContainerFile(ctx context.Context, req api.RenameContainerFileRequestObject) (api.RenameContainerFileResponseObject, error) {
	e, err := h.renameFile(ctx, req.EnvId, files.KindContainer, req.ContainerId, req.Body)
	if err != nil {
		return nil, err
	}
	return api.RenameContainerFile200JSONResponse(e), nil
}

func (h *handlers) RenameVolumeFile(ctx context.Context, req api.RenameVolumeFileRequestObject) (api.RenameVolumeFileResponseObject, error) {
	e, err := h.renameFile(ctx, req.EnvId, files.KindVolume, req.VolumeName, req.Body)
	if err != nil {
		return nil, err
	}
	return api.RenameVolumeFile200JSONResponse(e), nil
}

// cleanupHelpers removes stale helper containers of every online
// environment, at once and then every interval, until ctx ends.
func (h *handlers) cleanupHelpers(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		h.cleanupHelpersOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (h *handlers) cleanupHelpersOnce(ctx context.Context) {
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		if ctx.Err() == nil {
			h.log.WarnContext(ctx, "file helper cleanup: listing environments failed", "error", err)
		}
		return
	}
	for _, e := range envs {
		if e.Kind == store.EnvironmentAgent && (h.opts.Hub == nil || !h.opts.Hub.Online(e.ID)) {
			continue
		}
		if isSlot(e) && h.slotReady(e.ID) != nil {
			continue
		}
		c, err := h.helperEngine(e.ID)
		if err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		n, err := files.New(c, files.Options{HelperImage: h.opts.Files.HelperImage}).CleanupStale(cctx, helperStaleAfter)
		cancel()
		if err != nil && ctx.Err() == nil {
			h.log.DebugContext(ctx, "file helper cleanup failed", "env", e.ID, "error", err)
		}
		if n > 0 {
			h.log.InfoContext(ctx, "removed stale file helper containers", "env", e.ID, "count", n)
		}
	}
}
