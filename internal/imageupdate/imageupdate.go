// Package imageupdate checks whether a newer image is available for a tag
// by comparing the digest a registry reports for the tag with the repo
// digests of the local image.
//
// It speaks the OCI distribution API directly: a HEAD request on
// /v2/<name>/manifests/<tag> returns the Docker-Content-Digest header, which
// for multi-platform images is the digest of the index (manifest list) —
// the same digest Docker records in RepoDigests when it pulls by tag. HEAD
// requests do not count against Docker Hub's pull rate limit.
//
// Registries that require authentication answer 401 with a
// WWW-Authenticate challenge. Bearer challenges are answered by fetching a
// token from the given realm (anonymously or with the credentials), Basic
// challenges by sending the credentials directly.
package imageupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/distribution/reference"
)

// Accept lists the manifest media types requested from registries.
var Accept = []string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.docker.distribution.manifest.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
}

// Errors of a check.
var (
	ErrNotFound     = errors.New("image tag not found in registry")
	ErrUnauthorized = errors.New("registry denied access")
)

// RegistryError is returned for unexpected registry responses.
type RegistryError struct {
	StatusCode int
	Body       string
}

func (e *RegistryError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("registry returned HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("registry returned HTTP %d: %s", e.StatusCode, e.Body)
}

// Credentials for a registry. Password may be an access token.
type Credentials struct {
	Username string
	Password string
}

// Reference is a parsed, normalized image reference.
type Reference struct {
	Registry   string // "docker.io" for Docker Hub
	Repository string // "library/nginx"
	Tag        string // "latest" if none was given
	Digest     string // set if the reference is pinned by digest
}

// dockerHub is the API host behind the docker.io name.
const dockerHub = "registry-1.docker.io"

// ParseReference parses an image reference the way Docker does: "nginx"
// becomes docker.io/library/nginx:latest, "ghcr.io/o/app:1" and
// "registry.local:5000/app" keep their registry.
func ParseReference(s string) (Reference, error) {
	named, err := reference.ParseNormalizedNamed(strings.TrimSpace(s))
	if err != nil {
		return Reference{}, fmt.Errorf("invalid image reference %q: %w", s, err)
	}
	r := Reference{Registry: canonicalRegistry(reference.Domain(named)), Repository: reference.Path(named)}
	if d, ok := named.(reference.Digested); ok {
		r.Digest = d.Digest().String()
	}
	if t, ok := named.(reference.Tagged); ok {
		r.Tag = t.Tag()
	}
	if r.Tag == "" && r.Digest == "" {
		r.Tag = "latest"
	}
	return r, nil
}

// canonicalRegistry maps the aliases of Docker Hub to docker.io.
func canonicalRegistry(domain string) string {
	switch strings.ToLower(domain) {
	case "docker.io", "index.docker.io", dockerHub:
		return "docker.io"
	}
	return domain
}

// Name returns registry/repository, e.g. docker.io/library/nginx.
func (r Reference) Name() string { return r.Registry + "/" + r.Repository }

// APIHost returns the host serving the registry API (registry-1.docker.io
// for Docker Hub).
func (r Reference) APIHost() string {
	if r.Registry == "docker.io" {
		return dockerHub
	}
	return r.Registry
}

// String renders the full normalized reference.
func (r Reference) String() string {
	s := r.Name()
	if r.Tag != "" {
		s += ":" + r.Tag
	}
	if r.Digest != "" {
		s += "@" + r.Digest
	}
	return s
}

// Status of a check.
type Status string

// Check outcomes.
const (
	StatusUpToDate        Status = "up-to-date"
	StatusUpdateAvailable Status = "update-available"
	StatusPinned          Status = "pinned"  // reference contains a digest; nothing to check
	StatusUnknown         Status = "unknown" // no local digest for this repository (e.g. built locally)
)

// Result of a check.
type Result struct {
	Reference    string    `json:"reference"` // normalized
	Status       Status    `json:"status"`
	UpToDate     bool      `json:"upToDate"`
	RemoteDigest string    `json:"remoteDigest,omitempty"`
	MediaType    string    `json:"mediaType,omitempty"`
	LocalDigests []string  `json:"localDigests,omitempty"` // digests of this repository found locally
	CheckedAt    time.Time `json:"checkedAt"`
}

// Checker performs checks. The zero value is not usable; set Client.
type Checker struct {
	// Client performs all requests, including token requests to the realm
	// a registry names. The server passes a netguard client.
	Client *http.Client
	// PlainHTTP reports whether a registry host is reached over http
	// instead of https. nil: always https.
	PlainHTTP func(host string) bool
	// UserAgent for requests. Default "con10er".
	UserAgent string
	// Now for Result.CheckedAt. Default time.Now.
	Now func() time.Time
}

// Check compares the registry digest of ref with localRepoDigests (the
// RepoDigests of the local image, e.g. "nginx@sha256:…"). creds may be nil.
func Check(ctx context.Context, client *http.Client, ref string, localRepoDigests []string, creds *Credentials) (Result, error) {
	return (&Checker{Client: client}).Check(ctx, ref, localRepoDigests, creds)
}

// LocalDigests returns the digests in repoDigests that belong to the
// repository of r. Entries that cannot be parsed are ignored.
func LocalDigests(r Reference, repoDigests []string) []string {
	var out []string
	for _, rd := range repoDigests {
		named, err := reference.ParseNormalizedNamed(rd)
		if err != nil {
			continue
		}
		c, ok := named.(reference.Canonical)
		if !ok {
			continue
		}
		if canonicalRegistry(reference.Domain(named)) == r.Registry && reference.Path(named) == r.Repository {
			d := c.Digest().String()
			if !contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// Check compares the registry digest of ref with localRepoDigests.
func (c *Checker) Check(ctx context.Context, ref string, localRepoDigests []string, creds *Credentials) (Result, error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	r, err := ParseReference(ref)
	if err != nil {
		return Result{}, err
	}
	res := Result{Reference: r.String(), LocalDigests: LocalDigests(r, localRepoDigests), CheckedAt: now().UTC()}
	if r.Digest != "" {
		res.Status, res.UpToDate, res.RemoteDigest = StatusPinned, true, r.Digest
		return res, nil
	}
	digest, mediaType, err := c.remoteDigest(ctx, r, creds)
	if err != nil {
		return res, err
	}
	res.RemoteDigest, res.MediaType = digest, mediaType
	switch {
	case len(res.LocalDigests) == 0:
		res.Status = StatusUnknown
	case contains(res.LocalDigests, digest):
		res.Status, res.UpToDate = StatusUpToDate, true
	default:
		res.Status = StatusUpdateAvailable
	}
	return res, nil
}

var digestRE = regexp.MustCompile(`^sha256:[a-f0-9]{64}$|^sha512:[a-f0-9]{128}$`)

const maxManifest = 4 << 20

// remoteDigest fetches the digest of r's tag.
func (c *Checker) remoteDigest(ctx context.Context, r Reference, creds *Credentials) (digest, mediaType string, err error) {
	scheme := "https"
	if c.PlainHTTP != nil && c.PlainHTTP(r.APIHost()) {
		scheme = "http"
	}
	target := (&url.URL{Scheme: scheme, Host: r.APIHost(), Path: "/v2/" + r.Repository + "/manifests/" + r.Tag}).String()
	s := &session{c: c, scheme: scheme, scope: "repository:" + r.Repository + ":pull", creds: creds}

	resp, err := s.do(ctx, http.MethodHead, target)
	if err != nil {
		return "", "", err
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		if d := resp.Header.Get("Docker-Content-Digest"); d != "" {
			if !digestRE.MatchString(d) {
				return "", "", fmt.Errorf("registry sent invalid digest %q", truncate(d, 80))
			}
			return d, mediaTypeOf(resp), nil
		}
	} else if resp.StatusCode != http.StatusMethodNotAllowed {
		return "", "", statusError(resp)
	}

	// No digest header (or HEAD unsupported): fetch the manifest and hash it.
	resp, err = s.do(ctx, http.MethodGet, target)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", "", statusError(resp)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifest+1))
	if err != nil {
		return "", "", fmt.Errorf("read manifest: %w", err)
	}
	if len(body) > maxManifest {
		return "", "", errors.New("manifest too large")
	}
	sum := sha256.Sum256(body)
	computed := "sha256:" + hex.EncodeToString(sum[:])
	if d := resp.Header.Get("Docker-Content-Digest"); d != "" && strings.HasPrefix(d, "sha256:") && d != computed {
		return "", "", fmt.Errorf("manifest digest mismatch: header %s, content %s", d, computed)
	}
	return computed, mediaTypeOf(resp), nil
}

func mediaTypeOf(resp *http.Response) string {
	mt, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	return strings.TrimSpace(mt)
}

func statusError(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w (HTTP %d)", ErrUnauthorized, resp.StatusCode)
	}
	var body string
	if resp.Body != nil {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		body = truncate(strings.TrimSpace(string(b)), 200)
	}
	return &RegistryError{StatusCode: resp.StatusCode, Body: body}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// session holds the authorization of one check.
type session struct {
	c      *Checker
	scheme string
	scope  string
	creds  *Credentials
	auth   string // Authorization header value once known
}

func (s *session) newRequest(ctx context.Context, method, target string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", strings.Join(Accept, ", "))
	ua := s.c.UserAgent
	if ua == "" {
		ua = "con10er"
	}
	req.Header.Set("User-Agent", ua)
	return req, nil
}

// do sends a request, answering one authentication challenge if needed.
func (s *session) do(ctx context.Context, method, target string) (*http.Response, error) {
	send := func() (*http.Response, error) {
		req, err := s.newRequest(ctx, method, target)
		if err != nil {
			return nil, err
		}
		if s.auth != "" {
			req.Header.Set("Authorization", s.auth)
		}
		return s.c.Client.Do(req)
	}
	resp, err := send()
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized || s.auth != "" {
		return resp, nil
	}
	challenge := resp.Header.Get("WWW-Authenticate")
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if err := s.authorize(ctx, challenge); err != nil {
		return nil, err
	}
	return send()
}

// authorize answers a WWW-Authenticate challenge.
func (s *session) authorize(ctx context.Context, header string) error {
	scheme, params := parseChallenge(header)
	switch strings.ToLower(scheme) {
	case "bearer":
		tok, err := s.fetchToken(ctx, params)
		if err != nil {
			return err
		}
		s.auth = "Bearer " + tok
		return nil
	case "basic":
		if s.creds == nil {
			return fmt.Errorf("%w: credentials required", ErrUnauthorized)
		}
		if s.scheme != "https" {
			return errors.New("refusing to send credentials over plain HTTP")
		}
		req := &http.Request{Header: http.Header{}}
		req.SetBasicAuth(s.creds.Username, s.creds.Password)
		s.auth = req.Header.Get("Authorization")
		return nil
	}
	return fmt.Errorf("%w: unsupported authentication challenge %q", ErrUnauthorized, truncate(scheme, 20))
}

func (s *session) fetchToken(ctx context.Context, params map[string]string) (string, error) {
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Host == "" || (realm.Scheme != "https" && realm.Scheme != "http") {
		return "", errors.New("registry sent an invalid token realm")
	}
	if realm.Scheme == "http" && s.scheme == "https" {
		return "", errors.New("registry token realm must use https")
	}
	q := realm.Query()
	if svc := params["service"]; svc != "" {
		q.Set("service", svc)
	}
	scope := params["scope"]
	if scope == "" {
		scope = s.scope
	}
	if scope != "" {
		q.Set("scope", scope)
	}
	realm.RawQuery = q.Encode()

	req, err := s.newRequest(ctx, http.MethodGet, realm.String())
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	if s.creds != nil {
		req.SetBasicAuth(s.creds.Username, s.creds.Password)
	}
	resp, err := s.c.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return "", fmt.Errorf("%w: token request rejected (HTTP %d)", ErrUnauthorized, resp.StatusCode)
		}
		return "", fmt.Errorf("token request: %w", statusError(resp))
	}
	var tr struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tr); err != nil {
		return "", fmt.Errorf("token response: %w", err)
	}
	tok := tr.Token
	if tok == "" {
		tok = tr.AccessToken
	}
	if tok == "" || strings.ContainsAny(tok, "\r\n ") {
		return "", errors.New("token response without a usable token")
	}
	return tok, nil
}

// parseChallenge parses `Scheme k1="v1", k2=v2`. Quoted values may contain
// commas and backslash escapes.
func parseChallenge(h string) (scheme string, params map[string]string) {
	h = strings.TrimSpace(h)
	scheme, rest, _ := strings.Cut(h, " ")
	params = map[string]string{}
	for {
		rest = strings.TrimLeft(rest, " ,\t")
		if rest == "" {
			return scheme, params
		}
		eq := strings.IndexByte(rest, '=')
		if eq < 0 {
			return scheme, params
		}
		key := strings.ToLower(strings.TrimSpace(rest[:eq]))
		rest = strings.TrimLeft(rest[eq+1:], " \t")
		var val strings.Builder
		if strings.HasPrefix(rest, `"`) {
			i := 1
			for ; i < len(rest); i++ {
				ch := rest[i]
				if ch == '\\' && i+1 < len(rest) {
					i++
					val.WriteByte(rest[i])
					continue
				}
				if ch == '"' {
					break
				}
				val.WriteByte(ch)
			}
			if i < len(rest) {
				i++
			}
			rest = rest[i:]
		} else {
			end := strings.IndexByte(rest, ',')
			if end < 0 {
				end = len(rest)
			}
			val.WriteString(strings.TrimSpace(rest[:end]))
			rest = rest[end:]
		}
		params[key] = val.String()
	}
}
