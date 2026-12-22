package gitsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/netguard"
)

// Provider is the hosting software of a repository; its REST API opens
// pull/merge requests and tells about branch protection.
type Provider string

// Supported providers.
const (
	ProviderGitHub Provider = "github"
	ProviderGitLab Provider = "gitlab"
	ProviderGitea  Provider = "gitea" // Gitea and Forgejo (same API)
)

// ValidProvider reports whether p names a supported provider.
func ValidProvider(p Provider) bool {
	return p == ProviderGitHub || p == ProviderGitLab || p == ProviderGitea
}

// RepoRef is a repository location derived from its clone URL.
type RepoRef struct {
	// WebBase is the web address of the host, e.g. https://github.com (with
	// a path prefix for installations below a sub path).
	WebBase string
	Host    string // host name (with port for http(s) URLs)
	// Path is the repository path without .git, e.g. acme/shop-infra or
	// group/subgroup/project.
	Path string
}

// Owner and Name split Path at its last slash.
func (r RepoRef) Owner() string {
	i := strings.LastIndex(r.Path, "/")
	if i < 0 {
		return ""
	}
	return r.Path[:i]
}

// Name is the last segment of Path.
func (r RepoRef) Name() string { return r.Path[strings.LastIndex(r.Path, "/")+1:] }

// Display is host and path, e.g. github.com/acme/shop-infra.
func (r RepoRef) Display() string { return r.Host + "/" + r.Path }

// ParseRepo derives host and path from a clone URL (https://, http://,
// ssh:// or scp-like git@host:path).
func ParseRepo(raw string) (RepoRef, error) {
	raw = strings.TrimSpace(raw)
	var host, p, scheme string
	if !strings.Contains(raw, "://") && strings.Contains(raw, "@") && strings.Contains(raw, ":") {
		_, rest, _ := strings.Cut(raw, "@")
		host, p, _ = strings.Cut(rest, ":")
		scheme = "https"
	} else {
		u, err := url.Parse(raw)
		if err != nil {
			return RepoRef{}, err
		}
		switch u.Scheme {
		case "http", "https":
			host, scheme = u.Host, u.Scheme
		case "ssh":
			host, scheme = u.Hostname(), "https"
		default:
			return RepoRef{}, fmt.Errorf("no web host for %s URLs", u.Scheme)
		}
		p = u.Path
	}
	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	if host == "" || !strings.Contains(p, "/") {
		return RepoRef{}, errors.New("the URL does not name owner and repository")
	}
	return RepoRef{WebBase: scheme + "://" + host, Host: host, Path: p}, nil
}

// DetectProvider guesses the provider from the host name; "" if unknown.
func DetectProvider(host string) Provider {
	h := strings.ToLower(host)
	if i := strings.LastIndex(h, ":"); i >= 0 {
		h = h[:i]
	}
	switch {
	case h == "github.com" || strings.Contains(h, "github"):
		return ProviderGitHub
	case h == "gitlab.com" || strings.Contains(h, "gitlab"):
		return ProviderGitLab
	case h == "codeberg.org" || strings.Contains(h, "gitea") || strings.Contains(h, "forgejo"):
		return ProviderGitea
	}
	return ""
}

// APIBase returns the REST API root of a provider for a repository.
func APIBase(p Provider, r RepoRef) string {
	switch p {
	case ProviderGitHub:
		if strings.EqualFold(r.Host, "github.com") {
			return "https://api.github.com"
		}
		return r.WebBase + "/api/v3"
	case ProviderGitLab:
		return r.WebBase + "/api/v4"
	case ProviderGitea:
		return r.WebBase + "/api/v1"
	}
	return ""
}

// CompareURL is the web page to open a pull/merge request by hand.
func CompareURL(p Provider, r RepoRef, head, base string) string {
	web := r.WebBase + "/" + r.Path
	switch p {
	case ProviderGitHub:
		return web + "/compare/" + base + "..." + head + "?expand=1"
	case ProviderGitLab:
		q := url.Values{}
		q.Set("merge_request[source_branch]", head)
		q.Set("merge_request[target_branch]", base)
		return web + "/-/merge_requests/new?" + q.Encode()
	case ProviderGitea:
		return web + "/compare/" + base + "..." + head
	}
	return ""
}

// ProviderClient talks to the REST API of a provider with a token.
type ProviderClient struct {
	Provider Provider
	Repo     RepoRef
	// Base is the API root (APIBase unless overridden, e.g. in tests).
	Base  string
	Token string
	HTTP  *http.Client
}

// NewProviderClient returns a client for the repository's provider API.
func NewProviderClient(p Provider, r RepoRef, token string, allowPrivate bool) *ProviderClient {
	// No redirects: the token must not follow an answer to another host.
	hc := &http.Client{Timeout: 20 * time.Second, Transport: apiTransport{allowPrivate},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &ProviderClient{Provider: p, Repo: r, Base: APIBase(p, r), Token: token, HTTP: hc}
}

// apiTransport reaches the API under the same rules as Git (guard.go).
type apiTransport struct{ allowPrivate bool }

func (t apiTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return httpGuard.do(r, &op{private: t.allowPrivate})
}

// Access is what the provider says about the token and a branch. Nil
// fields are unknown.
type Access struct {
	CanPush       *bool
	Protected     *bool
	DefaultBranch string
}

// RequestSpec describes a pull/merge request.
type RequestSpec struct {
	Title string
	Body  string
	Head  string // source branch
	Base  string // target branch
	Draft bool
}

// Request is an opened pull/merge request.
type Request struct {
	Number int
	URL    string
}

// APIError is a failed API call.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	switch e.Status {
	case http.StatusUnauthorized:
		return "the provider rejected the token (401)"
	case http.StatusForbidden:
		return "the token lacks the permission (403): " + e.Message
	case http.StatusNotFound:
		return "not found at the provider (404); does the token see the repository?"
	}
	if e.Message != "" {
		return fmt.Sprintf("provider API: %s (%d)", e.Message, e.Status)
	}
	return fmt.Sprintf("provider API answered %d", e.Status)
}

func (c *ProviderClient) do(ctx context.Context, method, p string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+p, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "con10er")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	switch c.Provider {
	case ProviderGitHub:
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		if c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
	case ProviderGitLab:
		if c.Token != "" {
			req.Header.Set("PRIVATE-TOKEN", c.Token)
		}
	case ProviderGitea:
		if c.Token != "" {
			req.Header.Set("Authorization", "token "+c.Token)
		}
	default:
		return errors.New("unknown provider")
	}
	client := c.HTTP
	if client == nil {
		client = NewProviderClient(c.Provider, c.Repo, c.Token, false).HTTP
	}
	res, err := client.Do(req)
	if errors.Is(err, netguard.ErrBlocked) || errors.Is(err, ErrPrivateHost) {
		return ErrPrivateHost
	}
	if err != nil {
		msg := err.Error()
		if c.Token != "" {
			msg = strings.ReplaceAll(msg, c.Token, "********")
		}
		return errors.New(msg)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Message any `json:"message"`
			Error   any `json:"error"`
			Errors  []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(data, &e)
		msg := fmt.Sprint(firstNonNil(e.Message, e.Error, ""))
		for _, x := range e.Errors {
			if x.Message != "" {
				msg += ": " + x.Message
			}
		}
		return &APIError{Status: res.StatusCode, Message: truncate(strings.TrimSpace(msg), 300)}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func firstNonNil(v ...any) any {
	for _, x := range v {
		if x != nil {
			if s, ok := x.(string); ok && s == "" {
				continue
			}
			return x
		}
	}
	return ""
}

func escapeSegments(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

func (c *ProviderClient) repoPath() string {
	if c.Provider == ProviderGitLab {
		return "/projects/" + url.PathEscape(c.Repo.Path)
	}
	return "/repos/" + escapeSegments(c.Repo.Owner()) + "/" + url.PathEscape(c.Repo.Name())
}

// Access asks whether the token may push and whether branch is protected.
func (c *ProviderClient) Access(ctx context.Context, branch string) (Access, error) {
	var out Access
	switch c.Provider {
	case ProviderGitHub, ProviderGitea:
		var repo struct {
			DefaultBranch string `json:"default_branch"`
			Permissions   *struct {
				Push bool `json:"push"`
			} `json:"permissions"`
		}
		if err := c.do(ctx, http.MethodGet, c.repoPath(), nil, &repo); err != nil {
			return out, err
		}
		out.DefaultBranch = repo.DefaultBranch
		if repo.Permissions != nil {
			out.CanPush = &repo.Permissions.Push
		}
		if branch == "" {
			branch = repo.DefaultBranch
		}
		var b struct {
			Protected   bool  `json:"protected"`
			UserCanPush *bool `json:"user_can_push"` // Gitea
		}
		if err := c.do(ctx, http.MethodGet, c.repoPath()+"/branches/"+escapeSegments(branch), nil, &b); err != nil {
			return out, err
		}
		// Gitea tells whether this token may push despite a protection.
		out.Protected = ptrTo(b.Protected && (b.UserCanPush == nil || !*b.UserCanPush))
	case ProviderGitLab:
		var proj struct {
			DefaultBranch string `json:"default_branch"`
			Permissions   struct {
				Project *struct {
					AccessLevel int `json:"access_level"`
				} `json:"project_access"`
				Group *struct {
					AccessLevel int `json:"access_level"`
				} `json:"group_access"`
			} `json:"permissions"`
		}
		if err := c.do(ctx, http.MethodGet, c.repoPath(), nil, &proj); err != nil {
			return out, err
		}
		out.DefaultBranch = proj.DefaultBranch
		level := 0
		if proj.Permissions.Project != nil {
			level = proj.Permissions.Project.AccessLevel
		}
		if proj.Permissions.Group != nil && proj.Permissions.Group.AccessLevel > level {
			level = proj.Permissions.Group.AccessLevel
		}
		out.CanPush = ptrTo(level >= 30) // Developer
		if branch == "" {
			branch = proj.DefaultBranch
		}
		var b struct {
			Protected bool  `json:"protected"`
			CanPush   *bool `json:"can_push"`
		}
		if err := c.do(ctx, http.MethodGet, c.repoPath()+"/repository/branches/"+url.PathEscape(branch), nil, &b); err != nil {
			return out, err
		}
		// A protected branch the token may push to is no obstacle.
		out.Protected = ptrTo(b.Protected && (b.CanPush == nil || !*b.CanPush))
	default:
		return out, errors.New("unknown provider")
	}
	return out, nil
}

// draftTitle marks a request as draft where the API has no flag for it.
func draftTitle(p Provider, title string, draft bool) string {
	if !draft {
		return title
	}
	switch p {
	case ProviderGitLab:
		return "Draft: " + title
	case ProviderGitea:
		return "WIP: " + title
	}
	return title
}

// OpenRequest opens a pull request (GitHub, Gitea/Forgejo) or merge
// request (GitLab).
func (c *ProviderClient) OpenRequest(ctx context.Context, s RequestSpec) (Request, error) {
	title := draftTitle(c.Provider, s.Title, s.Draft)
	switch c.Provider {
	case ProviderGitHub, ProviderGitea:
		body := map[string]any{"title": title, "body": s.Body, "head": s.Head, "base": s.Base}
		if c.Provider == ProviderGitHub && s.Draft {
			body["draft"] = true
		}
		var pr struct {
			Number  int    `json:"number"`
			HTMLURL string `json:"html_url"`
		}
		if err := c.do(ctx, http.MethodPost, c.repoPath()+"/pulls", body, &pr); err != nil {
			return Request{}, err
		}
		return Request{Number: pr.Number, URL: pr.HTMLURL}, nil
	case ProviderGitLab:
		body := map[string]any{"title": title, "description": s.Body, "source_branch": s.Head, "target_branch": s.Base,
			"remove_source_branch": true}
		var mr struct {
			IID    int    `json:"iid"`
			WebURL string `json:"web_url"`
		}
		if err := c.do(ctx, http.MethodPost, c.repoPath()+"/merge_requests", body, &mr); err != nil {
			return Request{}, err
		}
		return Request{Number: mr.IID, URL: mr.WebURL}, nil
	}
	return Request{}, errors.New("unknown provider")
}

func ptrTo[T any](v T) *T { return &v }
