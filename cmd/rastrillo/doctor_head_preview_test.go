package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A chat app takes the first image it reads, so site-head, near the top,
// would put the drawn card over the app's own. Nothing is inserted until
// the app has moved its tags to the blocks site-head reads.
func TestFixKeepsAnAppsOwnPreview(t *testing.T) {
	const image = `<meta property="og:image" content="{{.Cover}}">`
	head := `{{define "head"}}` + "\n%s\n{{end}}\n"
	for name, test := range map[string]struct {
		file, old, with, tag, says string
	}{
		"a page's image": {"about.html", "", fmt.Sprintf(head, image), image,
			fmt.Sprintf(doctorPreviewBlock, "image")},
		"a page's title": {"about.html", "", fmt.Sprintf(head,
			`<meta content="x" property='twitter:title'>`), "<meta",
			fmt.Sprintf(doctorPreviewBlock, "share-title")},
		"a page's description": {"about.html", "", fmt.Sprintf(head,
			`<meta name="description" content="x">`), "<meta",
			fmt.Sprintf(doctorPreviewBlock, "description")},
		"a part of a head": {"parts.html", "", `{{define "cards"}}` +
			"\n" + image + "{{end}}", image,
			fmt.Sprintf(doctorPreviewBlock, "image")},
		"a tag site-head writes itself": {"about.html", "", fmt.Sprintf(
			head, `<meta property="og:site_name" content="x">`), "<meta",
			doctorPreviewOwn},
		"an article's type": {"about.html", "", fmt.Sprintf(head,
			`<meta property="og:type" content="article">`), "<meta",
			doctorPreviewType},
		"a tag of another kind": {"about.html", "", fmt.Sprintf(head,
			`<meta name="twitter:site" content="@club">`), "<meta",
			doctorPreviewKeep},
		"the layout's head block": {"layout.html",
			`{{block "head" .}}{{end}}`,
			`{{block "head" .}}` + image + `{{end}}`, image,
			fmt.Sprintf(doctorPreviewBlock, "image")},
		"the layout's own line": {"layout.html", "</head>",
			image + "\n</head>", image,
			fmt.Sprintf(doctorPreviewBlock, "image")},
	} {
		t.Run(name, func(t *testing.T) {
			dir, code := headApp(t, accounts058)
			path := filepath.Join(code, "templates", test.file)
			if test.old == "" {
				mustWrite(t, path, test.with)
			} else {
				edit058(t, path, test.old, test.with)
			}
			line := lineNumber(t, readScaffold(t, path), test.tag)
			before := readScaffold(t, layoutOf(dir))
			says(t, doctored(t, dir), fmt.Sprintf(
				"internal/club/templates/%s:%d: %s", test.file, line,
				test.says), "internal/club/templates/layout.html: "+
				doctorHeadPreview)
			fixed(t, dir, false)
			if readScaffold(t, layoutOf(dir)) != before {
				t.Error("-fix put site-head before the app's own preview")
			}
		})
	}
}

// A page with a head of its own is not drawn in the layout, and a tag in
// a comment is not written.
func TestFixIgnoresPreviewTagsElsewhere(t *testing.T) {
	dir, code := headApp(t, accounts058)
	const tag = `<meta property="og:image" content="x">`
	mustWrite(t, filepath.Join(code, "templates", "landing.html"),
		"<!doctype html><html><head>"+tag+"</head></html>")
	mustWrite(t, filepath.Join(code, "templates", "about.html"),
		"{{/* "+tag+" */}}")
	fixed(t, dir, false)
	if !strings.Contains(readScaffold(t, layoutOf(dir)), "site-head") {
		t.Error("-fix did not edit the layout")
	}
}

// Every block doctor sends a tag to is one the partial reads.
func TestPreviewBlocksAreThePartials(t *testing.T) {
	for _, tag := range slices.Sorted(maps.Keys(previewBlocks)) {
		if !slices.Contains(headTemplates, previewBlocks[tag]) {
			t.Errorf("%s: site-head reads no %q", tag, previewBlocks[tag])
		}
	}
}
