// Package iconsets holds the vendored data for every icon set and
// delivery mode rastrillo can scaffold, and renders the app-owned
// internal/icons/icons.go from it.
//
// It is internal on purpose: a set an app did not choose must never
// compile into that app's binary.
//
// Every map here is keyed by LUCIDE slug regardless of set. Lucide's
// names are rastrillo's icon vocabulary (see the design doc); a set with
// different native names carries the translation in its own glyph data,
// so the shipped partials never change when the set does.
package iconsets

import (
	"bytes"
	"fmt"
	"go/format"
	"regexp"
	"sort"
	"strings"
	"text/template"

	"amadan.net/rastrillo/fiesta/v2"
)

// Delivery is how an app's icons reach the browser.
type Delivery string

const (
	// Inline vendors the SVG into the binary: no build step, no second
	// origin, works offline. The default and the recommendation.
	Inline Delivery = "inline"
	// CDN loads the set's stylesheet from a second origin and renders
	// glyph elements that the stylesheet resolves.
	CDN Delivery = "cdn"
	// JS loads the set's script, which renders the glyphs client-side.
	JS Delivery = "js"
)

// Rendered is everything the scaffold needs to write for one choice.
type Rendered struct {
	Source      []byte // internal/icons/icons.go
	AttribName  string // "" when the set's licence needs no file
	Attribution []byte
	Notice      string // printed once by the scaffold; "" for inline
}

// glyph is one icon in one set. For Inline, Body is the SVG's inner
// markup and ViewBox its coordinate system. For CDN and JS, Element is
// the whole element the remote asset resolves.
type glyph struct {
	ViewBox string
	Body    string
	Element string
}

type set struct {
	// credit is emitted as a comment above the generated glyph map. Font
	// Awesome's licence asks that the attribution comments in their
	// distributed files not be removed; transcribing path data into Go
	// drops them as a side effect, so this puts one back where the data
	// actually lives. Empty for a set that asks nothing.
	credit       string
	openTag      string // inline <svg> open tag, minus the viewBox
	glyphs       map[string]glyph
	cdnHref      string
	cdnIntegrity string
	jsSrc        string
	jsIntegrity  string
	jsInit       string
	attribName   string
	attribution  string
}

// Slugs is rastrillo's icon vocabulary: the names the shipped partials
// call, matching the framework's own set in icons.go. Every set answers
// all of them.
//
// These are rastrillo's names, not any vendor's. Five of the twenty-four
// differ from Lucide's canonical names: "kebab" is Lucide's
// ellipsis-vertical, and v1 renamed four others (check-circle,
// alert-triangle, x-circle, help-circle). "menu" is Lucide's own slug;
// Font Awesome is what calls that glyph "bars". docs/site/icons.md says
// the same five. Each set carries its own translation in its glyph data,
// which is why the shipped partials never change when the set does.
//
// Keep this list in step with icons.go's map: a slug a set lacks is an
// icon that vanishes on switching sets, and TestEverySetCoversEverySlug
// fails loudly rather than let that ship.
func Slugs() []string {
	return []string{
		"alert-triangle", "bold", "check", "check-circle", "chevron-down",
		"chevron-left", "heading-2", "heading-3", "help-circle", "image",
		"info", "italic", "kebab", "link", "list", "list-ordered", "menu",
		"monitor", "moon", "plus", "search", "sun", "x", "x-circle",
	}
}

// LucideName is the name lucide.dev publishes one rastrillo slug under.
//
// Read off the vendored Lucide set's own CDN element rather than a
// second table: the class lucide-static's webfont binds to IS the Lucide
// name, so the two cannot drift, and a slug without a Lucide glyph
// answers "" here instead of a stale guess. TestEverySetCoversEverySlug
// fails on such a slug, so an empty answer means the build is broken
// somewhere louder than this. It lets the design system show each
// icon's provenance without a list of names: internal/designsystem
// calls this once per IconSlugs() entry.
func LucideName(slug string) string {
	const marker = `class="icon icon-`
	g, ok := sets["lucide"].glyphs[slug]
	if !ok {
		return ""
	}
	i := strings.Index(g.Element, marker)
	if i < 0 {
		return ""
	}
	rest := g.Element[i+len(marker):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// fiestaGlyphs is the Lucide set: Fiesta's drawing and grid for each
// slug, and the element lucide-static resolves for each Lucide name.
// The drawings are a pinned Fiesta release's, so a slug Fiesta does not
// ship is a broken build, and the panic says which.
func fiestaGlyphs(lucideNames map[string]string) map[string]glyph {
	viewBox := regexp.MustCompile(`viewBox="([^"]*)"`)
	out := map[string]glyph{}
	for slug, name := range lucideNames {
		svg, ok := fiesta.Icon(slug)
		if !ok {
			panic("iconsets: Fiesta ships no icon " + slug)
		}
		_, drawing, _ := strings.Cut(string(svg), ">")
		out[slug] = glyph{
			ViewBox: viewBox.FindStringSubmatch(string(svg))[1],
			Body:    strings.TrimSuffix(drawing, "</svg>"),
			Element: `<i class="icon icon-` + name +
				`" aria-hidden="true"></i>`,
		}
	}
	return out
}

// Names lists the sets an app can choose, sorted.
func Names() []string {
	out := make([]string, 0, len(sets))
	for name := range sets {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Deliveries lists the delivery modes an app can choose, sorted.
func Deliveries() []string { return []string{"cdn", "inline", "js"} }

// Versions are pinned exactly, and every cdnIntegrity/jsIntegrity below
// is a real sha384 computed against that exact published file. Bump a
// version and its hash together or SRI will reject the asset at load
// time, which fails silently as an unstyled page rather than loudly as
// an error. Recompute with:
//
//	curl -sfL <url> | openssl dgst -sha384 -binary | openssl base64 -A
//
// Nothing re-pins these automatically. `go test -tags pins
// ./internal/iconsets/` checks both halves against the network: that
// every pinned URL still hashes to the integrity value beside it, and
// whether a newer release exists. Run it at release time; it is
// build-tagged so the ordinary suite never depends on someone else's
// CDN being up.
//
// Font Awesome here is Font Awesome FREE. Pro is a paid product that
// cannot be vendored or linked on a user's behalf, so Pro-only icons do
// not resolve — an app with a Pro licence wires its own kit through the
// same ui.WithIcons seam instead.
var sets = map[string]set{
	"lucide": {
		// Lucide is a stroked set on a 24x24 grid. No width or height, so
		// the icon sizes from the app's own .icon rule and tracks its text.
		openTag: `<svg class="icon" fill="none" stroke="currentColor" stroke-width="2" ` +
			`stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"`,
		glyphs: fiestaGlyphs(map[string]string{
			"alert-triangle": "triangle-alert",
			"bold":           "bold",
			"check":          "check",
			"check-circle":   "circle-check",
			"chevron-down":   "chevron-down",
			"chevron-left":   "chevron-left",
			"heading-2":      "heading-2",
			"heading-3":      "heading-3",
			"help-circle":    "circle-help",
			"image":          "image",
			"info":           "info",
			"italic":         "italic",
			"kebab":          "ellipsis-vertical",
			"link":           "link",
			"list":           "list",
			"list-ordered":   "list-ordered",
			"menu":           "menu",
			"monitor":        "monitor",
			"moon":           "moon",
			"plus":           "plus",
			"search":         "search",
			"sun":            "sun",
			"x":              "x",
			"x-circle":       "circle-x",
		}),
		// lucide-static's webfont binds via [class^="icon-"], [class*=" icon-"],
		// so "icon icon-search" matches on the second selector and still picks
		// up the app's own .icon sizing rule.
		cdnHref:      "https://cdn.jsdelivr.net/npm/lucide-static@1.33.0/font/lucide.css",
		cdnIntegrity: "sha384-GrjIauatmEPiuUAR2b7VVWFeyg6dBwqgSS0BWaICbpP9P7PisL3b/qpB+nfTbP5I",
		jsSrc:        "https://cdn.jsdelivr.net/npm/lucide@1.33.0/dist/umd/lucide.min.js",
		jsIntegrity:  "sha384-tCQ4YYVYKuOFYH+pnSIPOS3PaT3+5AmX2okMauzDJlLLxkQfJfSwmgpZPceZWs1F",
		jsInit:       "lucide.createIcons();",
	},
	"font-awesome": {
		// Font Awesome is a filled set; most solid icons sit on 512-high
		// viewBoxes of varying width, so ViewBox is per glyph.
		credit: "Font Awesome Free 7.3.1 by @fontawesome - https://fontawesome.com\n" +
			"License - https://fontawesome.com/license/free\n" +
			"(Icons: CC BY 4.0, Fonts: SIL OFL 1.1, Code: MIT)\n" +
			"Copyright 2026 Fonticons, Inc. Please keep this notice.",
		openTag: `<svg class="icon" fill="currentColor" aria-hidden="true"`,
		glyphs:  fontAwesomeGlyphs,

		cdnHref:      "https://cdn.jsdelivr.net/npm/@fortawesome/fontawesome-free@7.3.1/css/all.min.css",
		cdnIntegrity: "sha384-qrALq7+6jBOZIQsNnT6xGkMDru64qD6uTlDra39xrt2SoXl4pO3FX6Roz/RpR/BS",
		jsSrc:        "https://cdn.jsdelivr.net/npm/@fortawesome/fontawesome-free@7.3.1/js/all.min.js",
		jsIntegrity:  "sha384-nUoGK97t7uWSCbMZY3w/oH8v2WJFAsPdz0qtcXgHwyCeTlyvTClTftOOsjZHfdhj",
		attribName:   "ICONS-LICENCE.md",
		attribution: `# Icon licence — Font Awesome Free 7.3.1

The icons in this app's icons package are Font Awesome Free by
Fonticons, Inc. — https://fontawesome.com — used under the Font Awesome
Free License: https://fontawesome.com/license/free

Which licence covers what, per that file:

- Icons (SVG and JS file types): CC BY 4.0
  https://creativecommons.org/licenses/by/4.0/
- Fonts (web and desktop font files): SIL OFL 1.1
- Code: MIT

Which of those you are relying on depends on the delivery mode chosen at
scaffold time: inline vendors SVG path data (icons, CC BY 4.0); cdn loads
the stylesheet and its webfonts (fonts, OFL, plus MIT code); js loads
their script (icons-as-JS and MIT code).

## Why this file exists

Font Awesome's licence says their distributed files carry embedded
attribution comments that are sufficient on their own, and asks that you
not work to remove them. rastrillo does not ship their files: it
transcribes path data into an app-owned Go source file, which drops those
comments as a side effect. This file, and the comment above the glyph map
in the icons package, are that attribution restored — keep both.

Nothing here obliges you to credit Font Awesome in the running app's UI.
Doing so is welcome but is not what the licence asks for.
`,
	},
}

const noticeCDN = `Icons load from a CDN. The app now depends on a second origin it
cannot serve itself: icons will not render offline, the origin must be
allowed by any Content-Security-Policy, and the pinned SRI must be
updated whenever the version is.`

const noticeJS = `Icons render client-side via JavaScript. They will not appear with
JavaScript disabled or before the script runs. The app also depends on
a second origin it cannot serve itself. core.css reserves the icon box
so the page does not shift as they resolve.`

// Render produces the app-owned internal/icons package for one choice.
func Render(name string, d Delivery) (Rendered, error) {
	s, ok := sets[name]
	if !ok {
		return Rendered{}, fmt.Errorf("unknown icon set %q (have %v)", name, Names())
	}
	if d != Inline && d != CDN && d != JS {
		return Rendered{}, fmt.Errorf("unknown icon delivery %q (have %v)", d, Deliveries())
	}

	data := struct {
		Set           string
		Delivery      Delivery
		Inline        bool
		OpenTag       string
		Slugs         []string
		Glyphs        map[string]glyph
		Href          string
		HrefIntegrity string
		Src           string
		SrcIntegrity  string
		Init          string
		Notice        string
		Credit        string
	}{
		Set: name, Delivery: d, Inline: d == Inline,
		OpenTag: s.openTag, Slugs: Slugs(), Glyphs: s.glyphs,
		Credit: s.credit,
	}
	switch d {
	case CDN:
		data.Href, data.HrefIntegrity, data.Notice = s.cdnHref, s.cdnIntegrity, noticeCDN
	case JS:
		data.Src, data.SrcIntegrity, data.Init, data.Notice = s.jsSrc, s.jsIntegrity, s.jsInit, noticeJS
	}

	var buf bytes.Buffer
	if err := sourceTmpl.Execute(&buf, data); err != nil {
		return Rendered{}, err
	}
	// gofmt the result: this is source written into someone's repository,
	// so it should arrive formatted the way they would have written it.
	// format.Source also parses, which turns a malformed template into a
	// loud error here rather than a broken package in a scaffolded app.
	src, err := format.Source(buf.Bytes())
	if err != nil {
		return Rendered{}, fmt.Errorf("rendered icons.go for %s/%s does not parse: %w", name, d, err)
	}
	out := Rendered{Source: src, Notice: data.Notice}
	if s.attribName != "" {
		out.AttribName, out.Attribution = s.attribName, []byte(s.attribution)
	}
	return out, nil
}

// sourceTmpl renders Go source, so it is text/template: html/template
// would escape the very markup it is trying to emit.
//
// The helpers are registered before Parse because text/template resolves
// function names at parse time — a FuncMap added afterwards is too late.
// bt emits a backtick, which a Go raw string literal cannot contain.
var sourceTmpl = template.Must(template.New("icons.go").Funcs(template.FuncMap{
	// comment turns the delivery notice into a Go comment block, so the
	// tradeoff is recorded in the generated source rather than only
	// printed once at scaffold time and forgotten.
	"comment": func(s string) string {
		var b strings.Builder
		for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
			b.WriteString("// " + line + "\n")
		}
		return strings.TrimRight(b.String(), "\n")
	},
	"bt": func() string { return "`" },
}).Parse(`//rastrillo:data a table of SVG strings, one per icon

// Package icons is this app's icon set, from rastrillo new
// --icons={{.Set}} --icon-delivery={{.Delivery}}, and the app's to edit.
// Keys are Lucide slugs whatever the set: rastrillo's icon vocabulary.
{{- if not .Inline}}
//
// TRADEOFF, chosen at scaffold time:
{{comment .Notice}}
{{- end}}
package icons

import "html/template"

{{if .Credit}}{{comment .Credit}}
{{end}}var icons = map[string]template.HTML{
{{- range .Slugs}}{{$g := index $.Glyphs .}}
	{{printf "%q" .}}: {{bt}}{{if $.Inline}}{{$.OpenTag}} viewBox="{{$g.ViewBox}}">{{$g.Body}}</svg>{{else}}{{$g.Element}}{{end}}{{bt}},
{{- end}}
}

// Icon renders one icon, aria-hidden beside its visible label: a control
// whose only label is an icon needs an aria-label. An unknown slug
// renders nothing, which rastrillo generate --check catches.
func Icon(slug string) template.HTML { return icons[slug] }

// Assets is the <head> markup this delivery needs. Call it even when it
// is empty, so changing the delivery later needs no template edit.
{{if .Inline -}}
func Assets() template.HTML { return "" }
{{- else if .Href -}}
func Assets() template.HTML {
	return {{bt}}<link rel="stylesheet" href="{{.Href}}" integrity="{{.HrefIntegrity}}" crossorigin="anonymous" referrerpolicy="no-referrer">{{bt}}
}
{{- else -}}
func Assets() template.HTML {
	return {{bt}}<script src="{{.Src}}" integrity="{{.SrcIntegrity}}" crossorigin="anonymous" referrerpolicy="no-referrer" defer></script>{{if .Init}}<script>window.addEventListener("DOMContentLoaded", function () { {{.Init}} });</script>{{end}}{{bt}}
}
{{- end}}
`))
