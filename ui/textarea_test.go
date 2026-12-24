package ui

import (
	"strings"
	"testing"

	"golang.org/x/net/html"

	"amadan.net/rastrillo/rastrillo/rte"
)

// textareaValue is what a browser puts in the page's one textarea. It
// parses the markup because the line break HTML drops after the opening
// tag is still there in the bytes.
func textareaValue(t *testing.T, markup string) string {
	t.Helper()
	page, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		t.Fatal(err)
	}
	var found []*html.Node
	for node := range page.Descendants() {
		if node.Type == html.ElementNode && node.Data == "textarea" {
			found = append(found, node)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d textareas, want 1:\n%s", len(found), markup)
	}
	var value strings.Builder
	for child := range found[0].ChildNodes() {
		value.WriteString(child.Data)
	}
	return value.String()
}

// A form shown again after a refusal, or opened to edit, must hold what
// was typed: a value that changes there is saved changed.
func TestATextareaShowsTheValueItWasGiven(t *testing.T) {
	for _, partial := range []struct {
		name string
		keys map[string]any
	}{
		{"field-textarea", map[string]any{}},
		{"rte-field", map[string]any{
			"Editor": rte.Field{Format: rte.Markdown},
		}},
	} {
		for _, test := range []struct{ name, value, want string }{
			{"nothing", "", ""},
			{"one line", "Hello", "Hello"},
			{"a line break first", "\nHello", "\nHello"},
			{"two line breaks first", "\n\nHello", "\n\nHello"},
			{"only a line break", "\n", "\n"},
			// A browser posts line breaks as CRLF, and reads them as LF.
			{"a posted line break first", "\r\nHello", "\nHello"},
			{"markup after a line break", "\n<b>&amp;", "\n<b>&amp;"},
		} {
			t.Run(partial.name+"/"+test.name, func(t *testing.T) {
				data := map[string]any{
					"Name": "body", "Label": "Body", "Value": test.value,
				}
				for key, value := range partial.keys {
					data[key] = value
				}
				got := textareaValue(t, render(t, partial.name, data))
				if got != test.want {
					t.Errorf("given %q, the textarea holds %q, want %q",
						test.value, got, test.want)
				}
			})
		}
	}
}
