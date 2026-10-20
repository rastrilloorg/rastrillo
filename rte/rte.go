// Package rte is the rich-text editor: ProseMirror, vendored, and the small
// modules that mount it over a form field. It knows nothing about the app that
// uses it — the first app to adopt it supplies its own codec and atoms, and
// the package is shaped to be copied into Rastrillo once proven (UPSTREAM.md).
//
// Standard library and golang.org/x/net/html only (the codecs need a real
// HTML5 parser), and its JavaScript imports only its own files.
// TestRTEImportsNothingFromTheApp holds both.
package rte

import (
	"embed"
	"io/fs"
)

//go:embed static
var staticFS embed.FS

// Files is every file the editor serves, rooted at static/. An app serves each
// at a URL of its choosing; the first consumer of this package uses
// /static/rte/<path>.
func Files() fs.FS {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		// fs.Sub fails only on an invalid path, and "static" is a constant.
		panic(err)
	}
	return sub
}

//go:embed styles
var stylesFS embed.FS

// Styles is the editor's stylesheets, one per component, rooted at styles/.
// An app concatenates them into its own bundle ahead of its editor styles.
func Styles() fs.FS {
	sub, err := fs.Sub(stylesFS, "styles")
	if err != nil {
		panic(err)
	}
	return sub
}
