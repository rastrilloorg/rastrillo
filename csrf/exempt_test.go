package csrf_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"amadan.net/rastrillo/rastrillo/basepath"
	"amadan.net/rastrillo/rastrillo/csrf"
	"github.com/go-chi/chi/v5"
)

// An app names the path as it reads. Only one way to send that path may
// go unchecked, because behind a base path chi takes each spelling for a
// route of its own.
func TestExemptTakesOneSpellingOfEachPath(t *testing.T) {
	for _, exempt := range []struct {
		path, sent string
		refused    []string
	}{
		{"/hook!", "/hook!", []string{"/hook%21", "/%68ook!"}},
		{"/caf\u00e9!", "/caf%C3%A9!",
			[]string{"/caf%C3%A9%21", "/caf%c3%a9!"}},
		{"/caf\u00e9 hook", "/caf%C3%A9%20hook", nil},
		{"/a:b@c$&'()*+,;=~", "/a:b@c$&'()*+,;=~", []string{
			"/a:b@c$&%27%28%29%2A+,;=~"}},
		{"/50%21", "/50%2521", []string{"/50%21", "/50!"}},
		{"/a|b", "/a%7Cb", nil},
	} {
		for _, base := range []string{"", "/acme"} {
			app := exemptApp(exempt.path, base)
			if got := sentTo(app, base+exempt.sent); got != http.StatusOK {
				t.Errorf("%q exempt: POST %s = %d, want 200",
					exempt.path, base+exempt.sent, got)
			}
			for _, other := range exempt.refused {
				got := sentTo(app, base+other)
				if got != http.StatusForbidden {
					t.Errorf("%q exempt: POST %s = %d, want 403",
						exempt.path, base+other, got)
				}
			}
		}
	}
}

// A base path encodes this one on the way in, but without it chi routes
// on the bare character.
func TestExemptRefusesACharacterThatHadToBeEncoded(t *testing.T) {
	got := sentTo(exemptApp("/a|b", ""), "/a|b")
	if got != http.StatusForbidden {
		t.Errorf("POST /a|b = %d, want 403", got)
	}
}

// exemptApp is an app that takes a POST anywhere, checks all but path,
// and is served under base unless that is empty.
func exemptApp(path, base string) http.Handler {
	router := chi.NewRouter()
	router.Use(csrf.Protect("https://a.test", csrf.Exempt(path)))
	router.Post("/{any}", func(http.ResponseWriter, *http.Request) {})
	if base == "" {
		return router
	}
	return basepath.Config{Origin: "https://a.test", Slug: base[1:]}.
		Handler(router)
}

// sentTo is the status of a POST to path with no sign of a browser.
func sentTo(app http.Handler, path string) int {
	recorder := httptest.NewRecorder()
	app.ServeHTTP(recorder,
		httptest.NewRequest("POST", "https://a.test"+path, nil))
	return recorder.Code
}
