package handbook

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/callmetechie/con10er/docs/handbuch"
)

// The content checks below run in CI: every article exists in both
// languages with valid front matter and the same anchors, and every link,
// related article, diagram and app route resolves.

func load(t *testing.T) *Book {
	t.Helper()
	b, err := Load(handbuch.Content)
	if err != nil {
		var ce *ContentError
		if errors.As(err, &ce) {
			for _, p := range ce.Problems {
				t.Error(p)
			}
			t.FailNow()
		}
		t.Fatal(err)
	}
	return b
}

func TestContentBothLanguages(t *testing.T) {
	b := load(t)
	de, en := b.Lang("de"), b.Lang("en")
	if len(de.Articles()) < 10 {
		t.Fatalf("only %d articles", len(de.Articles()))
	}
	if len(de.Chapters) != len(en.Chapters) {
		t.Fatalf("chapters: de %d, en %d", len(de.Chapters), len(en.Chapters))
	}
	for i, c := range de.Chapters {
		if en.Chapters[i].Slug != c.Slug {
			t.Errorf("chapter order differs: %s vs %s", c.Slug, en.Chapters[i].Slug)
		}
		if len(c.Articles) == 0 {
			t.Errorf("chapter %s has no articles", c.Slug)
		}
	}
	for _, pair := range [][2]*Library{{de, en}, {en, de}} {
		for _, a := range pair[0].Articles() {
			o, ok := pair[1].Article(a.Slug)
			if !ok {
				t.Errorf("%s/%s fehlt in %s", a.Lang, a.Slug, pair[1].Lang)
				continue
			}
			if o.Order != a.Order || o.OpenIn != a.OpenIn || o.Planned != a.Planned ||
				!slices.Equal(o.Related, a.Related) || !slices.Equal(o.Runtimes, a.Runtimes) {
				t.Errorf("%s: order, open_in, status, related or runtimes differ between languages", a.Slug)
			}
			if !slices.Equal(sectionIDs(a), sectionIDs(o)) {
				t.Errorf("%s: anchors differ: %s %v, %s %v", a.Slug, a.Lang, sectionIDs(a), o.Lang, sectionIDs(o))
			}
		}
	}
}

func sectionIDs(a *Article) []string {
	var ids []string
	for _, h := range a.TOC {
		ids = append(ids, h.ID)
	}
	return ids
}

func TestContentLinks(t *testing.T) {
	b := load(t)
	assets, _ := fs.Glob(handbuch.Content, "assets/*.svg")
	for _, lang := range Languages {
		l := b.Lang(lang)
		resolve := func(from *Article, ref string) bool {
			slug, anchor, _ := strings.Cut(ref, "#")
			if slug == "" {
				slug = from.Slug
			}
			a, ok := l.Article(slug)
			if !ok {
				return false
			}
			return anchor == "" || slices.Contains(sectionIDs(a), anchor)
		}
		for _, a := range l.Articles() {
			for _, r := range a.Related {
				if !resolve(a, r) {
					t.Errorf("%s/%s: related %q not found", lang, a.Slug, r)
				}
			}
			for _, r := range a.Links {
				if !resolve(a, r) {
					t.Errorf("%s/%s: link %q not found", lang, a.Slug, r)
				}
			}
			routes := slices.Clone(a.Routes)
			if a.OpenIn != "" {
				routes = append(routes, a.OpenIn)
			}
			for _, r := range routes {
				if !routeExists(t, r) {
					t.Errorf("%s/%s: app route %q does not exist", lang, a.Slug, r)
				}
			}
			for _, img := range a.Images {
				if !slices.Contains(assets, "assets/"+img) {
					t.Errorf("%s/%s: diagram %q missing", lang, a.Slug, img)
				}
			}
		}
		if len(l.Glossary()) < 10 {
			t.Errorf("%s: glossary has only %d terms", lang, len(l.Glossary()))
		}
	}
}

func TestContextHelpAnchors(t *testing.T) {
	// The web interface maps pages and fields to handbook anchors
	// (web/src/lib/help.ts); every target must exist.
	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "lib", "help.ts"))
	if err != nil {
		t.Fatal(err)
	}
	b := load(t)
	n := 0
	for line := range strings.Lines(string(raw)) {
		_, ref, ok := strings.Cut(line, "ref: '")
		if !ok {
			continue
		}
		ref, _, _ = strings.Cut(ref, "'")
		n++
		slug, anchor, _ := strings.Cut(ref, "#")
		for _, lang := range Languages {
			a, ok := b.Lang(lang).Article(slug)
			if !ok || (anchor != "" && !slices.Contains(sectionIDs(a), anchor)) {
				t.Errorf("help.ts: %s/%s not found", lang, ref)
			}
		}
	}
	if n < 10 {
		t.Errorf("only %d help targets found in help.ts", n)
	}
}

// routeExists checks a path against the SvelteKit routes of the app.
func routeExists(t *testing.T, route string) bool {
	t.Helper()
	route, _, _ = strings.Cut(route, "?")
	route, _, _ = strings.Cut(route, "#")
	dir := filepath.Join("..", "..", "web", "src", "routes", "(app)")
	for seg := range strings.SplitSeq(strings.Trim(route, "/"), "/") {
		if seg == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, seg)); err == nil {
			dir = filepath.Join(dir, seg)
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false
		}
		found := false
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), "[") {
				dir, found = filepath.Join(dir, e.Name()), true
				break
			}
		}
		if !found {
			return false
		}
	}
	_, err := os.Stat(filepath.Join(dir, "+page.svelte"))
	return err == nil
}

func TestRenderIsSafe(t *testing.T) {
	out, errs := render("de", "Text mit <script>alert(1)</script> und **fett <b>** und `<code>`\n\n[x](javascript:alert(1))\n\n<div>roh</div>")
	if strings.Contains(out.html, "<script") || strings.Contains(out.html, "<div>roh") || strings.Contains(out.html, "javascript:") {
		t.Fatalf("unsafe html: %s", out.html)
	}
	if !strings.Contains(out.html, "&lt;script&gt;") || !strings.Contains(out.html, "<code>&lt;code&gt;</code>") {
		t.Fatalf("escaping: %s", out.html)
	}
	if len(errs) != 2 {
		t.Fatalf("errors: %v", errs)
	}
}

func TestRenderBlocks(t *testing.T) {
	src := "Intro mit [Link](hb:stacks/x#y) und [App](app:/stacks).\n\n## Teil {#teil}\n\n1. Eins\n2. Zwei\n  weiter\n\n- a\n- b\n\n" +
		"> [!TIPP]\n> Ein Tipp.\n\n```yaml Titel\nservices:\n  web:\n    image: \"nginx\"\n```\n\n| A | B |\n|---|---|\n| 1 | 2 |\n\n![Bild](a.svg)\n"
	out, errs := render("de", src)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	for _, want := range []string{
		`<a href="/handbook/stacks/x#y">Link</a>`, `<a class="hb-open" href="/stacks">App`, `<h2 id="teil">Teil</h2>`,
		`<span class="hb-step-no" aria-hidden="true">2</span><span class="hb-step-body">Zwei weiter</span>`,
		`<aside class="hb-callout hb-callout-tip">`, `<b class="hb-callout-title">Tipp</b>`, `<span class="hb-k">image</span>: <span class="hb-s">&#34;nginx&#34;</span>`,
		`data-hb-copy>Kopieren</button>`, `<td>2</td>`, `<img src="/handbook-assets/a.svg" alt="Bild">`,
	} {
		if !strings.Contains(out.html, want) {
			t.Errorf("missing %q in\n%s", want, out.html)
		}
	}
	if len(out.sections) != 2 || out.sections[1].ID != "teil" || !strings.Contains(out.sections[1].Text, "Ein Tipp") {
		t.Fatalf("sections: %+v", out.sections)
	}
	if !strings.HasPrefix(out.sections[1].Source, "## Teil {#teil}") {
		t.Fatalf("source: %q", out.sections[1].Source)
	}
	// A list after a code block keeps counting where the text says.
	cont, errs := render("de", "1. Eins\n\n```bash\nls\n```\n\n2. Zwei\n3. Drei\n")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	for _, want := range []string{`<ol class="hb-steps" start="2">`, `<span class="hb-step-no" aria-hidden="true">3</span><span class="hb-step-body">Drei</span>`} {
		if !strings.Contains(cont.html, want) {
			t.Errorf("missing %q in\n%s", want, cont.html)
		}
	}
	if _, errs := render("de", "## Ohne Anker\n"); len(errs) != 1 {
		t.Fatalf("missing anchor not reported: %v", errs)
	}
}

func TestSearch(t *testing.T) {
	fsys := fstest.MapFS{
		"de/backups/_kapitel.md": {Data: []byte("---\ntitle: Backups\norder: 1\n---\n")},
		"de/backups/ziele.md": {Data: []byte("---\ntitle: Ziele\nsummary: Wohin Backups gehen.\n---\nEinleitung.\n\n" +
			"## SFTP-Ziel einrichten {#sftp}\n\nFür ein SFTP-Ziel erzeugt CON10ER einen SSH-Schlüssel.\n\n## S3 {#s3}\n\nBuckets bei Anbietern.\n")},
		"de/glossar/_kapitel.md":  {Data: []byte("---\ntitle: Glossar\norder: 2\n---\n")},
		"de/glossar/begriffe.md":  {Data: []byte("---\ntitle: Begriffe\nsummary: Alle Begriffe.\n---\n## SFTP {#sftp}\n\nDateiübertragung über SSH.\n")},
		"de/_synonyme.txt":        {Data: []byte("sftp, storage-box\n")},
		"en/backups/_kapitel.md":  {Data: []byte("---\ntitle: Backups\norder: 1\n---\n")},
		"en/glossar/_kapitel.md":  {Data: []byte("---\ntitle: Glossary\norder: 2\n---\n")},
		"en/glossar/begriffe.md":  {Data: []byte("---\ntitle: Terms\nsummary: All terms.\n---\n")},
		"en/backups/ziele.md":     {Data: []byte("---\ntitle: Targets\nsummary: Where backups go.\n---\nText.\n")},
		"assets/placeholder.svg":  {Data: []byte("<svg/>")},
		"en/_synonyme.txt":        {Data: []byte("")},
		"de/backups/_ignored.txt": {Data: []byte("")},
	}
	b, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	res := b.Lang("de").Search("sftp schlüssel", 10)
	if len(res.Hits) != 1 || res.Hits[0].Ref != "backups/ziele#sftp" || res.Hits[0].Title != "SFTP-Ziel einrichten" {
		t.Fatalf("hits: %+v", res.Hits)
	}
	var marked []string
	for _, s := range res.Hits[0].Snippet {
		if s.Match {
			marked = append(marked, s.Text)
		}
	}
	if !slices.Equal(marked, []string{"SFTP", "Schlüssel"}) {
		t.Fatalf("marked: %v", marked)
	}
	if !slices.Contains(res.AlsoFound, "SSH-Schlüssel") {
		t.Fatalf("also found: %v", res.AlsoFound)
	}
	if len(res.Glossary) != 1 || res.Glossary[0].Term != "SFTP" {
		t.Fatalf("glossary: %+v", res.Glossary)
	}
	// Synonyms find the section too.
	if res := b.Lang("de").Search("storage-box", 10); len(res.Hits) == 0 || res.Hits[0].Ref != "backups/ziele#sftp" {
		t.Fatalf("synonym: %+v", res.Hits)
	}
	if res := b.Lang("en").Search("", 10); len(res.Hits) != 0 {
		t.Fatal("empty query")
	}
}
