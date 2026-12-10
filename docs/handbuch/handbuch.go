// Package handbuch embeds the sources of the integrated handbook: articles in
// de/ and en/ (one directory per chapter, _kapitel.md with its title and
// order) and the diagrams in assets/. internal/handbook renders them.
package handbuch

import "embed"

// Content holds de/, en/ and assets/.
//
//go:embed all:de all:en assets
var Content embed.FS
