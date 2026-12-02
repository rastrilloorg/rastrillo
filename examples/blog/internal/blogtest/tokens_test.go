package blogtest

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/ui"
)

// The app vendors the library stylesheets it links and serves them
// itself (rastrillo never serves CSS — F8). A vendored copy can
// silently fall behind the library — it did once, leaving the F10
// fix styled in the library and unstyled here — so pin each
// byte-identical. The blog is a topbar app, so it carries that shell's
// file and no other.
func TestVendoredStylesheetsMatchTheLibrary(t *testing.T) {
	shell, ok := ui.ShellCSS("topbar")
	if !ok {
		t.Fatal("ui.ShellCSS(\"topbar\") reports no such shell")
	}
	for name, lib := range map[string][]byte{
		"core.css":         ui.CoreCSS(),
		"extras.css":       ui.ExtrasCSS(),
		"shell-topbar.css": shell,
		"data.css":         ui.DataCSS(),
	} {
		vendored, err := os.ReadFile(filepath.Join("..", "..", "static", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(vendored, lib) {
			t.Errorf("static/%s differs from the library's; re-copy it", name)
		}
	}
}

// core.css declares the colour tokens; a theme fills them in, so a
// vendored theme can fall behind exactly the way the tokens once did.
// The blog is scaffolded with day — swap static/theme.css and this
// constant together.
func TestVendoredThemeCSSMatchesTheLibrary(t *testing.T) {
	const vendoredTheme = "day"
	lib, ok := ui.ThemeCSS(vendoredTheme)
	if !ok {
		t.Fatalf("ui.ThemeCSS(%q) reports no such theme", vendoredTheme)
	}
	vendored, err := os.ReadFile(filepath.Join("..", "..", "static", "theme.css"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(vendored, lib) {
		t.Errorf("static/theme.css differs from ui.ThemeCSS(%q); re-copy the library file", vendoredTheme)
	}
}

// The embedded static tree serves through the fingerprinting handler
// exactly as the old FileServerFS did for a bare name — /static/
// core.css resolves against the embedded paths, which carry the
// static/ prefix (F8) — it just adds no-cache so a changed file always
// shows on an ordinary reload.
func TestEmbeddedStaticServesCoreCSS(t *testing.T) {
	handler, _ := newApp(t)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/static/core.css", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /static/core.css = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "--rst-bg") {
		t.Errorf("served core.css lacks the token block: %d bytes",
			rec.Body.Len())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache on a bare name", got)
	}
}

// Every rendered screen links its stylesheets by fingerprinted URL,
// and that URL is served cacheable-forever: with the platform's edge
// cache in front, a hibernating blog's assets never wake it.
func TestScreensLinkFingerprintedStylesheets(t *testing.T) {
	h, _ := newApp(t)
	body := get(t, h, "/").Body.String()
	fingerprinted := regexp.MustCompile(`/static/core\.[0-9a-f]{16}\.css`)
	href := fingerprinted.FindString(body)
	if href == "" {
		t.Fatalf("front page links no fingerprinted core.css:\n%s", body)
	}
	rec := get(t, h, href)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status %d, want 200", href, rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("GET %s: Cache-Control = %q, want immutable year", href, got)
	}
	// The blog's layout is the topbar shell, which 1.x's one file
	// styled and 2.0 splits out: the slice must carry its rules.
	if !strings.Contains(rec.Body.String(), "[rst-shell-topbar]") {
		t.Error("the linked stylesheet carries no topbar shell rules")
	}
	if bare := regexp.MustCompile(`/static/blog\.[0-9a-f]{16}\.css`).FindString(body); bare == "" {
		t.Error("front page links no fingerprinted blog.css")
	}
}
