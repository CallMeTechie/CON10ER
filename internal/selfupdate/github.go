package selfupdate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Repository is the GitHub repository releases come from. The signing
// identity is bound to it (see Identity).
const Repository = "CallMeTechie/CON10ER"

// Default endpoints.
const (
	DefaultAPIURL = "https://api.github.com"
	DefaultRawURL = "https://raw.githubusercontent.com"
)

// Channels.
const (
	ChannelStable     = "stable"
	ChannelPrerelease = "prerelease"
)

// Asset is a file attached to a release.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Release is a published GitHub release.
type Release struct {
	Tag         string    `json:"tag_name"`
	Name        string    `json:"name"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	Assets      []Asset   `json:"assets"`
}

// Version returns the release version without "v".
func (r Release) Version() string { return strings.TrimPrefix(r.Tag, "v") }

// Asset returns the asset with the given name.
func (r Release) Asset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// GitHub reads releases and the changelog.
type GitHub struct {
	// Client performs the requests (default http.DefaultClient).
	Client *http.Client
	// APIURL is the GitHub API (default DefaultAPIURL); RawURL serves
	// repository files (default DefaultRawURL). Tests point both to a fake.
	APIURL, RawURL string
	// Repository is "owner/name" (default Repository).
	Repository string
	// UserAgent of the requests (default "con10er").
	UserAgent string
}

func (g *GitHub) client() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return http.DefaultClient
}

func (g *GitHub) repo() string {
	if g.Repository != "" {
		return g.Repository
	}
	return Repository
}

func (g *GitHub) get(ctx context.Context, target, accept string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	ua := g.UserAgent
	if ua == "" {
		ua = "con10er"
	}
	req.Header.Set("User-Agent", ua)
	resp, err := g.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("GitHub antwortet mit HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("die Antwort ist zu groß")
	}
	return b, nil
}

// ErrNotFound is returned when a release, file or asset does not exist.
var ErrNotFound = errors.New("nicht gefunden")

// Releases lists the newest releases (drafts excluded).
func (g *GitHub) Releases(ctx context.Context) ([]Release, error) {
	base := strings.TrimRight(g.APIURL, "/")
	if base == "" {
		base = DefaultAPIURL
	}
	b, err := g.get(ctx, base+"/repos/"+g.repo()+"/releases?per_page=30", "application/vnd.github+json", 8<<20)
	if err != nil {
		return nil, err
	}
	var all []Release
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, fmt.Errorf("die Antwort von GitHub ist unlesbar: %w", err)
	}
	out := all[:0]
	for _, r := range all {
		if !r.Draft {
			out = append(out, r)
		}
	}
	return out, nil
}

// Latest returns the newest release of the channel: stable releases only,
// or stable and pre-releases. ok is false when there is none.
func Latest(releases []Release, channel string) (Release, bool) {
	var (
		best    Release
		bestVer Version
		found   bool
	)
	for _, r := range releases {
		v, ok := ParseVersion(r.Version())
		if !ok || r.Draft {
			continue
		}
		if (r.Prerelease || v.Prerelease()) && channel != ChannelPrerelease {
			continue
		}
		if !found || v.Compare(bestVer) > 0 {
			best, bestVer, found = r, v, true
		}
	}
	return best, found
}

// Changelog returns the bullet points of the CHANGELOG.md section of version
// at the release tag, at most max entries (headings like "### Behoben"
// become prefixes such as "Behoben: …").
func (g *GitHub) Changelog(ctx context.Context, tag, version string, maxItems int) ([]string, error) {
	base := strings.TrimRight(g.RawURL, "/")
	if base == "" {
		base = DefaultRawURL
	}
	b, err := g.get(ctx, base+"/"+g.repo()+"/"+url.PathEscape(tag)+"/CHANGELOG.md", "", 2<<20)
	if err != nil {
		return nil, err
	}
	return ChangelogSection(string(b), version, maxItems), nil
}

// ChangelogSection extracts the bullets of "## [version]" from a Keep a
// Changelog document. Continuation lines are joined, Markdown emphasis is
// removed.
func ChangelogSection(doc, version string, maxItems int) []string {
	var (
		out     []string
		in      bool
		prefix  string
		current *strings.Builder
	)
	flush := func() {
		if current != nil {
			text := current.String()
			// A bullet with its own bold title ("**Backups (M12):** …") needs
			// no section prefix.
			p := prefix
			if strings.HasPrefix(text, "**") {
				p = ""
			}
			out = append(out, p+cleanMarkdown(text))
			current = nil
		}
	}
	sc := bufio.NewScanner(strings.NewReader(doc))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			flush()
			if in {
				break
			}
			h := strings.TrimSpace(strings.TrimPrefix(trimmed, "## "))
			h = strings.TrimPrefix(h, "[")
			if strings.HasPrefix(h, version+"]") || strings.HasPrefix(h, version+" ") || h == version {
				in = true
			}
			continue
		}
		if !in {
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "### "):
			flush()
			prefix = strings.TrimSpace(strings.TrimPrefix(trimmed, "### ")) + ": "
		case strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* "):
			flush()
			current = &strings.Builder{}
			current.WriteString(strings.TrimSpace(line[2:]))
		case current != nil && trimmed != "" && (strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")):
			if strings.HasPrefix(trimmed, "- ") {
				continue // nested lists are left out of the excerpt
			}
			current.WriteString(" " + trimmed)
		case trimmed == "":
			flush()
		}
	}
	flush()
	if maxItems > 0 && len(out) > maxItems {
		out = out[:maxItems]
	}
	return out
}

func cleanMarkdown(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "`", "")
	// [text](url) → text
	for {
		i := strings.Index(s, "](")
		if i < 0 {
			break
		}
		j := strings.LastIndex(s[:i], "[")
		k := strings.IndexByte(s[i:], ')')
		if j < 0 || k < 0 {
			break
		}
		s = s[:j] + s[j+1:i] + s[i+k+1:]
	}
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 140 {
		cut := string(r[:140])
		if i := strings.LastIndexAny(cut, " ,;"); i > 80 {
			cut = cut[:i]
		}
		s = strings.TrimRight(cut, " ,;") + " …"
	}
	return s
}
