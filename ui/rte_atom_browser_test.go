//go:build browser

package ui_test

import (
	"bytes"
	"html/template"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"amadan.net/rastrillo/rastrillo/rte"
)

// tagChip is the Go half of test-atom.js's tag: what a page shows for one.
// It is built with html/template because its input is stored content, which
// anyone who can post the form controls (rte.Atom has the trust rule).
var tagChip = template.Must(template.New("chip").Parse(`<b class="chip" data-id="{{.ID}}">{{.Text}}</b>`))

func renderTag(attrs map[string]string, text string) template.HTML {
	var b bytes.Buffer
	if err := tagChip.Execute(&b, map[string]string{"ID": attrs["id"], "Text": text}); err != nil {
		panic(err)
	}
	return template.HTML(b.String())
}

// TestRTEFieldAtom is an app atom end to end: declared once in Go (the
// field's rte.Atom, with its renderer) and once in JS (testdata/test-atom.js,
// an app module that imports rte-field.js by its plain name while the page
// links the hashed one). The page's button inserts one, the person types
// around it, and the server stores the tag both codecs write, in both
// formats, and renders it through the app's renderer.
//
// test-atom.js registers card as well; these fields do not declare it, so
// the editor does not build it.
func TestRTEFieldAtom(t *testing.T) {
	tag := rte.Atom{Name: "tag", Attrs: []string{"id"}, Render: renderTag}
	fields := []rteField{
		{Name: "body", Label: "Body", Editor: rte.Field{Atoms: []rte.Atom{tag}}},
		{Name: "notes", Label: "Notes", Editor: rte.Field{Format: rte.Markdown, Atoms: []rte.Atom{tag}}},
	}
	rig, saves := rteRigWith(t, fields, rteExtras{
		modules: []string{"/testdata/test-atom.js"},
		html: `<button type="button" data-test-insert-tag="body">Tag in Body</button>` +
			`<button type="button" data-test-insert-tag="notes">Tag in Notes</button>`,
	})
	rteOpen(t, rig, fields)

	var declared []string
	rig.Run(chromedp.Evaluate(`[...document.querySelectorAll("textarea[data-rst-rte]")].map((f) => f.dataset.rstRteAtoms)`, &declared))
	if strings.Join(declared, "|") != "tag|tag" {
		t.Errorf("the fields declare atoms %q, want tag on each", declared)
	}
	var schemaHasCard bool
	rig.Run(chromedp.Evaluate(`!!document.getElementById("body-editor").rteEditor.view.state.schema.nodes.card`, &schemaHasCard))
	if schemaHasCard {
		t.Error("the editor built card, which the field does not declare")
	}

	want := map[string]string{
		"body":  `<p>Hi <span data-rst-atom="tag" data-id="7">seven</span> there</p>`,
		"notes": `Hi <span data-rst-atom="tag" data-id="7">seven</span> there`,
	}
	for _, f := range fields {
		rig.Run(chromedp.Click("#"+f.Name+"-editor", chromedp.ByQuery), typeText("Hi "),
			chromedp.Click(`[data-test-insert-tag="`+f.Name+`"]`, chromedp.ByQuery), typeText(" there"))
		waitValue(t, rig, f.Name, want[f.Name])

		// The editor draws the app's chip, and moves it whole: the
		// person's caret cannot go inside it.
		var chip struct {
			Text, Editable string
			N              int
		}
		rig.Run(chromedp.Evaluate(`(() => { const c = document.querySelectorAll("#`+f.Name+`-editor .test-atom-tag");
			return {N: c.length, Text: c[0] ? c[0].textContent : "", Editable: c[0] ? c[0].getAttribute("contenteditable") : ""}; })()`, &chip))
		if chip.N != 1 || chip.Text != "seven" || chip.Editable != "false" {
			t.Errorf("%s: the editor shows %d chips, the first %q with contenteditable=%q; want one, seven, false", f.Name, chip.N, chip.Text, chip.Editable)
		}
	}
	rig.Screen("form", "an atom in each editor")

	got := rteSubmit(t, rig, saves)
	for _, f := range fields {
		if raw := strings.ReplaceAll(got.Raw[f.Name], "\r\n", "\n"); raw != want[f.Name] || got.Stored[f.Name] != want[f.Name] {
			t.Errorf("%s: posted %q, stored %q, want %q", f.Name, raw, got.Stored[f.Name], want[f.Name])
		}
		// The page the stored value is shown on draws the atom through the
		// app's renderer, not as stored.
		if r := string(f.Editor.Render(got.Stored[f.Name])); r != `<p>Hi <b class="chip" data-id="7">seven</b> there</p>` {
			t.Errorf("%s: Render = %q", f.Name, r)
		}
	}

	// Opened again, the stored atom comes back as an atom, and an
	// untouched save stores it byte for byte.
	for i := range fields {
		fields[i].Value = want[fields[i].Name]
	}
	rteOpen(t, rig, fields)
	var chips int
	rig.Run(chromedp.Evaluate(`document.querySelectorAll(".rte-editor .test-atom-tag").length`, &chips))
	if chips != 2 {
		t.Errorf("reopened, the editors show %d chips, want 2", chips)
	}
	got = rteSubmit(t, rig, saves)
	for _, f := range fields {
		if got.Stored[f.Name] != want[f.Name] {
			t.Errorf("%s: an untouched save stored %q, want %q", f.Name, got.Stored[f.Name], want[f.Name])
		}
	}
}
