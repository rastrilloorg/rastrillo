package main

import (
	"fmt"
	"go/ast"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The lines doctor prints about Go code it does not recognise. They are
// user-facing copy, so a change goes through the copy review.
const (
	doctorSiteLeft = `These pages do not say what the app is called, so ` +
		`site-head leaves out their link preview, and rastrillo doctor ` +
		`-fix does not recognise the code. Add Site: ui.Site{Name: %q, ` +
		`Description: "..."}.`
	doctorBaseLeft = `This copies fields from ui.ForRequest without ` +
		`Origin, so site-head leaves out the preview's address and ` +
		`image, and rastrillo doctor -fix does not recognise the code. ` +
		`Copy Origin too.`
	doctorBrandLeft = `The sign-in screen has its own copy of the app's ` +
		`name and no Origin, and rastrillo doctor -fix does not ` +
		`recognise the code. Read the name from the app's ui.Site, and ` +
		`add "Origin": ui.OriginFrom(request).`
	doctorOriginLeft = `Link previews need the app's public address, and ` +
		`rastrillo doctor -fix cannot tell where to add it. Wrap every ` +
		`page in ui.WithOrigin, with the address from ` +
		`rastrillo.Origin(%q, logger).`
)

// appCode is the Go side of an app: its code's directory, the name it
// goes by, and its sources as -fix would leave them.
type appCode struct {
	module, pkg, name string
	code, main        string
	originEnv         string
	// sources are the files a person edits, main.go among them, and
	// others the package's tests and generated files, both by path.
	sources, others map[string]string
}

func readAppCode(dir, module, static string) *appCode {
	app := &appCode{
		module: module, pkg: codePackage(dir, module),
		name: path.Base(module), code: filepath.Dir(static),
		main: filepath.Join(dir, "cmd", filepath.FromSlash(module),
			"main.go"),
		sources: map[string]string{}, others: map[string]string{},
	}
	app.originEnv = strings.ToUpper(app.pkg) + "_ORIGIN"
	app.read(app.main)
	// An older app keeps static/ at its root and its code further in.
	for _, folder := range []string{app.code,
		filepath.Join(dir, "internal", app.pkg)} {
		entries, _ := os.ReadDir(folder)
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) == ".go" {
				app.read(filepath.Join(folder, entry.Name()))
			}
		}
	}
	if name := app.siteName(); name != "" {
		app.name = name
	}
	return app
}

// siteName is the one name the app's settings give it, or "". Where
// several differ only the renderer's is known to be the app's own.
func (app *appCode) siteName() string {
	var renderer, names []string
	for path, src := range app.sources {
		found := siteNames(src)
		names = append(names, found...)
		if filepath.Base(path) == "render.go" {
			renderer = append(renderer, found...)
		}
	}
	for _, names := range [][]string{renderer, names} {
		slices.Sort(names)
		if names = slices.Compact(names); len(names) == 1 {
			return names[0]
		}
	}
	return ""
}

// codePackage is the app package's name: rastrillo new makes it from the
// whole module path, and an app may have been moved to a longer path.
func codePackage(dir, module string) string {
	whole := packageName(module)
	_, err := os.Stat(filepath.Join(dir, "internal", whole))
	if err == nil {
		return whole
	}
	return packageName(path.Base(module))
}

func (app *appCode) read(path string) {
	src, err := os.ReadFile(path)
	switch {
	case err != nil:
	case strings.HasSuffix(path, "_test.go"),
		strings.HasPrefix(string(src), "// Code generated "):
		app.others[path] = string(src)
	default:
		app.sources[path] = string(src)
	}
}

// production are all the app's files but its tests.
func (app *appCode) production() map[string]string {
	files := maps.Clone(app.sources)
	for path, src := range app.others {
		if !strings.HasSuffix(path, "_test.go") {
			files[path] = src
		}
	}
	return files
}

// draws reports whether the app's own code, tests aside, hands the
// layout to ui.NewPages, which is what gives it ui's partials. It must
// name the layout by a string, in files embedded beside the code: from
// anything else, which file that is is not known.
func (app *appCode) draws(layout string) bool {
	for path, src := range app.production() {
		file := parseGo(src)
		for _, config := range file.pagesConfigs() {
			name, _ := stringOf(fieldOf(config, "Layout"))
			files, _ := fieldOf(config, "App").(*ast.Ident)
			if files != nil && layout == filepath.Join(filepath.Dir(path),
				filepath.FromSlash(name)) &&
				!file.rebinds(config, files.Name) &&
				app.embeds(filepath.Dir(path), files.Name, name) {
				return true
			}
		}
	}
	return false
}

func (app *appCode) embeds(folder, variable, name string) bool {
	for path, src := range app.production() {
		if filepath.Dir(path) == folder &&
			parseGo(src).embeds(variable, name) {
			return true
		}
	}
	return false
}

// upgradeAppCode gives the stock code the settings and the origin that
// site-head reads, and advises on the code it does not recognise.
func (findings *report) upgradeAppCode(app *appCode) {
	change := func(path string, upgrade func(string) (string, bool)) {
		src := app.sources[path]
		if edited, changed := upgrade(src); changed {
			findings.editHead(path, src, edited,
				headNote{doctorHeadCode, doctorEditedCode})
			app.sources[path] = edited
		}
	}
	render := filepath.Join(app.code, "render.go")
	switch app.findSite() {
	case siteFree:
		change(render, func(src string) (string, bool) {
			return upgradeRender(src, app.name)
		})
	case siteDeclared:
		change(render, upgradeNamedRender)
	}
	// A second brand in the package would not compile.
	if app.findSite() == siteDeclared && !app.declares("brand") {
		change(filepath.Join(app.code, "auth.go"),
			func(src string) (string, bool) {
				return upgradeSignin(src, app.module)
			})
	}
	if !app.recordsOrigin() {
		change(filepath.Join(app.code, "routes.go"), upgradeRoutes)
	}
	if !app.recordsOrigin() {
		change(app.main, func(src string) (string, bool) {
			return upgradeMain(src, app.originEnv)
		})
	}
	findings.adviseOnAppCode(app)
}

func (app *appCode) recordsOrigin() bool {
	for _, src := range app.sources {
		if strings.Contains(uncommented(src), "WithOrigin(") {
			return true
		}
	}
	return false
}

// packageSite is what the app's package has under the name site.
type packageSite int

const (
	siteFree     packageSite = iota
	siteDeclared             // the app's settings, a ui.Site
	siteTaken                // something else, or a file that may have one
)

// findSite looks for site in every file of the app's package, since a
// second one in any of them does not compile.
func (app *appCode) findSite() packageSite {
	found := siteFree
	for _, sources := range []map[string]string{app.sources, app.others} {
		for path, src := range sources {
			file := parseGo(src)
			if filepath.Dir(path) != app.code || !file.declares("site") {
				continue
			}
			if !file.declaresSite() || strings.HasSuffix(path, "_test.go") ||
				file.constrained(filepath.Base(path)) {
				return siteTaken
			}
			found = siteDeclared
		}
	}
	return found
}

// declares reports whether any file of the app's package may have name.
func (app *appCode) declares(name string) bool {
	for _, sources := range []map[string]string{app.sources, app.others} {
		for path, src := range sources {
			if filepath.Dir(path) == app.code &&
				parseGo(src).declares(name) {
				return true
			}
		}
	}
	return false
}

// stockBrand finds a sign-in screen's copy of the app's name.
var stockBrand = regexp.MustCompile(
	`"Brand":\s*map\[string\]any\{"Name": `)

// adviseOnAppCode names the lines that -fix leaves and that keep
// something from site-head, in an app that draws its pages with ui.
func (findings *report) adviseOnAppCode(app *appCode) {
	usesPages := false
	for _, src := range app.production() {
		configs, _ := pagesWithoutSite(src)
		usesPages = usesPages || configs
	}
	for _, path := range slices.Sorted(maps.Keys(app.sources)) {
		src := app.sources[path]
		_, lines := pagesWithoutSite(src)
		for _, line := range lines {
			findings.adviseAtEdited(path, line,
				fmt.Sprintf(doctorSiteLeft, app.name))
		}
	}
	if !usesPages {
		return
	}
	for _, path := range slices.Sorted(maps.Keys(app.sources)) {
		src := app.sources[path]
		if strings.Contains(src, `"Origin"`) {
			continue
		}
		if line := lineMatching(src, stockBrand); line > 0 {
			findings.adviseAtEdited(path, line, doctorBrandLeft)
		}
		if strings.Contains(src, "ui.ForRequest(") {
			if line := lineMatching(src, baseKey); line > 0 {
				findings.adviseAtEdited(path, line, doctorBaseLeft)
			}
		}
	}
	findings.adviseOnOrigin(app)
}

func (findings *report) adviseOnOrigin(app *appCode) {
	if app.recordsOrigin() {
		return
	}
	for _, path := range slices.Sorted(maps.Keys(app.sources)) {
		if line := lineMatching(app.sources[path], originPlace); line > 0 {
			findings.adviseAtEdited(path, line,
				fmt.Sprintf(doctorOriginLeft, app.originEnv))
			return
		}
	}
}

var (
	baseKey     = regexp.MustCompile(`"Base"(?:\]|:)`)
	originPlace = regexp.MustCompile(
		`csrf\.Protect\(|rastrillo\.(?:Run|Serve)\(`)
)

// lineMatching is the number of src's first line that pattern matches
// outside a // comment, or 0.
func lineMatching(src string, pattern *regexp.Regexp) int {
	for index, line := range strings.Split(uncommented(src), "\n") {
		if pattern.MatchString(line) {
			return index + 1
		}
	}
	return 0
}

// pagesWithoutSite reports whether a Go file has a ui.PagesConfig, and
// the lines of those that set no Site, unless the file sets one
// afterwards.
func pagesWithoutSite(src string) (configs bool, lines []int) {
	file := parseGo(src)
	if !file.importsUI() {
		return false, nil
	}
	for _, lit := range nodesOf[*ast.CompositeLit](file.tree) {
		if !isUI(lit, "PagesConfig") {
			continue
		}
		configs = true
		if fieldOf(lit, "Site") == nil &&
			!strings.Contains(src, ".Site = ") {
			lines = append(lines, file.line(lit))
		}
	}
	return configs, lines
}
