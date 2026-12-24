package rastrillo

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo/basepath"
	"github.com/go-chi/chi/v5"
)

// The same file at a second address is cached and linked twice, and a
// relative link in a stylesheet goes to a different place from each.
// ServeMux, which every served app is in, answers // and /./ itself.
func TestAFileIsNotServedUnderAnUntidyPath(t *testing.T) {
	assets := NewAssets(fstest.MapFS{
		"static/plain.txt":       {Data: []byte("plain")},
		"static/nested/deep.txt": {Data: []byte("deep")},
	}).Handler()
	router := chi.NewRouter()
	router.Mount("/static", assets)
	mux := http.NewServeMux()
	mux.Handle("/", router)
	const redirect = http.StatusTemporaryRedirect
	for path, want := range map[string]struct{ served, underBase int }{
		"/static/plain.txt":         {http.StatusOK, http.StatusOK},
		"/static/plain%2Etxt":       {http.StatusOK, http.StatusOK},
		"/static/nested%2Fdeep.txt": {http.StatusOK, http.StatusOK},
		"/static/plain.txt/": {
			http.StatusNotFound, http.StatusNotFound},
		"/static/%2e/plain.txt": {
			http.StatusNotFound, http.StatusNotFound},
		"/static/%2fplain.txt": {
			http.StatusNotFound, http.StatusNotFound},
		"/static/":            {http.StatusNotFound, http.StatusNotFound},
		"/static//plain.txt":  {redirect, http.StatusMovedPermanently},
		"/static/./plain.txt": {redirect, http.StatusMovedPermanently},
	} {
		for _, method := range []string{"GET", "HEAD"} {
			for base, status := range map[string]int{
				"": want.served, "/acme": want.underBase,
			} {
				options := Options{Mux: mux}
				if base != "" {
					options.BasePath = basepath.Config{
						Origin: "https://example.com", Slug: "acme"}
				}
				app, err := buildHandler(options)
				if err != nil {
					t.Fatal(err)
				}
				request := httptest.NewRequest(method,
					"https://example.com"+base+path, nil)
				recorder := httptest.NewRecorder()
				app.ServeHTTP(recorder, request)
				if recorder.Code != status {
					t.Errorf("%s %s%s = %d, want %d", method, base, path,
						recorder.Code, status)
				}
			}
		}
	}
}
