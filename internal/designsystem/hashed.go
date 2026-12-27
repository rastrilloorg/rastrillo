package designsystem

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"sort"
	"strings"
	"sync"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/internal/vendored"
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
//go:embed samples/*.svg samples/*.json
var samplesFS embed.FS

// galleryAssets is every stylesheet, script and sample picture the
// tree ships, by its plain name: every file an app vendors, one
// stylesheet per theme in place of theme.css, the gallery's own two,
// and the media-grid sample's four pictures. Render writes each once,
// under its hashed name. The vendored files are all here because the
// gallery renders ui's layouts outside ui.Pages, where they link every
// optional script, and a layout that links an asset missing from the
// tree fails the render of every page.
func galleryAssets() map[string][]byte {
	out, _ := ui.VendoredAssets(RootTheme())
	delete(out, "theme.css")
	out["gallery.js"] = GalleryJS()
	out["gallery.css"] = GalleryCSS()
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
// new page with yesterday's cached core.css, a page of new markup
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
// a name as the gallery's own templates write it ("core.css") or as
// ui's layouts do ("static/core.css"), and theme.css, which the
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

// afterTheme is the URL of each stylesheet a page showing hooks links
// after its theme. The tree is static and serves nothing sliced, so a
// page links what ui.Pages links for an app built without Assets, each
// file whole: extras.css, which no whole core.css carries, then the
// page's shell file and the component stylesheets it shows.
func afterTheme(mount string, hooks []string) []string {
	links := []string{assetURL(mount, "extras.css")}
	for _, sheet := range vendored.NeededStylesheets(hooks) {
		links = append(links, assetURL(mount, sheet))
	}
	return links
}

// linkFuncs is asset for one theme's pages, and pageStylesheet and
// pageComponentStylesheets, which ui's layouts and the gallery's own
// page frames link their stylesheets by: core.css whole, then
// afterTheme's files for the hooks the page shows. It returns where
// those hooks go, which executeLinked fills before the page is
// written.
func linkFuncs(mount, theme string) (template.FuncMap, *[]string) {
	shown := new([]string)
	return template.FuncMap{
		"asset": assetFunc(mount, theme),
		"pageStylesheet": func() string {
			return assetURL(mount, "core.css")
		},
		"pageComponentStylesheets": func() []string {
			return afterTheme(mount, *shown)
		},
	}, shown
}

// demoApp is the app every demo shows, the sample brand's name.
const demoApp = "Harbour"

// shellFuncs is galleryFuncs with linkFuncs, for ui's layouts, which
// the gallery renders outside ui.Pages, and siteHead, whose name the head's
// tags carry. The demos have no icons of their own, so it links none.
func shellFuncs(
	locale, mount, theme string,
) (template.FuncMap, *[]string) {
	funcs := galleryFuncs(locale)
	links, shown := linkFuncs(mount, theme)
	maps.Copy(funcs, links)
	funcs["siteHead"] = func() demoHead {
		return demoHead{ui.SiteHead{Name: demoApp}}
	}
	return funcs, shown
}

// demoHead is a demo's siteHead. Only ui.Pages can run a page's blocks for
// the head's tags, so a demo's preview title comes from its data.
type demoHead struct{ ui.SiteHead }

func (head demoHead) Block(name string, data any) (string, error) {
	if name == "share-title" {
		switch page := data.(type) {
		case demoData:
			return page.Title, nil
		case shellData:
			return page.Title, nil
		}
	}
	return head.SiteHead.Block(name, data)
}

// executeLinked executes name against data and returns the page, its
// stylesheets chosen by the hooks it shows: a first run executes it
// against reading to read them, and the second writes the page. A
// page frame reads itself without its body, whose code samples name
// hooks as text that no element of the page carries.
func executeLinked(
	tmpl *template.Template, name string, reading, data any,
	shown *[]string,
) (string, error) {
	var first strings.Builder
	*shown = nil
	if err := tmpl.ExecuteTemplate(&first, name, reading); err != nil {
		return "", err
	}
	*shown = vendored.HooksIn([]byte(first.String()))
	var page strings.Builder
	err := tmpl.ExecuteTemplate(&page, name, data)
	return page.String(), err
}

func galleryAssetFiles() map[string][]byte {
	// Every asset twice. The hashed name is the only one a page links,
	// so a deploy can never pair new HTML with an old cached stylesheet
	// or script: a page asks for exactly the bytes it was rendered
	// against. The plain name is the same bytes, linked by no page, kept
	// for what is not a page of this tree: a reader hotlinking a
	// stylesheet as the Getting Started page invites, and the website's
	// own checks, which look for the stylesheets by name.
	out := map[string][]byte{}
	for name, body := range galleryAssets() {
		out[hashedNames()[name]] = body
		out[name] = body
	}
	// rte's files once each, unhashed, in a directory named for all of
	// them (rteDir says why), for rte-field's preview to load.
	for name, body := range rteFiles() {
		out[rteDir()+"/"+name] = body
	}
	return out
}

// rteFiles is rte.Assets(), every file by its path inside the tree: the
// editor's modules, the vendored ProseMirror bundle under prosemirror/,
// and rte.css. The modules import one another by relative name
// ("./prosemirror/prosemirror.js"), so they cannot each take a hashed
// name the way the root assets do: a renamed file is one its siblings
// no longer find. They are written as they are instead, under rteDir.
var rteFiles = sync.OnceValue(func() map[string][]byte {
	out := map[string][]byte{}
	files := rte.Assets()
	read := func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		out[path] = body
		return nil
	}
	if err := fs.WalkDir(files, ".", read); err != nil {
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
	digest := sha256.New()
	for _, name := range names {
		// The path, a separator no path holds, then the content's own
		// hash: one unambiguous record per file, so two different trees
		// cannot write the same stream.
		sum := sha256.Sum256(files[name])
		digest.Write([]byte(name))
		digest.Write([]byte{0})
		digest.Write(sum[:])
	}
	return "rte/" + hex.EncodeToString(digest.Sum(nil))[:12]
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
