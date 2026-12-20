//go:build browser

package ui_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/rte"
)

// A reservation made before any save lets the endpoint verify the
// writer and draft even for a brand new message.
const reservation = "unsaved & private"

const tinyPicture = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJ" +
	"AAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func pictureFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	data, err := base64.StdEncoding.DecodeString(tinyPicture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func pictureTag(ref, alt string) string {
	return `<div data-rst-atom="picture" data-ref="` + ref + `">` +
		template.HTMLEscapeString(alt) + `</div>`
}

func knownPicture(ref string) rte.Picture {
	return rte.Picture{
		Ref: ref, Preview: "/private/" + ref, Width: 840, Height: 420,
		Alt: "Sea and sky",
	}
}

func draftPictures() *rte.Pictures {
	return &rte.Pictures{
		Upload: "/upload", Draft: reservation, RequireAlt: true,
		Resolve: func(ref string) (rte.Picture, error) {
			if ref == "missing" {
				return rte.Picture{}, errors.New("no such picture")
			}
			return knownPicture(ref), nil
		},
		Render: func(picture rte.Picture) template.HTML {
			return template.HTML(template.HTMLEscapeString(picture.Alt))
		},
	}
}

// Control when each HTTP request finishes, without replacing fetch or
// relying on a sleep shorter than an upload.
type uploadCall struct {
	name      string
	reply     chan rte.Picture
	cancelled <-chan struct{}
}

type checkedDraft struct {
	value rte.Value
	err   error
}

type pictureRig struct {
	*harness.Rig
	test        *testing.T
	uploads     chan uploadCall
	received    chan checkedDraft
	posts       <-chan draftPost
	stop        chan struct{}
	failPreview atomic.Bool
}

func openPictures(t *testing.T, app draftApp,
	opts ...harness.Option) *pictureRig {
	t.Helper()
	if app.editor.Pictures == nil {
		app.editor.Pictures = draftPictures()
	}
	browser := &pictureRig{
		test: t, uploads: make(chan uploadCall, 8),
		received: make(chan checkedDraft, 8), stop: make(chan struct{}),
	}
	app.routes = func(mux *http.ServeMux) {
		mux.HandleFunc("POST /upload", browser.upload)
		mux.HandleFunc("GET /private/{ref}", browser.preview)
		mux.HandleFunc("GET /unexpected", func(response http.ResponseWriter,
			request *http.Request) {
			t.Errorf("loaded an untrusted resource: %s", request.URL)
			response.WriteHeader(http.StatusNoContent)
		})
	}
	app.receive = func(request *http.Request) {
		value, err := app.editor.Read(request, "body")
		browser.received <- checkedDraft{value, err}
	}
	browser.Rig, browser.posts = app.open(t, opts...)
	t.Cleanup(func() { close(browser.stop) })
	return browser
}

func (browser *pictureRig) visit() {
	browser.test.Helper()
	browser.Run(chromedp.Navigate(browser.Origin + "/team/"))
	browser.Screen("#body-editor", "message with pictures")
}

func (browser *pictureRig) requireButton() {
	browser.test.Helper()
	if !harness.Evaluate[bool](browser.Rig,
		`!!document.querySelector('[data-cmd="picture"]')`) {
		browser.test.Fatal("the configured editor has no picture button")
	}
}

func (browser *pictureRig) checkWriter(request *http.Request) {
	browser.test.Helper()
	writer, err := request.Cookie("writer")
	if err != nil || writer.Value != "one" {
		browser.test.Error("missing the writer's session", request.URL)
	}
}

func (browser *pictureRig) preview(response http.ResponseWriter,
	request *http.Request) {
	browser.checkWriter(request)
	response.Header().Set("Cache-Control", "private, no-store")
	if browser.failPreview.Swap(false) {
		response.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	data, _ := base64.StdEncoding.DecodeString(tinyPicture)
	response.Header().Set("Content-Type", "image/png")
	response.Write(data)
}

func (browser *pictureRig) upload(response http.ResponseWriter,
	request *http.Request) {
	browser.checkWriter(request)
	name, err := postedPicture(request)
	if err != nil || request.Header.Get("Origin") != browser.Origin {
		browser.test.Errorf("unexpected upload from %q: %v",
			request.Header.Get("Origin"), err)
		response.WriteHeader(http.StatusBadRequest)
		return
	}
	call := uploadCall{name, make(chan rte.Picture, 1),
		request.Context().Done()}
	browser.uploads <- call
	select {
	case picture := <-call.reply:
		switch picture.Ref {
		case "redirect":
			http.Redirect(response, request, "/unexpected", http.StatusSeeOther)
		case "failed":
			response.WriteHeader(http.StatusUnprocessableEntity)
		default:
			response.Header().Set("Content-Type", "application/json")
			json.NewEncoder(response).Encode(picture)
		}
	case <-call.cancelled:
	case <-browser.stop:
	}
}

func postedPicture(request *http.Request) (string, error) {
	reader, err := request.MultipartReader()
	if err != nil {
		return "", err
	}
	draft, err := reader.NextPart()
	if err != nil || draft.FormName() != "draft" {
		return "", errors.New("missing initial draft part")
	}
	ref, err := io.ReadAll(draft)
	if err != nil || string(ref) != reservation {
		return "", errors.New("wrong draft")
	}
	file, err := reader.NextPart()
	if err != nil || file.FormName() != "file" || file.FileName() == "" {
		return "", errors.New("missing file part")
	}
	data, err := io.ReadAll(file)
	want, _ := base64.StdEncoding.DecodeString(tinyPicture)
	if err != nil || !bytes.Equal(data, want) {
		return "", errors.New("wrong file bytes")
	}
	if _, err := reader.NextPart(); err != io.EOF {
		return "", errors.New("unexpected multipart field")
	}
	return file.FileName(), nil
}

func (browser *pictureRig) next(name string) uploadCall {
	browser.test.Helper()
	select {
	case call := <-browser.uploads:
		if call.name != name {
			browser.test.Fatalf("received %q, want %q", call.name, name)
		}
		return call
	case <-time.After(5 * time.Second):
		browser.test.Fatalf("the app never received %q", name)
		return uploadCall{}
	}
}

func (browser *pictureRig) pick(path string,
	trigger chromedp.Action[chromedp.Void]) {
	browser.test.Helper()
	browser.Run(send(page.SetInterceptFileChooserDialog,
		page.SetInterceptFileChooserDialogParams{Enabled: true}))
	wait, cancel := context.WithTimeout(browser.Context(), 5*time.Second)
	defer cancel()
	chooser, err := chromedp.Run(wait, chromedp.WaitEvent(
		page.FileChooserOpened, nil, trigger))
	if err != nil {
		browser.test.Fatal("picture picker:", err)
	}
	browser.Run(send(dom.SetFileInputFiles, dom.SetFileInputFilesParams{
		Files: []string{path}, BackendNodeID: chooser.BackendNodeID,
	}))
}

func (browser *pictureRig) paste(names ...string) {
	browser.test.Helper()
	browser.clipboard("", `<img src="/team/unexpected">`, names...)
	if !harness.Evaluate[bool](browser.Rig,
		`!!document.querySelector('[data-rte-picture="uploading"]')`) {
		browser.test.Fatal("pasted a file but no placeholder appeared")
	}
}

func (browser *pictureRig) clipboard(plain, markup string, names ...string) {
	browser.test.Helper()
	list, _ := json.Marshal(names)
	content, _ := json.Marshal([]string{plain, markup})
	ok := harness.Evaluate[bool](browser.Rig, `(() => {
		const data = new DataTransfer();
		const bytes = Uint8Array.from(atob("`+tinyPicture+`"),
			value => value.charCodeAt(0));
		for (const name of `+string(list)+` ?? []) {
			data.items.add(new File([bytes], name, {type:"image/png"}));
		}
		const [text, html] = `+string(content)+`;
		if (text) data.setData("text/plain", text);
		if (html) data.setData("text/html", html);
		const target = document.querySelector("#body-editor");
		target.rteEditor.view.focus();
		return !target.dispatchEvent(new ClipboardEvent("paste",
			{clipboardData: data, bubbles: true, cancelable: true}));
	})()`)
	if !ok {
		browser.test.Fatal("the paste was left to the browser")
	}
}

func (browser *pictureRig) drag(data *input.DragData, point string) {
	browser.test.Helper()
	pos := harness.Evaluate[[]float64](browser.Rig, `(() => {
		const view = document.querySelector("#body-editor").rteEditor.view;
		`+point+`
	})()`)
	for _, kind := range []input.DispatchDragEventType{
		input.DispatchDragEventTypeDragEnter,
		input.DispatchDragEventTypeDragOver,
		input.DispatchDragEventTypeDragOver, input.DispatchDragEventTypeDrop,
	} {
		browser.Run(send(input.DispatchDragEvent, input.DispatchDragEventParams{
			Type: kind, X: pos[0], Y: pos[1], Data: data,
		}))
	}
}

func (browser *pictureRig) wait(condition string) {
	browser.test.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !harness.Evaluate[bool](browser.Rig, `Boolean(`+condition+`)`) {
		if time.Now().After(deadline) {
			body := harness.Evaluate[string](browser.Rig,
				`document.querySelector("form").innerText`)
			browser.test.Fatalf("waiting for %s\n%s", condition, body)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (browser *pictureRig) count(state string, want int) {
	browser.test.Helper()
	browser.wait(fmt.Sprintf(`document.querySelectorAll(
		'[data-rte-picture="%s"]').length === %d`, state, want))
}

func (browser *pictureRig) confirm(action, stored string) {
	browser.test.Helper()
	browser.Screen("#saved", action)
	raw, checked := <-browser.posts, <-browser.received
	if raw.Action != action || strings.ReplaceAll(raw.Body, "\r\n", "\n") !=
		stored || checked.err != nil || checked.value.Stored != stored {
		browser.test.Fatalf("form sent %+v, read %+v, want %s and %q",
			raw, checked, action, stored)
	}
}
