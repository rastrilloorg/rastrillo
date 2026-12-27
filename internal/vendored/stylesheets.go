package vendored

import (
	"maps"
	"slices"
	"strings"
	"sync"

	"amadan.net/rastrillo/fiesta/v2"
)

// joinedSources maps each stylesheet a page links as one slice of more
// than one file to those files, in cascade order. core.css's link
// carries extras.css: every shell page needs a menu from it, and a
// second link costs a page another gzip stream for a few rules.
var joinedSources = map[string][]string{
	"static/core.css": {"static/core.css", "static/extras.css"},
}

// SlicedFrom returns the files, as paths in an app's static tree, that
// the slice linked as name is cut from, in order: core.css and
// extras.css for core.css, and name alone for any other. The returned
// slice is a copy.
func SlicedFrom(name string) []string {
	if sources, ok := joinedSources[name]; ok {
		return slices.Clone(sources)
	}
	return []string{name}
}

// JoinableWith returns the files, as paths in an app's static tree,
// that a page's slice of name may also carry after SlicedFrom's: for
// core.css, each shell's file, so a page's shell rules share core's
// gzip stream; for any other name, none. The returned slice is a copy.
func JoinableWith(name string) []string {
	if name != "static/core.css" {
		return nil
	}
	var files []string
	for _, shell := range shellStylesheets {
		files = append(files, "static/"+shell)
	}
	return files
}

// shellKinds are the pinned Fiesta's shells, read once, and
// shellStylesheets the file each vendors as, in the same order.
var (
	shellKinds       = fiesta.ShellNames()
	shellStylesheets = shellFiles()
)

func shellFiles() []string {
	var files []string
	for _, kind := range shellKinds {
		files = append(files, "shell-"+kind+".css")
	}
	return files
}

// ShellStylesheets returns the shells' stylesheets' names, one per
// shell, in Fiesta's order. The returned slice is a copy.
func ShellStylesheets() []string { return slices.Clone(shellStylesheets) }

// shellParts are the rst-shell- hooks the shell files style, read once:
// the bar, the nav, the account menu. The files also style hooks
// every page shows, a card's and .rst-sr-only among them, which do
// not make a page a shell page.
var shellParts = sync.OnceValue(func() map[string]bool {
	parts := map[string]bool{}
	for _, kind := range shellKinds {
		css, _ := fiesta.ShellCSS(kind)
		styled, _ := StyledHooks(css)
		for hook := range styled {
			if strings.HasPrefix(hook, "rst-shell-") {
				parts[hook] = true
			}
		}
	}
	return parts
})

// ShellStylesheet returns the one shell file a page showing hooks
// links: the file of the shell its root names, rst-shell-console,
// -sidebar or -topbar; failing that, Fiesta's rule for shell parts on
// a page with no shell, the sidebar's file; and false for a page with
// no shell parts at all. A shell part is an rst-shell-* hook a shell
// file styles (shellParts), not any hook one styles: the files also
// style cards, dropdowns and .rst-sr-only, which almost every page
// shows.
func ShellStylesheet(hooks []string) (string, bool) {
	for _, hook := range hooks {
		kind, found := strings.CutPrefix(hook, "rst-shell-")
		if found && slices.Contains(shellKinds, kind) {
			return "shell-" + kind + ".css", true
		}
	}
	if slices.ContainsFunc(hooks, func(hook string) bool {
		return shellParts()[hook]
	}) {
		return "shell-sidebar.css", true
	}
	return "", false
}

// componentStylesheets are the stylesheets a page links only where it
// shows what they style, after the theme and the shell file, each with
// the pinned Fiesta's bytes. Fiesta keeps the data table, the charts,
// the name field and the address search out of core.css, so a page
// without one pays nothing for them.
var componentStylesheets = []struct {
	name  string
	bytes func() []byte
}{
	{"data.css", fiesta.DataCSS},
	{"name.css", fiesta.NameCSS},
	{"address.css", fiesta.AddressCSS},
}

// stylesheetHooks is, per component stylesheet, every hook only the
// pinned Fiesta's copy styles, read once. A page showing any of them
// links the stylesheet; ui's slice of it keeps only the page's rules.
// A hook core.css or extras.css styles too is left out: data.css names
// the status pill for one inside a table, and a pill on its own would
// otherwise make its page load the file for nothing.
var stylesheetHooks = sync.OnceValue(func() map[string]map[string]bool {
	everyPage, _ := StyledHooks(
		slices.Concat(fiesta.CoreCSS(), fiesta.ExtrasCSS()))
	hooks := map[string]map[string]bool{}
	for _, sheet := range componentStylesheets {
		hooks[sheet.name], _ = StyledHooks(sheet.bytes())
		maps.DeleteFunc(hooks[sheet.name], func(hook string, _ bool) bool {
			return everyPage[hook]
		})
	}
	return hooks
})

// ComponentStylesheets returns the component stylesheets' names, in the
// order a page links them.
func ComponentStylesheets() []string {
	var names []string
	for _, sheet := range componentStylesheets {
		names = append(names, sheet.name)
	}
	return names
}

// NeededStylesheets returns the stylesheets a page showing hooks links
// after its theme, in link order: its shell file, if any
// (ShellStylesheet), then the component stylesheets it shows.
func NeededStylesheets(hooks []string) []string {
	var needed []string
	if shell, ok := ShellStylesheet(hooks); ok {
		needed = append(needed, shell)
	}
	for _, name := range ComponentStylesheets() {
		styled := stylesheetHooks()[name]
		if slices.ContainsFunc(hooks, func(hook string) bool {
			return styled[hook]
		}) {
			needed = append(needed, name)
		}
	}
	return needed
}
