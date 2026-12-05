package ui

import (
	"strings"
	"testing"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo/locales"
)

func TestExecuteLoadsAPagesFirstEightImagesEagerly(t *testing.T) {
	config, err := locales.CheckConfig("en", []string{"en"})
	if err != nil {
		t.Fatal(err)
	}
	photos := strings.Repeat(`<img src="/p.jpg" alt="" loading="lazy">`, 10)
	pages, err := NewPages(PagesConfig{App: fstest.MapFS{
		"layout.html": {Data: []byte(
			`{{define "layout"}}<!doctype html><main>` + photos +
				`</main>{{end}}`)},
		"home.html": {Data: []byte(``)},
	}, Layout: "layout.html", Locale: config,
		Pages: map[string]PageFile{"home": {Path: "home.html"}}})
	if err != nil {
		t.Fatal(err)
	}
	var page strings.Builder
	data := map[string]any{"L": pages.Localizer("en")}
	if err := pages.Execute(&page, "home", data); err != nil {
		t.Fatal(err)
	}
	got := page.String()
	eager, lazy := strings.Count(got, "eager"), strings.Count(got, "lazy")
	if eager != 8 || lazy != 2 {
		t.Errorf("%d eager and %d lazy images, want 8 and 2: %s",
			eager, lazy, got)
	}
}
