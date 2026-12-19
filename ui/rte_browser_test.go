//go:build browser

// The rte-field partial with rte's own script mounted over it, served the
// way an app serves it: through rastrillo.Handler, so under the framework's
// default Content-Security-Policy, with rte.Assets() behind
// rastrillo.NewAssets and the form posting to a handler that reads it with
// form.Parse and the field's Normalize. This is where the partial (ui), the
// editor and its codecs (rte) and the server's normalising (form) first meet,
// and the harness's watchers make any CSP violation, console error or failed
// request a failure.
//
// Everything a person does here is real input: CDP key events and inserted
// text, mouse clicks on the toolbar, a paste event carrying a clipboard.
//
// Run it with:
//
//	go test -tags browser ./ui/ -run RTE
package ui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/rte"
	"amadan.net/rastrillo/rastrillo/ui"
)

// rteField is one rte-field on the test page.
type rteField struct {
	Name, Label, Value string
	Editor             rte.Field
}

// rteSave is what one submission reached the server as: the raw posted
// value, whether the editor's mark came with it, and what form.Parse stored
// after the field's NormalizeFor.
type rteSave struct {
	Raw, Stored map[string]string
	Marked      map[string]bool
	// All is every posted value, by name, in the order the form sent them.
	All map[string][]string
}

// rtePageTmpl is a page as an app's layout draws one: the stylesheet and the
// entry module from their hashed URLs, the app's own modules after it, the
// fields in a form. No inline script and no style attribute, which the
// default CSP refuses.
const rtePageTmpl = `{{define "page"}}<!doctype html><html lang="en">
<head><meta charset="utf-8"><title>rte</title>
<link rel="stylesheet" href="/core.css">
<link rel="stylesheet" href="/theme.css">
<link rel="stylesheet" href="{{.CSS}}">
<script type="module" src="{{.JS}}"></script>
{{range .Modules}}<script type="module" src="{{.}}"></script>{{end}}</head>
<body><main><form method="post" action="/save">
{{range .Fields}}{{template "rte-field" .}}{{end}}{{.Extra}}
<button type="submit" id="save">Save</button></form>
</main></body></html>{{end}}`

// rteRig serves fields on / and records every submission to /save.
func rteRig(t *testing.T, fields []rteField) (*harness.Rig, <-chan rteSave) {
	t.Helper()
	return rteRigWith(t, fields, rteExtras{})
}

// rteExtras is what a page adds to the fields: an app's own modules, linked
// after rte-field.js, and markup inside the form after the fields.
type rteExtras struct {
	modules []string
	html    template.HTML
}

// rteRigWith is rteRig with extras. rte's assets are served under /static/,
// beside rte's testdata under /testdata/, which is the layout rte's own test
// pages have: so testdata/test-atom.js, standing for an app's atom module,
// imports ../static/rte-field.js by its plain name while the page links the
// hashed one, as an app's module does.
func rteRigWith(t *testing.T, fields []rteField,
	extras rteExtras) (*harness.Rig, <-chan rteSave) {
	t.Helper()
	tmpl := template.Must(template.Must(template.New("").Funcs(ui.Funcs()).
		ParseFS(ui.Templates(), "*.html")).Parse(rtePageTmpl))
	theme, _ := ui.ThemeCSS("day")
	saves := make(chan rteSave, 4)
	rig := harness.New(t, func(string) http.Handler {
		assets := rastrillo.NewAssets(rte.Assets())
		mux := http.NewServeMux()
		mux.Handle("GET /static/", http.StripPrefix("/static/",
			assets.Handler()))
		mux.Handle("GET /testdata/", http.StripPrefix("/testdata/",
			http.FileServer(http.Dir("../rte/testdata"))))
		for path, css := range map[string][]byte{"/core.css": ui.CoreCSS(),
			"/theme.css": theme} {
			css := css
			mux.HandleFunc("GET "+path, func(response http.ResponseWriter,
				_ *http.Request) {
				response.Header().Set("Content-Type", "text/css")
				response.Write(css)
			})
		}
		mux.HandleFunc("GET /{$}", func(response http.ResponseWriter,
			_ *http.Request) {
			var data []map[string]any
			for _, field := range fields {
				data = append(data, map[string]any{"Name": field.Name,
					"Label": field.Label, "Value": field.Value,
					"Editor": field.Editor})
			}
			response.Header().Set("Content-Type", "text/html; charset=utf-8")
			if err := tmpl.ExecuteTemplate(response, "page", map[string]any{
				"CSS": "/static" + assets.Path("rte.css"), "JS": "/static" +
					assets.Path("rte-field.js"), "Fields": data,
				"Modules": extras.modules, "Extra": extras.html,
			}); err != nil {
				t.Errorf("rendering the page: %v", err)
			}
		})
		mux.HandleFunc("POST /save", func(response http.ResponseWriter,
			request *http.Request) {
			var specs []form.Field
			for _, field := range fields {
				specs = append(specs, form.Field{Name: field.Name,
					Kind:      form.Textarea,
					Normalize: field.Editor.NormalizeFor(request, field.Name)})
			}
			parsed := form.Parse(request, specs...)
			saved := rteSave{Raw: map[string]string{},
				Stored: map[string]string{}, Marked: map[string]bool{},
				All: map[string][]string{}}
			for key, values := range request.PostForm {
				saved.All[key] = append([]string(nil), values...)
			}
			for _, field := range fields {
				saved.Raw[field.Name] = request.PostFormValue(field.Name)
				saved.Stored[field.Name] = parsed.String(field.Name)
				saved.Marked[field.Name] = request.PostFormValue(field.Name+
					rte.EditorMark) == "1"
			}
			saves <- saved
			http.Redirect(response, request, "/saved", http.StatusSeeOther)
		})
		mux.HandleFunc("GET /saved", func(response http.ResponseWriter,
			_ *http.Request) {
			response.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(response,
				`<!doctype html><html lang="en"><title>saved</title>`+
					`<main id="saved">Saved</main></html>`)
		})
		handler, closeAll, err := rastrillo.Handler(rastrillo.Options{Mux: mux})
		if err != nil {
			t.Fatalf("rastrillo.Handler: %v", err)
		}
		t.Cleanup(func() { closeAll() })
		return handler
	})
	return rig, saves
}

// rteOpen loads the page and waits for every field's editor to be mounted.
func rteOpen(t *testing.T, rig *harness.Rig, fields []rteField) {
	t.Helper()
	var sel []string
	for _, field := range fields {
		sel = append(sel, "#"+field.Name+"-editor")
	}
	ctx, cancel := context.WithTimeout(rig.Context(), 60*time.Second)
	defer cancel()
	if err := chromedp.Do(ctx, chromedp.Navigate(rig.Origin+"/"),
		chromedp.WaitReady(chromedp.CSS(strings.Join(sel, ", ")))); err != nil {
		t.Fatalf("the page did not load: %v", err)
	}
	// WaitReady matches the first; every field must have its editor.
	var count int
	rig.Run(readRTE(fmt.Sprintf(`document.querySelectorAll(%q).length`,
		strings.Join(sel, ", ")), &count))
	if count != len(fields) {
		t.Fatalf("%d of %d editors mounted", count, len(fields))
	}
}

// rteSubmit clicks Save and returns what the server received.
func rteSubmit(t *testing.T, rig *harness.Rig, saves <-chan rteSave) rteSave {
	t.Helper()
	rig.Run(chromedp.Click(chromedp.CSS("#save")))
	rig.Screen("#saved", "after saving")
	select {
	case saved := <-saves:
		return saved
	case <-time.After(10 * time.Second):
		t.Fatal("the form was never posted")
		return rteSave{}
	}
}

// modifier is the one ProseMirror reads as Mod on the page's platform.
func modifier(t *testing.T, rig *harness.Rig) chromedp.Modifier {
	t.Helper()
	var mac bool
	rig.Run(readRTE(`/Mac|iP(hone|[oa]d)/.test(navigator.platform)`, &mac))
	if mac {
		return chromedp.ModifierMeta
	}
	return chromedp.ModifierCtrl
}

func send[P any](command cdp.Command[P, cdp.Empty], params P,
) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context,
		target *chromedp.Target) error {
		_, err := cdp.Call(ctx, target, command, params)
		return err
	})
}

func scriptsOff() chromedp.Action[chromedp.Void] {
	return send(emulation.SetScriptExecutionDisabled,
		emulation.SetScriptExecutionDisabledParams{Value: true})
}

// press sends one key with modifiers as one keydown and one keyup, the
// key's text riding on the keydown as a keyboard's does. chromedp's own
// encoding sends the text as a separate char event, which a browser takes
// as a second key: Enter that way is two new lines. A command modifier
// leaves the key no text at all.
func press(char rune, mods chromedp.Modifier) chromedp.Action[chromedp.Void] {
	var down, up *input.DispatchKeyEventParams
	var text string
	for _, ev := range kb.Encode(char) {
		switch ev.Type {
		case kb.KeyDown, kb.KeyRawDown:
			down = ev
		case kb.KeyUp:
			up = ev
		case kb.KeyChar:
			text = ev.Text
		}
	}
	down.Type = kb.KeyDown
	down.Modifiers |= int64(mods)
	up.Modifiers |= int64(mods)
	down.Text, down.UnmodifiedText = "", ""
	if mods&(chromedp.ModifierCtrl|chromedp.ModifierMeta) == 0 && text != "" {
		down.Text, down.UnmodifiedText = text, text
	}
	return chromedp.Steps(send(input.DispatchKeyEvent, *down),
		send(input.DispatchKeyEvent, *up))
}

func typeText(text string) chromedp.Action[chromedp.Void] {
	return send(input.InsertText, input.InsertTextParams{Text: text})
}

// Infer the type from the destination so anonymous probe structs only
// have to be written once.
func readRTE[T any](script string, out *T,
	options ...chromedp.EvaluateOption,
) chromedp.Action[chromedp.Void] {
	return harness.Into(out, chromedp.Evaluate[T](script, options...))
}

// waitValue polls a textarea until it holds want: ProseMirror reads typed
// text back from DOM mutations, which settle a task after the input event.
func waitValue(t *testing.T, rig *harness.Rig, id, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var got string
	for {
		rig.Run(readRTE(fmt.Sprintf(`document.getElementById(%q).value`, id),
			&got))
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("#%s holds %q, want %q", id, got, want)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// waitCaret polls until the editor's own selection is a caret at pos: a key
// that moves the caret is read by ProseMirror from selectionchange, which the
// browser queues as a task, and a paste before it lands acts on the old one.
func waitCaret(t *testing.T, rig *harness.Rig, id string, pos int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var got []int
	for {
		rig.Run(readRTE(fmt.Sprintf(`(() => { const s = `+
			`document.getElementById(%q).rteEditor.view.state.selection; `+
			`return [s.from, s.to]; })()`, id+"-editor"), &got))
		if len(got) == 2 && got[0] == pos && got[1] == pos {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("#%s-editor selection is %v, want a caret at %d", id,
				got, pos)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestRTEFieldUnderDefaultCSP(t *testing.T) {
	fields := []rteField{
		{Name: "body", Label: "Body", Editor: rte.Field{}},
		{Name: "notes", Label: "Notes", Editor: rte.Field{Format: rte.Markdown,
			Off: rte.Heading}},
	}
	rig, saves := rteRig(t, fields)
	rteOpen(t, rig, fields)
	rig.Screen("form", "the page with two editors")
	mod := modifier(t, rig)

	want := map[string]string{
		"body": "<p>Hello<strong> world</strong></p>\n<ul>\n<li>item</" +
			"li>\n</ul>",
		"notes": "Hello **world**\n\n- item",
	}
	for _, field := range fields {
		rig.Run(chromedp.Click(chromedp.CSS("#"+field.Name+"-editor")),
			typeText("Hello"), press('b', mod), typeText(" world"))
		rig.Run(press('\r', 0),
			chromedp.Click(chromedp.CSS(fmt.Sprintf(`[data-rst-rte-`+
				`toolbar=%q] [data-cmd="insertUnorderedList"]`, field.Name))),
			typeText("item"))
		waitValue(t, rig, field.Name, want[field.Name])
	}

	// The refused feature is refused on the page too: no heading button.
	var headings int
	rig.Run(readRTE(`document.querySelectorAll('[data-rst-rte-`+
		`toolbar="notes"] [data-cmd="heading"]').length`, &headings))
	if headings != 0 {
		t.Errorf("the Markdown field with headings off shows %d heading "+
			"buttons", headings)
	}
	rig.Screen("form", "after typing")

	got := rteSubmit(t, rig, saves)
	for _, field := range fields {
		// A form posts a textarea's line breaks as CRLF; the stored value
		// is Normalize's, which reads either.
		if raw := strings.ReplaceAll(got.Raw[field.Name], "\r\n",
			"\n"); raw != want[field.Name] {
			t.Errorf("%s posted %q, want %q", field.Name, raw, want[field.Name])
		}
		if got.Stored[field.Name] != want[field.Name] {
			t.Errorf("%s stored %q, want %q", field.Name,
				got.Stored[field.Name], want[field.Name])
		}
	}
}

// codecFixture is one entry of rte/testdata/codec/*.json.
type codecFixture struct {
	Name, In, Out string
	Off           []string
	Single        bool
}

// fixtureEditor is the field a fixture is written for.
func fixtureEditor(t *testing.T, format rte.Format, fx codecFixture) rte.Field {
	t.Helper()
	bits := map[string]rte.Feature{
		"heading": rte.Heading, "subheading": rte.Subheading,
		"bullets": rte.Bullets,
		"numbers": rte.Numbers, "bold": rte.Bold, "italic": rte.Italic,
		"link": rte.Link,
	}
	field := rte.Field{Format: format, Single: fx.Single}
	for _, name := range fx.Off {
		bit, ok := bits[name]
		if !ok {
			t.Fatalf("fixture %q: unknown feature %q", fx.Name, name)
		}
		field.Off |= bit
	}
	return field
}

// TestRTEFieldRoundTripIsStable: a stored value opened in the editor and
// saved again is stored byte for byte as it was. Every normalised value in
// the codec fixtures is loaded into its own field, as the field its fixture
// is written for. The form is posted twice: once untouched, and once after
// every editor has written its document back to its field, which is what any
// keystroke does.
func TestRTEFieldRoundTripIsStable(t *testing.T) {
	for _, testCase := range []struct {
		file   string
		format rte.Format
	}{{"html.json", rte.HTML}, {"markdown.json", rte.Markdown}} {
		t.Run(testCase.file, func(t *testing.T) {
			body, err := os.ReadFile("../rte/testdata/codec/" + testCase.file)
			if err != nil {
				t.Fatal(err)
			}
			var fxs []codecFixture
			if err := json.Unmarshal(body, &fxs); err != nil {
				t.Fatal(err)
			}
			var fields []rteField
			for index, fx := range fxs {
				fields = append(fields, rteField{Name: fmt.Sprintf("f%d",
					index), Label: fx.Name, Value: fx.Out,
					Editor: fixtureEditor(t, testCase.format, fx)})
			}
			rig, saves := rteRig(t, fields)
			// The editor posts the fixture's bytes: they are the codec's,
			// and the JS codec is held to it. What is stored is Normalize's,
			// which is the codec plus one rule: a body with nothing to show
			// is stored as "", so a field holding only a no-break space
			// (a character, which the codec keeps) passes Required as
			// empty. Expecting the codec's bytes there failed f29 after
			// that rule landed; Normalize may differ from the codec only by
			// storing "".
			check := func(when string, got rteSave) {
				t.Helper()
				for index, field := range fields {
					stored := field.Editor.Normalize(field.Value)
					if stored != field.Value && stored != "" {
						t.Errorf("%s (%s): Normalize gives %q, neither "+
							"the fixture's %q nor empty", fxs[index].Name,
							field.Name, stored, field.Value)
					}
					raw := strings.ReplaceAll(got.Raw[field.Name], "\r\n", "\n")
					if raw != field.Value || got.Stored[field.Name] != stored {
						t.Errorf("%s: %s (%s): posted %q, stored %q, want "+
							"posted %q, stored %q", when, fxs[index].Name,
							field.Name, raw, got.Stored[field.Name],
							field.Value, stored)
					}
				}
			}

			rteOpen(t, rig, fields)
			check("untouched", rteSubmit(t, rig, saves))

			rteOpen(t, rig, fields)
			var synced int
			rig.Run(readRTE(`(() => { const eds = `+
				`document.querySelectorAll(".rte-editor"); for (const e `+
				`of eds) e.rteEditor.sync(); return eds.length; })()`, &synced))
			if synced != len(fields) {
				t.Fatalf("synced %d editors, want %d", synced, len(fields))
			}
			check("written back by the editor", rteSubmit(t, rig, saves))
		})
	}
}

// TestRTEFieldWithoutScript: with script off the textarea is the field. What
// a person types into it is posted and the server normalises it.
func TestRTEFieldWithoutScript(t *testing.T) {
	fields := []rteField{{Name: "body", Label: "Body", Editor: rte.Field{}}}
	rig, saves := rteRig(t, fields)
	rig.Run(scriptsOff(), chromedp.Navigate(rig.Origin+"/"),
		chromedp.WaitVisible(chromedp.CSS("#body")))
	var toolbarHidden bool
	rig.Run(readRTE(`document.querySelector('[data-rst-rte-toolbar="body"]').`+
		`hidden && !document.querySelector(".rte-editor")`, &toolbarHidden))
	if !toolbarHidden {
		t.Error("with script off the toolbar is showing, or an editor is")
	}
	// What a person types into the bare textarea is text: the "<" in
	// "x<y" and the "<b>" they wrote are characters, kept, and each line
	// is a paragraph. Read as HTML they would lose words.
	rig.Run(chromedp.Click(chromedp.CSS("#body")), typeText("one x<y"),
		press('\r', 0), typeText("use <b> for bold"))
	got := rteSubmit(t, rig, saves)
	if got.Marked["body"] {
		t.Error("a scriptless submission carries the editor's mark")
	}
	if want := "<p>one x&lt;y</p>\n<p>use &lt;b&gt; for " +
		"bold</p>"; got.Stored["body"] != want {
		t.Errorf("stored %q, want %q (posted %q)", got.Stored["body"], want,
			got.Raw["body"])
	}
}

// TestRTEFieldWithoutScriptEdits: a stored value with formatting shows as
// its words in the bare textarea, and posting it unchanged keeps every word
// (the formatting is not kept: plain text has none).
func TestRTEFieldWithoutScriptEdits(t *testing.T) {
	fields := []rteField{{Name: "body", Label: "Body", Editor: rte.Field{},
		Value: "<h2>Intro</h2>\n<p>x&lt;y and <strong>bold</strong></p>"}}
	rig, saves := rteRig(t, fields)
	rig.Run(scriptsOff(), chromedp.Navigate(rig.Origin+"/"),
		chromedp.WaitVisible(chromedp.CSS("#body")))
	var shown string
	rig.Run(readRTE(`document.getElementById("body").value`, &shown))
	if want := "Intro\nx<y and bold"; shown != want {
		t.Errorf("the textarea shows %q, want %q", shown, want)
	}
	got := rteSubmit(t, rig, saves)
	if want := "<p>Intro</p>\n<p>x&lt;y and bold</p>"; got.Stored["body"] !=
		want {
		t.Errorf("stored %q, want %q (posted %q)", got.Stored["body"], want,
			got.Raw["body"])
	}
}

// TestRTEFieldTeardownPostsText: an editor torn down (handle.destroy) takes
// its submission mark with it and leaves the textarea holding the document's
// words, not its markup, so the bare textarea posts plain text as it does on
// a page without the editor. Posting it unchanged keeps the words and no
// literal tags; editing it to "x<y" keeps every character.
func TestRTEFieldTeardownPostsText(t *testing.T) {
	fields := []rteField{{Name: "body", Label: "Body", Editor: rte.Field{},
		Value: "<h2>Intro</h2>\n<ul>\n<li>a &lt; b</li>\n</ul>"}}
	rig, saves := rteRig(t, fields)
	for _, testCase := range []struct {
		name, edit, want string
	}{
		{"unchanged", "", "<p>Intro</p>\n<p>a &lt; b more bold</p>"},
		{"edited", "x<y", "<p>x&lt;y</p>"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			rteOpen(t, rig, fields)
			mod := modifier(t, rig)
			rig.Run(chromedp.Click(chromedp.CSS("#body-editor")),
				press([]rune(kb.End)[0], 0), typeText(" more "),
				press('b', mod), typeText("bold"), press('b', mod))
			var after struct {
				Marks  int
				Value  string
				Hidden bool
			}
			rig.Run(readRTE(`(() => {
				document.getElementById("body-editor").rteEditor.destroy();
				const f = document.getElementById("body");
				const marks = document.querySelectorAll('[name="body.rte"]');
                return {Marks: marks.length, Value: f.value, Hidden: f.hidden};
            })()`, &after))
			if after.Marks != 0 {
				t.Errorf("%d submission marks left after teardown", after.Marks)
			}
			if after.Hidden || after.Value != "Intro\na < b more bold" {
				t.Errorf("after teardown the textarea is hidden=%v holding "+
					"%q, want the words", after.Hidden, after.Value)
			}
			if testCase.edit != "" {
				rig.Run(chromedp.Evaluate[chromedp.Void](`document.`+
					`getElementById("body").select()`),
					chromedp.Focus(chromedp.CSS("#body")),
					typeText(testCase.edit))
			}
			got := rteSubmit(t, rig, saves)
			if got.Marked["body"] {
				t.Error("the bare textarea's submission carries the editor's " +
					"mark")
			}
			if got.Stored["body"] != testCase.want {
				t.Errorf("stored %q, want %q (posted %q)", got.Stored["body"],
					testCase.want, got.Raw["body"])
			}
		})
	}
}

// TestRTEFieldTeardownRunsOnce: teardown happens once per editor. A second
// destroy() on the same handle must not write the old document's words over
// what has been typed into the textarea since.
func TestRTEFieldTeardownRunsOnce(t *testing.T) {
	fields := []rteField{{Name: "body", Label: "Body", Editor: rte.Field{},
		Value: "<p>old <strong>words</strong></p>"}}
	rig, saves := rteRig(t, fields)
	rteOpen(t, rig, fields)
	rig.Run(chromedp.Evaluate[chromedp.Void](`window.__handle = ` +
		`document.getElementById("body-editor").rteEditor; ` +
		`window.__handle.destroy(); true`))
	rig.Run(chromedp.Evaluate[chromedp.Void](`document.getElementById("body")`+
		`.select()`), chromedp.Focus(chromedp.CSS("#body")), typeText("x<y"))
	var after struct {
		Value string
		Marks int
	}
	rig.Run(readRTE(`(() => { window.__handle.destroy();
		return {Value: document.getElementById("body").value,
            Marks: document.querySelectorAll('[name="body.rte"]').length};
    })()`, &after))
	if after.Value != "x<y" || after.Marks != 0 {
		t.Errorf("after a second destroy the textarea holds %q with %d "+
			"marks, want %q and none", after.Value, after.Marks, "x<y")
	}
	got := rteSubmit(t, rig, saves)
	if got.Marked["body"] || got.Stored["body"] != "<p>x&lt;y</p>" {
		t.Errorf("stored %q (marked %v), want %q unmarked (posted %q)",
			got.Stored["body"], got.Marked["body"], "<p>x&lt;y</p>",
			got.Raw["body"])
	}
}

// TestRTEFieldMarksItsSubmissions: the mounted editor posts the mark beside
// its value, so what it writes is read as HTML: formatting is kept, and a
// "<" typed in the editor is the escaped character, not a tag.
func TestRTEFieldMarksItsSubmissions(t *testing.T) {
	fields := []rteField{{Name: "body", Label: "Body", Editor: rte.Field{},
		Value: "<p>x&lt;y</p>"}}
	rig, saves := rteRig(t, fields)
	rteOpen(t, rig, fields)
	mod := modifier(t, rig)
	rig.Run(chromedp.Click(chromedp.CSS("#body-editor")),
		press([]rune(kb.End)[0], 0), typeText(" "),
		press('b', mod), typeText("bold"), press('b', mod), typeText(" a<b"))
	got := rteSubmit(t, rig, saves)
	if !got.Marked["body"] {
		t.Errorf("the editor's submission has no mark (posted %q)",
			got.Raw["body"])
	}
	if want := "<p>x&lt;y <strong>bold</strong> " +
		"a&lt;b</p>"; got.Stored["body"] != want {
		t.Errorf("stored %q, want %q (posted %q)", got.Stored["body"], want,
			got.Raw["body"])
	}
}

// TestRTEFieldPasteIntoTheMiddle pastes into the middle of a line through a
// real paste event, so the slice the codec builds goes through a real
// transaction: its open ends must join the first and last pasted lines to
// the words either side of the caret, and the stored value must be the lines
// the editor shows.
func TestRTEFieldPasteIntoTheMiddle(t *testing.T) {
	fields := []rteField{{Name: "body", Label: "Body", Editor: rte.Field{}}}
	rig, _ := rteRig(t, fields)

	type clip struct{ text, html string }
	for _, testCase := range []struct {
		name   string
		bullet bool // make the line a bullet before pasting
		typed  string
		back   int // caret this many characters back from the end
		clip   clip
		want   string
		lines  []string // the editor's own blocks, tag:text
	}{
		{"two plain lines into a paragraph", false, "Helloworld", 5,
			clip{text: "one\ntwo"},
			"<p>Helloone</p>\n<p>twoworld</p>", []string{"P:Helloone",
				"P:twoworld"}},
		{"marked words into a paragraph", false, "Helloworld", 5,
			clip{text: "big deal", html: "<b>big</b> deal"},
			"<p>Hello<strong>big</strong> dealworld</p>",
			[]string{"P:Hellobig dealworld"}},
		{"styled lines into a paragraph", false, "Helloworld", 5,
			clip{text: "one\ntwo",
				html: `<p><span style="font-weight:700">one</span></p>` +
					`<p>two</p>`},
			"<p>Hello<strong>one</strong></p>\n<p>twoworld</p>",
			[]string{"P:Helloone", "P:twoworld"}},
		{"a heading into a paragraph", false, "Helloworld", 5,
			clip{text: "Big\ntail", html: "<h2>Big</h2><p>tail</p>"},
			"<p>Hello</p>\n<h2>Big</h2>\n<p>tailworld</p>", []string{"P:Hello",
				"H2:Big", "P:tailworld"}},
		// Pinned as ProseMirror fits it, not as a person might expect: the
		// pasted lines are ordinary lines, so the first joins the item and
		// the last, with the item's tail, follows the list as a paragraph.
		// Words and order are kept and the screen is what is stored.
		{"two plain lines into a list item", true, "item", 2,
			clip{text: "one\ntwo"},
			"<ul>\n<li>itone</li>\n</ul>\n<p>twoem</p>", []string{"UL:itone",
				"P:twoem"}},
		// A pasted list is whole lines, so it splits the item around it.
		{"a list into a list item", true, "item", 2, clip{text: "a\nb",
			html: "<ul><li>a</li><li>b</li></ul>"},
			"<ul>\n<li>it</li>\n<li>a</li>\n<li>b</li>\n<li>em</li>\n</ul>",
			[]string{"UL:itabem"}},
		// Joiners are parts of words (rte-paste.js's JUNK has why), from
		// either clipboard.
		{"joiners as plain text", false, "ab", 1,
			clip{text: "می\u200cروم 👩\u200d💻"},
			"<p>aمی\u200cروم 👩\u200d💻b</p>",
			[]string{"P:aمی\u200cروم 👩\u200d💻b"}},
		{"joiners as markup", false, "ab", 1, clip{text: "x",
			html: "<p>می\u200cروم <b>👩\u200d💻</b></p>"},
			"<p>aمی\u200cروم <strong>👩\u200d💻</strong>b</p>",
			[]string{"P:aمی\u200cروم 👩\u200d💻b"}},
		// A plain-text paste keeps its spaces: " world" after Hello is not
		// Helloworld, and one space is a space.
		{"a space-led word after a word", false, "Hello", 0,
			clip{text: " world"},
			"<p>Hello world</p>", []string{"P:Hello world"}},
		{"one space between two words", false, "ab", 1, clip{text: " "},
			"<p>a b</p>", []string{"P:a b"}},
		// The same from an HTML clipboard, as a copy out of a web page
		// arrives; but a document's block indentation is not words.
		{"an html space-led word after a word", false, "Hello", 0,
			clip{text: " world",
				html: `<meta charset="utf-8"><span style="color: rgb(0, ` +
					`0, 0);">&nbsp;world</span>`},
			"<p>Hello world</p>", []string{"P:Hello world"}},
		{"an html word ending in a space before a word", false, "world", 5,
			clip{text: "Hello ", html: `<span>Hello </span>`},
			"<p>Hello world</p>", []string{"P:Hello world"}},
		{"an html lone space", false, "ab", 1, clip{text: " ",
			html: `<span>&nbsp;</span>`},
			"<p>a b</p>", []string{"P:a b"}},
		{"html blocks with indentation", false, "ab", 1, clip{text: "one\ntwo",
			html: "\n  <p>  one  </p>\n  <p>two</p>\n"},
			"<p>aone</p>\n<p>twob</p>", []string{"P:aone", "P:twob"}},
		{"an html space beside a bold word, after a word", false, "Hello", 0,
			clip{text: " world", html: " <b>world</b>"},
			"<p>Hello <strong>world</strong></p>", []string{"P:Hello world"}},
		{"an html bold word and a space, before a word", false, "world", 5,
			clip{text: "Hello ", html: "<b>Hello</b> "},
			"<p><strong>Hello</strong> world</p>", []string{"P:Hello world"}},
		{"an html space between two marked words", false, "xy", 1,
			clip{text: "a b", html: "<i>a</i> <b>b</b>"},
			"<p>x<em>a</em> <strong>b</strong>y</p>", []string{"P:xa by"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			rteOpen(t, rig, fields)
			rig.Run(chromedp.Click(chromedp.CSS("#body-editor")),
				typeText(testCase.typed))
			if testCase.bullet {
				rig.Run(chromedp.Click(chromedp.CSS(`[data-rst-rte-` +
					`toolbar="body"] [data-cmd="insertUnorderedList"]`)))
			}
			var end int
			rig.Run(readRTE(`document.getElementById("body-editor").`+
				`rteEditor.view.state.selection.from`, &end))
			// The caret is placed through the editor's own state, not with
			// arrow keys. This test is about what a paste does where it
			// lands; on a loaded machine ProseMirror read the typed text
			// back after an arrow press had moved the caret, put the caret
			// back at the end, and the paste went there ([11 11] for a
			// caret wanted at 6).
			rig.Run(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`(() => {
				const v = document.getElementById("body-editor").rteEditor.view;
				const Sel = v.state.selection.constructor;
				const sel = Sel.create(v.state.doc, %d);
                v.dispatch(v.state.tr.setSelection(sel));
            })()`, end-testCase.back)))
			waitCaret(t, rig, "body", end-testCase.back)

			args, _ := json.Marshal([]string{testCase.clip.text,
				testCase.clip.html})
			rig.Run(chromedp.Evaluate[chromedp.Void](`((text, html) => {
				const dt = new DataTransfer();
				dt.setData("text/plain", text);
				if (html) dt.setData("text/html", html);
				const target = document.getElementById("body-editor");
				target.dispatchEvent(new ClipboardEvent("paste", {
				    clipboardData: dt, bubbles: true, cancelable: true,
				}));
				return true;
			})(...` + string(args) + `)`))
			waitValue(t, rig, "body", testCase.want)

			var lines []string
			rig.Run(readRTE(`[...document.getElementById("body-editor").`+
				`children].map((b) => b.tagName + ":" + b.textContent)`,
				&lines))
			if strings.Join(lines, "|") != strings.Join(testCase.lines, "|") {
				t.Errorf("the editor shows %q, want %q", lines, testCase.lines)
			}
			// What the editor wrote is what the server keeps.
			normalized := fields[0].Editor.Normalize(testCase.want)
			if normalized != testCase.want {
				t.Errorf("the server would store %q, not the %q the editor "+
					"wrote", normalized, testCase.want)
			}
			rig.Screen("form", "after the paste")
		})
	}
}

// TestRTEFieldOneLine: a single-line field keeps bold, italic and links, as
// Go's Field does, so its editor has them too: Mod-b, the link button and
// its popover, in the page's words. Return adds no line.
func TestRTEFieldOneLine(t *testing.T) {
	fields := []rteField{{Name: "title", Label: "Title",
		Editor: rte.Field{Single: true}}}
	rig, saves := rteRig(t, fields)
	rteOpen(t, rig, fields)
	mod := modifier(t, rig)

	var labelled string
	rig.Run(readRTE(`(() => { const ids = document.getElementById("title-`+
		`editor").getAttribute("aria-labelledby") || ""; return ids.split(" `+
		`").map((id) => document.getElementById(id)?.textContent ?? `+
		`"?").join("|"); })()`, &labelled))
	if labelled != "Title" {
		t.Errorf("the editor is labelled by %q, want the field's label, Title",
			labelled)
	}

	rig.Run(chromedp.Click(chromedp.CSS("#title-editor")), typeText("Big"),
		press('b', mod), typeText(" news"), press('\r', 0))
	waitValue(t, rig, "title", "Big<strong> news</strong>")

	// The whole line, linked through the popover. A refused address is
	// refused in the page's words.
	rig.Run(press('a', mod),
		chromedp.Click(chromedp.CSS(`[data-rst-rte-toolbar="title"] `+
			`[data-cmd="link"]`)),
		chromedp.WaitVisible(chromedp.CSS(`[data-rst-rte-popover="title"] `+
			`input`)))
	var label string
	rig.Run(harness.Into(&label,
		chromedp.Text(chromedp.CSS(`[data-rst-rte-popover="title"] label`))))
	if label != "Link address" {
		t.Errorf("the popover's label is %q, want the page's words", label)
	}
	rig.Run(typeText("javascript:alert(1)"), press('\r', 0),
		chromedp.WaitVisible(chromedp.CSS(`[data-rst-rte-popover="title"] `+
			`[role="alert"]`)))
	var refusal string
	rig.Run(harness.Into(&refusal,
		chromedp.Text(chromedp.CSS(`[data-rst-rte-popover="title"] `+
			`[role="alert"]`))))
	if !strings.HasPrefix(refusal, "Start the address with https://") {
		t.Errorf("a refused address says %q, want the page's words", refusal)
	}
	rig.Run(press('a', mod), typeText("https://example.com"), press('\r', 0))
	want := `<a href="https://example.com">Big<strong> news</strong></a>`
	waitValue(t, rig, "title", want)
	rig.Screen("form", "after linking")

	got := rteSubmit(t, rig, saves)
	if got.Stored["title"] != want || got.Raw["title"] != want {
		t.Errorf("posted %q, stored %q, want %q", got.Raw["title"],
			got.Stored["title"], want)
	}
}

// TestRTEFieldNativePasteKeepsTheFieldsRules: a clipboard in ProseMirror's own
// shape (data-pm-slice, what a copy out of any ProseMirror editor carries) is
// parsed by the schema, not the codec. The schema must refuse what the codec
// refuses, or the editor shows a link, or a line condition, the saved value
// does not have.
func TestRTEFieldNativePasteKeepsTheFieldsRules(t *testing.T) {
	fields := []rteField{{Name: "body", Label: "Body", Editor: rte.Field{}}}
	rig, saves := rteRig(t, fields)
	for _, testCase := range []struct {
		name, html, want string
		links            []string // the editor's links, by address
		only             int      // lines carrying a data-only condition
	}{
		{"a refused address is words",
			`<p data-pm-slice="1 1 []"><a href="/tickets">Tickets</a></p>`,
			"<p>Tickets</p>", nil, 0},
		{"a refused address on data-rte-href is words",
			`<p data-pm-slice="1 1 []"><a href="https://example.com" ` +
				`data-rte-href="javascript:alert(1)">Tickets</a></p>`,
			"<p>Tickets</p>", nil, 0},
		{"an allowed address stays a link",
			`<p data-pm-slice="1 1 []"><a href="https://example.com/` +
				`t">Tickets</a></p>`,
			`<p><a href="https://example.com/t">Tickets</a></p>`,
			[]string{"https://example.com/t"}, 0},
		{"a line condition is not kept",
			`<p data-pm-slice="0 0 []" data-only="vip">one</p><p ` +
				`data-only="vip">two</p>`,
			"<p>one</p>\n<p>two</p>", nil, 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			rteOpen(t, rig, fields)
			rig.Run(chromedp.Click(chromedp.CSS("#body-editor")))
			args, _ := json.Marshal(testCase.html)
			rig.Run(chromedp.Evaluate[chromedp.Void](`((html) => {
				const dt = new DataTransfer();
				dt.setData("text/plain", "Tickets");
				dt.setData("text/html", html);
				const target = document.getElementById("body-editor");
				target.dispatchEvent(new ClipboardEvent("paste", {
				    clipboardData: dt, bubbles: true, cancelable: true,
				}));
				return true;
			})(` + string(args) + `)`))
			waitValue(t, rig, "body", testCase.want)

			var shown struct {
				Links []string
				Only  int
			}
			rig.Run(readRTE(`(() => {
				const ed = document.getElementById("body-editor");
				return {
                    Links: [...ed.querySelectorAll("a")]
                        .map(a => a.getAttribute("data-rte-href")),
                    Only: ed.querySelectorAll("[data-only]").length,
                };
            })()`, &shown))
			if strings.Join(shown.Links, " ") != strings.Join(testCase.links,
				" ") || shown.Only != testCase.only {
				t.Errorf("the editor shows links %q and %d conditioned "+
					"lines, want %q and %d", shown.Links, shown.Only,
					testCase.links, testCase.only)
			}
			got := rteSubmit(t, rig, saves)
			if raw := strings.ReplaceAll(got.Raw["body"], "\r\n",
				"\n"); raw != testCase.want ||
				got.Stored["body"] != testCase.want {
				t.Errorf("posted %q, stored %q, want %q", raw,
					got.Stored["body"], testCase.want)
			}
		})
	}
}

// TestRTEFieldFormReset: a form's reset puts the textarea back to its
// default, which for an HTML field is the value's words as plain text, and
// knows nothing of the editor. Without handling it the editor kept showing
// the edits, the mark still said the value was HTML, and a submit straight
// after stored something the screen did not show. A reset now puts the
// editor back to the document it opened with and writes that document's
// stored form, in both formats; a reset an app cancels changes nothing.
func TestRTEFieldFormReset(t *testing.T) {
	fields := []rteField{
		{Name: "body", Label: "Body",
			Value: "<p>Hello <strong>there</strong></p>", Editor: rte.Field{}},
		{Name: "notes", Label: "Notes", Value: "Hello **there**",
			Editor: rte.Field{Format: rte.Markdown}},
	}
	rig, saves := rteRigWith(t, fields,
		rteExtras{html: `<button type="reset" id="reset">Reset</button>`})
	shows := func(name string) string {
		var shown string
		rig.Run(readRTE(`document.getElementById("`+name+
			`-editor").textContent`, &shown))
		return shown
	}
	edit := func() {
		for _, field := range fields {
			rig.Run(chromedp.Click(chromedp.CSS("#"+field.Name+"-editor")),
				press([]rune(kb.End)[0], 0), typeText(" friend"))
		}
		waitValue(t, rig, "body", "<p>Hello <strong>there friend</strong></p>")
		waitValue(t, rig, "notes", "Hello **there friend**")
	}

	rteOpen(t, rig, fields)
	edit()
	rig.Run(chromedp.Click(chromedp.CSS("#reset")))
	for _, field := range fields {
		waitValue(t, rig, field.Name, field.Value)
		if shown := shows(field.Name); shown != "Hello there" {
			t.Errorf("%s: after the reset the editor shows %q, want Hello "+
				"there", field.Name, shown)
		}
	}
	got := rteSubmit(t, rig, saves)
	for _, field := range fields {
		if raw := strings.ReplaceAll(got.Raw[field.Name], "\r\n",
			"\n"); raw != field.Value ||
			got.Stored[field.Name] != field.Value || !got.Marked[field.Name] {
			t.Errorf("%s: after a reset posted %q (marked %v), stored %q; "+
				"want %q, marked", field.Name, raw, got.Marked[field.Name],
				got.Stored[field.Name], field.Value)
		}
	}

	// An app that cancels the reset keeps the edits, on screen and in the
	// value alike.
	rteOpen(t, rig, fields)
	edit()
	rig.Run(chromedp.Evaluate[chromedp.Void](`document.querySelector("form").`+
		`addEventListener("reset", (e) => e.preventDefault(), {once: true})`),
		chromedp.Click(chromedp.CSS("#reset")),
		chromedp.Sleep(100*time.Millisecond))
	for _, field := range fields {
		if shown := shows(field.Name); shown != "Hello there friend" {
			t.Errorf("%s: after a cancelled reset the editor shows %q, "+
				"want the edits", field.Name, shown)
		}
	}
	got = rteSubmit(t, rig, saves)
	if got.Stored["body"] != "<p>Hello <strong>there friend</strong></p>" ||
		got.Stored["notes"] != "Hello **there friend**" {
		t.Errorf("after a cancelled reset stored %q and %q, want the edits",
			got.Stored["body"], got.Stored["notes"])
	}

	// A reset and a submit in one task (a script calling form.reset() and
	// then requestSubmit()) posts the document the editor opened with, not
	// the textarea's native default: the restoring waits a task for the
	// native reset, and a submit in between must not overtake it.
	for _, how := range []string{"requestSubmit", "submit"} {
		rteOpen(t, rig, fields)
		edit()
		// Through the prototype: the reset button's id="reset" shadows
		// form.reset on the form itself.
		rig.Run(chromedp.Evaluate[chromedp.Void](`(() => { const f = ` +
			`document.querySelector("form"), F = HTMLFormElement.prototype; ` +
			`F.reset.call(f); ` +
			`if ("` + how + `" === "submit") F.submit.call(f); else ` +
			`F.requestSubmit.call(f, document.getElementById("save")); ` +
			`return true; })()`))
		var got rteSave
		select {
		case got = <-saves:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the form was never posted", how)
		}
		for _, field := range fields {
			if raw := strings.ReplaceAll(got.Raw[field.Name], "\r\n",
				"\n"); raw != field.Value ||
				got.Stored[field.Name] != field.Value ||
				!got.Marked[field.Name] {
				t.Errorf("reset then %s in one task: %s posted %q (marked "+
					"%v), stored %q; want %q, marked", how, field.Name, raw,
					got.Marked[field.Name], got.Stored[field.Name], field.Value)
			}
		}
		rig.Run(chromedp.WaitVisible(chromedp.CSS("#saved")))
	}

	// Taken down, the editor no longer answers a reset: the textarea is the
	// plain box again and resets as one.
	rteOpen(t, rig, fields)
	var after string
	rig.Run(chromedp.Evaluate[chromedp.Void](`document.getElementById("body-`+
		`editor").rteEditor.destroy(); document.getElementById("body").value `+
		`= "typed"; true`),
		chromedp.Click(chromedp.CSS("#reset")),
		chromedp.Sleep(100*time.Millisecond),
		readRTE(`document.getElementById("body").value`, &after))
	if after != "Hello there" {
		t.Errorf("after teardown a reset left the textarea holding %q, "+
			"want its default, Hello there", after)
	}
}

// TestRTEFieldResetSubmitKeepsSameNameEntries: a reset and form.submit() in
// one task reach the editor's restore through the formdata event, after the
// entries have been read, so the restore puts its own entry right in the
// list. It must replace only that entry. Setting the name replaced every
// entry of it: another control sharing the name (a hidden input), and a
// second editor's value, were lost, and the post held one value in place of
// four.
func TestRTEFieldResetSubmitKeepsSameNameEntries(t *testing.T) {
	fields := []rteField{
		{Name: "body", Label: "Body",
			Value: "<p>Hello <strong>there</strong></p>", Editor: rte.Field{}},
		{Name: "second", Label: "Second", Value: "<p>Second <em>one</em></p>",
			Editor: rte.Field{}},
	}
	rig, saves := rteRigWith(t, fields,
		rteExtras{html: `<input type="hidden" name="body" value="after">`})
	want := []string{"before", fields[0].Value, fields[1].Value, "after"}
	for _, how := range []string{"submit", "requestSubmit"} {
		rteOpen(t, rig, fields)
		// Both editors and two hidden inputs, one each side, post as body.
		rig.Run(chromedp.Evaluate[chromedp.Void](`(() => {
            const h = document.createElement("input");
            h.type = "hidden"; h.name = "body"; h.value = "before";
            document.querySelector("form").prepend(h);
            document.getElementById("second").name = "body";
        })()`))
		for _, field := range fields {
			rig.Run(chromedp.Click(chromedp.CSS("#"+field.Name+"-editor")),
				press([]rune(kb.End)[0], 0), typeText(" friend"))
		}
		waitValue(t, rig, "second", "<p>Second <em>one friend</em></p>")
		rig.Run(chromedp.Evaluate[chromedp.Void](`(() => { const f = ` +
			`document.querySelector("form"), F = HTMLFormElement.prototype; ` +
			`F.reset.call(f); ` +
			`if ("` + how + `" === "submit") F.submit.call(f); else ` +
			`F.requestSubmit.call(f, document.getElementById("save")); ` +
			`return true; })()`))
		var got rteSave
		select {
		case got = <-saves:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the form was never posted", how)
		}
		var all []string
		for _, value := range got.All["body"] {
			all = append(all, strings.ReplaceAll(value, "\r\n", "\n"))
		}
		if strings.Join(all, "|") != strings.Join(want, "|") {
			t.Errorf("reset then %s: posted body as %q, want %q", how, all,
				want)
		}
		rig.Run(chromedp.WaitVisible(chromedp.CSS("#saved")))
	}
}
