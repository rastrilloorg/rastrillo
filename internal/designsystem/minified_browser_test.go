//go:build browser

package designsystem

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/internal/vendored"
)

// TestComponentsEnhanceFromTheMinifiedFiles drives a select and a date
// field on the framework's files as apps now serve them, minified, so
// a minifier that changed what a script does fails here and not in an
// app. Every stylesheet core.css's URL may carry is checked minified.
func TestComponentsEnhanceFromTheMinifiedFiles(t *testing.T) {
	for _, name := range slices.Concat([]string{"core.css", "extras.css"},
		vendored.ShellStylesheets()) {
		served := httptest.NewRecorder()
		treeHandler(t).ServeHTTP(served,
			httptest.NewRequest(http.MethodGet, assetHref(name), nil))
		if strings.Contains(served.Body.String(), "/*") {
			t.Errorf("the tree serves %s with its comments", name)
		}
	}
	selectDoc := previewCarrying(t, "data-rst-select ")
	dateDoc := previewCarrying(t, "data-rst-date")
	rig := harness.New(t, func(string) http.Handler { return treeHandler(t) })
	ctx, cancel := context.WithTimeout(rig.Context(), 120*time.Second)
	defer cancel()
	checks := []struct{ doc, ready string }{
		{selectDoc, `!!document.querySelector("[rst-combo]")`},
		{dateDoc, `!!document.querySelector("[rst-dtp-pick]") &&
			typeof window.fiestaCalendar === "function"`},
	}
	for _, check := range checks {
		err := chromedp.Do(ctx, chromedp.Navigate(rig.Origin+check.doc))
		if err != nil {
			t.Fatalf("loading %s: %v", check.doc, err)
		}
		until(t, ctx, check.doc, check.ready)
		rig.Screen("body", check.doc)
	}
}

// previewCarrying is the address of the first day/en preview document
// whose markup contains marker.
func previewCarrying(t *testing.T, marker string) string {
	t.Helper()
	files, err := Render(mountPath)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, kind := range componentPages() {
		href := pageHref(mountPath, "day", "en", kind.File)
		page := string(files[strings.TrimPrefix(href, mountPrefix)])
		for _, frame := range frameDocs(t, files, page) {
			if strings.Contains(frame.Doc, marker) {
				return frame.Src
			}
		}
	}
	t.Fatalf("no preview carries %q", marker)
	return ""
}
