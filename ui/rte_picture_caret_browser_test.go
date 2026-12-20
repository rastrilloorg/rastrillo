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

func TestRTEPictureBackspaceSelectsBeforeRemoving(t *testing.T) {
	saved := pictureTag("saved", "Red sails")
	const start = "<p>Start</p>\n"
	const list = "<ul>\n<li>one</li>\n<li>two</li>\n</ul>"
	const lifted = "<p>one</p>\n<ul>\n<li>two</li>\n</ul>"
	const next = "<p>Next</p>"
	const blank = "<p></p>\n" + next
	for _, test := range []struct{ name, prefix, line, edited string }{
		{"paragraph", "", "<p>t</p>", ""},
		{"heading", "", "<h2>Title</h2>", ""},
		{"list", "", list, lifted},
		{"empty line", "", blank, next},
		{"middle", start, next, ""},
		{"middle list", start, list, lifted},
		{"middle empty line", start, blank, next},
		{"gap", "", pictureTag("next", "Waves"), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			prefix := test.prefix + saved + "\n"
			stored := prefix + test.line
			browser := openPictures(t, draftApp{body: stored})
			browser.visit()
			browser.tabToEditor()
			lineStart := 2
			if test.prefix != "" {
				browser.Run(press([]rune(kb.End)[0], 0))
				waitCaret(t, browser.Rig, "body", 1+len("Start"))
				browser.Run(press([]rune(kb.ArrowRight)[0], 0))
				browser.selectedPicture("saved")
				browser.Run(press([]rune(kb.ArrowRight)[0], 0))
				lineStart += len("Start") + 2
			}
			if test.line == list {
				waitCaret(t, browser.Rig, "body", lineStart+1)
			} else if test.prefix != "" {
				waitCaret(t, browser.Rig, "body", lineStart)
			}

			line := test.line
			if test.edited != "" {
				line = test.edited
			}
			backspace := press([]rune(kb.Backspace)[0], 0)
			undo := press('z', modifier(t, browser.Rig))
			browser.Run(backspace)
			checkDraft(t, browser.Rig, prefix+line, true)
			if test.line == list {
				waitCaret(t, browser.Rig, "body", lineStart)
				browser.Run(backspace)
				checkDraft(t, browser.Rig, prefix+line, true)
			}
			browser.selectedPicture("saved")
			browser.Run(backspace)
			checkDraft(t, browser.Rig, test.prefix+line, true)

			// ProseMirror can group adjacent edits made in quick succession.
			// Also undo the first press alone to check the original line.
			browser.Run(undo)
			if body, _ := readDraft(browser.Rig); body != stored {
				checkDraft(t, browser.Rig, prefix+line, true)
				browser.Run(undo)
			}
			checkDraft(t, browser.Rig, stored, true)
			if test.edited != "" {
				browser.Run(backspace)
				checkDraft(t, browser.Rig, prefix+line, true)
				browser.Run(undo)
				checkDraft(t, browser.Rig, stored, true)
			}
			browser.key("#save")
			browser.confirm("/save", stored)
		})
	}
}

func TestRTEPictureBackspaceStillDeletesWordsAndRanges(t *testing.T) {
	saved := pictureTag("saved", "Red sails")
	browser := openPictures(t, draftApp{body: saved + "\n<p>Hi</p>"})
	browser.visit()
	browser.tabToEditor()
	browser.Run(press([]rune(kb.End)[0], 0))
	waitCaret(t, browser.Rig, "body", 2+len("Hi"))
	backspace := []rune(kb.Backspace)[0]
	browser.Run(press(backspace, 0))
	waitValue(t, browser.Rig, "body", saved+"\n<p>H</p>")
	browser.Run(press('a', modifier(t, browser.Rig)), press(backspace, 0))
	checkDraft(t, browser.Rig, "", true)
}

func TestRTEPictureBackspaceSelectsBeforeCancellingAnUpload(t *testing.T) {
	const stored = "<p>Next</p>"
	browser := openPictures(t, draftApp{body: stored})
	browser.visit()
	browser.paste("hold.png")
	call := browser.next("hold.png")
	waitCaret(t, browser.Rig, "body", 2)
	backspace := []rune(kb.Backspace)[0]
	browser.Run(press(backspace, 0))
	if !harness.Evaluate[bool](browser.Rig,
		`!!document.querySelector('[data-rte-picture="uploading"]')`) {
		t.Fatal("one Backspace removed the upload before selecting it")
	}
	browser.selectedPicture("")
	browser.Run(press(backspace, 0))
	browser.cancelled(call)
	checkDraft(t, browser.Rig, stored, true)
}

func TestRTEPictureGapCursorFollowsTheTextColour(t *testing.T) {
	saved := pictureTag("saved", "Red sails")
	browser := openPictures(t, draftApp{body: saved})
	browser.visit()
	browser.tabToEditor()
	browser.wait(`document.querySelector(".ProseMirror-gapcursor")
		?.getClientRects().length`)
	type caret struct {
		Theme, Text, Stroke string
		Width               float64
	}
	colours := harness.Evaluate[[]caret](browser.Rig, `(() => {
		const editor = document.getElementById("body-editor");
		const gap = editor.querySelector(".ProseMirror-gapcursor");
		return ["light", "dark"].map(theme => {
			document.documentElement.dataset.theme = theme;
			const line = getComputedStyle(gap, "::after");
			return {Theme: theme, Text: getComputedStyle(editor).color,
				Stroke: line.borderTopColor,
				Width: parseFloat(line.borderTopWidth)};
		});
	})()`)
	if len(colours) != 2 || colours[0].Text == colours[1].Text {
		t.Fatalf("the text never changed colour: %+v", colours)
	}
	for _, got := range colours {
		if got.Width <= 0 || got.Stroke != got.Text {
			t.Errorf("%s caret is %gpx %s, want a line in the text colour %s",
				got.Theme, got.Width, got.Stroke, got.Text)
		}
	}
}
