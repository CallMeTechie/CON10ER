package server

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/handbook"
	"github.com/callmetechie/con10er/internal/version"
)

// The integrated handbook: Markdown from docs/handbuch, embedded in the
// binary and rendered to sanitized HTML (internal/handbook). Every signed-in
// account may read it; the assistant reads it with handbook.search and
// handbook.read.

func (h *handlers) handbook(lang string) (*handbook.Library, error) {
	b, err := handbook.Default()
	if err != nil {
		h.log.Error("handbook content is invalid", "error", err)
	}
	if b == nil {
		return nil, errStatus(http.StatusServiceUnavailable, "handbook_unavailable", "Das Handbuch ist nicht verfügbar")
	}
	return b.Lang(lang), nil
}

func langOf[T ~string](p *T) string {
	if p == nil {
		return "de"
	}
	return string(*p)
}

func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// handbookLink describes a reference (chapter/article#anchor) for links.
func handbookLink(l *handbook.Library, ref string) (api.HandbookLink, bool) {
	slug, anchor, _ := strings.Cut(ref, "#")
	a, ok := l.Article(slug)
	if !ok {
		return api.HandbookLink{}, false
	}
	link := api.HandbookLink{Ref: ref, Title: a.Title}
	if c := l.ChapterOf(a); c != nil {
		link.ChapterTitle = c.Title
	}
	if anchor != "" {
		if s, ok := a.Section(anchor); ok {
			link.Title = s.Title
		}
	}
	return link, true
}

func (h *handlers) GetHandbook(ctx context.Context, req api.GetHandbookRequestObject) (api.GetHandbookResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	l, err := h.handbook(langOf(req.Params.Lang))
	if err != nil {
		return nil, err
	}
	out := api.GetHandbook200JSONResponse{Version: version.Version, Lang: l.Lang, Chapters: []api.HandbookChapter{}}
	for _, c := range l.Chapters {
		ch := api.HandbookChapter{Slug: c.Slug, Title: c.Title, Articles: []api.HandbookArticleRef{}}
		for _, a := range c.Articles {
			ch.Articles = append(ch.Articles, api.HandbookArticleRef{Slug: a.Slug, Title: a.Title, Summary: a.Summary,
				Planned: a.Planned, OpenIn: optStr(a.OpenIn), OpenInLabel: optStr(a.OpenInLabel)})
		}
		out.Chapters = append(out.Chapters, ch)
	}
	return out, nil
}

func (h *handlers) GetHandbookArticle(ctx context.Context, req api.GetHandbookArticleRequestObject) (api.GetHandbookArticleResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	l, err := h.handbook(langOf(req.Params.Lang))
	if err != nil {
		return nil, err
	}
	a, ok := l.Article(req.Chapter + "/" + req.Article)
	if !ok {
		return nil, errNotFound
	}
	out := api.GetHandbookArticle200JSONResponse{Slug: a.Slug, Chapter: a.Chapter, Title: a.Title, Summary: a.Summary,
		Runtimes: []api.HandbookArticleRuntimes{}, OpenIn: optStr(a.OpenIn), OpenInLabel: optStr(a.OpenInLabel),
		Minutes: a.Minutes, Updated: optStr(a.Updated), Planned: a.Planned, Html: a.HTML, Toc: []api.HandbookHeading{},
		Sections: []api.HandbookSection{}, Related: []api.HandbookLink{}, Questions: []string{}}
	out.Questions = append(out.Questions, a.Questions...)
	if c := l.ChapterOf(a); c != nil {
		out.ChapterTitle = c.Title
	}
	for _, r := range a.Runtimes {
		out.Runtimes = append(out.Runtimes, api.HandbookArticleRuntimes(r))
	}
	for _, t := range a.TOC {
		out.Toc = append(out.Toc, api.HandbookHeading{Id: t.ID, Title: t.Title, Level: t.Level})
	}
	for _, s := range a.Sections {
		out.Sections = append(out.Sections, api.HandbookSection{Id: s.ID, Title: s.Title, Html: s.HTML, Text: s.Text})
	}
	for _, r := range a.Related {
		if link, ok := handbookLink(l, r); ok {
			out.Related = append(out.Related, link)
		}
	}
	prev, next := l.Neighbours(a.Slug)
	if prev != nil {
		link, _ := handbookLink(l, prev.Slug)
		out.Prev = &link
	}
	if next != nil {
		link, _ := handbookLink(l, next.Slug)
		out.Next = &link
	}
	return out, nil
}

func (h *handlers) SearchHandbook(ctx context.Context, req api.SearchHandbookRequestObject) (api.SearchHandbookResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	l, err := h.handbook(langOf(req.Params.Lang))
	if err != nil {
		return nil, err
	}
	limit := 30
	if req.Params.Limit != nil {
		limit = min(max(*req.Params.Limit, 1), 50)
	}
	return api.SearchHandbook200JSONResponse(searchResult(l, req.Params.Q, limit)), nil
}

func searchResult(l *handbook.Library, q string, limit int) api.HandbookSearchResult {
	res := l.Search(truncRunes(q, 200), limit)
	out := api.HandbookSearchResult{Query: q, Terms: res.Terms, AlsoFound: res.AlsoFound, Hits: []api.HandbookHit{},
		Glossary: []api.HandbookGlossaryEntry{}}
	if out.Terms == nil {
		out.Terms = []string{}
	}
	if out.AlsoFound == nil {
		out.AlsoFound = []string{}
	}
	for _, hit := range res.Hits {
		hh := api.HandbookHit{Ref: hit.Ref, Slug: hit.Article.Slug, Anchor: optStr(hit.Section.ID), Chapter: hit.Article.Chapter,
			ArticleTitle: hit.Article.Title, Title: hit.Title, Snippet: []api.HandbookSnippetPart{},
			OpenIn: optStr(hit.Article.OpenIn), OpenInLabel: optStr(hit.Article.OpenInLabel)}
		if hit.Chapter != nil {
			hh.ChapterTitle = hit.Chapter.Title
		}
		for _, s := range hit.Snippet {
			hh.Snippet = append(hh.Snippet, api.HandbookSnippetPart{Text: s.Text, Match: s.Match})
		}
		out.Hits = append(out.Hits, hh)
	}
	for _, g := range res.Glossary {
		out.Glossary = append(out.Glossary, api.HandbookGlossaryEntry{Term: g.Term, Text: g.Text, Ref: g.Ref})
	}
	return out
}

func (h *handlers) SendHandbookFeedback(ctx context.Context, req api.SendHandbookFeedbackRequestObject) (api.SendHandbookFeedbackResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, badRequest("Angaben fehlen")
	}
	l, err := h.handbook("de")
	if err != nil {
		return nil, err
	}
	a, ok := l.Article(req.Body.Ref)
	if !ok {
		return nil, errNotFound
	}
	h.audit(ctx, auditEntry{Action: "handbook.feedback", ResourceType: "handbook", ResourceID: a.Slug, ResourceName: a.Title,
		Outcome: outcomeSuccess, Details: map[string]any{"helpful": req.Body.Helpful}})
	return api.SendHandbookFeedback204Response{}, nil
}

// handbookAssets serves the diagrams of the handbook.
func handbookAssets() http.Handler {
	files := http.FileServerFS(handbook.Assets())
	return http.StripPrefix("/handbook-assets", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path.Ext(r.URL.Path) != ".svg" || strings.Count(r.URL.Path, "/") != 1 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		files.ServeHTTP(w, r)
	}))
}

// handbookURL is the address of a handbook page for links in tool results.
func (h *handlers) handbookURL(ref string) string {
	return strings.TrimRight(h.opts.PublicURL, "/") + "/handbook/" + ref
}

// Assistant tools.

const (
	toolHandbookSearch = "handbook.search"
	toolHandbookRead   = "handbook.read"
)

type handbookSearchArgs struct {
	Query string `json:"query"`
	Lang  string `json:"lang,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

type handbookReadArgs struct {
	Ref  string `json:"ref"`
	Lang string `json:"lang,omitempty"`
}

func checkHandbookLang(lang string) error {
	if lang != "" && lang != "de" && lang != "en" {
		return badRequest("lang: de oder en")
	}
	return nil
}

func handbookTools() []toolDef {
	langProp := map[string]any{"type": "string", "enum": []string{"de", "en"},
		"description": "Sprache des Handbuchs (Standard de; en, wenn der Mensch Englisch schreibt)"}
	return []toolDef{
		readOnly(toolDef{name: toolHandbookSearch, title: "Handbuch durchsuchen", perm: "",
			description: "Durchsucht das Handbuch von CON10ER (Bedienung, Einrichtung, Begriffe). Liefert Abschnitte mit ref, " +
				"Titel und Auszug. Lies passende Abschnitte danach mit handbook.read und nenne sie als Quelle.",
			schema: objSchema(map[string]any{"query": strProp("Suchbegriffe, z. B. \"SFTP Backup Schlüssel\""), "lang": langProp,
				"limit": intProp("Höchstzahl Treffer (Standard 8)", 1, 20)}, "query")},
			func(_ context.Context, a *handbookSearchArgs) error {
				return errors.Join(checkHandbookLang(a.Lang), requireArg("query", a.Query))
			},
			func(_ context.Context, h *handlers, a *handbookSearchArgs) (any, error) {
				if err := checkHandbookLang(a.Lang); err != nil {
					return nil, err
				}
				if err := requireArg("query", a.Query); err != nil {
					return nil, err
				}
				l, err := h.handbook(a.Lang)
				if err != nil {
					return nil, err
				}
				limit := a.Limit
				if limit <= 0 {
					limit = 8
				}
				res := searchResult(l, a.Query, min(limit, 20))
				hits := make([]map[string]any, 0, len(res.Hits))
				for _, hit := range res.Hits {
					var snip strings.Builder
					for _, s := range hit.Snippet {
						snip.WriteString(s.Text)
					}
					hits = append(hits, map[string]any{"ref": hit.Ref, "title": hit.Title, "article": hit.ArticleTitle,
						"chapter": hit.ChapterTitle, "excerpt": snip.String(), "url": h.handbookURL(hit.Ref)})
				}
				gl := make([]map[string]any, 0, len(res.Glossary))
				for _, g := range res.Glossary {
					gl = append(gl, map[string]any{"term": g.Term, "text": g.Text, "ref": g.Ref})
				}
				return map[string]any{"version": version.Version, "lang": l.Lang, "hits": hits, "glossary": gl}, nil
			}),
		readOnly(toolDef{name: toolHandbookRead, title: "Handbuch lesen", perm: "",
			description: "Liest einen Artikel oder Abschnitt des Handbuchs als Markdown. ref ist kapitel/artikel oder " +
				"kapitel/artikel#abschnitt aus handbook.search.",
			schema: objSchema(map[string]any{"ref": strProp("z. B. backups/ziele#sftp"), "lang": langProp}, "ref")},
			func(_ context.Context, a *handbookReadArgs) error {
				return errors.Join(checkHandbookLang(a.Lang), requireArg("ref", a.Ref))
			},
			func(_ context.Context, h *handlers, a *handbookReadArgs) (any, error) {
				if err := checkHandbookLang(a.Lang); err != nil {
					return nil, err
				}
				if err := requireArg("ref", a.Ref); err != nil {
					return nil, err
				}
				l, err := h.handbook(a.Lang)
				if err != nil {
					return nil, err
				}
				ref := strings.TrimPrefix(strings.TrimSpace(a.Ref), "/handbook/")
				slug, anchor, _ := strings.Cut(ref, "#")
				art, ok := l.Article(slug)
				if !ok {
					return nil, errStatus(http.StatusNotFound, "not_found", "Diesen Artikel gibt es nicht; suche mit handbook.search")
				}
				out := map[string]any{"ref": ref, "title": art.Title, "summary": art.Summary, "url": h.handbookURL(ref),
					"version": version.Version, "lang": l.Lang}
				if c := l.ChapterOf(art); c != nil {
					out["chapter"] = c.Title
				}
				if art.Planned {
					out["planned"] = true
				}
				if anchor == "" {
					out["markdown"] = art.Source
					var sections []string
					for _, s := range art.Sections {
						if s.ID != "" {
							sections = append(sections, art.Slug+"#"+s.ID)
						}
					}
					out["sections"] = sections
				} else {
					s, ok := art.Section(anchor)
					if !ok {
						return nil, errStatus(http.StatusNotFound, "not_found", "Diesen Abschnitt gibt es nicht")
					}
					out["section"], out["markdown"] = s.Title, s.Source
				}
				if len(art.Related) > 0 {
					out["related"] = art.Related
				}
				return out, nil
			}),
	}
}
