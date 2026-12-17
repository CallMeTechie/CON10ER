package gitsync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/memory"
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
	opts := &git.CloneOptions{URL: s.URL, Auth: am, Depth: 1, SingleBranch: true, Tags: git.NoTags}
	if s.Ref != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(s.Ref)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	repo, err := git.CloneContext(ctx, memory.NewStorage(), nil, opts)
	if err != nil && s.Ref != "" && (errors.Is(err, plumbing.ErrReferenceNotFound) || strings.Contains(err.Error(), "couldn't find remote ref")) {
		opts.ReferenceName = plumbing.NewTagReferenceName(s.Ref)
		repo, err = git.CloneContext(ctx, memory.NewStorage(), nil, opts)
	}
	if err != nil {
		return Result{}, nil, cleanErr(err, s)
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
