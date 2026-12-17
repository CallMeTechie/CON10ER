package oauth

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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/callmetechie/con10er/internal/netguard"
)

// Limits of the Client ID Metadata Document fetch. The draft recommends
// reading at most 5 KB (10.11); 16 KiB leaves room for long names and
// several redirect URIs without letting a client fill the memory.
const (
	MaxDocumentSize = 16 << 10
	MaxLogoSize     = 64 << 10
	minCache        = time.Minute
	defaultCache    = 10 * time.Minute
	maxCache        = 24 * time.Hour
	maxEntries      = 500
)

// ErrInvalidClientID is returned for client_id values that are no Client
// Identifier URL (draft section 3).
var ErrInvalidClientID = errors.New("client_id is not a valid client identifier URL")

// ErrTransient marks fetch failures that may go away (network, timeout,
// server errors). Everything else is terminal: the document is invalid.
var ErrTransient = errors.New("client metadata temporarily unavailable")

// DocumentError describes why a fetched document was refused.
type DocumentError struct{ Reason string }

func (e *DocumentError) Error() string { return "client metadata document: " + e.Reason }

func invalid(format string, a ...any) error { return &DocumentError{Reason: fmt.Sprintf(format, a...)} }

// Client is the validated metadata of a client.
type Client struct {
	ClientID     string
	Name         string
	URI          string // informative, https only
	RedirectURIs []string
	// Logo is the prefetched logo (draft 10.9) as data URL, "" without one.
	Logo      string
	FetchedAt time.Time
}

// Host is the host name of the client identifier URL, shown to users as
// the identity of the client (draft 10.6).
func (c *Client) Host() string {
	u, err := url.Parse(c.ClientID)
	if err != nil {
		return c.ClientID
	}
	return u.Host
}

// ParseClientID checks a Client Identifier URL (draft section 3).
func ParseClientID(s string) (*url.URL, error) {
	if s == "" || len(s) > 2048 {
		return nil, ErrInvalidClientID
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || strings.Contains(s, "#") ||
		u.Opaque != "" || u.Path == "" || u.Path == "/" {
		return nil, ErrInvalidClientID
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return nil, ErrInvalidClientID
		}
	}
	return u, nil
}

type document struct {
	ClientID                 string          `json:"client_id"`
	ClientName               string          `json:"client_name"`
	ClientURI                string          `json:"client_uri"`
	LogoURI                  string          `json:"logo_uri"`
	RedirectURIs             []string        `json:"redirect_uris"`
	GrantTypes               []string        `json:"grant_types"`
	ResponseTypes            []string        `json:"response_types"`
	TokenEndpointAuthMethod  string          `json:"token_endpoint_auth_method"`
	TokenEndpointAuthMethods []string        `json:"token_endpoint_auth_methods_supported"`
	ClientSecret             json.RawMessage `json:"client_secret"`
	ClientSecretExpiresAt    json.RawMessage `json:"client_secret_expires_at"`
}

// validate applies the checks of the draft (sections 4, 4.1, 5, 6) and of
// the MCP authorization specification to a decoded document.
func (d *document) validate(clientID string) error {
	if d.ClientID != clientID {
		return invalid("client_id %q does not match the URL", d.ClientID)
	}
	if len(d.ClientSecret) > 0 || len(d.ClientSecretExpiresAt) > 0 {
		return invalid("client_secret must not be used")
	}
	if strings.TrimSpace(d.ClientName) == "" {
		return invalid("client_name missing")
	}
	if len(d.RedirectURIs) == 0 || len(d.RedirectURIs) > 20 {
		return invalid("redirect_uris missing or too many")
	}
	for _, r := range d.RedirectURIs {
		if !ValidRedirectURI(r) {
			return invalid("redirect URI %q is neither https nor loopback", r)
		}
	}
	grants := d.GrantTypes
	if len(grants) == 0 {
		grants = []string{"authorization_code"} // RFC 7591 default
	}
	if !slices.Contains(grants, "authorization_code") {
		return invalid("grant_types without authorization_code")
	}
	resp := d.ResponseTypes
	if len(resp) == 0 {
		resp = []string{"code"}
	}
	if !slices.Contains(resp, "code") {
		return invalid("response_types without code")
	}
	// Section 5: without either property the method is none; this server
	// supports only public clients (none).
	methods := d.TokenEndpointAuthMethods
	if len(methods) == 0 && d.TokenEndpointAuthMethod != "" {
		methods = []string{d.TokenEndpointAuthMethod}
	}
	if len(methods) > 0 && !slices.Contains(methods, "none") {
		return invalid("the client needs a token endpoint authentication other than none")
	}
	return nil
}

func cleanText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n]) + "…"
	}
	return s
}

// Fetcher fetches and caches Client ID Metadata Documents. HTTP must be a
// client that refuses internal destinations (netguard); redirects are not
// followed (draft section 6).
type Fetcher struct {
	HTTP *http.Client
	Now  func() time.Time

	mu    sync.Mutex
	cache map[string]cacheEntry
}

type cacheEntry struct {
	c       *Client
	expires time.Time
}

func (f *Fetcher) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// Get returns the metadata of clientID from the cache or fetches it. On a
// transient failure a cached, already expired copy is used (draft 6.1).
func (f *Fetcher) Get(ctx context.Context, clientID string) (*Client, error) {
	if _, err := ParseClientID(clientID); err != nil {
		return nil, err
	}
	now := f.now()
	f.mu.Lock()
	e, ok := f.cache[clientID]
	f.mu.Unlock()
	if ok && now.Before(e.expires) {
		return e.c, nil
	}
	c, ttl, err := f.fetch(ctx, clientID)
	if err != nil {
		if errors.Is(err, ErrTransient) && ok {
			return e.c, nil
		}
		if !errors.Is(err, ErrTransient) {
			f.forget(clientID) // never cache invalid documents
		}
		return nil, err
	}
	if ttl > 0 {
		f.mu.Lock()
		if f.cache == nil {
			f.cache = map[string]cacheEntry{}
		}
		if len(f.cache) >= maxEntries {
			for k, v := range f.cache {
				if !now.Before(v.expires) {
					delete(f.cache, k)
				}
			}
			if len(f.cache) >= maxEntries {
				f.cache = map[string]cacheEntry{}
			}
		}
		f.cache[clientID] = cacheEntry{c: c, expires: now.Add(ttl)}
		f.mu.Unlock()
	}
	return c, nil
}

func (f *Fetcher) forget(clientID string) {
	f.mu.Lock()
	delete(f.cache, clientID)
	f.mu.Unlock()
}

func (f *Fetcher) fetch(ctx context.Context, clientID string) (*Client, time.Duration, error) {
	body, hdr, status, err := f.get(ctx, clientID, "application/json", MaxDocumentSize)
	if err != nil {
		return nil, 0, err
	}
	switch {
	case status >= 500 || status == http.StatusTooManyRequests:
		return nil, 0, fmt.Errorf("%w: status %d", ErrTransient, status)
	case status != http.StatusOK:
		return nil, 0, invalid("status %d", status)
	}
	if ct := strings.ToLower(hdr.Get("Content-Type")); ct != "" && !strings.Contains(ct, "json") {
		return nil, 0, invalid("content type %q is not JSON", ct)
	}
	var d document
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&d); err != nil {
		return nil, 0, invalid("no valid JSON")
	}
	if err := d.validate(clientID); err != nil {
		return nil, 0, err
	}
	c := &Client{ClientID: clientID, Name: cleanText(d.ClientName, 80), RedirectURIs: d.RedirectURIs, FetchedAt: f.now().UTC()}
	if u, err := url.Parse(d.ClientURI); err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil {
		c.URI = u.String()
	}
	if u, err := url.Parse(d.LogoURI); err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil {
		c.Logo = f.logo(ctx, u.String())
	}
	return c, cacheTTL(hdr), nil
}

// logo prefetches the logo and returns it as data URL, or "" when it is no
// small raster image (draft 10.9: never let the browser load logo_uri).
func (f *Fetcher) logo(ctx context.Context, u string) string {
	body, _, status, err := f.get(ctx, u, "image/png, image/jpeg, image/gif, image/webp", MaxLogoSize)
	if err != nil || status != http.StatusOK || len(body) == 0 {
		return ""
	}
	switch ct := http.DetectContentType(body); ct {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(body)
	}
	return ""
}

func (f *Fetcher) get(ctx context.Context, u, accept string, limit int64) ([]byte, http.Header, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, 0, invalid("bad URL")
	}
	// No cookies, no user data (draft 11.1).
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "CON10ER-OAuth/1")
	hc := *f.HTTP
	hc.Jar = nil
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := hc.Do(req)
	if err != nil {
		if isBlocked(err) {
			return nil, nil, 0, invalid("destination not allowed")
		}
		return nil, nil, 0, fmt.Errorf("%w: %w", ErrTransient, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, res.Header, res.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, nil, 0, fmt.Errorf("%w: %w", ErrTransient, err)
	}
	if int64(len(body)) > limit {
		return nil, nil, 0, invalid("larger than %d bytes", limit)
	}
	return body, res.Header, res.StatusCode, nil
}

// isBlocked reports refusals of the SSRF guard.
func isBlocked(err error) bool { return errors.Is(err, netguard.ErrBlocked) }

// cacheTTL reads Cache-Control (draft 6.2): max-age within [1 min, 24 h],
// 10 minutes without one, no caching for no-store.
func cacheTTL(h http.Header) time.Duration {
	cc := strings.ToLower(h.Get("Cache-Control"))
	if strings.Contains(cc, "no-store") {
		return 0
	}
	ttl := defaultCache
	for _, part := range strings.Split(cc, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "no-cache":
			ttl = minCache
		case "max-age":
			if n, err := strconv.Atoi(strings.Trim(v, `"`)); err == nil {
				ttl = time.Duration(n) * time.Second
			}
		}
	}
	return min(max(ttl, minCache), maxCache)
}
