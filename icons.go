// The rastrillo default icon set — vendored, never a CDN. Mirrors
// carlosframework/platform's internal/console/icons.go exactly: static,
// in-code SVG strings in the Lucide idiom (24x24 viewBox, currentColor,
// stroke, round caps and joins), safe to inline into any app's own
// html/template output via {{icon "slug"}} (register with
// template.FuncMap{"icon": rastrillo.Icon}).
//
// Vendored by default, and this file is that default: no build step, no
// second origin a browser fetches from and the app can't vouch for or
// serve when offline. That is why the paths live here rather than
// behind a <link>.
//
// It is a default, not a guarantee. An app scaffolded with
// --icon-delivery=cdn or =js loads its icons from a second origin
// instead, by the operator's explicit choice; see internal/iconsets. The
// framework recommends inline and supports all three.
//
// Icons are vendored from Lucide -- https://lucide.dev -- used under the
// ISC licence:
//
//	Copyright (c) for portions of Lucide are held by Cole Bemis 2013-2022 as
//	part of Feather (MIT). All other copyright (c) for Lucide are held by
//	Lucide Contributors 2022.
//
//	Permission to use, copy, modify, and/or distribute this software for any
//	purpose with or without fee is hereby granted, provided that the above
//	copyright notice and this permission notice appear in all copies. THE
//	SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH
//	REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
//	MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
//	ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
//	WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
//	ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF
//	OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
//
// Emoji policy, inherited from Eleven's docs/icons.md via the console:
// emoji are CONTENT -- a mark a person or a model chose -- and never
// chrome. Interface furniture uses these icons. Adding one = paste the
// Lucide SVG's paths in below, keep the (Lucide: <slug>) comment,
// register it in the icons map, use it as {{icon "<slug>"}}.
//
// Every icon carries aria-hidden="true" because it is meant to sit
// beside its own visible text label -- the label is the accessible
// name, and a second one from the icon would only be read out twice.
// An app using an icon as a control's ONLY label must not use these
// constants bare: give that button or link an explicit aria-label.

package rastrillo

import (
	"html/template"
	"sort"
)

// template.HTML is used HERE AND ONLY HERE in this package, for the same
// reason it's safe in the console: every string in this file is a
// compile-time constant of our own markup, never user input, a bucket
// object, or anything derived from a request.
const (
	// iconOpen is the shared opening tag: no width or height, so the icon
	// sizes from the consuming app's own CSS (e.g. a .icon { } rule) and
	// tracks the text beside it.
	iconOpen = `<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" ` +
		`stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">`

	// A disclosure caret -- dropdowns, expandable sections (Lucide: chevron-down).
	iconChevronDown template.HTML = iconOpen + `<path d="m6 9 6 6 6-6"/></svg>`

	// Confirmation, success states (Lucide: check).
	iconCheck template.HTML = iconOpen + `<path d="M20 6 9 17l-5-5"/></svg>`

	// "New" / "create" actions (Lucide: plus).
	iconPlus template.HTML = iconOpen + `<path d="M5 12h14"/><path d="M12 5v14"/></svg>`

	// Search fields and filter bars (Lucide: search).
	iconSearch template.HTML = iconOpen + `<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>`

	// Overflow menus, row-level "more actions" (Lucide: kebab, three
	// stacked dots -- Lucide's own slug for this glyph is
	// "ellipsis-vertical", renamed here to the common UI term. It was
	// "more-vertical" in Lucide v0 and this comment said so until 2026-08-30;
	// internal/iconsets and docs/site/icons.md both name the current one,
	// and TestLucideNameAnswersEverySlug reads it off the vendored set
	// rather than off any of the three sentences).
	iconKebab template.HTML = iconOpen + `<circle cx="12" cy="12" r="1"/><circle cx="12" cy="5" r="1"/><circle cx="12" cy="19" r="1"/></svg>`

	// Dismiss, close, remove (Lucide: x).
	iconX template.HTML = iconOpen + `<path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`

	// The neutral callout tone (Lucide: info).
	iconInfo template.HTML = iconOpen + `<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/></svg>`

	// The positive callout tone (Lucide: check-circle).
	iconCheckCircle template.HTML = iconOpen + `<circle cx="12" cy="12" r="10"/><path d="m9 12 2 2 4-4"/></svg>`

	// The warning callout tone (Lucide: alert-triangle).
	iconAlertTriangle template.HTML = iconOpen + `<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z"/><path d="M12 9v4"/><path d="M12 17h.01"/></svg>`

	// The negative callout tone (Lucide: x-circle).
	iconXCircle template.HTML = iconOpen + `<circle cx="12" cy="12" r="10"/><path d="m15 9-6 6"/><path d="m9 9 6 6"/></svg>`

	// Help text, tooltips (Lucide: help-circle).
	iconHelpCircle template.HTML = iconOpen + `<circle cx="12" cy="12" r="10"/><path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3"/><path d="M12 17h.01"/></svg>`

	// Navigation behind a disclosure -- the shells' collapsed rail and
	// collapsed topbar (Lucide: menu, the three-line hamburger).
	//
	// NOT kebab. Kebab means "more actions on this row" everywhere else
	// in this vocabulary, and spending it on navigation would blur a
	// distinction the set currently keeps; the set had no hamburger
	// until the two shells needed one, so this is a twelfth icon rather
	// than a second job for the eleventh.
	iconMenu template.HTML = iconOpen + `<path d="M4 12h16"/><path d="M4 6h16"/><path d="M4 18h16"/></svg>`

	// The rich-text editor's toolbar (rte-field). Lucide v1.33.0 paths,
	// pasted verbatim from lucide-static; a control that is only an icon
	// gets its own aria-label from the partial.

	// Bold text (Lucide: bold).
	iconBold template.HTML = iconOpen + `<path d="M6 12h9a4 4 0 0 1 0 8H7a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1h7a4 4 0 0 1 0 8"/></svg>`

	// Italic text (Lucide: italic). Lucide draws this one in <line>s, not
	// <path>s; they are kept as published.
	iconItalic template.HTML = iconOpen + `<line x1="19" x2="10" y1="4" y2="4"/><line x1="14" x2="5" y1="20" y2="20"/><line x1="15" x2="9" y1="4" y2="20"/></svg>`

	// Make a link (Lucide: link).
	iconLink template.HTML = iconOpen + `<path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>`

	// A heading (Lucide: heading-2).
	iconHeading2 template.HTML = iconOpen + `<path d="M4 12h8"/><path d="M4 18V6"/><path d="M12 18V6"/><path d="M21 18h-4c0-4 4-3 4-6 0-1.5-2-2.5-4-1"/></svg>`

	// A subheading (Lucide: heading-3).
	iconHeading3 template.HTML = iconOpen + `<path d="M4 12h8"/><path d="M4 18V6"/><path d="M12 18V6"/><path d="M17.5 10.5c1.7-1 3.5 0 3.5 1.5a2 2 0 0 1-2 2"/><path d="M17 17.5c2 1.5 4 .3 4-1.5a2 2 0 0 0-2-2"/></svg>`

	// A bulleted list (Lucide: list).
	iconList template.HTML = iconOpen + `<path d="M3 5h.01"/><path d="M3 12h.01"/><path d="M3 19h.01"/><path d="M8 5h13"/><path d="M8 12h13"/><path d="M8 19h13"/></svg>`

	// A numbered list (Lucide: list-ordered).
	iconListOrdered template.HTML = iconOpen + `<path d="M11 5h10"/><path d="M11 12h10"/><path d="M11 19h10"/><path d="M4 4h1v5"/><path d="M4 9h2"/><path d="M6.5 20H3.4c0-1 2.6-1.925 2.6-3.5a1.5 1.5 0 0 0-2.6-1.02"/></svg>`
)

// icons maps each Lucide slug to its vendored markup. Slugs are the
// Lucide names so the mapping back to lucide.dev stays obvious.
var icons = map[string]template.HTML{
	"chevron-down":   iconChevronDown,
	"check":          iconCheck,
	"plus":           iconPlus,
	"search":         iconSearch,
	"kebab":          iconKebab,
	"x":              iconX,
	"info":           iconInfo,
	"check-circle":   iconCheckCircle,
	"alert-triangle": iconAlertTriangle,
	"x-circle":       iconXCircle,
	"help-circle":    iconHelpCircle,
	"menu":           iconMenu,
	"bold":           iconBold,
	"italic":         iconItalic,
	"link":           iconLink,
	"heading-2":      iconHeading2,
	"heading-3":      iconHeading3,
	"list":           iconList,
	"list-ordered":   iconListOrdered,
}

// Icon renders one vendored icon by its Lucide slug for use as an
// html/template FuncMap entry:
//
//	tmpl.Funcs(template.FuncMap{"icon": rastrillo.Icon})
//	// then, in the template: {{icon "check"}}
//
// An unknown slug renders nothing rather than panicking a page
// mid-response -- a typo must cost a missing icon, not a crash.
func Icon(slug string) template.HTML { return icons[slug] }

// IconSlugs lists every slug Icon answers, sorted.
//
// These names are rastrillo's own vocabulary, not any vendor's: five of
// the nineteen differ from the names lucide.dev publishes. "kebab" is
// Lucide's ellipsis-vertical, and v1 renamed the other four
// (check-circle, alert-triangle, x-circle, help-circle). "menu" is NOT
// one of them — that is Lucide's own slug, and it is Font Awesome that
// calls the glyph "bars". internal/iconsets and docs/site/icons.md say
// the same five, and internal/iconsets.LucideName is where the mapping
// actually lives, read off the vendored glyph data so it cannot drift
// from it. An app scaffolded with a different set answers
// exactly this list too, which is what lets {{icon "search"}} mean the
// same thing everywhere and keeps the shipped ui/ partials set-agnostic.
//
// Exported so tooling can check the two stay in step —
// internal/iconsets asserts every scaffoldable set covers all of it.
func IconSlugs() []string {
	out := make([]string, 0, len(icons))
	for slug := range icons {
		out = append(out, slug)
	}
	sort.Strings(out)
	return out
}
