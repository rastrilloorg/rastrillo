package main

import (
	"fmt"
	"go/ast"
	"strconv"
	"strings"
)

// The upgrades below change the scaffold's own lines, and only where the
// scaffold had them: in a config for ui.NewPages, or among the
// statements that made the value they fill. Anything else is advice.

// upgradeRender gives the stock render.go the app's settings, called
// name, and copies the request's origin into each page's data. Each is
// left out when its code is not the scaffold's.
func upgradeRender(src, name string) (string, bool) {
	edited := addOrigin(src)
	if with, ok := addSite(edited, name); ok {
		edited = with
	}
	return stillClean(src, edited)
}

// upgradeNamedRender is upgradeRender for a package that has its site.
func upgradeNamedRender(src string) (string, bool) {
	edited, _ := linkSite(addOrigin(src), stockConfig)
	return stillClean(src, edited)
}

func addOrigin(src string) string {
	const localized = "localized := ui.ForRequest(request)"
	const single = `values["Scheme"], values["Base"] = ` +
		"localized.Scheme, localized.Base"
	const base = `page["Base"] = localized.Base`
	file := parseGo(src)
	if !file.importsUI() {
		return src
	}
	stock := file.statementOf("withRequest", "values := map[string]any{}",
		localized, single)
	if stock != nil && !file.mentions(stock, "Origin") {
		edited, _ := file.swapAt(stock, "\t"+single,
			"\t"+single+"\n\tvalues[\"Origin\"] = localized.Origin")
		return edited
	}
	stock = file.statementOf("render", localized, "page := map[string]any{}",
		base)
	if stock != nil && !file.mentions(stock, "Origin") {
		src, _ = file.swapAt(stock, "\t"+base,
			"\tpage[\"Base\"], page[\"Origin\"] = "+
				"localized.Base, localized.Origin")
	}
	return src
}

const stockConfig = "\t\tPages: files, Locale: config, Assets: assets,"

// linkSite has the ui.PagesConfig that ends its assets with line read
// the package's site.
func linkSite(src, line string) (string, bool) {
	file := parseGo(src)
	for _, config := range file.pagesConfigs() {
		assets := fieldOf(config, "Assets")
		if assets == nil || fieldOf(config, "Site") != nil ||
			file.usesNear(config, "site") {
			continue
		}
		edited, ok := file.swapAt(assets, line, line+" Site: site,")
		if ok {
			return edited, true
		}
	}
	return src, false
}

func addSite(src, name string) (string, bool) {
	edited, ok := linkSite(src, stockConfig)
	if !ok {
		return src, false
	}
	const assets = "var assets = rastrillo.NewAssets(appFS)"
	file := parseGo(edited)
	for _, decl := range file.tree.Decls {
		if file.text(decl) == assets {
			return file.swapAt(decl, assets, assets+fmt.Sprintf(`

// site names the app in browser tabs and link previews.
var site = ui.Site{
	Name:        %q,
	Description: %q,
}`, name, placeholderDescription(name)))
		}
	}
	return src, false
}

// upgradeSignin has the stock auth.go read the app's settings, and give
// the sign-in screen the request's base path and origin, and the brand a
// new app has, icon included. The brand must still be the module's name:
// another is one the person chose.
func upgradeSignin(src, module string) (string, bool) {
	stock := fmt.Sprintf(`data := map[string]any{
		"L":      signinPages.LocalizerFor(request),
		"Scheme": rastrillo.SchemeFrom(request),
		"View":   view,
		"Brand":  map[string]any{"Name": %q},
	}`, module)
	edited, _ := linkSite(src, "\t\tAssets: assets,")
	file := parseGo(edited)
	data := file.statementOf("renderSignin", stock)
	if data == nil || !file.importsUI() || file.usesNear(data, "site") ||
		file.usesNear(data, "localized") || file.usesNear(data, "brand") ||
		file.importOf("html/template") == nil {
		return stillClean(src, edited)
	}
	with, ok := file.swapAt(data, "\t"+stock,
		`	localized := ui.ForRequest(request)
	data := map[string]any{
		"L":      signinPages.LocalizerFor(request),
		"Scheme": rastrillo.SchemeFrom(request),
		"Base":   localized.Base,
		"Origin": localized.Origin,
		"View":   view,
		"Brand":  brand(localized.Base),
	}`)
	if ok {
		edited = addBrand(with)
	}
	return stillClean(src, edited)
}

// addBrand puts the scaffold's brand function after renderSignin.
func addBrand(src string) string {
	scaffold := scaffoldFile("auth.go.tmpl")
	_, brand, _ := strings.Cut(scaffold, "\n// brand is ")
	brand, _, _ = strings.Cut(brand, "\n}\n")
	file := parseGo(src)
	for _, function := range nodesOf[*ast.FuncDecl](file.tree) {
		if function.Name.Name == "renderSignin" {
			end := file.offset(function.End())
			return src[:end] + "\n\n// brand is " + brand + "\n}" +
				src[end:]
		}
	}
	return src
}

// upgradeRoutes adds the guard that records the app's origin after the
// stock CSRF one, in the group that holds every page.
func upgradeRoutes(src string) (string, bool) {
	const guard = `guarded.Guard("csrf", csrf.Protect(app.origin))`
	file := parseGo(src)
	if file.importOf(rastrilloModule+"/action") == nil ||
		strings.Contains(src, `Guard("origin"`) {
		return src, false
	}
	for _, group := range nodesOf[*ast.FuncLit](file.tree) {
		if file.text(group.Type.Params) != "(guarded *action.Routes)" ||
			file.rebinds(group, "ui") {
			continue
		}
		edited, ok := file.swapAt(file.statement(group.Body, guard),
			"\t\t"+guard, "\t\t"+guard+
				"\n\t\tguarded.Guard(\"origin\", ui.WithOrigin(app.origin))")
		if ok {
			edited, ok = importUI(edited, rastrilloModule+"/csrf")
		}
		if ok {
			return stillClean(src, edited)
		}
	}
	return src, false
}

// upgradeMain has the stock bare main.go read the app's public address
// from the environment variable, and record it on every request.
func upgradeMain(src, variable string) (string, bool) {
	const logger = "logger := slog.New(slog.NewTextHandler(os.Stderr, nil))"
	file := parseGo(src)
	run := file.statementOf("main", logger,
		"err := rastrillo.Run(rastrillo.Options{")
	if run == nil || file.importOf("log/slog") == nil ||
		file.usesNear(run, "origin") {
		return src, false
	}
	options := nodesOf[*ast.CompositeLit](run)[0]
	mux := fieldOf(options, "Mux")
	if mux == nil || fieldOf(options, "Wrap") != nil {
		return src, false
	}
	line := "\t\tMux:           " + file.text(mux) + ","
	edited, ok := file.swapAt(mux, line,
		line+"\n\t\tWrap:          ui.WithOrigin(origin),")
	if ok {
		file = parseGo(edited)
		edited, ok = file.swapAt(file.statementOf("main", logger), "\t"+logger,
			"\t"+logger+fmt.Sprintf(`
	// Link previews need the app's public address.
	origin := rastrillo.Origin(%q, logger)`, variable))
	}
	if ok {
		edited, ok = importUI(edited, rastrilloModule)
	}
	if !ok {
		return src, false
	}
	return stillClean(src, edited)
}

// importUI imports ui after the import of beside, unless src does. It
// reports false when it cannot, or when src's ui is something else.
func importUI(src, beside string) (string, bool) {
	file := parseGo(src)
	spec := file.importOf(beside)
	if spec == nil || file.importsUI() {
		return src, spec != nil
	}
	if file.declares("ui") {
		return src, false
	}
	line := "\t" + strconv.Quote(beside)
	return file.swapAt(spec, line,
		line+"\n\t"+strconv.Quote(rastrilloModule+"/ui"))
}
