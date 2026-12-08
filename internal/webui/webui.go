// Package webui embeds the built web interface (web/build is copied to dist/
// by `make web`). Without a build only a placeholder is embedded and the
// server shows a short notice page instead.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the embedded web interface rooted at its build directory.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // dist is always embedded
	}
	return sub
}
