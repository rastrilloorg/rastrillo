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
	for _, n := range names {
		b, ok := bits[n]
		if !ok {
			t.Fatalf("fixture names unknown feature %q", n)
		}
		off |= b
	}
	return off
}

func TestHTMLFixtures(t *testing.T) {
	for _, fx := range loadFixtures(t, "testdata/codec/html.json") {
		t.Run(fx.Name, func(t *testing.T) {
			f := Field{Off: parseOff(t, fx.Off), Single: fx.Single}
			if got := f.Normalize(fx.In); got != fx.Out {
				t.Errorf("Normalize(%q)\n got %q\nwant %q", fx.In, got, fx.Out)
			}
			// The output is itself a stored value: saving it again unchanged
			// must not drift, or every edit-and-save rewrites the document.
			if got := f.Normalize(fx.Out); got != fx.Out {
				t.Errorf("Normalize(out) drifted\n got %q\nwant %q", got, fx.Out)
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
	for _, v := range hostileValues {
		for _, f := range []Field{{}, {Single: true}} {
			got := strings.ToLower(string(f.Render(v)))
			for _, bad := range []string{"<script", "style=", "javascript:", "<img", "<iframe", "<svg"} {
				if strings.Contains(got, bad) {
					t.Errorf("Render(%q) (single=%v) = %q, contains %q", v, f.Single, got, bad)
				}
			}
			if onAttribute.MatchString(got) {
				t.Errorf("Render(%q) (single=%v) = %q, carries an on* attribute", v, f.Single, got)
			}
		}
	}
	// A value that already looks like the writer's output, but is not byte
	// for byte, must come back rebuilt: a render that passed stored bytes
	// through when they "looked fine" would pass every check above.
	if got := (Field{}).Render(`<P CLASS="x">a</P>`); got != template.HTML(`<p>a</p>`) {
		t.Errorf("Render did not rebuild the value: %q", got)
	}
}

// deepValue nests past x/net/html's 512-element limit, where its tree builder
// gives up. The words must survive that, and hostile content must not.
var deepValue = strings.Repeat("<div><b>", 300) + "a<script>alert(1)</script>\n<em>b</em>&#0;&#13;<style>x</style>"

// tooDeep opens and closes more elements than x/net/html will nest, so
// whatever follows it is read by the tokenizer path, not the tree builder.
var tooDeep = strings.Repeat("<span>", 600) + strings.Repeat("</span>", 600)

func TestHTMLDeepNestingKeepsWords(t *testing.T) {
	// Every case below depends on the tree builder refusing these values;
	// if a later x/net raises its limit they would all pass vacuously.
	for _, v := range []string{deepValue, tooDeep} {
		if _, err := html.Parse(strings.NewReader(v)); err == nil {
			t.Fatalf("x/net/html parsed a value meant to be too deep; the fallback is untested")
		}
	}
	link := `<a href="https://example.com">words</a>`
	for _, c := range []struct {
		name, in, want string
		f              Field
	}{
		{"content inside the deep nesting", deepValue, "<p><strong>a\n<em>b</em>\uFFFD&#13;</strong></p>", Field{}},
		{"an accepted link stays a link", tooDeep + "<p>" + link + "</p>", "<p>" + link + "</p>", Field{}},
		{"a refused link keeps its words", tooDeep + `<a href="javascript:alert(1)">a</a>`, "<p>a</p>", Field{}},
		{"Off still lowers links", tooDeep + "<p>" + link + "</p>", "<p>words</p>", Field{Off: Link}},
		{"marks survive", tooDeep + "<p><b>a</b> <i>b</i></p>", "<p><strong>a</strong> <em>b</em></p>", Field{}},
		{"line kinds survive", tooDeep + "<h2>T</h2><h4>S</h4><ul><li>a</li><li>b</li></ul><ol><li>c</li></ol>",
			"<h2>T</h2>\n<h3>S</h3>\n<ul>\n<li>a</li>\n<li>b</li>\n</ul>\n<ol>\n<li>c</li>\n</ol>", Field{}},
		{"the drop list applies", tooDeep + "<p>a<script>x</script><style>y</style><iframe>z</iframe><noscript>n</noscript><template>t</template>b</p>", "<p>ab</p>", Field{}},
		{"object keeps its words", tooDeep + "<object>fallback</object>", "<p>fallback</p>", Field{}},
		{"a slash does not close template", tooDeep + "<template/>hidden</template><p>visible</p>", "<p>visible</p>", Field{}},
		{"a slash does not close script", tooDeep + "<script/>alert(1)</script><p>visible</p>", "<p>visible</p>", Field{}},
		{"an unrelated end tag does not end a drop", tooDeep + "<template><b>hidden</i></b></p></div>still hidden</template><p>visible</p>", "<p>visible</p>", Field{}},
		{"a nested template does not end a drop", tooDeep + "<template><template>x</template>hidden</template><p>visible</p>", "<p>visible</p>", Field{}},
		{"an svg script with a slash holds nothing", tooDeep + "<svg><script/></svg><p>a</p>", "<p>a</p>", Field{}},
		// SVG and MathML are dropped whole on this path (the ruling in
		// parseHTMLTokens); what matters is that the drop ends where the
		// svg does, and only there.
		{"svg words are dropped", tooDeep + "<p>a<svg><text>hidden</text></svg>b</p>", "<p>ab</p>", Field{}},
		{"math words are dropped", tooDeep + "<p>a<math><mi>hidden</mi></math>b</p>", "<p>ab</p>", Field{}},
		{"template under foreignObject stays hidden", tooDeep + "<svg><foreignObject><template/>hidden</template></foreignObject></svg><p>visible</p>", "<p>visible</p>", Field{}},
		{"a nested self-closed script inside svg", tooDeep + "<svg><script><script/></script><text>inside</text></svg>", "", Field{}},
		{"words after it survive a nested self-closed script inside svg", tooDeep + "<svg><script><script/></script><text>inside</text></svg><p>after</p>", "<p>after</p>", Field{}},
		{"an svg style with a slash does not run past the svg", tooDeep + "<svg><style/>hidden</svg><p>visible</p>", "<p>visible</p>", Field{}},
		{"a self-closed svg suppresses nothing", tooDeep + "<p>a<svg/>b</p><p>c</p>", "<p>ab</p>\n<p>c</p>", Field{}},
		{"a self-closed svg inside an svg is not counted", tooDeep + "<svg><svg/>hidden</svg><p>visible</p>", "<p>visible</p>", Field{}},
		{"a nested svg is counted", tooDeep + "<svg><svg>x</svg>hidden</svg><p>visible</p>", "<p>visible</p>", Field{}},
		{"stray end tags inside svg do not end it", tooDeep + "<svg></g></foreignObject></math></p>hidden</svg><p>visible</p>", "<p>visible</p>", Field{}},
		{"an unclosed svg drops to the end, keeping what came before", tooDeep + "<p>a</p><svg><text>hidden<p>more", "<p>a</p>", Field{}},
		{"a trailing br adds no line", tooDeep + "<p>a<br></p>", "<p>a</p>", Field{}},
		{"a br-only paragraph is one empty line", tooDeep + "<p>a</p><p><br></p><p>b</p>", "<p>a</p>\n<p></p>\n<p>b</p>", Field{}},
		// An unclosed head is closed by the first body content; it must not
		// swallow every word after it.
		{"an unclosed head ends at body content", "<head><title>t</title>" + tooDeep + "<p>a</p>", "<p>a</p>", Field{}},
		{"words close an unclosed head and are kept", "<head><title>t</title>words" + tooDeep, "<p>words</p>", Field{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := c.f.Normalize(c.in)
			if got != c.want {
				t.Errorf("Normalize = %q, want %q", got, c.want)
			}
			if again := c.f.Normalize(got); again != got {
				t.Errorf("Normalize drifted: %q then %q", got, again)
			}
		})
	}
}

// TestHTMLTokenPathMatchesTreePath holds the deep-nesting fallback to the
// normal reader: on every shared fixture, hostile ones included, it must read
// the same document, so the fallback cannot quietly become a weaker reader.
func TestHTMLTokenPathMatchesTreePath(t *testing.T) {
	for _, fx := range loadFixtures(t, "testdata/codec/html.json") {
		// The token path drops SVG and MathML whole where the tree path keeps
		// their words (the ruling in parseHTMLTokens), so fixtures holding
		// them are out of this comparison; TestHTMLDeepNestingKeepsWords
		// covers that path's SVG handling instead.
		if in := strings.ToLower(fx.In); strings.Contains(in, "<svg") || strings.Contains(in, "<math") {
			continue
		}
		f := Field{Off: parseOff(t, fx.Off), Single: fx.Single}
		got := f.write(lower(parseHTMLTokens(strings.ToValidUTF8(fx.In, "\uFFFD")), f))
		if got != fx.Out {
			t.Errorf("%s: token path read %q, tree path %q", fx.Name, got, fx.Out)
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
// with no atoms registered.
func onlyWriterMarkup(t *testing.T, label, out string) {
	t.Helper()
	root, err := html.Parse(strings.NewReader(out))
	if err != nil {
		t.Fatalf("%s: parsing output: %v", label, err)
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.ElementNode:
			if n.Namespace != "" || !writerElements[n.Data] {
				t.Errorf("%s: output %q holds element %s:%s", label, out, n.Namespace, n.Data)
			}
			for _, a := range n.Attr {
				if n.Data != "a" || a.Key != "href" || a.Namespace != "" {
					t.Errorf("%s: output %q holds attribute %s on %s", label, out, a.Key, n.Data)
				} else if !linkOK(a.Val) {
					t.Errorf("%s: output %q links to %q", label, out, a.Val)
				}
			}
		case html.CommentNode, html.DoctypeNode:
			t.Errorf("%s: output %q holds a comment or doctype", label, out)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
}

func FuzzNormalizeHTML(f *testing.F) {
	for _, fx := range loadFixtures(f, "testdata/codec/html.json") {
		f.Add(fx.In, uint16(parseOff(f, fx.Off)), fx.Single)
	}
	for _, v := range hostileValues {
		f.Add(v, uint16(0), false)
	}
	f.Add(deepValue, uint16(0), false)
	f.Add(deepValue, uint16(0), true)
	f.Fuzz(func(t *testing.T, in string, off uint16, single bool) {
		fd := Field{Off: Feature(off), Single: single}
		once := fd.Normalize(in)
		if twice := fd.Normalize(once); twice != once {
			t.Fatalf("not idempotent for %q (off=%b single=%v)\n once %q\ntwice %q", in, off, single, once, twice)
		}
		// Render is the same rebuild for an HTML field; if they ever differ,
		// a page shows something other than what was saved.
		if r := fd.Render(in); string(r) != once {
			t.Fatalf("Render(%q) = %q, Normalize = %q", in, r, once)
		}
		onlyWriterMarkup(t, "Normalize", once)

		// The same input behind tooDeep goes through the tokenizer path,
		// which a hostile client can pick at will, so it is held to the
		// same two properties.
		deep := fd.Normalize(tooDeep + in)
		if twice := fd.Normalize(deep); twice != deep {
			t.Fatalf("token path not idempotent for %q (off=%b single=%v)\n once %q\ntwice %q", in, off, single, deep, twice)
		}
		onlyWriterMarkup(t, "Normalize(tooDeep+in)", deep)
	})
}
