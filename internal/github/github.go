// Package github is a small client of the GitHub REST API for the tools of
// the assistant (read repositories and files, open pull requests).
//
// The token comes from the Tresor and is only set on the request header; it
// never appears in errors: messages of GitHub are shortened and any copy of
// the token in them is replaced.
package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultBaseURL is the API of github.com.
const DefaultBaseURL = "https://api.github.com"

// MaxFileSize bounds the files the client reads and writes (1 MiB).
const MaxFileSize = 1 << 20

// Client calls the GitHub REST API with one token.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// APIError is an error answer of GitHub (message without the token).
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("GitHub antwortet mit HTTP %d", e.Status)
	}
	return fmt.Sprintf("GitHub antwortet mit HTTP %d: %s", e.Status, e.Message)
}

// IsNotFound reports whether err is a 404 of GitHub.
func IsNotFound(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

var namePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)

// SplitRepo checks "owner/name" and returns both parts.
func SplitRepo(full string) (string, string, error) {
	full = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(full), "https://github.com/"), ".git"))
	owner, name, ok := strings.Cut(full, "/")
	if !ok || !namePattern.MatchString(owner) || !namePattern.MatchString(name) || strings.Trim(name, ".") == "" || strings.Trim(owner, ".") == "" {
		return "", "", fmt.Errorf("erwartet wird Besitzer/Name, z. B. CallMeTechie/con10er-shop (nicht %q)", full)
	}
	return owner, name, nil
}

// ValidBranch reports whether name is a usable branch name.
func ValidBranch(name string) bool {
	if name == "" || len(name) > 200 || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") ||
		strings.HasSuffix(name, ".lock") || strings.Contains(name, "..") || strings.Contains(name, "//") ||
		strings.Contains(name, "@{") || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		if r < 0x21 || r == 0x7f || strings.ContainsRune("~^:?*[\\", r) {
			return false
		}
	}
	return true
}

// CleanPath checks a file path in a repository and returns it without
// leading slash.
func CleanPath(p string) (string, error) {
	p = strings.TrimPrefix(strings.TrimSpace(p), "/")
	if p == "" || len(p) > 1000 || strings.Contains(p, "\x00") || strings.Contains(p, "\\") {
		return "", fmt.Errorf("ungültiger Pfad %q", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("ungültiger Pfad %q", p)
		}
	}
	return p, nil
}

func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

func (c *Client) base() string {
	b := strings.TrimRight(c.BaseURL, "/")
	if b == "" {
		b = DefaultBaseURL
	}
	return b
}

// Host returns the host:port the client talks to (for the target check of
// the Tresor).
func (c *Client) Host() string {
	u, err := url.Parse(c.base())
	if err != nil {
		return ""
	}
	return u.Host
}

// Scrub removes the token from s and shortens it (for logs and errors).
func (c *Client) Scrub(s string) string { return c.scrub(s) }

func (c *Client) scrub(s string) string {
	if c.Token != "" {
		s = strings.ReplaceAll(s, c.Token, "[REDACTED]")
	}
	if utf8.RuneCountInString(s) > 300 {
		s = string([]rune(s)[:300]) + "…"
	}
	return strings.Join(strings.Fields(s), " ")
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base()+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "CON10ER")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		// Transport errors name the URL, never the header.
		return fmt.Errorf("GitHub nicht erreichbar: %s", c.scrub(err.Error()))
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4*MaxFileSize))
	if err != nil {
		return fmt.Errorf("GitHub-Antwort unvollständig: %s", c.scrub(err.Error()))
	}
	if res.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
			Errors  []struct {
				Message string `json:"message"`
				Code    string `json:"code"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(data, &e)
		msg := e.Message
		for _, d := range e.Errors {
			if d.Message != "" {
				msg += " – " + d.Message
			} else if d.Code != "" {
				msg += " – " + d.Code
			}
		}
		return &APIError{Status: res.StatusCode, Message: c.scrub(msg)}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("GitHub-Antwort nicht lesbar: %s", c.scrub(err.Error()))
	}
	return nil
}

// Repo is a repository.
type Repo struct {
	FullName      string    `json:"full_name"`
	Description   string    `json:"description"`
	Private       bool      `json:"private"`
	Archived      bool      `json:"archived"`
	DefaultBranch string    `json:"default_branch"`
	HTMLURL       string    `json:"html_url"`
	PushedAt      time.Time `json:"pushed_at"`
	Permissions   *struct {
		Push  bool `json:"push"`
		Admin bool `json:"admin"`
	} `json:"permissions,omitempty"`
}

// Repos lists the repositories the token sees (at most 100, newest first).
func (c *Client) Repos(ctx context.Context) ([]Repo, error) {
	var out []Repo
	err := c.do(ctx, http.MethodGet, "/user/repos?per_page=100&sort=updated", nil, &out)
	return out, err
}

// Repo returns one repository.
func (c *Client) Repo(ctx context.Context, owner, name string) (Repo, error) {
	var out Repo
	err := c.do(ctx, http.MethodGet, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name), nil, &out)
	return out, err
}

// Branch is a branch with its head commit.
type Branch struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
	Commit    struct {
		SHA string `json:"sha"`
	} `json:"commit"`
}

// Branches lists the branches of a repository (at most 100).
func (c *Client) Branches(ctx context.Context, owner, name string) ([]Branch, error) {
	var out []Branch
	err := c.do(ctx, http.MethodGet, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/branches?per_page=100", nil, &out)
	return out, err
}

// File is a file of a repository at a ref.
type File struct {
	Path    string
	SHA     string
	Size    int
	Content []byte
	HTMLURL string
}

// File reads a file at ref ("" = default branch).
func (c *Client) File(ctx context.Context, owner, name, path, ref string) (File, error) {
	p := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/contents/" + escapePath(path)
	if ref != "" {
		p += "?ref=" + url.QueryEscape(ref)
	}
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, p, nil, &raw); err != nil {
		return File{}, err
	}
	if len(raw) > 0 && raw[0] == '[' {
		return File{}, fmt.Errorf("%s ist ein Verzeichnis", path)
	}
	var f struct {
		Type     string `json:"type"`
		Path     string `json:"path"`
		SHA      string `json:"sha"`
		Size     int    `json:"size"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
		HTMLURL  string `json:"html_url"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return File{}, fmt.Errorf("GitHub-Antwort nicht lesbar: %s", c.scrub(err.Error()))
	}
	if f.Type != "file" {
		return File{}, fmt.Errorf("%s ist keine Datei (%s)", path, f.Type)
	}
	if f.Size > MaxFileSize {
		return File{}, fmt.Errorf("%s ist zu groß (%d Bytes, höchstens %d)", path, f.Size, MaxFileSize)
	}
	if f.Encoding != "base64" {
		return File{}, fmt.Errorf("%s: unbekannte Kodierung %q", path, f.Encoding)
	}
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	if err != nil {
		return File{}, fmt.Errorf("%s: Inhalt nicht lesbar", path)
	}
	return File{Path: f.Path, SHA: f.SHA, Size: f.Size, Content: b, HTMLURL: f.HTMLURL}, nil
}

// BranchSHA returns the head commit of a branch.
func (c *Client) BranchSHA(ctx context.Context, owner, name, branch string) (string, error) {
	var out struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	err := c.do(ctx, http.MethodGet, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/git/ref/heads/"+escapePath(branch), nil, &out)
	return out.Object.SHA, err
}

// CreateBranch creates branch at sha. It fails when the branch exists.
func (c *Client) CreateBranch(ctx context.Context, owner, name, branch, sha string) error {
	return c.do(ctx, http.MethodPost, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/git/refs",
		map[string]string{"ref": "refs/heads/" + branch, "sha": sha}, nil)
}

// PutFile commits content to path on branch (sha = blob of the file it
// replaces, "" for a new file) and returns the commit.
func (c *Client) PutFile(ctx context.Context, owner, name, path, branch, message string, content []byte, sha string) (string, error) {
	if len(content) > MaxFileSize {
		return "", fmt.Errorf("%s ist zu groß (%d Bytes, höchstens %d)", path, len(content), MaxFileSize)
	}
	body := map[string]string{"message": message, "content": base64.StdEncoding.EncodeToString(content), "branch": branch}
	if sha != "" {
		body["sha"] = sha
	}
	var out struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	err := c.do(ctx, http.MethodPut, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/contents/"+escapePath(path), body, &out)
	return out.Commit.SHA, err
}

// Pull is a pull request.
type Pull struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Merged  bool   `json:"merged"`
	Draft   bool   `json:"draft"`
	HTMLURL string `json:"html_url"`
	Head    struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	ChangedFiles int `json:"changed_files"`
}

// CreatePull opens a pull request from head into base.
func (c *Client) CreatePull(ctx context.Context, owner, name, title, body, head, base string) (Pull, error) {
	var out Pull
	err := c.do(ctx, http.MethodPost, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/pulls",
		map[string]any{"title": title, "body": body, "head": head, "base": base}, &out)
	return out, err
}

// Pull returns a pull request.
func (c *Client) Pull(ctx context.Context, owner, name string, number int) (Pull, error) {
	var out Pull
	err := c.do(ctx, http.MethodGet, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/pulls/"+strconv.Itoa(number), nil, &out)
	return out, err
}

// Checks summarises the checks of a commit: none, pending, success or
// failure (commit statuses and check runs together).
func (c *Client) Checks(ctx context.Context, owner, name, sha string) (string, error) {
	base := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/commits/" + url.PathEscape(sha)
	var st struct {
		State      string            `json:"state"`
		TotalCount int               `json:"total_count"`
		Statuses   []json.RawMessage `json:"statuses"`
	}
	if err := c.do(ctx, http.MethodGet, base+"/status", nil, &st); err != nil {
		return "", err
	}
	var runs struct {
		TotalCount int `json:"total_count"`
		CheckRuns  []struct {
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"check_runs"`
	}
	if err := c.do(ctx, http.MethodGet, base+"/check-runs?per_page=100", nil, &runs); err != nil && !IsNotFound(err) {
		return "", err
	}
	state := "none"
	if len(st.Statuses) > 0 {
		state = st.State
	}
	for _, r := range runs.CheckRuns {
		switch {
		case r.Status != "completed":
			if state != "failure" {
				state = "pending"
			}
		case r.Conclusion == "failure" || r.Conclusion == "timed_out" || r.Conclusion == "cancelled" || r.Conclusion == "action_required":
			state = "failure"
		case state == "none":
			state = "success"
		}
	}
	return state, nil
}
