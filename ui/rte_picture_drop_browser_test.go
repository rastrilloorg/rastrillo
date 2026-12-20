//go:build browser

package ui_test

import (
	"strings"
	"testing"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/rte"
)

func TestRTEPictureFileDropsAtACaretAndAGap(t *testing.T) {
	browser := openPictures(t, draftApp{body: "<p>Harbour</p>\n<p>Next</p>"})
	browser.visit()
	browser.drag(&input.DragData{DragOperationsMask: 1,
		Files: []string{pictureFile(t, "one.png")}}, `
		const at = view.coordsAtPos(4);
		return [at.left, (at.top + at.bottom) / 2];`)
	browser.next("one.png").reply <- knownPicture("one")
	browser.count("ready", 1)
	first := "<p>Har</p>\n" + pictureTag("one", "Sea and sky") +
		"\n<p>bour</p>\n"
	waitValue(t, browser.Rig, "body", first+"<p>Next</p>")
	browser.drag(&input.DragData{DragOperationsMask: 1,
		Files: []string{pictureFile(t, "two.png"),
			pictureFile(t, "three.png")}}, `
		const last = view.dom.querySelector("p:last-of-type");
		last.scrollIntoView({block: "center"});
		const next = last.getBoundingClientRect();
		return [next.left + next.width / 2, next.top + 2];`)
	browser.count("uploading", 2)
	browser.next("two.png").reply <- knownPicture("two")
	browser.next("three.png").reply <- knownPicture("three")
	browser.count("ready", 3)
	want := first + pictureTag("two", "Sea and sky") + "\n" +
		pictureTag("three", "Sea and sky") + "\n<p>Next</p>"
	waitValue(t, browser.Rig, "body", want)
	browser.Screen("form", "a drop inside a word and one between paragraphs")
	browser.key("#save")
	browser.confirm("/save", want)
}

func TestRTEPictureMissedDropsAndRemoteMarkup(t *testing.T) {
	const stored = "<p>Do not lose these words</p>"
	browser := openPictures(t, draftApp{body: stored})
	browser.visit()
	guarded := harness.Evaluate[bool](browser.Rig, `(() => {
		const dt = new DataTransfer();
		dt.items.add(new File(["x"], "miss.jpg", {type:"image/jpeg"}));
		for (const target of [document.body, document.querySelector("#save"),
			document.querySelector("#body")]) {
			for (const type of ["dragover", "drop"]) {
				if (target.dispatchEvent(new DragEvent(type, {dataTransfer: dt,
					cancelable:true, bubbles:true}))) return false;
			}
		}
		const file = document.createElement("input");
		file.type = "file";
		document.body.append(file);
		return file.dispatchEvent(new DragEvent("drop", {dataTransfer: dt,
			cancelable:true, bubbles:true}));
	})()`)
	if !guarded {
		t.Fatal("missed file not guarded, or file input blocked")
	}
	browser.drag(&input.DragData{DragOperationsMask: 1,
		Files: []string{pictureFile(t, "miss.png")}}, `
		const save = document.querySelector("#save").getBoundingClientRect();
		return [save.left + 5, save.top + 5];`)
	browser.Screen("#body-editor", "a file missed the editor")
	checkDraft(t, browser.Rig, stored, true)

	// A browser may hand over HTML in the editor's own clipboard
	// format, which goes through a different reader from regular HTML.
	const remote = `<img src="https://invalid.example/photo" ` +
		`srcset="/team/unexpected 1x"><img src="/team/unexpected">`
	for _, html := range []string{
		remote, `<p data-pm-slice="1 1 []">` + remote + `</p>`,
	} {
		harness.Evaluate[bool](browser.Rig, `(() => {
			const dt = new DataTransfer();
			dt.setData("text/html", '`+html+`');
			return document.querySelector("#body-editor").dispatchEvent(
				new ClipboardEvent("paste", {clipboardData:dt,
					bubbles:true, cancelable:true}));
		})()`)
		browser.drag(&input.DragData{DragOperationsMask: 1,
			Items: []*input.DragDataItem{
				{MimeType: "text/html", Data: html},
			}}, `const at = view.coordsAtPos(4);
				return [at.left, (at.top + at.bottom) / 2];`)
	}
	browser.Screen("form", "image URLs in pasted or dragged markup")
	if len(browser.uploads) != 0 || !harness.Evaluate[bool](browser.Rig,
		`!document.querySelector("#body-editor img") &&
		location.pathname === "/team/"`) {
		t.Fatal("a URL or stray file was taken for a picture")
	}
	checkDraft(t, browser.Rig, stored, true)
}

func TestRTEPicturePreviewMustStayUnderTheAppPath(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	for _, change := range []func(*rte.Picture){
		func(picture *rte.Picture) { picture.Preview = "//invalid.example/a" },
		func(picture *rte.Picture) { picture.Preview = "/a/../unexpected" },
		func(picture *rte.Picture) { picture.Preview = "/a/%2e%2e/unexpected" },
		func(picture *rte.Picture) { picture.Width = 0 },
		func(picture *rte.Picture) { picture.Ref = "not a reference" },
		func(picture *rte.Picture) { picture.Alt = "two\nlines" },
	} {
		response := knownPicture("one")
		change(&response)
		browser.paste("unsafe.png")
		browser.next("unsafe.png").reply <- response
		browser.count("failed", 1)
		browser.blocked(true)
		value, _ := readDraft(browser.Rig)
		if strings.Contains(value, "data-") {
			t.Fatalf("stored part of a refused response: %q", value)
		}
		browser.key(removePicture)
	}
	browser.Screen("form", "bad responses remain recoverable")
}

func TestRTEPicturePrivatePreviewAndMissingReference(t *testing.T) {
	const words = "<p>Opening</p>\n"
	stored := words + pictureTag("saved", "Old caption")
	app := draftApp{body: stored + "\n" + pictureTag("missing", "Lost")}
	browser := openPictures(t, app)
	browser.visit()
	browser.count("ready", 1)
	browser.count("unavailable", 1)
	browser.wait(`document.querySelector("img")?.alt === "Old caption"`)
	checkDraft(t, browser.Rig, app.body, true)
	browser.blocked(true)
	browser.key(`[data-rte-picture="unavailable"] ` + removePicture)
	waitValue(t, browser.Rig, "body", stored)
	browser.key(moveEarlier)
	waitValue(t, browser.Rig, "body", pictureTag("saved", "Old caption")+
		"\n<p>Opening</p>")
	browser.key(moveLater)
	waitValue(t, browser.Rig, "body", stored)
	browser.Screen("form", "removed a missing picture and moved a saved one")
	browser.key("#save")
	browser.confirm("/save", stored)
}

func TestRTEPictureWorksWithoutScript(t *testing.T) {
	stored := pictureTag("saved", "Old caption")
	browser := openPictures(t, draftApp{body: stored})
	browser.Run(scriptsOff(), chromedp.Navigate(browser.Origin+"/team/"),
		chromedp.WaitVisible(chromedp.CSS("#body")))
	checkDraft(t, browser.Rig, stored, true)
	browser.Run(chromedp.Click(chromedp.CSS("#preview")),
		chromedp.WaitVisible(chromedp.CSS("#saved")))
	got := <-browser.received
	if got.err != nil || len(got.value.Pictures) != 1 ||
		got.value.Stored != stored {
		t.Fatalf("scriptless preview lost the picture or draft: %+v", got)
	}
}

func TestRTEPictureDescriptionOnATouchScreen(t *testing.T) {
	browser := openPictures(t, draftApp{}, harness.WithCoarsePointer())
	browser.Run(send(emulation.SetDeviceMetricsOverride,
		emulation.SetDeviceMetricsOverrideParams{
			Width: 320, Height: 720, DeviceScaleFactor: 1, Mobile: true,
		}), send(emulation.SetTouchEmulationEnabled,
		emulation.SetTouchEmulationEnabledParams{Enabled: true}))
	browser.visit()
	browser.requireButton()
	button := harness.Evaluate[[]float64](browser.Rig, `(() => {
		const box = document.querySelector('[data-cmd="picture"]')
			.getBoundingClientRect();
		return [box.left + box.width/2, box.top + box.height/2];
	})()`)
	browser.pick(pictureFile(t, "touch.png"), chromedp.Steps(
		send(input.DispatchTouchEvent, input.DispatchTouchEventParams{
			Type:        input.DispatchTouchEventTypeTouchStart,
			TouchPoints: []*input.TouchPoint{{X: button[0], Y: button[1]}},
		}), send(input.DispatchTouchEvent, input.DispatchTouchEventParams{
			Type:        input.DispatchTouchEventTypeTouchEnd,
			TouchPoints: []*input.TouchPoint{},
		})))
	response := knownPicture("touch")
	response.Alt = ""
	browser.next("touch.png").reply <- response
	browser.count("ready", 1)
	browser.blocked(false)
	if !harness.Evaluate[bool](browser.Rig, `(() => {
		const field = document.activeElement;
		const error = document.getElementById(
			field.getAttribute("aria-describedby"));
		return matchMedia("(pointer:coarse)").matches &&
			innerWidth === 320 && document.body.scrollWidth <= innerWidth &&
			field.matches('[aria-required="true"][aria-invalid="true"]') &&
			!!error?.innerText.trim() &&
			[...document.querySelectorAll("[data-rte-picture] button")]
			.filter(el => !el.hidden)
			.every(el => el.getBoundingClientRect().height >= 44);
	})()`) {
		t.Error("description error, focus, page width or touch target is wrong")
	}
	browser.Run(typeText(" \u200e"))
	browser.blocked(false)
	browser.Run(press('a', modifier(t, browser.Rig)),
		press([]rune(kb.Backspace)[0], 0), typeText("Ferry at dawn"))
	browser.Screen("form", "description corrected on a narrow phone")
	browser.key("#save")
	browser.confirm("/save", pictureTag("touch", "Ferry at dawn"))
}

func TestRTEPicturePastePrefersWordsToAnOfficePNG(t *testing.T) {
	const remote = `<img src="/team/unexpected">`
	for _, paste := range []struct{ name, plain, html, want string }{
		{"markup", "", "<p>Q3 totals</p>", "Q3 totals"},
		{"formatted", " \t", "<b>Total</b>" + remote, "<strong>Total</strong>"},
		{"text", "Q3 totals", "", "Q3 totals"},
		{"text with image", "Q3 totals", remote, "Q3 totals"},
	} {
		t.Run(paste.name, func(t *testing.T) {
			browser := openPictures(t, draftApp{})
			browser.visit()
			browser.clipboard(paste.plain, paste.html, "office.png")
			value, _ := readDraft(browser.Rig)
			want := "<p>" + paste.want + "</p>"
			if value != want {
				t.Fatalf("pasted %q, want %q", value, want)
			}
			browser.count("uploading", 0)
			browser.key("#save")
			browser.confirm("/save", want)
			if len(browser.uploads) != 0 {
				t.Error("pasting words uploaded the clipboard thumbnail")
			}
		})
	}
}

func TestRTEPicturePasteTakesAnImageWithoutWords(t *testing.T) {
	browser := openPictures(t, draftApp{})
	browser.visit()
	const markup = `<style>p { color: red }</style>` +
		`<p style="color:red">&nbsp;<img src="/team/unexpected"></p>`
	browser.clipboard(" \n", markup, "coast.png")
	browser.next("coast.png").reply <- knownPicture("coast")
	browser.count("ready", 1)
	browser.key("#preview")
	browser.confirm("/preview", pictureTag("coast", "Sea and sky"))
}
