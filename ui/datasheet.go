package ui

import (
	"html/template"
	"slices"

	"amadan.net/rastrillo/fiesta/v2"
	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/chart"
	"amadan.net/rastrillo/rastrillo/internal/vendored"
	"amadan.net/rastrillo/rastrillo/tmpl"
)

// DataCSS returns Fiesta's data.css: the data table's and the charts'
// rules, which a page links after its theme only when it shows one
// (pageComponentStylesheets). Fiesta keeps them out of core.css so a
// page without a table or a chart pays nothing for them.
func DataCSS() []byte { return fiesta.DataCSS() }

// bindComponentStylesheets binds each page's pageComponentStylesheets
// to the stylesheets it links after its theme: Fiesta's data.css on a
// page that shows a table or a chart, so a page pays only for what it
// shows, and on a page built without Assets, extras.css and its shell
// file first, whole, as no slice carries them. A live page asks for
// data.css with every page's hooks, as its slice of core.css does, but
// for its shell file with its own: the union names every page's shell.
func (pages *Pages) bindComponentStylesheets(
	plans map[string]pagePlan, config PagesConfig,
) {
	whole := wholeFile(config.Funcs, pages.logger)
	union := everyHook(plans)
	for name, plan := range plans {
		own, hooks := plan.hooks, plan.hooks
		if plan.live {
			hooks = union
		}
		pages.pages[name].Funcs(tmpl.FuncMap{
			"pageComponentStylesheets": func() []string {
				return componentLinks(
					own, hooks, config.Assets, whole)
			},
		})
	}
}

// componentLinks is the URL of each stylesheet a page links after its
// theme. With the app's assets, that is a slice for hooks of each
// component stylesheet they ask for, or nothing when the app has no
// copy, as one scaffolded before the file was vendored has not: its
// shell's rules ride in its core.css slice. Without them, it is
// extras.css, which the page's whole core.css cannot carry, the shell
// file own asks for and each component stylesheet hooks ask for, whole,
// through the app's asset func.
func componentLinks(
	own, hooks []string,
	assets *rastrillo.Assets, whole func(string) string,
) []string {
	var links []string
	if assets == nil {
		links = append(links, whole("static/extras.css"))
		if shell, ok := vendored.ShellStylesheet(own); ok {
			links = append(links, whole("static/"+shell))
		}
	}
	for _, sheet := range componentSheets(hooks) {
		name := "static/" + sheet
		switch {
		case assets == nil:
			links = append(links, whole(name))
		case assets.Has(name):
			links = append(links, assets.Stylesheet(name, hooks))
		}
	}
	return links
}

// componentSheets is the component stylesheets hooks ask for, in link
// order, without the shell file NeededStylesheets puts first.
func componentSheets(hooks []string) []string {
	shells := vendored.ShellStylesheets()
	isShell := func(sheet string) bool {
		return slices.Contains(shells, sheet)
	}
	return slices.DeleteFunc(vendored.NeededStylesheets(hooks), isShell)
}

// dataFuncs are the template functions behind the data partials: each
// reads a partial's data into package chart's model, checks it, and
// lays it out, so the marks and the table come from the same points.
func dataFuncs() template.FuncMap {
	return template.FuncMap{
		"dataTable": chart.DrawTable, "chartBar": chart.DrawBars,
		"chartLine": chart.DrawLine, "chartSpark": chart.DrawSpark,
	}
}

// everyComponentStylesheet is what a render outside ui.Pages links
// after its theme, since it cannot read its page: extras.css and every
// component stylesheet, each whole at its static path. It links no
// shell file: it cannot tell which shell the page is in, and every
// shell's file carries the phone's view-transition opt-in, which a
// column or stage page must not take. A render in a shell layout binds
// its own pageComponentStylesheets (Funcs).
func everyComponentStylesheet() []string {
	links := []string{"/static/extras.css"}
	for _, sheet := range vendored.ComponentStylesheets() {
		links = append(links, "/static/"+sheet)
	}
	return links
}
