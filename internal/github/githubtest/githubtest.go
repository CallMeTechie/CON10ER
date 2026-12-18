// Package githubtest is a small in-memory imitation of the GitHub REST API
// for tests: repositories with branches and files, refs, contents, pull
// requests and checks. It never talks to GitHub.
package githubtest

import (
	"crypto/sha1" //nolint:gosec // blob ids of the fake, not security relevant
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Repo is a repository of the fake.
type Repo struct {
	Owner, Name   string
	DefaultBranch string
	Private       bool
	// Files per branch: path → content.
	Files map[string]map[string]string
	// Heads per branch: commit id.
	Heads map[string]string
}

// Write records a commit the fake received.
type Write struct {
	Repo, Branch, Path, Message, Content string
}

// Pull is a pull request of the fake.
type Pull struct {
	Repo         string
	Number       int
	Title, Body  string
	Head, Base   string
	ChangedFiles int
}

// Server is the fake API. Token is the only accepted token. Requests is
// the number of requests served.
type Server struct {
	*httptest.Server
	Token string
	// Checks is returned for every commit (pending, success, failure; "" = none).
	Checks string
	// LeakToken makes errors repeat the Authorization header (to test that
	// clients filter it).
	LeakToken bool

	mu       sync.Mutex
	repos    map[string]*Repo
	writes   []Write
	pulls    []Pull
	requests int
	seq      int
}

// New starts a fake with the given token.
func New(token string) *Server {
	s := &Server{Token: token, repos: map[string]*Repo{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// AddRepo adds a repository whose default branch holds files.
func (s *Server) AddRepo(full, defaultBranch string, files map[string]string) {
	owner, name, _ := strings.Cut(full, "/")
	s.mu.Lock()
	defer s.mu.Unlock()
	fs := map[string]string{}
	for k, v := range files {
		fs[k] = v
	}
	s.seq++
	s.repos[strings.ToLower(full)] = &Repo{Owner: owner, Name: name, DefaultBranch: defaultBranch, Private: true,
		Files: map[string]map[string]string{defaultBranch: fs}, Heads: map[string]string{defaultBranch: commitID(full, s.seq)}}
}

// Writes returns the commits received so far.
func (s *Server) Writes() []Write {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Write(nil), s.writes...)
}

// Pulls returns the pull requests opened so far.
func (s *Server) Pulls() []Pull {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Pull(nil), s.pulls...)
}

// Branches returns the branches of a repository.
func (s *Server) Branches(full string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.repos[strings.ToLower(full)]
	if r == nil {
		return nil
	}
	var out []string
	for b := range r.Heads {
		out = append(out, b)
	}
	sort.Strings(out)
	return out
}

// File returns a file on a branch.
func (s *Server) File(full, branch, path string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.repos[strings.ToLower(full)]
	if r == nil || r.Files[branch] == nil {
		return "", false
	}
	c, ok := r.Files[branch][path]
	return c, ok
}

// Requests returns how many requests the fake served.
func (s *Server) Requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

func commitID(seed string, n int) string {
	sum := sha1.Sum([]byte(seed + "/" + strconv.Itoa(n))) //nolint:gosec // fake ids
	return hex.EncodeToString(sum[:])
}

func blobID(content string) string {
	sum := sha1.Sum([]byte("blob " + strconv.Itoa(len(content)) + "\x00" + content)) //nolint:gosec // like git
	return hex.EncodeToString(sum[:])
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, code int, msg string) {
	if s.LeakToken {
		msg += " (header: " + r.Header.Get("Authorization") + ")"
	}
	writeJSON(w, code, map[string]any{"message": msg, "documentation_url": "https://docs.github.com/rest"})
}

func (s *Server) repoJSON(r *Repo) map[string]any {
	full := r.Owner + "/" + r.Name
	return map[string]any{"full_name": full, "name": r.Name, "private": r.Private, "archived": false,
		"default_branch": r.DefaultBranch, "html_url": "https://github.com/" + full, "description": "Fake " + r.Name,
		"pushed_at": time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), "permissions": map[string]bool{"push": true, "admin": false}}
}

func (s *Server) serve(w http.ResponseWriter, req *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	if req.Header.Get("Authorization") != "Bearer "+s.Token {
		s.fail(w, req, http.StatusUnauthorized, "Bad credentials")
		return
	}
	path := strings.TrimPrefix(req.URL.EscapedPath(), "/api/v3")
	if path == "/user/repos" && req.Method == http.MethodGet {
		keys := make([]string, 0, len(s.repos))
		for k := range s.repos {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := []map[string]any{}
		for _, k := range keys {
			out = append(out, s.repoJSON(s.repos[k]))
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	parts := strings.Split(strings.TrimPrefix(path, "/repos/"), "/")
	if !strings.HasPrefix(path, "/repos/") || len(parts) < 2 {
		s.fail(w, req, http.StatusNotFound, "Not Found")
		return
	}
	r := s.repos[strings.ToLower(parts[0]+"/"+parts[1])]
	if r == nil {
		s.fail(w, req, http.StatusNotFound, "Not Found")
		return
	}
	full := r.Owner + "/" + r.Name
	rest := parts[2:]
	unesc := func(p []string) string {
		out := make([]string, len(p))
		for i, x := range p {
			out[i] = strings.ReplaceAll(x, "%2F", "/")
		}
		return strings.Join(out, "/")
	}
	switch {
	case len(rest) == 0 && req.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.repoJSON(r))
	case len(rest) == 1 && rest[0] == "branches":
		names := make([]string, 0, len(r.Heads))
		for b := range r.Heads {
			names = append(names, b)
		}
		sort.Strings(names)
		out := []map[string]any{}
		for _, b := range names {
			out = append(out, map[string]any{"name": b, "protected": b == r.DefaultBranch, "commit": map[string]string{"sha": r.Heads[b]}})
		}
		writeJSON(w, http.StatusOK, out)
	case len(rest) >= 2 && rest[0] == "contents" && req.Method == http.MethodGet:
		p := unesc(rest[1:])
		ref := req.URL.Query().Get("ref")
		if ref == "" {
			ref = r.DefaultBranch
		}
		files, ok := r.Files[ref]
		if !ok {
			s.fail(w, req, http.StatusNotFound, "No commit found for the ref "+ref)
			return
		}
		c, ok := files[p]
		if !ok {
			s.fail(w, req, http.StatusNotFound, "Not Found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"type": "file", "path": p, "sha": blobID(c), "size": len(c), "encoding": "base64",
			"content": base64.StdEncoding.EncodeToString([]byte(c)), "html_url": "https://github.com/" + full + "/blob/" + ref + "/" + p})
	case len(rest) >= 2 && rest[0] == "contents" && req.Method == http.MethodPut:
		p := unesc(rest[1:])
		var body struct {
			Message, Content, Branch, SHA string
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			s.fail(w, req, http.StatusBadRequest, "Problems parsing JSON")
			return
		}
		files, ok := r.Files[body.Branch]
		if !ok {
			s.fail(w, req, http.StatusNotFound, "Branch "+body.Branch+" not found")
			return
		}
		cur, exists := files[p]
		if exists && body.SHA != blobID(cur) {
			s.fail(w, req, http.StatusConflict, p+" does not match "+body.SHA)
			return
		}
		if !exists && body.SHA != "" {
			s.fail(w, req, http.StatusUnprocessableEntity, "sha wasn't supplied")
			return
		}
		data, err := base64.StdEncoding.DecodeString(body.Content)
		if err != nil {
			s.fail(w, req, http.StatusUnprocessableEntity, "content is not valid Base64")
			return
		}
		files[p] = string(data)
		s.seq++
		r.Heads[body.Branch] = commitID(full, s.seq)
		s.writes = append(s.writes, Write{Repo: full, Branch: body.Branch, Path: p, Message: body.Message, Content: string(data)})
		writeJSON(w, http.StatusOK, map[string]any{"content": map[string]any{"path": p, "sha": blobID(string(data))},
			"commit": map[string]any{"sha": r.Heads[body.Branch]}})
	case len(rest) >= 4 && rest[0] == "git" && rest[1] == "ref" && rest[2] == "heads":
		b := unesc(rest[3:])
		sha, ok := r.Heads[b]
		if !ok {
			s.fail(w, req, http.StatusNotFound, "Not Found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ref": "refs/heads/" + b, "object": map[string]string{"sha": sha, "type": "commit"}})
	case len(rest) == 2 && rest[0] == "git" && rest[1] == "refs" && req.Method == http.MethodPost:
		var body struct{ Ref, SHA string }
		_ = json.NewDecoder(req.Body).Decode(&body)
		b := strings.TrimPrefix(body.Ref, "refs/heads/")
		if _, ok := r.Heads[b]; ok {
			s.fail(w, req, http.StatusUnprocessableEntity, "Reference already exists")
			return
		}
		var from string
		for name, sha := range r.Heads {
			if sha == body.SHA {
				from = name
			}
		}
		if from == "" {
			s.fail(w, req, http.StatusUnprocessableEntity, "Object does not exist")
			return
		}
		copied := map[string]string{}
		for k, v := range r.Files[from] {
			copied[k] = v
		}
		r.Files[b], r.Heads[b] = copied, body.SHA
		writeJSON(w, http.StatusCreated, map[string]any{"ref": body.Ref, "object": map[string]string{"sha": body.SHA}})
	case len(rest) == 1 && rest[0] == "pulls" && req.Method == http.MethodPost:
		var body struct{ Title, Body, Head, Base string }
		_ = json.NewDecoder(req.Body).Decode(&body)
		if _, ok := r.Heads[body.Head]; !ok {
			s.fail(w, req, http.StatusUnprocessableEntity, "Validation Failed")
			return
		}
		changed := 0
		for p, c := range r.Files[body.Head] {
			if r.Files[body.Base][p] != c {
				changed++
			}
		}
		pr := Pull{Repo: full, Number: 11 + len(s.pulls) + 1, Title: body.Title, Body: body.Body, Head: body.Head, Base: body.Base, ChangedFiles: changed}
		s.pulls = append(s.pulls, pr)
		writeJSON(w, http.StatusCreated, s.pullJSON(r, pr))
	case len(rest) == 2 && rest[0] == "pulls" && req.Method == http.MethodGet:
		n, _ := strconv.Atoi(rest[1])
		for _, pr := range s.pulls {
			if pr.Repo == full && pr.Number == n {
				writeJSON(w, http.StatusOK, s.pullJSON(r, pr))
				return
			}
		}
		s.fail(w, req, http.StatusNotFound, "Not Found")
	case len(rest) == 3 && rest[0] == "commits" && rest[2] == "status":
		st := []map[string]string{}
		state := "pending"
		if s.Checks != "" {
			state = s.Checks
			st = append(st, map[string]string{"context": "ci", "state": s.Checks})
		}
		writeJSON(w, http.StatusOK, map[string]any{"state": state, "total_count": len(st), "statuses": st})
	case len(rest) == 3 && rest[0] == "commits" && rest[2] == "check-runs":
		writeJSON(w, http.StatusOK, map[string]any{"total_count": 0, "check_runs": []any{}})
	default:
		s.fail(w, req, http.StatusNotFound, fmt.Sprintf("Not Found: %s %s", req.Method, path))
	}
}

func (s *Server) pullJSON(r *Repo, pr Pull) map[string]any {
	full := r.Owner + "/" + r.Name
	return map[string]any{"number": pr.Number, "title": pr.Title, "state": "open", "merged": false, "draft": false,
		"html_url": "https://github.com/" + full + "/pull/" + strconv.Itoa(pr.Number), "changed_files": pr.ChangedFiles,
		"head": map[string]string{"ref": pr.Head, "sha": r.Heads[pr.Head]}, "base": map[string]string{"ref": pr.Base}}
}
