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
		glyphs: map[string]glyph{
			"alert-triangle": {ViewBox: "0 0 512 512", Body: `<path fill="currentColor" d="M256 0c14.7 0 28.2 8.1 35.2 21l216 400c6.7 12.4 6.4 27.4-.8 39.5S486.1 480 472 480L40 480c-14.1 0-27.2-7.4-34.4-19.5s-7.5-27.1-.8-39.5l216-400c7-12.9 20.5-21 35.2-21zm0 352a32 32 0 1 0 0 64 32 32 0 1 0 0-64zm0-192c-18.2 0-32.7 15.5-31.4 33.7l7.4 104c.9 12.5 11.4 22.3 23.9 22.3 12.6 0 23-9.7 23.9-22.3l7.4-104c1.3-18.2-13.1-33.7-31.4-33.7z"/>`, Element: `<i class="icon fa-solid fa-triangle-exclamation" aria-hidden="true"></i>`},
			"bold":           {ViewBox: "0 0 384 512", Body: `<path fill="currentColor" d="M32 32C14.3 32 0 46.3 0 64S14.3 96 32 96l32 0 0 320-32 0c-17.7 0-32 14.3-32 32s14.3 32 32 32l224 0c70.7 0 128-57.3 128-128 0-46.5-24.8-87.3-62-109.7 18.7-22.3 30-51 30-82.3 0-70.7-57.3-128-128-128L32 32zM288 160c0 35.3-28.7 64-64 64l-96 0 0-128 96 0c35.3 0 64 28.7 64 64zM128 416l0-128 128 0c35.3 0 64 28.7 64 64s-28.7 64-64 64l-128 0z"/>`, Element: `<i class="icon fa-solid fa-bold" aria-hidden="true"></i>`},
			"check":          {ViewBox: "0 0 448 512", Body: `<path d="M434.8 70.1c14.3 10.4 17.5 30.4 7.1 44.7l-256 352c-5.5 7.6-14 12.3-23.4 13.1s-18.5-2.7-25.1-9.3l-128-128c-12.5-12.5-12.5-32.8 0-45.3s32.8-12.5 45.3 0l101.5 101.5 234-321.7c10.4-14.3 30.4-17.5 44.7-7.1z"/>`, Element: `<i class="icon fa-solid fa-check" aria-hidden="true"></i>`},
			"check-circle":   {ViewBox: "0 0 512 512", Body: `<path fill="currentColor" d="M256 512a256 256 0 1 1 0-512 256 256 0 1 1 0 512zM374 145.7c-10.7-7.8-25.7-5.4-33.5 5.3L221.1 315.2 169 263.1c-9.4-9.4-24.6-9.4-33.9 0s-9.4 24.6 0 33.9l72 72c5 5 11.8 7.5 18.8 7s13.4-4.1 17.5-9.8L379.3 179.2c7.8-10.7 5.4-25.7-5.3-33.5z"/>`, Element: `<i class="icon fa-solid fa-circle-check" aria-hidden="true"></i>`},
			"chevron-down":   {ViewBox: "0 0 448 512", Body: `<path d="M201.4 406.6c12.5 12.5 32.8 12.5 45.3 0l192-192c12.5-12.5 12.5-32.8 0-45.3s-32.8-12.5-45.3 0L224 338.7 54.6 169.4c-12.5-12.5-32.8-12.5-45.3 0s-12.5 32.8 0 45.3l192 192z"/>`, Element: `<i class="icon fa-solid fa-chevron-down" aria-hidden="true"></i>`},
			"chevron-left":   {ViewBox: "0 0 320 512", Body: `<path fill="currentColor" d="M9.4 233.4c-12.5 12.5-12.5 32.8 0 45.3l192 192c12.5 12.5 32.8 12.5 45.3 0s12.5-32.8 0-45.3L77.3 256 246.6 86.6c12.5-12.5 12.5-32.8 0-45.3s-32.8-12.5-45.3 0l-192 192z"/>`, Element: `<i class="icon fa-solid fa-chevron-left" aria-hidden="true"></i>`},
			"heading-2":      {ViewBox: "0 0 448 512", Body: `<path fill="currentColor" d="M0 64C0 46.3 14.3 32 32 32l96 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-16 0 0 112 224 0 0-112-16 0c-17.7 0-32-14.3-32-32s14.3-32 32-32l96 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-16 0 0 320 16 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-96 0c-17.7 0-32-14.3-32-32s14.3-32 32-32l16 0 0-144-224 0 0 144 16 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-96 0c-17.7 0-32-14.3-32-32s14.3-32 32-32l16 0 0-320-16 0C14.3 96 0 81.7 0 64z"/>`, Element: `<i class="icon fa-solid fa-heading" aria-hidden="true"></i>`},
			"heading-3":      {ViewBox: "0 0 448 512", Body: `<path fill="currentColor" d="M0 64C0 46.3 14.3 32 32 32l96 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-16 0 0 112 224 0 0-112-16 0c-17.7 0-32-14.3-32-32s14.3-32 32-32l96 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-16 0 0 320 16 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-96 0c-17.7 0-32-14.3-32-32s14.3-32 32-32l16 0 0-144-224 0 0 144 16 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-96 0c-17.7 0-32-14.3-32-32s14.3-32 32-32l16 0 0-320-16 0C14.3 96 0 81.7 0 64z"/>`, Element: `<i class="icon fa-solid fa-heading" aria-hidden="true"></i>`},
			"help-circle":    {ViewBox: "0 0 512 512", Body: `<path fill="currentColor" d="M256 512a256 256 0 1 0 0-512 256 256 0 1 0 0 512zm0-336c-17.7 0-32 14.3-32 32 0 13.3-10.7 24-24 24s-24-10.7-24-24c0-44.2 35.8-80 80-80s80 35.8 80 80c0 47.2-36 67.2-56 74.5l0 3.8c0 13.3-10.7 24-24 24s-24-10.7-24-24l0-8.1c0-20.5 14.8-35.2 30.1-40.2 6.4-2.1 13.2-5.5 18.2-10.3 4.3-4.2 7.7-10 7.7-19.6 0-17.7-14.3-32-32-32zM224 368a32 32 0 1 1 64 0 32 32 0 1 1 -64 0z"/>`, Element: `<i class="icon fa-solid fa-circle-question" aria-hidden="true"></i>`},
			"image":          {ViewBox: "0 0 512 512", Body: `<path fill="currentColor" d="M0 96C0 60.7 28.7 32 64 32l384 0c35.3 0 64 28.7 64 64l0 320c0 35.3-28.7 64-64 64L64 480c-35.3 0-64-28.7-64-64L0 96zM323.8 202.5c-4.5-6.6-11.9-10.5-19.8-10.5s-15.4 3.9-19.8 10.5l-87 127.6L170.7 297c-4.6-5.7-11.5-9-18.7-9s-14.2 3.3-18.7 9l-64 80c-5.8 7.2-6.9 17.1-2.9 25.4s12.4 13.6 21.6 13.6l96 0 32 0 208 0c8.9 0 17.1-4.9 21.2-12.8s3.6-17.4-1.4-24.7l-120-176zM112 192a48 48 0 1 0 0-96 48 48 0 1 0 0 96z"/>`, Element: `<i class="icon fa-solid fa-image" aria-hidden="true"></i>`},
			"info":           {ViewBox: "0 0 512 512", Body: `<path fill="currentColor" d="M256 512a256 256 0 1 0 0-512 256 256 0 1 0 0 512zM224 160a32 32 0 1 1 64 0 32 32 0 1 1 -64 0zm-8 64l48 0c13.3 0 24 10.7 24 24l0 88 8 0c13.3 0 24 10.7 24 24s-10.7 24-24 24l-80 0c-13.3 0-24-10.7-24-24s10.7-24 24-24l24 0 0-64-24 0c-13.3 0-24-10.7-24-24s10.7-24 24-24z"/>`, Element: `<i class="icon fa-solid fa-circle-info" aria-hidden="true"></i>`},
			"italic":         {ViewBox: "0 0 384 512", Body: `<path fill="currentColor" d="M128 64c0-17.7 14.3-32 32-32l192 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-58.7 0-133.3 320 64 0c17.7 0 32 14.3 32 32s-14.3 32-32 32L32 480c-17.7 0-32-14.3-32-32s14.3-32 32-32l58.7 0 133.3-320-64 0c-17.7 0-32-14.3-32-32z"/>`, Element: `<i class="icon fa-solid fa-italic" aria-hidden="true"></i>`},
			"kebab":          {ViewBox: "0 0 128 512", Body: `<path fill="currentColor" d="M64 144a56 56 0 1 1 0-112 56 56 0 1 1 0 112zm0 224c30.9 0 56 25.1 56 56s-25.1 56-56 56-56-25.1-56-56 25.1-56 56-56zm56-112c0 30.9-25.1 56-56 56s-56-25.1-56-56 25.1-56 56-56 56 25.1 56 56z"/>`, Element: `<i class="icon fa-solid fa-ellipsis-vertical" aria-hidden="true"></i>`},
			"link":           {ViewBox: "0 0 576 512", Body: `<path fill="currentColor" d="M419.5 96c-16.6 0-32.7 4.5-46.8 12.7-15.8-16-34.2-29.4-54.5-39.5 28.2-24 64.1-37.2 101.3-37.2 86.4 0 156.5 70 156.5 156.5 0 41.5-16.5 81.3-45.8 110.6l-71.1 71.1c-29.3 29.3-69.1 45.8-110.6 45.8-86.4 0-156.5-70-156.5-156.5 0-1.5 0-3 .1-4.5 .5-17.7 15.2-31.6 32.9-31.1s31.6 15.2 31.1 32.9c0 .9 0 1.8 0 2.6 0 51.1 41.4 92.5 92.5 92.5 24.5 0 48-9.7 65.4-27.1l71.1-71.1c17.3-17.3 27.1-40.9 27.1-65.4 0-51.1-41.4-92.5-92.5-92.5zM275.2 173.3c-1.9-.8-3.8-1.9-5.5-3.1-12.6-6.5-27-10.2-42.1-10.2-24.5 0-48 9.7-65.4 27.1L91.1 258.2c-17.3 17.3-27.1 40.9-27.1 65.4 0 51.1 41.4 92.5 92.5 92.5 16.5 0 32.6-4.4 46.7-12.6 15.8 16 34.2 29.4 54.6 39.5-28.2 23.9-64 37.2-101.3 37.2-86.4 0-156.5-70-156.5-156.5 0-41.5 16.5-81.3 45.8-110.6l71.1-71.1c29.3-29.3 69.1-45.8 110.6-45.8 86.6 0 156.5 70.6 156.5 156.9 0 1.3 0 2.6 0 3.9-.4 17.7-15.1 31.6-32.8 31.2s-31.6-15.1-31.2-32.8c0-.8 0-1.5 0-2.3 0-33.7-18-63.3-44.8-79.6z"/>`, Element: `<i class="icon fa-solid fa-link" aria-hidden="true"></i>`},
			"list":           {ViewBox: "0 0 512 512", Body: `<path fill="currentColor" d="M48 144a48 48 0 1 0 0-96 48 48 0 1 0 0 96zM192 64c-17.7 0-32 14.3-32 32s14.3 32 32 32l288 0c17.7 0 32-14.3 32-32s-14.3-32-32-32L192 64zm0 160c-17.7 0-32 14.3-32 32s14.3 32 32 32l288 0c17.7 0 32-14.3 32-32s-14.3-32-32-32l-288 0zm0 160c-17.7 0-32 14.3-32 32s14.3 32 32 32l288 0c17.7 0 32-14.3 32-32s-14.3-32-32-32l-288 0zM48 464a48 48 0 1 0 0-96 48 48 0 1 0 0 96zM96 256a48 48 0 1 0 -96 0 48 48 0 1 0 96 0z"/>`, Element: `<i class="icon fa-solid fa-list-ul" aria-hidden="true"></i>`},
			"list-ordered":   {ViewBox: "0 0 512 512", Body: `<path fill="currentColor" d="M0 72C0 58.8 10.7 48 24 48l48 0c13.3 0 24 10.7 24 24l0 104 24 0c13.3 0 24 10.7 24 24s-10.7 24-24 24l-96 0c-13.3 0-24-10.7-24-24s10.7-24 24-24l24 0 0-80-24 0C10.7 96 0 85.3 0 72zM30.4 301.2C41.8 292.6 55.7 288 70 288l4.9 0c33.7 0 61.1 27.4 61.1 61.1 0 19.6-9.4 37.9-25.2 49.4l-24 17.5 33.2 0c13.3 0 24 10.7 24 24s-10.7 24-24 24l-90.7 0C13.1 464 0 450.9 0 434.7 0 425.3 4.5 416.5 12.1 411l70.5-51.3c3.4-2.5 5.4-6.4 5.4-10.6 0-7.2-5.9-13.1-13.1-13.1L70 336c-3.9 0-7.7 1.3-10.8 3.6L38.4 355.2c-10.6 8-25.6 5.8-33.6-4.8S-1 324.8 9.6 316.8l20.8-15.6zM224 64l256 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-256 0c-17.7 0-32-14.3-32-32s14.3-32 32-32zm0 160l256 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-256 0c-17.7 0-32-14.3-32-32s14.3-32 32-32zm0 160l256 0c17.7 0 32 14.3 32 32s-14.3 32-32 32l-256 0c-17.7 0-32-14.3-32-32s14.3-32 32-32z"/>`, Element: `<i class="icon fa-solid fa-list-ol" aria-hidden="true"></i>`},
			"menu":           {ViewBox: "0 0 448 512", Body: `<path fill="currentColor" d="M0 96C0 78.3 14.3 64 32 64l384 0c17.7 0 32 14.3 32 32s-14.3 32-32 32L32 128C14.3 128 0 113.7 0 96zM0 256c0-17.7 14.3-32 32-32l384 0c17.7 0 32 14.3 32 32s-14.3 32-32 32L32 288c-17.7 0-32-14.3-32-32zM448 416c0 17.7-14.3 32-32 32L32 448c-17.7 0-32-14.3-32-32s14.3-32 32-32l384 0c17.7 0 32 14.3 32 32z"/>`, Element: `<i class="icon fa-solid fa-bars" aria-hidden="true"></i>`},
			"monitor":        {ViewBox: "0 0 512 512", Body: `<path fill="currentColor" d="M64 32C28.7 32 0 60.7 0 96L0 352c0 35.3 28.7 64 64 64l144 0-16 48-72 0c-13.3 0-24 10.7-24 24s10.7 24 24 24l272 0c13.3 0 24-10.7 24-24s-10.7-24-24-24l-72 0-16-48 144 0c35.3 0 64-28.7 64-64l0-256c0-35.3-28.7-64-64-64L64 32zM96 96l320 0c17.7 0 32 14.3 32 32l0 160c0 17.7-14.3 32-32 32L96 320c-17.7 0-32-14.3-32-32l0-160c0-17.7 14.3-32 32-32z"/>`, Element: `<i class="icon fa-solid fa-desktop" aria-hidden="true"></i>`},
			"moon":           {ViewBox: "0 0 512 512", Body: `<path fill="currentColor" d="M256 0C114.6 0 0 114.6 0 256S114.6 512 256 512c68.8 0 131.3-27.2 177.3-71.4 7.3-7 9.4-17.9 5.3-27.1s-13.7-14.9-23.8-14.1c-4.9 .4-9.8 .6-14.8 .6-101.6 0-184-82.4-184-184 0-72.1 41.5-134.6 102.1-164.8 9.1-4.5 14.3-14.3 13.1-24.4S322.6 8.5 312.7 6.3C294.4 2.2 275.4 0 256 0z"/>`, Element: `<i class="icon fa-solid fa-moon" aria-hidden="true"></i>`},
			"plus":           {ViewBox: "0 0 448 512", Body: `<path d="M256 64c0-17.7-14.3-32-32-32s-32 14.3-32 32l0 160-160 0c-17.7 0-32 14.3-32 32s14.3 32 32 32l160 0 0 160c0 17.7 14.3 32 32 32s32-14.3 32-32l0-160 160 0c17.7 0 32-14.3 32-32s-14.3-32-32-32l-160 0 0-160z"/>`, Element: `<i class="icon fa-solid fa-plus" aria-hidden="true"></i>`},
			"search":         {ViewBox: "0 0 512 512", Body: `<path d="M416 208c0 45.9-14.9 88.3-40 122.7L502.6 457.4c12.5 12.5 12.5 32.8 0 45.3s-32.8 12.5-45.3 0L330.7 376C296.3 401.1 253.9 416 208 416 93.1 416 0 322.9 0 208S93.1 0 208 0 416 93.1 416 208zM208 352a144 144 0 1 0 0-288 144 144 0 1 0 0 288z"/>`, Element: `<i class="icon fa-solid fa-magnifying-glass" aria-hidden="true"></i>`},
			"sun":            {ViewBox: "0 -32 576 576", Body: `<path fill="currentColor" d="M288-32c8.4 0 16.3 4.4 20.6 11.7L364.1 72.3 468.9 46c8.2-2 16.9 .4 22.8 6.3S500 67 498 75.1l-26.3 104.7 92.7 55.5c7.2 4.3 11.7 12.2 11.7 20.6s-4.4 16.3-11.7 20.6L471.7 332.1 498 436.8c2 8.2-.4 16.9-6.3 22.8S477 468 468.9 466l-104.7-26.3-55.5 92.7c-4.3 7.2-12.2 11.7-20.6 11.7s-16.3-4.4-20.6-11.7L211.9 439.7 107.2 466c-8.2 2-16.8-.4-22.8-6.3S76 445 78 436.8l26.2-104.7-92.6-55.5C4.4 272.2 0 264.4 0 256s4.4-16.3 11.7-20.6L104.3 179.9 78 75.1c-2-8.2 .3-16.8 6.3-22.8S99 44 107.2 46l104.7 26.2 55.5-92.6 1.8-2.6c4.5-5.7 11.4-9.1 18.8-9.1zm0 144a144 144 0 1 0 0 288 144 144 0 1 0 0-288zm0 240a96 96 0 1 1 0-192 96 96 0 1 1 0 192z"/>`, Element: `<i class="icon fa-solid fa-sun" aria-hidden="true"></i>`},
			"x":              {ViewBox: "0 0 384 512", Body: `<path fill="currentColor" d="M55.1 73.4c-12.5-12.5-32.8-12.5-45.3 0s-12.5 32.8 0 45.3L147.2 256 9.9 393.4c-12.5 12.5-12.5 32.8 0 45.3s32.8 12.5 45.3 0L192.5 301.3 329.9 438.6c12.5 12.5 32.8 12.5 45.3 0s12.5-32.8 0-45.3L237.8 256 375.1 118.6c12.5-12.5 12.5-32.8 0-45.3s-32.8-12.5-45.3 0L192.5 210.7 55.1 73.4z"/>`, Element: `<i class="icon fa-solid fa-xmark" aria-hidden="true"></i>`},
			"x-circle":       {ViewBox: "0 0 512 512", Body: `<path fill="currentColor" d="M256 512a256 256 0 1 0 0-512 256 256 0 1 0 0 512zM167 167c9.4-9.4 24.6-9.4 33.9 0l55 55 55-55c9.4-9.4 24.6-9.4 33.9 0s9.4 24.6 0 33.9l-55 55 55 55c9.4 9.4 9.4 24.6 0 33.9s-24.6 9.4-33.9 0l-55-55-55 55c-9.4 9.4-24.6 9.4-33.9 0s-9.4-24.6 0-33.9l55-55-55-55c-9.4-9.4-9.4-24.6 0-33.9z"/>`, Element: `<i class="icon fa-solid fa-circle-xmark" aria-hidden="true"></i>`},
		},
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
