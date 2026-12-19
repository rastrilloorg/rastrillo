package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// An app that v0.58.0 scaffolded serves, after -fix and generate, the
// same head a new app does, on the home page and the sign-in screen, and
// the same sign-in card, icon and all.
func TestDoctorFixMatchesAFreshApp(t *testing.T) {
	if testing.Short() {
		t.Skip("scaffolds and builds whole apps")
	}
	for shape, files := range map[string]map[string]string{
		"accounts": accounts058, "bare": bare058,
	} {
		t.Run(shape, func(t *testing.T) {
			dir := scaffoldApp(t, "club", "--scaffold", shape)
			paths := []string{"/"}
			if shape == "accounts" {
				paths = append(paths, "/signin?return_to=%2Faccount")
			}
			fresh := headsOf(t, dir, paths)
			downgrade(t, dir, files)
			old := headsOf(t, dir, paths)
			fixed(t, dir, false)
			if err := runGenerate([]string{dir}); err != nil {
				t.Fatal(err)
			}
			upgraded := headsOf(t, dir, paths)
			for index, path := range paths {
				if upgraded[index] != fresh[index] ||
					old[index] == fresh[index] {
					t.Errorf("%s: the head and card are\n%s\nwant\n%s", path,
						upgraded[index], fresh[index])
				}
			}
			if out, err := goIn(dir, "vet", "./..."); err != nil {
				t.Errorf("go vet:\n%s", out)
			}
		})
	}
}

// downgrade puts v0.58.0's files over a new app's, and takes away the
// icons that release did not write.
func downgrade(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for path, fixture := range files {
		mustWrite(t, filepath.Join(dir, filepath.FromSlash(path)),
			head058(t, fixture))
	}
	for _, name := range headFiles {
		err := os.Remove(filepath.Join(dir, "internal", "club", "static",
			name))
		if err != nil {
			t.Fatal(err)
		}
	}
}

var (
	headElement = regexp.MustCompile(`(?s)<head>.*</head>`)
	signinCard  = regexp.MustCompile(`(?s)<main .*</main>`)
	// powValue is a value of the form's proof of work, new in each page.
	powValue = regexp.MustCompile(
		`(data-pow-nonce=|name="pow_\w+" value=)"[^"]*"`)
)

// headsOf builds the app and reads the head it serves at each path, with
// the card after it on the sign-in screen.
func headsOf(t *testing.T, dir string, paths []string) []string {
	t.Helper()
	out, err := goIn(dir, "build", "-buildvcs=false", "-o", "club.bin",
		"./cmd/club")
	if err != nil {
		t.Fatalf("go build:\n%s", out)
	}
	t.Setenv("CLUB_ORIGIN", "https://club.example")
	var heads []string
	for _, path := range paths {
		page := getFromBinary(t, filepath.Join(dir, "club.bin"), dir, path)
		head := headElement.FindString(page)
		if strings.HasPrefix(path, "/signin") {
			head += powValue.ReplaceAllString(signinCard.FindString(page),
				"$1")
		}
		heads = append(heads, head)
	}
	return heads
}

func layoutOf(dir string) string {
	return filepath.Join(dir, "internal", "club", "templates",
		"layout.html")
}

// A second layout of the app's own is upgraded with the first. One kept
// away from the code is only named, and an email's is neither.
func TestFixUpgradesEveryHead(t *testing.T) {
	dir, code := headApp(t, accounts058)
	admin := filepath.Join(code, "templates", "admin", "layout.html")
	email := filepath.Join(code, "templates", "email", "layout.html")
	print := filepath.Join(dir, "print", "layout.html")
	mustWrite(t, admin, head058(t, "stage-0.58.html"))
	mustWrite(t, print, head058(t, "stage-0.58.html"))
	mustWrite(t, email, "<p>{{.Body}}</p>\n")
	mustWrite(t, filepath.Join(code, "admin.go"), `package club

import "amadan.net/rastrillo/rastrillo/ui"

var admin, _ = ui.NewPages(ui.PagesConfig{App: appFS, Site: site,
	Layout: "templates/admin/layout.html"})
`)
	output := doctored(t, dir)
	says(t, output, "\nprint/layout.html: "+doctorHeadLineLeft)
	if strings.Contains(output, "email") {
		t.Errorf("doctor names the email's layout:\n%s", output)
	}
	fixed(t, dir, false)
	if !strings.Contains(readScaffold(t, admin), "site-head") {
		t.Error("-fix did not edit the admin layout")
	}
	if readScaffold(t, print) != head058(t, "stage-0.58.html") ||
		readScaffold(t, email) != "<p>{{.Body}}</p>\n" {
		t.Error("-fix edited a layout it should leave")
	}
}

// An app with static/ at its root keeps its code in internal/, which
// gets advice and no edit.
func TestDoctorReadsCodeAwayFromStatic(t *testing.T) {
	dir, code := headApp(t, accounts058)
	err := os.Rename(filepath.Join(code, "static"),
		filepath.Join(dir, "static"))
	if err != nil {
		t.Fatal(err)
	}
	src := readScaffold(t, code, "render.go")
	says(t, doctored(t, dir), fmt.Sprintf("internal/club/render.go:%d: ",
		lineNumber(t, src, "ui.PagesConfig{")),
		"internal/club/templates/layout.html: "+doctorHeadLineLeft)
	fixed(t, dir, false)
	if readScaffold(t, code, "render.go") != src {
		t.Error("-fix edited render.go")
	}
}

// ui.NewPages in a comment, a test or another layout's config does not
// show that ui draws this one.
func TestFixNeedsTheLayoutsOwnPages(t *testing.T) {
	const pages = "ui.NewPages(ui.PagesConfig{App: appFS, " +
		"Layout: \"templates/layout.html\"})"
	const imports = "package club\n\nimport (\n\t\"embed\"\n\n\t\"" +
		rastrilloModule + "/ui\"\n)\n\n"
	const files = "var appFS embed.FS\n\n"
	const head = imports + "//go:embed templates static\n" + files
	for name, test := range map[string]struct{ file, src string }{
		"a comment": {"render.go", head + "// " + pages + "\n"},
		"a test":    {"pages_test.go", head + "var _, _ = " + pages + "\n"},
		"another layout": {"render.go", head + "var _, _ = " +
			strings.Replace(pages, "layout.html", "stage.html", 1) + "\n"},
		"another ui": {"render.go", strings.Replace(head, rastrilloModule,
			"club", 1) + "var _, _ = " + pages + "\n"},
		"files it was given": {"render.go", imports + "func draw(" +
			"appFS embed.FS) { _, _ = " + pages + " }\n"},
		"another folder's files": {"render.go", imports +
			"// No templates here.\n//go:embed static\n" + files +
			"var _, _ = " + pages + "\n"},
		"a parameter over its files": {"render.go", head +
			"func draw(appFS embed.FS) { _, _ = " + pages + " }\n"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, code := headApp(t, map[string]string{
				"internal/club/templates/layout.html": "layout-0.58.html"})
			mustWrite(t, filepath.Join(code, test.file), test.src)
			layout := readScaffold(t, layoutOf(dir))
			says(t, doctored(t, dir),
				"internal/club/templates/layout.html: "+doctorHeadLineLeft)
			fixed(t, dir, false)
			if readScaffold(t, layoutOf(dir)) != layout {
				t.Error("-fix edited the layout")
			}
		})
	}
}

// A layout nothing says ui.NewPages draws may not have the partial.
func TestFixLeavesALayoutItCannotPlace(t *testing.T) {
	dir, code := headApp(t, accounts058)
	for _, name := range []string{"render.go", "auth.go"} {
		if err := os.Remove(filepath.Join(code, name)); err != nil {
			t.Fatal(err)
		}
	}
	layout := readScaffold(t, layoutOf(dir))
	says(t, doctored(t, dir),
		"internal/club/templates/layout.html: "+doctorHeadLineLeft)
	fixed(t, dir, false)
	if readScaffold(t, layoutOf(dir)) != layout {
		t.Error("-fix edited the layout")
	}
}

// A layout that calls a partial its module lacks does not parse, so an
// app on a module without site-head gets nothing, --force included.
func TestFixNeedsAModuleWithSiteHead(t *testing.T) {
	old := t.TempDir()
	for _, module := range []string{
		"require " + rastrilloModule + " v0.57.0",
		"require " + rastrilloModule + " v0.58.0",
		"require " + rastrilloModule + " v0.58.0\n\nreplace " +
			rastrilloModule + " => " + old,
		"require " + rastrilloModule + " v0.60.0\n\nreplace " +
			rastrilloModule + " => example.com/fork v0.58.0",
	} {
		dir, _ := headApp(t, accounts058)
		mustWrite(t, filepath.Join(dir, "go.mod"),
			"module club\n\ngo 1.24\n\n"+module+"\n")
		before := filesUnder(t, dir)
		report, err := diagnose(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		report.applyFix(&bytes.Buffer{}, true)
		sameFiles(t, before, filesUnder(t, dir))
	}
	dir, _ := headApp(t, accounts058)
	mustWrite(t, filepath.Join(dir, "go.mod"), "module club\n\ngo 1.24\n\n"+
		"require "+rastrilloModule+" v0.58.0\n")
	// The binary may be newer, which is a finding of its own.
	advice := func() string {
		report, err := diagnose(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		return printed(report, false)
	}
	says(t, advice(), "\n"+doctorHeadOldModule+"\n")
	mustWrite(t, layoutOf(dir), todaysLayout(t, "column"))
	mustWrite(t, filepath.Join(filepath.Dir(layoutOf(dir)), "stage.html"),
		todaysLayout(t, "stage"))
	if output := advice(); strings.Contains(output, doctorHeadOldModule) {
		t.Errorf("doctor asks an app with site-head to upgrade:\n%s", output)
	}
	for version, want := range map[string]bool{"v0.58.0": false,
		"v0.58.1": true, "v0.59.0": true, "": false} {
		findings := &report{appVersion: version}
		if got := findings.hasSiteHead(); got != want {
			t.Errorf("%q has site-head: %v, want %v", version, got, want)
		}
	}
}

// A fork's own version numbers say nothing about what it holds, and a
// pseudo-version is numbered after a tag its commit may be far from. Only
// the module itself settles those.
func TestDoctorLooksInAForkForSiteHead(t *testing.T) {
	for partial, holds := range map[string]bool{"": false, "{{/**/}}": false,
		`{{define "head"}}{{end}}`: false, `{{define "site-head"}}`: false,
		`{{define "site-head"}}{{path $ .}}{{end}}`: true} {
		cache := t.TempDir()
		t.Setenv("GOMODCACHE", cache)
		t.Setenv("GOFLAGS", "")
		download := filepath.Join(cache, "cache", "download",
			"example.com", "fork", "@v")
		mustWrite(t, filepath.Join(download, "v1.0.0.info"),
			`{"Version":"v1.0.0"}`)
		mustWrite(t, filepath.Join(download, "v1.0.0.mod"),
			"module "+rastrilloModule+"\n")
		mustWrite(t, filepath.Join(download, "v1.0.0.ziphash"), "h1:x=")
		fork := filepath.Join(cache, "example.com", "fork@v1.0.0")
		mustWrite(t, filepath.Join(fork, "go.mod"),
			"module "+rastrilloModule+"\n")
		if partial != "" {
			mustWrite(t, filepath.Join(fork, "ui", "partials",
				"site-head.html"), partial)
		}
		dir, _ := headApp(t, accounts058)
		mustWrite(t, filepath.Join(dir, "go.mod"), "module club\n\n"+
			"go 1.24\n\nrequire "+rastrilloModule+" v0.60.0\n\nreplace "+
			rastrilloModule+" => example.com/fork v1.0.0\n")
		mustWrite(t, filepath.Join(dir, "go.sum"),
			"example.com/fork v1.0.0 h1:x=\nexample.com/fork v1.0.0/go.mod "+
				"h1:7xQ55UCm5E6iWnhQZP3PmK6AgJY14Jaf5LFWDGLGLr8=\n")
		before := readScaffold(t, layoutOf(dir))
		output := doctored(t, dir)
		fixed(t, dir, false)
		if edited := readScaffold(t, layoutOf(dir)) != before; edited !=
			holds || strings.Contains(output, doctorHeadOldModule) == holds {
			t.Errorf("the fork's partial: %q, edited: %v\n%s", partial,
				edited, output)
		}
	}
}

// go reads the go.mod of a folder above when there is none here. That
// one's rastrillo, even rastrillo itself, is not the app's.
func TestDoctorTrustsNoModuleFromAFolderAbove(t *testing.T) {
	above := t.TempDir()
	mustWrite(t, filepath.Join(above, "go.mod"),
		"module "+rastrilloModule+"\n\ngo 1.24\n")
	mustWrite(t, filepath.Join(above, "ui", "partials", "site-head.html"),
		`{{define "site-head"}}x{{end}}`)
	dir := filepath.Join(above, "app")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	findings := &report{dir: dir,
		appVersion: "v0.58.1-0.20261216232935-3d99bb7c1eeb"}
	if findings.hasSiteHead() {
		t.Error("doctor trusts a pseudo-version it cannot find")
	}
}

// A go.work can have the app built with another rastrillo than the one
// its go.mod names, so only that one settles what its ui has.
func TestFixAsksTheWorkspaceWhichRastrilloItBuildsWith(t *testing.T) {
	for partial, holds := range map[string]bool{
		"": false, `{{define "site-head"}}x{{end}}`: true} {
		dir, _ := headApp(t, accounts058)
		mustWrite(t, filepath.Join(dir, "go.mod"), "module club\n\n"+
			"go 1.24\n\nrequire "+rastrilloModule+" v0.60.0\n")
		checkout := t.TempDir()
		mustWrite(t, filepath.Join(checkout, "go.mod"),
			"module "+rastrilloModule+"\n\ngo 1.24\n")
		if partial != "" {
			mustWrite(t, filepath.Join(checkout, "ui", "partials",
				"site-head.html"), partial)
		}
		work := filepath.Join(t.TempDir(), "go.work")
		mustWrite(t, work, fmt.Sprintf("go 1.24\n\nuse (\n\t%s\n\t%s\n)\n",
			dir, checkout))
		t.Setenv("GOWORK", work)
		t.Setenv("GOFLAGS", "")
		before := readScaffold(t, layoutOf(dir))
		findings, err := diagnose(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		output := printed(findings, false)
		if strings.Contains(output, doctorHeadOldWorkspace) == holds {
			t.Errorf("the checkout's partial: %q\n%s", partial, output)
		}
		findings.applyFix(&bytes.Buffer{}, true)
		if edited := readScaffold(t, layoutOf(dir)) != before; edited !=
			holds {
			t.Errorf("the checkout's partial: %q, edited: %v", partial,
				edited)
		}
	}
}

// The edits, the sign-in screen and the new files are one change.
func TestFixRollsBackTheHead(t *testing.T) {
	app := func(t *testing.T) (string, string) {
		return headApp(t, accounts058)
	}
	dir, _ := app(t)
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	moves := 0
	report.rename = func(from, to string) error {
		moves++
		return os.Rename(from, to)
	}
	if err := report.applyFix(&bytes.Buffer{}, false); err != nil {
		t.Fatal(err)
	}
	// Six files edited, each moved aside and in, and seven written.
	if moves != 19 {
		t.Errorf("-fix made %d moves, want 19", moves)
	}
	for _, refused := range []int{1, 7, 8, 13, 19} {
		rollsBackAtMoveOf(t, app, refused)
	}
}

func TestFixTheHeadTwiceWritesNothing(t *testing.T) {
	dir, _ := headApp(t, accounts058)
	output := fixed(t, dir, false)
	for path := range accounts058 {
		says(t, output, "  edited      "+path+" (")
	}
	before := filesUnder(t, dir)
	says(t, fixed(t, dir, false), "Nothing re-copied")
	sameFiles(t, before, filesUnder(t, dir))
}

// A layout that still needs Fiesta 2 gets both edits at once, and the
// report says both.
func TestFixUpgradesAFiesta1HeadToo(t *testing.T) {
	dir, _ := headApp(t, accounts058)
	mustWrite(t, layoutOf(dir), fiesta1(t, "sidebar-0.52.html"))
	says(t, doctored(t, dir), "internal/club/templates/layout.html: "+
		doctorLayoutUpgrade+" "+doctorHeadUpgrade)
	says(t, fixed(t, dir, false), "("+doctorEditedLayout+"; "+
		doctorEditedHead+")")
	layout := readScaffold(t, layoutOf(dir))
	if strings.Contains(layout, "static/shell.css") ||
		!strings.Contains(layout, "site-head") {
		t.Errorf("-fix made only one of the edits:\n%s", layout)
	}
}

// doctor says where a plain bare app keeps its icon and edits nothing.
func TestDoctorAdvisesAPlainBareApp(t *testing.T) {
	dir := freshScaffold(t, "--scaffold", "bare", "--design-system=false")
	app := filepath.Join(dir, "internal", "club", "app.go")
	says(t, doctored(t, dir), "internal/club/app.go: "+doctorPlainIcon)
	src := readScaffold(t, app)
	start := strings.Index(src, `<link rel="icon"`)
	end := start + strings.Index(src[start:], "\n") + 1
	mustWrite(t, app, src[:start]+src[end:])
	says(t, doctored(t, dir), "internal/club/app.go: "+doctorPlainNoIcon)
	before := filesUnder(t, dir)
	fixed(t, dir, false)
	sameFiles(t, before, filesUnder(t, dir))
}
