package joinedcss_test

import (
	"bytes"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"amadan.net/rastrillo/fiesta/v2"
	"amadan.net/rastrillo/rastrillo"
)

// hashedCSS is the URL of a hashed slice of core.css.
var hashedCSS = regexp.MustCompile(`^/static/core\.[0-9a-f]{16}\.css$`)

// getAsset runs one GET through assets' Handler.
func getAsset(
	t *testing.T, assets *rastrillo.Assets, target string,
) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	assets.Handler().ServeHTTP(recorder,
		httptest.NewRequest(http.MethodGet, target, nil))
	return recorder
}

// fiestaCoreTree is an app's static tree with Fiesta's core.css and
// extras.css, the pair a page's one sliced link carries.
func fiestaCoreTree() fstest.MapFS {
	return fstest.MapFS{
		"static/core.css":   {Data: fiesta.CoreCSS()},
		"static/extras.css": {Data: fiesta.ExtrasCSS()},
	}
}

// menuRowRule and buttonRule are the minified openings of a rule only
// extras.css has and one only core.css has.
const menuRowRule, buttonRule = "[rst-menu-row]{", "[rst-btn]{"

func TestCoreSliceCarriesExtrasRules(t *testing.T) {
	assets := rastrillo.NewAssets(fiestaCoreTree())
	both := assets.Stylesheet("static/core.css",
		[]string{"rst-btn", "rst-menu-row"})
	body := getAsset(t, assets, both).Body.String()
	if !strings.Contains(body, menuRowRule) ||
		!strings.Contains(body, buttonRule) {
		t.Errorf("%s serves %d bytes without the menu row's rule "+
			"from extras.css or the button's from core.css",
			both, len(body))
	}
	if strings.Index(body, buttonRule) > strings.Index(body, menuRowRule) {
		t.Errorf("%s serves extras.css's rules before core.css's", both)
	}
	button := assets.Stylesheet("static/core.css", []string{"rst-btn"})
	body = getAsset(t, assets, button).Body.String()
	if strings.Contains(body, "rst-menu-row") ||
		!strings.Contains(body, buttonRule) {
		t.Errorf("%s, for a page with no menu row, serves %d bytes "+
			"with its rules or without the button's",
			button, len(body))
	}
}

// An app scaffolded before extras.css was vendored, or one that deleted
// it, links core.css's slice alone.
func TestCoreSliceWithoutExtras(t *testing.T) {
	tree := fiestaCoreTree()
	delete(tree, "static/extras.css")
	assets := rastrillo.NewAssets(tree)
	href := assets.Stylesheet("static/core.css",
		[]string{"rst-btn", "rst-menu-row"})
	if href == assets.Path("static/core.css") {
		t.Fatalf("Stylesheet gave the whole file's %s, want a slice",
			href)
	}
	recorder := getAsset(t, assets, href)
	body := recorder.Body.String()
	if recorder.Code != 200 || !strings.Contains(body, buttonRule) ||
		strings.Contains(body, "rst-menu-row") {
		t.Errorf("%s answered %d with %d bytes, want core.css's slice",
			href, recorder.Code, len(body))
	}
}

// Review Focus 3's edit, made to the second file: the slice's URL
// names both files' versions, so an edit to extras.css alone moves it,
// and the old URL is never again answered as a year-cached copy. A
// page still holding it gets both files as they are now, whole: it
// links nothing else for extras.css's rules.
func TestCoreSliceChangesWithExtras(t *testing.T) {
	tree := fiestaCoreTree()
	assets := rastrillo.NewAssets(tree)
	hooks := []string{"rst-btn", "rst-menu-row"}
	before := assets.Stylesheet("static/core.css", hooks)
	edited := append(fiesta.ExtrasCSS(), "\n[rst-menu-row]{order:1}"...)
	tree["static/extras.css"] = &fstest.MapFile{
		Data: edited, ModTime: time.Unix(1, 0),
	}
	after := assets.Stylesheet("static/core.css", hooks)
	if after == before {
		t.Fatalf("after extras.css changed Stylesheet still gave %s",
			before)
	}
	stale := getAsset(t, assets, before)
	body := stale.Body.String()
	if got := stale.Header().Get("Cache-Control"); got != "no-cache" ||
		!strings.Contains(body, buttonRule) ||
		!strings.Contains(body, "[rst-menu-row]{order:1}") {
		t.Errorf("the old slice's URL answered %q with %d bytes, "+
			"want no-cache and core.css and the edited extras.css "+
			"whole", got, stale.Body.Len())
	}
	core := getAsset(t, assets, assets.Path("static/core.css"))
	if strings.Contains(core.Body.String(), "rst-menu-row") ||
		core.Header().Get("Cache-Control") == "no-cache" {
		t.Errorf("core.css's own URL no longer serves core.css alone, " +
			"year-cached")
	}
	if body := getAsset(t, assets, after).Body.String(); !strings.
		Contains(body, "order:1") {
		t.Errorf("%s does not serve the edited extras.css's rule",
			after)
	}
}

// fiestaShellTree is fiestaCoreTree with every shell's file.
func fiestaShellTree() fstest.MapFS {
	tree := fiestaCoreTree()
	for _, kind := range fiesta.ShellNames() {
		shell, _ := fiesta.ShellCSS(kind)
		tree["static/shell-"+kind+".css"] = &fstest.MapFile{Data: shell}
	}
	return tree
}

// sidebarNav and consoleNav open rules only the sidebar's and the
// console's files hold.
const sidebarNav, consoleNav = "[rst-shell-sidebar] [rst-shell-nav] a",
	"[rst-shell-console] [rst-shell-nav] a"

// shellPageHooks are the hooks of a page in the named shell with a
// button in it.
func shellPageHooks(kind string) []string {
	return []string{"rst-btn", "rst-shell-" + kind, "rst-shell-nav"}
}

// A page's one sliced link carries its shell's rules after core.css's
// and extras.css's, in one gzip stream, and two shells' pages in one
// app get two slices, each with its own shell's rules.
func TestCoreSliceCarriesTheShellFileItJoins(t *testing.T) {
	assets := rastrillo.NewAssets(fiestaShellTree())
	sidebar := assets.StylesheetWith("static/core.css",
		[]string{"static/shell-sidebar.css"}, shellPageHooks("sidebar"))
	console := assets.StylesheetWith("static/core.css",
		[]string{"static/shell-console.css"}, shellPageHooks("console"))
	if sidebar == console || !hashedCSS.MatchString(sidebar) {
		t.Fatalf("the sidebar and console pages link %s and %s, want "+
			"two core.css slices", sidebar, console)
	}
	for href, want := range map[string]string{
		sidebar: sidebarNav, console: consoleNav,
	} {
		recorder := getAsset(t, assets, href)
		body := recorder.Body.String()
		if recorder.Header().Get("Cache-Control") == "no-cache" ||
			!strings.Contains(body, want) ||
			!strings.Contains(body, buttonRule) {
			t.Errorf("%s answers %d bytes, %s, without %q or the "+
				"button's rule", href, len(body),
				recorder.Header().Get("Cache-Control"), want)
		}
		if strings.Index(body, buttonRule) > strings.Index(body, want) {
			t.Errorf("%s serves its shell's rules before core.css's", href)
		}
	}
	other := getAsset(t, assets, sidebar).Body.String()
	if strings.Contains(other, consoleNav) {
		t.Errorf("the sidebar page's slice carries the console's rules")
	}
}

// A file the slice may not join is left out, and a shell file the app
// has deleted joins nothing.
func TestCoreSliceJoinsOnlyShellFilesItHas(t *testing.T) {
	tree := fiestaShellTree()
	delete(tree, "static/shell-topbar.css")
	assets := rastrillo.NewAssets(tree)
	hooks := shellPageHooks("topbar")
	plain := assets.Stylesheet("static/core.css", hooks)
	for _, also := range [][]string{
		{"static/shell-topbar.css"}, {"static/app.css"},
	} {
		if got := assets.StylesheetWith("static/core.css", also,
			hooks); got != plain {
			t.Errorf("joining %q linked %s, want core.css's own slice %s",
				also, got, plain)
		}
	}
}

// A page still holding a joined slice's URL after its shell's file
// changes gets core.css, extras.css and every shell's file as they are
// now, whole and no-cache: it links nothing else for their rules, and
// each shell's rules apply only under its own root.
func TestAStaleShellSliceServesEveryShellWhole(t *testing.T) {
	tree := fiestaShellTree()
	assets := rastrillo.NewAssets(tree)
	also := []string{"static/shell-sidebar.css"}
	hooks := shellPageHooks("sidebar")
	before := assets.StylesheetWith("static/core.css", also, hooks)
	edited, _ := fiesta.ShellCSS("sidebar")
	edited = append(edited, "\n[rst-shell-sidebar]{order:1}"...)
	tree["static/shell-sidebar.css"] = &fstest.MapFile{
		Data: edited, ModTime: time.Unix(1, 0),
	}
	if after := assets.StylesheetWith("static/core.css", also,
		hooks); after == before {
		t.Fatalf("after shell-sidebar.css changed the page still "+
			"links %s", before)
	}
	stale := getAsset(t, assets, before)
	body := stale.Body.String()
	if got := stale.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("the old slice's URL answered %q, want no-cache", got)
	}
	for _, want := range []string{buttonRule, menuRowRule, consoleNav,
		"[rst-shell-sidebar]{order:1}", "[rst-shell-topbar]"} {
		if !strings.Contains(body, want) {
			t.Errorf("the old slice's URL answered without %q", want)
		}
	}
}

// failingTree is a tree with one file, failing, that is there but
// cannot be read.
type failingTree struct {
	fstest.MapFS
	failing string
}

func (tree failingTree) Stat(name string) (fs.FileInfo, error) {
	if name == tree.failing {
		return nil, &fs.PathError{Op: "stat", Path: name,
			Err: fs.ErrPermission}
	}
	return tree.MapFS.Stat(name)
}

// logged collects what Assets logs for the rest of the test.
func logged(t *testing.T) *bytes.Buffer {
	var said bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&said, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &said
}

// An extras.css the app has but Assets cannot read is left out of the
// slice, and the rest still reaches the page: core.css's rules and the
// shell's, which no other link carries. The slice is not year-cached,
// as it lacks rules its URL stands for, and the failure is said once,
// not on every render.
func TestAnUnreadableExtrasIsLeftOutOfTheSliceUncached(t *testing.T) {
	said := logged(t)
	assets := rastrillo.NewAssets(
		failingTree{fiestaShellTree(), "static/extras.css"})
	also := []string{"static/shell-sidebar.css"}
	hooks := append(shellPageHooks("sidebar"), "rst-menu-row")
	href := assets.StylesheetWith("static/core.css", also, hooks)
	whole := assets.Path("static/core.css")
	if again := assets.StylesheetWith("static/core.css", also,
		hooks); again != href || href == whole {
		t.Fatalf("the page links %s, then %s, want one slice, not "+
			"core.css whole", href, again)
	}
	recorder := getAsset(t, assets, href)
	body := recorder.Body.String()
	if recorder.Code != 200 || !strings.Contains(body, buttonRule) ||
		!strings.Contains(body, sidebarNav) ||
		strings.Contains(body, menuRowRule) {
		t.Errorf("%s answered %d with %d bytes, want core.css's and "+
			"the sidebar's rules", href, recorder.Code, len(body))
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("%s answered %q, want no-cache", href, got)
	}
	if strings.Count(said.String(), "\n") != 1 ||
		!strings.Contains(said.String(), "permission denied") {
		t.Errorf("logged %q, want the read failure once", said)
	}
}

// One shell's file that cannot be read leaves the rest of a stale
// URL's answer whole: a page holding an old sidebar slice still gets
// core.css, extras.css and the sidebar's rules, uncached.
func TestAStaleSliceKeepsWhatItCanRead(t *testing.T) {
	said := logged(t)
	tree := fiestaShellTree()
	assets := rastrillo.NewAssets(failingTree{tree, "static/shell-console.css"})
	also := []string{"static/shell-sidebar.css"}
	before := assets.StylesheetWith("static/core.css", also,
		shellPageHooks("sidebar"))
	edited, _ := fiesta.ShellCSS("sidebar")
	edited = append(edited, "\n[rst-shell-sidebar]{order:1}"...)
	tree["static/shell-sidebar.css"] = &fstest.MapFile{
		Data: edited, ModTime: time.Unix(1, 0),
	}
	stale := getAsset(t, assets, before)
	body := stale.Body.String()
	if got := stale.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("the old slice's URL answered %q, want no-cache", got)
	}
	for _, want := range []string{buttonRule, menuRowRule, sidebarNav,
		"[rst-shell-sidebar]{order:1}", "[rst-shell-topbar]"} {
		if !strings.Contains(body, want) {
			t.Errorf("the old slice's URL answered without %q",
				want)
		}
	}
	if !strings.Contains(said.String(), "shell-console.css") {
		t.Errorf("logged %q, want the console file's failure", said)
	}
}

// A partial slice can share its bytes, and so its URL, with a slice of
// the same files where nothing failed: here a sidebar page's, with its
// shell file unreadable, and a page in no shell. Any record that cut
// those bytes without a file it should have keeps the URL uncached,
// whichever record answers.
func TestASliceSharedWithAPartialOneIsNotCached(t *testing.T) {
	logged(t)
	assets := rastrillo.NewAssets(failingTree{fiestaShellTree(),
		"static/shell-sidebar.css"})
	hooks := shellPageHooks("sidebar")
	partial := assets.StylesheetWith("static/core.css",
		[]string{"static/shell-sidebar.css"}, hooks)
	healthy := assets.Stylesheet("static/core.css", hooks)
	if partial != healthy {
		t.Fatalf("the two pages link %s and %s, want one URL: this "+
			"proves nothing", partial, healthy)
	}
	got := getAsset(t, assets, partial).Header().Get("Cache-Control")
	if got != "no-cache" {
		t.Errorf("%s answered %q, want no-cache", partial, got)
	}
}
