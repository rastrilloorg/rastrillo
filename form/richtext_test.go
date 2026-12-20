package form_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/rte"
)

// Required on a rich-text field means "has words or an atom", end to end:
// form checks Required against what Normalize returns, and rte's Normalize
// stores a wordless body as "". An external test package, so form itself
// still imports nothing of rte's.
func TestRequiredRichTextNeedsWords(t *testing.T) {
	atoms := []rte.Atom{{Name: "tag", Attrs: []string{"id"}}}
	for _, testCase := range []struct {
		name   string
		editor rte.Field
		body   string
		marked bool
		ok     bool
	}{
		{"html: two empty paragraphs", rte.Field{}, "<p></p><p></p>", true,
			false},
		{"html: whitespace-only lines, typed", rte.Field{},
			" \r\n\t\r\n", false, false},
		{"html: whitespace-only paragraphs", rte.Field{},
			"<p> </p>\n<p>\t</p>", true, false},
		{"markdown: whitespace-only lines", rte.Field{Format: rte.Markdown},
			"  \n\t\n", false, false},
		{"html: no-break spaces only", rte.Field{},
			"<p>&nbsp;</p><p>\u00a0</p>", true, false},
		{"html: zero-width spaces only", rte.Field{},
			"<p>\u200b\ufeff</p>", true, false},
		{"markdown: no-break spaces only", rte.Field{Format: rte.Markdown},
			"\u00a0\n\u00a0", false, false},
		{"html: a direction mark only", rte.Field{},
			"<p>&lrm;</p><p>\u200f</p>", true, false},
		{"html: a soft hyphen only", rte.Field{}, "<p>&shy;</p>", true, false},
		{"html: a direction mark and a word", rte.Field{},
			"<p>&rlm;hi</p>", true, true},
		{"html: a no-break space and a word", rte.Field{},
			"<p>&nbsp;hi</p>", true, true},
		{"html: words", rte.Field{}, "<p>hi</p><p></p>", true, true},
		{"markdown: words", rte.Field{Format: rte.Markdown}, "hi", false, true},
		{"html: an atom alone", rte.Field{Atoms: atoms},
			`<p><span data-rst-atom="tag" data-id="7">seven</span></p>`, true,
			true},
		{"markdown: an atom alone", rte.Field{Format: rte.Markdown,
			Atoms: atoms}, `<span data-rst-atom="tag" data-id="7">seven</span>`,
			false, true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			values := url.Values{"Body": {testCase.body}}
			if testCase.marked {
				values.Set("Body"+rte.EditorMark, "1")
			}
			request := httptest.NewRequest(http.MethodPost, "/",
				strings.NewReader(values.Encode()))
			request.Header.Set("Content-Type",
				"application/x-www-form-urlencoded")
			parsed := form.Parse(request, form.Field{Name: "Body",
				Kind: form.Textarea, Required: true,
				Normalize: testCase.editor.NormalizeFor(request, "Body")})
			if parsed.OK() != testCase.ok {
				t.Errorf("OK = %v, want %v (stored %q, errors %v)", parsed.OK(),
					testCase.ok, parsed.String("Body"), parsed.Errors())
			}
		})
	}
}
