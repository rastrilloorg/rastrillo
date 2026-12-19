//go:build browser

package rte

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo/harness"
)

// The editor's own test page, and the browser that drives it.
//
// The page (testdata/page.html) mounts the editor exactly as an app would —
// over a real textarea and input, with a trivial codec (testdata/test-codec.js)
// and one inline and one block atom — so these tests prove rte's contracts
// without any app in the room. Everything is driven by REAL input: CDP key
// events, inserted text, mouse clicks. ProseMirror reads the selection and the
// DOM the browser produced, so a script that set textContent or a Range would
// be testing a situation no person can create.
//
// These tests do not call t.Parallel: they run one Chrome at a time in this
// package.

// serveTestPage serves the package's files at the paths the page imports them
// from: static/ at /static/, styles/ at /styles/, testdata/ at /testdata/. The
// layout matches the directory tree, so a relative import in testdata/ reads
// the same on disk and over HTTP.
func serveTestPage(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("/static/", http.StripPrefix("/static/",
		http.FileServer(http.FS(Files()))))
	mux.Handle("/styles/", http.StripPrefix("/styles/",
		http.FileServer(http.FS(Styles()))))
	mux.Handle("/testdata/", http.StripPrefix("/testdata/",
		http.FileServer(http.Dir("testdata"))))
	// A stand-in upload endpoint for rte-upload.js's postFile: it reads the
	// multipart form and says what arrived, or answers 500 when asked to.
	mux.HandleFunc("POST /upload", func(response http.ResponseWriter,
		request *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		if err := request.ParseMultipartForm(1 << 20); err != nil {
			http.Error(response, `{}`, http.StatusBadRequest)
			return
		}
		if request.FormValue("x") == "fail" {
			http.Error(response, `{}`, http.StatusInternalServerError)
			return
		}
		file, header, err := request.FormFile("file")
		if err != nil {
			http.Error(response, `{}`, http.StatusBadRequest)
			return
		}
		_ = file.Close()
		_ = json.NewEncoder(response).
			Encode(map[string]any{"name": header.Filename,
				"field": request.FormValue("x"), "size": header.Size})
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

// newRTEBrowser starts the Chrome these tests drive, at the path
// harness.ChromePath finds. With no Chrome that fails the test unless
// RASTRILLO_BROWSER_OPTIONAL is set, so a machine that loses its browser
// cannot report a green run that exercised nothing.
//
// harness.New is not used: its watchers fail the test on any console.error
// or 5xx, and these tests provoke both on purpose (the /upload x=fail
// endpoint answers 500, and mountAll logs a console.error for a bad mount).
func newRTEBrowser(t *testing.T) context.Context {
	t.Helper()
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(harness.ChromePath(t)))
	// On a Mac, Linux's editing behaviour: Blink's Mac behaviour leaves
	// Home, End, the arrows and Backspace doing nothing when they arrive
	// over the protocol, and the gate runs on Linux.
	if runtime.GOOS == "darwin" {
		opts = append(opts, chromedp.Flag("blink-settings",
			"editingBehaviorType=2"))
	}
	// Three attempts, each torn down before the next: a Chrome that never
	// started asserted nothing, so one slow boot should not fail the run.
	for attempt := 1; ; attempt++ {
		allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
			opts...)
		ctx, cancelCtx := chromedp.NewContext(allocCtx)
		err := chromedp.Do(ctx)
		if err == nil {
			t.Cleanup(func() { cancelCtx(); cancelAlloc() })
			return ctx
		}
		cancelCtx()
		cancelAlloc()
		if attempt < 3 {
			t.Logf("chrome did not start on attempt %d of 3, asking again: %v",
				attempt, err)
			continue
		}
		t.Fatalf("chrome would not start: %v", err)
	}
}

// rtePage drives one loaded test page.
type rtePage struct {
	t   *testing.T
	ctx context.Context
	// mod is the modifier ProseMirror reads as "Mod": Meta on a Mac, Ctrl
	// everywhere else, decided by the page from navigator.platform.
	mod chromedp.Modifier
	// sawMenuOpen records that an expectMenu has PASSED since the last
	// closed-check. It is not a live read of whether the menu is open —
	// nothing but expectMenuClosed clears it, so a pick, a dismiss or a blur
	// closes the menu behind its back. expectMenuClosed is its only reader and
	// says there what it is for.
	sawMenuOpen bool
	// sawBoxOpen is the same kind of record for the revealing app's
	// <details>, read only by expectBoxShut.
	sawBoxOpen bool
}

// openTestPage loads testdata/page.html with query and waits for its module
// to have mounted every editor.
func openTestPage(t *testing.T, ctx context.Context, base,
	query string) *rtePage {
	t.Helper()
	page := &rtePage{t: t, ctx: ctx}
	var mod string
	err := chromedp.Do(ctx,
		chromedp.Navigate(base+"/testdata/page.html"+query),
		chromedp.WaitVisible(chromedp.CSS(`body[data-ready]`)),
		harness.Into(&mod, chromedp.Evaluate[string](`window.__mod`)),
		// From the first frame, so a click or typed text before the first
		// key is waited for too.
		chromedp.Evaluate[chromedp.Void](watchSelection),
	)
	if err != nil {
		loadErr, _ := chromedp.Run(ctx,
			chromedp.Evaluate[string](`window.__loadError || ""`))
		t.Fatalf("test page did not load: %v (page error: %q)", err, loadErr)
	}
	page.mod = chromedp.ModifierCtrl
	if mod == "meta" {
		page.mod = chromedp.ModifierMeta
	}
	return page
}

// do runs actions and fails the test outright when the browser refuses one:
// every later step depends on the input having arrived.
func (page *rtePage) do(what string,
	actions ...chromedp.Action[chromedp.Void]) {
	page.t.Helper()
	if err := chromedp.Do(page.ctx, actions...); err != nil {
		page.t.Fatalf("%s: %v", what, err)
	}
}

// eval decodes the script's result into out with encoding/json, as chromedp
// v0.14's Evaluate did: a JavaScript null leaves out at its zero value, where
// v0.21's Evaluate[T] refuses one for a type that cannot be nil.
func (page *rtePage) eval(js string, out any) {
	page.t.Helper()
	var raw []byte
	page.do("evaluate "+js, harness.Into(&raw, chromedp.Evaluate[[]byte](js)))
	if raw == nil {
		page.t.Fatalf("evaluate %s: the script returned undefined", js)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		page.t.Fatalf("evaluate %s: decoding %s: %v", js, raw, err)
	}
}

// send is a step that sends one protocol command with no result, for the
// commands chromedp has no action of its own for.
func send[P any](
	command cdp.Command[P, cdp.Empty], params P,
) chromedp.Action[chromedp.Void] {
	return chromedp.Func(
		func(ctx context.Context, target *chromedp.Target) error {
			_, err := cdp.Call(ctx, target, command, params)
			return err
		})
}

func (page *rtePage) typeText(text string) {
	page.t.Helper()
	// Typing moves the caret, and the key after it must not act before
	// ProseMirror has read where.
	page.do("type "+text, chromedp.Evaluate[chromedp.Void](watchSelection),
		send(input.InsertText, input.InsertTextParams{Text: text}))
	page.awaitSelection("typing " + text)
}

func (page *rtePage) key(key string, mods ...chromedp.Modifier) {
	page.t.Helper()
	var modifiers chromedp.Modifier
	for _, modifier := range mods {
		modifiers |= modifier
	}
	press := func(ctx context.Context, target *chromedp.Target) error {
		for _, char := range key {
			for _, ev := range pressOf(char, modifiers) {
				_, err := cdp.Call(ctx, target, input.DispatchKeyEvent, *ev)
				if err != nil {
					return err
				}
			}
		}
		return nil
	}
	page.do(fmt.Sprintf("key %q", key),
		chromedp.Evaluate[chromedp.Void](watchSelection), chromedp.Func(press))
	// A key ProseMirror does not handle (an arrow, Home, End, Shift with any
	// of them) moves the BROWSER's selection, and ProseMirror reads that from
	// the selectionchange event, which the browser queues as a task. Its
	// keydown handler does call domObserver.forceFlush(), but that only
	// flushes DOM mutations already scheduled, never a pending
	// selectionchange. So a Mod-k, Enter or toolbar click sent straight after
	// a Shift-Arrow acts on the OLD selection: TestEditorAtomsUI linked the
	// wrong words and TestEditorUI bulleted one line instead of two. A person
	// is never faster than a task, so waiting for it models nothing a person
	// cannot do. It used to be a 40ms pause, which a loaded machine outran
	// often enough to fail one assertion or another on about every other run.
	page.awaitSelection(fmt.Sprintf("key %q", key))
}

// awaitSelection waits until ProseMirror has heard about the selection the
// browser now holds.
func (page *rtePage) awaitSelection(after string) {
	page.t.Helper()
	var delivered bool
	page.do("wait for the selection after "+after,
		harness.Into(&delivered, chromedp.Evaluate[bool](selectionDelivered,
			chromedp.EvalAwaitPromise)))
	if !delivered {
		page.t.Fatalf("%s: the browser moved the selection and never "+
			"delivered its selectionchange", after)
	}
}

// watchSelection installs, once per page, a selectionchange listener that
// records the selection each delivered event saw. ProseMirror registered its
// own listener when the editor mounted, and listeners run in the order they
// were added, so whatever this one recorded, ProseMirror has already read.
// The first install takes the selection as it stands, which is the one the
// last wait (or the page load) left ProseMirror holding. Each later call
// marks the start of an action (__selMark), so selectionDelivered can tell
// an event this action caused from one before it.
const watchSelection = `(() => {
	// Every call marks where this action begins: a re-rendered node only
	// counts as delivered for an event that came after the mark.
	if (window.__selWatch) { window.__selMark = window.__selN; return true; }
	const now = () => {
        const s = getSelection();
        return [s.anchorNode, s.anchorOffset, s.focusNode, s.focusOffset];
    };
	window.__selWatch = now;
	window.__selSeen = now();
	window.__selN = 0;
	window.__selMark = 0;
	document.addEventListener("selectionchange", () => {
        window.__selSeen = now();
        window.__selN++;
    });
	return true;
})()`

// selectionDelivered resolves true once the selection the page holds is the
// one the last delivered selectionchange saw: ProseMirror is no longer behind
// the browser. A key that moved nothing is delivered already. Its own listener
// was added after watchSelection's, so it runs after the record is taken; a
// poll would do too, but chromedp polls on animation frames, which a headless
// page throttles, and that took a two-test run from 100s to 260s. False after
// ten seconds, so a lost event fails as itself rather than as a hang.
const selectionDelivered = `new Promise((resolve) => {
	if (!window.__selWatch) return resolve(true);
	const delivered = () => {
		const a = window.__selWatch(), b = window.__selSeen;
		// Only an editor's selection is ProseMirror's business. One that has
		// left for a field, a button or nowhere (Escape out of a popover) need
		// not deliver a document selectionchange at all, and did not.
		const at = a[0] && (a[0].nodeType === 1 ? a[0] : a[0].parentElement);
		if (!at || !at.isConnected || !at.closest(".ProseMirror")) return true;
		if (a.every((x, i) => x === b[i])) return true;
		// An event has arrived since this action began, and ProseMirror then
		// re-rendered the node it saw, in a task of its own. The browser moved
		// the selection with the node and fires no event for that, so waiting
		// for one would never end; the editor read the selection before it
		// redrew. Only SINCE the action: a node re-rendered before it is not
		// news about this action's selection.
		return window.__selN > window.__selMark && !!b[0] && !b[0].isConnected;
	};
	const done = () => resolve(true);
	if (delivered()) return done();
	const on = () => {
		if (!delivered()) return;
		document.removeEventListener("selectionchange", on);
		done();
	};
	document.addEventListener("selectionchange", on);
	setTimeout(() => resolve(false), 10000);
})`

// pressOf is one key press the way a keyboard delivers it: a keyDown that
// CARRIES its text, then a keyUp. chromedp's own KeyEvent sends the text as a
// separate char event instead, which a browser delivers even when the keydown
// was handled — so Enter, which ProseMirror handles on keydown, broke the line
// twice. A keyDown with text is suppressed with its keydown, as a real one is.
// With Ctrl or Meta held a key types nothing, so it carries no text at all.
func pressOf(char rune,
	modifiers chromedp.Modifier) []*input.DispatchKeyEventParams {
	var down, up *input.DispatchKeyEventParams
	var text string
	for _, ev := range kb.Encode(char) {
		switch ev.Type {
		case kb.KeyDown:
			down = ev
		case kb.KeyUp:
			up = ev
		case kb.KeyChar:
			text = ev.Text
		}
	}
	down.Modifiers |= int64(modifiers)
	up.Modifiers |= int64(modifiers)
	if modifiers&(chromedp.ModifierCtrl|chromedp.ModifierMeta) == 0 &&
		text != "" {
		down.Text = text
		down.UnmodifiedText = text
	}
	if modifiers&chromedp.ModifierMeta != 0 {
		down.Commands = macEditCommands(char,
			modifiers&chromedp.ModifierShift != 0)
	}
	return []*input.DispatchKeyEventParams{down, up}
}

// macEditCommands names the editing command macOS runs for Cmd plus r. On a
// Mac those shortcuts belong to the app's menu, not to the page, so a key
// event sent over the protocol arrives with nothing to do: Cmd-A in a plain
// input types "a" and Cmd-End stays put. Chrome runs a command carried this
// way as the key's default action, so a keydown ProseMirror handles (Mod-a)
// still prevents it. The message editor's tests carry the same table
// (internal/instance/ui_editor_input_test.go); a fix to one belongs in both.
func macEditCommands(char rune, shift bool) []string {
	var cmd string
	switch string(char) {
	case "a":
		return []string{"selectAll"}
	case kb.Home:
		cmd = "moveToBeginningOfDocument"
	case kb.End:
		cmd = "moveToEndOfDocument"
	default:
		return nil
	}
	if shift {
		cmd += "AndModifySelection"
	}
	return []string{cmd}
}

// nativeUndo runs the browser's own Undo editing command, which is what Undo in
// a menu does, rather than a key ProseMirror binds. Chrome announces it as a
// beforeinput of historyUndo, and that is how the view answers it from its
// own history. document.execCommand("undo") would not do: a script's
// execCommand fires no beforeinput at all.
func (page *rtePage) nativeUndo() {
	page.t.Helper()
	page.do("native undo",
		send(input.DispatchKeyEvent, input.DispatchKeyEventParams{
			Type: kb.KeyRawDown, Key: "Unidentified",
			Commands: []string{"undo"},
		}),
		send(input.DispatchKeyEvent, input.DispatchKeyEventParams{
			Type: kb.KeyUp, Key: "Unidentified",
		}))
}

// modKey presses Mod plus k, with Shift when asked.
func (page *rtePage) modKey(key string, shift bool) {
	page.t.Helper()
	if shift {
		page.key(key, page.mod, chromedp.ModifierShift)
		return
	}
	page.key(key, page.mod)
}

func (page *rtePage) click(sel string) {
	page.t.Helper()
	page.do("click "+sel, chromedp.Click(chromedp.CSS(sel)))
}

func (page *rtePage) value(id string) string {
	page.t.Helper()
	var value string
	page.eval(fmt.Sprintf(`document.getElementById(%q).value`, id), &value)
	return value
}

// waitValue polls a field until it holds want, for up to two seconds.
// ProseMirror reads typed text back from DOM mutations, which settle a task
// after the input event rather than inside it.
func (page *rtePage) waitValue(id, want string) string {
	page.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := page.value(id)
		if got == want || time.Now().After(deadline) {
			return got
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// expectValue is waitValue with an Errorf on a miss, and reports whether it
// matched so a step can stop before building on a wrong state.
func (page *rtePage) expectValue(step, id, want string) bool {
	page.t.Helper()
	if got := page.waitValue(id, want); got != want {
		page.t.Errorf("%s: #%s holds %q, want %q", step, id, got, want)
		return false
	}
	return true
}

func (page *rtePage) count(name string) int {
	page.t.Helper()
	var count int
	page.eval(fmt.Sprintf(`window.__events[%q] || 0`, name), &count)
	return count
}

// jsString quotes s as a JavaScript string literal.
func jsString(text string) string {
	encoded, _ := json.Marshal(text)
	return string(encoded)
}

// attrs reads a set of attribute questions about one element at once.
func (page *rtePage) attrs(sel string, names ...string) map[string]*string {
	page.t.Helper()
	var out map[string]*string
	js := fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		const out = {};
		for (const n of %s) out[n] = el?.getAttribute(n) ?? null;
		return out;
	})()`, jsString(sel), mustJSON(names))
	page.eval(js, &out)
	return out
}

func mustJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func attr(attrs map[string]*string, name string) string {
	if value := attrs[name]; value != nil {
		return *value
	}
	return "<absent>"
}

// sleep pauses for longer than the page's history delay, so the next input
// starts a new undo step.
func (page *rtePage) sleep(duration time.Duration) {
	page.do("pause", chromedp.Sleep(duration))
}

// ---- drags ------------------------------------------------------------------
//
// Every drag here is REAL browser input, answered in 7.0's spike (2026-09-14)
// in both browser shapes this package can find — Chromium 151 under chromedp's
// --headless and Playwright's chrome-headless-shell 151:
//
//  1. Input.dispatchDragEvent with DragData.Files of real paths delivers File
//     objects in order, typed from their extension (a.png → image/png, b.txt
//     → text/plain) with their real size, and "Files" is in
//     dataTransfer.types from dragenter on.
//  2. DragData.Items of text/html, text/uri-list and text/plain each read back
//     through getData.
//  3. With Input.setInterceptDrags on, a mouse press on a draggable atom and a
//     few moves start ProseMirror's own dragstart (view.dragging is set, and
//     the intercepted items carry its text/html with data-pm-slice). Sending
//     the intercepted data back as dragEnter/dragOver/drop moves the atom and
//     clears view.dragging. Under interception no dragend ever fires, so a
//     driver always finishes with a drop (or a dragCancel).
//  4. A PNG dropped outside every editor with no guard does NOT navigate a
//     headless tab. So a stray drop is fenced on what the guard does — the
//     dragover reaching the window already refused — with the page's own
//     __alive token kept as a second check.

// dragOnce sends one drag event type after another at (x, y), all carrying
// data.
func (page *rtePage) dragOnce(what string, clientX, clientY float64,
	data *input.DragData, types ...input.DispatchDragEventType) {
	page.t.Helper()
	drag := func(ctx context.Context, target *chromedp.Target) error {
		for _, ty := range types {
			_, err := cdp.Call(ctx, target, input.DispatchDragEvent,
				input.DispatchDragEventParams{Type: ty, X: clientX, Y: clientY,
					Data: data})
			if err != nil {
				return fmt.Errorf("%s: %w", ty, err)
			}
		}
		return nil
	}
	page.do(what, chromedp.Func(drag))
}

// Chrome needs two moves before the drop target sees dragover.
var dragPath = []input.DispatchDragEventType{
	input.DispatchDragEventTypeDragEnter,
	input.DispatchDragEventTypeDragOver,
	input.DispatchDragEventTypeDragOver,
	input.DispatchDragEventTypeDrop,
}

// dropFiles drags files from outside the page to (x, y) and lets go.
func (page *rtePage) dropFiles(clientX, clientY float64, paths ...string) {
	page.t.Helper()
	page.dragOnce(fmt.Sprintf("drop %v", paths), clientX, clientY,
		&input.DragData{Files: paths, DragOperationsMask: 1},
		dragPath...)
}

// dropItems drags data (mime type → content) from outside the page to (x, y)
// and lets go.
func (page *rtePage) dropItems(clientX, clientY float64,
	items map[string]string) {
	page.t.Helper()
	page.dragOnce("drop items", clientX, clientY, dragItems(items), dragPath...)
}

func dragItems(items map[string]string) *input.DragData {
	types := make([]string, 0, len(items))
	for mime := range items {
		types = append(types, mime)
	}
	sort.Strings(types)
	data := &input.DragData{DragOperationsMask: 1}
	for _, mime := range types {
		data.Items = append(data.Items, &input.DragDataItem{MimeType: mime,
			Data: items[mime]})
	}
	return data
}

// hoverFiles drags files over (x, y) without letting go, so what the page
// draws mid-drag can be read. cancelDrag ends it.
func (page *rtePage) hoverFiles(clientX, clientY float64, paths ...string) {
	page.t.Helper()
	page.dragOnce("hover files", clientX, clientY, &input.DragData{Files: paths,
		DragOperationsMask: 1}, dragPath[:3]...)
}

// Input's dragCancel on its own dispatches no DOM event at all in headless
// Chrome (checked 2026-09-14: no dragleave, and the next dragEnter is not
// delivered either, as if the drag were still on). What a person cancelling
// with Escape gives the page is a dragleave from where the drag was, so the
// drag is first moved off to the page's corner, outside the form, and then
// cancelled.
func (page *rtePage) cancelDrag() {
	page.t.Helper()
	page.dragOnce("move the drag off", 1, 1,
		&input.DragData{DragOperationsMask: 1},
		input.DispatchDragEventTypeDragOver)
	page.dragOnce("cancel the drag", 1, 1, &input.DragData{},
		input.DispatchDragEventTypeDragCancel)
}

// dragElement presses on sel's centre and moves the mouse until the browser
// starts a drag, then lets the drag go at (x, y), as a person dragging it
// there does. Interception is on only for the drag: it hands the drag's data
// to the test instead of the operating system.
func (page *rtePage) dragElement(sel string, clientX, clientY float64) {
	page.t.Helper()
	from := page.rectOf(sel)
	cx, cy := from.X+from.W/2, from.Y+from.H/2
	steps := []chromedp.Action[chromedp.Void]{
		interceptDrags(true),
		send(input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type: chromedp.MousePressed, X: cx, Y: cy,
			Button: input.MouseButtonLeft, Buttons: 1, ClickCount: 1,
		}),
	}
	for index := 1; index <= 5; index++ {
		steps = append(steps,
			send(input.DispatchMouseEvent, input.DispatchMouseEventParams{
				Type: chromedp.MouseMoved, X: cx, Y: cy + float64(index)*8,
				Button: input.MouseButtonLeft, Buttons: 1,
			}))
	}
	ctx, cancel := context.WithTimeout(page.ctx, 5*time.Second)
	defer cancel()
	drag, err := chromedp.Run(ctx, chromedp.WaitEvent(
		input.DragIntercepted, nil, chromedp.Steps(steps...)))
	if err != nil {
		page.do("release", releaseMouse(cx, cy), interceptDrags(false))
		page.t.Fatalf("starting the drag of %s: %v", sel, err)
	}
	page.dragOnce("let go of "+sel, clientX, clientY, drag.Data, dragPath...)
	page.do("release the mouse", releaseMouse(clientX, clientY),
		interceptDrags(false))
}

func interceptDrags(enabled bool) chromedp.Action[chromedp.Void] {
	return send(input.SetInterceptDrags,
		input.SetInterceptDragsParams{Enabled: enabled})
}

func releaseMouse(clientX, clientY float64) chromedp.Action[chromedp.Void] {
	return send(input.DispatchMouseEvent, input.DispatchMouseEventParams{
		Type: chromedp.MouseReleased, X: clientX, Y: clientY,
		Button: input.MouseButtonLeft,
	})
}

// rect is an element's box in viewport coordinates.
type rect struct{ X, Y, W, H float64 }

func (box rect) bottom() float64 { return box.Y + box.H }

// rectOf is the box of the one element matching sel. It fails on none, on
// several, and on a box with no size, since a drag aimed at any of those
// lands somewhere nobody meant.
func (page *rtePage) rectOf(sel string) rect {
	page.t.Helper()
	var box struct {
		N          int
		X, Y, W, H float64
	}
	page.eval(`(() => {
		const all = document.querySelectorAll(`+jsString(sel)+`);
		const b = all[0]?.getBoundingClientRect() ?? new DOMRect();
		return {N: all.length, X: b.x, Y: b.y, W: b.width, H: b.height};
	})()`, &box)
	if box.N != 1 || box.W == 0 || box.H == 0 {
		page.t.Fatalf("%s: %d elements, the first %vx%v; want exactly one "+
			"with a size", sel, box.N, box.W, box.H)
	}
	return rect{box.X, box.Y, box.W, box.H}
}

// lineRect is the box of the element matching sel whose text is text. It
// fails when there is none, or its box has no size.
func (page *rtePage) lineRect(sel, text string) rect {
	page.t.Helper()
	var box struct {
		Found      bool
		X, Y, W, H float64
	}
	page.eval(`(() => {
        const all = document.querySelectorAll(`+jsString(sel)+`);
        const el = [...all].find(e => e.textContent === `+jsString(text)+`);
		if (!el) return {Found: false};
		const b = el.getBoundingClientRect();
		return {Found: true, X: b.x, Y: b.y, W: b.width, H: b.height};
	})()`, &box)
	if !box.Found || box.W == 0 || box.H == 0 {
		page.t.Fatalf("no %s holding %q with a size (found %v, %vx%v)", sel,
			text, box.Found, box.W, box.H)
	}
	return rect{box.X, box.Y, box.W, box.H}
}

// textPoint is the viewport point just after offset characters of text
// inside the element matching sel, halfway down the line.
func (page *rtePage) textPoint(sel, text string, offset int) (clientX,
	clientY float64) {
	page.t.Helper()
	var at struct{ X, Y float64 }
	page.eval(`(() => {
		const root = document.querySelector(`+jsString(sel)+`);
		const walk = root ?
			document.createTreeWalker(root, NodeFilter.SHOW_TEXT) : null;
		for (let t = walk && walk.nextNode(); t; t = walk.nextNode()) {
			const i = t.nodeValue.indexOf(`+jsString(text)+`);
			if (i < 0) continue;
			const r = document.createRange();
			r.setStart(t, i); r.setEnd(t, i + `+fmt.Sprint(offset)+`);
			const b = r.getBoundingClientRect();
			return {X: b.right, Y: b.y + b.height / 2};
		}
		return {X: -1, Y: -1};
	})()`, &at)
	if at.X < 0 {
		page.t.Fatalf("no %q inside %s", text, sel)
	}
	return at.X, at.Y
}
