//go:build browser

package ui_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/rte"
)

const pictureButton = `[data-cmd="picture"]`
const altControl = `[data-rte-picture] input[type="text"]`
const retryPicture = `[data-picture-action="retry"]`
const removePicture = `[data-picture-action="remove"]`
const moveEarlier = `[data-picture-action="up"]`
const moveLater = `[data-picture-action="down"]`

func (browser *pictureRig) key(selector string) {
	browser.test.Helper()
	browser.Run(chromedp.Focus(chromedp.CSS(selector)), press('\r', 0))
}

func (browser *pictureRig) blocked(incomplete bool) {
	browser.test.Helper()
	// Inspect both requests at the document, after the form has had
	// a chance to refuse them. A capturing listener on the form also
	// protects applications which submit from a normal submit listener.
	got := harness.Evaluate[[]bool](browser.Rig, `(() => {
		const form = document.querySelector("form");
		const result = [!!new FormData(form).get("body.rte.incomplete")];
		const watch = event => {
			result.push(event.defaultPrevented);
			event.preventDefault();
		};
		document.addEventListener("submit", watch);
		form.requestSubmit(document.querySelector("#preview"));
		form.requestSubmit(document.querySelector("#save"));
		document.removeEventListener("submit", watch);
		result.push(!!document.querySelector('[role="alert"]')
			?.textContent.trim());
		return result;
	})()`)
	if len(got) != 4 || got[0] != incomplete || !got[1] ||
		!got[2] || !got[3] {
		browser.test.Fatalf("incomplete, refused preview, save, alert: %v", got)
	}
}

func TestRTEPictureKeyboardUploadOnANewDraft(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	browser.requireButton()
	browser.Run(chromedp.Focus(chromedp.CSS("#body-editor")),
		typeText("AB"), press([]rune(kb.ArrowLeft)[0], 0))
	waitCaret(t, browser.Rig, "body", 2)
	browser.Run(chromedp.Focus(chromedp.CSS(pictureButton)))
	browser.pick(pictureFile(t, "harbour.png"), press('\r', 0))
	call := browser.next("harbour.png")
	browser.count("uploading", 1)
	if !harness.Evaluate[bool](browser.Rig, `(() => {
		const box = document.querySelector('[data-rte-picture]');
		const status = document.querySelector('[role="status"]');
		const field = box.querySelector("input");
		return box.getAttribute("role") === "group" &&
			box.getAttribute("aria-busy") === "true" &&
			box.innerText.includes("harbour.png") &&
			status.textContent.includes("harbour.png") &&
			field.labels[0].innerText.trim().length > 0;
	})()`) {
		t.Error("the waiting picture, announcement or label is missing")
	}
	browser.blocked(true)
	checkDraft(t, browser.Rig, "<p>A</p>\n<p>B</p>", true)
	browser.Run(chromedp.Evaluate[chromedp.Void](`document
		.querySelector("#body-editor").rteEditor.view.focus()`), typeText("X"))
	waitValue(t, browser.Rig, "body", "<p>A</p>\n<p>XB</p>")
	call.reply <- knownPicture("private_1")
	browser.count("ready", 1)
	browser.wait(`document.querySelector("[data-rte-picture] img")
		?.naturalWidth > 0`)
	browser.Run(typeText("Y"))
	const start = "<p>A</p>\n"
	const end = "\n<p>XYB</p>"
	want := start + pictureTag("private_1", "Sea and sky") + end
	waitValue(t, browser.Rig, "body", want)
	if !harness.Evaluate[bool](browser.Rig, `(() => {
		const img = document.querySelector("[data-rte-picture] img");
		return img.getAttribute("src") === "/team/private/private_1" &&
			img.getAttribute("width") === "840" &&
			img.getAttribute("height") === "420" && img.alt === "Sea and sky";
	})()`) {
		t.Error("the result lost the private preview path, size or description")
	}
	browser.Run(chromedp.Focus(chromedp.CSS(altControl)),
		press('a', modifier(t, browser.Rig)), typeText("Clouds & boats"))
	want = start + pictureTag("private_1", "Clouds & boats") + end
	waitValue(t, browser.Rig, "body", want)
	browser.Screen("form", "private preview and edited alternative")
	browser.key("#preview")
	browser.confirm("/preview", want)
}

func TestRTEPicturePasteQueuesInDocumentOrder(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	browser.paste("one.png", "two.png", "three.png")
	first := browser.next("one.png")
	browser.count("uploading", 3)
	if len(browser.uploads) != 0 {
		t.Fatal("started a second upload while one was still active")
	}
	browser.Run(chromedp.Focus(chromedp.CSS(altControl)), typeText("My sky"))
	// Move the last queued item first. The in-flight request stays
	// with its own placeholder and cannot steal a new neighbour's text.
	browser.key(`[data-rte-picture]:nth-child(3) ` + moveEarlier)
	if !harness.Evaluate[bool](browser.Rig,
		`document.activeElement.dataset.pictureAction === "up"`) {
		t.Error("move lost keyboard focus")
	}
	first.reply <- knownPicture("one")
	third := browser.next("three.png")
	third.reply <- knownPicture("three")
	second := browser.next("two.png")
	second.reply <- knownPicture("two")
	browser.count("ready", 3)
	want := strings.Join([]string{
		pictureTag("one", "My sky"), pictureTag("three", "Sea and sky"),
		pictureTag("two", "Sea and sky"),
	}, "\n")
	waitValue(t, browser.Rig, "body", want)
	browser.Screen("form", "queued pictures in the new order")
	browser.key("#save")
	browser.confirm("/save", want)
}

func TestRTEPictureFailedUploadRetainsTheFileAndDescription(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.Allow("POST", "/team/upload", 422)
	browser.visit()
	browser.paste("ferry.png")
	call := browser.next("ferry.png")
	browser.Run(chromedp.Focus(chromedp.CSS(altControl)), typeText("Ferry"))
	call.reply <- knownPicture("failed")
	browser.count("failed", 1)
	browser.wait(`document.querySelector('[role="alert"]')
		.textContent.includes("ferry.png")`)
	browser.blocked(true)
	browser.Screen("form", "recoverable error")
	browser.key(retryPicture)
	retry := browser.next("ferry.png")
	browser.count("uploading", 1)
	retry.reply <- knownPicture("ferry")
	browser.count("ready", 1)
	want := pictureTag("ferry", "Ferry")
	waitValue(t, browser.Rig, "body", want)
	browser.key("#save")
	browser.confirm("/save", want)
}

func (browser *pictureRig) cancelled(call uploadCall) {
	browser.test.Helper()
	select {
	case <-call.cancelled:
	case <-time.After(5 * time.Second):
		browser.test.Fatalf("%q was still uploading", call.name)
	}
}

func TestRTEPictureCancellationSurvivesHistory(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	mod := modifier(t, browser.Rig)
	browser.paste("active.png", "queued.png")
	active := browser.next("active.png")
	browser.count("uploading", 2)
	browser.key(`[data-rte-picture]:nth-child(2) ` + removePicture)
	browser.count("uploading", 1)
	browser.key(removePicture)
	browser.cancelled(active)
	browser.count("uploading", 0)
	browser.Run(press('z', mod), press('z', mod))
	browser.wait(`!document.querySelector("[data-rte-picture]")`)
	browser.paste("undo.png")
	undo := browser.next("undo.png")
	browser.Run(press('z', mod))
	browser.cancelled(undo)
	browser.Run(press('z', mod|chromedp.ModifierShift))
	browser.wait(`!document.querySelector("[data-rte-picture]")`)
	browser.paste("done.png")
	browser.next("done.png").reply <- knownPicture("complete")
	browser.count("ready", 1)
	browser.Run(press('z', mod))
	browser.count("ready", 0)
	browser.Run(press('z', mod|chromedp.ModifierShift))
	browser.count("ready", 1)
	want := pictureTag("complete", "Sea and sky")
	waitValue(t, browser.Rig, "body", want)
	if len(browser.uploads) != 0 {
		t.Fatalf("undo or redo restarted %q", (<-browser.uploads).name)
	}
	browser.Screen("form", "redo of a settled upload")
}

func TestRTEPictureBypassingSubmitStillRefusesIncompleteWork(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	browser.paste("wait.png")
	browser.next("wait.png")
	browser.Run(chromedp.Evaluate[chromedp.Void](
		`document.querySelector("form").submit()`))
	browser.Screen("#saved", "the app reads a direct POST")
	if got := <-browser.received; !errors.Is(got.err, rte.ErrUpload) {
		t.Fatalf("Field.Read accepted a pending upload: %+v", got)
	}
}

func TestRTEPictureMarkdownAndOptionalDescriptions(t *testing.T) {
	config := draftPictures()
	config.RequireAlt = false
	editor := rte.Field{Format: rte.Markdown, Pictures: config}
	browser := openPictures(t, draftApp{editor: editor})
	browser.visit()
	browser.paste("moon.png")
	call := browser.next("moon.png")
	browser.Run(chromedp.Focus(chromedp.CSS(altControl)), typeText("moon"),
		press('a', modifier(t, browser.Rig)), press([]rune(kb.Backspace)[0], 0))
	call.reply <- knownPicture("moon")
	browser.count("ready", 1)
	want := pictureTag("moon", "")
	waitValue(t, browser.Rig, "body", want)
	checkDraft(t, browser.Rig, want, false)
	browser.key("#save")
	browser.confirm("/save", want)
}

func TestRTEPictureDescriptionEnterDoesNotSubmit(t *testing.T) {
	stored := pictureTag("saved", "Sea")
	browser := openPictures(t, draftApp{body: stored})
	browser.visit()
	browser.count("ready", 1)
	browser.Run(chromedp.Focus(chromedp.CSS(altControl)))
	if !harness.Evaluate[bool](browser.Rig, `document.activeElement
		.dispatchEvent(new KeyboardEvent("keydown", {
			key: "Enter", isComposing: true, cancelable: true, bubbles: true
		}))`) {
		t.Error("Enter could not confirm an input method's composition")
	}
	browser.Run(press('\r', 0))
	select {
	case post := <-browser.posts:
		t.Fatalf("Enter in the description posted to /team%s", post.Action)
	case <-time.After(250 * time.Millisecond):
	}
	browser.Run(press([]rune(kb.End)[0], 0), typeText(" gull"))
	want := pictureTag("saved", "Sea gull")
	waitValue(t, browser.Rig, "body", want)
	browser.key("#preview")
	browser.confirm("/preview", want)
}

func TestRTEPictureAllowsDiscardWithoutValidation(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	browser.paste("coast.png")
	browser.next("coast.png")
	allowed := harness.Evaluate[bool](browser.Rig, `(() => {
		const form = document.querySelector("form");
		const discard = document.createElement("button");
		discard.formNoValidate = true;
		form.append(discard);
		let allowed = false;
		form.addEventListener("submit", event => {
			allowed = !event.defaultPrevented;
			event.preventDefault();
		}, {once:true});
		form.requestSubmit(discard);
		return allowed && !form.querySelector('[role="alert"]').textContent;
	})()`)
	if !allowed {
		t.Error("an unfinished upload blocked or warned on formnovalidate")
	}
	browser.blocked(true)
}
