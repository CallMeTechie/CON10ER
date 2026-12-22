package gitsync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/memfs"
	"github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage/memory"
)

// Errors of Push.
var (
	// ErrHeadMoved: the branch has commits that the caller has not seen.
	ErrHeadMoved = errors.New("the branch has newer commits")
	// ErrBranchExists: the new branch already exists in the repository.
	ErrBranchExists = errors.New("the branch already exists")
	// ErrNoChanges: the files in the repository already have this content.
	ErrNoChanges = errors.New("the repository already has this content")
	// ErrRejected: the remote refused the push (protected branch, missing
	// write access).
	ErrRejected = errors.New("the repository rejected the push")
)

// Signature names the author or committer of a commit.
type Signature struct {
	Name  string
	Email string
}

// PushSpec describes a commit to write into a repository.
type PushSpec struct {
	// URL, Ref (base branch; "" = default branch) and Credential are used.
	Source Source
	// Files maps repository paths to their new content.
	Files     map[string]string
	Message   string
	Author    Signature
	Committer Signature
	// ExpectHead, when set, must be the current commit of the base branch.
	ExpectHead string
	// Branch, when set, is created from the base branch and receives the
	// commit; otherwise the commit goes onto the base branch.
	Branch string
	When   time.Time
	// Check, when set, sees the current content of the files (path → content,
	// "" for missing files) before anything is committed; an error aborts.
	Check func(previous map[string]string) error
}

// PushResult describes the written commit.
type PushResult struct {
	Commit     string
	Base       string // commit of the base branch the new commit builds on
	BaseBranch string // name of the base branch
	Branch     string // branch that received the commit
	// Previous holds the content of each file before the commit ("" for new files).
	Previous map[string]string
}

// Push clones the base branch, writes the files, commits and pushes the
// commit to the base branch or to a new branch.
func Push(ctx context.Context, p PushSpec) (PushResult, error) {
	var out PushResult
	if len(p.Files) == 0 {
		return out, errors.New("no files to write")
	}
	am, err := auth(p.Source.Credential)
	if err != nil {
		return out, err
	}
	ctx, o, end, err := p.Source.begin(ctx, 3*time.Minute, true)
	if err != nil {
		return out, err
	}
	defer end()

	opts := &git.CloneOptions{URL: p.Source.URL, Auth: am, Depth: 1, SingleBranch: true, Tags: git.NoTags, ProxyOptions: o.proxyOptions()}
	if p.Source.Ref != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(p.Source.Ref)
	}
	fs := memfs.New()
	repo, err := git.CloneContext(ctx, newObjects(o), fs, opts)
	if err != nil {
		return out, cleanErr(err, o, p.Source)
	}
	head, err := repo.Head()
	if err != nil {
		return out, err
	}
	if !head.Name().IsBranch() {
		return out, errors.New("the ref is not a branch")
	}
	out.Base, out.BaseBranch = head.Hash().String(), head.Name().Short()
	if p.ExpectHead != "" && p.ExpectHead != out.Base {
		return out, fmt.Errorf("%w (%s instead of %s)", ErrHeadMoved, shortHash(out.Base), shortHash(p.ExpectHead))
	}
	target := plumbing.NewBranchReferenceName(out.BaseBranch)
	if p.Branch != "" {
		target = plumbing.NewBranchReferenceName(p.Branch)
		exists, err := remoteHasBranch(ctx, repo, o, am, target)
		if err != nil {
			return out, cleanErr(err, o, p.Source)
		}
		if exists {
			return out, fmt.Errorf("%w: %s", ErrBranchExists, p.Branch)
		}
	}
	out.Branch = target.Short()

	wt, err := repo.Worktree()
	if err != nil {
		return out, err
	}
	out.Previous = map[string]string{}
	changed := false
	for name, content := range p.Files {
		clean, err := CleanPath(name)
		if err != nil {
			return out, err
		}
		prev, err := readWorktreeFile(fs, clean)
		if err != nil {
			return out, err
		}
		out.Previous[clean] = prev
		if prev == content {
			continue
		}
		changed = true
		if dir := path.Dir(clean); dir != "." {
			if err := fs.MkdirAll(dir, 0o755); err != nil {
				return out, err
			}
		}
		f, err := fs.OpenFile(clean, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			return out, err
		}
		if _, err := io.WriteString(f, content); err != nil {
			_ = f.Close()
			return out, err
		}
		if err := f.Close(); err != nil {
			return out, err
		}
		if _, err := wt.Add(clean); err != nil {
			return out, err
		}
	}
	if !changed {
		return out, ErrNoChanges
	}
	if p.Check != nil {
		if err := p.Check(out.Previous); err != nil {
			return out, err
		}
	}
	when := p.When
	if when.IsZero() {
		when = time.Now()
	}
	hash, err := wt.Commit(p.Message, &git.CommitOptions{
		Author:    &object.Signature{Name: p.Author.Name, Email: p.Author.Email, When: when},
		Committer: &object.Signature{Name: p.Committer.Name, Email: p.Committer.Email, When: when},
	})
	if err != nil {
		return out, err
	}
	out.Commit = hash.String()
	if p.Branch != "" {
		if err := repo.Storer.SetReference(plumbing.NewHashReference(target, hash)); err != nil {
			return out, err
		}
	}
	spec := gitconfig.RefSpec(target.String() + ":" + target.String())
	err = repo.PushContext(ctx, &git.PushOptions{RemoteName: "origin", Auth: am, RefSpecs: []gitconfig.RefSpec{spec}, ProxyOptions: o.proxyOptions()})
	if err != nil {
		return out, pushErr(err, o, p.Source)
	}
	return out, nil
}

// ErrNotBranch is returned by Branch when the ref is a tag or missing.
var ErrNotBranch = errors.New("the ref is not a branch of the repository")

// Branch resolves the branch a commit would go onto: the configured ref,
// which must be a branch, or the default branch. It returns the branch name
// and its current commit without fetching objects.
func Branch(ctx context.Context, s Source) (name, commit string, err error) {
	am, err := auth(s.Credential)
	if err != nil {
		return "", "", err
	}
	ctx, o, end, err := s.begin(ctx, time.Minute, false)
	if err != nil {
		return "", "", err
	}
	defer end()
	rem := git.NewRemote(memory.NewStorage(), &gitconfig.RemoteConfig{Name: "origin", URLs: []string{s.URL}})
	refs, err := rem.ListContext(ctx, &git.ListOptions{Auth: am, ProxyOptions: o.proxyOptions()})
	if err != nil {
		return "", "", cleanErr(err, o, s)
	}
	byName := map[plumbing.ReferenceName]*plumbing.Reference{}
	for _, r := range refs {
		byName[r.Name()] = r
	}
	want := plumbing.NewBranchReferenceName(s.Ref)
	if s.Ref == "" {
		h := byName[plumbing.HEAD]
		if h == nil || h.Type() != plumbing.SymbolicReference {
			return "", "", errors.New("remote has no default branch")
		}
		want = h.Target()
	}
	r := byName[want]
	if r == nil || !want.IsBranch() {
		return "", "", fmt.Errorf("%w: %s", ErrNotBranch, s.Ref)
	}
	return want.Short(), r.Hash().String(), nil
}

func remoteHasBranch(ctx context.Context, repo *git.Repository, o *op, am transport.AuthMethod, name plumbing.ReferenceName) (bool, error) {
	rem, err := repo.Remote("origin")
	if err != nil {
		return false, err
	}
	refs, err := rem.ListContext(ctx, &git.ListOptions{Auth: am, ProxyOptions: o.proxyOptions()})
	if err != nil {
		return false, err
	}
	for _, r := range refs {
		if r.Name() == name {
			return true, nil
		}
	}
	return false, nil
}

func readWorktreeFile(fs billy.Filesystem, name string) (string, error) {
	f, err := fs.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if err != nil {
		return "", err
	}
	if len(b) > MaxFile {
		return "", fmt.Errorf("%s is larger than %d KiB", name, MaxFile>>10)
	}
	return string(b), nil
}

// pushErr maps refusals of the remote to ErrRejected and hides credentials.
func pushErr(err error, o *op, s Source) error {
	msg := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, git.ErrNonFastForwardUpdate), strings.Contains(msg, "non-fast-forward"):
		return fmt.Errorf("%w", ErrHeadMoved)
	case strings.Contains(msg, "protected"), strings.Contains(msg, "rejected"), strings.Contains(msg, "denied"),
		strings.Contains(msg, "hook declined"), errors.Is(err, transport.ErrAuthorizationFailed):
		return ErrRejected
	}
	return cleanErr(err, o, s)
}

func shortHash(h string) string {
	if len(h) > 8 {
		return h[:8]
	}
	return h
}
