//go:build browser

package rte

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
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
// These tests do not call t.Parallel and take no browser slot: like
// internal/figh's parity test they run one Chrome at a time in this package,
// which is what .amadan/lib/browser-packages counts on.

// serveTestPage serves the package's files at the paths the page imports them
// from: static/ at /static/, styles/ at /styles/, testdata/ at /testdata/. The
// layout matches the directory tree, so a relative import in testdata/ reads
// the same on disk and over HTTP.
func serveTestPage(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(Files()))))
	mux.Handle("/styles/", http.StripPrefix("/styles/", http.FileServer(http.FS(Styles()))))
	mux.Handle("/testdata/", http.StripPrefix("/testdata/", http.FileServer(http.Dir("testdata"))))
	// A stand-in upload endpoint for rte-upload.js's postFile: it reads the
	// multipart form and says what arrived, or answers 500 when asked to.
	mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, `{}`, http.StatusBadRequest)
			return
		}
		if r.FormValue("x") == "fail" {
			http.Error(w, `{}`, http.StatusInternalServerError)
			return
		}
		f, h, err := r.FormFile("file")
		if err != nil {
			http.Error(w, `{}`, http.StatusBadRequest)
			return
		}
		_ = f.Close()
		_ = json.NewEncoder(w).Encode(map[string]any{"name": h.Filename, "field": r.FormValue("x"), "size": h.Size})
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

// newRTEBrowser mirrors internal/figh's newParityBrowser: find a CDP browser,
// skip rather than fail when there isn't one — unless
// TITO_TEST_REQUIRE_BROWSER says a skip would be a false green.
func newRTEBrowser(t *testing.T) context.Context {
	t.Helper()
	if testing.Short() {
		t.Skip("-short: skipping browser tests")
	}
	opts := chromedp.DefaultExecAllocatorOptions[:]
	if p := rteBrowserPath(); p != "" {
		opts = append(opts, chromedp.ExecPath(p))
	}
	// On a Mac, Linux's editing behaviour: Blink's Mac behaviour leaves
	// Home, End, the arrows and Backspace doing nothing when they arrive
	// over the protocol, and the gate runs on Linux. The reasoning is at
	// blinkSettings in internal/instance/ui_test.go; a fix to one belongs
	// in both.
	if runtime.GOOS == "darwin" {
		opts = append(opts, chromedp.Flag("blink-settings", "editingBehaviorType=2"))
	}
	// A minute to print the DevTools URL: on a 2-core runner Chrome starts
	// slowly, and a slow boot is not a broken one.
	opts = append(opts, chromedp.WSURLReadTimeout(60*time.Second))
	// Three attempts, each torn down before the next — a deliberate copy of
	// browserLaunchAttempts in internal/instance/ui_test.go, since a test
	// helper cannot cross packages without becoming non-test code. A Chrome
	// that never started asserted nothing, so failing on it teaches nothing.
	for attempt := 1; ; attempt++ {
		allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
		ctx, cancelCtx := chromedp.NewContext(allocCtx)
		err := chromedp.Run(ctx)
		if err == nil {
			t.Cleanup(func() { cancelCtx(); cancelAlloc() })
			return ctx
		}
		cancelCtx()
		cancelAlloc()
		if attempt < 3 {
			t.Logf("chrome did not start on attempt %d of 3, asking again: %v", attempt, err)
			continue
		}
		if os.Getenv("TITO_TEST_REQUIRE_BROWSER") != "" {
			t.Fatalf("TITO_TEST_REQUIRE_BROWSER is set, so the editor's browser tests may "+
				"not quietly skip: Chrome would not start: %v", err)
		}
		t.Skipf("no usable Chrome for browser tests: %v", err)
	}
}

func rteBrowserPath() string {
	if p := os.Getenv("TITO_TEST_BROWSER"); p != "" {
		return p
	}
	for _, p := range []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	} {
		if _, err := os.Stat(p); err == nil {
			return ""
		}
	}
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser", "headless-shell"} {
		if _, err := exec.LookPath(name); err == nil {
			return ""
		}
	}
	home, _ := os.UserHomeDir()
	var candidates []string
	for _, pattern := range []string{
		filepath.Join(home, "Library/Caches/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-mac-*/chrome-headless-shell"),
		filepath.Join(home, "Library/Caches/ms-playwright/chromium-*/chrome-mac-*/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"),
		filepath.Join(home, ".cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux*/chrome-headless-shell"),
		filepath.Join(home, ".cache/ms-playwright/chromium-*/chrome-linux/chrome"),
	} {
		if m, _ := filepath.Glob(pattern); len(m) > 0 {
			sort.Strings(m)
			candidates = append(candidates, m[len(m)-1])
		}
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// rtePage drives one loaded test page.
type rtePage struct {
	t   *testing.T
	ctx context.Context
	// mod is the modifier ProseMirror reads as "Mod": Meta on a Mac, Ctrl
	// everywhere else, decided by the page from navigator.platform.
	mod input.Modifier
	// intercepted receives Input.dragIntercepted's data once dragElement has
	// listened for it.
	intercepted chan *input.DragData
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
func openTestPage(t *testing.T, ctx context.Context, base, query string) *rtePage {
	t.Helper()
	p := &rtePage{t: t, ctx: ctx}
	var mod string
	err := chromedp.Run(ctx,
		chromedp.Navigate(base+"/testdata/page.html"+query),
		chromedp.WaitVisible(`body[data-ready]`, chromedp.ByQuery),
		chromedp.Evaluate(`window.__mod`, &mod),
		// From the first frame, so a click or typed text before the first
		// key is waited for too.
		chromedp.Evaluate(watchSelection, nil),
	)
	if err != nil {
		var loadErr string
		_ = chromedp.Run(ctx, chromedp.Evaluate(`window.__loadError || ""`, &loadErr))
		t.Fatalf("test page did not load: %v (page error: %q)", err, loadErr)
	}
	p.mod = input.ModifierCtrl
	if mod == "meta" {
		p.mod = input.ModifierMeta
	}
	return p
}

// do runs actions and fails the test outright when the browser refuses one:
// every later step depends on the input having arrived.
func (p *rtePage) do(what string, actions ...chromedp.Action) {
	p.t.Helper()
	if err := chromedp.Run(p.ctx, actions...); err != nil {
		p.t.Fatalf("%s: %v", what, err)
	}
}

func (p *rtePage) eval(js string, out any) {
	p.t.Helper()
	p.do("evaluate "+js, chromedp.Evaluate(js, out))
}

func (p *rtePage) typeText(s string) {
	p.t.Helper()
	// Typing moves the caret, and the key after it must not act before
	// ProseMirror has read where.
	p.do("type "+s, chromedp.Evaluate(watchSelection, nil), chromedp.ActionFunc(func(ctx context.Context) error {
		return input.InsertText(s).Do(ctx)
	}))
	p.awaitSelection("typing " + s)
}

func (p *rtePage) key(k string, mods ...input.Modifier) {
	p.t.Helper()
	var m input.Modifier
	for _, x := range mods {
		m |= x
	}
	p.do(fmt.Sprintf("key %q", k), chromedp.Evaluate(watchSelection, nil), chromedp.ActionFunc(func(ctx context.Context) error {
		for _, r := range k {
			for _, ev := range pressOf(r, m) {
				if err := ev.Do(ctx); err != nil {
					return err
				}
			}
		}
		return nil
	}))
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
	p.awaitSelection(fmt.Sprintf("key %q", k))
}

// awaitSelection waits until ProseMirror has heard about the selection the
// browser now holds.
func (p *rtePage) awaitSelection(after string) {
	p.t.Helper()
	var delivered bool
	p.do("wait for the selection after "+after, chromedp.Evaluate(selectionDelivered, &delivered,
		func(ep *cdpruntime.EvaluateParams) *cdpruntime.EvaluateParams { return ep.WithAwaitPromise(true) }))
	if !delivered {
		p.t.Fatalf("%s: the browser moved the selection and never delivered its selectionchange", after)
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
	const now = () => { const s = getSelection(); return [s.anchorNode, s.anchorOffset, s.focusNode, s.focusOffset]; };
	window.__selWatch = now;
	window.__selSeen = now();
	window.__selN = 0;
	window.__selMark = 0;
	document.addEventListener("selectionchange", () => { window.__selSeen = now(); window.__selN++; });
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
func pressOf(r rune, m input.Modifier) []*input.DispatchKeyEventParams {
	var down, up *input.DispatchKeyEventParams
	var text string
	for _, ev := range kb.Encode(r) {
		switch ev.Type {
		case input.KeyDown:
			down = ev
		case input.KeyUp:
			up = ev
		case input.KeyChar:
			text = ev.Text
		}
	}
	down.Modifiers |= m
	up.Modifiers |= m
	if m&(input.ModifierCtrl|input.ModifierMeta) == 0 && text != "" {
		down.Text = text
		down.UnmodifiedText = text
	}
	if m&input.ModifierMeta != 0 {
		down.Commands = macEditCommands(r, m&input.ModifierShift != 0)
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
func macEditCommands(r rune, shift bool) []string {
	var cmd string
	switch string(r) {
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
func (p *rtePage) nativeUndo() {
	p.t.Helper()
	p.do("native undo", chromedp.ActionFunc(func(ctx context.Context) error {
		down := input.DispatchKeyEvent(input.KeyRawDown).WithKey("Unidentified").WithCommands([]string{"undo"})
		if err := down.Do(ctx); err != nil {
			return err
		}
		return input.DispatchKeyEvent(input.KeyUp).WithKey("Unidentified").Do(ctx)
	}))
}

// modKey presses Mod plus k, with Shift when asked.
func (p *rtePage) modKey(k string, shift bool) {
	p.t.Helper()
	if shift {
		p.key(k, p.mod, input.ModifierShift)
		return
	}
	p.key(k, p.mod)
}

func (p *rtePage) click(sel string) {
	p.t.Helper()
	p.do("click "+sel, chromedp.Click(sel, chromedp.ByQuery))
}

func (p *rtePage) value(id string) string {
	p.t.Helper()
	var v string
	p.eval(fmt.Sprintf(`document.getElementById(%q).value`, id), &v)
	return v
}

// waitValue polls a field until it holds want, for up to two seconds.
// ProseMirror reads typed text back from DOM mutations, which settle a task
// after the input event rather than inside it.
func (p *rtePage) waitValue(id, want string) string {
	p.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := p.value(id)
		if got == want || time.Now().After(deadline) {
			return got
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// expectValue is waitValue with an Errorf on a miss, and reports whether it
// matched so a step can stop before building on a wrong state.
func (p *rtePage) expectValue(step, id, want string) bool {
	p.t.Helper()
	if got := p.waitValue(id, want); got != want {
		p.t.Errorf("%s: #%s holds %q, want %q", step, id, got, want)
		return false
	}
	return true
}

func (p *rtePage) count(name string) int {
	p.t.Helper()
	var n int
	p.eval(fmt.Sprintf(`window.__events[%q] || 0`, name), &n)
	return n
}

// jsString quotes s as a JavaScript string literal.
func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// attrs reads a set of attribute questions about one element at once.
func (p *rtePage) attrs(sel string, names ...string) map[string]*string {
	p.t.Helper()
	var out map[string]*string
	js := fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		const out = {};
		for (const n of %s) out[n] = el && el.hasAttribute(n) ? el.getAttribute(n) : null;
		return out;
	})()`, jsString(sel), mustJSON(names))
	p.eval(js, &out)
	return out
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func attr(m map[string]*string, name string) string {
	if v := m[name]; v != nil {
		return *v
	}
	return "<absent>"
}

// sleep pauses for longer than the page's history delay, so the next input
// starts a new undo step.
func (p *rtePage) sleep(d time.Duration) {
	p.do("pause", chromedp.Sleep(d))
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
func (p *rtePage) dragOnce(what string, x, y float64, data *input.DragData, types ...input.DispatchDragEventType) {
	p.t.Helper()
	p.do(what, chromedp.ActionFunc(func(ctx context.Context) error {
		for _, ty := range types {
			if err := input.DispatchDragEvent(ty, x, y, data).Do(ctx); err != nil {
				return fmt.Errorf("%s: %w", ty, err)
			}
		}
		return nil
	}))
}

// dropFiles drags files from outside the page to (x, y) and lets go.
func (p *rtePage) dropFiles(x, y float64, paths ...string) {
	p.t.Helper()
	p.dragOnce(fmt.Sprintf("drop %v", paths), x, y, &input.DragData{Files: paths, DragOperationsMask: 1},
		input.DragEnter, input.DragOver, input.DragOver, input.Drop)
}

// dropItems drags data (mime type → content) from outside the page to (x, y)
// and lets go.
func (p *rtePage) dropItems(x, y float64, items map[string]string) {
	p.t.Helper()
	p.dragOnce("drop items", x, y, dragItems(items), input.DragEnter, input.DragOver, input.DragOver, input.Drop)
}

func dragItems(items map[string]string) *input.DragData {
	types := make([]string, 0, len(items))
	for mime := range items {
		types = append(types, mime)
	}
	sort.Strings(types)
	data := &input.DragData{DragOperationsMask: 1}
	for _, mime := range types {
		data.Items = append(data.Items, &input.DragDataItem{MimeType: mime, Data: items[mime]})
	}
	return data
}

// hoverFiles drags files over (x, y) without letting go, so what the page
// draws mid-drag can be read. cancelDrag ends it.
func (p *rtePage) hoverFiles(x, y float64, paths ...string) {
	p.t.Helper()
	p.dragOnce("hover files", x, y, &input.DragData{Files: paths, DragOperationsMask: 1}, input.DragEnter, input.DragOver, input.DragOver)
}

// Input's dragCancel on its own dispatches no DOM event at all in headless
// Chrome (checked 2026-09-14: no dragleave, and the next dragEnter is not
// delivered either, as if the drag were still on). What a person cancelling
// with Escape gives the page is a dragleave from where the drag was, so the
// drag is first moved off to the page's corner, outside the form, and then
// cancelled.
func (p *rtePage) cancelDrag() {
	p.t.Helper()
	p.dragOnce("move the drag off", 1, 1, &input.DragData{DragOperationsMask: 1}, input.DragOver)
	p.dragOnce("cancel the drag", 1, 1, &input.DragData{}, input.DragCancel)
}

// dragElement presses on sel's centre and moves the mouse until the browser
// starts a drag, then lets the drag go at (x, y), as a person dragging it
// there does. Interception is on only for the drag: it hands the drag's data
// to the test instead of the operating system.
func (p *rtePage) dragElement(sel string, x, y float64) {
	p.t.Helper()
	from := p.rectOf(sel)
	if p.intercepted == nil {
		ch := make(chan *input.DragData, 4)
		p.intercepted = ch
		// The listener only hands the data over: calling back into the browser
		// from inside a listener deadlocks chromedp.
		chromedp.ListenTarget(p.ctx, func(ev any) {
			if e, ok := ev.(*input.EventDragIntercepted); ok {
				select {
				case ch <- e.Data:
				default:
				}
			}
		})
	}
	for len(p.intercepted) > 0 {
		<-p.intercepted
	}
	cx, cy := from.X+from.W/2, from.Y+from.H/2
	p.do("start dragging "+sel,
		input.SetInterceptDrags(true),
		input.DispatchMouseEvent(input.MousePressed, cx, cy).WithButton(input.Left).WithButtons(1).WithClickCount(1),
	)
	for i := 1; i <= 5; i++ {
		p.do("move while dragging "+sel, input.DispatchMouseEvent(input.MouseMoved, cx, cy+float64(i)*8).WithButton(input.Left).WithButtons(1))
	}
	var data *input.DragData
	select {
	case data = <-p.intercepted:
	case <-time.After(2 * time.Second):
		p.do("release", input.DispatchMouseEvent(input.MouseReleased, cx, cy).WithButton(input.Left), input.SetInterceptDrags(false))
		p.t.Fatalf("the drag of %s never started", sel)
	}
	p.dragOnce("let go of "+sel, x, y, data, input.DragEnter, input.DragOver, input.DragOver, input.Drop)
	p.do("release the mouse", input.DispatchMouseEvent(input.MouseReleased, x, y).WithButton(input.Left), input.SetInterceptDrags(false))
}

// rect is an element's box in viewport coordinates.
type rect struct{ X, Y, W, H float64 }

func (r rect) bottom() float64 { return r.Y + r.H }

// rectOf is the box of the one element matching sel. It fails on none, on
// several, and on a box with no size, since a drag aimed at any of those
// lands somewhere nobody meant.
func (p *rtePage) rectOf(sel string) rect {
	p.t.Helper()
	var r struct {
		N          int
		X, Y, W, H float64
	}
	p.eval(`(() => { const all = document.querySelectorAll(`+jsString(sel)+`);
		const b = all.length ? all[0].getBoundingClientRect() : {x: 0, y: 0, width: 0, height: 0};
		return {N: all.length, X: b.x, Y: b.y, W: b.width, H: b.height}; })()`, &r)
	if r.N != 1 || r.W == 0 || r.H == 0 {
		p.t.Fatalf("%s: %d elements, the first %vx%v; want exactly one with a size", sel, r.N, r.W, r.H)
	}
	return rect{r.X, r.Y, r.W, r.H}
}

// lineRect is the box of the element matching sel whose text is text. It
// fails when there is none, or its box has no size.
func (p *rtePage) lineRect(sel, text string) rect {
	p.t.Helper()
	var r struct {
		Found      bool
		X, Y, W, H float64
	}
	p.eval(`(() => { const el = [...document.querySelectorAll(`+jsString(sel)+`)].find((e) => e.textContent === `+jsString(text)+`);
		if (!el) return {Found: false};
		const b = el.getBoundingClientRect();
		return {Found: true, X: b.x, Y: b.y, W: b.width, H: b.height}; })()`, &r)
	if !r.Found || r.W == 0 || r.H == 0 {
		p.t.Fatalf("no %s holding %q with a size (found %v, %vx%v)", sel, text, r.Found, r.W, r.H)
	}
	return rect{r.X, r.Y, r.W, r.H}
}

// textPoint is the viewport point just after the first n characters of text
// inside the element matching sel, halfway down the line.
func (p *rtePage) textPoint(sel, text string, n int) (x, y float64) {
	p.t.Helper()
	var at struct{ X, Y float64 }
	p.eval(`(() => {
		const root = document.querySelector(`+jsString(sel)+`);
		const walk = root ? document.createTreeWalker(root, NodeFilter.SHOW_TEXT) : null;
		for (let t = walk && walk.nextNode(); t; t = walk.nextNode()) {
			const i = t.nodeValue.indexOf(`+jsString(text)+`);
			if (i < 0) continue;
			const r = document.createRange();
			r.setStart(t, i); r.setEnd(t, i + `+fmt.Sprint(n)+`);
			const b = r.getBoundingClientRect();
			return {X: b.right, Y: b.y + b.height / 2};
		}
		return {X: -1, Y: -1};
	})()`, &at)
	if at.X < 0 {
		p.t.Fatalf("no %q inside %s", text, sel)
	}
	return at.X, at.Y
}
