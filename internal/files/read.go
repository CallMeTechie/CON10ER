package files

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/moby/moby/client"
)

// Read returns the content of the regular file p. It fails with ErrIsDir
// for directories, ErrNotRegular for symlinks and other non-regular files
// and ErrTooLarge when the file is bigger than maxBytes (checked before
// the content is transferred).
func (b *Browser) Read(ctx context.Context, t Target, p string, maxBytes int64) ([]byte, error) {
	p, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	s, err := b.open(ctx, t, false)
	if err != nil {
		return nil, err
	}
	// A HEAD first, so directories and big files are never streamed.
	e, err := b.stat(ctx, s, p)
	if err != nil {
		s.close()
		return nil, err
	}
	switch {
	case e.Type == TypeDir:
		s.close()
		return nil, fmt.Errorf("%w: %s", ErrIsDir, p)
	case e.Type != TypeFile:
		s.close()
		return nil, fmt.Errorf("%w: %s is a %s", ErrNotRegular, p, e.Type)
	case e.Size > maxBytes:
		s.close()
		return nil, fmt.Errorf("%w: %s has %d bytes (limit %d)", ErrTooLarge, p, e.Size, maxBytes)
	}
	d, err := b.download(ctx, s, t, p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.Close() }()
	if d.Archive {
		return nil, fmt.Errorf("%w: %s", ErrIsDir, p)
	}
	data, err := io.ReadAll(io.LimitReader(d, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", p, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %s (limit %d)", ErrTooLarge, p, maxBytes)
	}
	return data, nil
}

// Download is an open download stream. For a regular file it yields the
// file bytes; for a directory it yields the raw (uncompressed) tar archive
// produced by Docker, whose top-level entry is the directory itself.
// The caller must Close it; for volume targets Close also removes the
// helper container.
type Download struct {
	io.Reader
	// Entry describes the downloaded object.
	Entry Entry
	// Archive is true when the stream is a tar archive (directories).
	Archive bool
	// Filename is a suggested file name for saving ("app.conf",
	// "html.tar"). It is a plain base name and still needs escaping for
	// headers such as Content-Disposition.
	Filename string
	// ContentType is "application/x-tar" or "application/octet-stream".
	ContentType string

	close func()
}

// Close releases the stream and any helper container.
func (d *Download) Close() error {
	if d.close != nil {
		d.close()
		d.close = nil
	}
	return nil
}

// Download opens p for streaming: file bytes for regular files, a tar
// archive for directories. Symlinks and special files fail with
// ErrNotRegular. Downloads are security relevant reads and should be
// audited by the caller (concept 4.9).
func (b *Browser) Download(ctx context.Context, t Target, p string) (*Download, error) {
	p, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	s, err := b.open(ctx, t, false)
	if err != nil {
		return nil, err
	}
	return b.download(ctx, s, t, p)
}

// download streams p from session s and takes ownership of s.
func (b *Browser) download(ctx context.Context, s *session, t Target, p string) (*Download, error) {
	ctx, cancel := context.WithCancel(ctx)
	res, err := b.docker.CopyFromContainer(ctx, s.id, client.CopyFromContainerOptions{SourcePath: s.path(p)})
	if err != nil {
		cancel()
		s.close()
		return nil, mapErr(p, err)
	}
	closeAll := func() {
		_ = res.Content.Close()
		cancel()
		s.close()
	}
	e := statEntry(p, res.Stat)
	name := e.Name
	if p == "/" {
		name = "root"
		if t.Kind == KindVolume {
			name = t.ID
		}
	}
	switch e.Type {
	case TypeDir:
		return &Download{
			Reader: res.Content, Entry: e, Archive: true,
			Filename: name + ".tar", ContentType: "application/x-tar", close: closeAll,
		}, nil
	case TypeFile:
		tr := tar.NewReader(res.Content)
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			closeAll()
			return nil, fmt.Errorf("%w: %s", ErrNotFound, p)
		}
		if err != nil {
			closeAll()
			return nil, fmt.Errorf("read archive of %s: %w", p, err)
		}
		if h.Typeflag != tar.TypeReg {
			closeAll()
			return nil, fmt.Errorf("%w: %s", ErrNotRegular, p)
		}
		e.Size = h.Size
		return &Download{
			Reader: tr, Entry: e, Filename: name,
			ContentType: "application/octet-stream", close: closeAll,
		}, nil
	default:
		closeAll()
		return nil, fmt.Errorf("%w: %s is a %s", ErrNotRegular, p, e.Type)
	}
}
