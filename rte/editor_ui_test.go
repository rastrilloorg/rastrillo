//go:build browser

package rte

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// TestEditorUI holds rte-editor.js to its page contract in a real browser, in
// one Chrome launch: the field stays the field, every change reaches it with an
// input event, blur fires change, the keys run in their stated order, the
// toolbar binds and reports what is pressed, undo is ProseMirror's history
// (native undo included), a plain-text copy reads one line per line, and
// destroy puts the page back.
//
// Steps build on each other's document, so a step whose state later steps
// depend on stops the test (Fatalf), and an assertion nothing depends on is
// an Errorf.
func TestEditorUI(t *testing.T) {
	ctx := newRTEBrowser(t)
	ts := serveTestPage(t)
	p := openTestPage(t, ctx, ts.URL, "")

	// ---- 1. mounting ----------------------------------------------------
	field := p.attrs("#body", "hidden", "required")
	if field["hidden"] == nil || field["required"] != nil {
		t.Errorf("mounted #body: hidden=%s required=%s, want hidden and not required", attr(field, "hidden"), attr(field, "required"))
	}
	var after string
	p.eval(`document.getElementById("body").nextElementSibling && document.getElementById("body").nextElementSibling.id`, &after)
	if after != "body-editor" {
		t.Fatalf("the element after #body is %q, want the editor #body-editor", after)
	}
	ed := p.attrs("#body-editor", "role", "aria-multiline", "data-single", "data-placeholder", "data-empty", "class")
	if attr(ed, "role") != "textbox" || attr(ed, "aria-multiline") != "true" || ed["data-single"] != nil {
		t.Errorf("body editor: role=%s aria-multiline=%s data-single=%s, want textbox/true/absent",
			attr(ed, "role"), attr(ed, "aria-multiline"), attr(ed, "data-single"))
	}
	if !strings.Contains(attr(ed, "class"), "rte-editor") {
		t.Errorf("body editor class = %q, want rte-editor", attr(ed, "class"))
	}
	if attr(ed, "data-placeholder") != "Write…" || ed["data-empty"] == nil {
		t.Errorf("body editor: data-placeholder=%s data-empty=%s, want the field's placeholder and empty",
			attr(ed, "data-placeholder"), attr(ed, "data-empty"))
	}
	subj := p.attrs("#subject-editor", "data-single", "aria-multiline")
	if subj["data-single"] == nil || subj["aria-multiline"] != nil {
		t.Errorf("subject editor: data-single=%s aria-multiline=%s, want present/absent", attr(subj, "data-single"), attr(subj, "aria-multiline"))
	}
	var labels struct {
		ToEditor, ToField int
	}
	p.eval(`({ToEditor: document.querySelectorAll('label[for="body-editor"]').length, ToField: document.querySelectorAll('label[for="body"]').length})`, &labels)
	if labels.ToEditor != 1 || labels.ToField != 0 {
		t.Errorf("labels for the editor/field = %d/%d, want 1/0: the label must name the thing that takes focus", labels.ToEditor, labels.ToField)
	}
	if tb := p.attrs("#toolbar", "hidden"); tb["hidden"] != nil {
		t.Error("the toolbar is still hidden after mounting")
	}
	var markDOM bool
	p.eval(`!!document.querySelector("#marks-editor a > strong > em")`, &markDOM)
	if !markDOM {
		var html string
		p.eval(`document.getElementById("marks-editor").innerHTML`, &html)
		t.Errorf("a link, bold and italic run draws as %s, want <a><strong><em>: marks nest in schema order", html)
	}

	// ---- 2. typing reaches the field ------------------------------------
	// The page's history delay is 500ms. Keys meant to be one undo step go
	// out back to back (a few tens of ms apart), and the phases meant to be
	// separate steps are a second apart. Both sides keep a wide margin, so a
	// loaded runner stalling for a few hundred ms moves neither across the
	// line, and the grouping assertions below still mean what they say.
	p.click("#body-editor")
	p.typeText("ab")
	p.sleep(time.Second)
	p.key("\r\r")
	p.sleep(time.Second)
	p.typeText("c")
	if !p.expectValue("ab, Enter, Enter, c", "body", "ab\n\nc") {
		t.FailNow()
	}
	var lines int
	p.eval(`document.querySelectorAll("#body-editor > p").length`, &lines)
	if lines != 3 {
		t.Errorf("ab, Enter, Enter, c draws %d lines, want 3", lines)
	}
	if n := p.count("bodyInput"); n < 3 {
		t.Errorf("#body heard %d input events while typing, want one per change (at least 3)", n)
	}
	if ed := p.attrs("#body-editor", "data-empty"); ed["data-empty"] != nil {
		t.Error("data-empty is still set on an editor holding words")
	}

	// ---- 3. undo is ProseMirror's history -------------------------------
	p.modKey("z", false)
	if !p.expectValue("first undo", "body", "ab\n\n") {
		t.FailNow()
	}
	p.modKey("z", false)
	p.expectValue("second undo", "body", "ab")
	p.modKey("z", true)
	p.expectValue("Shift-Mod-z redo", "body", "ab\n\n")
	p.modKey("y", false)
	if !p.expectValue("Mod-y redo", "body", "ab\n\nc") {
		t.FailNow()
	}
	// The browser's own undo arrives as a beforeinput the view handles, so it
	// takes exactly one step of the same history rather than unpicking the
	// DOM on its own.
	p.nativeUndo()
	p.expectValue("native undo", "body", "ab\n\n")
	p.modKey("y", false)
	if !p.expectValue("redo after native undo", "body", "ab\n\nc") {
		t.FailNow()
	}

	// ---- 4. change on blur ----------------------------------------------
	if n := p.count("bodyChange"); n != 0 {
		t.Errorf("#body fired change %d times before losing focus, want 0", n)
	}
	p.click("#outside")
	if n := p.count("bodyChange"); n != 1 {
		t.Errorf("leaving the editor after typing fired change %d times, want 1", n)
	}
	p.click("#body-editor")
	p.click("#outside")
	if n := p.count("bodyChange"); n != 1 {
		t.Errorf("leaving the editor with nothing changed fired change again (%d), want still 1", n)
	}

	// ---- 5. clearing ------------------------------------------------------
	p.click("#body-editor")
	p.modKey("a", false)
	p.key(kb.Backspace)
	if !p.expectValue("select all, Backspace", "body", "") {
		t.FailNow()
	}
	if ed := p.attrs("#body-editor", "data-empty"); ed["data-empty"] == nil {
		t.Error("data-empty is not set on an editor emptied by select-all and Backspace")
	}

	// ---- 6. bold by key, and the button says so -------------------------
	p.modKey("b", false)
	p.typeText("x")
	p.expectValue("Mod-b, x", "body", "**x**")
	if b := p.attrs(`[data-cmd="bold"]`, "aria-pressed"); attr(b, "aria-pressed") != "true" {
		t.Errorf("bold button aria-pressed = %s while typing bold, want true", attr(b, "aria-pressed"))
	}
	p.modKey("b", false)
	p.typeText(" y")
	p.expectValue("Mod-b off, y", "body", "**x** y")
	if b := p.attrs(`[data-cmd="bold"]`, "aria-pressed"); attr(b, "aria-pressed") != "false" {
		t.Errorf("bold button aria-pressed = %s after bold is off, want false", attr(b, "aria-pressed"))
	}

	// ---- 7. a heading from the toolbar, and Enter out of it -------------
	p.key("\r")
	p.typeText("Title")
	p.click(`[data-cmd="heading"]`)
	if !p.expectValue("heading button", "body", "**x** y\n# Title") {
		t.FailNow()
	}
	if b := p.attrs(`[data-cmd="heading"]`, "aria-pressed"); attr(b, "aria-pressed") != "true" {
		t.Errorf("heading button aria-pressed = %s on a heading, want true", attr(b, "aria-pressed"))
	}
	p.key("\r")
	p.typeText("p")
	if !p.expectValue("Enter at the end of a heading", "body", "**x** y\n# Title\np") {
		t.FailNow()
	}

	// ---- 8. a list over two lines, and the ways out of it ---------------
	p.key("\r")
	p.typeText("q")
	p.key(kb.ArrowUp, input.ModifierShift) // the selection now covers "p" and "q"
	p.click(`[data-cmd="insertUnorderedList"]`)
	if !p.expectValue("bullet button over two lines", "body", "**x** y\n# Title\n- p\n- q") {
		t.FailNow()
	}
	p.key(kb.End)
	p.key(kb.ArrowDown)
	p.key(kb.End)
	p.key("\r")
	p.key("\r")
	p.typeText("r")
	if !p.expectValue("Enter on an empty item leaves the list", "body", "**x** y\n# Title\n- p\n- q\nr") {
		t.FailNow()
	}
	p.key(kb.ArrowUp)
	p.key(kb.Home)
	p.key(kb.Backspace)
	p.expectValue("Backspace at the start of an item", "body", "**x** y\n# Title\n- p\nq\nr")

	// ---- 9. composition ----------------------------------------------------
	// An input method composes text in place before committing it: here "に"
	// is composed and "日本" committed. The committed text must reach the
	// field once, with nothing of the composition left behind, and leave in
	// one undo step.
	const composed = "**x** y\n# Title\n- p\nq\nr\n"
	p.key(kb.ArrowDown)
	p.key(kb.End)
	p.key("\r")
	if !p.expectValue("Enter before composing", "body", composed) {
		t.FailNow()
	}
	p.sleep(time.Second)
	p.do("compose", chromedp.ActionFunc(func(ctx context.Context) error {
		if err := input.ImeSetComposition("に", 1, 1).Do(ctx); err != nil {
			return err
		}
		return input.InsertText("日本").Do(ctx)
	}))
	got := p.waitValue("body", composed+"日本")
	if got != composed+"日本" || strings.Count(got, "日本") != 1 || strings.Contains(got, "に") {
		t.Errorf("composing に then committing 日本: #body holds %q, want %q", got, composed+"日本")
	}
	p.sleep(time.Second)
	p.modKey("z", false)
	p.expectValue("undo after composition", "body", composed)

	// ---- 9b. a plain-text copy reads as the text does ---------------------
	// A real copy — the browser's own Copy command on select-all — and what
	// the page's copy listener reads off the clipboard must be plainTextOf,
	// one newline per line, not ProseMirror's blank line between blocks.
	p.modKey("a", false)
	p.eval(`window.__copied = null, true`, new(bool))
	p.do("copy", chromedp.ActionFunc(func(ctx context.Context) error {
		down := input.DispatchKeyEvent(input.KeyRawDown).WithKey("c").WithCode("KeyC").
			WithModifiers(p.mod).WithCommands([]string{"copy"})
		if err := down.Do(ctx); err != nil {
			return err
		}
		return input.DispatchKeyEvent(input.KeyUp).WithKey("c").WithCode("KeyC").WithModifiers(p.mod).Do(ctx)
	}))
	var copied struct {
		Copied *string
		Want   string
	}
	p.eval(`({Copied: window.__copied, Want: window.__plainTextOf(window.__rte.body.view.state.doc.content)})`, &copied)
	switch {
	case copied.Copied == nil:
		t.Error("select-all and the browser's Copy command fired no copy event the page could read")
	case *copied.Copied != copied.Want || !strings.Contains(*copied.Copied, "y\nTitle\np"):
		t.Errorf("a copy out of the editor put %q on the clipboard as text, want %q", *copied.Copied, copied.Want)
	}
	p.key(kb.End)

	// ---- 10. the single-line editor --------------------------------------
	p.click("#subject-editor")
	p.typeText("Hi")
	p.key("\r")
	p.modKey("b", false)
	p.typeText("x")
	p.expectValue("subject: Enter and Mod-b do nothing", "subject", "Hix")

	// ---- 11. destroy puts the page back ---------------------------------
	p.eval(`window.__rte.subject.destroy(), true`, new(bool))
	var gone struct {
		Editor   bool
		Hidden   bool
		Required bool
		Label    int
	}
	p.eval(`({
		Editor: !!document.getElementById("subject-editor"),
		Hidden: document.getElementById("subject").hidden,
		Required: document.getElementById("subject").required,
		Label: document.querySelectorAll('label[for="subject"]').length,
	})`, &gone)
	if gone.Editor || gone.Hidden || !gone.Required || gone.Label != 1 {
		t.Errorf("after destroy: editor=%v hidden=%v required=%v labels=%d, want false/false/true/1", gone.Editor, gone.Hidden, gone.Required, gone.Label)
	}

	// ---- 12. a field that arrives later is mounted once ------------------
	// The page names test:inject as its remount event, the way an app names
	// the event its own fragments arrive on. Announcing the same fragment
	// twice must not stack a second editor on the field.
	var late struct {
		Editors int
		Hidden  bool
	}
	injectJS := `(() => {
		let frag = document.getElementById("late-frag");
		if (!frag) {
			frag = document.createElement("div");
			frag.id = "late-frag";
			frag.innerHTML = '<label for="late">Late</label><textarea id="late" data-late></textarea>';
			document.getElementById("later").appendChild(frag);
		}
		document.dispatchEvent(new CustomEvent("test:inject", { detail: frag }));
		return { Editors: document.querySelectorAll("#late-editor").length, Hidden: document.getElementById("late").hidden };
	})()`
	p.eval(injectJS, &late)
	if late.Editors != 1 || !late.Hidden {
		t.Errorf("a field announced by the remount event: %d editors, field hidden=%v, want 1 and hidden", late.Editors, late.Hidden)
	}
	p.eval(injectJS, &late)
	if late.Editors != 1 {
		t.Errorf("announcing the same fragment again left %d editors on the field, want 1", late.Editors)
	}

	// ---- 13. an app plugin's keys come before rte's ----------------------
	p = openTestPage(t, ctx, ts.URL, "?appenter=1")
	p.click("#body-editor")
	p.typeText("a")
	p.key("\r")
	p.typeText("b")
	p.expectValue("an app plugin that takes Enter", "body", "ab")
	if n := p.count("appEnter"); n != 1 {
		t.Errorf("the app's Enter binding ran %d times, want 1: app plugins must run before rte's keymap", n)
	}
}
