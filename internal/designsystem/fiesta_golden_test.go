package designsystem

import (
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"amadan.net/rastrillo/fiesta/v2"
	"amadan.net/rastrillo/fiesta/v2/example"
	"amadan.net/rastrillo/rastrillo/ui"
)

// Fiesta's examples were seeded from this package's samples (Fiesta's
// hack/seed/_rastrillo/designsystem_fiestaseed_test.go), so the
// reference markup for every partial is Fiesta's. These tests render
// each seeded state the way the seed did and hold it to its example.

// inARow says how to read a component out of the row Fiesta 1.1 put
// around it, keyed by example path.
var inARow = map[string]string{
	"dropdown/a-filter-menu-with-one-choice-applied":   "rst-dropdown",
	"locale-menu/twelve-languages-current-highlighted": "rst-locale",
	"scheme-menu/three-choices-dark-current":           "rst-scheme",
	"scheme-menu/standalone":                           "rst-scheme",
}

// menuIdiom is the one idiom held to an example: the dropdown idiom
// became the dropdown example's menu-idiom state, in a list's toolbar.
const menuIdiom = "dropdown/menu-idiom"

// standalone is the scheme menu's first state with its forms' action
// removed, on a page that remembers the choice itself.
const standalone = "scheme-menu/standalone"

// differsFromFiesta names the example states a partial renders
// differently on purpose, each with its reason. An entry that no
// longer differs fails, so the map cannot outlive its reasons.
var differsFromFiesta = map[string]string{
	"api-tokens/four-tokens-two-of-them-live":       tokenRoles,
	"api-tokens/just-created-the-secret-shown-once": tokenRoles,
}

// tokenRoles is why the token list differs from Fiesta 1.9's: Fiesta
// gave it table roles and names its blank columns, which takes three
// new strings ("Tokens", "Status" and "Actions") through the copy
// review and eleven translations. Rows without the roles render as
// before (Fiesta 1.9.0's notes), so the partial keeps them until a
// branch of its own.
const tokenRoles = "the token list keeps 1.8's markup until its " +
	"table roles' three strings are reviewed and translated"

func TestEveryPartialMatchesItsFiestaExample(t *testing.T) {
	seed := newSeedRender(t)
	sources := fiesta.Sources()
	compared := map[string]string{}
	for _, path := range slices.Sorted(maps.Keys(sources)) {
		partial, ours, ok := seed.state(path, sources[path])
		if !ok {
			continue
		}
		compared[path] = partial
		holdToFiesta(t, path, partial, ours)
	}
	// Over a hundred states, as Fiesta's own coverage gates ask, so an
	// empty or misread record cannot pass.
	if len(compared) < 100 {
		t.Fatalf("compared %d example states; Fiesta seeded over 130",
			len(compared))
	}
	for _, path := range mustCompare(t, sources) {
		if _, ok := compared[path]; !ok {
			t.Errorf("Fiesta's %s went uncompared", path)
		}
	}
	everyPartialFileCompared(t, sources, compared)
}

// mustCompare is every example path the test's categories cover: each
// state seeded from a partial or the sign-in screen, and by name the two
// a partial's own name would not catch, since the menu idiom is no
// partial's and the scheme menu has another state.
func mustCompare(t *testing.T, sources map[string]fiesta.Source) []string {
	t.Helper()
	paths := map[string]bool{menuIdiom: true, standalone: true}
	for path := range paths {
		if _, ok := sources[path]; !ok {
			t.Errorf("Fiesta's record has no %s", path)
		}
	}
	for path, source := range sources {
		if source.Kind == "partial" || source.Kind == "screen" {
			paths[path] = true
		}
	}
	return slices.Sorted(maps.Keys(paths))
}

// everyPartialFileCompared fails for a template in ui/partials that an
// example was seeded from and no comparison rendered.
func everyPartialFileCompared(
	t *testing.T, sources map[string]fiesta.Source,
	compared map[string]string,
) {
	t.Helper()
	renderedBy := map[string]bool{}
	for _, partial := range compared {
		renderedBy[partial] = true
	}
	seeded := seededPartials(sources)
	for file, defined := range partialFiles(t) {
		for _, name := range defined {
			if seeded[name] && !renderedBy[name] {
				t.Errorf("%s has a Fiesta example, but %s went uncompared",
					file, name)
			}
		}
	}
}

func holdToFiesta(t *testing.T, path, partial, ours string) {
	t.Helper()
	reason, excepted := differsFromFiesta[path]
	difference := differenceOnceParsed(ours, fiestaMarkup(t, path))
	switch {
	case difference != "" && !excepted:
		t.Errorf("%s (Fiesta's %s) differs from its example:\n%s",
			partial, path, difference)
	case difference == "" && excepted:
		t.Errorf("%s matches its example now; drop its exception (%s)",
			path, reason)
	}
}

// seedRender renders the gallery's states as Fiesta's seed did.
type seedRender struct {
	t    *testing.T
	tree *template.Template
	docs map[string]partialDoc
}

func newSeedRender(t *testing.T) seedRender {
	tree, err := partialTree("en")
	if err != nil {
		t.Fatal(err)
	}
	if err := parseRawSamples(tree); err != nil {
		t.Fatal(err)
	}
	docs := map[string]partialDoc{}
	for _, family := range families() {
		for _, doc := range family.Partials {
			docs[doc.Name] = doc
		}
	}
	return seedRender{t: t, tree: tree, docs: docs}
}

// state is the markup one example was seeded from and the partial that
// renders it, or not ok for an example of something other than a
// partial: a shell, a format or an idiom no partial emits.
func (seed seedRender) state(
	path string, source fiesta.Source,
) (partial, markup string, ok bool) {
	switch {
	case source.Kind == "partial":
		markup = seed.partial(source.Source, source.State)
		if path == standalone {
			markup = strings.ReplaceAll(markup, ` action="/_theme"`, "")
		}
		return source.Source, markup, true
	case source.Kind == "screen":
		return "signin", seed.screen(source.Source), true
	case path == menuIdiom:
		markup = localMarkup("en", ui.Styleguide()[source.Source])
		return "the dropdown idiom", markup, true
	}
	return "", "", false
}

// partial is one gallery state as the seed rendered it: the HTML tab's
// markup, in the container the partial assumes, with the sample
// pictures pointing at Fiesta's assets.
func (seed seedRender) partial(name string, state int) string {
	seed.t.Helper()
	doc, ok := seed.docs[name]
	if !ok || state >= len(doc.States) {
		seed.t.Fatalf("the gallery has no %s state %d", name, state)
	}
	markup, err := renderSample(
		seed.tree, name, state, doc.States[state], "en")
	if err != nil {
		seed.t.Fatalf("%s state %d: %v", name, state, err)
	}
	return pictures(wrap(doc.Wrap, string(markup)))
}

// screen is one sign-in state: the partial with the data the stage
// frame hands it, or the hand-written markup of a screen that has none.
func (seed seedRender) screen(key string) string {
	seed.t.Helper()
	for _, doc := range screenDocs() {
		if doc.Key != key {
			continue
		}
		if doc.Signin == nil {
			return localMarkup("en", doc.Markup)
		}
		var markup strings.Builder
		err := seed.tree.ExecuteTemplate(&markup, "signin", map[string]any{
			"State":   *doc.Signin,
			"Brand":   localData("en", galleryBrand),
			"Preview": true,
		})
		if err != nil {
			seed.t.Fatalf("screen %s: %v", key, err)
		}
		return markup.String()
	}
	seed.t.Fatalf("no screen is called %s", key)
	return ""
}

// fiestaMarkup is an example state's body, read down to the component
// where Fiesta put the component in a row.
func fiestaMarkup(t *testing.T, path string) string {
	t.Helper()
	name, state, _ := strings.Cut(path, "/")
	markup, err := example.Markup(fiesta.FS(), name, state)
	if err != nil {
		t.Fatal(err)
	}
	if attribute, ok := inARow[path]; ok {
		markup, err = example.Element(markup, attribute)
	}
	if path == menuIdiom {
		markup, err = example.Contents(markup, "rst-lbar")
		// The toolbar's own tags sit on lines of their own around the
		// idiom, the way example.Markup trims the body's.
		markup = strings.TrimPrefix(markup, "\n")
		markup = strings.TrimSuffix(markup, "\n")
	}
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return markup
}

// pictures points a sample's picture routes at Fiesta's example
// assets, as the seed did.
func pictures(markup string) string {
	return sampleSrc.ReplaceAllStringFunc(markup, func(match string) string {
		route := match[len(`src="`) : len(match)-1]
		if asset, ok := sampleImages[route]; ok {
			return `src="../assets/` + asset + `"`
		}
		return match
	})
}

// afterTextarea is a <textarea> start tag and one line break after it.
// A quoted attribute may hold a ">".
var afterTextarea = regexp.MustCompile(
	`(<textarea(?:\s(?:[^>"']|"[^"]*"|'[^']*')*)?>)\n`)

// differenceOnceParsed is firstDifference without the one line break an
// HTML parser drops straight after <textarea>. Our partials write it so
// that a value starting with a line break keeps its own, and Fiesta's
// examples leave it out; the page is the same. A second line break is
// part of the value, so it still counts.
func differenceOnceParsed(ours, theirs string) string {
	return firstDifference(
		afterTextarea.ReplaceAllString(ours, "$1"),
		afterTextarea.ReplaceAllString(theirs, "$1"))
}

func TestOnlyTheLineBreakAParserDropsIsForgiven(t *testing.T) {
	for _, test := range []struct {
		name, ours, theirs string
		same               bool
	}{
		{"one in ours", "<textarea id=\"a\">\nHi</textarea>",
			"<textarea id=\"a\">Hi</textarea>", true},
		{"one in theirs", "<textarea></textarea>",
			"<textarea>\n</textarea>", true},
		{"after an attribute that holds a >", "<textarea title=\"a>b\">\nHi",
			"<textarea title=\"a>b\">Hi", true},
		{"two against none", "<textarea>\n\nHi", "<textarea>Hi", false},
		{"two against one", "<textarea>\n\nHi", "<textarea>\nHi", false},
		{"one inside an attribute", "<textarea title=\"a>\nb\">",
			"<textarea title=\"a>b\">", false},
		{"one before the end tag", "<textarea>Hi\n</textarea>",
			"<textarea>Hi</textarea>", false},
		{"one after another tag", "<p>\nHi</p>", "<p>Hi</p>", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			difference := differenceOnceParsed(test.ours, test.theirs)
			if (difference == "") != test.same {
				t.Errorf("same = %v, want %v\n%s",
					difference == "", test.same, difference)
			}
		})
	}
}

// firstDifference shows where the two part rather than both whole: a
// partial runs to hundreds of bytes on a line, and the sign-in screens
// to dozens of lines.
func firstDifference(ours, theirs string) string {
	if ours == theirs {
		return ""
	}
	oursLines := strings.Split(ours, "\n")
	theirsLines := strings.Split(theirs, "\n")
	for number := range max(len(oursLines), len(theirsLines)) {
		our := lineAt(oursLines, number)
		their := lineAt(theirsLines, number)
		if our == their {
			continue
		}
		at := 0
		for at < len(our) && at < len(their) && our[at] == their[at] {
			at++
		}
		return fmt.Sprintf(
			"line %d, byte %d:\n  partial: %s\n  example: %s",
			number+1, at+1, around(our, at), around(their, at))
	}
	return "the same lines, joined differently"
}

func lineAt(lines []string, number int) string {
	if number < len(lines) {
		return lines[number]
	}
	return "(no line)"
}

func around(line string, at int) string {
	start, end := max(at-60, 0), min(at+60, len(line))
	return fmt.Sprintf("%q", line[start:end])
}

var defineName = regexp.MustCompile(`{{-?\s*define\s+"([^"]+)"`)

// partialFiles is every ui/partials file with the templates it defines.
func partialFiles(t *testing.T) map[string][]string {
	t.Helper()
	files, err := fs.Glob(ui.Templates(), "*.html")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, file := range files {
		source, err := fs.ReadFile(ui.Templates(), file)
		if err != nil {
			t.Fatal(err)
		}
		defines := defineName.FindAllStringSubmatch(string(source), -1)
		for _, match := range defines {
			out[file] = append(out[file], match[1])
		}
	}
	if len(out) < 30 {
		t.Fatalf("read %d partial files, too few to be ui's", len(out))
	}
	return out
}

// seededPartials is every partial an example was seeded from. The
// sign-in screens are keyed signin-ask and so on, and all of them
// render the signin partial.
func seededPartials(sources map[string]fiesta.Source) map[string]bool {
	out := map[string]bool{}
	for _, source := range sources {
		switch source.Kind {
		case "partial":
			out[source.Source] = true
		case "screen":
			out["signin"] = true
		}
	}
	return out
}
