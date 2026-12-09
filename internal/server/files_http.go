package server

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/files"
)

// File downloads and uploads stream large bodies, so they are plain
// handlers outside the generated strict server (like the log and terminal
// WebSockets). They sit below /api/v1 and therefore get the same
// authentication and cross-origin protection as every other endpoint.

// uploadOverhead is the multipart framing allowed on top of the upload limit.
const uploadOverhead = 1 << 20

// fileRoutes registers the streaming file endpoints.
func (h *handlers) fileRoutes(r chi.Router) {
	r.Get("/environments/{envId}/containers/{containerId}/files/download", h.fileDownload(files.KindContainer, "containerId"))
	r.Get("/environments/{envId}/volumes/{volumeName}/files/download", h.fileDownload(files.KindVolume, "volumeName"))
	r.Post("/environments/{envId}/containers/{containerId}/files/upload", h.fileUpload(files.KindContainer, "containerId"))
	r.Post("/environments/{envId}/volumes/{volumeName}/files/upload", h.fileUpload(files.KindVolume, "volumeName"))
}

// limitFileWrites bounds the JSON body of PUT …/files/content before the
// strict server decodes it.
func limitFileWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/files/content") {
			r.Body = http.MaxBytesReader(w, r.Body, maxWriteBody)
		}
		next.ServeHTTP(w, r)
	})
}

// contentDisposition builds an attachment header with an ASCII fallback
// name and the exact UTF-8 name per RFC 5987/6266.
func contentDisposition(name string) string {
	var ascii strings.Builder
	for _, r := range name {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' || r == '/' || r == '%' {
			ascii.WriteByte('_')
		} else {
			ascii.WriteRune(r)
		}
	}
	const attrChar = "!#$&+-.^_`|~"
	var ext strings.Builder
	for _, b := range []byte(name) {
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || strings.IndexByte(attrChar, b) >= 0 {
			ext.WriteByte(b)
		} else {
			fmt.Fprintf(&ext, "%%%02X", b)
		}
	}
	return `attachment; filename="` + ascii.String() + `"; filename*=UTF-8''` + ext.String()
}

func (h *handlers) fileDownload(kind files.TargetKind, idParam string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		// A download is a navigation, so the cross-origin protection of
		// state-changing requests does not apply; refuse foreign sites anyway,
		// they could at least fill the audit log.
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			h.writeAPIError(w, r, errStatus(http.StatusForbidden, "cross_site", "Downloads nur aus der Oberfläche von CON10ER"))
			return
		}
		ft, err := h.fileTargetFor(ctx, auth.PermFileRead, chi.URLParam(r, "envId"), kind, chi.URLParam(r, idParam))
		if err != nil {
			h.writeAPIError(w, r, err)
			return
		}
		p := r.URL.Query().Get("path")
		if p == "" {
			h.writeAPIError(w, r, fileError(files.ErrInvalidPath))
			return
		}
		d, err := ft.browser.Download(ctx, ft.target, p)
		if err != nil {
			h.writeAPIError(w, r, h.fileOpError(ft, err))
			return
		}
		defer func() { _ = d.Close() }()

		hdr := w.Header()
		name := d.Filename
		var n int64
		if d.Archive {
			name = strings.TrimSuffix(name, ".tar") + ".tar.gz"
			hdr.Set("Content-Type", "application/gzip")
			hdr.Set("Content-Disposition", contentDisposition(name))
			gz := gzip.NewWriter(w)
			n, err = io.Copy(gz, d)
			if cerr := gz.Close(); err == nil {
				err = cerr
			}
		} else {
			hdr.Set("Content-Type", "application/octet-stream")
			hdr.Set("Content-Disposition", contentDisposition(name))
			hdr.Set("Content-Length", strconv.FormatInt(d.Entry.Size, 10))
			n, err = io.Copy(w, d)
		}
		details := map[string]any{"path": d.Entry.Path, "type": string(d.Entry.Type), "bytes": n}
		if d.Archive {
			details["archive"] = "tar.gz"
		}
		h.auditFile(ctx, ft, "file.download", err, details)
		if err != nil {
			h.log.WarnContext(ctx, "file download aborted", "path", d.Entry.Path, "error", err)
		}
	}
}

// fileUpload stores the "file" parts of a multipart body in the directory
// given by the path query parameter. A "size" field before a file part
// announces its size and lets the part stream straight into the spool of
// the files package; without it the part is spooled here first.
func (h *handlers) fileUpload(kind files.TargetKind, idParam string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		ft, err := h.fileTargetFor(ctx, auth.PermFileWrite, chi.URLParam(r, "envId"), kind, chi.URLParam(r, idParam))
		if err != nil {
			h.writeAPIError(w, r, err)
			return
		}
		dir, err := files.CleanPath(r.URL.Query().Get("path"))
		if err != nil {
			h.writeAPIError(w, r, fileError(err))
			return
		}
		limit := h.opts.Files.MaxUpload
		if r.ContentLength > limit+uploadOverhead {
			h.writeAPIError(w, r, uploadTooLarge(limit))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit+uploadOverhead)
		mr, err := r.MultipartReader()
		if err != nil {
			h.writeAPIError(w, r, badRequest("multipart/form-data erwartet"))
			return
		}
		out := struct {
			Uploaded []api.FileEntry `json:"uploaded"`
		}{Uploaded: []api.FileEntry{}}
		var total int64
		size := int64(-1)
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				h.writeAPIError(w, r, uploadReadError(err, limit))
				return
			}
			switch {
			case part.FormName() == "size" && part.FileName() == "":
				v, _ := io.ReadAll(io.LimitReader(part, 32))
				size, err = strconv.ParseInt(strings.TrimSpace(string(v)), 10, 64)
				if err != nil || size < 0 {
					h.writeAPIError(w, r, badRequest("Ungültige Größe"))
					return
				}
				continue
			case part.FormName() != "file":
				_, _ = io.Copy(io.Discard, part)
				continue
			}
			// Browsers send the base name; some clients send a whole path.
			name := path.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
			if total+max(size, 0) > limit {
				h.writeAPIError(w, r, uploadTooLarge(limit))
				return
			}
			n, err := h.uploadPart(ctx, ft, dir, name, part, size, limit-total)
			size = -1
			total += n
			p := path.Join(dir, name)
			h.auditFile(ctx, ft, "file.upload", err, map[string]any{"path": p, "size": n})
			if err != nil {
				h.writeAPIError(w, r, uploadReadError(err, limit))
				return
			}
			e, _ := h.statAfter(ctx, ft, p)
			out.Uploaded = append(out.Uploaded, e)
		}
		if len(out.Uploaded) == 0 {
			h.writeAPIError(w, r, badRequest("Keine Datei im Feld \"file\""))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}

// uploadPart stores one part and returns the number of bytes stored.
func (h *handlers) uploadPart(ctx context.Context, ft *fileTarget, dir, name string, part *multipart.Part, size, budget int64) (int64, error) {
	if size >= 0 {
		if err := ft.browser.Upload(ctx, ft.target, dir, name, part, size); err != nil {
			return 0, err
		}
		return size, nil
	}
	// Unknown size: spool here to learn it, within the remaining budget.
	f, err := os.CreateTemp(h.opts.Files.SpoolDir, "con10er-part-*")
	if err != nil {
		return 0, fmt.Errorf("spool upload: %w", err)
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	n, err := io.Copy(f, io.LimitReader(part, budget+1))
	if err != nil {
		return 0, err
	}
	if n > budget {
		return 0, files.ErrTooLarge
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	if err := ft.browser.Upload(ctx, ft.target, dir, name, f, n); err != nil {
		return 0, err
	}
	return n, nil
}

func uploadTooLarge(limit int64) error {
	return errStatus(http.StatusRequestEntityTooLarge, "too_large",
		fmt.Sprintf("Der Upload ist größer als erlaubt (%d MiB, CON10ER_FILES_MAX_UPLOAD)", limit>>20))
}

func uploadReadError(err error, limit int64) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) || errors.Is(err, files.ErrTooLarge) {
		return uploadTooLarge(limit)
	}
	if errors.Is(err, files.ErrSizeMismatch) || errors.Is(err, io.ErrUnexpectedEOF) {
		return badRequest("Upload unvollständig oder Größe stimmt nicht")
	}
	return fileError(err)
}
