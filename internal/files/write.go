package files

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"

	"github.com/moby/moby/client"
)

const (
	defaultFileMode fs.FileMode = 0o644
	defaultDirMode  fs.FileMode = 0o755
)

// owner is the numeric ownership a new or replaced object gets.
type owner struct{ uid, gid int }

// writePlan is the result of the checks before a write.
type writePlan struct {
	parent   string // cleaned user path of the parent directory
	name     string
	existing *Entry // nil if p does not exist yet
	mode     fs.FileMode
	owner    owner
}

func (b *Browser) checkWritable(t Target) error {
	if b.readOnly {
		return ErrReadOnly
	}
	if t.Kind != KindContainer && t.Kind != KindVolume {
		return fmt.Errorf("unknown target kind %q", t.Kind)
	}
	return nil
}

// checkAncestors refuses paths below a symlinked or non-directory
// ancestor. It is applied to volume targets, whose root must not be left.
func (b *Browser) checkAncestors(ctx context.Context, s *session, p string) error {
	for _, a := range ancestors(p) {
		e, err := b.stat(ctx, s, a)
		if err != nil {
			return err
		}
		switch e.Type {
		case TypeDir:
		case TypeSymlink:
			return fmt.Errorf("%w: %s", ErrSymlink, a)
		default:
			return fmt.Errorf("%w: %s", ErrNotDir, a)
		}
	}
	return nil
}

// statMaybe stats p and returns nil if it does not exist.
func (b *Browser) statMaybe(ctx context.Context, s *session, p string) (*Entry, error) {
	e, err := b.stat(ctx, s, p)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// plan validates a write of p (file or dir) and determines mode and owner:
// a replaced file keeps owner and (with mode 0) its permissions, a new
// object inherits the owner of its parent directory.
func (b *Browser) plan(ctx context.Context, s *session, p string, mode fs.FileMode, dir bool) (*writePlan, error) {
	if p == "/" {
		return nil, fmt.Errorf("%w: cannot write the root directory", ErrInvalidPath)
	}
	if s.volume {
		if err := b.checkAncestors(ctx, s, p); err != nil {
			return nil, err
		}
	}
	w := &writePlan{parent: path.Dir(p), name: path.Base(p)}
	pe, err := b.stat(ctx, s, w.parent)
	if err != nil {
		return nil, err
	}
	// In containers a symlinked parent (e.g. /var/run) is resolved by
	// Docker inside the container root; in volumes it is refused above.
	if pe.Type != TypeDir && (pe.Type != TypeSymlink || s.volume) {
		return nil, fmt.Errorf("%w: %s", ErrNotDir, w.parent)
	}
	if w.existing, err = b.statMaybe(ctx, s, p); err != nil {
		return nil, err
	}
	ownerOf := w.parent
	if w.existing != nil {
		switch {
		case dir:
			return nil, fmt.Errorf("%w: %s", ErrExists, p)
		case w.existing.Type == TypeDir:
			return nil, fmt.Errorf("%w: %s", ErrIsDir, p)
		case w.existing.Type == TypeSymlink:
			return nil, fmt.Errorf("%w: %s", ErrSymlink, p)
		case w.existing.Type != TypeFile:
			return nil, fmt.Errorf("%w: %s", ErrNotRegular, p)
		}
		ownerOf = p
	}
	h, err := b.header(ctx, s, ownerOf)
	if err != nil {
		return nil, err
	}
	if w.owner, err = b.containerOwner(ctx, s, h); err != nil {
		return nil, err
	}
	w.mode = mode & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	switch {
	case w.mode != 0:
	case w.existing != nil:
		w.mode = h.FileInfo().Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	case dir:
		w.mode = defaultDirMode
	default:
		w.mode = defaultFileMode
	}
	return w, nil
}

// header returns the tar header Docker produces for p (to learn the numeric
// owner, which the stat API does not report). Only the first header is
// read; the stream is closed right after.
func (b *Browser) header(ctx context.Context, s *session, p string) (*tar.Header, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	res, err := b.docker.CopyFromContainer(ctx, s.id, client.CopyFromContainerOptions{SourcePath: s.path(p)})
	if err != nil {
		return nil, mapErr(p, err)
	}
	defer func() { _ = res.Content.Close() }()
	h, err := tar.NewReader(res.Content).Next()
	if err != nil {
		return nil, fmt.Errorf("read archive header of %s: %w", p, err)
	}
	return h, nil
}

// remapStart is below every range of user namespaces (/etc/subuid) and above
// the owner of any root directory in an image.
const remapStart = 1 << 16

// containerOwner is the owner of an object as the container sees it. On a
// host with userns-remap Docker reports the one of the host, but expects that
// of the container; the difference is the owner of the root directory.
func (b *Browser) containerOwner(ctx context.Context, s *session, h *tar.Header) (owner, error) {
	o := owner{h.Uid, h.Gid}
	if o.uid < remapStart && o.gid < remapStart {
		return o, nil
	}
	root, err := b.header(ctx, &session{id: s.id}, "/")
	if err != nil {
		return o, err
	}
	if root.Uid >= remapStart && o.uid >= root.Uid {
		o.uid -= root.Uid
	}
	if root.Gid >= remapStart && o.gid >= root.Gid {
		o.gid -= root.Gid
	}
	return o, nil
}

// put extracts a one-entry tar into the parent directory of the plan.
func (b *Browser) put(ctx context.Context, s *session, w *writePlan, dir bool, r io.Reader, size int64) error {
	h := &tar.Header{
		Name:    w.name,
		Mode:    tarMode(w.mode),
		Uid:     w.owner.uid,
		Gid:     w.owner.gid,
		ModTime: b.now(),
		Format:  tar.FormatPAX,
	}
	if dir {
		h.Typeflag = tar.TypeDir
		h.Name += "/"
	} else {
		h.Typeflag = tar.TypeReg
		h.Size = size
	}
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		tw := tar.NewWriter(pw)
		err := tw.WriteHeader(h)
		if err == nil && !dir {
			var n int64
			n, err = io.CopyN(tw, r, size)
			if err == nil && n != size {
				err = io.ErrUnexpectedEOF
			}
		}
		if err == nil {
			err = tw.Close()
		}
		pw.CloseWithError(err)
	}()
	_, err := b.docker.CopyToContainer(ctx, s.id, client.CopyToContainerOptions{
		DestinationPath: s.path(w.parent),
		Content:         pr,
		// CopyUIDGID false => the owner in the header counts. With true it is
		// the user of the container, which some Docker versions do not map
		// into the user namespace: the file belongs to nobody then.
		// AllowOverwriteDirWithFile false => noOverwriteDirNonDir=true.
	})
	_ = pr.CloseWithError(errors.New("upload aborted"))
	<-done
	if err != nil {
		return mapErr(path.Join(w.parent, w.name), err)
	}
	return nil
}

// tarMode converts an fs.FileMode's permission bits to tar's c_IS* bits.
func tarMode(m fs.FileMode) int64 {
	v := int64(m.Perm())
	if m&fs.ModeSetuid != 0 {
		v |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		v |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		v |= 0o1000
	}
	return v
}

// Write creates or replaces the regular file p with content. mode 0 keeps
// the permissions of a replaced file and uses 0644 for new files. The
// owner of a replaced file is kept; new files get the owner of the parent
// directory. The parent directory must exist.
func (b *Browser) Write(ctx context.Context, t Target, p string, content []byte, mode fs.FileMode) error {
	return b.upload(ctx, t, p, bytes.NewReader(content), int64(len(content)), mode)
}

// Upload stores exactly size bytes from r as the file dir/name (created or
// replaced like Write with mode 0). The data is first spooled to a
// temporary file in Options.SpoolDir and only sent to Docker once it is
// complete; a reader that yields a different number of bytes fails with
// ErrSizeMismatch and changes nothing.
func (b *Browser) Upload(ctx context.Context, t Target, dir, name string, r io.Reader, size int64) error {
	if err := validName(name); err != nil {
		return err
	}
	if size < 0 {
		return fmt.Errorf("%w: negative size", ErrInvalidPath)
	}
	dir, err := CleanPath(dir)
	if err != nil {
		return err
	}
	if err := b.checkWritable(t); err != nil {
		return err
	}
	// Spool first: a short or failing reader must not leave a truncated
	// file behind, because the daemon writes while it extracts.
	f, err := os.CreateTemp(b.spoolDir, "con10er-upload-*")
	if err != nil {
		return fmt.Errorf("spool upload: %w", err)
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	n, err := io.Copy(f, io.LimitReader(r, size+1))
	if err != nil {
		return fmt.Errorf("spool upload: %w", err)
	}
	if n != size {
		return fmt.Errorf("%w: got %d bytes, expected %d", ErrSizeMismatch, n, size)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("spool upload: %w", err)
	}
	return b.upload(ctx, t, path.Join(dir, name), f, size, 0)
}

func (b *Browser) upload(ctx context.Context, t Target, p string, r io.Reader, size int64, mode fs.FileMode) error {
	if err := b.checkWritable(t); err != nil {
		return err
	}
	p, err := CleanPath(p)
	if err != nil {
		return err
	}
	s, err := b.open(ctx, t, true)
	if err != nil {
		return err
	}
	defer s.close()
	w, err := b.plan(ctx, s, p, mode, false)
	if err != nil {
		return err
	}
	return b.put(ctx, s, w, false, r, size)
}

// Mkdir creates directory p (not its parents). mode 0 means 0755.
func (b *Browser) Mkdir(ctx context.Context, t Target, p string, mode fs.FileMode) error {
	if err := b.checkWritable(t); err != nil {
		return err
	}
	p, err := CleanPath(p)
	if err != nil {
		return err
	}
	s, err := b.open(ctx, t, true)
	if err != nil {
		return err
	}
	defer s.close()
	w, err := b.plan(ctx, s, p, mode, true)
	if err != nil {
		return err
	}
	return b.put(ctx, s, w, true, nil, 0)
}

// Delete removes p recursively. Only volume targets are supported (the
// archive API cannot delete); containers return ErrUnsupported. The volume
// root itself cannot be deleted.
func (b *Browser) Delete(ctx context.Context, t Target, p string) error {
	if err := b.checkWritable(t); err != nil {
		return err
	}
	if t.Kind != KindVolume {
		return fmt.Errorf("%w: delete in a container", ErrUnsupported)
	}
	p, err := CleanPath(p)
	if err != nil {
		return err
	}
	if p == "/" {
		return fmt.Errorf("%w: cannot delete the volume root", ErrInvalidPath)
	}
	cmd := []string{"rm", "-rf", "--", volumeRoot + p}
	return b.runHelper(ctx, t.ID, cmd, func(s *session) error {
		if err := b.checkAncestors(ctx, s, p); err != nil {
			return err
		}
		_, err := b.stat(ctx, s, p)
		return err
	})
}

// Rename moves from to to inside one volume. to must not exist and its
// parent must be a directory. Containers return ErrUnsupported.
func (b *Browser) Rename(ctx context.Context, t Target, from, to string) error {
	if err := b.checkWritable(t); err != nil {
		return err
	}
	if t.Kind != KindVolume {
		return fmt.Errorf("%w: rename in a container", ErrUnsupported)
	}
	from, err := CleanPath(from)
	if err != nil {
		return err
	}
	to, err = CleanPath(to)
	if err != nil {
		return err
	}
	if from == "/" || to == "/" {
		return fmt.Errorf("%w: cannot rename the volume root", ErrInvalidPath)
	}
	if from == to || isBelow(to, from) {
		return fmt.Errorf("%w: cannot move %s into itself", ErrInvalidPath, from)
	}
	cmd := []string{"mv", "--", volumeRoot + from, volumeRoot + to}
	return b.runHelper(ctx, t.ID, cmd, func(s *session) error {
		for _, p := range []string{from, to} {
			if err := b.checkAncestors(ctx, s, p); err != nil {
				return err
			}
		}
		if _, err := b.stat(ctx, s, from); err != nil {
			return err
		}
		pe, err := b.stat(ctx, s, path.Dir(to))
		if err != nil {
			return err
		}
		if pe.Type != TypeDir {
			return fmt.Errorf("%w: %s", ErrNotDir, path.Dir(to))
		}
		existing, err := b.statMaybe(ctx, s, to)
		if err != nil {
			return err
		}
		if existing != nil {
			return fmt.Errorf("%w: %s", ErrExists, to)
		}
		return nil
	})
}

// isBelow reports whether p is strictly inside dir (both cleaned).
func isBelow(p, dir string) bool {
	if dir == "/" {
		return p != "/"
	}
	return len(p) > len(dir) && p[:len(dir)] == dir && p[len(dir)] == '/'
}
