// Package catalog embeds the official app catalog of CON10ER (M33):
// catalog.yaml, one directory per app under apps/ and the signature
// (MANIFEST, MANIFEST.sig). internal/appcatalog reads and checks it; the
// format is described in docs/app-vorlagen.md. After a change run
// scripts/sign-catalog sign (the signature covers every file).
package catalog

import "embed"

// Files holds the catalog.
//
//go:embed catalog.yaml MANIFEST MANIFEST.sig apps
var Files embed.FS
