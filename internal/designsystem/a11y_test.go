//go:build browser

// The accessibility gate.
//
// "And everything is WCAG 2.2 AA, right?" — this file is the half of
// that answer a machine can give. It serves what Render produces in a
// real Chromium — the exact bytes dsgen would publish, not a copy of
// them — injects the vendored axe-core, and runs it over a
// representative set of pages with the WCAG 2.2 AA tag set. Any
// violation fails the build, printing rule id, impact and the offending
// selector, so a regression names itself.
//
// Run it with:
//
//	go test -tags browser -run A11y ./internal/designsystem/
//
// Three honest limits, written down here rather than implied:
//
//   - Automated scanning catches roughly half of the WCAG success
//     criteria — the machine-checkable half. The rest (meaningful
//     alternative text, sensible reading order, whether a label says
//     something true) is a human's job. A green run here is a floor,
//     not a certificate.
//   - axe checks what is on the screen, so this file scans a sample:
//     three themes, two schemes, an RTL page, the modal, a shell, and
//     the preview documents — one per family, plus every sign-in
//     screen. 180 pages × 2 schemes in a browser is a CI budget nobody
//     would pay twice, and a sample chosen for what it would catch is
//     worth more than a sweep chosen for its size.
//   - Two criteria axe cannot see at all get their own drives below:
//     1.4.10 Reflow (a 320px viewport that does not scroll sideways)
//     and 2.4.7/2.1.2 (a keyboard walk that proves focus is visible at
//     every stop and that it can always move on).
package designsystem

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/auth"
	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/internal/designsystem/galleryrig"
	"amadan.net/rastrillo/rastrillo/ui"
)

// axeTags is the ruleset, and it is not negotiable downwards. WCAG 2.2
// AA is cumulative: 2.2 AA means every A and AA criterion from 2.0, 2.1
// and 2.2, so all five tags have to be named or the older half of the
// standard silently stops being checked.
//
// Deliberately absent: best-practice, experimental and ACT tags. They
// are useful advice and they are not the standard the question asked
// about; mixing them in would make a failure here mean two different
// things.
var axeTags = []string{"wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"}

// axeExempt names the rules this tree does not fix, with the reason,
// one line each — the colorMixSkip convention from ui/contrast_test.go:
// a gate that cannot enforce something says so in a named table instead
// of quietly not enforcing it.
//
// The key is the axe rule id. Adding one is a ruling, not a workaround:
// it needs a reason a reviewer can disagree with, and it should be the
// smallest thing that can be exempted — never a tag, never the whole
// ruleset.
//
// Empty is the goal. Every entry here is a debt.
var axeExempt = map[string]string{
	// (none)
}

// focusRingExempt is the keyboard walk's version of axeExempt: the tab
// stops where "nothing visible changed" is the browser's doing and not
// the page's, named with the reason. Same convention as colorMixSkip in
// ui/contrast_test.go — the gate says out loud what it is not checking.
//
// Keyed by the focused element's tag name, and looked up as a map: an
// element of any other kind with no ring is a failure, and adding a
// second kind here is a ruling somebody has to write down.
var focusRingExempt = map[string]string{
	"iframe": "Chromium makes a scrollable frame a tab stop of its own, and it paints " +
		"nothing on it. No author CSS can, either: probed on this tree, an iframe with " +
		"focus inside it matches neither :focus nor :focus-visible from the embedding " +
		"document, and its box matches neither :focus-within nor :has(> iframe:focus). " +
		"A ring here would have to come from the user agent. Every stop INSIDE the frame " +
		"— the sample's own links, inputs and buttons — is walked and held to 2.4.7 " +
		"normally, because the walk follows focus into the frame's document.",
}

// axeFloor is the least number of axe rules a real scan runs to
// completion. See the comment at its use in scan() for the measured
// numbers it sits under.
const axeFloor = 5

// axeFile is the vendored engine, pinned and checksummed in
// ui/testdata/axe/README.md. Test data: it is never embedded, never
// served, and TestVendoredAxeStaysOutOfTheTree holds it to that.
const axeFile = "../../ui/testdata/axe/axe.min.js"

func axeSource(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.FromSlash(axeFile))
	if err != nil {
		t.Fatalf("reading the vendored axe-core: %v", err)
	}
	return string(b)
}

// mustJSON is a JavaScript string literal for s. Used to hand half a
// megabyte of engine source across the CDP boundary as data rather than
// as code, so nothing in it needs escaping by hand.
func mustJSON(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// ── The scan ─────────────────────────────────────────────────────────

// axeNode is one failing element: where it is, and why.
type axeNode struct {
	Impact  string `json:"impact"`
	Target  string `json:"target"`
	Summary string `json:"summary"`
}

// axeViolation is one rule that found something.
type axeViolation struct {
	ID     string    `json:"id"`
	Impact string    `json:"impact"`
	Help   string    `json:"help"`
	Nodes  []axeNode `json:"nodes"`
}

// axeRun is the expression that runs the engine and hands back a JSON
// string. A string rather than an object graph because chromedp has to
// serialise whatever comes back over CDP, and axe's result carries the
// whole checked DOM in it; stringifying the three fields a failure
// report needs keeps the payload small enough to be instant.
//
// resultTypes: ["violations"] tells axe to stop collecting node detail
// for passes and incompletes, which is most of the cost of a run — the
// rule ids still come back, and the count of them is what proves the
// engine looked at something. A scan that checks nothing passes too.
func axeRun(engine, target, iframes string) string {
	tags, _ := json.Marshal(axeTags)
	return fmt.Sprintf(`(async () => {
  const engine = %s;
  const target = %s;
  if (!engine) return JSON.stringify({error: "axe did not load"});
  const res = await engine.run(target, {
    runOnly: {type: "tag", values: %s},
    resultTypes: ["violations"],
    iframes: %s,
  });
  const doc = target.nodeType === 9 ? target : (target.ownerDocument || document);
  return JSON.stringify({
    doc: doc.title + " head=" + (doc.head ? doc.head.children.length : -1) + " ready=" + doc.readyState,
    passed: res.passes.length,
    incomplete: res.incomplete.map(i => i.id),
    violations: res.violations.map(v => ({
    id: v.id,
    impact: v.impact,
    help: v.help,
    nodes: v.nodes.map(n => ({
      impact: n.impact,
      target: n.target.map(t => Array.isArray(t) ? t.join(" >> ") : String(t)).join(" >> "),
      summary: (n.failureSummary || "").replace(/\s+/g, " ").trim(),
    })),
  }))});
})()`, engine, target, tags, iframes)
}

// scan runs axe in the page the browser is already on and returns what
// it found. ctx is an axe context expression (JavaScript source, not a
// selector string) and iframes says whether to descend into frames.
func scan(t *testing.T, bctx context.Context, where, engine, target, iframes string) []axeViolation {
	t.Helper()
	raw, err := chromedp.Run(bctx, chromedp.Evaluate[string](
		axeRun(engine, target, iframes), chromedp.EvalAwaitPromise))
	if err != nil {
		t.Fatalf("axe.run: %v", err)
	}
	var out struct {
		Error      string         `json:"error"`
		Doc        string         `json:"doc"`
		Passed     int            `json:"passed"`
		Incomplete []string       `json:"incomplete"`
		Violations []axeViolation `json:"violations"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decoding axe results: %v (payload begins %.200q)", err, raw)
	}
	if out.Error != "" {
		t.Fatalf("axe: %s", out.Error)
	}
	// A scan that examined nothing reports no violations, which is the
	// one way this gate could go green while being switched off — a
	// selector that matches no frame, an engine that failed to reach a
	// document. The count of rules that ran to completion is the proof
	// it did.
	//
	// The floor is five rather than one because one is not a floor:
	// axe scoped to a single element still clears it (measured: one to
	// two rules pass on a lone button), so a context that had collapsed
	// to one node would look like a scan. What the real scans measure,
	// on this tree: 30 rules on an index page, 15 on the modal, 13 on
	// the sidebar shell, and 6 on the smallest preview document — the
	// status-pill sample, which is a span of text and nothing else.
	// Five is under the smallest real one and over the degenerate ones.
	if out.Passed < axeFloor {
		t.Errorf("%s: only %d axe rules ran to completion, under the floor of %d — the scan reached almost no content",
			where, out.Passed, axeFloor)
	}
	t.Logf("%s: %d axe rules passed [%s]", where, out.Passed, out.Doc)
	sort.Slice(out.Violations, func(i, j int) bool { return out.Violations[i].ID < out.Violations[j].ID })
	if len(out.Incomplete) > 0 {
		sort.Strings(out.Incomplete)
		// Incomplete is axe saying "a human has to look at this" — a
		// contrast it could not compute, usually. Never a failure, and
		// never silent either: it is the seam between the scanned half
		// and the reviewed half.
		t.Logf("%s: needs review, axe could not decide: %s", where, strings.Join(out.Incomplete, ", "))
	}
	return out.Violations
}

// report turns one page's findings into test output: exempted rules are
// logged (so an exemption that stops being needed is visible), the rest
// fail. Every line carries the rule, the impact and a selector, because
// "the gallery has a violation" is not a bug report.
func report(t *testing.T, where string, vs []axeViolation) (failed int) {
	t.Helper()
	for _, v := range vs {
		if reason, ok := axeExempt[v.ID]; ok {
			t.Logf("EXEMPT %s: %s (%d node(s)) — %s", where, v.ID, len(v.Nodes), reason)
			continue
		}
		failed += len(v.Nodes)
		var b strings.Builder
		fmt.Fprintf(&b, "%s: %s [%s] — %s (%d node(s))", where, v.ID, v.Impact, v.Help, len(v.Nodes))
		for i, n := range v.Nodes {
			if i == 6 {
				fmt.Fprintf(&b, "\n    … and %d more", len(v.Nodes)-6)
				break
			}
			fmt.Fprintf(&b, "\n    %s", n.Target)
		}
		if len(v.Nodes) > 0 && v.Nodes[0].Summary != "" {
			fmt.Fprintf(&b, "\n    why: %s", v.Nodes[0].Summary)
		}
		t.Error(b.String())
	}
	return failed
}

// paint sets the colour scheme the way gallery.js does — data-theme on
// <html>, and on every same-origin frame's <html> — so a dark scan is
// measuring the dark palette rather than the browser's idea of the OS.
// "light" and "dark" are the two values the themes' toggle rules match;
// removing the attribute is "system", which is not a scan target
// because it is one of these two at run time.
const paintJS = `(scheme => {
  const set = doc => { if (scheme) doc.documentElement.setAttribute("data-theme", scheme); else doc.documentElement.removeAttribute("data-theme"); };
  set(document);
  document.querySelectorAll("iframe").forEach(f => { try { if (f.contentDocument) set(f.contentDocument); } catch (e) {} });
  return document.documentElement.getAttribute("data-theme") || "system";
})`

// landedJS waits out every finite animation the flip started, in the
// page and in each same-origin frame. The nav's current item and a
// linked media tile fade their background between schemes (0.2s and
// 0.25s) while their text changes at once, so a scan straight after
// paint() read dark text on a still-light ground: 1.16:1 on the
// overview, 1.18:1 on the media grid. getAnimations() flushes style,
// so the transitions the attribute change starts are already in the
// list. Finite only, as the shells test's settle(): a spinner never
// finishes, and waiting on it would hang the scan. Frames are read
// here rather than settled one by one, because the preview test scans
// them in sequence and each later frame was read further into the
// same fade.
const landedJS = `(async () => {
  const docs = [document];
  document.querySelectorAll("iframe").forEach(f => { try { if (f.contentDocument) docs.push(f.contentDocument); } catch (e) {} });
  await Promise.all(docs.flatMap(d => d.getAnimations())
    .filter(a => a.effect && a.effect.getComputedTiming().endTime !== Infinity)
    .map(a => a.finished.catch(() => null)));
  return true;
})()`

func paint(t *testing.T, bctx context.Context, scheme string) {
	t.Helper()
	expr := fmt.Sprintf("%s(%q)", paintJS, scheme)
	got, err := chromedp.Run(bctx, chromedp.Evaluate[string](expr))
	if err != nil {
		t.Fatalf("painting %s: %v", scheme, err)
	}
	if got != scheme {
		t.Fatalf("painting %s: page reports %q", scheme, got)
	}
	if err := chromedp.Do(bctx, chromedp.Evaluate[chromedp.Void](landedJS,
		chromedp.EvalAwaitPromise)); err != nil {
		t.Fatalf("painting %s: waiting for the scheme to land: %v", scheme, err)
	}
}

// a11yTarget is one page under scan, and why it is in the sample.
type a11yTarget struct {
	name string
	href string
	why  string
}

// a11yTargets is the representative set. The argument for each one is
// the "why": a sample is only representative if you can say what would
// be missed without each member.
func a11yTargets() []a11yTarget {
	page := func(theme, locale, kind string) string { return pageHref(mountPath, theme, locale, fileOf(kind)) }
	return []a11yTarget{
		// Every one of the default theme's pages in English. They share
		// a stylesheet and a rail, so all but the first are cheap; each
		// one carries markup the others do not, and a heading level, a
		// landmark or a duplicate id can only be wrong on the page it
		// is on.
		{"day/en overview", page("day", "en", "overview"), "the root page: the pinned bar with its brand and switchers, the rail's tree, and the page's own header, paragraph, routes and framed demo application"},
		{"day/en getting started", page("day", "en", "getting-started"),
			"a page of prose, a link out to Fiesta and two source blocks: " +
				"the plainest document in the tree, and the one where a " +
				"heading level has nothing else to hide behind"},
		{"day/en icons", page("day", "en", "icons"), "one inline SVG per slug the framework answers, each aria-hidden beside its own name: the one page in the tree where an icon is the content rather than furniture, and where an accessible name accidentally coming off a decorative glyph would show"},
		// The six component pages. Since the split they are one
		// template with a different family in it, so the furniture this
		// scan can see — the tab fieldsets, the state headings, the
		// escaped source under each frame — is the same shape on all
		// six and what differs is how much of it there is and which
		// ids it carries. Each is named for the thing it has that its
		// neighbours do not. (Six since Form split: its choosers and
		// closing rows are a page of their own.)
		{"day/en list screen", page("day", "en", "list-screen"), "sixteen preview widgets, with the escaped source of a toolbar, a search form and a pagination strip beside them"},
		{"day/en display", page("day", "en", "display"), "every display partial, the pill, the badge and the meter as one frame of all their states and the rest a widget per state: a great many radio groups and generated ids in one document"},
		{"day/en form", page("day", "en", "form"), "the text fields, whose source blocks carry the labels, hints and error messages a reader copies out"},
		{"day/en names", page("day", "en", "names"),
			"the name field: its parts in a disclosure, open and shut, " +
				"and the plain form's two boxes"},
		{"day/en addresses", page("day", "en", "addresses"),
			"the address search, drawn by its script over one box and " +
				"over six"},
		{"day/en choices and actions", page("day", "en", "choices-and-actions"), "the choosers and closing rows: a select that becomes a combobox with a listbox, a checkbox skinned as a switch, radio and checkbox groups under a legend, and the busy button's aria-busy illustration: the most ARIA of any page, and the one place a role or a name lost in the skinning would show"},
		{"day/en date and time", page("day", "en", "date-and-time"), "the heaviest page in the tree and the one nearest the byte budget: whatever is added to the gallery next is most likely to be added here"},
		{"day/en route", page("day", "en", "route"), "the shortest of the six, and the only one whose samples are whole responses rather than pieces of one"},
		{"day/ar tables and charts",
			page("day", "ar", "tables-and-charts"),
			"the data table in its scrolling region and the charts' " +
				"figures, each named by its heading and described by its " +
				"sentence, every plot hidden and its numbers in a " +
				"table; in Arabic, where the plots mirror"},
		{"day/en formats", page("day", "en", "formats"), "the eleven data-format samples: the only page carrying <address>, <abbr>, <data> and <output>, four elements no partial emits and none of the other pages can scan"},
		{"day/en screens", page("day", "en", "screens"),
			"the sign-in screens: the shipped partial in its states in " +
				"stage frames, and the two examples it does not ship, " +
				"the only page carrying a password field"},
		{"day/en shells", page("day", "en", "shells"), "the five page frames, each framed at full page size"},
		// The two colour ends, on the page that carries the most colour:
		// the display vocabulary, painted in the theme.
		{"plain/en display", page("plain", "en", "display"),
			"the theme with the least colour, where a contrast floor is " +
				"closest to the line, in the page that carries the most " +
				"tinted markup of its own"},
		{"signal/en display", page("signal", "en", "display"),
			"the theme with the most colour: the other end of the same risk"},
		{"day/ar form", page("day", "ar", "form"), "RTL: dir=rtl reverses every logical property, and a landmark or a label lost in the mirror is invisible in en"},
		{"day/en modal", modalHref(mountPath, "day", "en"), "the one page in the tree with no JavaScript at all, and the one whose structure is a dialog"},
		{"day/en sidebar shell", shellHref(mountPath, "day", "en", "sidebar"), "the richest shell: a skip link, a rail, a back control and a main column"},
		{"day/en console shell", shellHref(mountPath, "day", "en", "console"), "the only page in the tree with two chromes at once — a banner bar and a complementary rail, both landmarks, in one document with one <main> and one contentinfo. A shell that is two other shells is exactly where a duplicated landmark, a second control with the same name, or a nav with nothing to tell it from the bar would come from, and none of the three shows on a shell that has only one of them"},
		{"day/en stage shell", shellHref(mountPath, "day", "en", "stage"), "the sign-in shell: a generated backdrop behind one card, no navigation at all — the page every visitor meets first, and the only one whose main landmark sits over a decorative picture"},
		{"day/en demo app", demoHref(mountPath, "day", "en"), "the demo application: the index of a four-page application, the rail and, on a desktop, the dashboard beside it — the page a first-time reader meets before any of the vocabulary"},
		{"day/ar demo app", demoHref(mountPath, "day", "ar"), "the demo application mirrored: the index of a four-page application, the rail and, on a desktop, the dashboard beside it; its rail and grid columns flip, and a label lost in the mirror is invisible in en"},
		{"day/en demo requests page", demoPageHref(mountPath, "day", "en", "requests"), "the demo's list as its own page: a list grid with a row menu per row, under the back control"},
		{"day/en sidebar content page", shellPageHref(mountPath, "day", "en", "sidebar"), "the sidebar's content view: the back control and the page"},
	}
}

// isGalleryPage says whether href is one of the gallery's own pages,
// in any theme and language, rather than a demo or a shell it links.
// Matched whole, because a demo's index.html ends like the Overview's.
func isGalleryPage(href string) bool {
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for _, pk := range pageKinds() {
				if href == pageHref(mountPath, theme, locale, pk.File) {
					return true
				}
			}
		}
	}
	return false
}

// TestEveryPageKindHasAnAccessibilityTarget holds the curated list to
// the table.
//
// a11yTargets() is a REPRESENTATIVE sample with a written reason per
// entry, and that is worth keeping: scanning every page in the tree,
// in every theme and language, would say nothing this sample does not,
// and the reasons are what make the sample arguable. What it must not be is a list that quietly stops covering
// something.
//
// A page kind added to pageKinds() whose author forgets an entry here
// is never axe-scanned at all, and the only evidence is that a log line
// says "16 pages" where it used to say 14 — a number nobody reads.
// TestA11yReflowsAt320 already walks pageKinds(); this is the same
// assurance for the scan, without giving up the curation: the entry
// still has to be written by hand, with its own reason, and this says
// so when it has not been.
//
// The check is on the FILE, not on a theme or a locale, because which
// theme and language a page kind is best scanned in is exactly the
// judgement the list exists to record.
func TestEveryPageKindHasAnAccessibilityTarget(t *testing.T) {
	targets := a11yTargets()
	if len(targets) == 0 {
		t.Fatal("a11yTargets() is empty; the scan is scanning nothing")
	}
	for _, pk := range pageKinds() {
		found := ""
		for _, tc := range targets {
			if strings.Contains(tc.href, "/"+pk.File) {
				found = tc.name
				break
			}
		}
		if found == "" {
			t.Errorf("no axe target covers %s (page kind %q). Every page kind is scanned: add an entry to a11yTargets() "+
				"naming the theme and locale you chose and the reason that page is worth a scan of its own.", pk.File, pk.Kind)
		}
	}
}

// a11ySchemes is both halves of every theme. Light and dark are
// authored by hand in the same file — never inverted — so they are two
// palettes, and a scan of one says nothing about the other.
var a11ySchemes = []string{"light", "dark"}

// TestA11yScansTheGallery is the gate.
//
// Bug classes it exists to catch, each of which leaves a page that
// looks perfectly fine to whoever wrote it:
//
//   - a landmark with no accessible name, so a screen-reader user
//     hears "navigation" three times and cannot tell them apart;
//   - a control whose only label is its icon, or whose label was
//     translated into a key that never resolved;
//   - a colour pair that passes in light and fails in dark, or passes
//     in day and fails in plain;
//   - a heading level skipped, so the document outline lies;
//   - an id used twice, which quietly breaks every aria-*="…" pointing
//     at it;
//   - anything the next partial adds that nobody thought to check.
func TestA11yScansTheGallery(t *testing.T) {
	rig := harness.New(t, func(string) http.Handler { return treeHandler(t) })
	ctx, cancel := context.WithTimeout(rig.Context(), 1200*time.Second)
	defer cancel()

	axeJS := axeSource(t)
	total := 0
	for _, tc := range a11yTargets() {
		t.Logf("scanning %s — %s", tc.name, tc.why)
		// The gallery's own pages are scanned wide. Below 800px the
		// Overview is the phone index, with no main, and every other
		// page hides its rail and the pinned bar, so at the default
		// 780px viewport the bar, the Overview's content and the rail's
		// tree would never be read. The phone views of the gallery are
		// driven elsewhere. Every other target keeps the default width,
		// because its reason above names what it shows there: the
		// back control on the content pages, the index of the demo.
		size := chromedp.EmulateReset()
		if isGalleryPage(tc.href) {
			size = chromedp.EmulateViewport(1280, 900)
		}
		for _, scheme := range a11ySchemes {
			where := tc.name + " (" + scheme + ")"
			// Styled, because an unstyled page is a different page to
			// axe: its contrast and its target sizes are the user
			// agent's, not the theme's.
			galleryrig.LoadStyled(t, rig, ctx, where, size,
				rig.Origin+tc.href, chromedp.WaitReady("body"))
			// Injected per page rather than as a boot script: the
			// index frames 110 preview documents, and an init script
			// would parse half a megabyte of engine into every one of
			// them. The frames get their own pass below.
			if err := chromedp.Do(ctx,
				chromedp.Evaluate[chromedp.Void](axeJS)); err != nil {
				t.Fatalf("%s: loading axe: %v", where, err)
			}
			paint(t, ctx, scheme)
			total += report(t, where, scan(t, ctx, where, "window.axe", "document", "false"))
		}
	}
	if total == 0 {
		t.Logf("clean: %d pages × %d schemes, %v", len(a11yTargets()), len(a11ySchemes), axeTags)
	}
}

// shownIn reports whether the first element matching sel has a box on
// screen. It is the one reading the patency check and its control both
// use, so the two are the same instrument pointed at two moments rather
// than two instruments that agree until one of them is edited.
func shownIn(t *testing.T, bctx context.Context, where, sel string) bool {
	t.Helper()
	var shown bool
	js := `(() => {
	  const el = document.querySelector(` + "`" + sel + "`" + `);
	  if (!el) return false;
	  // checkVisibility as well as a box: the content of a closed
	  // <details> still lays out when asked (the engine hides it with
	  // content-visibility), so its box alone reads as shown.
	  const r = el.getBoundingClientRect();
	  return el.checkVisibility() && r.width > 0 && r.height > 0;
	})()`
	shown, err := chromedp.Run(bctx, chromedp.Evaluate[bool](js))
	if err != nil {
		t.Fatalf("%s: reading whether %q is on screen: %v", where, sel, err)
	}
	return shown
}

// TestA11yScansTheShellsCollapsed is the scan the others did not
// cover: every chrome shell below its 800px breakpoint.
//
// Every scan above runs at the browser's default width, where the
// topbar's collapse control does not exist at all and the sidebar and
// console show their rails beside the page. So the views a reader on a
// phone meets FIRST were views axe had never seen. The topbar is
// scanned with its card open. The sidebar and console are two views of
// every URL below 800px, so both of their documents are scanned, in
// every theme and scheme: the index (the rail is the page), with the
// console's card open as well, and the content page (the back control
// and the page, no rail).
//
// It also measures what axe will not: target size. The topbar's
// summary against WCAG 2.2's 24×24 floor, and the back control against
// the 44px the touch block promises (390px is inside its width half).
func TestA11yScansTheShellsCollapsed(t *testing.T) {
	rig := harness.New(t, func(string) http.Handler { return treeHandler(t) })
	ctx, cancel := context.WithTimeout(rig.Context(), 900*time.Second)
	defer cancel()

	axeJS := axeSource(t)
	total, scans := 0, 0

	load := func(where, href, ready string) {
		t.Helper()
		if err := chromedp.Do(ctx,
			chromedp.EmulateViewport(390, 780),
			chromedp.Navigate(rig.Origin+href),
			chromedp.WaitVisible(chromedp.CSS(ready)),
		); err != nil {
			t.Fatalf("%s: loading: %v", where, err)
		}
	}
	// settle waits out the page's finite animations and any view
	// transition. The cards fade in over 0.14s and a narrow navigation
	// between two shell documents slides; axe reading either mid-flight
	// measured text at partial opacity, blended colours no reader sees
	// once it has landed. Finite animations only: a spinner's never
	// finishes, and waiting on it would hang the scan.
	settle := func(where string) {
		t.Helper()
		if err := chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](`(async () => {
		  if (document.activeViewTransition) await document.activeViewTransition.finished.catch(() => null);
		  await Promise.all(document.getAnimations()
		    .filter(a => a.effect && a.effect.getComputedTiming().endTime !== Infinity)
		    .map(a => a.finished.catch(() => null)));
		  return true;
		})()`,
				chromedp.EvalAwaitPromise)); err != nil {
			t.Fatalf("%s: waiting for animations: %v", where, err)
		}
	}
	// axe scans the document with engine, a JavaScript expression for
	// an object with axe's run method.
	axe := func(where, scheme, engine string) {
		t.Helper()
		settle(where)
		if err := chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](axeJS)); err != nil {
			t.Fatalf("%s: loading axe: %v", where, err)
		}
		paint(t, ctx, scheme)
		total += report(t, where, scan(t, ctx, where, engine, "document", "false"))
		scans++
	}
	// box is a control's size and visible label.
	box := func(where, sel string) (w, h int, text string) {
		t.Helper()
		raw, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => {
		  const s = document.querySelector(`+"`"+sel+"`"+`);
		  const r = s.getBoundingClientRect();
		  return JSON.stringify({W: Math.round(r.width), H: Math.round(r.height), Text: s.innerText.trim()});
		})()`))
		if err != nil {
			t.Fatalf("%s: measuring %s: %v", where, sel, err)
		}
		var got struct {
			W, H int
			Text string
		}
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("%s: reading the measurement (%q): %v", where, raw, err)
		}
		return got.W, got.H, got.Text
	}
	// open clicks a disclosure and asserts what it reveals, with the
	// CONTROL first: the same reading one click earlier, where the
	// answer is known. A patency check hard-wired true passes the
	// assertion after the click and fails here; and a summary that had
	// stopped opening would otherwise be scanned CLOSED and reported
	// clean, which is a gate saying it looked.
	open := func(where, summary, revealed string) {
		t.Helper()
		if shownIn(t, ctx, where, revealed) {
			t.Errorf("%s: %q is on screen with the disclosure still CLOSED, so it is not gated by the disclosure and its visibility proves nothing about the click", where, revealed)
		}
		if err := chromedp.Do(ctx, chromedp.Click(chromedp.CSS(summary))); err != nil {
			t.Fatalf("%s: opening: %v", where, err)
		}
		if !shownIn(t, ctx, where, revealed) {
			t.Fatalf("%s: clicking the disclosure did not bring %q on screen. axe would have scanned the COLLAPSED document and reported it as the disclosed one", where, revealed)
		}
	}

	// The topbar: its home page with the account card open, then its
	// Menu page, the index.
	for _, scheme := range a11ySchemes {
		where := "day/en topbar shell at 390px, card open (" + scheme + ")"
		card := "[rst-shell-account] > summary"
		load(where, shellHref(mountPath, "day", "en", "topbar"), card)
		open(where, card,
			"[rst-shell-account] [rst-shell-who] [rst-person-name]")
		axe(where, scheme, "window.axe")
		w, h, _ := box(where, card)
		if w < 44 || h < 44 {
			t.Errorf("%s: the avatar's target is %d×%dpx; the touch "+
				"block promises 44×44", where, w, h)
		}
		where = "day/en topbar Menu page at 390px (" + scheme + ")"
		load(where, shellMenuHref(mountPath, "day", "en"), "[rst-shell-nav] a")
		axe(where, scheme, "window.axe")
	}

	// The sidebar and console: both documents, every theme and scheme.
	for _, shell := range []string{"sidebar", "console"} {
		for _, theme := range ui.ThemeNames() {
			for _, scheme := range a11ySchemes {
				where := theme + "/en " + shell + " index at 390px (" + scheme + ")"
				// The rows, not the rail: on the one-row sidebar the
				// rail is display: contents on a phone and has no box.
				load(where, shellHref(mountPath, theme, "en", shell),
					"[rst-shell-rail] [rst-shell-nav] a")
				// Patency: the document is the index before axe reads it.
				if !shownIn(t, ctx, where, "[rst-shell-rail] [rst-shell-nav] a") || shownIn(t, ctx, where, "[rst-shell-main]") {
					t.Fatalf("%s: not the index (rail shown %v, main shown %v); axe would scan the wrong view", where,
						shownIn(t, ctx, where, "[rst-shell-rail] [rst-shell-nav] a"), shownIn(t, ctx, where, "[rst-shell-main]"))
				}
				axe(where, scheme, "window.axe")
				// The whole document with the profile card open (the
				// console's is its Menu, the avatar on the index), every
				// rule but target-size. With the card open everything
				// outside it lies under the summary's ::before
				// light-dismiss layer, which axe cannot see (it works out
				// what obscures a target from element boxes): a rail row
				// half under the card read as a target cut to 22px
				// (signal's measure) when no tap can reach it at all. The
				// rows' size is measured with the card closed, just above.
				noTargetSize := `{run: (target, opts) => window.axe.run(target, Object.assign(opts, {rules: {"target-size": {enabled: false}}}))}`
				if shell == "console" {
					where := theme + "/en console index at 390px, card open (" + scheme + ")"
					// On the index the account's links are laid out flat in
					// the card, so a link is what the click reveals.
					// A link of the card's own, not one of the Language
					// sheet's, which stay hidden until its popover opens.
					open(where, "[rst-shell-account] > summary",
						"[rst-shell-account] [rst-dropdown-menu] > a")
					axe(where, scheme, noTargetSize)
				} else {
					where := theme + "/en sidebar index at 390px, profile card open (" + scheme + ")"
					open(where, "[rst-shell-profile] > summary", "[rst-shell-profile] [rst-shell-who] [rst-person-name]")
					open(where+", language open", languageButton,
						"#rst-language a")
					axe(where, scheme, noTargetSize)
				}

				where = theme + "/en " + shell + " content page at 390px (" + scheme + ")"
				load(where, shellPageHref(mountPath, theme, "en", shell),
					"[rst-shell-up]")
				if shownIn(t, ctx, where, "[rst-shell-rail] [rst-shell-nav] a") {
					t.Fatalf("%s: the rail's nav is on screen on a content page; axe would scan the index", where)
				}
				axe(where, scheme, "window.axe")
				w, h, text := box(where, "[rst-shell-up]")
				if w < 44 || h < 44 {
					t.Errorf("%s: the up link is %d×%dpx; the touch "+
						"block promises 44×44", where, w, h)
				}
				if text == "" {
					t.Errorf("%s: the up link has no visible label", where)
				}
			}
		}
	}
	// The sidebar's profile menu on a desktop, the drop-up at the
	// rail's foot, open with the language inside it, in every theme and
	// scheme. target-size is off for the same layer as above: the page
	// under the card is behind it.
	for _, theme := range ui.ThemeNames() {
		for _, scheme := range a11ySchemes {
			where := theme + "/en sidebar content page at 1280px, profile card open (" + scheme + ")"
			if err := chromedp.Do(ctx, chromedp.EmulateViewport(1280, 720), chromedp.Navigate(rig.Origin+shellPageHref(mountPath, theme, "en", "sidebar")),
				chromedp.WaitVisible(chromedp.CSS("[rst-shell-profile] > summary"))); err != nil {
				t.Fatalf("%s: loading: %v", where, err)
			}
			open(where, "[rst-shell-profile] > summary", "[rst-shell-profile] [rst-shell-who] [rst-person-name]")
			open(where+", language open", languageButton, "#rst-language a")
			axe(where, scheme, `{run: (target, opts) => window.axe.run(target, Object.assign(opts, {rules: {"target-size": {enabled: false}}}))}`)
		}
	}
	if total == 0 {
		t.Logf("clean: %d scans at 390px and the desktop profile card, %v", scans, axeTags)
	}
}

// languageButton opens the profile card's language list, a popover
// over the page, from its Language row.
const languageButton = "[rst-shell-profile] [popovertarget=rst-language]"

// previewFrame is one preview widget picked for scanning: its
// selector, the section it belongs to, and which of that section's
// states it shows.
type previewFrame struct {
	Sel, Of string
	State   int
}

// everyState names the partials whose every state is scanned, not only
// the first, each with the reason. media-grid's first state has no
// checkbox: select mode, with a checkbox over a picture, a selected
// tile's outline, a link and a kebab in one tile, is its second state,
// and a scan of the first alone would report the advertised control
// clean having never seen it. Scanning every state of every component
// is not the fix: it is several times the frames in six theme-scheme
// combinations, for samples whose later states differ in a word.
var everyState = map[string]string{
	anchorID("partial", "media-grid"): "select mode, a checkbox over a picture beside a link and a kebab, is the second state",
}

// pickPreviewFrames chooses the frames to scan on the page the browser
// is on, and says what it chose.
//
// It is a REPRESENTATIVE sample with a written reason: one frame per
// component page — which is one per family, because a family is a page
// — plus every sign-in screen. Scanning all hundred in six
// theme-scheme combinations would say very little the sample does not
// and cost hours.
//
// The family half is the part that must not rot: a family is the axis
// the samples are grouped on, so one frame per family is the smallest
// sample that touches every kind of component, and a family added
// tomorrow is a page added tomorrow and is scanned tomorrow — the
// caller reads its list off componentPages().
//
// A component page also owes a frame for EVERY partial on it, not only
// for the one that gets scanned: a partial documented with nothing to
// look at reads exactly like a section that was never rendered, and
// this is where the two are told apart.
func pickPreviewFrames(t *testing.T, bctx context.Context, kind string) []previewFrame {
	t.Helper()
	const pick = `(() => {
	  const out = [];
	  const articles = document.querySelectorAll("article.ds-partial");
	  articles.forEach(a => {
	    a.querySelectorAll("iframe.ds-view__frame").forEach((f, i) => {
	      f.id = f.id || ("a11y-" + a.id + "-" + i);
	      out.push({Sel: "#" + f.id, Of: a.id, State: i});
	    });
	  });
	  return JSON.stringify({frames: out, articles: articles.length});
	})()`
	raw, err := chromedp.Run(bctx, chromedp.Evaluate[string](pick))
	if err != nil {
		t.Fatalf("picking preview frames: %v", err)
	}
	var got struct {
		Frames   []previewFrame
		Articles int
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("decoding the frame list: %v", err)
	}
	if kind == "screens" {
		// Every sign-in state, not the first: §5 asks for axe on every
		// screen state in every theme and scheme, and the states differ
		// in exactly what axe checks — a focused callout, a field in
		// error, a one-tap whose name carries an address. Exactly the
		// page's own count, so a frame that stopped rendering is a
		// failure here and not a smaller scan.
		if len(got.Frames) != len(screenDocs()) {
			t.Fatalf("expected every sign-in state and the two "+
				"examples (%d frames), picked %d", len(screenDocs()),
				len(got.Frames))
		}
		return got.Frames
	}
	// A component page. Every partial on it gave up a frame, and the
	// first of them is the one that gets scanned.
	if got.Articles == 0 {
		t.Fatalf("no partial sections at all on the %s page", kind)
	}
	gaveUp := map[string]bool{}
	for _, f := range got.Frames {
		gaveUp[f.Of] = true
	}
	if len(gaveUp) != got.Articles {
		t.Fatalf("%d partial sections on the %s page but only %d gave up a preview frame", got.Articles, kind, len(gaveUp))
	}
	// The first frame; the row menu's wherever it is, because it is a
	// shipped control with a name built from a catalog pattern and not
	// first on its page, so the first-frame rule alone would never scan
	// it; every state of the partials everyState names; and the stat
	// band, the one stat state whose cells sit side by side.
	band, _ := statBandState(t)
	picked := got.Frames[:1]
	for _, f := range got.Frames[1:] {
		if (f.Of == anchorID("partial", "row-menu") && f.State == 0) || everyState[f.Of] != "" {
			picked = append(picked, f)
		}
		if f.Of == anchorID("partial", "stat") && f.State == band {
			picked = append(picked, f)
		}
	}
	return picked
}

// previewPageKinds is every page kind that frames a sample worth
// scanning: the component pages, read off componentPages() so a family
// added to samples.go is scanned the day its row lands, and the
// screens page, which is where the sign-in states are.
func previewPageKinds() []string {
	out := make([]string, 0, len(families())+1)
	for _, pk := range componentPages() {
		out = append(out, pk.Kind)
	}
	return append(out, "screens")
}

// TestA11yScansThePreviewDocuments scans inside the frames.
//
// This is where the components actually live. Every example on a
// gallery page is an <iframe> loading a preview file of its own —
// the partial, the tree's stylesheets, and nothing else — so a scan of
// the index with iframes:false has not looked at a single component.
// It has looked at the gallery's furniture.
//
// Scanned in the frame, not extracted and re-served: a component's
// accessible name and its contrast are properties of the document it is
// in, and lifting the markup out to a page of our own would be scanning
// something the reader never sees.
//
// The axis is the point, and it is the same axis the page scan uses:
// three themes × two schemes, plus an RTL page. A component's contrast
// is a property of the palette it is painted in, so "the field sample
// is clean" is a claim about one theme in one scheme until it has been
// scanned in the others; and dir=rtl reverses every logical property a
// component lays itself out with. Frames are loading="lazy", so each is
// scrolled into view and waited for.
func TestA11yScansThePreviewDocuments(t *testing.T) {
	rig := harness.New(t, func(string) http.Handler { return treeHandler(t) })
	ctx, cancel := context.WithTimeout(rig.Context(), 900*time.Second)
	defer cancel()

	axeJS := axeSource(t)
	pages := []struct{ theme, locale string }{
		{"day", "en"}, {"plain", "en"}, {"signal", "en"}, {"day", "ar"},
	}

	total, scans := 0, 0
	for _, pg := range pages {
		for _, kind := range previewPageKinds() {
			// Watched from before the page opens: the frames in view
			// start loading with it.
			failed, stopWatching := watchFailures(rig, ctx)
			url := rig.Origin +
				pageHref(mountPath, pg.theme, pg.locale, fileOf(kind))
			galleryrig.LoadStyled(t, rig, ctx,
				fmt.Sprintf("%s/%s %s", pg.theme, pg.locale, kind),
				chromedp.EmulateReset(), url, chromedp.WaitReady("body"))
			frames := pickPreviewFrames(t, ctx, kind)
			// The select-mode state of each everyState partial, found
			// among this page's picked frames by its checkboxes.
			selectScanned := map[string]bool{}

			// Every picked frame is taken off lazy loading in one mutation,
			// before any of them is waited for. Setting loading="eager" on
			// a frame the viewport has already reached restarts its load,
			// and a restart landing between "this document is ready" and
			// "scan it" is a scan of a half-built document. That is not a
			// hypothetical: the first version of this test reported four
			// different preview pages as having no <title>, four different
			// pages on each run, every one of which plainly had one. One
			// mutation, then wait for stability, then scan.
			if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](
				`document.querySelectorAll("iframe.ds-view__frame[id^=a11y-]").forEach(f => { f.loading = "eager"; })`)); err != nil {
				t.Fatalf("taking the preview frames off lazy loading: %v", err)
			}

			titles := make([]string, len(frames))
			for i, f := range frames {
				titles[i] = settleFrame(t, ctx, failed, f)
				// What the second state exists to put under axe. Read off
				// the settled document, so a picker that quietly went back
				// to first frames fails here by name instead of scanning a
				// grid with no checkbox in it and calling select mode clean.
				if everyState[f.Of] != "" {
					evaluateCount := chromedp.Evaluate[int]
					boxes, err := chromedp.Run(ctx, evaluateCount(fmt.Sprintf(
						`document.querySelector(%q).contentDocument.querySelectorAll("[rst-media-tile] [rst-selbox] input[type=checkbox]").length`, f.Sel)))
					if err != nil {
						t.Fatalf("%s: counting checkboxes: %v", f.Of, err)
					}
					if boxes > 0 {
						selectScanned[f.Of] = true
					}
				}

				// The engine goes in here, into the document that just
				// settled, rather than as a boot script the browser replays
				// into every document a page creates. Two reasons, both
				// learned the hard way. A boot script would parse half a
				// megabyte of engine into all hundred-odd preview frames the
				// index holds, most of which are never scanned. And an
				// engine installed at document creation is bound to the
				// document that existed then: when a lazy frame reloaded
				// underneath it, the engine stayed attached to the empty
				// document it was born in and cheerfully reported the sample
				// as having no title, no headings and nothing to check.
				// Injecting after the document has settled binds the two
				// together by construction.
				inject := fmt.Sprintf(`(() => {
				  const d = document.querySelector(%q).contentDocument;
				  const s = d.createElement("script");
				  s.textContent = %s;
				  d.head.appendChild(s);
				  return typeof d.defaultView.axe;
				})()`, f.Sel, mustJSON(axeJS))
				loaded, err := chromedp.Run(ctx, chromedp.Evaluate[string](inject))
				if err != nil {
					t.Fatalf("%s: injecting axe into the frame: %v", f.Of, err)
				}
				if loaded != "object" {
					t.Fatalf("%s: axe did not load in the frame (typeof axe = %s)", f.Of, loaded)
				}
			}

			for id, why := range everyState {
				onPage := false
				for _, f := range frames {
					onPage = onPage || f.Of == id
				}
				if onPage && !selectScanned[id] {
					t.Errorf("%s/%s %s: no picked frame of %s carries a checkbox in a tile; %s, and it was not scanned", pg.theme, pg.locale, kind, id, why)
				}
			}

			for _, scheme := range a11ySchemes {
				// paint reaches into every frame's own <html>, which is what
				// gallery.js does and the only way a frame gets the page's
				// scheme: a frame declares color-scheme of its own, so the
				// embedder's value is ignored.
				paint(t, ctx, scheme)
				for i, f := range frames {
					// The frame's OWN engine, on the frame's own document.
					// axe can reach into a frame from the embedder by
					// postMessage, but that path went quiet after the third
					// frame on a page holding a hundred of them and reported
					// the empty result as a clean one — which is precisely
					// the failure this gate exists to notice. Same-origin
					// a same-origin frame means contentWindow.axe is right
					// there, so the scan runs where the document is.
					where := fmt.Sprintf("%s/%s %s %s preview %s %s", pg.theme, pg.locale, kind, scheme, f.Of, titles[i])
					engine := fmt.Sprintf("document.querySelector(%q).contentWindow.axe", f.Sel)
					target := fmt.Sprintf("document.querySelector(%q).contentDocument", f.Sel)
					total += report(t, where, scan(t, ctx, where, engine, target, "false"))
					scans++
				}
			}
			stopWatching()
		}
	}
	if total == 0 {
		t.Logf("clean: %d preview scans over %d galleries × 2 pages × %d schemes, %v", scans, len(pages), len(a11ySchemes), axeTags)
	}
}

// failures is what Chrome reported failing while a page was open, by
// the address of the document each request was made for: a preview
// frame's own document under its address, and the stylesheets and
// scripts it asked for under the same one. With each, the status the
// tree answered it with, if any: Chrome reports a 404 stylesheet as
// net::ERR_ABORTED too, and that is the tree refusing, not a drop.
type failures struct {
	mu     sync.Mutex
	asked  map[network.RequestID][2]string // URL, then its document's
	status map[network.RequestID]int64
	failed map[string][]network.RequestID
	why    map[network.RequestID]string
}

func watchFailures(
	rig *harness.Rig, ctx context.Context,
) (*failures, func()) {
	seen := &failures{
		asked:  map[network.RequestID][2]string{},
		status: map[network.RequestID]int64{},
		failed: map[string][]network.RequestID{},
		why:    map[network.RequestID]string{},
	}
	stops := []func(){
		harness.Listen(rig, ctx, network.RequestWillBeSent, seen.ask),
		harness.Listen(rig, ctx, network.LoadingFailed, seen.fail),
		// The status comes from the raw headers: for a 404 stylesheet
		// Chrome sends no responseReceived, only the failure and these.
		harness.Listen(rig, ctx, network.ResponseReceivedExtraInfo,
			seen.answer),
	}
	return seen, func() {
		for _, stop := range stops {
			stop()
		}
	}
}

func (seen *failures) ask(event *network.EventRequestWillBeSent) {
	doc := event.DocumentURL
	if event.Type == network.ResourceTypeDocument {
		doc = event.Request.URL
	}
	seen.mu.Lock()
	defer seen.mu.Unlock()
	seen.asked[event.RequestID] = [2]string{event.Request.URL, doc}
}

func (seen *failures) fail(event *network.EventLoadingFailed) {
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if asked, ok := seen.asked[event.RequestID]; ok {
		seen.failed[asked[1]] = append(seen.failed[asked[1]],
			event.RequestID)
		seen.why[event.RequestID] = event.ErrorText
	}
}

func (seen *failures) answer(
	event *network.EventResponseReceivedExtraInfo,
) {
	seen.mu.Lock()
	defer seen.mu.Unlock()
	seen.status[event.RequestID] = event.StatusCode
}

// of is every failure Chrome reported for the document at doc: the ones
// it dropped, and the ones the tree refused with an HTTP error.
func (seen *failures) of(doc string) (dropped, refused []string) {
	seen.mu.Lock()
	defer seen.mu.Unlock()
	for _, id := range seen.failed[doc] {
		url := seen.asked[id][0]
		if status := seen.status[id]; status >= http.StatusBadRequest {
			refused = append(refused, fmt.Sprintf("%s: HTTP %d", url,
				status))
		} else {
			dropped = append(dropped, url+": "+seen.why[id])
		}
	}
	return dropped, refused
}

// settleFrame waits until a preview frame holds its own document,
// complete, populated and styled, and the same document 150ms later,
// and returns its title as a JSON string. A frame still being replaced
// fails the second look and the poll goes round.
//
// Styled, because a sample scanned without its stylesheets is scanned
// in the user agent's colours. And loaded once more if it never
// settles and Chrome reported a request of its document failing that
// the tree did not refuse: on the fleet one preview frame of a hundred
// did not settle in ten seconds (rastrillo#427), the frame-sized case
// of the page loads and stylesheets Chrome drops under load, which
// galleryrig.LoadStyled tries once more. So is a frame whose own
// document stays at "interactive", because a load it waits for hangs
// and Chrome reports nothing (#799). Any other frame that does not
// settle, one with a request the tree refused for one, fails at once,
// saying what it holds.
func settleFrame(
	t *testing.T, ctx context.Context, failed *failures, frame previewFrame,
) string {
	t.Helper()
	title, err := settleFrameErr(t, ctx, failed, frame)
	if err != nil {
		t.Fatalf("%s: %v", frame.Of, err)
	}
	return title
}

// settleFrameErr is settleFrame without the test, so a test can check
// its failures.
func settleFrameErr(
	t *testing.T, ctx context.Context, failed *failures, frame previewFrame,
) (string, error) {
	t.Helper()
	state, err := frameState(ctx, frame)
	if err != nil || strings.HasPrefix(state, "ok") {
		return strings.TrimPrefix(state, "ok "), err
	}
	src, err := chromedp.Run(ctx, chromedp.Evaluate[string](
		fmt.Sprintf(`document.querySelector(%q).src`, frame.Sel)))
	if err != nil {
		return "", fmt.Errorf("reading the frame's address: %w", err)
	}
	dropped, refused := failed.of(src)
	if len(refused) > 0 {
		return "", fmt.Errorf("preview frame %s %s: the tree refused %s",
			frame.Sel, state, strings.Join(refused, "; "))
	}
	why := "Chrome reported no request of it failing"
	if len(dropped) > 0 {
		why = "Chrome dropped " + strings.Join(dropped, "; ")
	} else if !strings.Contains(state, `"hangs":true`) {
		return "", fmt.Errorf("preview frame %s %s, and %s",
			frame.Sel, state, why)
	}
	t.Logf("%s: preview frame %s %s; %s; loading the frame once more",
		frame.Of, frame.Sel, state, why)
	if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](
		fmt.Sprintf(`(f => { f.src = f.src; })(`+
			`document.querySelector(%q))`, frame.Sel))); err != nil {
		return "", fmt.Errorf("loading the frame again: %w", err)
	}
	if state, err = frameState(ctx, frame); err != nil {
		return "", err
	}
	if !strings.HasPrefix(state, "ok") {
		return "", fmt.Errorf("preview frame %s %s again; the first time"+
			" %s", frame.Sel, state, why)
	}
	return strings.TrimPrefix(state, "ok "), nil
}

// frameState polls the frame for up to ten seconds and answers "ok"
// and its title, or "never settled:" and what it holds.
func frameState(ctx context.Context, frame previewFrame) (string, error) {
	ready := fmt.Sprintf(`(async () => {
	  const f = document.querySelector(%q);
	  f.scrollIntoView({block: "center"});
	  const styled = d => [...d.querySelectorAll('link[rel~="stylesheet"]')]
	    .every(l => {
	      try { return l.sheet.cssRules.length > 0; } catch { return false; }
	    });
	  const settled = () => {
	    const d = f.contentDocument;
	    return d && d.URL === f.src && d.readyState === "complete" &&
	      d.body && d.body.children.length && styled(d) ? d : null;
	  };
	  for (let i = 0; i < 200; i++) {
	    const d = settled();
	    if (d) {
	      await new Promise(r => setTimeout(r, 150));
	      if (settled() === d) return "ok " + JSON.stringify(d.title);
	    }
	    await new Promise(r => setTimeout(r, 50));
	  }
	  const d = f.contentDocument;
	  return "never settled: " + JSON.stringify(
	    {src: f.src, holds: d && d.URL, ready: d && d.readyState,
	     hangs: !!d && d.URL === f.src && d.readyState === "interactive"});
	})()`, frame.Sel)
	state, err := chromedp.Run(ctx, chromedp.Evaluate[string](ready,
		chromedp.EvalAwaitPromise))
	if err != nil {
		return "", fmt.Errorf("waiting for the frame: %w", err)
	}
	return state, nil
}

// ── The two axe cannot do ────────────────────────────────────────────

// TestA11yReflowsAt320 is WCAG 2.2 AA 1.4.10 Reflow: content at a
// 320 CSS-pixel viewport must not need horizontal scrolling. axe cannot
// check this — it scans one viewport and has no opinion about another —
// and it is the criterion a design system breaks first, because a
// component that overflows only shows it on the narrowest phone.
//
// The gallery's own furniture is what is measured: a preview frame is a
// scroll container by design (a desktop-width sample inside a 320px
// column is meant to scroll inside its box), and a <pre> of source is
// another. Those are allowed to scroll; the page is not.
func TestA11yReflowsAt320(t *testing.T) {
	rig := harness.New(t, func(string) http.Handler { return treeHandler(t) })
	ctx, cancel := context.WithTimeout(rig.Context(), 180*time.Second)
	defer cancel()

	// 320×640 is the criterion's own number: 1280 CSS px at 400% zoom.
	// That is a desktop browser, so not mobile emulation: a phone's
	// overlay scrollbar takes no room, while the root's stable gutter on
	// a zoomed desktop leaves the page 305px to reflow into, the harder
	// of the two.
	// Every page kind, because reflow is a property of the content: the
	// icon grid, the sample frames and the shell sections each lay
	// themselves out differently, and a split that put them on separate
	// pages put them in separate documents to measure.
	pages := []struct{ name, href string }{}
	for _, pk := range pageKinds() {
		pages = append(pages, struct{ name, href string }{"day/en " + pk.Kind, pageHref(mountPath, "day", "en", pk.File)})
	}
	pages = append(pages,
		struct{ name, href string }{"day/ar form", pageHref(mountPath, "day", "ar", fileOf("form"))},
		struct{ name, href string }{"day/ar icons",
			pageHref(mountPath, "day", "ar", fileOf("icons"))},
		struct{ name, href string }{"day/en modal", modalHref(mountPath, "day", "en")},
		struct{ name, href string }{"day/en sidebar shell", shellHref(mountPath, "day", "en", "sidebar")},
		struct{ name, href string }{"day/en sidebar content page", shellPageHref(mountPath, "day", "en", "sidebar")},
		struct{ name, href string }{"day/en console shell", shellHref(mountPath, "day", "en", "console")},
		struct{ name, href string }{"day/en console content page", shellPageHref(mountPath, "day", "en", "console")},
		struct{ name, href string }{"day/en stage shell", shellHref(mountPath, "day", "en", "stage")},
		struct{ name, href string }{"day/en demo app", demoHref(mountPath, "day", "en")},
		struct{ name, href string }{"day/en demo requests page", demoPageHref(mountPath, "day", "en", "requests")},
	)
	// Overflow is measured on both edges, because "sideways" is not
	// one direction: an LTR page spills past the right edge and an RTL
	// page spills past the left, and a measurement that only knows
	// about the right one reports the Arabic page as 330px wide with
	// nothing to blame.
	//
	// The edge is the root's own laid-out box, not clientWidth. Over a
	// stable gutter the two differ by 15px wherever no scrollbar is
	// drawn: with chromedp's hidden scrollbars on every page, and on a
	// scroll-locked page such as the modal route even with them drawn.
	// Measured against clientWidth, an overflow of up to 15px read as
	// none.
	const measure = `(() => {
	  const de = document.documentElement;
	  const w = Math.round(de.getBoundingClientRect().width);
	  const over = [];
	  document.querySelectorAll("body *").forEach(el => {
	    const r = el.getBoundingClientRect();
	    if (r.width === 0) return;
	    if (r.right > w + 1 || r.left < -1) {
	      const cls = (el.className || "").toString().trim().split(/\s+/)[0];
	      over.push(el.tagName.toLowerCase() + (cls ? "." + cls : "") + " [" + Math.round(r.left) + "…" + Math.round(r.right) + "]");
	    }
	  });
	  return JSON.stringify({doc: de.scrollWidth, client: w, body: document.body.scrollWidth, over: over.slice(0, 8)});
	})()`
	for _, p := range pages {
		// Styled: a page whose stylesheets did not load is the user
		// agent's layout, 1998px wide here once on the fleet, and that
		// says nothing about whether the page reflows.
		galleryrig.LoadStyled(t, rig, ctx, p.name+" at 320px",
			chromedp.Func(func(
				c context.Context, target *chromedp.Target,
			) error {
				_, err := cdp.Call(c, target, emulation.SetDeviceMetricsOverride,
					emulation.SetDeviceMetricsOverrideParams{
						Width: 320, Height: 640, DeviceScaleFactor: 1,
					})
				return err
			}),
			rig.Origin+p.href, chromedp.WaitReady("body"))
		raw, err := chromedp.Run(ctx, chromedp.Evaluate[string](measure))
		if err != nil {
			t.Fatalf("%s: measuring: %v", p.name, err)
		}
		var m struct {
			Doc, Client, Body int
			Over              []string
		}
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatalf("%s: decoding the measurement: %v", p.name, err)
		}
		if m.Doc > m.Client || m.Body > m.Client {
			t.Errorf("%s scrolls sideways at 320px (WCAG 1.4.10): document %dpx, body %dpx in a %dpx page\n    widest: %s",
				p.name, m.Doc, m.Body, m.Client, strings.Join(m.Over, "\n    "))
		}
	}
}

// focusablesJS is the selector the keyboard tests agree on: what a
// browser puts in the tab order on this tree. No [tabindex] hunt beyond
// the explicit ones, because the gallery writes none.
const focusablesJS = `'a[href], button:not([disabled]), input:not([disabled]):not([type=hidden]), select:not([disabled]), textarea:not([disabled]), summary, iframe, [tabindex]:not([tabindex="-1"])'`

// walkJS reports where focus actually is, and whether it shows.
//
// Two things it has to get right that a first attempt does not.
//
// Focus inside a frame: the form page holds a preview frame per state
// (the Overview it split off from carries none), and once focus enters
// one, the top document's activeElement is the frame and stays the
// frame for every element inside it. Read naively that looks like focus
// refusing to move — which is exactly what a keyboard trap looks like,
// and it is not one.
// So the probe descends: through the frame, into the document, to the
// element a person is actually on.
//
// Whether the ring shows: a focus indicator is a style that only exists
// while the element is focused, so it can only be measured against the
// same element unfocused. Blur it, measure, focus it again. The refocus
// is checked to have restored the same style — :focus-visible is a
// heuristic about how focus arrived, and the walk arrived by Tab, so it
// holds; if it ever stopped holding, the measurement would be lying and
// the test says so rather than passing quietly.
const walkJS = `(() => {
  let el = document.activeElement, doc = document, depth = 0;
  while (el && el.tagName === "IFRAME" && depth++ < 4) {
    let d = null;
    try { d = el.contentDocument; } catch (e) { d = null; }
    const inner = d && d.activeElement;
    if (!inner || inner === d.body || inner === d.documentElement) break;
    doc = d; el = inner;
  }
  if (!el || el === document.body || el === document.documentElement) return JSON.stringify({tag: "body"});
  const uaFrame = el.tagName === "IFRAME";
  // ── Is there a ring, really ───────────────────────────────────────
  //
  // A first version of this compared raw computed values and was
  // fooled twice, both times passing a page with no visible focus at
  // all:
  //
  //   - outline-offset counts for nothing on its own. Chromium reports
  //     an offset on an element whose outline is "none", and the value
  //     changes with focus, so "outline: none" showed a ring.
  //   - a ring you cannot see is not a ring. "outline-color:
  //     transparent" is a different colour string from the unfocused
  //     one, so a page where every indicator was invisible scored 29
  //     of 30.
  //
  // So every property is normalised to present-and-visible or absent
  // before anything is compared. Absent means: outline with style
  // none, zero width, or a fully transparent colour; box-shadow of
  // none, or one drawn entirely in transparent colours; a border with
  // no width or no visible colour; a transparent background or text
  // colour. Offset rides along inside the outline, where it is a real
  // difference, and contributes nothing when there is no outline.
  const clear = v => {
    v = (v || "").trim();
    if (v === "transparent") return true;
    const m = /^rgba?\(([^)]*)\)$/.exec(v);
    if (!m) return false;
    const parts = m[1].split(/[\s,\/]+/).filter(Boolean);
    return parts.length > 3 && parseFloat(parts[3]) === 0;
  };
  const anyVisible = v => (String(v).match(/rgba?\([^)]*\)/g) || []).some(c => !clear(c));
  const widest = v => Math.max(...String(v).split(/\s+/).map(parseFloat).map(n => isNaN(n) ? 0 : n), 0);
  const one = e => {
    if (!e) return "";
    const s = (e.ownerDocument.defaultView || window).getComputedStyle(e);
    const bits = [];
    if (s.outlineStyle !== "none" && parseFloat(s.outlineWidth) > 0 && !clear(s.outlineColor)) {
      bits.push("outline:" + s.outlineStyle + " " + s.outlineWidth + " " + s.outlineColor + " " + s.outlineOffset);
    }
    if (s.boxShadow && s.boxShadow !== "none" && anyVisible(s.boxShadow)) {
      bits.push("shadow:" + s.boxShadow);
    }
    if (widest(s.borderWidth) > 0 && anyVisible(s.borderColor)) {
      bits.push("border:" + s.borderWidth + " " + s.borderColor);
    }
    if (!clear(s.backgroundColor)) bits.push("bg:" + s.backgroundColor);
    if (!clear(s.color)) bits.push("fg:" + s.color);
    if (s.textDecorationLine && s.textDecorationLine !== "none") bits.push("dec:" + s.textDecorationLine);
    return bits.join(" ");
  };
  // The element and two ancestors, because a ring is not always painted
  // on the thing that has focus: a wrapper with :focus-within or :has()
  // is a normal way to do it, and this tree does it — a switch's track,
  // a choice card's label, a preview tab's box.
  const snap = e => [one(e), one(e.parentElement), one(e.parentElement && e.parentElement.parentElement)].join(" || ");
  const focused = snap(el);
  el.blur();
  const blurred = snap(el);
  el.focus();
  const cls = (el.className && el.className.toString) ? el.className.toString().trim().split(/\s+/)[0] : "";
  const label = el.tagName.toLowerCase() + (el.id ? "#" + el.id : "") + (cls ? "." + cls : "") +
    (doc !== document ? " (in " + JSON.stringify(doc.title) + ")" : "");
  const same = window.__prev === el;
  window.__prev = el;
  return JSON.stringify({
    tag: label,
    kind: el.tagName.toLowerCase(),
    focused: focused,
    blurred: blurred,
    ring: focused !== blurred,
    restored: snap(el) === focused,
    same: same,
    uaFrame: uaFrame,
    stillOn: doc.activeElement === el,
  });
})()`

// TestA11yWalksTheKeyboard is 2.4.7 Focus Visible and 2.1.2 No Keyboard
// Trap, neither of which axe can see: a focus indicator is a computed
// style that only exists while an element is focused, and a trap is a
// property of a sequence rather than of a node.
//
// The walk: thirty Tabs with real key events — real, because
// :focus-visible is a heuristic about how the focus arrived, and a
// script calling .focus() out of nowhere does not always earn the ring.
// Every stop must show something (2.4.7) and must be a different
// element from the last (2.1.2, locally). Then the modal demo is walked
// all the way round, which is the trap question answered globally: a
// reader can always Tab their way back out.
//
// WHERE the thirty start is the whole design of this test. From the
// top of the page they land on the skip link, the filter box and then
// sixty-odd rail links, one control repeated until the budget runs
// out, and nothing below the rail covered at all.
//
// So the walk runs at a desktop width, where the rail and the pinned
// bar are both on screen, Tabs past them first, unasserted, and spends
// its thirty stops in the page's own content. The seek is Tab presses
// too, not a .focus() call, so the thirty are still a keyboard journey
// and :focus-visible still means what it means. Where the rail's own
// stops are covered: they are the same anchors on every page, and the
// axe scan reads the rail on every gallery page it scans, at the same
// desktop width.
func TestA11yWalksTheKeyboard(t *testing.T) {
	rig := harness.New(t, func(string) http.Handler { return treeHandler(t) })
	ctx, cancel := context.WithTimeout(rig.Context(), 300*time.Second)
	defer cancel()

	if err := chromedp.Do(ctx,
		chromedp.EmulateViewport(1280, 900),
		chromedp.Navigate(rig.Origin+pageHref(mountPath, "day", "en", fileOf("form"))),
		chromedp.WaitReady("body"),
	); err != nil {
		t.Fatalf("preparing the keyboard walk: %v", err)
	}
	// Every frame loaded before the first Tab. A lazy frame focused
	// while its document is committed but not yet parsed swallows the
	// next Tab, which the walk would report as a keyboard trap: that is
	// a loading race in the test, not a trap a reader meets.
	eagerly(t, ctx, "form")
	count, err := chromedp.Run(ctx, chromedp.Evaluate[int](
		`document.querySelectorAll(`+focusablesJS+`).length`,
	))
	if err != nil {
		t.Fatalf("counting the form page's stops: %v", err)
	}
	t.Logf("form: %d focusable elements in its own document, before any frame", count)

	// Tab past the rail and the bar. The stop this lands on is the first
	// focusable in the content column, which is the first stop the
	// thirty below assert. Bounded rather than counted: the rail's
	// length is a property of how many partials ui ships.
	const seekLimit = 250
	inPage := `!!(document.activeElement && document.activeElement.closest("[rst-page]"))`
	var reached bool
	for i := 0; i < seekLimit && !reached; i++ {
		if err := chromedp.Do(ctx, chromedp.KeyEvent(kb.Tab)); err != nil {
			t.Fatalf("seeking to the content, tab %d: %v", i+1, err)
		}
		reached, err = chromedp.Run(ctx, chromedp.Evaluate[bool](inPage))
		if err != nil {
			t.Fatalf("seeking to the content, tab %d: %v", i+1, err)
		}
	}
	if !reached {
		t.Fatalf("%d Tabs never reached the content column; the walk would have covered the rail and nothing else", seekLimit)
	}

	const steps = 30
	rings := 0
	for i := 0; i < steps; i++ {
		// The first stop is where the seek left focus — the first
		// focusable in the content — so the Tab comes after the
		// reading, not before it.
		if i > 0 {
			if err := chromedp.Do(ctx, chromedp.KeyEvent(kb.Tab)); err != nil {
				t.Fatalf("tab %d: %v", i+1, err)
			}
		}
		raw, err := chromedp.Run(ctx, chromedp.Evaluate[string](walkJS))
		if err != nil {
			t.Fatalf("tab %d: %v", i+1, err)
		}
		var s struct {
			Tag, Kind, Focused, Blurred            string
			Ring, Restored, Same, StillOn, UAFrame bool
		}
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			t.Fatalf("tab %d: decoding: %v", i+1, err)
		}
		if s.Tag == "body" {
			t.Fatalf("tab %d: focus left the document — the form page has fewer than %d stops after its rail?", i+1, steps)
		}
		if s.Same {
			t.Errorf("tab %d: focus did not move off %s — keyboard trap (WCAG 2.1.2)", i+1, s.Tag)
		}
		if !s.UAFrame && (!s.StillOn || !s.Restored) {
			t.Errorf("tab %d: %s — measuring the focus ring did not leave focus as it found it (stillOn=%v restored=%v); the reading below cannot be trusted",
				i+1, s.Tag, s.StillOn, s.Restored)
		}
		if !s.Ring {
			if reason, ok := focusRingExempt[s.Kind]; ok {
				t.Logf("EXEMPT tab %d: %s — %s", i+1, s.Tag, reason)
				continue
			}
			t.Errorf("tab %d: %s has no visible focus indicator (WCAG 2.4.7)\n    focused: %s\n    blurred: %s",
				i+1, s.Tag, s.Focused, s.Blurred)
			continue
		}
		rings++
	}
	t.Logf("form: %d of %d stops below the rail showed a focus indicator", rings, steps)

	// The full circuit, on the page small enough to walk all of.
	if err := chromedp.Do(ctx,
		chromedp.Navigate(rig.Origin+modalHref(mountPath, "day", "en")),
		chromedp.WaitReady("body"),
	); err != nil {
		t.Fatalf("loading the modal demo: %v", err)
	}
	modalCount, err := chromedp.Run(ctx, chromedp.Evaluate[int](
		`document.querySelectorAll(`+focusablesJS+`).length`,
	))
	if err != nil {
		t.Fatalf("loading the modal demo: %v", err)
	}
	if modalCount == 0 {
		t.Fatal("the modal demo has nothing focusable — Close is a link, so this is a rendering failure")
	}
	const firstOf = `(() => { const e = document.activeElement; return e && e !== document.body ? (e.tagName.toLowerCase() + (e.id ? "#" + e.id : "") + "|" + (e.textContent || "").trim().slice(0, 40)) : "body"; })()`
	if err := chromedp.Do(ctx, chromedp.KeyEvent(kb.Tab)); err != nil {
		t.Fatalf("modal: first tab: %v", err)
	}
	first, err := chromedp.Run(ctx, chromedp.Evaluate[string](firstOf))
	if err != nil {
		t.Fatalf("modal: first tab: %v", err)
	}
	// One extra tab past the count is the browser's own chrome, which
	// shows up as body; one more comes back to the first element. Both
	// are ways out, and either proves there is no trap.
	escaped := false
	for i := 0; i < modalCount+3 && !escaped; i++ {
		if err := chromedp.Do(ctx, chromedp.KeyEvent(kb.Tab)); err != nil {
			t.Fatalf("modal: tab %d: %v", i+2, err)
		}
		here, err := chromedp.Run(ctx, chromedp.Evaluate[string](firstOf))
		if err != nil {
			t.Fatalf("modal: tab %d: %v", i+2, err)
		}
		if here == "body" || here == first {
			escaped = true
		}
	}
	if !escaped {
		t.Errorf("modal demo: %d tabs never returned to %q — focus is trapped (WCAG 2.1.2)", modalCount+3, first)
	}
}

// signinMatrix is every state the signin partial can be in — each step,
// each problem, each remembered method, with and without a passkey
// door, and Reauth over every door — for the axe scan. The Screens page
// shows ten; the rest are rendered here only.
func signinMatrix() map[string]auth.SigninState {
	door := galleryPasskey
	kay := &auth.Remembered{Method: "keymail", Address: "kay@example.org"}
	ada := &auth.Remembered{Method: "magiclink", Address: graceAddress}
	pk := &auth.Remembered{Method: "passkey"}
	s := func(mut func(*auth.SigninState)) auth.SigninState { return *signinScreen(mut) }
	states := map[string]auth.SigninState{
		"ask":                       s(func(st *auth.SigninState) {}),
		"ask-door":                  s(func(st *auth.SigninState) { st.Passkey = door }),
		"returning-keymail":         s(func(st *auth.SigninState) { st.Step, st.Remembered = auth.StepReturning, kay }),
		"returning-link":            s(func(st *auth.SigninState) { st.Step, st.Remembered = auth.StepReturning, ada }),
		"returning-passkey":         s(func(st *auth.SigninState) { st.Step, st.Remembered, st.Passkey = auth.StepReturning, pk, door }),
		"returning-passkey-no-door": s(func(st *auth.SigninState) { st.Step, st.Remembered = auth.StepReturning, pk }),
		"sent-bound":                s(func(st *auth.SigninState) { st.Step, st.SentTo = auth.StepSent, graceAddress }),
		"sent-unbound":              s(func(st *auth.SigninState) { st.Step = auth.StepSent }),
		"sent-instead":              s(func(st *auth.SigninState) { st.Step, st.SentTo, st.SentInstead = auth.StepSent, kay.Address, true }),
		"continue": s(func(st *auth.SigninState) {
			st.Step, st.ContinueURL = auth.StepContinue, "https://keymail.example/oauth/authorize"
		}),
		"confirm": s(func(st *auth.SigninState) {
			st.Step, st.Confirm = auth.StepConfirm, &auth.ConfirmPageData{Token: "token", Action: "/auth/verify", Host: "app.example"}
		}),
		"problem-rate":    s(func(st *auth.SigninState) { st.Problem, st.Address = auth.ProblemRate, graceAddress }),
		"problem-address": s(func(st *auth.SigninState) { st.Problem, st.Address = auth.ProblemAddress, "grace@example" }),
		"problem-expired": s(func(st *auth.SigninState) { st.Problem = auth.ProblemExpired }),
		"problem-keymail": s(func(st *auth.SigninState) { st.Problem, st.Address = auth.ProblemKeymail, kay.Address }),
		"problem-generic": s(func(st *auth.SigninState) { st.Problem, st.Passkey = auth.ProblemGeneric, door }),
		"reauth-ask":      s(func(st *auth.SigninState) { st.Problem = auth.ProblemReauth }),
		"reauth-ask-door": s(func(st *auth.SigninState) { st.Problem, st.Passkey = auth.ProblemReauth, door }),
		"reauth-returning-keymail": s(func(st *auth.SigninState) {
			st.Step, st.Problem, st.Remembered = auth.StepReturning, auth.ProblemReauth, kay
		}),
		"reauth-returning-link": s(func(st *auth.SigninState) {
			st.Step, st.Problem, st.Remembered = auth.StepReturning, auth.ProblemReauth, ada
		}),
		"reauth-returning-passkey": s(func(st *auth.SigninState) {
			st.Step, st.Problem, st.Remembered, st.Passkey = auth.StepReturning, auth.ProblemReauth, pk, door
		}),
		"reauth-returning-passkey-no-door": s(func(st *auth.SigninState) {
			st.Step, st.Problem, st.Remembered = auth.StepReturning, auth.ProblemReauth, pk
		}),
	}
	for name, st := range oneWayMatrix() {
		states["one-way-"+name] = st
	}
	return states
}

// oneWayMatrix is every door of the one-way screen (auth's
// Config.SigninOneWay): an app's, with a federated door, and one with
// passkeys and none, as id.oficina.works draws it.
func oneWayMatrix() map[string]auth.SigninState {
	fed := &auth.FederatedDoor{Provider: "oficina", Href: "/signin/oficina",
		Label: "Oficina ID"}
	oficina := &auth.Remembered{Method: "federated", Provider: "oficina",
		Address: graceAddress}
	link := &auth.Remembered{Method: "magiclink", Address: graceAddress}
	pk := &auth.Remembered{Method: "passkey"}
	app := func(mut func(*auth.SigninState)) auth.SigninState {
		return *signinScreen(func(st *auth.SigninState) {
			st.OneWay, st.SigninPath, st.Federated = true, "/signin", fed
			mut(st)
		})
	}
	id := func(mut func(*auth.SigninState)) auth.SigninState {
		return app(func(st *auth.SigninState) {
			st.Federated, st.Passkey = nil, galleryPasskey
			mut(st)
		})
	}
	return map[string]auth.SigninState{
		"app-nothing": app(func(st *auth.SigninState) {}),
		"app-oficina": app(func(st *auth.SigninState) {
			st.Step, st.Remembered = auth.StepReturning, oficina
		}),
		"app-link": app(func(st *auth.SigninState) {
			st.Step, st.Remembered = auth.StepReturning, link
		}),
		"app-chooser": app(func(st *auth.SigninState) {
			st.Step, st.Remembered = auth.StepWays, oficina
		}),
		"app-email": app(func(st *auth.SigninState) { st.Way = "email" }),
		"app-refused": app(func(st *auth.SigninState) {
			st.Step, st.Remembered = auth.StepReturning, link
			st.AppProblem = &auth.AppProblem{Text: "Not here.", Ask: true}
		}),
		"app-sent": app(func(st *auth.SigninState) {
			st.Step, st.SentTo, st.Remembered = auth.StepSent,
				graceAddress, link
		}),
		"id-nothing": id(func(st *auth.SigninState) {}),
		"id-passkey": id(func(st *auth.SigninState) {
			st.Step, st.Remembered = auth.StepReturning, pk
		}),
		"id-chooser": id(func(st *auth.SigninState) {
			st.Step, st.Remembered = auth.StepWays, link
		}),
	}
}

// TestA11yScansEverySigninState is §5's "axe WCAG 2.2 AA on every
// screen state in every theme × scheme". The pages are Preview renders
// (so the passkey door shows as it would once revealed) in the same
// stage frame the gallery uses, served beside the gallery tree so they
// load its core.css and themes. They are not gallery pages: the
// Screens page shows ten of them to stay inside its byte budget, and the
// other eleven would exist only for this scan.
//
// Without the backdrop, on purpose. Over the art axe cannot compute the
// brand pitch's background ("partially overlaps other elements") and
// files its contrast under needs-review, so every one of these scans
// would leave that text unchecked. The art is the same picture in every
// state; it is scanned where it ships, on the stage shell and the
// Screens page's first frame, and its colours against the card's edge
// are ui/contrast_test.go's.
func TestA11yScansEverySigninState(t *testing.T) {
	tmpl, err := partialTree("en")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmpl.Parse(screenFrame); err != nil {
		t.Fatal(err)
	}
	pages := map[string][]byte{}
	for _, theme := range ui.ThemeNames() {
		for name, st := range signinMatrix() {
			var b strings.Builder
			if err := tmpl.ExecuteTemplate(&b, "ds-screen-stage", map[string]any{"State": st, "Brand": galleryBrand, "Preview": true, "Art": false}); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			pages["/signin-matrix/"+theme+"/"+name+".html"] = []byte(previewDoc(mountPath, theme, "en", "Sign-in state "+name, b.String()))
		}
	}
	rig := harness.New(t, func(string) http.Handler {
		tree := treeHandler(t)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if body, ok := pages[r.URL.Path]; ok {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Write(body)
				return
			}
			tree.ServeHTTP(w, r)
		})
	})
	ctx, cancel := context.WithTimeout(rig.Context(), 900*time.Second)
	defer cancel()
	axeJS := axeSource(t)
	hrefs := make([]string, 0, len(pages))
	for href := range pages {
		hrefs = append(hrefs, href)
	}
	sort.Strings(hrefs)
	total, scans := 0, 0
	for _, href := range hrefs {
		// The card is the thing under test: a page whose partial failed
		// to reach the document would scan clean with nothing in it.
		if err := chromedp.Do(ctx, chromedp.Navigate(rig.Origin+href),
			chromedp.WaitReady("body")); err != nil {
			t.Fatalf("%s: loading: %v", href, err)
		}
		cards, err := chromedp.Run(ctx, chromedp.Evaluate[int](
			`document.querySelectorAll("[rst-signin] h1").length`))
		if err != nil {
			t.Fatalf("%s: loading: %v", href, err)
		}
		if err := chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](axeJS)); err != nil {
			t.Fatalf("%s: loading: %v", href, err)
		}
		if cards != 1 {
			t.Fatalf("%s: %d sign-in headings on the page, want the one card", href, cards)
		}
		for _, scheme := range a11ySchemes {
			where := href + " (" + scheme + ")"
			paint(t, ctx, scheme)
			total += report(t, where, scan(t, ctx, where, "window.axe", "document", "false"))
			scans++
		}
	}
	if want := len(signinMatrix()) * len(ui.ThemeNames()) * len(a11ySchemes); scans != want {
		t.Fatalf("%d scans, want %d", scans, want)
	}
	if total == 0 {
		t.Logf("clean: %d sign-in states × %d themes × %d schemes, %v", len(signinMatrix()), len(ui.ThemeNames()), len(a11ySchemes), axeTags)
	}
}

// TestA11yWalksTheStageShell is the keyboard walk on the page every
// visitor meets first: the stage shell with the sign-in card in it,
// walked all the way round from where autofocus puts the reader. Every
// stop must show a focus indicator (2.4.7), none may hold focus (2.1.2),
// and the circuit must reach every focusable element on the page — a
// card control that Tab never reaches is a control a keyboard user does
// not have, and the form page's walk above never meets this card.
func TestA11yWalksTheStageShell(t *testing.T) {
	rig := harness.New(t, func(string) http.Handler { return treeHandler(t) })
	ctx, cancel := context.WithTimeout(rig.Context(), 120*time.Second)
	defer cancel()

	if err := chromedp.Do(ctx,
		chromedp.Navigate(rig.Origin+shellHref(mountPath, "day", "en", "stage")),
		chromedp.WaitReady("body"),
	); err != nil {
		t.Fatalf("loading the stage shell: %v", err)
	}
	count, err := chromedp.Run(ctx, chromedp.Evaluate[int](
		`document.querySelectorAll(`+focusablesJS+`).length`,
	))
	if err != nil {
		t.Fatalf("loading the stage shell: %v", err)
	}
	// Autofocus lands at a rendering update, not at load.
	start, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(async () => {
	  for (let i = 0; i < 40 && document.activeElement === document.body; i++)
	    await new Promise(r => setTimeout(r, 50));
	  return document.activeElement.id;
	})()`, chromedp.EvalAwaitPromise))
	if err != nil {
		t.Fatalf("loading the stage shell: %v", err)
	}
	if start != "rst-signin-email" {
		t.Fatalf("the stage shell's card starts focus on %q, want the email field", start)
	}
	visited := map[int]string{}
	back := false
	for i := 0; i < count+3 && !back; i++ {
		// at is the stop's place among the focusables: walkJS's label is
		// tag, id and class, and the skip link and the foot's link are
		// both a bare <a>, so a set of labels would count them as one.
		if err := chromedp.Do(ctx, chromedp.KeyEvent(kb.Tab)); err != nil {
			t.Fatalf("stage shell: tab %d: %v", i+1, err)
		}
		raw, err := chromedp.Run(ctx, chromedp.Evaluate[string](walkJS))
		if err != nil {
			t.Fatalf("stage shell: tab %d: %v", i+1, err)
		}
		at, err := chromedp.Run(ctx, chromedp.Evaluate[int](
			`[...document.querySelectorAll(`+focusablesJS+
				`)].indexOf(document.activeElement)`))
		if err != nil {
			t.Fatalf("stage shell: tab %d: %v", i+1, err)
		}
		var s struct {
			Tag, Kind, Focused, Blurred string
			Ring, Same                  bool
		}
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			t.Fatalf("stage shell: tab %d: decoding: %v", i+1, err)
		}
		if s.Tag == "body" {
			// The browser's own chrome, between the last stop and the
			// first: a way out, not a stop to measure.
			continue
		}
		if s.Same {
			t.Errorf("stage shell: tab %d: focus did not move off %s — keyboard trap (WCAG 2.1.2)", i+1, s.Tag)
		}
		if !s.Ring {
			t.Errorf("stage shell: tab %d: %s has no visible focus indicator (WCAG 2.4.7)\n    focused: %s\n    blurred: %s", i+1, s.Tag, s.Focused, s.Blurred)
		}
		if at < 0 {
			t.Errorf("stage shell: tab %d: focus is on %s, which the focusable selector does not count; the coverage check below would be comparing different things", i+1, s.Tag)
		}
		visited[at] = s.Tag
		back = s.Tag == "input#"+start
	}
	if !back {
		t.Errorf("stage shell: %d tabs never came back round to the email field — focus is trapped (WCAG 2.1.2)", count+3)
	}
	if len(visited) != count {
		t.Errorf("stage shell: the walk reached %d of the page's %d focusable elements: %v", len(visited), count, visited)
	}
}
