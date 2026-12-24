package rastrillo

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

const (
	firstDigits  = "0123456789abcdef"
	secondDigits = "fedcba9876543210"
)

// Path puts the hash before the extension, and an extension can itself be
// 16 hex digits, as in a file named after a commit or a cache key.
func TestALinkFindsAFileWhoseNameHoldsHexDigits(t *testing.T) {
	const immutable = "public, max-age=31536000, immutable"
	for _, name := range []string{
		"static/data." + firstDigits,
		"static/data." + firstDigits + "." + secondDigits,
		"static/data." + firstDigits + ".css",
	} {
		assets := NewAssets(fstest.MapFS{name: {Data: []byte("body{}")}})
		response := serveAsset(t, assets, assets.Path(name))
		if response.Code != http.StatusOK ||
			response.Header().Get("Cache-Control") != immutable {
			t.Errorf("GET %s for %s = %d %q, want 200 and immutable",
				assets.Path(name), name, response.Code,
				response.Header().Get("Cache-Control"))
		}
	}
}

// When a link can stand for two files, the one whose hash is at the end
// of the name is looked for first, so the answer never depends on which
// file was added last.
func TestDigitsAtTheEndOfANameAreTheHashFirst(t *testing.T) {
	assets := NewAssets(fstest.MapFS{
		"static/a." + firstDigits:  {Data: []byte("first")},
		"static/a." + secondDigits: {Data: []byte("second")},
	})
	response := serveAsset(t, assets,
		"/static/a."+firstDigits+"."+secondDigits)
	if response.Body.String() != "first" ||
		response.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("got %q %q, want first and no-cache", response.Body,
			response.Header().Get("Cache-Control"))
	}
}

// A client or proxy may send the list on several lines, which RFC 9110
// reads as one.
func TestEveryIfNoneMatchLineIsRead(t *testing.T) {
	assets := NewAssets(fstest.MapFS{
		"static/plain.txt": {Data: []byte("plain")},
		"static/core.css":  {Data: []byte("body{}")},
	})
	for _, target := range []string{
		"/static/plain.txt", "/static/core.css",
		assets.Path("static/plain.txt"),
	} {
		etag := serveAsset(t, assets, target).Header().Get("ETag")
		for want, lines := range map[int][]string{
			http.StatusNotModified: {`"other"`, "", `"more", W/` + etag},
			http.StatusOK:          {`"other"`, `"more"`},
		} {
			request := httptest.NewRequest("GET", target, nil)
			request.Header["If-None-Match"] = lines
			response := httptest.NewRecorder()
			assets.Handler().ServeHTTP(response, request)
			if response.Code != want {
				t.Errorf("GET %s with If-None-Match %q = %d, want %d",
					target, lines, response.Code, want)
			}
			if len(request.Header["If-None-Match"]) != len(lines) {
				t.Error("the caller's request was changed")
			}
		}
	}
}
