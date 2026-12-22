package rte

import (
	"encoding/json"
	"html/template"
	"os"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// codecFixture is one case in testdata/codec/*.json. The same files drive
// the JS codecs, so a case added here holds both sides to the same bytes.
type codecFixture struct {
	Name   string   `json:"name"`
	In     string   `json:"in"`
	Out    string   `json:"out"`
	Off    []string `json:"off"`
	Single bool     `json:"single"`
}

func loadFixtures(t testing.TB, path string) []codecFixture {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	var fxs []codecFixture
	if err := json.Unmarshal(body, &fxs); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	return fxs
}

// parseOff maps a fixture's feature names to bits. It keeps its own table
// rather than asking Field, so a wrong name in Field's table shows up as a
// failing fixture instead of agreeing with itself.
func parseOff(t testing.TB, names []string) Feature {
	t.Helper()
	bits := map[string]Feature{
		"heading": Heading, "subheading": Subheading, "bullets": Bullets,
		"numbers": Numbers, "bold": Bold, "italic": Italic, "link": Link,
	}
	var off Feature
	for _, name := range names {
		bit, ok := bits[name]
		if !ok {
			t.Fatalf("fixture names unknown feature %q", name)
		}
		off |= bit
	}
	return off
}

func TestHTMLFixtures(t *testing.T) {
	for _, fx := range loadFixtures(t, "testdata/codec/html.json") {
		t.Run(fx.Name, func(t *testing.T) {
			field := Field{Off: parseOff(t, fx.Off), Single: fx.Single}
			if got := field.codec(fx.In); got != fx.Out {
				t.Errorf("codec(%q)\n got %q\nwant %q", fx.In, got, fx.Out)
			}
			// The output is itself a stored value: saving it again unchanged
			// must not drift, or every edit-and-save rewrites the document.
			if got := field.codec(fx.Out); got != fx.Out {
				t.Errorf("codec(out) drifted\n got %q\nwant %q", got, fx.Out)
			}
		})
	}
}

func TestLinkOK(t *testing.T) {
	for href, want := range map[string]bool{
		"https://example.com":       true,
		"http://example.com":        true,
		"mailto:a@example.com":      true,
		"HTTPS://example.com":       true,
		" https://example.com":      true,
		"MaIlTo:a@example.com":      true,
		"javascript:alert(1)":       false,
		"JAVASCRIPT:alert(1)":       false,
		" javascript:alert(1)":      false,
		"java\tscript:alert(1)":     false,
		"https://exa\nmple.com":     false,
		"https://example.com\x7f":   false,
		"https://example.com\u0085": false,
		"\x00https://example.com":   false,
		"data:text/html,x":          false,
		"vbscript:x":                false,
		"ftp://example.com":         false,
		"/relative":                 false,
		"//example.com":             false,
		"#top":                      false,
		"":                          false,
		"https":                     false,
		// U+0130 lowercases to "i" under Unicode rules; a scheme is ASCII, so
		// a lookalike must not pass as mailto: here and fail in the browser.
		"MAİLTO:a@example.com": false,
	} {
		if got := linkOK(href); got != want {
			t.Errorf("linkOK(%q) = %v, want %v", href, got, want)
		}
	}
}

// hostileValues are stored values a client could POST without ever touching
// the editor. Each carries something that runs script or restyles the page if
// a render passed it through.
var hostileValues = []string{
	`<script>alert(1)</script><p>a</p>`,
	`<p onclick="alert(1)" style="color:red">a</p>`,
	`<p><a href="javascript:alert(1)">a</a></p>`,
	`<p><a href="JaVaScRiPt:alert(1)">a</a></p>`,
	`<p><a href="java&#x09;script:alert(1)">a</a></p>`,
	`<p><a href="javascript&colon;alert(1)">a</a></p>`,
	`<p><a href="https://example.com" onmouseover="alert(1)">a</a></p>`,
	`<p><img src=x onerror="alert(1)"></p>`,
	`<svg onload="alert(1)"><script>alert(1)</script></svg>`,
	`<iframe src="javascript:alert(1)"></iframe>`,
	`<style>body{display:none}</style><p style="x">a</p>`,
	`<p><a href='https://example.com/"onmouseover="alert(1)'>a</a></p>`,
	`<math><mtext><table><mglyph><style><img src=x onerror=alert(1)>`,
	`<noscript><p title="</noscript><img src=x onerror=alert(1)>">`,
}

var onAttribute = regexp.MustCompile(`(?i)<[^>]*\son[a-z]+\s*=`)

func TestRenderNeverEmitsStoredBytes(t *testing.T) {
	for _, value := range hostileValues {
		for _, field := range []Field{{}, {Single: true}} {
			got := strings.ToLower(string(field.Render(value)))
			for _, bad := range []string{"<script", "style=", "javascript:",
				"<img", "<iframe", "<svg"} {
				if strings.Contains(got, bad) {
					t.Errorf("Render(%q) (single=%v) = %q, contains %q", value,
						field.Single, got, bad)
				}
			}
			if onAttribute.MatchString(got) {
				t.Errorf("Render(%q) (single=%v) = %q, carries an on* "+
					"attribute", value, field.Single, got)
			}
		}
	}
	// A value that already looks like the writer's output, but is not byte
	// for byte, must come back rebuilt: a render that passed stored bytes
	// through when they "looked fine" would pass every check above.
	if got := (Field{}).Render(`<P CLASS="x">a</P>`); got !=
		template.HTML(`<p>a</p>`) {
		t.Errorf("Render did not rebuild the value: %q", got)
	}
}

// deepValue nests past x/net/html's 512-element limit, where its tree builder
// gives up. The words must survive that, and hostile content must not.
var deepValue = strings.Repeat("<div><b>",
	300) + "a<script>alert(1)</script>\n<em>b</em>&#0;&#13;<style>x</style>"

// tooDeep opens and closes more elements than x/net/html will nest, so
// whatever follows it is read by the tokenizer path, not the tree builder.
var tooDeep = strings.Repeat("<span>", 600) + strings.Repeat("</span>", 600)

func TestHTMLDeepNestingKeepsWords(t *testing.T) {
	// Every case below depends on the tree builder refusing these values;
	// if a later x/net raises its limit they would all pass vacuously.
	for _, value := range []string{deepValue, tooDeep} {
		if _, err := html.Parse(strings.NewReader(value)); err == nil {
			t.Fatalf("x/net/html parsed a value meant to be too deep; the " +
				"fallback is untested")
		}
	}
	link := `<a href="https://example.com">words</a>`
	for _, testCase := range []struct {
		name, in, want string
		f              Field
	}{
		{"content inside the deep nesting", deepValue,
			"<p><strong>a\n<em>b</em>\uFFFD&#13;</strong></p>", Field{}},
		{"an accepted link stays a link", tooDeep + "<p>" + link + "</p>",
			"<p>" + link + "</p>", Field{}},
		{"a refused link keeps its words", tooDeep +
			`<a href="javascript:alert(1)">a</a>`, "<p>a</p>", Field{}},
		{"Off still lowers links", tooDeep + "<p>" + link + "</p>",
			"<p>words</p>", Field{Off: Link}},
		{"marks survive", tooDeep + "<p><b>a</b> <i>b</i></p>",
			"<p><strong>a</strong> <em>b</em></p>", Field{}},
		{"line kinds survive", tooDeep + "<h2>T</h2><h4>S</h4><ul><li>a</li>" +
			"<li>b</li></ul><ol><li>c</li></ol>",
			"<h2>T</h2>\n<h3>S</h3>\n<ul>\n<li>a</li>\n<li>b</li>\n</ul>\n" +
				"<ol>\n<li>c</li>\n</ol>", Field{}},
		{"the drop list applies", tooDeep +
			"<p>a<script>x</script><style>y</style><iframe>z</iframe>" +
			"<template>t</template>b</p>", "<p>ab</p>", Field{}},
		{"object keeps its words", tooDeep + "<object>fallback</object>",
			"<p>fallback</p>", Field{}},
		{"a slash does not close template", tooDeep +
			"<template/>hidden</template><p>visible</p>", "<p>visible</p>",
			Field{}},
		{"a slash does not close script", tooDeep +
			"<script/>alert(1)</script><p>visible</p>", "<p>visible</p>",
			Field{}},
		{"an unrelated end tag does not end a drop", tooDeep +
			"<template><b>hidden</i></b></p></div>still hidden</template>" +
			"<p>visible</p>", "<p>visible</p>", Field{}},
		{"a nested template does not end a drop", tooDeep +
			"<template><template>x</template>hidden</template><p>visible</p>",
			"<p>visible</p>", Field{}},
		// Reading stops at svg, math, noscript and frameset (stopAt in
		// html.go): what came before is kept, nothing after is read, and
		// a self-closed <svg/> or <math/> is empty and stops nothing.
		// TestHTMLDeepPathHidesDroppedText has the inputs that forced this.
		{"svg ends the reading, keeping what came before", tooDeep +
			"<p>a<svg><text>hidden</text></svg>b</p><p>c</p>", "<p>a</p>",
			Field{}},
		{"math ends the reading", tooDeep +
			"<p>a<math><mi>hidden</mi></math>b</p>", "<p>a</p>", Field{}},
		{"noscript ends the reading", tooDeep +
			"<p>a<noscript>n</noscript>b</p>", "<p>a</p>", Field{}},
		{"frameset ends the reading", tooDeep + "<p>a</p><frameset><p>b</p>",
			"<p>a</p>", Field{}},
		{"svg inside a template ends the reading", tooDeep +
			"<p>a</p><template><svg></svg></template><p>b</p>", "<p>a</p>",
			Field{}},
		{"a self-closed svg is empty and stops nothing", tooDeep +
			"<p>a<svg/>b</p><p>c</p>", "<p>ab</p>\n<p>c</p>", Field{}},
		{"a self-closed math is empty and stops nothing", tooDeep +
			"<p>a<math/>b</p>", "<p>ab</p>", Field{}},
		{"a self-closed noscript still ends the reading", tooDeep +
			"<p>a<noscript/>b</p>", "<p>a</p>", Field{}},
		{"an unquoted a=/ is not a self-closed svg", tooDeep +
			"<p>a<svg a=/>b</p>", "<p>a</p>", Field{}},
		{"a self-closed svg in the head is body content",
			"<svg/><title>t</title>" + tooDeep + "<p>a</p>",
			"<p>t</p>\n<p>a</p>", Field{}},
		{"an svg script with a slash holds nothing", tooDeep +
			"<svg><script/></svg><p>a</p>", "", Field{}},
		{"a nested self-closed script inside svg", tooDeep +
			"<svg><script><script/></script><text>inside</text></svg>" +
			"<p>after</p>", "", Field{}},
		{"a trailing br adds no line", tooDeep + "<p>a<br></p>", "<p>a</p>",
			Field{}},
		{"a br-only paragraph is one empty line", tooDeep +
			"<p>a</p><p><br></p><p>b</p>", "<p>a</p>\n<p></p>\n<p>b</p>",
			Field{}},
		// An unclosed head is closed by the first body content; it must not
		// swallow every word after it.
		{"an unclosed head ends at body content", "<head><title>t</title>" +
			tooDeep + "<p>a</p>", "<p>a</p>", Field{}},
		{"words close an unclosed head and are kept",
			"<head><title>t</title>words" + tooDeep, "<p>words</p>", Field{}},
		{"whitespace before the first words stays in the head", "  <b>a</b>" +
			tooDeep, "<p><strong>a</strong></p>", Field{}},
		{"whitespace after an explicit head stays out of the body",
			"<head></head> x" + tooDeep, "<p>x</p>", Field{}},
		{"a title in the body keeps its words", "<p>a</p><title>t</title>" +
			tooDeep, "<p>a</p>\n<p>t</p>", Field{}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got := testCase.f.Normalize(testCase.in)
			if got != testCase.want {
				t.Errorf("Normalize = %q, want %q", got, testCase.want)
			}
			if again := testCase.f.Normalize(got); again != got {
				t.Errorf("Normalize drifted: %q then %q", got, again)
			}
		})
	}
}

// shallow puts the tree builder in the same state tooDeep leaves it in (in
// the body, nothing open) without tripping its depth limit, so a value read
// behind it goes through the tree path and can stand as the oracle for the
// same value read behind tooDeep.
var shallow = strings.Repeat("<span>", 50) + strings.Repeat("</span>", 50)

// hidden is the word each case below places only where the tree path hides
// it; visible marks words after that place.
const hidden, visible = "hidden", "visible"

// TestHTMLDeepPathHidesDroppedText holds the token path to the one property
// that makes it a security boundary: a word the tree path puts inside a
// dropped element never comes out of it. Each input is one way a tag-counting
// reader was, or would have been, made to disagree with the tree builder
// about where a dropped element ends. The want is what the path reads now.
// A body case is read behind the deep nesting and before it; a head case
// only before it, since behind it the value is body content and the word
// would be visible.
func TestHTMLDeepPathHidesDroppedText(t *testing.T) {
	for _, testCase := range []struct {
		name, in, want string
		head           bool
	}{
		// The round-4 finding: inside foreignObject, <style> is HTML and
		// raw text, so the first </svg> is its text, not an end tag.
		{"style inside foreignObject",
			`<svg><foreignObject><style></svg>hidden</style></foreignObject>` +
				`</svg><p>visible</p>`, "", false},
		// What "never leave raw text" would have missed: the svg <style>
		// is not raw to the browser, so its raw region here ends at a
		// </style> that is inside the browser's <script>.
		{"raw regions that cross", `<svg><style>x<foreignObject><script>` +
			`</style></svg>hidden</script></foreignObject></svg><p>visible</p>`,
			"", false},
		// What counting tags without CDATA misses: the browser's <![CDATA[
		// hides a </svg> this tokenizer sees.
		{"CDATA hides an end tag",
			`<svg><![CDATA[x></svg>]]><style><!--</style>-->hidden</style>` +
				`<p>visible</p>`, "", false},
		// What counting tags with CDATA misses: inside an HTML element in
		// foreignObject the browser does not do CDATA, and a </svg> there
		// is ignored while the div is open.
		{"CDATA inside an HTML island",
			`<svg><foreignObject><div><![CDATA[x><svg>]]></svg></div>` +
				`</foreignObject><style><!--</style>-->hidden</style>` +
				`<p>visible</p>`, "", false},
		{"CDATA hides a template end tag",
			`<template><svg><![CDATA[x></template>]]>hidden</template>` +
				`<p>visible</p>`, "", false},
		// </noscript> is ignored while a special element is open inside it.
		{"noscript left open by a div",
			`<noscript><div></noscript>hidden</div><p>visible</p>`, "", false},
		{"frameset draws nothing", `<frameset>hidden<p>visible</p>`, "", false},
		// Head content goes with the head until body content arrives.
		{"title at the start", `<title>hidden</title><p>visible</p>`,
			"<p>visible</p>", true},
		{"title after an explicit head",
			`</head><title>hidden</title><p>visible</p>`, "<p>visible</p>",
			true},
		{"noframes at the start", `<noframes>hidden</noframes><p>visible</p>`,
			"<p>visible</p>", true},
		{"a stray end tag does not end the head",
			`</p><title>hidden</title><p>visible</p>`, "<p>visible</p>", true},
		{"an empty head element does not end the head",
			`<basefont><title>hidden</title><p>visible</p>`, "<p>visible</p>",
			true},
		{"a template in the head", `<head><template>hidden</template>` +
			`</head><p>visible</p>`, "<p>visible</p>", true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			oracle := shallow + testCase.in
			variants := map[string]string{"before": tooDeep + testCase.in,
				"after": testCase.in + tooDeep}
			primary := "before"
			if testCase.head {
				oracle = testCase.in
				delete(variants, "before")
				primary = "after"
			}
			// The case is only a case if the tree path hides the word.
			if tree := (Field{}).Normalize(oracle); strings.Contains(tree,
				hidden) {
				t.Fatalf("the tree path shows the word: %q", tree)
			}
			for label, in := range variants {
				got := (Field{}).Normalize(in)
				if strings.Contains(got, hidden) {
					t.Errorf("deep nesting %s: Normalize = %q shows the word",
						label, got)
				}
				if label == primary && got != testCase.want {
					t.Errorf("deep nesting %s: Normalize = %q, want %q", label,
						got, testCase.want)
				}
			}
		})
	}
}

// visibleText is what the tree path could put in the output from a parsed
// value: every text node outside a dropped element, joined in order, since
// the normaliser joins text across the elements it does not write
// (zqhid<span>denqz</span> comes out as one word), and each attribute value
// on its own (an href can reach the output, but never joined to text).
// Comments and doctypes cannot reach it.
func visibleText(node *html.Node, droppedAbove bool, text *strings.Builder,
	attrs *[]string) {
	switch node.Type {
	case html.TextNode:
		if !droppedAbove {
			text.WriteString(node.Data)
		}
	case html.ElementNode:
		droppedAbove = droppedAbove || dropped[node.Data]
		for _, attribute := range node.Attr {
			*attrs = append(*attrs, attribute.Val)
		}
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		visibleText(child, droppedAbove, text, attrs)
	}
}

// sentinelVisible reports whether the tree path could show the sentinel.
func sentinelVisible(root *html.Node, sentinel string) bool {
	var text strings.Builder
	var attrs []string
	visibleText(root, false, &text, &attrs)
	if strings.Contains(text.String(), sentinel) {
		return true
	}
	for _, value := range attrs {
		if strings.Contains(value, sentinel) {
			return true
		}
	}
	return false
}

// FuzzDeepPathHidesDropped is TestHTMLDeepPathHidesDroppedText as a property:
// for any value, a sentinel word the tree builder leaves nowhere visible
// must not come out of the token path either. The value is read behind the
// deep nesting and before it (where the token path's head handling is
// live); each reading's oracle is the tree built with shallow in the same
// place, which stands for the tree the browser builds for the deep one.
func FuzzDeepPathHidesDropped(f *testing.F) {
	const sentinel = "zqhiddenqz"
	for _, text := range []string{
		`<svg><foreignObject><style></svg>%s</style></foreignObject></svg>` +
			`<p>visible</p>`,
		`<svg><style>x<foreignObject><script></style></svg>%s</script>` +
			`</foreignObject></svg>`,
		`<svg><![CDATA[x></svg>]]><style><!--</style>-->%s</style>`,
		`<svg><foreignObject><div><![CDATA[x><svg>]]></svg></div>` +
			`</foreignObject><style><!--</style>-->%s</style>`,
		`<template><svg><![CDATA[x></template>]]>%s</template><p>visible</p>`,
		`<noscript><div></noscript>%s</div><p>visible</p>`,
		`<frameset>%s`,
		`<title>%s</title><p>visible</p>`,
		`</head><title>%s</title>`,
		`<noframes>%s</noframes>`,
		`</p><title>%s</title>`,
		`<template><b>%s</b></template>`,
		`<script/>%s</script>`,
		`<iframe>%s</iframe>`,
		`<p>a<style>%s</style>b</p>`,
		`<math><mtext><table><mglyph><style>%s`,
		// Not a leak: the word is joined from two text nodes either side
		// of an element the writer drops, and the comment's copy is never
		// shown. The oracle must see the join and not be thrown by the
		// attribute between the halves.
		`<p>zqhid<span title="x">denqz</span></p><!--%s-->`,
	} {
		f.Add(strings.ReplaceAll(text, "%s", sentinel))
	}
	f.Fuzz(func(t *testing.T, in string) {
		if !strings.Contains(in, sentinel) {
			return
		}
		// The oracle reads what both paths read, NUL gone included: a
		// leading NUL moves the body's start in x/net's tree, so a raw
		// oracle would judge a different document.
		in = cleanHTML(in)
		for label, value := range map[string][2]string{
			"before": {shallow + in, tooDeep + in},
			"after":  {in + shallow, in + tooDeep},
		} {
			root, err := html.ParseWithOptions(strings.NewReader(value[0]),
				html.ParseOptionEnableScripting(false))
			if err != nil {
				continue
			}
			if sentinelVisible(root, sentinel) {
				continue
			}
			if got := (Field{}).Normalize(value[1]); strings.Contains(got,
				sentinel) {
				t.Fatalf("the tree path hides the sentinel in %q; the "+
					"token path (deep nesting %s) shows it: %q", in, label, got)
			}
		}
	})
}

// TestHTMLTokenPathMatchesTreePath holds the deep-nesting fallback to the
// normal reader: on every shared fixture, hostile ones included, it must read
// the same document, so the fallback cannot quietly become a weaker reader.
func TestHTMLTokenPathMatchesTreePath(t *testing.T) {
	for _, fx := range loadFixtures(t, "testdata/codec/html.json") {
		// The token path stops reading at svg, math, noscript and frameset
		// (stopAt in html.go) where the tree path reads on, so fixtures
		// holding them are out of this comparison;
		// TestHTMLDeepPathHidesDroppedText covers them.
		if in := strings.ToLower(fx.In); strings.Contains(in, "<svg") ||
			strings.Contains(in, "<math") ||
			strings.Contains(in, "<noscript") || strings.Contains(in,
			"<frameset") {
			continue
		}
		field := Field{Off: parseOff(t, fx.Off), Single: fx.Single}
		doc, err := parseHTMLTokens(cleanHTML(fx.In), field)
		if err != nil {
			t.Fatal(err)
		}
		got := field.write(lower(doc, field))
		if got != fx.Out {
			t.Errorf("%s: token path read %q, tree path %q", fx.Name, got,
				fx.Out)
		}
	}
}

// writerElements is every element writeHTML produces, plus the three the
// HTML parser adds around any document.
var writerElements = map[string]bool{
	"html": true, "head": true, "body": true,
	"p": true, "h2": true, "h3": true, "ul": true, "ol": true, "li": true,
	"strong": true, "em": true, "a": true,
}

// onlyWriterMarkup fails unless out parses to the writer's elements and
// attributes alone, every link passing linkOK. This is the render invariant
// for a field whose Atoms is empty: no tag outside the writer's set. A field
// that declares atoms may also hold their stored tags, or whatever its
// trusted Render draws for them; atom_test.go's atomMarkupOK and
// FuzzNormalizeAtoms hold that case.
func onlyWriterMarkup(t *testing.T, label, out string) {
	t.Helper()
	root, err := html.Parse(strings.NewReader(out))
	if err != nil {
		t.Fatalf("%s: parsing output: %v", label, err)
	}
	var walk func(node *html.Node)
	walk = func(node *html.Node) {
		switch node.Type {
		case html.ElementNode:
			if node.Namespace != "" || !writerElements[node.Data] {
				t.Errorf("%s: output %q holds element %s:%s", label, out,
					node.Namespace, node.Data)
			}
			for _, attribute := range node.Attr {
				if node.Data != "a" || attribute.Key != "href" ||
					attribute.Namespace != "" {
					t.Errorf("%s: output %q holds attribute %s on %s", label,
						out, attribute.Key, node.Data)
				} else if !linkOK(attribute.Val) {
					t.Errorf("%s: output %q links to %q", label, out,
						attribute.Val)
				}
			}
		case html.CommentNode, html.DoctypeNode:
			t.Errorf("%s: output %q holds a comment or doctype", label, out)
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
}

// FuzzNormalizeHTML: for a field with no atoms (Atoms empty), a save is
// idempotent on both reading paths, Render is Normalize, and nothing outside
// the writer's set of tags comes out. Atoms widen that set by the field's
// own declarations only; FuzzNormalizeAtoms fuzzes that.
func FuzzNormalizeHTML(f *testing.F) {
	for _, fx := range loadFixtures(f, "testdata/codec/html.json") {
		f.Add(fx.In, uint16(parseOff(f, fx.Off)), fx.Single)
	}
	for _, value := range hostileValues {
		f.Add(value, uint16(0), false)
	}
	f.Add(deepValue, uint16(0), false)
	f.Add(deepValue, uint16(0), true)
	f.Fuzz(func(t *testing.T, in string, off uint16, single bool) {
		fd := Field{Off: Feature(off), Single: single}
		once := fd.Normalize(in)
		if twice := fd.Normalize(once); twice != once {
			t.Fatalf("not idempotent for %q (off=%b single=%v)\n once "+
				"%q\ntwice %q", in, off, single, once, twice)
		}
		// Render is the same rebuild for an HTML field; if they ever differ,
		// a page shows something other than what was saved.
		if rendered := fd.Render(in); string(rendered) != once {
			t.Fatalf("Render(%q) = %q, Normalize = %q", in, rendered, once)
		}
		onlyWriterMarkup(t, "Normalize", once)

		// The same input behind tooDeep goes through the tokenizer path,
		// which a hostile client can pick at will, so it is held to the
		// same two properties.
		deep := fd.Normalize(tooDeep + in)
		if twice := fd.Normalize(deep); twice != deep {
			t.Fatalf("token path not idempotent for %q (off=%b single=%v)\n "+
				"once %q\ntwice %q", in, off, single, deep, twice)
		}
		onlyWriterMarkup(t, "Normalize(tooDeep+in)", deep)
	})
}
