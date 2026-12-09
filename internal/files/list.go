package files

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/docker"
)

// EntryType classifies a directory entry.
type EntryType string

// Entry types.
const (
	TypeFile    EntryType = "file"
	TypeDir     EntryType = "dir"
	TypeSymlink EntryType = "symlink"
	TypeOther   EntryType = "other"
)

// Entry describes one file system object.
type Entry struct {
	Name string `json:"name"`
	// Path is the full path as seen by the caller (for volumes relative to
	// the volume root).
	Path       string    `json:"path"`
	Type       EntryType `json:"type"`
	Size       int64     `json:"size"`
	Mode       string    `json:"mode"` // like "-rw-r--r--"
	ModTime    time.Time `json:"modTime"`
	LinkTarget string    `json:"linkTarget,omitempty"`
}

// Listing is the result of List.
type Listing struct {
	Path    string  `json:"path"`
	Entries []Entry `json:"entries"`
	// Truncated is set when the entry limit or the byte budget stopped the
	// listing before the whole directory was seen.
	Truncated bool `json:"truncated"`
}

// Stat describes the object at p (symlinks are not followed).
func (b *Browser) Stat(ctx context.Context, t Target, p string) (Entry, error) {
	p, err := CleanPath(p)
	if err != nil {
		return Entry{}, err
	}
	s, err := b.open(ctx, t, false)
	if err != nil {
		return Entry{}, err
	}
	defer s.close()
	return b.stat(ctx, s, p)
}

func (b *Browser) stat(ctx context.Context, s *session, p string) (Entry, error) {
	res, err := b.docker.ContainerStatPath(ctx, s.id, client.ContainerStatPathOptions{Path: s.path(p)})
	if err != nil {
		return Entry{}, mapErr(p, err)
	}
	return statEntry(p, res.Stat), nil
}

func statEntry(p string, st container.PathStat) Entry {
	name := path.Base(p)
	return Entry{
		Name:       name,
		Path:       p,
		Type:       typeOf(st.Mode),
		Size:       st.Size,
		Mode:       FormatMode(st.Mode),
		ModTime:    st.Mtime,
		LinkTarget: st.LinkTarget,
	}
}

// mapErr turns Docker "not found" into ErrNotFound and wraps the rest.
func mapErr(p string, err error) error {
	if docker.IsNotFound(err) {
		return fmt.Errorf("%w: %s", ErrNotFound, p)
	}
	return fmt.Errorf("%s: %w", p, err)
}

func typeOf(m fs.FileMode) EntryType {
	switch {
	case m.IsDir():
		return TypeDir
	case m&fs.ModeSymlink != 0:
		return TypeSymlink
	case m.IsRegular():
		return TypeFile
	default:
		return TypeOther
	}
}

// FormatMode renders a mode like ls -l does ("drwxr-xr-x", "lrwxrwxrwx",
// "-rwsr-xr-x").
func FormatMode(m fs.FileMode) string {
	var buf [10]byte
	switch {
	case m.IsDir():
		buf[0] = 'd'
	case m&fs.ModeSymlink != 0:
		buf[0] = 'l'
	case m&fs.ModeCharDevice != 0:
		buf[0] = 'c'
	case m&fs.ModeDevice != 0:
		buf[0] = 'b'
	case m&fs.ModeNamedPipe != 0:
		buf[0] = 'p'
	case m&fs.ModeSocket != 0:
		buf[0] = 's'
	default:
		buf[0] = '-'
	}
	const rwx = "rwxrwxrwx"
	for i := range 9 {
		if m&(1<<uint(8-i)) != 0 {
			buf[1+i] = rwx[i]
		} else {
			buf[1+i] = '-'
		}
	}
	special := func(pos int, set bool, lower, upper byte) {
		if !set {
			return
		}
		if buf[pos] == 'x' {
			buf[pos] = lower
		} else {
			buf[pos] = upper
		}
	}
	special(3, m&fs.ModeSetuid != 0, 's', 'S')
	special(6, m&fs.ModeSetgid != 0, 's', 'S')
	special(9, m&fs.ModeSticky != 0, 't', 'T')
	return string(buf[:])
}

// headerEntry converts a tar header (name relative to the listed dir).
func headerEntry(dir, name string, h *tar.Header) Entry {
	m := h.FileInfo().Mode()
	e := Entry{
		Name:    name,
		Path:    path.Join(dir, name),
		Type:    typeOf(m),
		Size:    h.Size,
		Mode:    FormatMode(m),
		ModTime: h.ModTime,
	}
	switch h.Typeflag {
	case tar.TypeSymlink:
		e.LinkTarget = h.Linkname
		e.Size = int64(len(h.Linkname))
	case tar.TypeLink:
		// Hard link: a regular file whose data is stored elsewhere.
		e.Type = TypeFile
		e.Mode = "-" + e.Mode[1:]
	case tar.TypeDir:
		e.Size = 0
	}
	return e
}

// unknownDirMode marks a directory known only from its children.
const unknownDirMode = "d?????????"

// countingReader counts bytes read from r.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// List returns the direct children of directory dir, directories first,
// then by name. limit <= 0 means DefaultListLimit. See the package
// documentation for the cost of this call.
func (b *Browser) List(ctx context.Context, t Target, dir string, limit int) (Listing, error) {
	dir, err := CleanPath(dir)
	if err != nil {
		return Listing{}, err
	}
	if limit <= 0 {
		limit = DefaultListLimit
	}
	s, err := b.open(ctx, t, false)
	if err != nil {
		return Listing{}, err
	}
	defer s.close()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	res, err := b.docker.CopyFromContainer(ctx, s.id, client.CopyFromContainerOptions{SourcePath: s.path(dir)})
	if err != nil {
		return Listing{}, mapErr(dir, err)
	}
	defer func() { _ = res.Content.Close() }()
	if !res.Stat.Mode.IsDir() {
		return Listing{}, fmt.Errorf("%w: %s", ErrNotDir, dir)
	}

	out := Listing{Path: dir, Entries: []Entry{}}
	cr := &countingReader{r: res.Content}
	tr := tar.NewReader(cr)
	seen := map[string]int{}    // depth-1 name -> index in out.Entries
	sizes := map[string]int64{} // archive name -> size, for hard links
	prefix := ""                // archive name of dir itself, with trailing "/"
	first := true
	for {
		if cr.n > b.listByteBudget {
			out.Truncated = true
			break
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Listing{}, fmt.Errorf("read archive of %s: %w", dir, err)
		}
		if first {
			first = false
			prefix = strings.TrimSuffix(h.Name, "/") + "/"
			continue
		}
		key := strings.TrimPrefix(h.Name, "/")
		if h.Typeflag == tar.TypeReg {
			sizes[key] = h.Size
		}
		rel, ok := strings.CutPrefix(h.Name, prefix)
		if !ok {
			continue
		}
		rel = strings.TrimSuffix(rel, "/")
		if rel == "" {
			continue
		}
		name, rest, deeper := strings.Cut(rel, "/")
		if i, dup := seen[name]; dup {
			if !deeper && out.Entries[i].Mode == unknownDirMode {
				out.Entries[i] = headerEntry(dir, name, h)
			}
			continue
		}
		if len(out.Entries) >= limit {
			out.Truncated = true
			break
		}
		var e Entry
		if deeper && rest != "" {
			// Child seen before its directory header; synthesise it.
			e = Entry{Name: name, Path: path.Join(dir, name), Type: TypeDir, Mode: unknownDirMode}
		} else {
			e = headerEntry(dir, name, h)
			if h.Typeflag == tar.TypeLink {
				e.Size = sizes[strings.TrimPrefix(h.Linkname, "/")]
			}
		}
		seen[name] = len(out.Entries)
		out.Entries = append(out.Entries, e)
	}
	sortEntries(out.Entries)
	return out, nil
}

func sortEntries(es []Entry) {
	sort.SliceStable(es, func(i, j int) bool {
		di, dj := es[i].Type == TypeDir, es[j].Type == TypeDir
		if di != dj {
			return di
		}
		return es[i].Name < es[j].Name
	})
}
