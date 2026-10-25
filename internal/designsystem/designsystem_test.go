package designsystem

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"html/template"
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/internal/codeview"
	"amadan.net/rastrillo/rastrillo/internal/iconsets"
	"amadan.net/rastrillo/rastrillo/ui"
)

// mountPath is the mount every gate in this package renders at: the one
// rastrillo.org publishes. Render takes it as an argument now, so a gate
// that spelled a different one would be testing a tree nobody serves.
const mountPath = DefaultMount

// maxPageBytes is what one page of this gallery may weigh.
//
// It replaces a 20 MB ceiling on the whole tree. That number was a proxy
// for a different question — whether a machine-generated artifact
// belonged in the repository at all — and now that the tree is generated
// at the website's build instead of committed, the question it stood in
// for has been answered and the ceiling has nothing left to hold. What
// is left is the thing a reader actually experiences, which is one page
// at a time.
//
// 128 KiB was set at a little under twice the heaviest page that was
// not components.html, so a new section has room to land without an
// argument, and small enough that the page is on screen rather than
// arriving.
//
// components.html DID NOT PASS IT: roughly three times the budget, and
// several times the next heaviest page. It was the page the ruling was
// about, and it no longer exists — the ninety-seven preview frames on
// it are six family pages now, one per family in samples.go. Each was
// inside the budget with the table below empty, until the Form page
// gained field-money and its samples began speaking Hindi; it split in
// two to get back under (see the table's history).
//
// The exact figure is deliberately not written here. It moved 2,759
// bytes in the two days this comment first carried it, which is the
// species of number this package spent a whole task removing.
// TestEveryPageStaysUnderItsBudget logs the heaviest page and the tree
// total on every run; read it there.
//
// ── Where the weight is, because the next page will be asked ─────────
//
// Each sample was once written into its page twice, as the escaped
// document its frame carried and as its source. The documents are files
// now, so a page carries the source and the widget around it: about 450
// bytes of widget per example, and whatever the HTML and Template tabs show.
//
// The heaviest of them is the one to watch. The date and time fields
// are the largest samples in the gallery — four fields whose enhanced
// markup runs to several kilobytes each — and their page clears the
// budget with tens of kilobytes to spare now that the preview
// documents are files rather than a second escaped copy on the page.
//
// ── The lever that used to be here ───────────────────────────────────
//
// The gallery's own stylesheet was inlined into every page until v2.1,
// and it was the first thing to reach for when a page sat just over
// this ceiling: better than eight kilobytes, on all 397 of them, paid
// again on every page a reader opened. It is gallery.css now, one asset
// at the tree root, linked the way tokens.css and the theme are — so
// the lever has been pulled and the numbers below are what is left.
// There is no second copy of it anywhere to find.
const maxPageBytes = 128 << 10

// pageBudgetDebt names the pages over maxPageBytes, with the ceiling
// each is held to until it is fixed. Same convention as a11y_test.go's
// axeExempt and ui/contrast_test.go's colorMixSkip: a gate that is not
// enforcing something says so in a named table instead of quietly not
// enforcing it.
//
// Keyed by file name, so it applies to that page in every theme and
// locale — the weight is the page's content, and the widest locale is
// the honest number to hold.
//
// An entry is "needed" only while some page of that name is actually
// over maxPageBytes. The gate fails on an entry that is not, so the
// table shrinks the moment the page it names is fixed rather than
// surviving as a permission slip nobody reads. Empty is the goal.
//
// That distinction is the whole value of the table and it was wrong on
// the first attempt — the entry was marked used because a page of that
// name existed — so it has a gate of its own:
// TestTheDebtTableCannotOutliveTheDebt.
var pageBudgetDebt = map[string]int{
	// (none)
	//
	// The last entry was form.html, at 141 KiB. Two things put it there:
	// field-money's three states, in hi, bn and ru, whose scripts cost
	// two or three bytes a character; and the samples speaking the
	// page's language, so every label, hint and error is written three
	// times (the HTML tab and the Template tab both carry the frame's
	// words) at three bytes a character in Devanagari and Bengali.
	// Together they put signal/hi at 143,511 bytes. The fix was the
	// page's, not the budget's: the Form family split in two, the text
	// fields staying and the choosers and closing rows moving to
	// Choices and actions, which left both near 85 KB in Hindi.
}

// pageKinds() is built from two sources since the split — the sections
// written out in the table, and one row per family read off samples.go —
// so a name collision is now possible where it was not before. Two rows
// sharing a Kind would give renderBody one body for two pages; two
// sharing a File would have one page silently overwrite the other in the
// map Render returns, and the tree would simply come out one page short
// with every other gate still passing.
//
// A family key is the thing that would do it: samples.go is edited by
// whoever adds a component, and "tokens" or "shells" is a perfectly
// natural thing to call a family.
func TestNoTwoPageKindsShareAName(t *testing.T) {
	kinds, files := map[string]bool{}, map[string]bool{}
	for _, pk := range pageKinds() {
		if pk.Kind == "" || pk.File == "" {
			t.Errorf("page kind %+v has an empty name or file", pk)
		}
		if kinds[pk.Kind] {
			t.Errorf("two page kinds are called %q; renderBody would give them one body", pk.Kind)
		}
		if files[pk.File] {
			t.Errorf("two page kinds render to %q; one would overwrite the other and the tree would come out a page short", pk.File)
		}
		kinds[pk.Kind], files[pk.File] = true, true
	}
	// The tree's other files, which a page kind must not collide with
	// either: a family called "modal" or "demo" would land on top of a
	// demo page.
	for _, taken := range []string{"modal.html", "demo.html", "demo-dashboard.html", "demo-requests.html", "demo-request.html"} {
		if files[taken] {
			t.Errorf("a page kind renders to %q, which is a demo page of this tree", taken)
		}
	}
	if len(kinds) < len(families()) {
		t.Fatalf("only %d page kinds for %d families; this gate is looking at the wrong table", len(kinds), len(families()))
	}
}

// TestEveryOutboundLinkIsAllowedAndUsed is the other half of
// outboundLinks: an entry nothing renders is a permission slip nobody
// asked for, and it goes.
//
// The used half matters more than it looks. The one entry is the Icons
// page's only route to lucide.dev; if that link is ever dropped or
// reworded away, this fails rather than leaving the exemption standing
// for whatever gets added next.
func TestEveryOutboundLinkIsAllowedAndUsed(t *testing.T) {
	files := render(t)
	seen := map[string]int{}
	for name, body := range files {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		for _, m := range anchorHref.FindAllStringSubmatch(string(body), -1) {
			if strings.HasPrefix(m[1], "#") || strings.HasPrefix(m[1], mountPrefix) {
				continue
			}
			seen[m[1]]++
		}
	}
	for href, why := range outboundLinks {
		if !strings.HasPrefix(href, "https://") {
			t.Errorf("outboundLinks[%q] is not https; this tree does not send a reader to plaintext", href)
		}
		if why == "" {
			t.Errorf("outboundLinks[%q] has no reason beside it", href)
		}
		if seen[href] == 0 {
			t.Errorf("outboundLinks names %q and nothing in the tree links it: delete the entry", href)
		}
	}
	for href, n := range seen {
		if _, ok := outboundLinks[href]; !ok {
			t.Errorf("%d links go to %q, which is not in outboundLinks", n, href)
		}
	}
	// Asserted rather than assumed: an extractor that stopped matching
	// would leave both loops above walking nothing and passing.
	if len(seen) == 0 {
		t.Error("no off-tree links found at all — either the Icons page has lost its provenance link, or this gate has stopped looking")
	}
	t.Logf("%d off-tree addresses, %d links to them", len(seen), func() int {
		n := 0
		for _, c := range seen {
			n += c
		}
		return n
	}())
}

// render is Render() with the error already fatal — every test here
// starts the same way.
func render(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := Render(mountPath)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("Render returned no files")
	}
	return files
}

// Two renders must be byte-identical: every map in the pipeline
// (Styleguide's samples, BaseCatalogs, the parsed token blocks) is
// sorted before it can reach output. Without this gate a Go map's
// randomised iteration order would show up as a different byte stream
// on every build of the site, in all 361 of its pages, for no change at
// all — and the site rebuilds the gallery on every deploy.
func TestRenderIsDeterministic(t *testing.T) {
	first, second := render(t), render(t)
	if !reflect.DeepEqual(first, second) {
		var diffs []string
		for name, a := range first {
			b, ok := second[name]
			if !ok {
				diffs = append(diffs, "only in first: "+name)
				continue
			}
			if string(a) != string(b) {
				diffs = append(diffs, "differs: "+name)
			}
		}
		for name := range second {
			if _, ok := first[name]; !ok {
				diffs = append(diffs, "only in second: "+name)
			}
		}
		sort.Strings(diffs)
		t.Fatalf("Render is not deterministic:\n%s", strings.Join(diffs, "\n"))
	}
}

// definedPartials enumerates ui's partials the way an app does —
// parse the whole embedded set, list the templates that carry a
// {{define}} rather than a file body. The gate below reads this list
// independently of the renderer's own family table, so a partial added
// to ui and forgotten in samples.go fails here.
func definedPartials(t *testing.T) []string {
	t.Helper()
	tmpl, err := template.New("").Funcs(ui.Funcs()).ParseFS(ui.Templates(), "*.html")
	if err != nil {
		t.Fatalf("parsing ui.Templates: %v", err)
	}
	var names []string
	for _, tt := range tmpl.Templates() {
		name := tt.Name()
		if name == "" || strings.HasSuffix(name, ".html") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("no partials found")
	}
	return names
}

// galleryFiles is the five section pages of one theme × locale
// directory, in page order. Read off pageKinds() rather than spelled
// out: a sixth page kind is covered by every gate that walks this the
// day its row lands.
func galleryFiles(theme, locale string) []string {
	out := make([]string, 0, len(pageKinds()))
	for _, pk := range pageKinds() {
		out = append(out, theme+"/"+locale+"/"+pk.File)
	}
	return out
}

// galleryPage is one page of one directory, by kind, with a fatal if
// the renderer did not produce it.
func galleryPage(t *testing.T, files map[string][]byte, theme, locale, kind string) string {
	t.Helper()
	name := theme + "/" + locale + "/" + fileOf(kind)
	page := string(files[name])
	if page == "" {
		t.Fatalf("no %s in the rendered tree", name)
	}
	return page
}

// markerCounts counts each NAME a marker comment carries, over a set of
// pages: the union the two coverage gates below assert.
//
// The union is the whole point since the split. Before it, every
// partial and every idiom was on one page, and "is the marker on this
// page" was the same question as "is this partial documented at all".
// It is not any more: the partials are spread over the five component
// pages and the idioms are on primitives.html, and a per-page gate would
// pass on a page that had never had them — a partial dropped from its
// family would satisfy the tokens page, the shells page and the
// overview, and the build would stay green with the component missing
// from the tree. That is exactly the risk this split ran, so this is
// the gate the split had to keep.
//
// So the gates count over the whole directory, and they insist on
// exactly one page rather than at least one: zero is a component that
// vanished, and two is a section rendered twice, which is how a page
// kind added by copying its neighbour goes wrong.
func markerCounts(files map[string][]byte, pages []string, re *regexp.Regexp) map[string]int {
	seen := map[string]int{}
	for _, name := range pages {
		for _, m := range re.FindAllStringSubmatch(string(files[name]), -1) {
			seen[m[1]]++
		}
	}
	return seen
}

// Every partial ui ships is rendered somewhere in each gallery, marked
// by a comment the renderer emits per partial section. The marker is
// the gate surface deliberately: greping rendered HTML for a class or a
// string would break every time a partial's markup was tidied, and this
// gate is about coverage, not markup.
func TestEveryPartialAppearsAcrossThePages(t *testing.T) {
	files := render(t)
	want := definedPartials(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			where := theme + "/" + locale
			found := markerCounts(files, galleryFiles(theme, locale), partialMarker)
			for _, name := range want {
				switch found[name] {
				case 1:
				case 0:
					t.Errorf("%s: partial %q is on none of the %d pages (no marker comment anywhere in the directory)", where, name, len(pageKinds()))
				default:
					t.Errorf("%s: partial %q is marked on %d pages; a section is being rendered twice", where, name, found[name])
				}
			}
			for name := range found {
				if !slices.Contains(want, name) {
					t.Errorf("%s: a page marks partial %q, which ui does not define", where, name)
				}
			}
		}
	}
}

// The shell demos and the demo application are static documents: a
// scheme menu there would post to a /_theme nothing serves. Their
// scheme block is overridden to render nothing — with a NON-empty
// template, because text/template ignores an empty redefinition of a
// block that has a body, so {{define "scheme"}}{{end}} leaves the
// shipped menu in place. The partial's own sample is on a component
// page, not here.
func TestTheStaticDemosCarryNoSchemeMenu(t *testing.T) {
	files := render(t)
	var checked int
	for name, body := range files {
		base := path.Base(name)
		if !strings.Contains(name, "/shells/") && !strings.HasPrefix(base, "demo") {
			continue
		}
		checked++
		if strings.Contains(string(body), "rst-scheme") {
			t.Errorf("%s renders the scheme menu; the static demo has no /_theme to post to", name)
		}
	}
	if checked == 0 {
		t.Fatal("no shell demo or demo page found in the rendered tree")
	}
}

// Every markup idiom ui.Styleguide ships is rendered somewhere in each
// gallery, same marker mechanism and the same union.
func TestEveryStyleguideSampleAppearsAcrossThePages(t *testing.T) {
	files := render(t)
	want := make([]string, 0, len(ui.Styleguide()))
	for name := range ui.Styleguide() {
		want = append(want, name)
	}
	sort.Strings(want)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			where := theme + "/" + locale
			found := markerCounts(files, galleryFiles(theme, locale), idiomMarker)
			for _, name := range want {
				switch found[name] {
				case 1:
				case 0:
					t.Errorf("%s: markup idiom %q is on none of the %d pages (no marker comment anywhere in the directory)", where, name, len(pageKinds()))
				default:
					t.Errorf("%s: markup idiom %q is marked on %d pages; a section is being rendered twice", where, name, found[name])
				}
			}
			for name := range found {
				if !slices.Contains(want, name) {
					t.Errorf("%s: a page marks markup idiom %q, which ui.Styleguide does not ship", where, name)
				}
			}
		}
	}
}

// budgetFor is the ceiling one page is held to, and whether reaching it
// needed an entry from pageBudgetDebt.
//
// The order of the two clauses is the whole point, and getting it the
// other way round is what made the first version of this table unable to
// rot out: a page at or under maxPageBytes is under budget FULL STOP,
// and a debt entry naming it is not doing any work. Consult the table
// only for a page that is actually over, and an entry stops being
// consumed the moment the page it names is fixed — which is what the
// unused-entry check downstream turns into a failure.
func budgetFor(base string, size int) (limit int, onDebt bool) {
	if size <= maxPageBytes {
		return maxPageBytes, false
	}
	if debt, ok := pageBudgetDebt[base]; ok {
		return debt, true
	}
	return maxPageBytes, false
}

// A page's weight is what a reader waits for, so it is gated per page
// rather than in total. The tree's total is logged because it is worth
// knowing and worth nothing as a ceiling: it is the website's build
// output now, not the repository's contents.
func TestEveryPageStaysUnderItsBudget(t *testing.T) {
	files := render(t)
	var total, heaviest int
	var heaviestName string
	used := map[string]bool{}
	for name, body := range files {
		total += len(body)
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		if len(body) > heaviest {
			heaviest, heaviestName = len(body), name
		}
		limit, onDebt := budgetFor(path.Base(name), len(body))
		if onDebt {
			used[path.Base(name)] = true
		}
		if len(body) > limit {
			what := "budget"
			if onDebt {
				what = "recorded debt"
			}
			t.Errorf("%s is %d bytes, over its %d-byte %s", name, len(body), limit, what)
		}
	}
	for name := range pageBudgetDebt {
		if !used[name] {
			t.Errorf("pageBudgetDebt names %q, and no page of that name is over the %d-byte budget: delete the entry", name, maxPageBytes)
		}
	}
	t.Logf("heaviest page: %s at %d bytes; whole tree: %d files, %d bytes (%.2f MiB)",
		heaviestName, heaviest, len(files), total, float64(total)/(1<<20))
}

// TestTheDebtTableCannotOutliveTheDebt is the gate on the gate.
//
// pageBudgetDebt is a table of exemptions, and an exemption table is only
// worth having if it empties itself. The first version of this one could
// not: it marked an entry used because a page of that name existed, so
// `"tokens.html": 400 << 10` — for a page of at most 32,930 bytes —
// passed, and a fixed components.html would have kept its 3× permission
// slip forever. It emptied itself once, and this holds the property
// that let it.
//
// So this asserts the property rather than the wiring: at the budget an
// entry is not consumed, above it the entry is what raises the ceiling,
// and no entry can lower one.
func TestTheDebtTableCannotOutliveTheDebt(t *testing.T) {
	if limit, onDebt := budgetFor("no-such-page.html", maxPageBytes+1); onDebt || limit != maxPageBytes {
		t.Errorf("a page with no debt entry got %d bytes (onDebt=%v), want the plain %d-byte budget", limit, onDebt, maxPageBytes)
	}
	for name, debt := range pageBudgetDebt {
		if debt <= maxPageBytes {
			t.Errorf("pageBudgetDebt[%q] is %d, at or under the %d-byte budget: an entry that does not raise the ceiling is not a debt", name, debt, maxPageBytes)
		}
		// The fixed page. This is the case the table has to notice.
		if limit, onDebt := budgetFor(name, maxPageBytes); onDebt || limit != maxPageBytes {
			t.Errorf("%q at exactly the %d-byte budget consumed its debt entry (limit=%d onDebt=%v); a fixed page must leave its entry unused so the unused-entry check deletes it",
				name, maxPageBytes, limit, onDebt)
		}
		// The page as it is today.
		if limit, onDebt := budgetFor(name, maxPageBytes+1); !onDebt || limit != debt {
			t.Errorf("%q one byte over the budget got %d bytes (onDebt=%v), want its recorded %d", name, limit, onDebt, debt)
		}
	}
}

var (
	langAttr      = regexp.MustCompile(`<html lang="([^"]*)" dir="([^"]*)"`)
	unresolvedKey = "rastrillo.ui."
)

// chromeLinks finds the URLs the renderer itself emits into a page's
// chrome: the stylesheets, the scripts and the shell iframes. Every one
// of them has to be an absolute path under /design-system/, because the
// static edge serves this tree's directory indexes at their slash-less
// URL without redirecting and a relative path resolves against the
// wrong base there.
//
// The escaped shell source in the <pre> blocks is invisible to these:
// it reaches the page as &lt;link …, not as markup.
var chromeLinks = []struct {
	what string
	re   *regexp.Regexp
}{
	{"stylesheet link", regexp.MustCompile(`<link[^>]*\shref="([^"]*)"`)},
	{"script src", regexp.MustCompile(`<script[^>]*\ssrc="([^"]*)"`)},
	{"iframe src", regexp.MustCompile(`<iframe[^>]*\ssrc="([^"]*)"`)},
}

// anchorHref finds every <a href>. Anchors are mixed: the switchers,
// the shell demo links and the back-links are the renderer's own and
// must resolve, while the hrefs inside the samples are content —
// /orders/AB3PX and friends, sample data pointing at routes no static
// site serves. The rule that separates them without marking up either
// is the mount prefix: an href under /design-system/ is a link into
// this tree and must hit a file, and an href that is not is a sample.
var anchorHref = regexp.MustCompile(`<a[^>]*\shref="([^"]*)"`)

// mountPrefix is where every internal link starts.
const mountPrefix = mountPath + "/"

// assetHref is how a page links an asset: its content-hashed name under
// the mount. Asserting the plain name would pass vacuously now that the
// plain name is never written, so every gate below asks for this.
func assetHref(name string) string { return mountPrefix + hashedNames()[name] }

// outboundLinks is the whole list of addresses this tree is allowed to
// point at that are not in it, each with the reason it is there. Same
// convention as pageBudgetDebt above and axeExempt in a11y_test.go: a
// gate that is not enforcing something in one named place says so in a
// table rather than by quietly not enforcing it.
//
// The rule the sweep below enforces is "nothing a reader clicks lands
// on a 404", and until the Icons page every link that satisfied it was
// a file in this tree. That made "outside the tree" and "a sample route
// pointing at an app that does not exist" the same test, which they are
// not: a sample's /orders/AB3PX is deadened to "#" precisely BECAUSE it
// would 404, and lucide.dev is a published site that is the answer to
// "where did these glyphs come from".
//
// The table is exact strings, not prefixes, and every entry has to be
// used — TestEveryOutboundLinkIsAllowedAndUsed holds both halves — so it
// cannot become a licence for the next link somebody feels like adding.
var outboundLinks = map[string]string{
	"https://lucide.dev": "the Icons page's provenance: the set the framework vendors, " +
		"under the ISC licence, and the only place a reader can see the rest of it",
}

// srcdocAttr finds a frame that still carries its document inline. No
// frame in the tree may: the previews are files, and an escaped second
// copy of every sample inside a page is the weight that put Form over
// its budget. TestEveryPreviewIsAFileOneFrameNames holds the absence.
var srcdocAttr = regexp.MustCompile(`<iframe[^>]*\ssrcdoc="`)

// previewMarker is the line only a preview document carries. A shell
// demo under shells/ has the same path shape as a preview file, so the
// path cannot tell the two apart and this line can.
const previewMarker = `<meta name="robots" content="noindex">`

func isPreviewDoc(doc string) bool { return strings.Contains(doc, previewMarker) }

// frameDoc is one preview widget's frame and the document it shows.
type frameDoc struct {
	Src  string // the src attribute, as written
	Name string // the tree path it names
	Doc  string
}

// frameSrc finds every preview widget's frame. The class is the marker,
// so a frame a sample draws inside its own document is not one.
var frameSrc = regexp.MustCompile(`<iframe class="ds-view__frame"[^>]*\ssrc="([^"]*)"`)

// frameDocs returns every .ds-view__frame on a page with the document
// it shows, read from the tree by src. A frame naming nothing fails
// here, so a gate reading previews through this cannot pass on a frame
// a reader would see as a 404.
func frameDocs(t *testing.T, files map[string][]byte, page string) []frameDoc {
	t.Helper()
	var out []frameDoc
	for _, m := range frameSrc.FindAllStringSubmatch(page, -1) {
		name := strings.TrimPrefix(m[1], mountPrefix)
		body, ok := files[name]
		if !ok {
			t.Errorf("a preview frame names %s, which is not in the tree", m[1])
			continue
		}
		out = append(out, frameDoc{Src: m[1], Name: name, Doc: string(body)})
	}
	return out
}

// previewBody is a preview document's body: what the frame shows,
// without the head that loads its stylesheets and scripts.
func previewBody(doc string) string {
	_, after, _ := strings.Cut(doc, "<body>\n")
	body, _, _ := strings.Cut(after, "\n</body>")
	return body
}

// sampleTree is the tree renderSample executes in for one locale: ui's
// partials with the gallery's funcs, and the hand-written samples.
func sampleTree(t *testing.T, locale string) *template.Template {
	t.Helper()
	tmpl, err := partialTree(locale)
	if err != nil {
		t.Fatalf("parsing partials for %s: %v", locale, err)
	}
	if err := parseRawSamples(tmpl); err != nil {
		t.Fatalf("parsing the hand-written samples for %s: %v", locale, err)
	}
	return tmpl
}

// pageKindOf maps a tree path to the gallery page it belongs to: the
// page itself, or a preview file in the directory named after it. A
// path belonging to no page kind (a demo, the modal, a shell demo) maps
// to "".
func pageKindOf(name string) string {
	parts := strings.SplitN(name, "/", 3)
	if len(parts) < 3 {
		return ""
	}
	for _, pk := range pageKinds() {
		if parts[2] == pk.File {
			return pk.Kind
		}
		// shells.html's own examples point Src at an existing shell demo
		// page (shellViews) rather than calling newPreview, so there is
		// no preview file under a "shells/" directory to match — only
		// the shell demos themselves, shells/<shell>.html and
		// shells/<shell>-page.html, whole pages of their own that this
		// prefix match would otherwise wrongly claim for the Shells page.
		if pk.Kind == "shells" {
			continue
		}
		if strings.HasPrefix(parts[2], strings.TrimSuffix(pk.File, ".html")+"/") {
			return pk.Kind
		}
	}
	return ""
}

func TestPageKindOf(t *testing.T) {
	for _, c := range []struct{ name, want string }{
		{"day/en/list-screen.html", "list-screen"},
		{"day/en/list-screen/partial-page-header-0.html", "list-screen"},
		{"day/en/shells.html", "shells"},
		{"day/en/shells/sidebar.html", ""},
		{"day/en/shells/sidebar-page.html", ""},
		{"day/en/modal.html", ""},
		{"day/en/demo.html", ""},
		{"index.html", ""},
	} {
		if got := pageKindOf(c.name); got != c.want {
			t.Errorf("pageKindOf(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

// No frame anywhere in the tree carries srcdoc, every frame's src
// names a file, and every preview file is named by exactly one frame.
// An orphan is a document nothing shows, written 36 times, and a file
// two frames share is two examples showing one document.
func TestEveryPreviewIsAFileOneFrameNames(t *testing.T) {
	files := render(t)
	named := map[string]int{}
	var frames, previews int
	for name, body := range files {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		page := string(body)
		if srcdocAttr.MatchString(page) {
			t.Errorf("%s still carries a frame with srcdoc", name)
		}
		for _, fd := range frameDocs(t, files, page) {
			frames++
			if isPreviewDoc(fd.Doc) {
				named[fd.Name]++
			}
		}
	}
	for name, body := range files {
		if !isPreviewDoc(string(body)) {
			continue
		}
		previews++
		if n := named[name]; n != 1 {
			t.Errorf("%s is named by %d frames, want exactly 1", name, n)
		}
	}
	if frames == 0 || previews == 0 {
		t.Fatalf("%d frames and %d preview files in the tree; this gate is checking nothing", frames, previews)
	}
	t.Logf("%d frames, %d preview files", frames, previews)
}

// The gallery pages load no enhancement script of their own. Every
// control select.js, calendar.js, datetime.js or rte-field.js boots on
// is inside a preview document, which loads what it needs; the page
// loading them as well cost 150,823 bytes a visit for nothing on it,
// before the editor's ProseMirror bundle, which is several times that.
func TestNoGalleryPageLoadsTheEnhancementScripts(t *testing.T) {
	files := render(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for _, name := range galleryFiles(theme, locale) {
				// light.js is here too: a gallery page's own buttons do
				// not light, the previews' do.
				for _, s := range []string{"select.js", "calendar.js", "datetime.js", "light.js"} {
					if strings.Contains(string(files[name]), `src="`+assetHref(s)+`"`) {
						t.Errorf("%s loads %s, which nothing on the page uses", name, s)
					}
				}
				// rte's files are not hashed names, so the page is
				// searched for its directory rather than one file's URL.
				if strings.Contains(string(files[name]), `="`+mountPrefix+rteDir()+"/") {
					t.Errorf("%s loads a file of rte's, which nothing on the page uses", name)
				}
			}
		}
	}
}

// A preview document is the sample, wrapped and deadened, and nothing
// else: its body is exactly deaden(wrap(renderSample)) and then the
// sink, if and only if the sample holds a form. The Template tab's call is
// held to renderSample's bytes separately, so between the two gates
// the preview and the call cannot drift apart unseen.
func TestEveryPreviewIsItsSampleWrappedAndDeadened(t *testing.T) {
	files := render(t)
	const sink = "\n<iframe name=\"ds-void\" hidden></iframe>"
	var checked int
	for _, locale := range rastrillo.BaseLocales() {
		tmpl := sampleTree(t, locale)
		for _, fam := range families() {
			for _, doc := range fam.Partials {
				id := anchorID("partial", doc.Name)
				if doc.Row {
					// One <ul>, one <li> per state in samples.go order: the
					// label, then the sample wrapped and deadened. Each
					// state is here once, and in no single-state file.
					want := "<ul>"
					for i, s := range doc.States {
						html, err := renderSample(tmpl, doc.Name, i, s, locale)
						if err != nil {
							t.Fatalf("%s (%s): %v", doc.Name, s.State, err)
						}
						want += "<li><p>" + template.HTMLEscapeString(proseIn(locale, s.State)) + "</p>" + deaden(mountPath, wrap(doc.Wrap, string(html))) + "</li>"
						if _, single := files[fmt.Sprintf("%s/%s/%s/%s-%d.html", RootTheme(), locale, fam.Key, id, i+1)]; single {
							t.Errorf("%s/%s: a grouped partial also has a single-state preview %d", locale, doc.Name, i+1)
						}
					}
					want += "</ul>"
					if strings.Contains(want, "<form") {
						want += sink
					}
					name := fmt.Sprintf("%s/%s/%s/%s-0.html", RootTheme(), locale, fam.Key, id)
					if got := previewBody(string(files[name])); got != want {
						t.Errorf("%s: the grouped preview is not its states in order\n got: %.300s\nwant: %.300s", name, got, want)
					}
					checked++
					continue
				}
				for i, s := range doc.States {
					html, err := renderSample(tmpl, doc.Name, i, s, locale)
					if err != nil {
						t.Fatalf("%s (%s): %v", doc.Name, s.State, err)
					}
					want := deaden(mountPath, wrap(doc.Wrap, string(html)))
					if strings.Contains(want, "<form") {
						want += sink
					}
					name := fmt.Sprintf("%s/%s/%s/%s-%d.html", RootTheme(), locale, fam.Key, anchorID("partial", doc.Name), i)
					file, ok := files[name]
					if !ok {
						t.Errorf("no preview file %s", name)
						continue
					}
					if got := previewBody(string(file)); got != want {
						t.Errorf("%s: the preview body is not the sample wrapped and deadened\n got: %.300s\nwant: %.300s", name, got, want)
					}
					checked++
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no preview checked")
	}
}

// No preview asks for focus. The page around a same-origin frame grants
// a frame's autofocus, so a sign-in sample loading in a lazy frame took
// the reader's focus and scrolled the gallery to it. deaden takes the
// attribute off every sample (unfocus); the shell demos are framed
// whole and opened on their own, keep theirs, and are refused it in a
// frame by gallery.js (TestAFrameNeverMovesTheReader).
//
// The control is the stage shell, served as written: the sign-in card
// still asks for focus, so the screens' samples of it would too.
func TestNoPreviewAsksForFocus(t *testing.T) {
	asks := regexp.MustCompile(`<[a-zA-Z][^>]*\sautofocus[\s=/>]`)
	for in, want := range map[string]string{
		`<input rst-input type="email" autofocus required>`:  `<input rst-input type="email" required>`,
		`<input autofocus="" id="a">`:                        `<input id="a">`,
		`<div rst-callout tabindex="-1" autofocus><p>x</p>`:  `<div rst-callout tabindex="-1"><p>x</p>`,
		`<button title="no autofocus here" AUTOFOCUS>Go</b>`: `<button title="no autofocus here">Go</b>`,
		`<p>Put autofocus on the first field.</p>`:           `<p>Put autofocus on the first field.</p>`,
		`<input data-autofocus value='a > autofocus'>`:       `<input data-autofocus value='a > autofocus'>`,
	} {
		if got := unfocus(in); got != want {
			t.Errorf("unfocus(%q) = %q, want %q", in, got, want)
		}
	}

	files := render(t)
	stage := shellHref(mountPath, RootTheme(), "en", "stage")
	if !asks.Match(files[strings.TrimPrefix(stage, mountPrefix)]) {
		t.Fatalf("%s no longer asks for focus; this gate has nothing left to compare against", stage)
	}
	framed := map[string]bool{}
	for _, body := range files {
		for _, m := range frameSrc.FindAllSubmatch(body, -1) {
			framed[string(m[1])] = true
		}
	}
	var checked int
	for src := range framed {
		if strings.Contains(src, "/shells/") {
			continue
		}
		checked++
		if m := asks.Find(files[strings.TrimPrefix(src, mountPrefix)]); m != nil {
			t.Errorf("%s asks for focus in its frame: %s", src, m)
		}
	}
	if checked == 0 {
		t.Fatal("no framed preview checked")
	}
}

// resolves reports whether an absolute in-tree URL names a file the
// renderer actually produces.
func resolves(files map[string][]byte, href string) bool {
	target := strings.TrimPrefix(href, mountPrefix)
	if i := strings.IndexAny(target, "#?"); i >= 0 {
		target = target[:i]
	}
	_, ok := files[target]
	return ok
}

// Every page is a whole document in the right language, with no
// unresolved catalog key; every asset it loads and every link it makes
// into this tree is an absolute path under /design-system/ that names a
// file the tree contains.
//
// The absolute half of that is the fix for the live bug: rastrillo.org
// served /design-system unstyled, because the edge returns the
// directory index at the slash-less URL with no redirect and every
// relative href on it then resolved one directory too high. The
// resolves half is new coverage the relative scheme never had — it
// catches a switcher pointing at a locale the tree does not ship, or a
// shell demo link naming a file that moved.
func TestEveryPageIsAWholeLocalisedDocument(t *testing.T) {
	files := render(t)
	names := make([]string, 0, len(files))
	for name := range files {
		if strings.HasSuffix(name, ".html") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("no HTML pages rendered")
	}
	var framed int
	for _, name := range names {
		body := string(files[name])
		wholeDocument(t, files, name, localeOfPath(name), body)
		// The preview files are documents in the tree like any other,
		// so the loop holds them to the same contract.
		if isPreviewDoc(body) {
			framed++
		}
	}
	// Asserted rather than assumed: previews that stopped being written
	// as files, or lost the line that marks them, would leave this gate
	// checking the pages only and passing.
	if framed == 0 {
		t.Error("no preview documents in the tree at all; they are written as files, each one marked noindex")
	}
	t.Logf("%d documents, %d of them previews", len(names), framed)
}

// wholeDocument holds one document — a file in the tree, or the
// document a preview frame carries — to the whole contract: it is a
// single complete page, in the language its path says, with no
// unresolved catalog key, and every URL in it either goes nowhere on
// purpose or names a file this tree contains.
//
// The absolute half of that is the fix for the live bug: rastrillo.org
// served /design-system unstyled, because the edge returns the
// directory index at the slash-less URL with no redirect and every
// relative href on it then resolved one directory too high. The
// resolves half is coverage the relative scheme never had — it catches
// a switcher pointing at a locale the tree does not ship, or a shell
// demo link naming a file that moved.
func wholeDocument(t *testing.T, files map[string][]byte, name, locale, body string) {
	t.Helper()
	if !strings.HasPrefix(body, "<!doctype html>") {
		t.Errorf("%s: does not start with a doctype", name)
		return
	}
	// One document per file. A second doctype means a whole page
	// got rendered inside itself, which is exactly what happened
	// the first time the orphan sweep ran over the page's own tree
	// and found the page template sitting in it.
	if n := strings.Count(body, "<!doctype html>"); n != 1 {
		t.Errorf("%s: %d doctypes — a document is nested inside another", name, n)
	}
	if !strings.HasSuffix(strings.TrimSpace(body), "</html>") {
		t.Errorf("%s: does not end with </html>", name)
	}
	m := langAttr.FindStringSubmatch(body)
	if m == nil {
		t.Errorf("%s: no <html lang=… dir=…>", name)
		return
	}
	if m[1] != locale {
		t.Errorf("%s: lang=%q, want %q", name, m[1], locale)
	}
	if want := rastrillo.Dir(locale); m[2] != want {
		t.Errorf("%s: dir=%q, want %q", name, m[2], want)
	}
	if strings.Contains(body, unresolvedKey) {
		t.Errorf("%s: an unresolved catalog key leaked into the page", name)
	}
	for _, kind := range chromeLinks {
		for _, m := range kind.re.FindAllStringSubmatch(body, -1) {
			href := m[1]
			if !strings.HasPrefix(href, mountPrefix) {
				t.Errorf("%s: %s %q is not an absolute path under %s", name, kind.what, href, mountPrefix)
				continue
			}
			if !resolves(files, href) {
				t.Errorf("%s: %s %q names nothing in the tree", name, kind.what, href)
			}
		}
	}
	// Every link a reader can actually click, anywhere in this tree,
	// is one of two things: a page of this tree, or "#" — which is
	// where the sample routes go now. Nothing lands on a 404. The
	// samples keep their real routes in the HTML tab beside them,
	// where they are text to copy rather than a link to follow; see
	// deaden.
	for _, m := range anchorHref.FindAllStringSubmatch(body, -1) {
		href := m[1]
		if strings.HasPrefix(href, "#") {
			continue
		}
		if _, allowed := outboundLinks[href]; allowed {
			continue
		}
		if !strings.HasPrefix(href, mountPrefix) {
			t.Errorf("%s: link %q goes outside this tree; a sample link is rewritten to \"#\" so following it cannot 404. "+
				"If it is a real published address this page has a reason to name, put it in outboundLinks with that reason.", name, href)
			continue
		}
		if !resolves(files, href) {
			t.Errorf("%s: link %q names nothing in the tree", name, href)
		}
	}
}

// localeOfPath reads the locale a page is for out of its path:
// "<theme>/<locale>/…", and the root index is the default theme's
// English page by definition.
func localeOfPath(p string) string {
	parts := strings.Split(path.Clean(p), "/")
	if len(parts) < 2 {
		return "en"
	}
	return parts[1]
}

// No gallery page may render a live modal. `[rst-modal-overlay]` is
// `position: fixed; inset: 0; z-index: 10` and
// `body:has([rst-backdrop]) { overflow: hidden }`, so the modal sample
// rendered inline did not sit in the gallery's flow at all: every index
// page loaded with a full-viewport modal over it, the content behind it
// unscrollable, and its Close link — the sample's own `/settings` —
// a 404. That was the live bug on rastrillo.org/design-system. The rule
// is the whole gallery's, not the overview's: five pages share one
// stylesheet and any of them could grow a sample that laid an overlay
// over it.
//
// The cure is the shells': the source in a <pre>, highlighted and
// therefore escaped, with the markup live at its own URL. In a source
// block the < that opens the tag is &lt;, so <div rst-modal-overlay
// occurs only where a browser would lay the overlay out.
//
// The second half of the gate is the one that matters a year from now:
// the source and the demo link have to be there. A gate that only
// forbade the live markup would pass just as happily on a page that had
// dropped the modal idiom altogether.
func TestNoGalleryPageOpensAModalOverTheGallery(t *testing.T) {
	files := render(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for _, name := range galleryFiles(theme, locale) {
				body := string(files[name])
				if body == "" {
					t.Errorf("%s is missing", name)
					continue
				}
				for _, live := range []string{`<div rst-modal-overlay`, `<div rst-backdrop`} {
					if strings.Contains(body, live) {
						t.Errorf("%s renders a live %s — the overlay is fixed to the viewport and covers the page", name, live)
					}
				}
			}
			// The second half, on the one page that owes it. The modal
			// idiom lives under UI primitives since the split, so that
			// is where the escaped source and the demo link have to be
			// — and naming the page rather than sweeping for it is what
			// makes this fail if the idiom is dropped altogether.
			page := galleryPage(t, files, theme, locale, "primitives")
			if !strings.Contains(strings.Join(sourceTexts(page), "\n"), `<div rst-modal-overlay>`) {
				t.Errorf("%s/%s/%s does not show the modal sample as source", theme, locale, fileOf("primitives"))
			}
			if href := modalHref(mountPath, theme, locale); !strings.Contains(page, `href="`+href+`"`) {
				t.Errorf("%s/%s/%s does not link its modal demo (%s)", theme, locale, fileOf("primitives"), href)
			}
		}
	}
}

// Every theme × locale × page kind × shell combination is present, plus
// the root index and the shared assets, each under its hashed name and
// its plain one (see TestEveryAssetIsWrittenHashedAndPlainAndPagesLinkTheHash) — the tree's shape is part
// of its contract with the website's sync script. The page kinds come
// off pageKinds(), so a sixth page is expected in every directory the
// moment its row lands and nothing here has to be remembered.
func TestTreeShapeIsComplete(t *testing.T) {
	files := render(t)
	want := []string{"index.html"}
	for _, name := range []string{"tokens.css", "rastrillo.js", "busy.js", "light.js", "anchor.js", "shell.js", "shell.css", "select.js", "datetime.js", "calendar.js", "gallery.js", "gallery.css",
		"sample-checkout.svg", "sample-pricing.svg", "sample-logo.svg", "sample-banner.svg"} {
		want = append(want, hashedNames()[name], name)
	}
	// rte's files, once each, under their one hashed directory. The
	// entry point and the bundle are named, so a walk of rte.Assets()
	// that came back empty fails here rather than agreeing with itself.
	for _, name := range []string{"rte-field.js", "rte.css", "prosemirror/prosemirror.js"} {
		if _, ok := rteFiles()[name]; !ok {
			t.Errorf("rte.Assets() has no %s", name)
		}
	}
	for name := range rteFiles() {
		want = append(want, rteDir()+"/"+name)
	}
	if !regexp.MustCompile(`^rte/[0-9a-f]{12}$`).MatchString(rteDir()) {
		t.Errorf("rte's directory is %q, want rte/ and 12 hex", rteDir())
	}
	for _, theme := range ui.ThemeNames() {
		want = append(want, hashedNames()["theme-"+theme+".css"], "theme-"+theme+".css")
		for _, locale := range rastrillo.BaseLocales() {
			want = append(want, galleryFiles(theme, locale)...)
			want = append(want, fmt.Sprintf("%s/%s/modal.html", theme, locale))
			for _, demo := range []string{"demo", "demo-dashboard", "demo-requests", "demo-request"} {
				want = append(want, fmt.Sprintf("%s/%s/%s.html", theme, locale, demo))
			}
			for _, shell := range ui.LayoutNames() {
				want = append(want, fmt.Sprintf("%s/%s/shells/%s.html", theme, locale, shell))
			}
			for _, shell := range []string{"sidebar", "console"} {
				want = append(want, fmt.Sprintf("%s/%s/shells/%s-page.html", theme, locale, shell))
			}
			// Every preview file a page's frames name: the shape of the
			// tree includes them, and the count below stays exact.
			for _, page := range galleryFiles(theme, locale) {
				for _, m := range frameSrc.FindAllStringSubmatch(string(files[page]), -1) {
					if name := strings.TrimPrefix(m[1], mountPrefix); isPreviewDoc(string(files[name])) {
						want = append(want, name)
					}
				}
			}
		}
	}
	for _, name := range want {
		if _, ok := files[name]; !ok {
			t.Errorf("missing from the tree: %s", name)
		}
	}
	// The theme half of the path/stylesheet wiring: a page under
	// <theme>/ must link that theme's stylesheet, not another one's.
	// Nothing else notices a swapped variable here — every page would
	// still be a valid document, just painted in the wrong palette.
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for _, path := range galleryFiles(theme, locale) {
				if want := `href="` + assetHref("theme-"+theme+".css") + `"`; !strings.Contains(string(files[path]), want) {
					t.Errorf("%s does not link its own theme (%s)", path, want)
				}
			}
		}
	}
	if len(files) != len(want) {
		t.Errorf("tree has %d files, expected exactly %d", len(files), len(want))
	}
}

// Every stylesheet and script is written twice at the tree root: under
// its content-hashed name, in the framework's own spelling (name.<16
// hex of its sha256>.ext, what rastrillo.Assets serves as immutable),
// and under its plain name, byte for byte the same file. Pages link the
// hashed name and only the hashed name: the static edge that serves the
// tree caches assets, and a page linking a plain name could be paired
// by a deploy with yesterday's cached copy. The plain copies are for
// what is not a page of this tree: a hotlink from the Getting Started
// page's readers, and the website's own checks, which look for
// tokens.css and theme-<theme>.css by name.
func TestEveryAssetIsWrittenHashedAndPlainAndPagesLinkTheHash(t *testing.T) {
	files := render(t)
	hashed := regexp.MustCompile(`^([a-z-]+)\.([0-9a-f]{16})\.(css|js|svg)$`)
	hashes, plains := 0, 0
	for name, body := range files {
		if strings.Contains(name, "/") || name == "index.html" {
			continue
		}
		m := hashed.FindStringSubmatch(name)
		if m == nil {
			if _, ok := galleryAssets()[name]; !ok {
				t.Errorf("%s is at the tree root and is neither an asset's plain name nor a hashed one", name)
			}
			plains++
			continue
		}
		hashes++
		sum := sha256.Sum256(body)
		if want := hex.EncodeToString(sum[:])[:16]; m[2] != want {
			t.Errorf("%s carries hash %s and its bytes hash to %s: a cached copy of the old file would be served for the new one", name, m[2], want)
		}
		plain, ok := files[m[1]+"."+m[3]]
		if !ok {
			t.Errorf("%s has no plain copy %s.%s for a hotlink or the site's checks", name, m[1], m[3])
		} else if !bytes.Equal(plain, body) {
			t.Errorf("%s.%s is not byte-identical to %s: a hotlink would get different bytes from the page", m[1], m[3], name)
		}
	}
	if want := len(galleryAssets()); hashes != want || plains != want {
		t.Errorf("%d hashed and %d plain assets at the tree root, the tree ships %d of each", hashes, plains, want)
	}
	// The pages link the hashed names, never a plain one: every href or
	// src under the mount that ends .css, .js or .svg.
	ref := regexp.MustCompile(`(?:href|src)="` + regexp.QuoteMeta(mountPrefix) + `([^"/]+\.(?:css|js|svg))"`)
	links := 0
	for name, body := range files {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		for _, m := range ref.FindAllStringSubmatch(string(body), -1) {
			links++
			if _, ok := files[m[1]]; !ok || !hashed.MatchString(m[1]) {
				t.Errorf("%s links %s, which is not a hashed asset in the tree", name, m[1])
			}
		}
	}
	if links < len(files)/2 {
		t.Errorf("only %d asset links across %d files; the matcher is not reading the pages", links, len(files))
	}
}

// The root index is the default theme's English page, byte for byte. It
// used to be a second render at a shallower depth whose every path came
// out different, and this gate blanked the hrefs to compare the rest;
// with absolute paths there is no difference left to allow for, so the
// gate asserts the stronger thing directly.
func TestRootIndexIsTheDefaultThemeInEnglishAtTheTreeRoot(t *testing.T) {
	files := render(t)
	nestedPath := RootTheme() + "/en/index.html"
	root, nested := string(files["index.html"]), string(files[nestedPath])
	if root == "" || nested == "" {
		t.Fatalf("root or %s index missing", nestedPath)
	}
	if !strings.Contains(root, `href="`+assetHref("tokens.css")+`"`) {
		t.Errorf("root index does not link %s", assetHref("tokens.css"))
	}
	if root != nested {
		t.Errorf("the root index is not byte-identical to %s", nestedPath)
	}
	// No page in the tree may climb with a relative path, wherever it
	// sits: that is the whole of the bug this shape fixes.
	for name, body := range files {
		if strings.HasSuffix(name, ".html") && strings.Contains(string(body), `="../`) {
			t.Errorf("%s carries a relative up-path", name)
		}
	}
}

// Both enhanced controls are in the gallery: the filterable select and
// the natural-language date combobox both boot from the JavaScript the
// tree ships, so the pages have to give them something to boot on.
//
// Read over the union of the component pages rather than one of them.
// The select lives on the form page and the three date hooks on the
// date and time page, and which page a partial sits on is samples.go's
// business, not this gate's.
func TestEnhancedControlsAreOnTheComponentPages(t *testing.T) {
	files := render(t)
	// Read out of the preview documents, which is where every sample
	// lives. Booting is the point of the assertion, so it is not enough
	// that the attribute is somewhere in the file: the document
	// carrying it has to be the one that loads the script that looks
	// for it.
	var frames []string
	for _, pk := range componentPages() {
		for _, fd := range frameDocs(t, files, galleryPage(t, files, RootTheme(), "en", pk.Kind)) {
			frames = append(frames, fd.Doc)
		}
	}
	if len(frames) == 0 {
		t.Fatal("no preview documents on the component pages at all")
	}
	for _, c := range []struct{ hook, script, tag string }{
		{"data-rst-select", "select.js", `<script defer src="` + assetHref("select.js") + `">`},
		{"data-rst-date", "datetime.js", `<script defer src="` + assetHref("datetime.js") + `">`},
		{"data-rst-time", "datetime.js", `<script defer src="` + assetHref("datetime.js") + `">`},
		{"data-rst-range", "datetime.js", `<script defer src="` + assetHref("datetime.js") + `">`},
		{"rst-btn", "light.js", `<script defer src="` + assetHref("light.js") + `">`},
		// A module, and only as one: a classic script cannot import,
		// so the editor would never mount. Its stylesheet with it, or
		// the toolbar it reveals is a row of unstyled buttons.
		{"data-rst-rte", "rte-field.js", `<script type="module" src="` + mountPrefix + rteDir() + `/rte-field.js">`},
		{"data-rst-rte", "rte.css", `<link rel="stylesheet" href="` + mountPrefix + rteDir() + `/rte.css">`},
	} {
		var found bool
		for _, doc := range frames {
			if !strings.Contains(doc, c.hook) {
				continue
			}
			found = true
			if !strings.Contains(doc, c.tag) {
				t.Errorf("a preview carries %s and does not load %s as %s — the enhancement has nothing to boot from", c.hook, c.script, c.tag)
			}
		}
		if !found {
			t.Errorf("no %s anywhere on the component pages — the enhancement has nothing to boot on", c.hook)
		}
	}
	var optgroup bool
	for _, doc := range frames {
		optgroup = optgroup || strings.Contains(doc, "<optgroup")
	}
	if !optgroup {
		t.Error("no hand-written optgroup'd select on the component pages")
	}
}

// ── The preview widget ───────────────────────────────────────────────

// widgetOpen matches the opening tag of a preview widget in either
// width class, or a grouped row. The optional modifier is spelled out
// rather than matched loosely, because `<div class="ds-view` alone also
// matches the ds-view__stage and ds-view__box divs inside every widget
// and would cut each one into four.
var widgetOpen = regexp.MustCompile(`<div class="ds-view(?: ds-view--(?:page|rows))?" style=`)

// widgetsOf cuts a page into its preview widgets: everything from one
// widget's opening tag up to the next one (or to the end).
// tabClass reads a widget's tabs in order, by their modifier letter.
var tabClass = regexp.MustCompile(`class="ds-view__tab ds-view__tab--([a-z])"`)

// panelOf is one of a widget's source panels, "h" for HTML or "t" for
// Template, or "" when the widget has none.
func panelOf(widget, tab string) string {
	return regexp.MustCompile(`(?s)<div class="ds-view__code ds-view__code--` + tab + `">.*?</div>`).FindString(widget)
}

func widgetsOf(page string) []string {
	parts := widgetOpen.Split(page, -1)
	if len(parts) < 2 {
		return nil
	}
	return parts[1:]
}

// Every example is shown up to four ways behind one control, and the
// control is the browser's own: radios sharing a name, NONE of them
// checked, and :has() switching the panels. Nothing here runs.
//
// The tabs are Desktop, Mobile, HTML and Template, in that order, and
// a widget only offers what it has: a framed page of the tree has no
// source to copy, a sample with no template call has no Template tab,
// and a screen whose source is the call alone has no HTML tab. An
// empty tab is a click that shows a blank panel.
//
// The unchecked start is the load-bearing part and it is asserted, not
// assumed. A radio that ships checked is indistinguishable in CSS from
// one the reader chose, so a widget that opens on a checked Desktop can
// never let a phone open on the Mobile rendering without taking the
// Desktop rendering away from the reader for good. gallery.css picks
// the opening view from the width instead, and lights the tab that
// matches — TestThePreviewWidgetIsUsableOnAPhone drives both halves in
// a real engine, at 390px, with scripts off.
//
// The rest of the gate is worth more than it looks. A widget with two
// checked radios, or with a name shared across two examples, renders
// perfectly and behaves wrongly — picking Mobile in one example would
// silently deselect the tab in another — and neither shows up in a
// screenshot.
func TestEveryExampleIsFramedDesktopMobileHTMLAndTemplate(t *testing.T) {
	files := render(t)
	var total, pageWidth int
	for _, name := range galleryFiles(RootTheme(), "en") {
		page := string(files[name])
		widgets := widgetsOf(page)
		// One widget per sample state, and one per shell section — the
		// only example on the tree whose frame is a page of the tree
		// rather than a document written for it. Counted off the page's
		// own markup rather than off a per-page-kind table, so a page
		// that grows examples is covered without an entry here.
		// The examples whose frame is a page of this tree rather than a
		// document written for it: the three shell demos, and the demo
		// application on the Overview. Neither kind offers HTML or Template —
		// a shell's source is a Go template, and an application is not
		// a snippet to paste.
		framedPages := strings.Count(page, `<section class="ds-shell"`) + strings.Count(page, `<section class="ds-demo"`)
		if n := strings.Count(page, `<div class="ds-sample">`) + framedPages; n != len(widgets) {
			t.Errorf("%s: %d preview widgets for %d examples", name, len(widgets), n)
		}
		pageWidth += strings.Count(page, `ds-view--page`)
		total += len(widgets)
		groups := map[string]bool{}
		var withSource, withCall int
		for i, w := range widgets {
			radios := regexp.MustCompile(`<input type="radio" name="([^"]*)"( checked)?>`).FindAllStringSubmatch(w, -1)
			if len(radios) < 2 || len(radios) > 4 {
				t.Errorf("%s widget %d has %d tabs, want 2 (a framed page) to 4 (with its HTML and its template call)", name, i, len(radios))
				continue
			}
			var checked int
			for _, r := range radios {
				if r[1] != radios[0][1] {
					t.Errorf("%s widget %d: tabs in one widget carry two names (%q, %q), so they are not one group", name, i, radios[0][1], r[1])
				}
				if r[2] != "" {
					checked++
				}
			}
			if checked != 0 {
				t.Errorf("%s widget %d: %d tabs start checked; none may, or the stylesheet cannot tell a reader's choice from the markup's default and the opening view can no longer follow the reader's width", name, i, checked)
			}
			if !strings.Contains(w, `class="ds-view__tab ds-view__tab--d"`) {
				t.Errorf("%s widget %d: the Desktop label carries no ds-view__tab--d, so no rule can say the reader chose Desktop", name, i)
			}
			if groups[radios[0][1]] {
				t.Errorf("%s widget %d: the radio name %q is already used by another widget on this page; choosing a tab in one would clear the other", name, i, radios[0][1])
			}
			groups[radios[0][1]] = true
			if n := strings.Count(w, "<iframe"); n != 1 {
				t.Errorf("%s widget %d frames %d documents, want 1", name, i, n)
			}
			var order string
			for _, m := range tabClass.FindAllStringSubmatch(w, -1) {
				order += m[1]
			}
			if len(order) != len(radios) {
				t.Errorf("%s widget %d: %d radios but %d tab labels", name, i, len(radios), len(order))
			}
			html, tpl := panelOf(w, "h"), panelOf(w, "t")
			if strings.Contains(order, "h") != (html != "") || strings.Contains(order, "t") != (tpl != "") {
				t.Errorf("%s widget %d: tabs %q but HTML panel %v and Template panel %v; a tab with no panel shows nothing, a panel with no tab is unreachable", name, i, order, html != "", tpl != "")
				continue
			}
			calls := strings.Count(tpl, `<code><ds-x>{{</ds-x><ds-x>`)
			switch order {
			case "dm":
				// A framed page of the tree: nothing to copy.
			case "dmh":
				withSource++
				if n := strings.Count(html, `<pre class="ds-src`); n != 1 {
					t.Errorf("%s widget %d: %d HTML blocks and no call; markup with no call is one block", name, i, n)
				}
			case "dmt":
				// A sign-in screen: its source is the calls an app writes,
				// and the markup is the module's to produce.
				withSource++
				if calls == 0 {
					t.Errorf("%s widget %d offers only a Template tab with no call in it", name, i)
				}
			case "dmht":
				withSource++
				// A partial sample's call beside its rendering; a grouped
				// row's calls and renderings, one of each per state.
				withCall += strings.Count(tpl, `<code><ds-x>{{</ds-x><ds-x>template</ds-x>`)
				if pres := strings.Count(html, `<pre class="ds-src`); calls == 0 || pres != calls {
					t.Errorf("%s widget %d: %d calls and %d renderings; each call has its rendering in the HTML panel", name, i, calls, pres)
				}
			default:
				t.Errorf("%s widget %d: tabs %q; want Desktop, Mobile, then HTML before Template, each only where it has something to show", name, i, order)
			}
		}
		if want := len(widgets) - framedPages; withSource != want {
			t.Errorf("%s: %d widgets show source, want %d (all but the framed pages)", name, withSource, want)
		}
		// One call per partial sample that is not hand-written, and none
		// anywhere else: the families say how many each page owes.
		wantCalls := 0
		for _, fam := range families() {
			if strings.HasSuffix(name, "/"+fam.Key+".html") {
				for _, doc := range fam.Partials {
					for _, s := range doc.States {
						if s.Raw == "" {
							wantCalls++
						}
					}
				}
			}
		}
		if withCall != wantCalls {
			t.Errorf("%s: %d template calls in the Template panels, want %d (every partial sample with data)", name, withCall, wantCalls)
		}

	}
	// The width class, counted off the render and held against the set
	// ui itself defines. pageFrame() sorts by anchor-id prefix, which
	// is what lets a fifth shell arrive with no edit and is also the
	// thing that can go quietly wrong — a rename in ui.LayoutNames() or
	// ui.Styleguide() that stops matching leaves a 1200px page frame
	// squeezed into a 900px box, which renders and reads perfectly.
	// Derived here from the same two sources rather than written down,
	// so the arithmetic moves with them.
	wantPageWidth := len(ui.LayoutNames()) + 2 // the shell demos, plus the demo application and the modal
	for name := range ui.Styleguide() {
		if strings.HasPrefix(name, "shell-") {
			wantPageWidth++
		}
	}
	if pageWidth != wantPageWidth {
		t.Errorf("%d widgets take the page width class across the English tree, want %d — every shell demo, every shell idiom, the modal and the demo application, and nothing else", pageWidth, wantPageWidth)
	}

	// The mechanism, asserted where it lives — which is gallery.css,
	// once, since the stylesheet stopped being inlined into all 397
	// pages. Without these four rules the tabs are three radios that
	// change nothing. TestEveryGalleryPageLinksTheStylesheet is the
	// other half of the claim: these rules reach the pages because
	// every page that frames an example loads this file.
	css := string(GalleryCSS())
	for _, rule := range []string{
		`.ds-view:has(.ds-view__tab--m input:checked) .ds-view__box`,
		`.ds-view:has(.ds-view__tab--h input:checked) .ds-view__stage, .ds-view:has(.ds-view__tab--t input:checked) .ds-view__stage { display: none; }`,
		`.ds-view:has(.ds-view__tab--h input:checked) .ds-view__code--h, .ds-view:has(.ds-view__tab--t input:checked) .ds-view__code--t { display: block; }`,
		`.ds-view__box { --ds-k: clamp(var(--ds-kmin), tan(atan2(100cqw, var(--ds-w))), 1); }`,
		// The opening view follows the STAGE's width, and the
		// highlight follows it by the same two queries. Without these
		// four the widget opens on nothing chosen and nothing lit.
		// A container query and not a media query, because the rail
		// makes the viewport non-monotone in the stage's width — see
		// TestThePreviewDefaultIsMonotoneInStageWidth, which fails on
		// a media rule and passes on this one.
		`container-name: ds-view; container-type: inline-size;`,
		// One pair per width class, because the threshold is
		// --ds-wd × --ds-kmin and a query condition cannot name a
		// custom property. 900 × 0.72 = 648px = 40.5rem for a
		// component, 1200 × 0.72 = 864px = 54rem for a page frame;
		// TestThePreviewDefaultIsMonotoneInStageWidth measures both
		// identities in an engine rather than trusting this arithmetic.
		`@container ds-view (min-width: 40.5rem) { .ds-view:not(.ds-view--page):not(:has(input:checked)) .ds-view__tab--d {`,
		`.ds-view:not(.ds-view--page):not(:has(input:checked)) .ds-view__tab--m {`,
		`.ds-view:not(.ds-view--page):not(:has(.ds-view__tab--d input:checked)) .ds-view__box { --ds-h: var(--ds-hm); --ds-w: var(--ds-wm); }`,
		`@container ds-view (min-width: 54rem) { .ds-view--page:not(:has(input:checked)) .ds-view__tab--d {`,
		`.ds-view--page:not(:has(input:checked)) .ds-view__tab--m {`,
		`.ds-view--page:not(:has(.ds-view__tab--d input:checked)) .ds-view__box { --ds-h: var(--ds-hm); --ds-w: var(--ds-wm); }`,
		// Mobile is the stage's width up to 390px, so on a phone it is
		// the phone's page at 1:1 and never scaled.
		`.ds-view { --ds-wm: min(390px, 100cqw); }`,
		// Anchored at the inline start: a right-to-left box can only
		// scroll leftward, so a frame hanging off its right edge was
		// unreachable.
		`[dir="rtl"] .ds-view__frame { transform-origin: top right; }`,
		// The two widths themselves. Without the second declaration
		// every example is a component and the shells lose their
		// window; without the first every example is 1200px again and
		// the whole gallery is back to four-fifths size.
		`.ds-view { --ds-wd: 900px; --ds-w: var(--ds-wd);`,
		`.ds-view--page { --ds-wd: 1200px; }`,
		// The scale floor, which is what buys legibility, and the
		// panning that makes a clamped scale usable rather than
		// cropped. On the box itself, not on the state that made it
		// necessary: the mobile rendering clamps too, and scoping the
		// scroller to the chosen-Desktop rule cropped 42px of the
		// OPENING view at a 320px window.
		`overflow: hidden; overflow-x: auto; overscroll-behavior-x: contain;`,
		// A classic scrollbar comes out of the box's content, and a
		// 52px box cannot spare 15px of it. Measured: thin is 10px,
		// which the slack in previewHeights covers.
		`scrollbar-width: thin;`,
		// The collapse guard, and the reason it is a declaration of
		// its own: block-size carries --ds-k and dies with it. It
		// buys no legibility and is not claimed to.
		`min-block-size: calc(var(--ds-h) * var(--ds-kmin));`,
		// The engine with :has() and no container queries gets a lit
		// tab that matches the rendering it will be showing.
		`@supports not (container-type: inline-size) { .ds-view:not(:has(input:checked)) .ds-view__tab--d {`,
	} {
		if !strings.Contains(css, rule) {
			t.Errorf("gallery.css carries no rule %q — the tabs would switch nothing", rule)
		}
	}
	// Asserted rather than assumed: a split that quietly stopped
	// rendering a section would leave the per-page arithmetic above
	// agreeing with itself on an empty page.
	if total < 100 {
		t.Errorf("the whole gallery frames %d examples; it has well over a hundred to frame", total)
	}
	t.Logf("%d preview widgets across %d pages", total, len(galleryFiles(RootTheme(), "en")))

	// And nothing scripted, anywhere in the tree: an inline handler
	// here would be a widget that stops working with scripts off.
	for name, body := range files {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		for _, on := range []string{" onclick=", " onchange=", " oninput=", " onload=", " onsubmit="} {
			if strings.Contains(string(body), on) {
				t.Errorf("%s carries an inline%shandler", name, on)
			}
		}
	}
}

// A sample's links go nowhere and its forms go into a sink, so nothing
// a reader clicks in a preview can navigate the frame away from the
// example they were looking at — and busy.js's busy rule skips a
// form whose target is not _self, so nothing spins on its way nowhere
// either. The source beside it keeps the real routes.
func TestSampleLinksAndFormsAreDeadInThePreviews(t *testing.T) {
	files := render(t)
	// Every preview document in the directory, not one page's: the
	// samples are spread over the five component pages, primitives.html
	// and shells.html since the split, and a sweep over one of them
	// would leave the rest unchecked.
	var docs []string
	for _, name := range galleryFiles(RootTheme(), "en") {
		for _, fd := range frameDocs(t, files, string(files[name])) {
			if isPreviewDoc(fd.Doc) {
				docs = append(docs, fd.Doc)
			}
		}
	}
	if len(docs) == 0 {
		t.Fatal("no preview documents anywhere in the gallery")
	}
	// The link half. TestEveryPageIsAWholeLocalisedDocument holds the
	// whole tree to this, preview files included, and would fail first —
	// but a gate named for links that did not look at one is a gate
	// that can be quietly narrowed to nothing, so it looks.
	var links int
	for i, doc := range docs {
		for _, m := range anchorHref.FindAllStringSubmatch(doc, -1) {
			links++
			// "#" is what a dead route becomes; a fragment that names
			// something — the shell samples' own skip link, #main —
			// is a link inside the sample and stays one.
			if href := m[1]; !strings.HasPrefix(href, "#") && !strings.HasPrefix(href, mountPrefix) {
				t.Errorf("preview %d still links %q; a sample route is rewritten to \"#\" so following it cannot 404", i, href)
			}
		}
	}
	if links == 0 {
		t.Fatal("no links in any preview document — the samples have no link in them at all, and this half is checking nothing")
	}

	var forms, sinks int
	for i, doc := range docs {
		n := strings.Count(doc, "<form")
		if n == 0 {
			if strings.Contains(doc, `name="ds-void"`) {
				t.Errorf("preview %d carries a sink frame and no form to aim at it", i)
			}
			continue
		}
		forms += n
		if got := strings.Count(doc, `<form target="ds-void"`); got != n {
			t.Errorf("preview %d: %d of %d forms are aimed at the sink; the rest would navigate the frame away", i, got, n)
		}
		if strings.Count(doc, `<iframe name="ds-void" hidden>`) != 1 {
			t.Errorf("preview %d aims its forms at a sink that is not in the document", i)
			continue
		}
		sinks++
	}
	if forms == 0 || sinks == 0 {
		t.Fatalf("%d forms in %d preview documents with a sink — the sample set has no form in it at all, and this gate is checking nothing", forms, sinks)
	}
	// The other half: the HTML tab is NOT deadened. A gallery that had
	// quietly rewritten the routes a reader copies would be teaching
	// the wrong markup.
	// list-row-action's edit link, on whichever component page its
	// family is: the page is samples.go's business, the route is this
	// gate's.
	var kept bool
	for _, pk := range componentPages() {
		for _, text := range sourceTexts(galleryPage(t, files, RootTheme(), "en", pk.Kind)) {
			kept = kept || strings.Contains(text, `href="/posts/1/edit"`)
		}
	}
	if !kept {
		t.Error("no sample source on any component page keeps a real route — the HTML tab has been deadened with the preview")
	}
}

// Every link the renderer owns that leaves this page opens in a new
// tab: the demo pages in the rail, the two shell chrome idioms' links,
// the modal's, and the button under each shell demo. A reader is a
// long way down a long page with a filter they typed into the rail;
// losing that to look at a demo is a poor trade.
//
// The switchers are deliberately NOT in this set. Choosing a theme or
// a language is not a detour, it is the same page again, and it
// belongs in the tab you are reading.
func TestEveryDemoLinkOpensInANewTab(t *testing.T) {
	files := render(t)
	away := regexp.MustCompile(`<a[^>]*\shref="([^"]*)"[^>]*>`)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			demos := map[string]bool{modalHref(mountPath, theme, locale): true, demoHref(mountPath, theme, locale): true}
			for _, shell := range ui.LayoutNames() {
				demos[shellHref(mountPath, theme, locale, shell)] = true
			}
			seen := map[string]int{}
			for _, name := range galleryFiles(theme, locale) {
				for _, m := range away.FindAllStringSubmatch(string(files[name]), -1) {
					if !demos[m[1]] {
						continue
					}
					seen[m[1]]++
					if !strings.Contains(m[0], `target="_blank"`) || !strings.Contains(m[0], `rel="noopener"`) {
						t.Errorf("%s: %s does not open in a new tab", name, m[0])
					}
				}
			}
			// The rail carries one link to each of them on all five
			// pages, so nothing in the directory can link a demo
			// without opening it in a tab, and nothing can drop one.
			for href := range demos {
				if want := len(pageKinds()); seen[href] < want {
					t.Errorf("%s/%s: %s is linked %d times, want at least %d (the rail, on every page)", theme, locale, href, seen[href], want)
				}
			}
		}
	}
}

// ── The gallery's own words ──────────────────────────────────────────

// nonEnglish is the eleven locales prose.go has to carry a translation
// for. en is the twelfth and is the key itself, so it is not in the
// table — see prose.go's header.
func nonEnglish() []string {
	out := make([]string, 0, len(rastrillo.BaseLocales())-1)
	for _, code := range rastrillo.BaseLocales() {
		if code != "en" {
			out = append(out, code)
		}
	}
	return out
}

// placeholderNames pulls the {name} placeholders out of a string.
var placeholderNames = regexp.MustCompile(`\{([a-z]+)\}`)

// proseKeysRendered is every prose key one full Render actually asks
// for. Read off the renderer rather than off a list beside prose.go: a
// list would go stale the first time a sample gained a note, and this
// cannot.
func proseKeysRendered(t *testing.T) []string {
	t.Helper()
	asked := map[string]bool{}
	stop := setProseTrace(func(en string) { asked[en] = true })
	defer stop()
	if _, err := Render(mountPath); err != nil {
		t.Fatalf("Render: %v", err)
	}
	keys := make([]string, 0, len(asked))
	for k := range asked {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		t.Fatal("the renderer asked for no prose at all — the tracer is not wired up")
	}
	return keys
}

// Every string the page says in its own voice exists in all twelve
// shipped locales, non-empty, with its placeholders intact — the same
// promise TestBaseCatalogsShareOneKeySet makes for the framework's own
// catalog, made for the gallery's own words.
//
// The key set is the one a real Render asks for, so a sample added to
// samples.go with an English note fails here on the day it lands, not
// on the day somebody notices the Japanese page still reading English.
// The gate runs the other way too: an entry nothing renders is a
// translation of a sentence the page no longer says, and it goes.
func TestEveryProseKeyIsTranslated(t *testing.T) {
	keys := proseKeysRendered(t)
	shipped := map[string]bool{}
	for _, code := range rastrillo.BaseLocales() {
		shipped[code] = true
	}

	for _, key := range keys {
		row, ok := prose[key]
		if !ok {
			t.Errorf("prose.go has no entry for %q — every string the page says has to be translated", key)
			continue
		}
		for _, locale := range rastrillo.BaseLocales() {
			if strings.TrimSpace(proseIn(locale, key)) == "" {
				t.Errorf("%s renders empty for %q", locale, key)
			}
		}
		for _, locale := range nonEnglish() {
			if strings.TrimSpace(row[locale]) == "" {
				t.Errorf("prose.go: %q has no %s translation", key, locale)
			}
		}
		for code := range row {
			if !shipped[code] {
				t.Errorf("prose.go: %q carries %q, which is not a shipped locale", key, code)
			}
			if code == "en" {
				t.Errorf("prose.go: %q carries an en value; en is the key", key)
			}
		}
		// A placeholder that a translator dropped or misspelled is the
		// one kind of damage the page cannot show honestly: interpolate
		// leaves an unmatched {name} on the page, and a missing one
		// silently deletes the value the sentence was built around.
		for _, m := range placeholderNames.FindAllStringSubmatch(key, -1) {
			for _, locale := range nonEnglish() {
				if !strings.Contains(row[locale], m[0]) {
					t.Errorf("prose.go: the %s translation of %q lost the %s placeholder", locale, key, m[0])
				}
			}
		}
	}

	rendered := map[string]bool{}
	for _, k := range keys {
		rendered[k] = true
	}
	stale := make([]string, 0)
	for k := range prose {
		if !rendered[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	for _, k := range stale {
		t.Errorf("prose.go carries %q, which nothing on the page renders any more", k)
	}
	t.Logf("%d prose keys × %d locales", len(keys), len(rastrillo.BaseLocales()))
}

// proseLeakFloor is the length above which an English prose string is a
// sentence and below which it is a word. Only the sentences are swept
// for; today that is 156 of the 207 keys, and the other 51 — "Theme",
// "Tokens", "Sections", "Shells", "Required", "Type scale", "Pick one",
// every switcher label and every one-word state — are not swept for at
// all. Those three numbers are len([]rune(key)) >= proseLeakFloor over
// proseKeysRendered, which is the same arithmetic the sweep below does:
// count them again rather than believe this sentence, because they move
// every time the page gains or loses a line of prose.
//
// That is a smaller hole than it sounds, because a short label is the
// PARITY gate's job, not this one's. TestEveryProseKeyIsTranslated
// walks every key in all twelve locales, so a switcher label with no
// Japanese translation fails the build there. What the floor gives up
// is only the second, belt-and-braces proof that the translation
// reached the page — for the strings where that proof cannot be had.
//
// It cannot be had because a bare English word occurs on a translated
// page for reasons that are nothing to do with a missing translation.
// "Display" is inside the count line's "Displaying"; "On" is inside
// half the words on the page; and a short word is often its own
// translation, which a sentence never is: Beta in Spanish, Madrid in
// every language that has it, Total in Spanish and Portuguese, which
// was a sentence-length key once and had to be reworded to pass.
// Twelve characters is the shortest key that is a phrase; below it,
// matching a bare word proves nothing either way. Set the floor to 0
// and the sweep names the collisions.
const proseLeakFloor = 12

// escapedSource strips the <pre class="ds-src"> blocks out of a page:
// the HTML and Template tabs, whose markup is shown as escaped,
// highlighted text. A sample's own id="…" is in there as text, split
// into tokens wherever the highlighter chose, and is not an element of
// the page.
func escapedSource(page string) string {
	for {
		i := strings.Index(page, `<pre class="ds-src`)
		if i < 0 {
			return page
		}
		j := strings.Index(page[i:], "</pre>")
		if j < 0 {
			return page[:i]
		}
		page = page[:i] + page[i+j+len("</pre>"):]
	}
}

// proseSentinels are three English strings that must be on the English
// page and must not be on any other. They are named here, rather than
// left to the sweep below, because a sweep can be weakened by accident
// — drop a key from prose.go and it stops being checked — and these
// three cannot be: the gate asserts they are present in English first.
var proseSentinels = []string{
	"Buttons come in four variants and three sizes, and a link can look like one.",
	"Each example is live, but its links go nowhere.",
	"Screens stack vertically",
}

// No English the page says in its own voice reaches a translated page.
// This is the gate the whole of prose.go exists to pass, and it is
// strong precisely because prose.go's keys ARE the English: every
// sentence the renderer can emit is a sentinel, not just the three
// named above.
//
// Sample content is held to it too: its words are prose keys
// (localise.go), so a sample sentence left in English is caught here
// like any other. The stand-ins are not keys and are not swept: a
// person is called Grace Hopper on every page.
func TestNoEnglishProseReachesATranslatedPage(t *testing.T) {
	files := render(t)
	keys := proseKeysRendered(t)
	// Every English page of the root theme, joined: the three
	// sentinels are on three different pages since the split — the
	// Buttons blurb under UI primitives, the live-examples sentence
	// on the pages that frame samples, and the list-grid rule under UI
	// primitives — and the point of a sentinel is that it is somewhere
	// in English, not that it is on one named file.
	var en string
	for _, name := range galleryFiles(RootTheme(), "en") {
		if files[name] == nil {
			t.Fatalf("no %s in the tree", name)
		}
		en += string(files[name])
	}
	for _, s := range proseSentinels {
		if !strings.Contains(en, s) {
			t.Errorf("sentinel %q is not on the English page — it has been reworded, and this gate has been checking nothing", s)
		}
	}

	// Every page in a language that is not English, not just the
	// galleries: the modal demo and the three shell demos are 144 of
	// the tree's 181 documents, and they say prose of their own. A
	// sweep over the index pages alone let a brand-new English sentence
	// in modalTemplate through every gate in this file.
	names := make([]string, 0, len(files))
	for name := range files {
		if strings.HasSuffix(name, ".html") && localeOfPath(name) != "en" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	// Asserted, not assumed: a refactor that quietly narrowed what this
	// loop walks would leave the gate passing over fewer pages, which
	// is the failure mode it was once extended to fix. Per theme, per
	// non-English locale: one page per kind, a modal demo, the demo
	// application's four documents (1 + 3: the 2 counts the modal and
	// the demo's index), one page per shell and the content pages of
	// the two shells with an index.
	// The preview files are documents in every language too: one per
	// preview frame on the English root theme's pages, in every theme
	// and translated locale.
	var perDir int
	for _, page := range galleryFiles(RootTheme(), "en") {
		for _, m := range frameSrc.FindAllStringSubmatch(string(files[page]), -1) {
			if isPreviewDoc(string(files[strings.TrimPrefix(m[1], mountPrefix)])) {
				perDir++
			}
		}
	}
	if want := len(ui.ThemeNames()) * (len(rastrillo.BaseLocales()) - 1) * (len(pageKinds()) + 2 + 3 + len(ui.LayoutNames()) + 2 + perDir); len(names) != want {
		t.Errorf("sweeping %d translated pages, want %d", len(names), want)
	}

	sentences := make([]string, 0, len(keys))
	for _, key := range keys {
		// A draft's translations are the English, on purpose and for
		// now; TestProseDraftsAreStillDrafts holds that to being true.
		if len([]rune(key)) >= proseLeakFloor && !proseDrafts[key] {
			sentences = append(sentences, key)
		}
	}

	for _, name := range names {
		// The HTML and Template tabs are swept too: a sample's words are
		// translated in its source as in its preview, so English in a
		// copied block is the same leak as English on screen.
		page := string(files[name])
		if page == "" {
			t.Errorf("%s is empty", name)
			continue
		}
		for _, s := range englishLeaks(page, proseSentinels) {
			t.Errorf("%s still says %q", name, s)
		}
		for _, key := range englishLeaks(page, sentences) {
			t.Errorf("%s carries the English %q", name, key)
		}
	}
}

// englishLeaks reports which of keys page carries: as written, or as
// html/template writes it into a page. A key with a quote or an
// apostrophe in it reaches the page as &#34; and &#39;, so a sweep
// for the raw key alone read an English value left in such a
// translation as absent, and parity asks only that the value is not
// empty (Astra, round two). The escaped form comes from html/template
// itself, not from a hand-kept list of characters: HTMLEscapeString
// leaves a plus sign alone and the engine writes &#43;, so the key
// with "section-header + card" in it slipped past the list (round
// three), and the next character the engine escapes and the list does
// not would slip past it the same way.
func englishLeaks(page string, keys []string) []string {
	var out []string
	for _, key := range keys {
		if strings.Contains(page, key) || strings.Contains(page, asRendered(key)) {
			out = append(out, key)
		}
	}
	return out
}

// asRendered is s as html/template writes it as the text of an
// element, which is how every prose key reaches a page.
func asRendered(s string) string {
	var b strings.Builder
	if err := renderedText.Execute(&b, s); err != nil {
		panic(err)
	}
	return b.String()
}

var renderedText = template.Must(template.New("").Parse("{{.}}"))

// leakRegressionKeys are the keys the raw sweep, and then the
// hand-listed escaping, could not see: the two media-grid notes with
// their quotes and apostrophe, and the screens-are-columns rule with
// its plus signs.
func leakRegressionKeys(t *testing.T) []string {
	t.Helper()
	keys := mediaGridNotes(t)
	const plus = "section-header + card"
	for key := range prose {
		if strings.Contains(key, plus) {
			keys = append(keys, key)
		}
	}
	if len(keys) != 3 {
		t.Fatalf("found %d keys for the regression, want the two notes and the one carrying %q", len(keys), plus)
	}
	return keys
}

// mediaGridNotes are the two notes beside the media-grid sample, both
// of which carry a quote or an apostrophe: the keys the sweep could
// not see when it read the raw page.
func mediaGridNotes(t *testing.T) []string {
	t.Helper()
	var notes []string
	for _, fam := range families() {
		for _, doc := range fam.Partials {
			if doc.Name != "media-grid" {
				continue
			}
			for _, st := range doc.States {
				if st.Note != "" {
					notes = append(notes, st.Note)
				}
			}
		}
	}
	if len(notes) != 2 {
		t.Fatalf("media-grid has %d notes, want the two this regression is about", len(notes))
	}
	for _, n := range notes {
		if !strings.ContainsAny(n, `"'`) {
			t.Fatalf("the note %q carries no quote or apostrophe, so it is not the case this regression covers", n)
		}
	}
	return notes
}

// TestTheLeakSweepSeesEscapedPunctuation is the regression for the
// hole above: each key, with its Irish translation put back to the
// English, must be reported on every Irish page of the root theme,
// where it is written with &#34;, &#39; or &#43; and neither the raw
// key nor its HTMLEscapeString form appears.
func TestTheLeakSweepSeesEscapedPunctuation(t *testing.T) {
	for _, key := range leakRegressionKeys(t) {
		if got := englishLeaks("<p>"+asRendered(key)+"</p>", []string{key}); len(got) != 1 {
			t.Errorf("the rendered form of %q is not reported as a leak", key)
		}
		if got := englishLeaks("<p>"+key+"</p>", []string{key}); len(got) != 1 {
			t.Errorf("the raw form of %q is not reported as a leak", key)
		}
		row := prose[key]
		orig := row["ga"]
		row["ga"] = key
		files, err := Render(mountPath)
		row["ga"] = orig
		if err != nil {
			t.Fatalf("Render with %q reverted to English: %v", key, err)
		}
		var ga strings.Builder
		for _, name := range galleryFiles(RootTheme(), "ga") {
			ga.Write(files[name])
		}
		page := ga.String()
		if strings.Contains(page, key) {
			t.Errorf("the raw English of %q is on the Irish pages, so this case does not reach the rendered form", key)
		}
		if strings.Contains(key, "+") && strings.Contains(page, template.HTMLEscapeString(key)) {
			t.Errorf("HTMLEscapeString's form of %q is on the Irish pages, so this case does not prove the plus sign", key)
		}
		if got := englishLeaks(page, []string{key}); len(got) != 1 {
			t.Errorf("with its Irish translation reverted to English, %q is not reported on the Irish pages", key)
		}
	}
}

// ── The chrome ───────────────────────────────────────────────────────

// The three switchers sit in the pinned bar, between the rail and main,
// and each says which of its options is the current one. The scheme
// toggle's server-rendered answer is System, because System is the only
// state a page with no JavaScript can be in.
//
// Walked over every page kind, not just the Overview. That is not
// thoroughness for its own sake: the switchers point at THIS page in
// another theme or another language, and on index.html a switcher that
// had forgotten which page it was on would emit the same URL as one
// that had not. Reading only the Overview is reading the one page where
// the bug is invisible.
func TestTheChromeCarriesTheThreeSwitchers(t *testing.T) {
	files := render(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for _, pk := range pageKinds() {
				name := theme + "/" + locale + "/" + pk.File
				page := string(files[name])
				// The bar is the shell's grid item between the rail and
				// main, outside main, so it is the page's one banner and
				// the skip link skips it with the rail.
				at := strings.Index(page, `<header class="ds-top">`)
				if at < 0 || !strings.Contains(page[:at], "</aside>") {
					t.Errorf("%s: no bar after the rail", name)
					continue
				}
				bar, rest, ok := strings.Cut(page[at:], "</header>")
				if !ok {
					t.Errorf("%s: the bar never closes", name)
					continue
				}
				if !strings.HasPrefix(strings.TrimSpace(rest), `<main rst-shell-main id="main">`) {
					t.Errorf("%s: main does not follow the bar", name)
				}
				if _, m, _ := strings.Cut(rest, `<main rst-shell-main id="main">`); !strings.HasPrefix(strings.TrimSpace(m), `<div rst-page>`) {
					t.Errorf("%s: main does not open with the content column", name)
				}
				if want := `<a class="ds-top__brand" href="` + indexHref(mountPath, theme, locale) + `">`; !strings.Contains(bar, want) {
					t.Errorf("%s: the bar's brand does not link the Overview", name)
				}
				// The link count reads the controls, not the bar: the
				// brand is an in-tree link too.
				_, chrome, ok := strings.Cut(bar, `<div class="ds-top__controls">`)
				if !ok {
					t.Errorf("%s: the bar has no controls", name)
					continue
				}
				// The theme switcher: one link per theme, exactly one current.
				if n := strings.Count(chrome, `aria-current="page"`); n != 1 {
					t.Errorf("%s: %d themes marked current, want 1", name, n)
				}
				// The language switcher: one link per locale, exactly one current.
				if n := strings.Count(chrome, `aria-current="true"`); n != 1 {
					t.Errorf("%s: %d locales marked current, want 1", name, n)
				}
				if n := strings.Count(chrome, `<a href="`+mountPrefix); n != len(ui.ThemeNames())+len(rastrillo.BaseLocales()) {
					t.Errorf("%s: the chrome has %d in-tree links, want one per theme and one per locale", name, n)
				}
				// The scheme toggle: three buttons, System pressed.
				for _, value := range []string{"system", "light", "dark"} {
					if !strings.Contains(chrome, `data-ds-scheme="`+value+`"`) {
						t.Errorf("%s: the scheme toggle has no %s button", name, value)
					}
				}
				if n := strings.Count(chrome, `aria-pressed="true"`); n != 1 {
					t.Errorf("%s: %d scheme buttons pressed, want exactly 1 (System)", name, n)
				}
				if n := strings.Count(chrome, `aria-pressed="false"`); n != 2 {
					t.Errorf("%s: %d scheme buttons unpressed, want 2", name, n)
				}
				if !strings.Contains(chrome, `data-ds-scheme="system" aria-pressed="true"`) {
					t.Errorf("%s: System is not the pressed scheme with no JavaScript", name)
				}
				// Every one of the three is named, in this page's language.
				for _, label := range []string{
					proseIn(locale, "Theme"),
					proseIn(locale, "Colour scheme"),
				} {
					if !strings.Contains(chrome, `aria-label="`+template.HTMLEscapeString(label)+`"`) {
						t.Errorf("%s: the chrome has no group labelled %q", name, label)
					}
				}
				// Both switchers keep the reader on the page they are
				// reading: choosing another theme from form.html
				// lands on that theme's form.html, not back at the
				// Overview. Asserted per page kind, because index.html is
				// the one page where doing this right and doing it wrong
				// produce the same URL — every switcher href there ends in
				// index.html either way, so a gate that only read the
				// Overview could not see the difference at all.
				for _, m := range anchorHref.FindAllStringSubmatch(chrome, -1) {
					if !strings.HasSuffix(m[1], "/"+pk.File) {
						t.Errorf("%s: the chrome links %q, which is not this page in another theme or language", name, m[1])
					}
				}
			}
		}
	}
}

// dsClass finds a page using the gallery's own vocabulary: any element
// whose class list carries a ds- name. Escaped source cannot trip it —
// html/template writes a sample's quotes as &#34;, so class="…" occurs
// only where a browser would actually apply the rule — and neither can
// a preview document: it is a file of its own, not embedded in this
// page's bytes at all.
var dsClass = regexp.MustCompile(`class="[^"]*\bds-`)

// Every page that wears the gallery's own classes links the gallery's
// own stylesheet, and the stylesheet is in the tree.
//
// This is a gate the inline <style> did not need and the asset does.
// The chrome, the rail, the swatch grid and the preview widget are all
// ds- classes with nothing but gallery.css behind them: a page that
// links tokens.css and the theme and misses this one is a valid,
// green, entirely unstyled document — no rail, no frames, and the
// scheme toggle painted display:none forever, because the rule that
// reveals it lives here too.
//
// That is not hypothetical. rastrillo.org served /design-system exactly
// like that once, when relative asset paths resolved against a
// different base at the slash-less URL, and every other gate in this
// file passed while it did.
//
// Written as "a page using the vocabulary loads it" rather than as a
// list of page names, so a sixth page kind, a new demo or a shell that
// grows a ds- class is covered on the day it lands. The floor under it
// is the count: the ds- pages are most of the tree, so a matcher that
// stopped matching would show up as a number far too small rather than
// as a green run.
func TestEveryGalleryPageLinksTheStylesheet(t *testing.T) {
	files := render(t)
	const asset = "gallery.css"
	served, ok := files[hashedNames()[asset]]
	if !ok {
		t.Fatalf("the tree does not serve %s at its root", asset)
	}
	if !bytes.Equal(served, GalleryCSS()) {
		t.Errorf("the tree serves %d bytes of %s and the package holds %d", len(served), asset, len(GalleryCSS()))
	}
	link := `<link rel="stylesheet" href="` + assetHref(asset) + `">`

	var styled, linked int
	names := make([]string, 0, len(files))
	for name := range files {
		if strings.HasSuffix(name, ".html") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		page := string(files[name])
		uses := dsClass.MatchString(page)
		has := strings.Contains(page, link)
		if has {
			linked++
		}
		if !uses {
			continue
		}
		styled++
		if !has {
			t.Errorf("%s uses the gallery's own classes and does not link %s (want %s) — it renders unstyled", name, asset, link)
		}
	}
	// The pages the renderer is meant to produce, named rather than
	// inferred: a renderer that stopped emitting ds- classes altogether
	// would satisfy the sweep above by having nothing to check.
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for _, name := range append(galleryFiles(theme, locale), "index.html") {
				page := string(files[name])
				if page == "" {
					t.Errorf("%s is missing", name)
					continue
				}
				if !strings.Contains(page, link) {
					t.Errorf("%s does not link %s", name, asset)
				}
				// And it is linked rather than inlined again. The
				// <style> block this replaced was 8,403 bytes on every
				// one of these pages, and putting it back is the one
				// regression a passing link check would not notice.
				if strings.Contains(page, "<style>") {
					t.Errorf("%s carries an inline <style> block; the gallery's CSS is an asset now", name)
				}
			}
		}
	}
	if styled == 0 {
		t.Error("no page in the tree uses a ds- class — the matcher has stopped matching, and this gate with it")
	}
	t.Logf("%d pages use the gallery's classes, %d link %s", styled, linked, asset)
}

// gallery.js is loaded before the body so the remembered scheme is
// applied and the toggle revealed in the same parse — a deferred script
// would flash the system scheme at a reader who chose Dark, and pop the
// control into a bar they are already looking at.
func TestGalleryScriptLoadsBeforeTheBody(t *testing.T) {
	page := galleryPage(t, render(t), RootTheme(), "en", "overview")
	tag := `<script src="` + assetHref("gallery.js") + `"></script>`
	i := strings.Index(page, tag)
	if i < 0 {
		t.Fatalf("no blocking gallery.js tag on the page (want %s)", tag)
	}
	if body := strings.Index(page, "<body>"); i > body {
		t.Error("gallery.js loads after <body> — the scheme it restores will flash")
	}
	if strings.Contains(page, `<script defer src="`+assetHref("gallery.js")+`"></script>`) {
		t.Error("gallery.js is deferred; see its header comment for why it is not")
	}
}

// gallery.js is first-party on the same terms as the three framework
// scripts: no network, no dependency, no build step. TestScriptsAreSelfContained
// in ui/ holds the other three; this is the fourth, which does not live
// in ui/ because no app is ever given it.
func TestGalleryScriptStaysInertAndFirstParty(t *testing.T) {
	js := string(GalleryJS())
	for _, bad := range []string{"http://", "https://", "import ", "require(", "//cdn"} {
		if strings.Contains(js, bad) {
			t.Errorf("gallery.js reaches outside the page (%q)", bad)
		}
	}
	if strings.Contains(js, "\t") {
		t.Error("gallery.js uses two-space indentation, not tabs")
	}
	// 30,503 bytes: the script with every feature the gallery gives it
	// (copy buttons, search terms, keeping the reader's place, frames
	// that show only once painted), weighed when the cap was last
	// raised, plus 10%. The first ceilings (8 KiB, then 10 KiB,
	// outgrown with 32 bytes to spare) and a later estimate of 15 KiB
	// all undercounted the code and the comments that say why it is the
	// way it is; a ceiling that tight buys cut comments rather than less
	// code. It is the docs site's own script, never shipped to an app,
	// loaded once and then cached. Measured running totals, each
	// feature's addition beside it:
	//
	//   the colour scheme, its frames and the rail filter      9,553
	//   copy buttons                                   +2,956 12,509
	//   search terms and the plain page links            +467 12,976
	//   the page-wide view, and storage shared with it  +2,580 15,555
	//   keeping your place, the scheme after a
	//     back/forward cache restore                  +5,201 20,762
	//   the page-wide view removed; each example's
	//     tabs are its only view control              -2,428 19,037
	//   as released in v0.28.0                               20,814
	//   frames hidden until painted, and again for each
	//     document a navigation inside one loads      +1,749 22,563
	//   frames hidden in every scheme until styled
	//     (Safari's white about:blank); a framed
	//     demo's autofocus refused                    +2,361 24,924
	//   an old link to a section that moved pages
	//     followed through the rail                   +1,314 26,238
	//   and again on hashchange, for a reader
	//     already on the old page                       +201 26,439
	//   a scheme change lands in its own frame, in
	//     the page and every frame, and a frame
	//     late when it is the OS that flipped         +1,291 27,730
	if n := len(js); n > 30503 {
		t.Errorf("gallery.js is %d bytes; it is the gallery's own furniture and should stay readable in one sitting", n)
	}
	// The two halves of the scriptless story: the toggle is hidden
	// until this file says otherwise, and System removes the attribute
	// rather than setting a third value.
	if !strings.Contains(js, `setAttribute("data-rst-js"`) {
		t.Error("gallery.js does not set data-rst-js — the toggle stays display:none and nothing works")
	}
	if !strings.Contains(js, `removeAttribute("data-theme")`) {
		t.Error("gallery.js never removes data-theme — System would not be reachable")
	}
	// The other half of the scriptless story is in the stylesheet the
	// pages link, which is where it was when the pages carried it
	// inline: hidden by default, revealed by the marker this script
	// sets. Read off gallery.css rather than off a rendered page —
	// the page's claim to these rules is the <link> now, and
	// TestEveryGalleryPageLinksTheStylesheet is what holds it.
	css := string(GalleryCSS())
	if !strings.Contains(css, ".ds-scheme { display: none; }") {
		t.Error("gallery.css does not hide the scheme toggle by default — with scripts off it would look like a control that works")
	}
	if !strings.Contains(css, `:root[data-rst-js] .ds-scheme`) {
		t.Error("gallery.css never reveals the scheme toggle for a reader who has JavaScript")
	}
	// The filter tells the same story, in the same two rules. The nav
	// under it is a complete list of every anchor on the page either
	// way; the box that filters it is the part that needs a script.
	if !strings.Contains(css, ".ds-search { display: none; }") {
		t.Error("gallery.css does not hide the filter box by default — with scripts off it would look like a control that works")
	}
	if !strings.Contains(css, `:root[data-rst-js] .ds-search`) {
		t.Error("gallery.css never reveals the filter box for a reader who has JavaScript")
	}
	if !strings.Contains(js, `querySelector("[data-ds-filter]")`) {
		t.Error("gallery.js does not look for the filter box — the seam is empty")
	}
}

// ── The sidebar ──────────────────────────────────────────────────────

var (
	// An element the sidebar is allowed to link. The attribute is the
	// marker, exactly as the coverage gates use a comment: an element
	// that grew an id for some other reason (main, the four section
	// headings, a sample's own form field) is not a nav target, and a
	// section that lost its id is not one either.
	anchorMarker = regexp.MustCompile(`id="([^"]*)" data-ds-anchor`)
	// Every link in the rail. They are all absolute paths under the
	// mount since the split — a page of this directory with a fragment
	// on the end, or a demo page with none — and
	// TestEveryPageIsAWholeLocalisedDocument holds them all to files
	// the tree contains.
	navHref       = regexp.MustCompile(`<a[^>]*\shref="([^"]*)"`)
	elementID     = regexp.MustCompile(`\bid="([^"]*)"`)
	partialMarker = regexp.MustCompile(`<!-- partial: (\S+) -->`)
	idiomMarker   = regexp.MustCompile(`<!-- idiom: (\S+) -->`)
)

// railOf cuts the sidebar's nav out of a page. Everything below reads
// this slice rather than the whole document, so a stray anchor
// somewhere in a sample cannot make the rail look complete.
func railOf(t *testing.T, name, page string) string {
	t.Helper()
	_, after, ok := strings.Cut(page, `<nav class="ds-nav" rst-shell-nav id="ds-nav"`)
	if !ok {
		t.Errorf("%s: no sidebar nav", name)
		return ""
	}
	rail, _, ok := strings.Cut(after, "</nav>")
	if !ok {
		t.Errorf("%s: the sidebar nav never closes", name)
		return ""
	}
	return rail
}

// The rail is a reading of the page, not a second copy of it.
//
// The gate is a sequence comparison, which is stronger than it looks
// and is the reason the nav is derived in Go rather than written out in
// the template: the fragments the rail links, in rail order, must be
// exactly the anchored elements on the page, in page order. A partial
// added to ui appears in both lists or in neither — appearing in one is
// the failure. So is a rail entry pointing at a fragment nothing on the
// page carries, a section rendered with no way to reach it, and a
// reordering of one side and not the other.
//
// The two things it cannot see on its own, checked beside it: the
// marker comments the two coverage gates use (so a partial's anchor is
// derived from the same name they are), and the rail's out-of-page
// links. The third — that a fragment resolves to one element and not
// two — is TestNoPageCarriesTheSameIdTwice below, which is the whole
// tree's business and not only this page's.
func TestTheSidebarLinksEverythingOnThePageExactlyOnce(t *testing.T) {
	files := render(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for _, pk := range pageKinds() {
				name := theme + "/" + locale + "/" + pk.File
				page := string(files[name])
				rail := railOf(t, name, page)
				if rail == "" {
					continue
				}

				var anchors []string
				for _, m := range anchorMarker.FindAllStringSubmatch(page, -1) {
					anchors = append(anchors, m[1])
				}
				// The rail's entries for THIS page. Every entry in it is
				// an absolute page address with a fragment on the end —
				// the current page's included — so "the entries for this
				// page" is a prefix match, and everything else in the
				// rail belongs to one of the other four.
				prefix := mountPrefix + theme + "/" + locale + "/" + pk.File + "#"
				var fragments []string
				for _, m := range navHref.FindAllStringSubmatch(rail, -1) {
					if strings.HasPrefix(m[1], prefix) {
						fragments = append(fragments, strings.TrimPrefix(m[1], prefix))
					}
				}
				if len(fragments) != len(anchors) {
					t.Errorf("%s: the sidebar links %d fragments of this page, the page anchors %d", name, len(fragments), len(anchors))
				}
				for i := range anchors {
					if i >= len(fragments) {
						t.Errorf("%s: nothing in the sidebar links #%s", name, anchors[i])
						continue
					}
					if fragments[i] != anchors[i] {
						t.Errorf("%s: sidebar entry %d links #%s, the page's %dth anchor is #%s", name, i, fragments[i], i, anchors[i])
					}
				}

				// The anchors are the marker comments' own names, so the
				// two coverage gates and this one are looking at one list.
				linked := map[string]bool{}
				for _, f := range fragments {
					linked[f] = true
				}
				for _, kind := range []struct {
					prefix string
					re     *regexp.Regexp
				}{{"partial", partialMarker}, {"idiom", idiomMarker}} {
					for _, m := range kind.re.FindAllStringSubmatch(page, -1) {
						if want := anchorID(kind.prefix, m[1]); !linked[want] {
							t.Errorf("%s: %s %q is on this page and not in the sidebar (no %s%s)", name, kind.prefix, m[1], prefix, want)
						}
					}
				}

				// Everything the rail links is a page of this tree — the
				// other four galleries, the demos, and this page itself.
				// Exactly one link per shell demo plus the modal leaves
				// the gallery altogether; they are the only entries in
				// the rail that do.
				gallery := map[string]bool{}
				for _, p := range galleryFiles(theme, locale) {
					gallery[mountPrefix+p] = true
				}
				var away int
				for _, m := range navHref.FindAllStringSubmatch(rail, -1) {
					if !strings.HasPrefix(m[1], mountPrefix) || !resolves(files, m[1]) {
						t.Errorf("%s: the sidebar links %q, which is not a page of this tree", name, m[1])
						continue
					}
					target, _, _ := strings.Cut(m[1], "#")
					if !gallery[target] {
						away++
					}
				}
				if want := len(ui.LayoutNames()) + 2; away != want {
					t.Errorf("%s: the sidebar has %d links out of the gallery, want %d (one per shell demo, plus the modal and the demo application)", name, away, want)
				}
			}
			// The union, which is the half a per-page reading cannot
			// see: every marker in the whole directory has a rail entry
			// somewhere, so a partial that landed on no page at all
			// fails here as well as in the coverage gates.
			rail := railOf(t, theme+"/"+locale, string(files[theme+"/"+locale+"/"+fileOf("overview")]))
			for _, kind := range []struct {
				prefix string
				re     *regexp.Regexp
			}{{"partial", partialMarker}, {"idiom", idiomMarker}} {
				found := markerCounts(files, galleryFiles(theme, locale), kind.re)
				if len(found) == 0 {
					t.Errorf("%s/%s: no %s markers anywhere in the directory", theme, locale, kind.prefix)
				}
				for marked := range found {
					if want := "#" + anchorID(kind.prefix, marked); !strings.Contains(rail, want) {
						t.Errorf("%s/%s: %s %q is somewhere in the directory and nowhere in the rail (no %s)", theme, locale, kind.prefix, marked, want)
					}
				}
			}
		}
	}
}

// The rail is the same on all five pages of a directory, byte for byte
// apart from which section carries `open aria-current="page"`.
//
// That is the promise the split makes to a reader: the whole vocabulary
// is one list, and moving between the pages does not move the list
// under them. It is easy to break by accident — a nav built per page
// out of that page's own data would come out shorter on four of the
// five, and every other gate here would still pass — so it is asserted
// literally rather than left to be noticed.
func TestTheRailIsTheSameOnEveryPage(t *testing.T) {
	files := render(t)
	current := strings.NewReplacer(` open aria-current="page"`, "", ` aria-current="page"`, "")
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			var first, firstName string
			for _, name := range galleryFiles(theme, locale) {
				rail := current.Replace(railOf(t, name, string(files[name])))
				if rail == "" {
					continue
				}
				if first == "" {
					first, firstName = rail, name
					continue
				}
				if rail != first {
					t.Errorf("%s and %s carry different rails", firstName, name)
				}
			}
			if first == "" {
				t.Errorf("%s/%s: no rail on any page", theme, locale)
			}
		}
	}
}

// Exactly one section of the rail is the page the reader is on, and it
// is the right one. aria-current sits on the section rather than on a
// link because the section IS the page: its entries are fragments of
// it, and there is no single link in the rail that means "this page".
func TestTheRailSaysWhichPageYouAreOn(t *testing.T) {
	files := render(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for _, pk := range pageKinds() {
				name := theme + "/" + locale + "/" + pk.File
				rail := railOf(t, name, string(files[name]))
				if n := strings.Count(rail, `aria-current="page"`); n != 1 {
					t.Errorf("%s: %d sections of the rail are marked current, want 1", name, n)
					continue
				}
				title := template.HTMLEscapeString(proseIn(locale, pk.Title))
				// The current section is either a disclosure holding
				// this page's entries, or — for a page with nothing
				// anchored on it yet — the plain link that stands in
				// for one. Either way it says this page's own name.
				open := regexp.MustCompile(`(?s)<details open aria-current="page"><summary><span rst-caret aria-hidden="true"><svg.*?</svg></span>` + regexp.QuoteMeta(title) + `</summary>`)
				link := `<a class="ds-nav__page" href="` + mountPrefix + theme + "/" + locale + "/" + pk.File + `" aria-current="page">` + title + `</a>`
				if !strings.Contains(rail, link) && !open.MatchString(rail) {
					t.Errorf("%s: the current section of the rail is not %q", name, proseIn(locale, pk.Title))
				}
			}
		}
	}
}

// The gallery is laid out in the vocabulary it documents. Not a style
// preference: the sidebar shell is one of the three things this page
// exists to show, and a gallery that documented rst-shell-sidebar while
// being built out of something else would be advertising, not
// documentation. The markup itself is held by
// TestTheGalleryIsTheShippedShell; this one holds the rail and its
// filter.
func TestTheSidebarIsTheShellTheGalleryDocuments(t *testing.T) {
	files := render(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for _, pk := range pageKinds() {
				name := theme + "/" + locale + "/" + pk.File
				page := string(files[name])
				for _, want := range []string{
					`<aside class="ds-rail" rst-shell-rail>`,
					`<nav class="ds-nav" rst-shell-nav id="ds-nav"`,
					`<main rst-shell-main id="main">`,
				} {
					if !strings.Contains(page, want) {
						t.Errorf("%s: the page is not laid out in the sidebar shell (no %s)", name, want)
					}
				}
				// The filter: a real search input, in a search landmark,
				// naming the nav it filters, with the "no matches" line
				// rendered by the page and hidden until something needs it.
				for _, want := range []string{
					`<search class="ds-search">`,
					`<input id="ds-filter" type="search"`,
					`aria-controls="ds-nav"`,
					`data-ds-filter`,
					`data-ds-filter-empty role="status" hidden`,
				} {
					if !strings.Contains(page, want) {
						t.Errorf("%s: the filter box is not there as specified (no %s)", name, want)
					}
				}
				rail := railOf(t, name, page)
				// One disclosure per page kind that has anything to
				// list, plus Demos, and exactly one of them open: the
				// section for the page you are reading. The rest are
				// folded, which is what makes a rail carrying the whole
				// vocabulary usable from any of the five pages.
				// A page kind with a Nav function has entries to list
				// and is therefore a disclosure; one without is a plain
				// link. Demos is always a disclosure. Derived rather
				// than counted so a sixth page kind needs nothing here.
				sections := 1
				for _, pk2 := range pageKinds() {
					if pk2.Nav != nil {
						sections++
					}
				}
				if n := strings.Count(rail, "<details"); n != sections {
					t.Errorf("%s: %d sidebar disclosures, want %d", name, n, sections)
				}
				want := 0
				if pk.Nav != nil {
					want = 1
				}
				if n := strings.Count(rail, "<details open"); n != want {
					t.Errorf("%s: %d sidebar sections arrive open, want %d (the one this page is)", name, n, want)
				}
				// Every section says its name in this page's language,
				// as a summary where it has entries and as a plain link
				// where it has none yet.
				for _, pk2 := range pageKinds() {
					title := template.HTMLEscapeString(proseIn(locale, pk2.Title))
					if pk2.Nav == nil {
						if !strings.Contains(rail, `class="ds-nav__page"`) || !strings.Contains(rail, `>`+title+`</a>`) {
							t.Errorf("%s: no sidebar link named %q for the page with nothing to list", name, proseIn(locale, pk2.Title))
						}
						continue
					}
					if !strings.Contains(rail, `</span>`+title+`</summary>`) {
						t.Errorf("%s: no sidebar section named %q", name, proseIn(locale, pk2.Title))
					}
				}
				if title := template.HTMLEscapeString(proseIn(locale, "Demos")); !strings.Contains(rail, `</span>`+title+`</summary>`) {
					t.Errorf("%s: no sidebar section named %q", name, proseIn(locale, "Demos"))
				}
				// The disclosure glyph is the framework's own chevron,
				// not a geometric-shape character in a ::before. It is
				// aria-hidden because the section's name is right beside
				// it, and it is the icon set's so it flips on [open]
				// through tokens.css's own rule.
				if n := strings.Count(rail, `<span rst-caret aria-hidden="true"><svg`); n != sections {
					t.Errorf("%s: %d rail disclosures draw a chevron, want %d", name, n, sections)
				}
				for _, glyph := range []string{"▸", "▾", `content: "\25b8"`, `content: "\25be"`} {
					if strings.Contains(page, glyph) {
						t.Errorf("%s still draws a disclosure glyph as the character %q", name, glyph)
					}
				}
				if want := `aria-label="` + template.HTMLEscapeString(proseIn(locale, "Sections and demos")) + `"`; !strings.Contains(page, want) {
					t.Errorf("%s: the sidebar nav is not named in this page's language", name)
				}
			}
		}
	}
}

// ── The three navigation surfaces ────────────────────────────────────
//
// The Overview's routes, the prev/next pair at the foot of every page,
// and the overview link at the head of every rail section. All three
// are read off pageKinds(), and all three are gated here for the reason
// the spec gives: the chrome switchers and the section tab strip were
// both built the same way, both shipped ungated, and both were caught
// by a reviewer mutating the renderer rather than by a test. Every gate
// below walks pageKinds(), so a sixth page kind joins each surface with
// no edit — and fails these three the moment it does not.

// railSection is one group of the rail as the page actually renders it:
// a <details> holding a title and a run of links, or the plain link a
// section with nothing to list renders as instead.
var railSection = regexp.MustCompile(`(?s)<details([^>]*)><summary>.*?</summary>(.*?)</details>|<a class="ds-nav__page" href="([^"]*)"[^>]*>(.*?)</a>`)

// railTitle reads the section's own name out of either shape: past the
// caret icon in a <summary>, or the whole text of the plain link.
var railTitle = regexp.MustCompile(`(?s)<summary>(?:<span rst-caret aria-hidden="true">.*?</span>)?(.*?)</summary>`)

// railSections splits one rendered rail into its groups, in order.
type railGroup struct {
	Title string
	Body  string // the links inside a disclosure; empty for a plain link
	Href  string // set only for the plain-link shape
	Open  bool   // true for the disclosure shape
}

func railSections(rail string) []railGroup {
	var out []railGroup
	for _, m := range railSection.FindAllString(rail, -1) {
		if strings.HasPrefix(m, "<details") {
			sub := railSection.FindStringSubmatch(m)
			title := ""
			if t := railTitle.FindStringSubmatch(m); t != nil {
				title = t[1]
			}
			out = append(out, railGroup{Title: title, Body: sub[2], Open: true})
			continue
		}
		sub := railSection.FindStringSubmatch(m)
		out = append(out, railGroup{Title: sub[4], Href: sub[3]})
	}
	return out
}

// §12. Every section of the rail has a route to the top of its own
// page, and it is the first thing under the section's name.
//
// The gap it closes: a section that lists anything draws its title as a
// <summary>, which discloses rather than navigates, so expanding TOKENS
// showed nine fragments of tokens.html and no way to tokens.html
// itself. A section with nothing to list is already a plain link to its
// page, and does not need a second one under it — so the gate accepts
// either shape and demands exactly one route per page kind either way.
//
// The three things it proves, which are the three ways this can be
// built wrong and still look right on the page a reviewer opens:
//
//   - derived from pageKinds(): the loop is over the table, so a sixth
//     page kind is expected here the day its row lands;
//   - correct on EVERY page, not on the first one: the rail is the same
//     on all five, and a link pinned to a fixed page is invisible on
//     the page it was pinned to;
//   - exactly one per section, and none in Demos, which is a run of
//     links out of the gallery rather than a page of it.
//
// The accessible name is the other half. The visible label is Paul's
// word — Overview, the word the filter matches — and it is the same on
// every section on purpose, so the name a screen reader reads has to
// carry the section instead. WCAG 2.2 SC 2.5.3 Label in Name asks that
// the accessible name CONTAIN the visible label, and the gate asserts
// exactly that rather than trusting the prose table to keep the shape.
func TestEverySectionOfTheRailRoutesToItsOwnPage(t *testing.T) {
	files := render(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			label := proseIn(locale, "Overview")
			for _, pk := range pageKinds() {
				name := theme + "/" + locale + "/" + pk.File
				rail := railOf(t, name, string(files[name]))
				if rail == "" {
					continue
				}
				groups := railSections(rail)
				// The page kinds, in table order, and Demos last.
				if want := len(pageKinds()) + 1; len(groups) != want {
					t.Errorf("%s: the rail has %d sections, want %d (one per page kind, plus Demos)", name, len(groups), want)
					continue
				}
				overviews := 0
				for i, pk2 := range pageKinds() {
					g := groups[i]
					want := pageHref(mountPath, theme, locale, pk2.File)
					title := template.HTMLEscapeString(proseIn(locale, pk2.Title))
					if g.Title != title {
						t.Errorf("%s: rail section %d is %q, want %q", name, i, g.Title, title)
						continue
					}
					// One route per page kind, wherever it is: a bare
					// page address, no fragment, once in the whole rail.
					if n := strings.Count(rail, `href="`+want+`"`); n != 1 {
						t.Errorf("%s: the rail carries %d links to %s, want exactly 1", name, n, want)
					}
					if !g.Open {
						// The plain-link shape IS the route.
						if g.Href != want {
							t.Errorf("%s: the %s section links %q, want %q", name, pk2.Kind, g.Href, want)
						}
						continue
					}
					first := anchorHref.FindStringIndex(g.Body)
					if first == nil {
						t.Errorf("%s: the %s section of the rail has no links at all", name, pk2.Kind)
						continue
					}
					item := g.Body[first[0]:]
					if i := strings.Index(item, "</a>"); i >= 0 {
						item = item[:i+len("</a>")]
					}
					aria := template.HTMLEscapeString(proseIn(locale, "{section} overview", "section", proseIn(locale, pk2.Title)))
					wantItem := `<a href="` + want + `" aria-label="` + aria + `">` + template.HTMLEscapeString(label) + `</a>`
					if item != wantItem {
						t.Errorf("%s: the first item under %s is\n  %s\nwant\n  %s", name, pk2.Kind, item, wantItem)
						continue
					}
					overviews++
					// SC 2.5.3 Label in Name, asserted rather than
					// assumed: the accessible name has to contain the
					// visible label, or a reader who says "Overview" to
					// a voice control cannot activate the link they can
					// see.
					visible, spoken := proseIn(locale, "Overview"), proseIn(locale, "{section} overview", "section", proseIn(locale, pk2.Title))
					if !strings.Contains(strings.ToLower(spoken), strings.ToLower(visible)) {
						t.Errorf("%s: the %s section's accessible name %q does not contain its visible label %q (WCAG 2.2 SC 2.5.3)", name, pk2.Kind, spoken, visible)
					}
				}
				// Demos is the one section that is not a page of this
				// gallery, so it gets no overview link — and the count
				// says so out loud rather than leaving it to the
				// per-section loop above, which never looks at Demos.
				var bodies string
				for _, g := range groups {
					bodies += g.Body
				}
				if n := strings.Count(bodies, ` aria-label="`); n != overviews {
					t.Errorf("%s: %d rail links carry an accessible name, want %d (one per section that discloses, and none in Demos)", name, n, overviews)
				}
				if demos := groups[len(groups)-1]; demos.Title != template.HTMLEscapeString(proseIn(locale, "Demos")) {
					t.Errorf("%s: the last rail section is %q, want Demos", name, demos.Title)
				} else if strings.Contains(demos.Body, ` aria-label="`) {
					t.Errorf("%s: the Demos section carries an overview link; it is not a page of this gallery", name)
				}
			}
		}
	}
}

// §10. Every page ends with its place in the sequence: the page before
// it on the inline start, the page after it on the inline end, each
// naming where it goes.
//
// Walked over every page kind for the same reason the chrome gate is:
// the ends of the sequence are the only two pages where a missing link
// is correct, so a surface built by hand would pass on any single page
// a reviewer happened to open. The gate reads the pair off pageKinds()
// and asserts the exact link, so pinning either side to a fixed page
// fails on four pages out of five, and dropping the pair fails on all
// of them.
func TestEveryPageEndsWithItsPlaceInTheSequence(t *testing.T) {
	files := render(t)
	pair := regexp.MustCompile(`(?s)<nav class="ds-updown"([^>]*)>(.*?)</nav>`)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for at, pk := range pageKinds() {
				name := theme + "/" + locale + "/" + pk.File
				page := string(files[name])
				found := pair.FindAllStringSubmatch(page, -1)
				if len(found) != 1 {
					t.Errorf("%s: %d prev/next strips, want exactly 1", name, len(found))
					continue
				}
				attrs, body := found[0][1], found[0][2]
				if want := ` aria-label="` + template.HTMLEscapeString(proseIn(locale, "Previous and next")) + `"`; attrs != want {
					t.Errorf("%s: the prev/next strip is named %q, want %q", name, attrs, want)
				}
				// At the foot: nothing of the page's own content comes
				// after it, only the copy status region, which is not
				// content but the live region gallery.js's Copy buttons
				// announce through. The strip and that region close the
				// content column. The region's data-copy/copied/failed
				// values are localised text, so the check brackets them
				// rather than naming them, to hold on every locale.
				_, afterNav, foundNav := strings.Cut(page, `</nav>`+"\n"+`<p class="rst-sr-only" role="status" data-ds-copy-status`)
				if !foundNav || !strings.Contains(afterNav, `></p>`+"\n\n</div>\n</main>") {
					t.Errorf("%s: the prev/next strip is not followed immediately by the copy status region and the end of the content column", name)
				}
				kinds := pageKinds()
				var want []string
				if at > 0 {
					prev := kinds[at-1]
					want = append(want, `<a class="ds-updown__prev" href="`+pageHref(mountPath, theme, locale, prev.File)+`">`+
						template.HTMLEscapeString(proseIn(locale, "Previous: {page}", "page", proseIn(locale, prev.Title)))+`</a>`)
				}
				if at < len(kinds)-1 {
					next := kinds[at+1]
					want = append(want, `<a class="ds-updown__next" href="`+pageHref(mountPath, theme, locale, next.File)+`">`+
						template.HTMLEscapeString(proseIn(locale, "Next: {page}", "page", proseIn(locale, next.Title)))+`</a>`)
				}
				if got := strings.Join(want, ""); body != got {
					t.Errorf("%s: the prev/next strip is\n  %s\nwant\n  %s", name, body, got)
				}
				// The ends of the sequence have one link and not two,
				// and it is the right one. Asserted separately because
				// a strip that always emitted both would still match a
				// comparison built from the same wrong assumption.
				links := anchorHref.FindAllString(body, -1)
				if wantN := len(want); len(links) != wantN {
					t.Errorf("%s: the prev/next strip has %d links, want %d", name, len(links), wantN)
				}
				if at == 0 && strings.Contains(body, "ds-updown__prev") {
					t.Errorf("%s: the first page in the sequence has a previous link", name)
				}
				if at == len(kinds)-1 && strings.Contains(body, "ds-updown__next") {
					t.Errorf("%s: the last page in the sequence has a next link", name)
				}
			}
		}
	}
}

// The Overview routes into every other page of the gallery, in table
// order, each with the one sentence that row carries about itself.
//
// This is the surface that stops the landing page being a heading with
// nothing under it, so the gate holds both halves: that the list is the
// whole of pageKinds() minus the page it is on — never a literal list,
// so a sixth page kind appears the day its row lands — and that every
// entry actually says something, because a route with an empty sentence
// under it is the blank page again in a smaller box.
func TestTheOverviewRoutesIntoEveryOtherPage(t *testing.T) {
	files := render(t)
	list := regexp.MustCompile(`(?s)<ul class="ds-routes">(.*?)</ul>`)
	entry := regexp.MustCompile(`<li><a href="([^"]*)">([^<]*)</a><span>([^<]*)</span></li>`)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			name := theme + "/" + locale + "/" + fileOf("overview")
			page := string(files[name])
			found := list.FindAllStringSubmatch(page, -1)
			if len(found) != 1 {
				t.Errorf("%s: %d route lists, want exactly 1", name, len(found))
				continue
			}
			got := entry.FindAllStringSubmatch(found[0][1], -1)
			var want []pageKind
			for _, pk := range pageKinds() {
				if pk.Kind != "overview" {
					want = append(want, pk)
				}
			}
			if len(got) != len(want) {
				t.Errorf("%s: the Overview routes into %d pages, want one per other page kind (%d)", name, len(got), len(want))
				continue
			}
			for i, pk := range want {
				if href := pageHref(mountPath, theme, locale, pk.File); got[i][1] != href {
					t.Errorf("%s: route %d links %q, want %q", name, i, got[i][1], href)
				}
				if title := template.HTMLEscapeString(proseIn(locale, pk.Title)); got[i][2] != title {
					t.Errorf("%s: route %d is labelled %q, want %q", name, i, got[i][2], title)
				}
				if pk.Blurb == "" {
					t.Errorf("%s: page kind %q has no Blurb — the Overview cannot say what is on it", name, pk.Kind)
					continue
				}
				if blurb := template.HTMLEscapeString(proseIn(locale, pk.Blurb)); got[i][3] != blurb {
					t.Errorf("%s: route %d says %q, want %q", name, i, got[i][3], blurb)
				}
			}
			// The Overview does not route to itself, and no other page
			// carries the list at all.
			if strings.Contains(found[0][1], `href="`+pageHref(mountPath, theme, locale, fileOf("overview"))+`"`) {
				t.Errorf("%s: the Overview routes to itself", name)
			}
		}
	}
	for _, pk := range pageKinds() {
		if pk.Kind == "overview" {
			continue
		}
		name := RootTheme() + "/en/" + pk.File
		if list.MatchString(string(files[name])) {
			t.Errorf("%s: carries the Overview's route list", name)
		}
	}
}

// ── The two derived pages ────────────────────────────────────────────

// iconsLeadProse and iconsVocabProse are the two sentences on the Icons
// page that state a number. They are held here as literals for the same
// reason Paul's paragraph is: the gate below re-renders each of them
// from rastrillo.IconSlugs() and compares, so a page that had started
// counting its own icons wrong — or writing a number down — fails
// against the set rather than against a second guess.
//
// Rewording either sentence means editing it here too. That is the
// cost, and it is the point: the numbers in them are claims about
// IconSlugs(), and a claim wants a gate.
// provenanceLine pulls the address the page printed under each icon out
// of the rendered HTML, and lucideNameShape says what a name may look
// like. Together they are the half of the provenance check that does not
// go back through iconsets.LucideName — see the gate's own comment.
var (
	provenanceLine  = regexp.MustCompile(`lucide\.dev/icons/([^<]*)</span>`)
	lucideNameShape = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

const (
	iconsLeadProse  = "{total} slugs, vendored as inline SVG and compiled into the binary: no build step, no second origin, and they work with no network at all. Each one is sized from the text beside it by tokens.css's own .icon rule, which is the size you are looking at here. A slug nothing answers renders nothing, so a typo costs a missing icon rather than a page that died mid-response."
	iconsVocabProse = "{renamed} of the {total} differ from the name lucide.dev publishes, so even the Lucide set carries a translation of its own. Where the last line under an icon does not repeat its name, that is one of them. The payoff is that one call means the same glyph whichever set an app scaffolds, and the shipped partials never change when the set does."
)

// The Icons page is a reading of rastrillo.IconSlugs() and of nothing
// else.
//
// What it holds: a thirteenth slug has to appear on the page with no
// edit to the page's code. The
// way to hold that is not to check the twelve that are there — a list
// of twelve in here would be exactly the list of twelve the page was
// forbidden to have — but to check the page against the set, in both
// directions, on every count:
//
//   - every slug the framework answers has a section, with its name,
//     the call that renders it, the markup Icon actually returns, and
//     the lucide.dev address the glyph came from;
//   - the page draws exactly as many icons as the set has, so a
//     thirteenth slug that the page did not pick up fails here rather
//     than being quietly absent;
//   - both numbers the page says out loud are re-rendered from the set
//     and compared, so neither can be typed.
//
// A thirteenth slug therefore fails NOTHING here if the page is derived
// (it just appears) and fails three separate assertions if it is not.
//
// ── What this gate can and cannot see about provenance ───────────────
//
// The address beside each slug is checked TWICE, and the two checks are
// worth telling apart because the first one alone claims more than it
// can see.
//
// The first is against iconsets.LucideName — the same function
// buildIcons called to render it. That holds the PAGE to the function,
// which is the bug this page could plausibly grow (a row that lost its
// provenance, a page that stopped calling it), and it cannot see the
// function itself being wrong: strip a glyph's class marker and both
// sides agree on the same empty answer.
//
// The second is independent of that function entirely. Every address
// the page actually rendered is pulled back out of the HTML and read as
// a name: non-empty, and shaped like a slug. That is what catches the
// failure the function's own bug produces — 36 pages of dangling
// "lucide.dev/icons/" — without needing a second source of truth for
// what Lucide calls things.
//
// A wrong-but-well-formed name is the one thing neither check can see,
// and it is not this package's to see: internal/iconsets holds
// LucideName against the vendored glyph data, the five renamed slugs
// and kebab by name. Two packages, one CI line.
func TestTheIconsPageIsAReadingOfIconSlugs(t *testing.T) {
	files := render(t)
	slugs := rastrillo.IconSlugs()
	if len(slugs) == 0 {
		t.Fatal("rastrillo.IconSlugs() is empty; there is nothing for this gate to read")
	}
	renamed := 0
	for _, slug := range slugs {
		if name := iconsets.LucideName(slug); name != "" && name != slug {
			renamed++
		}
	}
	drawn := regexp.MustCompile(`<li class="ds-tok" id="icon-`)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			name := theme + "/" + locale + "/" + fileOf("icons")
			page := string(files[name])
			if page == "" {
				t.Errorf("%s is missing", name)
				continue
			}
			for _, slug := range slugs {
				for _, want := range []string{
					`id="` + anchorID("icon", slug) + `" data-ds-anchor`,
					`<span class="ds-tok__name">` + slug + `</span>`,
					template.HTMLEscapeString(`{{icon "` + slug + `"}}`),
					string(rastrillo.Icon(slug)),
					"lucide.dev/icons/" + iconsets.LucideName(slug),
				} {
					if !strings.Contains(page, want) {
						t.Errorf("%s: the page does not carry %q for slug %q — the page is not reading IconSlugs()", name, want, slug)
					}
				}
			}
			if got := len(drawn.FindAllString(page, -1)); got != len(slugs) {
				t.Errorf("%s draws %d icons, the framework answers %d slugs", name, got, len(slugs))
			}
			// Read back what the page actually printed, without asking
			// LucideName what it should have been. A dangling address
			// is the shape a broken provenance takes on a published
			// page, and it is visible from here alone.
			printed := provenanceLine.FindAllStringSubmatch(page, -1)
			if len(printed) != len(slugs) {
				t.Errorf("%s prints %d provenance addresses, want one per slug (%d)", name, len(printed), len(slugs))
			}
			for _, m := range printed {
				if !lucideNameShape.MatchString(m[1]) {
					t.Errorf("%s prints the address %q, which names no icon — a reader is being sent to a dangling lucide.dev/icons/",
						name, "lucide.dev/icons/"+m[1])
				}
			}
			for _, tc := range []struct {
				what string
				want string
			}{
				{"the lead", proseIn(locale, iconsLeadProse, "total", len(slugs))},
				{"the vocabulary sentence", proseIn(locale, iconsVocabProse, "renamed", renamed, "total", len(slugs))},
			} {
				if !strings.Contains(page, template.HTMLEscapeString(tc.want)) {
					t.Errorf("%s: %s does not read %q — either a number on this page is typed rather than counted, or the sentence was reworded without updating this gate", name, tc.what, tc.want)
				}
			}
		}
	}
	t.Logf("%d slugs, %d of them renamed from Lucide's own", len(slugs), renamed)
}

// The Getting started page's weights are len() of the assets the tree
// actually serves, not numbers anybody wrote down.
//
// Three separate things, and the third is the one that makes the other
// two worth having:
//
//   - every shipped file has a row, with its own anchor and a link to
//     the copy of it in this tree;
//   - the weight on that row is the length of THAT file, re-measured
//     here off the rendered tree, so the number beside a download and
//     the download itself cannot disagree;
//   - the total the page gives for a scaffolded app is the arithmetic
//     over the files rastrillo new actually writes — tokens.css, one
//     theme, three scripts — and not the sum of the list, which
//     includes two themes the app did not choose.
//
// And a fourth, which is an absence: this gallery's own furniture is
// not on the page at all. gallery.js used to have a row, and gallery.css
// would have got one when it stopped being inlined. Neither is anything
// an app is handed, so neither belongs on a page an app author reads to
// find out what they are handed — not as a row, not as a weight, not as
// a parenthesis in the total saying it does not count. A row whose own
// blurb explains that it should not be there is one to delete, not to
// caveat. Asserted by name rather than left to the row count below,
// because the count would also pass on a list that dropped tokens.css
// and gained gallery.css.
//
// There used to be a third assertion here, on the page's PROSE: the
// lead counted the files out loud — "two stylesheets and three
// scripts" — so a fourth script had to fail somewhere. The reviewed
// copy dropped the count, and a canary guarding a sentence nobody says
// any more is a canary that can only mislead, so it went with it.
func TestTheGettingStartedPageWeighsTheRealAssets(t *testing.T) {
	files := render(t)
	row := regexp.MustCompile(`<li id="asset-`)
	for _, theme := range ui.ThemeNames() {
		vendored, ok := ui.VendoredAssets(theme)
		if !ok {
			t.Fatalf("no theme %q", theme)
		}
		// The files the page lists, in the order it lists them, built
		// from ui.VendoredAssets — the one definition of the vendored
		// set, shared with the scaffold, the generated pin and
		// rastrillo doctor. Written out here instead, this test would
		// be a second copy of the page's own list agreeing with itself,
		// and a sixth vendored file would reach every app while this
		// page and this gate stayed quiet.
		//
		// One expansion: theme.css is ONE file in an app and one row
		// PER shipped theme here, because a reader choosing a theme to
		// download needs to see all of them.
		var want []struct {
			file string
			body []byte
		}
		for _, n := range ui.VendoredNames() {
			if n == "theme.css" {
				for _, tn := range ui.ThemeNames() {
					css, _ := ui.ThemeCSS(tn)
					want = append(want, struct {
						file string
						body []byte
					}{"theme-" + tn + ".css", css})
				}
				continue
			}
			want = append(want, struct {
				file string
				body []byte
			}{n, vendored[n]})
		}
		// The app's total, summed here from the figures each file's own
		// row is built from: what the scaffold writes, a file at a time,
		// gzipped one file at a time as a visitor fetches them.
		appRaw, appGzip := 0, 0
		for name, body := range vendored {
			w := weigh(name, body)
			appRaw, appGzip = appRaw+w.Raw, appGzip+w.Gzip
		}
		if appGzip >= appRaw {
			t.Errorf("%s: the app's gzipped total %d is not below its raw %d", theme, appGzip, appRaw)
		}
		for _, locale := range rastrillo.BaseLocales() {
			name := theme + "/" + locale + "/" + fileOf("getting-started")
			page := string(files[name])
			if page == "" {
				t.Errorf("%s is missing", name)
				continue
			}
			for _, a := range want {
				served, ok := files[hashedNames()[a.file]]
				if !ok {
					t.Errorf("%s: the page lists %s and the tree does not serve it", name, a.file)
					continue
				}
				if len(served) != len(a.body) {
					t.Errorf("%s: the tree serves %d bytes of %s and the library holds %d — the download and the number beside it are different files", name, len(served), a.file, len(a.body))
				}
				// The figures are recomputed from the served bytes rather
				// than written down: compressed sizes move between Go
				// releases (spec §6-v2.9), so the gate holds the page to
				// the file and weight_test.go holds the arithmetic.
				w := weigh(a.file, served)
				if w.Gzip >= w.Raw || w.Stripped > w.Gzip {
					t.Errorf("%s: %s weighs %d raw, %d gzipped, %d stripped; gzip must shrink it and stripping must not grow it", name, a.file, w.Raw, w.Gzip, w.Stripped)
				}
				weight := template.HTMLEscapeString(weightIn(locale, w))
				for _, w := range []string{
					`id="` + anchorID("asset", a.file) + `" data-ds-anchor`,
					// The hashed address, saved under the plain name: a reader
					// downloading tokens.css should not get a file called
					// tokens.<hash>.css to vendor and rename.
					`href="` + assetHref(a.file) + `" download="` + a.file + `"`,
					weight,
				} {
					if !strings.Contains(page, w) {
						t.Errorf("%s: no %q for %s — the weight on this page is not len() of the file it names", name, w, a.file)
					}
				}
			}
			if got := len(row.FindAllString(page, -1)); got != len(want) {
				t.Errorf("%s lists %d files, the framework ships %d", name, got, len(want))
			}
			// The gallery's own furniture, nowhere a reader can see
			// it: not a row, not a weight, not an anchor in the rail,
			// not a sentence about it. Read below the <head>, which is
			// where every page in this tree loads both files and has
			// to — the assertion is about what the page SAYS, and the
			// two names are code, so they are the same string in all
			// twelve locales.
			_, read, ok := strings.Cut(page, "</head>")
			if !ok {
				t.Errorf("%s: no </head>", name)
				continue
			}
			for _, own := range []string{"gallery.js", "gallery.css", anchorID("asset", "gallery.js"), anchorID("asset", "gallery.css")} {
				if strings.Contains(read, own) {
					t.Errorf("%s mentions %s below the head. That file is this gallery's own plumbing: no scaffold writes it and no app receives it, so a page about what an app ships has nothing to say about it", name, own)
				}
			}
			total := proseIn(locale, appTotalLine, "raw", kibUnit(locale, appRaw), "gzip", kibUnit(locale, appGzip))
			if !strings.Contains(page, template.HTMLEscapeString(total)) {
				t.Errorf("%s: the page does not say %q — the app total is not the arithmetic over what rastrillo new writes", name, total)
			}
			if strings.Contains(total, "{") || strings.Count(total, " KiB") != 2 {
				t.Errorf("%s: the app total should carry two KiB figures and no placeholder: %q", name, total)
			}
		}
	}
}

// Paul's paragraph is on the Overview, word for word, in every theme
// and in English — and translated, not left in English, everywhere
// else. It is the one piece of copy on this site that was written by a
// person rather than derived from the code, and the one that went
// through his review, so it is asserted as a literal here rather than
// left to the generic prose gates.
func TestPaulsParagraphOpensTheOverview(t *testing.T) {
	const paragraph = `The Rastrillo design system aims to be a starter framework for any app to get a consistent, polished, accessible UI with no or minimal JavaScript dependence, available in multiple languages, and using clean, modern HTML and CSS. It's designed to be delightful to use with or without LLM assistance, and easily remixable.`
	files := render(t)
	if _, ok := prose[paragraph]; !ok {
		t.Fatalf("prose.go has no entry for Paul's paragraph — it has been reworded, and every translation of it is now of something else")
	}
	for _, theme := range ui.ThemeNames() {
		name := theme + "/en/" + fileOf("overview")
		want := `<p class="ds-intro">` + template.HTMLEscapeString(paragraph) + `</p>`
		if !strings.Contains(string(files[name]), want) {
			t.Errorf("%s does not open with Paul's paragraph, verbatim", name)
		}
	}
}

// An id is unique in the document that carries it. Every page in the
// tree, not just the galleries: a duplicate id makes a fragment link
// silently unreachable — both entries scroll to the first element —
// and it is invalid HTML besides, which is the kind of thing that
// reads fine and behaves badly for years.
//
// Scoped to anchored ids when the sidebar first landed, on a guess that
// the component samples repeated form-field ids across states. They do
// not, so the gate became every id on the page — and then the samples
// moved into preview frames, where their ids are escaped and this gate
// could no longer see them.
//
// So it walks every file, and the preview documents are files now.
// Every one of them is a document in its own right, and a duplicate
// inside one is exactly as broken as a duplicate out here — with the
// difference that a reader who opens an HTML tab is being shown it as
// markup to copy. They are all clean today; the point of checking is
// that a field id repeated across two states of one partial would have
// been invisible otherwise.
func TestNoPageCarriesTheSameIdTwice(t *testing.T) {
	files := render(t)
	names := make([]string, 0, len(files))
	for name := range files {
		if strings.HasSuffix(name, ".html") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("no HTML pages rendered")
	}
	var framed int
	for _, name := range names {
		page := string(files[name])
		// A preview with no id in it is an ordinary sample; a page of
		// this tree always carries main's.
		preview := isPreviewDoc(page)
		if preview {
			framed++
		}
		// Ids are read with the source blocks cut out: whether the
		// highlighting happens to split an id="…" a sample writes must
		// not decide what counts as an element's id.
		uniqueIDs(t, name, escapedSource(page), !preview)
	}
	if framed == 0 {
		t.Error("no preview documents found at all; half this gate is checking nothing")
	}
}

// uniqueIDs holds one document to one id each. mustHaveOne is the
// difference between a page of this tree, which always carries at
// least main's, and a preview document, where a sample with no id in
// it is an ordinary thing for a sample to be.
func uniqueIDs(t *testing.T, name, doc string, mustHaveOne bool) {
	t.Helper()
	seen := map[string]int{}
	var order []string
	for _, m := range elementID.FindAllStringSubmatch(doc, -1) {
		if seen[m[1]] == 0 {
			order = append(order, m[1])
		}
		seen[m[1]]++
	}
	if len(order) == 0 && mustHaveOne {
		t.Errorf("%s: no ids at all — every page in this tree has at least main's", name)
	}
	for _, id := range order {
		if seen[id] != 1 {
			t.Errorf("%s: id %q appears %d times; a fragment can only ever reach the first, and the document is invalid", name, id, seen[id])
		}
	}
}

// ── English that never reaches a gate at all ─────────────────────────
//
// The two gates above both work off the prose TABLE: one checks every
// key is translated, the other checks no key's English reaches a
// translated page. Neither can see a sentence that was never a key —
// an author who writes <p>Some new English.</p> straight into a
// template has added a string the page says in one language and
// renders on a hundred and sixty-five pages that are in another, and
// nothing notices. Extending the leak sweep to the modal and shell
// demos does not help: there is no key to sweep for.
//
// That is the hole the gate below closes, at the source rather than in
// the output. What it covers, exactly — the first version of this
// comment claimed more than the code did, and the difference was two
// strings shipping untranslated on 99 pages:
//
//   - text between tags;
//   - the values of the four attributes a person reads or hears
//     (title, aria-label, alt, placeholder);
//   - the literal string values of dict arguments inside a template
//     invocation — {{template "status-pill" dict "Label" "Published"}}
//     was invisible to the first two passes, because the whole action
//     is nulled before either of them runs, and "Published" is what a
//     reader of that page reads.
//
// What it does NOT cover, stated so nobody has to rediscover it:
// anything inside a parenthesised sub-expression in an action (the
// paren reader takes it as one opaque token), any string a Go
// identifier in this package hands to the template rather than the
// template writing it (samples.go's data, idiomBlurbs and friends —
// those reach the page through proseIn, which the parity gate covers),
// and any template outside the three named in the test.

var (
	// A template action. Non-greedy over any character, because the
	// argument to P routinely contains a single brace: {language} in
	// the switcher's screen-reader text, {theme} in the tokens lead.
	templateAction = regexp.MustCompile(`(?s)\{\{.*?\}\}`)
	// A style or script element, taken whole. Stripped first: the demo
	// page's template carries its own <style>, and CSS is full of the >
	// and { characters the passes below are looking for. The gallery's
	// own stylesheet used to be concatenated in here too, which is what
	// this was written for; it is a linked asset now.
	templateBlock = regexp.MustCompile(`(?s)<(style|script)\b.*?</(style|script)>`)
	templateTag   = regexp.MustCompile(`<[^>]*>`)
	// The attributes whose values a person reads or hears. Everything
	// else in a tag is machinery.
	templateSpokenAttr = regexp.MustCompile(`\b(title|aria-label|alt|placeholder)="([^"]*)"`)
	templateLetter     = regexp.MustCompile(`\p{L}`)
)

// templateFixtures is every run of English the page templates are
// allowed to write between their tags: the stand-ins the sample screens
// keep in every language (a person's name, an email address, the
// sample app's brand and the product's own name), the type specimen,
// and the two machine values below. Worth reading as documentation
// rather than only as an allowlist: it is the inventory of words that
// stay as written on a Japanese page, as far as these templates go.
//
// It used to hold the sample screens' records too: the subjects, the
// queues, the dates, the shell demo's nav and count line. Those are
// translated now, like every other sample's words (localise.go), so a
// record title is {{P …}} here and a new one is a prose key. Adding to
// this list is a claim that a string is a stand-in, and the bar is the
// one sampleStandIns sets: a name, an address, a brand.
var templateFixtures = map[string]bool{
	// The product's name, in the shell demos' brand slot.
	"rastrillo": true,
	// The type specimen beside each font-size token.
	"Ag": true,
	// The sidebar and console layouts' view block, in the demo and the
	// shell demos: a machine value the layout writes into the root's
	// attribute, which tokens.css and shell.js match. Never shown, and
	// translating it would break the match.
	"index": true,
	"page":  true,
	// The demo application's brand, and the person signed in to it.
	"Harbour":         true,
	"Ada Lovelace":    true,
	"ada@example.com": true,
	"A":               true,
	// The people the demo application's requests come from. Each name
	// is wrapped in <bdi>, its own bidirectional island, so the scanner
	// sees it alone.
	"Fiona Reid":   true,
	"Otto Neurath": true,
	"Hedy Lamarr":  true,
	"Mary Sherman": true,
}

// dictFixtures is the literal English a dict argument is allowed to
// carry, on the same terms as templateFixtures and kept apart from it
// on purpose: the two positions are not interchangeable, and one shared
// allowlist would let a label through on the strength of a row's text.
// It is empty since the sample screens' words were translated; a value
// that belongs here is a stand-in, never a word.
var dictFixtures = map[string]bool{}

// dictMachineArgs are the argument names whose value is a machine's,
// never a reader's: a tone identifier, an icon slug, a URL, a form
// field's name, a CSS class, an element id. Their values are checked
// by nothing, which is the point — "positive" and "plus" are the
// strings the code wants, and translating either would break the
// component.
//
// A name allowlist rather than a value heuristic because the two are
// genuinely indistinguishable as strings: "plus" is an icon slug and
// "Draft" is a label, and only the argument they arrive under says
// which. Adding a name here is therefore a claim — that this argument
// can never carry something a person reads — so keep it to arguments
// whose partial actually uses them as identifiers.
var dictMachineArgs = map[string]bool{
	"Tone": true, "Icon": true, "ActionIcon": true,
	"Href": true, "ActionHref": true, "HomeHref": true, "BackHref": true,
	"SearchAction": true, "CancelHref": true,
	"Name": true, "ID": true, "Class": true, "Value": true,
}

// dictArguments returns the name/value pairs of every dict call in a
// template whose value is a bare literal string. A value that is a
// parenthesised expression — (P "…"), which is what prose looks like
// here — or a field reference is not a literal and is not returned.
//
// Hand-tokenised rather than regexped because a dict argument list is
// a sequence of three different shapes (quoted string, parenthesised
// expression, bare word) and their alternation is the whole signal:
// the name is always the odd token, the value always the even one, and
// a regex that just grabbed every quoted string in the action would
// report every argument NAME as English too.
func dictArguments(action string) [][2]string {
	i := strings.Index(action, "dict ")
	if i < 0 {
		return nil
	}
	rest := action[i+len("dict "):]

	type token struct {
		text    string
		literal bool
	}
	var tokens []token
	for p := 0; p < len(rest); {
		switch c := rest[p]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			p++
		case c == '"':
			q := p + 1
			for q < len(rest) && rest[q] != '"' {
				if rest[q] == '\\' {
					q++
				}
				q++
			}
			if q >= len(rest) {
				return nil // unterminated: not something to guess about
			}
			tokens = append(tokens, token{rest[p+1 : q], true})
			p = q + 1
		case c == '(':
			depth, q := 0, p
			for ; q < len(rest); q++ {
				if rest[q] == '(' {
					depth++
				} else if rest[q] == ')' {
					if depth--; depth == 0 {
						break
					}
				}
			}
			if q >= len(rest) {
				return nil
			}
			tokens = append(tokens, token{rest[p : q+1], false})
			p = q + 1
		default:
			q := p
			for q < len(rest) && rest[q] != ' ' && rest[q] != '\t' && rest[q] != '\n' && rest[q] != '\r' {
				q++
			}
			tokens = append(tokens, token{rest[p:q], false})
			p = q
		}
	}

	var out [][2]string
	for j := 0; j+1 < len(tokens); j += 2 {
		name, value := tokens[j], tokens[j+1]
		if !name.literal {
			break // not a dict argument list after all; stop guessing
		}
		if value.literal {
			out = append(out, [2]string{name.text, value.text})
		}
	}
	return out
}

// literalText pulls every run of visible English out of one template:
// the text between tags, and the values of the attributes a person
// reads or hears. Punctuation and digits are dropped — an em dash, a
// full stop and "1–2" are not English.
func literalText(src string) []string {
	s := templateBlock.ReplaceAllString(src, "\x00")
	s = templateAction.ReplaceAllString(s, "\x00")
	var out []string
	keep := func(chunk string) {
		if c := strings.TrimSpace(chunk); c != "" && templateLetter.MatchString(c) {
			out = append(out, strings.Join(strings.Fields(c), " "))
		}
	}
	for _, m := range templateSpokenAttr.FindAllStringSubmatch(s, -1) {
		keep(m[2])
	}
	for _, chunk := range strings.Split(templateTag.ReplaceAllString(s, "\x00"), "\x00") {
		keep(chunk)
	}
	return out
}

// Every word the page templates say out loud goes through P, or is
// named as fixture. This is the gate that catches a new English
// sentence written straight into a template — the one thing the prose
// table's own gates cannot see, because a string nobody registered is
// not a key.
// pageTemplates is every template constant this gate sweeps: the frame,
// the preview widget, the five section bodies, and the two demo pages.
// Built off bodyTemplates() so a page kind added to that table is swept
// the day it lands rather than the day somebody remembers.
func pageTemplates() []struct{ name, src string } {
	out := []struct{ name, src string }{
		{"pageTemplate", pageTemplate},
		{"viewTemplate", viewTemplate},
		{"modalTemplate", modalTemplate},
		{"shellTemplate", shellTemplate},
		{"demoTemplate", demoTemplate},
	}
	for _, body := range bodyTemplates() {
		out = append(out, struct{ name, src string }{body.kind + "Body", body.src})
	}
	return out
}

func TestNoUnregisteredEnglishInThePageTemplates(t *testing.T) {
	var allText, allPairs int
	for _, tt := range pageTemplates() {
		found := literalText(tt.src)
		allText += len(found)
		for _, s := range found {
			if templateFixtures[s] {
				continue
			}
			t.Errorf("%s writes %q literally. If the page is saying it, wrap it in {{P …}} and translate it in prose.go; "+
				"if it is sample data, add it to templateFixtures and say what it is.", tt.name, s)
		}

		// The pass literalText cannot make: the action is nulled before
		// it runs, so a component's label handed over as a dict
		// argument reaches the page without passing anything.
		for _, action := range templateAction.FindAllString(tt.src, -1) {
			for _, kv := range dictArguments(action) {
				allPairs++
				name, value := kv[0], kv[1]
				if dictMachineArgs[name] || dictFixtures[value] || !templateLetter.MatchString(value) {
					continue
				}
				t.Errorf("%s passes %q as %s in a dict. If the page is saying it, wrap it in (P …) and translate it in prose.go; "+
					"if it is a machine's value, its argument name belongs in dictMachineArgs; "+
					"if it is sample data, add it to dictFixtures and say what it is.", tt.name, value, name)
			}
		}
	}
	// The extractors' own self-check. It used to be made per template
	// and named the two that legitimately say nothing of their own;
	// since the split there are five bodies and three of them are all
	// {{P …}} and field references, which is what a well-behaved body
	// looks like. So the check is made over the whole set instead: a
	// tokeniser that has stopped tokenising returns nothing anywhere,
	// and that is what these two numbers catch.
	if allText == 0 {
		t.Error("no literal text found in any page template — the extractor has stopped working, and this gate with it")
	}
	if allPairs == 0 {
		t.Error("no literal dict arguments found in any page template — the tokeniser has stopped working, and this pass with it")
	}
	t.Logf("%d literal runs and %d dict arguments across %d templates", allText, allPairs, len(pageTemplates()))
}

// TestVendoredAxeStaysOutOfTheTree is the other half of the containment
// gate in ui/axe_test.go. That one holds the library's shipped assets;
// this one holds the 369 files the gallery renders. The scanner is
// read off disk by the browser-tagged accessibility drive and injected
// at run time, and that is the only place it is allowed to exist.
func TestVendoredAxeStaysOutOfTheTree(t *testing.T) {
	const marker = "Deque Systems"
	for name, body := range render(t) {
		if strings.Contains(string(body), marker) {
			t.Errorf("%s carries the vendored axe-core: the scanner must not ship with the thing it scans", name)
		}
	}
	for name := range render(t) {
		if strings.Contains(name, "axe") {
			t.Errorf("the tree renders %s, which looks like the vendored scanner", name)
		}
	}
}

// TestEveryFrameTitleIsUniqueOnThePage is WCAG 2.0 A 4.1.2 for the one
// element this page has a hundred and ten of. A frame's title is what a
// screen reader announces on entering it and what a frame list shows;
// eleven frames called "the field sample" is a list that cannot be used
// to get anywhere. The accessibility gate found it (as an incomplete —
// see previewTitle); this holds it without needing a browser.
func TestEveryFrameTitleIsUniqueOnThePage(t *testing.T) {
	titleAttr := regexp.MustCompile(`<iframe[^>]*\stitle="([^"]*)"`)
	for name, body := range render(t) {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		seen := map[string]int{}
		for _, m := range titleAttr.FindAllStringSubmatch(string(body), -1) {
			seen[m[1]]++
		}
		for title, n := range seen {
			if n > 1 {
				t.Errorf("%s has %d frames titled %q — a frame title is an accessible name and has to be unique on the page", name, n, html.UnescapeString(title))
			}
		}
	}
}

// The Shells page lists every shell ui.LayoutNames returns, so a shell
// added to ui arrives here on its own, and with nothing to say about
// itself unless its blurb came with it: an empty paragraph under a
// shell's name, which no other test notices.
func TestEveryShellHasABlurb(t *testing.T) {
	for _, v := range shellViews("", "day", "en") {
		if v.Blurb == "" {
			t.Errorf("the %s shell has no blurb in shellViews", v.Name)
		}
	}
}

// The sign-in screens are the shipped partial, not hand-written markup:
// a gallery screen that is not what the framework renders teaches the
// wrong thing. Each state's frame must carry the partial's own markers,
// and the hand-written screens that stay are the two ui does not ship.
func TestTheSigninScreensAreThePartial(t *testing.T) {
	files := render(t)
	page := string(files[RootTheme()+"/en/"+fileOf("screens")])
	signinKeys := []string{
		"signin-ask", "signin-returning-keymail", "signin-returning-link", "signin-returning-passkey",
		"signin-sent", "signin-sent-unbound", "signin-sent-instead", "signin-continue",
		"signin-problem-address", "signin-problem-keymail",
	}
	for _, key := range signinKeys {
		i := strings.Index(page, `id="`+anchorID("screen", key)+`"`)
		if i < 0 {
			t.Errorf("no screen %s on the Screens page", key)
			continue
		}
		section := page[i:]
		if end := strings.Index(section[1:], `<article class="ds-partial"`); end > 0 {
			section = section[:end+1]
		}
		docs := frameDocs(t, files, section)
		if len(docs) != 1 {
			t.Errorf("screen %s frames %d documents, want 1", key, len(docs))
			continue
		}
		if !strings.Contains(docs[0].Doc, "rst-signin") || !strings.Contains(docs[0].Doc, "rst-stage") {
			t.Errorf("screen %s is not the signin partial in a stage frame", key)
		}
		// A brand column with a name alone is half a card of nothing;
		// the sample brand shows every part an app's can have.
		if !strings.Contains(docs[0].Doc, "rst-signin-mark") || !strings.Contains(docs[0].Doc, "rst-signin-pitch") {
			t.Errorf("screen %s shows a brand with no mark or pitch", key)
		}
	}
	// The stage shell demo frames the same sample app as the screens.
	stage := string(files[RootTheme()+"/en/shells/stage.html"])
	if !strings.Contains(stage, "<p rst-signin-pitch>"+html.EscapeString(galleryBrand["Pitch"].(string))+"</p>") || !strings.Contains(stage, "<div rst-signin-mark>") {
		t.Errorf("the stage shell demo does not show the Screens page's sample brand")
	}
	// Counted exactly: a screen dropped from screenDocs, or a hand-written
	// one that quietly became a stage frame, changes one of these.
	frames := frameDocs(t, files, page)
	stages := 0
	for _, f := range frames {
		if strings.Contains(f.Doc, "<div rst-stage>") {
			stages++
		}
	}
	if len(frames) != len(signinKeys)+2 || stages != len(signinKeys) {
		t.Errorf("the Screens page frames %d screens, %d of them stage frames; want %d, %d", len(frames), stages, len(signinKeys)+2, len(signinKeys))
	}
	// Previews load nothing: the door's module is for a live page.
	for name, body := range files {
		for _, module := range []string{"passkey-signin.mjs", "webauthn.mjs"} {
			if strings.Contains(string(body), module) {
				t.Errorf("%s names %s; a Preview must not load the passkey door", name, module)
			}
		}
	}
	for _, gone := range []string{"/signin/other", "/signin/reset"} {
		if strings.Contains(page, gone) {
			t.Errorf("the Screens page still links %s, which nothing serves", gone)
		}
	}
	if !strings.Contains(page, anchorID("screen", "signin-password")) || !strings.Contains(page, anchorID("screen", "signin-social")) {
		t.Error("the two screens ui does not ship (password, social) are gone; they stay as examples to copy")
	}
}

// sourceBlock finds every source block on a page: the code a reader
// copies, highlighted.
var sourceBlock = regexp.MustCompile(`(?s)<pre class="ds-src[^"]*"[^>]*><code>(.*?)</code></pre>`)

var anyTag = regexp.MustCompile(`<[^>]*>`)

// sourceTexts is every source block in a fragment as a reader sees and
// copies it: the highlighting removed and the entities decoded. Gates
// that look for a route or a tag in the source read this, because
// highlighting splits href="…" into three elements.
func sourceTexts(fragment string) []string {
	var out []string
	for _, m := range sourceBlock.FindAllStringSubmatch(fragment, -1) {
		out = append(out, html.UnescapeString(anyTag.ReplaceAllString(m[1], "")))
	}
	return out
}

var codePanel = regexp.MustCompile(`(?s)<div class="ds-view__code ds-view__code--[ht]">.*?</div>`)

// codePanels cuts a page into its widgets' HTML and Template panels,
// in page order.
func codePanels(page string) []string { return codePanel.FindAllString(page, -1) }

// The text on screen is the text copied: every panel's blocks, with
// the highlighting removed, are exactly the source they stand for, in
// order. That is the formatted rendering, then the call's Source, for a
// partial sample; the formatted markup for a hand-written sample, an
// idiom, a screen or a format; signinSource for a sign-in screen.
// Entities in a sample (the stat band's &euro;) must survive as
// written.
func TestTheTextOnScreenIsTheTextCopied(t *testing.T) {
	files := render(t)
	for _, locale := range []string{"en", "ar"} {
		tmpl := sampleTree(t, locale)
		want := map[string][]string{}
		for _, fam := range families() {
			for _, doc := range fam.Partials {
				var calls, rendered []string
				for i, s := range doc.States {
					html, err := renderSample(tmpl, doc.Name, i, s, locale)
					if err != nil {
						t.Fatal(err)
					}
					if s.Raw == "" {
						c, err := callFor(doc.Name, s, locale)
						if err != nil {
							t.Fatal(err)
						}
						calls = append(calls, c.Source)
					}
					rendered = append(rendered, codeview.Format(string(html)))
					// A partial with a widget per state shows its rendering
					// and then its call, state by state.
					if !doc.Row {
						want[fam.Key] = append(want[fam.Key], rendered...)
						want[fam.Key] = append(want[fam.Key], calls...)
						calls, rendered = nil, nil
					}
				}
				// A grouped partial shows every rendering in its HTML
				// panel, then every call in its Template panel, under the
				// same labels.
				want[fam.Key] = append(want[fam.Key], rendered...)
				want[fam.Key] = append(want[fam.Key], calls...)
			}
		}
		samples := ui.Styleguide()
		names := make([]string, 0, len(samples))
		for name := range samples {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			want["primitives"] = append(want["primitives"], codeview.Format(localMarkup(locale, samples[name])))
		}
		for _, doc := range formatDocs() {
			want["formats"] = append(want["formats"], codeview.Format(formatMarkup(doc, locale)))
		}
		for _, doc := range screenDocs() {
			if doc.Signin != nil {
				want["screens"] = append(want["screens"], signinSource)
			} else {
				want["screens"] = append(want["screens"], codeview.Format(localMarkup(locale, doc.Markup)))
			}
		}
		for kind, blocks := range want {
			page := galleryPage(t, files, RootTheme(), locale, kind)
			var got []string
			for _, panel := range codePanels(page) {
				got = append(got, sourceTexts(panel)...)
			}
			if len(got) != len(blocks) {
				t.Errorf("%s/%s: %d source blocks in the HTML and Template panels, want %d", locale, kind, len(got), len(blocks))
				continue
			}
			for i := range blocks {
				if got[i] != blocks[i] {
					t.Errorf("%s/%s block %d: on screen\n%s\nwant\n%s", locale, kind, i, got[i], blocks[i])
				}
			}
		}
		if locale == "en" {
			if s := strings.Join(sourceTexts(galleryPage(t, files, RootTheme(), "en", "primitives")), "\n"); !strings.Contains(s, "&euro;48,210") {
				t.Error("the stat band's &euro; did not survive as written in its source block")
			}
		}
	}
}

// wrapperPrefixes is the markup wrap puts around a sample for its
// frame. It is the page's container and not the partial's, so it is
// never in the HTML tab, and the placeholder action="#" never reaches a
// clipboard.
var wrapperPrefixes = []string{"<section rst-box>", "<div rst-list>", "<div rst-stats>"}

func TestTheHTMLTabNeverCarriesTheDemoWrapper(t *testing.T) {
	files := render(t)
	for _, name := range galleryFiles(RootTheme(), "en") {
		page := string(files[name])
		for _, text := range sourceTexts(page) {
			if strings.Contains(text, `action="#"`) {
				t.Errorf("%s: a source block carries the placeholder action=\"#\"", name)
			}
		}
	}
	for _, pk := range componentPages() {
		page := galleryPage(t, files, RootTheme(), "en", pk.Kind)
		for i, panel := range codePanels(page) {
			for _, text := range sourceTexts(panel) {
				for _, w := range wrapperPrefixes {
					if strings.HasPrefix(text, w) {
						t.Errorf("%s panel %d: a source block starts with the demo wrapper %s", pk.Kind, i, w)
					}
				}
			}
		}
	}
	// And a wrapped sample says which container it needs above the
	// code in every panel it has: the HTML and the call each go in it,
	// and a reader copying either may never open the other.
	form := galleryPage(t, files, RootTheme(), "en", "form")
	if n := strings.Count(form, `<p class="ds-wrap">Put this inside <code>&lt;section rst-box&gt;&lt;form rst-form&gt;</code>.</p>`); n == 0 {
		t.Error("no wrapped sample on Form says which container it goes in")
	}
	for i, w := range widgetsOf(form) {
		if !strings.Contains(w, `class="ds-wrap"`) {
			continue
		}
		for _, tab := range []string{"h", "t"} {
			if p := panelOf(w, tab); p != "" && !strings.Contains(p, `class="ds-wrap"`) {
				t.Errorf("form widget %d names its container in one panel and not in its %s panel", i, tab)
			}
		}
	}
}

// The grouped panels have no wrapper note: a grouped partial with a
// Wrap would show its frame inside the container and hand the reader
// markup without it.
func TestAGroupedPartialNeedsNoWrapper(t *testing.T) {
	grouped := 0
	for _, fam := range families() {
		for _, doc := range fam.Partials {
			if !doc.Row {
				continue
			}
			grouped++
			if w := wrapperMarkup(doc.Wrap); w != "" {
				t.Errorf("%s is grouped and wrapped in %s; the grouped panels would drop the note saying so. Give the grouped panels the note, or show this partial a widget per state", doc.Name, w)
			}
		}
	}
	if grouped == 0 {
		t.Fatal("no grouped partial in samples.go, so this checked nothing")
	}
}

// A grouped widget's notes name their state in an element of its own,
// with nothing written between the two. A joiner would be copy no
// review saw, and the ASCII colon the notes used to be joined with is
// wrong punctuation in ja, zh-Hans and yue.
func TestAGroupedNoteNamesItsStateApart(t *testing.T) {
	files := render(t)
	notes := 0
	for _, locale := range rastrillo.BaseLocales() {
		for _, fam := range families() {
			page := string(files[RootTheme()+"/"+locale+"/"+fileOf(fam.Key)])
			for _, doc := range fam.Partials {
				if !doc.Row {
					continue
				}
				for _, st := range doc.States {
					if st.Note == "" {
						continue
					}
					notes++
					state, note := proseIn(locale, st.State), proseIn(locale, st.Note)
					want := `<p class="ds-note"><b class="ds-note__state">` + template.HTMLEscapeString(state) + "</b>\n" + template.HTMLEscapeString(note) + "</p>"
					if !strings.Contains(page, want) {
						t.Errorf("%s/%s %s: no note reading %q", locale, fam.Key, doc.Name, want)
					}
					if joined := template.HTMLEscapeString(state + ": " + note); strings.Contains(page, joined) {
						t.Errorf("%s/%s %s: the note is joined to its state as %q", locale, fam.Key, doc.Name, joined)
					}
				}
			}
		}
	}
	if notes == 0 {
		t.Fatal("no grouped partial carries a note, so this checked nothing")
	}
}

// darkHalf is lightHalf's other side: the second argument of a
// whole-value light-dark(<light>, <dark>), split at the top-level comma.
func darkHalf(v string) string {
	const prefix = "light-dark("
	if !strings.HasPrefix(v, prefix) || !strings.HasSuffix(v, ")") {
		return v
	}
	inner, depth := v[len(prefix):len(v)-1], 0
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				return strings.TrimSpace(inner[i+1:])
			}
		}
	}
	return v
}

var highlightRule = regexp.MustCompile(`(?m)^(ds-[tavxs]) \{ color: var\((--rst-[a-z0-9-]+)\); \}`)

// Every highlight colour reaches 4.5:1 against the code block's
// --rst-surface, in every theme and both schemes, resolved from the
// themes' own light-dark() pairs. The axe leg checks the rendered
// cascade; this checks every pair, including the ones a page with no
// such token on it would never show axe.
func TestHighlightColoursPassAgainstTheCodeBackground(t *testing.T) {
	pairs := map[string]string{}
	for _, m := range highlightRule.FindAllStringSubmatch(string(GalleryCSS()), -1) {
		pairs[m[1]] = m[2]
	}
	if len(pairs) != 5 {
		t.Fatalf("gallery.css colours %d highlight elements, want 5: %v", len(pairs), pairs)
	}
	for _, theme := range ui.ThemeNames() {
		raw, _ := ui.ThemeCSS(theme)
		body, err := blockBody(string(raw), ":root {")
		if err != nil {
			t.Fatal(err)
		}
		values := map[string]string{}
		for _, m := range declPattern.FindAllStringSubmatch(body, -1) {
			values[m[1]] = strings.TrimSpace(m[2])
		}
		for scheme, half := range map[string]func(string) string{"light": lightHalf, "dark": darkHalf} {
			bg := half(values["--rst-surface"])
			for el, token := range pairs {
				fg := half(values[token])
				r, err := ui.ContrastRatio(fg, bg)
				if err != nil {
					t.Errorf("%s %s %s (%s on %s): %v", theme, scheme, el, fg, bg, err)
					continue
				}
				if r < 4.5 {
					t.Errorf("%s %s: %s is %s (%s) on %s, %.2f:1, under 4.5:1", theme, scheme, el, token, fg, bg, r)
				}
			}
		}
	}
}

// A block marked data-ds-nocopy is an illustration, what a script
// writes at run time and not markup to paste, and it is the only kind
// of block that gets no copy button. So it may sit only on a sample
// marked Illustration, which has no call.
func TestOnlyAnIllustrationRefusesTheCopyButton(t *testing.T) {
	files := render(t)
	for _, pk := range componentPages() {
		page := galleryPage(t, files, RootTheme(), "en", pk.Kind)
		want := 0
		for _, fam := range families() {
			if fam.Key != pk.Kind {
				continue
			}
			for _, doc := range fam.Partials {
				for _, s := range doc.States {
					if s.Illustration {
						want++
						if s.Raw == "" {
							t.Errorf("%s (%s) is an illustration with data; an illustration is markup no call produces", doc.Name, s.State)
						}
					}
				}
			}
		}
		if got := strings.Count(page, `<pre class="ds-src rst-mono" tabindex="0" data-ds-nocopy>`); got != want {
			t.Errorf("%s: %d blocks refuse a copy button, want %d", pk.Kind, got, want)
		}
		for _, w := range widgetsOf(page) {
			if strings.Contains(w, "data-ds-nocopy") && panelOf(w, "t") != "" {
				t.Errorf("%s: an illustration's widget carries a template call", pk.Kind)
			}
		}
	}
	// Read form-foot's page off the table: it moved from Form to Choices
	// and actions once, and a page name written here would have had the
	// leg checking a page the illustration is not on.
	var footPage string
	for _, fam := range families() {
		for _, doc := range fam.Partials {
			if doc.Name == "form-foot" {
				footPage = fam.Key
			}
		}
	}
	if footPage == "" {
		t.Fatal("no family holds form-foot")
	}
	if !strings.Contains(galleryPage(t, files, RootTheme(), "en", footPage), "data-ds-nocopy") {
		t.Error("form-foot's Working state is not marked as an illustration")
	}
}

// Every page that frames examples opens by saying, once, that the
// examples are live and their links go nowhere. That replaced a callout
// and four notes saying the same at length, and Shells, which frames
// whole pages of the tree, does not say it.
func TestTheFramedPagesOpenWithThePlainSentence(t *testing.T) {
	files := render(t)
	live := proseIn("en", "Each example is live, but its links go nowhere.")
	components := map[string]bool{}
	for _, pk := range componentPages() {
		components[pk.Kind] = true
	}
	for _, pk := range pageKinds() {
		page := galleryPage(t, files, RootTheme(), "en", pk.Kind)
		framed := components[pk.Kind] || pk.Kind == "primitives" || pk.Kind == "formats" || pk.Kind == "screens"
		if got := strings.Count(page, live); framed != (got == 1) || got > 1 {
			t.Errorf("%s says %q %d times, want %d", pk.Kind, live, got, map[bool]int{true: 1}[framed])
		}
		// <div rst-callout is a live callout: in a source block the < is &lt;.
		if strings.Contains(page, `<div rst-callout`) && pk.Kind != "primitives" && pk.Kind != "screens" {
			t.Errorf("%s still opens with a callout", pk.Kind)
		}
	}
	gs := galleryPage(t, files, RootTheme(), "en", "getting-started")
	snippet := `<link rel="stylesheet" href="tokens.css">` + "\n" + `<link rel="stylesheet" href="theme-` + RootTheme() + `.css">`
	if texts := sourceTexts(gs); !slices.Contains(texts, snippet) {
		t.Errorf("Getting started has no copyable link snippet %q; its source blocks are %q", snippet, texts)
	}
}

var (
	mainRegion = regexp.MustCompile(`(?s)<main rst-shell-main id="main">(.*)</main>`)
	headingTag = regexp.MustCompile(`<h([1-6])\b[^>]*>(.*?)</h[1-6]>`)
	titleTag   = regexp.MustCompile(`<title>([^<]*)</title>`)
)

// Every page's main opens with an <h1> that is its own topic, no two
// pages in a directory share one, and no heading skips a level: the
// outline a screen reader lists is the page's real structure. The
// pages used to share one <h1>, the gallery's name, with the
// real title an <h2> further down.
func TestEveryPagesH1IsItsOwnTitle(t *testing.T) {
	files := render(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			seen := map[string]string{}
			for _, pk := range pageKinds() {
				name := theme + "/" + locale + "/" + pk.File
				m := mainRegion.FindStringSubmatch(string(files[name]))
				if m == nil {
					t.Errorf("%s: no main", name)
					continue
				}
				hs := headingTag.FindAllStringSubmatch(m[1], -1)
				if len(hs) == 0 || hs[0][1] != "1" {
					t.Errorf("%s: main does not open with an h1", name)
					continue
				}
				if want := template.HTMLEscapeString(proseIn(locale, pk.Title)); hs[0][2] != want {
					t.Errorf("%s: the h1 is %q, want the page's own title %q", name, hs[0][2], want)
				}
				if other, dup := seen[hs[0][2]]; dup {
					t.Errorf("%s and %s share the h1 %q", other, name, hs[0][2])
				}
				seen[hs[0][2]] = name
				level := 1
				for _, h := range hs[1:] {
					n := int(h[1][0] - '0')
					if n == 1 {
						t.Errorf("%s: a second h1 in main, %q", name, h[2])
					}
					if n > level+1 {
						t.Errorf("%s: %q is an h%d after an h%d; the outline skips a level", name, h[2], n, level)
					}
					level = n
				}
			}
		}
	}
}

// Every document title and frame name uses the separators copy review
// approved, which replaced an em dash a screen reader announces or
// swallows depending on its settings: " · " between a page, the site
// and the theme, and ", " before a frame's state.
func TestTitlesUseTheApprovedSeparators(t *testing.T) {
	files := render(t)
	for _, pk := range pageKinds() {
		name := RootTheme() + "/en/" + pk.File
		m := titleTag.FindStringSubmatch(string(files[name]))
		if want := template.HTMLEscapeString(docTitle(proseIn("en", pk.Title), "Rastrillo Design System", RootTheme())); m == nil || m[1] != want {
			t.Errorf("%s: <title> %v, want %q", name, m, want)
		}
	}
	if got := docTitle("Form", "Rastrillo Design System", "day"); got != "Form · Rastrillo Design System · day" {
		t.Errorf("docTitle gives %q", got)
	}
	if got := docTitle("The modal route", "Rastrillo Design System", ""); got != "The modal route · Rastrillo Design System" {
		t.Errorf("docTitle with no theme gives %q", got)
	}
	if got := previewTitle("en", "field-text", "Required"); got != "field-text sample standalone preview, Required" {
		t.Errorf("previewTitle gives %q", got)
	}
}

var stateLabel = regexp.MustCompile(`<p class="ds-state">([^<]*)</p>`)

// No title, frame name or state label anywhere in the tree carries an
// em dash, in any language. The state labels used to, and they reach a
// frame's name through its qualifier, so replacing the separators alone
// left "Working — what rastrillo.js writes" in a frame title.
//
// Each kind is counted, because a pattern that stopped matching after a
// markup change would read nothing and pass.
func TestNoTitleOrStateLabelCarriesAnEmDash(t *testing.T) {
	frameTitle := regexp.MustCompile(`<iframe[^>]*\stitle="([^"]*)"`)
	noteState := regexp.MustCompile(`<b class="ds-note__state">([^<]*)</b>`)
	kinds := map[string]*regexp.Regexp{"title": titleTag, "frame name": frameTitle, "state label": stateLabel, "note's state": noteState}
	read := map[string]int{}
	for name, body := range render(t) {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		for what, re := range kinds {
			for _, m := range re.FindAllStringSubmatch(string(body), -1) {
				read[what]++
				if strings.Contains(m[1], "—") {
					t.Errorf("%s: the %s %q carries an em dash", name, what, m[1])
				}
			}
		}
	}
	for what := range kinds {
		if read[what] == 0 {
			t.Errorf("no %s anywhere in the tree, so this read none", what)
		}
	}
}

var (
	shellRoot = regexp.MustCompile(`<div rst-shell-sidebar="([a-z]+)">`)
	backLink  = regexp.MustCompile(`<a rst-skip href="#main">[^<]*</a>\n<div rst-shell-back><a href="([^"]*)" rel="up" aria-label="([^"]*)">([^<]*)</a>`)
	prefsCard = regexp.MustCompile(`(?s)<details rst-dropdown class="ds-prefs" id="ds-prefs" name="ds-prefs"><summary aria-label="([^"]*)">(.*?)</summary><div rst-dropdown-menu>(.*?)</div></details>`)
	barCtl    = regexp.MustCompile(`(?s)<div class="ds-top__controls">(.*?)</header>`)
	indexNav  = regexp.MustCompile(`(?s)<nav class="ds-index" rst-shell-nav aria-label="([^"]*)">(.*?)</nav>`)
	schemeVal = regexp.MustCompile(`data-ds-scheme="([a-z]+)"`)
)

// The gallery is the sidebar layout an app is scaffolded with,
// attribute for attribute, so every shell rule in tokens.css and
// shell.css applies to it and the gallery re-implements none of the
// phone navigation: the Overview is the index, every other page a
// content page whose back control comes first after the skip link.
// The index's own pieces are on the Overview alone, because on any
// other page they would show at no width.
func TestTheGalleryIsTheShippedShell(t *testing.T) {
	files := render(t)
	for name, body := range files {
		if strings.HasSuffix(name, ".html") && strings.Contains(string(body), "rst-shell-chrome") {
			t.Errorf("%s writes the retired drawer, rst-shell-chrome", name)
		}
	}
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			tr := translator(locale)
			label := tr("rastrillo.ui.shell_up_label")
			for _, pk := range pageKinds() {
				name := theme + "/" + locale + "/" + pk.File
				page := string(files[name])
				index := pk.Kind == "overview"
				want := map[bool]string{true: "index", false: "page"}[index]
				if m := shellRoot.FindAllStringSubmatch(page, -1); len(m) != 1 || m[0][1] != want {
					t.Errorf("%s: shell root %v, want one rst-shell-sidebar=%q", name, m, want)
				}
				backs := backLink.FindAllStringSubmatch(page, -1)
				if n := strings.Count(page, "<div rst-shell-back>"); index && n != 0 || !index && (n != 1 || len(backs) != 1) {
					t.Errorf("%s: %d back controls (%d right after the skip link), want %d", name, n, len(backs), map[bool]int{false: 1}[index])
				} else if !index {
					if aria := template.HTMLEscapeString(tr("rastrillo.ui.shell_up", "name", label)); backs[0][2] != aria || backs[0][3] != template.HTMLEscapeString(label) {
						t.Errorf("%s: the back control reads %q named %q, want %q named %q", name, backs[0][3], backs[0][2], label, aria)
					}
				}
				for _, piece := range []string{`<h1 rst-shell-title>`, `<p class="ds-index-lead">`, `<nav class="ds-index"`} {
					if strings.Contains(page, piece) != index {
						t.Errorf("%s: %s present=%v; it belongs on the Overview and nowhere else", name, piece, !index)
					}
				}
				// The phone's display settings: one menu on every page, in
				// the index's header row beside the heading, and at the
				// inline end of a content page's back strip. The foot that
				// used to hold them on the index is gone.
				if strings.Contains(page, "<div rst-shell-rail-foot") {
					t.Errorf("%s: the rail still has a foot; the controls are in the display settings menu", name)
				}
				if n := strings.Count(page, `class="ds-prefs"`); n != 1 {
					t.Errorf("%s: %d display settings menus, want one", name, n)
				}
				where := `<div rst-shell-back><a `
				if index {
					where = `<h1 rst-shell-title><span></span><span>` + template.HTMLEscapeString(proseIn(locale, "Rastrillo Design System")) + `</span></h1>` + "\n" + `<details rst-dropdown class="ds-prefs"`
				}
				if !strings.Contains(page, where) {
					t.Errorf("%s: the display settings menu is not where a phone looks for it (%s)", name, where)
				}
				if !index {
					strip := page[strings.Index(page, "<div rst-shell-back>"):]
					if strings.Index(strip, `class="ds-prefs"`) > strings.Index(strip, "</div>\n") {
						t.Errorf("%s: the display settings menu is not inside the back strip", name)
					}
				}
				for _, want := range []string{
					`<link rel="stylesheet" href="` + assetHref("shell.css") + `">`,
					`<script defer blocking="render" src="` + assetHref("shell.js") + `"></script>`,
				} {
					if !strings.Contains(page, want) {
						t.Errorf("%s: no %s; the slide, Back through history and the focus return are shell.css and shell.js", name, want)
					}
				}
			}
		}
	}
}

// Every content page's back control returns to its own row on the
// index: index.html#nav-<kind>, a fragment naming a link inside the
// rows nav whose href is that very page. The rows are the sections
// the tree lists, in its order, then Demos and the tree's demo links.
func TestEveryWayUpNamesItsRow(t *testing.T) {
	files := render(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			overview := galleryPage(t, files, theme, locale, "overview")
			m := indexNav.FindStringSubmatch(overview)
			if m == nil {
				t.Fatalf("%s/%s: no rows nav on the Overview", theme, locale)
			}
			if want := template.HTMLEscapeString(translator(locale)("rastrillo.ui.shell_up_label")); m[1] != want {
				t.Errorf("%s/%s: the rows nav is labelled %q, want the back control's word %q, so Back to it lands on a list of that name", theme, locale, m[1], want)
			}
			rows := m[2]
			for _, pk := range pageKinds() {
				if pk.Kind == "overview" {
					continue
				}
				page := galleryPage(t, files, theme, locale, pk.Kind)
				b := backLink.FindStringSubmatch(page)
				href := pageHref(mountPath, theme, locale, pk.File)
				if want := indexHref(mountPath, theme, locale) + "#nav-" + pk.Kind; b == nil || b[1] != want {
					t.Errorf("%s/%s/%s: way up %v, want %s", theme, locale, pk.File, b, want)
				}
				if row := `<a id="nav-` + pk.Kind + `" href="` + href + `">`; !strings.Contains(rows, row) {
					t.Errorf("%s/%s: no row %s", theme, locale, row)
				}
			}
			// The same sections as the tree, in the same order.
			var tree, listed []string
			for _, g := range railSections(railOf(t, "overview", overview)) {
				tree = append(tree, g.Title)
			}
			for _, r := range regexp.MustCompile(`<a id="nav-[^"]+" href="[^"]*">([^<]*)</a>`).FindAllStringSubmatch(rows, -1) {
				listed = append(listed, r[1])
			}
			if want := tree[1 : len(tree)-1]; strings.Join(listed, "|") != strings.Join(want, "|") {
				t.Errorf("%s/%s: rows %v, want the tree's sections but the Overview and Demos, %v", theme, locale, listed, want)
			}
			if !strings.Contains(rows, `<p rst-shell-group>`+tree[len(tree)-1]+`</p>`) {
				t.Errorf("%s/%s: the rows do not end with the Demos group", theme, locale)
			}
		}
	}
}

// The phone index's Demos rows open a new tab, and say so to a screen
// reader in the words the Overview's own demo link uses: a reader who
// is not told finds Back dead and their filter gone.
func TestThePhoneIndexSaysItsDemosOpenANewTab(t *testing.T) {
	files := render(t)
	blank := regexp.MustCompile(`<a href="[^"]*" target="_blank" rel="noopener">(.*?)</a>`)
	for _, locale := range rastrillo.BaseLocales() {
		m := indexNav.FindStringSubmatch(galleryPage(t, files, RootTheme(), locale, "overview"))
		if m == nil {
			t.Fatalf("%s: no rows nav on the Overview", locale)
		}
		rows := blank.FindAllStringSubmatch(m[2], -1)
		if len(rows) == 0 {
			t.Fatalf("%s: no Demos row opens a new tab, so this checked nothing", locale)
		}
		say := `<span class="rst-sr-only"> (` + template.HTMLEscapeString(proseIn(locale, "opens in a new tab")) + `)</span>`
		for _, r := range rows {
			if !strings.HasSuffix(r[1], say) {
				t.Errorf("%s: the Demos row %q opens a new tab without saying %s", locale, r[1], say)
			}
		}
	}
}

// Every page writes its controls twice, in the bar for a wide screen
// and in the display settings menu for a phone, and only one is ever
// shown. The two must not drift when the next control is added to one:
// same themes, same schemes, same languages, in the same order, and no
// fragment on either, because gallery.js adds the reader's place to
// both at the moment of the click. Neither carries an id, since an id
// written twice is two elements one fragment cannot both reach. The
// menu's button is an icon, so its name is the approved string, and
// the icon beside it is decoration.
func TestTheTwoCopiesOfTheControlsAgree(t *testing.T) {
	files := render(t)
	for _, theme := range ui.ThemeNames() {
		for _, locale := range rastrillo.BaseLocales() {
			for _, pk := range pageKinds() {
				page := galleryPage(t, files, theme, locale, pk.Kind)
				where := theme + "/" + locale + "/" + pk.File
				card, bar := prefsCard.FindStringSubmatch(page), barCtl.FindStringSubmatch(page)
				if card == nil || bar == nil {
					t.Fatalf("%s: display settings found %v, bar found %v", where, card != nil, bar != nil)
				}
				if want := template.HTMLEscapeString(proseIn(locale, "Display settings")); card[1] != want {
					t.Errorf("%s: the display settings button is named %q, want %q", where, card[1], want)
				}
				if !strings.HasPrefix(card[2], `<svg class="icon"`) || !strings.Contains(card[2], `aria-hidden="true"`) || strings.Contains(card[2], "<span") {
					t.Errorf("%s: the display settings button is not the bare, hidden icon its name stands for: %s", where, card[2])
				}
				// A cog, Lucide's settings: the glyph most apps put on a
				// settings button, so a reader finds it without its name.
				if !strings.Contains(card[2], `<circle cx="12" cy="12" r="3"/>`) || !strings.Contains(card[2], `<path d="M9.671 4.136`) {
					t.Errorf("%s: the display settings button is not the cog: %s", where, card[2])
				}
				ch, bh := anchorHref.FindAllStringSubmatch(card[3], -1), anchorHref.FindAllStringSubmatch(bar[1], -1)
				if len(ch) == 0 || len(ch) != len(bh) {
					t.Errorf("%s: %d links in the menu, %d in the bar", where, len(ch), len(bh))
					continue
				}
				for i := range ch {
					if strings.Contains(bh[i][1], "#") || ch[i][1] != bh[i][1] {
						t.Errorf("%s link %d: menu %s, bar %s; want the same address and no fragment", where, i, ch[i][1], bh[i][1])
					}
				}
				if a, b := schemeVal.FindAllString(card[3], -1), schemeVal.FindAllString(bar[1], -1); strings.Join(a, " ") != strings.Join(b, " ") || len(a) != 3 {
					t.Errorf("%s: scheme buttons %v in the menu, %v in the bar", where, a, b)
				}
				for what, html := range map[string]string{"menu": card[3], "bar": bar[1]} {
					if elementID.MatchString(html) {
						t.Errorf("%s: the %s's controls carry an id", where, what)
					}
				}
			}
		}
	}
}

// The filter box carries the search icon at its inline start, drawn by
// the icon set and hidden from the accessible name, which is the
// field's label.
func TestTheFilterBoxCarriesTheSearchIcon(t *testing.T) {
	files := render(t)
	box := regexp.MustCompile(`(?s)<search class="ds-search">(.*?)</search>`)
	for _, pk := range pageKinds() {
		m := box.FindStringSubmatch(galleryPage(t, files, RootTheme(), "en", pk.Kind))
		if m == nil {
			t.Fatalf("%s: no filter box", pk.File)
		}
		icon, input := strings.Index(m[1], string(rastrillo.Icon("search"))), strings.Index(m[1], "<input")
		if icon < 0 || input < icon {
			t.Errorf("%s: the filter box has no search icon before its field: %s", pk.File, m[1])
		}
	}
}

// No page asks to be prerendered. The gallery is static files, served
// by a site with no headers file, and an inline speculation ruleset
// would need a CSP the framework deliberately avoids; reading down the
// index would also fetch pages of up to ~120 KB nobody opens, on a
// phone's data. The slide and the focus return work without it.
func TestNoGalleryPageAsksForPrerender(t *testing.T) {
	for name, body := range render(t) {
		if strings.Contains(string(body), "speculationrules") || strings.Contains(string(body), "_speculation-rules") {
			t.Errorf("%s asks for prerendering", name)
		}
	}
}

// Every synonym names an anchor that exists, and rides on the rail
// link to it. A synonym whose anchor was renamed would leave its words
// pointing at nothing, and a reader typing "checkbox" would see No
// matches again.
func TestEverySearchTermNamesAnAnchor(t *testing.T) {
	files := render(t)
	var all, rail string
	for _, name := range galleryFiles(RootTheme(), "en") {
		all += string(files[name])
	}
	rail = railOf(t, "overview", galleryPage(t, files, RootTheme(), "en", "overview"))
	for id, terms := range searchTerms {
		if !strings.Contains(all, `id="`+id+`" data-ds-anchor`) {
			t.Errorf("searchTerms names %q, which no page anchors", id)
		}
		if !regexp.MustCompile(`<a href="[^"]*#` + regexp.QuoteMeta(id) + `"[^>]* data-ds-terms="` + regexp.QuoteMeta(terms) + `"`).MatchString(rail) {
			t.Errorf("the rail link to %s does not carry its terms %q", id, terms)
		}
	}
	if len(searchTerms) == 0 {
		t.Fatal("no search terms")
	}
}

// No page carries a page-wide view switcher, and gallery.js neither
// draws one nor reads the view it used to remember. Each example's own
// tabs are the one view control. A script that still applied a stored
// rst-ds-view with no control left to change it would open every page
// in the view a reader once chose, with no way back.
func TestNoPageCarriesAPageWideViewSwitcher(t *testing.T) {
	files := render(t)
	pages := 0
	for name, b := range files {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		pages++
		if page := string(b); strings.Contains(page, "ds-viewall") || strings.Contains(page, "data-ds-view=") {
			t.Errorf("%s carries the page-wide view switcher", name)
		}
	}
	if pages == 0 {
		t.Fatal("no pages rendered, so this checked nothing")
	}
	for name, src := range map[string]string{"gallery.css": string(GalleryCSS()), "gallery.js": string(GalleryJS())} {
		for _, gone := range []string{"ds-viewall", "rst-ds-view", "data-ds-view", "dsView"} {
			if strings.Contains(src, gone) {
				t.Errorf("%s still mentions %s, which only the page-wide switcher used", name, gone)
			}
		}
	}
}

// A section's anchor id is the same in every theme and locale, because
// it is built from English: that is what lets a switch keep the reader
// on the section they were reading, and a link into the gallery survive
// a change of language.
func TestAnchorIDsAreTheSameInEveryThemeAndLocale(t *testing.T) {
	files := render(t)
	for _, pk := range pageKinds() {
		var want string
		for _, m := range anchorMarker.FindAllStringSubmatch(galleryPage(t, files, RootTheme(), "en", pk.Kind), -1) {
			want += m[1] + " "
		}
		for _, theme := range ui.ThemeNames() {
			for _, locale := range rastrillo.BaseLocales() {
				var got string
				for _, m := range anchorMarker.FindAllStringSubmatch(galleryPage(t, files, theme, locale, pk.Kind), -1) {
					got += m[1] + " "
				}
				if got != want {
					t.Errorf("%s/%s/%s: anchors differ from %s/en's", theme, locale, pk.File, RootTheme())
				}
			}
		}
	}
}

// Two states of one partial that render the same bytes are one state
// shown twice, which is what status-pill's "Default tone (neutral)"
// and "neutral" were. Only byte-identical output counts: badge's quiet
// default renders differently from its neutral and stays.
func TestNoTwoStatesOfAPartialRenderAlike(t *testing.T) {
	tmpl := sampleTree(t, "en")
	for _, fam := range families() {
		for _, doc := range fam.Partials {
			seen := map[string]string{}
			for i, s := range doc.States {
				html, err := renderSample(tmpl, doc.Name, i, s, "en")
				if err != nil {
					t.Fatal(err)
				}
				if other, dup := seen[string(html)]; dup {
					t.Errorf("%s: %q and %q render the same bytes", doc.Name, other, s.State)
				}
				seen[string(html)] = s.State
			}
		}
	}
}

// TestProseDraftsAreStillDrafts is the gate on proseDrafts: an entry is
// a key the page renders, with every one of its eleven translations
// still the English, and nothing else. A key translated in one
// language has left the drafts and must leave the set, or the leak
// gate above goes on not checking a translation that exists. An entry
// nothing renders is a draft of nothing.
func TestProseDraftsAreStillDrafts(t *testing.T) {
	rendered := map[string]bool{}
	for _, k := range proseKeysRendered(t) {
		rendered[k] = true
	}
	for key := range proseDrafts {
		row, ok := prose[key]
		if !ok {
			t.Errorf("proseDrafts names %q, which prose.go does not carry", key)
			continue
		}
		if !rendered[key] {
			t.Errorf("proseDrafts names %q, which nothing on the page renders", key)
		}
		for _, locale := range nonEnglish() {
			if row[locale] != key {
				t.Errorf("proseDrafts names %q, and its %s translation is %q, not the English: take it out of the set", key, locale, row[locale])
			}
		}
	}
}

// TestEverySamplePictureIsUsedOnce holds sampleImages to the tree: every
// route it maps is a picture some sample shows, every picture under
// samples/ is mapped by exactly one route, and every preview that shows
// one loads the hashed asset rather than the route.
func TestEverySamplePictureIsUsedOnce(t *testing.T) {
	files := render(t)
	assets := galleryAssets()
	byAsset := map[string]int{}
	for route, asset := range sampleImages {
		byAsset[asset]++
		if _, ok := assets[asset]; !ok {
			t.Errorf("sampleImages maps %s to %s, which is not a shipped asset", route, asset)
		}
	}
	for name := range assets {
		if strings.HasSuffix(name, ".svg") && byAsset[name] != 1 {
			t.Errorf("the sample picture %s is mapped by %d routes, want one", name, byAsset[name])
		}
	}
	// The HTML tab keeps the route: that is what a reader copies.
	var shown strings.Builder
	for _, pk := range componentPages() {
		for _, text := range sourceTexts(galleryPage(t, files, RootTheme(), "en", pk.Kind)) {
			shown.WriteString(text)
		}
	}
	for route := range sampleImages {
		if !strings.Contains(shown.String(), `src="`+route+`"`) {
			t.Errorf("no sample source on a component page shows %s; delete it from sampleImages", route)
		}
	}
	var previews, pictures int
	for _, name := range galleryFiles(RootTheme(), "en") {
		for _, fd := range frameDocs(t, files, string(files[name])) {
			if !isPreviewDoc(fd.Doc) {
				continue
			}
			previews++
			for route := range sampleImages {
				if strings.Contains(fd.Doc, `src="`+route+`"`) {
					t.Errorf("preview %s still loads %s, which this site does not serve", fd.Name, route)
				}
			}
			for _, m := range regexp.MustCompile(`src="([^"]*\.svg)"`).FindAllStringSubmatch(fd.Doc, -1) {
				pictures++
				if _, ok := files[strings.TrimPrefix(m[1], mountPrefix)]; !ok {
					t.Errorf("preview %s loads %s, which is not in the tree", fd.Name, m[1])
				}
			}
		}
	}
	if previews == 0 || pictures == 0 {
		t.Fatalf("%d previews with %d sample pictures between them; the gate is checking nothing", previews, pictures)
	}
}
