package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/ui"
)

// fiesta1 reads a file from testdata/fiesta1: what Rastrillo's own
// scaffold and layouts wrote into apps before Fiesta 2, copied from
// the release named in the file's name, or from v0.52.0.
func fiesta1(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile("testdata/fiesta1/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// stylesheetBlock is a layout's lines from its first stylesheet link
// to the rastrillo.js tag: the lines Fiesta 2 changes.
func stylesheetBlock(layout string) string {
	start := strings.Index(layout, `<link rel="stylesheet"`)
	end := strings.Index(layout, `static/rastrillo.js`)
	if start < 0 || end < start {
		return ""
	}
	return layout[start:end]
}

func todaysLayout(t *testing.T, shell string) string {
	t.Helper()
	layout, ok := ui.Layout(shell)
	if !ok {
		t.Fatalf("no %s layout", shell)
	}
	return string(layout)
}

const scaffoldShellLink = `<link rel="stylesheet" ` +
	`href="{{path $ (asset "static/shell.css")}}">`

func TestUpgradeLayoutEditsTheScaffoldsLines(t *testing.T) {
	for _, test := range []struct{ name, file, shell string }{
		{"v0.52 sidebar", "sidebar-0.52.html", "sidebar"},
		{"v0.52 topbar", "topbar-0.52.html", "topbar"},
		{"v0.50 topbar, before the component line", "topbar-0.50.html",
			"topbar"},
	} {
		edited, outcome := upgradeLayout(fiesta1(t, test.file))
		if outcome != layoutEdited {
			t.Errorf("%s: outcome %v, want edited", test.name, outcome)
		}
		want := stylesheetBlock(todaysLayout(t, test.shell))
		if got := stylesheetBlock(edited); got != want || want == "" {
			t.Errorf("%s: the stylesheet lines are\n%s\nwant\n%s",
				test.name, got, want)
		}
	}
}

// The scaffold's lines are recognised with their whitespace changed,
// and in the spelling layouts had before the base path.
func TestUpgradeLayoutAllowsForWhitespace(t *testing.T) {
	spaced := strings.Replace(fiesta1(t, "sidebar-0.52.html"),
		scaffoldShellLink, `  <link  rel="stylesheet"  href="{{ path $ `+
			`( asset "static/shell.css" ) }}" >`, 1)
	spaced = strings.Replace(spaced, "phone;\n     only", "phone; only", 1)
	for name, layout := range map[string]string{
		"spaced": spaced, "v0.29": fiesta1(t, "sidebar-0.29.html"),
	} {
		edited, outcome := upgradeLayout(layout)
		if name == "v0.29" {
			if outcome != layoutUnrecognised || edited != layout {
				t.Errorf("v0.29 links tokens.css itself: outcome %v", outcome)
			}
			continue
		}
		if outcome != layoutEdited || strings.Contains(edited, "shell.css") {
			t.Errorf("%s: outcome %v:\n%s", name, outcome,
				stylesheetBlock(edited))
		}
	}
}

func TestUpgradeLayoutLeavesACurrentLayout(t *testing.T) {
	for name, layout := range map[string]string{
		"v0.52 column":    fiesta1(t, "column-0.52.html"),
		"today's sidebar": todaysLayout(t, "sidebar"),
	} {
		edited, outcome := upgradeLayout(layout)
		if outcome != layoutCurrent || edited != layout {
			t.Errorf("%s: outcome %v, or the layout changed", name, outcome)
		}
	}
}

// A link the scaffold did not write is the person's: a trim marker, an
// attribute of their own or a path they typed. doctor changes nothing
// and says which line to change.
func TestUpgradeLayoutLeavesALineItDoesNotRecognise(t *testing.T) {
	for name, link := range map[string]string{
		"a trim marker": `<link rel="stylesheet" ` +
			`href="{{- path $ (asset "static/shell.css")}}">`,
		"a media attribute": `<link rel="stylesheet" media="screen" ` +
			`href="{{path $ (asset "static/shell.css")}}">`,
		"a typed path": `<link rel="stylesheet" href="/static/shell.css">`,
		"a comment of the app's on the line": "{{/* ours */}}" +
			scaffoldShellLink,
		"a comment of the app's closing on the line": "{{/* ours\n*/}}" +
			scaffoldShellLink,
	} {
		layout := strings.Replace(fiesta1(t, "sidebar-0.52.html"),
			scaffoldShellLink, link, 1)
		edited, outcome := upgradeLayout(layout)
		if outcome != layoutUnrecognised || edited != layout {
			t.Errorf("%s: outcome %v, or the layout changed", name, outcome)
		}
	}
}

func TestUpgradeAppTestsRewritesTheScaffoldsLines(t *testing.T) {
	for _, name := range []string{"index_test.go.txt", "app_test.go.txt"} {
		source := fiesta1(t, name)
		got, changed := upgradeAppTests(source)
		want := strings.ReplaceAll(source, "/static/tokens", "/static/core")
		if !changed || got != want {
			t.Errorf("%s: changed %v, got\n%s", name, changed, got)
		}
	}
}

// withoutTest returns source less the named test function and the blank
// line before it, or false when source has no such function.
func withoutTest(source, function string) (string, bool) {
	start := strings.Index(source, "\nfunc "+function+"(")
	if start < 0 {
		return source, false
	}
	end := strings.Index(source[start:], "\n}\n")
	return source[:start] + source[start+end+len("\n}\n"):], true
}

// What doctor -fix writes into an old app's tests is what rastrillo new
// writes into a new one's. The v0.52 fixtures are apps with a shell, so
// each carries the one page test its shell added, and the strings
// import it needed; with those removed, the upgraded file is byte for
// byte today's scaffold.
func TestUpgradedTestsMatchTheScaffold(t *testing.T) {
	index, bare := fiesta1(t, "index_test.go.txt"),
		fiesta1(t, "app_test.go.txt")
	t.Chdir(t.TempDir())
	for _, shape := range []struct {
		flags                     []string
		name, old, source, shells string
	}{
		{nil, "fullapp", index, "index_test.go", "TestOverviewRenders"},
		{[]string{"--scaffold", "bare"}, "bareapp", bare, "app_test.go",
			"TestMenuRenders"},
	} {
		args := append(shape.flags, shape.name)
		if err := runNew(args); err != nil {
			t.Fatalf("runNew %v: %v", args, err)
		}
		made, err := os.ReadFile(filepath.Join(shape.name, "internal",
			shape.name, shape.source))
		if err != nil {
			t.Fatal(err)
		}
		upgraded, _ := upgradeAppTests(shape.old)
		upgraded, found := withoutTest(upgraded, shape.shells)
		if !found {
			t.Fatalf("%s: the v0.52 fixture has no %s", shape.source,
				shape.shells)
		}
		if !strings.Contains(upgraded, "strings.") {
			upgraded = strings.Replace(upgraded, "\t\"strings\"\n", "", 1)
		}
		if string(made) != upgraded {
			t.Errorf("%s: new writes\n%s\nupgrading v0.52's gives\n%s",
				shape.source, made, upgraded)
		}
	}
}

// A test the app renamed is the app's own: its lines stay, for advice.
func TestUpgradeAppTestsLeavesARenamedTest(t *testing.T) {
	source := strings.ReplaceAll(fiesta1(t, "app_test.go.txt"),
		"hashedStylesheet", "stylesheetURL")
	if got, changed := upgradeAppTests(source); changed || got != source {
		t.Errorf("a renamed variable: rewrote its line:\n%s", got)
	}
	// The index test's own variable is still the scaffold's line.
	source = strings.Replace(fiesta1(t, "index_test.go.txt"),
		"TestBareAssetNameStaysFresh", "TestTokensStayFresh", 1)
	want := strings.Replace(source, `/static/tokens\.`, `/static/core\.`, 1)
	if got, _ := upgradeAppTests(source); got != want {
		t.Errorf("a renamed test: rewrote its lines:\n%s", got)
	}
}

// The component line goes after a theme link outside every branch,
// or nowhere: after one inside an if, a page on the other branch
// would lose it. A layout written with CRLF keeps CRLF.
func TestUpgradeLayoutAddsTheComponentLineOnlyAtTopLevel(t *testing.T) {
	layout := fiesta1(t, "topbar-0.50.html")
	theme := `<link rel="stylesheet" ` +
		`href="{{path $ (asset "static/theme.css")}}">`
	for name, wrapped := range map[string]string{
		"an if": "{{if .Themed}}\n" + theme + "\n{{end}}",
		"an if with a quoted end": "{{if .Themed}}{{$example := " +
			`"{{end}}"}}` + "\n" + theme + "\n{{end}}",
		"a with": "{{with .Theme}}\n" + theme +
			"\n{{end}}",
		"a range": "{{range .Themes}}\n" + theme +
			"\n{{end}}",
		"a layout that does not parse": theme + "\n{{end}}",
	} {
		branched := strings.Replace(layout, theme, wrapped, 1)
		if edited, outcome := upgradeLayout(branched); outcome !=
			layoutUnrecognised || edited != branched {
			t.Errorf("a theme link in %s: outcome %v", name, outcome)
		}
	}
	crlf := strings.ReplaceAll(layout, "\n", "\r\n")
	edited, outcome := upgradeLayout(crlf)
	want := strings.ReplaceAll(stylesheetBlock(todaysLayout(t, "topbar")),
		"\n", "\r\n")
	if outcome != layoutEdited || stylesheetBlock(edited) != want ||
		strings.Count(edited, "\n") != strings.Count(edited, "\r\n") {
		t.Errorf("CRLF: outcome %v:\n%q", outcome, stylesheetBlock(edited))
	}
}
