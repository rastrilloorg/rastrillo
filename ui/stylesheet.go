package ui

import (
	"fmt"
	"html/template"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"sync"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/internal/vendored"
	"amadan.net/rastrillo/rastrillo/tmpl"
)

// stylesheet is the stylesheet a page links a slice of before its
// theme: core.css, with extras.css's rules and its shell file's joined
// to it (vendored.SlicedFrom, bindStylesheets). theme.css is never
// sliced: its rules are the theme's colours, not components.
const stylesheet = "static/core.css"

// assetFailedMsg is logged once when the app's asset func fails for
// a stylesheet a page links whole.
const assetFailedMsg = "ui: asset(%q) failed, so pages link /%s: %v"

// wholeFile links a whole static file through the app's asset func
// when it has one, so the link keeps the file's hash and the app's own
// mount. The func may have any shape the layout's other asset calls
// accept: a named type, and a second result, an error. If it fails,
// pages link the bare path, and the first failure is logged.
func wholeFile(
	app template.FuncMap, logger *slog.Logger,
) func(name string) string {
	asset := reflect.ValueOf(app["asset"])
	if !isAssetFunc(asset) {
		return func(name string) string { return "/" + name }
	}
	var once sync.Once
	return func(name string) string {
		results := asset.Call([]reflect.Value{reflect.ValueOf(name)})
		if len(results) == 2 && !results[1].IsNil() {
			once.Do(func() {
				logger.Warn(fmt.Sprintf(assetFailedMsg,
					name, name, results[1].Interface()))
			})
			return "/" + name
		}
		return results[0].String()
	}
}

// wholeStylesheet is pageStylesheet for pages built without Assets:
// the whole core.css, through the app's asset func. One URL cannot
// carry two files, so extras.css follows the theme whole, the first of
// pageComponentStylesheets (componentLinks).
func wholeStylesheet(
	app template.FuncMap, logger *slog.Logger,
) func() string {
	whole := wholeFile(app, logger)
	return func() string { return whole(stylesheet) }
}

// isAssetFunc reports whether asset is a func a template could call as
// {{asset "static/core.css"}} for a URL: one argument a string can
// be, and a string result, alone or with an error.
func isAssetFunc(asset reflect.Value) bool {
	if asset.Kind() != reflect.Func || asset.IsNil() {
		return false
	}
	shape := asset.Type()
	errorType := reflect.TypeFor[error]()
	return shape.NumIn() == 1 && !shape.IsVariadic() &&
		reflect.TypeFor[string]().AssignableTo(shape.In(0)) &&
		(shape.NumOut() == 1 ||
			shape.NumOut() == 2 && shape.Out(1) == errorType) &&
		shape.Out(0).Kind() == reflect.String
}

// bindStylesheets binds each page's pageStylesheet to its slice, and a
// live page's to the slice of every page's hooks: a fragment it swaps
// in later is drawn from the app's own templates, so their union
// covers it, with each region's hooks as it is sent alone, and with
// any value of each hook, and any class, rather than the values and
// classes each page writes. The slice carries the page's shell file
// too, chosen by its own hooks, since the union names every page's
// shell: in core.css's gzip stream the shell's rules cost 845 bytes
// less on a sidebar list page than as a file of their own. Each render
// asks assets afresh, so an app serving a live directory links the
// slice of its stylesheet as it is now.
func (pages *Pages) bindStylesheets(
	plans map[string]pagePlan, assets *rastrillo.Assets,
) {
	union := everyHook(plans)
	for name, plan := range plans {
		hooks := plan.hooks
		if plan.live {
			hooks = union
		}
		var shell []string
		if sheet, ok := vendored.ShellStylesheet(plan.hooks); ok {
			shell = []string{"static/" + sheet}
		}
		pages.pages[name].Funcs(tmpl.FuncMap{
			"pageStylesheet": func() string {
				return assets.StylesheetWith(stylesheet, shell, hooks)
			},
		})
	}
}

// everyHook is the union of every page's hooks and its regions', the
// hooks a live page may be sent.
func everyHook(plans map[string]pagePlan) []string {
	every := map[string]bool{}
	for _, plan := range plans {
		for _, hook := range slices.Concat(plan.hooks, plan.fragments) {
			if vendored.IsHook(hook) {
				every[hook] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(every))
}
