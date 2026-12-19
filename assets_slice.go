package rastrillo

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/vendored"
)

// slicesOfFile holds the slices cut from one version of a vendored
// stylesheet joined to the files after it, members, by the hook set
// that asked for each and by the hash its URL carries. A sidebar
// page's core.css and a console page's are two records, as they join
// two shell files. source names that version: the hashes of the
// members the app has. A new version of any of them replaces the whole
// record, so no slice of the old rules outlives the rules themselves.
//
// The record grows by one slice per distinct hook set, and hook sets
// and members come from the app's pages, not from requests, so it is
// bounded by the app's pages.
type slicesOfFile struct {
	members    []string
	source     string
	whole      assetInfo
	unreadable bool
	// partial is true when a joined file the app has could not be
	// read, so every slice lacks rules its URL stands for and is sent
	// uncached.
	partial bool
	byHooks map[string]assetInfo
	byHash  map[string]assetInfo
}

// Stylesheet returns the URL path of a vendored stylesheet sliced to
// the rules a page carrying hooks can show, shaped like Path's and
// fingerprinted by the slice's bytes, so a browser caches it as it
// caches any hashed file and pages with the same hooks share it:
//
//	Stylesheet("static/core.css", hooks) → "/static/core.<hash>.css"
//
// core.css's slice carries extras.css's rules too, after its own: the
// files vendored.SlicedFrom names, those the app has, joined. It
// returns Path(name), the whole file, for a file that is not a
// vendored stylesheet or is missing. A file joined to it that is there
// but cannot be read is left out, logged once, and the slices cut
// without it are sent uncached. A stylesheet that
// cannot be sliced is linked whole, joined to the rest: a page styled
// by every rule beats a page with an empty or truncated stylesheet.
// That is logged once per version of the files.
func (assets *Assets) Stylesheet(name string, hooks []string) string {
	return assets.StylesheetWith(name, nil, hooks)
}

// StylesheetWith is Stylesheet with the files in also that the app has
// joined after the rest, sliced with them for hooks, under name's URL:
//
//	StylesheetWith("static/core.css",
//		[]string{"static/shell-sidebar.css"}, hooks)
//
// A page links its shell's rules in its core.css slice this way, in
// one gzip stream with core's, which shares their selectors and
// properties. Only the files vendored.JoinableWith(name) names join;
// any other in also is left out. A page holding the URL once the files
// change gets name, the files SlicedFrom names and every joinable file,
// whole (serveSlice).
func (assets *Assets) StylesheetWith(
	name string, also, hooks []string,
) string {
	if !vendored.Is(name) || path.Ext(name) != ".css" {
		return assets.Path(name)
	}
	members := vendored.SlicedFrom(name)
	for _, file := range vendored.JoinableWith(name) {
		if slices.Contains(also, file) {
			members = append(members, file)
		}
	}
	files, source, failed, err := assets.slicedFrom(members)
	if err != nil {
		return assets.Path(name)
	}
	assets.warnUnjoined(name, failed)
	assets.slicing.Lock()
	defer assets.slicing.Unlock()
	record := assets.slicesOf(members, source, files, len(failed) > 0)
	if record.unreadable {
		return hashedPath(name, record.whole.hash)
	}
	key := hookKey(hooks)
	slice, ok := record.byHooks[key]
	if !ok {
		slice, err = sliceOf(record.whole, key)
		if err != nil {
			record.unreadable = true
			record.byHash[record.whole.hash] = record.whole
			slog.Default().Warn("rastrillo: stylesheet cannot be "+
				"sliced; every page links it whole",
				"file", name, "err", err)
			return hashedPath(name, record.whole.hash)
		}
		if shared, ok := record.byHash[slice.hash]; ok {
			slice = shared
		}
		record.byHooks[key] = slice
		record.byHash[slice.hash] = slice
	}
	return hashedPath(name, slice.hash)
}

// slicedFrom looks up the files a slice is cut from, members: the
// first, which must be there, and each file joined to it that the app
// has. A joined file that is there and cannot be read is left out, so
// the rules of the rest still reach the page, and is reported in
// failed. source names this version of the files, failures included,
// for the record's key.
func (assets *Assets) slicedFrom(members []string) (
	files []assetInfo, source string, failed []error, err error,
) {
	var hashes []string
	for index, file := range members {
		entry, err := assets.lookup(file)
		switch {
		case err == nil:
			files = append(files, entry)
			hashes = append(hashes, entry.hash)
		case index == 0:
			return nil, "", nil, err
		case !errors.Is(err, fs.ErrNotExist):
			failed = append(failed, err)
			hashes = append(hashes, "!"+file)
		}
	}
	return files, strings.Join(hashes, "+"), failed, nil
}

// warnUnjoined says, once per stylesheet and failure, that a file
// joined to name's slices cannot be read and is left out of them.
func (assets *Assets) warnUnjoined(name string, failed []error) {
	if len(failed) == 0 {
		return
	}
	assets.slicing.Lock()
	defer assets.slicing.Unlock()
	if assets.unjoined == nil {
		assets.unjoined = map[string]bool{}
	}
	for _, err := range failed {
		said := name + "\n" + err.Error()
		if assets.unjoined[said] {
			continue
		}
		assets.unjoined[said] = true
		slog.Default().Warn("rastrillo: a file joined to a "+
			"stylesheet cannot be read; pages link the stylesheet "+
			"without its rules, uncached", "file", name, "err", err)
	}
}

// slicesOf returns the record of members for the version source
// names, files, partial when a member could not be read, replacing one
// kept for an older version. The caller holds slicing.
func (assets *Assets) slicesOf(
	members []string, source string, files []assetInfo, partial bool,
) *slicesOfFile {
	key := strings.Join(members, "\n")
	record, ok := assets.slices[key]
	if !ok || record.source != source {
		record = &slicesOfFile{
			members: members,
			source:  source,
			partial: partial,
			whole:   joined(files),
			byHooks: make(map[string]assetInfo),
			byHash:  make(map[string]assetInfo),
		}
		assets.slices[key] = record
	}
	return record
}

// joined is files' served bytes as one stylesheet, in order, each
// starting on a line of its own. One file is itself.
func joined(files []assetInfo) assetInfo {
	if len(files) == 1 {
		return files[0]
	}
	var served [][]byte
	whole := assetInfo{}
	for _, file := range files {
		served = append(served, file.served)
		if file.mtime.After(whole.mtime) {
			whole.mtime = file.mtime
		}
	}
	whole.served = bytes.Join(served, []byte("\n"))
	whole.size = int64(len(whole.served))
	whole.hash = fingerprint(whole.served)
	whole.gzipped = gzipOf(whole.served)
	return whole
}

// hookKey names a hook set the same whatever order or repeats it
// arrives in. Only hook names, the values a page writes for them and
// the classes it writes are kept, since only they choose rules; a value
// may hold a space, and none a newline (ShownValue quotes it), so a
// newline joins them.
func hookKey(hooks []string) string {
	kept := make([]string, 0, len(hooks))
	for _, hook := range hooks {
		if vendored.IsHook(hook) || vendored.IsShownValue(hook) ||
			vendored.IsShownClass(hook) {
			kept = append(kept, hook)
		}
	}
	slices.Sort(kept)
	return strings.Join(slices.Compact(kept), "\n")
}

// sliceOf cuts the slice for the hooks in key from entry's minified
// bytes, which is what the slicer reads, and gzips it once here rather
// than per request. A slice that keeps nothing is the whole file, as
// servedForms keeps a file the minifier empties: a stylesheet that
// arrives empty looks like a broken deploy.
func sliceOf(entry assetInfo, key string) (assetInfo, error) {
	hooks := make(map[string]bool)
	for hook := range strings.SplitSeq(key, "\n") {
		hooks[hook] = true
	}
	sliced, err := vendored.Slice(entry.served, hooks)
	if err != nil {
		return assetInfo{}, err
	}
	if len(sliced) == 0 {
		return entry, nil
	}
	return assetInfo{
		hash:    fingerprint(sliced),
		mtime:   entry.mtime,
		size:    int64(len(sliced)),
		served:  sliced,
		gzipped: gzipOf(sliced),
	}, nil
}

// serveSlice writes the slice of name whose bytes hash to hashInURL,
// reporting whether there is one. Only a slice of the files as they
// are now counts: a URL for a slice of an older version falls through
// to serveFile, which answers it with the current whole file and
// no-cache. For a slice that may join several files, the whole is
// name and every file that may join it as they are now (staleWhole),
// since the page holding the old URL links nothing else for their
// rules; the URL of name's own bytes still falls through to its own
// file.
func (assets *Assets) serveSlice(
	writer http.ResponseWriter,
	request *http.Request,
	name, hashInURL string,
) bool {
	assets.slicing.Lock()
	var records []*slicesOfFile
	for _, record := range assets.slices {
		if record.members[0] == name {
			records = append(records, record)
		}
	}
	assets.slicing.Unlock()
	// Records of different files can cut the same bytes, and so share
	// a URL: one that cut them without a file it could not read keeps
	// the URL uncached, whichever record holds the slice.
	var slice assetInfo
	found, partial := false, false
	for _, record := range records {
		_, source, _, err := assets.slicedFrom(record.members)
		if err != nil || source != record.source {
			continue
		}
		assets.slicing.Lock()
		held, ok := record.byHash[hashInURL]
		assets.slicing.Unlock()
		if ok {
			slice, found = held, true
			partial = partial || record.partial
		}
	}
	if found {
		if partial {
			hashInURL = ""
		}
		writeVendored(writer, request, name, hashInURL, slice)
		return true
	}
	whole, ok := assets.staleWhole(name, hashInURL)
	if ok {
		writeVendored(writer, request, name,
			cachedAs(whole, hashInURL), whole.whole)
	}
	return ok
}

// cachedAs is the hash a slice of record is sent as: the URL's, so
// writeVendored caches it for a year when the bytes match, or none, so
// a slice missing a file the app could not read is sent no-cache.
func cachedAs(record *slicesOfFile, hashInURL string) string {
	if record.partial {
		return ""
	}
	return hashInURL
}

// staleWhole is what a URL for no current slice of name is answered
// with when name's slices may join other files: name and every file
// that may join it, those the app has, whole, kept as a record of
// their own so a stream of stale URLs joins and gzips them once per
// version, and sent uncached if one of them cannot be read. It
// reports false for a name nothing joins, for a name that cannot be
// read, and for the URL of name's own bytes.
func (assets *Assets) staleWhole(
	name, hashInURL string,
) (*slicesOfFile, bool) {
	every := slices.Concat(vendored.SlicedFrom(name),
		vendored.JoinableWith(name))
	if len(every) == 1 {
		return nil, false
	}
	files, source, failed, err := assets.slicedFrom(every)
	if err != nil || hashInURL == files[0].hash {
		return nil, false
	}
	assets.warnUnjoined(name, failed)
	assets.slicing.Lock()
	defer assets.slicing.Unlock()
	return assets.slicesOf(every, source, files, len(failed) > 0), true
}

// Has reports whether name is a file in the tree, so a page can leave
// out a link to a file the app has deleted.
func (assets *Assets) Has(name string) bool {
	info, err := fs.Stat(assets.fsys, name)
	return err == nil && !info.IsDir()
}

// ReadFile is name's bytes as the app has them, before a vendored file
// is minified.
func (assets *Assets) ReadFile(name string) ([]byte, error) {
	return fs.ReadFile(assets.fsys, name)
}
