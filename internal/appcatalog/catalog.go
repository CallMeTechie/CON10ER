package appcatalog

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Limits of a catalog.
const (
	MaxFiles     = 1000
	MaxTotalSize = 4 << 20
	maxApps      = 200
)

// IndexFile describes the catalog.
const IndexFile = "catalog.yaml"

// Meta is catalog.yaml.
type Meta struct {
	Name        string `yaml:"name"`
	Version     string `yaml:"version"`
	Description Text   `yaml:"description"`
	// Order lists app ids in the order of the tiles; the rest follows by name.
	Order []string `yaml:"order"`
}

// Catalog is a loaded catalog.
type Catalog struct {
	Meta
	Apps []*Template
	// Problems are apps that could not be read (the rest is usable).
	Problems     []string
	Verification Verification
}

// App returns a template by id.
func (c *Catalog) App(id string) (*Template, bool) {
	i := slices.IndexFunc(c.Apps, func(t *Template) bool { return t.ID == id })
	if i < 0 {
		return nil, false
	}
	return c.Apps[i], true
}

// ReadFS collects the files of a catalog below root.
func ReadFS(fsys fs.FS, root string) (map[string][]byte, error) {
	files := map[string][]byte{}
	total := 0
	err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
		if !IsCatalogFile(rel) {
			return nil
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		total += len(b)
		if len(files) >= MaxFiles || total > MaxTotalSize {
			return errors.New("der Katalog ist zu groß")
		}
		files[rel] = b
		return nil
	})
	return files, err
}

// IsCatalogFile reports whether a file belongs to the catalog: catalog.yaml,
// the signature files and everything under apps/ (except hidden files).
func IsCatalogFile(rel string) bool {
	switch rel {
	case IndexFile, ManifestFile, SignatureFile:
		return true
	}
	if !strings.HasPrefix(rel, "apps/") {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

// FilterFiles keeps the files that belong to a catalog (e.g. of a Git
// repository that holds more).
func FilterFiles(files map[string][]byte) map[string][]byte {
	out := map[string][]byte{}
	for p, b := range files {
		if IsCatalogFile(p) {
			out[p] = b
		}
	}
	return out
}

// Options of Load.
type Options struct {
	// Keys are the trusted public keys.
	Keys []ed25519.PublicKey
	// RequireSignature refuses unsigned catalogs.
	RequireSignature bool
}

// Load checks the signature and reads the templates.
func Load(files map[string][]byte, o Options) (*Catalog, error) {
	v, err := Verify(files, o.Keys)
	if err != nil {
		return nil, err
	}
	if o.RequireSignature && v.State != Signed {
		return nil, ErrSignatureMissing
	}
	c := &Catalog{Verification: v}
	idx, ok := files[IndexFile]
	if !ok {
		return nil, errors.New("catalog.yaml fehlt")
	}
	if err := yaml.Unmarshal(idx, &c.Meta); err != nil {
		return nil, fmt.Errorf("catalog.yaml: %w", err)
	}
	if strings.TrimSpace(c.Name) == "" {
		return nil, errors.New("catalog.yaml: name fehlt")
	}
	dirs := map[string]bool{}
	for p := range files {
		if rest, ok := strings.CutPrefix(p, "apps/"); ok {
			if d, _, ok := strings.Cut(rest, "/"); ok {
				dirs[d] = true
			}
		}
	}
	names := make([]string, 0, len(dirs))
	for d := range dirs {
		names = append(names, d)
	}
	sort.Strings(names)
	if len(names) > maxApps {
		return nil, errors.New("zu viele Vorlagen im Katalog")
	}
	for _, d := range names {
		base := path.Join("apps", d)
		tpl, ok1 := files[base+"/template.yaml"]
		comp, ok2 := files[base+"/compose.yaml"]
		if !ok1 || !ok2 {
			c.Problems = append(c.Problems, d+": template.yaml oder compose.yaml fehlt")
			continue
		}
		t, err := ParseTemplate(tpl, comp)
		if err != nil {
			c.Problems = append(c.Problems, d+": "+err.Error())
			continue
		}
		if t.ID != d {
			c.Problems = append(c.Problems, d+": id passt nicht zum Verzeichnis")
			continue
		}
		// A missing or refused logo leaves the app usable with its text icon.
		if t.Icon.SVG != "" {
			logo, ok := files[base+"/"+t.Icon.SVG]
			switch {
			case !ok:
				c.Problems = append(c.Problems, d+": "+t.Icon.SVG+" fehlt")
			default:
				if err := CheckSVG(logo); err != nil {
					c.Problems = append(c.Problems, d+": "+err.Error())
				} else {
					t.Logo = logo
				}
			}
		}
		c.Apps = append(c.Apps, t)
	}
	rank := func(id string) int {
		if i := slices.Index(c.Order, id); i >= 0 {
			return i
		}
		return len(c.Order)
	}
	sort.SliceStable(c.Apps, func(i, j int) bool {
		ri, rj := rank(c.Apps[i].ID), rank(c.Apps[j].ID)
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(c.Apps[i].Name) < strings.ToLower(c.Apps[j].Name)
	})
	return c, nil
}

// Bundle is a catalog as one JSON file (for updates of the official
// catalog from a URL): path → content.
type Bundle struct {
	Files map[string]string `json:"files"`
}

// StringFiles converts file contents to strings.
func StringFiles(files map[string][]byte) map[string]string {
	out := make(map[string]string, len(files))
	for p, b := range files {
		out[p] = string(b)
	}
	return out
}

// ByteFiles converts file contents to bytes and drops what does not
// belong to a catalog.
func ByteFiles(files map[string]string) map[string][]byte {
	out := make(map[string][]byte, len(files))
	for p, s := range files {
		if IsCatalogFile(p) {
			out[p] = []byte(s)
		}
	}
	return out
}
