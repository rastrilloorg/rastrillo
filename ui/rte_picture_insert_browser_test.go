//go:build browser

package ui_test

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo/harness"
)

func (browser *pictureRig) selectedPicture(ref string) {
	browser.test.Helper()
	browser.wait(`document.querySelector("#body-editor").rteEditor.view
		.state.selection.node?.attrs.ref === "` + ref + `"`)
}

// Exercise both entry points before the writer places the caret.
// Clicking in the draft first would hide a destructive initial selection.
func TestRTEPictureAdditionKeepsTheFirstBlock(t *testing.T) {
	saved := pictureTag("saved", "Red sails & sunshine")
	const next = "\n<p>Next</p>"
	for _, test := range []struct {
		name, tail string
		picker     bool
	}{
		{"toolbar only", "", true},
		{"toolbar before text", next, true},
		{"paste only", "", false},
		{"paste before text", next, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			browser := openPictures(t, draftApp{body: saved + test.tail})
			browser.visit()
			if test.picker {
				browser.pick(pictureFile(t, "new.png"),
					chromedp.Click(chromedp.CSS(pictureButton)))
			} else {
				browser.paste("new.png")
			}
			call := browser.next("new.png")
			if body, _ := readDraft(browser.Rig); body != saved+test.tail {
				t.Errorf("while uploading, the body became %q", body)
			}
			call.reply <- knownPicture("new")
			browser.count("uploading", 0)
			want := saved + "\n" + pictureTag("new", "Sea and sky") +
				test.tail
			browser.key("#save")
			browser.confirm("/save", want)
		})
	}
}

func TestRTEPictureBatchKeepsAnExplicitlySelectedPicture(t *testing.T) {
	saved := pictureTag("saved", "Boats at dusk")
	const start = "<p>Start</p>\n"
	const end = "\n<p>End</p>"
	for _, method := range []string{"keyboard", "click"} {
		t.Run(method, func(t *testing.T) {
			stored := start + saved + end
			browser := openPictures(t, draftApp{body: stored})
			browser.visit()
			if method == "click" {
				browser.clickFirstPicture("saved")
			} else {
				browser.Run(chromedp.Focus(chromedp.CSS("#body-editor")),
					press([]rune(kb.End)[0], 0))
				waitCaret(t, browser.Rig, "body", 1+len("Start"))
				browser.Run(press([]rune(kb.ArrowRight)[0], 0))
				browser.selectedPicture("saved")
			}
			browser.paste("one.png", "two.png")
			browser.next("one.png").reply <- knownPicture("one")
			browser.next("two.png").reply <- knownPicture("two")
			browser.count("uploading", 0)
			want := start + saved + "\n" + pictureTag("one", "Sea and sky") +
				"\n" + pictureTag("two", "Sea and sky") + end
			checkDraft(t, browser.Rig, want, true)
			mod := modifier(t, browser.Rig)
			browser.Run(press('z', mod))
			checkDraft(t, browser.Rig, stored, true)
			browser.Run(press('z', mod|chromedp.ModifierShift))
			browser.key("#preview")
			browser.confirm("/preview", want)
		})
	}
}

func TestRTEPictureAdditionKeepsASelectedUpload(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	browser.paste("first.png")
	first := browser.next("first.png")
	browser.Run(chromedp.Focus(chromedp.CSS(altControl)), typeText("Harbour"),
		chromedp.Click(chromedp.CSS("[data-rte-picture] bdi")))
	browser.selectedPicture("")
	browser.paste("second.png")
	uploads := harness.Evaluate[int](browser.Rig, `document
		.querySelectorAll('[data-rte-picture="uploading"]').length`)
	if uploads != 2 {
		t.Fatalf("adding a second file left %d uploads, want both", uploads)
	}
	first.reply <- knownPicture("first")
	browser.next("second.png").reply <- knownPicture("second")
	browser.count("uploading", 0)
	browser.key("#save")
	browser.confirm("/save", pictureTag("first", "Harbour")+"\n"+
		pictureTag("second", "Sea and sky"))
}

// A copy from this editor travels as a ProseMirror slice without files.
// Use its real clipboard format so the test follows that separate path.
func TestRTEPicturePastingCopiedBlocksKeepsTheFirstPicture(t *testing.T) {
	saved := pictureTag("saved", "Red sails")
	other := pictureTag("other", "Sunset")
	for _, test := range []struct {
		name, copied string
		selected     bool
	}{
		{"opening caret", other, false},
		{"picture", other, true},
		{"picture then text", other + "\n<p>Words</p>", true},
		{"text then picture", "<p>Words</p>\n" + other, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			tail := "\n<p>Next</p>\n" + test.copied
			stored := saved + tail
			browser := openPictures(t, draftApp{body: stored})
			browser.visit()
			if test.selected {
				browser.clickFirstPicture("saved")
			}
			clip := harness.Evaluate[[]string](browser.Rig, `(() => {
				const field = document.getElementById("body-editor");
				const view = field.rteEditor.view;
				const doc = view.state.doc;
				const start = doc.child(0).nodeSize + doc.child(1).nodeSize;
				const slice = doc.slice(start, doc.content.size);
				const {dom, text} = view.serializeForClipboard(slice);
				return [text, dom.innerHTML];
			})()`)
			browser.clipboard(clip[0], clip[1])
			want := saved + "\n" + test.copied + tail
			checkDraft(t, browser.Rig, want, true)
			mod := modifier(t, browser.Rig)
			browser.Run(press('z', mod))
			checkDraft(t, browser.Rig, stored, true)
			browser.Run(press('z', mod|chromedp.ModifierShift))
			browser.key("#save")
			browser.confirm("/save", want)
		})
	}
}

func TestRTEPicturePastingCopiedBlocksReplacesARange(t *testing.T) {
	saved := pictureTag("saved", "Red sails")
	other := pictureTag("other", "Sunset")
	draft := "<p>a</p>\n" + saved + "\n<p>b</p>"
	newDraft := "<p>New</p>\n" + other + "\n<p>End</p>"
	long := "<p>abc</p>\n" + saved + "\n<p>def</p>"
	middle := "<p>a</p>\n" + other + "\n<p>f</p>"
	for _, test := range []struct {
		name, body, source, want string
		partial                  bool
	}{
		{"select all", draft, "\n" + newDraft, newDraft, false},
		{"own copy", draft, "", draft, false},
		{"across picture", long, "\n" + other, middle, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			browser := openPictures(t, draftApp{body: test.body + test.source})
			browser.visit()
			// Start with both references in the preview catalogue. Cut
			// the source after the three draft blocks, or copy all three.
			clip := harness.Evaluate[[]string](browser.Rig, `(() => {
				const field = document.getElementById("body-editor");
				const view = field.rteEditor.view;
				const {doc, tr} = view.state;
				const from = doc.childCount > 3
					? doc.resolve(0).posAtIndex(3) : 0;
				const end = doc.content.size;
				const slice = doc.slice(from, end);
				const {dom, text} = view.serializeForClipboard(slice);
				if (from) view.dispatch(tr.delete(from, end)
					.setMeta("addToHistory", false));
				view.focus();
				return [text, dom.innerHTML];
			})()`)
			checkDraft(t, browser.Rig, test.body, true)
			mod := modifier(t, browser.Rig)
			if test.partial {
				browser.Run(chromedp.Evaluate[chromedp.Void](`(() => {
					const field = document.getElementById("body-editor");
					const view = field.rteEditor.view;
					const {selection, doc, tr} = view.state;
					const range = selection.constructor.create(
						doc, 2, doc.content.size - 2);
					view.dispatch(tr.setSelection(range));
				})()`))
			} else {
				browser.Run(press('a', mod))
				browser.wait(`document.getElementById("body-editor")
					.rteEditor.view.state.selection.toJSON().type === "all"`)
			}
			browser.clipboard(clip[0], clip[1])
			checkDraft(t, browser.Rig, test.want, true)
			if test.want != test.body {
				browser.Run(press('z', mod))
				checkDraft(t, browser.Rig, test.body, true)
				browser.Run(press('z', mod|chromedp.ModifierShift))
			}
			browser.key("#save")
			browser.confirm("/save", test.want)
		})
	}
}

func TestRTEPictureTypingAfterAPastedPicture(t *testing.T) {
	first := pictureTag("first", "Red sails")
	copied := pictureTag("copied", "Sunset")
	last := pictureTag("last", "Low tide")
	for _, test := range []struct{ name, before, after string }{
		{"picture only", first + "\n", ""},
		{"empty draft", "", ""},
		{"after text", "<p>End</p>\n", ""},
		{"between pictures", first + "\n", "\n" + last},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Cut the last picture so the paste has a real clipboard
			// slice and its reference is already in the preview catalogue.
			body := test.before + copied
			if test.after != "" {
				body = test.before + last + "\n" + copied
			}
			browser := openPictures(t, draftApp{body: body})
			browser.visit()
			clip := harness.Evaluate[[]string](browser.Rig, `(() => {
				const field = document.getElementById("body-editor");
				const view = field.rteEditor.view;
				const {doc, tr} = view.state;
				const end = doc.content.size;
				const start = end - doc.lastChild.nodeSize;
				const slice = doc.slice(start, end);
				const {dom, text} = view.serializeForClipboard(slice);
				view.dispatch(tr.delete(start, end)
					.setMeta("addToHistory", false));
				view.focus();
				return [text, dom.innerHTML];
			})()`)
			if test.name == "after text" {
				browser.Run(press([]rune(kb.End)[0], 0))
				waitCaret(t, browser.Rig, "body", 1+len("End"))
			}
			browser.clipboard(clip[0], clip[1])
			pasted := test.before + copied
			checkDraft(t, browser.Rig, pasted+test.after, true)
			browser.Run(press('x', 0))
			browser.wait(`document.getElementById("body").value
				.includes("<p>x</p>")`)
			want := pasted + "\n<p>x</p>" + test.after
			checkDraft(t, browser.Rig, want, true)
			mod := modifier(t, browser.Rig)
			browser.Run(press('z', mod))
			checkDraft(t, browser.Rig, pasted+test.after, true)
			browser.Run(press('z', mod|chromedp.ModifierShift))
			browser.key("#save")
			browser.confirm("/save", want)
		})
	}
}
