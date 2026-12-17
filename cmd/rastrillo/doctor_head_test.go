package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/mark"
	"amadan.net/rastrillo/rastrillo/internal/themecolour"
	"amadan.net/rastrillo/rastrillo/ui"
)

// head058 reads a file from testdata/head: what rastrillo new v0.58.0,
// the last release without site-head, wrote for an app called club. The
// bare- files are the bare app's, the rest the accounts app's.
func head058(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "cmd", "rastrillo",
		"testdata", "head", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// accounts058 and bare058 are the files that release wrote that now
// change, by path in the app.
var (
	accounts058 = map[string]string{
		"internal/club/render.go":             "render-0.58.go.txt",
		"internal/club/routes.go":             "routes-0.58.go.txt",
		"internal/club/auth.go":               "auth-0.58.go.txt",
		"internal/club/templates/layout.html": "layout-0.58.html",
		"internal/club/templates/stage.html":  "stage-0.58.html",
		"internal/club/templates/signin.html": "signin-0.58.html",
	}
	bare058 = map[string]string{
		"internal/club/render.go":             "bare-render-0.58.go.txt",
		"internal/club/templates/layout.html": "bare-layout-0.58.html",
		"cmd/club/main.go":                    "bare-main-0.58.go.txt",
	}
)

// headApp is an app called club with the given v0.58.0 files, on a
// module that has since gained site-head.
func headApp(t *testing.T, files map[string]string) (dir, code string) {
	t.Helper()
	dir = t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"), fmt.Sprintf(
		"module club\n\ngo 1.24\n\nrequire %s v0.58.0\n\nreplace %s => %s\n",
		rastrilloModule, rastrilloModule, repoRoot(t)))
	code = filepath.Join(dir, "internal", "club")
	assets, _ := ui.VendoredAssets("day")
	for name, body := range assets {
		mustWrite(t, filepath.Join(code, "static", name), string(body))
	}
	for path, fixture := range files {
		mustWrite(t, filepath.Join(dir, filepath.FromSlash(path)),
			head058(t, fixture))
	}
	return dir, code
}

// edit058 replaces old, which the app's file must hold once.
func edit058(t *testing.T, path, old, with string) {
	t.Helper()
	body := readScaffold(t, path)
	if strings.Count(body, old) != 1 {
		t.Fatalf("%s does not hold %q once", path, old)
	}
	mustWrite(t, path, strings.Replace(body, old, with, 1))
}

// doctored is what doctor prints without -fix.
func doctored(t *testing.T, dir string) string {
	t.Helper()
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := exitCode(t, report.exit()); got != 0 {
		t.Errorf("exit %d, want 0", got)
	}
	return printed(report, false)
}

func says(t *testing.T, output string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(output, line) {
			t.Errorf("doctor does not say %q:\n%s", line, output)
		}
	}
}

// lineNumber is the line of src that holds text.
func lineNumber(t *testing.T, src, text string) int {
	t.Helper()
	before, _, found := strings.Cut(src, text)
	if !found {
		t.Fatalf("no %q in:\n%s", text, src)
	}
	return strings.Count(before, "\n") + 1
}

func TestUpgradeHeadInsertsOnce(t *testing.T) {
	call, title := shellHead()
	for _, name := range []string{"layout-0.58.html", "stage-0.58.html"} {
		edited, outcome := upgradeHead(head058(t, name))
		if outcome != layoutEdited {
			t.Errorf("%s: outcome %v, want edited", name, outcome)
		}
		want := "<meta name=\"viewport\" content=\"width=device-width\">\n" +
			call + "\n"
		if strings.Count(edited, want) != 1 ||
			strings.Count(edited, "site-head") != 1 {
			t.Errorf("%s: site-head is not once after the viewport:\n%s",
				name, edited)
		}
		if !strings.Contains(edited, "\n"+title+"\n") {
			t.Errorf("%s: the title is not the shells':\n%s", name, edited)
		}
		again, outcome := upgradeHead(edited)
		if again != edited || outcome != layoutCurrent {
			t.Errorf("%s: a second run changed it (%v)", name, outcome)
		}
	}
	for _, shell := range ui.LayoutNames() {
		src := todaysLayout(t, shell)
		if got, outcome := upgradeHead(src); got != src ||
			outcome != layoutCurrent {
			t.Errorf("today's %s: outcome %v, want current", shell, outcome)
		}
	}
}

func TestUpgradeHeadLeavesWhatIsCustomised(t *testing.T) {
	stock := head058(t, "stage-0.58.html")
	custom := strings.Replace(stock, "Hello", "The Club", 1)
	edited, outcome := upgradeHead(custom)
	if outcome != layoutEdited || !strings.Contains(edited, "The Club") {
		t.Errorf("a title of the app's own (%v):\n%s", outcome, edited)
	}
	const viewport = `<meta name="viewport" content="width=device-width">`
	for name, with := range map[string]string{
		"in an if":     "{{if true}}\n" + viewport + "\n{{end}}",
		"in a comment": "{{/*\n" + viewport + "\n*/}}",
		"twice":        viewport + "\n" + viewport,
		"missing":      "",
		"not alone":    viewport + "<!-- ours -->",
	} {
		src := strings.Replace(stock, viewport, with, 1)
		got, outcome := upgradeHead(src)
		if got != src || outcome != layoutUnrecognised {
			t.Errorf("viewport %s: outcome %v, edited %v", name, outcome,
				got != src)
		}
	}
}

// The names doctor looks for are the ones the partial defines.
func TestHeadTemplatesAreThePartials(t *testing.T) {
	partial := readScaffold(t, repoRoot(t), "ui", "partials",
		"site-head.html")
	var defined []string
	for _, found := range regexp.MustCompile(`{{define "([^"]+)"}}`).
		FindAllStringSubmatch(partial, -1) {
		defined = append(defined, found[1])
	}
	if !slices.Equal(defined, headTemplates) {
		t.Errorf("doctor knows %q, the partial defines %q", headTemplates,
			defined)
	}
}

// freshScaffold is the app rastrillo new writes today, called club.
func freshScaffold(t *testing.T, args ...string) string {
	t.Helper()
	dir, err := runNewInTemp(t, append(args, "club")...)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "club")
}

// With static/ at the root the name is still the one the code gives.
func TestIconsOfARootStaticUseTheCodesName(t *testing.T) {
	dir, code := headApp(t, nil)
	mustWrite(t, filepath.Join(code, "render.go"), "package club\n\n"+
		"import \""+rastrilloModule+"/ui\"\n\n"+
		"var name = ui.Site{Name: \"The Club\"}\n")
	err := os.Rename(filepath.Join(code, "static"),
		filepath.Join(dir, "static"))
	if err != nil {
		t.Fatal(err)
	}
	fixed(t, dir, false)
	checkIcons(t, filepath.Join(dir, "static"), "The Club")
	if _, err := brandOut(t, "--redraw", "--dir", dir); err != nil {
		t.Fatal(err)
	}
	checkIcons(t, filepath.Join(dir, "static"), "The Club")
}

// Another package's Site is not the app's settings, and of several only
// the renderer's is known to be the app's own.
func TestTheNameComesFromTheAppsOwnSite(t *testing.T) {
	src := func(imported, name string) string {
		return "package club\n\nimport \"" + imported + "\"\n\n" +
			"var _ = ui.Site{Name: \"" + name + "\"}\n"
	}
	const ui, other = rastrilloModule + "/ui", "club/internal/ui"
	for _, test := range []struct {
		name, want string
		files      map[string]string
	}{
		{"another ui", "club",
			map[string]string{"render.go": src(other, "Venue")}},
		{"the renderer's", "The Club", map[string]string{
			"demo.go": src(ui, "Demo"), "render.go": src(ui, "The Club")}},
		{"two that differ", "club", map[string]string{
			"demo.go": src(ui, "Demo"), "settings.go": src(ui, "The Club")}},
		{"two alike", "The Club", map[string]string{
			"demo.go":     src(ui, "The Club"),
			"settings.go": src(ui, "The Club")}},
	} {
		dir, code := headApp(t, nil)
		for name, body := range test.files {
			mustWrite(t, filepath.Join(code, name), body)
		}
		if _, err := brandOut(t, "--redraw", "--dir", dir); err != nil {
			t.Fatal(err)
		}
		t.Run(test.name, func(t *testing.T) {
			checkIcons(t, filepath.Join(code, "static"), test.want)
		})
	}
}

func TestDescriptionAdviceReadsTheSite(t *testing.T) {
	dir, code := headApp(t, accounts058)
	fixed(t, dir, false)
	render := filepath.Join(code, "render.go")
	edit058(t, render, "\"Welcome to club.\"", "\"Chess every Tuesday.\"")
	edit058(t, render, "var pages,",
		"var greeting = \"Welcome to club.\"\n\nvar pages,")
	if output := doctored(t, dir); strings.Contains(output,
		stockDescription) {
		t.Errorf("doctor names a line that is no description:\n%s", output)
	}
}

func TestDoctorWritesMissingIconsOnly(t *testing.T) {
	dir, code := headApp(t, accounts058)
	static := filepath.Join(code, "static")
	fixed(t, dir, false)
	checkIcons(t, static, "club")

	dir, code = headApp(t, accounts058)
	static = filepath.Join(code, "static")
	mustWrite(t, filepath.Join(static, mark.FaviconSVG), squareLogo)
	says(t, doctored(t, dir), "internal/club/static: ")
	output := fixed(t, dir, false)
	holds(t, static, mark.FaviconSVG, []byte(squareLogo))
	for _, name := range headFiles {
		if _, err := os.Stat(filepath.Join(static, name)); err != nil {
			t.Error(err)
		}
	}
	if strings.Count(output, "was missing)") != 6 {
		t.Errorf("-fix did not write six files:\n%s", output)
	}
}

// The icons are in the colours of the theme.css the run leaves: the one
// it copies, or an edited one it keeps. --force may replace that too.
func TestFixDrawsInTheThemeItLeaves(t *testing.T) {
	signal, _ := ui.ThemeCSS("signal")
	day, _ := ui.ThemeCSS("day")
	own := append(slices.Clone(signal), "\n/* ours */\n"...)
	for name, test := range map[string]struct {
		css, want []byte
		mine      bool
		theme     string
		force     bool
	}{
		"--theme":           {css: day, want: signal, theme: "signal"},
		"an edited file":    {css: own, want: own, mine: true},
		"forced over edits": {css: own, want: day, mine: true, force: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir, code := headApp(t, accounts058)
			static := filepath.Join(code, "static")
			mustWrite(t, filepath.Join(static, "theme.css"),
				string(test.css))
			if test.mine {
				mustWrite(t, filepath.Join(dir, "internal", "clubtest",
					"vendored_test.go"), "package club_test\n\n"+
					"const vendoredTheme = \"day\"\n\nvar vendoredIsMine = "+
					"map[string]bool{\n\t\"theme.css\": true,\n}\n\n"+
					"func TestVendoredAssetsMatchTheLibrary() {}\n")
			}
			findings, err := diagnose(dir, test.theme)
			if err != nil {
				t.Fatal(err)
			}
			err = findings.applyFix(&bytes.Buffer{}, test.force)
			if err != nil {
				t.Fatal(err)
			}
			holds(t, static, "theme.css", test.want)
			theme, _ := themecolour.Parse(test.want)
			drawn, err := mark.Drawn("club", theme)
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{mark.FaviconSVG, mark.Card} {
				holds(t, static, file, drawn[file])
			}
		})
	}
}

// The advice about a drawn mark and the first description is only
// advice. The run that writes them gives it too, and so does every one
// after, until the app has its own.
func TestDoctorAdvisesOnDrawnMarkAndPlaceholder(t *testing.T) {
	dir, code := headApp(t, accounts058)
	favicon := "internal/club/static/favicon.svg: " + drawnMark
	description := ": " + stockDescription
	says(t, fixed(t, dir, false), favicon, description)
	output := doctored(t, dir) // which also checks the exit status
	says(t, output, favicon, fmt.Sprintf("internal/club/render.go:%d%s",
		lineNumber(t, readScaffold(t, code, "render.go"), "Description:"),
		description))
	mustWrite(t, filepath.Join(code, "static", mark.FaviconSVG), squareLogo)
	edit058(t, filepath.Join(code, "render.go"), "Welcome to club.",
		"Chess every Tuesday.")
	output = doctored(t, dir)
	if strings.Contains(output, drawnMark) ||
		strings.Contains(output, stockDescription) {
		t.Errorf("doctor still asks for a logo or description:\n%s", output)
	}
}

// The name is the one render.go gives, else the module path's last part.
func TestFixNamesTheAppOnce(t *testing.T) {
	dir, code := headApp(t, accounts058)
	edit058(t, filepath.Join(code, "render.go"),
		"var assets = rastrillo.NewAssets(appFS)",
		"var assets = rastrillo.NewAssets(appFS)\n\n"+
			"var site = ui.Site{Name: \"The Club\"}")
	edit058(t, filepath.Join(code, "render.go"), "Assets: assets,\n\t\t//",
		"Assets: assets, Site: site,\n\t\t//")
	fixed(t, dir, false)
	checkIcons(t, filepath.Join(code, "static"), "The Club")
	if auth := readScaffold(t, code, "auth.go"); !strings.Contains(auth,
		"site.Name") {
		t.Errorf("the sign-in screen does not read the app's site:\n%s", auth)
	}

	dir, code = headApp(t, accounts058)
	edit058(t, filepath.Join(dir, "go.mod"), "module club", "module team/club")
	edit058(t, filepath.Join(code, "auth.go"), `{"Name": "club"}`,
		`{"Name": "team/club"}`)
	fixed(t, dir, false)
	checkSite(t, readScaffold(t, code, "render.go"), "club")
	if auth := readScaffold(t, code, "auth.go"); !strings.Contains(auth,
		"site.Name") {
		t.Errorf("the sign-in screen keeps the module path:\n%s", auth)
	}
}
