package ui_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/basepath"
	"amadan.net/rastrillo/rastrillo/ui"
)

func TestOriginFromPrefersTheBasePath(t *testing.T) {
	t.Setenv("CARLOS_HOST", "acme-abcdef.example.net")
	config := basepath.Config{
		Origin:     "https://example.com",
		Slug:       "acme",
		DirectHost: basepath.ServeDirect,
	}
	var got string
	record := http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		got = ui.OriginFrom(req)
	})
	own := "acme-abcdef.example.net"
	wrap := ui.WithOrigin("https://own.example")
	handler := wrap(config.Handler(record))
	for _, tc := range []struct{ host, path, want string }{
		{"evil.example", "/", ""},
		{"example.com", "/acme/", "https://example.com"},
		{own, "/", "https://" + own},
	} {
		got = "unset"
		url := "http://" + tc.host + tc.path
		req := httptest.NewRequest("GET", url, nil)
		handler.ServeHTTP(httptest.NewRecorder(), req)
		if got != tc.want {
			t.Errorf("Host %s: OriginFrom = %q, want %q", tc.host, got, tc.want)
		}
	}

	plain := httptest.NewRequest("GET", "/", nil)
	const want = "https://own.example"
	check := func(_ http.ResponseWriter, req *http.Request) {
		if got := ui.OriginFrom(req); got != want {
			t.Errorf("without a base path, OriginFrom = %q, want %q", got, want)
		}
		if got := ui.ForRequest(req).Origin; got != want {
			t.Errorf("ForRequest Origin = %q, want %q", got, want)
		}
	}
	wrap(http.HandlerFunc(check)).ServeHTTP(httptest.NewRecorder(), plain)
}

// Previews need an address that works from outside, so an origin that
// cannot give one is as good as none.
func TestWithOriginDropsAnUnusableOrigin(t *testing.T) {
	for origin, usable := range map[string]bool{
		"https://example.com":      true,
		"https://example.com/":     true,
		"http://localhost:8080":    true,
		"example.com":              false,
		"//example.com":            false,
		"ftp://example.com":        false,
		"https://":                 false,
		"https://:8080":            false,
		"https://example.com//":    false,
		"https://example.com/app":  false,
		"https://example.com?a=1":  false,
		"https://example.com#top":  false,
		"https://me:x@example.com": false,
		"https://bad host":         false,
	} {
		want := ""
		if usable {
			want = strings.TrimSuffix(origin, "/")
		}
		got := "unset"
		page := http.HandlerFunc(
			func(_ http.ResponseWriter, req *http.Request) {
				got = ui.OriginFrom(req)
			})
		ui.WithOrigin(origin)(page).ServeHTTP(httptest.NewRecorder(),
			httptest.NewRequest("GET", "/", nil))
		if got != want {
			t.Errorf("WithOrigin(%q) records %q, want %q", origin, got, want)
		}
	}
}
