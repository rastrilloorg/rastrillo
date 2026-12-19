package main

import (
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/mark"
	"amadan.net/rastrillo/rastrillo/internal/themecolour"
	"amadan.net/rastrillo/rastrillo/ui"
)

const brandUsage = "usage: rastrillo brand (--logo <file> | --redraw) " +
	"[--dir <app root>]"

// logoAdvice says what to do about each way a logo can be refused. The
// refusals themselves are internal/mark's words.
var logoAdvice = []struct {
	err    error
	advice string
}{
	{mark.ErrLogoTooSmall, "pass a PNG or JPEG of at least 512 px " +
		"on its short side, or an SVG"},
	{mark.ErrLogoHasText, "remove the filter or outline the lettering " +
		"in your editor, or pass a PNG or JPEG of at least 512 px on " +
		"its short side"},
	{mark.ErrLogoUnsafe, "remove the unsafe SVG content, or pass a " +
		"PNG or JPEG of at least 512 px on its short side"},
	{mark.ErrLogoFormat, "pass an SVG, PNG or JPEG file"},
}

func runBrand(args []string) error { return brand(args, os.Stdout) }

// brand replaces an app's favicon, icons, preview card and manifest
// with its organisation's logo, or draws them again from its name.
func brand(args []string, stdout io.Writer) error {
	fset := flag.NewFlagSet("brand", flag.ContinueOnError)
	fset.SetOutput(io.Discard)
	logoPath := fset.String("logo", "", "")
	redraw := fset.Bool("redraw", false, "")
	dir := fset.String("dir", ".", "")
	if err := fset.Parse(args); err != nil ||
		(*logoPath == "") == !*redraw || fset.NArg() > 0 {
		return exitError{code: 2, msg: brandUsage}
	}
	app, err := findBrandApp(*dir)
	if err != nil {
		return err
	}
	if app.plain != "" {
		fmt.Fprintln(stdout, app.plain)
		return nil
	}
	files, undrawn, err := app.draw(*logoPath)
	if err != nil {
		return err
	}
	if err := writeAll(stdout, app.static, files); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "rastrillo brand: wrote %d files to %s\n",
		len(files), rel(*dir, app.static))
	if app.guessed {
		fmt.Fprintf(stdout, brandGuessed, app.name)
	}
	if len(undrawn) > 0 {
		fmt.Fprintf(stdout, "The logo SVG uses %s, which Rastrillo "+
			"skips when drawing the PNGs. Check the PNGs: they may "+
			"differ from the SVG.\n",
			strings.Join(undrawn, ", "))
	}
	return nil
}

const noStaticAdvice = "rastrillo brand: this app has no static " +
	"directory, so there are no files to replace. Its favicon is inline " +
	"in app.go: replace the favicon constant there by hand."

const brandGuessed = "It used the name %q, the last part of the " +
	"module path in go.mod, because no single ui.Site in the app's code " +
	"gives one.\n"

type brandTarget struct {
	static string // empty when plain is set
	name   string
	theme  themecolour.Theme
	// guessed is whether name is from go.mod, for want of a ui.Site's.
	guessed bool
	// plain is the advice for an app without a design system.
	plain string
}

func findBrandApp(dir string) (*brandTarget, error) {
	module, err := modulePath(dir)
	if err != nil {
		return nil, fmt.Errorf("%s does not look like a Go module: %w",
			dir, err)
	}
	pkg := codePackage(dir, module)
	static, err := findStaticDir(dir, pkg)
	if err != nil {
		if plain := plainAdvice(dir, pkg); plain != "" {
			return &brandTarget{plain: plain}, nil
		}
		return nil, err
	}
	code := readAppCode(dir, module, static)
	app := &brandTarget{static: static, name: code.name,
		guessed: code.siteName() == ""}
	css, _ := os.ReadFile(filepath.Join(static, "theme.css"))
	app.theme, err = themeOf(css, dir, pkg, static)
	return app, err
}

// themeOf reads the colours from css, the theme.css of the app in dir.
// When it cannot be read, the theme the app was scaffolded with stands in.
func themeOf(css []byte, dir, pkg, static string) (themecolour.Theme, error) {
	theme, ok := themecolour.Parse(css)
	if ok {
		return theme, nil
	}
	_, pin := readPin(dir, pkg)
	css, _ = ui.ThemeCSS(pin.theme)
	if theme, ok = themecolour.Parse(css); ok {
		return theme, nil
	}
	return theme, fmt.Errorf("cannot find the app's theme colours: "+
		"%s has none, and the app's vendored_test.go names no theme. "+
		"Restore theme.css with rastrillo doctor --fix",
		rel(dir, filepath.Join(static, "theme.css")))
}

// draw makes the files from the logo at logoPath, or from the name when
// there is none, and lists what in a logo the PNGs leave out.
func (target *brandTarget) draw(logoPath string) (mark.Files, []string, error) {
	if logoPath == "" {
		files, err := mark.Drawn(target.name, target.theme)
		return files, nil, err
	}
	logo, err := os.ReadFile(logoPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read the logo: %w; check the path and "+
			"that you can read the file", err)
	}
	files, err := mark.FromLogo(logo, target.name, target.theme)
	if err != nil {
		return nil, nil, logoError(logoPath, err)
	}
	return files, mark.Undrawn(logo), nil
}

func logoError(logoPath string, err error) error {
	for _, known := range logoAdvice {
		if errors.Is(err, known.err) {
			return fmt.Errorf("%s: %w; %s", logoPath, err, known.advice)
		}
	}
	return fmt.Errorf("%s: %w", logoPath, err)
}

// writeAll replaces the files as doctor replaces its own: staged first,
// moved in together, and put back if a move fails.
func writeAll(stdout io.Writer, static string, files mark.Files) error {
	var group []vendoredFile
	for _, name := range slices.Sorted(maps.Keys(files)) {
		group = append(group, vendoredFile{name: name,
			path: filepath.Join(static, name), lib: files[name]})
	}
	findings := &report{dir: static}
	err := findings.replaceTogether(group)
	for _, path := range findings.leftBehind {
		fmt.Fprintln(stdout, path)
	}
	return err
}

// hasInlineFavicon reports whether the app is a plain bare app, which
// keeps its favicon constant in the app package's app.go and has no
// layout. It names the paths itself: a glob would read a bracket in
// dir as a pattern.
func hasInlineFavicon(dir, pkg string) bool {
	for _, layout := range []string{
		filepath.Join(dir, "templates", "layout.html"),
		filepath.Join(dir, "internal", pkg, "templates", "layout.html"),
	} {
		if _, err := os.Stat(layout); err == nil {
			return false
		}
	}
	src, err := os.ReadFile(filepath.Join(dir, "internal", pkg, "app.go"))
	return err == nil && strings.Contains(string(src), "const favicon =") &&
		strings.Contains(string(src),
			`<link rel="icon" href="data:image/svg+xml,`)
}

// plainAdvice is what brand says of a plain bare app, or "" for any
// other. One from before rastrillo new drew favicons has none to replace.
func plainAdvice(dir, pkg string) string {
	app := filepath.Join(dir, "internal", pkg, "app.go")
	switch {
	case hasInlineFavicon(dir, pkg):
		return noStaticAdvice
	case withoutDesignSystem(dir) && hasBarePage(app):
		return "rastrillo brand: " + rel(dir, app) + ": " +
			doctorPlainNoIcon
	}
	return ""
}

// hasBarePage reports whether the app.go at path holds the page that a
// plain bare app had before its favicon.
func hasBarePage(path string) bool {
	src, _ := os.ReadFile(path)
	return strings.Contains(string(src), "const indexPage =") &&
		!strings.Contains(string(src), `rel="icon"`)
}

// siteNames are the names the ui.Site literals in a Go file give, where
// the name is a string literal.
func siteNames(src string) []string {
	var names []string
	for _, site := range parseGo(src).sites() {
		if name := nameField(site); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// sites are the ui.Site literals in a file whose ui is rastrillo's.
func (file *goFile) sites() []*ast.CompositeLit {
	if !file.importsUI() {
		return nil
	}
	return slices.DeleteFunc(nodesOf[*ast.CompositeLit](file.tree),
		func(lit *ast.CompositeLit) bool { return !isUI(lit, "Site") })
}

// isUI reports whether lit is a literal of the ui type name.
func isUI(lit *ast.CompositeLit, name string) bool {
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "ui"
}

func nameField(lit *ast.CompositeLit) string {
	name, _ := stringOf(fieldOf(lit, "Name"))
	return name
}

// fieldOf is the value lit gives the field called name, or nil.
func fieldOf(lit *ast.CompositeLit, name string) ast.Expr {
	for _, elt := range lit.Elts {
		pair, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, _ := pair.Key.(*ast.Ident); key != nil && key.Name == name {
			return pair.Value
		}
	}
	return nil
}
