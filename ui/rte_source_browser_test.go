//go:build browser

package ui_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/rte"
)

func readDraft(rig *harness.Rig) (string, []string) {
	data := harness.Evaluate[[]string](rig, `(() => {
		const data = new FormData(document.querySelector("form"));
		return [data.get("body"), ...data.getAll("body.rte")];
	})()`)
	return data[0], data[1:]
}

func checkDraft(t *testing.T, rig *harness.Rig, want string, html bool) {
	t.Helper()
	got, marks := readDraft(rig)
	if got != want || html && (len(marks) != 1 || marks[0] != "1") ||
		!html && len(marks) > 0 {
		t.Fatalf("body = %q, marks = %q, want %q (HTML %v)",
			got, marks, want, html)
	}
}

func TestRTESourceSurvivesWithoutScript(t *testing.T) {
	const stored = "\n<p>A <em>note</em></p>\n" +
		`<div data-rst-atom="picture" data-ref="one">Sea</div>`
	rig, posts := (draftApp{body: stored}).open(t)
	rig.Run(scriptsOff(), chromedp.Navigate(rig.Origin+"/team/"),
		chromedp.WaitVisible(chromedp.CSS("#body")))
	checkDraft(t, rig, stored, true)
	rig.Run(chromedp.Click(chromedp.CSS("#save")),
		chromedp.WaitVisible(chromedp.CSS("#saved")))
	got := <-posts
	if strings.ReplaceAll(got.Body, "\r\n", "\n") != stored ||
		got.Format != "1" {
		t.Errorf("a save without script lost source: %+v", got)
	}
}

func TestRTESourceRequiresIntent(t *testing.T) {
	const words = "x<y and <b>literal</b>"
	app := draftApp{body: words, source: false}
	rig, posts := app.open(t)
	rig.Run(chromedp.Navigate(rig.Origin + "/team/"))
	rig.Screen("#body-editor", "plain draft before typing")
	checkDraft(t, rig, words, false)
	if got := harness.Evaluate[string](rig,
		`document.querySelector("#body-editor").textContent`); got != words {
		t.Errorf("the editor interpreted a plain draft as markup: %q", got)
	}
	rig.Run(chromedp.Click(chromedp.CSS("#body-editor")),
		press([]rune(kb.End)[0], 0), typeText("!"))
	const marked = "<p>x&lt;y and &lt;b&gt;literal&lt;/b&gt;!</p>"
	waitValue(t, rig, "body", marked)
	checkDraft(t, rig, marked, true)
	rig.Run(chromedp.Evaluate[chromedp.Void](
		`document.querySelector("form").reset()`),
		chromedp.Click(chromedp.CSS("#preview")))
	rig.Screen("#saved", "plain draft preview after reset")
	if got := <-posts; got != (draftPost{"/preview", words, ""}) {
		t.Errorf("reset changed the writer's format: %+v", got)
	}
}

func TestRTESourceMarkdownStaysUnmarked(t *testing.T) {
	const words = "\n**one**\n"
	app := draftApp{editor: rte.Field{Format: rte.Markdown}, body: words}
	rig, _ := app.open(t)
	rig.Run(chromedp.Navigate(rig.Origin + "/team/"))
	rig.Screen("#body-editor", "Markdown before editing")
	checkDraft(t, rig, words, false)
	rig.Run(chromedp.Click(chromedp.CSS("#body-editor")), typeText("two"))
	if _, marks := readDraft(rig); len(marks) != 0 {
		t.Errorf("Markdown posted HTML markers %q", marks)
	}
}

// Hold the real module request so the user can start writing in the
// textarea. The next keystroke must still go to the right place.
func TestRTESourceTypingWhileTheModuleLoads(t *testing.T) {
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	rig, _ := (draftApp{delay: release}).open(t)
	defer unblock()
	rig.Run(chromedp.Func(func(ctx context.Context,
		target *chromedp.Target) error {
		_, err := cdp.Call(ctx, target, page.Navigate,
			page.NavigateParams{URL: rig.Origin + "/team/"})
		return err
	}), chromedp.WaitVisible(chromedp.CSS("#body")),
		chromedp.Click(chromedp.CSS("#body")), typeText("one"),
		press('\r', 0), typeText("a<b"), press([]rune(kb.ArrowLeft)[0], 0))
	const words = "one\na<b"
	checkDraft(t, rig, words, false)
	unblock()
	rig.Screen("#body-editor", "the delayed editor")
	checkDraft(t, rig, words, false)
	rig.Run(typeText("!"))
	waitValue(t, rig, "body", "<p>one</p>\n<p>a&lt;!b</p>")
	checkDraft(t, rig, "<p>one</p>\n<p>a&lt;!b</p>", true)
}

func TestRTESourceRemountReadsTheCurrentControls(t *testing.T) {
	const original = "<p>First <b>draft</b></p>"
	rig, _ := (draftApp{body: original}).open(t)
	rig.Run(chromedp.Navigate(rig.Origin + "/team/"))
	rig.Screen("#body-editor", "before remount")
	checkDraft(t, rig, original, true)
	rig.Run(chromedp.Evaluate[chromedp.Void](`document
		.querySelector("#body-editor").rteEditor.destroy()`))
	checkDraft(t, rig, original, true)
	rig.Run(chromedp.Click(chromedp.CSS("#body")),
		press([]rune(kb.End)[0], 0), typeText("<p>New</p>"))
	ok := harness.Evaluate[bool](rig, `(async () => {
		const field = await import("/team/editor/rte-field.js");
		if (!field.mount) return false;
		field.mount();
		field.mount();
		return document.querySelectorAll("#body-editor").length === 1;
	})()`, chromedp.EvalAwaitPromise)
	if !ok {
		t.Fatal("remount did not leave exactly one editor")
	}
	rig.Screen("#body-editor", "after two mounts")
	checkDraft(t, rig, original+"<p>New</p>", true)
	if text := harness.Evaluate[string](rig, `document
		.querySelector("#body-editor").textContent`); text != "First draftNew" {
		t.Errorf("remount replaced the current draft: %q", text)
	}
}

func TestRTESourceHistoryRestoresCurrentTyping(t *testing.T) {
	rig, _ := (draftApp{body: "<p>First</p>"}).open(t)
	rig.Run(chromedp.Navigate(rig.Origin+"/team/"),
		chromedp.Click(chromedp.CSS("#body-editor")),
		press([]rune(kb.End)[0], 0), typeText(" edit"))
	waitValue(t, rig, "body", "<p>First edit</p>")
	rig.Run(chromedp.Click(chromedp.CSS("#preview")))
	rig.Screen("#saved", "preview before going back")
	draftHistory(t, rig, "back", "#body-editor")
	checkDraft(t, rig, "<p>First edit</p>", true)
	draftHistory(t, rig, "forward", "#saved")
	draftHistory(t, rig, "back", "#body-editor")
	checkDraft(t, rig, "<p>First edit</p>", true)

	// A browser can restore controls after pageshow. Reproduce this
	// order even if this browser put the whole page in its cache.
	restored := harness.Evaluate[string](rig, `new Promise(resolve => {
		window.dispatchEvent(new PageTransitionEvent("pageshow"));
		document.querySelector("#body").value = "<p>Later edit</p>";
		setTimeout(() => resolve(document.querySelector(
			"#body-editor").textContent), 0);
	})`, chromedp.EvalAwaitPromise)
	if restored != "Later edit" {
		t.Fatalf("after restoring the form the editor shows %q", restored)
	}
	rig.Run(chromedp.Evaluate[chromedp.Void](
		`document.querySelector("#body-editor").rteEditor.view.focus()`),
		press([]rune(kb.End)[0], 0), typeText("!"))
	waitValue(t, rig, "body", "<p>Later edit!</p>")
	checkDraft(t, rig, "<p>Later edit!</p>", true)
}

// The back/forward cache skips the load event. Chrome can also swap
// execution contexts while we are asking for the restored document.
func draftHistory(t *testing.T, rig *harness.Rig, direction, selector string) {
	t.Helper()
	rig.Run(chromedp.Evaluate[chromedp.Void](
		`setTimeout(() => history.` + direction + `(), 0)`))
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(rig.Context(), 2*time.Second)
		ready, err := chromedp.Run(ctx, chromedp.Evaluate[bool](
			`!!document.querySelector("`+selector+`")`))
		cancel()
		if err == nil && ready {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("history.%s did not return to %s", direction, selector)
}

func TestRTESourceCanChooseHTMLWithoutScript(t *testing.T) {
	rig, posts := (draftApp{}).open(t)
	rig.Run(scriptsOff(), chromedp.Navigate(rig.Origin+"/team/"),
		chromedp.WaitVisible(chromedp.CSS("#body")))
	if !harness.Evaluate[bool](rig,
		`!!document.querySelector('input[name="body.rte"]')`) {
		t.Fatal("no HTML source switch")
	}
	if !harness.Evaluate[bool](rig, `document.querySelector(
		"[rst-switch-track]").getBoundingClientRect().width > 0`) {
		t.Error("the page's stylesheet left out the source switch")
	}
	rig.Run(chromedp.Click(chromedp.CSS("#body")),
		typeText("<p>My <strong>news</strong></p>"),
		chromedp.KeyEvent(kb.Tab), press(' ', 0),
		chromedp.Click(chromedp.CSS("#preview")),
		chromedp.WaitVisible(chromedp.CSS("#saved")))
	want := draftPost{"/preview", "<p>My <strong>news</strong></p>", "1"}
	if got := <-posts; got != want {
		t.Errorf("the chosen source format was lost: %+v", got)
	}
}
