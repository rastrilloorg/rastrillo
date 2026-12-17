package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/ui"
)

// fiesta1App is doctorApp as Rastrillo v0.52.0 left it, on a module
// that has since moved to Fiesta 2: tokens.css and shell.css as that
// release vendored them, its data.css, none of Fiesta 2's stylesheets,
// the sidebar layout, and both scaffolds' tests (the full scaffold's
// index test and the bare one's app test).
func fiesta1App(t *testing.T) (dir, static string) {
	t.Helper()
	dir = doctorApp(t, rastrilloVersion(), "day")
	static = filepath.Join(dir, "internal", "demoapp", "static")
	for _, name := range []string{"core.css", "extras.css",
		"shell-console.css", "shell-sidebar.css", "shell-topbar.css"} {
		if err := os.Remove(filepath.Join(static, name)); err != nil {
			t.Fatal(err)
		}
	}
	tokens, err := os.ReadFile("testdata/retired/tokens-1.10.0.css")
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(static, "tokens.css"), string(tokens))
	for _, name := range []string{"shell.css", "data.css"} {
		mustWrite(t, filepath.Join(static, name), fiesta1(t, name))
	}
	mustWrite(t, layoutPath(dir), fiesta1(t, "sidebar-0.52.html"))
	for name, test := range map[string]string{
		"index_test.go": "index_test.go.txt", "app_test.go": "app_test.go.txt",
	} {
		mustWrite(t, filepath.Join(dir, "internal", "demoapp", name),
			fiesta1(t, test))
	}
	return dir, static
}

// fileSnapshot is one file's bytes and when it was last written.
type fileSnapshot struct {
	body     string
	modified time.Time
}

// filesUnder reads every file under dir, hidden ones included.
func filesUnder(t *testing.T, dir string) map[string]fileSnapshot {
	t.Helper()
	files := map[string]fileSnapshot{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry,
		err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		info, statErr := entry.Info()
		if err != nil || statErr != nil {
			return err
		}
		files[rel(dir, path)] = fileSnapshot{string(body), info.ModTime()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func sameFiles(t *testing.T, before, after map[string]fileSnapshot) {
	t.Helper()
	for path, was := range before {
		if now, ok := after[path]; !ok || now != was {
			t.Errorf("%s changed", path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("%s was left behind", path)
		}
	}
}

func TestFixUpgradesAFiesta1App(t *testing.T) {
	dir, static := fiesta1App(t)
	output := fixed(t, dir, false)
	assets, _ := ui.VendoredAssets("day")
	for _, name := range ui.VendoredNames() {
		holds(t, static, name, assets[name])
	}
	holds(t, static, "tokens.css", nil)
	holds(t, static, "shell.css", nil)
	layout, err := os.ReadFile(layoutPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	want := stylesheetBlock(todaysLayout(t, "sidebar"))
	if got := stylesheetBlock(string(layout)); got != want {
		t.Errorf("the layout's stylesheet lines are\n%s\nwant\n%s", got, want)
	}
	app := filepath.Join(dir, "internal", "demoapp")
	for name, test := range map[string]string{
		"index_test.go": "index_test.go.txt", "app_test.go": "app_test.go.txt",
	} {
		want := strings.ReplaceAll(fiesta1(t, test), "static/tokens",
			"static/core")
		holds(t, app, name, []byte(want))
	}
	for _, line := range []string{
		"  removed     internal/demoapp/static/tokens.css (",
		"  edited      internal/demoapp/templates/layout.html (",
		"  edited      internal/demoapp/index_test.go (",
		"  wrote       internal/demoapp/static/core.css (",
		"  re-copied   internal/demoapp/static/data.css (",
		"\nWrote 5 files and re-copied 1 file from ",
	} {
		if !strings.Contains(output, line) {
			t.Errorf("--fix did not say %q:\n%s", line, output)
		}
	}
}

// Every move -fix makes is one of a single change: whichever fails,
// the app is as it was, to the byte, with nothing left beside it.
func TestFixRollsBackTheWholeUpgrade(t *testing.T) {
	moves := 0
	dir, _ := fiesta1App(t)
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	report.rename = func(from, to string) error {
		moves++
		return os.Rename(from, to)
	}
	if err := report.applyFix(&bytes.Buffer{}, false); err != nil {
		t.Fatal(err)
	}
	if moves < 4 {
		t.Fatalf("the upgrade made %d moves", moves)
	}
	for failing := 1; failing <= moves; failing++ {
		rollsBackAtMoveOf(t, fiesta1App, failing)
	}
}

// rollsBackAtMoveOf fails the refused move of -fix on the app made
// and checks every file is as it was.
func rollsBackAtMoveOf(t *testing.T,
	app func(*testing.T) (string, string), refused int,
) {
	t.Helper()
	dir, _ := app(t)
	before := filesUnder(t, dir)
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	move := 0
	report.rename = failing(func(string, string) bool {
		move++
		return move == refused
	})
	err = report.applyFix(&bytes.Buffer{}, false)
	if err == nil || !strings.HasSuffix(err.Error(), "all are as they were") {
		t.Errorf("move %d failed: %v", refused, err)
	}
	sameFiles(t, before, filesUnder(t, dir))
}

// After -fix, doctor finds nothing to do, and a second -fix writes
// nothing.
func TestFixTwiceIsClean(t *testing.T) {
	dir, _ := fiesta1App(t)
	// A module and code that give site-head all it reads, so nothing is
	// left to say.
	mod := filepath.Join(dir, "go.mod")
	mustWrite(t, mod, readScaffold(t, mod)+"\nreplace "+rastrilloModule+
		" => "+repoRoot(t)+"\n")
	mustWrite(t, filepath.Join(dir, "internal", "demoapp", "render.go"),
		`package demoapp

import (
	"embed"

	"amadan.net/rastrillo/rastrillo/ui"
)

//go:embed templates
var appFS embed.FS
var pages, _ = ui.NewPages(ui.PagesConfig{App: appFS,
	Layout: "templates/layout.html", Site: ui.Site{Name: "demo"}})
var guard = ui.WithOrigin("https://demo.example")
`)
	fixed(t, dir, false)
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range report.files {
		if file.state != fileOK {
			t.Errorf("%s: state %v after --fix", file.name, file.state)
		}
	}
	if len(report.retired)+len(report.edits)+len(report.advice) > 0 {
		t.Errorf("more to do after --fix:\n%s", printed(report, false))
	}
	before := filesUnder(t, dir)
	var output bytes.Buffer
	if err := report.applyFix(&output, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "Nothing re-copied") {
		t.Errorf("the second --fix says:\n%s", output.String())
	}
	sameFiles(t, before, filesUnder(t, dir))
}

// A layout doctor cannot edit stays as it is, with the line to change
// named, and so does the retired file it still links; the rest of the
// upgrade goes ahead.
func TestUnrecognisedLayoutGetsAdvice(t *testing.T) {
	dir, static := fiesta1App(t)
	layout := strings.Replace(fiesta1(t, "sidebar-0.52.html"),
		scaffoldShellLink, strings.Replace(scaffoldShellLink, " href",
			` media="screen" href`, 1), 1)
	mustWrite(t, layoutPath(dir), layout)
	index := filepath.Join(dir, "internal", "demoapp", "index_test.go")
	mustWrite(t, index, strings.Replace(fiesta1(t, "index_test.go.txt"),
		"TestBareAssetNameStaysFresh", "TestTokensStayFresh", 1))
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	advice := printed(report, false)
	for _, line := range []string{
		"internal/demoapp/templates/layout.html:14: " + doctorShellLineLeft,
		"internal/demoapp/index_test.go:62: " + doctorTestLineLeft,
		"internal/demoapp/index_test.go:64: " + doctorTestLineLeft,
		"  retired  " + strings.Replace(doctorRetiredLinked, "%s",
			"shell.css", 1),
	} {
		if !strings.Contains(advice, line) {
			t.Errorf("the report does not say %q:\n%s", line, advice)
		}
	}
	fixed(t, dir, false)
	holds(t, filepath.Dir(layoutPath(dir)), "layout.html", []byte(layout))
	holds(t, static, "shell.css", []byte(fiesta1(t, "shell.css")))
	holds(t, static, "tokens.css", nil)
	holds(t, static, "core.css", ui.CoreCSS())
}

// An app that keeps static/ at its root keeps its layout elsewhere, as
// examples/tickets does, and links tokens.css itself: tokens.css stays
// until that line changes, and the line is named.
func TestRetiredFileStaysWhileATemplateLinksIt(t *testing.T) {
	dir, static := fiesta1App(t)
	printing := filepath.Join(dir, "internal", "demoapp", "templates",
		"print", "layout.html")
	mustWrite(t, printing, "{{define \"print\"}}\n"+
		`<link rel="stylesheet" href="{{path $ "/static/tokens.css"}}">`+
		"\n{{end}}\n")
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	advice := printed(report, false)
	for _, line := range []string{
		"internal/demoapp/templates/print/layout.html:2: " +
			doctorTokensLineLeft,
		"  retired  " + strings.Replace(doctorRetiredLinked, "%s",
			"tokens.css", 1),
	} {
		if !strings.Contains(advice, line) {
			t.Errorf("the report does not say %q:\n%s", line, advice)
		}
	}
	fixed(t, dir, false)
	tokens, _ := os.ReadFile("testdata/retired/tokens-1.10.0.css")
	holds(t, static, "tokens.css", tokens)
	holds(t, static, "shell.css", nil)
}

// A layout in another template format links tokens.css as surely as
// one in .html does, so tokens.css stays while it does.
func TestRetiredFileStaysWhileAnyTemplateFormatLinksIt(t *testing.T) {
	tokens, _ := os.ReadFile("testdata/retired/tokens-1.10.0.css")
	for _, extension := range []string{".gohtml", ".tmpl", ".htm"} {
		t.Run(extension, func(t *testing.T) {
			dir, static := fiesta1App(t)
			mustWrite(t, filepath.Join(dir, "internal", "demoapp",
				"templates", "print"+extension),
				`<link rel="stylesheet" href="{{path $ `+
					`(asset "static/tokens.css")}}">`+"\n")
			fixed(t, dir, false)
			holds(t, static, "tokens.css", tokens)
		})
	}
}

// adminLayout is where an app with a second layout keeps it in these
// tests.
func adminLayout(dir string) string {
	return filepath.Join(dir, "internal", "demoapp", "templates",
		"admin", "layout.html")
}

// twoLayoutApp is fiesta1App with a second copy of the scaffold's
// layout, as an app with an admin area keeps one.
func twoLayoutApp(t *testing.T) (dir, static string) {
	t.Helper()
	dir, static = fiesta1App(t)
	mustWrite(t, adminLayout(dir), fiesta1(t, "topbar-0.50.html"))
	return dir, static
}

// -fix edits every layout with the scaffold's lines, not only
// templates/layout.html, adding the component line where one lacks
// it.
func TestFixUpgradesEveryLayout(t *testing.T) {
	dir, static := twoLayoutApp(t)
	output := fixed(t, dir, false)
	holds(t, static, "shell.css", nil)
	for path, shell := range map[string]string{
		layoutPath(dir): "sidebar", adminLayout(dir): "topbar",
	} {
		layout, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := stylesheetBlock(todaysLayout(t, shell))
		if got := stylesheetBlock(string(layout)); got != want {
			t.Errorf("%s's stylesheet lines are\n%s\nwant\n%s",
				rel(dir, path), got, want)
		}
	}
	edited := "  edited      internal/demoapp/templates/admin/layout.html ("
	if !strings.Contains(output, edited) {
		t.Errorf("--fix did not say %q:\n%s", edited, output)
	}
}

// A second layout whose shell link is not the scaffold's stays as it
// is, named with the line to change, and shell.css stays with it; the
// layout -fix recognises is still edited.
func TestUnrecognisedSecondLayoutGetsAdvice(t *testing.T) {
	dir, static := twoLayoutApp(t)
	printing := filepath.Join(dir, "internal", "demoapp", "templates",
		"print.gohtml")
	layout := strings.Replace(fiesta1(t, "sidebar-0.52.html"),
		scaffoldShellLink, strings.Replace(scaffoldShellLink, " href",
			` media="screen" href`, 1), 1)
	mustWrite(t, printing, layout)
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	advice := printed(report, false)
	line := "internal/demoapp/templates/print.gohtml:14: " +
		doctorShellLineLeft
	if !strings.Contains(advice, line) {
		t.Errorf("the report does not say %q:\n%s", line, advice)
	}
	fixed(t, dir, false)
	holds(t, filepath.Dir(printing), "print.gohtml", []byte(layout))
	holds(t, static, "shell.css", []byte(fiesta1(t, "shell.css")))
	admin, _ := os.ReadFile(adminLayout(dir))
	if strings.Contains(string(admin), "static/shell.css") {
		t.Errorf("the recognised layout was not edited:\n%s", admin)
	}
}

// Both layouts' edits are in the one change: whichever move fails,
// both are as they were.
func TestFixRollsBackEveryLayout(t *testing.T) {
	moves := 0
	dir, _ := twoLayoutApp(t)
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	report.rename = func(from, to string) error {
		moves++
		return os.Rename(from, to)
	}
	if err := report.applyFix(&bytes.Buffer{}, false); err != nil {
		t.Fatal(err)
	}
	for failing := 1; failing <= moves; failing++ {
		rollsBackAtMoveOf(t, twoLayoutApp, failing)
	}
}
