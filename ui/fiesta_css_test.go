package ui

import (
	"bytes"
	"io/fs"
	"regexp"
	"slices"

	"amadan.net/rastrillo/fiesta/v2"
)

// fiestaStylesheet is one of Fiesta's stylesheets, by the name an app
// vendors it as.
type fiestaStylesheet struct {
	name string
	css  []byte
}

// fiestaStylesheets is every stylesheet Fiesta ships but the themes,
// in link order: core.css, extras.css, each shell's file, data.css,
// name.css and address.css.
func fiestaStylesheets() []fiestaStylesheet {
	sheets := []fiestaStylesheet{
		{"core.css", CoreCSS()}, {"extras.css", ExtrasCSS()},
	}
	for _, kind := range ShellNames() {
		shell, _ := ShellCSS(kind)
		sheets = append(sheets,
			fiestaStylesheet{"shell-" + kind + ".css", shell})
	}
	return append(sheets, fiestaStylesheet{"data.css", DataCSS()},
		fiestaStylesheet{"name.css", NameCSS()},
		fiestaStylesheet{"address.css", AddressCSS()})
}

// everyFiestaRule is fiestaStylesheets joined in link order. A test
// that asks whether Fiesta styles something, rather than which file
// does, reads it.
func everyFiestaRule() []byte { return everyFiestaRuleBut() }

// everyFiestaRuleBut is everyFiestaRule without the stylesheets called
// left, for a gate that has never covered them.
func everyFiestaRuleBut(left ...string) []byte {
	var joined [][]byte
	for _, sheet := range fiestaStylesheets() {
		if !slices.Contains(left, sheet.name) {
			joined = append(joined, sheet.css)
		}
	}
	return bytes.Join(joined, []byte("\n"))
}

// viewTransitionOptIn is the at-rule that opts a page into
// cross-document view transitions, which each shell's file holds.
var viewTransitionOptIn = regexp.MustCompile(`@view-transition\s*\{[^}]*\}`)

// tokensRules is everyFiestaRule as 1.x's tokens.css had it, for a
// fixture that links tokens.css: every rule but the slide's opt-in,
// which 1.x kept in shell.css. A page with no shell links no shell
// file, so it never starts a view transition, and one the browser
// skipped would reject a promise no script on such a page observes.
func tokensRules() []byte {
	every := everyFiestaRule()
	if !viewTransitionOptIn.Match(every) {
		panic("ui: Fiesta " + fiesta.Version + "'s shell files no " +
			"longer opt in with @view-transition; tokensRules removes " +
			"nothing")
	}
	return viewTransitionOptIn.ReplaceAll(every, nil)
}

// slideCSS is the phone's slide between an index and a page, the part
// every shell's file ends with: what 1.x shipped alone as shell.css,
// for a drive that measures shell.js without a shell's layout.
func slideCSS() []byte {
	slide, err := fs.ReadFile(fiesta.FS(), "css/shells/slide.css")
	if err != nil {
		panic("ui: Fiesta " + fiesta.Version + " has no slide.css: " +
			err.Error())
	}
	return slide
}
