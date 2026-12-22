package gitsync

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing/object"
)

// TreeLimits bound what FetchTree reads.
type TreeLimits struct {
	MaxFiles int
	MaxTotal int
}

// FetchTree clones the ref shallowly and reads every file below dir (""
// is the root). Paths in the result are relative to dir. keep decides
// which files are read (nil reads all).
func FetchTree(ctx context.Context, s Source, dir string, lim TreeLimits, keep func(rel string) bool) (Result, map[string][]byte, error) {
	am, err := auth(s.Credential)
	if err != nil {
		return Result{}, nil, err
	}
	prefix := ""
	if strings.Trim(dir, "/ ") != "" {
		clean, err := CleanPath(dir)
		if err != nil {
			return Result{}, nil, err
		}
		prefix = clean + "/"
	}
	ctx, o, end, err := s.begin(ctx, 2*time.Minute, true)
	if err != nil {
		return Result{}, nil, err
	}
	defer end()
	repo, err := s.clone(ctx, o, am)
	if err != nil {
		return Result{}, nil, cleanErr(err, o, s)
	}
	head, err := repo.Head()
	if err != nil {
		return Result{}, nil, err
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return Result{}, nil, err
	}
	res := Result{Commit: head.Hash().String(), Message: firstLine(commit.Message), Author: commit.Author.Name, When: commit.Author.When}
	files := map[string][]byte{}
	total := 0
	iter, err := commit.Files()
	if err != nil {
		return Result{}, nil, err
	}
	err = iter.ForEach(func(f *object.File) error {
		rel, ok := strings.CutPrefix(f.Name, prefix)
		if !ok || (keep != nil && !keep(rel)) {
			return nil
		}
		if lim.MaxFiles > 0 && len(files) >= lim.MaxFiles {
			return fmt.Errorf("more than %d files", lim.MaxFiles)
		}
		if f.Size > MaxFile {
			return fmt.Errorf("%s is larger than %d KiB", f.Name, MaxFile>>10)
		}
		total += int(f.Size)
		if lim.MaxTotal > 0 && total > lim.MaxTotal {
			return fmt.Errorf("more than %d KiB", lim.MaxTotal>>10)
		}
		r, err := f.Reader()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(r, MaxFile+1))
		_ = r.Close()
		if err != nil {
			return err
		}
		files[rel] = b
		return nil
	})
	if err != nil {
		return Result{}, nil, err
	}
	if len(files) == 0 {
		return res, nil, fmt.Errorf("%w: %s", ErrNotFound, strings.TrimSuffix(prefix, "/"))
	}
	return res, files, nil
}
