package imageupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Digest returns the registry digest of ref's tag (or the digest ref is
// pinned to).
func (c *Checker) Digest(ctx context.Context, ref string, creds *Credentials) (string, error) {
	r, err := ParseReference(ref)
	if err != nil {
		return "", err
	}
	if r.Digest != "" {
		return r.Digest, nil
	}
	d, _, err := c.remoteDigest(ctx, r, creds)
	return d, err
}

// Fetch reads a registry API path of r's repository, e.g. "manifests/<ref>",
// "blobs/<digest>" or "referrers/<digest>", with the given Accept header
// (nil: manifest types). It returns ErrNotFound for 404. Bodies are capped
// at limit bytes; when the path addresses content by digest the content is
// checked against it.
func (c *Checker) Fetch(ctx context.Context, r Reference, path string, accept []string, limit int64, creds *Credentials) ([]byte, string, error) {
	scheme := c.scheme(r.APIHost())
	target := (&url.URL{Scheme: scheme, Host: r.APIHost(), Path: "/v2/" + r.Repository + "/" + path}).String()
	s := &session{c: c, scheme: scheme, scope: "repository:" + r.Repository + ":pull", creds: creds}
	send := func() (*http.Response, error) {
		req, err := s.newRequest(ctx, http.MethodGet, target)
		if err != nil {
			return nil, err
		}
		if accept != nil {
			req.Header.Set("Accept", strings.Join(accept, ", "))
		}
		if s.auth != "" {
			req.Header.Set("Authorization", s.auth)
		}
		return c.Client.Do(req)
	}
	resp, err := send()
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode == http.StatusUnauthorized && s.auth == "" {
		challenge := resp.Header.Get("WWW-Authenticate")
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		if err := s.authorize(ctx, challenge); err != nil {
			return nil, "", err
		}
		if resp, err = send(); err != nil {
			return nil, "", err
		}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", statusError(resp)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(body)) > limit {
		return nil, "", errors.New("registry response too large")
	}
	if i := strings.LastIndex(path, "/sha256:"); i >= 0 && !strings.HasPrefix(path, "referrers/") {
		want := path[i+1:]
		sum := sha256.Sum256(body)
		if got := "sha256:" + hex.EncodeToString(sum[:]); got != want {
			return nil, "", fmt.Errorf("content digest mismatch: want %s, got %s", want, got)
		}
	}
	return body, mediaTypeOf(resp), nil
}
