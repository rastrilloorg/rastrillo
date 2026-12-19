//go:build browser

package ui

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/internal/designsystem/galleryrig"
)

// TestEveryShellPageLooksTheSameOnItsSlice holds each shell's plain,
// select, date and live pages, in each theme and both schemes, to the
// same computed style on the slices ui.Pages links as on the whole
// files: every element's, and its ::before's and ::after's,
// property by property. What it does not compare: an open listbox or
// calendar popup, a coarse pointer, forced colours, print, and a shell
// written right to left, as these pages are rendered in English only.
//
// It sits here rather than beside the gallery's previews because ui's
// tests build these pages: shellContents rendered through
// PagesConfig.Assets as an app renders them, so the slice compared is
// the one an app's visitors are sent. The comparison itself is
// galleryrig's, the previews' own, so the two are held to one idea of
// the same.
func TestEveryShellPageLooksTheSameOnItsSlice(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+galleryrig.SameLookPath,
		galleryrig.ServeSameLookHost)
	// The browser asks for a favicon on its own; no page links one.
	mux.HandleFunc("GET /favicon.ico", func(
		writer http.ResponseWriter, _ *http.Request,
	) {
		writer.WriteHeader(http.StatusNoContent)
	})
	var pairs []galleryrig.LookPair
	for _, theme := range ThemeNames() {
		pairs = append(pairs, serveShellPages(t, mux, theme)...)
	}
	rig := harness.New(t, func(string) http.Handler {
		return failedRequests(t, mux)
	})
	galleryrig.SameLooks(t, rig, pairs)
}

// serveShellPages serves, under /theme, each shell's pages as an app
// in theme sends them, linking their slices, and again with ?whole,
// linking in the core slice's place the whole files it is cut from:
// core.css, extras.css and the shell's file, joined, so the whole page
// has the elements the sliced one has.
func serveShellPages(
	t *testing.T, mux *http.ServeMux, theme string,
) []galleryrig.LookPair {
	t.Helper()
	base := "/" + theme
	assets := themeAssets(t, theme)
	mux.Handle(base+"/static/", http.StripPrefix(base, assets.Handler()))
	whole := base + assets.Path("static/core.css")
	var pairs []galleryrig.LookPair
	for _, shell := range LayoutNames() {
		layout, _ := Layout(shell)
		files := []string{"core.css", "extras.css"}
		if slices.Contains(ShellNames(), shell) {
			files = append(files, "shell-"+shell+".css")
		}
		joined := base + "/whole/" + shell + ".css"
		mux.HandleFunc("GET "+joined,
			serveJoined(wholeFiles(t, assets, files)))
		wholeCore := `href="` + joined + `"`
		pages := renderPagesWith(t, layout, shellContents,
			sliced(assets, base))
		for _, name := range slices.Sorted(maps.Keys(pages)) {
			page, address := pages[name], base+"/"+shell+"/"+name
			slice := linkedCore(page)
			if slice == "" || slice == whole ||
				strings.Count(page, `href="`+slice+`"`) != 1 {
				t.Fatalf("%s links %q, want a slice, once", address, slice)
			}
			wholePage := strings.Replace(page, `href="`+slice+`"`,
				wholeCore, 1)
			wholePage = otherSlice.ReplaceAllStringFunc(wholePage,
				func(link string) string {
					file := otherSlice.FindStringSubmatch(link)[1]
					return `href="` + base +
						assets.Path("static/"+file+".css") + `"`
				})
			forms := map[bool][]byte{
				false: []byte(page), true: []byte(wholePage),
			}
			mux.HandleFunc("GET "+address, func(
				writer http.ResponseWriter, request *http.Request,
			) {
				writer.Header().Set("Content-Type", "text/html; charset=utf-8")
				writer.Write(forms[request.URL.RawQuery == "whole"])
			})
			pairs = append(pairs, galleryrig.LookPair{
				Name:  theme + "/" + shell + "/" + name,
				Whole: address + "?whole", Sliced: address,
			})
		}
	}
	return pairs
}

// wholeFiles is files, each as the app's Assets serves it whole,
// joined in order.
func wholeFiles(
	t *testing.T, assets *rastrillo.Assets, files []string,
) []byte {
	t.Helper()
	var joined []byte
	for _, file := range files {
		served := httptest.NewRecorder()
		assets.Handler().ServeHTTP(served, httptest.NewRequest(
			http.MethodGet, assets.Path("static/"+file), nil))
		if served.Code != http.StatusOK {
			t.Fatalf("the app answers %s with %d", file, served.Code)
		}
		joined = append(append(joined, served.Body.Bytes()...), '\n')
	}
	return joined
}

// serveJoined serves css as a stylesheet.
func serveJoined(css []byte) http.HandlerFunc {
	return func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/css; charset=utf-8")
		writer.Write(css)
	}
}

// otherSlice is a link to a slice of a shell's file or data.css.
var otherSlice = regexp.MustCompile(
	`href="[^"]*/static/(shell-[a-z]+|data)\.[0-9a-f]{16}\.css"`)

// themeAssets is an app's static directory as rastrillo new writes it
// for theme: the whole vendored set, theme.css included.
func themeAssets(t *testing.T, theme string) *rastrillo.Assets {
	t.Helper()
	files := fstest.MapFS{}
	set, ok := VendoredAssets(theme)
	if !ok {
		t.Fatalf("no vendored set for %s", theme)
	}
	for name, body := range set {
		files["static/"+name] = &fstest.MapFile{Data: body}
	}
	return rastrillo.NewAssets(files)
}

// failedRequests serves handler and fails t, once the drive is done,
// for each request answered with an error: a page's missing file
// would load nothing in both forms alike, and compare equal.
func failedRequests(t *testing.T, handler http.Handler) http.Handler {
	t.Helper()
	var mutex sync.Mutex
	var failed []string
	t.Cleanup(func() {
		mutex.Lock()
		defer mutex.Unlock()
		if len(failed) > 0 {
			t.Errorf("%d request(s) failed: %v", len(failed), failed)
		}
	})
	return http.HandlerFunc(func(
		writer http.ResponseWriter, request *http.Request,
	) {
		recorder := &statusRecorder{ResponseWriter: writer}
		handler.ServeHTTP(recorder, request)
		if recorder.status >= http.StatusBadRequest {
			mutex.Lock()
			failed = append(failed, request.Method+" "+request.URL.String()+
				" "+http.StatusText(recorder.status))
			mutex.Unlock()
		}
	})
}

// statusRecorder notes the status a handler answers with.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (recorder *statusRecorder) WriteHeader(status int) {
	recorder.status = status
	recorder.ResponseWriter.WriteHeader(status)
}
