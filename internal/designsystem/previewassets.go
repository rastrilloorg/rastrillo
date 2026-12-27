package designsystem

import "strings"

// previewScripts names the framework scripts one sample needs, by the
// attribute — or, for the menus, the class — each of them boots on. A
// sample that needs none — most of them — gets a document with no
// script in it at all, which is both smaller and the truth about that
// component.
//
// fiesta.js is here for the menus because light dismiss is the one
// thing a <details> menu cannot do by itself, and a preview that cannot
// do it teaches the opposite: a reader who clicks away from an open
// menu in the frame and watches it stay open has been told, by the
// page, that menus do not close. It costs one script tag in each frame
// that holds a menu. A switch is here for the same reason: its knob
// slides only with fiesta.js, and a preview whose knob will not drag
// says switches do not. rastrillo.js polls, and nothing else.
var previewScripts = []struct {
	asset string
	hooks []string
	// module is an ES module out of rte's directory (rteURL), linked as
	// type="module", which defers it as defer does a classic script.
	// style is that directory's stylesheet the module's markup needs.
	module bool
	style  string
}{
	{asset: "fiesta.js", hooks: []string{
		"rst-dropdown", "rst-row-menu", "rst-switch",
	}},
	{asset: "rastrillo.js", hooks: []string{"data-poll"}},
	{asset: "busy.js", hooks: []string{"data-busy"}},
	// light.js is here for the same reason as fiesta.js: a preview whose
	// buttons never catch a sheen and whose cards never breathe says the
	// depth design is still, which is the one thing the file exists to
	// disprove. The hooks are the families it writes on (C16).
	{asset: "light.js", hooks: []string{
		"rst-btn", "rst-box", "rst-card", "rst-stats", "rst-list", "rst-switch",
	}},
	{asset: "anchor.js", hooks: []string{"rst-dropdown"}},
	// Whole: an address search says how many it found in select.js's
	// words, data-rst-select-results, and has no select.
	{asset: "select.js", hooks: []string{"data-rst-select "}},
	{asset: "name.js", hooks: []string{"data-rst-name"}},
	{asset: "address.js", hooks: []string{"data-rst-address"}},
	// calendar.js comes FIRST, and the order is load-bearing here in a
	// way it is not on an ordinary page. datetime.js scans the moment it
	// runs, and loaded before calendar.js it finds no factory: every
	// field in the frame enhances without a calendar, and the button
	// falls back to the browser's own picker, the control this overlay
	// exists to replace. Same hooks, because calendar.js draws
	// nothing on its own and a frame needs the pair or neither.
	{asset: "calendar.js", hooks: []string{
		"data-rst-date", "data-rst-time", "data-rst-range",
	}},
	{asset: "datetime.js", hooks: []string{
		"data-rst-date", "data-rst-time", "data-rst-range",
	}},
	// rte-field shows mounted, toolbar and all, as an app's page shows
	// it: a bare textarea would say the field is a textarea. The entry
	// point is a module importing its siblings by relative name, which
	// is why rte's files sit unhashed under one hashed directory.
	{asset: "rte-field.js", hooks: []string{"data-rst-rte"},
		module: true, style: "rte.css"},
}

func previewAssets(mount, body string) string {
	var tags strings.Builder
	for _, script := range previewScripts {
		for _, hook := range script.hooks {
			if !strings.Contains(body, hook) {
				continue
			}
			if script.module {
				if script.style != "" {
					href := rteURL(mount, script.style)
					tags.WriteString(stylesheetLink(href))
				}
				tags.WriteString(`<script type="module" src="` +
					rteURL(mount, script.asset) + `"></script>` + "\n")
			} else {
				tags.WriteString(`<script defer src="` +
					assetURL(mount, script.asset) + `"></script>` + "\n")
			}
			break
		}
	}
	return tags.String()
}
