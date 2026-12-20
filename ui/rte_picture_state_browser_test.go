//go:build browser

package ui_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/rte"
)

func TestRTEPictureModulesAreOptIn(t *testing.T) {
	const loaded = `performance.getEntriesByType("resource")
		.some(entry => /\/rte-(?:pictures|upload)\.js$/.test(entry.name))`
	plain, _ := (draftApp{}).open(t)
	plain.Run(chromedp.Navigate(plain.Origin + "/team/"))
	plain.Screen("#body-editor", "standard editor")
	if harness.Evaluate[bool](plain, loaded) {
		t.Error("unconfigured field loaded the upload modules")
	}
	browser := openPictures(t, draftApp{})
	browser.visit()
	if !harness.Evaluate[bool](browser.Rig, loaded) {
		t.Error("configured field did not load the upload modules")
	}
}

func TestRTEPictureFailureStaysAnnouncedAcrossTheQueue(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.Allow("POST", "/team/upload", 422)
	browser.visit()
	browser.paste("failed.png", "next.png")
	browser.next("failed.png").reply <- knownPicture("failed")
	browser.next("next.png").reply <- knownPicture("next")
	browser.count("ready", 1)
	browser.count("failed", 1)
	if !harness.Evaluate[bool](browser.Rig, `document
		.querySelector('[role="alert"]').textContent.includes("failed.png")`) {
		t.Error("the next file erased the first file's error")
	}
	browser.key(retryPicture)
	browser.next("failed.png").reply <- knownPicture("first")
	browser.count("ready", 2)
	if harness.Evaluate[bool](browser.Rig, `!!document
		.querySelector('[role="alert"]').textContent`) {
		t.Error("error still announced after successful retry")
	}
	browser.key("#save")
	browser.confirm("/save", pictureTag("first", "Sea and sky")+
		"\n"+pictureTag("next", "Sea and sky"))
}

func TestRTEPictureResetAbortsAndRestoresTheDraft(t *testing.T) {
	const stored = "<p>Message</p>"
	for _, method := range []string{"submit", "requestSubmit"} {
		t.Run(method, func(t *testing.T) {
			browser := openPictures(t, draftApp{body: stored})
			browser.visit()
			browser.paste("active.png", "queued.png")
			call := browser.next("active.png")
			browser.Run(chromedp.Evaluate[chromedp.Void](`(() => {
				const form = document.querySelector("form");
				form.reset();
				form.` + method + `();
			})()`))
			browser.confirm("/save", stored)
			browser.cancelled(call)
			if len(browser.uploads) != 0 {
				t.Fatal("reset started a queued request")
			}
		})
	}
}

func TestRTEPictureRemountReusesACompletedPreview(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	browser.paste("ferry.png")
	browser.next("ferry.png").reply <- knownPicture("saved")
	browser.count("ready", 1)
	browser.Run(chromedp.Focus(chromedp.CSS(altControl)),
		press('a', modifier(t, browser.Rig)), typeText("Harbour"))
	ok := harness.Evaluate[bool](browser.Rig, `(async () => {
		const module = await import("/team/editor/rte-field.js");
		document.querySelector("#body-editor").rteEditor.destroy();
		module.mount();
		module.mount();
		return document.querySelectorAll(".rte-editor").length === 1;
	})()`, chromedp.EvalAwaitPromise)
	if !ok {
		t.Fatal("remount duplicated or lost the editor")
	}
	browser.count("ready", 1)
	browser.wait(`document.querySelector("img")?.alt === "Harbour"`)
	browser.key("#save")
	browser.confirm("/save", pictureTag("saved", "Harbour"))
}

func TestRTEPictureUploadRejectsARedirect(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	browser.paste("ferry.png")
	browser.next("ferry.png").reply <- rte.Picture{Ref: "redirect"}
	browser.count("failed", 1)
	browser.blocked(true)
	browser.Screen("form", "an upload redirect was refused")
}

func TestRTEPictureSplitsAListItemAndKeepsTheCaret(t *testing.T) {
	const start = "<ul>\n<li>AB</li>\n</ul>"
	browser := openPictures(t, draftApp{body: start})
	browser.visit()
	browser.Run(chromedp.Focus(chromedp.CSS("#body-editor")),
		press([]rune(kb.Home)[0], 0), press([]rune(kb.ArrowRight)[0], 0))
	waitCaret(t, browser.Rig, "body", 3)
	browser.paste("first.png")
	call := browser.next("first.png")
	browser.Run(typeText("X"))
	call.reply <- knownPicture("first")
	browser.count("ready", 1)
	want := "<ul>\n<li>A</li>\n</ul>\n" + pictureTag("first", "Sea and sky") +
		"\n<ul>\n<li>XB</li>\n</ul>"
	waitValue(t, browser.Rig, "body", want)
	browser.key(removePicture)
	waitValue(t, browser.Rig, "body",
		"<ul>\n<li>A</li>\n<li>XB</li>\n</ul>")
}

func TestRTEPictureMovesWithAPointer(t *testing.T) {
	picture := pictureTag("p", "Sea")
	browser := openPictures(t, draftApp{body: picture + "\n<p>Next</p>"})
	browser.visit()
	if !harness.Evaluate[bool](browser.Rig,
		`!!document.querySelector("[data-rte-picture] img")`) {
		t.Fatal("no picture to drag")
	}
	browser.wait(`document.querySelector("img").naturalWidth > 0`)
	point := harness.Evaluate[[]float64](browser.Rig, `(() => {
		const image = document.querySelector("[data-rte-picture] img");
		image.scrollIntoView({block:"start"});
		const box = image.getBoundingClientRect();
		return [box.left + box.width/2, box.top + 10];
	})()`)
	move := func(kind input.DispatchMouseEventType,
		offset float64) chromedp.Action[chromedp.Void] {
		return send(input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type: kind, X: point[0], Y: point[1] + offset,
			Button: input.MouseButtonLeft, Buttons: 1, ClickCount: 1,
		})
	}
	ctx, cancel := context.WithTimeout(browser.Context(), 5*time.Second)
	defer cancel()
	drag, err := chromedp.Run(ctx, chromedp.WaitEvent(input.DragIntercepted,
		nil, chromedp.Steps(
			send(input.SetInterceptDrags,
				input.SetInterceptDragsParams{Enabled: true}),
			move(chromedp.MousePressed, 0), move(chromedp.MouseMoved, 10),
			move(chromedp.MouseMoved, 20))))
	if err != nil {
		t.Fatal("start dragging the picture:", err)
	}
	browser.drag(drag.Data, `
		const next = view.dom.querySelector("p");
		next.scrollIntoView({block:"end"});
		const rect = next.getBoundingClientRect();
		return [rect.left + 5, rect.bottom - 3];`)
	browser.Run(send(input.DispatchMouseEvent, input.DispatchMouseEventParams{
		Type: chromedp.MouseReleased, X: point[0], Y: point[1] + 20,
		Button: input.MouseButtonLeft,
	}), send(input.SetInterceptDrags,
		input.SetInterceptDragsParams{Enabled: false}))
	waitValue(t, browser.Rig, "body", "<p>Next</p>\n"+picture)
	browser.Screen("form", "picture dragged after the last line")
}

// A writer can paste a screenshot before typing a single word.
// ProseMirror has no text paragraph to put the caret in at that point.
func TestRTEPictureTypingAfterAnInitialPicture(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	browser.paste("start.png")
	call := browser.next("start.png")
	browser.Run(typeText("Next"))
	waitValue(t, browser.Rig, "body", "<p>Next</p>")
	call.reply <- knownPicture("start")
	browser.count("ready", 1)
	browser.Run(typeText(" line"))
	want := pictureTag("start", "Sea and sky") + "\n<p>Next line</p>"
	waitValue(t, browser.Rig, "body", want)
	browser.Screen("form", "typing after the first picture")
	browser.key("#save")
	browser.confirm("/save", want)
}

func (browser *pictureRig) missPreview() {
	browser.test.Helper()
	browser.Allow("GET", "/team/private/coast", 503)
	browser.failPreview.Store(true)
}

func TestRTEPicturePreviewFailureStillAllowsSaving(t *testing.T) {
	stored := pictureTag("coast", "Harbour")
	browser := openPictures(t, draftApp{body: stored})
	browser.missPreview()
	browser.visit()
	browser.wait(`document.querySelector('[role="alert"]').textContent.trim()`)
	if harness.Evaluate[bool](browser.Rig, `new FormData(document
		.querySelector("form")).has("body.rte.incomplete")`) {
		t.Fatal("a failed GET marked the saved picture as an unfinished upload")
	}
	checkDraft(t, browser.Rig, stored, true)
	browser.key("#save")
	browser.confirm("/save", stored)
}

func TestRTEPicturePreviewRetryKeepsTheReferenceAndDescription(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	browser.missPreview()
	browser.paste("coast.png")
	browser.next("coast.png").reply <- knownPicture("coast")
	browser.wait(`document.querySelector('[role="alert"]').textContent.trim()`)
	if !harness.Evaluate[bool](browser.Rig, `(() => {
		const block = document.querySelector("[data-rte-picture]");
		return !block.querySelector('[data-picture-action="retry"]').hidden &&
			block.innerText.includes(document.querySelector('[role="alert"]')
				.textContent.trim());
	})()`) {
		t.Fatal("the failed preview has no visible message and retry")
	}
	browser.Run(chromedp.Focus(chromedp.CSS(altControl)),
		press('a', modifier(t, browser.Rig)), typeText("Harbour"))
	want := pictureTag("coast", "Harbour")
	checkDraft(t, browser.Rig, want, true)
	browser.Screen("form", "description edited while the preview is missing")
	browser.key(retryPicture)
	browser.wait(`document.querySelector("img").naturalWidth > 0`)
	browser.wait(`document.activeElement.value === "Harbour" &&
		document.querySelector("img").alt === "Harbour" &&
		document.querySelector('[data-picture-action="retry"]').hidden &&
		!document.querySelector('[role="alert"]').textContent`)
	if len(browser.uploads) != 0 {
		t.Fatal("retrying the preview sent the file again")
	}
	browser.key("#preview")
	browser.confirm("/preview", want)
}

func TestRTEPicturePreviewFailureStillChecksDescriptionAndAccess(t *testing.T) {
	var revoked atomic.Bool
	config := draftPictures()
	config.Resolve = func(ref string) (rte.Picture, error) {
		if revoked.Load() {
			return rte.Picture{}, rte.ErrPicture
		}
		return knownPicture(ref), nil
	}
	browser := openPictures(t, draftApp{
		body: pictureTag("coast", ""), editor: rte.Field{Pictures: config},
	})
	browser.missPreview()
	browser.visit()
	browser.wait(`document.querySelector('[role="alert"]').textContent.trim()`)
	browser.blocked(false)
	browser.wait(`document.activeElement
		.getAttribute("aria-invalid") === "true"`)
	browser.Run(typeText("Harbour"))
	revoked.Store(true)
	browser.key("#save")
	browser.Screen("#saved", "a reference revoked before save")
	if got := <-browser.received; !errors.Is(got.err, rte.ErrPicture) {
		t.Errorf("a revoked picture reached the app as %+v", got)
	}
}
