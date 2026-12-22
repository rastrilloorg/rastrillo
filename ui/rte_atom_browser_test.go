//go:build browser

package ui_test

import (
	"bytes"
	"encoding/json"
	"html/template"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/rte"
)

// tagChip is the Go half of test-atom.js's tag: what a page shows for one.
// It is built with html/template because its input is stored content, which
// anyone who can post the form controls (rte.Atom has the trust rule).
var tagChip = template.Must(template.New("chip").Parse(`<b class="chip" ` +
	`data-id="{{.ID}}">{{.Text}}</b>`))

func renderTag(attrs map[string]string, text string) template.HTML {
	var builder bytes.Buffer
	if err := tagChip.Execute(&builder, map[string]string{"ID": attrs["id"],
		"Text": text}); err != nil {
		panic(err)
	}
	return template.HTML(builder.String())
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
		{Name: "body", Label: "Body",
			Editor: rte.Field{Atoms: []rte.Atom{tag}}},
		{Name: "notes", Label: "Notes", Editor: rte.Field{Format: rte.Markdown,
			Atoms: []rte.Atom{tag}}},
	}
	rig, saves := rteRigWith(t, fields, rteExtras{
		modules: []string{"/testdata/test-atom.js"},
		html: `<button type="button" data-test-insert-tag="body">Tag in ` +
			`Body</button>` +
			`<button type="button" data-test-insert-tag="notes">Tag in ` +
			`Notes</button>`,
	})
	rteOpen(t, rig, fields)

	var declared []string
	rig.Run(readRTE(`[...document.querySelectorAll("textarea[data-rst-`+
		`rte]")].map((f) => f.dataset.rstRteAtoms)`, &declared))
	if strings.Join(declared, "|") != "tag|tag" {
		t.Errorf("the fields declare atoms %q, want tag on each", declared)
	}
	var schemaHasCard bool
	rig.Run(readRTE(`!!document.getElementById("body-editor").rteEditor.`+
		`view.state.schema.nodes.card`, &schemaHasCard))
	if schemaHasCard {
		t.Error("the editor built card, which the field does not declare")
	}

	want := map[string]string{
		"body": `<p>Hi <span data-rst-atom="tag" data-id="7">seven</span> ` +
			`there</p>`,
		"notes": `Hi <span data-rst-atom="tag" data-id="7">seven</span> there`,
	}
	for _, field := range fields {
		rig.Run(chromedp.Click(chromedp.CSS("#"+field.Name+"-editor")),
			typeText("Hi "),
			chromedp.Click(chromedp.CSS(`[data-test-insert-tag="`+field.Name+
				`"]`)), typeText(" there"))
		waitValue(t, rig, field.Name, want[field.Name])

		// The editor draws the app's chip, and moves it whole: the
		// person's caret cannot go inside it.
		var chip struct {
			Text, Editable string
			N              int
		}
		rig.Run(readRTE(`(() => {
            const sel = "#`+field.Name+`-editor .test-atom-tag";
            const chips = document.querySelectorAll(sel);
            return {
                N: chips.length, Text: chips[0]?.textContent || "",
                Editable: chips[0]?.getAttribute("contenteditable") || "",
            };
        })()`, &chip))
		if chip.N != 1 || chip.Text != "seven" || chip.Editable != "false" {
			t.Errorf("%s: the editor shows %d chips, the first %q with "+
				"contenteditable=%q; want one, seven, false", field.Name,
				chip.N, chip.Text, chip.Editable)
		}
	}
	rig.Screen("form", "an atom in each editor")

	got := rteSubmit(t, rig, saves)
	for _, field := range fields {
		if raw := strings.ReplaceAll(got.Raw[field.Name], "\r\n",
			"\n"); raw != want[field.Name] ||
			got.Stored[field.Name] != want[field.Name] {
			t.Errorf("%s: posted %q, stored %q, want %q", field.Name, raw,
				got.Stored[field.Name], want[field.Name])
		}
		// The page the stored value is shown on draws the atom through the
		// app's renderer, not as stored.
		rendered := string(field.Editor.Render(got.Stored[field.Name]))
		if rendered !=
			`<p>Hi <b class="chip" data-id="7">seven</b> there</p>` {
			t.Errorf("%s: Render = %q", field.Name, rendered)
		}
	}

	// Opened again, the stored atom comes back as an atom, and an
	// untouched save stores it byte for byte.
	for index := range fields {
		fields[index].Value = want[fields[index].Name]
	}
	rteOpen(t, rig, fields)
	var chips int
	rig.Run(readRTE(`document.querySelectorAll(".rte-editor `+
		`.test-atom-tag").length`, &chips))
	if chips != 2 {
		t.Errorf("reopened, the editors show %d chips, want 2", chips)
	}
	got = rteSubmit(t, rig, saves)
	for _, field := range fields {
		if got.Stored[field.Name] != want[field.Name] {
			t.Errorf("%s: an untouched save stored %q, want %q", field.Name,
				got.Stored[field.Name], want[field.Name])
		}
	}
}

// TestRTEFieldAtomRegisteredLate: an app's atom module that arrives after the
// page has loaded (a dynamic import, a module added by script) still gets its
// editor. Until every atom a field declares is registered the field waits as
// the plain textarea, usable and holding its value; then registerAtom mounts
// it, and the atom works as if it had been there from the start.
func TestRTEFieldAtomRegisteredLate(t *testing.T) {
	tag := rte.Atom{Name: "tag", Attrs: []string{"id"}, Render: renderTag}
	fields := []rteField{
		{Name: "body", Label: "Body",
			Value:  `<p><span data-rst-atom="tag" data-id="1">one</span></p>`,
			Editor: rte.Field{Atoms: []rte.Atom{tag}}},
		{Name: "plain", Label: "Plain", Editor: rte.Field{}},
	}
	rig, saves := rteRigWith(t, fields, rteExtras{
		html: `<button type="button" data-test-insert-tag="body">Tag in ` +
			`Body</button>`,
	})
	// The field without atoms mounts as ever; the one waiting for tag does
	// not, and is not failed either.
	rteOpen(t, rig, fields[1:])
	var state struct {
		Ready, Waiting, Failed string
		Hidden, Editor         bool
	}
	rig.Run(readRTE(`(() => { const f = document.getElementById("body");
		return {Ready: document.readyState,
			Waiting: f.dataset.rteWaiting || "",
			Failed: f.dataset.rteFailed || "",
			Hidden: f.hidden, Editor: !!document.getElementById("body-editor")};
	})()`, &state))
	if state.Ready != "complete" || state.Waiting != "tag" ||
		state.Failed != "" || state.Hidden || state.Editor {
		t.Fatalf("before its atom is registered the field is %+v; want "+
			"the page loaded and the field a visible textarea waiting for tag",
			state)
	}

	var imported bool
	rig.Run(readRTE(`import("/testdata/test-atom.js").then(() => true)`,
		&imported,
		chromedp.EvalAwaitPromise))
	rig.Run(chromedp.WaitReady(chromedp.CSS("#body-editor")))
	var chips int
	rig.Run(readRTE(`document.querySelectorAll("#body-editor `+
		`.test-atom-tag").length`, &chips))
	if chips != 1 {
		t.Errorf("once tag is registered the editor shows %d chips, want "+
			"the stored one", chips)
	}

	rig.Run(chromedp.Click(chromedp.CSS("#body-editor")),
		press([]rune(kb.End)[0], 0), typeText(" and "),
		chromedp.Click(chromedp.CSS(`[data-test-insert-tag="body"]`)))
	want := `<p><span data-rst-atom="tag" data-id="1">one</span> and ` +
		`<span data-rst-atom="tag" data-id="7">seven</span></p>`
	waitValue(t, rig, "body", want)
	got := rteSubmit(t, rig, saves)
	if raw := strings.ReplaceAll(got.Raw["body"], "\r\n", "\n"); raw != want ||
		got.Stored["body"] != want {
		t.Errorf("posted %q, stored %q, want %q", raw, got.Stored["body"], want)
	}
}

// TestRTEFieldNativeClipboardDropsUnreadContent: a clipboard or a drag in
// ProseMirror's own shape (data-pm-slice) is read by the schema's parse rules
// rather than the paste mapper. Those rules must not read what the server's
// reader drops (script, style, template, iframe, noscript): ProseMirror's own
// parser walks into an iframe's raw text, and an atom's words were the
// element's whole textContent, script included. Either way the dropped
// content became ordinary words, which the server then keeps. And a
// <style> reached ProseMirror's own parse, whose live style sheet broke
// the default CSP.
func TestRTEFieldNativeClipboardDropsUnreadContent(t *testing.T) {
	tag := rte.Atom{Name: "tag", Attrs: []string{"id"}, Render: renderTag}
	fields := []rteField{
		{Name: "body", Label: "Body",
			Editor: rte.Field{Atoms: []rte.Atom{tag}}},
		{Name: "notes", Label: "Notes", Editor: rte.Field{Format: rte.Markdown,
			Atoms: []rte.Atom{tag}}},
	}
	rig, saves := rteRigWith(t, fields,
		rteExtras{modules: []string{"/testdata/test-atom.js"}})
	// The <style> also proves the dropped elements go before ProseMirror
	// parses the HTML into a document of its own: there a style sheet is
	// live, and applying it breaks the default CSP, which the harness
	// fails on as a console error. So does the style attribute, which
	// rte-field renames before any parse.
	const clip = `<style>p{color:red}</style><p data-pm-slice="1 1 []" ` +
		`style="color:blue">a<iframe>hidden frame content</iframe>` +
		`<span data-rst-atom="tag" data-id="7">seven<script>SECRET()</script>` +
		`<style>span{color:red}</style></span>` +
		`<noscript>NOSCRIPT</noscript><template>TEMPLATE</template>b</p>`
	want := map[string]string{
		"body":  `<p>a<span data-rst-atom="tag" data-id="7">seven</span>b</p>`,
		"notes": `a<span data-rst-atom="tag" data-id="7">seven</span>b`,
	}
	for _, how := range []string{"paste", "drop"} {
		t.Run(how, func(t *testing.T) {
			rteOpen(t, rig, fields)
			for _, field := range fields {
				args, _ := json.Marshal([]string{field.Name + "-editor", how,
					clip})
				editor := chromedp.CSS("#" + field.Name + "-editor")
				rig.Run(chromedp.Click(editor))
				rig.Run(chromedp.Evaluate[chromedp.Void](`((id, how, html) => {
					const ed = document.getElementById(id);
					const dt = new DataTransfer();
					dt.setData("text/plain", "ab");
					dt.setData("text/html", html);
					if (how === "paste") {
						ed.dispatchEvent(new ClipboardEvent("paste", {
                            clipboardData: dt,
                            bubbles: true, cancelable: true,
                        }));
					} else {
						const r = ed.firstElementChild.getBoundingClientRect();
						ed.dispatchEvent(new DragEvent("drop", {
                            dataTransfer: dt,
                            clientX: r.left + 2,
                            clientY: r.top + r.height / 2,
                            bubbles: true, cancelable: true,
                        }));
					}
					return true;
				})(...` + string(args) + `)`))
				waitValue(t, rig, field.Name, want[field.Name])
				var shown string
				rig.Run(readRTE(`document.getElementById("`+field.Name+
					`-editor").textContent`, &shown))
				if shown != "asevenb" {
					t.Errorf("%s: the editor shows %q, want only asevenb",
						field.Name, shown)
				}
			}
			got := rteSubmit(t, rig, saves)
			for _, field := range fields {
				if raw := strings.ReplaceAll(got.Raw[field.Name], "\r\n",
					"\n"); raw != want[field.Name] ||
					got.Stored[field.Name] != want[field.Name] {
					t.Errorf("%s: posted %q, stored %q, want %q", field.Name,
						raw, got.Stored[field.Name], want[field.Name])
				}
			}
		})
	}
}

func TestRTEFieldOpensAfterACustomBlock(t *testing.T) {
	const card = `<div data-rst-atom="card" data-id="7">Harbour</div>`
	const tail = "\n<p>t</p>"
	editor := rte.Field{Atoms: []rte.Atom{{
		Name: "card", Block: true, Attrs: []string{"id", "size"},
	}}}
	for _, test := range []struct {
		name, body, want string
		typeKey, click   bool
	}{
		{"paste", card + tail, card + "\n<p>hellot</p>", false, false},
		{"paste at end", card, card + "\n<p>hello</p>", false, false},
		{"type", card + tail, card + "\n<p>xt</p>", true, false},
		{"type at end", card, card + "\n<p>x</p>", true, false},
		{"replace selected", card + tail, "<p>hello</p>" + tail, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fields := []rteField{{
				Name: "body", Label: "Body", Editor: editor, Value: test.body,
			}}
			rig, saves := rteRigWith(t, fields, rteExtras{
				modules: []string{"/testdata/test-atom.js"},
			})
			rteOpen(t, rig, fields)
			if test.click {
				rig.Run(chromedp.Click(chromedp.CSS(`[data-rst-atom="card"]`)))
			} else {
				last := chromedp.CSS(`[data-cmd="insertOrderedList"]`)
				rig.Run(chromedp.Focus(last), press('\t', 0))
			}
			if !harness.Evaluate[bool](rig,
				`document.activeElement.id === "body-editor"`) {
				t.Fatal("the editor did not have focus")
			}
			if test.typeKey {
				rig.Run(press('x', 0))
				waitValue(t, rig, "body", test.want)
			} else {
				rig.Run(chromedp.Evaluate[chromedp.Void](`(() => {
					const data = new DataTransfer();
					data.setData("text/plain", "hello");
					document.activeElement.dispatchEvent(new ClipboardEvent(
						"paste", {clipboardData: data, bubbles: true,
							cancelable: true}));
				})()`))
			}
			checkDraft(t, rig, test.want, true)
			got := rteSubmit(t, rig, saves)
			if got.Stored["body"] != test.want {
				t.Errorf("stored %q, want %q", got.Stored["body"], test.want)
			}
		})
	}
}
