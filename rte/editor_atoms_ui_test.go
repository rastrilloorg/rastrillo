//go:build browser

package rte

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"context"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// TestEditorAtomsUI holds the atom, trigger-menu and link modules to their
// contracts on the test page, in one Chrome launch: typing the trigger opens a
// menu of the app's buttons that filters, moves and chooses from the keys; a
// line-start-only item is offered only where the trigger starts its line;
// Escape closes the menu without reaching the page; an inline atom is deleted
// whole; a block atom inserted mid-document owns its line; and the link
// popover makes, edits and removes a link, refuses what the app's rule
// refuses, lists the app's pages by title and path, opens on a clicked link,
// and holds the field's change event until it closes. A paste the app answers
// with nothing inserts nothing. And a menu the app reveals itself (a
// <details>) opens and shuts in place, takes a click with no trigger open,
// and closes the trigger when the page shuts it. A pending atom stores
// nothing until its work settles it, undoes and redoes as one finished atom,
// and stays gone when it was deleted or its work failed; postFile answers
// without throwing, and pickFile resolves with the chosen file or null.
func TestEditorAtomsUI(t *testing.T) {
	const pendingCards = `#body-editor [data-card][data-pending]`
	ctx := newRTEBrowser(t)
	ts := serveTestPage(t)
	browser := openTestPage(t, ctx, ts.URL, "")

	// ---- the trigger menu -----------------------------------------------
	browser.click("#body-editor")
	browser.typeText("{ta")
	if !browser.expectMenu("typing {ta", "tag alpha,tag beta") {
		t.FailNow()
	}
	var menu struct {
		Active     string
		Descendant string
	}
	browser.eval(`({
        Active: document.querySelector("#menu [data-rte-active]")?.id || "",
		Descendant: document.getElementById("body-editor")
            .getAttribute("aria-activedescendant") || ""})`, &menu)
	if menu.Active == "" || menu.Descendant != menu.Active {
		t.Errorf("open menu: active item %q, editor aria-activedescendant "+
			"%q, want the same non-empty id", menu.Active, menu.Descendant)
	}
	browser.key(kb.ArrowDown)
	browser.key("\r")
	if !browser.expectValue("{ta, ArrowDown, Enter", "body", "{tag:beta} ") {
		t.FailNow()
	}
	browser.expectMenuClosed("choosing an item")

	// Mid-line, the line-start-only card is not offered.
	browser.typeText("{")
	if !browser.expectMenu("{ mid-line, where the card is line-start only",
		"tag alpha,tag beta") {
		t.FailNow()
	}
	before := browser.count("pageEscape")
	browser.key(kb.Escape)
	browser.expectMenuClosed("Escape in an open menu")
	if count := browser.count("pageEscape"); count != before {
		t.Errorf("Escape in an open menu reached the page's keydown listener "+
			"(%d → %d): a modal behind it would close too", before, count)
	}
	browser.key(kb.Backspace) // the "{"
	browser.key(kb.Backspace) // the space
	if !browser.expectValue("Backspace to the atom", "body", "{tag:beta}") {
		t.FailNow()
	}
	browser.key(kb.Backspace)
	if !browser.expectValue("Backspace after an inline atom", "body", "") {
		t.FailNow()
	}

	// At line start the card is offered, and a card chosen there on a line
	// with words after it takes a line of its own.
	browser.typeText("ab")
	browser.key("\r")
	browser.typeText("cd")
	browser.key(kb.Home)
	browser.typeText("{")
	// The FailNow matters: the click below waits for a visible node on a
	// context with no deadline, so a menu that never opened would hang the
	// package to the go test timeout rather than fail.
	if !browser.expectMenu("{ at line start, where the card is offered too",
		"tag alpha,tag beta,card 7") {
		t.FailNow()
	}
	browser.click(`#menu [data-kind="card"]`)
	if !browser.expectValue("choosing the card at the start of a line with "+
		"words", "body", "ab\n[[card:7]]\ncd") {
		t.FailNow()
	}

	// ---- a copy out of the editor pastes back as the editor's own --------
	// The page's app reader (paste.parts) reads text/plain only, so it would
	// turn the atom into its name. A paste carrying ProseMirror's own
	// clipboard HTML (data-pm-slice) must go to ProseMirror's parser instead,
	// and the atom must come back as an atom.
	browser.modKey("a", false)
	browser.key(kb.Backspace)
	browser.typeText("{al")
	browser.key("\r")
	browser.typeText("x")
	if !browser.expectValue("an atom to copy", "body", "{tag:alpha} x") {
		t.FailNow()
	}
	browser.modKey("a", false)
	var clip struct{ HTML, Text string }
	browser.eval(`(() => {
		const view = window.__rte.body.view;
		const { dom, text } = view.serializeForClipboard(
			view.state.selection.content());
		return { HTML: dom.innerHTML, Text: text };
	})()`, &clip)
	if !strings.Contains(clip.HTML, "data-pm-slice") {
		t.Fatalf("ProseMirror's clipboard HTML carries no data-pm-slice "+
			"marker: %s", clip.HTML)
	}
	browser.key(kb.End)
	browser.eval(`(() => {
		const dt = new DataTransfer();
		dt.setData("text/html", `+jsString(clip.HTML)+`);
		dt.setData("text/plain", `+jsString(clip.Text)+`);
		const target = document.getElementById("body-editor");
		target.dispatchEvent(new ClipboardEvent("paste", {
		    clipboardData: dt, bubbles: true, cancelable: true,
		}));
		return true;
	})()`, new(bool))
	// Select-all copies the whole line closed, so it pastes as a line of its
	// own.
	if !browser.expectValue("pasting a copy from inside the editor", "body",
		"{tag:alpha} x\n{tag:alpha} x") {
		t.FailNow()
	}

	// ---- focus moving onto a focusable atom stays inside the editor -------
	// The page draws the tag with tabindex=0, as an app draws a chip a person
	// can open from the keyboard. Tabbing onto it has not left the editor, so
	// no change fires; leaving from the chip to outside does fire it.
	browser.click("#outside")
	browser.eval(`window.__events.bodyChange = 0, true`, new(bool))
	browser.click("#body-editor")
	browser.key(kb.End)
	browser.typeText("y")
	browser.key("\t")
	var onChip bool
	browser.eval(`!!(document.activeElement && document.activeElement.`+
		`matches("#body-editor [data-tag]"))`, &onChip)
	if !onChip {
		var active string
		browser.eval(`document.activeElement ? document.activeElement.`+
			`outerHTML.slice(0, 120) : ""`, &active)
		t.Fatalf("Tab from the words did not land on the focusable atom; "+
			"focus is on %s", active)
	}
	if count := browser.count("bodyChange"); count != 0 {
		t.Errorf("tabbing from the words onto a focusable atom inside the "+
			"editor fired change %d times, want 0", count)
	}
	browser.click("#outside")
	if count := browser.count("bodyChange"); count != 1 {
		t.Errorf("leaving the editor from a focused atom fired change %d "+
			"times, want 1", count)
	}

	// ---- links ------------------------------------------------------------
	browser.click("#outside")
	browser.eval(`window.__events.bodyChange = 0, window.__events.settled `+
		`= 0, true`, new(bool))
	browser.click("#body-editor")
	browser.modKey("a", false)
	browser.key(kb.Backspace)
	browser.typeText("see word")
	browser.selectLineEnd("body", "word")
	browser.modKey("k", false)
	var pop struct {
		Visible bool
		Focus   string
	}
	browser.eval(`({Visible: !document.getElementById("link-popover").`+
		`hidden, Focus: document.activeElement && document.activeElement.id})`,
		&pop)
	if !pop.Visible || pop.Focus != "body-editor-link-to" {
		t.Fatalf("Mod-k over a selection: popover visible=%v, focus on "+
			"%q, want visible with focus in its address box", pop.Visible,
			pop.Focus)
	}
	if count := browser.count("bodyChange"); count != 0 {
		t.Errorf("focus moving into the link popover fired change (%d): "+
			"the editor has not been left", count)
	}
	browser.typeText("https://example.com")
	browser.key("\r")
	if !browser.expectValue("Mod-k, address, Enter", "body",
		"see [word](https://example.com)") {
		t.FailNow()
	}
	if count, settled := browser.count("bodyChange"),
		browser.count("settled"); count != 1 || settled != 1 {
		t.Errorf("after the link popover closed: change fired %d times, "+
			"rte:settled %d, want 1 and 1", count, settled)
	}

	// Caret inside the link: the popover opens on it, prefilled, and Remove
	// takes it off.
	browser.key(kb.ArrowLeft)
	browser.key(kb.ArrowRight)
	browser.key(kb.ArrowRight)
	browser.modKey("k", false)
	var prefill string
	browser.eval(`document.getElementById("body-editor-link-to").value`,
		&prefill)
	if prefill != "https://example.com" {
		t.Errorf("Mod-k inside a link prefills %q, want its address", prefill)
	}
	browser.click(`#link-popover [data-rte-link-remove]`)
	if !browser.expectValue("Remove", "body", "see word") {
		t.FailNow()
	}

	// A refused address stores nothing and says why.
	browser.selectLineEnd("body", "word")
	browser.modKey("k", false)
	browser.typeText("javascript:x")
	browser.key("\r")
	var refused struct {
		Err   bool
		Focus string
	}
	browser.eval(`({Err: !document.querySelector("#link-popover `+
		`.err").hidden, Focus: document.activeElement && `+
		`document.activeElement.id})`, &refused)
	if !refused.Err || refused.Focus != "body-editor-link-to" {
		t.Errorf("a refused address: error shown=%v, focus on %q, want "+
			"shown with focus kept in the box", refused.Err, refused.Focus)
	}
	if got := browser.value("body"); got != "see word" {
		t.Errorf("a refused address changed the field to %q, want it untouched",
			got)
	}
	before = browser.count("pageEscape")
	browser.key(kb.Escape)
	if count := browser.count("pageEscape"); count != before {
		t.Errorf("Escape in the link popover reached the page (%d → %d)",
			before, count)
	}

	// An address pasted over words links them.
	browser.click("#body-editor")
	browser.selectLineEnd("body", "word")
	browser.pasteText("https://example.com/x")
	if !browser.expectValue("an address pasted over a word", "body",
		"see [word](https://example.com/x)") {
		t.FailNow()
	}
	// Any other paste is the app's reader and the codec, one line per line.
	browser.key(kb.End)
	browser.key("\r")
	browser.pasteText("one\ntwo")
	if !browser.expectValue("a plain paste of two lines", "body",
		"see [word](https://example.com/x)\none\ntwo") {
		t.FailNow()
	}

	// A paste the app reads as holding nothing it can take is handled, and
	// inserts nothing: the words it was pasted over are still there.
	browser.selectLineEnd("body", "two")
	browser.pasteText("[nothing]")
	browser.sleep(100 * time.Millisecond)
	if got := browser.value("body"); got != "see [word](https://example."+
		"com/x)\none\ntwo" {
		t.Errorf("a paste the app answered with nothing changed the field "+
			"to %q, want it untouched", got)
	}

	// The app's own pages are rows of title and path, and picking one stores
	// its value as the address.
	browser.selectLineEnd("body", "two")
	browser.modKey("k", false)
	var rows []struct{ Title, Path string }
	browser.eval(`[...document.querySelectorAll(
        "#link-popover [data-rte-link-list] [data-rte-link-page]"
    )].map((b) => ({
		Title: b.querySelector("[data-rte-link-title]")?.textContent || "",
		Path: b.querySelector("[data-rte-link-path]")?.textContent || "",
	}))`, &rows)
	if len(rows) != 1 || rows[0].Title != "What to bring" ||
		rows[0].Path != "/what-to-bring" {
		t.Errorf("the link popover's page rows read %+v, want one row "+
			"titled What to bring at /what-to-bring", rows)
	}
	browser.click(`#link-popover [data-rte-link-page]`)
	if !browser.expectValue("picking a page", "body",
		"see [word](https://example.com/x)\none\n[two](page:7)") {
		t.FailNow()
	}

	// Clicking a link in the editor opens the popover on it, prefilled.
	browser.clickWord("#body-editor a", "word")
	var clicked struct {
		Visible bool
		Value   string
	}
	browser.eval(`({Visible: !document.getElementById("link-popover").hidden,
		Value: document.getElementById("body-editor-link-to")?.value || ""
	})`, &clicked)
	if !clicked.Visible || clicked.Value != "https://example.com/x" {
		t.Errorf("clicking a link: popover visible=%v prefilled %q, want "+
			"visible with the link's address", clicked.Visible, clicked.Value)
	}
	browser.key(kb.Escape)

	// ---- a menu the page opens in place -----------------------------------
	// ?details=1 puts the menu in a <details> the app reveals itself, and lets
	// a click on an item insert while no trigger is open.
	browser = openTestPage(t, ctx, ts.URL, "?details=1")
	browser.click("#body-editor")
	browser.typeText("{")
	browser.expectBoxOpen("typing { with a revealing app")
	// This menu is mounted with roles off: an item is still marked active, but
	// nothing is a listbox option and the editor points at no descendant. The
	// wait above is what makes this read safe: show() reveals the menu and
	// marks the active item in one task, so details that read open have
	// already been through the whole of it.
	var aria struct {
		Active     string
		Descendant *string
		Roles      int
	}
	browser.eval(`({
        Active: document.querySelector("#menu [data-rte-active]")?.id || "",
		Descendant: document.getElementById("body-editor")
            .getAttribute("aria-activedescendant"),
		Roles: document.querySelectorAll(
            "#menu[role], #menu [role], #menu [aria-selected]").length
    })`, &aria)
	if aria.Active == "" || aria.Descendant != nil || aria.Roles != 0 {
		t.Errorf("roles off: active item %q, editor aria-activedescendant "+
			"%v, %d role/aria-selected attributes; want an active item "+
			"and none of the others",
			aria.Active, aria.Descendant, aria.Roles)
	}
	browser.key(kb.Escape)
	browser.expectBoxShut("Escape with a revealing app")
	browser.key(kb.Backspace)
	browser.typeText("ab")
	browser.click("#menu-box > summary")
	browser.click(`#menu [data-name="alpha"]`)
	if !browser.expectValue("an item clicked with no trigger open", "body",
		"ab{tag:alpha} ") {
		t.FailNow()
	}
	var atoms int
	browser.eval(`document.querySelectorAll("#body-editor [data-tag]").length`,
		&atoms)
	if atoms != 1 {
		t.Errorf("clicking an item with no trigger open inserted %d atoms, "+
			"want exactly 1", atoms)
	}

	// The page shutting the menu itself closes the trigger with it, so Enter
	// is a new line again rather than a choice from a menu nobody can see.
	browser.eval(`document.getElementById("menu-box").open = false, true`,
		new(bool))
	browser.click("#body-editor")
	browser.key(kb.End)
	browser.typeText("{")
	if !browser.expectBoxOpen("typing { after the page shut the details") {
		t.FailNow()
	}
	browser.eval(`document.getElementById("menu-box").open = false, true`,
		new(bool))
	browser.sleep(100 * time.Millisecond)
	browser.key("\r")
	browser.expectValue("Enter after the page shut the menu", "body",
		"ab{tag:alpha} {\n")

	// ---- an atom that goes in now and is finished later
	// #upload-card inserts a pending card at the caret through awaitAtom, and
	// the test finishes its work by hand (__settle, __reject).
	browser = openTestPage(t, ctx, ts.URL, "")
	browser.click("#body-editor")
	browser.typeText("abcd")
	if !browser.expectValue("typed before the caret moves", "body", "abcd") {
		t.FailNow()
	}
	browser.caretBackTo("body", "ab")
	// Every pause below is past the page's history delay, so the typing, the
	// insert and the typing after it are three undo steps.
	browser.sleep(600 * time.Millisecond)
	browser.click("#upload-card")
	first := browser.lastPending()
	if !browser.expectValue("a pending card mid-line", "body", "ab\ncd") {
		t.FailNow()
	}
	if count := browser.countOf(pendingCards); count != 1 {
		t.Errorf("a pending card is drawn %d times with data-pending, want "+
			"once", count)
	}
	browser.sleep(600 * time.Millisecond)
	browser.clickWord("#body-editor p", "ab")
	browser.key(kb.End)
	browser.typeText("xy")
	if !browser.expectValue("typing before the pending card", "body",
		"abxy\ncd") {
		t.FailNow()
	}
	browser.eval(`window.__settle(`+jsString(first)+`, {id: "5"})`, new(bool))
	if got := browser.awaited(first); got != "settled" {
		t.Errorf("awaitAtom answered %q for a card its work finished, want "+
			"settled", got)
	}
	if !browser.expectValue("the work finishing", "body",
		"abxy\n[[card:5]]\ncd") {
		t.FailNow()
	}
	browser.modKey("z", false)
	browser.expectValue("undo after the upload takes back the typing", "body",
		"ab\n[[card:5]]\ncd")
	browser.modKey("z", false)
	browser.expectValue("undo again takes the card out in one step", "body",
		"abcd")
	browser.modKey("z", true)
	browser.expectValue("redo brings back the finished card", "body",
		"ab\n[[card:5]]\ncd")
	if count := browser.countOf(`#body-editor [data-pending]`); count != 0 {
		t.Errorf("redo brought back a card still marked pending (%d)", count)
	}

	// Taken out while its work runs: the work finishing puts nothing back.
	browser.modKey("a", false)
	browser.key(kb.Backspace)
	browser.typeText("ef")
	browser.click("#upload-card")
	second := browser.lastPending()
	browser.click(`#body-editor [data-card][data-pending]`)
	browser.key(kb.Backspace)
	if count := browser.countOf(`#body-editor [data-card]`); count != 0 {
		t.Fatalf("Backspace on a selected pending card left %d cards", count)
	}
	browser.eval(`window.__settle(`+jsString(second)+`, {id: "6"})`, new(bool))
	if got := browser.awaited(second); got != "gone" {
		t.Errorf("awaitAtom answered %q for a card deleted while its work "+
			"ran, want gone", got)
	}
	browser.sleep(100 * time.Millisecond)
	if got := browser.value("body"); got != "ef" ||
		browser.countOf(`#body-editor [data-card]`) != 0 {
		t.Errorf("a card deleted while its work ran came back when the "+
			"work finished: %q", got)
	}

	// Work that fails takes its card out.
	browser.click("#body-editor")
	browser.modKey("a", false)
	browser.key(kb.Backspace)
	browser.typeText("gh")
	browser.click("#upload-card")
	third := browser.lastPending()
	browser.eval(`window.__reject(`+jsString(third)+`)`, new(bool))
	if got := browser.awaited(third); got != "failed" {
		t.Errorf("awaitAtom answered %q for work that failed, want failed", got)
	}
	if count := browser.countOf(`#body-editor [data-card]`); count != 0 ||
		browser.value("body") != "gh" {
		t.Errorf("work that failed left %d cards and the field %q, want "+
			"none and %q", count, browser.value("body"), "gh")
	}

	// ---- postFile
	var posts struct {
		OK   map[string]any
		Fail map[string]any
		Dead map[string]any
	}
	browser.eval(`(() => {
		window.__posts = null;
		import("/static/rte-upload.js").then(async ({ postFile }) => {
			const data = new Uint8Array([1, 2, 3]);
			const file = new File([data], "a.png", { type: "image/png" });
			const run = async (url, fields) => {
				try { return await postFile(url, file, { fields }); }
				catch (e) { return { threw: String(e) }; }
			};
			window.__posts = {
				OK: await run("/upload", { x: "ok" }),
				Fail: await run("/upload", { x: "fail" }),
				Dead: await run("http://127.0.0.1:1/", {}),
			};
		});
		return true;
	})()`, new(bool))
	for deadline := time.Now().Add(5 * time.Second); ; {
		var ready bool
		browser.eval(`!!window.__posts`, &ready)
		if ready || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	browser.eval(`window.__posts || {}`, &posts)
	if data, _ := posts.OK["data"].(map[string]any); posts.OK["ok"] != true ||
		posts.OK["status"] != float64(200) ||
		data["name"] != "a.png" || data["field"] != "ok" ||
		data["size"] != float64(3) {
		t.Errorf("postFile to a working endpoint answered %v, want ok, "+
			"200 and {name: a.png, field: ok, size: 3}", posts.OK)
	}
	if posts.Fail["ok"] != false || posts.Fail["status"] != float64(500) {
		t.Errorf("postFile to an endpoint that failed answered %v, want "+
			"not ok and 500", posts.Fail)
	}
	if _, threw := posts.Dead["threw"]; threw ||
		posts.Dead["status"] != float64(0) {
		t.Errorf("postFile with no server to answer = %v, want status 0 "+
			"and no throw", posts.Dead)
	}

	// ---- pickFile
	png := filepath.Join(t.TempDir(), "tiny.png")
	tiny, _ := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJ" +
			"AAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err := os.WriteFile(png, tiny, 0o600); err != nil {
		t.Fatal(err)
	}
	browser.do("intercept the file dialog",
		send(page.SetInterceptFileChooserDialog,
			page.SetInterceptFileChooserDialogParams{Enabled: true}))
	choose := func() page.EventFileChooserOpened {
		t.Helper()
		wait, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		chooser, err := chromedp.Run(wait, chromedp.WaitEvent(
			page.FileChooserOpened, nil, chromedp.Click(chromedp.CSS("#pick"))))
		if err != nil {
			t.Fatalf("opening the file chooser: %v", err)
		}
		return chooser
	}
	browser.do("choose a file", send(dom.SetFileInputFiles,
		dom.SetFileInputFilesParams{
			Files: []string{png}, BackendNodeID: choose().BackendNodeID,
		}))
	if got := browser.picked(); got != "tiny.png" {
		t.Errorf("pickFile resolved %q, want the chosen file tiny.png", got)
	}
	if count := browser.countOf("[data-rte-file]"); count != 0 {
		t.Errorf("pickFile left %d file inputs on the page", count)
	}
	choose()
	// The dialog dismissed: the browser fires cancel on the input.
	browser.eval(`(() => { const i = document.querySelector("[data-rte-`+
		`file]"); if (i) i.dispatchEvent(new Event("cancel")); return !!i; `+
		`})()`, new(bool))
	if got := browser.picked(); got != "<null>" {
		t.Errorf("a cancelled pickFile resolved %q, want null", got)
	}

	// ---- drops
	// Real drags (browser_test.go says what the spike found). The page's files
	// hook refuses anything that is not an image and puts images in as pending
	// cards at the gap, uploading them all at once.
	browser = openTestPage(t, ctx, ts.URL, "")
	dir := t.TempDir()
	file := func(name string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, tiny, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	aPNG, bPNG, notes := file("a.png"), file("b.png"), file("notes.txt")
	var alive, href string
	browser.eval(`window.__alive`, &alive)
	browser.eval(`location.href`, &href)

	browser.click("#body-editor")
	browser.typeText("one")
	browser.key("\r")
	browser.typeText("two")
	browser.key("\r")
	browser.typeText("three")
	if !browser.expectValue("three lines to drop between", "body",
		"one\ntwo\nthree") {
		t.FailNow()
	}

	// The gap line: exactly one, in the gap on the side of the line's middle
	// the pointer is on. The pointer is at the START of two's words for the
	// lower half and past their END for the upper half, where reading the
	// side from the words instead of the line's box would pick the other gap.
	two := browser.lineRect("#body-editor p", "two")
	three := browser.lineRect("#body-editor p", "three")
	one := browser.lineRect("#body-editor p", "one")
	// These reads need no poll, unlike the trigger menu's: rte-drop.js draws
	// the line from its own show(), called synchronously inside over(), and a
	// drag dispatch is a CDP call that waits for the renderer to have handled
	// it. (over() also stopImmediatePropagation()s the event, which is what
	// keeps prosemirror-dropcursor from drawing a second line.)
	browser.hoverFiles(two.X+1, two.Y+two.H*0.75, aPNG)
	if count := browser.countOf(".rte-dropcursor"); count != 1 {
		t.Errorf("a file drag drew %d drop lines, want 1", count)
	} else if mid := browser.midY(".rte-dropcursor"); mid < two.bottom()-2 ||
		mid > three.Y+2 {
		t.Errorf("the drop line is not in the gap under the line the "+
			"pointer is on: its middle is at %v, the gap runs %v–%v", mid,
			two.bottom(), three.Y)
	}
	browser.hoverFiles(two.X+two.W-4, two.Y+two.H*0.25, aPNG)
	if count := browser.countOf(".rte-dropcursor"); count != 1 {
		t.Errorf("a file drag over the upper half drew %d drop lines, want 1",
			count)
	} else if mid := browser.midY(".rte-dropcursor"); mid < one.bottom()-2 ||
		mid > two.Y+2 {
		t.Errorf("the drop line over the upper half of a line is not in "+
			"the gap above it: its middle is at %v, the gap runs %v–%v", mid,
			one.bottom(), two.Y)
	}
	browser.cancelDrag()
	cursorTimeout := time.Now().Add(time.Second)
	for browser.countOf(".rte-dropcursor") != 0 {
		if time.Now().After(cursorTimeout) {
			t.Error("the drop line outlived a cancelled drag by more than " +
				"a second")
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Two files land in order in the gap under the line, and one undo takes
	// both out. The pause keeps the drop out of the typing's undo step.
	browser.sleep(800 * time.Millisecond)
	browser.dropFiles(two.X+1, two.Y+two.H*0.75, aPNG, bPNG)
	if !browser.expectValue("dropped files did not land in order in the "+
		"gap under the line", "body",
		"one\ntwo\n[[card:a.png]]\n[[card:b.png]]\nthree") {
		t.FailNow()
	}
	browser.sleep(800 * time.Millisecond)
	browser.modKey("z", false)
	browser.expectValue("one drop took more than one undo", "body",
		"one\ntwo\nthree")

	// Uploads start together: with the endpoint held, both cards wait at once
	// and both requests are already out.
	browser.eval(`(() => {
		const real = window.fetch;
		window.__held = [];
		window.fetch = (url, opts) => url === "/upload"
			? new Promise(resolve =>
				window.__held.push(() => resolve(real(url, opts))))
			: real(url, opts);
		window.__release = () => {
            window.fetch = real;
            window.__held.forEach(go => go());
            return true;
        };
		return true;
	})()`, new(bool))
	browser.sleep(800 * time.Millisecond)
	browser.dropFiles(two.X+1, two.Y+two.H*0.75, aPNG, bPNG)
	var held int
	for deadline := time.Now().Add(time.Second); ; {
		browser.eval(`window.__held.length`, &held)
		if held == 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if pending := browser.countOf(pendingCards); pending != 2 || held != 2 {
		t.Errorf("the second file waited for the first to finish: %d cards "+
			"pending, %d uploads started, want 2 and 2", pending, held)
	}
	browser.eval(`window.__release()`, new(bool))
	if !browser.expectValue("two held uploads released", "body",
		"one\ntwo\n[[card:a.png]]\n[[card:b.png]]\nthree") {
		t.FailNow()
	}
	browser.sleep(800 * time.Millisecond)
	browser.modKey("z", false)
	if !browser.expectValue("undoing the held drop", "body",
		"one\ntwo\nthree") {
		t.FailNow()
	}

	// A file the app refuses: named, and nothing goes in.
	browser.dropFiles(two.X+1, two.Y+two.H*0.75, notes)
	var named []string
	browser.eval(`window.__refused || []`, &named)
	if strings.Join(named, ",") != "notes.txt" {
		t.Errorf("the app's hook refused %q for a dropped notes.txt, want "+
			"[notes.txt]", named)
	}
	browser.sleep(100 * time.Millisecond)
	if got := browser.value("body"); got != "one\ntwo\nthree" {
		t.Errorf("a refused file changed the field to %q", got)
	}

	// Words dropped from somewhere else go through the app's reader and land
	// exactly where they are let go, even mid-word.
	browser.sleep(800 * time.Millisecond)
	clientX, clientY := browser.textPoint("#body-editor", "two", 2)
	browser.dropItems(clientX, clientY, map[string]string{"text/plain": "zz"})
	browser.expectValue("dropped words did not land where they were released",
		"body", "one\ntwzzo\nthree")
	browser.sleep(800 * time.Millisecond)
	browser.modKey("z", false)
	if !browser.expectValue("undoing the dropped words", "body",
		"one\ntwo\nthree") {
		t.FailNow()
	}

	// A drop that misses both editors is refused by the form's guard before it
	// reaches the window, and the page is still this page.
	browser.eval(`window.__dropsPrevented = [], true`, new(bool))
	label := browser.lineRect("#form label", "Body")
	browser.dropFiles(label.X+label.W/2, label.Y+label.H/2, aPNG)
	var seen []string
	browser.eval(`window.__dropsPrevented`, &seen)
	if !containsString(seen, "dragover:LABEL:true") || containsString(seen,
		"dragover:LABEL:false") || containsString(seen, "drop:LABEL:false") {
		t.Errorf("a file dropped on the form's label beside the editor "+
			"was not refused on its way to the window: %q", seen)
	}
	browser.stillHere("a file dropped on the form's label", alive, href)

	// An editor with no files hook swallows a dropped file: nothing goes in,
	// and the drop is refused so the browser does nothing with it either.
	browser.eval(`window.__dropsPrevented = [], true`, new(bool))
	subject := browser.rectOf("#subject-editor")
	browser.dropFiles(subject.X+subject.W/2, subject.Y+subject.H/2, aPNG)
	browser.eval(`window.__dropsPrevented`, &seen)
	browser.sleep(100 * time.Millisecond)
	if got := browser.value("subject"); got != "" || !containsString(seen,
		"drop:subject-editor:true") {
		t.Errorf("a file dropped on an editor without a files hook went "+
			"somewhere: subject %q, window saw %q", got, seen)
	}
	browser.stillHere("a file dropped on an editor without a files hook",
		alive, href)

	// Moving a card: dragged by the mouse to the gap under one, in one undo.
	browser.click("#body-editor")
	browser.modKey("a", false)
	browser.key(kb.Backspace)
	browser.typeText("one")
	browser.key("\r")
	browser.typeText("two")
	browser.key("\r")
	browser.typeText("{")
	browser.click(`#menu [data-kind="card"]`)
	browser.typeText("three")
	if !browser.expectValue("a card to move", "body",
		"one\ntwo\n[[card:7]]\nthree") {
		t.FailNow()
	}
	browser.sleep(800 * time.Millisecond)
	one = browser.lineRect("#body-editor p", "one")
	browser.dragElement("#body-editor .card", one.X+1, one.Y+one.H*0.75)
	if !browser.expectValue("the card did not move to the gap it was "+
		"dropped on", "body", "one\n[[card:7]]\ntwo\nthree") {
		t.FailNow()
	}
	var dragging bool
	browser.eval(`!!window.__rte.body.view.dragging`, &dragging)
	if dragging {
		t.Error("the editor still thinks something is being dragged after " +
			"the drop")
	}
	browser.sleep(800 * time.Millisecond)
	browser.modKey("z", false)
	browser.expectValue("moving a card took more than one undo", "body",
		"one\ntwo\n[[card:7]]\nthree")
}

// midY is the vertical middle of the one element matching sel.
func (browser *rtePage) midY(sel string) float64 {
	browser.t.Helper()
	box := browser.rectOf(sel)
	return box.Y + box.H/2
}

// stillHere fails when the page has been navigated away from: its __alive
// token or its address changed.
func (browser *rtePage) stillHere(what, alive, href string) {
	browser.t.Helper()
	nowAlive, err := chromedp.Run(browser.ctx,
		chromedp.Evaluate[string](`String(window.__alive)`))
	nowHref, hrefErr := chromedp.Run(browser.ctx, chromedp.Location())
	if err != nil || hrefErr != nil ||
		nowAlive != alive || nowHref != href {
		browser.t.Errorf("%s navigated away: __alive %q → %q, address %q "+
			"→ %q (%v, %v)", what, alive, nowAlive, href, nowHref, err, hrefErr)
	}
}

func containsString(list []string, text string) bool {
	for _, item := range list {
		if item == text {
			return true
		}
	}
	return false
}

// lastPending is the id #upload-card gave the card it just put in.
// caretText is what lies before the editor's OWN caret (not the DOM's) in
// its document.
func (browser *rtePage) caretText(id string) string {
	browser.t.Helper()
	var got string
	browser.eval(fmt.Sprintf(`(() => { const v = window.__rte[%s].view;
		return v.state.doc.textBetween(0, v.state.selection.head, "\n");
	})()`, jsString(id)), &got)
	return got
}

// caretBackTo presses ArrowLeft until the editor's caret has exactly before
// ahead of it, and fails the test if it cannot get there.
//
// It checks each press rather than counting them because on a starved CPU a
// press can be undone (2026-10-08, TestEditorAtomsUI): timestamped, the first
// ArrowLeft moved the DOM caret from 4 to 3, and 3ms later, with no editor
// transaction in between, it was back at 4 — most likely selection events
// left over from the typing, delivered late. The card then went in one letter
// late ("abc\nd"), 1 run in 20 on a starved core and on main the same day.
// What the steps after this test is the insert, not the arrow keys.
func (browser *rtePage) caretBackTo(id, before string) {
	browser.t.Helper()
	for press := 0; press < 8; press++ {
		cur := browser.caretText(id)
		if cur == before {
			return
		}
		if len(cur) < len(before) {
			break
		}
		browser.key(kb.ArrowLeft)
		deadline := time.Now().Add(500 * time.Millisecond)
		for ; time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if browser.caretText(id) != cur {
				break
			}
		}
	}
	browser.t.Fatalf("the editor's caret in #%s has %q before it, and "+
		"ArrowLeft could not bring it to %q", id, browser.caretText(id), before)
}

func (browser *rtePage) lastPending() string {
	browser.t.Helper()
	var id string
	browser.eval(`window.__lastPending || ""`, &id)
	if id == "" {
		browser.t.Fatal("#upload-card put in no pending card")
	}
	return id
}

// awaited waits up to two seconds for awaitAtom's answer for id.
func (browser *rtePage) awaited(id string) string {
	browser.t.Helper()
	var got string
	for deadline := time.Now().Add(2 * time.Second); ; {
		browser.eval(`window.__awaited[`+jsString(id)+`] || ""`, &got)
		if got != "" || time.Now().After(deadline) {
			return got
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// picked waits up to five seconds for #pick's pickFile to resolve, and reads
// null as "<null>".
func (browser *rtePage) picked() string {
	browser.t.Helper()
	var got string
	for deadline := time.Now().Add(5 * time.Second); ; {
		browser.eval(`window.__picked === undefined ? "" : window.__picked `+
			`=== null ? "<null>" : window.__picked`, &got)
		if got != "" || time.Now().After(deadline) {
			return got
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (browser *rtePage) countOf(sel string) int {
	browser.t.Helper()
	var count int
	browser.eval(`document.querySelectorAll(`+jsString(sel)+`).length`, &count)
	return count
}

// clickWord clicks the middle of text inside the element matching sel, at
// coordinates measured through a Range that is never made the selection.
func (browser *rtePage) clickWord(sel, text string) {
	browser.t.Helper()
	var at struct{ X, Y float64 }
	browser.eval(`(() => {
		const root = document.querySelector(`+jsString(sel)+`);
		const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
		for (let n = walk.nextNode(); n; n = walk.nextNode()) {
			const i = n.nodeValue.indexOf(`+jsString(text)+`);
			if (i < 0) continue;
			const r = document.createRange();
			r.setStart(n, i); r.setEnd(n, i + `+jsString(text)+`.length);
			const b = r.getBoundingClientRect();
			return {X: b.x + b.width / 2, Y: b.y + b.height / 2};
		}
		return {X: -1, Y: -1};
	})()`, &at)
	if at.X < 0 {
		browser.t.Fatalf("no %q inside %s to click", text, sel)
	}
	browser.do("click "+text, chromedp.MouseClickXY(at.X, at.Y))
	browser.sleep(40 * time.Millisecond)
}

// menuItems is the text of every item the trigger menu is showing.
//
// It reads the menu's own hidden attribute, so it reports a closed menu as
// none only on a page that closes it THAT way — the default reveal. Under
// ?details=1 the app's reveal shuts the <details> instead and nothing ever
// sets #menu.hidden, while close() un-hides every item on its way out, so on
// that page this reads a CLOSED menu as all of them. expectMenu and
// expectMenuClosed must never be used there; boxState and its helpers are
// that page's way in.
//
// It is also an INSTANTANEOUS read, so nothing asserts on it directly:
// waitMenu and the two expect helpers below are the way in.
func (browser *rtePage) menuItems() []string {
	browser.t.Helper()
	var out []string
	browser.eval(`document.getElementById("menu").hidden ? [] :
		[...document.querySelectorAll("#menu [data-rte-item]")]
			.filter(b => !b.hidden).map(b => b.textContent)`, &out)
	return out
}

// waitMenu polls the trigger menu until the items it shows, joined by commas,
// read want, for up to two seconds.
//
// The menu is filled from the trigger plugin's view update, which ProseMirror
// runs when it APPLIES a transaction — and for typed text that transaction
// comes from prosemirror-view's DOMObserver reading the mutation back.
//
// What makes that a race is NOT when the observer runs: it flushes inside its
// MutationObserver callback, which is a microtask, so a CDP call that waited
// for the renderer to handle the input would already have it. The real cut is
// whether the call waits at all. Key, mouse and drag dispatches do, and
// Runtime.evaluate runs our script to completion — which is what makes
// pasteText and the synthetic paste safe. Input.insertText does not, so a
// read taken the moment typeText returns can land on a menu that has not been
// filled yet. It is the race waitValue exists for, and it wants the same
// answer.
func (browser *rtePage) waitMenu(want string) string {
	browser.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := strings.Join(browser.menuItems(), ",")
		if got == want || time.Now().After(deadline) {
			return got
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// expectMenu is waitMenu with an Errorf on a miss, and reports whether it
// matched so a step can stop before building on a menu that never opened.
//
// It refuses an empty want outright. Polling for an EMPTY menu is not the same
// assertion as polling for a full one: a menu that was never filled also reads
// empty, so the poll is satisfied by its own first read and waiting longer
// cannot help, because the state it waits for is the state it starts in.
// expectMenuClosed is how a closed menu is asserted, and it says why there.
func (browser *rtePage) expectMenu(step, want string) bool {
	browser.t.Helper()
	if want == "" {
		browser.t.Fatalf("%s: expectMenu cannot assert an empty menu — "+
			"that poll would pass on its first read; use expectMenuClosed",
			step)
	}
	if got := browser.waitMenu(want); got != want {
		browser.t.Errorf("%s: the trigger menu shows %q, want %q", step, got,
			want)
		return false
	}
	browser.sawMenuOpen = true
	return true
}

// expectMenuClosed fails unless the trigger menu has put itself away, and
// reports whether it had.
//
// Because polling alone cannot assert an absence (see expectMenu), this
// asserts a TRANSITION: an expectMenu must have PASSED since the last
// closed-check, which is what sawMenuOpen records.
//
// Be exact about what that buys, because it is not timing hardening. Every
// close in this file happens synchronously inside a handler the CDP call waits
// on — a click, Enter or Escape — so the poll below has never had to wait, and
// a menu that never opened has already reddened the run at the expectMenu in
// front of it. What the guard is, is a CALL-SITE LINT: it stops a closed-check
// being written with no passing expectMenu before it, where it would assert
// nothing while looking like an assertion.
//
// It is a lint about CHECKS, not about closes. pick, dismiss and a blur all
// close the menu without clearing the flag, so between two closed-checks the
// flag stays true whatever the menu does.
func (browser *rtePage) expectMenuClosed(step string) bool {
	browser.t.Helper()
	if !browser.sawMenuOpen {
		browser.t.Errorf("%s: no expectMenu has passed since the last "+
			"closed-check, so an empty menu here proves nothing", step)
		return false
	}
	got := browser.waitMenu("")
	browser.sawMenuOpen = false
	if got != "" {
		browser.t.Errorf("%s: the trigger menu is still showing %q, want "+
			"it closed", step, got)
		return false
	}
	return true
}

// The two states the revealing app's <details> is ever asserted to be in.
const (
	boxOpen = "open=true summary=true menuHidden=false"
	boxShut = "open=false summary=true menuHidden=false"
)

// boxState is how the revealing app's <details> reads: whether it is open,
// whether its summary is still on screen, and whether the menu inside it is
// hidden. Another INSTANTANEOUS read, on the same footing as menuItems — the
// helpers below are the way in.
//
// menuHidden is constant on this page and is asserted anyway: #menu carries no
// hidden attribute, the app's reveal sets only the <details>' own open, and
// the plugin's defaultReveal — the only thing that would write it — is not
// installed when the app supplies its own. So it stands as an assertion that
// the plugin never reaches past an app-supplied reveal to hide the menu
// itself, and a red there would be the right red.
func (browser *rtePage) boxState() string {
	browser.t.Helper()
	var box struct{ Open, Summary, Hidden bool }
	browser.eval(`(() => { const d = document.getElementById("menu-box");
		const box = d.querySelector("summary").getBoundingClientRect();
        return {Open: d.open, Summary: box.height > 0,
			Hidden: document.getElementById("menu").hidden}; })()`, &box)
	return fmt.Sprintf("open=%v summary=%v menuHidden=%v", box.Open,
		box.Summary, box.Hidden)
}

// waitBox polls the revealing app's <details> until it reads want, for up to
// two seconds. The details are opened by the app's own reveal, which the
// trigger plugin calls from its view update — so this is waitMenu's race one
// element over, and it wants the same answer.
func (browser *rtePage) waitBox(want string) string {
	browser.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := browser.boxState()
		if got == want || time.Now().After(deadline) {
			return got
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// expectBoxOpen fails unless the revealing app's <details> have been opened,
// and reports whether they had.
//
// It takes no want. boxOpen is the only state a poll can honestly wait for —
// boxShut is where the page starts, so waiting for it would be satisfied by
// the first read — and taking the want as an argument is what would let a
// later call site ask for boxShut and get a green that means nothing. The
// whole state is compared, so no call site can quietly stop asserting a part
// of it either.
func (browser *rtePage) expectBoxOpen(step string) bool {
	browser.t.Helper()
	if got := browser.waitBox(boxOpen); got != boxOpen {
		browser.t.Errorf("%s: the app's <details> read %s, want %s", step,
			got, boxOpen)
		return false
	}
	browser.sawBoxOpen = true
	return true
}

// expectBoxShut fails unless the revealing app's <details> have been put away,
// and reports whether they had.
//
// It asserts a TRANSITION — expectBoxOpen must have PASSED since the last
// shut-check — for the reason expectMenuClosed does, and it is the same kind
// of thing: a call-site lint, not timing hardening. The full argument is
// there.
func (browser *rtePage) expectBoxShut(step string) bool {
	browser.t.Helper()
	if !browser.sawBoxOpen {
		browser.t.Errorf("%s: no expectBoxOpen has passed since the last "+
			"shut-check, so shut details here prove nothing", step)
		return false
	}
	got := browser.waitBox(boxShut)
	browser.sawBoxOpen = false
	if got != boxShut {
		browser.t.Errorf("%s: the app's <details> read %s, want %s", step,
			got, boxShut)
		return false
	}
	return true
}

// selectLineEnd selects want, the last words on the caret's line, with End
// and then Shift-ArrowLeft once per character, and returns only once the
// editor's OWN selection is exactly those words and has stayed so.
//
// The keys are waited for one by one (key), and that is still not enough on a
// starved CPU. Under twelve parallel runs a press was lost or undone after its
// selectionchange had been delivered, so "w[ord]" was linked instead of
// "[word]"; on a loaded CI runner (2026-10-13, amadan shard 1) the paste over
// the word linked the whole line instead, "[see word]". Either way the step
// after, a Mod-k or a paste, acted on a selection nobody had checked. What the
// steps after this test is what is done to the words, not the arrow keys, so a
// selection that is not the one asked for is made again from End, logged, and
// after three tries fails as itself.
func (browser *rtePage) selectLineEnd(id, want string) {
	browser.t.Helper()
	got := ""
	for try := 1; try <= 3; try++ {
		browser.key(kb.End)
		for range []rune(want) {
			browser.key(kb.ArrowLeft, chromedp.ModifierShift)
		}
		if got = browser.settledSelection(id, want); got == want {
			return
		}
		browser.t.Logf("selecting %q in #%s, try %d: the editor holds %q",
			want, id, try, got)
	}
	browser.t.Fatalf("the editor's selection in #%s is %q, and three tries "+
		"could not make it %q", id, got, want)
}

// settledSelection waits up to a second for the editor's selection, and the
// browser's with it, to be want, then reads it again after 50ms: a press
// undone late (caretBackTo) came back 3ms after it landed. It returns what the
// editor holds when it stops waiting.
func (browser *rtePage) settledSelection(id, want string) string {
	browser.t.Helper()
	read := func() string {
		var got struct{ Editor, Browser string }
		browser.eval(fmt.Sprintf(`(() => {
			const v = window.__rte[%s].view, s = v.state.selection;
			return {Editor: v.state.doc.textBetween(s.from, s.to, "\n"),
				Browser: getSelection().toString()};
		})()`, jsString(id)), &got)
		if got.Editor != got.Browser {
			return fmt.Sprintf("%s (the browser: %s)", got.Editor, got.Browser)
		}
		return got.Editor
	}
	got := read()
	for deadline := time.Now().Add(time.Second); got != want &&
		time.Now().Before(deadline); got = read() {
		time.Sleep(20 * time.Millisecond)
	}
	if got != want {
		return got
	}
	time.Sleep(50 * time.Millisecond)
	return read()
}

// pasteText fires a real paste event carrying text/plain at the editor, as
// a system clipboard would deliver it. The editor handles every paste itself,
// so this is the whole of the shipped path.
func (browser *rtePage) pasteText(text string) {
	browser.t.Helper()
	browser.eval(`(() => {
		const dt = new DataTransfer();
		dt.setData("text/plain", `+jsString(text)+`);
		const target = document.getElementById("body-editor");
		target.dispatchEvent(new ClipboardEvent("paste", {
		    clipboardData: dt, bubbles: true, cancelable: true,
		}));
		return true;
	})()`, new(bool))
}
