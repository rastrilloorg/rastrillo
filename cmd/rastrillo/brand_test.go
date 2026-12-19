package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/mark"
	"amadan.net/rastrillo/rastrillo/internal/themecolour"
	"amadan.net/rastrillo/rastrillo/ui"
)

const squareLogo = `<svg xmlns="http://www.w3.org/2000/svg" ` +
	`viewBox="0 0 100 100"><circle cx="50" cy="50" r="40" ` +
	`fill="#c0392b"/></svg>`

// brandScaffold scaffolds an app in a temp dir and returns its root and
// static directory.
func brandScaffold(t *testing.T, args ...string) (root, static string) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := runNew(append(args, "ledgerapp")); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("ledgerapp")
	if err != nil {
		t.Fatal(err)
	}
	return root, filepath.Join(root, "internal", "ledgerapp", "static")
}

var brandFiles = []string{mark.FaviconSVG, mark.FaviconICO,
	mark.TouchIcon, mark.Icon192, mark.Icon512, mark.Card, mark.Manifest}

// expectedFromLogo is what brand should write for the app named
// ledgerapp, in the theme in static.
func expectedFromLogo(t *testing.T, static, logo string) mark.Files {
	t.Helper()
	theme, ok := themecolour.Parse([]byte(readScaffold(t, static,
		"theme.css")))
	if !ok {
		t.Fatal("theme.css does not parse")
	}
	files, err := mark.FromLogo([]byte(logo), "ledgerapp", theme)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// writeLogo writes a logo file beside the app and returns its path.
func writeLogo(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func brandOut(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := brand(args, &out)
	return out.String(), err
}

func TestBrandLogoReplacesEveryFile(t *testing.T) {
	root, static := brandScaffold(t)
	render := filepath.Join(root, "internal", "ledgerapp", "render.go")
	before := readScaffold(t, render)
	logo := writeLogo(t, "logo.svg", squareLogo)
	for _, name := range brandFiles {
		sentinel := []byte("sentinel " + name)
		if err := os.WriteFile(filepath.Join(static, name), sentinel,
			0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := brandOut(t, "--logo", logo, "--dir", root); err != nil {
		t.Fatal(err)
	}
	want := expectedFromLogo(t, static, squareLogo)
	for _, name := range brandFiles {
		if readScaffold(t, static, name) != string(want[name]) {
			t.Errorf("static/%s is not made from the logo", name)
		}
	}
	favicon := readScaffold(t, static, mark.FaviconSVG)
	if mark.IsDrawn([]byte(favicon)) {
		t.Errorf("favicon.svg is still the drawn mark:\n%s", favicon)
	}
	if readScaffold(t, render) != before {
		t.Error("render.go changed")
	}
	checkNoStaging(t, static)
}

func TestBrandRedrawFollowsARename(t *testing.T) {
	root, static := brandScaffold(t)
	before := readScaffold(t, static, mark.FaviconSVG)
	render := filepath.Join(root, "internal", "ledgerapp", "render.go")
	src := strings.Replace(readScaffold(t, render),
		`"ledgerapp",`, `"Ledger",`, 1)
	if err := os.WriteFile(render, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := brandOut(t, "--redraw", "--dir", root); err != nil {
		t.Fatal(err)
	}
	manifest := readScaffold(t, static, mark.Manifest)
	if !strings.Contains(manifest, `"name": "Ledger"`) &&
		!strings.Contains(manifest, `"name":"Ledger"`) {
		t.Errorf("manifest does not name Ledger:\n%s", manifest)
	}
	if readScaffold(t, static, mark.FaviconSVG) == before {
		t.Error("favicon did not change with the name")
	}
}

func TestBrandFallsBackToTheModuleName(t *testing.T) {
	root, static := brandScaffold(t)
	render := filepath.Join(root, "internal", "ledgerapp", "render.go")
	says := fmt.Sprintf(brandGuessed, "ledgerapp")
	output, err := brandOut(t, "--redraw", "--dir", root)
	if err != nil || strings.Contains(output, says) {
		t.Errorf("with a name in render.go, brand says %q (%v)", output, err)
	}
	if err := os.WriteFile(render, []byte("package ledgerapp\n"),
		0o644); err != nil {
		t.Fatal(err)
	}
	output, err = brandOut(t, "--redraw", "--dir", root)
	if err != nil || !strings.Contains(output, says) {
		t.Errorf("brand says %q (%v), not which name it used", output, err)
	}
	if !strings.Contains(readScaffold(t, static, mark.Manifest),
		"ledgerapp") {
		t.Error("manifest does not name the module's last element")
	}
}

// rastrillo new names the package after the whole module path.
func TestBrandFindsAPlainAppWithAPathName(t *testing.T) {
	dir, err := runNewInTemp(t, "--scaffold", "bare",
		"--design-system=false", "team/club")
	if err != nil {
		t.Fatal(err)
	}
	out, err := brandOut(t, "--redraw", "--dir",
		filepath.Join(dir, "team", "club"))
	if err != nil || !strings.Contains(out, noStaticAdvice) {
		t.Errorf("brand says %q (%v)", out, err)
	}
}

func TestSiteNamesReadsTheScaffoldAndRefusesTheRest(t *testing.T) {
	const ui = "import \"" + rastrilloModule + "/ui\"\n"
	for src, want := range map[string]string{
		ui + "var site = ui.Site{Name: \"A b\"}\n":           "A b",
		ui + "func f() { _ = ui.Site{Name: `x`} }\n":         "x",
		ui + "var site = ui.Site{Name: name}\n":              "",
		ui + "var site = ui.Site{Description: \"d\"}\n":      "",
		ui + "var site = other.Site{Name: \"o\"}\n":          "",
		"import \"a/ui\"\nvar site = ui.Site{Name: \"o\"}\n": "",
		"not go": "",
	} {
		got := strings.Join(siteNames("package a\n"+src), ", ")
		if got != want {
			t.Errorf("siteNames(%q) = %q, want %q", src, got, want)
		}
	}
}

func TestBrandRefusesClearly(t *testing.T) {
	root, static := brandScaffold(t)
	before := readScaffold(t, static, mark.FaviconSVG)
	for name, tc := range map[string]struct{ file, content, want string }{
		"small": {"small.png", "not a png", "SVG, PNG or JPEG"},
		"text": {"text.svg", `<svg xmlns="http://www.w3.org/2000/svg" ` +
			`viewBox="0 0 9 9"><text>Hi</text></svg>`,
			"remove the filter or outline the lettering"},
	} {
		logo := writeLogo(t, tc.file, tc.content)
		_, err := brandOut(t, "--logo", logo, "--dir", root)
		if err == nil || !strings.Contains(err.Error(), tc.want) ||
			!strings.Contains(err.Error(), tc.file) {
			t.Errorf("%s: error %v, want %q naming %s", name, err,
				tc.want, tc.file)
		}
	}
	if readScaffold(t, static, mark.FaviconSVG) != before {
		t.Error("a refused logo changed a file")
	}
}

func TestBrandNamesThe512pxMinimum(t *testing.T) {
	root, _ := brandScaffold(t)
	logo := filepath.Join(t.TempDir(), "small.png")
	if err := os.WriteFile(logo, tinyPNG(t), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := brandOut(t, "--logo", logo, "--dir", root)
	if err == nil || !strings.Contains(err.Error(), "512 px") {
		t.Errorf("error %v does not name 512 px", err)
	}
}

func TestBrandAdvisesOnUndrawnElements(t *testing.T) {
	root, _ := brandScaffold(t)
	logo := writeLogo(t, "logo.svg", `<svg xmlns="http://www.w3.org/2000/svg" `+
		`viewBox="0 0 100 100"><circle cx="50" cy="50" r="40"/>`+
		`<clipPath id="c"/></svg>`)
	out, err := brandOut(t, "--logo", logo, "--dir", root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "clipPath") ||
		!strings.Contains(out, "Check the PNGs") {
		t.Errorf("no advice on what was not drawn:\n%s", out)
	}
}

func TestBrandPlainBareGetsAdviceOnly(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"--scaffold", "bare",
		"--design-system=false", "dash"}); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join("internal", "dash", "app.go")
	before := readScaffold(t, "dash", app)
	logo := writeLogo(t, "logo.svg", squareLogo)
	out, err := brandOut(t, "--logo", logo, "--dir", "dash")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "app.go") || !strings.Contains(out, "favicon") {
		t.Errorf("advice does not name app.go's favicon:\n%s", out)
	}
	if readScaffold(t, "dash", app) != before {
		t.Error("app.go changed")
	}
	static := filepath.Join("dash", "internal", "dash", "static")
	if _, err := os.Stat(static); err == nil {
		t.Error("a static directory appeared")
	}
}

func TestBrandNeedsExactlyOneFlag(t *testing.T) {
	root, _ := brandScaffold(t)
	logo := writeLogo(t, "logo.svg", squareLogo)
	for _, args := range [][]string{
		{"--dir", root},
		{"--dir", root, "--redraw", "--logo", logo},
	} {
		_, err := brandOut(t, args...)
		if err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Errorf("%v: error %v, want the usage", args, err)
		}
	}
}

func TestBrandFallsBackToThePinnedTheme(t *testing.T) {
	root, static := brandScaffold(t)
	if err := os.WriteFile(filepath.Join(static, "theme.css"),
		[]byte("not css"), 0o644); err != nil {
		t.Fatal(err)
	}
	pin := filepath.Join(root, "internal", "ledgerapp",
		"vendored_test.go")
	src := strings.Replace(readScaffold(t, pin), `vendoredTheme = "day"`,
		`vendoredTheme = "signal"`, 1)
	if err := os.WriteFile(pin, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := brandOut(t, "--redraw", "--dir", root); err != nil {
		t.Fatalf("a theme.css that does not parse, with a pin: %v", err)
	}
	css, _ := ui.ThemeCSS("signal")
	theme, _ := themecolour.Parse(css)
	want, err := mark.Drawn("ledgerapp", theme)
	if err != nil {
		t.Fatal(err)
	}
	if readScaffold(t, static, mark.FaviconSVG) !=
		string(want[mark.FaviconSVG]) {
		t.Error("the favicon is not drawn in the pinned theme")
	}
	if err := os.WriteFile(pin, []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = brandOut(t, "--redraw", "--dir", root)
	if err == nil || !strings.Contains(err.Error(), "theme") {
		t.Errorf("no pin and no theme: error %v, want one naming theme", err)
	}
}

// tinyPNG is a valid 8 px PNG, under the 512 px a logo needs.
func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func checkNoStaging(t *testing.T, static string) {
	t.Helper()
	left, _ := filepath.Glob(filepath.Join(static, ".*"))
	if len(left) > 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func TestBrandLeavesAnotherFilesStagingNameAlone(t *testing.T) {
	root, static := brandScaffold(t)
	mine := filepath.Join(static, ".og.png.brand")
	if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := brandOut(t, "--redraw", "--dir", root); err != nil {
		t.Fatal(err)
	}
	if readScaffold(t, mine) != "mine" {
		t.Error("a file brand did not create was changed")
	}
}

func TestBrandFailureKeepsEveryOriginal(t *testing.T) {
	root, static := brandScaffold(t)
	before := map[string]string{}
	for _, name := range brandFiles {
		if name != mark.Card {
			before[name] = readScaffold(t, static, name)
		}
	}
	card := filepath.Join(static, mark.Card)
	if err := os.Remove(card); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(card, 0o755); err != nil {
		t.Fatal(err)
	}
	logo := writeLogo(t, "logo.svg", squareLogo)
	_, err := brandOut(t, "--logo", logo, "--dir", root)
	if err == nil {
		t.Fatal("brand replaced og.png, a directory")
	}
	for name, content := range before {
		if readScaffold(t, static, name) != content {
			t.Errorf("static/%s changed though brand failed", name)
		}
	}
	left, _ := filepath.Glob(filepath.Join(static, ".*"))
	if len(left) > 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func TestBrandSaysWhatToDoAboutAMissingLogo(t *testing.T) {
	root, _ := brandScaffold(t)
	_, err := brandOut(t, "--logo", filepath.Join(root, "nope.svg"),
		"--dir", root)
	if err == nil || !strings.Contains(err.Error(), "check the path") {
		t.Errorf("error %v does not say to check the path", err)
	}
}

func TestBrandRefusesAModuleThatIsNotABareApp(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"),
		[]byte("module example.com/tool\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := brandOut(t, "--redraw", "--dir", dir)
	if err == nil || strings.Contains(out, "app.go") {
		t.Errorf("a plain module: error %v, output %q", err, out)
	}
}

func plainBare(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := runNew([]string{"--scaffold", "bare",
		"--design-system=false", "dash"}); err != nil {
		t.Fatal(err)
	}
}

func TestBrandAdvisesAPlainBareAppWhoseDirHasGlobCharacters(t *testing.T) {
	plainBare(t)
	if err := os.Rename("dash", "work[1]"); err != nil {
		t.Fatal(err)
	}
	logo := writeLogo(t, "logo.svg", squareLogo)
	out, err := brandOut(t, "--logo", logo, "--dir", "work[1]")
	if err != nil || !strings.Contains(out, "app.go") {
		t.Errorf("error %v, output %q", err, out)
	}
}

func TestBrandIgnoresAnIconInAnotherPackage(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "internal", "icons")
	if err := os.MkdirAll(helper, 0o755); err != nil {
		t.Fatal(err)
	}
	src := "package icons\n\nconst x = `<link rel=\"icon\" " +
		"href=\"data:image/svg+xml,\">`\n"
	for path, content := range map[string]string{
		filepath.Join(dir, "go.mod"):    "module example.com/tool\n",
		filepath.Join(helper, "app.go"): src,
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := brandOut(t, "--redraw", "--dir", dir)
	if err == nil || strings.Contains(out, "app.go") {
		t.Errorf("a helper package: error %v, output %q", err, out)
	}
}

func TestBrandIgnoresAnInlineFaviconBesideALayout(t *testing.T) {
	plainBare(t)
	templates := filepath.Join("dash", "internal", "dash", "templates")
	if err := os.MkdirAll(templates, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(templates, "layout.html"),
		[]byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	logo := writeLogo(t, "logo.svg", squareLogo)
	out, err := brandOut(t, "--logo", logo, "--dir", "dash")
	if err == nil || strings.Contains(out, "app.go") {
		t.Errorf("an app with a layout: error %v, output %q", err, out)
	}
}

// v0.58.0's plain app has no favicon constant to point at.
func TestBrandAdvisesAPlainBareAppWithoutAnIcon(t *testing.T) {
	plainBare(t)
	app := filepath.Join("dash", "internal", "dash", "app.go")
	src := readScaffold(t, app)
	start := strings.Index(src, `<link rel="icon"`)
	end := start + strings.Index(src[start:], "\n") + 1
	src = strings.Replace(src[:start]+src[end:], "const favicon =",
		"const ours =", 1)
	mustWrite(t, app, src)
	out, err := brandOut(t, "--redraw", "--dir", "dash")
	if err != nil || !strings.Contains(out,
		"internal/dash/app.go: "+doctorPlainNoIcon) {
		t.Errorf("error %v, output %q", err, out)
	}
	if readScaffold(t, app) != src {
		t.Error("app.go changed")
	}
}
