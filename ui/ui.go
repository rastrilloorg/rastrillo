// Package ui is rastrillo's server-shape component library: a small
// starter set of List-screen html/template partials, a design-token
// stylesheet, and the template helpers they need — vendored the same way
// icons.go vendors Lucide, so an app pulls in a working component with an
// import and a ParseFS call, not a hand-copy.
//
// It is a component library, not a screen generator. Nothing here
// generates a screen, decides a route, or owns rendering. An app builds
// its own template tree and calls these partials by name:
//
//	tmpl := template.Must(template.New("").Funcs(ui.Funcs()).
//	        ParseFS(ui.Templates(), "*.html"))
//
// An app that scaffolded its own icon set points both icon seams at it:
//
//	tmpl := template.Must(template.New("").
//	        Funcs(ui.Funcs(ui.WithIcons(icons.Icon, icons.Assets))).
//	        ParseFS(ui.Templates(), "*.html"))
//
// {{iconAssets}} goes in the layout's <head>. It renders empty for the
// vendored-inline default, so it is safe to call unconditionally.
//
//	tmpl = template.Must(tmpl.ParseFS(appTemplateFS, "templates/*.html"))
//
// The partial set spans list screens plus the display, form and route
// families — see ui_test.go's TestAllPartialsAreDefined for the current,
// authoritative name list and count; this comment intentionally does not
// repeat a number that would go stale the next time one lands. Each
// partial takes exactly one data value; build it inline with dict (see
// Funcs). Each partial's own file carries its data contract in a
// template comment above the {{define}}.
//
// Three container elements the partials assume but do not emit, because
// they belong to the app's own page markup:
//
//	<div rst-page>   — the centred content column every screen sits in
//	<div rst-list>   — the card wrapping a list-bar and a run of rows
//	<form rst-form>  — the column a run of fields and a form-foot sit in
//
// rst-list and rst-card have no padding by design: they hold rows, and
// each row pads itself. Anything that is not a row — a form, prose, a
// strip of links — goes in rst-box, the padded section card, never
// straight into a list card (the tell is text flush against the border).
// rst-form draws nothing on its own; it sits inside a rst-box or on the
// bare page. Screens stack vertically: page-header, then section-header +
// card, repeated. Do not put a heading, a paragraph and a button side by
// side in a flex row; a notice with a call to action is a callout whose
// body ends in a link, or rst-box-head (h2 + one compact button) over a
// rst-box. The horizontal idioms are the ones core.css ships:
// rst-box-head, rst-field-row, rst-lbar, rst-lrow cells, rst-seg-tabs.
//
// Styling comes from Fiesta's stylesheets (fiesta.rastrillo.org, at
// the version go.mod pins), which rastrillo new writes once into a new
// app's static/: core.css and extras.css, the structure — layout,
// spacing, type scale, components — a file per shell, data.css, and a
// theme (see ThemeCSS), the colour, type family and shape they paint
// with. rastrillo.Serve never serves them: once scaffolded they are
// app-owned static files to edit in place. rastrillo.js, the
// fragment shim behind data-poll, Fiesta's fiesta.js and busy.js, the
// busy rule, ship the same way, landing beside it. None replaces a
// native idiom — every "no JavaScript" idiom above still works with
// scripts disabled; they exist only for the work a native idiom cannot
// do. Two kinds: work that finishes after the response has already been
// sent, such as a background job's progress (rastrillo.js), and light
// dismiss for the menus (fiesta.js) — closing an open dropdown on an
// outside click or on Escape, which native <details> has no way to
// express. Without them the menus still open, still close on a second
// click of their own summary, and still keep one open at a time through
// the <details name> group.
//
// Errors follow ordinary html/template semantics (nothing is
// special-cased). With dict-built map data a key the caller forgot to set
// does not fail at Execute; the partials guard every optional field, so a
// missing key renders nothing. That guarding is what makes a key optional
// for a MAP: a struct caller must carry every field the partial names,
// optional ones included, because html/template treats a field a struct
// does not have as an Execute error rather than an empty value. MenuGroup
// is the one exception, read through the menuGroup func precisely so
// adding it did not break existing struct callers. A caller who wants
// missing-field detection gets it by passing a Go struct instead of a
// dict-built map — and takes on keeping that struct in step with the
// partial.
//
// # Markup idioms
//
// Not every reusable shape can be a partial: a section box or a grid row
// wraps a caller-chosen, arbitrary body, and a Go template partial can
// only wrap data it already knows the shape of. For these, core.css
// ships the vocabulary and this doc shows the markup; the app writes
// the HTML itself. The canonical, exercised versions of every
// sample below are returned by Styleguide, rendered by
// TestStyleguideSamplesRender — copy from there, not from here, if the
// two ever disagree.
//
// box — the section card. Its heading is a sibling before the card, not
// inside it:
//
//	<div rst-box-head><h2>Payout</h2><a rst-btn href="/payout/edit">Edit</a></div>
//	<section rst-box><p>…</p><div rst-box-foot>Last updated 2 hours ago</div></section>
//
// list grid — the real data-table vocabulary. It is a layout grid of
// divs on purpose, not a <table>: the columns come from one --rst-cols
// custom property on the card, and CSS grid over real table markup means
// display: grid on the table and its rows, which throws away the table
// semantics the conversion would be for. Reach for a <table> when the
// content is a data table you want announced as one; this is for list
// screens whose rows are links. The card sets its columns once: give it
// a class and set the --rst-cols custom property in your stylesheet
// (trailing var(--rst-col-menu) reserved for a kebab), never in a style
// attribute, which the default CSP blocks. Rows only choose cells. A
// head row carries rst-lrow="head"; a data row's identity cell is
// rst-nm, a column hidden below 800px is rst-m-hide, and the per-row
// overflow menu is the row-menu partial:
//
//	<div rst-card class="orders">
//	  <div rst-lrow="head"><span>Order</span><span class="rst-m-hide">Status</span><span></span></div>
//	  <div rst-lrow>
//	    <a class="rst-nm" href="/orders/AB3PX">Grace Hopper<small>AB3PX · grace@example.com</small></a>
//	    <span class="rst-m-hide rst-cell-mut">Paid</span>
//	    {{template "row-menu" dict "Name" "Grace Hopper" "Items" (list (dict "Label" "View" "Href" "/orders/AB3PX") (dict "Label" "Refund order…" "Href" "/orders/AB3PX/refund" "Danger" true))}}
//	  </div>
//	</div>
//
//	.orders { --rst-cols: 2fr 110px var(--rst-col-menu); }
//
// A row with a primary link is clickable across its whole width: the
// identity link's ::after covers the row, and every other link, button,
// summary, label and form control in it sits above that overlay. A row
// with no link gets neither, so it never looks clickable. Give each row
// one identity link.
//
// dropdown — the details/summary menu vocabulary behind header overflow
// menus and a list-bar's Filter/Sort controls. Only one menu is open at
// a time, and that is the native <details name> attribute rather than
// JavaScript: every dropdown, row-menu and locale menu the library emits
// defaults to the group "rst-menus", so opening a row's kebab closes the
// account menu in the header without a line of script. The dropdown,
// locale-menu and bulk-bar partials all take a MenuGroup key to carve a
// menu into a group of its own.
//
// A nested rst-menu-group MUST use a different name from the menu around
// it. <details name> exclusivity is document-wide, not sibling-scoped,
// so a submenu sharing its parent's group closes that parent the instant
// it opens — the submenu flashes and the whole menu vanishes.
//
// The toggle-block stays out of the group on purpose: it is not a menu.
// So does the Menu button of the topbar and console on a phone: the
// account menu opens inside it, and in the same group opening the
// account menu would close it.
//
// rst-caret is the disclosure arrow that flips on [open]:
//
//	<details rst-dropdown name="rst-menus">
//	  <summary>Filter<span rst-caret aria-hidden="true">{{icon "chevron-down"}}</span><span class="rst-sr-only">Filter orders: Paid</span></summary>
//	  <div rst-dropdown-menu>
//	    <a aria-current="true" href="/orders?status=paid">Paid</a>
//	    <details rst-menu-group name="rst-menus-price" open><summary>Price</summary><div><a href="/orders?price=free">Free</a></div></details>
//	  </div>
//	</details>
//
// ftok — an applied filter as a removable chip. The × is a plain link to
// the unfiltered URL, so removing a filter is ordinary navigation, no
// JavaScript:
//
//	<span rst-ftok><span rst-ftok-k>Paid</span><a href="/orders" aria-label="Remove filter Paid">✕</a></span>
//
// toggle-block — a bordered card whose head is a switch and whose body
// reveals only while that switch is on, via :has() — zero JavaScript.
// The switch is authoritative: a submit handler treats an unchecked
// switch as off no matter what the (still-POSTed, still-visible-in-the-
// DOM) revealed fields carry. The reveal is a display convenience, never
// a second source of truth:
//
//	<div rst-tblock>
//	  <label rst-tblock-head><input type="checkbox" name="notify" checked>
//	    <span rst-switch-track aria-hidden="true"></span>
//	    <span><span rst-tblock-title>Email notifications</span><span rst-tblock-desc>Sent for every reply.</span></span>
//	  </label>
//	  <div rst-tblock-body>…</div>
//	</div>
//
// modal route — a modal is its own URL, not client state. The response
// renders the page a Close click returns to, wrapped in an inert
// backdrop (rst-backdrop, marked inert so a keyboard or screen-reader
// user cannot reach it while the panel is open), then the overlay and
// panel on top. Closing is a plain link back to that same URL — never
// JavaScript, so there is nothing to wire up and nothing that can get
// out of sync with the page underneath.
//
// The panel is a <dialog open>. A rendered-open, non-modal dialog is
// exactly what a modal-as-a-URL already was: the server sends the page
// with the dialog open and nothing ever calls showModal(), so the idiom
// keeps its zero-JS promise while the panel gains the element's dialog
// role. Because nothing enters the top layer, ::backdrop never paints —
// the rst-modal-overlay div is still the scrim, as it always was.
//
// The dialog role needs a name like any other: aria-labelledby points at
// the panel's own heading, which is already the text saying what the
// modal is — so the name comes from the page's own language rather than
// a string this library would have to translate. A dialog with no
// accessible name fails axe's aria-dialog-name and is announced as
// "dialog" and nothing else:
//
//	<div rst-backdrop inert>…the page a Close click returns to…</div>
//	<div rst-modal-overlay>
//	  <dialog rst-modal-panel open aria-labelledby="modal-title">
//	    <nav><a href="/settings/profile" aria-current="page">Profile</a><a href="/settings/billing">Billing</a></nav>
//	    <section><a rst-modal-close href="/settings" aria-label="Close settings">✕</a><h2 id="modal-title">Profile</h2>…</section>
//	  </dialog>
//	</div>
//
// help — a bordered "?" icon-link to a help article, opening in a new
// tab. Its CSS tooltip (rst-tip, driven by the data-tip attribute) is
// decoration a sighted pointer user sees on hover or focus; it is never
// the accessible name, so the link carries its own full-sentence
// aria-label regardless:
//
//	<a rst-help rst-tip href="/help/orders" target="_blank" rel="noopener" aria-label="Help: orders" data-tip="About orders">{{icon "help-circle"}}</a>
//
// selbox — the selection checkbox a list row wears in select mode. Its
// label restates the row's own identity rather than a bare "checkbox 3
// of 12", the same disambiguation list-row-action's ActionAria and
// row-menu's per-row aria-label already use:
//
//	<label rst-selbox><input type="checkbox" aria-label="Select order AB3PX"></label>
//
// shell — the page frame's own chrome. rst-shell-topbar wraps a
// rst-shell-bar holding rst-shell-brand, rst-shell-nav and
// rst-shell-account, the account card, and below the page
// rst-shell-foot; rst-shell-sidebar wraps a rst-shell-rail of
// rst-shell-group-labelled nav beside rst-shell-main; rst-shell-console
// is both at once. Below 800px each shows a URL in one of two ways,
// named by the page's view block: the index (="index"), where the nav
// is the whole page under its rst-shell-title, and a content page
// (="page", the default). Every page has one header row: rst-shell-up,
// the link to the page's up block labelled by its upLabel block, then
// the app's name, then the avatar that opens the account card, which
// holds the person, the scheme control and the language. No
// JavaScript; shell.js adds a slide, history reuse and focus return.
// rst-stage has no chrome at all: one card over a rst-stage-scene
// backdrop, for a screen that stands alone. All five carry rst-skip,
// the skip link. The canonical markup is Styleguide's "shell-topbar"
// and "shell-sidebar"; an app rarely writes any of it by hand: Layout
// ships the five shells, and rastrillo new writes one as layout.html.
package ui

import (
	"embed"
	"io/fs"

	"amadan.net/rastrillo/fiesta/v2"
)

//go:embed partials/*.html
var partialsFS embed.FS

//go:embed layouts/*.html
var layoutsFS embed.FS

//go:embed rastrillo.js
var shimJS []byte

//go:embed live.js
var liveJS []byte

// Templates returns the embedded partials rooted at partials/, so every
// caller parses "*.html" regardless of this package's own source-tree
// layout:
//
//	tmpl := template.Must(template.New("").Funcs(ui.Funcs()).
//	        ParseFS(ui.Templates(), "*.html"))
func Templates() fs.FS {
	sub, err := fs.Sub(partialsFS, "partials")
	if err != nil {
		panic(err) // partials/ is embedded above; this cannot fail
	}
	return sub
}

// fiestaScript returns one of the scripts Fiesta ships. Every name
// passed here is one the pinned Fiesta lists, so a miss is a broken pin
// rather than a condition to report: the panic says which file.
func fiestaScript(name string) []byte {
	script, ok := fiesta.Script(name)
	if !ok {
		panic("ui: Fiesta " + fiesta.Version + " ships no " + name)
	}
	return script
}

// CoreCSS returns Fiesta's core.css: the tokens and the components
// every page has, for rastrillo new's scaffold step to write into a new
// app's static directory. The stylesheet is delivered once, at
// scaffold time, and is app-owned from then on.
//
// It is structure only. Colour and the type family live in a theme file
// beside it — see ThemeCSS.
func CoreCSS() []byte { return fiesta.CoreCSS() }

// ExtrasCSS returns Fiesta's extras.css, the components fewer pages
// use (menus, pickers, the modal), delivered like CoreCSS. A page's
// slice of core.css carries the rules of it the page shows.
func ExtrasCSS() []byte { return fiesta.ExtrasCSS() }

// ThemeNames returns Fiesta's theme names, day first: it is the default
// and the reference theme, the one every other theme's token set is
// checked against.
//
//	day     the everyday default: an ordinary blue on white and grey
//	plain   the skeleton: greyscale, system type, almost no shape
//	signal  graphite and one live cobalt; milled corners, dense shadows
//
// The returned slice is a copy, so a caller sorting or truncating it
// cannot reorder the library's own list.
func ThemeNames() []string { return fiesta.ThemeNames() }

// ThemeCSS returns one of Fiesta's themes — the colour, type-family and
// shape tokens core.css paints its components with — reporting
// false for a name that is not shipped. rastrillo new writes the chosen
// theme once as static/theme.css, beside core.css and on exactly the
// same terms: app-owned from then on, and swappable for a hand-written
// one without touching the structural stylesheet.
//
// A theme file is one :root block. Every colour is declared once as
// light-dark(<light>, <dark>) under color-scheme: light dark, and the two
// rules at the bottom — :root[data-theme="light"] and
// :root[data-theme="dark"], each setting nothing but color-scheme — are
// the theme's half of the switch: changing color-scheme re-resolves
// every light-dark() in the file at once, in both directions. The other
// half ships with the shells: the scheme-menu partial posts Light, Dark
// or System to rastrillo.SchemeSwitchPath, the cookie it writes is what
// every layout renders as data-theme on <html> (Localized.Scheme), and
// fiesta.js applies a choice in place when scripts run, and rastrillo.js
// writes the cookie. No attribute
// is System, the OS deciding. Radii and shadows live here too, so a
// theme can change how an app feels and not only what colour it is.
func ThemeCSS(name string) ([]byte, bool) { return fiesta.ThemeCSS(name) }

// ShimJS returns rastrillo.js's raw bytes — the fragment shim — for
// rastrillo new's scaffold step to write into a new app's static
// directory beside core.css. Like the stylesheet, it is delivered
// once and app-owned from then on. The file's own header comment is
// its contract; TestShimContract holds the two honest.
func ShimJS() []byte { return shimJS }

// LiveJS returns live.js, the live pages script: one change stream per
// page, and region swaps that keep to the order fetches started in,
// leave a region being edited alone, and keep focus off <body>. Inert
// on a page without the rastrillo-live meta or a data-live region.
// Delivered once, like ShimJS, and app-owned from then on; its header
// comment is its contract.
func LiveJS() []byte { return liveJS }

// BusyJS returns Fiesta's busy.js — the busy rule: a POST's button shows a
// spinner at once, for at least 650ms; a GET's only if it takes over 500ms.
// Either way the form refuses a second submit, and Back hands it back.
// Delivered once by rastrillo new, like ShimJS, and app-owned from then
// on. Linking it is the whole opt-in; the file's own header comment is
// its contract.
func BusyJS() []byte { return fiestaScript("busy.js") }

// LightJS returns Fiesta's light.js: the light the depth styles read.
// The shadows' light comes from the hour; the button under the pointer
// catches a sheen, and a card's rim brightens near it. Delivered once by
// rastrillo new, like BusyJS, and app-owned from then on; delete it and
// its tag, and the page is the static depth design. Its header comment
// is its contract.
func LightJS() []byte { return fiestaScript("light.js") }

// AnchorJS returns Fiesta's anchor.js, which keeps a dropdown's menu on
// the screen in a browser without CSS anchor positioning and does
// nothing in one with it. Delivered once by rastrillo new, like ShimJS,
// and app-owned from then on; an app deletes it, and its tag, once every
// browser it supports has the feature.
func AnchorJS() []byte { return fiestaScript("anchor.js") }

// SelectJS returns Fiesta's select.js — field-select's searchable
// enhancement, on exactly the same terms as ShimJS: delivered once by
// rastrillo new, app-owned from then on, inert until a <select> opts in
// with data-rst-select. An app that never renders a select past ten
// options can delete it and the script tag; nothing else changes.
func SelectJS() []byte { return fiestaScript("select.js") }

// DatetimeJS returns Fiesta's datetime.js — the date fields'
// natural-language combobox, on exactly the same terms as ShimJS and
// SelectJS: delivered once by rastrillo new, app-owned from then on,
// inert until an input opts in with data-rst-date or data-rst-time,
// which field-date, field-time, field-datetime and field-daterange emit
// unless the caller passes Plain.
//
// It holds no month or weekday names: those come from Intl in the
// page's own language. The words it matches on ("tomorrow", "next",
// "in") ride out on data-rst-date-words from the request's catalog.
// Words and labels come from the field's attributes, then Fiesta's
// table if the page loads one, then the English built into the script.
func DatetimeJS() []byte { return fiestaScript("datetime.js") }

// CalendarJS returns Fiesta's calendar.js — the month grid the date
// fields open when their calendar button is pressed, on the same terms
// as the others: delivered once by rastrillo new, app-owned from then
// on, and inert until datetime.js asks it for a panel.
//
// The seam between them is one function, window.fiestaCalendar, which
// this file publishes and datetime.js looks up at enhance time. An app
// that ships datetime.js without this one still gets a working field:
// the calendar button falls back to the browser's own picker.
func CalendarJS() []byte { return fiestaScript("calendar.js") }

// ShellJS returns Fiesta's shell.js: the topbar, sidebar and console
// shells' phone navigation. It types the slide between pages, makes the
// up link reuse history when it can prove what is behind it, and returns
// focus to the section the reader left. Delivered once by rastrillo new
// like ShimJS and app-owned from then on. Only those three layouts link
// it, and it is optional there: without it the index and the up link
// are ordinary pages and links.
func ShellJS() []byte { return fiestaScript("shell.js") }

// ShellNames returns the kinds ShellCSS answers. It returns a copy.
func ShellNames() []string { return fiesta.ShellNames() }

// ShellCSS returns Fiesta's stylesheet for one shell, written as
// static/shell-<kind>.css: its frame, the shared parts and the phone's
// slide. A page in that shell links it in its core.css slice, or whole
// after the theme without Assets. It reports false for any other name.
func ShellCSS(kind string) ([]byte, bool) { return fiesta.ShellCSS(kind) }

// layoutNames lists the shipped shells, column first: it is the plain
// centred page every scaffolded app starts on, the three chrome shells
// are the ones an app opts into, and stage is the one-card page a
// sign-in screen sits in. The slice matches the files in layouts/
// exactly — adding a shell means adding both.
var layoutNames = []string{"column", "topbar", "sidebar", "console", "stage"}

// LayoutNames returns the shipped shell names, column first. The
// returned slice is a copy, so a caller sorting or truncating it cannot
// reorder the library's own list.
func LayoutNames() []string { return append([]string(nil), layoutNames...) }

// Layout returns one shell's raw template text — a complete
// layout.html defining "layout" — reporting false for a name that is
// not shipped. rastrillo new writes the chosen shell once as
// templates/layout.html, on the same terms as core.css and the theme:
// app-owned from the moment it lands.
//
// A shell is a page frame with holes in it. It executes
// {{template "content" .}} for the page's own body, and every piece of
// chrome around that is a block with a working default a page overrides
// by redefining it: title, lang, dir and head in all five, locale in
// all but stage, plus brand, nav and account in the three chrome
// shells, and foot in topbar and console. stage has backdrop — the
// picture behind its card — and foot instead of chrome; its foot is
// the whole element, not the inside of one.
//
// lang and dir default to the localizer's identity and direction, and
// locale to the switcher over the data's Locales and Return, so the
// shells need ui's partials parsed beside them. No block reads a field
// off the data with .Field, which is an Execute error on a struct
// without it: the localizer comes through localizer and the two keys
// through opt, so a shell renders whether a handler passes a struct, a
// dict-built map, or nil, and without a localizer it says lang="en"
// dir="ltr" as it always did.
//
// console is the fourth: a bar across the top AND a rail down the
// side, which is what most admin consoles are and what neither topbar
// nor sidebar could do alone. Its account block is topbar's shape (the
// dropdown's menu body, not the whole control), so a screen moves
// between those two with no edit at all.
func Layout(name string) ([]byte, bool) {
	b, err := fs.ReadFile(layoutsFS, "layouts/"+name+".html")
	return b, err == nil
}
