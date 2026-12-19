package rte

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func posted(form url.Values) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/",
		strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}

// A value typed into the bare textarea (no editor mark) is plain text in an
// HTML field: every character survives, each line a paragraph. The editor's
// own submissions (marked) are HTML. Markdown is read as Markdown either way.
func TestNormalizeForReadsTheValueAsItWasWritten(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		f      Field
		value  string
		marked bool
		want   string
	}{
		{"typed: a less-than", Field{}, "x<y", false, "<p>x&lt;y</p>"},
		{"typed: a tag's spelling", Field{}, "use <b> for bold", false,
			"<p>use &lt;b&gt; for bold</p>"},
		{"typed: an entity's spelling", Field{}, "a &amp; b", false,
			"<p>a &amp;amp; b</p>"},
		{"typed: lines from a textarea", Field{}, "one\r\n\r\ntwo\r\n", false,
			"<p>one</p>\n<p>two</p>"},
		{"typed: a script is words", Field{}, "<script>x</script>", false,
			"<p>&lt;script&gt;x&lt;/script&gt;</p>"},
		{"typed: single line", Field{Single: true}, "a<b", false, "a&lt;b"},
		{"editor: HTML", Field{}, "<p><strong>b</strong> x&lt;y</p>", true,
			"<p><strong>b</strong> x&lt;y</p>"},
		{"editor: still normalised", Field{},
			`<p onclick="x()">Hi</p><script>x</script>`, true, "<p>Hi</p>"},
		{"markdown: unmarked", Field{Format: Markdown}, "**b** x<y", false,
			`**b** x\<y`},
		{"markdown: marked", Field{Format: Markdown}, "**b** x<y", true,
			`**b** x\<y`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			form := url.Values{"Body": {testCase.value}}
			if testCase.marked {
				form.Set("Body"+EditorMark, "1")
			}
			request := posted(form)
			if got := testCase.f.NormalizeFor(request,
				"Body")(request.PostFormValue("Body")); got != testCase.want {
				t.Errorf("stored %q, want %q", got, testCase.want)
			}
		})
	}
}

// Another field's mark is not this one's.
func TestNormalizeForReadsOnlyItsOwnMark(t *testing.T) {
	request := posted(url.Values{"Body": {"x<y"},
		"Summary" + EditorMark: {"1"}})
	if got := (Field{}).NormalizeFor(request,
		"Body")("x<y"); got != "<p>x&lt;y</p>" {
		t.Errorf("stored %q", got)
	}
}

// rte-field.js adds the mark; the server reads it. One spelling each side.
func TestEditorMarkMatchesTheScript(t *testing.T) {
	src, err := os.ReadFile("static/rte-field.js")
	if err != nil {
		t.Fatal(err)
	}
	if want := `const EDITOR_MARK = "` + EditorMark +
		`";`; !strings.Contains(string(src), want) {
		t.Errorf("rte-field.js does not declare %s", want)
	}
}

// A body with no words and no atoms is stored as "", whichever way it was
// written, so form.Parse's Required (checked against what Normalize returns)
// refuses it. Stored as markup, two empty paragraphs would pass Required as a
// body. A body holding only an atom has something in it, and a body with
// words keeps its empty lines byte for byte.
func TestNormalizeStoresAWordlessBodyEmpty(t *testing.T) {
	html, md := Field{}, Field{Format: Markdown}
	for _, testCase := range []struct {
		name   string
		f      Field
		value  string
		marked bool
		want   string
	}{
		{"html: two empty paragraphs", html, "<p></p><p></p>", true, ""},
		{"html: stored spelling of two empty lines", html,
			"<p></p>\n<p></p>", true, ""},
		{"html: whitespace-only paragraphs", html,
			"<p> </p>\n<p>\t</p><p><br></p>", true, ""},
		{"html: empty heading and list item", html,
			"<h2></h2><ul><li> </li></ul>", true, ""},
		{"html: a mark around nothing", html,
			"<p><strong> </strong></p><p></p>", true, ""},
		{"html: typed whitespace-only lines", html, " \r\n\t\r\n  ", false, ""},
		{"markdown: blank lines", md, "\n\n\n", false, ""},
		{"markdown: whitespace-only lines", md, "  \n\t\n \r\n", true, ""},
		{"html: no-break spaces, as the editor posts them", html,
			"<p>\u00a0</p><p>\u00a0\u00a0</p>", true, ""},
		{"html: no-break space as an entity", html, "<p>&nbsp;</p>", true, ""},
		{"html: narrow and figure spaces", html, "<p>\u202f\u2007</p>", true,
			""},
		{"html: zero-width characters", html,
			"<p>\u200b</p><p>\ufeff\u200d\u2060</p>", true, ""},
		{"html: typed no-break spaces", html, "\u00a0\r\n\u200b", false, ""},
		{"markdown: no-break spaces", md, "\u00a0\n\n\u00a0\u00a0", false, ""},
		{"markdown: zero-width spaces", md, "\u200b\n\ufeff", false, ""},
		{"html: a left-to-right mark", html, "<p>&lrm;</p>", true, ""},
		{"html: a right-to-left mark", html, "<p>\u200f</p>", true, ""},
		{"html: a soft hyphen", html, "<p>&shy;</p>", true, ""},
		{"markdown: direction marks and a soft hyphen", md,
			"\u200e\n\u200f\u00ad", false, ""},
		{"html: a direction mark beside a word stays", html,
			"<p>\u200eab</p>", true, "<p>\u200eab</p>"},
		{"html: a soft hyphen inside a word stays", html,
			"<p>a\u00adb</p>", true, "<p>a\u00adb</p>"},
		{"markdown: a soft hyphen inside a word stays", md,
			"a\u00adb\u200f", false, "a\u00adb\u200f"},
		{"html: a no-break space beside a word stays", html,
			"<p>\u00a0a</p>", true, "<p>\u00a0a</p>"},
		{"markdown: a no-break space beside a word stays", md, "\u00a0a", false,
			"\u00a0a"},
		{"html: words keep their empty lines", html,
			"<p>a</p><p></p><p></p>", true, "<p>a</p>\n<p></p>\n<p></p>"},
		{"markdown: words", md, "a\n\n\n\nb", false, "a\n\nb"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.marked {
				// A marked value is the format's own markup, which is also
				// what an API write hands Normalize directly.
				if got := testCase.f.Normalize(testCase.value); got !=
					testCase.want {
					t.Errorf("Normalize stored %q, want %q", got, testCase.want)
				}
			}
			form := url.Values{"Body": {testCase.value}}
			if testCase.marked {
				form.Set("Body"+EditorMark, "1")
			}
			request := posted(form)
			if got := testCase.f.NormalizeFor(request,
				"Body")(request.PostFormValue("Body")); got != testCase.want {
				t.Errorf("NormalizeFor stored %q, want %q", got, testCase.want)
			}
		})
	}

	// Only an atom, in either format: kept, so Required passes.
	for _, testCase := range []struct {
		name  string
		f     Field
		value string
	}{
		{"html: inline atom alone", Field{Atoms: testAtoms},
			`<p><span data-rst-atom="tag" data-id="7">seven</span></p>`},
		{"html: block atom alone", Field{Atoms: testAtoms},
			`<div data-rst-atom="card" data-id="1" data-size="s">card</div>`},
		{"html: atom among no-break spaces", Field{Atoms: testAtoms},
			"<p>\u00a0<span data-rst-atom=\"tag\" data-id=\"7\">seven</" +
				"span>\u00a0</p>"},
		{"html: atom with no words", Field{Atoms: testAtoms},
			`<p><span data-rst-atom="tag" data-id="7"></span></p>`},
		{"markdown: inline atom alone", Field{Format: Markdown,
			Atoms: testAtoms},
			`<span data-rst-atom="tag" data-id="7">seven</span>`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.f.Normalize(testCase.value); got == "" ||
				!strings.Contains(got, "data-rst-atom") {
				t.Errorf("Normalize(%q) = %q, want the atom kept",
					testCase.value, got)
			}
		})
	}
}
