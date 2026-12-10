package imageupdate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

func (c *Checker) scheme(host string) string {
	if c.PlainHTTP != nil && c.PlainHTTP(host) {
		return "http"
	}
	return "https"
}

// Login checks credentials against a registry: it requests the API root
// /v2/ and answers the authentication challenge with creds. registry is a
// host (with optional port) as used in image references; docker.io works.
func (c *Checker) Login(ctx context.Context, registry string, creds *Credentials) error {
	host := Reference{Registry: canonicalRegistry(registry)}.APIHost()
	scheme := c.scheme(host)
	s := &session{c: c, scheme: scheme, creds: creds}
	resp, err := s.do(ctx, http.MethodGet, (&url.URL{Scheme: scheme, Host: host, Path: "/v2/"}).String())
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp)
	}
	return nil
}

const maxTags = 4 << 20

// Tags lists the tags of the repository of ref (first page of up to 1000).
func (c *Checker) Tags(ctx context.Context, ref string, creds *Credentials) ([]string, error) {
	r, err := ParseReference(ref)
	if err != nil {
		return nil, err
	}
	scheme := c.scheme(r.APIHost())
	s := &session{c: c, scheme: scheme, scope: "repository:" + r.Repository + ":pull", creds: creds}
	u := &url.URL{Scheme: scheme, Host: r.APIHost(), Path: "/v2/" + r.Repository + "/tags/list", RawQuery: "n=1000"}
	resp, err := s.do(ctx, http.MethodGet, u.String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp)
	}
	var out struct {
		Tags []string `json:"tags"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTags+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxTags {
		return nil, errors.New("tag list too large")
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out.Tags, nil
}

var versionTagRE = regexp.MustCompile(`^(v?)(\d+(?:\.\d+){0,3})(-[A-Za-z0-9._-]+)?$`)

type version struct {
	prefix, suffix string
	parts          []int
}

func parseVersionTag(t string) (version, bool) {
	m := versionTagRE.FindStringSubmatch(t)
	if m == nil {
		return version{}, false
	}
	v := version{prefix: m[1], suffix: m[3]}
	for _, p := range strings.Split(m[2], ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return version{}, false
		}
		v.parts = append(v.parts, n)
	}
	return v, true
}

// compare compares versions numerically; missing parts count as 0.
func (a version) compare(b version) int {
	for i := range max(len(a.parts), len(b.parts)) {
		var x, y int
		if i < len(a.parts) {
			x = a.parts[i]
		}
		if i < len(b.parts) {
			y = b.parts[i]
		}
		if x != y {
			return x - y
		}
	}
	return len(a.parts) - len(b.parts)
}

// NewerTag picks a newer version tag than current from tags: a tag with the
// same prefix ("v") and suffix (e.g. "-alpine") and the same major version.
// Patch releases of the current line ("2.15" → "2.15.1") come first, then
// the smallest newer version. It returns "" if current is no version tag or
// nothing newer exists.
func NewerTag(current string, tags []string) string {
	cur, ok := parseVersionTag(current)
	if !ok {
		return ""
	}
	var (
		best     version
		bestTag  string
		bestLine bool
	)
	for _, t := range tags {
		v, ok := parseVersionTag(t)
		if !ok || v.prefix != cur.prefix || v.suffix != cur.suffix || v.parts[0] != cur.parts[0] || v.compare(cur) <= 0 {
			continue
		}
		line := len(v.parts) > len(cur.parts) && sameStart(v.parts, cur.parts)
		switch {
		case bestTag == "",
			line && !bestLine,
			line == bestLine && v.compare(best) < 0:
			best, bestTag, bestLine = v, t, line
		}
	}
	return bestTag
}

func sameStart(a, prefix []int) bool {
	for i, p := range prefix {
		if a[i] != p {
			return false
		}
	}
	return true
}
