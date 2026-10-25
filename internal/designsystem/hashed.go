package designsystem

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/rte"
	"amadan.net/rastrillo/rastrillo/ui"
)

// samplesFS is the pictures the media-grid sample shows: four small
// SVGs drawn by hand, because a component that holds images cannot be
// shown holding none, and a photograph would weigh more than the rest
// of the tree's furniture put together. They are assets like the
// stylesheets, written once under a hashed name, and a sample names
// them through sampleImages rather than by path, so the HTML tab shows
// an app's own route and only the preview loads the gallery's file.
//
//go:embed samples/*.svg
var samplesFS embed.FS

// galleryAssets is every stylesheet, script and sample picture the
// tree ships, by its plain name: the framework's, one stylesheet per
// theme, the gallery's own two, and the media-grid sample's four
// pictures. Render writes each once, under its hashed name.
func galleryAssets() map[string][]byte {
	out := map[string][]byte{
		"tokens.css":   ui.TokensCSS(),
		"rastrillo.js": ui.ShimJS(),
		"busy.js":      ui.BusyJS(),
		"light.js":     ui.LightJS(),
		"anchor.js":    ui.AnchorJS(),
		"shell.js":     ui.ShellJS(),
		"shell.css":    ui.ShellCSS(),
		"select.js":    ui.SelectJS(),
		"datetime.js":  ui.DatetimeJS(),
		"calendar.js":  ui.CalendarJS(),
		"gallery.js":   GalleryJS(),
		"gallery.css":  GalleryCSS(),
	}
	for _, theme := range ui.ThemeNames() {
		if css, ok := ui.ThemeCSS(theme); ok {
			out["theme-"+theme+".css"] = css
		}
	}
	pictures, err := fs.ReadDir(samplesFS, "samples")
	if err != nil {
		panic("designsystem: listing the sample pictures: " + err.Error())
	}
	for _, p := range pictures {
		body, err := fs.ReadFile(samplesFS, "samples/"+p.Name())
		if err != nil {
			panic("designsystem: reading " + p.Name() + ": " + err.Error())
		}
		out[p.Name()] = body
	}
	return out
}

// hashedNames maps each asset's plain name to the name it is written
// under: name.<16 hex of its sha256>.ext. The tree is served by a static
// edge that caches assets, and with plain names a deploy could pair a
// new page with yesterday's cached tokens.css, a page of new markup
// drawn by old rules. A name that changes whenever the bytes do cannot
// be served stale. The name is rastrillo.Assets' own, read off its Path
// rather than computed again here, so the gallery and every scaffolded
// app spell a hashed asset one way. The bytes are embedded, so this is
// worked out once per process and every render of the tree agrees.
var hashedNames = sync.OnceValue(func() map[string]string {
	assets := galleryAssets()
	fsys := fstest.MapFS{}
	for name, body := range assets {
		fsys[name] = &fstest.MapFile{Data: body}
	}
	paths := rastrillo.NewAssets(fsys)
	out := make(map[string]string, len(assets))
	for name := range assets {
		out[name] = strings.TrimPrefix(paths.Path(name), "/")
	}
	return out
})

// assetURL is the address a page links an asset by: the hashed name
// under the mount. A name the tree does not ship panics, because it is
// a typo in this package's own templates, and a page linking a file
// that is not there renders unstyled with no other sign of it.
func assetURL(mount, name string) string {
	hashed, ok := hashedNames()[name]
	if !ok {
		panic(fmt.Sprintf("designsystem: no asset %q in the tree", name))
	}
	return mount + "/" + hashed
}

// assetFunc is the asset template func for one theme's pages. It takes
// a name as the gallery's own templates write it ("tokens.css") or as
// ui's layouts do ("static/tokens.css"), and theme.css, which the
// layouts link and an app vendors as one file, is this theme's own
// stylesheet.
func assetFunc(mount, theme string) func(string) string {
	return func(p string) string {
		name := strings.TrimPrefix(p, "static/")
		if name == "theme.css" {
			name = "theme-" + theme + ".css"
		}
		return assetURL(mount, name)
	}
}

// rteFiles is rte.Assets(), every file by its path inside the tree: the
// editor's modules, the vendored ProseMirror bundle under prosemirror/,
// and rte.css. The modules import one another by relative name
// ("./prosemirror/prosemirror.js"), so they cannot each take a hashed
// name the way the root assets do: a renamed file is one its siblings
// no longer find. They are written as they are instead, under rteDir.
var rteFiles = sync.OnceValue(func() map[string][]byte {
	out := map[string][]byte{}
	err := fs.WalkDir(rte.Assets(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(rte.Assets(), p)
		if err != nil {
			return err
		}
		out[p] = body
		return nil
	})
	if err != nil {
		panic("designsystem: reading rte.Assets(): " + err.Error())
	}
	return out
})

// rteDir is the directory rteFiles are written under: rte/ and the
// first 12 hex of a sha256 over every file's path and bytes. It is one
// hashed name for the whole tree at once, for the reason hashedNames
// gives: the static edge caches assets, and a release that changes any
// module gets a new directory, rather than a page of new markup booting
// yesterday's cached editor. Twelve hex is plenty for a directory that
// changes once a release; the root assets' sixteen are rastrillo.Assets'
// spelling, and this directory is not one of its names.
var rteDir = sync.OnceValue(func() string {
	files := rteFiles()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		// The path, a separator no path holds, then the content's own
		// hash: one unambiguous record per file, so two different trees
		// cannot write the same stream.
		sum := sha256.Sum256(files[name])
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(sum[:])
	}
	return "rte/" + hex.EncodeToString(h.Sum(nil))[:12]
})

// rteURL is the address a preview links one of rte's files by. Like
// assetURL, a name the tree does not ship panics, rather than render a
// preview whose editor never arrives.
func rteURL(mount, name string) string {
	if _, ok := rteFiles()[name]; !ok {
		panic(fmt.Sprintf("designsystem: no rte file %q in the tree", name))
	}
	return mount + "/" + rteDir() + "/" + name
}
