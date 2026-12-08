// Package gitsync fetches Compose files from Git repositories.
//
// Repositories are cloned shallowly into memory per sync: stack repositories
// are small, and nothing has to be cleaned up on disk. Only the configured
// files are read.
package gitsync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage/memory"
	"golang.org/x/crypto/ssh"
)

// Credential authenticates against a repository.
type Credential struct {
	Kind     string // "https" (username + token) or "ssh" (private key)
	Username string
	Secret   string // token/password or PEM private key
	// KnownHostKey optionally pins the SSH host key: one or more lines in
	// authorized_keys format ("ssh-ed25519 AAAA…") or known_hosts format
	// ("host ssh-ed25519 AAAA…"). Any listed key is accepted.
	KnownHostKey string
}

// Source describes what to fetch.
type Source struct {
	URL        string
	Ref        string // branch or tag; empty = default branch
	Path       string // compose file path in the repository
	EnvPath    string // optional .env file path
	Credential *Credential
}

// Result is the fetched content.
type Result struct {
	Commit  string
	Message string
	Author  string
	When    time.Time
	Compose string
	Env     string
}

// MaxFile limits the size of fetched files.
const MaxFile = 512 << 10

// ErrNotFound is returned when the compose file does not exist at the ref.
var ErrNotFound = errors.New("file not found in repository")

// ValidateURL accepts https://, http:// (for local test servers), ssh:// and
// scp-like git@host:path URLs; file:// only when allowFile is set (tests).
func ValidateURL(raw string, allowFile bool) error {
	if strings.HasPrefix(raw, "git@") && strings.Contains(raw, ":") && !strings.Contains(raw, "://") {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	switch u.Scheme {
	case "https", "http", "ssh":
		if u.Host == "" {
			return errors.New("missing host")
		}
		return nil
	case "file":
		if allowFile {
			return nil
		}
	}
	return fmt.Errorf("unsupported URL scheme %q", u.Scheme)
}

// CleanPath normalises a repository-relative path and rejects escapes.
func CleanPath(p string) (string, error) {
	p = strings.TrimPrefix(strings.TrimSpace(p), "/")
	if p == "" {
		return "", errors.New("empty path")
	}
	c := path.Clean(p)
	if c == "." || strings.HasPrefix(c, "../") || c == ".." {
		return "", errors.New("path leaves the repository")
	}
	return c, nil
}

func auth(c *Credential) (transport.AuthMethod, error) {
	if c == nil {
		return nil, nil
	}
	switch c.Kind {
	case "https":
		user := c.Username
		if user == "" {
			user = "git"
		}
		return &githttp.BasicAuth{Username: user, Password: c.Secret}, nil
	case "ssh":
		user := c.Username
		if user == "" {
			user = "git"
		}
		keys, err := gitssh.NewPublicKeys(user, []byte(c.Secret), "")
		if err != nil {
			return nil, fmt.Errorf("ssh key: %w", err)
		}
		if strings.TrimSpace(c.KnownHostKey) != "" {
			cb, err := HostKeyCallback(c.KnownHostKey)
			if err != nil {
				return nil, err
			}
			keys.HostKeyCallback = cb
		} else {
			// Trust on first use is not available without state; accept and
			// rely on the key-authenticated, encrypted channel. Pinning is
			// recommended and offered in the UI.
			keys.HostKeyCallback = ssh.InsecureIgnoreHostKey() //nolint:gosec // documented: pin KnownHostKey
		}
		return keys, nil
	}
	return nil, fmt.Errorf("unknown credential kind %q", c.Kind)
}

// Fetch clones the ref shallowly and reads the configured files.
func Fetch(ctx context.Context, s Source) (Result, error) {
	am, err := auth(s.Credential)
	if err != nil {
		return Result{}, err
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
		return Result{}, cleanErr(err, s)
	}
	head, err := repo.Head()
	if err != nil {
		return Result{}, err
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return Result{}, err
	}
	res := Result{Commit: head.Hash().String(), Message: firstLine(commit.Message), Author: commit.Author.Name, When: commit.Author.When}
	if res.Compose, err = readFile(commit, s.Path); err != nil {
		return Result{}, err
	}
	if s.EnvPath != "" {
		if res.Env, err = readFile(commit, s.EnvPath); err != nil {
			return Result{}, err
		}
	}
	return res, nil
}

func readFile(c *object.Commit, p string) (string, error) {
	clean, err := CleanPath(p)
	if err != nil {
		return "", err
	}
	f, err := c.File(clean)
	if errors.Is(err, object.ErrFileNotFound) {
		return "", fmt.Errorf("%w: %s", ErrNotFound, clean)
	}
	if err != nil {
		return "", err
	}
	if f.Size > MaxFile {
		return "", fmt.Errorf("%s is larger than %d KiB", clean, MaxFile>>10)
	}
	r, err := f.Reader()
	if err != nil {
		return "", err
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(io.LimitReader(r, MaxFile+1))
	return string(b), err
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// cleanErr removes credentials that go-git may echo in URLs.
func cleanErr(err error, s Source) error {
	msg := err.Error()
	if s.Credential != nil && len(s.Credential.Secret) >= 4 {
		msg = strings.ReplaceAll(msg, s.Credential.Secret, "********")
	}
	switch {
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
		return errors.New("authentication failed")
	case errors.Is(err, transport.ErrRepositoryNotFound):
		return errors.New("repository not found")
	}
	return errors.New(msg)
}
