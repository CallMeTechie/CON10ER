package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

// Files to import are kept on the disk of the server and, once unlocked, in
// its memory. The operator may import whatever fits; tenants share.
var (
	// fbMaxOpen is how many files a scope may have open. A further one
	// closes the oldest that nobody works with.
	fbMaxOpen = 3
	// fbMaxTenants is what the open files of all tenants may take together.
	fbMaxTenants int64 = 20 << 30
	// fbKeepFree stays free on the disk of the data directory.
	fbKeepFree int64 = 512 << 20
	// fbMaxContent limits the decrypted configuration (not the data) of a
	// file. Files this server wrote itself are not limited for tenants.
	fbMaxContent         int64 = 4 << 30
	fbMaxContentUploaded int64 = 128 << 20
)

var (
	errFbTooMany = errStatus(http.StatusTooManyRequests, "too_many_uploads",
		"Es werden schon mehrere Sicherungsdateien übertragen oder eingespielt. Bitte warten, bis eine fertig ist.")
	errFbDisk = errStatus(http.StatusInsufficientStorage, "disk_full",
		"Auf dem Server ist nicht genug Platz für diese Datei. Bitte wende dich an den Betreiber.")
	errFbTenants = errStatus(http.StatusInsufficientStorage, "import_space_used",
		"Der Platz für einzuspielende Dateien ist gerade belegt. Bitte später noch einmal versuchen.")
	errFbTooLarge = errStatus(http.StatusRequestEntityTooLarge, "too_large",
		"Im Browser gehen Dateien bis 5 GB. Größere Dateien auf ein Backup-Ziel legen und von dort einspielen.")
	errFbContent = errors.New("die Konfiguration in der Datei ist zu groß, um sie als Mandant einzuspielen; bitte den Betreiber darum")
)

// fbSpool is a file to import on its way to the disk or waiting there.
type fbSpool struct {
	h        *handlers
	path     string
	scope    string
	operator bool
	f        *os.File
	at       time.Time
	// max is the largest size (0: no limit).
	max int64

	// Guarded by h.fb.mu:
	size    int64
	writing bool

	unchecked int64
}

// fbNewSpool creates the file at path for a scope; size may be -1.
func (h *handlers) fbNewSpool(scope string, operator bool, path string, size, maxSize int64) (*fbSpool, error) {
	if maxSize > 0 && size > maxSize {
		return nil, errFbTooLarge
	}
	s := &fbSpool{h: h, path: path, scope: scope, operator: operator, at: time.Now(), max: maxSize, writing: true}
	h.fb.mu.Lock()
	defer h.fb.mu.Unlock()
	if !h.fbMakeRoomLocked(scope) {
		return nil, errFbTooMany
	}
	if err := h.fbSpaceLocked(operator, max(size, 0)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // path built by the server
	if err != nil {
		return nil, err
	}
	s.f = f
	h.fb.spools[path] = s
	return s, nil
}

// fbMakeRoomLocked closes the oldest idle files of a scope until one more
// may be opened.
func (h *handlers) fbMakeRoomLocked(scope string) bool {
	inSession := map[string]*fbImport{}
	for _, imp := range h.fb.sessions {
		inSession[imp.path] = imp
	}
	kept := map[string]bool{}
	for {
		n := 0
		var oldest *fbSpool
		for p, s := range h.fb.spools {
			if !s.writing && !fileExists(p) {
				delete(h.fb.spools, p)
				continue
			}
			if s.scope != scope {
				continue
			}
			n++
			if !s.writing && !kept[p] && (oldest == nil || s.at.Before(oldest.at)) {
				oldest = s
			}
		}
		if n < fbMaxOpen {
			return true
		}
		if oldest == nil {
			return false
		}
		if imp := inSession[oldest.path]; imp != nil {
			if !imp.mu.TryLock() {
				kept[oldest.path] = true
				continue
			}
			if imp.run.Status == fbRunApplying {
				kept[oldest.path] = true
				imp.mu.Unlock()
				continue
			}
			imp.close()
			delete(h.fb.sessions, imp.run.ID)
			imp.mu.Unlock()
		}
		_ = os.Remove(oldest.path)
		_ = os.Remove(oldest.path + ".name")
		delete(h.fb.spools, oldest.path)
	}
}

// fbCloseOldestLocked keeps the sessions of a scope below fbMaxOpen: an
// unlocked file is held in memory. Sessions somebody works with stay.
func (h *handlers) fbCloseOldestLocked(scope string) {
	var idle []*fbImport
	n := 0
	for _, imp := range h.fb.sessions {
		if imp.scope != scope {
			continue
		}
		n++
		if !imp.mu.TryLock() {
			continue
		}
		if imp.run.Status == fbRunApplying {
			imp.mu.Unlock()
			continue
		}
		idle = append(idle, imp)
	}
	slices.SortFunc(idle, func(a, b *fbImport) int { return a.expires.Compare(b.expires) })
	for _, imp := range idle {
		if n >= fbMaxOpen {
			imp.close()
			delete(h.fb.sessions, imp.run.ID)
			n--
		}
		imp.mu.Unlock()
	}
}

// fbSpaceLocked reports whether more bytes fit.
func (h *handlers) fbSpaceLocked(operator bool, more int64) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(h.dataDir(), &st); err == nil && int64(st.Bavail)*st.Bsize-more < fbKeepFree { //nolint:gosec // block counts fit into int64
		return errFbDisk
	}
	if operator {
		return nil
	}
	for _, s := range h.fb.spools {
		if !s.operator {
			more += s.size
		}
	}
	if more > fbMaxTenants {
		return errFbTenants
	}
	return nil
}

func (s *fbSpool) Write(p []byte) (int, error) {
	s.h.fb.mu.Lock()
	s.size += int64(len(p))
	s.unchecked += int64(len(p))
	var err error
	if s.max > 0 && s.size > s.max {
		err = errFbTooLarge
	} else if s.unchecked >= 16<<20 {
		s.unchecked = 0
		err = s.h.fbSpaceLocked(s.operator, 0)
	}
	s.h.fb.mu.Unlock()
	if err != nil {
		return 0, err
	}
	return s.f.Write(p)
}

// finish ends writing; a file whose writing failed is removed.
func (s *fbSpool) finish(err error) error {
	if cerr := s.f.Close(); err == nil {
		err = cerr
	}
	s.h.fb.mu.Lock()
	defer s.h.fb.mu.Unlock()
	s.writing = false
	if err != nil {
		_ = os.Remove(s.path) //nolint:gosec // path built by the server
		delete(s.h.fb.spools, s.path)
	}
	return err
}

// fbOperator reports whether the caller runs the server.
func (c fbCaller) fbOperator() bool {
	return c.server || c.p == nil || c.p.Grants.PlatformAdmin()
}

// fbFetchTemp fetches a stored file from its target into work/.
func (h *handlers) fbFetchTemp(ctx context.Context, scope string, operator bool, f store.FullBackupFile, path string) error {
	s, err := h.fbNewSpool(scope, operator, path, f.Size, 0)
	if err != nil {
		return err
	}
	return s.finish(h.fbFetch(ctx, f, s))
}

// limitContent ends with errFbContent after n bytes, counted over all parts.
type limitContent struct {
	r io.Reader
	n *int64
}

func (l limitContent) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	if *l.n -= int64(n); *l.n < 0 {
		return 0, errFbContent
	}
	return n, err
}
