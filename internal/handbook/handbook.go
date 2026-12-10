// Package handbook loads the integrated handbook: Markdown articles in German
// and English (docs/handbuch), rendered to safe HTML, with a full-text search
// for the web interface and the assistant's tools handbook.search and
// handbook.read.
package handbook

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/callmetechie/con10er/docs/handbuch"
)

// Languages are the languages every article exists in.
var Languages = []string{"de", "en"}

// GlossaryChapter holds the glossary; its sections are the terms.
const GlossaryChapter = "glossar"

// Article is one page of the handbook.
type Article struct {
	Lang    string
	Chapter string
	// Slug is chapter/article.
	Slug     string
	Title    string
	Summary  string
	Order    int
	Runtimes []string
	// Related are slugs (chapter/article, optionally #anchor).
	Related     []string
	OpenIn      string
	OpenInLabel string
	Keywords    []string
	// Planned marks placeholders for features that are not there yet.
	Planned bool
	Updated string
	// Questions are suggestions for the assistant ("|"-separated in the
	// front matter).
	Questions []string

	HTML     string
	Sections []Section
	TOC      []Heading
	Minutes  int
	Source   string

	Links  []string
	Routes []string
	Images []string
}

// Section returns the section with the anchor id ("" is the introduction).
func (a *Article) Section(id string) (Section, bool) {
	for _, s := range a.Sections {
		if s.ID == id {
			return s, true
		}
	}
	return Section{}, false
}

// Chapter groups articles.
type Chapter struct {
	Slug     string
	Title    string
	Order    int
	Articles []*Article
}

// Library is the handbook in one language.
type Library struct {
	Lang     string
	Chapters []*Chapter
	articles map[string]*Article
	synonyms [][]string
	docs     []doc
}

// Book is the handbook in all languages.
type Book struct {
	libs map[string]*Library
}

var (
	defaultOnce sync.Once
	defaultBook *Book
	defaultErr  error
)

// Default returns the handbook embedded in the binary.
func Default() (*Book, error) {
	defaultOnce.Do(func() {
		defaultBook, defaultErr = Load(handbuch.Content)
	})
	return defaultBook, defaultErr
}

// Assets returns the diagrams of the handbook.
func Assets() fs.FS {
	sub, err := fs.Sub(handbuch.Content, "assets")
	if err != nil {
		panic(err)
	}
	return sub
}

// Lang returns the library of a language (German for unknown ones).
func (b *Book) Lang(lang string) *Library {
	if l, ok := b.libs[NormalizeLang(lang)]; ok {
		return l
	}
	return b.libs["de"]
}

// NormalizeLang maps a language tag to de or en.
func NormalizeLang(lang string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "en") {
		return "en"
	}
	return "de"
}

// Article returns an article by slug.
func (l *Library) Article(slug string) (*Article, bool) {
	a, ok := l.articles[slug]
	return a, ok
}

// Articles returns all articles in reading order.
func (l *Library) Articles() []*Article {
	var out []*Article
	for _, c := range l.Chapters {
		out = append(out, c.Articles...)
	}
	return out
}

// Neighbours returns the articles before and after slug in reading order.
func (l *Library) Neighbours(slug string) (prev, next *Article) {
	all := l.Articles()
	for i, a := range all {
		if a.Slug == slug {
			if i > 0 {
				prev = all[i-1]
			}
			if i+1 < len(all) {
				next = all[i+1]
			}
		}
	}
	return prev, next
}

// ChapterOf returns the chapter of an article.
func (l *Library) ChapterOf(a *Article) *Chapter {
	for _, c := range l.Chapters {
		if c.Slug == a.Chapter {
			return c
		}
	}
	return nil
}

// ContentError lists problems of the handbook sources.
type ContentError struct{ Problems []string }

func (e *ContentError) Error() string {
	return "handbook: " + strings.Join(e.Problems, "; ")
}

// Load reads the handbook from fsys (directories de and en).
func Load(fsys fs.FS) (*Book, error) {
	b := &Book{libs: map[string]*Library{}}
	var problems []string
	for _, lang := range Languages {
		l, p := loadLang(fsys, lang)
		problems = append(problems, p...)
		b.libs[lang] = l
	}
	if len(problems) > 0 {
		return b, &ContentError{Problems: problems}
	}
	return b, nil
}

func loadLang(fsys fs.FS, lang string) (*Library, []string) {
	l := &Library{Lang: lang, articles: map[string]*Article{}}
	var problems []string
	add := func(file, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: %s", file, fmt.Sprintf(format, args...)))
	}
	if raw, err := fs.ReadFile(fsys, lang+"/_synonyme.txt"); err == nil {
		for line := range strings.Lines(string(raw)) {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			var group []string
			for w := range strings.SplitSeq(line, ",") {
				if w = strings.ToLower(strings.TrimSpace(w)); w != "" {
					group = append(group, w)
				}
			}
			if len(group) > 1 {
				l.synonyms = append(l.synonyms, group)
			}
		}
	}
	dirs, err := fs.ReadDir(fsys, lang)
	if err != nil {
		return l, []string{lang + ": " + err.Error()}
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		dir := lang + "/" + d.Name()
		meta, _, err := readFrontMatter(fsys, dir+"/_kapitel.md")
		if err != nil {
			add(dir, "%v", err)
			continue
		}
		c := &Chapter{Slug: d.Name(), Title: meta["title"], Order: atoi(meta["order"])}
		if c.Title == "" {
			add(dir+"/_kapitel.md", "title fehlt")
		}
		files, _ := fs.ReadDir(fsys, dir)
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".md") || strings.HasPrefix(f.Name(), "_") {
				continue
			}
			file := dir + "/" + f.Name()
			a, errs := loadArticle(fsys, lang, d.Name(), file)
			for _, e := range errs {
				add(file, "%s", e)
			}
			if a != nil {
				c.Articles = append(c.Articles, a)
				l.articles[a.Slug] = a
			}
		}
		sort.SliceStable(c.Articles, func(i, j int) bool { return c.Articles[i].Order < c.Articles[j].Order })
		l.Chapters = append(l.Chapters, c)
	}
	sort.SliceStable(l.Chapters, func(i, j int) bool { return l.Chapters[i].Order < l.Chapters[j].Order })
	l.index()
	return l, problems
}

func loadArticle(fsys fs.FS, lang, chapter, file string) (*Article, []string) {
	meta, body, err := readFrontMatter(fsys, file)
	if err != nil {
		return nil, []string{err.Error()}
	}
	var errs []string
	for k := range meta {
		if !slices.Contains([]string{"title", "summary", "order", "runtimes", "related", "open_in", "open_in_label",
			"keywords", "status", "updated", "questions"}, k) {
			errs = append(errs, "unbekanntes Feld "+k)
		}
	}
	a := &Article{
		Lang: lang, Chapter: chapter, Slug: chapter + "/" + strings.TrimSuffix(path.Base(file), ".md"),
		Title: meta["title"], Summary: meta["summary"], Order: atoi(meta["order"]),
		Runtimes: list(meta["runtimes"]), Related: list(meta["related"]), OpenIn: meta["open_in"],
		OpenInLabel: meta["open_in_label"], Keywords: list(meta["keywords"]), Planned: meta["status"] == "planned",
		Updated: meta["updated"], Source: strings.TrimSpace(body),
	}
	for q := range strings.SplitSeq(meta["questions"], "|") {
		if q = strings.TrimSpace(q); q != "" {
			a.Questions = append(a.Questions, q)
		}
	}
	if a.Title == "" {
		errs = append(errs, "title fehlt")
	}
	if a.Summary == "" {
		errs = append(errs, "summary fehlt")
	}
	if (a.OpenIn == "") != (a.OpenInLabel == "") {
		errs = append(errs, "open_in und open_in_label nur gemeinsam")
	}
	if s := meta["status"]; s != "" && s != "planned" {
		errs = append(errs, "status: nur planned")
	}
	for _, r := range a.Runtimes {
		if !slices.Contains([]string{"docker", "podman", "swarm", "kubernetes"}, r) {
			errs = append(errs, "unbekannte Laufzeit "+r)
		}
	}
	out, rerrs := render(lang, body)
	errs = append(errs, rerrs...)
	a.HTML, a.Sections, a.TOC = out.html, out.sections, out.toc
	a.Links, a.Routes, a.Images = out.links, out.routes, out.images
	words := len(strings.Fields(body))
	a.Minutes = max(1, (words+180)/200)
	return a, errs
}

// readFrontMatter splits a file into its front matter (simple key: value
// lines, lists as [a, b]) and body.
func readFrontMatter(fsys fs.FS, file string) (map[string]string, string, error) {
	raw, err := fs.ReadFile(fsys, file)
	if err != nil {
		return nil, "", err
	}
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return nil, "", errors.New("front matter fehlt")
	}
	head, body, ok := strings.Cut(s[4:], "\n---\n")
	if !ok {
		head, ok = strings.CutSuffix(s[4:], "\n---")
		if !ok {
			return nil, "", errors.New("front matter nicht geschlossen")
		}
	}
	meta := map[string]string{}
	for line := range strings.Lines(head) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, "", fmt.Errorf("front matter: Zeile %q ohne Doppelpunkt", line)
		}
		k = strings.TrimSpace(k)
		if _, dup := meta[k]; dup {
			return nil, "", fmt.Errorf("front matter: %s doppelt", k)
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"') {
			v = v[1 : len(v)-1]
		}
		meta[k] = v
	}
	return meta, body, nil
}

func list(v string) []string {
	v = strings.TrimSpace(v)
	v = strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
	var out []string
	for p := range strings.SplitSeq(v, ",") {
		if p = strings.Trim(strings.TrimSpace(p), `"`); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}
