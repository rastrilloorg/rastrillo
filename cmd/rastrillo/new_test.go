package main

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/ui"
)

// rastrillo new writes the design-token stylesheet into the new app's
// static tree, once. From then on it is an ordinary app-owned file.
func TestNewScaffoldsTokensCSS(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"blogapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("blogapp", "internal", "blogapp", "static", "tokens.css"))
	if err != nil {
		t.Fatalf("expected a scaffolded stylesheet: %v", err)
	}
	if !bytes.Equal(got, ui.TokensCSS()) {
		t.Errorf("scaffolded tokens.css is not ui.TokensCSS() verbatim (%d bytes vs %d)", len(got), len(ui.TokensCSS()))
	}
}

// tokens.css is structural only: colour, type family and shape arrive in
// a theme, and the default is day. Without static/theme.css a scaffolded
// app renders colourless and square, so the theme ships beside the
// tokens.
func TestNewScaffoldsThemeCSS(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"blogapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("blogapp", "internal", "blogapp", "static", "theme.css"))
	if err != nil {
		t.Fatalf("expected a scaffolded theme: %v", err)
	}
	want, ok := ui.ThemeCSS("day")
	if !ok {
		t.Fatal(`ui.ThemeCSS("day") reports no such theme`)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("scaffolded theme.css is not the day theme verbatim (%d bytes vs %d)", len(got), len(want))
	}
}

// --theme picks the colours; an unknown name fails while the working
// directory is still clean, the same resolve-before-scaffold rule the
// icon flags follow.
func TestNewThemeFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"--theme=signal", "app"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("app", "internal", "app", "static", "theme.css"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := ui.ThemeCSS("signal")
	if !bytes.Equal(got, want) {
		t.Error("static/theme.css is not the signal theme")
	}
	if err := runNew([]string{"--theme=nope", "app2"}); err == nil {
		t.Fatal("unknown theme must fail")
	}
	if _, err := os.Stat("app2"); !os.IsNotExist(err) {
		t.Error("a failed new must not leave a directory behind")
	}
}

// --shell picks which of ui's shells lands as templates/layout.html,
// verbatim; column is the default; an unknown name fails before
// anything is written.
func TestNewShellFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"--shell=topbar", "app"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("app", "internal", "app", "templates", "layout.html"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := ui.Layout("topbar")
	if !bytes.Equal(got, want) {
		t.Error("templates/layout.html is not ui.Layout(\"topbar\") verbatim")
	}

	if err := runNew([]string{"plainapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err = os.ReadFile(filepath.Join("plainapp", "internal", "plainapp", "templates", "layout.html"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ = ui.Layout("column")
	if !bytes.Equal(got, want) {
		t.Error("the default shell is not ui.Layout(\"column\") verbatim")
	}

	if err := runNew([]string{"--shell=nope", "app2"}); err == nil {
		t.Fatal("unknown shell must fail")
	}
	if _, err := os.Stat("app2"); !os.IsNotExist(err) {
		t.Error("a failed new must not leave a directory behind")
	}
}

// defaultLayout is the shell rastrillo new writes as
// templates/layout.html when --shell is not given.
func defaultLayout(t *testing.T) string {
	t.Helper()
	src, ok := ui.Layout("column")
	if !ok {
		t.Fatal(`ui.Layout("column") is missing`)
	}
	return string(src)
}

// The scaffolded layout links the theme after the tokens: structure
// then colour, the theme through the fingerprinting {{asset ...}} helper,
// the tokens as the page's slice of them, and both under the base path.
func TestLayoutTemplateLinksThemeCSS(t *testing.T) {
	layout := defaultLayout(t)
	const tokens = `<link rel="stylesheet" href="{{path $ pageStylesheet}}">`
	if !strings.Contains(layout, `<link rel="stylesheet" href="{{path $ (asset "static/theme.css")}}">`) {
		t.Errorf("layout template does not link static/theme.css:\n%s", layout)
	}
	tokensAt := strings.Index(layout, tokens)
	if tokensAt < 0 || tokensAt > strings.Index(layout, "static/theme.css") {
		t.Error("theme.css must come after tokens.css: the theme fills in what the tokens declare")
	}
}

// rastrillo new writes the fragment shim into the new app's static
// tree, once, the same way it writes tokens.css. From then on it is an
// ordinary app-owned file.
func TestNewScaffoldsRastrilloJS(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"blogapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("blogapp", "internal", "blogapp", "static", "rastrillo.js"))
	if err != nil {
		t.Fatalf("expected a scaffolded rastrillo.js: %v", err)
	}
	if !bytes.Equal(got, ui.ShimJS()) {
		t.Errorf("scaffolded rastrillo.js is not ui.ShimJS() verbatim (%d bytes vs %d)", len(got), len(ui.ShimJS()))
	}
}

// The scaffolded layout must load the shim the same way it links
// tokens.css: through the fingerprinting {{asset ...}} helper and the
// base path, deferred so it never blocks first paint.
func TestLayoutTemplateLoadsRastrilloJS(t *testing.T) {
	layout := defaultLayout(t)
	if !strings.Contains(layout, `<script defer src="{{path $ (asset "static/rastrillo.js")}}"></script>`) {
		t.Errorf("layout template does not load rastrillo.js via a deferred, fingerprinted <script> tag:\n%s", layout)
	}
}

// The scaffolded go.mod must pin the versions this CLI was actually
// built against — rastrillo via its build-info version (see
// version.go), chi and gorm via the CLI's own dependency list — not
// hardcoded constants that go stale every release.
func TestNewPinsCLIsOwnVersions(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"blogapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("blogapp", "go.mod"))
	if err != nil {
		t.Fatalf("expected a scaffolded go.mod: %v", err)
	}
	// go test binaries report "(devel)" from runtime/debug.ReadBuildInfo
	// (a local checkout, not a `go install ...@vX.Y.Z`), so
	// rastrilloVersion falls back to rastrilloFallbackVersion here —
	// see version_test.go for the fallback logic itself.
	for _, want := range []string{
		"amadan.net/rastrillo/rastrillo " + rastrilloFallbackVersion,
		"github.com/go-chi/chi/v5 " + chiPinnedVersion,
		"gorm.io/gorm " + gormPinnedVersion,
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("go.mod missing %q:\n%s", want, got)
		}
	}
}

// The chi/gorm pin constants must match the rastrillo module's own
// go.mod — the versions this suite actually ran against. A drifted
// constant would scaffold apps onto versions the framework never
// tested with.
func TestScaffoldDepPinsMatchRootModule(t *testing.T) {
	root := repoRoot(t)
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"github.com/go-chi/chi/v5 " + chiPinnedVersion,
		"gorm.io/gorm " + gormPinnedVersion,
	} {
		if !strings.Contains(string(gomod), want+"\n") && !strings.Contains(string(gomod), want+" ") {
			t.Errorf("root go.mod does not pin %q — bump the scaffold constant in new.go alongside the module", want)
		}
	}
}

// The scaffold is SKILL.md's five-file shape plus templates, the
// harness, and the manifest landing spot.
func TestNewScaffoldsMiddleLayerShape(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"blogapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	for _, rel := range []string{
		"go.mod",
		filepath.Join("cmd", "blogapp", "main.go"),
		filepath.Join("internal", "blogapp", "app.go"),
		filepath.Join("internal", "blogapp", "models.go"),
		filepath.Join("internal", "blogapp", "handlers.go"),
		filepath.Join("internal", "blogapp", "render.go"),
		filepath.Join("internal", "blogapp", "templates", "layout.html"),
		filepath.Join("internal", "blogapp", "templates", "index.html"),
		filepath.Join("internal", "blogapp", "templates", "errors.html"),
		filepath.Join("internal", "blogapp", "static", "tokens.css"),
		filepath.Join("internal", "blogapp", "static", "theme.css"),
		filepath.Join("manifest", "README.md"),
	} {
		if _, err := os.Stat(filepath.Join("blogapp", rel)); err != nil {
			t.Errorf("missing scaffolded file %s: %v", rel, err)
		}
	}
}

// main.go wires the app the way SKILL.md's app shape teaches: Resolve (not Run
// — the app owns its DB handle via db.Open), then Serve with DBPath
// cleared so Serve doesn't double-open the same file.
func TestMainTemplateWiresResolveOpenServe(t *testing.T) {
	src := fmt.Sprintf(mainTemplate, "blogapp", "blogapp", "BLOGAPP")
	for _, want := range []string{
		"rastrillo.Resolve(rastrillo.Options{",
		"db.Open(options.DBPath, logger)",
		"blogapp.New(\n\t\tdatabase, origin, logger)",
		"options.DBPath = \"\"",
		"rastrillo.Serve(options)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("main.go template missing %q:\n%s", want, src)
		}
	}
	if strings.Index(src, `DBPath = ""`) < strings.Index(src, "db.Open(") {
		t.Error("DBPath must be cleared only after db.Open used it")
	}
}

// Configure owns the serving options, ErrorPage included, so main.go
// and the perf test cannot set them differently.
func TestMainTemplateWiresErrorPage(t *testing.T) {
	src := fmt.Sprintf(mainTemplate, "blogapp", "blogapp", "BLOGAPP")
	configure := "blogapp.Configure(&options, mux, hub, started)"
	if !strings.Contains(src, configure) {
		t.Errorf("main.go template does not set its options through Configure:\n%s", src)
	}
	if strings.Index(src, "started := time.Now()") > strings.Index(src, "rastrillo.Resolve(") {
		t.Error("started must be taken before anything else, or perf's cold budget misses part of the start")
	}
	app := fmt.Sprintf(appTemplate, "blogapp", "blogapp")
	for _, want := range []string{
		"options *rastrillo.Options, mux *http.ServeMux, hub *live.Hub,",
		"options.ErrorPage = ErrorPage",
		"options.Mux = mux",
		"perf.Middleware(",
		"logger *slog.Logger,\n) (chi.Router, *live.Hub, error)",
		"Routes(action.NewRoutes(router, app.contextFor), app)",
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.go template missing %q:\n%s", want, app)
		}
	}
}

// render.go exports ErrorPage with the ErrorPageFunc signature and
// registers "errors" as a page. ErrorPage draws through renderPage, whose
// withRequest finds the request's language, scheme and base path from
// the request itself: a recovered panic reaches it outside the page
// middleware, and without Scheme it would paint System for a reader who
// chose Dark.
func TestRenderTemplateWiresErrorPage(t *testing.T) {
	src := fmt.Sprintf(renderTemplate, "blogapp", "blogapp", `"index", "errors"`)
	for _, want := range []string{
		`[]string{"index", "errors"}`,
		"func ErrorPage(\n\tresponse http.ResponseWriter,",
		"request *http.Request, status int,\n\tref string,\n)",
		`renderPage(response, request, nil, "errors", status,`,
		`values["L"] = pages.LocalizerFor(request)`,
		`localized := ui.ForRequest(request)`,
		`values["Scheme"], values["Base"] = localized.Scheme, localized.Base`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("render.go's ErrorPage lacks %q:\n%s", want, src)
		}
	}
}

// errors.html renders ui's error-page partial inside the layout —
// nothing more, so the whole styling and wording seam stays inside
// that partial (and the app's tokens/theme), not duplicated here. It is
// in the localizer-first syntax migrate-templates writes, so strict
// rendering has the localizer the partial needs.
func TestErrorsTemplateRendersErrorPagePartial(t *testing.T) {
	if !strings.Contains(errorsTemplate, `{{define "content"}}{{$L := localizer $}}{{template "error-page" dict "L" $L "Status" .Status "Ref" .Ref "HomeHref" (path $ "/")}}{{end}}`) {
		t.Errorf("errors.html template does not render the error-page partial:\n%s", errorsTemplate)
	}
}

// The manifest README carries the equal-path framing and a real
// mounting recipe, not a dustbin note.
//
// "Real" is the load-bearing word, and it is why this list grew.
// The recipe used to be one step — mount gen.Router — and point at
// examples/blog for the adapter behind it. examples/* are separate Go
// modules, which Go excludes from the parent's module zip, so that
// pointer resolved to nothing for everyone consuming rastrillo as a
// dependency (discussion #9). Following what was left, an app builds
// and then fails at runtime, twice over: no embedded templates for
// Ctx.Render to find, and no table under the screens.
//
// So the four things an app cannot start a generated screen without
// are each pinned by a line here. Every one of them was verified by
// scaffolding an app, declaring a resource, following this README
// exactly, and serving the result.
func TestManifestReadmeCarriesTheRecipe(t *testing.T) {
	src := fmt.Sprintf(manifestReadme, "blogapp", "blogapp", "BLOGAPP")
	for _, want := range []string{
		"equal, optional paths",
		"rastrillo generate",
		`scope = "user"`,
		// The generated templates have to be embedded, from the
		// module root — go:embed cannot reach up out of internal/.
		"//go:embed gen/templates",
		"var GenTemplatesFS embed.FS",
		// The generated screens join the pages render.go builds, and
		// contextFor's Render draws them: without both the generated
		// actions have nowhere to render to.
		"ui.PageFile{FS: generated, Path: name}",
		"through contextFor's Render",
		"app.generatedContext",
		// The catalog, because the generated templates call T with keys
		// that live in gen/locales and not in ui's default catalog.
		"Catalog: genlocales.BaseCatalog",
		// The migrations, which is the one whose absence looks like a
		// framework bug rather than a missing step: everything
		// compiles and the screen 500s on a table that was never
		// created.
		"add generatedSchema() to",
		"BootSchema's Merge",
		".Migrations {",
		// And the mount, which will not compile without Boot's result.
		"gen.Boot(context.Background(), database.Writer())",
		"gen.Router(booted, ",
		// Behind the session guard, with admins named: mounted in the
		// page group alone, a visitor who never signed in could
		// change every resource with no scope.
		"owned.Mount(",
		"BLOGAPP_ADMINS",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("manifest README missing %q", want)
		}
	}
	// Nothing in the scaffolded README may point at examples/: they
	// are not in the published module, so a reader consuming
	// rastrillo as a dependency cannot open what it names.
	if strings.Contains(src, "examples/") {
		t.Errorf("manifest README points at examples/, which is not shipped in the module:\n%s", src)
	}
}

// packageName derives a Go identifier from the app name for the
// scaffolded app package, since the name is also the module path
// where hyphens (and other non-identifier characters) are legal.
func TestPackageName(t *testing.T) {
	cases := []struct{ name, want string }{
		{"blogapp", "blogapp"},
		{"my-blog", "myblog"},
		{"9lives", "app9lives"},
		{"--", "app"},
		// "func" sanitizes to itself (all letters) but is a Go
		// keyword, so a bare package clause using it won't compile.
		{"func", "appfunc"},
		// A leading digit that isn't ASCII: decoding the first rune
		// properly (not just its first byte) still has to catch it.
		{"９lives", "app９lives"},
	}
	for _, c := range cases {
		if got := packageName(c.name); got != c.want {
			t.Errorf("packageName(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

// Regression pin for the packageName sanitizer wiring: a hyphenated
// app name must still scaffold compilable package clauses, while
// cmd/<name>/main.go keeps importing the app under its real,
// hyphenated module path.
func TestNewSanitizesHyphenatedAppName(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"my-blog"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	appSrc, err := os.ReadFile(filepath.Join("my-blog", "internal", "myblog", "app.go"))
	if err != nil {
		t.Fatalf("expected a scaffolded app.go: %v", err)
	}
	if !strings.Contains(string(appSrc), "package myblog") {
		t.Errorf("app.go does not have the sanitized package clause:\n%s", appSrc)
	}
	mainSrc, err := os.ReadFile(filepath.Join("my-blog", "cmd", "my-blog", "main.go"))
	if err != nil {
		t.Fatalf("expected a scaffolded main.go: %v", err)
	}
	if !strings.Contains(string(mainSrc), `"my-blog/internal/myblog"`) {
		t.Errorf("main.go does not import the app package from the hyphenated module path:\n%s", mainSrc)
	}
}

// Out of the box you get a tested app: rastrillo new scaffolds a
// harness plus example tests that pass immediately and pin the
// asset-fingerprinting behavior.
func TestNewScaffoldsTestHarness(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"my-blog"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	harness, err := os.ReadFile(filepath.Join("my-blog", "internal",
		"myblog", "harness_test.go"))
	if err != nil {
		t.Fatalf("expected a scaffolded harness: %v", err)
	}
	for _, want := range []string{
		"package myblog_test",
		"func newApp(t *testing.T) http.Handler",
		`"my-blog/internal/myblog"`,
		"var schema = dbtest.FromSet(myblog.BootSchema)",
		"db.Open(schema.Path(t), logger)",
		"code := budget.Main(suite)",
		"schema.Remove()",
		"myblog.New(\n\t\tdatabase, testOrigin, logger)",
	} {
		if !strings.Contains(string(harness), want) {
			t.Errorf("harness_test.go missing %q:\n%s", want, harness)
		}
	}
	index, err := os.ReadFile(filepath.Join("my-blog", "internal",
		"myblog", "index_test.go"))
	if err != nil {
		t.Fatalf("expected scaffolded example tests: %v", err)
	}
	for _, want := range []string{
		"func TestIndexRenders",
		"func TestIndexLinksFingerprintedStylesheet",
		"func TestBareAssetNameStaysFresh",
		"public, max-age=31536000, immutable",
	} {
		if !strings.Contains(string(index), want) {
			t.Errorf("index_test.go missing %q:\n%s", want, index)
		}
	}
	// Every example test opens with t.Parallel(): the scaffold is where
	// an app learns its habits, and a serial suite is the habit every
	// slow app on this machine shares.
	if n, tests := strings.Count(string(index), "\n\tt.Parallel()\n"), strings.Count(string(index), "\nfunc Test"); n != tests {
		t.Errorf("index_test.go: %d of %d tests start with t.Parallel()", n, tests)
	}
	perf, err := os.ReadFile(filepath.Join("my-blog", "internal",
		"myblog", "perf_test.go"))
	if err != nil {
		t.Fatalf("expected a scaffolded perf test: %v", err)
	}
	for _, want := range []string{"//go:build perf", "func TestPerfScreens", "func TestPerfBoot", "perftest.Screens(", "perftest.Boot(", "Prepare: schema.Path"} {
		if !strings.Contains(string(perf), want) {
			t.Errorf("perf_test.go missing %q:\n%s", want, perf)
		}
	}
	if strings.Contains(string(perf), "\tt.Parallel()\n") {
		t.Error("a perf test must never be parallel: it would measure its neighbours")
	}
}

// The scaffold's own tests pass, from zero, before the developer
// writes a line: go test ./... against the freshly generated app,
// with the rastrillo require replaced by this checkout (the same
// scratch-module pattern internal/manifest's goeval tests use).
func TestScaffoldedAppTestsPass(t *testing.T) {
	root := repoRoot(t)
	t.Chdir(t.TempDir())
	if err := runNew([]string{"blogapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	f, err := os.OpenFile(filepath.Join("blogapp", "go.mod"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\nreplace amadan.net/rastrillo/rastrillo => " + root + "\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = "blogapp"
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy on the scaffold fails:\n%s", out)
	}
	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = "blogapp"
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("scaffolded app's tests fail:\n%s", out)
	}

	// The browser drive must at least compile under its tag; vet
	// type-checks the test files without needing a browser. This is
	// the "compiles under -tags browser in the existing scaffold-build
	// test" the spec asks for, at vet cost rather than test cost.
	// perf too: the perf lane's tests only compile under their tag, and
	// a template error there would otherwise wait for the first make perf.
	vet := exec.Command("go", "vet", "-tags", "browser,perf", "./...")
	vet.Dir = "blogapp"
	if out, err := vet.CombinedOutput(); err != nil {
		t.Fatalf("scaffolded app fails go vet -tags browser,perf:\n%s", out)
	}
}

// The defaults are the recommendation: vendored Lucide, nothing remote.
func TestNewDefaultsToInlineLucide(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"defapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	src, err := os.ReadFile(filepath.Join("defapp", "internal", "defapp", "icons", "icons.go"))
	if err != nil {
		t.Fatalf("no scaffolded icons package: %v", err)
	}
	got := string(src)
	if !strings.Contains(got, "<svg") {
		t.Error("default scaffold is not inline SVG")
	}
	for _, bad := range []string{"http://", "https://", "<link", "<script"} {
		if strings.Contains(got, bad) {
			t.Errorf("default scaffold reaches outside the page (%q)", bad)
		}
	}
	if _, err := os.Stat(filepath.Join("defapp", "ICONS-LICENCE.md")); err == nil {
		t.Error("lucide is ISC; no attribution file should be written")
	}
}

func TestNewHonoursIconFlags(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"--icons=font-awesome", "--icon-delivery=cdn", "faapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	src, err := os.ReadFile(filepath.Join("faapp", "internal", "faapp", "icons", "icons.go"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(src)
	if !strings.Contains(got, "fa-magnifying-glass") {
		t.Error("font-awesome glyphs not scaffolded")
	}
	if !strings.Contains(got, `"search":`) {
		t.Error("glyph map is not keyed by the rastrillo slug")
	}
	if !strings.Contains(got, "integrity=") || !strings.Contains(got, `crossorigin="anonymous"`) {
		t.Error("cdn delivery scaffolded without a usable SRI")
	}
}

// CC BY 4.0 is not optional: choosing Font Awesome writes the attribution.
func TestNewWritesFontAwesomeAttribution(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"--icons=font-awesome", "faapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("faapp", "ICONS-LICENCE.md"))
	if err != nil {
		t.Fatalf("no attribution file: %v", err)
	}
	if !strings.Contains(string(got), "CC BY 4.0") {
		t.Error("attribution does not name the licence")
	}
}

// An unknown choice must fail while the working directory is still clean.
func TestNewRejectsUnknownChoices(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"--icons=dingbats", "bad1"},
		{"--icon-delivery=telepathy", "bad2"},
		{"--ux=vibes", "bad3"},
	} {
		if err := runNew(args); err == nil {
			t.Errorf("%v was accepted", args)
		}
		if _, err := os.Stat(args[len(args)-1]); err == nil {
			t.Errorf("%v created a directory despite the error", args)
		}
	}
}

// The scaffolded package must parse — it is written into someone's repo.
func TestScaffoldedIconsPackageParses(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"--icons=font-awesome", "--icon-delivery=js", "jsapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	src, err := os.ReadFile(filepath.Join("jsapp", "internal", "jsapp", "icons", "icons.go"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "icons.go", src, parser.AllErrors); err != nil {
		t.Errorf("scaffolded icons.go does not parse: %v", err)
	}
}

// AGENTS.md carries the instructions and the conventions; CLAUDE.md
// points at it and duplicates nothing, because two copies drift and the
// drift is silent.
func TestNewWritesAgentsMDWithClaudeMDPointingAtIt(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"--icons=font-awesome", "conv"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	agents, err := os.ReadFile(filepath.Join("conv", "AGENTS.md"))
	if err != nil {
		t.Fatalf("no AGENTS.md: %v", err)
	}
	a := string(agents)
	for _, want := range []string{
		"## UX conventions", "seeded from profile: considered",
		"- [x] Icons — font-awesome, inline", // the flag's value, not the profile's default
		"- [ ] ",                             // the honest gap stays visible
		"source of truth",
		"Rules the family holds hard", // main's own instructions survived the move
	} {
		if !strings.Contains(a, want) {
			t.Errorf("AGENTS.md is missing %q", want)
		}
	}

	claude, err := os.ReadFile(filepath.Join("conv", "CLAUDE.md"))
	if err != nil {
		t.Fatalf("no CLAUDE.md: %v", err)
	}
	c := string(claude)
	if !strings.Contains(c, "@AGENTS.md") {
		t.Errorf("CLAUDE.md does not import AGENTS.md:\n%s", c)
	}
	for _, dup := range []string{"## UX conventions", "Rules the family holds hard"} {
		if strings.Contains(c, dup) {
			t.Errorf("CLAUDE.md duplicates %q; AGENTS.md is the only source", dup)
		}
	}
	if len(claude) >= len(agents) {
		t.Errorf("CLAUDE.md (%d bytes) should be a pointer, not a copy of AGENTS.md (%d bytes)", len(claude), len(agents))
	}
}

// standard is the opt-out: it still records the icon choice, because
// that is a fact about the app, not a convention the profile chose.
func TestStandardProfileAddsNoConventions(t *testing.T) {
	got, err := conventionsSection("standard", "lucide", "inline")
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	if strings.Contains(s, "- [x] Fields") {
		t.Error("standard should not opt the app into the field conventions")
	}
	if !strings.Contains(s, "lucide") {
		t.Error("the resolved icon choice should still be recorded")
	}
}

// The layout must call iconAssets, or a cdn/js choice is inert. Both
// icon seams reach the template tree through ui.Pages' Funcs — passing
// only one of them is the documented silent trap, so the scaffold
// passes both together.
func TestScaffoldedLayoutCallsIconAssets(t *testing.T) {
	if !strings.Contains(defaultLayout(t), "{{iconAssets}}") {
		t.Error("layout.html never calls iconAssets; cdn and js delivery would render nothing")
	}
	if !strings.Contains(renderTemplate, `"icon": icons.Icon, "iconAssets": icons.Assets`) {
		t.Error("render.go does not point ui's icon seams at the app's own icon package")
	}
	if !strings.Contains(renderTemplate, `ui.NewPages(ui.PagesConfig{`) {
		t.Error("render.go does not build its pages with ui.NewPages, so no page can call a partial")
	}
}

// The sign-in screen is a ui.Pages of its own, on the stage layout:
// the first screen a visitor meets, and one with a lit button, so
// without the assets it links the whole file and a deleted light.js.
func TestAuthGivesSigninPagesItsAssets(t *testing.T) {
	auth := scaffoldFile("auth.go.tmpl")
	_, pages, found := strings.Cut(auth, "func newSigninPages")
	pages, _, _ = strings.Cut(pages, "\n}\n")
	if !found || !strings.Contains(pages, "Assets: assets,") {
		t.Errorf("newSigninPages does not pass its assets to "+
			"ui.NewPages:\n%s", pages)
	}
}

// Pages slice the stylesheet and leave out a deleted script only with
// the app's assets; without them every page links the whole file.
func TestRenderGoGivesPagesItsAssets(t *testing.T) {
	// Ctx carries Assets too, so the field is matched in PagesConfig.
	config := "Pages: files, Locale: config, Assets: assets,"
	if !strings.Contains(renderTemplate, config) {
		t.Error("render.go does not pass its assets to ui.NewPages, " +
			"so every page links the whole stylesheet")
	}
}

// select.js is delivered once, verbatim, on the same terms as the shim,
// and the layout loads it.
func TestNewScaffoldsSelectJS(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"selapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("selapp", "internal", "selapp", "static", "select.js"))
	if err != nil {
		t.Fatalf("select.js not scaffolded: %v", err)
	}
	if !bytes.Equal(got, ui.SelectJS()) {
		t.Error("scaffolded select.js is not ui.SelectJS() verbatim")
	}
	layout, err := os.ReadFile(filepath.Join("selapp", "internal", "selapp", "templates", "layout.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(layout), pageScriptsLine) {
		t.Error("the layout never loads a page's scripts: select.js never runs")
	}
}

// light.js is vendored like select.js and loaded by every shell on a
// page it lights: an app that deletes it gets the static design, so the
// scaffold must deliver it and the layout must load the page's scripts
// deferred, or no app would see the light.
func TestNewScaffoldsLightJS(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"lightapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("lightapp", "internal", "lightapp", "static", "light.js"))
	if err != nil {
		t.Fatalf("light.js not scaffolded: %v", err)
	}
	if !bytes.Equal(got, ui.LightJS()) {
		t.Error("scaffolded light.js is not ui.LightJS() verbatim")
	}
	layout, err := os.ReadFile(filepath.Join("lightapp", "internal", "lightapp", "templates", "layout.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(layout), pageScriptsLine) {
		t.Error("the layout never loads light.js, deferred, so the light can never run")
	}
}

// live.js is vendored into every app and loaded by every shell on a
// live page. An app that opts in later would otherwise find no script
// to opt into, and a missing tag is silent: the page just never goes
// live.
func TestNewScaffoldsLiveJS(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"liveapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	got, err := os.ReadFile(filepath.Join("liveapp", "internal", "liveapp", "static", "live.js"))
	if err != nil {
		t.Fatalf("live.js not scaffolded: %v", err)
	}
	if !bytes.Equal(got, ui.LiveJS()) {
		t.Error("scaffolded live.js is not ui.LiveJS() verbatim")
	}
	layout, err := os.ReadFile(filepath.Join("liveapp", "internal", "liveapp", "templates", "layout.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(layout), pageScriptsLine) {
		t.Error("the scaffolded layout never loads a page's scripts, " +
			"so live.js never runs")
	}
}

// pageScriptsLine loads the scripts a page uses, in ui's order, which
// puts live.js after busy.js, which hands it a live form. The tags are
// deferred so they never block paint, and written through path so they
// do not 404 under a base path.
const pageScriptsLine = `{{range pageScripts}}` +
	`<script defer src="{{path $ (asset .)}}"></script>{{end}}`

// Every shell carries the line, not only the default: an app that picks
// --shell=sidebar must not be the one whose pages cannot go live.
func TestEveryShellLoadsItsPagesScripts(t *testing.T) {
	for _, name := range ui.LayoutNames() {
		src, ok := ui.Layout(name)
		if !ok {
			t.Fatalf("ui.Layout(%q) is missing", name)
		}
		if !strings.Contains(string(src), pageScriptsLine) {
			t.Errorf("layout %s never loads its page's scripts", name)
		}
	}
}

// The shipped binary is stripped; the dev loop's is not. Both halves
// matter: -s -w roughly halves the compressed artifact carlos transfers,
// and stripping the dev build would take away the debuggability the dev
// loop exists to provide.
func TestScaffoldSeparatesReleaseBuildFromCompileCheck(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"relapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	mk, err := os.ReadFile(filepath.Join("relapp", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(mk)

	stamp := `go build -ldflags="-s -w -X ` +
		`'amadan.net/rastrillo/rastrillo.BuildVersion=$$VERSION'"`
	if !strings.Contains(got, stamp) {
		t.Errorf("the release build does not strip and stamp:\n%s", got)
	}
	if !strings.Contains(got, `-o $(RELEASE_BIN) ./cmd/$(APP)`) {
		t.Errorf("the release build does not name its artifact:\n%s", got)
	}
	// The stamp is only worth anything if it cannot come out empty or
	// name two different binaries — see version-check, and
	// TestScaffoldedReleaseStampsAVersionTheBinaryReports for what the
	// built binary then says.
	describe := "VERSION := $(shell git describe --tags --always --dirty"
	if !strings.Contains(got, describe) {
		t.Errorf("the version is not derived from the repository:\n%s", got)
	}
	if !strings.Contains(got, "release: version-check") {
		t.Errorf("release does not gate on version-check:\n%s", got)
	}
	// The deployment target, not the host. carlos deploy defaults to
	// -target linux-arm64; a release built for the developer's own
	// machine uploads fine and then fails to exec on the instance.
	if !strings.Contains(got, "RELEASE_GOOS   ?= linux") || !strings.Contains(got, "RELEASE_GOARCH ?= arm64") {
		t.Errorf("release does not default to the platform's architecture:\n%s", got)
	}
	if !strings.Contains(got, "releases/$(APP)-$(RELEASE_GOOS)-$(RELEASE_GOARCH)") {
		t.Errorf("release artifact is not named for its architecture:\n%s", got)
	}
	// The output directory has to be ignored, or every release leaves the
	// tree dirty.
	gi, err := os.ReadFile(filepath.Join("relapp", ".gitignore"))
	if err != nil {
		t.Fatalf("no scaffolded .gitignore: %v", err)
	}
	for _, want := range []string{"/releases/", "/relapp.db", "/relapp.db-wal"} {
		if !strings.Contains(string(gi), want) {
			t.Errorf(".gitignore is missing %q:\n%s", want, gi)
		}
	}
	// build stays the plain compile check — it must not quietly become a
	// release build, or a local binary someone wants to debug is stripped.
	buildAt := strings.Index(got, "\nbuild:\n")
	releaseAt := strings.Index(got, "\nrelease: version-check\n")
	if buildAt < 0 || releaseAt < 0 {
		t.Fatalf("expected separate build and release targets:\n%s", got)
	}
	if strings.Contains(got[buildAt:releaseAt], "ldflags") {
		t.Error("the compile-check target strips; that belongs to release only")
	}
	if !strings.Contains(got, ".PHONY: build release version-check") {
		t.Error("release is not declared .PHONY")
	}
}

// A git tag name may hold $(...) or a backtick, and git describe hands
// it to make release as the version. The release machine holds the
// deploy credentials, so the version must reach the shell as a value
// and be refused, never run.
func TestScaffoldedReleaseRefusesAVersionThatIsShell(t *testing.T) {
	for _, tool := range []string{"make", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	t.Chdir(t.TempDir())
	if err := runNew([]string{"relapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	run := func(args ...string) (string, error) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = "relapp"
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	mustRun := func(args ...string) {
		t.Helper()
		if out, err := run(args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	mustRun("git", "init", "-q")
	mustRun("git", "add", "-A")
	mustRun("git", "-c", "user.email=t@example.invalid", "-c", "user.name=t",
		"commit", "-q", "-m", "scaffold")

	mustRun("git", "tag", "v9$(touch${IFS}tagged)")
	if out, err := run("make", "version-check"); err == nil {
		t.Errorf("version-check passed a tag holding shell:\n%s", out)
	}
	run("make", "release", "VERSION=v9`touch typed`")
	run("make", "release", "VERSION=v9$(shell touch made)")
	fromEnvironment := exec.Command("make", "release")
	fromEnvironment.Dir = "relapp"
	fromEnvironment.Env = append(os.Environ(),
		"VERSION=v9$(shell touch exported)")
	fromEnvironment.Run()
	// Make would expand $(APP) to a valid version and say nothing.
	out, err := run("make", "version-check", "VERSION=v9$(APP)")
	if err == nil {
		t.Errorf("version-check passed a VERSION make expanded:\n%s", out)
	}
	for _, marker := range []string{"tagged", "typed", "made", "exported"} {
		if _, err := os.Stat(filepath.Join("relapp", marker)); err == nil {
			t.Errorf("make release ran the version as shell: %s exists",
				marker)
			os.Remove(filepath.Join("relapp", marker))
		}
	}

	mustRun("git", "tag", "v9.0.0-rc.1+build.7")
	mustRun("git", "tag", "-d", "v9$(touch${IFS}tagged)")
	if out, err := run("make", "version-check"); err != nil {
		t.Errorf("version-check refused v9.0.0-rc.1+build.7: %v\n%s", err, out)
	}
}

// rastrillo dev must never strip: the whole point of the loop is a
// binary you can debug.
func TestDevLoopDoesNotStrip(t *testing.T) {
	src, err := os.ReadFile("dev.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "-s -w") || strings.Contains(string(src), "ldflags") {
		t.Error("rastrillo dev passes link flags; the dev binary must stay debuggable")
	}
}

// The scaffolded router carries csrf.Protect from day one — the
// re-review's point: SKILL.md's checklist said it, but the scaffold's
// router had no r.Use at all, so a builder had to remember. Now every
// state-changing route an app grows is born covered, the origin rides
// in through rastrillo.Origin, and the scaffolded test harness presents
// the same-origin evidence its POSTs need.
func TestNewWiresCSRFProtection(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"blogapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	appGo := readScaffold(t, "blogapp", "internal", "blogapp", "routes.go")
	for _, want := range []string{
		"amadan.net/rastrillo/rastrillo/csrf",
		`guarded.Guard("csrf", csrf.Protect(app.origin))`,
		"routes.Group(func(guarded *action.Routes) {",
	} {
		if !strings.Contains(appGo, want) {
			t.Errorf("scaffolded app.go does not contain %q", want)
		}
	}
	mainGo := readScaffold(t, "blogapp", "cmd", "blogapp", "main.go")
	for _, want := range []string{
		`origin := rastrillo.Origin("BLOGAPP_ORIGIN", logger)`,
		"New(\n\t\tdatabase, origin, logger)",
	} {
		if !strings.Contains(mainGo, want) {
			t.Errorf("scaffolded main.go does not contain %q", want)
		}
	}
	harness := readScaffold(t, "blogapp", "internal", "blogapp",
		"harness_test.go")
	for _, want := range []string{
		`request.Header.Set("Origin", testOrigin)`,
		"New(\n\t\tdatabase, testOrigin, logger)",
	} {
		if !strings.Contains(harness, want) {
			t.Errorf("scaffolded harness_test.go does not contain %q", want)
		}
	}
}

// readScaffold reads one scaffolded file or fails the test.
func readScaffold(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatalf("read %v: %v", parts, err)
	}
	return string(b)
}

// The scaffold ships the browser drive: a build-tagged browser_test.go
// booting the whole app through the framework's harness package (the
// existing harness_test.go — the httptest HTTP harness — keeps its
// name and its meaning), and a README whose Browser drive section
// states the whole interface, CI call included.
func TestNewScaffoldsBrowserDrive(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"my-blog"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	src := readScaffold(t, "my-blog", "internal", "myblog",
		"browser_test.go")
	for _, want := range []string{
		"//go:build browser",
		"package myblog_test",
		"amadan.net/rastrillo/rastrillo/harness",
		"harness.New(t, func(origin string) http.Handler {",
		"myblog.New(\n\t\t\tdatabase, origin, logger)",
		`rig.Screen("body", "home")`,
		"RASTRILLO_BROWSER_OPTIONAL",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("scaffolded browser_test.go missing %q", want)
		}
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "browser_test.go", src, parser.AllErrors); err != nil {
		t.Errorf("scaffolded browser_test.go does not parse: %v", err)
	}

	readme := readScaffold(t, "my-blog", "README.md")
	for _, want := range []string{
		"go test -tags browser ./...",
		"RASTRILLO_CHROME",
		"RASTRILLO_BROWSER_OPTIONAL",
		"A skip is not a pass",
		"Choose whether your CI runs it",
		// The template contract: a page that skips $L fails strict
		// rendering, so the README must say how every body starts.
		"{{$L := localizer $}}",
		"`\"L\" $L`",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("scaffolded README.md missing %q", want)
		}
	}
}

// The scaffold ships the vendored-asset pin test — the review's point:
// examples/blog had the answer, but a fresh app didn't, so an auditor
// couldn't cheaply verify "skip these 56KB, they're the library's".
func TestNewScaffoldsVendoredPinTest(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"blogapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	src := readScaffold(t, "blogapp", "internal", "blogapp",
		"vendored_test.go")
	for _, want := range []string{
		// The pin reads the library's own list rather than repeating
		// it: one definition of the vendored set, shared with the
		// scaffold above and with rastrillo doctor.
		"ui.VendoredAssets(vendoredTheme)",
		// The theme is vendored too, and the pin has to remember which
		// one this app was scaffolded with.
		`vendoredTheme = "day"`,
		// The recorded-deliberate-edit escape hatch, which doctor reads
		// too — without it, an app that meant to diverge has no way to
		// say so except deleting the whole test.
		"vendoredIsMine",
		`staticDir = "static"`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("scaffolded vendored_test.go does not contain %q", want)
		}
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "vendored_test.go", src, 0); err != nil {
		t.Errorf("scaffolded vendored_test.go does not parse: %v", err)
	}
}

// rastrillo new compiles the new app's templates once every file is
// written, so a fresh app's generate --check passes from the start.
func TestNewCompilesTheAppsTemplates(t *testing.T) {
	saved := newTemplates
	t.Cleanup(func() { newTemplates = saved })
	var got string
	var hadGoMod bool
	newTemplates = func(dir string) {
		got = dir
		_, err := os.Stat(filepath.Join(dir, "go.mod"))
		hadGoMod = err == nil
	}
	t.Chdir(t.TempDir())
	if err := runNew([]string{"demoapp"}); err != nil {
		t.Fatal(err)
	}
	if got != "demoapp" || !hadGoMod {
		t.Errorf("new ran the template step on %q (go.mod written: %v), "+
			"want demoapp after its files", got, hadGoMod)
	}
}

// The topbar opens on its home page, a content page whose way up is the
// Menu page at /menu: the index, whose rows on a phone are the bar's
// nav and whose list on a desktop is the page's own content. Its
// scaffold passes its whole gate, and its own test of the Menu page.
func TestNewTopbarWritesAMenuPage(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"--shell=topbar", "menuapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	read := func(parts ...string) string {
		return readScaffold(t, append([]string{"menuapp", "internal"},
			parts...)...)
	}
	home := read("menuapp", "templates", "index.html")
	menu := read("menuapp", "templates", "menu.html")
	brand := `{{define "brand"}}<a rst-shell-brand href="{{path $ "/"}}">` +
		`menuapp</a>{{end}}`
	row := `<a id="nav-home" href="{{path $ "/"}}"`
	listed := "<div rst-row><span rst-row-main><a class=\"rst-nm\"\n" +
		`     href="{{path $ "/"}}">` + scaffoldHome + `</a></span></div>`
	for _, check := range []struct{ file, got, want string }{
		{"index.html", home,
			`{{define "up"}}{{path $ "/menu#nav-home"}}{{end}}`},
		{"index.html", home, brand},
		{"index.html", home,
			row + ` aria-current="page">` + scaffoldHome + "</a>"},
		{"index.html", home, "this is a rastrillo app"},
		{"menu.html", menu, `{{define "view"}}index{{end}}`},
		{"menu.html", menu, brand},
		{"menu.html", menu, row + ">" + scaffoldHome + "</a>"},
		{"menu.html", menu, "<h1>" + scaffoldMenu + "</h1>"},
		{"menu.html", menu, listed},
		{"routes.go", read("menuapp", "routes.go"),
			`const menuPage action.Path = "/menu"`},
		{"routes.go", read("menuapp", "routes.go"),
			"guarded.Get(menuPage, app.menu)"},
		{"handlers.go", read("menuapp", "handlers.go"),
			"func (app *App) menu(visit *action.Visit) {\n" +
				"\tvisit.Render(\"menu\", http.StatusOK, nil)"},
		{"render.go", read("menuapp", "render.go"),
			`[]string{"index", "menu", "errors", "tokens"}`},
		{"index_test.go", read("menuapp", "index_test.go"),
			"func TestMenuRenders(t *testing.T) {"},
	} {
		if !strings.Contains(check.got, check.want) {
			t.Errorf("%s lacks %q:\n%s", check.file, check.want, check.got)
		}
	}
	for file, source := range map[string]string{
		"index.html": home, "menu.html": menu,
	} {
		if strings.Contains(source, "style=") {
			t.Errorf("%s has a style attribute, which the CSP drops", file)
		}
	}
	if testing.Short() {
		return
	}
	scaffoldGate(t, "--shell=topbar", "menuapp")
	output, err := goTestIn("menuapp", "-v", "-run", "TestMenuRenders",
		"./internal/menuapp/")
	if err != nil || !strings.Contains(output, "--- PASS: TestMenuRenders") {
		t.Errorf("the topbar app's Menu page test: %v\n%s", err, output)
	}
}

// Under --auth=magic, Sign in, or Sign-in options and Sign out, are the
// account card's last links in the shells with a card: after the
// Appearance and Language rows and the app's own account links, plain
// menu items and not buttons, whose sign-out opts out of busy.js. The
// column shell, with no card, keeps its buttons, busy rule and all, by
// the scheme control, and the stage shell has no chrome for them.
func TestTheSignInControlIsTheAccountCardsLastLink(t *testing.T) {
	for _, shell := range ui.LayoutNames() {
		directory, err := runNewInTemp(t, "--auth=magic",
			"--shell="+shell, "authapp")
		if err != nil {
			t.Fatalf("%s: runNew: %v", shell, err)
		}
		layout := readScaffold(t, directory, "authapp", "internal",
			"authapp", "templates", "layout.html")
		signouts := strings.Count(layout, `action="/signout"`)
		account := strings.Index(layout, accountBlock)
		switch {
		case shell == "stage":
			if signouts != 0 {
				t.Errorf("stage: a sign-out form in a shell with no chrome")
			}
		case account < 0:
			end := schemeMenuEnd(layout)
			if signouts != 1 || end < 0 ||
				!strings.HasPrefix(layout[end:], accountControl) ||
				strings.Contains(layout, `data-busy="false"`) {
				t.Errorf("%s: want one busy-guarded sign-out button after the "+
					"scheme control:\n%s", shell, layout)
			}
		default:
			card, _, _ := strings.Cut(layout[account+len(accountBlock):],
				"</div>")
			locale := strings.Index(layout, `{{block "locale" .}}`)
			if signouts != 1 || locale < 0 || locale > account ||
				!strings.Contains(card, `action="/signout"`) ||
				!strings.Contains(card, `href="/signin"`) ||
				!strings.Contains(card, `href="/account/signin"`) ||
				!strings.Contains(card, `data-busy="false"`) ||
				strings.Contains(card, "rst-btn") {
				t.Errorf("%s: want Sign in and Sign out as plain items "+
					"after the Language row and the account block, "+
					"before the card closes; the card ends:\n%s",
					shell, card)
			}
		}
	}
}

// New apps read sessions on the writer: Reader cut toggles 2-6x (#241).
func TestAuthLeavesSessionsOnTheWriter(t *testing.T) {
	auth := scaffoldFile("auth.go.tmpl")
	_, config, found := strings.Cut(auth, "auth.New(auth.Config{")
	config, _, _ = strings.Cut(config, "\n\t})")
	if !found || strings.Contains(config, "Reader:") {
		t.Errorf("newAuth's auth.Config sets Reader or is gone:\n%s", config)
	}
}

// --auth=magic starts an app on the default sign-in: the one-way
// screen, Keymail on (no KeymailServers list switching it off), and a
// passkey and a passphrase beside the link, never a code alone.
func TestMagicAuthTurnsOnTheDefaultSignin(t *testing.T) {
	auth := scaffoldFile("auth.go.tmpl")
	_, config, found := strings.Cut(auth, "auth.New(auth.Config{")
	config, _, _ = strings.Cut(config, "\n\t})")
	if !found || !strings.Contains(config, "SigninOneWay: true") ||
		strings.Contains(config, "KeymailServers") {
		t.Errorf("newAuth's auth.Config does not turn on the one-way "+
			"screen with Keymail on:\n%s", config)
	}
	code := strings.Join(strings.Fields(auth), "")
	if !strings.Contains(code, "ways:=signin.Passkey|signin.Passphrase") ||
		strings.Contains(code, "|signin.Authenticator") ||
		!strings.Contains(code, "EphemeralKey:ephemeral,") {
		t.Errorf("auth.go does not call signin.New with a passkey and " +
			"a passphrase alone, telling it whether the key is ephemeral")
	}
}

// The signed-in account page links to Sign-in options on every shell,
// the stage shell too, whose layout has no account controls to hold it.
func TestMagicAuthAccountPageLinksToSigninOptions(t *testing.T) {
	if testing.Short() {
		t.Skip("scaffolds, tidies and tests an app per shell")
	}
	for _, shell := range ui.LayoutNames() {
		app := scaffoldApp(t, "authapp", "--auth=magic", "--shell="+shell)
		output, err := goTestIn(app, "-run", "^TestSignInByEmailedLink$",
			"./internal/authapp/")
		if err != nil {
			t.Errorf("%s: the account page's test: %v\n%s", shell, err,
				output)
		}
	}
}
