//go:build browser

package ui_test

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo/harness"
)

func (browser *pictureRig) tabToEditor() {
	browser.test.Helper()
	browser.Run(chromedp.Focus(chromedp.CSS(pictureButton)), press('\t', 0))
	browser.wait(`document.activeElement.id === "body-editor"`)
}

func (browser *pictureRig) clickFirstPicture(ref string) {
	browser.test.Helper()
	browser.wait(`document.querySelector("[data-rte-picture] img")
		?.naturalWidth > 0`)
	browser.Run(chromedp.Click(chromedp.CSS("[data-rte-picture] img")))
	browser.selectedPicture(ref)
}

func TestRTEPicturePastingWordsKeepsALeadingPicture(t *testing.T) {
	saved := pictureTag("saved", "Red sails")
	for _, test := range []struct{ name, html, words string }{
		{"plain", "", "hello"},
		{"HTML", "<b>hello</b>", "<strong>hello</strong>"},
		{"editor", "", "hello"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stored := saved + "\n<p>t</p>"
			browser := openPictures(t, draftApp{body: stored})
			browser.visit()
			browser.tabToEditor()
			markup := test.html
			if test.name == "editor" {
				markup = harness.Evaluate[string](browser.Rig, `(() => {
					const view = document.activeElement.rteEditor.view;
					const {schema} = view.state;
					const text = schema.text("hello");
					const line = schema.node("paragraph", null, text);
					const doc = schema.node("doc", null, line);
					const slice = doc.slice(1, doc.content.size - 1, true);
					return view.serializeForClipboard(slice).dom.innerHTML;
				})()`)
			}
			browser.clipboard("hello", markup)
			want := saved + "\n<p>" + test.words + "t</p>"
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

func TestRTEPicturePastingWordsReplacesAChosenPicture(t *testing.T) {
	saved := pictureTag("saved", "Red sails")
	browser := openPictures(t, draftApp{body: saved + "\n<p>t</p>"})
	browser.visit()
	browser.clickFirstPicture("saved")
	browser.clipboard("hello", "")
	browser.key("#save")
	browser.confirm("/save", "<p>hello</p>\n<p>t</p>")
}

func TestRTEPictureOpeningCaretSupportsTypingAndNavigation(t *testing.T) {
	saved := pictureTag("saved", "Red sails")
	for _, test := range []struct {
		name, tail, want string
		position         int
	}{
		{"alone", "", "<p>Hi</p>", 1},
		{"before words", "\n<p>t</p>", "<p>Hit</p>", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			browser := openPictures(t, draftApp{body: saved + test.tail})
			browser.visit()
			if harness.Evaluate[bool](browser.Rig,
				`document.activeElement.id === "body-editor"`) {
				t.Fatal("opening the draft stole focus")
			}
			browser.tabToEditor()
			if !harness.Evaluate[bool](browser.Rig, `document.activeElement
				.rteEditor.view.state.selection.empty`) {
				t.Fatal("the editor opened with a selection instead of a caret")
			}
			waitCaret(t, browser.Rig, "body", test.position)
			browser.wait(`(() => {
				const field = document.activeElement;
				const gap = field.querySelector(".ProseMirror-gapcursor");
				if (gap) {
					const line = getComputedStyle(gap, "::after");
					return gap.getClientRects().length
						&& line.visibility === "visible"
						&& parseFloat(line.borderTopWidth) > 0;
				}
				const sel = document.getSelection();
				const color = getComputedStyle(field).caretColor;
				return sel.isCollapsed && field.contains(sel.anchorNode)
					&& sel.getRangeAt(0).getBoundingClientRect().height > 0
					&& color !== "rgba(0, 0, 0, 0)";
			})()`)
			browser.Run(typeText("Hi"))
			waitValue(t, browser.Rig, "body", saved+"\n"+test.want)
			browser.Run(press('z', modifier(t, browser.Rig)))
			waitCaret(t, browser.Rig, "body", test.position)
			browser.Run(press([]rune(kb.ArrowLeft)[0], 0))
			browser.selectedPicture("saved")
			browser.Run(press([]rune(kb.ArrowRight)[0], 0))
			waitCaret(t, browser.Rig, "body", test.position)
			checkDraft(t, browser.Rig, saved+test.tail, true)
		})
	}
}

// A module that arrives while the textarea has focus restores the
// source selection separately. Its end position can be a picture too.
func TestRTEPictureOpeningCaretSurvivesAFocusedRemount(t *testing.T) {
	saved := pictureTag("saved", "Red sails")
	browser := openPictures(t, draftApp{body: saved})
	browser.visit()
	browser.Run(chromedp.Evaluate[chromedp.Void](`(async () => {
		const module = await import("/team/editor/rte-field.js");
		document.querySelector("#body-editor").rteEditor.destroy();
		document.querySelector("#body").focus();
		module.mount();
	})()`, chromedp.EvalAwaitPromise))
	browser.wait(`document.activeElement.id === "body-editor"`)
	checkDraft(t, browser.Rig, saved, true)
	browser.clipboard("hello", "")
	want := saved + "\n<p>hello</p>"
	checkDraft(t, browser.Rig, want, true)
	browser.key("#save")
	browser.confirm("/save", want)
}
