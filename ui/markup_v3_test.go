package ui

// A small reader of Fiesta's stylesheets, for the tests that ask what
// a rule's selectors are and what they weigh. It began as the gate for
// the markup migration's two spellings, which Fiesta 2 retired along
// with the class spelling; the reader and the specificity it computes
// outlived the gate.

import (
	"strings"
	"testing"
)

// ── A small CSS reader ───────────────────────────────────────────────

// cssRule is one rule's selector list, split on top-level commas, and
// the line its prelude ends on so a failure can be walked to.
type cssRule struct {
	selectors []string
	line      int
}

// parseCSSRules reads a stylesheet into its rules. It is deliberately
// small — comment-aware, string-aware, brace-counting — because
// Fiesta's stylesheets are hand-written files with no preprocessor, and a
// full CSS parser would be a dependency this file has no need of. The
// preludes it returns include at-rules (@media, @supports); those carry
// no rst- selector and fall out of every check below on their own.
func parseCSSRules(css string) []cssRule {
	var rules []cssRule
	start, i, n := 0, 0, len(css)
	for i < n {
		if strings.HasPrefix(css[i:], "/*") {
			if j := strings.Index(css[i+2:], "*/"); j >= 0 {
				i += 2 + j + 2
			} else {
				i = n
			}
			continue
		}
		switch c := css[i]; c {
		case '"', '\'':
			i++
			for i < n && css[i] != c {
				if css[i] == '\\' {
					i++
				}
				i++
			}
			i++
		case '{':
			rules = append(rules, cssRule{
				selectors: splitSelectorList(stripCSSComments(css[start:i])),
				line:      1 + strings.Count(css[:i], "\n"),
			})
			i++
			start = i
		case '}':
			i++
			start = i
		default:
			i++
		}
	}
	return rules
}

func stripCSSComments(s string) string {
	var b strings.Builder
	for {
		k := strings.Index(s, "/*")
		if k < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:k])
		j := strings.Index(s[k+2:], "*/")
		if j < 0 {
			return b.String()
		}
		s = s[k+2+j+2:]
	}
}

// splitSelectorList splits on the commas that separate selectors,
// leaving alone the ones inside :is(), :where(), :not(), :has() and
// attribute values.
func splitSelectorList(prelude string) []string {
	var out []string
	depth := 0
	cur := strings.Builder{}
	for _, r := range prelude {
		switch r {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, collapseSpace(cur.String()))
				cur.Reset()
				continue
			}
		}
		cur.WriteRune(r)
	}
	if s := collapseSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

func collapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// fiestaStylesSelector reports whether Fiesta carries a rule whose
// selector list contains exactly sel: "[rst-x] {" is not a substring
// of a rule that lists it beside another selector.
func fiestaStylesSelector(sel string) bool {
	for _, rule := range parseCSSRules(string(everyFiestaRule())) {
		for _, selector := range rule.selectors {
			if selector == sel {
				return true
			}
		}
	}
	return false
}

// ── Specificity ──────────────────────────────────────────────────────

// specificity computes (ids, classes, elements) for one selector, the
// way the selectors spec does: an attribute selector and a class weigh
// the same, :where() weighs nothing at all, and :is()/:not()/:has()
// weigh as much as their heaviest argument. It exists so the gate can
// say "this pair is specificity-neutral" as a measurement rather than
// as a belief.
func specificity(selector string) [3]int {
	var s [3]int
	i, n := 0, len(selector)
	for i < n {
		c := selector[i]
		switch {
		case c == '#':
			s[0]++
			i += 1 + identLen(selector[i+1:])
		case c == '.':
			s[1]++
			i += 1 + identLen(selector[i+1:])
		case c == '[':
			s[1]++
			i = skipTo(selector, i, '[', ']')
		case c == ':':
			if i+1 < n && selector[i+1] == ':' {
				// A pseudo-element. Never functional in this file.
				i += 2
				i += identLen(selector[i:])
				s[2]++
				continue
			}
			i++
			name := selector[i : i+identLen(selector[i:])]
			i += len(name)
			if i < n && selector[i] == '(' {
				end := skipTo(selector, i, '(', ')')
				args := splitSelectorList(selector[i+1 : end-1])
				switch strings.ToLower(name) {
				case "where":
					// Contributes nothing, by definition.
				case "is", "not", "has", "matches", "any":
					var best [3]int
					for _, a := range args {
						if v := specificity(a); heavier(v, best) {
							best = v
						}
					}
					s[0] += best[0]
					s[1] += best[1]
					s[2] += best[2]
				default:
					// :nth-child(2) and friends: an ordinary pseudo-class.
					s[1]++
				}
				i = end
				continue
			}
			switch strings.ToLower(name) {
			case "before", "after", "first-line", "first-letter":
				s[2]++ // the four legacy one-colon pseudo-elements
			default:
				s[1]++
			}
		case c == '*':
			i++
		case isIdentByte(c):
			i += identLen(selector[i:])
			s[2]++
		default: // whitespace, > + ~ | and anything else that weighs nothing
			i++
		}
	}
	return s
}

func heavier(a, b [3]int) bool {
	for k := 0; k < 3; k++ {
		if a[k] != b[k] {
			return a[k] > b[k]
		}
	}
	return false
}

func isIdentByte(c byte) bool {
	return c == '-' || c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

func identLen(s string) int {
	i := 0
	for i < len(s) && isIdentByte(s[i]) {
		i++
	}
	return i
}

// skipTo returns the index just past the bracket that closes the one at
// i, minding nesting and quoted attribute values.
func skipTo(s string, i int, open, close byte) int {
	depth := 0
	for ; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\'':
			i++
			for i < len(s) && s[i] != c {
				if s[i] == '\\' {
					i++
				}
				i++
			}
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

// ── The gates ────────────────────────────────────────────────────────

// TestSpecificityReadsSelectorsTheWayTheSpecDoes is the gate's own
// gate. The pairing check leans on specificity() being right about
// :where() (weightless), :not()/:has() (their heaviest argument) and
// attributes (a class's weight); if it quietly returned zero for
// everything, every pair would look neutral and the check would be
// worthless.
func TestSpecificityReadsSelectorsTheWayTheSpecDoes(t *testing.T) {
	for _, c := range []struct {
		sel  string
		want [3]int
	}{
		{".rst-btn", [3]int{0, 1, 0}},
		{"[rst-btn]", [3]int{0, 1, 0}},
		{`[rst-btn~="primary"]`, [3]int{0, 1, 0}},
		{".rst-btn:hover", [3]int{0, 2, 0}},
		{"dialog.rst-modal-panel", [3]int{0, 1, 1}},
		{"dialog[rst-modal-panel]", [3]int{0, 1, 1}},
		{".rst-page-header::after", [3]int{0, 1, 1}},
		{"[rst-page-header]::after", [3]int{0, 1, 1}},
		{":where(.rst-list) > :where(:first-child)", [3]int{0, 0, 0}},
		{":where([rst-list]) > :where(:first-child)", [3]int{0, 0, 0}},
		{":where(.rst-page, .rst-page-header) :focus-visible", [3]int{0, 1, 0}},
		{".rst-lrow:not(.rst-lrow--head):has(> .rst-nm, > .rst-person):hover", [3]int{0, 4, 0}},
		{`[rst-lrow]:not([rst-lrow~="head"]):has(> .rst-nm, > [rst-person]):hover`, [3]int{0, 4, 0}},
		{".rst-form > *:not(.rst-form__foot, .rst-form-foot)", [3]int{0, 2, 0}},
		{"[rst-form] > *:not(.rst-form__foot, [rst-form-foot])", [3]int{0, 2, 0}},
		{".rst-search input[type=\"search\"]::-webkit-search-cancel-button", [3]int{0, 2, 2}},
		{"body:has(.rst-backdrop)", [3]int{0, 1, 1}},
		{"#id .c e", [3]int{1, 1, 1}},
	} {
		if got := specificity(c.sel); got != c.want {
			t.Errorf("specificity(%q) = %v, want %v", c.sel, got, c.want)
		}
	}
}

// The translation itself — both halves of the table, selectors and
// markup — is pinned in internal/markup's own tests, where the grammar
// now lives. It used to be duplicated here, and a duplicated table is
// two things that agree until one of them is edited.
