// Package web holds the browser front end of YaWMS. Its build output in dist/
// is embedded into the yawms binary; the session Child serves it
// (server/internal/child).
//
// dist/ is built from src/ (TypeScript, CSS) and public/ (copied as is) and
// is not checked in. Build it before building the server:
//
//	cd web
//	npm ci          # once, and after package.json changes
//	npm run build   # type check, then bundle into dist/
//
// Without it the server does not compile ("pattern dist: no matching files found").
//
// This directory is its own small Go module only so that the server module
// can embed it: go:embed cannot reach outside a module. server/go.mod points
// to it with a replace directive.
package web

import (
	"embed"
	"io/fs"
)

//go:embed dist
var files embed.FS

// Public contains the built files, e.g. "login.html" and "assets/login.js".
var Public = mustSub(files, "dist")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
