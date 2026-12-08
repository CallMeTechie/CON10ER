package server

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// placeholderHTML is served when the binary was built without the web interface.
const placeholderHTML = `<!doctype html>
<html lang="de"><head><meta charset="utf-8"><title>CON10ER</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>body{margin:0;min-height:100vh;display:grid;place-items:center;background:#101828;color:#F8FAFC;font:16px/1.5 system-ui,sans-serif}
main{max-width:32rem;padding:2rem}h1{font-size:2rem;margin:0 0 .5rem}h1 span{color:#22C1F1}code{color:#2DD4BF}</style></head>
<body><main><h1>CON<span>10</span>ER</h1>
<p>Der Server läuft, aber dieses Binary enthält keine Weboberfläche.</p>
<p>Baue sie mit <code>make web</code> und danach den Server neu.</p></main></body></html>
`

// spaHandler serves the single-page app: existing files directly, every other
// path without a file extension falls back to index.html (client-side routing).
func spaHandler(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" && name != "index.html" && fsys != nil {
			if info, err := fs.Stat(fsys, name); err == nil && !info.IsDir() {
				serveFile(w, r, fsys, name, info.ModTime())
				return
			}
			if path.Ext(name) != "" {
				http.NotFound(w, r)
				return
			}
		}

		// SPA entry point; must never be cached so new releases load at once.
		w.Header().Set("Cache-Control", "no-cache")
		if fsys != nil {
			if data, err := fs.ReadFile(fsys, "index.html"); err == nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(data))
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", time.Time{}, strings.NewReader(placeholderHTML))
	})
}

func serveFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string, mod time.Time) {
	f, err := fsys.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()
	rs, ok := f.(interface {
		Read([]byte) (int, error)
		Seek(int64, int) (int64, error)
	})
	if !ok {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		rs = bytes.NewReader(data)
	}
	if strings.HasPrefix(name, "_app/immutable/") {
		// Content-hashed build output.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	http.ServeContent(w, r, name, mod, rs)
}
