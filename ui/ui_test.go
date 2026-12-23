package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	xhtml "golang.org/x/net/html"

	"amadan.net/rastrillo/fiesta/v2"
	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/auth"
	"amadan.net/rastrillo/rastrillo/names"
	"amadan.net/rastrillo/rastrillo/rte"
)

// parseAll builds the template tree exactly the way an app is documented
// to: ui.Funcs() registered, then ParseFS over Templates() with the flat
// "*.html" glob.
func parseAll(t *testing.T) *template.Template {
	t.Helper()
	tmpl, err := template.New("").Funcs(Funcs()).ParseFS(Templates(), "*.html")
	if err != nil {
		t.Fatalf("ParseFS: %v", err)
	}
	return tmpl
}

// render executes one named partial against data and returns its output.
func render(t *testing.T, name string, data any) string {
	t.Helper()
	var buf strings.Builder
	if err := parseAll(t).ExecuteTemplate(&buf, name, data); err != nil {
		t.Fatalf("ExecuteTemplate(%q): %v", name, err)
	}
	return buf.String()
}

// Templates() must hand back a filesystem rooted at the partials, not at
// the package directory — the documented ParseFS call uses "*.html".
func TestTemplatesIsRootedAtPartials(t *testing.T) {
	entries, err := fs.ReadDir(Templates(), ".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("Templates() is empty")
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".html") {
			t.Errorf("unexpected entry %q at the root of Templates()", e.Name())
		}
	}
}

func TestTokensCSSIsEmbedded(t *testing.T) {
	css := everyFiestaRule()
	if len(css) == 0 {
		t.Fatal("everyFiestaRule() is empty")
	}
	for _, want := range []string{
		"--rst-sp-4", "--rst-fs-base",
		"var(--rst-bg)", "var(--rst-text)", "var(--rst-accent)", "var(--rst-font)",
		"var(--rst-radius)", "var(--rst-shadow-pop)",
		"[rst-status]", ".rst-sr-only",
	} {
		if !strings.Contains(string(css), want) {
			t.Errorf("tokens.css is missing %q", want)
		}
	}
	// The colour blocks are the theme's now. tokens.css naming one again
	// means a palette leaked back into the structural file, where a
	// theme swap could no longer reach it. The shape tokens joined them
	// in v2: a "--rst-radius:" or "--rst-shadow-pop:" *declaration* here
	// would silently outrank nothing and confuse everything, since every
	// theme declares its own.
	leaks, err := shapeLeaks(string(css))
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range leaks {
		t.Errorf("tokens.css declares %q; colour and shape belong in themes/", gone)
	}
}

// shapeLeaks returns every colour-block or shape-token declaration
// tokens.css must not carry. The one allowance is print's flatten of
// the knob's two shadow tokens (their hover lift outranks the knob's
// print reset), at html:root inside @media print and nowhere else; an
// error when that flatten is missing, doubled or elsewhere. Everything
// else is searched everywhere, the print and forced-colours blocks
// included: a radius there would override a theme's geometry.
func shapeLeaks(css string) ([]string, error) {
	const flatten = "--rst-shadow-knob: 0 0 0 transparent; --rst-shadow-knob-hover: 0 0 0 transparent;"
	if n := strings.Count(css, flatten); n != 1 {
		return nil, fmt.Errorf("tokens.css carries print's knob-shadow flatten %d times, want once, at html:root inside @media print", n)
	}
	// Every print block (the stage art has a small one of its own before
	// the big one): the flatten must sit in an html:root rule of one.
	const header = "@media print {"
	atRoot := false
	for idx := 0; ; {
		i := strings.Index(css[idx:], header)
		if i < 0 {
			break
		}
		start := idx + i + len(header)
		end := braceMatchEnd(css, start)
		for _, r := range leafRules(css[start:end]) {
			if r.selector == "html:root" && strings.Contains(r.body, flatten) {
				atRoot = true
			}
		}
		idx = end + 1
	}
	if !atRoot {
		return nil, fmt.Errorf("print's knob-shadow flatten is not at html:root inside @media print, the one place it is allowed")
	}
	structural := strings.Replace(css, flatten, "", 1)
	var out []string
	for _, gone := range []string{
		"prefers-color-scheme: dark", `:root[data-theme="dark"]`, `:root[data-theme="light"]`,
		"--rst-radius:", "--rst-radius-sm:", "--rst-radius-pill:",
		"--rst-shadow-pop:", "--rst-shadow-knob:", "--rst-shadow-lift:", "--rst-overlay:",
	} {
		if strings.Contains(structural, gone) {
			out = append(out, gone)
		}
	}
	return out, nil
}

// TestTheShapeGateSeesInsideThePrintAndForcedBlocks (switch review 6):
// the allowance is the knob flatten at its place, not the blocks. Radii
// at html:root inside print and inside forced colours are leaks like
// any other, and the flatten under another selector in print is an
// error. The shipped tokens.css is the control.
func TestTheShapeGateSeesInsideThePrintAndForcedBlocks(t *testing.T) {
	css := string(everyFiestaRule())
	if leaks, err := shapeLeaks(css); err != nil || len(leaks) != 0 {
		t.Fatalf("the shipped tokens.css: leaks %v, err %v; want none", leaks, err)
	}
	const radii = "\n  html:root { --rst-radius: 0; --rst-radius-pill: 0; }"
	for _, m := range []struct{ name, header string }{{"print", "@media print {"}, {"forced colours", "@media (forced-colors: active) {"}} {
		mutant := strings.Replace(css, m.header, m.header+radii, 1)
		if mutant == css {
			t.Fatalf("%s: the block is not where this test expects it", m.name)
		}
		leaks, err := shapeLeaks(mutant)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(leaks, " ") != "--rst-radius: --rst-radius-pill:" {
			t.Errorf("%s block with radii at html:root: the gate reports %v; want --rst-radius: and --rst-radius-pill:", m.name, leaks)
		}
	}
	const flatten = "--rst-shadow-knob: 0 0 0 transparent; --rst-shadow-knob-hover: 0 0 0 transparent;"
	moved := strings.Replace(css, flatten, "", 1)
	moved = strings.Replace(moved, "@media print {", "@media print {\n  .rst-switch__track::after { "+flatten+" }", 1)
	if moved == css || !strings.Contains(moved, flatten) {
		t.Fatal("the knob flatten is not where this test expects it")
	}
	if _, err := shapeLeaks(moved); err == nil {
		t.Error("the knob flatten moved off html:root in print passed the gate")
	}
}

// Every shipped theme is a whole theme: the palette, the type family,
// the shape tokens, and the one-block structure the contrast gate parses.
func TestThemeCSSIsEmbedded(t *testing.T) {
	for _, name := range ThemeNames() {
		css, ok := ThemeCSS(name)
		if !ok {
			t.Fatalf("ThemeCSS(%q) reports missing, but it is in ThemeNames()", name)
		}
		for _, want := range []string{
			"--rst-bg", "--rst-surface", "--rst-text", "--rst-accent",
			"--rst-tone-positive-fg", "--rst-font", "--rst-radius", "--rst-shadow-pop",
			"color-scheme: light dark", "light-dark(",
			`:root[data-theme="dark"] { color-scheme: dark; }`,
			`:root[data-theme="light"] { color-scheme: light; }`,
		} {
			if !strings.Contains(string(css), want) {
				t.Errorf("themes/%s.css is missing %q", name, want)
			}
		}
		// A theme restates nothing per scheme but numbers (A4):
		// light-dark() cannot wrap a number, so the press strengths are
		// written once in :root for light and again in two blocks for
		// dark, and those blocks hold --rst-* numbers, the same numbers
		// in both, each also declared in :root. Anything else in the
		// file beyond :root and the two toggle rules is the second
		// palette block light-dark() was adopted to make impossible.
		schemeNumberBlocks(t, name, string(css))
		// day's relative-colour block (derived_test.go) nests a :root of
		// its own; outside it the palette is one block.
		_, outside := accentSupportsBlock(string(css))
		if got := strings.Count(outside, ":root {"); got != 1 {
			t.Errorf("themes/%s.css opens %d bare :root blocks, want exactly 1", name, got)
		}
		for _, prop := range []string{"--rst-bg:", "--rst-text:", "--rst-accent:", "--rst-radius:"} {
			if got := strings.Count(string(css), prop); got != 1 {
				t.Errorf("themes/%s.css declares %s %d times, want exactly 1 (one block, both schemes)", name, prop, got)
			}
		}
	}
	for _, bad := range []string{"nope", "", "day.css", "../tokens"} {
		if _, ok := ThemeCSS(bad); ok {
			t.Errorf("ThemeCSS(%q) reports a theme that is not shipped", bad)
		}
	}
}

// Both schemes are authored, never inverted. Before v2 that meant
// counting three copies of every colour block; now it means every themed
// colour is declared exactly once, as a light-dark() call with two
// distinct-or-deliberate halves. A theme that wrote a bare hex where a
// light-dark() belongs has a dark scheme that is just the light one
// showing through, which is the modern shape of the same rot.
//
// The shadows and the overlay are exempt from the light-dark()
// requirement but not from being declared: a shadow whose two schemes
// are genuinely identical (day's knob and lift) is allowed to say so
// once, and light-dark() may only wrap the colour inside a shadow value
// anyway, never the whole thing.
func TestBothSchemesAreAuthoredInEveryTheme(t *testing.T) {
	needsLightDark := []string{
		"--rst-bg", "--rst-surface", "--rst-surface-2", "--rst-line", "--rst-line-strong",
		"--rst-text", "--rst-text-muted", "--rst-text-faint",
		"--rst-accent", "--rst-accent-strong", "--rst-accent-soft", "--rst-on-accent",
		"--rst-tone-neutral-fg", "--rst-tone-neutral-bg",
		"--rst-tone-positive-fg", "--rst-tone-positive-bg",
		"--rst-tone-warning-fg", "--rst-tone-warning-bg",
		"--rst-tone-negative-fg", "--rst-tone-negative-bg",
		"--rst-overlay",
		"--rst-accent-fill", "--rst-accent-fill-hover", "--rst-accent-fill-edge", "--rst-accent-fill-edge-hover",
		"--rst-danger-fill", "--rst-danger-fill-hover", "--rst-danger-fill-edge", "--rst-danger-fill-edge-hover",
		"--rst-control-face", "--rst-control-face-hover", "--rst-control-border", "--rst-control-border-hover", "--rst-control-text-hover",
		"--rst-knob-shade", "--rst-track-off", "--rst-tint-hover", "--rst-tint-press", "--rst-row-tint-hover", "--rst-row-tint-press",
		"--rst-nav-current-bg", "--rst-nav-current-fg",
	}
	// --rst-header-rule is declared once but is NOT in needsLightDark:
	// it is derived from tokens the two schemes already split, so one
	// color-mix() (or, in plain, one var()) covers both. Wrapping a
	// derived value in light-dark() would reintroduce exactly the second
	// hand-authored colour per scheme the derivation exists to avoid.
	//
	// The depth axis's one-value tokens are here too: the numbers, the
	// transparent faces and edges (--rst-control-face-press, the ghost
	// and summary faces are transparent in two themes, so a light-dark()
	// requirement would force a colour where none is painted), and the
	// type choices. The press strengths are in neither list: they are
	// declared in :root and restated in the two dark-number blocks, and
	// schemeNumberBlocks holds those.
	declaredOnce := append([]string{
		"--rst-font", "--rst-radius", "--rst-radius-sm", "--rst-radius-pill",
		"--rst-shadow-pop", "--rst-shadow-knob", "--rst-shadow-knob-hover", "--rst-shadow-lift",
		"--rst-header-rule",
		"--rst-on-accent-fill", "--rst-on-danger-fill", "--rst-on-danger-fill-hover", "--rst-danger-hover-filter", "--rst-knob", "--rst-control-face-press",
		"--rst-ghost-edge", "--rst-ghost-face-hover", "--rst-ghost-edge-hover", "--rst-summary-face", "--rst-summary-face-hover", "--rst-summary-edge", "--rst-summary-edge-hover", "--rst-summary-radius", "--rst-tint-tap", "--rst-tint-card-hover",
		// The tile and group tints are the surface or transparent in
		// the flat themes (a tile had no hover, so its hover is its
		// surface), so they are declared once, not per scheme.
		"--rst-tint-tile-hover", "--rst-tint-tile-press", "--rst-tint-group-hover",
		"--rst-depth-hl", "--rst-depth-contact", "--rst-depth-ambient", "--rst-depth-face", "--rst-press-drop",
		"--rst-focus-edge", "--rst-focus-halo",
		"--rst-sheen-fill", "--rst-sheen-plain", "--rst-light-rim", "--rst-light-wash",
		"--rst-title-size", "--rst-title-weight", "--rst-title-track", "--rst-heading-size",
		"--rst-label-case", "--rst-label-track", "--rst-rail-bg",
		// The switch's two size sets: lengths, the same in both schemes.
		"--rst-switch-w", "--rst-switch-h", "--rst-switch-knob", "--rst-switch-touch-w", "--rst-switch-touch-h", "--rst-switch-touch-knob",
	}, needsLightDark...)

	for _, name := range ThemeNames() {
		raw, ok := ThemeCSS(name)
		if !ok {
			t.Fatalf("ThemeCSS(%q) missing", name)
		}
		// The relative-colour block redeclares a handful of day's tokens
		// (derived_test.go); the once-only count reads the file without
		// it, and the block may restate a name at most once.
		supports, css := accentSupportsBlock(string(raw))
		decl := regexp.MustCompile(`(--rst-[a-z0-9-]+)\s*:\s*([^;]+);`)
		values := map[string]string{}
		for _, m := range decl.FindAllStringSubmatch(css, -1) {
			values[m[1]] = strings.TrimSpace(m[2])
		}
		for _, prop := range declaredOnce {
			// Declarations are "<prop>: value"; uses are "var(<prop>)", so the
			// trailing colon counts declarations only.
			if got := strings.Count(css, prop+":"); got != 1 {
				t.Errorf("themes/%s.css declares %s %d times, want exactly 1", name, prop, got)
			}
			if got := strings.Count(supports, prop+":"); got > 1 {
				t.Errorf("themes/%s.css redeclares %s %d times in its relative-colour block, want at most 1", name, prop, got)
			}
		}
		for _, prop := range needsLightDark {
			// A derived value is exempt the way --rst-header-rule is: a
			// bare var() of a token declared in this theme, or a
			// color-mix(), reads tokens the schemes already split, and
			// wrapping it in light-dark() would be the second
			// hand-authored colour per scheme the derivation exists to
			// avoid. What passes here: day's tint aliases, focus edge and
			// halo, and plain's and signal's fills, which read their
			// accent. day's fills and soft ground are light-dark() pairs
			// (of relative colours, in the @supports block) and are
			// split like any other.
			if v := values[prop]; strings.HasPrefix(v, "color-mix(") {
				continue
			} else if name, _, ok := splitVar(v); ok {
				if _, declared := values[name]; !declared {
					t.Errorf("themes/%s.css: %s reads %s, which this theme does not declare", name, prop, name)
				}
				continue
			}
			light, dark, ok := splitLightDark(values[prop])
			if !ok {
				t.Errorf("themes/%s.css: %s is %q, want a whole-value light-dark(<light>, <dark>)", name, prop, values[prop])
				continue
			}
			if light == dark {
				t.Errorf("themes/%s.css: %s declares %s for both schemes; that is an inverted dark theme wearing light-dark()'s clothes", name, prop, light)
			}
		}
	}
}

// reducedMotionAllowlist names selectors that carry a transition/animation
// with no matching disable under @media (prefers-reduced-motion: reduce),
// found pre-existing at the time this gate was added. Task 5 only adds
// the gate; it does not silently fix CSS it did not write. Empty today —
// every transition tokens.css declares (rst-caret, rst-switch-track and
// its ::after, rst-tip::after) already has a reduce-block "transition:
// none" counterpart, so nothing needs listing. If a future change adds a
// transition without one, this test fails; add the selector here only
// with a comment explaining why it is deliberately left un-disabled, not
// as a way to silence the failure.
var reducedMotionAllowlist = map[string]bool{}

// braceMatchEnd returns the index of the '}' matching the '{' implicitly
// opened at css[start-1] (i.e. depth starts at 1) — tokens.css nests at
// most one level (a media query wrapping plain rules), and no selector or
// value in this file contains a literal brace, so simple depth counting
// is exact here.
func braceMatchEnd(css string, start int) int {
	depth := 1
	for j := start; j < len(css); j++ {
		switch css[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return len(css)
}

// reducedMotionBlocks returns the raw contents of every
// @media (prefers-reduced-motion: reduce) { ... } block in css, and rest
// = css with those blocks (header, braces and all) removed — so a
// transition-selector search over rest never mistakes a reduce block's
// own "transition: none" for an active, undisabled transition.
func reducedMotionBlocks(css string) (blocks []string, rest string) {
	const header = "@media (prefers-reduced-motion: reduce) {"
	var b strings.Builder
	last, idx := 0, 0
	for {
		i := strings.Index(css[idx:], header)
		if i < 0 {
			break
		}
		blockStart := idx + i
		contentStart := blockStart + len(header)
		end := braceMatchEnd(css, contentStart)
		blocks = append(blocks, css[contentStart:end])
		b.WriteString(css[last:blockStart])
		last = end + 1
		idx = end + 1
	}
	b.WriteString(css[last:])
	return blocks, b.String()
}

// leafRule is one selector plus its (brace-matched, non-nested)
// declaration body.
type leafRule struct{ selector, body string }

// leafRulePattern's selector group ([^{}]+) is greedy over everything
// since the previous rule's closing brace, which includes any comment
// sitting between the two rules — for the very first rule in the file,
// that is tokens.css's entire, ~100-line file-header comment. blockCommentPattern
// strips /* ... */ spans (across lines: (?s) makes '.' match '\n') out of
// a raw selector capture before it is trimmed and used as a map key or
// error-message value, so neither is unusably long or noisy.
var blockCommentPattern = regexp.MustCompile(`(?s)/\*.*?\*/`)

// leafRulePattern extracts every innermost selector{...} rule in css —
// this naturally includes rules nested inside an @media block (matched
// before the wrapping @media's own, still-open brace), since none of
// them nest further themselves.
var leafRulePattern = regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)

func leafRules(css string) []leafRule {
	var out []leafRule
	for _, m := range leafRulePattern.FindAllStringSubmatch(css, -1) {
		sel := blockCommentPattern.ReplaceAllString(m[1], "")
		// Fields+Join collapses any remaining internal whitespace/newlines
		// left by a stripped multi-line comment down to single spaces, on
		// top of trimming the ends.
		sel = strings.Join(strings.Fields(sel), " ")
		out = append(out, leafRule{selector: sel, body: m[2]})
	}
	return out
}

// selectorList splits a (possibly comma-separated) selector into its
// individual, trimmed selectors — ".a, .a::after" becomes [".a",
// ".a::after"], each compared for exact equality elsewhere in this file,
// never by substring: a substring check would let a new, unguarded
// "[rst-tip]" rule pass by riding on "[rst-tip]::after" already being
// listed in a reduce block, which is exactly the false negative this
// gate exists to catch.
func selectorList(sel string) []string {
	var out []string
	for _, s := range strings.Split(sel, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// motionDecl is one transition/animation declaration: the CSS property
// name and its (trimmed) value.
type motionDecl struct{ prop, val string }

// motionPropertyPattern finds every transition/animation declaration in
// a rule body and captures its value, so "transition: none" (the disable
// declaration itself) can be told apart from an actual animated
// property, and so a rule declaring both properties is not silently
// reduced to only the first FindAll would otherwise stop at.
var motionPropertyPattern = regexp.MustCompile(`(?:^|;)\s*(transition|animation)\s*:\s*([^;]+)`)

func motionDecls(body string) []motionDecl {
	var out []motionDecl
	for _, m := range motionPropertyPattern.FindAllStringSubmatch(body, -1) {
		out = append(out, motionDecl{prop: m[1], val: strings.TrimSpace(m[2])})
	}
	return out
}

// reduceIndex maps an exact selector to the set of properties some
// prefers-reduced-motion: reduce rule disables (declares "none") for
// that exact selector.
type reduceIndex map[string]map[string]bool

func buildReduceIndex(blocks []string) reduceIndex {
	idx := reduceIndex{}
	for _, block := range blocks {
		for _, rule := range leafRules(block) {
			for _, sel := range selectorList(rule.selector) {
				for _, d := range motionDecls(rule.body) {
					if d.val != "none" {
						continue
					}
					if idx[sel] == nil {
						idx[sel] = map[string]bool{}
					}
					idx[sel][d.prop] = true
				}
			}
		}
	}
	return idx
}

// TestReducedMotionDisablesEveryTransition is the motion gate (task 5):
// every selector that declares a real transition or animation outside a
// prefers-reduced-motion block must have that exact selector — not a
// selector merely containing or contained by it — disable that exact
// same property (transition disabled by "transition: none", animation by
// "animation: none") somewhere inside a
// @media (prefers-reduced-motion: reduce) block. Two failure modes this
// specifically guards against, both found by mutation during review:
// declaring a *different* motion property on an already-listed selector
// (selector reappearing is not enough — the property must actually be
// neutralized), and a new selector merely overlapping textually with one
// already covered ("[rst-tip]" vs "[rst-tip]::after") — hence the exact,
// comma-split selector match in selectorList/buildReduceIndex rather than
// a substring check.
func TestReducedMotionDisablesEveryTransition(t *testing.T) {
	assertReducedMotion(t, "Fiesta's stylesheets", string(everyFiestaRule()))
}

// Each shell's file is a stylesheet of its own, linked on its pages
// alone, and holds the phone's slide: the gate holds each to the same
// exact-selector rule, unchanged in what it accepts, so the slide
// cannot escape it.
func TestShellCSSReducedMotionDisablesEveryAnimation(t *testing.T) {
	for _, kind := range ShellNames() {
		shell, _ := ShellCSS(kind)
		assertReducedMotion(t, "shell-"+kind+".css", string(shell))
	}
}

func assertReducedMotion(t *testing.T, name, css string) {
	t.Helper()
	reduceBlocks, rest := reducedMotionBlocks(css)
	if len(reduceBlocks) == 0 {
		t.Fatal(name + " declares no @media (prefers-reduced-motion: reduce) block at all")
	}
	idx := buildReduceIndex(reduceBlocks)

	tested := 0
	for _, rule := range leafRules(rest) {
		decls := motionDecls(rule.body)
		if len(decls) == 0 {
			continue
		}
		for _, sel := range selectorList(rule.selector) {
			for _, d := range decls {
				if d.val == "none" {
					// Already disabled unconditionally; nothing to gate.
					continue
				}
				tested++
				if reducedMotionAllowlist[sel] {
					continue
				}
				if !idx[sel][d.prop] {
					t.Errorf("selector %q declares %s: %s with no exact-selector %q: none under prefers-reduced-motion: reduce (add one, or add %q to reducedMotionAllowlist with a reason)",
						sel, d.prop, d.val, d.prop+": none", sel)
				}
			}
		}
	}
	if tested == 0 {
		t.Fatal("found no transition/animation declarations to check outside reduce blocks — the parser likely broke, not that " + name + " lost every transition")
	}
}

func TestStatusPillRendersLabelAndTone(t *testing.T) {
	got := render(t, "status-pill", map[string]any{"Tone": "positive", "Label": "Published"})
	if !strings.Contains(got, `rst-tone="positive"`) {
		t.Errorf("missing tone attribute: %s", got)
	}
	if !strings.Contains(got, "Published") {
		t.Errorf("missing visible label: %s", got)
	}
}

// State is never colour alone (spec §5, addendum §4): the label is always
// real text in the output, whatever the tone.
func TestStatusPillAlwaysCarriesTextLabel(t *testing.T) {
	for _, tone := range []string{"neutral", "positive", "warning", "negative"} {
		got := render(t, "status-pill", map[string]any{"Tone": tone, "Label": "Draft"})
		if !strings.Contains(got, ">Draft<") {
			t.Errorf("tone %q rendered no text label: %s", tone, got)
		}
	}
}

// The minimal fixture: Label only. A missing Tone falls back to neutral
// rather than rendering an empty attribute.
func TestStatusPillMinimalFixture(t *testing.T) {
	got := render(t, "status-pill", map[string]any{"Label": "Draft"})
	if !strings.Contains(got, `rst-tone="neutral"`) {
		t.Errorf("missing Tone did not fall back to neutral: %s", got)
	}
	if strings.Contains(got, `rst-tone=""`) {
		t.Errorf("rendered an empty tone attribute: %s", got)
	}
}

func TestPageHeaderMinimalFixture(t *testing.T) {
	got := render(t, "page-header", map[string]any{"Title": "Posts"})
	if !strings.Contains(got, "<h1>Posts</h1>") {
		t.Errorf("missing title: %s", got)
	}
	if strings.Contains(got, "<a ") {
		t.Errorf("no action was supplied, so no link should render: %s", got)
	}
	if strings.Contains(got, "rst-page-header-sub") {
		t.Errorf("no Sub was supplied, so no subhead should render: %s", got)
	}
}

func TestPageHeaderWithSubAndAction(t *testing.T) {
	got := render(t, "page-header", map[string]any{
		"Title":       "Posts",
		"Sub":         "Everything you have written, newest first.",
		"ActionHref":  "/posts/new",
		"ActionLabel": "Write a post",
		"ActionIcon":  "plus",
	})
	for _, want := range []string{
		"<h1>Posts</h1>",
		"Everything you have written, newest first.",
		`href="/posts/new"`,
		"Write a post",
		"<svg", // the icon resolved through Funcs()
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

// The action is a link with visible text, so its accessible name is the
// text itself — the icon beside it must stay silent.
func TestPageHeaderActionIconIsAriaHidden(t *testing.T) {
	got := render(t, "page-header", map[string]any{
		"Title": "Posts", "ActionHref": "/posts/new",
		"ActionLabel": "Write a post", "ActionIcon": "plus",
	})
	if !strings.Contains(got, `aria-hidden="true"`) {
		t.Errorf("the action icon is not aria-hidden: %s", got)
	}
}

func TestEmptyStateMinimalFixture(t *testing.T) {
	got := render(t, "empty-state", map[string]any{
		"Body": "No posts yet. Your first one is a good place to start.",
	})
	if !strings.Contains(got, "No posts yet.") {
		t.Errorf("missing body: %s", got)
	}
	if strings.Contains(got, "<form") || strings.Contains(got, "<a ") {
		t.Errorf("no CTA was supplied, so none should render: %s", got)
	}
	if strings.Contains(got, "rst-empty-title") {
		t.Errorf("no Title was supplied, so no heading should render: %s", got)
	}
}

func TestEmptyStateLinkCTA(t *testing.T) {
	got := render(t, "empty-state", map[string]any{
		"Title":       "Nothing here yet",
		"Body":        "No posts yet. Your first one is a good place to start.",
		"ActionHref":  "/posts/new",
		"ActionLabel": "Write a post",
	})
	// A real heading, not a styled paragraph: styling a <p> to look like
	// a heading is WCAG 2.2 failure F2 (1.3.1) and heading navigation
	// skips it entirely.
	if !strings.Contains(got, `<h2 rst-empty-title>Nothing here yet</h2>`) {
		t.Errorf("title is not a real heading element: %s", got)
	}
	if !strings.Contains(got, `<a rst-btn="primary" href="/posts/new">Write a post</a>`) {
		t.Errorf("missing link CTA: %s", got)
	}
	if strings.Contains(got, "<form") {
		t.Errorf("a link CTA must not also render a form: %s", got)
	}
}

// The POST CTA is an ordinary form: it works with JavaScript off, and
// hidden pairs (a CSRF token among them) are entirely app-supplied.
func TestEmptyStatePostCTACarriesHiddenPairs(t *testing.T) {
	got := render(t, "empty-state", map[string]any{
		"Body":        "No posts yet, and no sample data either.",
		"PostAction":  "/posts/seed",
		"ActionLabel": "Add sample posts",
		"Hidden":      [][2]string{{"csrf", "tok-123"}, {"count", "5"}},
	})
	for _, want := range []string{
		`method="post"`, `action="/posts/seed"`,
		`<input type="hidden" name="csrf" value="tok-123">`,
		`<input type="hidden" name="count" value="5">`,
		`type="submit"`, "Add sample posts",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

// A caller that sets neither CTA, and a caller that sets a POST CTA with
// no Hidden pairs, must both render without an Execute error — ranging
// over an absent key is the classic way a partial blows up.
func TestEmptyStatePostCTAWithoutHidden(t *testing.T) {
	got := render(t, "empty-state", map[string]any{
		"Body":        "No posts yet.",
		"PostAction":  "/posts/seed",
		"ActionLabel": "Add sample posts",
	})
	if !strings.Contains(got, `action="/posts/seed"`) {
		t.Errorf("missing form action: %s", got)
	}
	if strings.Contains(got, "type=\"hidden\"") {
		t.Errorf("no Hidden pairs were supplied, so none should render: %s", got)
	}
}

func TestListBarSearchMinimalFixture(t *testing.T) {
	got := render(t, "list-bar-search", map[string]any{"Action": "/posts"})
	for _, want := range []string{
		`<search><form rst-search`, `method="get"`, `action="/posts"`,
		`type="search"`, `name="q"`, `<svg`, `type="submit"`, `</form></search>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	// <search> already carries the search role. Keeping role="search" on
	// the form as well would announce two nested search landmarks for one
	// search box, so exactly one of them may be present — and it is the
	// element, not the attribute.
	if strings.Contains(got, `role="search"`) {
		t.Errorf("<search> and role=\"search\" both present: that is two nested search landmarks: %s", got)
	}
	// No Query, no Placeholder: neither attribute should appear empty.
	if strings.Contains(got, `value=""`) || strings.Contains(got, `placeholder=""`) {
		t.Errorf("empty attributes rendered instead of being omitted: %s", got)
	}
	// Action is set in this fixture, so it should never render empty either.
	if strings.Contains(got, ` action=""`) {
		t.Errorf("empty action attribute rendered instead of being omitted: %s", got)
	}
}

// The input always has a real accessible name, whether or not the caller
// supplied a placeholder.
func TestListBarSearchInputAlwaysHasAnAccessibleName(t *testing.T) {
	bare := render(t, "list-bar-search", map[string]any{"Action": "/posts"})
	if !strings.Contains(bare, `aria-label="Search"`) {
		t.Errorf("no default accessible name on the input: %s", bare)
	}
	named := render(t, "list-bar-search", map[string]any{
		"Action": "/posts", "Placeholder": "Search posts",
	})
	if !strings.Contains(named, `aria-label="Search posts"`) {
		t.Errorf("Placeholder did not become the accessible name: %s", named)
	}
	if !strings.Contains(named, `placeholder="Search posts"`) {
		t.Errorf("missing placeholder attribute: %s", named)
	}
}

func TestListBarSearchCarriesQueryAndHidden(t *testing.T) {
	got := render(t, "list-bar-search", map[string]any{
		"Action": "/posts",
		"Query":  "release notes",
		"Hidden": [][2]string{{"sort", "newest"}},
	})
	if !strings.Contains(got, `value="release notes"`) {
		t.Errorf("query not preserved: %s", got)
	}
	if !strings.Contains(got, `<input type="hidden" name="sort" value="newest">`) {
		t.Errorf("hidden pair not preserved across the search GET: %s", got)
	}
}

// The submit control is present, is a real button, and defaults to
// "Search" — a keyboard user with JS off has to be able to submit.
func TestListSearchSubmitDefaultsAndOverrides(t *testing.T) {
	def := render(t, "list-search-submit", map[string]any{})
	if !strings.Contains(def, `<button class="rst-sr-only" type="submit">Search</button>`) {
		t.Errorf("default submit control is wrong: %s", def)
	}
	over := render(t, "list-search-submit", map[string]any{"Label": "Buscar"})
	if !strings.Contains(over, ">Buscar<") {
		t.Errorf("Label override ignored: %s", over)
	}
}

func TestListBarSearchPassesLabelThroughToSubmit(t *testing.T) {
	got := render(t, "list-bar-search", map[string]any{"Action": "/posts", "Label": "Buscar"})
	if !strings.Contains(got, ">Buscar<") {
		t.Errorf("Label did not reach list-search-submit: %s", got)
	}
}

func TestListBarWrapsTheSearchFormInAToolbarStrip(t *testing.T) {
	got := render(t, "list-bar", map[string]any{
		"SearchAction": "/posts",
		"Query":        "notes",
		"Placeholder":  "Search posts",
		"Hidden":       [][2]string{{"sort", "newest"}},
	})
	for _, want := range []string{
		`<div rst-lbar>`, `<search><form rst-search`,
		`action="/posts"`, `value="notes"`, `placeholder="Search posts"`,
		`<input type="hidden" name="sort" value="newest">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	// Without a Filter, the bar renders no dropdown — the key, not the
	// slice boundary, is now what gates it.
	if strings.Contains(got, "<details") {
		t.Errorf("list-bar rendered a dropdown without a Filter: %s", got)
	}
}

func TestListBarRendersAFilterDropdownWhenGivenOne(t *testing.T) {
	got := render(t, "list-bar", map[string]any{
		"SearchAction": "/admin/posts",
		"Filter": map[string]any{
			"Label": "All",
			"Aria":  "Filter by status: All",
			"Items": []any{
				map[string]any{"Href": "/admin/posts", "Label": "All", "Current": true},
				map[string]any{"Href": "/admin/posts?status=draft", "Label": "Drafts"},
			},
		},
	})
	for _, want := range []string{
		`<details rst-dropdown name="rst-menus">`,
		`aria-label="Filter by status: All"`,
		`<a href="/admin/posts?status=draft">Drafts</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

// A list-bar built with only its action — the minimal fixture. Every
// other key is absent, so this is where a stray empty attribute or a
// lost default would show up.
func TestListBarMinimalFixture(t *testing.T) {
	got := render(t, "list-bar", map[string]any{"SearchAction": "/posts"})
	if !strings.Contains(got, `<div rst-lbar>`) {
		t.Errorf("missing toolbar strip: %s", got)
	}
	if !strings.Contains(got, `action="/posts"`) {
		t.Errorf("missing form action: %s", got)
	}
	// The default accessible name survives the trip through list-bar's dict.
	if !strings.Contains(got, `aria-label="Search"`) {
		t.Errorf("the search input lost its default accessible name: %s", got)
	}
	if strings.Contains(got, `value=""`) || strings.Contains(got, `placeholder=""`) {
		t.Errorf("empty attributes rendered instead of being omitted: %s", got)
	}
}

func TestListRowActionMinimalFixture(t *testing.T) {
	got := render(t, "list-row-action", map[string]any{
		"Href": "/posts/1", "Main": "Release notes, August",
	})
	if !strings.Contains(got, `<a href="/posts/1">Release notes, August</a>`) {
		t.Errorf("missing primary link: %s", got)
	}
	if strings.Contains(got, "rst-row-lead") || strings.Contains(got, "rst-row-action") {
		t.Errorf("optional parts rendered without data: %s", got)
	}
	if strings.Contains(got, "rst-row-sub") {
		t.Errorf("no Sub was supplied, so no meta line should render: %s", got)
	}
}

func TestListRowActionFullFixture(t *testing.T) {
	got := render(t, "list-row-action", map[string]any{
		"Href": "/posts/1", "Main": "Release notes, August",
		"Sub":        "Published 2 August · 4 min read",
		"ActionHref": "/posts/1/edit", "ActionLabel": "Edit",
		"ActionAria": "Edit Release notes, August",
		"Lead":       "positive", "LeadInitial": "RN",
	})
	for _, want := range []string{
		`data-lead="positive"`, `aria-hidden="true"`, ">RN<",
		"Published 2 August · 4 min read",
		`href="/posts/1/edit"`, `aria-label="Edit Release notes, August"`, ">Edit<",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

// Two separate anchors, never one nested inside the other: nested
// anchors are invalid HTML and the inner one is unreachable by keyboard.
func TestListRowActionNeverNestsAnchors(t *testing.T) {
	got := render(t, "list-row-action", map[string]any{
		"Href": "/posts/1", "Main": "Release notes",
		"ActionHref": "/posts/1/edit", "ActionLabel": "Edit",
	})
	first := strings.Index(got, "<a ")
	firstClose := strings.Index(got, "</a>")
	second := strings.LastIndex(got, "<a ")
	if first == -1 || firstClose == -1 || second == first {
		t.Fatalf("expected two anchors: %s", got)
	}
	if second < firstClose {
		t.Errorf("the action anchor opens before the name anchor closes: %s", got)
	}
}

func TestPaginationRendersEveryItemKind(t *testing.T) {
	got := render(t, "pagination", map[string]any{
		"Items": []any{
			map[string]any{"Label": "Previous", "Disabled": true, "Rel": "prev"},
			map[string]any{"Label": "1", "Current": true},
			map[string]any{"Label": "2", "Href": "/posts?page=2"},
			map[string]any{"Gap": true},
			map[string]any{"Label": "9", "Href": "/posts?page=9"},
			map[string]any{"Label": "Next", "Href": "/posts?page=2", "Rel": "next"},
		},
	})
	// 2 is beside the current page, so only a wide strip shows it; the
	// ends are steps, their words kept beside the chevron a phone draws.
	for _, want := range []string{
		`aria-label="Pagination"`,
		`<span rst-pagination-disabled rst-pagination-step="prev">`,
		`<span rst-pagination-word>Previous</span></span>`,
		`<span aria-current="page">1</span>`,
		`<a href="/posts?page=2" rst-pagination-wide>2</a>`,
		`<span rst-pagination-gap aria-hidden="true">…</span>`,
		`<a href="/posts?page=9">9</a>`,
		`<a href="/posts?page=2" rst-pagination-step="next">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	// The gap item carries no Label, and a gap is never a link.
	if strings.Contains(got, `<a href="">`) {
		t.Errorf("the gap item rendered as an empty link: %s", got)
	}
}

// A strip whose items carry no Rel, as every app's did before Rel
// existed, renders exactly the markup it always did: nothing in it says
// which items are steps, so nothing is drawn as one.
func TestPaginationWithoutRelRendersAsBefore(t *testing.T) {
	got := render(t, "pagination", map[string]any{
		"Items": []any{
			map[string]any{"Label": "Previous", "Disabled": true},
			map[string]any{"Label": "1", "Current": true},
			map[string]any{"Label": "2", "Href": "/posts?page=2"},
			map[string]any{"Gap": true},
			map[string]any{"Label": "9", "Href": "/posts?page=9"},
			map[string]any{"Label": "Next", "Href": "/posts?page=2"},
		},
	})
	want := `<nav rst-pagination aria-label="Pagination"><span rst-pagination-disabled>Previous</span><span aria-current="page">1</span><a href="/posts?page=2">2</a><span rst-pagination-gap aria-hidden="true">…</span><a href="/posts?page=9">9</a><a href="/posts?page=2">Next</a>` + "\n</nav>"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// The current page is marked in the accessibility tree, not only in the
// stylesheet.
func TestPaginationCurrentPageIsNotColourAlone(t *testing.T) {
	got := render(t, "pagination", map[string]any{
		"Items": []any{map[string]any{"Label": "3", "Current": true}},
	})
	if !strings.Contains(got, `aria-current="page"`) {
		t.Errorf("current page carries no aria-current: %s", got)
	}
}

func TestPaginationLabelOverride(t *testing.T) {
	got := render(t, "pagination", map[string]any{
		"Label": "Paginación",
		"Items": []any{map[string]any{"Label": "1", "Current": true}},
	})
	if !strings.Contains(got, `aria-label="Paginación"`) {
		t.Errorf("Label override ignored: %s", got)
	}
}

// An empty page strip must render an empty nav, not an Execute error.
func TestPaginationWithNoItems(t *testing.T) {
	got := render(t, "pagination", map[string]any{})
	if !strings.Contains(got, `<nav rst-pagination`) {
		t.Errorf("missing nav: %s", got)
	}
	if strings.Contains(got, "<a ") {
		t.Errorf("no items were supplied, so no links should render: %s", got)
	}
}

func TestMeterClampsAndAlwaysShowsTheNumber(t *testing.T) {
	over := render(t, "meter", map[string]any{"Percent": 140, "Text": "7/5"})
	if !strings.Contains(over, `value="100"`) {
		t.Errorf("percent not clamped high: %s", over)
	}
	under := render(t, "meter", map[string]any{"Percent": -3, "Text": "0/5"})
	if !strings.Contains(under, `value="0"`) {
		t.Errorf("percent not clamped low: %s", under)
	}
	if !strings.Contains(over, `<span rst-meter-num>7/5</span>`) {
		t.Errorf("the fraction text is the accessible value and must render: %s", over)
	}
}

// The bar is a native <meter> now, and these are the three things about
// that which are decisions rather than syntax.
//
// The range is declared, because a <meter> with no max defaults to 1 and
// a value of 82 then pins to full — the bar would read "completely full"
// at every percentage over 1 and nobody would see anything wrong until
// they compared two of them.
//
// It is hidden from assistive technology on purpose: role="meter" wants
// an accessible name, the only name available is the fraction rendered
// beside it, and naming it that announces the same thing twice. The text
// is the accessible carrier and the element is the machine-readable
// half. See the partial's comment, and §6-v2.4 on <data>.
//
// And the fraction is still text, which is the rule that predates all of
// this: state is never carried by a graphic alone.
func TestMeterIsANativeElementWithADeclaredRange(t *testing.T) {
	got := render(t, "meter", map[string]any{"Percent": 82, "Text": "412 / 500"})
	for _, want := range []string{
		`<meter rst-meter-bar value="82" min="0" max="100" aria-hidden="true">`,
		`<span rst-meter-num>412 / 500</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "--rst-meter-fill") {
		t.Errorf("the old span-and-<i> fill is still being written; an app styling it would be styling nothing: %s", got)
	}
}

// A running job's Percent is additive, and both halves of that are
// asserted: with it there is a native <progress>, and without it the
// fragment is byte-for-byte what it was before the key existed. The
// second is the one that keeps this from being a redesign — most jobs
// cannot say how far along they are, and a spinner plus a sentence is
// the honest rendering of that.
func TestJobStatusDrawsADeterminateBarOnlyWhenItCan(t *testing.T) {
	with := render(t, "job-status", map[string]any{
		"Name": "Import", "Status": "running", "Progress": "128 of 400", "Percent": 32,
		"PollURL": "/jobs/1/fragment", "PollSeconds": 2,
	})
	if want := `<progress rst-job-bar value="32" min="0" max="100" aria-hidden="true">`; !strings.Contains(with, want) {
		t.Errorf("a job that knows how far it is does not draw a bar.\nwant %q\ngot  %s", want, with)
	}
	if !strings.Contains(with, "128 of 400") {
		t.Errorf("Progress is the text that carries the meaning and must still render: %s", with)
	}

	without := render(t, "job-status", map[string]any{
		"Name": "Import", "Status": "running", "Progress": "128 of 400",
		"PollURL": "/jobs/1/fragment", "PollSeconds": 2,
	})
	if strings.Contains(without, "<progress") {
		t.Errorf("a job with no Percent must draw no bar; an empty one would claim a measurement nobody has: %s", without)
	}
	if !strings.Contains(without, "rst-spin") {
		t.Errorf("the spinner is what a running job of unknown length shows, and it has gone: %s", without)
	}
	// The spinner stays even when the bar is there: it means the page is
	// still asking, which is a different fact from how far along the job
	// is, and a poll can stop while a job is mid-flight.
	if !strings.Contains(with, "rst-spin") {
		t.Errorf("the bar replaced the spinner; they say different things and both are true while a job runs: %s", with)
	}
}

func TestCalloutTones(t *testing.T) {
	for tone, iconFrag := range map[string]string{
		"info": "M12 16v-4", "positive": "m9 12 2 2 4-4",
		"warning": "M12 9v4", "negative": "m15 9-6 6",
	} {
		got := render(t, "callout", map[string]any{"Tone": tone, "Body": "b"})
		if !strings.Contains(got, `rst-tone="`+tone+`"`) || !strings.Contains(got, iconFrag) {
			t.Errorf("tone %s: wrong attribute or icon: %s", tone, got)
		}
	}
	plain := render(t, "callout", map[string]any{"Body": "b"})
	if !strings.Contains(plain, `rst-tone="info"`) {
		t.Errorf("default tone is info: %s", plain)
	}
	if strings.Contains(plain, `role="alert"`) {
		t.Errorf("role=alert must be opt-in: %s", plain)
	}
	alert := render(t, "callout", map[string]any{"Body": "b", "Alert": true})
	if !strings.Contains(alert, `role="alert"`) {
		t.Errorf("Alert did not add role=alert: %s", alert)
	}
}

func TestPersonAvatarIsDecorationOnly(t *testing.T) {
	got := render(t, "person", fixtureFor(t, "person"))
	if !strings.Contains(got, `aria-hidden="true"`) {
		t.Errorf("avatar must be aria-hidden: %s", got)
	}
	empty := render(t, "person", map[string]any{"Href": "/x", "Name": "N"})
	if !strings.Contains(empty, `rst-person-av="empty"`) {
		t.Errorf("missing Initial renders the empty-avatar state: %s", empty)
	}
}

// allPartials is the shipped set, with a fixture exercising every
// optional field at once. Every href is deliberately relative: the
// self-containment check below bans absolute URLs outright, so anything
// absolute in the output came from a partial rather than a caller.
func allPartials() []struct {
	Name string
	Data map[string]any
} {
	return []struct {
		Name string
		Data map[string]any
	}{
		{"page-header", map[string]any{
			"Title": "Posts", "Sub": "Everything you have written, newest first.",
			"ActionHref": "/posts/new", "ActionLabel": "Write a post", "ActionIcon": "plus",
		}},
		{"list-bar", map[string]any{
			"SearchAction": "/posts", "Query": "release", "Placeholder": "Search posts",
			"Hidden": [][2]string{{"sort", "newest"}},
		}},
		{"list-bar-search", map[string]any{
			"Action": "/posts", "Query": "release", "Placeholder": "Search posts",
			"Hidden": [][2]string{{"sort", "newest"}}, "Label": "Search posts",
		}},
		{"list-search-submit", map[string]any{"Label": "Search posts"}},
		{"list-row-action", map[string]any{
			"Href": "/posts/1", "Main": "Release notes, August",
			"Sub":        "Published 2 August · 4 min read",
			"ActionHref": "/posts/1/edit", "ActionLabel": "Edit",
			"ActionAria": "Edit Release notes, August",
			"Lead":       "accent", "LeadInitial": "RN",
		}},
		{"row-menu", map[string]any{
			"Name": "Grace Hopper",
			"Items": []any{
				map[string]any{"Label": "Edit", "Href": "/orders/AB3PX/edit"},
				map[string]any{"Label": "Archive", "Action": "/orders/AB3PX/archive", "Hidden": [][2]string{{"state", "archived"}}},
				map[string]any{"Label": "Delete order…", "Href": "/orders/AB3PX/delete", "Danger": true},
			},
		}},
		{"status-pill", map[string]any{"Tone": "positive", "Label": "Published"}},
		{"empty-state", map[string]any{
			"Title": "Nothing here yet", "Body": "No posts yet. Your first one is a good place to start.",
			"PostAction": "/posts/seed", "ActionLabel": "Add sample posts",
			"Hidden": [][2]string{{"csrf", "tok-123"}},
		}},
		{"pagination", map[string]any{
			"Label": "Pagination",
			"Items": []any{
				map[string]any{"Label": "Previous", "Disabled": true, "Rel": "prev"},
				map[string]any{"Label": "1", "Current": true},
				map[string]any{"Label": "2", "Href": "/posts?page=2"},
				map[string]any{"Gap": true},
				map[string]any{"Label": "9", "Href": "/posts?page=9"},
				map[string]any{"Label": "Next", "Href": "/posts?page=2", "Rel": "next"},
			},
		}},
		{"badge", map[string]any{"Label": "Draft"}},
		{"meter", map[string]any{"Percent": 82, "Text": "412/500"}},
		{"person", map[string]any{
			"Href": "/people/1", "Name": "Grace Hopper", "Email": "grace@example.com", "Initial": "G",
		}},
		{"callout", map[string]any{
			"Tone": "warning", "Title": "Connect payments to start selling",
			"Body": "Your event is live but can't take payment yet.",
		}},
		{"detail-list", map[string]any{
			"Items": []any{
				map[string]any{"Label": "Audience", "Value": "Members"},
				map[string]any{"Label": "Main page", "Value": "No"},
			},
		}},
		{"field", map[string]any{
			"ID": "email", "Name": "email", "Label": "Email", "Type": "email",
			"Required": true, "Help": "We'll never share this.",
		}},
		{"field-select", map[string]any{
			"ID": "role", "Name": "role", "Label": "Role",
			"Options": []any{
				map[string]any{"Value": "admin", "Label": "Admin", "Selected": true},
				map[string]any{"Value": "member", "Label": "Member"},
			},
		}},
		{"field-textarea", map[string]any{
			"Name": "bio", "Label": "Bio", "Rows": 4,
			"Hint": "Shown on your profile.",
		}},
		{"rte-field", map[string]any{
			"Name": "body", "Label": "Body", "Rows": 8,
			"Editor": rte.Field{}, "Value": "<p>Hello</p>",
			"Hint": "Shown on the post.",
		}},
		{"field-text", map[string]any{
			"Name": "title", "Label": "Title", "Hint": "Shown in the list.",
		}},
		{"dropdown", map[string]any{
			"Label": "Sort",
			"Items": []any{map[string]any{"Href": "/x", "Label": "Newest"}},
		}},
		{"form-foot", map[string]any{
			"Submit": "Save", "CancelHref": "/admin/posts", "CancelLabel": "Back to posts",
		}},
		{"field-check", map[string]any{
			"Name": "notify", "Label": "Email me about replies", "Checked": true,
		}},
		{"choice-field", map[string]any{
			"Legend": "Plan", "Name": "plan",
			"Options": []any{
				map[string]any{"Value": "free", "Title": "Free", "Desc": "Good to start."},
				map[string]any{"Value": "pro", "Title": "Pro", "Desc": "For growing teams.", "Checked": true},
			},
		}},
		{"seg-tabs", map[string]any{
			"Label": "Sections",
			"Items": []any{
				map[string]any{"Label": "Basics", "Href": "?tab=basics", "Current": true},
				map[string]any{"Label": "Advanced", "Href": "?tab=advanced"},
			},
		}},
		{"confirm-form", map[string]any{
			"Action": "/orders/1/refund", "Label": "Refund €10.00", "Danger": true,
			// [][2]string, caller order — csrf first, deliberately: see
			// confirm-form.html's Hidden doc comment for why the map shape
			// this used to take is a real footgun (silent CSRF-token loss),
			// not just a stylistic mismatch with the rest of the library.
			"Hidden": [][2]string{{"csrf", "tok"}, {"id", "42"}}, "CancelHref": "/orders/1",
		}},
		{"back-nav", map[string]any{"Href": "/orders/1", "Label": "Order AB3PX"}},
		{"bulk-bar", map[string]any{
			"DoneHref": "/orders", "DoneLabel": "Done selecting",
			"Count":        "3 selected",
			"EscalateHref": "/orders?select=all", "EscalateLabel": "Select all 412 matching",
			"MenuLabel": "Actions",
			"Actions": []any{
				map[string]any{"Value": "export", "Label": "Export"},
				map[string]any{"Value": "refund", "Label": "Refund…", "Danger": true},
			},
		}},
		{"media-grid", map[string]any{
			"Items": []any{
				map[string]any{
					"Src": "/images/4471.png", "Name": "Checkout, step 2",
					"Desc": "The payment step, with the card form open.", "Meta": "1280 × 3200 · 412 KB",
					"Href": "/images/4471", "Width": 1280, "Height": 3200,
					"Select": "4471", "Selected": true,
					"Menu": []any{
						map[string]any{"Label": "Edit", "Href": "/images/4471/edit"},
						map[string]any{"Label": "Delete image…", "Href": "/images/4471/delete", "Danger": true},
					},
				},
				map[string]any{
					"Src": "/images/4472.svg", "Name": "Harbour logo", "Alt": "Harbour",
					"Fit": "contain", "Href": "/images/4472", "Select": "4472",
				},
			},
		}},
		{"scheme-menu", map[string]any{"Scheme": "dark", "Return": "/orders"}},
		{"actor", map[string]any{"Actor": rastrillo.Actor{Subject: "7", Agent: "Claude"}}},
		{"api-tokens", tokensData(tokensCreatedPage())},
		{"error-page", map[string]any{
			"Status": 500, "Ref": "k3f9tq", "HomeHref": "/", "BackHref": "/orders",
		}},
		{"field-date", map[string]any{
			"Name": "published_on", "Label": "Published on", "Value": "2026-08-28",
			"Required": true, "Hint": "The day it goes live.", "Error": "Pick a date.",
			"Min": "2026-01-01", "Max": "2026-12-31",
		}},
		{"field-time", map[string]any{
			"Name": "doors", "Label": "Doors open", "Value": "19:30",
			"Required": true, "Hint": "Local time.", "Error": "Pick a time.",
			"Min": "09:00", "Max": "23:00",
		}},
		{"field-datetime", map[string]any{
			// Deliberately not "starts_at": the daterange fixture below
			// uses that Name, and TestRenderEverythingSmoke renders every
			// fixture into one document, where two fields sharing a Name
			// would share ids too.
			"Name": "published_at", "Label": "Publish at", "Value": "2026-08-28T19:30",
			"Required": true, "Hint": "When it goes live.", "Error": "Pick a time.",
			"Min": "2026-01-01T00:00", "Max": "2026-12-31T23:59",
		}},
		{"field-daterange", map[string]any{
			"Legend": "When", "Seed": "session",
			"Start": map[string]any{"Name": "starts_at", "Label": "Starts", "Value": "2026-08-28T19:30"},
			"End":   map[string]any{"Name": "ends_at", "Label": "Ends", "Error": "The end comes before the start."},
		}},
		{"field-url", map[string]any{
			// No scheme in the Value: TestRenderedPartialsAreSelfContained
			// fails on any "https://" in rendered output, and an echo of
			// what was typed is the common re-render anyway.
			"Name": "website", "Label": "Website", "Value": "brightwater.example/pricing",
			"Required": true, "Hint": "Where people can read more.", "Error": "Enter a web address, like example.com.",
		}},
		{"field-money", map[string]any{
			// The re-render of a refused POST: "12,.50" is what an en
			// field really refuses with this error, and text the person
			// typed is echoed with no seed (spec §5.3). A non-empty seed
			// is TestFieldMoneyPartial's.
			"Name": "ticket_price", "Label": "Ticket price", "Value": "12,.50", "Locale": "en", "Currency": "EUR", "Seed": "",
			"Required": true, "Hint": "For example, 12.50 or €12.50.", "Error": "Use a point for decimals, like 12.50.",
		}},
		{"field-number", map[string]any{
			// The re-render of a refused POST, as field-money's above.
			"Name": "seats", "Label": "Seats", "Value": "1.500", "Locale": "en",
			"Required": true, "Hint": "For example, 1200.5.",
			"Error": "This could be 1.5 or 1500. Enter the one you mean.",
		}},
		{"field-name", map[string]any{
			"Name": "holder", "Label": "Your name",
			"Value": "Antonia Alzamora Silmon", "Locale": "es",
			"Parts": names.Parts{Given: "Antonia", Middle: "Alzamora",
				Family: "Silmon", Edited: true},
			"Required": true, "Hint": "As you write it.",
			"Error": "Enter your name.",
		}},
		{"signin", map[string]any{
			"State": auth.SigninState{Step: auth.StepAsk, BeginPath: "/signin", ForgetPath: "/signin/forget", Address: "grace@example.com"},
			"Brand": map[string]any{
				"Name": "Harbour", "Pitch": "Moorings and berths, booked in a minute.",
				"Mark": template.HTML(`<svg viewBox="0 0 24 24" aria-hidden="true" focusable="false"><circle cx="12" cy="12" r="9"/></svg>`),
			},
		}},
		{"signin-title", map[string]any{"State": auth.SigninState{Step: auth.StepSent}, "Brand": map[string]any{"Name": "Harbour"}}},
	}
}

// fixtureFor looks one fixture up by partial name. Assertions never index
// allPartials() positionally: reordering that slice would otherwise
// silently re-point a test at a different partial and still pass.
func fixtureFor(t *testing.T, name string) map[string]any {
	t.Helper()
	for _, p := range allPartials() {
		if p.Name == name {
			return p.Data
		}
	}
	t.Fatalf("no fixture defined for partial %q", name)
	return nil
}

// T threading (task 5, §10): a partial's hardcoded-English default now
// resolves through T, which Funcs binds to the framework base catalog —
// and FuncsWith lets an app rebind every one of those defaults at once,
// e.g. to a request-scoped rastrillo.T lookup, without touching the
// partials themselves.
func TestUIDefaultsResolveAndRebind(t *testing.T) {
	got := render(t, "pagination", map[string]any{})
	if !strings.Contains(got, `aria-label="Pagination"`) {
		t.Errorf("default label lost: %s", got)
	}
	// list-bar-search's aria-label default reuses rastrillo.ui.search_submit
	// (see basecatalog.go) rather than a key of its own — resolve and
	// rebind it the same way, so that reuse is actually exercised.
	if got := render(t, "list-bar-search", map[string]any{}); !strings.Contains(got, `aria-label="Search"`) {
		t.Errorf("default aria-label lost: %s", got)
	}
	// bulk-bar's DoneLabel default (rastrillo.ui.done) — without it the
	// icon-only close link would render aria-label="".
	if got := render(t, "bulk-bar", map[string]any{"DoneHref": "/orders", "Count": "3 selected", "MenuLabel": "Actions"}); !strings.Contains(got, `aria-label="Done selecting"`) {
		t.Errorf("default DoneLabel lost: %s", got)
	}
	// FuncsWith rebinds every default.
	tmpl := template.Must(template.New("").Funcs(FuncsWith(func(key string, _ ...any) string {
		return "X-" + key
	})).ParseFS(Templates(), "*.html"))
	var buf strings.Builder
	if err := tmpl.ExecuteTemplate(&buf, "pagination", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `aria-label="X-rastrillo.ui.pagination"`) {
		t.Errorf("FuncsWith did not rebind T: %s", buf.String())
	}
	buf.Reset()
	if err := tmpl.ExecuteTemplate(&buf, "list-bar-search", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `aria-label="X-rastrillo.ui.search_submit"`) {
		t.Errorf("FuncsWith did not rebind list-bar-search's aria-label default: %s", buf.String())
	}
	buf.Reset()
	if err := tmpl.ExecuteTemplate(&buf, "bulk-bar", map[string]any{"DoneHref": "/orders", "Count": "3 selected", "MenuLabel": "Actions"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `aria-label="X-rastrillo.ui.done"`) {
		t.Errorf("FuncsWith did not rebind bulk-bar's DoneLabel default: %s", buf.String())
	}
}

// A caller-supplied value always wins over T's default — the T threading
// must never override an explicit Label/CancelLabel/Placeholder.
func TestUIDefaultsYieldToExplicitValues(t *testing.T) {
	if got := render(t, "pagination", map[string]any{"Label": "Paginación"}); !strings.Contains(got, `aria-label="Paginación"`) {
		t.Errorf("explicit Label lost to T's default: %s", got)
	}
	if got := render(t, "list-search-submit", map[string]any{"Label": "Buscar"}); !strings.Contains(got, ">Buscar<") {
		t.Errorf("explicit Label lost to T's default: %s", got)
	}
	if got := render(t, "list-bar-search", map[string]any{"Placeholder": "Buscar entradas"}); !strings.Contains(got, `aria-label="Buscar entradas"`) {
		t.Errorf("explicit Placeholder lost to T's default: %s", got)
	}
	if got := render(t, "bulk-bar", map[string]any{
		"DoneHref": "/orders", "DoneLabel": "Terminar selección", "Count": "3 selected", "MenuLabel": "Actions",
	}); !strings.Contains(got, `aria-label="Terminar selección"`) {
		t.Errorf("explicit DoneLabel lost to T's default: %s", got)
	}
	got := render(t, "confirm-form", map[string]any{
		"Action": "/x", "Label": "Delete", "CancelHref": "/x", "CancelLabel": "Never mind",
	})
	if !strings.Contains(got, ">Never mind</a>") {
		t.Errorf("explicit CancelLabel lost to T's default: %s", got)
	}
}

// All partials are present and named exactly as documented.
func TestAllPartialsAreDefined(t *testing.T) {
	tmpl := parseAll(t)
	want := []string{
		"page-header", "list-bar", "list-bar-search", "list-search-submit",
		"list-row-action", "status-pill", "empty-state", "pagination",
		"badge", "meter", "person", "callout", "detail-list", "dropdown",
		"field", "field-select", "field-text", "field-textarea", "rte-field",
		"field-check", "choice-field", "seg-tabs",
		"confirm-form", "back-nav", "notice", "form-error", "form-foot", "bulk-bar", "job-status",
		"locale-menu", "scheme-menu", "error-page",
		"field-date", "field-time", "field-datetime", "field-daterange",
		"field-url", "signin", "signin-title", "row-menu", "field-money",
		"field-number", "field-name",
		"media-grid", "stat", "actor", "api-tokens",
	}
	for _, name := range want {
		if tmpl.Lookup(name) == nil {
			t.Errorf("partial %q is not defined", name)
		}
	}
	if len(want) != 47 {
		t.Fatalf("the shipped set is 47 partials, this list has %d", len(want))
	}
}

// Rendered output reaches nothing outside the page: no off-origin fetch,
// no script, no remote asset. Mirrors icons_test.go's
// TestVendoredIconsAreSelfContained, adapted from one SVG string to one
// rendered partial's HTML.
func TestRenderedPartialsAreSelfContained(t *testing.T) {
	for _, p := range allPartials() {
		got := render(t, p.Name, p.Data)
		for _, bad := range reachesOutside(got) {
			t.Errorf("partial %q reaches outside the page (%q):\n%s", p.Name,
				bad, got)
		}
		// An image is the one fetch a partial legitimately asks for:
		// media-grid draws the app's own pictures. The address is the
		// caller's, so the bar is on the attribute rather than the
		// element: a path on the page's own origin, never a scheme or
		// a protocol-relative host.
		for _, m := range srcAttr.FindAllStringSubmatch(got, -1) {
			if v := m[1]; !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") {
				t.Errorf("partial %q loads %q, which is not a path on the page's origin:\n%s", p.Name, v, got)
			}
		}
	}
}

var srcAttr = regexp.MustCompile(`\bsrc="([^"]*)"`)

// reachesOutside lists what a rendered partial contains that could make
// the browser fetch from, or run code from, somewhere else.
//
// The two scheme checks, "http://" and "https://", skip the values of
// data-* attributes. This test guards against remote fetches, and a
// browser never fetches a data attribute: it is a string the page's own
// script may read. rte-field puts a sentence there that names the schemes
// a link may start with ("Start the address with https://, http:// or
// mailto:"), and that is the approved copy. Everything else, including
// the same scheme in an href, a src, any other attribute or the text of
// the page, still counts, and every other check applies to the whole
// output.
//
// The check fails closed by construction: it runs on the raw source, with
// only the genuine data-* attribute values blanked out (see
// withoutDataValues), never on a normalised reading of it. A reading that
// drops a duplicate attribute, or stops at malformed markup, would hide
// exactly the things this test exists to find.
func reachesOutside(src string) []string {
	var found []string
	checked := withoutDataValues(src)
	for _, bad := range []string{"http://", "https://"} {
		if strings.Contains(checked, bad) {
			found = append(found, bad)
		}
	}
	for _, bad := range []string{
		"//cdn", "<script", "<iframe", "<link ", "url(", "xlink:href",
		"@import",
	} {
		if strings.Contains(src, bad) {
			found = append(found, bad)
		}
	}
	return found
}

// withoutDataValues is src with the value of every data-* attribute taken
// out and everything else kept byte for byte. The tokenizer only says
// where each tag starts and ends; the attributes are found in the tag's
// own raw text, so a duplicated attribute, odd quoting or a data-looking
// word in text or in another attribute's value stay visible.
//
// If the tokenizer stops before the end of the input for any reason but a
// clean EOF, or the pieces it hands back do not add up to the input, what
// it did not examine is kept whole, so it is checked in full.
func withoutDataValues(src string) string {
	tokens := xhtml.NewTokenizer(strings.NewReader(src))
	var out, seen strings.Builder
	for {
		tt := tokens.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		raw := string(tokens.Raw()) // copied: the tokenizer reuses its buffer
		seen.WriteString(raw)
		if tt == xhtml.StartTagToken || tt == xhtml.SelfClosingTagToken {
			raw = blankDataValues(raw)
		}
		out.WriteString(raw)
	}
	count := seen.Len()
	if count > len(src) || seen.String() != src[:count] {
		return src
	}
	out.WriteString(src[count:])
	return out.String()
}

// blankDataValues takes the value out of each data-* attribute in one
// start tag's raw text, reading the attributes the way the HTML syntax
// does: a name, then optionally "=" and a double-quoted, single-quoted or
// unquoted value. Anything it cannot read as that is left as it was.
func blankDataValues(tag string) string {
	isSpace := func(char byte) bool {
		return char == ' ' || char == '\t' || char == '\n' || char == '\r' ||
			char == '\f'
	}
	var out strings.Builder
	index := 0
	// The tag name, "<p".
	for index < len(tag) && !isSpace(tag[index]) && tag[index] != '>' &&
		tag[index] != '/' {
		index++
	}
	out.WriteString(tag[:index])
	for index < len(tag) {
		// Whitespace and slashes between attributes.
		start := index
		for index < len(tag) && (isSpace(tag[index]) || tag[index] == '/') {
			index++
		}
		out.WriteString(tag[start:index])
		if index >= len(tag) || tag[index] == '>' {
			break
		}
		// The name runs to whitespace, "=", "/" or ">" (a leading "=" is
		// part of the name, as in the spec).
		start = index
		index++
		for index < len(tag) && !isSpace(tag[index]) && tag[index] != '=' &&
			tag[index] != '/' && tag[index] != '>' {
			index++
		}
		name := tag[start:index]
		out.WriteString(name)
		end := index
		for end < len(tag) && isSpace(tag[end]) {
			end++
		}
		if end >= len(tag) || tag[end] != '=' {
			continue // no value
		}
		end++
		for end < len(tag) && isSpace(tag[end]) {
			end++
		}
		vstart := end
		switch {
		case end < len(tag) && (tag[end] == '"' || tag[end] == '\''):
			quote := tag[end]
			end++
			for end < len(tag) && tag[end] != quote {
				end++
			}
			if end < len(tag) {
				end++ // the closing quote
			}
		default:
			for end < len(tag) && !isSpace(tag[end]) && tag[end] != '>' {
				end++
			}
		}
		if strings.HasPrefix(strings.ToLower(name), "data-") {
			out.WriteString(tag[index:vstart]) // the "=" and any spaces
			// the value itself is dropped
		} else {
			out.WriteString(tag[index:end])
		}
		index = end
	}
	out.WriteString(tag[index:])
	return out.String()
}

// The data-* exemption is exactly that wide: a scheme in a data value
// passes, and the same scheme anywhere a browser could fetch it does not.
func TestSelfContainedCheckExemptsOnlyDataAttributeSchemes(t *testing.T) {
	for _, testCase := range []struct {
		name, html string
		want       []string
	}{
		{"data value", `<textarea data-rst-rte-link-invalid="Start with ` +
			`https://, http:// or mailto:"></textarea>`, nil},
		{"data value then plain attribute",
			`<p data-a="https://x" title="ok">hi</p>`, nil},
		{"href", `<a href="https://example.com">x</a>`, []string{"https://"}},
		{"src", `<img src="http://example.com/a.png">`, []string{"http://"}},
		{"text", `<p>see https://example.com</p>`, []string{"https://"}},
		{"data value does not hide a later href",
			`<a data-a="https://x" href="https://y">x</a>`,
			[]string{"https://"}},
		{"title is not data", `<p title="https://x">x</p>`,
			[]string{"https://"}},
		{"text that looks like a data attribute",
			`<p>see data-x="https://y"</p>`, []string{"https://"}},
		{"single-quoted title that contains one",
			`<p title='a data-x="https://y"'>x</p>`, []string{"https://"}},
		{"a data- lookalike that is not an attribute name",
			`<p aria-data-x="https://y">x</p>`, []string{"https://"}},
		{"inside a textarea", `<textarea data-a="ok">see https://y</textarea>`,
			[]string{"https://"}},
		{"data value, single-quoted", `<p data-a='Start with https://'>x</p>`,
			nil},
		{"data value, unquoted", `<p data-a=https://y class=c>x</p>`, nil},
		{"data value on a self-closing tag", `<br data-a="https://y"/>`, nil},
		{"two data values and a boolean attribute",
			`<p hidden data-a="https://y" data-b='http://z'>x</p>`, nil},
		// What a normalised reading of the markup would have missed.
		{"duplicate attribute the tokenizer drops",
			`<p title="ok" title="https://x">x</p>`, []string{"https://"}},
		{"duplicate data attribute, then a real one",
			`<p data-a="ok" title="https://x" data-a="y">x</p>`,
			[]string{"https://"}},
		{"unfinished tag", `<p title="https://x"`, []string{"https://"}},
		{"unfinished tag after a data value", `<p data-a="ok" title="https://x`,
			[]string{"https://"}},
		{"unterminated data value hides nothing after it",
			`<p data-a="ok>https://x`, []string{"https://"}},
		{"text after a clean tag", `<p data-a="ok"></p>see http://x`,
			[]string{"http://"}},
		{"script in a data value still fails", `<p data-a="<script>">x</p>`,
			[]string{"<script"}},
		{"url( in a data value still fails", `<p data-a="url(x)">x</p>`,
			[]string{"url("}},
	} {
		got := reachesOutside(testCase.html)
		if strings.Join(got, ",") != strings.Join(testCase.want, ",") {
			t.Errorf("%s: reachesOutside(%s) = %v, want %v", testCase.name,
				testCase.html, got, testCase.want)
		}
	}
}

// The one non-partial asset this package ships gets the same bar as the
// partials and the vendored icons.
func TestTokensCSSIsSelfContained(t *testing.T) {
	reachOut := []string{"@import", "url(", "http://", "https://", "//fonts", "src:"}
	css := string(everyFiestaRule())
	for _, bad := range reachOut {
		if strings.Contains(css, bad) {
			t.Errorf("tokens.css reaches outside the page (%q)", bad)
		}
	}
	// The promise spans both scaffolded stylesheets: a theme is where a
	// webfont would be most tempting, and it is exactly as banned there.
	for _, name := range ThemeNames() {
		theme, ok := ThemeCSS(name)
		if !ok {
			t.Fatalf("ThemeCSS(%q) missing", name)
		}
		for _, bad := range reachOut {
			if strings.Contains(string(theme), bad) {
				t.Errorf("themes/%s.css reaches outside the page (%q)", name, bad)
			}
		}
	}
}

// A var() naming a token nobody declares resolves to the property's
// initial value with no error anywhere — the date picker's muted text
// shipped as full-strength body colour that way, through a misspelt
// --rst-muted. So every fallback-less reference in tokens.css must be
// declared by tokens.css itself or by every theme; a reference that
// carries a fallback is an app-settable hook (--rst-cols) and is fine
// undeclared.
func TestEveryTokenReferenceIsDeclared(t *testing.T) {
	decl := regexp.MustCompile(`(--rst-[a-z0-9-]+)\s*:`)
	ref := regexp.MustCompile(`var\((--rst-[a-z0-9-]+)\s*\)`)
	// Comments out first: a "--rst-x:" in prose would otherwise count as
	// a declaration, and these files are mostly prose.
	comment := regexp.MustCompile(`(?s)/\*.*?\*/`)
	strip := func(b []byte) string { return comment.ReplaceAllString(string(b), "") }
	tokens := strip(everyFiestaRule())
	declared := map[string]bool{}
	for _, m := range decl.FindAllStringSubmatch(tokens, -1) {
		declared[m[1]] = true
	}
	inEvery := map[string]int{}
	for _, name := range ThemeNames() {
		theme, _ := ThemeCSS(name)
		seen := map[string]bool{}
		for _, m := range decl.FindAllStringSubmatch(strip(theme), -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				inEvery[m[1]]++
			}
		}
	}
	for tok, n := range inEvery {
		if n == len(ThemeNames()) {
			declared[tok] = true
		}
	}
	// A theme derives tokens from tokens (--rst-header-rule mixes the
	// accent), so its references are held to the same bar.
	sources := map[string]string{"tokens.css": tokens}
	for _, name := range ThemeNames() {
		theme, _ := ThemeCSS(name)
		sources["themes/"+name+".css"] = strip(theme)
	}
	for file, css := range sources {
		reported := map[string]bool{}
		for _, m := range ref.FindAllStringSubmatch(css, -1) {
			if !declared[m[1]] && !reported[m[1]] {
				reported[m[1]] = true
				t.Errorf("%s uses var(%s), which neither tokens.css nor every theme declares", file, m[1])
			}
		}
	}
}

// Every interactive element renders with a real accessible name
// (spec §10). Checked here rather than per-partial so a new partial
// cannot quietly opt out.
func TestEveryControlHasAnAccessibleName(t *testing.T) {
	search := render(t, "list-bar-search", fixtureFor(t, "list-bar-search"))
	if !strings.Contains(search, "aria-label=") {
		t.Errorf("the search input has no accessible name: %s", search)
	}
	if !strings.Contains(search, `type="submit">Search posts</button>`) {
		t.Errorf("the submit control has no text: %s", search)
	}
	row := render(t, "list-row-action", fixtureFor(t, "list-row-action"))
	if !strings.Contains(row, `aria-label="Edit Release notes, August"`) {
		t.Errorf("the row action pill has no disambiguating name: %s", row)
	}
	page := render(t, "pagination", fixtureFor(t, "pagination"))
	if !strings.Contains(page, `aria-label="Pagination"`) {
		t.Errorf("the pagination nav has no accessible name: %s", page)
	}
	field := render(t, "field", fixtureFor(t, "field"))
	if !strings.Contains(field, `<label rst-field-label for="email">`) {
		t.Errorf("the field's input has no wired label: %s", field)
	}
	choice := render(t, "choice-field", fixtureFor(t, "choice-field"))
	if !strings.Contains(choice, "<legend>Plan</legend>") {
		t.Errorf("choice-field's legend did not render: %s", choice)
	}
	check := render(t, "field-check", fixtureFor(t, "field-check"))
	trackEnd := strings.Index(check, `</span>`)
	if trackEnd == -1 || !strings.Contains(check[trackEnd:], "Email me about replies") {
		t.Errorf("field-check's label text must render outside the aria-hidden track: %s", check)
	}
	menu := render(t, "row-menu", fixtureFor(t, "row-menu"))
	if !strings.Contains(menu, `<summary aria-label="`+template.HTMLEscapeString(defaultTf("rastrillo.ui.row_menu", "name", "Grace Hopper"))+`">`) {
		t.Errorf("the row menu's trigger has no name: %s", menu)
	}
	// A tile's checkbox and kebab each say which tile they belong to.
	grid := render(t, "media-grid", fixtureFor(t, "media-grid"))
	for _, key := range []string{"rastrillo.ui.media_select", "rastrillo.ui.row_menu"} {
		if want := `aria-label="` + template.HTMLEscapeString(defaultTf(key, "name", "Checkout, step 2")) + `"`; !strings.Contains(grid, want) {
			t.Errorf("the media grid's control is not named for its tile (%s): %s", want, grid)
		}
	}
}

// The styleguide equivalent: one pass renders every partial together,
// the combined output is balanced, and each partial left its marker.
func TestRenderEverythingSmoke(t *testing.T) {
	tmpl := parseAll(t)
	var buf strings.Builder
	buf.WriteString(`<div rst-page>`)
	for _, p := range allPartials() {
		if err := tmpl.ExecuteTemplate(&buf, p.Name, p.Data); err != nil {
			t.Fatalf("ExecuteTemplate(%q): %v", p.Name, err)
		}
	}
	buf.WriteString(`</div>`)
	out := buf.String()

	markers := map[string]string{
		"page-header":        `<header rst-page-header>`,
		"list-bar":           `<div rst-lbar>`,
		"list-bar-search":    `<form rst-search`,
		"list-search-submit": `<button class="rst-sr-only" type="submit">`,
		"list-row-action":    `<div rst-row>`,
		"status-pill":        `<span rst-status`,
		"empty-state":        `<div rst-empty>`,
		"pagination":         `<nav rst-pagination`,
		"media-grid":         `<div rst-media>`,
	}
	for name, marker := range markers {
		if !strings.Contains(out, marker) {
			t.Errorf("smoke output is missing %s (%q)", name, marker)
		}
	}

	for _, tag := range []string{"div", "form", "header", "nav", "a", "p", "h1", "h2", "span", "small", "button", "svg"} {
		open, closed := countOpenTags(out, tag), strings.Count(out, "</"+tag+">")
		if open != closed {
			t.Errorf("<%s> is unbalanced: %d opened, %d closed", tag, open, closed)
		}
	}

	// One page, one id. Every partial above renders into the same
	// document, which is the situation a real screen is in — and a
	// duplicate id there is not cosmetic: a label's `for` points at the
	// first match, aria-describedby and aria-controls resolve to the
	// first match, and the second field quietly loses its name to a
	// screen reader. Cheap to check here and invisible everywhere else,
	// because each partial rendered alone is always fine.
	seen := make(map[string]int)
	var dupes []string
	for _, m := range idAttr.FindAllStringSubmatch(out, -1) {
		seen[m[1]]++
		if seen[m[1]] == 2 {
			dupes = append(dupes, m[1])
		}
	}
	sort.Strings(dupes)
	if len(dupes) > 0 {
		t.Errorf("the combined render repeats id %v; give the fixtures distinct Names or the partials distinct ids", dupes)
	}
}

// idAttr matches a rendered id attribute. The partials only ever emit
// double-quoted attributes (html/template writes them that way), so one
// shape is enough.
var idAttr = regexp.MustCompile(`\bid="([^"]*)"`)

// countOpenTags counts opening tags for one element name, matching both
// "<tag " and "<tag>" so <p> is never confused with <path>.
func countOpenTags(s, tag string) int {
	return strings.Count(s, "<"+tag+" ") + strings.Count(s, "<"+tag+">")
}

func TestListRowActionRendersAStatusPill(t *testing.T) {
	got := render(t, "list-row-action", map[string]any{
		"Href": "/admin/posts/1/edit", "Main": "Release notes",
		"StatusTone": "positive", "StatusLabel": "Published",
		"ActionHref": "/posts/1", "ActionLabel": "View",
	})
	if !strings.Contains(got, `<span rst-status rst-tone="positive">Published</span>`) {
		t.Errorf("status pill missing or wrong: %s", got)
	}
	// The pill sits in the right-hand group, before the action pill.
	if strings.Index(got, `rst-status`) > strings.Index(got, `rst-row-action`) {
		t.Errorf("status pill rendered after the action pill: %s", got)
	}
}

func TestListRowActionStatusPillAbsentByDefault(t *testing.T) {
	got := render(t, "list-row-action", map[string]any{"Href": "/p", "Main": "M"})
	if strings.Contains(got, "rst-status") {
		t.Errorf("status pill rendered without StatusLabel: %s", got)
	}
}

// F10 regression (examples/blog friction log): the class the partial
// emits for a disabled chip and the selector tokens.css styles must be
// the same string — they drifted apart once, leaving a disabled
// Previous visually identical to a live link.
func TestDisabledPaginationChipIsStyled(t *testing.T) {
	got := render(t, "pagination", fixtureFor(t, "pagination"))
	if !strings.Contains(got, `rst-pagination-disabled`) {
		t.Errorf("disabled item lost its class: %s", got)
	}
	css := string(everyFiestaRule())
	if !strings.Contains(css, "[rst-pagination-disabled]") {
		t.Errorf("tokens.css no longer styles [rst-pagination-disabled]")
	}
	if strings.Contains(css, `[rst-pagination] [aria-disabled=`) {
		t.Errorf("tokens.css still carries the dead aria-disabled pagination rule no partial emits")
	}
}

// Same drift check as TestDisabledPaginationChipIsStyled, extended to
// what the five display partials emit: every name a partial can produce
// must have a styled selector in tokens.css, so nothing ships unstyled.
//
// Written in the attribute spelling, which is what the partials emit.
// It used to name the class half of each pair, and that half is on its
// way out — the check would have kept passing against selectors no
// partial can reach, and would then have failed at stage 3 for a reason
// that had nothing to do with the partials.
func TestDisplayPartialClassesAreStyled(t *testing.T) {
	css := string(everyFiestaRule())
	for _, name := range []string{
		"rst-badge", "rst-badge~=warning", "rst-meter", "rst-meter-bar", "rst-meter-num",
		"rst-person", "rst-person-av", "rst-callout", "rst-callout-ic", "rst-callout-body",
		"rst-detail",
	} {
		if !tokensStyle(css, name) {
			t.Errorf("tokens.css has no selector for %q", name)
		}
	}
	// rst-mono is a utility: it keeps the class spelling, so it is
	// checked as one. If it ever gains an attribute form, the grammar
	// changed and markup.Utilities is the place that has to say so.
	if !strings.Contains(css, ".rst-mono") {
		t.Error("tokens.css has no .rst-mono rule")
	}
}

// Same drift check again, for the form family: field, field-select,
// field-textarea, field-check and choice-field between them can emit
// every one of these, and every one is spelled as the partial spells it.
func TestFormPartialClassesAreStyled(t *testing.T) {
	css := string(everyFiestaRule())
	for _, name := range []string{
		"rst-field", "rst-field-label", "rst-field-hint", "rst-field-help", "rst-field-error",
		"rst-input", "rst-input~=short", "rst-input~=primary",
		"rst-switch", "rst-switch-track",
		"rst-choice", "rst-choice-cards", "rst-choice-title", "rst-choice-desc",
		"rst-seg-tabs",
	} {
		if !tokensStyle(css, name) {
			t.Errorf("tokens.css has no selector for %q", name)
		}
	}
}

// Help renders under the control wired via aria-describedby; Error
// replaces it (never both at once) and additionally marks the control
// aria-invalid and its own message role=alert.
func TestFieldWiresHelpAndError(t *testing.T) {
	help := render(t, "field", map[string]any{"ID": "f1", "Name": "n", "Label": "L", "Help": "h"})
	if !strings.Contains(help, `aria-describedby="f1-help"`) || !strings.Contains(help, `id="f1-help"`) {
		t.Errorf("Help not wired via aria-describedby: %s", help)
	}
	errd := render(t, "field", map[string]any{"ID": "f1", "Name": "n", "Label": "L", "Help": "h", "Error": "bad"})
	if !strings.Contains(errd, `aria-invalid="true"`) || !strings.Contains(errd, `role="alert"`) {
		t.Errorf("Error not wired: %s", errd)
	}
	if strings.Contains(errd, "f1-help") {
		t.Errorf("Error replaces Help — both rendered: %s", errd)
	}
}

// The switch is a real checkbox: keyboard and AT operate the actual
// input, and the visible track is aria-hidden decoration on top of it.
func TestFieldCheckIsARealCheckbox(t *testing.T) {
	got := render(t, "field-check", map[string]any{"Name": "on", "Label": "Enable", "Checked": true})
	for _, want := range []string{`type="checkbox"`, "checked", `aria-hidden="true"`, "rst-switch-track"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

// Required reaches the input: an acknowledgement box ("I've saved these
// codes") that the partial dropped it from let the form go unticked,
// and nothing on the page said the key had been ignored.
func TestFieldCheckRequired(t *testing.T) {
	got := render(t, "field-check", map[string]any{
		"Name": "stored", "Label": "Saved", "Required": true})
	if !strings.Contains(got, `type="checkbox" name="stored" required>`) {
		t.Errorf("Required not rendered on the checkbox: %s", got)
	}
	got = render(t, "field-check", map[string]any{
		"Name": "on", "Label": "Enable"})
	if strings.Contains(got, "required") {
		t.Errorf("required rendered without being asked for: %s", got)
	}
}

// Exactly one tab is aria-current at a time — the accessibility signal,
// not only the CSS that highlights it.
func TestSegTabsMarksCurrent(t *testing.T) {
	got := render(t, "seg-tabs", map[string]any{"Label": "Sections", "Items": []any{
		map[string]any{"Label": "Basics", "Href": "?tab=basics", "Current": true},
		map[string]any{"Label": "Advanced", "Href": "?tab=advanced"},
	}})
	if !strings.Contains(got, `aria-current="page">Basics`) {
		t.Errorf("current tab unmarked: %s", got)
	}
	if strings.Count(got, "aria-current") != 1 {
		t.Errorf("exactly one current tab: %s", got)
	}
}

// confirm-form's Cancel is the group's first element in the DOM — no CSS
// reorders it. DOM order, visual order ([rst-form-actions] is a plain
// flex row, no order property), and tab order therefore all agree:
// Cancel, then the submit. The destructive control is never the first
// focusable element in the group, so a keyboard user tabbing forward
// always meets Cancel before they can reach it.
func TestConfirmFormShape(t *testing.T) {
	got := render(t, "confirm-form", fixtureFor(t, "confirm-form"))
	for _, want := range []string{`method="post"`, `action="/orders/1/refund"`,
		`<input type="hidden" name="csrf" value="tok">`, `rst-btn="danger lg"`,
		`href="/orders/1"`, ">Cancel</a>"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	// Cancel is an <a>, never a submit — a GET never mutates.
	if strings.Contains(got, `type="submit">Cancel`) {
		t.Errorf("cancel must be a link: %s", got)
	}
	// Cancel precedes the submit button in the DOM — the sole source of
	// both visual order and tab order now that no CSS reorders them.
	if cancel, submit := strings.Index(got, `<a rst-btn="ghost lg"`), strings.Index(got, `<button type="submit"`); cancel == -1 || submit == -1 || cancel > submit {
		t.Errorf("cancel must precede the submit button in the DOM: %s", got)
	}
	// Hidden inputs render in the caller's slice order, not key-sorted —
	// [][2]string has no keys to sort. The fixture passes csrf before id
	// deliberately (see confirm-form.html's Hidden doc comment), so this
	// asserts the caller's own ordering came through unchanged; it is not
	// a guarantee the partial itself makes about any particular field.
	if csrf, id := strings.Index(got, `name="csrf"`), strings.Index(got, `name="id"`); csrf == -1 || id == -1 || csrf > id {
		t.Errorf("hidden inputs must render in caller order (fixture puts csrf before id): %s", got)
	}
}

func TestBackNavRendersArrowLink(t *testing.T) {
	got := render(t, "back-nav", fixtureFor(t, "back-nav"))
	if !strings.Contains(got, `<nav rst-back-nav>`) || !strings.Contains(got, `href="/orders/1"`) || !strings.Contains(got, "← Order AB3PX") {
		t.Errorf("missing back-nav shape: %s", got)
	}
}

// notice and form-error are string-data partials — the partial's dot is
// the message itself, not a dict-built map — so render() is called with
// a plain string. Both render nothing at all for an empty string, rather
// than an empty-but-present element: a caller can call {{template
// "notice" .Flash}} unconditionally, flash message or not.
func TestNoticeRendersMessageOrNothing(t *testing.T) {
	if got := render(t, "notice", ""); strings.TrimSpace(got) != "" {
		t.Errorf("empty notice should render nothing: %q", got)
	}
	got := render(t, "notice", "Refund sent.")
	if !strings.Contains(got, `role="status"`) || !strings.Contains(got, "Refund sent.") {
		t.Errorf("missing notice text or role: %s", got)
	}
}

func TestFormErrorRendersMessageOrNothing(t *testing.T) {
	if got := render(t, "form-error", ""); strings.TrimSpace(got) != "" {
		t.Errorf("empty form-error should render nothing: %q", got)
	}
	got := render(t, "form-error", "Amount is required.")
	if !strings.Contains(got, `role="alert"`) || !strings.Contains(got, "Amount is required.") {
		t.Errorf("missing form-error text or role: %s", got)
	}
}

// The actions menu's items are real submit buttons on the surrounding
// form (name="action", value per item) — not links, not onclick — so
// bulk operations work with JavaScript off exactly like every other
// mutation in this library. The close control is icon-only, so its
// accessible name has to come from somewhere other than visible text.
func TestBulkBarActionsAreRealSubmits(t *testing.T) {
	fixture := fixtureFor(t, "bulk-bar")
	got := render(t, "bulk-bar", fixture)
	if !strings.Contains(got, `<button type="submit" name="action" value="refund" class="rst-danger">`) {
		t.Errorf("actions must be named submit buttons on the surrounding form: %s", got)
	}
	if !strings.Contains(got, `aria-label=`) {
		t.Errorf("the close control needs an accessible name: %s", got)
	}
	// The first Actions entry is the surrounding form's implicit-Enter
	// default — Enter in any text field on the form submits it, whether
	// or not the menu is even open — so it must never be the
	// destructive one, and the rendered danger button must be the last
	// button in the menu, not merely somewhere after the first.
	actions, ok := fixture["Actions"].([]any)
	if !ok || len(actions) == 0 {
		t.Fatalf("fixture has no Actions to check ordering against")
	}
	if first, ok := actions[0].(map[string]any); ok && first["Danger"] == true {
		t.Errorf("the fixture's first action is the form's implicit-Enter default and must not be destructive: %+v", first)
	}
	lastButton, dangerAttr := strings.LastIndex(got, "<button "), strings.Index(got, `class="rst-danger"`)
	if lastButton == -1 || dangerAttr == -1 || dangerAttr < lastButton {
		t.Errorf("the danger button must be the last button in the actions menu: %s", got)
	}
}

// The samples are static HTML with no template actions, so parsing them
// through the ui funcs is enough to prove they are well-formed
// standalone markup a styleguide page can Execute verbatim.
func TestStyleguideSamplesRender(t *testing.T) {
	for name, sample := range Styleguide() {
		tmpl, err := template.New(name).Funcs(Funcs()).Parse(sample)
		if err != nil {
			t.Fatalf("%s: Parse: %v", name, err)
		}
		var buf strings.Builder
		if err := tmpl.Execute(&buf, nil); err != nil {
			t.Fatalf("%s: Execute: %v", name, err)
		}
		out := buf.String()
		if out == "" {
			t.Errorf("%s: rendered empty", name)
		}
		// No sample reaches for a <script>: the modal shell, toggle-block
		// reveal, and bulk-bar actions menu are all zero-JS by design
		// (own-URL navigation, :has(), and real submit buttons,
		// respectively), and this check applies across every sample —
		// old and new — so a future one cannot quietly opt out.
		if strings.Contains(out, "<script") {
			t.Errorf("%s: reaches for <script>; this vocabulary is zero-JS: %s", name, out)
		}
		// dialog, nav and search joined the list when the interactive
		// idioms stopped being divs playing those roles: an unbalanced
		// <dialog> is the one that would silently swallow the rest of a
		// page rather than merely look wrong.
		for _, tag := range []string{"div", "details", "section", "a", "span", "dialog", "nav", "search"} {
			open, closed := countOpenTags(out, tag), strings.Count(out, "</"+tag+">")
			if open != closed {
				t.Errorf("%s: <%s> is unbalanced: %d opened, %d closed", name, tag, open, closed)
			}
		}
	}
}

// The vocabulary is attributes now (design doc §6-v3), so the drift
// checks below read attributes rather than class lists.
//
// Extraction runs over open tags rather than the whole sample string,
// for the reason the class version had: the list-grid sample's inline
// style="--rst-cols: …" is a custom property read with var(), never a
// selector, and it is not an attribute of ours. Reading only inside a
// tag also keeps prose that happens to name a kind out of the set.
var (
	openTagPattern   = regexp.MustCompile(`<[a-zA-Z][^>]*>`)
	rstAttrPattern   = regexp.MustCompile(`(?:^|\s)(rst-[a-z0-9-]+)(?:="([^"]*)")?`)
	classAttrPattern = regexp.MustCompile(`class="[^"]*"`)
)

// rstVocabulary is every rst- attribute a piece of markup writes, as
// the selector tokens.css would need for it: "rst-box" for a kind or a
// part, and "rst-lrow~=head" for a variant, one entry per variant in
// the value.
func rstVocabulary(markup string) map[string]bool {
	seen := map[string]bool{}
	for _, tag := range openTagPattern.FindAllString(markup, -1) {
		// The class attribute still carries the seven utilities, and
		// their names look exactly like an attribute's once the quotes
		// are ignored. Take it out of the tag before reading.
		tag = classAttrPattern.ReplaceAllString(tag, "")
		for _, m := range rstAttrPattern.FindAllStringSubmatch(tag, -1) {
			seen[m[1]] = true
			for _, variant := range strings.Fields(m[2]) {
				if !strings.Contains(variant, "{{") {
					seen[m[1]+"~="+variant] = true
				}
			}
		}
	}
	return seen
}

// qualifiedOnly are the attributes that never appear alone in a
// selector, because they mean nothing without the kind they modify.
// rst-tone is the tone OF a status, a badge or a stat, and every rule
// that reads it names both — [rst-status][rst-tone~="positive"] — so a
// bare [rst-tone] would be a selector for a concept the grammar does
// not have.
//
// Only the bare name is exempted. The variants a sample writes are
// still required to exist, so rst-tone="lavender" fails here exactly
// as it should.
var qualifiedOnly = map[string]bool{"rst-tone": true}

// tokensStyle reports whether tokens.css carries a selector for one
// entry of that vocabulary.
func tokensStyle(css, name string) bool {
	if kind, variant, ok := strings.Cut(name, "~="); ok {
		return strings.Contains(css, "["+kind+"~=\""+variant+"\"]")
	}
	return strings.Contains(css, "["+name+"]")
}

// The reference's list of Styleguide's keys is every key and no other.
// It is what a reader picks an idiom from without opening the source,
// so an idiom missing from it is one nobody reaches for.
func TestTheReferenceListsEveryIdiom(t *testing.T) {
	doc, err := os.ReadFile("../docs/site/reference/ui.md")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)keyed by idiom name \((.*?)\)\.`).FindSubmatch(doc)
	if m == nil {
		t.Fatal("docs/site/reference/ui.md has no \"keyed by idiom name (...)\" list")
	}
	var listed []string
	for _, k := range regexp.MustCompile("`([a-z-]+)`").FindAllSubmatch(m[1], -1) {
		listed = append(listed, string(k[1]))
	}
	var keys []string
	for k := range Styleguide() {
		keys = append(keys, k)
	}
	sort.Strings(listed)
	sort.Strings(keys)
	if !reflect.DeepEqual(listed, keys) {
		t.Errorf("ui.md lists the idioms %q; Styleguide has %q", listed, keys)
	}
}

// TestIdiomClassesAreStyled is the F10 lesson in both directions: every
// class a sample emits must have a selector in tokens.css (a sample
// cannot reference a class that does not exist), and every selector this
// task added must be exercised by some sample (an idiom cannot ship
// undemonstrated).
func TestIdiomClassesAreStyled(t *testing.T) {
	css := string(everyFiestaRule())
	seen := map[string]bool{}
	for _, sample := range Styleguide() {
		for name := range rstVocabulary(sample) {
			seen[name] = true
		}
	}
	for name := range seen {
		if qualifiedOnly[name] {
			continue
		}
		if !tokensStyle(css, name) {
			t.Errorf("tokens.css has no selector for %q (used in a styleguide sample)", name)
		}
	}

	// The three utilities the list-grid sample carries stay classes,
	// which is the grammar (§6-v3), so they are checked as classes.
	for _, class := range []string{"rst-m-hide", "rst-nm", "rst-cell-mut", "rst-danger"} {
		if !strings.Contains(css, "."+class) || !strings.Contains(Styleguide()["list-grid"], class) {
			t.Errorf("utility %q is not both styled and demonstrated", class)
		}
	}

	// The selectors this task's Step 1 added to tokens.css, listed
	// literally: each one must appear in at least one sample above.
	for _, name := range []string{
		"rst-box", "rst-box-head", "rst-box-foot",
		"rst-card", "rst-lrow", "rst-lrow~=head",
		"rst-no-match", "rst-count-line",
		"rst-row-menu", "rst-row-menu-panel",
		"rst-dropdown", "rst-dropdown-menu", "rst-menu-group", "rst-caret",
		"rst-ftok",
	} {
		if !seen[name] {
			t.Errorf("selector %q was added to tokens.css this task but no styleguide sample uses it", name)
		}
	}

	// Task 3's form-layout selectors: no partial emits these (they wrap a
	// caller-composed run of fields, not a single data shape), so the
	// "form-layout" sample above is their only exercise.
	for _, name := range []string{
		"rst-form-flow", "rst-field-row", "rst-form-bar", "rst-form-bar-note", "rst-form-actions",
	} {
		if !seen[name] {
			t.Errorf("selector %q was added to tokens.css in the form-layout task but no styleguide sample uses it", name)
		}
	}

	// Task 4's class-idiom selectors (toggle-block, modal route, help,
	// selbox) — the "tblock", "modal", "help", and "selbox" samples above
	// are their only exercise, the same way box/list-grid/dropdown/ftok
	// are Task 2's and form-layout is Task 3's. bulk-bar's own classes
	// (rst-bulkbar*) are excluded here on purpose: bulk-bar is a real
	// partial, already exercised by allPartials()/TestRenderEverythingSmoke,
	// and checked directly in TestRoutesFamilyPartialClassesAreStyled below.
	for _, name := range []string{
		"rst-tblock", "rst-tblock-head", "rst-tblock-title", "rst-tblock-desc", "rst-tblock-body",
		"rst-backdrop", "rst-modal-overlay", "rst-modal-panel", "rst-modal-close",
		"rst-help", "rst-tip", "rst-selbox",
	} {
		if !seen[name] {
			t.Errorf("selector %q was added to tokens.css in the routes-family task but no styleguide sample uses it", name)
		}
	}
	// The shell selectors: same rule again for the page frames. A shell
	// is markup an app's own layout template writes, so no partial and
	// no other sample can carry these — the two shell samples above are
	// their only exercise, in both directions. The 0.37 phone chrome
	// (rst-shell-menu, rst-shell-tail, rst-shell-back) is no sample's:
	// tokens.css keeps drawing it for old layouts, and
	// testdata/layouts/*-0.37.html is where it is exercised.
	for _, name := range []string{
		"rst-skip",
		"rst-shell-topbar", "rst-shell-bar", "rst-shell-brand", "rst-shell-nav",
		"rst-shell-up", "rst-shell-account", "rst-shell-avatar",
		"rst-shell-account-label", "rst-shell-who", "rst-shell-foot",
		"rst-shell-sidebar", "rst-shell-title", "rst-shell-rail",
		"rst-shell-group", "rst-shell-main", "rst-shell-rail-foot",
		"rst-shell-profile",
	} {
		if !seen[name] {
			t.Errorf("selector %q was added to tokens.css in the shells task but no styleguide sample uses it", name)
		}
	}
}

// TestEveryEmbeddedThemeAndLayoutIsNamed closes the ungated-theme path.
// ThemeCSS and Layout read the embedded FS by filename, but every gate
// that checks a theme or a shell — the token-set parity check, the WCAG
// contrast sweep, TestLayoutsParseAndRender — iterates ThemeNames() and
// LayoutNames() instead. So a theme Fiesta adds under css/themes/
// without its name is scaffoldable (rastrillo new --theme=foo finds the
// file) while no gate ever looks at it. This test is the one place the
// directory itself is read, so the file set and the name list cannot
// drift apart.
func TestEveryEmbeddedThemeAndLayoutIsNamed(t *testing.T) {
	for _, tc := range []struct {
		dir   string
		ext   string
		fsys  fs.FS
		names []string
	}{
		{"css/themes", ".css", fiesta.FS(), ThemeNames()},
		{"layouts", ".html", layoutsFS, LayoutNames()},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			ents, err := fs.ReadDir(tc.fsys, tc.dir)
			if err != nil {
				t.Fatalf("ReadDir(%s): %v", tc.dir, err)
			}
			onDisk := map[string]bool{}
			for _, e := range ents {
				onDisk[e.Name()] = true
			}
			named := map[string]bool{}
			for _, n := range tc.names {
				named[n+tc.ext] = true
			}
			for f := range onDisk {
				if !named[f] {
					t.Errorf("%s/%s is embedded but not in the name list: it is scaffoldable and ungated", tc.dir, f)
				}
			}
			for f := range named {
				if !onDisk[f] {
					t.Errorf("the name list promises %s/%s, which is not embedded", tc.dir, f)
				}
			}
		})
	}
}

// The same drift check the styleguide samples get, for the shells that
// ship as whole templates: every rst- attribute the layout files emit
// must resolve to a selector in tokens.css. TestIdiomClassesAreStyled
// covers the samples; a layout is markup no sample carries, so without
// this a shell could name a kind the stylesheet never defines.
func TestLayoutClassesAreStyled(t *testing.T) {
	css := string(everyFiestaRule())
	for _, layoutName := range LayoutNames() {
		src, ok := Layout(layoutName)
		if !ok {
			t.Fatalf("Layout(%q) missing", layoutName)
		}
		for name := range rstVocabulary(string(src)) {
			if !tokensStyle(css, name) {
				t.Errorf("tokens.css has no selector for %q (used in layouts/%s.html)", name, layoutName)
			}
		}
	}
}

// Same drift check again, direct rather than sample-driven: the classes
// this task's partials (confirm-form, back-nav, notice, form-error,
// bulk-bar) emit themselves, so there is no arbitrary caller-composed
// body for a styleguide sample to carry them — allPartials() already
// exercises confirm-form/back-nav/bulk-bar's fixtures, and this pins
// that every class they can render resolves to a tokens.css selector.
func TestRoutesFamilyPartialClassesAreStyled(t *testing.T) {
	css := string(everyFiestaRule())
	for _, name := range []string{
		"rst-btn~=ghost", "rst-btn~=danger",
		"rst-back-nav", "rst-notice", "rst-form-error",
		"rst-bulkbar", "rst-bulkbar-close", "rst-bulkbar-count", "rst-bulkbar-escalate",
	} {
		if !tokensStyle(css, name) {
			t.Errorf("tokens.css has no selector for %q", name)
		}
	}
}

// The same drift check once more, for the jobs task's one partial.
// job-status emits exactly two classes and only one of them belongs
// here: rst-spin is real styling (the working indicator, checked
// against tokens.css below), while rst-job is a deliberate exception —
// a semantic hook the shim finds by data-poll and an app can key its
// own CSS off, never a class tokens.css styles. Recording that here in
// a comment, the way reducedMotionAllowlist records its exceptions, so
// a future reader does not "fix" it by inventing a rule for it.
// job-status said its three sentences in English whatever language the
// page was in. Every word it says now comes from the catalog, localizer
// first, with the name, progress and error interpolated through Tbdi so
// a name written right to left cannot pull the sentence round with it.
// Two checks: the catalog rebind proves which keys are looked up, and a
// Spanish localizer in the data proves the localizer wins over the
// default English.
func TestJobStatusSpeaksTheCatalogsLanguage(t *testing.T) {
	tmpl, err := template.New("").
		Funcs(FuncsWith(func(key string, _ ...any) string { return "xx:" + key })).
		ParseFS(Templates(), "*.html")
	if err != nil {
		t.Fatalf("ParseFS: %v", err)
	}
	for key, data := range map[string]map[string]any{
		"rastrillo.ui.job_running":          {"Name": "Import", "Status": "running", "PollURL": "/j/1", "PollSeconds": 2},
		"rastrillo.ui.job_running_progress": {"Name": "Import", "Status": "running", "Progress": "128 of 400", "PollURL": "/j/1", "PollSeconds": 2},
		"rastrillo.ui.job_failed":           {"Name": "Import", "Status": "failed"},
		"rastrillo.ui.job_failed_error":     {"Name": "Import", "Status": "failed", "Err": "row 91"},
		"rastrillo.ui.job_finished":         {"Name": "Import", "Status": "done"},
	} {
		var buf strings.Builder
		if err := tmpl.ExecuteTemplate(&buf, "job-status", data); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if !strings.Contains(buf.String(), "xx:"+key) {
			t.Errorf("job-status does not say %s through the catalog:\n%s", key, buf.String())
		}
	}

	es := map[string]string{
		"rastrillo.ui.job_running":          "{name} está en curso…",
		"rastrillo.ui.job_running_progress": "{name} está en curso: {progress}…",
		"rastrillo.ui.job_failed":           "{name} falló",
		"rastrillo.ui.job_failed_error":     "{name} falló: {error}",
		"rastrillo.ui.job_finished":         "{name} terminó.",
	}
	l := NewLocalizer("es", "es", func(k string, _ ...any) string { return es[k] })
	for _, c := range []struct {
		data map[string]any
		want string
	}{
		{map[string]any{"L": l, "Name": "Importar", "Status": "running", "Progress": "128 de 400", "PollURL": "/j/1", "PollSeconds": 2},
			`<bdi><strong>Importar</strong></bdi> está en curso: <bdi>128 de 400</bdi>…`},
		{map[string]any{"L": l, "Name": "Importar", "Status": "running", "PollURL": "/j/1", "PollSeconds": 2},
			`<bdi><strong>Importar</strong></bdi> está en curso…`},
		{map[string]any{"L": l, "Name": "Importar", "Status": "failed", "Err": `fila <91>`},
			`<bdi><strong>Importar</strong></bdi> falló: <bdi>fila &lt;91&gt;</bdi>`},
		{map[string]any{"L": l, "Name": "Importar", "Status": "failed"},
			`<bdi><strong>Importar</strong></bdi> falló`},
		{map[string]any{"L": l, "Name": "Importar", "Status": "done"},
			`<bdi><strong>Importar</strong></bdi> terminó.`},
	} {
		got := render(t, "job-status", c.data)
		if !strings.Contains(got, c.want) {
			t.Errorf("status %v: missing %q in\n%s", c.data["Status"], c.want, got)
		}
		if strings.Contains(got, "is running") || strings.Contains(got, "finished.") || strings.Contains(got, "</strong> failed") {
			t.Errorf("status %v: English survived the Spanish localizer:\n%s", c.data["Status"], got)
		}
	}
}

// The bold is the job's name, wherever a translation puts it. A rule on
// the first <bdi> bolded whichever value came first, so a language that
// leads with the progress ("128 of 400: Import is running") emphasised
// the number. The emphasis has to travel with the placeholder.
func TestJobStatusEmphasisFollowsTheName(t *testing.T) {
	nameLast := map[string]string{
		"rastrillo.ui.job_running_progress": "{progress}: {name} fut…",
		"rastrillo.ui.job_failed_error":     "{error}: {name} hibás",
		"rastrillo.ui.job_finished":         "kész: {name}",
	}
	l := NewLocalizer("hu", "hu", func(k string, _ ...any) string { return nameLast[k] })
	for _, c := range []struct {
		data       map[string]any
		want, nope string
	}{
		{map[string]any{"L": l, "Name": "Import", "Status": "running", "Progress": "128 / 400", "PollURL": "/j/1", "PollSeconds": 2},
			`<bdi>128 / 400</bdi>: <bdi><strong>Import</strong></bdi> fut…`, `<strong>128`},
		{map[string]any{"L": l, "Name": "Import", "Status": "failed", "Err": "row 91"},
			`<bdi>row 91</bdi>: <bdi><strong>Import</strong></bdi> hibás`, `<strong>row`},
		{map[string]any{"L": l, "Name": "Import", "Status": "done"},
			`kész: <bdi><strong>Import</strong></bdi>`, ``},
	} {
		got := render(t, "job-status", c.data)
		if !strings.Contains(got, c.want) {
			t.Errorf("status %v: the name is not the emphasised value; want %q in\n%s", c.data["Status"], c.want, got)
		}
		if c.nope != "" && strings.Contains(got, c.nope) {
			t.Errorf("status %v: a value other than the name is emphasised:\n%s", c.data["Status"], got)
		}
	}
}

func TestJobStatusPartialClassesAreStyled(t *testing.T) {
	css := string(everyFiestaRule())
	for _, name := range []string{"rst-spin"} {
		if !tokensStyle(css, name) {
			t.Errorf("tokens.css has no selector for %q", name)
		}
	}
}

// The dropdown's exclusivity (only one open at a time) is the native
// <details name> attribute, not JavaScript — this pins both halves of
// that promise.
func TestDropdownExclusivityIsNative(t *testing.T) {
	sample := Styleguide()["dropdown"]
	if !strings.Contains(sample, `<details rst-dropdown name=`) {
		t.Errorf("dropdown sample's outer <details> carries no name attribute: %s", sample)
	}
	if strings.Contains(sample, "<script") {
		t.Errorf("dropdown sample reaches for <script>; exclusivity must stay native: %s", sample)
	}
}

// cssComment matches a whole /* … */ block, so a check can read
// tokens.css's selectors without its prose about them.
var cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)

// detailsNamePattern reads the name attribute off a <details> open tag,
// whichever order the attributes are written in.
var detailsNamePattern = regexp.MustCompile(`<details [^>]*name="([^"]*)"`)

// Every menu the library emits joins one shared exclusivity group by
// default, so opening a row menu closes an open header dropdown without
// a line of script. The default is a value, not an absence: a <details>
// with no name is in no group at all and would stay open beside the one
// the user just opened, which is the bug this defends.
func TestEveryMenuDefaultsToTheSharedExclusivityGroup(t *testing.T) {
	const group = `name="rst-menus"`

	for _, c := range []struct {
		partial string
		data    map[string]any
	}{
		{"dropdown", map[string]any{"Label": "Sort", "Items": []any{
			map[string]any{"Href": "/x", "Label": "Newest"}}}},
		{"locale-menu", map[string]any{"Items": []rastrillo.LocaleItem{{Code: "ga", Name: "Gaeilge", Href: "/ga"}}}},
		{"bulk-bar", map[string]any{
			"DoneHref": "/x", "Count": "3 selected", "MenuLabel": "Actions",
			"Actions": []any{map[string]any{"Value": "archive", "Label": "Archive"}}}},
	} {
		got := render(t, c.partial, c.data)
		if !strings.Contains(got, group) {
			t.Errorf("%s renders no %s, so it is in no exclusivity group: %s", c.partial, group, got)
		}
	}

	// scheme-menu is no menu: it is three buttons, in a card's row or a
	// footer, with no <details> to be in a group at all.
	scheme := render(t, "scheme-menu", map[string]any{"Scheme": "dark"})
	if got := scheme; strings.Contains(got, "<details") {
		t.Errorf("scheme-menu renders a <details>: %s", got)
	}

	// The markup idioms carry it in their canonical samples, which is the
	// only place an app copying markup by hand will read it from.
	for _, name := range []string{"dropdown", "list-grid", "shell-topbar"} {
		if !strings.Contains(Styleguide()[name], group) {
			t.Errorf("styleguide sample %q shows a menu outside the exclusivity group", name)
		}
	}

	// And the two <details> that are NOT menus stay out of it. The
	// sidebar has no disclosure of its own since the phone index; it
	// must not grow one in the menus' group.
	sidebar, ok := Layout("sidebar")
	if !ok {
		t.Fatal(`Layout("sidebar") reports no such layout`)
	}
	if strings.Contains(string(sidebar), group) {
		t.Errorf("the sidebar shell's chrome strip joined the menu exclusivity group:\n%s", sidebar)
	}
	// The sidebar sample's one menu in the group is the Language row's
	// fallback inside its profile card, which is the card's row and not
	// the shell's chrome.
	sidebarSample := strings.Replace(Styleguide()["shell-sidebar"],
		`</button><details rst-dropdown `+group, "", 1)
	if strings.Contains(sidebarSample, group) ||
		strings.Contains(Styleguide()["tblock"], group) {
		t.Error("shell chrome or the toggle-block joined the menu exclusivity group")
	}

	// The account card is the one <details> each phone shell owns, and
	// it is NOT in the menus' group: the Language row inside it has a
	// <details> fallback in rst-menus, and <details name> exclusivity is
	// document-wide rather than sibling-scoped, so a card in that group
	// would be closed by the row it holds, under the reader's finger.
	// Its group is rst-shell-menu, as in Fiesta's card.
	for shell, card := range map[string]string{
		"topbar": "rst-shell-account", "console": "rst-shell-account",
		"sidebar": "rst-shell-profile",
	} {
		src, ok := Layout(shell)
		if !ok {
			t.Fatalf("Layout(%q) reports no such layout", shell)
		}
		found := false
		for _, tag := range detailsOpenTags(string(src)) {
			if !strings.Contains(tag, card) {
				continue
			}
			found = true
			name := detailsNamePattern.FindStringSubmatch(tag)
			if name == nil || name[1] != "rst-shell-menu" {
				t.Errorf("the %s's account card is not in rst-shell-menu: %s",
					shell, tag)
			}
		}
		if !found {
			t.Errorf("the %s shell has no [%s] card", shell, card)
		}
	}
}

// No shell has a Menu. On a phone each shell with chrome shows one
// header row, the up link, the app's name and the account's avatar, and
// its navigation is an index page one level up, so there is no
// disclosure to collapse the bar behind and no hamburger: Fiesta keeps
// the menu icon for navigation, and a Menu that opened the account was
// not navigation. Each layout's one <details> is its account card, and
// each writes the up link.
func TestNoShellHasAMenuOrAHamburger(t *testing.T) {
	for shell, card := range map[string]string{
		"topbar": "rst-shell-account", "console": "rst-shell-account",
		"sidebar": "rst-shell-profile",
	} {
		src, ok := Layout(shell)
		if !ok {
			t.Fatalf("Layout(%q) missing", shell)
		}
		source := string(src)
		tags := detailsOpenTags(source)
		if len(tags) != 1 || !strings.Contains(tags[0], card) {
			t.Errorf("layouts/%s.html's disclosures are %q; "+
				"want only the account card", shell, tags)
		}
		for _, gone := range []string{
			`{{icon "menu"}}`, `{{icon "kebab"}}`, "<details rst-shell-menu",
			"rst-shell-tail", "rst-shell-back", "rst-shell-chrome",
			"rst-shell-menu-label",
		} {
			if strings.Contains(source, gone) {
				t.Errorf("layouts/%s.html still has %s", shell, gone)
			}
		}
		if strings.Count(source, "<a rst-shell-up ") != 1 {
			t.Errorf("layouts/%s.html does not write one up link", shell)
		}
	}
}

// detailsOpenTags returns every <details …> open tag in a template, so
// a check can read one element's attributes without a parser.
func detailsOpenTags(src string) []string {
	return regexp.MustCompile(`<details [^>]*>`).FindAllString(src, -1)
}

// The blocks a shell leaves open ARE its public contract: an app
// overrides "nav", "account" or "locale" and upgrades the framework
// under it. §9's collapse wraps three of them in a disclosure, which is
// a layout change and must not be a contract change — so pin the set,
// per shell, literally. A rename here is silent at the seam: the app's
// {{define "nav"}} simply stops being called, and the page renders with
// an empty bar rather than an error.
func TestTheShellsKeepTheirOverridableBlockNames(t *testing.T) {
	// live-head (the stream's meta tag) and region:notice (the flash, and
	// the live notice) are in every shell; an app may redefine either.
	// site-head is the icon and preview tags, with blocks of its own.
	want := map[string][]string{
		// locale-menu is the locale block's default body, the switcher
		// partial; column has a locale block too, in the footer row after
		// its content. scheme-menu is the scheme block's default body,
		// beside the locale block in every shell that has one.
		"column": {"lang", "dir", "site-head", "title", "head-early",
			"live-head", "head",
			"region:notice", "content",
			"locale", "locale-menu", "scheme", "scheme-menu"},
		// The three shells with chrome offer one SET, so a screen moves
		// between them unedited: the bar's blocks, the phone index's view,
		// up and upLabel, and the account card's profile, scheme, locale
		// and account. upLabel comes twice, in the up link's accessible
		// name and as its text; brand and title first as the index's
		// <h1>, the app's name with the page's title as its fallback,
		// reused rather than redefined; profile twice, as the avatar
		// that opens the card and as the name heading it.
		//
		// The ORDER differs, and must: this list is source order, and
		// the console's nav lives in the rail, which comes after the bar,
		// and the sidebar's bar holds only the up link. Do not "fix" the
		// console to match the topbar: moving nav up the list means
		// moving it into the bar, which is the rail deleted and this
		// shell with it. Order is irrelevant to the contract anyway: a
		// block is found by name.
		"topbar": {"lang", "dir", "site-head", "title", "head-early",
			"live-head", "head",
			"view", "up", "upLabel", "upLabel", "brand", "title", "brand",
			"nav", "profile", "profile", "scheme", "scheme-menu",
			"locale", "locale-menu", "account",
			"region:notice", "content", "foot"},
		"sidebar": {"lang", "dir", "site-head", "title", "head-early",
			"live-head", "head",
			"view", "up", "upLabel", "upLabel", "brand", "title", "brand",
			"nav", "profile", "profile", "scheme", "scheme-menu",
			"locale", "locale-menu", "account",
			"region:notice", "content"},
		"console": {"lang", "dir", "site-head", "title", "head-early",
			"live-head", "head",
			"view", "up", "upLabel", "upLabel", "brand", "title", "brand",
			"profile", "profile", "scheme", "scheme-menu",
			"locale", "locale-menu", "account", "nav",
			"region:notice", "content", "foot"},
		// stage has no chrome to override. backdrop is the picture
		// behind the card, foot an optional line under it.
		"stage": {"lang", "dir", "site-head", "title", "head-early",
			"live-head",
			"head", "backdrop", "region:notice", "content", "foot"},
	}
	blockName := regexp.MustCompile(`{{block "([^"]+)"|{{template "([^"]+)"`)
	for _, name := range LayoutNames() {
		src, ok := Layout(name)
		if !ok {
			t.Fatalf("Layout(%q) missing", name)
		}
		var got []string
		for _, m := range blockName.FindAllStringSubmatch(string(src), -1) {
			got = append(got, m[1]+m[2])
		}
		if !reflect.DeepEqual(got, want[name]) {
			t.Errorf("layouts/%s.html offers the blocks %v, want %v — every app overriding a renamed or dropped block breaks silently on upgrade", name, got, want[name])
		}
	}
}

// A caller who wants a menu in a group of its own says so, and their
// name wins over the default everywhere the default is offered.
func TestMenuGroupOverrideWins(t *testing.T) {
	for _, c := range []struct {
		partial string
		data    map[string]any
	}{
		{"dropdown", map[string]any{"MenuGroup": "list-controls", "Label": "Sort",
			"Items": []any{map[string]any{"Href": "/x", "Label": "Newest"}}}},
		{"locale-menu", map[string]any{"MenuGroup": "list-controls",
			"Items": []rastrillo.LocaleItem{{Code: "ga", Name: "Gaeilge", Href: "/ga"}}}},
		{"bulk-bar", map[string]any{"MenuGroup": "list-controls",
			"DoneHref": "/x", "Count": "3 selected", "MenuLabel": "Actions",
			"Actions": []any{map[string]any{"Value": "archive", "Label": "Archive"}}}},
	} {
		got := render(t, c.partial, c.data)
		if !strings.Contains(got, `name="list-controls"`) {
			t.Errorf("%s ignored MenuGroup: %s", c.partial, got)
		}
		if strings.Contains(got, `name="rst-menus"`) {
			t.Errorf("%s emitted both the override and the default: %s", c.partial, got)
		}
	}
}

// The submenu trap, pinned. <details name> exclusivity is DOCUMENT-wide,
// not sibling-scoped: two elements sharing a name close each other even
// when one is inside the other. A nested rst-menu-group that inherited
// its parent's group would therefore close the parent the instant it
// opened — the submenu flashes and the whole menu vanishes under the
// pointer. The nested sample must carry a name of its own, and it must
// not be the parent's.
func TestNestedMenuGroupNeverSharesItsParentsName(t *testing.T) {
	sample := Styleguide()["dropdown"]
	names := detailsNamePattern.FindAllStringSubmatch(sample, -1)
	if len(names) != 2 {
		t.Fatalf("expected two named <details> in the dropdown sample, found %d: %s", len(names), sample)
	}
	if !strings.Contains(sample, "rst-menu-group") {
		t.Fatalf("the dropdown sample no longer nests an rst-menu-group: %s", sample)
	}
	if names[0][1] == names[1][1] {
		t.Errorf("the nested rst-menu-group shares its parent's group %q; opening it would close the parent", names[0][1])
	}
}

// The modal panel is <dialog open>: the rendered-open, non-modal dialog,
// which is exactly what a modal-as-a-URL already was. Nothing calls
// showModal(), so nothing enters the top layer, ::backdrop never paints,
// and the overlay div stays the scrim. The UA's own dialog block has to
// be undone or the panel lays out absolutely positioned with 1em of
// padding.
func TestModalPanelIsARenderedOpenDialog(t *testing.T) {
	sample := Styleguide()["modal"]
	for _, want := range []string{
		`<dialog rst-modal-panel open `, `</dialog>`,
		`<div rst-modal-overlay>`, `<div rst-backdrop inert>`,
	} {
		if !strings.Contains(sample, want) {
			t.Errorf("modal sample missing %q: %s", want, sample)
		}
	}
	if strings.Contains(sample, `<div rst-modal-panel>`) {
		t.Errorf("the modal panel is still a div: %s", sample)
	}
	// A dialog role with no accessible name is announced as "dialog" and
	// nothing else, and fails axe's aria-dialog-name — a failure this
	// vocabulary created for itself the moment the panel stopped being a
	// div. The name comes from the panel's own heading rather than a
	// string in this library, so it is already in the page's language.
	id := regexp.MustCompile(`aria-labelledby="([^"]+)"`).FindStringSubmatch(sample)
	if id == nil {
		t.Fatalf("the dialog has no accessible name: %s", sample)
	}
	if !strings.Contains(sample, `<h2 id="`+id[1]+`">`) {
		t.Errorf("aria-labelledby=%q points at no heading in the panel: %s", id[1], sample)
	}
	// Comments stripped first: this file explains ::backdrop and names
	// the reset rule in prose, and a check that cannot tell a selector
	// from a sentence about one is not a check.
	css := cssComment.ReplaceAllString(string(everyFiestaRule()), "")
	i := strings.Index(css, "dialog[rst-modal-panel]")
	if i < 0 {
		t.Fatal("tokens.css has no scoped dialog reset; the UA dialog block would position the panel absolutely")
	}
	rule := css[i:]
	rule = rule[:strings.Index(rule, "}")]
	for _, want := range []string{"position: static", "padding: 0", "margin: 0", "color: inherit"} {
		if !strings.Contains(rule, want) {
			t.Errorf("the dialog reset does not undo the UA block's %q: %s", want, rule)
		}
	}
	// ::backdrop belongs to the top layer, which a rendered-open dialog
	// never reaches. Styling it would be dead CSS that reads as if the
	// scrim came from the element. An open popover is in the top layer
	// (the account card's language sheet), so its backdrop is real.
	for _, rule := range leafRules(css) {
		for _, sel := range splitSelectorList(rule.selector) {
			if strings.Contains(sel, "::backdrop") &&
				!strings.Contains(sel, ":popover-open::backdrop") {
				t.Errorf("tokens.css styles %s; a rendered-open dialog "+
					"never paints one — the overlay div is the scrim", sel)
			}
		}
	}
}

// The search form is inside a <search> landmark, the element HTML added
// for exactly this, and the toolbar strip sizes the landmark rather than
// the form it now wraps — the direct-child selector that used to reach
// the form no longer does.
func TestSearchFormSitsInASearchLandmark(t *testing.T) {
	got := render(t, "list-bar", map[string]any{"SearchAction": "/posts"})
	if !strings.Contains(got, "<search><form") || !strings.Contains(got, "</form></search>") {
		t.Errorf("the search form is not wrapped in a <search> landmark: %s", got)
	}
	css := string(everyFiestaRule())
	for _, want := range []string{"[rst-lbar] > search", "[rst-list] > search"} {
		if !strings.Contains(css, want) {
			t.Errorf("tokens.css has no %q rule; wrapping the form broke the layout it used to size", want)
		}
	}
}

func TestDropdownRendersADetailsMenuOfLinks(t *testing.T) {
	got := render(t, "dropdown", map[string]any{
		"Label": "All",
		"Aria":  "Filter by status: All",
		"Items": []any{
			map[string]any{"Href": "/admin/posts", "Label": "All", "Current": true},
			map[string]any{"Href": "/admin/posts?status=draft", "Label": "Drafts"},
		},
	})
	for _, want := range []string{
		`<details rst-dropdown name="rst-menus">`,
		`<summary rst-btn aria-label="Filter by status: All">All`,
		`<a href="/admin/posts" aria-current="true">All`,
		`<a href="/admin/posts?status=draft">Drafts</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	// The current item is marked twice — attribute and check icon; the
	// non-current one carries neither.
	if !strings.Contains(got, `path d="M20 6 9 17l-5-5"`) {
		t.Errorf("current item lost its check icon: %s", got)
	}
	if strings.Count(got, "aria-current") != 1 {
		t.Errorf("aria-current should mark exactly the current item: %s", got)
	}
}

func TestDropdownMinimalFixture(t *testing.T) {
	got := render(t, "dropdown", map[string]any{
		"Label": "Sort",
		"Items": []any{map[string]any{"Href": "/x", "Label": "Newest"}},
	})
	if strings.Contains(got, "aria-label") {
		t.Errorf("Aria was absent but an aria-label rendered: %s", got)
	}
	if !strings.Contains(got, `path d="m6 9 6 6 6-6"`) {
		t.Errorf("summary lost its disclosure chevron: %s", got)
	}
}

func TestFieldTextMaximalFixture(t *testing.T) {
	got := render(t, "field-text", map[string]any{
		"Name": "title", "Label": "Title", "Value": "Hello", "Type": "text",
		"Required": true, "Hint": "Shown in the list.", "Error": "Title is required.",
		"Autocomplete": "off",
	})
	for _, want := range []string{
		`<div rst-field>`,
		`<label rst-field-label for="title">Title`,
		`<span rst-field-required aria-hidden="true">*</span>`,
		`<input rst-input id="title" name="title" type="text" value="Hello" autocomplete="off" required aria-invalid="true" aria-describedby="title-hint title-error">`,
		`<small rst-field-hint id="title-hint">Shown in the list.</small>`,
		`<small rst-field-error id="title-error">Title is required.</small>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

func TestFieldTextMinimalFixture(t *testing.T) {
	got := render(t, "field-text", map[string]any{"Name": "q", "Label": "Query"})
	if !strings.Contains(got, `<input rst-input id="q" name="q" type="text">`) {
		t.Errorf("minimal input wrong: %s", got)
	}
	for _, absent := range []string{"aria-describedby", "aria-invalid", "required", "value=", "rst-field-hint", "rst-field-error"} {
		if strings.Contains(got, absent) {
			t.Errorf("%q rendered without its key: %s", absent, got)
		}
	}
}

// Minlength and Autofocus are the two attributes the auth screens
// needed when they moved off hand-written markup, and both are the
// omit-when-unset kind — TestFieldTextMinimalFixture would not notice
// either of them leaking, because neither name appears in its absent
// list. Assert the rendered attribute and its absence together.
func TestFieldTextEmitsMinlengthAndAutofocusOnlyWhenAsked(t *testing.T) {
	got := render(t, "field-text", map[string]any{
		"Name": "password", "Label": "Password", "Type": "password",
		"Minlength": "8", "Autofocus": true, "Required": true,
	})
	if !strings.Contains(got, `minlength="8" autofocus required`) {
		t.Errorf("minlength/autofocus wrong: %s", got)
	}
	without := render(t, "field-text", map[string]any{"Name": "q", "Label": "Query"})
	for _, absent := range []string{"minlength", "autofocus"} {
		if strings.Contains(without, absent) {
			t.Errorf("%q rendered without its key: %s", absent, without)
		}
	}
}

// Primary is a variant token in the kind's value, not a second
// attribute and not a class, so it composes with the other tokens the
// value slot carries. The bare case is pinned as hard as the set one:
// an unconditional rst-input="" would still match [rst-input], so
// nothing would look broken while every plain field grew an empty
// value the grammar never asked for.
func TestFieldTextPrimaryIsAVariantToken(t *testing.T) {
	on := render(t, "field-text", map[string]any{"Name": "title", "Label": "Title", "Primary": true})
	if !strings.Contains(on, `<input rst-input="primary" id="title"`) {
		t.Errorf("Primary did not reach the value slot: %s", on)
	}
	off := render(t, "field-text", map[string]any{"Name": "title", "Label": "Title"})
	if strings.Contains(off, "rst-input=") {
		t.Errorf("a field with no Primary grew a value: %s", off)
	}
}

// field carries Short already, so Primary has to share the value slot
// with it rather than replace it — the ~= matching is what makes two
// variants of one kind legal, and this is the only partial where two
// can meet.
func TestFieldComposesShortAndPrimary(t *testing.T) {
	for _, c := range []struct {
		name string
		data map[string]any
		want string
	}{
		{"neither", map[string]any{}, `<input rst-input type="text"`},
		{"short", map[string]any{"Short": true}, `<input rst-input="short" type="text"`},
		{"primary", map[string]any{"Primary": true}, `<input rst-input="primary" type="text"`},
		{"both", map[string]any{"Short": true, "Primary": true}, `<input rst-input="short primary" type="text"`},
	} {
		c.data["ID"], c.data["Name"], c.data["Label"] = "f", "f", "L"
		if got := render(t, "field", c.data); !strings.Contains(got, c.want) {
			t.Errorf("%s: want %q in %s", c.name, c.want, got)
		}
	}
}

// aria-describedby lists only ids that exist: hint alone, error alone.
func TestFieldTextDescribedByMatchesRenderedIds(t *testing.T) {
	hintOnly := render(t, "field-text", map[string]any{"Name": "a", "Label": "A", "Hint": "h"})
	if !strings.Contains(hintOnly, `aria-describedby="a-hint"`) {
		t.Errorf("hint-only describedby wrong: %s", hintOnly)
	}
	errOnly := render(t, "field-text", map[string]any{"Name": "a", "Label": "A", "Error": "e"})
	if !strings.Contains(errOnly, `aria-describedby="a-error"`) {
		t.Errorf("error-only describedby wrong: %s", errOnly)
	}
}

func TestFieldTextareaMaximalFixture(t *testing.T) {
	got := render(t, "field-textarea", map[string]any{
		"Name": "body", "Label": "Body", "Value": "Hello\n\nWorld",
		"Rows": 18, "Required": true, "Hint": "Plain text.", "Error": "Too long.",
	})
	for _, want := range []string{
		`<label rst-field-label for="body">Body`,
		`<textarea rst-textarea id="body" name="body" rows="18" required ` +
			`aria-invalid="true" aria-describedby="body-hint body-error">` +
			"\nHello",
		`<small rst-field-hint id="body-hint">Plain text.</small>`,
		`<small rst-field-error id="body-error">Too long.</small>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

func TestFieldTextareaMinimalFixture(t *testing.T) {
	got := render(t, "field-textarea", map[string]any{"Name": "notes", "Label": "Notes"})
	if !strings.Contains(got, `<textarea rst-textarea id="notes" `+
		"name=\"notes\">\n</textarea>") {
		t.Errorf("minimal textarea wrong: %s", got)
	}
	if strings.Contains(got, "rows=") {
		t.Errorf("rows rendered without the key: %s", got)
	}
}

func TestFormFootRendersSubmitAndCancel(t *testing.T) {
	got := render(t, "form-foot", map[string]any{
		"Submit": "Save", "CancelHref": "/admin/posts", "CancelLabel": "Back to posts",
	})
	for _, want := range []string{
		`<div rst-form-foot>`,
		`<button rst-btn="primary lg" type="submit">Save</button>`,
		`<a rst-btn="lg" href="/admin/posts">Back to posts</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

func TestFormFootMinimalFixture(t *testing.T) {
	got := render(t, "form-foot", map[string]any{"Submit": "Create"})
	if strings.Contains(got, "<a ") {
		t.Errorf("cancel link rendered without CancelHref: %s", got)
	}
}

// F2's second half: the focus ring covers the whole app column, so a
// hand-rolled control inside [rst-page] no longer restates the outline.
func TestFocusRingScopeIncludesThePageColumn(t *testing.T) {
	css := string(everyFiestaRule())
	if !strings.Contains(css, ":where([rst-page],") {
		t.Error("tokens.css :focus-visible scope does not start with [rst-page]")
	}
}

func TestDetailListRendersLabelValueRows(t *testing.T) {
	got := render(t, "detail-list", map[string]any{
		"Items": []any{
			map[string]any{"Label": "Title", "Value": "Hello"},
			map[string]any{"Label": "Price", "Value": "$1.00", "Mono": true},
		},
	})
	for _, want := range []string{
		`<dl rst-detail>`,
		`<dt>Title</dt>`, `<dd>Hello</dd>`,
		`<dt>Price</dt>`, `<dd class="rst-mono">$1.00</dd>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

func TestDetailListEmptyItemsRendersEmptyList(t *testing.T) {
	got := render(t, "detail-list", map[string]any{"Items": []any{}})
	if !strings.Contains(got, `<dl rst-detail>`) || strings.Contains(got, "<dt>") {
		t.Errorf("empty detail-list wrong: %s", got)
	}
}

// A date in a detail list is a moment, and a moment is <time>. The
// element is what a machine can read; the text stays whatever the caller
// formatted for a person, because the framework does not format dates —
// that is a locale's business and the caller has the locale.
//
// Both directions are asserted, and the second is the one that matters:
// an item with no DateTime must render exactly as it did before, with no
// empty element around it. A partial that wrapped every value would make
// <time> mean "a value" rather than "a moment", which is worse than not
// having it at all — an identifier or a quantity is not a time, however
// numeric it looks.
func TestDetailListMarksAMomentAsTime(t *testing.T) {
	got := render(t, "detail-list", map[string]any{
		"Items": []any{
			map[string]any{"Label": "Published", "Value": "2 August 2026", "DateTime": "2026-08-02"},
			map[string]any{"Label": "Reference", "Value": "post_01H9ZQ", "Mono": true},
		},
	})
	if want := `<dd><time datetime="2026-08-02">2 August 2026</time></dd>`; !strings.Contains(got, want) {
		t.Errorf("a dated item does not carry its machine-readable moment.\nwant %q\ngot  %s", want, got)
	}
	if want := `<dd class="rst-mono">post_01H9ZQ</dd>`; !strings.Contains(got, want) {
		t.Errorf("an item with no DateTime must render exactly as it did before.\nwant %q\ngot  %s", want, got)
	}
	if n := strings.Count(got, "<time"); n != 1 {
		t.Errorf("%d time elements for one dated item of two; a reference number is not a moment", n)
	}
}

// job-status emits data-poll (and its spinner) only while running — that
// attribute's presence is how the shim knows to keep polling, and its
// absence is how the shim stops. A done job must never carry it.
func TestJobStatusPollsWhileRunningAndStopsWhenDone(t *testing.T) {
	running := render(t, "job-status", map[string]any{
		"Name": "Export", "Status": "running", "Progress": "42%",
		"PollURL": "/jobs/1/status", "PollSeconds": 2,
	})
	for _, want := range []string{
		`data-poll="/jobs/1/status"`, `data-poll-every="2"`, "rst-spin",
	} {
		if !strings.Contains(running, want) {
			t.Errorf("missing %q: %s", want, running)
		}
	}

	done := render(t, "job-status", map[string]any{"Name": "Export", "Status": "done"})
	if strings.Contains(done, "data-poll") {
		t.Errorf("a done job must not carry data-poll: %s", done)
	}
	if strings.Contains(done, "rst-spin") {
		t.Errorf("a done job must not carry the spinner: %s", done)
	}
}

// PushURL is the partial's opt-in server-push key: set, a running job
// carries data-poll-push beside data-poll; unset, the markup is
// byte-for-byte today's polling; and a job that stopped running
// carries neither — the shim's signal to stop everything.
func TestJobStatusPushURLIsOptIn(t *testing.T) {
	pushed := render(t, "job-status", map[string]any{
		"Name": "Export", "Status": "running",
		"PollURL": "/jobs/1/fragment", "PollSeconds": 2,
		"PushURL": "/jobs/1/events",
	})
	for _, want := range []string{
		`data-poll="/jobs/1/fragment"`, `data-poll-push="/jobs/1/events"`,
	} {
		if !strings.Contains(pushed, want) {
			t.Errorf("missing %q: %s", want, pushed)
		}
	}

	polled := render(t, "job-status", map[string]any{
		"Name": "Export", "Status": "running",
		"PollURL": "/jobs/1/fragment", "PollSeconds": 2,
	})
	if strings.Contains(polled, "data-poll-push") {
		t.Errorf("data-poll-push rendered without PushURL: %s", polled)
	}

	done := render(t, "job-status", map[string]any{
		"Name": "Export", "Status": "done", "PushURL": "/jobs/1/events",
	})
	if strings.Contains(done, "data-poll-push") {
		t.Errorf("a done job must not carry data-poll-push: %s", done)
	}
}

// .rst-sr-only and the component rules it has to beat are all single
// class selectors, so the cascade falls to source order: declared before
// them it loses, and anything carrying both classes ends up a full-width
// absolutely-positioned box hidden only by clip-path. That is how a
// hidden <select> nearly shipped at full width — the utility must come
// last, and this stops it drifting back.
func TestSrOnlyUtilityComesAfterTheRulesItMustBeat(t *testing.T) {
	css := string(everyFiestaRule())
	srOnly := strings.Index(css, ".rst-sr-only {")
	if srOnly < 0 {
		t.Fatal("tokens.css no longer defines .rst-sr-only")
	}
	for _, competitor := range []string{"[rst-input] {", "[rst-btn] {"} {
		at := strings.Index(css, competitor)
		if at < 0 {
			continue // that component may have been renamed; not this test's business
		}
		if at > srOnly {
			t.Errorf("%s is declared after .rst-sr-only; the utility must come last or it loses the cascade to it", competitor)
		}
	}
}

// A separator inside a menu panel is an <hr>, and a UA <hr> is a thick
// inset 3D rule that looks nothing like the hairline the menus draw. The
// rule that neutralises it existed but was scoped to one panel —
// [rst-row-menu-panel] — so the topbar account menu, which is a
// [rst-dropdown-menu], rendered the browser's own. The panels are one
// surface with three entry points, so the rule has to name all three.
//
// Selectors, not substrings: "[rst-dropdown-menu] hr" is not satisfied
// by "[rst-dropdown-menu] hr" appearing inside some longer selector that
// does not actually match a menu separator.
//
// Values, not substrings either. An earlier version of this gate asked
// only whether the rule body contained "border-top", which
// `border-top: 0` satisfies while the UA's groove comes straight back.
// It takes BOTH halves to neutralise it — `border: 0` to drop the
// inset 3D box, then a real `border-top` to draw the hairline — so both
// are checked, and the width is checked for being non-zero.
func TestEveryMenuSurfaceStylesItsSeparator(t *testing.T) {
	styled := map[string]bool{}
	for _, rule := range leafRules(string(everyFiestaRule())) {
		decls := declarations(rule.body)
		if !resetsBorder(decls["border"]) || !drawsARule(decls["border-top"]) {
			continue
		}
		for _, sel := range selectorList(rule.selector) {
			styled[sel] = true
		}
	}
	for _, want := range []string{
		"[rst-row-menu-panel] hr",
		"[rst-dropdown-menu] hr",
		"[rst-locale] hr",
	} {
		if !styled[want] {
			t.Errorf("no rule both resets the UA border and draws a hairline for %q; that menu renders the browser's own thick inset <hr>", want)
		}
	}
}

// declarations splits a rule body into property → value. Last wins,
// as the cascade does within one block.
func declarations(body string) map[string]string {
	out := map[string]string{}
	for _, d := range strings.Split(body, ";") {
		prop, val, ok := strings.Cut(d, ":")
		if !ok {
			continue
		}
		out[strings.ToLower(strings.TrimSpace(prop))] = strings.TrimSpace(val)
	}
	return out
}

// resetsBorder reports whether a value drops the UA's inset 3D border
// altogether. Only the shorthand does that; a longhand leaves three
// sides of groove behind.
func resetsBorder(val string) bool {
	switch strings.ToLower(val) {
	case "0", "0px", "none":
		return true
	}
	return false
}

// drawsARule reports whether a border-top value paints a visible line:
// a width that is not zero, and a style that is not none. "0",
// "0 solid …" and "1px none …" all fail it.
func drawsARule(val string) bool {
	fields := strings.Fields(strings.ToLower(val))
	if len(fields) == 0 {
		return false
	}
	for _, f := range fields {
		if f == "none" || f == "hidden" {
			return false
		}
	}
	width := fields[0]
	if width == "0" {
		return false
	}
	// A bare unit-ful zero — 0px, 0rem, 0em — is still zero.
	if num := strings.TrimRight(width, "abcdefghijklmnopqrstuvwxyz%"); num != "" {
		if f, err := strconv.ParseFloat(num, 64); err == nil && f == 0 {
			return false
		}
	}
	return true
}

// The sidebar rail's foot is one profile menu: an avatar button that
// opens a card holding the person's name, the scheme, the language and
// the account's links, in a wrapper the LAYOUT owns, because the blocks
// inside it are app-supplied markup the shell cannot style by class. It
// is a menu rather than the blocks laid out flat because on a phone the
// same control sits at the end of the header row, and the foot of a
// long index is out of reach. The geometry (a drop-up at the foot, a dropdown
// at the top on a phone) is measured in profile_browser_test.go; this
// pins the markup it needs.
func TestTheSidebarRailFootIsOneProfileMenu(t *testing.T) {
	src, ok := Layout("sidebar")
	if !ok {
		t.Fatal("no sidebar layout")
	}
	s := string(src)
	foot := strings.Index(s, `<div rst-shell-rail-foot>`)
	if foot < 0 {
		t.Fatal("layouts/sidebar.html has no rail foot; the profile has nothing to sit at the bottom of")
	}
	nav := strings.Index(s, `<nav rst-shell-nav>`)
	if nav < 0 || nav > foot {
		t.Error("the rail's nav does not come before its foot: focus order on a desktop must match the rail, top to bottom")
	}
	// rst-shell-menu, NOT rst-menus: <details name> exclusivity is
	// document-wide, and the Language row's fallback inside the card is
	// in rst-menus, so sharing that group would close the card the
	// moment the row opened.
	const open = `<div rst-shell-rail-foot><details rst-dropdown rst-shell-profile name="rst-shell-menu"><summary><span rst-shell-avatar>{{block "profile" .}}`
	if !strings.HasPrefix(s[foot:], open) {
		t.Errorf("the rail foot does not open with the profile menu and its avatar summary; it reads %.200q", s[foot:])
	}
	inside := `<div rst-dropdown-menu><div rst-shell-who>` +
		`{{template "profile" .}}</div>` + cardSchemeBlock +
		cardLocaleBlock + `{{block "account" .}}{{end}}` +
		`</div></details></div>`
	if card := strings.Index(s, inside); card < foot {
		t.Error("the profile card does not hold the person, then the " +
			"colour scheme, then the language, then the account's " +
			"links, in that order and inside the rail foot")
	}
	// The default avatar, for an app with no profile block: the empty
	// avatar circle, named with the shell's existing Account string, so
	// the button is never unnamed and no new string is needed.
	out := renderShellLayout(t, "sidebar", `{{define "account"}}<a href="/out">Sign out</a>{{end}}`)
	if want := `<summary><span rst-shell-avatar><span rst-person-av="empty placeholder" aria-hidden="true"></span><span rst-person-name>` + defaultT("rastrillo.ui.shell_account") + `</span></span></summary>`; !strings.Contains(out, want) {
		t.Errorf("an app with no profile block renders no default avatar %q:\n%s", want, out)
	}
	css := string(everyFiestaRule())
	if !strings.Contains(css, `[rst-shell-rail-foot]:has([rst-shell-who]:only-child [rst-person-av~="placeholder"])`) {
		t.Error("tokens.css does not hide the placeholder profile with " +
			"nothing to choose: a layout whose card holds no scheme, " +
			"language or account would get a button opening an empty card")
	}
	// The card always holds the scheme control, so that rule never hides
	// a signed-out reader's way to the scheme and the language.
	signedOut := `<div rst-shell-who>` +
		`<span rst-person-av="empty placeholder" aria-hidden="true"></span>` +
		`<span rst-person-name>` + defaultT("rastrillo.ui.shell_account") +
		`</span></div><div rst-menu-row>`
	if !strings.Contains(out, signedOut) {
		t.Errorf("the signed-out card's head is not followed by the "+
			"Appearance row:\n%s", out)
	}
}

// The console's and the topbar's account card is in the bar: its
// summary is the person's avatar on a phone and "Account" with a caret
// at 800px and up (both are in the markup and tokens.css shows one),
// and the card it opens is headed by the person's name, then the
// scheme, the language and the account's links.
func TestTheBarShellsAccountCardCarriesTheProfile(t *testing.T) {
	for _, shell := range []string{"console", "topbar"} {
		src, ok := Layout(shell)
		if !ok {
			t.Fatalf("no %s layout", shell)
		}
		source := string(src)
		for _, want := range []string{
			`<details rst-dropdown rst-shell-account name="rst-shell-menu">
<summary><span rst-shell-avatar>{{block "profile" .}}`,
			`<span rst-shell-account-label>` +
				`{{T $L "rastrillo.ui.shell_account"}}</span>` +
				`<span rst-caret aria-hidden="true">` +
				`{{icon "chevron-down"}}</span></summary>
<div rst-dropdown-menu>
<div rst-shell-who>{{template "profile" .}}</div>
` + cardSchemeBlock + `
` + cardLocaleBlock + `
{{block "account" .}}{{end}}
</div>
</details>
</header>`,
		} {
			if !strings.Contains(source, want) {
				t.Errorf("layouts/%s.html is missing %q", shell, want)
			}
		}
		bar := strings.Index(source, "<header rst-shell-bar>")
		heading := strings.Index(source, "<h1 rst-shell-title>")
		card := strings.Index(source, "<details rst-dropdown rst-shell-account")
		if !(bar >= 0 && bar < heading && heading < card) {
			t.Errorf("the %s's index <h1> is not in the bar before the "+
				"card: on the index the bar is the header row, the app's "+
				"name at the centre and the avatar at the end", shell)
		}
	}
}

func TestLocaleMenuRenders(t *testing.T) {
	tmpl := template.Must(template.New("").Funcs(Funcs()).ParseFS(Templates(), "*.html"))
	items := []rastrillo.LocaleItem{
		{Code: "en", Name: "English", Href: "/en/orders"},
		{Code: "ga", Name: "Gaeilge", Href: "/ga/orders", Current: true},
	}
	var b strings.Builder
	if err := tmpl.ExecuteTemplate(&b, "locale-menu", map[string]any{"Items": items, "Return": "/orders?page=2"}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		`<details rst-dropdown rst-locale`,
		`action="/_locale"`,
		`name="locale" value="ga"`,
		`name="return" value="/orders?page=2"`,
		`aria-current="true"`,
		`lang="ga"`,
		`>Gaeilge<`,
		`Language`, // the summary, from the base catalog via defaultT
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	b.Reset()
	if err := tmpl.ExecuteTemplate(&b, "locale-menu", map[string]any{"Items": []rastrillo.LocaleItem{}}); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(b.String()) != "" {
		t.Errorf("empty Items must render nothing, got %q", b.String())
	}
}

// Every theme file must declare exactly the same set of --rst-*
// properties as day, the reference theme. A theme that forgets a token
// does not fail loudly at render time — it silently falls back to
// whatever the cascade already had, which in a scaffolded app is
// nothing at all, so the affected element renders unstyled rather than
// wrong. Since v2 that set includes the shape tokens (the radii and the
// four depth values), which used to be tokens.css's and are now part of
// what a theme has to answer for. Names only: values are the theme's
// whole point, and their contrast is contrast_test.go's job.
func TestThemesDeclareIdenticalTokenSets(t *testing.T) {
	names := ThemeNames()
	if len(names) == 0 || names[0] != "day" {
		t.Fatalf("ThemeNames = %v; day must exist and come first", names)
	}
	want := themePropSet(t, "day")
	if len(want) == 0 {
		t.Fatal("day declares no --rst- properties")
	}
	for _, shape := range []string{
		"--rst-radius", "--rst-radius-sm", "--rst-radius-pill",
		"--rst-shadow-pop", "--rst-shadow-knob", "--rst-shadow-knob-hover", "--rst-shadow-lift", "--rst-overlay",
		// The depth axis (spec C2, as amended by A6 and A15). day turns
		// it on; plain and signal declare the same names at today's
		// values. A name missing from day here is a token tokens.css
		// would read through its fallback forever.
		"--rst-accent-fill", "--rst-accent-fill-hover", "--rst-accent-fill-edge", "--rst-accent-fill-edge-hover", "--rst-on-accent-fill",
		"--rst-danger-fill", "--rst-danger-fill-hover", "--rst-danger-fill-edge", "--rst-danger-fill-edge-hover", "--rst-on-danger-fill", "--rst-on-danger-fill-hover", "--rst-danger-hover-filter",
		"--rst-control-face", "--rst-control-face-hover", "--rst-control-face-press", "--rst-control-border", "--rst-control-border-hover", "--rst-control-text-hover",
		"--rst-ghost-edge", "--rst-ghost-face-hover", "--rst-ghost-edge-hover", "--rst-summary-face", "--rst-summary-face-hover", "--rst-summary-edge", "--rst-summary-edge-hover", "--rst-summary-radius",
		"--rst-depth-hl", "--rst-depth-contact", "--rst-depth-ambient", "--rst-depth-face", "--rst-press-drop",
		"--rst-knob", "--rst-knob-shade", "--rst-track-off",
		"--rst-switch-w", "--rst-switch-h", "--rst-switch-knob", "--rst-switch-touch-w", "--rst-switch-touch-h", "--rst-switch-touch-knob",
		"--rst-tint-hover", "--rst-tint-press", "--rst-tint-tap", "--rst-tint-card-hover", "--rst-tint-tile-hover", "--rst-tint-tile-press", "--rst-tint-group-hover", "--rst-row-tint-hover", "--rst-row-tint-press", "--rst-focus-edge", "--rst-focus-halo",
		"--rst-sheen-fill", "--rst-sheen-plain", "--rst-light-rim", "--rst-light-wash",
		"--rst-press-wash", "--rst-press-spot", "--rst-press-wash-plain", "--rst-press-spot-plain",
		"--rst-title-size", "--rst-title-weight", "--rst-title-track", "--rst-heading-size",
		"--rst-label-case", "--rst-label-track", "--rst-rail-bg",
		"--rst-nav-current-bg", "--rst-nav-current-fg",
	} {
		if !want[shape] {
			t.Errorf("day does not declare %s; the shape axis is the theme's since v2", shape)
		}
	}
	for _, n := range names[1:] {
		got := themePropSet(t, n)
		for p := range want {
			if !got[p] {
				t.Errorf("theme %s is missing %s", n, p)
			}
		}
		for p := range got {
			if !want[p] {
				t.Errorf("theme %s declares %s, which day does not", n, p)
			}
		}
	}
}

// themePropSet: every --rst-* name declared anywhere in the theme file.
func themePropSet(t *testing.T, name string) map[string]bool {
	t.Helper()
	css, ok := ThemeCSS(name)
	if !ok {
		t.Fatalf("ThemeCSS(%q) missing", name)
	}
	out := map[string]bool{}
	for _, m := range regexp.MustCompile(`(--rst-[a-z0-9-]+)\s*:`).FindAllStringSubmatch(string(css), -1) {
		out[m[1]] = true
	}
	return out
}

// schemeNumberBlocks returns the bodies of a theme's two dark-number
// blocks, or nil when it has none, and fails the test for every problem
// schemeNumberProblems reports.
func schemeNumberBlocks(t *testing.T, name, css string) []string {
	t.Helper()
	blocks, problems := schemeNumberProblems(name, css)
	for _, p := range problems {
		t.Error(p)
	}
	return blocks
}

// schemeNumberProblems reads a theme file against the shape A4 allows:
// one `:root {` block; the two toggle rules
// `:root[data-theme="light"] { color-scheme: light; }` and
// `:root[data-theme="dark"] { color-scheme: dark; }`; and, together or
// not at all, `:root[data-theme="dark"] { numbers }` and
// `@media (prefers-color-scheme: dark) { :root:not([data-theme="light"]) { numbers } }`.
// Every declaration in a number block must be a --rst-* name with a
// bare number (an optional px, em or rem unit), nothing else may be in
// the block, the two blocks must carry identical declarations, and
// every name restated must be declared in :root as a number too. Both
// blocks, because a reader who chose Dark has data-theme and a reader on
// System on a dark OS has only the media query; one block alone hands
// the other reader the light numbers. Nothing beyond those five pieces
// may be in the file: anything else is the second palette block
// light-dark() was adopted to make impossible.
func schemeNumberProblems(name, css string) (blocks []string, problems []string) {
	where := "themes/" + name + ".css"
	bad := func(format string, args ...any) { problems = append(problems, where+": "+fmt.Sprintf(format, args...)) }
	stripped := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
	const (
		toggleLight = `:root[data-theme="light"] { color-scheme: light; }`
		toggleDark  = `:root[data-theme="dark"] { color-scheme: dark; }`
	)
	if strings.Count(stripped, toggleLight) != 1 || strings.Count(stripped, toggleDark) != 1 {
		bad("does not carry the two toggle rules exactly once")
	}
	rest := strings.Replace(strings.Replace(stripped, toggleLight, "", 1), toggleDark, "", 1)
	// One more block is allowed: a relative-colour redeclaration of
	// names :root already declares (day's hue-derived fills), so that an
	// engine below the floor keeps the :root value instead of a fill
	// that resolves to nothing (derived_test.go). Nothing else may be in
	// it, and it may not introduce a name.
	supports, rest := accentSupportsBlock(rest)
	rootRe := regexp.MustCompile(`(?s):root \{(.*?)\n\}`)
	rootM := rootRe.FindStringSubmatch(rest)
	if rootM == nil {
		bad("has no :root block")
		return nil, problems
	}
	root := rootM[1]
	rest = strings.Replace(rest, rootM[0], "", 1)
	if supports != "" {
		declaredInRoot := parseTokens(root)
		for name := range parseTokens(supports) {
			if _, ok := declaredInRoot[name]; !ok {
				bad("redeclares %s in its relative-colour block but never declares it in :root, so an engine without relative colour has no value for it", name)
			}
		}
		if strings.TrimSpace(regexp.MustCompile(`--rst-[a-z0-9-]+\s*:[^;]+;`).ReplaceAllString(supports, "")) != "" {
			bad("carries something other than --rst-* declarations in its relative-colour block")
		}
	}
	attr := regexp.MustCompile(`:root\[data-theme="dark"\] \{([^{}]*)\}`).FindAllStringSubmatch(rest, -1)
	media := regexp.MustCompile(`@media \(prefers-color-scheme: dark\) \{\s*:root:not\(\[data-theme="light"\]\) \{([^{}]*)\}\s*\}`).FindAllStringSubmatch(rest, -1)
	for _, m := range attr {
		rest = strings.Replace(rest, m[0], "", 1)
	}
	for _, m := range media {
		rest = strings.Replace(rest, m[0], "", 1)
	}
	if strings.TrimSpace(rest) != "" {
		bad("carries rules beyond :root, the toggles and the two dark-number blocks:\n%s", strings.TrimSpace(rest))
	}
	if len(attr) == 0 && len(media) == 0 {
		return nil, problems
	}
	if len(attr) != 1 || len(media) != 1 {
		bad("has %d attribute and %d media dark-number blocks, want one of each or none", len(attr), len(media))
		return nil, problems
	}
	decl := regexp.MustCompile(`^(--rst-[a-z0-9-]+)\s*:\s*(.+)$`)
	num := regexp.MustCompile(`^-?[0-9]*\.?[0-9]+(px|em|rem)?$`)
	inRoot := parseTokens(root)
	read := func(body string) map[string]string {
		out := map[string]string{}
		// Every declaration is consumed by the numeric grammar, or the
		// block is rejected: a stray `color: red;` must not pass because
		// the reader only looked for --rst- names.
		for _, d := range strings.Split(body, ";") {
			d = strings.TrimSpace(d)
			if d == "" {
				continue
			}
			m := decl.FindStringSubmatch(d)
			if m == nil {
				bad("has %q in a scheme block; only --rst-* numbers may be restated per scheme", d)
				continue
			}
			v := strings.TrimSpace(m[2])
			if !num.MatchString(v) {
				bad("restates %s as %q in a scheme block; only numbers may be restated per scheme", m[1], v)
			}
			if rv, ok := inRoot[m[1]]; !ok {
				bad("restates %s for dark but never declares it in :root", m[1])
			} else if !num.MatchString(rv) {
				bad("declares %s as %q in :root; a number restated per scheme must be a number there too", m[1], rv)
			}
			out[m[1]] = v
		}
		return out
	}
	a, m := read(attr[0][1]), read(media[0][1])
	if !reflect.DeepEqual(a, m) {
		bad("two dark-number blocks differ: attribute %v, media %v", a, m)
	}
	return []string{attr[0][1], media[0][1]}, problems
}

// TestSchemeNumberGateRejectsWhatItMustReject feeds the gate the shapes
// it exists to refuse, since a gate that only ever sees the shipped
// themes is not known to refuse anything.
func TestSchemeNumberGateRejectsWhatItMustReject(t *testing.T) {
	const good = ":root {\n  --rst-bg: light-dark(#fff, #000);\n  --rst-press-wash: 0.08;\n}\n:root[data-theme=\"light\"] { color-scheme: light; }\n:root[data-theme=\"dark\"] { color-scheme: dark; }\n:root[data-theme=\"dark\"] { --rst-press-wash: 0.18; }\n@media (prefers-color-scheme: dark) { :root:not([data-theme=\"light\"]) { --rst-press-wash: 0.18; } }\n"
	if blocks, problems := schemeNumberProblems("good", good); len(problems) != 0 || len(blocks) != 2 {
		t.Fatalf("the well-formed theme was refused: %v (%d blocks)", problems, len(blocks))
	}
	withSupports := good + "@supports (color: oklch(from red l c h)) {\n  :root {\n    --rst-bg: light-dark(oklch(from #fff 0.5 c h), #000);\n  }\n}\n"
	if _, problems := schemeNumberProblems("good", withSupports); len(problems) != 0 {
		t.Fatalf("a relative-colour block restating a :root name was refused: %v", problems)
	}
	for name, css := range map[string]string{
		"a colour in a block":                  strings.ReplaceAll(good, "--rst-press-wash: 0.18;", "--rst-press-wash: 0.18; color: red;"),
		"a colour restated":                    strings.ReplaceAll(good, "--rst-press-wash: 0.18;", "--rst-bg: #111;"),
		"only one block":                       strings.Replace(good, "@media (prefers-color-scheme: dark) { :root:not([data-theme=\"light\"]) { --rst-press-wash: 0.18; } }\n", "", 1),
		"blocks that differ":                   strings.Replace(good, ":root[data-theme=\"dark\"] { --rst-press-wash: 0.18; }", ":root[data-theme=\"dark\"] { --rst-press-wash: 0.30; }", 1),
		"a number not in root":                 strings.ReplaceAll(good, "--rst-press-wash: 0.18;", "--rst-press-spot: 0.3;"),
		"a root default not a number":          strings.Replace(good, "--rst-press-wash: 0.08;", "--rst-press-wash: calc(1 - 0.92);", 1),
		"an extra rule":                        good + ".rst-btn { color: red; }\n",
		"color-scheme in a block":              strings.ReplaceAll(good, "--rst-press-wash: 0.18;", "--rst-press-wash: 0.18; color-scheme: dark;"),
		"a supports block with a new name":     good + "@supports (color: oklch(from red l c h)) {\n  :root {\n    --rst-new: #fff;\n  }\n}\n",
		"a supports block with a rule":         good + "@supports (color: oklch(from red l c h)) {\n  :root {\n    --rst-bg: #fff; color: red;\n  }\n}\n",
		"a supports block for another feature": good + "@supports (color: oklch(0.5 0.1 20)) {\n  :root {\n    --rst-bg: #fff;\n  }\n}\n",
	} {
		if _, problems := schemeNumberProblems("bad", css); len(problems) == 0 {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestTokensCSSHasNoColourLiterals(t *testing.T) {
	// After the split, the structural stylesheets may reference colours only
	// via var(); bare hex in a *declaration value* means a colour leaked
	// back in. Exempt: none — the three rgba() literals that used to live
	// here (the switch knob shadow, the seg-tab lift shadow, the modal
	// scrim) are gone too, replaced with var(--rst-shadow-knob),
	// var(--rst-shadow-lift) and var(--rst-overlay) declared per theme —
	// so this gate also matches rgba()/rgb()/hsl() function values, not
	// just bare hex, to keep that claim enforced instead of just stated.
	decl := regexp.MustCompile(`:\s*[^;]*(#[0-9a-fA-F]{3,6}|rgba?\(|hsl\()`)
	// Ink and light (A5): tokens.css may paint pure black or pure white
	// at an alpha, where the strength is a number token or a fixed
	// fraction. Those two spellings are the only literals allowed; a
	// line that mixes one with any other colour function still fails.
	achromatic := regexp.MustCompile(`rgb\((0 0 0|255 255 255) / `)
	// data.css's charts fall back to a series colour of their own.
	structural := string(everyFiestaRuleBut("data.css"))
	for i, line := range strings.Split(structural, "\n") {
		stripped := achromatic.ReplaceAllString(line, "ink(")
		if (strings.Contains(stripped, "#") || strings.Contains(stripped, "rgb") || strings.Contains(stripped, "hsl")) && decl.MatchString(stripped) {
			t.Errorf("tokens.css line %d declares a colour literal: %s", i+1, strings.TrimSpace(line))
		}
	}
}

// The three shells are real templates, not documentation: each one
// parses with the ui funcs, defines "layout", executes against nil data
// (so a struct-vs-map decision in an app cannot break a shell), and
// resolves every catalog key it names.
func TestLayoutsParseAndRender(t *testing.T) {
	if got := LayoutNames(); !reflect.DeepEqual(got, []string{"column", "topbar", "sidebar", "console", "stage"}) {
		t.Fatalf("LayoutNames = %v", got)
	}
	for _, name := range LayoutNames() {
		t.Run(name, func(t *testing.T) {
			src, ok := Layout(name)
			if !ok {
				t.Fatal("missing")
			}
			// ui's partials first, as every app parses them: a shell's
			// locale block calls the locale-menu partial.
			tmpl := template.Must(template.Must(template.New("layout").Funcs(Funcs()).Funcs(template.FuncMap{
				"asset":      func(p string) string { return "/" + p },
				"iconAssets": func() template.HTML { return "" },
			}).ParseFS(Templates(), "*.html")).Parse(string(src)))
			template.Must(tmpl.Parse(`{{define "content"}}CONTENT-SENTINEL{{end}}`))
			var b strings.Builder
			if err := tmpl.ExecuteTemplate(&b, "layout", nil); err != nil {
				t.Fatal(err)
			}
			out := b.String()
			for _, want := range []string{"CONTENT-SENTINEL",
				"static/theme.css", "static/core.css", `id="main"`,
				"Skip to content"} {
				if !strings.Contains(out, want) {
					t.Errorf("%s: missing %q", name, want)
				}
			}
			if strings.Contains(out, "rastrillo.ui.") {
				t.Errorf("%s: an unresolved catalog key leaked into the page", name)
			}
		})
	}
}

// Every shell leaves the app a slot in <head>. It is the one extension
// point a page frame cannot do without and the three shells did not
// have: a favicon, an Open Graph tag, one more stylesheet, an inline
// script that has to run before the body. Without it the only way to
// add any of those was to stop using ui.Layout at all.
//
// Last in the head on purpose, and asserted so: an app's own
// stylesheet has to come after tokens.css and the theme, or it loses
// every tie it should win.
func TestEveryShellLeavesTheAppASlotInTheHead(t *testing.T) {
	for _, name := range LayoutNames() {
		src, ok := Layout(name)
		if !ok {
			t.Fatalf("Layout(%q) missing", name)
		}
		s := string(src)
		i := strings.Index(s, `{{block "head" .}}{{end}}`)
		if i < 0 {
			t.Errorf("layouts/%s.html declares no head block — an app has nowhere to put a favicon", name)
			continue
		}
		head := strings.Index(s, "</head>")
		if head < 0 || i > head {
			t.Errorf("layouts/%s.html's head block is not inside <head>", name)
			continue
		}
		if last := strings.LastIndex(s[:head], "<link"); last > i {
			t.Errorf("layouts/%s.html loads a stylesheet after the head block; an app's own CSS would lose the tie", name)
		}
	}
}

// The error page renders one of the five statuses the base catalog
// words, falls back to the generic wording for anything else, and never
// invents navigation the app did not give it.
func TestErrorPageWordsTheFiveKnownStatuses(t *testing.T) {
	for status, want := range map[int]string{
		// Escaped as html/template writes them: the apostrophes in the
		// catalog's English come out as &#39; in the page.
		404: "We can&#39;t find that page",
		403: "You can&#39;t see this",
		422: "That didn&#39;t go through",
		500: "Something went wrong on our side",
		503: "We&#39;re briefly unavailable",
	} {
		got := render(t, "error-page", map[string]any{"Status": status})
		if !strings.Contains(got, want) {
			t.Errorf("status %d: title %q missing from:\n%s", status, want, got)
		}
		if !strings.Contains(got, `<p rst-error-status>`+fmt.Sprint(status)+`</p>`) {
			t.Errorf("status %d: the status itself is not shown:\n%s", status, got)
		}
		if strings.Contains(got, "rastrillo.ui.") {
			t.Errorf("status %d: an unresolved catalog key leaked into the page:\n%s", status, got)
		}
	}
}

// A status the catalog has no wording for must not render the key
// itself: the partial guards it back to the generic pair.
func TestErrorPageFallsBackToGenericWording(t *testing.T) {
	got := render(t, "error-page", map[string]any{"Status": 418})
	for _, want := range []string{"Something&#39;s not right", "That request couldn&#39;t be completed", ">418<"} {
		if !strings.Contains(got, want) {
			t.Errorf("418 page missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "error_418") || strings.Contains(got, "rastrillo.ui.") {
		t.Errorf("418 page leaked a catalog key:\n%s", got)
	}
}

// Caller-supplied Title/Body always win over the catalog, as everywhere
// else in this package.
func TestErrorPageCallerWordingWins(t *testing.T) {
	got := render(t, "error-page", map[string]any{
		"Status": 404, "Title": "No such order", "Body": "That order was cancelled.",
	})
	if !strings.Contains(got, "No such order") || !strings.Contains(got, "That order was cancelled.") {
		t.Errorf("caller wording lost:\n%s", got)
	}
	if strings.Contains(got, "We can't find that page") {
		t.Errorf("catalog default rendered alongside caller wording:\n%s", got)
	}
}

// The reference is a run of LTR alphanumerics inside a sentence that may
// itself be RTL, so its paragraph carries dir="auto" — the whole of the
// bidi fix, and the reason the ref is not pre-wrapped by the caller.
func TestErrorPageReferenceLine(t *testing.T) {
	got := render(t, "error-page", map[string]any{"Status": 500, "Ref": "k3f9tq"})
	if !strings.Contains(got, `<p class="rst-mono" rst-error-ref dir="auto">Reference: k3f9tq</p>`) {
		t.Errorf("reference line is not interpolated with dir=auto:\n%s", got)
	}
	if strings.Contains(got, "{ref}") {
		t.Errorf("the {ref} placeholder survived interpolation:\n%s", got)
	}
	if none := render(t, "error-page", map[string]any{"Status": 500}); strings.Contains(none, "rst-error-ref") {
		t.Errorf("a page with no Ref still rendered the reference line:\n%s", none)
	}
}

// Back renders only when the app supplies a href it has validated; the
// partial never reaches for javascript:history.back().
func TestErrorPageBackIsOptionalAndNeverJavascript(t *testing.T) {
	with := render(t, "error-page", map[string]any{"Status": 404, "BackHref": "/orders"})
	if !strings.Contains(with, `href="/orders"`) || !strings.Contains(with, "Go back") {
		t.Errorf("BackHref did not render a back link:\n%s", with)
	}
	without := render(t, "error-page", map[string]any{"Status": 404})
	if strings.Contains(without, "Go back") {
		t.Errorf("back link rendered with no BackHref:\n%s", without)
	}
	for _, got := range []string{with, without} {
		if strings.Contains(got, "javascript:") {
			t.Errorf("the partial emitted a javascript: URL:\n%s", got)
		}
	}
	// The home CTA is always there, defaulting to the site root.
	if !strings.Contains(without, `href="/"`) || !strings.Contains(without, "Start page") {
		t.Errorf("home CTA missing or not defaulted:\n%s", without)
	}
	if custom := render(t, "error-page", map[string]any{"Status": 404, "HomeHref": "/app"}); !strings.Contains(custom, `href="/app"`) {
		t.Errorf("HomeHref ignored:\n%s", custom)
	}
}

// The same drift check the other partial families get: every class the
// error page emits has a rule in tokens.css.
func TestErrorPageClassesAreStyled(t *testing.T) {
	css := string(everyFiestaRule())
	for _, name := range []string{
		"rst-error", "rst-error-status", "rst-error-title",
		"rst-error-body", "rst-error-cta", "rst-error-ref",
	} {
		if !tokensStyle(css, name) {
			t.Errorf("tokens.css has no selector for %q", name)
		}
	}
}

// ── The date and time fields ──────────────────────────────────────────

// dateVocabulary is the seventeen parser words the enhancement needs,
// short name → base catalog key suffix. It is the same list dateWords
// builds, spelled out again here so a silent drop in funcs.go fails.
var dateVocabulary = []string{
	"today", "tomorrow", "yesterday", "next", "last", "in", "ago", "at",
	"day", "week", "month", "hour", "minute", "noon", "midnight", "am", "pm",
}

var wordsAttrRe = regexp.MustCompile(`data-rst-date-words="([^"]*)"`)

// wordsAttr decodes the words attribute the way a browser does: html/template
// escapes the JSON's quotes into entities on the way out, getAttribute
// unescapes them, and JSON.parse reads the result. html.UnescapeString plus
// json.Unmarshal is that round trip.
func wordsAttr(t *testing.T, markup string) map[string]string {
	t.Helper()
	m := wordsAttrRe.FindStringSubmatch(markup)
	if m == nil {
		t.Fatalf("no data-rst-date-words attribute in:\n%s", markup)
	}
	var words map[string]string
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &words); err != nil {
		t.Fatalf("data-rst-date-words is not JSON after unescaping (%v): %s", err, m[1])
	}
	return words
}

// The three singular fields are native inputs first: the type carries the
// value, the enhancement rides on data attributes beside it.
func TestDateFieldsRenderNativeInputs(t *testing.T) {
	for _, c := range []struct{ partial, typ, flag string }{
		{"field-date", "date", "data-rst-date"},
		{"field-time", "time", "data-rst-time"},
		{"field-datetime", "datetime-local", "data-rst-date"},
	} {
		got := render(t, c.partial, fixtureFor(t, c.partial))
		fixture := fixtureFor(t, c.partial)
		name, _ := fixture["Name"].(string)
		for _, want := range []string{
			`<div rst-field>`,
			`<label rst-field-label for="` + name + `">`,
			`type="` + c.typ + `"`,
			`id="` + name + `"`, `name="` + name + `"`,
			`value="` + fixture["Value"].(string) + `"`,
			`min="` + fixture["Min"].(string) + `"`,
			`max="` + fixture["Max"].(string) + `"`,
			" required", ` aria-invalid="true"`,
			" " + c.flag + " ",
			`data-rst-date-set="Set"`,
			// The hint rides out as its RAW template. datetime.js
			// substitutes {example} with a date its own Intl formatter
			// wrote, in the page's locale — filling it in here would
			// need Tf, and a rebound T that ignores its arguments (which
			// rastrillo.T(r, key) is) would print the placeholder at a
			// person.
			`data-rst-date-hint="Try: {example}"`,
			`data-rst-date-pick="Open the calendar"`,
			`data-rst-date-results="{n} suggestions"`,
			`data-rst-date-result-one="1 suggestion"`,
			`data-rst-date-quick-today="Today"`,
			`data-rst-date-quick-tomorrow="Tomorrow"`,
			`data-rst-date-quick-next-week="In a week"`,
			`data-rst-date-quick-plus-1h="An hour later"`,
			`data-rst-date-quick-plus-2h="Two hours later"`,
			`data-rst-date-quick-end-of-day="End of that day"`,
			`data-rst-date-quick-next-day="Same time next day"`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%s is missing %q:\n%s", c.partial, want, got)
			}
		}
		// The arming flag is one attribute, and only one: the display
		// attributes are data-rst-date-* on all three fields (they are the
		// same catalog strings), so this looks for the bare flag with
		// spaces either side rather than for the prefix.
		other := map[string]string{"data-rst-date": "data-rst-time", "data-rst-time": "data-rst-date"}[c.flag]
		if strings.Contains(got, " "+other+" ") {
			t.Errorf("%s carries %q as well as %q:\n%s", c.partial, other, c.flag, got)
		}
	}
}

// The words attribute is one JSON object holding the whole parser
// vocabulary, localised through the bound T.
func TestDateFieldsCarryTheVocabularyAsJSON(t *testing.T) {
	for _, partial := range []string{"field-date", "field-time", "field-datetime"} {
		words := wordsAttr(t, render(t, partial, fixtureFor(t, partial)))
		if len(words) != len(dateVocabulary) {
			t.Errorf("%s: words attribute has %d entries, want %d", partial, len(words), len(dateVocabulary))
		}
		for _, short := range dateVocabulary {
			want := rastrillo.BaseCatalog()["rastrillo.ui.date_"+short]
			if want == "" {
				t.Fatalf("base catalog has no rastrillo.ui.date_%s", short)
			}
			if words[short] != want {
				t.Errorf("%s: words[%q] = %q, want %q", partial, short, words[short], want)
			}
		}
		// Vocabulary keys carry their alternative spellings; the split
		// happens browser-side, so the pipes must survive the attribute.
		if !strings.Contains(words["day"], "|") {
			t.Errorf("%s: words[\"day\"] = %q, want the |-separated spellings intact", partial, words["day"])
		}
	}
}

// A rebound T localises the whole attribute set, words included — the
// per-request seam FuncsWith documents.
func TestDateFieldsLocaliseThroughABoundT(t *testing.T) {
	tmpl := template.Must(template.New("").Funcs(FuncsWith(func(key string, _ ...any) string {
		return "X-" + key
	})).ParseFS(Templates(), "*.html"))
	var buf strings.Builder
	if err := tmpl.ExecuteTemplate(&buf, "field-date", fixtureFor(t, "field-date")); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if !strings.Contains(got, `data-rst-date-set="X-rastrillo.ui.date_set"`) {
		t.Errorf("display attribute did not rebind: %s", got)
	}
	if words := wordsAttr(t, got); words["today"] != "X-rastrillo.ui.date_today" {
		t.Errorf("words attribute did not rebind: %q", words["today"])
	}
}

// Plain is the escape hatch: the native input, nothing else. Not one
// data-rst attribute, so the script never sees the field.
func TestDateFieldsPlainEmitNoDataAttributes(t *testing.T) {
	for _, partial := range []string{"field-date", "field-time", "field-datetime"} {
		fixture := map[string]any{}
		for k, v := range fixtureFor(t, partial) {
			fixture[k] = v
		}
		fixture["Plain"] = true
		got := render(t, partial, fixture)
		if strings.Contains(got, "data-rst") {
			t.Errorf("%s with Plain emitted a data-rst attribute:\n%s", partial, got)
		}
		// Everything else survives: Plain drops the enhancement, not the field.
		if !strings.Contains(got, `value="`+fixture["Value"].(string)+`"`) {
			t.Errorf("%s with Plain lost its value:\n%s", partial, got)
		}
	}
}

// Hint and error wiring is field-text's, repeated: ids derived from Name,
// aria-describedby listing exactly what renders, aria-invalid with an error.
func TestDateFieldsWireHintAndError(t *testing.T) {
	for _, partial := range []string{"field-date", "field-time", "field-datetime"} {
		both := render(t, partial, map[string]any{
			"Name": "when", "Label": "When", "Hint": "Any time today.", "Error": "Pick one.",
		})
		for _, want := range []string{
			`aria-describedby="when-hint when-error"`, ` aria-invalid="true"`,
			`<small rst-field-hint id="when-hint">Any time today.</small>`,
			`<small rst-field-error id="when-error">Pick one.</small>`,
		} {
			if !strings.Contains(both, want) {
				t.Errorf("%s is missing %q:\n%s", partial, want, both)
			}
		}
		hintOnly := render(t, partial, map[string]any{"Name": "when", "Label": "When", "Hint": "H"})
		if !strings.Contains(hintOnly, `aria-describedby="when-hint"`) || strings.Contains(hintOnly, "when-error") {
			t.Errorf("%s: hint-only describedby is wrong:\n%s", partial, hintOnly)
		}
		errOnly := render(t, partial, map[string]any{"Name": "when", "Label": "When", "Error": "E"})
		if !strings.Contains(errOnly, `aria-describedby="when-error"`) || strings.Contains(errOnly, "when-hint") {
			t.Errorf("%s: error-only describedby is wrong:\n%s", partial, errOnly)
		}
		bare := render(t, partial, map[string]any{"Name": "when", "Label": "When"})
		for _, gone := range []string{"aria-describedby", "aria-invalid", "rst-field-hint", "rst-field-error", " required", " min=", " max=", " value="} {
			if strings.Contains(bare, gone) {
				t.Errorf("%s emitted %q with nothing to put in it:\n%s", partial, gone, bare)
			}
		}
	}
}

// The required marker is presentation on top of the required attribute,
// never a substitute for it.
func TestDateFieldsRequiredMarkerIsAriaHidden(t *testing.T) {
	for _, partial := range []string{"field-date", "field-time", "field-datetime"} {
		got := render(t, partial, map[string]any{"Name": "when", "Label": "When", "Required": true})
		if !strings.Contains(got, `<span rst-field-required aria-hidden="true">*</span>`) {
			t.Errorf("%s: required marker missing or exposed:\n%s", partial, got)
		}
	}
}

// field-daterange is a labelled pair: one fieldset, one legend, the two
// singular partials side by side in a row the script can find.
func TestFieldDaterangeWrapsTwoFields(t *testing.T) {
	got := render(t, "field-daterange", fixtureFor(t, "field-daterange"))
	for _, want := range []string{
		"<fieldset", "<legend", ">When</legend>",
		`<div rst-field-row data-rst-range="session">`,
		`name="starts_at"`, `name="ends_at"`,
		`type="datetime-local"`,
		`<small rst-field-error id="ends_at-error">The end comes before the start.</small>`,
		`aria-describedby="ends_at-error"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("field-daterange is missing %q:\n%s", want, got)
		}
	}
	// Both halves get the enhancement, so either can be typed into.
	if n := strings.Count(got, "data-rst-date-words="); n != 2 {
		t.Errorf("field-daterange enhanced %d halves, want 2:\n%s", n, got)
	}
}

// Seed is optional: without it the marker attribute is still there (the
// script uses it to pair the two inputs), just with no seeding rule.
func TestFieldDaterangeSeedIsOptional(t *testing.T) {
	got := render(t, "field-daterange", map[string]any{
		"Legend": "When",
		"Start":  map[string]any{"Name": "a", "Label": "From"},
		"End":    map[string]any{"Name": "b", "Label": "To"},
	})
	if !strings.Contains(got, `<div rst-field-row data-rst-range>`) {
		t.Errorf("unseeded range lost its marker attribute:\n%s", got)
	}
}

// Kind picks the halves' input type — a whole-day range is two date
// fields, not two datetime-locals.
func TestFieldDaterangeKindDate(t *testing.T) {
	got := render(t, "field-daterange", map[string]any{
		"Legend": "When", "Kind": "date",
		"Start": map[string]any{"Name": "a", "Label": "From"},
		"End":   map[string]any{"Name": "b", "Label": "To"},
	})
	if n := strings.Count(got, `type="date"`); n != 2 {
		t.Errorf("Kind \"date\" produced %d date inputs, want 2:\n%s", n, got)
	}
	if strings.Contains(got, "datetime-local") {
		t.Errorf("Kind \"date\" still rendered a datetime-local input:\n%s", got)
	}
}

// F10's lesson, applied to the new group: the class the partial emits and
// the selector tokens.css styles are one string, so a rename cannot leave
// the fieldset with the browser's default border and nobody notice.
func TestDaterangeFieldsetIsStyled(t *testing.T) {
	got := render(t, "field-daterange", fixtureFor(t, "field-daterange"))
	if !strings.Contains(got, `<fieldset rst-field-range>`) {
		t.Errorf("daterange fieldset lost its class:\n%s", got)
	}
	// Read as a selector rather than as the literal "[rst-field-range] {":
	// since stage 1 of the markup migration every rule carries its
	// attribute twin too, so the class is no longer the last thing before
	// the brace.
	if !fiestaStylesSelector("[rst-field-range]") {
		t.Error("tokens.css does not style [rst-field-range]")
	}
}

// A hidden legend is still a legend: the group keeps its accessible name
// when the visible heading would be noise.
func TestFieldDaterangeLegendCanBeHidden(t *testing.T) {
	got := render(t, "field-daterange", map[string]any{
		"Legend": "When", "LegendHidden": true,
		"Start": map[string]any{"Name": "a", "Label": "From"},
		"End":   map[string]any{"Name": "b", "Label": "To"},
	})
	if !strings.Contains(got, `<legend class="rst-sr-only">When</legend>`) {
		t.Errorf("LegendHidden did not hide the legend:\n%s", got)
	}
}

// browserJobPattern pulls the package list out of the CI browser
// job's browser-tagged step. Anchored on the flags so it cannot match
// some other step.
var browserJobPattern = regexp.MustCompile(`go test -tags browser -p 1 ([^\n]*?) -count=1`)

// browserPkgsPattern pulls the Makefile's list of browser packages.
var browserPkgsPattern = regexp.MustCompile(`(?m)^BROWSER_PKGS :=([^\n]*)$`)

// uiFilterPattern matches any attempt to run ./ui/ under a -run
// filter, which is how this package was narrowed before issue #86 was
// fixed and how it would quietly be narrowed again.
var uiFilterPattern = regexp.MustCompile(`go test -tags browser [^\n]*\./ui/[^\n]*-run`)

// checkBrowserGate applies the ./ui/ package-list and -run-filter
// checks to one file's content, naming that file in every failure so a
// red run says which gate broke.
func checkBrowserGate(t *testing.T, path string, content []byte) {
	t.Helper()

	m := browserJobPattern.FindSubmatch(content)
	if m == nil {
		t.Fatalf("%s has no anchored `go test -tags browser -p 1 … -count=1` step; every browser drive in this repo now runs in no CI job", path)
	}
	var found bool
	for _, pkg := range strings.Fields(string(m[1])) {
		if pkg == "./ui/" {
			found = true
		}
	}
	if !found {
		t.Errorf("%s's browser job package list is %q, which does not include ./ui/; every drive in ui/browser_test.go and ui/shell_browser_test.go would run in no CI job", path, string(m[1]))
	}

	if loc := uiFilterPattern.FindIndex(content); loc != nil {
		t.Errorf("%s runs ./ui/ under a -run filter (%q): a filter matching nothing exits 0, so that step passes while testing less than it claims. Fix the drive instead", path, content[loc[0]:loc[1]])
	}
}

// The browser drives — ./harness/, ./webauthn/, ./ui/ and
// ./internal/designsystem/ — must run as whole packages wherever they
// are actually invoked.
//
// ./ui/ was excluded for a while, then run through a -run filter
// naming three scriptless drives, because the script-driven ones were
// 0-for-5 on GitHub's runner (issue #86). That turned out to be a real
// gap in select.js rather than a runner fault, and it is fixed; the
// filter is gone and the package runs whole.
//
// This gate is what keeps it that way. A -run filter is the cheapest
// possible response to a red drive and it is silent: -run matching
// nothing exits 0, so a narrowed step passes while testing less than
// it claims, and a drive added next to the others would run in no CI
// job at all — the exact failure this branch has already shipped once.
// So the package list is gated rather than trusted.
//
// The Makefile is what executes on every runner now, so it is checked
// unconditionally: ./ui/ must be in BROWSER_PKGS, whole or as ui@n.
// ui@n is the one -run this allows, because nobody writes it:
// hack/gotest.sh deals the n slices from the package's own test list,
// refuses a slice dealt nothing, and amadan_ci_test.go checks the deal
// is a partition, so a drive added next to the others lands in a slice
// by itself. A hand-written -run on ./ui/ anywhere in the Makefile is
// still refused. ci.yml (the GitHub mirror's workflow) is checked too,
// as long as it still exists, so it cannot silently narrow either.
//
// Deliberately NOT build-tagged: it must run in the plain suite, where
// everyone sees it, even though the drives it protects only compile
// under -tags browser.
func TestTheUIDrivesRunWholeInTheBrowserJob(t *testing.T) {
	const makefile = "../Makefile"
	mk, err := os.ReadFile(makefile)
	if err != nil {
		t.Fatalf("reading %s: %v — the Makefile's browser roles are where these drives actually run", makefile, err)
	}
	m := browserPkgsPattern.FindSubmatch(mk)
	if m == nil {
		t.Fatalf("%s has no `BROWSER_PKGS :=` line; every browser drive in this repo now runs in no CI job", makefile)
	}
	var found bool
	for _, pkg := range strings.Fields(string(m[1])) {
		if pkg == "ui" || strings.HasPrefix(pkg, "ui@") {
			found = true
		}
	}
	if !found {
		t.Errorf("%s's BROWSER_PKGS is %q, which does not include ui; every drive in ui/browser_test.go and ui/shell_browser_test.go would run in no CI job", makefile, string(m[1]))
	}
	if loc := uiFilterPattern.FindIndex(mk); loc != nil {
		t.Errorf("%s runs ./ui/ under a -run filter (%q): a filter matching nothing exits 0, so that step passes while testing less than it claims. Fix the drive instead", makefile, mk[loc[0]:loc[1]])
	}

	const workflow = "../.github/workflows/ci.yml"
	yml, err := os.ReadFile(workflow)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		t.Fatalf("reading %s: %v — the browser job is where these drives run", workflow, err)
	}
	checkBrowserGate(t, workflow, yml)
}

// The framework's default CSP has no 'unsafe-inline' for styles (GitHub
// #147), so a style attribute or <style> element in a partial or a shell
// would be silently dropped by the browser in every app that keeps the
// default — a layout that looks right in a test render and wrong in
// production. The markup is read as source rather than rendered so that
// a branch no test data happens to reach is still covered.
func TestPartialsAndLayoutsEmitNoInlineStyles(t *testing.T) {
	inline := regexp.MustCompile(`(?i)(\sstyle\s*=|<style[\s>])`)
	for _, tc := range []struct {
		dir  string
		fsys fs.FS
	}{
		{"partials", partialsFS},
		{"layouts", layoutsFS},
	} {
		ents, err := fs.ReadDir(tc.fsys, tc.dir)
		if err != nil {
			t.Fatalf("ReadDir(%s): %v", tc.dir, err)
		}
		for _, e := range ents {
			b, err := fs.ReadFile(tc.fsys, tc.dir+"/"+e.Name())
			if err != nil {
				t.Fatal(err)
			}
			if m := inline.Find(b); m != nil {
				t.Errorf("%s/%s carries %q, which the default CSP blocks: set it from tokens.css instead", tc.dir, e.Name(), m)
			}
		}
	}
}

func TestFieldQuietErrorDropsOnlyTheAlertRole(t *testing.T) {
	quiet := render(t, "field", map[string]any{"ID": "f1", "Name": "n", "Label": "L", "Error": "bad", "QuietError": true})
	if strings.Contains(quiet, `role="alert"`) {
		t.Errorf("QuietError still emits role=alert: %s", quiet)
	}
	for _, want := range []string{`aria-invalid="true"`, `aria-describedby="f1-error"`, `id="f1-error"`} {
		if !strings.Contains(quiet, want) {
			t.Errorf("QuietError lost %s: %s", want, quiet)
		}
	}
}

func TestCalloutIDAndFocus(t *testing.T) {
	got := render(t, "callout", map[string]any{"Body": "b", "ID": "c1", "Focus": true})
	if !strings.Contains(got, `id="c1"`) || !strings.Contains(got, `tabindex="-1" autofocus`) {
		t.Errorf("ID/Focus not emitted: %s", got)
	}
	plain := render(t, "callout", map[string]any{"Body": "b"})
	if strings.Contains(plain, "id=") || strings.Contains(plain, "tabindex") || strings.Contains(plain, "autofocus") {
		t.Errorf("a plain callout grew attributes: %s", plain)
	}
}

// A struct caller written before QuietError, ID and Focus existed must
// still render: reading those keys inline would make its screen a 500.
func TestFieldAndCalloutStillTakeAnOlderStruct(t *testing.T) {
	type field struct {
		ID, Name, Label, Type, Value, Placeholder, Autocomplete, Maxlength, Min, Max, Pattern, Hint, Help, Error string
		Required, Short, Primary, Autofocus                                                                      bool
	}
	type callout struct {
		Body, Title, Tone string
		Alert             bool
	}
	if got := render(t, "field", field{ID: "f", Name: "n", Label: "L", Error: "bad"}); !strings.Contains(got, `role="alert"`) {
		t.Errorf("an older struct lost the default alert role: %s", got)
	}
	if got := render(t, "callout", callout{Body: "b"}); strings.Contains(got, "tabindex") {
		t.Errorf("an older struct grew a tabindex: %s", got)
	}
}

// A button's own display rule would otherwise beat the user agent's
// [hidden] rule, and the passkey door would show before its script
// decided it can work.
func TestHiddenButtonsStayHidden(t *testing.T) {
	rule := `[rst-btn][hidden] { display: none; }`
	if !strings.Contains(string(CoreCSS()), rule) {
		t.Fatal("core.css does not keep a [hidden] button hidden")
	}
}

// renderShellLayout renders a shipped layout with extra defines and
// nil data, the way TestLayoutsParseAndRender does.
func renderShellLayout(t *testing.T, name string, defs ...string) string {
	t.Helper()
	src, ok := Layout(name)
	if !ok {
		t.Fatalf("no %s layout", name)
	}
	// ui's partials first, as every app parses them: a shell's locale
	// block calls the locale-menu partial.
	tmpl := template.Must(template.Must(template.New("layout").Funcs(Funcs()).Funcs(template.FuncMap{
		"asset":      func(p string) string { return "/" + p },
		"iconAssets": func() template.HTML { return "" },
	}).ParseFS(Templates(), "*.html")).Parse(string(src)))
	template.Must(tmpl.Parse(`{{define "content"}}<h1>Content</h1>{{end}}`))
	for _, d := range defs {
		template.Must(tmpl.Parse(d))
	}
	var b strings.Builder
	if err := tmpl.ExecuteTemplate(&b, "layout", nil); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// A page says which view it is with the view block (default page), and
// names its way back with up and upLabel. In the sidebar and the
// console up defaults to "/", the brand's href, and the label to
// Sections; in the topbar to its Menu page, /menu, and Menu. The up
// link is the header row's first stop after the skip link, its
// visible label is inside its accessible name (WCAG 2.5.3), rel="up"
// says the relationship, the index's <h1> is the app's name (the
// brand, with the page's title after it for an app whose brand renders
// nothing; the shell's file shows the title only then), and the
// drawer is gone. The slide's opt-in is in each shell's own file,
// which pageComponentStylesheets links.
func TestThePhoneShellsNameTheirViewAndTheirWayUp(t *testing.T) {
	chevron := string(rastrillo.Icon("chevron-left"))
	for shell, way := range map[string]struct{ href, label string }{
		"topbar":  {"/menu", defaultT("rastrillo.ui.shell_menu")},
		"sidebar": {"/", defaultT("rastrillo.ui.shell_up_label")},
		"console": {"/", defaultT("rastrillo.ui.shell_up_label")},
	} {
		name := defaultTf("rastrillo.ui.shell_up", "name", way.label)
		page := renderShellLayout(t, shell)
		for _, want := range []string{
			`<div rst-shell-` + shell + `="page">`,
			upLinkMarkup(way.href, name, chevron, way.label),
			`<h1 rst-shell-title><span><a rst-shell-brand href="/">` + template.HTMLEscapeString(defaultT("rastrillo.ui.shell_home")) + `</a></span><span>Hello</span></h1>`,
			`<script defer blocking="render" src="/static/shell.js"></script>`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: missing %q", shell, want)
			}
		}
		if strings.Contains(page, "rst-shell-chrome") {
			t.Errorf("%s: the drawer is still in the layout", shell)
		}
		skip := strings.Index(page, "rst-skip")
		up := strings.Index(page, "<a rst-shell-up")
		heading := strings.Index(page, "<h1 rst-shell-title>")
		if !(skip >= 0 && skip < up && up < heading) {
			t.Errorf("%s: the up link is not after the skip link and "+
				"before the app's name (focus order must match what is "+
				"seen)", shell)
		}
		// A brand that renders nothing. Not {{define "brand"}}{{end}}:
		// text/template ignores an empty redefinition and keeps the
		// default, so an empty brand only ever comes from data.
		if blank := renderShellLayout(t, shell, `{{define "brand"}}{{if false}}x{{end}}{{end}}`); !strings.Contains(blank, `<h1 rst-shell-title><span></span><span>Hello</span></h1>`) {
			t.Errorf("%s: a blank brand does not leave the title's first span :empty for the fallback to show", shell)
		}
		if index := renderShellLayout(t, shell, `{{define "view"}}index{{end}}`); !strings.Contains(index, `<div rst-shell-`+shell+`="index">`) {
			t.Errorf("%s: the view block does not reach the root", shell)
		}
		way := renderShellLayout(t, shell,
			`{{define "up"}}/#nav-invoices{{end}}`+
				`{{define "upLabel"}}Invoices{{end}}`)
		invoices := defaultTf("rastrillo.ui.shell_up", "name", "Invoices")
		want := upLinkMarkup("/#nav-invoices", invoices, chevron, "Invoices")
		if !strings.Contains(way, want) {
			t.Errorf("%s: the up and upLabel blocks do not reach the up "+
				"link", shell)
		}
	}
	for _, shell := range []string{"column", "stage"} {
		src, _ := Layout(shell)
		if strings.Contains(string(src), "static/shell.css") {
			t.Errorf("%s links shell.css; only phone shells opt in", shell)
		}
	}
}

// upLinkMarkup is a layout's up link as it renders: the chevron, then
// the label, inside a link named by the whole sentence.
func upLinkMarkup(href, name, chevron, label string) string {
	return `<a rst-shell-up href="` + href + `" rel="up" aria-label="` +
		template.HTMLEscapeString(name) + `">` + chevron +
		template.HTMLEscapeString(label) + `</a>`
}

// A view block written the way a template author writes a multi-line
// file is still the index, because the value is a word list and
// [rst-shell-sidebar~="index"] matches a word.
func TestAViewBlockWithWhitespaceIsStillTheIndex(t *testing.T) {
	out := renderShellLayout(t, "sidebar", "{{define \"view\"}}\n  index\n{{end}}")
	m := regexp.MustCompile(`rst-shell-sidebar="([^"]*)"`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no view on the root: %s", out)
	}
	if words := strings.Fields(html.UnescapeString(m[1])); len(words) != 1 || words[0] != "index" {
		t.Errorf("the root's view is %q, want the one word index", m[1])
	}
}

// field-url is a text input, never type="url": browsers refuse
// "example.com" for lacking a scheme, which is exactly what the field
// exists to accept. The rest of the attributes are what make a phone
// offer the URL keyboard and stop it "correcting" an address into a
// sentence.
func TestFieldURLIsAForgivingTextInput(t *testing.T) {
	got := render(t, "field-url", fixtureFor(t, "field-url"))
	for _, want := range []string{
		`<div rst-field>`,
		`<label rst-field-label for="website">Website <span rst-field-required aria-hidden="true">*</span></label>`,
		`id="website"`, `name="website"`, `type="text"`, `inputmode="url"`,
		`autocomplete="url"`, `autocapitalize="none"`, `autocorrect="off"`,
		`spellcheck="false"`, `value="brightwater.example/pricing"`,
		" required", ` aria-invalid="true"`,
		`aria-describedby="website-hint website-error"`,
		`<small rst-field-hint id="website-hint">Where people can read more.</small>`,
		`<small rst-field-error id="website-error">Enter a web address, like example.com.</small>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("field-url is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `type="url"`) {
		t.Errorf("field-url rendered the native url type, which refuses example.com:\n%s", got)
	}

	// A field for someone else's site (a customer's, a supplier's) must
	// not offer the visitor's own homepage, so Autocomplete overrides.
	got = render(t, "field-url", map[string]any{"Name": "supplier_site", "Label": "Supplier", "Autocomplete": "off"})
	if !strings.Contains(got, `autocomplete="off"`) || strings.Contains(got, `autocomplete="url"`) {
		t.Errorf("Autocomplete did not override the default:\n%s", got)
	}
	if strings.Contains(got, "aria-describedby") || strings.Contains(got, "aria-invalid") || strings.Contains(got, " required") {
		t.Errorf("a bare field-url carries state it was not given:\n%s", got)
	}
}

// field-money carries the three hidden inputs spec §5's contract reads
// (the locale the text is in, the currency the form displayed, the
// server's seed) and shows the currency code inside the label, where a
// person sees it and a screen reader says it.
func TestFieldMoneyPartial(t *testing.T) {
	got := render(t, "field-money", map[string]any{"Name": "Price", "Label": "Price", "Value": "12.50", "Locale": "en", "Currency": "EUR", "Seed": "12.50", "Required": true, "Error": "Enter a valid amount."})
	for _, want := range []string{
		`name="Price.locale" value="en"`, `name="Price.currency" value="EUR"`, `name="Price.seed" value="12.50"`,
		`inputmode="decimal"`, `<span class="rst-mono">EUR</span>`, `aria-invalid="true"`,
		`<label rst-field-label for="Price">Price <span class="rst-mono">EUR</span> <span rst-field-required aria-hidden="true">*</span></label>`,
		`id="Price" name="Price" type="text"`, `value="12.50" required`, `aria-describedby="Price-error"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("field-money is missing %q:\n%s", want, got)
		}
	}
	// The seed input is there with no seed too: a create form posts it
	// empty, which is what the server expects of one.
	bare := render(t, "field-money", map[string]any{"Name": "Price", "Label": "Price", "Locale": "en", "Currency": "EUR"})
	if !strings.Contains(bare, `<input type="hidden" name="Price.seed" value="">`) {
		t.Errorf("a field with no seed dropped the seed input:\n%s", bare)
	}
	if strings.Contains(bare, "aria-describedby") || strings.Contains(bare, "aria-invalid") || strings.Contains(bare, " required") || strings.Contains(bare, `name="Price" type="text" inputmode="decimal" value`) {
		t.Errorf("a bare field-money carries state it was not given:\n%s", bare)
	}
}

// field-number posts the locale its text is written in beside the
// text, and nothing else: its unchanged-seed check is the server's.
func TestFieldNumberPartial(t *testing.T) {
	got := render(t, "field-number", map[string]any{"Name": "Seats",
		"Label": "Seats", "Value": "1200,5", "Locale": "de",
		"Required": true, "Error": "Enter a number, like 1200,5."})
	for _, want := range []string{
		`<input type="hidden" name="Seats.locale" value="de">`,
		`id="Seats" name="Seats" type="text" inputmode="decimal"`,
		`value="1200,5" required`, `aria-invalid="true"`,
		`aria-describedby="Seats-error"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("field-number is missing %q:\n%s", want, got)
		}
	}
	bare := render(t, "field-number", map[string]any{"Name": "Seats",
		"Label": "Seats", "Locale": "de"})
	for _, unwanted := range []string{"aria-describedby", "aria-invalid",
		" required", " value=\"\"", ".seed"} {
		if strings.Contains(bare, unwanted) {
			t.Errorf("a bare field-number carries %q:\n%s", unwanted, bare)
		}
	}
}

// Inputmode on field chooses the on-screen keyboard without changing
// what the browser validates. It is read through opt, so a struct
// caller written before the key existed still renders.
func TestFieldInputmode(t *testing.T) {
	got := render(t, "field", map[string]any{"ID": "code", "Name": "code", "Label": "Code", "Inputmode": "numeric"})
	if !strings.Contains(got, ` inputmode="numeric"`) {
		t.Errorf("Inputmode not emitted:\n%s", got)
	}
	if got := render(t, "field", fixtureFor(t, "field")); strings.Contains(got, "inputmode") {
		t.Errorf("inputmode emitted without being asked for:\n%s", got)
	}
	type oldCaller struct {
		ID, Name, Label, Type, Value, Placeholder, Autocomplete, Maxlength, Min, Max, Pattern, Hint, Help, Error string
		Required, Short, Primary, Autofocus                                                                      bool
	}
	render(t, "field", oldCaller{ID: "x", Name: "x", Label: "X"})
}

func TestFormFootRendersTheProofSubmit(t *testing.T) {
	g := proofGuard(t, 12)
	f := g.Form(time.Now(), "s")
	out := render(t, "form-foot", map[string]any{"Submit": "Sign in", "Proof": &f})
	for _, want := range []string{`data-pow-submit`, `disabled`, `data-pow-status`, `<noscript>`} {
		if !strings.Contains(out, want) {
			t.Errorf("form-foot with Proof lacks %s", want)
		}
	}
	if plain := render(t, "form-foot", map[string]any{"Submit": "Save"}); strings.Contains(plain, "disabled") {
		t.Error("form-foot without Proof renders a disabled submit")
	}
}

// The depth axis is a theme decision: day turns it on, and plain and
// signal prove a theme can switch it off (spec §3, A13). Flat means the
// highlight, the shadows, the sheen and the wash are transparent, the
// face does not shade, the press has no strength and no drop, and the
// rim is the line: declared as var(--rst-line), so an app's override of
// the line reaches it (Astra A2), or as the line's own value. Pinned by
// value for day because its numbers were measured (A7); pinned flat
// for the others because "renders as today" is a promise a later theme
// edit could quietly break.
func TestDayTurnsDepthOnAndTheOthersStayFlat(t *testing.T) {
	for _, name := range ThemeNames() {
		for _, scheme := range []string{"light", "dark"} {
			tok := themeTokens(t, name)[scheme]
			rimIsLine := tok["--rst-light-rim"] == "var(--rst-line)" || tok["--rst-light-rim"] == tok["--rst-line"]
			flat := tok["--rst-depth-hl"] == "transparent" && tok["--rst-depth-contact"] == "transparent" &&
				tok["--rst-depth-ambient"] == "transparent" && tok["--rst-depth-face"] == "0" && tok["--rst-press-drop"] == "0px" &&
				tok["--rst-sheen-fill"] == "transparent" && tok["--rst-sheen-plain"] == "transparent" &&
				tok["--rst-light-wash"] == "transparent" && rimIsLine &&
				tok["--rst-press-wash"] == "0" && tok["--rst-press-spot"] == "0"
			if name == "day" {
				if flat {
					t.Errorf("day/%s is flat; the depth axis is day's to turn on", scheme)
				}
				if tok["--rst-depth-face"] != "0.04" || tok["--rst-press-drop"] != "1px" {
					t.Errorf("day/%s shades a filled face by %q and drops a press by %q, want 0.04 and 1px (A7, A2)", scheme, tok["--rst-depth-face"], tok["--rst-press-drop"])
				}
				continue
			}
			if !flat {
				t.Errorf("%s/%s is not flat (A13: plain and signal render as today)", name, scheme)
			}
		}
	}
	day := themeTokens(t, "day")
	for scheme, want := range map[string]map[string]string{
		"light": {"--rst-accent": "#1f56d6", "--rst-danger-fill": "#c62f2f", "--rst-track-off": "#8a8a95", "--rst-radius": "6px", "--rst-radius-sm": "4px", "--rst-header-rule": "var(--rst-line)"},
		"dark":  {"--rst-accent": "#7aa2ff", "--rst-danger-fill": "#c43232", "--rst-track-off": "#71737c", "--rst-radius": "6px", "--rst-radius-sm": "4px", "--rst-header-rule": "var(--rst-line)"},
	} {
		for tokName, v := range want {
			if day[scheme][tokName] != v {
				t.Errorf("day/%s %s = %q, want %q (spec §1, §2, C15, A7)", scheme, tokName, day[scheme][tokName], v)
			}
		}
	}
	// The fill is derived from the accent (Task 11b), so it is pinned
	// resolved: the accent's hue at day's fill lightness, within two
	// units of the #2257df and #2f61e8 the design was measured with.
	resolved := resolvedTokens(t, "day")
	for scheme, want := range map[string]string{"light": "#2059dd", "dark": "#3160ea"} {
		if got := resolved[scheme]["--rst-accent-fill"]; got != want {
			t.Errorf("day/%s --rst-accent-fill resolves to %q, want %q (A7, derived)", scheme, got, want)
		}
	}
	css, _ := ThemeCSS("day")
	blocks := schemeNumberBlocks(t, "day", string(css))
	if len(blocks) != 2 || !strings.Contains(blocks[0], "--rst-press-wash: 0.18;") {
		t.Errorf("day restates no dark press strengths; want --rst-press-wash: 0.18 in both scheme blocks (A2)")
	}
}
