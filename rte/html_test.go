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

func TestHTMLDeepNestingKeepsWords(t *testing.T) {
	f := Field{}
	got := f.Normalize(deepValue)
	if want := "<p>a</p>\n<p>b\uFFFD&#13;</p>"; got != want {
		t.Errorf("Normalize(deep) = %q, want %q", got, want)
	}
	if again := f.Normalize(got); again != got {
		t.Errorf("Normalize(deep) drifted: %q then %q", got, again)
	}
	// An unclosed head is closed by the first body content; it must not
	// swallow every word after it. The title's words are kept: on this path
	// keeping a stray word beats losing a document.
	if got, want := f.Normalize("<head><title>t</title>"+deepValue), "<p>t</p>\n<p>a</p>\n<p>b�&#13;</p>"; got != want {
		t.Errorf("Normalize(head + deep) = %q, want %q", got, want)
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
	})
}
