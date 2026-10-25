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
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

// A value typed into the bare textarea (no editor mark) is plain text in an
// HTML field: every character survives, each line a paragraph. The editor's
// own submissions (marked) are HTML. Markdown is read as Markdown either way.
func TestNormalizeForReadsTheValueAsItWasWritten(t *testing.T) {
	for _, c := range []struct {
		name   string
		f      Field
		value  string
		marked bool
		want   string
	}{
		{"typed: a less-than", Field{}, "x<y", false, "<p>x&lt;y</p>"},
		{"typed: a tag's spelling", Field{}, "use <b> for bold", false, "<p>use &lt;b&gt; for bold</p>"},
		{"typed: an entity's spelling", Field{}, "a &amp; b", false, "<p>a &amp;amp; b</p>"},
		{"typed: lines from a textarea", Field{}, "one\r\n\r\ntwo\r\n", false, "<p>one</p>\n<p>two</p>"},
		{"typed: a script is words", Field{}, "<script>x</script>", false, "<p>&lt;script&gt;x&lt;/script&gt;</p>"},
		{"typed: single line", Field{Single: true}, "a<b", false, "a&lt;b"},
		{"editor: HTML", Field{}, "<p><strong>b</strong> x&lt;y</p>", true, "<p><strong>b</strong> x&lt;y</p>"},
		{"editor: still normalised", Field{}, `<p onclick="x()">Hi</p><script>x</script>`, true, "<p>Hi</p>"},
		{"markdown: unmarked", Field{Format: Markdown}, "**b** x<y", false, `**b** x\<y`},
		{"markdown: marked", Field{Format: Markdown}, "**b** x<y", true, `**b** x\<y`},
	} {
		t.Run(c.name, func(t *testing.T) {
			form := url.Values{"Body": {c.value}}
			if c.marked {
				form.Set("Body"+EditorMark, "1")
			}
			r := posted(form)
			if got := c.f.NormalizeFor(r, "Body")(r.PostFormValue("Body")); got != c.want {
				t.Errorf("stored %q, want %q", got, c.want)
			}
		})
	}
}

// Another field's mark is not this one's.
func TestNormalizeForReadsOnlyItsOwnMark(t *testing.T) {
	r := posted(url.Values{"Body": {"x<y"}, "Summary" + EditorMark: {"1"}})
	if got := (Field{}).NormalizeFor(r, "Body")("x<y"); got != "<p>x&lt;y</p>" {
		t.Errorf("stored %q", got)
	}
}

// rte-field.js adds the mark; the server reads it. One spelling each side.
func TestEditorMarkMatchesTheScript(t *testing.T) {
	src, err := os.ReadFile("static/rte-field.js")
	if err != nil {
		t.Fatal(err)
	}
	if want := `const EDITOR_MARK = "` + EditorMark + `";`; !strings.Contains(string(src), want) {
		t.Errorf("rte-field.js does not declare %s", want)
	}
}
