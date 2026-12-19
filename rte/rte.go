// Package rte is Rastrillo's rich-text editor for form fields: ProseMirror,
// vendored, the small modules that mount it over a <textarea>, and the Go
// half that the server trusts.
//
// A Field says what one field allows (which line kinds and marks, one line
// or many, the app's atoms) and whether it is stored as HTML or Markdown. The
// same value drives both halves: ui's rte-field partial draws the textarea
// and hidden toolbar from it, rte-field.js (served from Assets) mounts the
// editor over them, and on the server NormalizeFor or Normalize rewrites
// every submitted value into the field's stored form, Render draws a stored
// value as HTML and Text gives its words. Each format has a JS codec for the
// editor and a Go codec for the server, held byte for byte to the same
// fixtures. docs/site/reference/rte.md is the guide.
//
// It began as a copy of another app's editor, and keeps the shared modules
// close enough for that app to adopt this package; UPSTREAM.md records where
// it came from and every deliberate difference.
//
// Standard library and golang.org/x/net/html only (the codecs need a real
// HTML5 parser), and its JavaScript imports only its own files.
// TestRTEImportsNothingFromTheApp holds both.
package rte

import (
	"bytes"
	"embed"
	"io"
	"io/fs"
	"slices"
	"sync"
	"time"
)

//go:embed static
var staticFS embed.FS

// Files is every file the editor serves, rooted at static/, without rte.css.
// Most apps serve Assets instead; Files is for one that bundles the modules
// itself.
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

// cssName is the one stylesheet Assets serves beside the editor's modules.
const cssName = "rte.css"

// cssOrder is the order the stylesheets are joined in: ProseMirror's own rules
// first, then the editor's box and its popovers, then rastrillo.css, which
// maps the editor's custom properties onto Rastrillo's tokens and so has to
// come after the rules that read them.
var cssOrder = []string{"prosemirror.css", "editor.css", "popover.css", "rastrillo.css"}

// builtCSS is rte.css, joined once: the stylesheets are embedded, so the
// bytes cannot change while the process runs.
var builtCSS = sync.OnceValue(func() []byte {
	var builder bytes.Buffer
	for _, name := range cssOrder {
		src, err := fs.ReadFile(Styles(), name)
		if err != nil {
			// Every name above is embedded with the package.
			panic(err)
		}
		builder.Write(src)
		if !bytes.HasSuffix(src, []byte("\n")) {
			builder.WriteByte('\n')
		}
	}
	return builder.Bytes()
})

// Assets is everything a page needs for the editor, as one file tree to
// serve: every file of Files(), and rte.css, the editor's stylesheets joined
// in the one order that works and mapped onto Rastrillo's tokens. An app
// serves it behind rastrillo.NewAssets so the two entry points get
// content-hashed URLs:
//
//	a := rastrillo.NewAssets(rte.Assets())
//	mux.Handle("GET /rte/", http.StripPrefix("/rte/", a.Handler()))
//
// and links rte.css and rte-field.js from its layout at "/rte"+a.Path(name):
// Path knows nothing of the mount, so without the prefix both 404 and the
// editor never mounts. The modules import each other by relative name, which
// the handler serves unhashed with no-cache, so only the entry points need a
// hashed URL.
func Assets() fs.FS {
	return assetsFS{files: Files(), css: builtCSS()}
}

// assetsFS is Files() with rte.css laid over its root. It is a small FS of its
// own rather than a testing/fstest.MapFS, which belongs in tests, not in an
// app's binary, and rather than a copy of Files() in memory, which would hold
// the vendored ProseMirror bundle twice.
type assetsFS struct {
	files fs.FS
	css   []byte
}

func (assets assetsFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	switch name {
	case cssName:
		return &cssFile{Reader: bytes.NewReader(assets.css), size: int64(len(assets.css))}, nil
	case ".":
		file, err := assets.files.Open(name)
		if err != nil {
			return nil, err
		}
		dir, ok := file.(fs.ReadDirFile)
		if !ok {
			file.Close()
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
		}
		return &rootDir{ReadDirFile: dir, css: cssInfo{size: int64(len(assets.css))}}, nil
	}
	return assets.files.Open(name)
}

// cssFile is rte.css opened. A bytes.Reader gives it Seek and ReadAt, which
// http.FileServer and http.ServeContent use for ranges.
type cssFile struct {
	*bytes.Reader
	size int64
}

func (file *cssFile) Stat() (fs.FileInfo, error) { return cssInfo{size: file.size}, nil }
func (file *cssFile) Close() error               { return nil }

// cssInfo describes rte.css. Its time is the zero time, as an embedded file's
// is: the bytes are fixed for the life of the process.
type cssInfo struct{ size int64 }

func (info cssInfo) Name() string               { return cssName }
func (info cssInfo) Size() int64                { return info.size }
func (info cssInfo) Mode() fs.FileMode          { return 0o444 }
func (info cssInfo) ModTime() time.Time         { return time.Time{} }
func (info cssInfo) IsDir() bool                { return false }
func (info cssInfo) Sys() any                   { return nil }
func (info cssInfo) Type() fs.FileMode          { return 0 }
func (info cssInfo) Info() (fs.FileInfo, error) { return info, nil }

// rootDir is the root of Files() with rte.css among its entries, in name
// order, so a listing (fs.WalkDir, a directory index) sees the file Open
// serves.
type rootDir struct {
	fs.ReadDirFile
	css     cssInfo
	entries []fs.DirEntry // nil until the first ReadDir
	read    bool
	at      int
}

func (dir *rootDir) ReadDir(count int) ([]fs.DirEntry, error) {
	if !dir.read {
		all, err := dir.ReadDirFile.ReadDir(-1)
		if err != nil {
			return nil, err
		}
		index, _ := slices.BinarySearchFunc(all, cssName, func(entry fs.DirEntry, name string) int {
			switch {
			case entry.Name() < name:
				return -1
			case entry.Name() > name:
				return 1
			}
			return 0
		})
		dir.entries = slices.Insert(all, index, fs.DirEntry(dir.css))
		dir.read = true
	}
	rest := dir.entries[dir.at:]
	if count <= 0 {
		dir.at = len(dir.entries)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	rest = rest[:min(count, len(rest))]
	dir.at += len(rest)
	return rest, nil
}
