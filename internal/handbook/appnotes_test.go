package handbook

import (
	"slices"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/catalog"
	"github.com/callmetechie/con10er/internal/appcatalog"
)

// TestAppCatalogNotes: every handbook link in the notes of the official
// app catalog points to an existing article and anchor in both languages.
func TestAppCatalogNotes(t *testing.T) {
	files, err := appcatalog.ReadFS(catalog.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	c, err := appcatalog.Load(files, appcatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := load(t)
	n := 0
	for _, a := range c.Apps {
		for _, note := range a.Notes {
			if note.Handbook == "" {
				continue
			}
			n++
			slug, anchor, _ := strings.Cut(note.Handbook, "#")
			for _, lang := range Languages {
				art, ok := b.Lang(lang).Article(slug)
				if !ok || (anchor != "" && !slices.Contains(sectionIDs(art), anchor)) {
					t.Errorf("%s: %s/%s not found", a.ID, lang, note.Handbook)
				}
			}
		}
	}
	if n == 0 {
		t.Error("no handbook links in the catalog notes")
	}
}
