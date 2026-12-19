package onscreen

import (
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// doctype starts a whole page, the only kind WritePage changes.
const doctype = "<!doctype html>"

// written is a whole page whose body is page, as WritePage writes it,
// less the doctype.
func written(t *testing.T, page string) string {
	t.Helper()
	var out strings.Builder
	if err := WritePage(&out, []byte(doctype+page)); err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(out.String(), doctype)
}

// lazyImages is count lazy images, numbered from 1 in their src.
func lazyImages(count int) string {
	var page strings.Builder
	for number := 1; number <= count; number++ {
		fmt.Fprintf(&page, `<img src="/%d.jpg" loading="lazy">`, number)
	}
	return page.String()
}

func eagerImage(number int) string {
	return fmt.Sprintf(`<img src="/%d.jpg" loading="eager">`, number)
}

func plainImage(number int) string {
	return fmt.Sprintf(`<img src="/%d.jpg">`, number)
}

func TestAPageLoadsItsFirstEightImagesEagerly(t *testing.T) {
	got := written(t, lazyImages(10))
	var want strings.Builder
	for number := 1; number <= 8; number++ {
		want.WriteString(eagerImage(number))
	}
	want.WriteString(`<img src="/9.jpg" loading="lazy">`)
	want.WriteString(`<img src="/10.jpg" loading="lazy">`)
	if got != want.String() {
		t.Errorf("got  %s\nwant %s", got, want.String())
	}
}

func TestImagesThatWereNeverLazyCountTowardTheEight(t *testing.T) {
	var page, want strings.Builder
	for number := 1; number <= 7; number++ {
		page.WriteString(plainImage(number))
		want.WriteString(plainImage(number))
	}
	page.WriteString(`<img src="/8.jpg" loading="lazy">`)
	page.WriteString(`<img src="/9.jpg" loading="lazy">`)
	want.WriteString(eagerImage(8))
	want.WriteString(`<img src="/9.jpg" loading="lazy">`)
	if got := written(t, page.String()); got != want.String() {
		t.Errorf("got  %s\nwant %s", got, want.String())
	}
}

func TestOnlyTheLazyValueChanges(t *testing.T) {
	for _, test := range []struct{ page, want string }{
		{`<img src="a.jpg" alt="A" loading="lazy" decoding="async">`,
			`<img src="a.jpg" alt="A" loading="eager" decoding="async">`},
		{`<p>Before</p><img loading=lazy src="a.jpg"><p>After</p>`,
			`<p>Before</p><img loading=eager src="a.jpg"><p>After</p>`},
		{"<img\n  src=\"a.jpg\"\n  LOADING = 'Lazy'\n  alt=\"\">",
			"<img\n  src=\"a.jpg\"\n  LOADING = 'eager'\n  alt=\"\">"},
		{`<img src=/photo.jpg loading="lazy"/>`,
			`<img src=/photo.jpg loading="eager"/>`},
		{`<img src="a.jpg" loading="lazy" loading="lazy">`,
			`<img src="a.jpg" loading="eager" loading="lazy">`},
	} {
		if got := written(t, test.page); got != test.want {
			t.Errorf("WritePage(%s)\n got %s\nwant %s",
				test.page, got, test.want)
		}
	}
}

func TestEverySpellingTheBrowserReadsAsLazyBecomesEager(t *testing.T) {
	for _, page := range []string{
		`<IMG SRC="a.jpg" LOADING="LAZY">`,
		`<img src="a.jpg" loading=lazy>`,
		`<img src="a.jpg" loading='lazy'>`,
		`<img src="a.jpg" Loading="Lazy">`,
		`<img/loading="lazy"/src="a.jpg">`,
		`<img src="a.jpg" loading = "lazy">`,
		"<img src=\"a.jpg\"\tloading=\"lazy\">",
		`<img src="a.jpg" loading="lazy" loading="eager">`,
		`<img src="a.jpg" loading="&#108;azy">`,
		`<img src="a.jpg" loading="lazy"=x>`,
		`<img src="a.jpg" sizes="100vw" loading="lazy">`,
		`<img src="a.jpg" sizes=" auto, 50vw" loading="lazy">`,
		`<picture><source srcset="/a.webp"><img loading="lazy"></picture>`,
		`<picture><source data-srcset="/a.webp"></picture>` +
			`<img src="a.jpg" loading="lazy">`,
		`<video><source data-src="/clip.mp4"></video>` +
			`<img src="a.jpg" loading="lazy">`,
		`<img src="a.jpg" data-id="7" loading="lazy">`,
	} {
		got := written(t, page)
		if read := loadingRead(got); read != "eager" {
			t.Errorf("WritePage(%s) = %s, which loads %q; want eager",
				page, got, read)
		}
	}
}

// loadingRead is the loading value the browser reads on a page's
// first img: the first loading attribute's, as the tokenizer keeps it.
func loadingRead(page string) string {
	tokenizer := html.NewTokenizer(strings.NewReader(page))
	for tokenizer.Next() != html.ErrorToken {
		token := tokenizer.Token()
		if token.Data != "img" {
			continue
		}
		for _, attribute := range token.Attr {
			if attribute.Key == "loading" {
				return attribute.Val
			}
		}
		return ""
	}
	return ""
}

func TestWhatTheBrowserDoesNotReadAsLazyStays(t *testing.T) {
	for _, page := range []string{
		`<img src="a.jpg" loading="eager">`,
		`<img src="a.jpg" loading="lazyish">`,
		`<img src="a.jpg" loading=lazy/>`,
		`<img src="a.jpg" data-loading="lazy">`,
		`<img src="a.jpg" alt='loading="lazy"'>`,
		`<img src="a.jpg" loading="eager" loading="lazy">`,
		`<imgs src="a.jpg" loading="lazy">`,
		`<iframe src="/a" loading="lazy"></iframe>`,
		`<img data-src="/hero.jpg" loading="lazy" alt="Cover">`,
		`<img loading="lazy" data-lazy-src="/hero.jpg">`,
		`<img src="/blur.jpg" loading="lazy" data-lazy-src="/hero.jpg">`,
		`<img src="/blur.jpg" loading="lazy" DATA-ORIGINAL="/hero.jpg">`,
		`<img loading="lazy" data-url="/hero.jpg">`,
		`<img src="" loading="lazy">`,
		`<picture><source data-srcset="/a.webp"><img loading="lazy">` +
			`</picture>`,
		`<picture><source data-srcset="/a.webp">` +
			`<template><picture></picture></template>` +
			`<img loading="lazy"></picture>`,
		`<img src="/blur.jpg" data-srcset="/a.jpg 1x" loading="lazy">`,
		`<p>loading="lazy"</p>`,
	} {
		if got := written(t, page); got != page {
			t.Errorf("WritePage(%s) = %s; want it unchanged", page, got)
		}
	}
}

func TestMarkupThatOnlyLooksLikeAnImageStays(t *testing.T) {
	image := `<img src="a.jpg" loading="lazy">`
	for _, page := range []string{
		`<script>const tile = '` + image + `';</script>`,
		`<SCRIPT type="module">'` + image + `'</SCRIPT >`,
		`<style>/* ` + image + ` */</style>`,
		`<textarea>` + image + `</textarea>`,
		`<title>` + image + `</title>`,
		`<noscript>` + image + `</noscript>`,
		`<!-- ` + image + ` -->`,
		`<a title='` + image + `'>A</a>`,
		`<a title="x>` + image + `">A</a>`,
		`</a title='` + image + `'>`,
		`<!DOCTYPE html ` + image + `>`,
		`<svg><metadata><![CDATA[a > ` + image + `]]></metadata></svg>`,
		`<math><![CDATA[a > ` + image + `]]></math>`,
		`<svg><title/></svg><textarea></title>` + image + `</textarea>`,
		`<svg><g></math><![CDATA[> ` + image + `]]></g></svg>`,
		`<svg a=1 a=x/><text><![CDATA[> ` + image + `]]></text></svg>`,
	} {
		if got := written(t, page); got != page {
			t.Errorf("WritePage(%s) = %s; want it unchanged", page, got)
		}
	}
}

func TestAnImageAfterRawTextIsStillFound(t *testing.T) {
	for _, before := range []string{
		`<script>if (a < b) {}</script>`,
		`<svg><title>Close</title><path d="M0 0"/></svg>`,
		`<![CDATA[a > b]]>`,
	} {
		page := before + `<img src="a.jpg" loading="lazy">`
		want := before + `<img src="a.jpg" loading="eager">`
		if got := written(t, page); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestAnImageThatSizesItselfStaysLazy(t *testing.T) {
	for _, sizes := range []string{
		`auto`, `AUTO`, `Auto,50vw`, `auto, 100vw`, `&#97;uto`,
	} {
		page := `<img srcset="s.jpg 160w, l.jpg 1600w" sizes="` + sizes +
			`" loading="lazy">`
		if got := written(t, page); got != page {
			t.Errorf("WritePage(%s) = %s; want it lazy", page, got)
		}
	}
}

func TestATemplatesImagesNeitherChangeNorCount(t *testing.T) {
	for _, open := range []string{`<template>`, `<TEMPLATE/>`} {
		inert := open + lazyImages(8) + `</template>`
		page := inert + `<img src="/hero.jpg" loading="lazy">`
		want := inert + `<img src="/hero.jpg" loading="eager">`
		if got := written(t, page); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestAShadowRootsImagesCount(t *testing.T) {
	image := `<img src="a.jpg" loading="lazy">`
	shown := `<photo-card><template shadowrootmode="open">`
	page := shown + image + `</template></photo-card>`
	want := shown + `<img src="a.jpg" loading="eager">` +
		`</template></photo-card>`
	if got := written(t, page); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	inert := `<template shadowrootmode="sideways">` + image + `</template>`
	if got := written(t, inert); got != inert {
		t.Errorf("WritePage(%s) = %s; want it unchanged", inert, got)
	}
}

func TestAPartialIsWrittenAsRendered(t *testing.T) {
	for _, partial := range []string{
		lazyImages(2),
		"\xef\xbb\xbf" + doctype + lazyImages(2),
		strings.Repeat(" ", scanLimit) + doctype + lazyImages(2),
	} {
		var out strings.Builder
		if err := WritePage(&out, []byte(partial)); err != nil {
			t.Fatal(err)
		}
		if out.String() != partial {
			t.Errorf("a page that is not a document changed: %.80q",
				out.String())
		}
	}
}

// With no Content-Type, net/http sniffs one; a page it calls plain
// text, such as one led by 512 spaces, must not change.
func TestAnUntypedResponseChangesOnlyWhenSniffedAsHTML(t *testing.T) {
	page := strings.Repeat(" ", 512) + doctype + lazyImages(1)
	recorder := httptest.NewRecorder()
	if err := WritePage(recorder, []byte(page)); err != nil {
		t.Fatal(err)
	}
	if recorder.Body.String() != page {
		t.Errorf("a page net/http sends as text/plain changed")
	}
}

func TestAResponsesHeadersSayWhetherItsPageMayChange(t *testing.T) {
	page := doctype + lazyImages(1)
	for _, test := range []struct {
		header, value string
		changes       bool
	}{
		{"", "", true},
		{"Content-Type", "", false},
		{"Content-Type", "text/html; charset=utf-8", true},
		{"Content-Type", " TEXT/HTML", true},
		{"Content-Type", "text/plain; charset=utf-8", false},
		{"Content-Length", "48", false},
	} {
		recorder := httptest.NewRecorder()
		if test.header != "" {
			recorder.Header().Set(test.header, test.value)
		}
		if err := WritePage(recorder, []byte(page)); err != nil {
			t.Fatal(err)
		}
		changed := recorder.Body.String() != page
		if changed != test.changes {
			t.Errorf("with %s %q the page changed: %v, want %v",
				test.header, test.value, changed, test.changes)
		}
	}
}

// Past nesting the walker does not follow, nothing more changes.
func TestImagesPastMarkupTheWalkerCannotFollowStayLazy(t *testing.T) {
	image := `<img src="a.jpg" loading="lazy">`
	for _, before := range []string{
		`<svg><foreignObject><p>HTML</p></foreignObject></svg>`,
		`<svg><g></svg>`,
		`<math><mi><b>x</b></mi></math>`,
		`<svg><img src="in.jpg">`,
	} {
		if got := written(t, before+image); got != before+image {
			t.Errorf("WritePage(%s) = %s; want it unchanged",
				before+image, got)
		}
	}
}

func TestOnlyThePagesFirst128KiBAreRead(t *testing.T) {
	image := `<img src="a.jpg" loading="lazy">`
	text := `<p>` + strings.Repeat("x", 128<<10) + `</p>`
	if page := text + image; written(t, page) != page {
		t.Error("an image past the first 128 KiB was made eager")
	}
	page := image + text
	if got := written(t, page); !strings.HasPrefix(got,
		`<img src="a.jpg" loading="eager">`) {
		t.Errorf("an image at the top stayed lazy: %.60s", got)
	}
}

// pieces records each Write: the bytes it was given.
type pieces struct{ writes [][]byte }

func (record *pieces) Write(piece []byte) (int, error) {
	record.writes = append(record.writes, piece)
	return len(piece), nil
}

func TestAPageWithNothingToChangeIsWrittenAsItIs(t *testing.T) {
	for _, text := range []string{
		doctype + `<main><img src="a.jpg"><p>Lazily</p></main>`,
		doctype + `<table><tr><td>Loading…</td></tr></table>`,
		lazyImages(3),
	} {
		page := []byte(text)
		var record pieces
		if err := WritePage(&record, page); err != nil {
			t.Fatal(err)
		}
		if len(record.writes) != 1 || &record.writes[0][0] != &page[0] {
			t.Errorf("%s was written in %d pieces, want the page itself",
				text, len(record.writes))
		}
		allocations := testing.AllocsPerRun(100, func() {
			_ = WritePage(io.Discard, page)
		})
		if allocations != 0 {
			t.Errorf("%s: %v allocations, want none", text, allocations)
		}
	}
}

func TestTheCallersBytesAreNeverChanged(t *testing.T) {
	page := []byte(doctype + lazyImages(2))
	before := string(page)
	if err := WritePage(io.Discard, page); err != nil {
		t.Fatal(err)
	}
	if string(page) != before {
		t.Errorf("WritePage changed its argument to %s", page)
	}
}

// short writes one byte fewer than it is given, with no error.
type short struct{}

func (short) Write(piece []byte) (int, error) { return len(piece) - 1, nil }

func TestWritePageWritesAsBufferWriteToDoes(t *testing.T) {
	var record pieces
	if err := WritePage(&record, nil); err != nil || record.writes != nil {
		t.Errorf("an empty page: %v and %d writes, want neither",
			err, len(record.writes))
	}
	for _, page := range []string{lazyImages(1), doctype + lazyImages(1)} {
		err := WritePage(short{}, []byte(page))
		if !errors.Is(err, io.ErrShortWrite) {
			t.Errorf("a short write of %s returned %v, want ErrShortWrite",
				page, err)
		}
	}
}

// FuzzPageChangesOnlyLazyImages checks WritePage against
// golang.org/x/net/html's parser, which knows SVG, MathML and
// templates as a browser does: whatever the bytes, the page it writes
// parses to the same document, except that at most eight img elements
// that loaded lazily now load eagerly.
func FuzzPageChangesOnlyLazyImages(f *testing.F) {
	for _, seed := range []string{
		lazyImages(9),
		`<script>"<img loading=lazy>"</script><img loading=lazy>`,
		`<!--><img loading=lazy>`,
		`<a b='<img loading=lazy>'><img loading='lazy'>`,
		`<img loading=lazy loading=eager><img loading=eager loading=lazy>`,
		`</img loading=lazy><img/loading=lazy>`,
		`<svg><title/></svg><img loading=lazy>`,
		`<svg><![CDATA[ > <img loading=lazy> ]]></svg>`,
		`<math><mi><img loading=lazy></mi></math>`,
		`<template><img loading=lazy></template><img loading=lazy>`,
		`<img sizes=auto loading=lazy><img src=/a loading=lazy/>`,
		`<svg><title/></svg><textarea></title><img loading=lazy></textarea>`,
		`<svg><g></math><![CDATA[> <img loading=lazy>]]></g></svg>`,
		`<template/><img loading=lazy></template><img loading=lazy>`,
		`<template shadowrootmode=open><img loading=lazy></template>`,
		`<img data-src=/a loading=lazy><img data-srcset=/b loading=lazy>`,
		`<svg><path d=M0/></svg><img src=/a loading=lazy><img src=/b>`,
		`<template><img src=/a loading=lazy></template>` +
			`<img src=/b loading=lazy>`,
		`<svg a=1 a=x/><text><![CDATA[> <img loading=lazy>]]></text></svg>`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, body string) {
		page := doctype + body
		var out strings.Builder
		if err := WritePage(&out, []byte(page)); err != nil {
			t.Fatal(err)
		}
		before, err := html.Parse(strings.NewReader(page))
		if err != nil {
			return // nested past the parser's limit
		}
		after, err := html.Parse(strings.NewReader(out.String()))
		if err != nil {
			t.Fatalf("WritePage(%q) = %q, which does not parse: %v",
				page, out.String(), err)
		}
		changed := settle(before, after)
		if rendered(before) != rendered(after) || changed > pageImages {
			t.Errorf("WritePage(%q) = %q:\n%s\nwant\n%s (%d changed)",
				page, out.String(), rendered(after), rendered(before),
				changed)
		}
	})
}

// settle makes each lazy HTML img in before eager where after has it
// eager, and counts them.
func settle(before, after *html.Node) int {
	changed := 0
	isImage := before.Type == html.ElementNode &&
		before.Namespace == "" && before.Data == "img"
	if isImage && after.Type == html.ElementNode {
		changed += settleImage(before, after)
	}
	beforeChild, afterChild := before.FirstChild, after.FirstChild
	for beforeChild != nil && afterChild != nil {
		changed += settle(beforeChild, afterChild)
		beforeChild = beforeChild.NextSibling
		afterChild = afterChild.NextSibling
	}
	return changed
}

// settleImage settles one img, which must be one WritePage may change:
// not inside a template, not sized by sizes="auto", and not one a
// script loader fills in, itself or through its picture's sources.
func settleImage(before, after *html.Node) int {
	if insideTemplate(before) || sizesAuto(before) || scripted(before) ||
		scriptedPicture(before) {
		return 0
	}
	for index, attribute := range before.Attr {
		if attribute.Key != "loading" {
			continue
		}
		madeEager := index < len(after.Attr) &&
			after.Attr[index].Key == "loading" &&
			after.Attr[index].Val == "eager" &&
			strings.EqualFold(attribute.Val, "lazy")
		if madeEager {
			before.Attr[index].Val = "eager"
			return 1
		}
		return 0
	}
	return 0
}

// insideTemplate reports whether node is inside an inert template:
// one that does not declare a shadow root.
func insideTemplate(node *html.Node) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if parent.Namespace == "" && parent.Data == "template" &&
			!shadowRoot(parent) {
			return true
		}
	}
	return false
}

func shadowRoot(template *html.Node) bool {
	for _, attribute := range template.Attr {
		if attribute.Key == "shadowrootmode" {
			mode := strings.ToLower(attribute.Val)
			return mode == "open" || mode == "closed"
		}
	}
	return false
}

func sizesAuto(image *html.Node) bool {
	for _, attribute := range image.Attr {
		if attribute.Key == "sizes" {
			value := strings.ToLower(attribute.Val)
			return value == "auto" || strings.HasPrefix(value, "auto,")
		}
	}
	return false
}

func scripted(image *html.Node) bool {
	for _, attribute := range image.Attr {
		isData := strings.HasPrefix(attribute.Key, "data-")
		names := strings.Contains(attribute.Key, "src") ||
			attribute.Key == "data-original"
		if isData && names {
			return true
		}
	}
	return false
}

func scriptedPicture(image *html.Node) bool {
	parent := image.Parent
	if parent == nil || parent.Data != "picture" {
		return false
	}
	for child := parent.FirstChild; child != nil; child = child.NextSibling {
		if child.Data == "source" && scripted(child) {
			return true
		}
	}
	return false
}

func rendered(document *html.Node) string {
	var out strings.Builder
	if err := html.Render(&out, document); err != nil {
		return "render failed: " + err.Error()
	}
	return out.String()
}
